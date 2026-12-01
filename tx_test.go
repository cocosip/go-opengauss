package opengauss

import (
	"database/sql"
	"database/sql/driver"
	"strings"
	"testing"

	"github.com/cocosip/go-opengauss/internal/proto"
)

func TestBeginSQL(t *testing.T) {
	tests := []struct {
		name string
		opts driver.TxOptions
		want string
	}{
		{"default", driver.TxOptions{}, "BEGIN"},
		{"read uncommitted", driver.TxOptions{Isolation: driver.IsolationLevel(sql.LevelReadUncommitted)}, "BEGIN ISOLATION LEVEL READ UNCOMMITTED"},
		{"read committed", driver.TxOptions{Isolation: driver.IsolationLevel(sql.LevelReadCommitted)}, "BEGIN ISOLATION LEVEL READ COMMITTED"},
		{"repeatable read", driver.TxOptions{Isolation: driver.IsolationLevel(sql.LevelRepeatableRead)}, "BEGIN ISOLATION LEVEL REPEATABLE READ"},
		{"snapshot maps to repeatable read", driver.TxOptions{Isolation: driver.IsolationLevel(sql.LevelSnapshot)}, "BEGIN ISOLATION LEVEL REPEATABLE READ"},
		{"serializable", driver.TxOptions{Isolation: driver.IsolationLevel(sql.LevelSerializable)}, "BEGIN ISOLATION LEVEL SERIALIZABLE"},
		{"read only", driver.TxOptions{ReadOnly: true}, "BEGIN READ ONLY"},
		{"serializable read only", driver.TxOptions{
			Isolation: driver.IsolationLevel(sql.LevelSerializable),
			ReadOnly:  true,
		}, "BEGIN ISOLATION LEVEL SERIALIZABLE READ ONLY"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := beginSQL(tc.opts)
			if err != nil {
				t.Fatalf("beginSQL: %v", err)
			}
			if got != tc.want {
				t.Errorf("beginSQL = %q, want %q", got, tc.want)
			}
		})
	}

	if _, err := beginSQL(driver.TxOptions{Isolation: driver.IsolationLevel(99)}); err == nil {
		t.Fatal("beginSQL accepted an unknown isolation level")
	} else if !strings.Contains(err.Error(), "unsupported isolation level") {
		t.Fatalf("error = %v, want an isolation-level message", err)
	}
}

func TestBeginTxSendsIsolationAndReadOnly(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		if query := s.expectSimpleQuery(); query != "BEGIN ISOLATION LEVEL SERIALIZABLE READ ONLY" {
			s.fail("begin query = %q", query)
			return
		}
		s.sendCommandComplete("BEGIN")
		s.sendReady(proto.TxnInTransaction)

		if query := s.expectSimpleQuery(); query != "COMMIT" {
			s.fail("commit query = %q", query)
			return
		}
		s.sendCommandComplete("COMMIT")
		s.sendReady(proto.TxnIdle)
		s.expectPing()
		s.expectType(proto.MsgTerminate)
	})

	db := openTestDB(t, testDSN(server, ""))
	defer func() { _ = db.Close() }()
	ctx := testContext(t)

	tx, err := db.BeginTx(ctx, &sql.TxOptions{
		Isolation: sql.LevelSerializable,
		ReadOnly:  true,
	})
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("PingContext: %v", err)
	}
}

func TestBeginTxRejectsAnUnsupportedIsolationLevel(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		s.expectPing()
		s.expectType(proto.MsgTerminate)
	})

	db := openTestDB(t, testDSN(server, ""))
	defer func() { _ = db.Close() }()
	ctx := testContext(t)

	// LevelLinearizable is the first sql.IsolationLevel value the driver does
	// not map. database/sql forwards it to BeginTx unchanged.
	if _, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelLinearizable}); err == nil {
		t.Fatal("BeginTx accepted an unsupported isolation level")
	} else if !strings.Contains(err.Error(), "unsupported isolation level") {
		t.Fatalf("BeginTx error = %v, want an isolation-level message", err)
	}
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("PingContext after the refusal: %v", err)
	}
}

func TestSetTxnStatusRejectsAnUnknownByte(t *testing.T) {
	c := &conn{}
	c.setTxnStatus([]byte{'X'})
	if !c.bad {
		t.Error("an unknown ReadyForQuery status did not mark the session bad")
	}

	c = &conn{}
	c.setTxnStatus(nil)
	if !c.bad {
		t.Error("a missing ReadyForQuery status did not mark the session bad")
	}

	c = &conn{}
	c.setTxnStatus([]byte{proto.TxnIdle})
	if c.bad || c.txnStatus != proto.TxnIdle {
		t.Errorf("idle status = %q, bad = %v; want idle and usable", c.txnStatus, c.bad)
	}
}

func TestPrepareRejectsAnUnexpectedMessage(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		s.expectType(proto.MsgParse)
		s.expectType(proto.MsgDescribe)
		s.expectType(proto.MsgSync)
		s.sendBindComplete()
	})

	db := openTestDB(t, testDSN(server, ""))
	defer func() { _ = db.Close() }()
	ctx := testContext(t)
	if _, err := db.PrepareContext(ctx, "SELECT 1"); err == nil {
		t.Fatal("Prepare accepted a BindComplete")
	} else if !strings.Contains(err.Error(), "unexpected message type") {
		t.Fatalf("Prepare error = %v, want an unexpected-message message", err)
	}
	if idle := db.Stats().Idle; idle != 0 {
		t.Errorf("idle connections = %d, want 0 after a protocol failure", idle)
	}
}

func TestPrepareRejectsATruncatedParameterDescription(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		s.expectType(proto.MsgParse)
		s.expectType(proto.MsgDescribe)
		s.expectType(proto.MsgSync)
		s.sendParseComplete()
		m := proto.NewMessageWriter(proto.MsgParameterDescription)
		m.Int16(2)
		m.Int32(23)
		s.writeRaw(m.Finish())
	})

	db := openTestDB(t, testDSN(server, ""))
	defer func() { _ = db.Close() }()
	ctx := testContext(t)
	if _, err := db.PrepareContext(ctx, "SELECT $1::int4, $2::int4"); err == nil {
		t.Fatal("Prepare accepted a truncated ParameterDescription")
	} else if !strings.Contains(err.Error(), "malformed") {
		t.Fatalf("Prepare error = %v, want a malformed-message error", err)
	}
	if idle := db.Stats().Idle; idle != 0 {
		t.Errorf("idle connections = %d, want 0 after a protocol failure", idle)
	}
}

func TestStatementCloseReportsAServerError(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		s.expectType(proto.MsgParse)
		s.expectType(proto.MsgDescribe)
		s.expectType(proto.MsgSync)
		s.sendParseComplete()
		s.sendParameterDescription()
		s.sendNoData()
		s.sendReady(proto.TxnIdle)

		s.expectType(proto.MsgClose)
		s.expectType(proto.MsgSync)
		s.sendError("26000", "prepared statement does not exist")
		s.sendReady(proto.TxnIdle)
		s.expectPing()
		s.expectType(proto.MsgTerminate)
	})

	db := openTestDB(t, testDSN(server, ""))
	defer func() { _ = db.Close() }()
	ctx := testContext(t)
	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()
	if err := pinned.Raw(func(driverConn any) error {
		stmt, err := driverConn.(*conn).PrepareContext(ctx, "SELECT 1")
		if err != nil {
			return err
		}
		if err := stmt.Close(); err == nil {
			t.Fatal("Close hid the server error")
		} else if !strings.Contains(err.Error(), "prepared statement does not exist") {
			return err
		}
		return nil
	}); err != nil {
		t.Fatalf("Raw: %v", err)
	}
	if err := pinned.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("PingContext: %v", err)
	}
}

func TestStatementCloseRejectsAnUnexpectedMessage(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		s.expectType(proto.MsgParse)
		s.expectType(proto.MsgDescribe)
		s.expectType(proto.MsgSync)
		s.sendParseComplete()
		s.sendParameterDescription()
		s.sendNoData()
		s.sendReady(proto.TxnIdle)

		s.expectType(proto.MsgClose)
		s.expectType(proto.MsgSync)
		s.sendBindComplete()
	})

	db := openTestDB(t, testDSN(server, ""))
	defer func() { _ = db.Close() }()
	ctx := testContext(t)
	pinned, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer func() { _ = pinned.Close() }()
	if err := pinned.Raw(func(driverConn any) error {
		stmt, err := driverConn.(*conn).PrepareContext(ctx, "SELECT 1")
		if err != nil {
			return err
		}
		if err := stmt.Close(); err == nil {
			t.Fatal("Close accepted a BindComplete")
		} else if !strings.Contains(err.Error(), "unexpected message type") {
			return err
		}
		return nil
	}); err != nil {
		t.Fatalf("Raw: %v", err)
	}
}

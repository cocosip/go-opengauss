package opengauss

import (
	"database/sql/driver"
	"strings"
	"testing"

	"github.com/cocosip/go-opengauss/internal/proto"
)

func TestDriverOpenAndConnectorDriver(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		s.expectType(proto.MsgTerminate)
	})
	d := &Driver{}
	raw, err := d.Open(testDSN(server, ""))
	if err != nil {
		t.Fatalf("Driver.Open: %v", err)
	}
	defer func() { _ = raw.Close() }()
	if _, ok := raw.(*conn); !ok {
		t.Fatalf("Driver.Open returned %T, want *conn", raw)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("raw.Close: %v", err)
	}

	connector, err := NewConnector(testDSN(server, ""))
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	if _, ok := connector.Driver().(*Driver); !ok {
		t.Errorf("Connector.Driver returned %T, want *Driver", connector.Driver())
	}

	if _, err := d.Open("host=localhost user=alice sslmode=bogus"); err == nil ||
		!strings.Contains(err.Error(), "unsupported sslmode") {
		t.Errorf("Driver.Open with an invalid DSN error = %v, want a configuration error", err)
	}
}

func TestLegacyConnBeginPrepareAndStatementMethods(t *testing.T) {
	const updateSQL = "UPDATE t SET c = $1"
	const selectSQL = "SELECT c FROM t WHERE c = $1"
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		if query := s.expectSimpleQuery(); query != "BEGIN" {
			s.fail("begin query = %q, want BEGIN", query)
		}
		s.sendCommandComplete("BEGIN")
		s.sendReady(proto.TxnInTransaction)

		if query := s.expectSimpleQuery(); query != "ROLLBACK" {
			s.fail("rollback query = %q, want ROLLBACK", query)
		}
		s.sendCommandComplete("ROLLBACK")
		s.sendReady(proto.TxnIdle)

		updateName := prepareStatement(t, s, updateSQL, 23)
		statement, args := s.expectBindExecute()
		if statement != updateName {
			s.fail("bind target = %q, want %q", statement, updateName)
		}
		if len(args) != 1 || args[0].text != "7" {
			s.fail("update args = %+v", args)
		}
		s.sendBindComplete()
		s.sendNoData()
		s.sendCommandComplete("UPDATE 1")
		s.sendReady(proto.TxnIdle)
		closeStatement(s, updateName)

		selectName := prepareStatement(t, s, selectSQL, 23)
		statement, args = s.expectBindExecute()
		if statement != selectName {
			s.fail("bind target = %q, want %q", statement, selectName)
		}
		if len(args) != 1 || args[0].text != "7" {
			s.fail("select args = %+v", args)
		}
		s.sendBindComplete()
		s.sendRowDescription(fakeColumn{name: "c", oid: 23})
		s.sendDataRow("42")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
		closeStatement(s, selectName)

		s.expectType(proto.MsgTerminate)
	})

	connector, err := NewConnector(testDSN(server, ""))
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	raw, err := connector.Connect(testContext(t))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = raw.Close() }()
	physical, ok := raw.(*conn)
	if !ok {
		t.Fatalf("Connect returned %T, want *conn", raw)
	}

	tx, err := physical.Begin()
	if err != nil {
		t.Fatalf("conn.Begin: %v", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("tx.Rollback: %v", err)
	}

	prepared, err := physical.Prepare(updateSQL)
	if err != nil {
		t.Fatalf("conn.Prepare(update): %v", err)
	}
	//nolint:staticcheck // exercise the legacy driver.Stmt contract directly.
	result, err := prepared.Exec([]driver.Value{int64(7)})
	if err != nil {
		t.Fatalf("stmt.Exec: %v", err)
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		t.Errorf("RowsAffected = %d, %v; want 1", affected, err)
	}
	if err := prepared.Close(); err != nil {
		t.Fatalf("update statement Close: %v", err)
	}

	prepared, err = physical.Prepare(selectSQL)
	if err != nil {
		t.Fatalf("conn.Prepare(select): %v", err)
	}
	//nolint:staticcheck // exercise the legacy driver.Stmt contract directly.
	rows, err := prepared.Query([]driver.Value{int64(7)})
	if err != nil {
		t.Fatalf("stmt.Query: %v", err)
	}
	dest := make([]driver.Value, 1)
	if err := rows.Next(dest); err != nil {
		t.Fatalf("rows.Next: %v", err)
	}
	if got, ok := dest[0].(int64); !ok || got != 42 {
		t.Errorf("row value = %#v, want int64(42)", dest[0])
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("rows.Close: %v", err)
	}
	if err := prepared.Close(); err != nil {
		t.Fatalf("select statement Close: %v", err)
	}
}

func TestLegacyCopyStatementMethodsReject(t *testing.T) {
	statement := &copyStmt{}
	if _, err := statement.Query(nil); err == nil || !strings.Contains(err.Error(), "returns no rows") {
		t.Errorf("copyStmt.Query error = %v, want a no-rows refusal", err)
	}
	statement.closed = true
	if _, err := statement.Exec(nil); err == nil || !strings.Contains(err.Error(), "already closed") {
		t.Errorf("copyStmt.Exec on a closed statement error = %v, want an already-closed error", err)
	}
}

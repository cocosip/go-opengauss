package opengauss

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/cocosip/go-opengauss/internal/oid"
	"github.com/cocosip/go-opengauss/internal/proto"
)

func TestLogicalChangesQuery(t *testing.T) {
	tests := []struct {
		function string
		limit    int
		want     string
	}{
		{logicalGetChanges, 0, "SELECT location, xid, data FROM pg_logical_slot_get_changes($1, NULL, NULL)"},
		{logicalGetChanges, 25, "SELECT location, xid, data FROM pg_logical_slot_get_changes($1, NULL, $2::integer)"},
		{logicalPeekChanges, -1, "SELECT location, xid, data FROM pg_logical_slot_peek_changes($1, NULL, NULL)"},
		{logicalPeekChanges, 5, "SELECT location, xid, data FROM pg_logical_slot_peek_changes($1, NULL, $2::integer)"},
	}
	for _, tc := range tests {
		if got := logicalChangesQuery(tc.function, tc.limit); got != tc.want {
			t.Errorf("logicalChangesQuery(%q, %d) = %q, want %q", tc.function, tc.limit, got, tc.want)
		}
	}
}

func TestLogicalDecodingHelpersRejectMissingArguments(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("opengauss", "host=127.0.0.1 user=alice dbname=app sslmode=disable")
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	if err := CreateLogicalSlot(ctx, nil, "slot", "mppdb_decoding"); err == nil || !strings.Contains(err.Error(), "database handle") {
		t.Errorf("CreateLogicalSlot(nil db) = %v", err)
	}
	if err := CreateLogicalSlot(ctx, db, "", "mppdb_decoding"); err == nil || !strings.Contains(err.Error(), "slot name is empty") {
		t.Errorf("CreateLogicalSlot(empty slot) = %v", err)
	}
	if err := CreateLogicalSlot(ctx, db, "slot", ""); err == nil || !strings.Contains(err.Error(), "output plugin is empty") {
		t.Errorf("CreateLogicalSlot(empty plugin) = %v", err)
	}
	if err := DropLogicalSlot(ctx, nil, "slot"); err == nil || !strings.Contains(err.Error(), "database handle") {
		t.Errorf("DropLogicalSlot(nil db) = %v", err)
	}
	if err := DropLogicalSlot(ctx, db, ""); err == nil || !strings.Contains(err.Error(), "slot name is empty") {
		t.Errorf("DropLogicalSlot(empty slot) = %v", err)
	}
	if _, err := ReadLogicalChanges(ctx, nil, "slot", 0); err == nil || !strings.Contains(err.Error(), "database handle") {
		t.Errorf("ReadLogicalChanges(nil db) = %v", err)
	}
	if _, err := ReadLogicalChanges(ctx, db, "", 0); err == nil || !strings.Contains(err.Error(), "slot name is empty") {
		t.Errorf("ReadLogicalChanges(empty slot) = %v", err)
	}
	if _, err := PeekLogicalChanges(ctx, nil, "slot", 0); err == nil || !strings.Contains(err.Error(), "database handle") {
		t.Errorf("PeekLogicalChanges(nil db) = %v", err)
	}
	if _, err := PeekLogicalChanges(ctx, db, "", 0); err == nil || !strings.Contains(err.Error(), "slot name is empty") {
		t.Errorf("PeekLogicalChanges(empty slot) = %v", err)
	}
}

func TestLogicalDecodingHelpersCreateAndDropSlot(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		query, args := s.expectExtended()
		if query != "SELECT pg_create_logical_replication_slot($1, $2)" {
			s.fail("create query = %q", query)
		}
		if len(args) != 2 || args[0].text != "live_slot" || args[1].text != "mppdb_decoding" {
			s.fail("create args = %+v", args)
		}
		s.sendParseComplete()
		s.sendBindComplete()
		s.sendRowDescription(fakeColumn{name: "pg_create_logical_replication_slot", oid: oid.Text})
		s.sendDataRow("live_slot")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)

		query, args = s.expectExtended()
		if query != "SELECT pg_drop_replication_slot($1)" {
			s.fail("drop query = %q", query)
		}
		if len(args) != 1 || args[0].text != "live_slot" {
			s.fail("drop args = %+v", args)
		}
		s.sendParseComplete()
		s.sendBindComplete()
		s.sendRowDescription(fakeColumn{name: "pg_drop_replication_slot", oid: oid.Text})
		s.sendDataRow("")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)

		s.expectType(proto.MsgTerminate)
	})

	db := openTestDB(t, testDSN(server, ""))
	ctx := testContext(t)
	if err := CreateLogicalSlot(ctx, db, "live_slot", "mppdb_decoding"); err != nil {
		t.Fatalf("CreateLogicalSlot: %v", err)
	}
	if err := DropLogicalSlot(ctx, db, "live_slot"); err != nil {
		t.Fatalf("DropLogicalSlot: %v", err)
	}
}

func TestLogicalDecodingHelpersReadAndPeek(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)

		query, args := s.expectExtended()
		if query != "SELECT location, xid, data FROM pg_logical_slot_peek_changes($1, NULL, NULL)" {
			s.fail("peek query = %q", query)
		}
		if len(args) != 1 || args[0].text != "live_slot" {
			s.fail("peek args = %+v", args)
		}
		s.sendParseComplete()
		s.sendBindComplete()
		s.sendRowDescription(
			fakeColumn{name: "location", oid: oid.Text},
			fakeColumn{name: "xid", oid: oid.Int8},
			fakeColumn{name: "data", oid: oid.Text},
		)
		s.sendDataRow("0/16B3748", "123", "BEGIN")
		s.sendDataRow("0/16B37A0", "123", `{"table":"t"}`)
		s.sendCommandComplete("SELECT 2")
		s.sendReady(proto.TxnIdle)

		query, args = s.expectExtended()
		if query != "SELECT location, xid, data FROM pg_logical_slot_get_changes($1, NULL, $2::integer)" {
			s.fail("get query = %q", query)
		}
		if len(args) != 2 || args[0].text != "live_slot" || args[1].text != "5" {
			s.fail("get args = %+v", args)
		}
		s.sendParseComplete()
		s.sendBindComplete()
		s.sendRowDescription(
			fakeColumn{name: "location", oid: oid.Text},
			fakeColumn{name: "xid", oid: oid.Int8},
			fakeColumn{name: "data", oid: oid.Text},
		)
		s.sendDataRow("0/16B3800", "124", "COMMIT")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)

		query, args = s.expectExtended()
		if query != "SELECT location, xid, data FROM pg_logical_slot_get_changes($1, NULL, NULL)" {
			s.fail("unlimited get query = %q", query)
		}
		if len(args) != 1 || args[0].text != "live_slot" {
			s.fail("unlimited get args = %+v", args)
		}
		s.sendParseComplete()
		s.sendBindComplete()
		s.sendRowDescription(
			fakeColumn{name: "location", oid: oid.Text},
			fakeColumn{name: "xid", oid: oid.Int8},
			fakeColumn{name: "data", oid: oid.Text},
		)
		s.sendCommandComplete("SELECT 0")
		s.sendReady(proto.TxnIdle)

		s.expectType(proto.MsgTerminate)
	})

	db := openTestDB(t, testDSN(server, ""))
	ctx := testContext(t)

	peeked, err := PeekLogicalChanges(ctx, db, "live_slot", 0)
	if err != nil {
		t.Fatalf("PeekLogicalChanges: %v", err)
	}
	wantPeek := []LogicalChange{
		{Location: "0/16B3748", Xid: 123, Data: "BEGIN"},
		{Location: "0/16B37A0", Xid: 123, Data: `{"table":"t"}`},
	}
	if len(peeked) != len(wantPeek) {
		t.Fatalf("peeked %d changes, want %d", len(peeked), len(wantPeek))
	}
	for i := range wantPeek {
		if peeked[i] != wantPeek[i] {
			t.Errorf("peeked[%d] = %+v, want %+v", i, peeked[i], wantPeek[i])
		}
	}

	consumed, err := ReadLogicalChanges(ctx, db, "live_slot", 5)
	if err != nil {
		t.Fatalf("ReadLogicalChanges: %v", err)
	}
	if len(consumed) != 1 || consumed[0].Data != "COMMIT" || consumed[0].Xid != 124 {
		t.Errorf("consumed = %+v, want one COMMIT row with xid 124", consumed)
	}

	empty, err := ReadLogicalChanges(ctx, db, "live_slot", -1)
	if err != nil {
		t.Fatalf("ReadLogicalChanges without a limit: %v", err)
	}
	if len(empty) != 0 {
		t.Errorf("unlimited ReadLogicalChanges returned %d rows, want 0", len(empty))
	}
}

func TestLogicalDecodingHelpersWrapServerErrors(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		_, _ = s.expectExtended()
		s.sendError("42501", "must be system admin to use replication slots")
		s.sendReady(proto.TxnIdle)
		s.expectType(proto.MsgTerminate)
	})
	db := openTestDB(t, testDSN(server, ""))
	ctx := testContext(t)

	err := CreateLogicalSlot(ctx, db, "denied_slot", "mppdb_decoding")
	if err == nil {
		t.Fatal("CreateLogicalSlot succeeded on a denied slot")
	}
	var serverErr *Error
	if !errors.As(err, &serverErr) || serverErr.Code != "42501" {
		t.Errorf("CreateLogicalSlot error = %v, want SQLSTATE 42501", err)
	}
	if !strings.Contains(err.Error(), `create logical slot "denied_slot"`) {
		t.Errorf("CreateLogicalSlot error = %v, want the slot context", err)
	}
}

func TestLogicalDecodingHelpersWrapReadAndScanErrors(t *testing.T) {
	t.Run("read error", func(t *testing.T) {
		server := newFakeServer(t, func(s *fakeSession) {
			s.completeStartup(nil)
			_, _ = s.expectExtended()
			s.sendError("55000", "replication slot does not exist")
			s.sendReady(proto.TxnIdle)
			s.expectType(proto.MsgTerminate)
		})
		db := openTestDB(t, testDSN(server, ""))
		_, err := ReadLogicalChanges(testContext(t), db, "missing_slot", 0)
		if err == nil || !strings.Contains(err.Error(), "read logical slot") {
			t.Fatalf("ReadLogicalChanges error = %v", err)
		}
		var serverErr *Error
		if !errors.As(err, &serverErr) || serverErr.Code != "55000" {
			t.Errorf("ReadLogicalChanges error = %v, want SQLSTATE 55000", err)
		}
	})

	t.Run("scan error", func(t *testing.T) {
		server := newFakeServer(t, func(s *fakeSession) {
			s.completeStartup(nil)
			_, _ = s.expectExtended()
			s.sendParseComplete()
			s.sendBindComplete()
			s.sendRowDescription(
				fakeColumn{name: "location", oid: oid.Text},
				fakeColumn{name: "xid", oid: oid.Int8},
				fakeColumn{name: "data", oid: oid.Text},
			)
			s.sendDataRow("0/16B3748", "not-a-number", "BEGIN")
			s.sendCommandComplete("SELECT 1")
			s.sendReady(proto.TxnIdle)
			s.expectType(proto.MsgTerminate)
		})
		db := openTestDB(t, testDSN(server, ""))
		_, err := PeekLogicalChanges(testContext(t), db, "bad_row_slot", 0)
		if err == nil || !strings.Contains(err.Error(), "scan logical slot") {
			t.Fatalf("PeekLogicalChanges error = %v", err)
		}
	})

	t.Run("rows error", func(t *testing.T) {
		server := newFakeServer(t, func(s *fakeSession) {
			s.completeStartup(nil)
			_, _ = s.expectExtended()
			s.sendParseComplete()
			s.sendBindComplete()
			s.sendRowDescription(
				fakeColumn{name: "location", oid: oid.Text},
				fakeColumn{name: "xid", oid: oid.Int8},
				fakeColumn{name: "data", oid: oid.Text},
			)
			s.sendDataRow("0/16B3748", "123", "BEGIN")
			s.sendError("57014", "canceling statement due to user request")
			s.sendReady(proto.TxnIdle)
			s.expectType(proto.MsgTerminate)
		})
		db := openTestDB(t, testDSN(server, ""))
		_, err := ReadLogicalChanges(testContext(t), db, "canceled_slot", 0)
		if err == nil || !strings.Contains(err.Error(), "read logical slot") {
			t.Fatalf("ReadLogicalChanges error = %v", err)
		}
		var serverErr *Error
		if !errors.As(err, &serverErr) || serverErr.Code != "57014" {
			t.Errorf("ReadLogicalChanges error = %v, want SQLSTATE 57014", err)
		}
	})
}

package opengauss

import (
	"database/sql"
	"testing"
	"time"

	"github.com/cocosip/go-opengauss/internal/oid"
	"github.com/cocosip/go-opengauss/internal/proto"
)

func TestConnectionNoticeHandler(t *testing.T) {
	notices := make(chan *Error, 2)
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		if got := s.expectSimpleQuery(); got != "SELECT 1" {
			s.fail("query = %q, want SELECT 1", got)
			return
		}
		s.sendNotice("hello notice")
		s.sendRowDescription(fakeColumn{name: "v", oid: oid.Int4})
		s.sendDataRow("1")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
		s.expectType(proto.MsgTerminate)
	})

	cfg, err := ParseDSN(testDSN(server, ""))
	if err != nil {
		t.Fatalf("ParseDSN: %v", err)
	}
	cfg.NoticeHandler = func(notice *Error) { notices <- notice }
	connector, err := NewConnectorFromConfig(*cfg)
	if err != nil {
		t.Fatalf("NewConnectorFromConfig: %v", err)
	}
	db := sql.OpenDB(connector)
	defer func() { _ = db.Close() }()

	var value int
	if err := db.QueryRowContext(testContext(t), "SELECT 1").Scan(&value); err != nil {
		t.Fatalf("QueryRowContext: %v", err)
	}
	if value != 1 {
		t.Fatalf("value = %d, want 1", value)
	}
	for _, want := range []string{"intervening notice must be consumed", "hello notice"} {
		select {
		case notice := <-notices:
			if notice.Severity != "NOTICE" || notice.Message != want {
				t.Fatalf("notice = %+v, want NOTICE/%s", notice, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("the notice handler did not receive %q", want)
		}
	}
}

func TestConnectionWithoutNoticeHandlerStillConsumesNotices(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		if got := s.expectSimpleQuery(); got != "SELECT 1" {
			s.fail("query = %q, want SELECT 1", got)
			return
		}
		s.sendNotice("discarded notice")
		s.sendRowDescription(fakeColumn{name: "v", oid: oid.Int4})
		s.sendDataRow("1")
		s.sendCommandComplete("SELECT 1")
		s.sendReady(proto.TxnIdle)
		s.expectType(proto.MsgTerminate)
	})

	db := openTestDB(t, testDSN(server, ""))
	var value int
	if err := db.QueryRowContext(testContext(t), "SELECT 1").Scan(&value); err != nil {
		t.Fatalf("QueryRowContext: %v", err)
	}
	if value != 1 {
		t.Fatalf("value = %d, want 1", value)
	}
}

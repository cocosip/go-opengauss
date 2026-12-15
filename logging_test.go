package opengauss

import (
	"bytes"
	"database/sql"
	"log/slog"
	"strings"
	"testing"

	"github.com/cocosip/go-opengauss/internal/oid"
	"github.com/cocosip/go-opengauss/internal/proto"
)

func TestLoggerRecordsLifecycleWithoutSecrets(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		if got := s.expectSimpleQuery(); got != "SELECT 1" {
			s.fail("query = %q, want SELECT 1", got)
			return
		}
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
	var logs bytes.Buffer
	cfg.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	connector, err := NewConnectorFromConfig(*cfg)
	if err != nil {
		t.Fatalf("NewConnectorFromConfig: %v", err)
	}
	db := sql.OpenDB(connector)
	ctx := testContext(t)
	var value int
	if err := db.QueryRowContext(ctx, "SELECT 1").Scan(&value); err != nil {
		t.Fatalf("QueryRowContext: %v", err)
	}
	if value != 1 {
		t.Fatalf("value = %d, want 1", value)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	output := logs.String()
	for _, want := range []string{"connected", "query started", "query ready", "connection closed"} {
		if !strings.Contains(output, want) {
			t.Errorf("logs do not contain %q:\n%s", want, output)
		}
	}
	if strings.Contains(output, testPassword) {
		t.Fatalf("logs contain the password:\n%s", output)
	}
	if strings.Contains(output, "SELECT 1") {
		t.Fatalf("logs contain SQL text:\n%s", output)
	}
}

func TestLoggerLevelFiltersDebug(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		if got := s.expectSimpleQuery(); got != "SELECT 1" {
			s.fail("query = %q, want SELECT 1", got)
			return
		}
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
	var logs bytes.Buffer
	cfg.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelError}))
	connector, err := NewConnectorFromConfig(*cfg)
	if err != nil {
		t.Fatalf("NewConnectorFromConfig: %v", err)
	}
	db := sql.OpenDB(connector)
	var value int
	if err := db.QueryRowContext(testContext(t), "SELECT 1").Scan(&value); err != nil {
		t.Fatalf("QueryRowContext: %v", err)
	}
	_ = db.Close()
	if got := logs.String(); got != "" {
		t.Fatalf("LevelError logger output = %q, want empty", got)
	}
}

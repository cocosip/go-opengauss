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

func TestLoggerConnectionFailureOmitsPassword(t *testing.T) {
	server := newFakeServer(t, func(_ *fakeSession) {
		// Return immediately: closing the socket makes startup fail before a
		// session exists, which exercises the connection-level warning log.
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
	defer func() { _ = db.Close() }()
	if err := db.PingContext(testContext(t)); err == nil {
		t.Fatal("PingContext succeeded against a peer that closed the connection")
	}

	output := logs.String()
	for _, want := range []string{"connection attempt failed", "target=127.0.0.1:", "database=app"} {
		if !strings.Contains(output, want) {
			t.Errorf("logs do not contain %q:\n%s", want, output)
		}
	}
	if strings.Contains(output, testPassword) {
		t.Errorf("logs contain the password:\n%s", output)
	}
}

func TestLoggerServerErrorIncludesSQLStateWithoutSQLText(t *testing.T) {
	const statement = "SELECT secret_column FROM private_table"
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		if got := s.expectSimpleQuery(); got != statement {
			s.fail("query = %q, want %q", got, statement)
			return
		}
		s.sendError("42501", "permission denied")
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
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(testContext(t), statement); err == nil {
		t.Fatal("ExecContext succeeded on a denied statement")
	}

	output := logs.String()
	for _, want := range []string{"exec failed", "sql_state=42501", "permission denied"} {
		if !strings.Contains(output, want) {
			t.Errorf("logs do not contain %q:\n%s", want, output)
		}
	}
	if strings.Contains(output, "secret_column") || strings.Contains(output, testPassword) {
		t.Errorf("logs contain SQL text or the password:\n%s", output)
	}
}

func TestLoggerRecordsPrepareEvents(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		name := prepareStatement(t, s, "SELECT 1")
		closeStatement(s, name)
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
	defer func() { _ = db.Close() }()
	statement, err := db.PrepareContext(testContext(t), "SELECT 1")
	if err != nil {
		t.Fatalf("PrepareContext: %v", err)
	}
	if err := statement.Close(); err != nil {
		t.Fatalf("statement.Close: %v", err)
	}
	output := logs.String()
	for _, want := range []string{"prepare started", "prepare completed", "stage=prepare"} {
		if !strings.Contains(output, want) {
			t.Errorf("logs do not contain %q:\n%s", want, output)
		}
	}
}

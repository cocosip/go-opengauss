package opengauss

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cocosip/go-opengauss/internal/proto"
)

func TestCompatibilityModeFromDSN(t *testing.T) {
	clearPGEnvironment(t)
	tests := []struct {
		dsn  string
		want CompatibilityMode
	}{
		{"host=db user=alice", CompatibilityModeAuto},
		{"host=db user=alice compatibilityMode=auto", CompatibilityModeAuto},
		{"host=db user=alice compatibilityMode=A", CompatibilityModeA},
		{"host=db user=alice compatibilityMode=b", CompatibilityModeB},
		{"host=db user=alice compatibilityMode=c", CompatibilityModeC},
		{"host=db user=alice compatibilityMode=pg", CompatibilityModePG},
		{"host=db user=alice compatibilityMode=D", CompatibilityModeD},
		{"host=db user=alice compatibility_mode=B", CompatibilityModeB},
		{"postgres://alice@db/app?compatibilityMode=B", CompatibilityModeB},
		{"opengauss://alice@db/app?compatibility_mode=a", CompatibilityModeA},
	}
	for _, tc := range tests {
		cfg, err := ParseDSN(tc.dsn)
		if err != nil {
			t.Errorf("ParseDSN(%q): %v", tc.dsn, err)
			continue
		}
		if cfg.CompatibilityMode != tc.want {
			t.Errorf("ParseDSN(%q).CompatibilityMode = %q, want %q", tc.dsn, cfg.CompatibilityMode, tc.want)
		}
		for key := range cfg.RuntimeParams {
			if isCompatibilityModeParam(key) {
				t.Errorf("ParseDSN(%q) kept %q as a runtime parameter", tc.dsn, key)
			}
		}
	}
}

func TestCompatibilityModeConfigCanonicalizesAndDefaults(t *testing.T) {
	connector, err := NewConnectorFromConfig(Config{User: "alice", CompatibilityMode: "b"})
	if err != nil {
		t.Fatalf("NewConnectorFromConfig: %v", err)
	}
	if got := connector.config.CompatibilityMode; got != CompatibilityModeB {
		t.Errorf("CompatibilityMode = %q, want %q", got, CompatibilityModeB)
	}

	connector, err = NewConnectorFromConfig(Config{User: "alice", CompatibilityMode: "auto"})
	if err != nil {
		t.Fatalf("NewConnectorFromConfig(auto): %v", err)
	}
	if got := connector.config.CompatibilityMode; got != CompatibilityModeAuto {
		t.Errorf("CompatibilityMode = %q, want %q", got, CompatibilityModeAuto)
	}

	connector, err = NewConnectorFromConfig(Config{User: "alice"})
	if err != nil {
		t.Fatalf("NewConnectorFromConfig(default): %v", err)
	}
	if got := connector.config.CompatibilityMode; got != CompatibilityModeAuto {
		t.Errorf("default CompatibilityMode = %q, want %q", got, CompatibilityModeAuto)
	}
}

func TestCompatibilityModeRejectsInvalidAndConflictingDeclarations(t *testing.T) {
	clearPGEnvironment(t)
	tests := []struct {
		name string
		run  func() error
		want string
	}{
		{
			name: "unknown keyword value",
			run: func() error {
				_, err := ParseDSN("host=db user=alice compatibilityMode=oracle")
				return err
			},
			want: "compatibilityMode",
		},
		{
			name: "empty keyword value",
			run: func() error {
				_, err := ParseDSN("host=db user=alice compatibilityMode=")
				return err
			},
			want: "compatibilityMode",
		},
		{
			name: "unknown underscore value",
			run: func() error {
				_, err := ParseDSN("host=db user=alice compatibility_mode=mysql")
				return err
			},
			want: "compatibilityMode",
		},
		{
			name: "unknown URL value",
			run: func() error {
				_, err := ParseDSN("postgres://alice@db/app?compatibilityMode=oracle")
				return err
			},
			want: "compatibilityMode",
		},
		{
			name: "conflicting aliases",
			run: func() error {
				_, err := ParseDSN("host=db user=alice compatibilityMode=A compatibility_mode=B")
				return err
			},
			want: "conflicting compatibilityMode",
		},
		{
			name: "unknown programmatic value",
			run: func() error {
				_, err := NewConnectorFromConfig(Config{User: "alice", CompatibilityMode: "oracle"})
				return err
			},
			want: "compatibilityMode",
		},
		{
			name: "runtime parameter declaration",
			run: func() error {
				_, err := NewConnectorFromConfig(Config{
					User:          "alice",
					RuntimeParams: map[string]string{"compatibilityMode": "B"},
				})
				return err
			},
			want: "already set by the driver",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run()
			if err == nil {
				t.Fatal("invalid compatibilityMode was accepted")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err, tc.want)
			}
		})
	}
}

func TestCompatibilityModeIsNotSentInStartupPacket(t *testing.T) {
	var startup map[string]string
	server := newFakeServer(t, func(s *fakeSession) {
		s.compat = "B"
		s.completeStartup(func(params map[string]string) {
			startup = params
		})
		s.expectCompatibilityProbe()
		s.expectType(proto.MsgTerminate)
	})

	connector, err := NewConnector(testDSN(server, "compatibilityMode=B"))
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	physical, err := connector.Connect(ctx)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := physical.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if startup == nil {
		t.Fatal("the server received no startup parameters")
	}
	for key := range startup {
		if strings.EqualFold(key, "compatibilityMode") || strings.EqualFold(key, "compatibility_mode") {
			t.Errorf("startup packet carried driver-only parameter %q", key)
		}
	}
}

func TestCompatibilityModeAutoProbesOncePerConnection(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.compat = "B"
		s.completeStartup(nil)
		s.expectCompatibilityProbe()
		s.expectType(proto.MsgTerminate)
	})
	connector, err := NewConnector(testDSN(server, "compatibilityMode=auto"))
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	ctx := testContext(t)
	physical, err := connector.Connect(ctx)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = physical.Close() }()
	c := physical.(*conn)
	for i := 0; i < 2; i++ {
		mode, err := c.compatibilityMode(ctx)
		if err != nil {
			t.Fatalf("compatibilityMode call %d: %v", i+1, err)
		}
		if mode != string(CompatibilityModeB) {
			t.Fatalf("mode = %q, want B", mode)
		}
	}
	if err := physical.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestCompatibilityModeExplicitDeclarationMatchesServer(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.compat = "B"
		s.completeStartup(nil)
		s.expectCompatibilityProbe()
		s.expectType(proto.MsgTerminate)
	})
	connector, err := NewConnector(testDSN(server, "compatibilityMode=b"))
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	ctx := testContext(t)
	physical, err := connector.Connect(ctx)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = physical.Close() }()
	mode, err := physical.(*conn).compatibilityMode(ctx)
	if err != nil {
		t.Fatalf("compatibilityMode: %v", err)
	}
	if mode != string(CompatibilityModeB) {
		t.Fatalf("mode = %q, want B", mode)
	}
	if err := physical.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestCompatibilityModeExplicitDeclarationRejectsServerMismatch(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.compat = "B"
		s.completeStartup(nil)
		s.expectCompatibilityProbe()
		s.expectType(proto.MsgTerminate)
	})
	connector, err := NewConnector(testDSN(server, "compatibilityMode=A"))
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	ctx := testContext(t)
	physical, err := connector.Connect(ctx)
	if err == nil {
		_ = physical.Close()
		t.Fatal("Connect accepted a server mode that conflicts with compatibilityMode")
	}
	var serverErr *Error
	if errors.As(err, &serverErr) {
		t.Fatalf("error = %v, want a local compatibility error, not a server SQL error", err)
	}
	for _, want := range []string{"compatibilityMode", "A", "sql_compatibility", "B"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want substring %q", err, want)
		}
	}
}

func TestCompatibilityModeRejectsUnknownServerReport(t *testing.T) {
	for _, report := range []string{"M", "auto"} {
		t.Run(report, func(t *testing.T) {
			server := newFakeServer(t, func(s *fakeSession) {
				s.compat = report
				s.completeStartup(nil)
				s.expectCompatibilityProbe()
				s.expectType(proto.MsgTerminate)
			})
			connector, err := NewConnector(testDSN(server, ""))
			if err != nil {
				t.Fatalf("NewConnector: %v", err)
			}
			ctx := testContext(t)
			physical, err := connector.Connect(ctx)
			if err != nil {
				t.Fatalf("Connect: %v", err)
			}
			defer func() { _ = physical.Close() }()
			_, err = physical.(*conn).compatibilityMode(ctx)
			if err == nil {
				t.Fatalf("server sql_compatibility %q was accepted", report)
			}
			if !strings.Contains(err.Error(), "SHOW sql_compatibility") || !strings.Contains(err.Error(), report) {
				t.Errorf("error = %q, want the query and report %q", err, report)
			}
			if err := physical.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
		})
	}
}

func TestConnectorRejectsConflictingObservedCompatibilityModes(t *testing.T) {
	var connections atomic.Int32
	server := newFakeServer(t, func(s *fakeSession) {
		if connections.Add(1) == 1 {
			s.compat = "A"
		} else {
			s.compat = "B"
		}
		s.completeStartup(nil)
		s.expectCompatibilityProbe()
		s.expectType(proto.MsgTerminate)
	})
	connector, err := NewConnector(testDSN(server, "compatibilityMode=auto"))
	if err != nil {
		t.Fatalf("NewConnector: %v", err)
	}
	ctx := testContext(t)
	first, err := connector.Connect(ctx)
	if err != nil {
		t.Fatalf("first Connect: %v", err)
	}
	defer func() { _ = first.Close() }()
	if mode, err := first.(*conn).compatibilityMode(ctx); err != nil || mode != string(CompatibilityModeA) {
		t.Fatalf("first compatibilityMode = %q, %v; want A", mode, err)
	}
	second, err := connector.Connect(ctx)
	if err != nil {
		_ = first.Close()
		t.Fatalf("second Connect: %v", err)
	}
	defer func() { _ = second.Close() }()
	_, err = second.(*conn).compatibilityMode(ctx)
	if err == nil {
		t.Fatal("a connector accepted two different server compatibility modes")
	}
	for _, want := range []string{"compatibilityMode", "sql_compatibility", "A", "B"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want substring %q", err, want)
		}
	}
	if err := second.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
}

func TestConnectorsFromSharedConfigPinIndependently(t *testing.T) {
	newServer := func(mode string) *fakeServer {
		return newFakeServer(t, func(s *fakeSession) {
			s.compat = mode
			s.completeStartup(nil)
			s.expectCompatibilityProbe()
			s.expectType(proto.MsgTerminate)
		})
	}
	serverA, serverB := newServer("A"), newServer("B")
	base, err := ParseDSN(testDSN(serverA, "compatibilityMode=auto"))
	if err != nil {
		t.Fatalf("ParseDSN: %v", err)
	}
	configA := *base
	configB := *base
	configB.Targets = []Target{{Host: "127.0.0.1", Port: serverB.port()}}

	first, err := NewConnectorFromConfig(configA)
	if err != nil {
		t.Fatalf("NewConnectorFromConfig(A): %v", err)
	}
	second, err := NewConnectorFromConfig(configB)
	if err != nil {
		t.Fatalf("NewConnectorFromConfig(B): %v", err)
	}
	ctx := testContext(t)
	firstPhysical, err := first.Connect(ctx)
	if err != nil {
		t.Fatalf("first Connect: %v", err)
	}
	defer func() { _ = firstPhysical.Close() }()
	if mode, err := firstPhysical.(*conn).compatibilityMode(ctx); err != nil || mode != string(CompatibilityModeA) {
		t.Fatalf("first mode = %q, %v; want A", mode, err)
	}
	secondPhysical, err := second.Connect(ctx)
	if err != nil {
		t.Fatalf("second Connect: %v", err)
	}
	defer func() { _ = secondPhysical.Close() }()
	if mode, err := secondPhysical.(*conn).compatibilityMode(ctx); err != nil || mode != string(CompatibilityModeB) {
		t.Fatalf("second mode = %q, %v; want B", mode, err)
	}
}

func TestListenerUsesExplicitCompatibilityMode(t *testing.T) {
	const channel = "odd name"
	server := newFakeServer(t, func(s *fakeSession) {
		s.compat = "B"
		s.completeStartup(nil)
		s.expectCompatibilityProbe()
		s.expectQuery("LISTEN `odd name`")
		s.expectType(proto.MsgTerminate)
	})

	listener := newTestListener(t, testDSN(server, "compatibilityMode=B"), nil)
	if err := listener.Listen(channel); err != nil {
		t.Fatalf("Listen: %v", err)
	}
}

func TestListenerRejectsServerCompatibilityMismatch(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.compat = "B"
		s.completeStartup(nil)
		s.expectCompatibilityProbe()
		s.expectType(proto.MsgTerminate)
	})

	listener, err := NewListener(testDSN(server, "compatibilityMode=A"), 0, 0)
	if err == nil {
		_ = listener.Close()
		t.Fatal("NewListener accepted a server mode that conflicts with compatibilityMode")
	}
	for _, want := range []string{"compatibilityMode", "A", "sql_compatibility", "B"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want substring %q", err, want)
		}
	}
}

func TestCopyInQuotedNamesDoNotGuessCompatibilityMode(t *testing.T) {
	tests := []struct {
		name       string
		serverMode string
		errorCode  string
		want       []string
	}{
		{
			name:      "probe failure",
			errorCode: "42501",
			want:      []string{"permission denied"},
		},
		{
			name:       "unsupported server mode",
			serverMode: "M",
			want:       []string{"SHOW sql_compatibility", "unsupported compatibility mode", "M"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := newFakeServer(t, func(s *fakeSession) {
				s.completeStartup(nil)

				if query := s.expectSimpleQuery(); query != "BEGIN" {
					s.fail("query = %q, want BEGIN", query)
					return
				}
				s.sendCommandComplete("BEGIN")
				s.sendReady(proto.TxnInTransaction)

				body := s.expectType(proto.MsgQuery)
				r := &proto.ReadBuf{B: body}
				if query := r.String(); r.Err != nil || query != compatibilityQuery {
					s.fail("query = %q, %v; want %s", query, r.Err, compatibilityQuery)
					return
				}
				if tc.serverMode != "" {
					s.compat = tc.serverMode
					s.sendRowDescription(fakeColumn{name: "sql_compatibility", oid: 25})
					s.sendDataRow(tc.serverMode)
					s.sendCommandComplete("SHOW")
					s.sendReady(proto.TxnInTransaction)
				} else {
					s.sendError(tc.errorCode, "permission denied for SHOW sql_compatibility")
					s.sendReady(proto.TxnFailed)
				}

				if query := s.expectSimpleQuery(); query != "ROLLBACK" {
					s.fail("query = %q, want ROLLBACK", query)
					return
				}
				s.sendCommandComplete("ROLLBACK")
				s.sendReady(proto.TxnIdle)
				s.expectType(proto.MsgTerminate)
			})

			db := openTestDB(t, testDSN(server, "compatibilityMode=auto"))
			ctx := testContext(t)
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatalf("BeginTx: %v", err)
			}
			_, err = CopyInWithOptions(tx, "Order", CopyInOptions{}, "select")
			if err == nil {
				_ = tx.Rollback()
				t.Fatal("CopyIn guessed a quoting mode after the probe failed")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want substring %q", err, want)
				}
			}
			if tc.errorCode != "" {
				var serverErr *Error
				if !errors.As(err, &serverErr) || serverErr.SQLState() != tc.errorCode {
					t.Errorf("error = %v, want server SQLSTATE %s", err, tc.errorCode)
				}
			}
			if err := tx.Rollback(); err != nil {
				t.Fatalf("Rollback: %v", err)
			}
			if err := db.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
		})
	}
}

func TestCopyInReusesConnectionCompatibilityCache(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.compat = "B"
		s.completeStartup(nil)
		s.expectCompatibilityProbe()

		if query := s.expectSimpleQuery(); query != "BEGIN" {
			s.fail("query = %q, want BEGIN", query)
			return
		}
		s.sendCommandComplete("BEGIN")
		s.sendReady(proto.TxnInTransaction)

		// CopyIn must reuse the mode validated when this physical connection
		// opened, not issue a second SHOW inside the transaction.
		body := s.expectType(proto.MsgQuery)
		r := &proto.ReadBuf{B: body}
		if query := r.String(); r.Err != nil || query != "ROLLBACK" {
			s.fail("query = %q, %v; want ROLLBACK without another compatibility probe", query, r.Err)
			return
		}
		s.sendCommandComplete("ROLLBACK")
		s.sendReady(proto.TxnIdle)
		s.expectType(proto.MsgTerminate)
	})

	db := openTestDB(t, testDSN(server, "compatibilityMode=B"))
	ctx := testContext(t)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	copyIn, err := CopyInWithOptions(tx, "Order", CopyInOptions{}, "select")
	if err != nil {
		_ = tx.Rollback()
		t.Fatalf("CopyInWithOptions: %v", err)
	}
	if err := copyIn.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("db.Close: %v", err)
	}
}

func TestCopyInAutoModeCachesAfterFirstProbe(t *testing.T) {
	rowsCh := make(chan string, 2)
	server := newFakeServer(t, func(s *fakeSession) {
		s.compat = "B"
		s.completeStartup(nil)

		if query := s.expectSimpleQuery(); query != "BEGIN" {
			s.fail("query = %q, want BEGIN", query)
			return
		}
		s.sendCommandComplete("BEGIN")
		s.sendReady(proto.TxnInTransaction)

		// The first quoted COPY resolves auto mode inside its transaction.
		body := s.expectType(proto.MsgQuery)
		r := &proto.ReadBuf{B: body}
		if query := r.String(); r.Err != nil || query != compatibilityQuery {
			s.fail("query = %q, %v; want %s", query, r.Err, compatibilityQuery)
			return
		}
		s.sendRowDescription(fakeColumn{name: "sql_compatibility", oid: 25})
		s.sendDataRow("B")
		s.sendCommandComplete("SHOW")
		s.sendReady(proto.TxnInTransaction)

		for i := 0; i < 2; i++ {
			// The second stream must reuse the cached mode, so the next
			// message is the COPY itself rather than another SHOW.
			if query := s.expectSimpleQuery(); query != "COPY `Order` (`select`) FROM STDIN" {
				s.fail("copy query %d = %q, want B-mode quoted identifiers", i+1, query)
				return
			}
			s.sendCopyInResponse(0, 1)
			rows := s.readCopyRows()
			if len(rows) != 1 {
				s.fail("copy stream %d returned %d rows, want 1", i+1, len(rows))
				return
			}
			rowsCh <- rows[0]
			s.sendCommandComplete("COPY 1")
			s.sendReady(proto.TxnInTransaction)
		}

		if query := s.expectSimpleQuery(); query != "ROLLBACK" {
			s.fail("query = %q, want ROLLBACK", query)
			return
		}
		s.sendCommandComplete("ROLLBACK")
		s.sendReady(proto.TxnIdle)
		s.expectType(proto.MsgTerminate)
	})

	db := openTestDB(t, testDSN(server, "compatibilityMode=auto"))
	ctx := testContext(t)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	for i := int64(1); i <= 2; i++ {
		copyIn, err := CopyInWithOptions(tx, "Order", CopyInOptions{}, "select")
		if err != nil {
			_ = tx.Rollback()
			t.Fatalf("CopyInWithOptions %d: %v", i, err)
		}
		if err := copyIn.Exec(i); err != nil {
			_ = tx.Rollback()
			t.Fatalf("Exec %d: %v", i, err)
		}
		if err := copyIn.Close(); err != nil {
			_ = tx.Rollback()
			t.Fatalf("Close %d: %v", i, err)
		}
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("db.Close: %v", err)
	}
	for i, want := range []string{"1\n", "2\n"} {
		if got := <-rowsCh; got != want {
			t.Errorf("row %d = %q, want %q", i+1, got, want)
		}
	}
}

package opengauss

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cocosip/go-opengauss/internal/proto"
)

func TestConnectorUsesCustomDialer(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		if query := s.expectSimpleQuery(); query != "" {
			s.fail("ping query = %q", query)
		}
		s.sendEmptyQueryResponse()
		s.sendReady(proto.TxnIdle)
	})

	var calls int
	var gotNetwork, gotAddress string
	connector, err := NewConnectorWithDialer(testDSN(server, ""), func(ctx context.Context, network, address string) (net.Conn, error) {
		calls++
		gotNetwork, gotAddress = network, address
		var dialer net.Dialer
		return dialer.DialContext(ctx, network, address)
	})
	if err != nil {
		t.Fatalf("NewConnectorWithDialer: %v", err)
	}
	db := sql.OpenDB(connector)
	t.Cleanup(func() { _ = db.Close() })

	if err := db.PingContext(testContext(t)); err != nil {
		t.Fatalf("PingContext: %v", err)
	}
	if calls != 1 {
		t.Errorf("dial calls = %d, want 1", calls)
	}
	if want := fmt.Sprintf("127.0.0.1:%d", server.port()); gotNetwork != "tcp" || gotAddress != want {
		t.Errorf("dial target = %s %s, want tcp %s", gotNetwork, gotAddress, want)
	}
}

func TestConnectorCustomDialerError(t *testing.T) {
	refused := errors.New("dialer refused")
	connector, err := NewConnectorWithDialer("host=127.0.0.1 user=alice dbname=app sslmode=disable",
		func(context.Context, string, string) (net.Conn, error) {
			return nil, refused
		})
	if err != nil {
		t.Fatalf("NewConnectorWithDialer: %v", err)
	}
	_, err = connector.Connect(testContext(t))
	if err == nil {
		t.Fatal("expected the dial error")
	}
	if !errors.Is(err, refused) {
		t.Errorf("error = %v, want the dialer's error", err)
	}
	if !strings.Contains(err.Error(), "dial") {
		t.Errorf("error %q does not identify the dial stage", err)
	}
}

func TestNewConnectorWithNilDialer(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		if query := s.expectSimpleQuery(); query != "" {
			s.fail("ping query = %q", query)
		}
		s.sendEmptyQueryResponse()
		s.sendReady(proto.TxnIdle)
	})
	connector, err := NewConnectorWithDialer(testDSN(server, ""), nil)
	if err != nil {
		t.Fatalf("NewConnectorWithDialer: %v", err)
	}
	db := sql.OpenDB(connector)
	t.Cleanup(func() { _ = db.Close() })
	if err := db.PingContext(testContext(t)); err != nil {
		t.Fatalf("PingContext: %v", err)
	}
}

// TestNewConnectorFromConfig checks the defaults a structured Config receives:
// the target expansion, the database name, sslmode, vector_types and the
// password state, all without a DSN and without a connection attempt.
func TestNewConnectorFromConfig(t *testing.T) {
	connector, err := NewConnectorFromConfig(Config{
		Host:     "127.0.0.1",
		Port:     6432,
		User:     "alice",
		Password: "secret",
		Database: "app",
	})
	if err != nil {
		t.Fatalf("NewConnectorFromConfig: %v", err)
	}
	cfg := connector.config
	if want := []Target{{Host: "127.0.0.1", Port: 6432}}; !reflect.DeepEqual(cfg.Targets, want) {
		t.Errorf("targets = %v, want %v", cfg.Targets, want)
	}
	if cfg.Host != "127.0.0.1" || cfg.Port != 6432 {
		t.Errorf("host/port = %s/%d, want 127.0.0.1/6432", cfg.Host, cfg.Port)
	}
	if cfg.Database != "app" {
		t.Errorf("database = %q, want app", cfg.Database)
	}
	if cfg.SSLMode != SSLModePrefer || cfg.VectorTypes != VectorTypesOff {
		t.Errorf("sslmode/vector_types = %q/%q, want prefer/off", cfg.SSLMode, cfg.VectorTypes)
	}
	if !cfg.passwordSet || cfg.Password != "secret" {
		t.Errorf("password state = %q set=%v, want secret set", cfg.Password, cfg.passwordSet)
	}
	if cfg.dialFunc != nil {
		t.Error("a Config constructor must not install a dialer")
	}

	// Targets is authoritative and the database name defaults to the user.
	connector, err = NewConnectorFromConfig(Config{
		Targets: []Target{{Host: "db1", Port: 5433}, {Host: "db2", Port: 5434}},
		User:    "alice",
	})
	if err != nil {
		t.Fatalf("NewConnectorFromConfig with Targets: %v", err)
	}
	cfg = connector.config
	if cfg.Host != "db1" || cfg.Port != 5433 {
		t.Errorf("host/port = %s/%d, want the first target db1/5433", cfg.Host, cfg.Port)
	}
	if len(cfg.Targets) != 2 || cfg.Targets[1] != (Target{Host: "db2", Port: 5434}) {
		t.Errorf("targets = %v, want the two supplied endpoints", cfg.Targets)
	}
	if cfg.Database != "alice" {
		t.Errorf("database = %q, want the user name", cfg.Database)
	}

	// No host at all keeps the DSN default.
	connector, err = NewConnectorFromConfig(Config{User: "alice"})
	if err != nil {
		t.Fatalf("NewConnectorFromConfig with defaults: %v", err)
	}
	if want := []Target{{Host: "localhost", Port: defaultPort}}; !reflect.DeepEqual(connector.config.Targets, want) {
		t.Errorf("targets = %v, want %v", connector.config.Targets, want)
	}
}

// TestNewConnectorFromConfigRejectsInvalidSettings keeps the Config constructor
// on the DSN parser's rules.
func TestNewConnectorFromConfigRejectsInvalidSettings(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
		want string
	}{
		{"missing user", Config{Host: "127.0.0.1"}, "missing the required user"},
		{"unsupported sslmode", Config{User: "alice", SSLMode: "bogus"}, "unsupported sslmode"},
		{"unsupported target_session_attrs", Config{User: "alice", TargetSessionAttrs: "bogus"}, "unsupported target_session_attrs"},
		{"unsupported vector_types", Config{User: "alice", VectorTypes: "bogus"}, "unsupported vector_types"},
		{"half certificate pair", Config{User: "alice", SSLMode: SSLModeRequire, SSLClientCert: "client.pem"}, "sslcert and sslkey"},
		{"port out of range", Config{User: "alice", Host: "db1", Port: 70000}, "invalid port"},
		{"target port out of range", Config{User: "alice", Targets: []Target{{Host: "db1", Port: 70000}}}, "outside 1-65535"},
		{"empty target host", Config{User: "alice", Targets: []Target{{Host: "", Port: 5432}}}, "empty host"},
		{"target host with whitespace", Config{User: "alice", Targets: []Target{{Host: "db 1", Port: 5432}}}, "contains whitespace"},
		{"negative connect timeout", Config{User: "alice", ConnectTimeout: -time.Second}, "must not be negative"},
		{"NUL in user", Config{User: "ali\x00ce"}, "NUL byte"},
		{"runtime parameter with a driver setting", Config{User: "alice", RuntimeParams: map[string]string{"client_encoding": "LATIN1"}}, "already set by the driver"},
		{"runtime parameter with a NUL byte", Config{User: "alice", RuntimeParams: map[string]string{"TimeZone": "Asia/\x00"}}, "NUL byte"},
		{"empty runtime parameter name", Config{User: "alice", RuntimeParams: map[string]string{"": "x"}}, "empty name"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewConnectorFromConfig(tc.cfg); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("NewConnectorFromConfig error = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestNewConnectorFromConfigCopiesRuntimeParams keeps a caller's map from
// changing the settings of connections the Connector opens later.
func TestNewConnectorFromConfigCopiesRuntimeParams(t *testing.T) {
	params := map[string]string{"TimeZone": "Asia/Shanghai", "search_path": "app"}
	connector, err := NewConnectorFromConfig(Config{
		Host:          "127.0.0.1",
		User:          "alice",
		Password:      "secret",
		RuntimeParams: params,
	})
	if err != nil {
		t.Fatalf("NewConnectorFromConfig: %v", err)
	}
	if connector.config.RuntimeParams["TimeZone"] != "Asia/Shanghai" {
		t.Errorf("RuntimeParams = %v, want the TimeZone entry", connector.config.RuntimeParams)
	}
	params["TimeZone"] = "UTC"
	if connector.config.RuntimeParams["TimeZone"] != "Asia/Shanghai" {
		t.Error("RuntimeParams map is aliased by the Connector")
	}
}

// TestNewConnectorFromConfigFromParseDSN checks that a Config resolved by
// ParseDSN can be adjusted and passed back, with its unexported parser state
// intact.
func TestNewConnectorFromConfigFromParseDSN(t *testing.T) {
	clearPGEnvironment(t)
	parsed, err := ParseDSN("host=127.0.0.1 port=5432 user=alice password=secret dbname=app sslmode=disable")
	if err != nil {
		t.Fatalf("ParseDSN: %v", err)
	}
	parsed.Database = "other"
	parsed.ConnectTimeout = 3 * time.Second

	connector, err := NewConnectorFromConfig(*parsed)
	if err != nil {
		t.Fatalf("NewConnectorFromConfig: %v", err)
	}
	if connector.config.Database != "other" || connector.config.ConnectTimeout != 3*time.Second {
		t.Errorf("settings = database %q timeout %v, want the adjusted values", connector.config.Database, connector.config.ConnectTimeout)
	}
	if connector.config.SSLMode != SSLModeDisable || !connector.config.passwordSet {
		t.Errorf("sslmode/ password state = %q/%v, want disable and an explicit password", connector.config.SSLMode, connector.config.passwordSet)
	}
}

// TestNewConnectorFromConfigConnects proves the constructed Connector opens a
// session with the settings it was given.
func TestNewConnectorFromConfigConnects(t *testing.T) {
	server := newFakeServer(t, func(s *fakeSession) {
		s.completeStartup(nil)
		if query := s.expectSimpleQuery(); query != "" {
			s.fail("ping query = %q", query)
		}
		s.sendEmptyQueryResponse()
		s.sendReady(proto.TxnIdle)
	})
	connector, err := NewConnectorFromConfig(Config{
		Host:     "127.0.0.1",
		Port:     server.port(),
		User:     testUser,
		Password: testPassword,
		Database: testDatabase,
		SSLMode:  SSLModeDisable,
	})
	if err != nil {
		t.Fatalf("NewConnectorFromConfig: %v", err)
	}
	db := sql.OpenDB(connector)
	t.Cleanup(func() { _ = db.Close() })
	if err := db.PingContext(testContext(t)); err != nil {
		t.Fatalf("PingContext: %v", err)
	}
}

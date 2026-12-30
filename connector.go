package opengauss

import (
	"context"
	"database/sql/driver"
	"net"
	"strconv"
)

// DialFunc opens the network connection to one target. network is "tcp" or
// "unix" and address is the value the driver would otherwise pass to
// net.Dialer. The function must respect ctx. It is used for connection
// attempts only; a CancelRequest still reaches the peer directly.
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// Connector holds the immutable settings parsed from a DSN and opens physical
// connections on demand. NewConnector resolves configuration but never
// contacts the database; dial, TLS, authentication and session errors surface
// on Connect and on the first operation that needs a connection.
type Connector struct {
	config *Config
}

// NewConnector parses dsn into a Connector for sql.OpenDB. Local TLS material
// is validated here so a broken sslrootcert fails construction instead of
// silently changing the negotiated policy.
func NewConnector(dsn string) (*Connector, error) {
	return newConnector(dsn, nil)
}

// ParseDSN resolves dsn exactly as NewConnector does — the keyword/value and
// URL forms, the service file, the environment and the passfile — and returns
// the resolved settings without opening a connection. An application that holds
// its own settings can validate them and inspect the effective defaults before a
// pool exists, instead of discovering a configuration error on the first
// connection attempt. Local TLS material is loaded and validated here, so a
// broken sslrootcert fails ParseDSN as it fails NewConnector.
func ParseDSN(dsn string) (*Config, error) {
	connector, err := NewConnector(dsn)
	if err != nil {
		return nil, err
	}
	return connector.config, nil
}

// NewConnectorFromConfig builds a Connector from settings the application already
// holds, so structured configuration does not have to be rendered into a DSN
// first. It applies the same defaults and cross-field checks as the DSN parser —
// a missing user, an unsupported sslmode, target_session_attrs or vector_types,
// a half-specified certificate pair, an invalid target, a negative
// connect_timeout or a NUL byte are rejected here — and loads local TLS material
// exactly as NewConnector does.
//
// Targets is authoritative when it is non-empty and Host and Port are derived
// from Targets[0]; otherwise Host and Port (default localhost:5432) are expanded
// into Targets. A Config returned by ParseDSN can be adjusted and passed back,
// because its unexported parser state travels with the value. A non-empty
// Password applies to every target, as a non-empty password parameter does. A
// non-empty Passfile is validated against the first target at construction, and
// SSLPassword decrypts an encrypted SSLClientKey. A custom dialer is not part
// of the Config; use NewConnectorWithDialer for that.
func NewConnectorFromConfig(cfg Config) (*Connector, error) {
	port := ""
	portSet := cfg.Port != 0
	if portSet {
		port = strconv.Itoa(cfg.Port)
	}
	if err := cfg.normalize(cfg.Host, cfg.Host != "", port, portSet, ""); err != nil {
		return nil, err
	}
	if !cfg.passwordSet && !cfg.passwordFromPassfile && cfg.Passfile != "" {
		password, err := lookupPassfile(cfg.Passfile, cfg.passfileExplicit, cfg.Targets[0], cfg.Database, cfg.User)
		if err != nil {
			return nil, err
		}
		cfg.Password = password
		cfg.passwordFromPassfile = password != ""
	}
	return buildConnector(&cfg)
}

// NewConnectorWithDialer is NewConnector with a custom DialFunc. A nil dial
// means net.Dialer. The dialer receives the target network and address for
// every attempt, including TLS fallbacks and later targets.
func NewConnectorWithDialer(dsn string, dial DialFunc) (*Connector, error) {
	return newConnector(dsn, dial)
}

func newConnector(dsn string, dial DialFunc) (*Connector, error) {
	config, err := parseConfig(dsn)
	if err != nil {
		return nil, err
	}
	config.dialFunc = dial
	return buildConnector(config)
}

// buildConnector resolves the local TLS material and returns the Connector that
// owns cfg. Every constructor ends here, so a broken certificate fails
// construction instead of silently changing the negotiated policy.
func buildConnector(config *Config) (*Connector, error) {
	if config.SSLMode != SSLModeDisable {
		tlsConfig, err := config.buildTLSConfig()
		if err != nil {
			return nil, err
		}
		config.tlsConfig = tlsConfig
	}
	// Pin the server compatibility mode per Connector. A Config value reused to
	// build another Connector must not inherit the first Connector's observed
	// mode.
	config.compatibilityPin = &compatibilityPin{}
	return &Connector{config: config}, nil
}

// Connect opens one physical connection. It never returns driver.ErrBadConn:
// a failed attempt is reported with its stage and cause.
func (c *Connector) Connect(ctx context.Context) (driver.Conn, error) {
	physical, err := connect(ctx, c.config)
	if err != nil {
		return nil, err
	}
	return physical, nil
}

// Driver returns the driver that produced this Connector.
func (c *Connector) Driver() driver.Driver {
	return &Driver{}
}

var _ driver.Connector = (*Connector)(nil)

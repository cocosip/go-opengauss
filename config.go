package opengauss

import (
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// SSLMode is the TLS policy requested by the application.
type SSLMode string

// The supported TLS policies. The names match the libpq sslmode values.
const (
	SSLModeDisable    SSLMode = "disable"
	SSLModeAllow      SSLMode = "allow"
	SSLModePrefer     SSLMode = "prefer"
	SSLModeRequire    SSLMode = "require"
	SSLModeVerifyCA   SSLMode = "verify-ca"
	SSLModeVerifyFull SSLMode = "verify-full"
)

func (m SSLMode) valid() bool {
	switch m {
	case SSLModeDisable, SSLModeAllow, SSLModePrefer, SSLModeRequire, SSLModeVerifyCA, SSLModeVerifyFull:
		return true
	}
	return false
}

// VectorTypesMode controls whether a physical connection probes pg_catalog for
// the vector family OIDs when it is opened.
type VectorTypesMode string

const (
	// VectorTypesOff leaves the probe to an explicit DetectVectorTypes call.
	VectorTypesOff VectorTypesMode = "off"
	// VectorTypesAuto probes once per physical connection after the session is
	// ready. A failed probe leaves the type names unknown rather than blocking
	// the connection, unless the session itself was left unusable.
	VectorTypesAuto VectorTypesMode = "auto"
)

func (m VectorTypesMode) valid() bool {
	switch m {
	case VectorTypesOff, VectorTypesAuto:
		return true
	}
	return false
}

// CompatibilityMode declares the SQL compatibility mode of the target
// database. It is a client-side declaration of the server's fixed database
// mode: it never changes the wire protocol or the server's mode. The zero
// value selects automatic detection through SHOW sql_compatibility when a
// generated statement needs the mode.
type CompatibilityMode string

const (
	// CompatibilityModeAuto resolves the mode from the server once a physical
	// connection needs to generate a mode-dependent statement.
	CompatibilityModeAuto CompatibilityMode = "auto"
	// CompatibilityModeA selects openGauss A compatibility mode.
	CompatibilityModeA CompatibilityMode = "A"
	// CompatibilityModeB selects openGauss B compatibility mode.
	CompatibilityModeB CompatibilityMode = "B"
	// CompatibilityModeC selects openGauss C compatibility mode.
	CompatibilityModeC CompatibilityMode = "C"
	// CompatibilityModePG selects openGauss PG compatibility mode.
	CompatibilityModePG CompatibilityMode = "PG"
	// CompatibilityModeD selects openGauss D compatibility mode.
	CompatibilityModeD CompatibilityMode = "D"
)

// canonicalCompatibilityMode folds accepted names to their canonical values.
func canonicalCompatibilityMode(value string) (CompatibilityMode, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "auto":
		return CompatibilityModeAuto, true
	case "a":
		return CompatibilityModeA, true
	case "b":
		return CompatibilityModeB, true
	case "c":
		return CompatibilityModeC, true
	case "pg":
		return CompatibilityModePG, true
	case "d":
		return CompatibilityModeD, true
	default:
		return "", false
	}
}

// parseCompatibilityMode validates a configured declaration.
func parseCompatibilityMode(value string) (CompatibilityMode, error) {
	mode, ok := canonicalCompatibilityMode(value)
	if !ok {
		return "", fmt.Errorf("opengauss: unsupported compatibilityMode %q: use auto, A, B, C, PG or D", value)
	}
	return mode, nil
}

// isCompatibilityModeParam recognizes the canonical DSN spelling and the
// lowercase/underscore forms produced by URL query parsing or libpq-style DSNs.
func isCompatibilityModeParam(key string) bool {
	switch strings.ToLower(key) {
	case "compatibilitymode", "compatibility_mode":
		return true
	default:
		return false
	}
}

// hasCompatibilityModeParam reports whether any accepted spelling already
// supplies the mode, so a lower-precedence source cannot add a conflicting
// alias beside it.
func hasCompatibilityModeParam(values map[string]string) bool {
	for key := range values {
		if isCompatibilityModeParam(key) {
			return true
		}
	}
	return false
}

// Target is one endpoint. A Host that starts with "/" names a Unix-domain
// socket directory; every other host is a TCP address. A connector tries its
// targets in order.
type Target struct {
	Host string
	Port int
}

// isUnix reports whether the target names a Unix-domain socket directory. The
// socket file inside it is the conventional ".s.PGSQL.<port>", as in libpq.
func (t Target) isUnix() bool {
	return strings.HasPrefix(t.Host, "/")
}

// network returns the address family used to dial the target.
func (t Target) network() string {
	if t.isUnix() {
		return "unix"
	}
	return "tcp"
}

// dialAddress returns the address passed to the dialer.
func (t Target) dialAddress() string {
	if t.isUnix() {
		return filepath.Join(t.Host, ".s.PGSQL."+strconv.Itoa(t.Port))
	}
	return t.String()
}

// String formats the target for errors and logs: host:port, or the socket
// directory for a Unix-domain socket.
func (t Target) String() string {
	if t.isUnix() {
		return t.Host
	}
	return net.JoinHostPort(t.Host, strconv.Itoa(t.Port))
}

// TargetSessionAttrs selects which servers a connection attempt may use when a
// host list names several endpoints.
type TargetSessionAttrs string

const (
	// TargetSessionAttrsAny accepts any server role.
	TargetSessionAttrsAny TargetSessionAttrs = "any"
	// TargetSessionAttrsReadWrite targets a server accepting reads and writes.
	TargetSessionAttrsReadWrite TargetSessionAttrs = "read-write"
	// TargetSessionAttrsReadOnly targets a read-only server.
	TargetSessionAttrsReadOnly TargetSessionAttrs = "read-only"
	// TargetSessionAttrsPrimary targets a primary server.
	TargetSessionAttrsPrimary TargetSessionAttrs = "primary"
	// TargetSessionAttrsStandby targets a standby server.
	TargetSessionAttrsStandby TargetSessionAttrs = "standby"
	// TargetSessionAttrsPreferStandby prefers a standby and falls back otherwise.
	TargetSessionAttrsPreferStandby TargetSessionAttrs = "prefer-standby"
)

func (a TargetSessionAttrs) valid() bool {
	switch a {
	case TargetSessionAttrsAny, TargetSessionAttrsReadWrite, TargetSessionAttrsReadOnly,
		TargetSessionAttrsPrimary, TargetSessionAttrsStandby, TargetSessionAttrsPreferStandby:
		return true
	}
	return false
}

// Config is the immutable set of connection settings parsed from a DSN.
// A Connector shares one Config between every physical connection it opens.
type Config struct {
	// Host and Port are the first entry of Targets, kept for the common
	// single-endpoint case.
	Host          string
	Port          int
	Targets       []Target
	User          string
	Password      string
	Database      string
	SSLMode       SSLMode
	SSLRootCert   string
	SSLClientCert string
	SSLClientKey  string
	// SSLPassword decrypts an encrypted sslkey PEM block. It is never included
	// in errors or Config.String.
	SSLPassword string
	// SSLInline treats the value of sslcert, sslkey and sslrootcert as PEM
	// data instead of a file path.
	SSLInline      bool
	ConnectTimeout time.Duration
	// Passfile is the path to a libpq-compatible password file. An empty value
	// uses the libpq default location. An explicit non-empty path must be
	// readable; each target is matched against its own entry when no explicit
	// Password applies.
	Passfile string
	// ApplicationName is sent in the startup packet as application_name after
	// resolving fallback_application_name and PGAPPNAME. An empty value means
	// the parameter is omitted.
	ApplicationName string
	// NoticeHandler receives NOTICE and WARNING messages on pooled
	// connections. A nil handler discards them. The callback runs on the
	// goroutine reading the connection, so it must return quickly and must not
	// use the same connection. A DSN cannot set it; assign it on a Config and
	// use NewConnectorFromConfig. Listener has its own SetNoticeHandler.
	NoticeHandler func(*Error)
	// PreparedBinaryResults asks the server for the binary result format on
	// prepared statements for the types the driver can decode (int2, int4,
	// int8, bytea, uuid). One-shot queries and unsupported types stay text.
	// The default false keeps every result in text format.
	PreparedBinaryResults bool
	// Logger receives driver diagnostics through log/slog. A nil Logger keeps
	// the driver silent. The logger is copied to each physical connection and
	// must be safe for concurrent use; passwords, DSN text and key material
	// are never logged. A DSN cannot set it; assign it on a Config and use
	// NewConnectorFromConfig.
	Logger *slog.Logger
	// Options is the libpq command-line string sent in the startup packet as
	// options. An empty value means the parameter is omitted.
	Options string
	// RuntimeParams are additional startup parameters sent to the server, such
	// as TimeZone or search_path. A DSN key that is not one of the driver's
	// connection settings is stored here, as the upstream driver does; the
	// server validates the name when the connection starts.
	RuntimeParams map[string]string
	// KrbSrvname overrides the Kerberos service name requested from a GSS
	// provider. An empty value means "postgres".
	KrbSrvname string
	// KrbSpn is an explicit service principal name that takes precedence over
	// KrbSrvname and the target host.
	KrbSpn string

	// TargetSessionAttrs restricts which server roles a connection may use. The
	// zero value means "any", which skips the role probe entirely.
	TargetSessionAttrs TargetSessionAttrs

	// VectorTypes selects the vector type detection policy. The zero value
	// leaves detection to an explicit DetectVectorTypes call; VectorTypesAuto
	// probes once per physical connection.
	VectorTypes VectorTypesMode

	// CompatibilityMode declares the database SQL compatibility mode. Empty
	// and CompatibilityModeAuto resolve it from the server when needed; a
	// concrete mode is checked against the server report.
	CompatibilityMode CompatibilityMode

	// passfileExplicit remembers that Passfile came from the caller, so a
	// missing file is an error instead of silently ignored.
	passfileExplicit bool

	// passwordSet records that the application supplied the password, which
	// therefore applies to every target instead of being looked up per host.
	passwordSet bool
	// passwordFromPassfile records that Password was filled by the passfile
	// lookup, so copying the Config preserves the per-target lookup.
	passwordFromPassfile bool

	// tlsConfig is prepared once by NewConnector, so certificate files are
	// validated before any connection attempt. It is nil for sslmode=disable.
	tlsConfig *tls.Config

	// dialFunc opens network connections; nil means net.Dialer. Packets on a
	// CancelRequest do not use it.
	dialFunc DialFunc

	// compatibilityPin records the server mode observed by the first
	// connection that needed it, so one connector cannot silently mix
	// databases with different compatibility modes.
	compatibilityPin *compatibilityPin
}

// String returns a description of the endpoints with the password removed. It
// is safe to include in logs and errors.
func (c *Config) String() string {
	endpoints := make([]string, len(c.Targets))
	for i, target := range c.Targets {
		endpoints[i] = target.String()
	}
	return fmt.Sprintf("opengauss://%s@%s/%s?sslmode=%s",
		c.User, strings.Join(endpoints, ","), c.Database, c.SSLMode)
}

// passwordForTarget resolves the password to use against one endpoint. An
// explicitly supplied password applies to every target; otherwise the passfile
// is resolved per host/port pair, as libpq does.
func (c *Config) passwordForTarget(target Target) (string, error) {
	if c.passwordSet {
		return c.Password, nil
	}
	return lookupPassfile(c.Passfile, c.passfileExplicit, target, c.Database, c.User)
}

const defaultPort = 5432

// connectionOnlyParameters lists libpq connection keywords that the server does
// not accept as startup parameters. They are rejected instead of being sent, so
// a DSN migrated from libpq or pgx fails locally with a clear message rather
// than with a server error at connection time.
var connectionOnlyParameters = map[string]struct{}{
	"hostaddr":                 {},
	"keepalives":               {},
	"keepalives_idle":          {},
	"keepalives_interval":      {},
	"keepalives_count":         {},
	"tcp_user_timeout":         {},
	"sslcrl":                   {},
	"sslcrldir":                {},
	"sslcompression":           {},
	"sslsni":                   {},
	"ssl_min_protocol_version": {},
	"ssl_max_protocol_version": {},
	"gssencmode":               {},
	"gsslib":                   {},
	"requirepeer":              {},
	"channel_binding":          {},
	"replication":              {},
	"load_balance_hosts":       {},
	"client_encoding":          {},
}

// parseConfig resolves a keyword/value DSN, a URL, the process environment and
// an optional service file and passfile. Precedence follows libpq: explicit
// DSN parameters win over service-file entries, which win over environment
// variables; the passfile only supplies a password that nothing else set.
// Settings the driver does not implement are rejected rather than ignored, so
// an application never silently connects with a weaker policy than it asked
// for.
func parseConfig(dsn string) (*Config, error) {
	values, err := parseDSN(dsn)
	if err != nil {
		return nil, err
	}

	service, serviceSet := values["service"], values["service"] != ""
	if !serviceSet {
		service = os.Getenv("PGSERVICE")
	}
	delete(values, "service")
	if service != "" {
		if err := applyServiceFile(values, service); err != nil {
			return nil, err
		}
	}

	passfile, passfileSet := values["passfile"], values["passfile"] != ""
	if !passfileSet {
		passfile = os.Getenv("PGPASSFILE")
	}
	delete(values, "passfile")
	applyEnvironment(values)
	// libpq defaults the user to the OS user name when nothing else names one,
	// and the passfile is matched against that name. NewConnectorFromConfig
	// keeps rejecting a Config without a user, because a struct setting is
	// explicit and must not silently become a different account.
	if values["user"] == "" {
		if current, err := user.Current(); err == nil && current.Username != "" {
			values["user"] = current.Username
		}
	}

	cfg, err := newConfig(values)
	if err != nil {
		return nil, err
	}
	cfg.Passfile = passfile
	cfg.passfileExplicit = passfileSet && passfile != ""
	if !cfg.passwordSet {
		// Resolve the first target now so local configuration errors surface
		// at construction; each target still resolves its own entry.
		password, err := lookupPassfile(cfg.Passfile, cfg.passfileExplicit, cfg.Targets[0], cfg.Database, cfg.User)
		if err != nil {
			return nil, err
		}
		cfg.Password = password
		cfg.passwordFromPassfile = password != ""
	}
	return cfg, nil
}

// parseDSN parses only the DSN text. An empty DSN yields no parameters, which
// lets the environment and service file supply everything.
func parseDSN(dsn string) (map[string]string, error) {
	if strings.TrimSpace(dsn) == "" {
		return map[string]string{}, nil
	}
	if schemeEnd := strings.Index(dsn, "://"); schemeEnd > 0 && isScheme(dsn[:schemeEnd]) {
		return parseURLDSN(dsn)
	}
	return parseKeywordDSN(dsn)
}

// environmentParameters maps libpq environment variables to DSN parameters.
var environmentParameters = []struct{ env, param string }{
	{"PGHOST", "host"},
	{"PGPORT", "port"},
	{"PGDATABASE", "dbname"},
	{"PGUSER", "user"},
	{"PGPASSWORD", "password"},
	{"PGSSLMODE", "sslmode"},
	{"PGSSLROOTCERT", "sslrootcert"},
	{"PGSSLCERT", "sslcert"},
	{"PGSSLKEY", "sslkey"},
	{"PGCONNECT_TIMEOUT", "connect_timeout"},
	{"PGTARGETSESSIONATTRS", "target_session_attrs"},
	{"PGAPPNAME", "application_name"},
	{"PGOPTIONS", "options"},
}

// applyEnvironment fills parameters that neither the DSN nor the service file
// set. PGDATABASE is the environment alias of dbname, so it must not collide
// with an explicit database= alias.
func applyEnvironment(values map[string]string) {
	for _, entry := range environmentParameters {
		if _, set := values[entry.param]; set {
			continue
		}
		if entry.param == "dbname" {
			if _, set := values["database"]; set {
				continue
			}
		}
		if value := os.Getenv(entry.env); value != "" {
			values[entry.param] = value
		}
	}
}

// parseKeywordDSN parses a libpq-style keyword/value DSN. Values may be
// single-quoted and may use backslash escapes inside and outside quotes.
//
//nolint:gocyclo // libpq keyword/value state machine keeps quoting rules in one place
func parseKeywordDSN(dsn string) (map[string]string, error) {
	values := make(map[string]string)
	i, n := 0, len(dsn)
	for i < n {
		for i < n && isSpace(dsn[i]) {
			i++
		}
		if i >= n {
			break
		}

		keyStart := i
		for i < n && dsn[i] != '=' && !isSpace(dsn[i]) {
			i++
		}
		key := dsn[keyStart:i]
		if key == "" {
			return nil, fmt.Errorf("opengauss: invalid keyword/value DSN at offset %d: expected key=value", keyStart)
		}

		for i < n && isSpace(dsn[i]) {
			i++
		}
		if i >= n || dsn[i] != '=' {
			// Do not echo the token: a malformed DSN may carry a password.
			return nil, errors.New("opengauss: invalid keyword/value DSN: expected key=value")
		}
		i++ // consume '='
		for i < n && isSpace(dsn[i]) {
			i++
		}

		var value strings.Builder
		if i < n && dsn[i] == '\'' {
			i++
			closed := false
			for i < n {
				switch c := dsn[i]; {
				case c == '\\' && i+1 < n:
					value.WriteByte(dsn[i+1])
					i += 2
				case c == '\'':
					i++
					closed = true
				default:
					value.WriteByte(c)
					i++
				}
				if closed {
					break
				}
			}
			if !closed {
				return nil, fmt.Errorf("opengauss: unterminated quote in value for parameter %q", key)
			}
		} else {
			for i < n && !isSpace(dsn[i]) {
				if dsn[i] == '\\' && i+1 < n {
					value.WriteByte(dsn[i+1])
					i += 2
					continue
				}
				value.WriteByte(dsn[i])
				i++
			}
		}
		valueText := value.String()
		if isCompatibilityModeParam(key) {
			if strings.IndexByte(valueText, 0) >= 0 {
				return nil, fmt.Errorf("opengauss: connection parameter %q contains a NUL byte", key)
			}
			mode, err := parseCompatibilityMode(valueText)
			if err != nil {
				return nil, err
			}
			for priorKey, priorValue := range values {
				if !isCompatibilityModeParam(priorKey) {
					continue
				}
				priorMode, _ := canonicalCompatibilityMode(priorValue)
				if priorMode != mode {
					return nil, fmt.Errorf("opengauss: conflicting compatibilityMode values %q and %q", priorMode, mode)
				}
			}
		}
		values[key] = valueText
	}
	return values, nil
}

// parseURLDSN parses a postgres://, postgresql:// or opengauss:// URL. The
// authority may hold a comma-separated host list, which net/url cannot parse,
// so the authority is split here and the remainder is parsed by the standard
// library.
func parseURLDSN(dsn string) (map[string]string, error) {
	schemeEnd := strings.Index(dsn, "://")
	if schemeEnd <= 0 {
		return nil, errors.New("opengauss: invalid URL DSN: missing scheme")
	}
	scheme := strings.ToLower(dsn[:schemeEnd])
	switch scheme {
	case "postgres", "postgresql", "opengauss":
	default:
		return nil, fmt.Errorf("opengauss: unsupported DSN scheme %q: use postgres:// or opengauss://", scheme)
	}

	rest := dsn[schemeEnd+3:]
	authority, tail := rest, ""
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		authority, tail = rest[:i], rest[i:]
	}
	userinfo, hostList := "", authority
	if i := strings.LastIndex(authority, "@"); i >= 0 {
		userinfo, hostList = authority[:i], authority[i+1:]
	}

	values := make(map[string]string)
	if userinfo != "" {
		user, password, hasPassword, err := parseURLUserinfo(userinfo)
		if err != nil {
			return nil, err
		}
		values["user"] = user
		if hasPassword {
			values["password"] = password
		}
	}
	if hostList != "" {
		hosts, ports, anyPort, err := parseURLHostList(hostList)
		if err != nil {
			return nil, err
		}
		values["host"] = strings.Join(hosts, ",")
		// Without an explicit port the default applies, and a port given in
		// the query string must still be accepted.
		if anyPort {
			values["port"] = strings.Join(ports, ",")
		}
	}

	u, err := url.Parse("opengauss://host" + tail)
	if err != nil {
		return nil, errors.New("opengauss: invalid URL DSN: the path or query is malformed")
	}
	if dbname := strings.TrimPrefix(u.Path, "/"); dbname != "" {
		if strings.Contains(dbname, "/") {
			return nil, fmt.Errorf("opengauss: invalid URL DSN: database path %q contains more than one segment", u.Path)
		}
		values["dbname"] = dbname
	}
	queryValues, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		// Do not echo the raw query: it may carry a password.
		return nil, errors.New("opengauss: invalid URL DSN: the query string is not valid percent-encoded form data")
	}
	for key, vs := range queryValues {
		key = strings.ToLower(key)
		if len(vs) > 1 {
			return nil, fmt.Errorf("opengauss: connection parameter %q is specified more than once", key)
		}
		if _, duplicate := values[key]; duplicate {
			return nil, fmt.Errorf("opengauss: connection parameter %q is specified more than once", key)
		}
		values[key] = vs[0]
	}
	return values, nil
}

// parseURLUserinfo splits and decodes "user[:password]". Error messages never
// echo the decoded text, which may contain a password.
func parseURLUserinfo(userinfo string) (user, password string, hasPassword bool, err error) {
	userPart, passwordPart, hasPassword := strings.Cut(userinfo, ":")
	user, err = url.PathUnescape(userPart)
	if err != nil {
		return "", "", false, errors.New("opengauss: invalid URL DSN: the user is not valid percent-encoded text")
	}
	if !hasPassword {
		return user, "", false, nil
	}
	password, err = url.PathUnescape(passwordPart)
	if err != nil {
		return "", "", false, errors.New("opengauss: invalid URL DSN: the password is not valid percent-encoded text")
	}
	return user, password, true, nil
}

// parseURLHostList splits a URL host list such as "db1:5432,db2". Hosts
// without a port receive the default port; anyPort reports whether the list
// named a port at all.
func parseURLHostList(raw string) (hosts, ports []string, anyPort bool, err error) {
	endpoints := strings.Split(raw, ",")
	hosts = make([]string, 0, len(endpoints))
	ports = make([]string, 0, len(endpoints))
	for _, endpoint := range endpoints {
		host, port, hasPort, err := splitEndpoint(endpoint)
		if err != nil {
			return nil, nil, false, fmt.Errorf("opengauss: invalid URL DSN: %w", err)
		}
		if host == "" {
			return nil, nil, false, errors.New("opengauss: invalid URL DSN: empty host in the host list")
		}
		unescaped, err := url.PathUnescape(host)
		if err != nil {
			return nil, nil, false, fmt.Errorf("opengauss: invalid URL DSN: host %q is not valid percent-encoded text", host)
		}
		host = unescaped
		if hasPort {
			anyPort = true
		} else {
			port = strconv.Itoa(defaultPort)
		}
		hosts = append(hosts, host)
		ports = append(ports, port)
	}
	return hosts, ports, anyPort, nil
}

// splitEndpoint splits one host[:port] entry, understanding [IPv6] brackets.
func splitEndpoint(endpoint string) (host, port string, hasPort bool, err error) {
	if strings.HasPrefix(endpoint, "[") {
		end := strings.Index(endpoint, "]")
		if end < 0 {
			return "", "", false, fmt.Errorf("unterminated IPv6 address %q", endpoint)
		}
		host = endpoint[1:end]
		rest := endpoint[end+1:]
		if rest == "" {
			return host, "", false, nil
		}
		if !strings.HasPrefix(rest, ":") {
			return "", "", false, fmt.Errorf("invalid host %q", endpoint)
		}
		return host, rest[1:], true, nil
	}
	if i := strings.LastIndex(endpoint, ":"); i >= 0 {
		return endpoint[:i], endpoint[i+1:], true, nil
	}
	return endpoint, "", false, nil
}

// newConfig validates the parsed parameter set. Explicit settings are
// authoritative; only host, port, database name, sslmode and vector_types have
// defaults.
//
//nolint:gocyclo // central parameter validation switch keeps one message per key
func newConfig(values map[string]string) (*Config, error) {
	cfg := &Config{
		SSLMode:           SSLModePrefer,
		VectorTypes:       VectorTypesOff,
		CompatibilityMode: CompatibilityModeAuto,
	}
	compatSet := false
	var declared CompatibilityMode
	for key, value := range values {
		if !isCompatibilityModeParam(key) {
			continue
		}
		if strings.IndexByte(value, 0) >= 0 {
			return nil, fmt.Errorf("opengauss: connection parameter %q contains a NUL byte", key)
		}
		mode, err := parseCompatibilityMode(value)
		if err != nil {
			return nil, err
		}
		if compatSet && declared != mode {
			return nil, fmt.Errorf("opengauss: conflicting compatibilityMode values %q and %q", declared, mode)
		}
		declared, compatSet = mode, true
	}
	if compatSet {
		cfg.CompatibilityMode = declared
	}
	var fallbackApplicationName string
	for key, value := range values {
		if strings.IndexByte(value, 0) >= 0 {
			return nil, fmt.Errorf("opengauss: connection parameter %q contains a NUL byte", key)
		}
		if isCompatibilityModeParam(key) {
			continue
		}
		switch key {
		case "host", "port":
			// Expanded into Targets after the loop.
		case "user":
			cfg.User = value
		case "password":
			cfg.Password = value
			// An explicit empty password still allows the passfile to supply
			// one, as libpq does; a non-empty value applies to every target.
			cfg.passwordSet = value != ""
		case "dbname", "database":
			if cfg.Database != "" && cfg.Database != value {
				return nil, errors.New("opengauss: dbname and database are both specified with different values")
			}
			cfg.Database = value
		case "sslmode":
			mode := SSLMode(value)
			if !mode.valid() && !hasRegisteredTLSConfig(value) {
				return nil, fmt.Errorf("opengauss: unsupported sslmode %q: use disable, allow, prefer, require, verify-ca, verify-full or a name registered with RegisterTLSConfig", value)
			}
			cfg.SSLMode = mode
		case "target_session_attrs":
			attrs := TargetSessionAttrs(value)
			if !attrs.valid() {
				return nil, fmt.Errorf("opengauss: unsupported target_session_attrs %q: use any, read-write, read-only, primary, standby or prefer-standby", value)
			}
			cfg.TargetSessionAttrs = attrs
		case "vector_types":
			mode := VectorTypesMode(value)
			if !mode.valid() {
				return nil, fmt.Errorf("opengauss: unsupported vector_types %q: use off or auto", value)
			}
			cfg.VectorTypes = mode
		case "sslrootcert":
			cfg.SSLRootCert = value
		case "sslcert":
			cfg.SSLClientCert = value
		case "sslkey":
			cfg.SSLClientKey = value
		case "sslinline":
			switch strings.ToLower(value) {
			case "true", "1":
				cfg.SSLInline = true
			case "false", "0", "":
				cfg.SSLInline = false
			default:
				return nil, fmt.Errorf("opengauss: invalid sslinline %q: use true or false", value)
			}
		case "sslpassword":
			cfg.SSLPassword = value
		case "connect_timeout":
			seconds, err := strconv.Atoi(value)
			if err != nil || seconds < 0 {
				return nil, fmt.Errorf("opengauss: invalid connect_timeout %q: must be a non-negative number of seconds", value)
			}
			cfg.ConnectTimeout = time.Duration(seconds) * time.Second
		case "application_name":
			cfg.ApplicationName = value
		case "fallback_application_name":
			fallbackApplicationName = value
		case "options":
			cfg.Options = value
		case "krbsrvname":
			cfg.KrbSrvname = value
		case "krbspn":
			cfg.KrbSpn = value
		default:
			if _, connectionOnly := connectionOnlyParameters[strings.ToLower(key)]; connectionOnly {
				return nil, fmt.Errorf("opengauss: unsupported connection parameter %q: it is not implemented yet and is rejected instead of being ignored", key)
			}
			if cfg.RuntimeParams == nil {
				cfg.RuntimeParams = make(map[string]string, 1)
			}
			cfg.RuntimeParams[key] = value
		}
	}
	if err := cfg.normalize(values["host"], presence(values, "host"), values["port"], presence(values, "port"), fallbackApplicationName); err != nil {
		return nil, err
	}
	return cfg, nil
}

// normalize applies the defaults and cross-field checks that the DSN parser and
// NewConnectorFromConfig share. hostValue, hostSet, portValue and portSet carry
// the DSN's presence semantics, which distinguish an omitted host from an
// explicitly empty one. A Config that already carries Targets keeps them: they
// are validated instead of being rebuilt from host and port.
//
//nolint:gocyclo // defaults and cross-field validation form one ordered sequence
func (c *Config) normalize(hostValue string, hostSet bool, portValue string, portSet bool, fallbackApplicationName string) error {
	if c.SSLMode == "" {
		c.SSLMode = SSLModePrefer
	}
	if c.VectorTypes == "" {
		c.VectorTypes = VectorTypesOff
	}
	if c.CompatibilityMode == "" {
		c.CompatibilityMode = CompatibilityModeAuto
	} else {
		mode, err := parseCompatibilityMode(string(c.CompatibilityMode))
		if err != nil {
			return err
		}
		c.CompatibilityMode = mode
	}
	if c.compatibilityPin == nil {
		c.compatibilityPin = &compatibilityPin{}
	}
	if c.Passfile != "" {
		c.passfileExplicit = true
	}
	if err := c.checkTextFields(); err != nil {
		return err
	}
	for key, value := range c.RuntimeParams {
		if key == "" {
			return errors.New("opengauss: a runtime parameter has an empty name")
		}
		if strings.IndexByte(key, 0) >= 0 || strings.IndexByte(value, 0) >= 0 {
			return fmt.Errorf("opengauss: runtime parameter %q contains a NUL byte", key)
		}
		if isCompatibilityModeParam(key) {
			return fmt.Errorf("opengauss: runtime parameter %q is already set by the driver", key)
		}
		switch strings.ToLower(key) {
		case "user", "password", "database", "dbname", "client_encoding", "application_name", "options", "passfile", "service":
			return fmt.Errorf("opengauss: runtime parameter %q is already set by the driver", key)
		}
	}
	if len(c.RuntimeParams) > 0 {
		params := make(map[string]string, len(c.RuntimeParams))
		for key, value := range c.RuntimeParams {
			params[key] = value
		}
		c.RuntimeParams = params
	}
	if c.User == "" {
		return errors.New("opengauss: missing the required user parameter: set user in the DSN, PGUSER in the environment or a service file")
	}
	if !c.SSLMode.valid() && !hasRegisteredTLSConfig(string(c.SSLMode)) {
		return fmt.Errorf("opengauss: unsupported sslmode %q: use disable, allow, prefer, require, verify-ca, verify-full or a name registered with RegisterTLSConfig", c.SSLMode)
	}
	if c.TargetSessionAttrs != "" && !c.TargetSessionAttrs.valid() {
		return fmt.Errorf("opengauss: unsupported target_session_attrs %q: use any, read-write, read-only, primary, standby or prefer-standby", c.TargetSessionAttrs)
	}
	if !c.VectorTypes.valid() {
		return fmt.Errorf("opengauss: unsupported vector_types %q: use off or auto", c.VectorTypes)
	}
	if c.ConnectTimeout < 0 {
		return errors.New("opengauss: connect_timeout must not be negative")
	}
	if len(c.Targets) == 0 {
		targets, err := parseTargets(hostValue, hostSet, portValue, portSet)
		if err != nil {
			return err
		}
		c.Targets = targets
	}
	for i, target := range c.Targets {
		if target.Host == "" {
			return fmt.Errorf("opengauss: target %d has an empty host", i+1)
		}
		if strings.ContainsAny(target.Host, " \t\n\r\v\f") {
			return fmt.Errorf("opengauss: target %d host %q contains whitespace", i+1, target.Host)
		}
		if target.Port < 1 || target.Port > 65535 {
			return fmt.Errorf("opengauss: target %d port %d is outside 1-65535", i+1, target.Port)
		}
	}
	c.Host, c.Port = c.Targets[0].Host, c.Targets[0].Port
	if (c.SSLClientCert == "") != (c.SSLClientKey == "") && c.SSLMode != SSLModeDisable {
		return errors.New("opengauss: sslcert and sslkey must be specified together")
	}
	if c.Database == "" {
		c.Database = c.User
	}
	// fallback_application_name only applies when nothing supplied an
	// application_name, as in libpq.
	if c.ApplicationName == "" {
		c.ApplicationName = fallbackApplicationName
	}
	// A password the application supplied applies to every target. The DSN
	// parser records the same state; a password that a passfile supplied leaves
	// the per-target lookup in place.
	if c.Password != "" && !c.passwordFromPassfile {
		c.passwordSet = true
	}
	return nil
}

// checkTextFields rejects a NUL byte in a setting that is sent to the server, as
// the DSN parser does for every parameter value.
func (c *Config) checkTextFields() error {
	fields := []struct {
		name  string
		value string
	}{
		{"user", c.User},
		{"password", c.Password},
		{"dbname", c.Database},
		{"application_name", c.ApplicationName},
		{"options", c.Options},
		{"krbsrvname", c.KrbSrvname},
		{"krbspn", c.KrbSpn},
		{"sslrootcert", c.SSLRootCert},
		{"sslcert", c.SSLClientCert},
		{"sslkey", c.SSLClientKey},
		{"sslpassword", c.SSLPassword},
		{"passfile", c.Passfile},
	}
	for _, field := range fields {
		if strings.IndexByte(field.value, 0) >= 0 {
			return fmt.Errorf("opengauss: connection parameter %q contains a NUL byte", field.name)
		}
	}
	for i, target := range c.Targets {
		if strings.IndexByte(target.Host, 0) >= 0 {
			return fmt.Errorf("opengauss: target %d host contains a NUL byte", i+1)
		}
	}
	return nil
}

// presence reports whether values contains key, which distinguishes an
// omitted parameter from an explicitly empty one.
func presence(values map[string]string, key string) bool {
	_, ok := values[key]
	return ok
}

// parseTargets expands the host and port lists into endpoints. One port
// applies to every host; otherwise the lists must have the same length.
func parseTargets(hostValue string, hostSet bool, portValue string, portSet bool) ([]Target, error) {
	hosts := []string{"localhost"}
	if hostSet {
		if hostValue == "" {
			return nil, errors.New("opengauss: host must not be empty")
		}
		hosts = strings.Split(hostValue, ",")
		for _, host := range hosts {
			if host == "" {
				return nil, errors.New("opengauss: the host list contains an empty entry")
			}
			if strings.ContainsAny(host, " \t\n\r\v\f") {
				return nil, fmt.Errorf("opengauss: invalid host %q: it contains whitespace", host)
			}
		}
	}
	ports := make([]int, len(hosts))
	for i := range ports {
		ports[i] = defaultPort
	}
	if portSet {
		parts := strings.Split(portValue, ",")
		parsed := make([]int, len(parts))
		for i, part := range parts {
			port, err := strconv.Atoi(part)
			if err != nil || port < 1 || port > 65535 {
				return nil, fmt.Errorf("opengauss: invalid port %q: must be an integer between 1 and 65535", part)
			}
			parsed[i] = port
		}
		switch len(parsed) {
		case 1:
			for i := range ports {
				ports[i] = parsed[0]
			}
		case len(hosts):
			copy(ports, parsed)
		default:
			return nil, fmt.Errorf("opengauss: the port list has %d entries but the host list has %d", len(parsed), len(hosts))
		}
	}
	targets := make([]Target, len(hosts))
	for i := range hosts {
		targets[i] = Target{Host: hosts[i], Port: ports[i]}
	}
	return targets, nil
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
}

// isScheme reports whether prefix is an RFC 3986 scheme name. It keeps a
// keyword/value DSN whose value contains "://" from being parsed as a URL.
func isScheme(prefix string) bool {
	if prefix == "" {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		c := prefix[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case i > 0 && (c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.'):
		default:
			return false
		}
	}
	return true
}

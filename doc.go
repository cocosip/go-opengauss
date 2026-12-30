// Package opengauss provides a database/sql driver for openGauss.
//
// The driver speaks the native openGauss wire protocol in pure Go. It
// registers itself as "opengauss" for database/sql:
//
//	import (
//		"database/sql"
//		_ "github.com/cocosip/go-opengauss"
//	)
//
//	db, err := sql.Open("opengauss", "host=127.0.0.1 port=5432 user=app password=secret dbname=app")
//
// Applications that need to resolve configuration before the first connection
// can build a Connector with NewConnector and hand it to sql.OpenDB, call
// ParseDSN to validate the same DSN and inspect the resolved settings without
// creating a Connector, or pass a Config to NewConnectorFromConfig when the
// settings already exist as a struct.
//
// # DSN parameters
//
// Keyword/value DSNs (for example host=db user=app) and URLs with the postgres,
// postgresql or opengauss scheme are accepted. Explicit DSN parameters win over
// a service file, which wins over environment variables; the passfile supplies
// a password only when nothing else does. The supported DSN keys are:
//
//   - host, port: comma-separated targets. A host starting with / names a
//     Unix-domain socket directory.
//   - user, password: login credentials. user defaults to the OS user name and
//     password falls back to the passfile. NewConnectorFromConfig still
//     requires an explicit User.
//   - dbname, database: database name; defaults to the user name.
//   - sslmode: disable, allow, prefer (the default), require, verify-ca,
//     verify-full, or a name registered with RegisterTLSConfig.
//   - sslrootcert, sslcert, sslkey: CA file and client certificate/key pair.
//   - sslinline: true/1 or false/0; treat the certificate values as PEM data
//     instead of paths.
//   - sslpassword: passphrase for an RFC 1423 encrypted sslkey.
//   - connect_timeout: per-target connect and startup timeout in seconds.
//   - target_session_attrs: any, read-write, read-only, primary, standby or
//     prefer-standby.
//   - vector_types: off (the default) or auto, which probes the vector family
//     OIDs once per physical connection.
//   - application_name, fallback_application_name: startup application name.
//   - options: startup options command-line string.
//   - krbsrvname, krbspn: GSSAPI service name (default postgres) and explicit
//     service principal.
//   - service, passfile: service-file section name and passfile path.
//   - compatibilityMode: auto (the default), A, B, C, PG or D. The option name
//     is case-insensitive and compatibility_mode is the only alias; values are
//     case-insensitive. It is a driver setting and is not sent at startup.
//   - any other key: a startup runtime parameter such as TimeZone or
//     search_path; the server validates its name.
//
// libpq connection keywords that the server cannot accept (sslcrl, gssencmode,
// client_encoding, the TCP keepalive settings and the others listed in the
// README) are rejected locally instead of being ignored.
//
// NewConnectorFromConfig accepts the same settings as exported Config fields,
// including Passfile for a libpq passfile and SSLPassword for an encrypted
// sslkey.
//
// # Startup parameters
//
// The startup packet sends user, database and client_encoding=UTF8. Two
// settings are resolved before it is built: user comes from the DSN, the
// service file, PGUSER or the OS user name, in that order (NewConnectorFromConfig
// requires an explicit User), and database defaults to the user name. Two
// optional libpq settings are supported: application_name, taken from the
// application_name DSN key, the service file or PGAPPNAME (falling back to
// fallback_application_name), and options, taken from the options key or
// PGOPTIONS. A parameter is omitted when its resolved value is empty. Any
// other DSN key is sent as a startup runtime parameter, such as TimeZone or
// search_path, as the upstream driver's RuntimeParams does; the server
// validates the name. The libpq connection keywords the server cannot accept
// (sslcrl, gssencmode, client_encoding, the TCP keepalive settings) are
// rejected locally.
//
// # Compatibility mode
//
// Config.CompatibilityMode and the compatibilityMode DSN setting declare the
// database's fixed SQL compatibility mode: auto (the default), A, B, C, PG or
// D. The value is case-insensitive, and compatibility_mode is accepted as an
// alias; other spellings such as mode and compatibleMode are not aliases and
// follow the runtime-parameter rule. It is a driver setting, never a startup
// runtime parameter, and never changes the wire protocol or the server's mode.
// A concrete declaration is
// validated when a physical connection opens; mismatch and unknown reports
// fail. Auto caches the mode per physical connection and pins the first
// observed mode for the connector. CopyIn probes SHOW sql_compatibility only
// when a table, schema or column needs quoting; simple names skip it. Listener
// is a dedicated mode-aware session and resolves auto once when that session
// opens, even for a simple first channel. In auto mode a quoted CopyIn whose
// connection has not resolved the mode requires that probe inside its
// transaction, so a server-side probe failure aborts the transaction; declare
// a concrete mode to validate before BEGIN. Generated identifiers use
// backticks in B mode and double quotes in PG, A, C and D. A B-mode name that
// contains a backtick is written as a U&"..." identifier because B mode's
// backtick syntax cannot escape one.
//
// Placeholders stay independent: numbered $1, $2, ... are used in every mode
// and SQL is passed through unchanged. The driver does not rewrite ? or :name,
// because those client conventions collide with SQL syntax and B mode's
// question-mark binding depends on a dolphin session setting.
//
// # Server version
//
// openGauss keeps a PostgreSQL-compatible server_version (9.2.4), so the product
// release is read from the banner of SELECT version() instead. DetectServerVersion
// runs that query once on a session taken with db.Conn and caches the parsed
// product, major, minor and patch on the physical connection. It is refused
// inside a transaction, where a failed probe would abort the caller's work.
//
// # Vector types
//
// The 7.x kernel declares vector, halfvec and sparsevec, and the driver names
// their OIDs without a catalog lookup. A 6.x dataVec extension installs the same
// type names with other OIDs, so DetectVectorTypes reads the OIDs from
// pg_catalog.pg_type and caches their names on the physical connection, which
// makes ColumnTypeDatabaseTypeName report the type there too. The cache belongs
// to one session: call it on the db.Conn that runs the vector queries, and call
// it again after a reconnect. It is refused inside a transaction for the same
// reason as the version probe.
//
// Setting vector_types=auto in the DSN runs the same probe once when a physical
// connection is opened. The default off keeps connecting free of the extra round
// trip. A failed auto probe leaves the names unknown rather than failing the
// connection, unless the session itself was left unusable. The probe is version
// independent: a 5.x server returns no rows, a 6.x dataVec server returns its
// OIDs, and a 7.x kernel returns the built-in ones.
//
// # Custom TLS
//
// RegisterTLSConfig associates a *tls.Config with a name that can be used as
// the sslmode value. The config is cloned for every physical connection, its
// ServerName is used when set and otherwise filled from the target, and the
// sslrootcert, sslcert and sslkey parameters are not applied to it.
//
// # Custom dialer
//
// NewConnectorWithDialer is NewConnector with a caller-supplied DialFunc used
// for every connection attempt, including TLS fallbacks and later targets.
// A nil dial means net.Dialer; a CancelRequest still reaches the recorded peer
// directly.
//
// # GSSAPI authentication
//
// RegisterGSSProvider supplies the GSSAPI context used for AuthenticationGSS.
// The driver frames the provider's tokens but does not implement Kerberos
// itself. krbsrvname overrides the service name, which defaults to postgres,
// and krbspn names an explicit service principal. Requests 9 (SSPI) and 12
// (Lite SHA256_RFC) remain unsupported.
//
// # Values
//
// Parameters and results use the server's text representation. The driver
// requests client_encoding=UTF8, so the server transcodes text to UTF-8; a
// session that reports any other client encoding than UTF8 or SQL_ASCII is
// rejected at startup, and a runtime change marks the session unusable. A
// session that never reports client_encoding is treated as UTF8. SQL_ASCII
// sessions pass bytes through unchanged, so their text may not be valid UTF-8.
// A parameter is converted to text as follows: string passes through
// unchanged, []byte is a bytea value sent in the "\x" hex form, int64 and
// float64 use their decimal form, bool becomes 1 or 0, time.Time uses an ISO
// timestamp with its zone offset, and nil is SQL NULL. A uint64 or uint
// argument becomes an int64 when it fits and otherwise its decimal text, so a
// value above math.MaxInt64 reaches a numeric column instead of failing in
// database/sql's parameter converter; a bigint column still rejects it with the
// server's range error. Use a string for a text parameter.
//
// Results are decoded by the type OID reported for each column: bool becomes
// bool, int2/int4/int8/oid become int64, float4/float8 become float64 (NaN and
// Infinity included), bytea becomes []byte, and date/timestamp/timestamptz
// become time.Time. Every other type, including numeric, JSON, UUID, intervals,
// arrays, enums, domains and unknown OIDs, is returned as the exact server text
// so precision and representation are preserved. A value whose text is not in
// the expected shape, such as infinity, a BC date or an undecodable bytea
// escape, is also returned as text rather than guessed.
//
// ColumnTypes reports the database type name, the Go scan type that this
// mapping produces, the declared length of a varchar, char, bit or varbit
// column, and the precision and scale of a numeric column, both taken from the
// type modifier in the result description. A negative numeric scale, which
// A-compatibility mode on 6.0 and later can declare, is preserved. Nullability
// is not looked up in the catalog, so it stays unknown: reporting it would add a
// per-statement catalog query, and an ORM reads information_schema.columns or
// pg_attribute itself.
//
// # Arrays
//
// Array returns a driver.Valuer and sql.Scanner pair for a slice or array,
// like lib/pq's pq.Array. Encoding accepts the typed slices ([]bool,
// []float32, []float64, []int32, []int64, []string and [][]byte) and any
// other slice or array through GenericArray; a multidimensional value is
// written as nested braces. Scanning accepts one dimension: the typed slices
// decode their own elements, and GenericArray accepts a slice whose element
// type is a sql.Scanner (such as sql.NullInt64) or a primitive kind. A NULL
// element is an error for the typed slices; use GenericArray with a nullable
// element type when the server may return one. An element type implementing
// ArrayDelimiter overrides the comma separator.
//
// A bare string or []byte scan of an array column still receives the server's
// array text, and a multidimensional array is never decoded into a Go slice.
//
// # Multiple statements
//
// A statement executed directly on the connection without parameters is sent
// with the simple query protocol, which the server may run as several
// statements separated by semicolons. The query returns the rows of the first
// statement that produces them; Rows.NextResultSet advances to the following
// sets even when the current one has unread rows, and statements without rows
// such as SET or an INSERT without RETURNING are skipped. Always Close the
// rows: before the last set it drains the remaining sets, so the session stays
// reusable. Prepared statements always use the extended protocol, which carries
// exactly one statement.
//
// # Session-scoped helpers
//
// CopyIn streams rows into a table inside a transaction with COPY ... FROM
// STDIN, using the default text format. CopyInWithOptions selects CopyFormatCSV
// or CopyFormatBinary instead. In CSV a nil value is the unquoted NULL string,
// an empty string is quoted so it cannot read as NULL, and Header asks the
// server to expect a header line that the caller writes as its first row. In
// binary every field must be the value's binary representation as []byte or
// string, and nil is NULL, because the COPY protocol carries no type OIDs; the
// driver writes the PGCOPY header once and the trailer when the stream ends. A
// COPY ... FROM STDIN statement prepared by the caller is read with the options
// it states, and an option the encoder cannot write is refused when the
// statement is prepared.
//
// A table, column or listener channel name that is a simple lower-case
// identifier is written without quotes, because a B (MySQL) database reads a
// double-quoted token as a string. A name that needs quoting resolves the
// compatibility mode: B mode gets backticks (or a U&"..." identifier when the
// name contains a backtick) and PG, A, C and D keep standard double quotes.
// Auto CopyIn probes sql_compatibility only when a name needs
// quoting, while auto Listener resolves once when its dedicated session opens;
// an explicit mode was validated when the connection opened. A failed or
// unsupported probe is returned instead of guessed.
//
// The inverse direction is read through QueryContext: a COPY ... TO STDOUT
// statement returns rows whose columns are reported as column1..columnN and
// whose values are strings, with NULL as nil. The default text format and CSV
// are decoded: FORMAT csv is supported with the HEADER, DELIMITER, QUOTE,
// ESCAPE and NULL options, in the WITH (...) form and in the legacy bare form.
// A FORMAT binary statement returns every field as []byte holding the server's
// binary value, with NULL as nil, because the COPY protocol carries no type
// OIDs. FORCE_QUOTE is accepted, since it only adds quotes the CSV decoder
// already handles, while FORCE_NOT_NULL and FORCE_NULL are refused because they
// change how an empty field reads and the protocol carries no column names to
// apply them to. An ENCODING value is accepted only when it names the UTF-8 or
// SQL_ASCII text the driver exchanges, and any other option the decoder cannot
// honour is refused when the statement is issued rather than read under the
// wrong rules.
//
// NewListener keeps one dedicated session for LISTEN/NOTIFY and reconnects it
// after a failure, re-registering the channels it had accepted. It is separate
// from the sql.DB pool because a notification belongs to the session that
// registered for it.
//
// ExecuteMultiSearch runs one vector query per argument set on sessions taken
// from the caller's pool, applies scan parameters such as hnsw_ef_search to
// each pinned session, restores them afterwards, preserves the input order and
// reports a failure per argument set.
//
// # NOTICE messages
//
// Config.NoticeHandler receives NOTICE and WARNING messages on pooled
// connections. It is nil by default, which discards them as before. Assign it
// on a Config and build the Connector with NewConnectorFromConfig; a DSN
// cannot carry the callback. The handler runs on the connection's reading
// goroutine, so it must return quickly and must not use the same connection.
// Listener has its own SetNoticeHandler for its dedicated session.
//
// # Logical replication
//
// CreateLogicalSlot, DropLogicalSlot, ReadLogicalChanges and
// PeekLogicalChanges wrap the documented SQL logical decoding functions.
// They are ordinary SQL calls on a *sql.DB, not the streaming replication
// protocol: the server needs wal_level=logical, a free slot and an account
// with replication rights. ReadLogicalChanges consumes the slot's changes;
// PeekLogicalChanges leaves them for the next read. The plugin's output stays
// text in LogicalChange.Data (mppdb_decoding returns BEGIN/JSON/COMMIT lines,
// wal2json returns JSON).
//
// # Quoting helpers
//
// QuoteIdentifier returns a standard double-quoted identifier and QuoteLiteral
// an E-string literal. A B-mode database reads a double-quoted identifier as
// a string, so a caller that targets B mode must use backticks itself (or
// U&"..." when the name contains a backtick); the driver's own CopyIn and
// Listener helpers select the form from the resolved compatibility mode.
//
// # Binary results
//
// Config.PreparedBinaryResults asks for the server's binary result format on
// prepared statements for int2, int4, int8, bytea and uuid. One-shot queries
// and unsupported types stay in text format, and the decoded Go values are
// the same as the text path (int64, []byte and the canonical uuid string).
//
// # Logging
//
// Config.Logger is a *slog.Logger; nil (the default) keeps the driver silent.
// It is copied to each physical connection and records connection lifecycle,
// prepare, query and command events with the driver name, backend connection
// id, stage, duration and SQLSTATE. Passwords, DSN text and SQL text are never
// logged. Assign it before NewConnectorFromConfig; a DSN cannot carry it.
//
// # Capability discovery
//
// DetectCapabilities returns a per-session report with each capability in
// available, unavailable or unknown state plus its evidence: server version,
// hstore, vector types, logical decoding, LISTEN/NOTIFY and COPY progress.
// The report is cached on the physical connection. Missing catalog privileges
// leave a capability unknown; a transaction or open COPY stream is refused
// before probing. LogicalDecoding describes wal_level and
// max_replication_slots, not whether the current account may create a slot.
//
// # hstore and null time
//
// The hstore subpackage's Hstore implements sql.Scanner and driver.Valuer for
// the server's hstore text representation; a nil Map is SQL NULL and an empty
// Map is an empty hstore. NullTime is the nullable time.Time scanner/valuer.
// EnableInfinityTs maps the server's infinity and -infinity timestamp text to
// Go times on decode and encode; FormatTimestamp and ParseTimestamp expose the
// server's timestamp text format. Without EnableInfinityTs, infinity and BC
// timestamp text stays text rather than being guessed.
package opengauss

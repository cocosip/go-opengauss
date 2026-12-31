# go-opengauss

A pure-Go [`database/sql`](https://pkg.go.dev/database/sql) driver for
[openGauss](https://opengauss.org/). It speaks the native openGauss wire
protocol (3.51) with no cgo, no external client libraries and no C compiler at
build time.

Implementation and offline protocol tests are complete for the features below,
including the SQL compatibility mode declaration (`Config.CompatibilityMode` and
`compatibilityMode`) and mode-aware quoted identifiers (`CopyIn` and `Listener`,
using backticks in B mode or `U&"..."` when a B-mode name contains a backtick).
Live acceptance covers openGauss 7.0.0 in the PG, A, B, C and D compatibility
modes. On 2026-12-30 the 31-function live suite (29 core cases plus two opt-in
authentication and client-certificate cases) ran in all five mode databases
over `sslmode=verify-full` with the server CA: with the thread pool temporarily
off, 30 passed per database and only the opt-in client-certificate case
skipped. The core cases include notifications; MD5, MD5-SHA256 and SM3
authentication and mutual TLS also passed with temporary server accounts and
certificates, and the original configuration was restored. 5.x/6.x builds and
HA remain open; thread-pool mode rejects LISTEN. See
[docs/live-acceptance.md](docs/live-acceptance.md) for the runbook and exact
acceptance record, [docs/feature-matrix.md](docs/feature-matrix.md) for the
feature matrix, and [docs/changelog.md](docs/changelog.md) for release history.

## Requirements

- A Go toolchain matching or newer than the version declared in [go.mod](go.mod).
- Any openGauss build that accepts protocol 3.51, SHA256, MD5-SHA256, SM3, MD5
  or cleartext password authentication.

## Install

```sh
go get github.com/cocosip/go-opengauss
```

The module is public and recorded by `sum.golang.org`, so the default
`GOSUMDB`, `GOPRIVATE` and `GOFLAGS` settings install it; no `GOSUMDB=off` or
`GOPRIVATE=github.com/cocosip/*` workaround is needed. A first lookup of a
brand-new tag can answer 404 for a few minutes while `sum.golang.org` records
it; retrying after a few minutes verifies normally.

## Usage

Register the driver with a blank import and open a database:

```go
import (
	"context"
	"database/sql"
	"time"

	_ "github.com/cocosip/go-opengauss"
)

db, err := sql.Open("opengauss", "host=127.0.0.1 port=5432 user=app password=secret dbname=app sslmode=prefer")
if err != nil {
	return err
}
defer db.Close()

ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
defer cancel()
if err := db.PingContext(ctx); err != nil {
	return err
}
```

When configuration should be resolved before the first connection, build a
Connector and hand it to `sql.OpenDB`:

```go
connector, err := opengauss.NewConnector(dsn)
if err != nil {
	return err
}
db := sql.OpenDB(connector)
```

`NewConnector` validates local configuration and TLS material without
contacting the server; dial, TLS, authentication and session errors surface on
`PingContext` or the first statement.

`ParseDSN` resolves the same DSN and returns the effective settings without
creating a Connector, so configuration can be validated and inspected before a
pool exists:

```go
cfg, err := opengauss.ParseDSN(dsn)
if err != nil {
	return err
}
log.Printf("connecting as %s to %s", cfg.User, cfg.Database)
```

When the settings already exist as a struct, `NewConnectorFromConfig` builds the
Connector without rendering a DSN. It applies the same defaults and checks as
`ParseDSN`, and loads local TLS material the same way as `NewConnector`. The
structured `Config` also exposes `Passfile` and `SSLPassword`, so a passfile
lookup and an encrypted `sslkey` can be configured without a DSN:

```go
connector, err := opengauss.NewConnectorFromConfig(opengauss.Config{
	Host:     "127.0.0.1",
	Port:     5432,
	User:     "app",
	Password: "secret",
	Database: "app",
	SSLMode:  opengauss.SSLModeDisable,
})
if err != nil {
	return err
}
db := sql.OpenDB(connector)
```

## Configuration

Both libpq keyword/value DSNs and URLs (`postgres://`, `postgresql://`,
`opengauss://`) are accepted. Precedence is DSN > service file > environment >
`.pgpass`, as in libpq.

| Parameter | Meaning |
| --- | --- |
| `host`, `port` | Target list. A host starting with `/` is a Unix-domain socket directory. |
| `user`, `password` | Login credentials. `user` defaults to the OS user name, as in libpq; `password` falls back to the passfile. `NewConnectorFromConfig` keeps requiring an explicit `User`. |
| `dbname`, `database` | Database name; defaults to the user name. |
| `sslmode` | `disable`, `allow`, `prefer` (default), `require`, `verify-ca`, `verify-full`, or a name registered with `RegisterTLSConfig`. |
| `sslrootcert`, `sslcert`, `sslkey` | CA file and client certificate key pair. |
| `sslinline` | `true`/`1` or `false`/`0`; treat `sslrootcert`, `sslcert` and `sslkey` values as PEM data, not paths. |
| `sslpassword` | Passphrase for an RFC 1423 encrypted `sslkey`. |
| `connect_timeout` | Per-target connect and startup timeout in seconds. |
| `target_session_attrs` | `any`, `read-write`, `read-only`, `primary`, `standby`, `prefer-standby`. |
| `vector_types` | `off` (default) or `auto`; `auto` probes the vector family OIDs once per physical connection. |
| `compatibilityMode` | `auto` (default), `A`, `B`, `C`, `PG` or `D`; declares the database SQL compatibility mode. The option name is case-insensitive and `compatibility_mode` is the only alias; values are case-insensitive. |
| `application_name`, `fallback_application_name` | Startup `application_name`. |
| `options` | Startup `options` command-line string. |
| `krbsrvname`, `krbspn` | GSSAPI service name (default `postgres`) and an explicit service principal. |
| `service`, `passfile` | Service file name and passfile path. |
| any other key | A startup runtime parameter, such as `TimeZone` or `search_path`; the server validates the name. |

Environment variables: `PGHOST`, `PGPORT`, `PGDATABASE`, `PGUSER`,
`PGPASSWORD`, `PGSSLMODE`, `PGSSLROOTCERT`, `PGSSLCERT`, `PGSSLKEY`,
`PGCONNECT_TIMEOUT`, `PGTARGETSESSIONATTRS`, `PGAPPNAME`, `PGOPTIONS`,
`PGSERVICE`, `PGSERVICEFILE`, `PGPASSFILE`. `PGPASSWORD` takes precedence over
the passfile; a passfile entry supplies a password only when nothing else does.

A key that the driver does not implement is sent to the server as a startup
runtime parameter, as the upstream driver's `RuntimeParams` does, so a DSN
migrated from lib/pq or pgx keeps working with `TimeZone`, `search_path` or
`DateStyle`; the server validates the name when the connection starts. The
libpq connection keywords that the server cannot accept are still rejected with
an explicit local error instead of being ignored: `sslcrl`, `sslcrldir`,
`sslcompression`, `sslsni`, `ssl_min_protocol_version`,
`ssl_max_protocol_version`, `gssencmode`, `gsslib`, `requirepeer`,
`channel_binding`, `hostaddr`, `keepalives*`, `tcp_user_timeout`,
`load_balance_hosts`, `replication` and `client_encoding`. `sslcert` material
without its counterpart is rejected too.

`compatibilityMode` describes the database's fixed SQL compatibility mode; it
never changes the wire protocol or sets the server's mode. It is a driver
setting and is not sent as a startup runtime parameter. Values are
case-insensitive. Other spellings such as `mode` or `compatibleMode` are not
aliases; like any other unknown DSN key they are sent as startup runtime
parameters and never select the driver's compatibility mode. An explicit
concrete mode is validated against
`SHOW sql_compatibility` when the physical connection opens; a mismatch fails
with both values. A DSN declaration overrides a service-file declaration even
when the two use different accepted spellings. Conflicting alias spellings in
the DSN fail locally; conflicting aliases in a service section fail when the
DSN does not override the mode. One connector rejects two different modes
reported by its connections, and an empty, unknown or `auto` server report is
refused rather than guessed.

Under `auto`, the driver reads and caches the server mode per physical
connection only when generated SQL needs it. `CopyIn`/`CopyInWithOptions` probe
only when a table, schema or column name needs quoting, so simple lower-case
names and ordinary `$n` queries skip the probe. `Listener` is a dedicated
mode-aware session: auto resolves the mode once when that session opens (and
again after reconnect), before any channel command, so a simple first channel
still shares that one session-open probe. A quoted identifier uses backticks
in B mode and standard double quotes in PG, A, C and D modes. A B-mode name
containing a backtick uses a U&"..." identifier, because B mode's backtick
syntax cannot escape embedded backticks. When a quoted
`CopyIn` is the first auto-mode need on an unresolved connection, its probe
runs on the transaction's pinned session after `BEGIN`; a server-side probe
failure aborts that transaction. Declare a concrete `compatibilityMode` to
validate before any transaction starts.

SQL placeholders are `$1`, `$2`, ... in every compatibility mode. The driver
sends SQL unchanged and does **not** rewrite `?` or `:name`. Those are client
API conventions, not wire-protocol requirements: `?` can also be a JSONB
operator, and in B mode it becomes a parameter marker only when a session
setting such as dolphin's compatibility switch is enabled. Choosing a
different placeholder style by database mode would therefore change SQL
meaning or depend on session state. Continue to emit numbered `$n`
placeholders from application SQL and ORM dialects.

`vector_types=auto` runs one `pg_catalog.pg_type` query after the session is
ready and caches the result on that physical connection. A 5.x server, or a
6.x/7.x server without a vector type, returns no rows; a failed probe leaves the
type names unknown instead of blocking the connection. The default `off` keeps
connecting free of the extra round trip; call `DetectVectorTypes` explicitly in
that mode. A session taken with `db.Conn` keeps its cache; a replacement session
starts unknown.

Examples:

```text
host=db1,db2 port=5432,5433 user=app dbname=app sslmode=verify-ca sslrootcert=/etc/ssl/root.crt
postgres://app:secret@db1:5432/app?sslmode=prefer
host=/var/run/postgresql user=app dbname=app
```

For a TLS policy that the DSN cannot express, register a `*tls.Config` and use
its name as `sslmode`:

```go
opengauss.RegisterTLSConfig("app", &tls.Config{RootCAs: roots})
db, err := sql.Open("opengauss", "host=... user=... dbname=... sslmode=app")
```

The registered config is cloned for every physical connection; an empty
`ServerName` is filled from the target, and the per-connection certificate
parameters are not layered on top.

For a custom network path, use `NewConnectorWithDialer`; the dialer receives
the target network (`tcp` or `unix`) and address for every connection attempt,
including TLS fallbacks and later targets.

## Value mapping

Text is the only wire format the driver uses, so the Go type of a parameter
decides how it is written and the declared type of a result column decides how
its text is returned.

| Value | Direction | Works | Fails |
| --- | --- | --- | --- |
| `[]byte` | parameter | `[]byte{0x00, 0xff}` is sent as `\x00ff`, so it stores two bytes in a `bytea` column | a `[]byte` is a bytea value, so a `text` column receives the literal `\x00ff`; pass a `string` for text |
| `numeric`, `json`, `jsonb`, `uuid`, `interval`, `vector` | result | `SELECT 123.45::numeric` scans into `string` as `123.45`, `SELECT '{"a":1}'::jsonb` as its exact text | `SELECT 1.5::numeric` cannot scan into `int64`; decode JSON with `encoding/json` and parse `numeric` yourself before narrowing it |
| generated key | result metadata | `INSERT ... RETURNING id` through `QueryRowContext` returns the key | `res.LastInsertId()` returns `opengauss: LastInsertId is not supported; use INSERT ... RETURNING` |
| `uint64` above `math.MaxInt64` | parameter | a `numeric(20,0)` column stores `18446744073709551615` unchanged, and `WHERE v = $1` matches it | a `bigint` column rejects it with SQLSTATE 22003 (numeric value out of range) from the server, not with a client-side conversion error |
| array or slice | parameter and result | `opengauss.Array([]int64{1, 2, 3})` binds `{1,2,3}` to a `bigint[]` parameter, and `Scan(opengauss.Array(&ids))` decodes the server's array text | a `float64` element cannot be scanned into `Int64Array`; a NULL element makes a typed slice report an error |

A `uint64` or `uint` that fits in `int64` is still sent as an `int64`, and
`string`, `time.Time`, `bool` and `int64` behave as before. A `[]byte`
parameter is now a bytea value, as in lib/pq and pgx; a value previously
written by hand as `\x` text should be passed as raw bytes instead.

### Arrays

`Array` returns a `driver.Valuer` and `sql.Scanner` pair, like lib/pq's
`pq.Array`. Encoding accepts `[]bool`, `[]float32`, `[]float64`, `[]int32`,
`[]int64`, `[]string`, `[][]byte` and any other slice or array (through
`GenericArray`); a multidimensional value is written as nested braces. Scanning
accepts one dimension: the typed slices decode their own elements, and
`GenericArray` accepts a slice whose element type is a `sql.Scanner` (such as
`sql.NullInt64`) or a primitive (`string`, integer, float, `bool`, `[]byte`).
The typed slices report a NULL element as an error; use `GenericArray` with a
nullable element type when the server may return one. A type implementing
`ArrayDelimiter` overrides the `,` separator.

```go
ids := []int64{235, 401}
rows, err := db.QueryContext(ctx, `SELECT id FROM t WHERE id = ANY($1)`, opengauss.Array(ids))

var found []int64
err = db.QueryRowContext(ctx, `SELECT ARRAY[1, 2, 3]::int8[]`).Scan(opengauss.Array(&found))
```

Multidimensional arrays can be encoded but not scanned; the protocol reports no
element type for the extra dimensions, so the driver does not guess.

## Server versions

One binary targets openGauss 5.x, 6.x and 7.x. There is no version switch in the
DSN: 5.0.0 and 6.0.0 both declare protocol 3.51 with the same authentication
request codes, and the core path does not branch on the server version.
Capabilities that differ are probed from the server:

- the product release comes from `SELECT version()` (`DetectServerVersion`),
  because `server_version` stays PostgreSQL-compatible (9.2.4 on 7.0);
- the vector family OIDs come from `pg_catalog.pg_type` (`DetectVectorTypes`, or
  `vector_types=auto` for a probe at connect time);
- the optional-feature state comes from `DetectCapabilities`: version, hstore,
  vector types, logical decoding, LISTEN/NOTIFY and COPY progress each report
  available, unavailable or unknown with evidence, cached per physical session;
- new SQL is passed through, and the server decides whether it can run it.

Live evidence currently covers 7.0.0 in PG, A, B, C and D compatibility modes,
including TLS `verify-full` and `sslmode=require` with the server CA, mutual
TLS, MD5/SHA256/MD5-SHA256/SM3 authentication, logical decoding, COPY progress,
notifications with the thread pool temporarily off, and the 2026-12-30 full
suite. 5.x and 6.x runs still need their own endpoints; a 6.x dataVec build may
use OIDs other than the 7.x kernel types, which the catalog probe handles.

## Features

- Authentication: cleartext, MD5, SHA256 (stored as plain, md5 or sha256),
  MD5-SHA256 and SM3. GSSAPI requests 7/8 use the provider registered with
  `RegisterGSSProvider`; Windows SSPI and Lite SHA256_RFC are rejected by method
  name.
- Queries: simple protocol for direct statements, extended protocol for
  prepared statements and parameters, multiple result sets from parameterless
  statement batches, transactions with isolation levels, context cancellation
  with a server-side CancelRequest, and `driver.Validator`/`SessionResetter`
  support for pooled connections.
- TLS: all six `sslmode` values, client certificates, inline PEM material,
  encrypted keys, registered `*tls.Config` policies (`RegisterTLSConfig`) and
  verify-full host-name checks. `verify-full` verifies the certificate chain
  without a host name over a Unix-domain socket, as libpq does. On Unix a
  private key file readable by group or others is rejected, as libpq does.
- Endpoints: multiple hosts tried in order, per-target TLS name checks and
  passfile matching, Unix-domain sockets, custom dialers
  (`NewConnectorWithDialer`) and `target_session_attrs` role selection.
- Values: text parameters and results by default, with opt-in binary results
  for prepared statements (`Config.PreparedBinaryResults`). A `[]byte`
  parameter is a bytea value and is sent in the hex form. The driver decodes
  bool, integers,
  floats, bytea, date, timestamp and timestamptz; every other type, including
  numeric, JSON/JSONB, UUID, enums, domains and vectors, is returned
  as the exact server text. Arrays are returned as text too and decode through
  `Array`. A `uint64` or `uint` parameter above
  `math.MaxInt64` is sent as its decimal text, so a `numeric(20,0)` column
  accepts the full unsigned range. `ColumnTypes` reports declared lengths, numeric
  precision/scale when the server sends a type modifier, and the type name for
  the known scalar types, the array types (named after their element, such as
  `int4[]`) and the 7.x `vector`, `halfvec` and `sparsevec`, or a probed 6.x
  dataVec type of the same name; a
  user-defined type, a domain or an enum reports an empty name rather than a
  guess.
- `CopyIn` streams text rows with `COPY ... FROM STDIN`, and
  `CopyInWithOptions` streams CSV (with `HEADER`, `DELIMITER`, `QUOTE`,
  `ESCAPE` and `NULL`) or binary; a hand-written `COPY ... FROM STDIN` statement
  is read with the options it states. In binary format every field is supplied
  as the raw binary value (`[]byte` or `string`), because the COPY protocol
  carries no type OIDs; a `[]byte` field in a text or CSV row is written as
  bytea hex, like a parameter. `COPY ... TO STDOUT` is read through
  `QueryContext` in text, CSV or binary, where a binary field is returned as the
  raw `[]byte` the server wrote. An `ENCODING` option is accepted when it names
  UTF-8 or SQL_ASCII and refused otherwise, `FORCE_QUOTE` is accepted on output,
  and the per-column `FORCE_NOT_NULL` and `FORCE_NULL` options are refused rather
  than ignored.
- `DetectServerVersion` reads the `SELECT version()` banner once per session and
  reports the product release. openGauss keeps a PostgreSQL-compatible
  `server_version`, so the banner is the value that identifies the build.
- `DetectVectorTypes` reads the `vector`, `halfvec` and `sparsevec` OIDs from
  `pg_catalog.pg_type` and caches their names on the physical session, so
  `ColumnTypeDatabaseTypeName` reports a 6.x dataVec type whose OIDs differ from
  the 7.x kernel types. `vector_types=auto` runs the same probe once at connect
  time; `off` (the default) leaves it to an explicit call.
- `DetectCapabilities` returns a per-session report of version, hstore, vector
  types, logical decoding, LISTEN/NOTIFY and COPY progress. Every capability is
  `available`, `unavailable` or `unknown` with the evidence that produced it.
  Missing catalog privileges leave the capability unknown instead of failing
  the call; a transaction or open COPY stream is refused before any probe.
  LogicalDecoding describes `wal_level` and `max_replication_slots`, not the
  account's right to create a slot.
- `Config.Logger *slog.Logger` receives lifecycle, prepare, query and command
  diagnostics. A nil logger (the default) keeps the driver silent. Records carry
  the driver name, backend connection id, stage, duration and SQLSTATE, and
  never include the password or SQL text. A DSN cannot set it; assign it before
  `NewConnectorFromConfig`.
- `NewListener` keeps a dedicated LISTEN/NOTIFY session and reconnects with
  backoff. Because openGauss delivers a published notification with the next
  statement's response instead of waking an idle client, an idle listening
  session is probed once a second so notifications arrive promptly.
- `ExecuteMultiSearch` runs a vector query per argument set on pinned sessions
  and restores scan parameters afterwards.
- `Config.NoticeHandler` delivers NOTICE and WARNING messages on pooled
  connections; a nil handler discards them. The callback runs on the
  connection's reading goroutine, so it must return quickly and must not use
  the same connection. `Listener.SetNoticeHandler` remains the listening
  session's own hook.
- `CreateLogicalSlot`, `DropLogicalSlot`, `ReadLogicalChanges` and
  `PeekLogicalChanges` wrap the SQL logical decoding functions. They need
  `wal_level=logical`, a free slot and an account with replication rights;
  the change rows keep the output plugin's text in `LogicalChange.Data`.
- `QuoteIdentifier` and `QuoteLiteral` are exported for callers that build SQL
  by hand; `QuoteIdentifier` returns a standard double-quoted identifier, because
  a B-mode database reads that as a string and needs backticks (or `U&"..."`
  when the name contains a backtick).
- `Config.PreparedBinaryResults` opts prepared statements into binary results
  for int2/int4/int8, bytea and uuid; other types and one-shot queries stay
  text, and the decoded Go values match the text path.
- The `hstore` subpackage provides `hstore.Hstore` as a `sql.Scanner` and
  `driver.Valuer` for the server's hstore text form; the extension is installed
  on the 7.0.0 test databases and `TestLiveHstore` round-trips it.
- `NullTime` is a nullable `time.Time` scanner/valuer. `EnableInfinityTs` maps
  the server's infinity timestamps to Go times on decode and encode;
  `FormatTimestamp` and `ParseTimestamp` expose the server timestamp text
  format. Without `EnableInfinityTs`, infinity and BC text stays text.

The logger is configured on `Config`, before the connector is built:

```go
cfg, err := opengauss.ParseDSN(dsn)
if err != nil {
    return err
}
cfg.Logger = slog.New(slog.NewTextHandler(os.Stderr,
    &slog.HandlerOptions{Level: slog.LevelInfo}))
connector, err := opengauss.NewConnectorFromConfig(*cfg)
if err != nil {
    return err
}
db := sql.OpenDB(connector)
```

## Limits

- One live server build (7.0.0) has been recorded, in PG, A, B, C and D modes;
  5.x, 6.x and HA still need live evidence.
- Live TLS now covers `sslmode=require`, `verify-full` against the server CA, a
  `RegisterTLSConfig` policy, an unrelated-root-pool failure and a mismatched
  host name (2026-12-14), plus inline PEM material and an encrypted
  `sslkey`/`sslpassword` (2026-12-15). Mutual TLS is live-covered by the opt-in
  `TestLiveClientCertificate` case (2026-12-30, temporary CA-signed client
  certificate and `cert` HBA rule; a connection without the certificate is
  rejected). See the
  [open coverage](docs/live-acceptance.md#open-coverage).
- `MD5-SHA256` authentication (request 11) carries no iteration count on the
  wire, so the driver uses the openGauss 7.0.0 default of 10000 PBKDF2
  iterations plus the stored encoded iteration suffix. Accounts using a custom
  per-role iteration count, or a Lite build's 2048-iteration variant, are not
  distinguished by request 11.
- `Config.PreparedBinaryResults` opts prepared statements into the server's
  binary result format for int2/int4/int8, bytea and uuid; unsupported types
  and one-shot queries stay text. The decoded Go values match the text path.
  Binary `COPY` is supported in both directions with raw field values.
- `target_session_attrs` other than `any` costs one role probe per connection,
  as the upstream driver's validation does. `prefer-standby` keeps the first
  acceptable server as a fallback instead of re-dialing the list as libpq does,
  so a primary first in the list is used only when no standby is among the
  endpoints; the outcome is the same without a second pass.
- `NewListener` targets 7.x: the 7.0.0 LTS release notes are the first that list
  LISTEN/NOTIFY, and no 5.x/6.x server has been tested. Because openGauss
  delivers a notification with the next response instead of waking an idle
  client, the listener sends an empty statement once a second; many listeners
  add that fixed per-second load, and the behaviour with the thread pool
  enabled is a server restriction: `LISTEN` fails with SQLSTATE 0A000, so a
  listener needs `enable_thread_pool=off`; that path passed live on
  2026-12-14 and in all five compatibility databases on 2026-12-30.
- Closing a `COPY ... TO STDOUT` reader before the end reads and discards the
  remaining data so the transaction stays usable; only a context cancel stops
  the server early.
- A B (MySQL) database reads `"name"` as a string, not an identifier, so
  `CopyIn` and the listener write simple lower-case names bare and quote names
  that need quoting with B-mode backticks (U&"..." when the name contains a
  backtick) or PG/A/C/D double quotes. `CopyIn`
  probes `sql_compatibility` only for a name that needs quoting; `Listener`
  resolves auto mode once when its dedicated session opens, even if its first
  channel is a simple name.
- A vector is bound and read as text, which the official guide also does; a
  typed vector codec is not implemented. The OIDs of the vector family are
  resolved by `DetectVectorTypes` (or `vector_types=auto`), including a 6.x
  dataVec build.
- GSSAPI needs a provider registered with `RegisterGSSProvider`; the module
  ships no Kerberos implementation. Windows integrated logon (SSPI) and Lite
  SHA256_RFC are not implemented.
- The driver registers only the `opengauss` name; the upstream `mogdb` alias
  is not registered.
- A DSN key that is neither a driver setting nor a rejected libpq connection
  keyword becomes a startup runtime parameter, so a typo reaches the server and
  fails at connection time rather than at parse time.
- `LastInsertId` is unsupported, and UUID/JSON values are not decoded into Go
  types (both stay text, as in the upstream driver). Arrays decode only through
  `Array`; a bare `[]byte` scan of an array column receives the server text.
  `ColumnTypeNullable` stays unknown: reporting it needs a
  `pg_attribute` lookup, and the driver does not add a catalog query to every
  statement; an ORM reads `information_schema.columns` itself.

## Testing

```sh
go test ./...
go test -race ./...
golangci-lint run ./...
```

The live acceptance suite runs against a disposable database when
`OPENGAUSS_DSN` is set; set `OPENGAUSS_SSLROOTCERT` to the server CA for
`TestLiveTLS`. The recorded 7.0.0 passes cover PG, A, B, C and D compatibility
modes; 5.x and 6.x still need their own endpoints. A thread-pool server rejects
`LISTEN`, so `TestLiveNotifications` skips there and a test that skips is not a
pass. Two optional cases run only when their variables are set:
`TestLiveAuthenticationVariant` uses `OPENGAUSS_AUTH_DSN` (and optionally
`OPENGAUSS_AUTH_USER`) for a temporary account with a different authentication
exchange, and `TestLiveClientCertificate` uses `OPENGAUSS_MTLS_DSN`,
`OPENGAUSS_MTLS_CERT`, `OPENGAUSS_MTLS_KEY` (and optionally
`OPENGAUSS_MTLS_USER`) for a temporary `cert`-HBA account. The live account
must be able to create tables (and, for the function example, functions) in
`public`: an openGauss database owner may still lack `CREATE` on the `public`
schema and function creation in `public` needs `sysadmin`. When the server is
reachable only through a tunnel, forward a local port to it and point the DSN
at the forward.

```sh
OPENGAUSS_DSN="host=... user=... password=... dbname=..." \
OPENGAUSS_SSLROOTCERT=/path/to/ca.crt \
go test -run '^TestLive' -v ./...
```

## Documentation

- [Driver design and public contract](docs/driver-design.md)
- [Feature matrix, live evidence and F13 research](docs/feature-matrix.md)
- [Live acceptance runbook, result record and open coverage](docs/live-acceptance.md)
- [Changelog and release history](docs/changelog.md)

## License

MIT. See [LICENSE](LICENSE). [NOTICE](NOTICE) reproduces the upstream MIT
notice for the openGauss Go client whose SHA256 exchange the implementation
was verified against.

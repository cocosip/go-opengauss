# go-opengauss

A pure-Go [`database/sql`](https://pkg.go.dev/database/sql) driver for
[openGauss](https://opengauss.org/). It speaks the native openGauss wire
protocol (3.51) with no cgo, no external client libraries and no C compiler at
build time.

This is the first release (`v0.1.0`): implementation and offline protocol tests
are complete for the features below. Live acceptance covers openGauss 7.0.0 in
the A and B compatibility modes (2026-11-27 and 2026-12-01; see the tracker).
5.x/6.x builds, HA and TLS remain open. See
[docs/development-progress.md](docs/development-progress.md) for the exact
acceptance state and [docs/feature-matrix.md](docs/feature-matrix.md) for the
per-version evidence.

## Requirements

- Go 1.26 or newer (`go.mod` declares `go 1.26.0`).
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
it; `v0.1.0` was reported that way and now verifies.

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
`ParseDSN`, and loads local TLS material the same way as `NewConnector`:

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

Both libpq keyword/value DSNs and PostgreSQL-style URLs are accepted.
Precedence is DSN > service file > environment > `.pgpass`, as in libpq.

| Parameter | Meaning |
| --- | --- |
| `host`, `port` | Target list. A host starting with `/` is a Unix-domain socket directory. |
| `user`, `password` | Login credentials. `password` falls back to the passfile. |
| `dbname`, `database` | Database name; defaults to the user name. |
| `sslmode` | `disable`, `allow`, `prefer` (default), `require`, `verify-ca`, `verify-full`. |
| `sslrootcert`, `sslcert`, `sslkey` | CA file and client certificate key pair. |
| `sslinline` | Treat `sslrootcert`, `sslcert` and `sslkey` values as PEM data, not paths. |
| `sslpassword` | Passphrase for an RFC 1423 encrypted `sslkey`. |
| `connect_timeout` | Per-target connect and startup timeout in seconds. |
| `target_session_attrs` | `any`, `read-write`, `read-only`, `primary`, `standby`, `prefer-standby`. |
| `vector_types` | `off` (default) or `auto`; `auto` probes the vector family OIDs once per physical connection. |
| `application_name`, `fallback_application_name` | Startup `application_name`. |
| `options` | Startup `options` command-line string. |
| `krbsrvname`, `krbspn` | GSSAPI service name (default `postgres`) and an explicit service principal. |
| `service`, `passfile` | Service file name and passfile path. |

Environment variables: `PGHOST`, `PGPORT`, `PGDATABASE`, `PGUSER`,
`PGPASSWORD`, `PGSSLMODE`, `PGSSLROOTCERT`, `PGSSLCERT`, `PGSSLKEY`,
`PGCONNECT_TIMEOUT`, `PGTARGETSESSIONATTRS`, `PGAPPNAME`, `PGOPTIONS`,
`PGSERVICE`, `PGSERVICEFILE`, `PGPASSFILE`. `PGPASSWORD` takes precedence over
the passfile; a passfile entry supplies a password only when nothing else does.

Parameters that the driver does not implement are rejected with an explicit
error instead of being ignored. That includes `sslcert` material without its
counterpart, `sslcrl`, `gssencmode` and unknown keys.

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
| `[]byte` | parameter | ``[]byte(`\x68656c6c6f`)`` stores `hello` in a `bytea` column; a `string` in the legacy escape form works too | `[]byte{0x00, 0xff}` is sent as text, so the server rejects it with SQLSTATE 22021 (invalid byte sequence) |
| `numeric`, `json`, `jsonb`, `uuid`, `interval`, `vector` | result | `SELECT 123.45::numeric` scans into `string` as `123.45`, `SELECT '{"a":1}'::jsonb` as its exact text | `SELECT 1.5::numeric` cannot scan into `int64`; decode JSON with `encoding/json` and parse `numeric` yourself before narrowing it |
| generated key | result metadata | `INSERT ... RETURNING id` through `QueryRowContext` returns the key | `res.LastInsertId()` returns `opengauss: LastInsertId is not supported; use INSERT ... RETURNING` |
| `uint64` above `math.MaxInt64` | parameter | a `numeric(20,0)` column stores `18446744073709551615` unchanged, and `WHERE v = $1` matches it | a `bigint` column rejects it with SQLSTATE 22003 (numeric value out of range) from the server, not with a client-side conversion error |

A `uint64` or `uint` that fits in `int64` is still sent as an `int64`, and
`string`, `[]byte`, `time.Time`, `bool` and `int64` behave as before.

## Server versions

One binary targets openGauss 5.x, 6.x and 7.x. There is no version switch in the
DSN: 5.0.0 and 6.0.0 both declare protocol 3.51 with the same authentication
request codes, and the core path does not branch on the server version.
Capabilities that differ are probed from the server:

- the product release comes from `SELECT version()` (`DetectServerVersion`),
  because `server_version` stays PostgreSQL-compatible (9.2.4 on 7.0);
- the vector family OIDs come from `pg_catalog.pg_type` (`DetectVectorTypes`, or
  `vector_types=auto` for a probe at connect time);
- new SQL is passed through, and the server decides whether it can run it.

Live evidence currently covers 7.0.0 in A and B compatibility modes. 5.x and 6.x
runs still need their own endpoints; a 6.x dataVec build may use OIDs other than
the 7.x kernel types, which the catalog probe handles.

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
  without a host name over a Unix-domain socket, as libpq does.
- Endpoints: multiple hosts tried in order, per-target TLS name checks and
  passfile matching, Unix-domain sockets, custom dialers
  (`NewConnectorWithDialer`) and `target_session_attrs` role selection.
- Values: text parameters and results. The driver decodes bool, integers,
  floats, bytea, date, timestamp and timestamptz; every other type, including
  numeric, JSON/JSONB, UUID, arrays, enums, domains and vectors, is returned
  as the exact server text. A `uint64` or `uint` parameter above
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
  carries no type OIDs. `COPY ... TO STDOUT` is read through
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
- `NewListener` keeps a dedicated LISTEN/NOTIFY session and reconnects with
  backoff. Because openGauss delivers a published notification with the next
  statement's response instead of waking an idle client, an idle listening
  session is probed once a second so notifications arrive promptly.
- `ExecuteMultiSearch` runs a vector query per argument set on pinned sessions
  and restores scan parameters afterwards.

## Limits

- Only one live server build (7.0.0) has been recorded, in A and B modes; 5.x,
  6.x and the remaining compatibility modes still need live evidence.
- TLS work and live TLS evidence are deferred (owner's decision, 2026-11-26),
  and the next test environment does not include TLS. The six `sslmode` values,
  client certificates and verification work offline; none has run against a real
  certificate yet. See the
  [deferred scope](docs/development-progress.md#deferred-scope).
- Binary result format is not implemented; results are requested as text. Binary
  `COPY` is supported in both directions with raw field values.
- A vector is bound and read as text, which the official guide also does; a
  typed vector codec is not implemented. The OIDs of the vector family are
  resolved by `DetectVectorTypes` (or `vector_types=auto`), including a 6.x
  dataVec build.
- GSSAPI needs a provider registered with `RegisterGSSProvider`; the module
  ships no Kerberos implementation. Windows integrated logon (SSPI) and Lite
  SHA256_RFC are not implemented.
- The driver registers only the `opengauss` name; the upstream `mogdb` alias
  is not registered.
- `LastInsertId` is unsupported, and array/UUID/JSON values are not decoded
  into Go types. `ColumnTypeNullable` stays unknown: reporting it needs a
  `pg_attribute` lookup, and the driver does not add a catalog query to every
  statement; an ORM reads `information_schema.columns` itself.

## Testing

```sh
go test ./...
go test -race ./...
golangci-lint run ./...
```

The live acceptance suite runs against a disposable database when
`OPENGAUSS_DSN` is set. TLS is not part of the live environment: run with
`sslmode=disable` and record the TLS column as deferred. The recorded 7.0.0
passes cover A and B compatibility modes; 5.x and 6.x still need their own
endpoints.

```sh
OPENGAUSS_DSN="host=... user=... password=... dbname=..." go test -run '^TestLive' -v ./...
```

## Documentation

- [Driver design and public contract](docs/driver-design.md)
- [Feature matrix, live evidence and F13 research](docs/feature-matrix.md)
- [Development tracker and release checks](docs/development-progress.md)
- [Live acceptance runbook](docs/live-acceptance.md)

## License

MIT. See [LICENSE](LICENSE). [NOTICE](NOTICE) reproduces the upstream MIT
notice for the openGauss Go client whose SHA256 exchange the implementation
was verified against.

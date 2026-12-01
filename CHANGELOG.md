# Changelog

Notable changes to `github.com/cocosip/go-opengauss`. Releases are git tags on
the module root, so a consumer pins one with `go get
github.com/cocosip/go-opengauss@<version>`.

## Unreleased

### Fixed

- `ExecuteMultiSearch` accepts a `uint64` or `uint` session parameter above
  `math.MaxInt64`: the value reaches `set_config` as its decimal text, the same
  rule the driver applies to a SQL parameter, instead of failing in
  `database/sql`'s converter. Every other type keeps the previous conversion
  path. Covered by `TestExecuteMultiSearchAcceptsLargeUint64ScanParameter`.

## v0.1.1 — 2026-12-01

### Fixed

- **`uint64` and `uint` arguments above `math.MaxInt64` are accepted.** The
  driver now implements `driver.NamedValueChecker` on `*conn` and on `*stmt`, so
  `database/sql` no longer stops a value with the high bit set at
  `sql: converting argument $1 type: uint64 values with high bit set are not
  supported` before the driver sees it. A value above `math.MaxInt64` is sent as
  its decimal text: a `numeric` column stores it unchanged, and a `bigint`
  column reports the server's range error (SQLSTATE 22003) instead of a
  client-side conversion error. A value that fits in `int64` is still sent as an
  `int64`. Nothing else changes: `[]byte` is still sent as text, and `string`,
  `time.Time`, `bool` and `int64` keep their existing path, because every other
  type returns `driver.ErrSkip`.
- This is the release that removes the text workaround a GORM dialect needed for
  `uint64` columns. Covered by `TestCheckNamedValueUnsignedIntegers`, which
  drives both checkers directly, `TestUnsignedArgumentsReachTheServerAsText`,
  which runs the whole `database/sql` path against the scripted peer, and
  `TestLiveUint64Parameters`, which runs the required statements against a real
  openGauss server.

### Added

- `ParseDSN` resolves a DSN exactly as `NewConnector` does — keyword/value and
  URL forms, the service file, the environment, the passfile and local TLS
  material — and returns the resolved settings without opening a connection, so
  configuration can be validated and inspected before a pool exists.
- `NewConnectorFromConfig` builds a Connector from a `Config` without rendering
  a DSN. It applies the same defaults and cross-field checks as `ParseDSN` — a
  missing user, an unsupported `sslmode`, `target_session_attrs` or
  `vector_types`, a half-specified certificate pair, an invalid target, a
  negative `connect_timeout` or a NUL byte are rejected at construction — and
  loads local TLS material as `NewConnector` does. `Targets` is authoritative
  when set; otherwise `Host` and `Port` (default localhost:5432) are expanded
  into targets. Covered by `TestNewConnectorFromConfig`,
  `TestNewConnectorFromConfigRejectsInvalidSettings`,
  `TestNewConnectorFromConfigFromParseDSN` and
  `TestNewConnectorFromConfigConnects`.
- README section "Value mapping": the `[]byte`-is-text rule for `bytea`, the
  text representation of `numeric`/JSON/UUID/interval/vector results, the
  unsupported `LastInsertId` and the generated-key route, and the `uint64`
  boundary, each with a working and a failing example.

### Install

- `v0.1.1` needs no installation workaround: no `GOSUMDB=off` and no
  `GOPRIVATE=github.com/cocosip/*`. The module is public, its path is exactly
  `github.com/cocosip/go-opengauss`, and `sum.golang.org` records `v0.1.0` and
  `v0.1.1` (each lookup answers 200 with the module and `go.mod` hashes). The
  404 reported for `v0.1.0` was the transient state of a brand-new module
  record; `v0.1.1` showed the same first-lookup state. A module mirror such as
  `goproxy.cn`, and `proxy.golang.org` itself, can answer `@v/<version>.info`
  with 404 for a while after a tag is pushed, while it refetches the origin;
  retrying the same command after a few minutes is the fix, and no driver or
  consumer setting changes it. The release check for each tag is `go mod
  download github.com/cocosip/go-opengauss@<version>` in an empty module with
  no `GOPRIVATE`, `GONOSUMDB` or `GOSUMDB` configuration.

### Documented limitations

- `ColumnTypeNullable` stays unknown. `RowDescription` carries the table OID and
  attribute number but no not-null flag, so reporting it would add a catalog
  query per statement; an ORM reads `information_schema.columns` itself.

## v0.1.0 — 2026-12-01

First release: pure-Go `database/sql` driver for openGauss with the native
protocol (3.51), SHA256/MD5/SHA256/SM3/GSSAPI authentication, simple and
extended query protocols, prepared statements, multiple result sets, COPY in
both directions, LISTEN/NOTIFY, TLS policies and vector helpers. Live
acceptance covers openGauss 7.0.0 in the A and B compatibility modes; see
`docs/development-progress.md`.

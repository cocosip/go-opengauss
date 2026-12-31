# Changelog

Notable changes to `github.com/cocosip/go-opengauss`. Releases are git tags on
the module root, so a consumer pins one with `go get
github.com/cocosip/go-opengauss@<version>`.

## v0.5.0 — 2026-12-31

Released from the tree that passed the 31-function live suite on openGauss
7.0.0 build 2397a86f in PG, A, B, C and D modes (the thread pool was
temporarily disabled to cover notifications). This release exports
`Config.Passfile` and `Config.SSLPassword`, corrects the MD5-SHA256 proof for
authentication request 11, and broadens offline and opt-in live coverage.

### Added

- **Structured `Config` fields for passfile and encrypted keys.** `Config.Passfile`
  and `Config.SSLPassword` are exported, so `NewConnectorFromConfig` can now
  express the same passfile and RFC 1423 encrypted `sslkey` settings that the
  DSN parser accepts. An explicit non-empty `Passfile` is validated against the
  first target at construction, while an explicit `Password` keeps precedence.
- **Test coverage for the remaining documented surfaces.** Added fake-peer
  tests for `CreateLogicalSlot`, `DropLogicalSlot`, `ReadLogicalChanges` and
  `PeekLogicalChanges` (validation, query/args, scan, rows and server errors),
  an isolated subprocess test for `EnableInfinityTs` decode/encode mapping, a
  live `TestLiveTargetSessionAttrs` case, direct tests for the legacy
  `driver.Driver`/`driver.Conn`/`driver.Stmt`/`copyStmt` methods, logging
  failure paths with SQLSTATE and no SQL text, and stronger `internal/proto`
  and `hstore` edge coverage. The full `TestLive` suite now has 31 functions:
  29 core cases plus the opt-in `TestLiveAuthenticationVariant` and
  `TestLiveClientCertificate` cases, which skip unless their environment
  variables are set.

### Fixed

- **MD5-SHA256 (request 11) authentication against openGauss 7.0.0.** Request
  11 carries no iteration count; the server verifies the proof against the
  stored SHA-256 value, which uses the 10000-iteration PBKDF2 default and an
  11-byte encoded iteration suffix. The driver now derives the key with 10000
  iterations and appends `encode_iteration(10000)` before the MD5 salt, as
  `crypt.cpp`/`sha2.cpp` do. Live-verified by
  `TestLiveAuthenticationVariant` using a temporary md5-HBA user; custom
  per-role iteration counts and Lite's 2048-iteration variant are not
  inferable from request 11 and remain untested.

### Documentation

- Updated the live acceptance record and feature matrix: single-node
  `target_session_attrs` is now live-covered by `TestLiveTargetSessionAttrs`;
  primary/standby HA endpoints remain open. The 2026-12-30 run also recorded
  the full `TestLive` suite in PG, A, B, C and D databases, the MD5,
  SHA256, MD5-SHA256 and SM3 authentication variants, mutual-TLS client
  certificates and notifications with `enable_thread_pool=off`. The temporary
  HBA/GUC changes and users/certificates were removed and the original
  configuration was restored.
- Removed the obsolete `docs/development-progress.md` tracker. Its live run
  history and remaining coverage gaps now live in the
  [live acceptance runbook](live-acceptance.md).

## v0.4.0 — 2026-12-22

### Changed

- **Minimum Go toolchain raised to 1.27.0.** `go.mod` now declares
  `go 1.27.0`; consumers must build with Go 1.27.0 or newer. CI keeps using
  the Go 1.27.x toolchain, which the pinned
  `golangci-lint` v2.14.0 requires. `go get -t -u ./...` and `go mod tidy`
  leave the module with no external dependencies and no `go.sum`, because the
  driver imports only the standard library and `internal/` packages.
- The upstream pure-Go audit was re-run with Go 1.27.0, `CGO_ENABLED=0` and
  `GOARCH=amd64` against Windows and Linux; `go build -mod=readonly ./...` and
  the dependency listing still succeeded with no CgoFiles for the root module
  and the separate `auth/kerberos` module.

## v0.3.1 — 2026-12-17

### Fixed

- **B-mode identifiers containing backticks.** `CopyIn`/`CopyInWithOptions` and
  `Listener` now emit `U&"..."` identifiers (with doubled backslashes and double
  quotes) when a B-mode identifier itself contains a backtick, because B mode's
  backtick syntax cannot escape an embedded backtick. Covered by
  `TestCopyInSQLIdentifierModes`,
  `TestListenerCommandsQuoteBacktickChannelInBMode`, and the updated
  `TestLiveQuotedIdentifiers`.

## v0.3.0 — 2026-12-17

Released from the tree that passed the 28-case live suite on openGauss 7.0.0
build 2397a86f in PG, A and B modes over TLS `sslmode=require` with the server
CA (27 passed per database; only the thread-pool `TestLiveNotifications` case
skipped). This release adds the SQL compatibility mode declaration and
validation, drains compatibility probes before caching or pinning, and makes
quoted COPY and Listener identifiers follow the resolved mode. It also
documents every supported DSN parameter in the package and README.

### Added

- **SQL compatibility mode declaration.** `Config.CompatibilityMode` and the
  DSN setting `compatibilityMode` accept `auto` (default), `A`, `B`, `C`, `PG`
  and `D`; `compatibility_mode` is accepted as an alias and values are
  case-insensitive. The driver validates the value locally, never sends it as a
  startup parameter, and uses the resolved mode for generated identifier
  quoting (B backticks; PG/A/C/D double quotes). An explicit concrete mode is
  checked against `SHOW sql_compatibility` when a physical connection opens;
  `auto` caches the mode per connection, probing only when a quoted COPY name
  needs it, while the dedicated Listener session resolves auto mode once at
  open. Simple-name COPY and ordinary `$n` queries skip the probe. A quoted
  `CopyIn` that is the first auto-mode need probes on its transaction's pinned
  session after `BEGIN`; a server-side probe failure aborts that transaction,
  so declare a concrete mode to validate before the transaction starts. The
  probe must drain through `ReadyForQuery` before caching or pinning, so an
  incomplete or canceled probe cannot return a usable connection or pin a mode.
  Mismatches and empty/unknown server reports fail explicitly. Offline tests
  cover config parsing, startup-packet omission, auto caching, explicit
  match/mismatch, connector conflicts and Listener quoting;
  `TestLiveCompatibilityMode` passed in PG, A and B databases on openGauss
  7.0.0 build 2397a86f over TLS `sslmode=require` on 2026-12-16.

### Fixed

- **Quoted COPY names no longer guess the quote style.** When a table, column
  or schema name in `CopyIn`/`CopyInWithOptions` needs quoting and the
  `sql_compatibility` probe fails or returns an unsupported mode, the error is
  returned instead of falling back to double quotes. COPY now reuses the
  physical connection's explicit validation or auto-mode cache through an
  internal request marked by a private context value, avoiding a second probe
  inside the transaction. Ordinary `SHOW sql_compatibility` queries are never
  intercepted, and an aborted transaction still reaches the server so SQLSTATE
  `25P02` is preserved. Compatibility-mode aliases now respect DSN precedence
  over service files and conflicting duplicate keyword values fail
  locally rather than silently taking the last value.
  `TestLiveQuotedIdentifiers` also passed in PG, A and B modes in the 2026-12-16
  run.

### Documentation

- Recorded that `$n` placeholders remain canonical in every compatibility mode.
  `compatibilityMode` does not select `?` or `:name`, the driver does not
  rewrite them, and the wire protocol stays fixed. See the README, driver
  design, feature matrix and live acceptance runbook.
- Documented every supported DSN parameter, including defaults, precedence,
  TLS values and runtime-parameter behavior, in the package documentation and
  README. `compatibility_mode` is documented as the only compatibility-mode
  alias; other spellings such as `mode` and `compatibleMode` are not aliases
  and follow the runtime-parameter rule.

## v0.2.0 — 2026-12-15

Released from the tree that passed the 28-case live suite on openGauss 7.0.0
build 2397a86f in PG, A and B modes over TLS `verify-full` (27 passed; the
thread-pool `TestLiveNotifications` case skipped). This release adds slog
logging, per-session capability discovery, hstore, binary prepared results,
timestamp helpers and B-mode quoted identifiers.

### Fixed

- **B-mode COPY and listener identifiers.** `CopyIn`/`CopyInWithOptions` and
  `Listener` now write a simple lower-case identifier without double quotes,
  because a B (MySQL) database reads `"name"` as a string literal and rejected
  `COPY "table"` and `LISTEN "channel"` with SQLSTATE 42601. A name that needs
  quoting (mixed case, a reserved word or punctuation) keeps the standard
  double quotes, which PG and A mode accept; a B-mode database cannot address
  such a name through these helpers. Covered by `TestCopyInSQL` and the
  listener tests, and by the 2026-12-14 B-mode live run.
- **B-mode complex identifiers now use backticks.** When a table, column or
  channel name needs quoting, `CopyIn`/`CopyInWithOptions` and `Listener` probe
  `SHOW sql_compatibility`; B mode gets backticks, PG/A keeps double quotes,
  and a simple lower-case name skips the probe. Covered by
  `TestCopyInSQLIdentifierModes`, `TestListenerCommandsQuoteNamesInBMode` and
  `TestLiveQuotedIdentifiers` (PG, A and B).

### Added

- **Live TLS acceptance.** `TestLiveTLS` connects with `sslmode=require`,
  `verify-full` against the server CA, a `RegisterTLSConfig` policy and a
  custom dialer; it also proves that an unrelated root pool and a mismatched
  host name are rejected. Run it with `OPENGAUSS_SSLROOTCERT` set to the CA
  PEM; the 2026-12-14 run passed on openGauss 7.0.0 build 2397a86f.
- **Logical decoding and COPY progress.** `TestLiveLogicalDecoding` creates an
  `mppdb_decoding` slot, reads a committed INSERT and drops the slot through
  the SQL function interface. `TestLiveCopyProgress` observes an open
  `COPY ... FROM STDIN` in `pg_stat_progress_copy` by relation OID. Both passed
  on the 2026-12-14 server, which runs with `wal_level=logical`.
- **A-mode negative scale and `timetz`.** `TestLiveTypes` checks
  `numeric(10,-2)` metadata in A mode and the text round trip of
  `time with time zone` in all modes.
- **Pooled NOTICE handler.** `Config.NoticeHandler` receives NOTICE and
  WARNING messages on pooled connections; a nil handler keeps discarding
  them. Covered by `TestConnectionNoticeHandler` and
  `TestConnectionWithoutNoticeHandlerStillConsumesNotices`, and live by
  `TestLiveNoticeHandler`.
- **Logical replication helpers.** `CreateLogicalSlot`, `DropLogicalSlot`,
  `ReadLogicalChanges` and `PeekLogicalChanges` wrap the SQL logical decoding
  functions; `TestLiveLogicalDecoding` exercises create, peek, consume and
  drop. The streaming replication protocol remains out of scope.
- **Quote helpers.** `QuoteIdentifier` and `QuoteLiteral` are exported;
  `TestExportedQuoteHelpers` covers the escaping.
- **Prepared binary results.** `Config.PreparedBinaryResults` opts prepared
  statements into the binary result format for int2/int4/int8, bytea and uuid;
  unsupported types and one-shot queries stay text. Covered by
  `TestDecodeBinary`, `TestStmtResultFormats` and
  `TestLivePreparedBinaryResults` (PG, A and B), and by the row-description
  format tests.
- **hstore and NullTime.** The `hstore` subpackage adds `hstore.Hstore` for
  the hstore text form, and `NullTime` is a nullable `time.Time`.
  `EnableInfinityTs`, `FormatTimestamp` and `ParseTimestamp` cover infinity
  timestamp mapping and the server timestamp text format. The infinity
  mapping's decode/encode coverage was completed by a subprocess test in the
  v0.5.0 release; `TestLiveHstore` (PG, A, B) and `TestLiveNullTime` cover the
  live paths.
- **TLS inline material.** `TestLiveTLS` now covers inline PEM root,
  certificate and key material plus an encrypted key unlocked by
  `sslpassword`, and rejects a wrong password.
- **Logger.** `Config.Logger *slog.Logger` records connection lifecycle,
  prepare, query and command events; a nil logger is silent, and passwords,
  DSN text and SQL text are never logged. Covered by
  `TestLoggerRecordsLifecycleWithoutSecrets` and `TestLoggerLevelFiltersDebug`.
- **Capability discovery.** `DetectCapabilities` returns per-session
  available/unavailable/unknown states with evidence for version, hstore,
  vector types, logical decoding, LISTEN/NOTIFY and COPY progress. The report
  is cached on the physical connection; permission errors become unknown and a
  transaction or open COPY stream is refused. Covered by the offline
  capability tests and `TestLiveCapabilities` (7.0.0).

### Changed

- `TestLiveNotifications` skips when the server rejects `LISTEN` because
  `enable_thread_pool=on` (SQLSTATE 0A000), and the B-mode `"char"` check is
  skipped because B mode cannot name the internal type through double quotes.
  The run then disabled the thread pool, passed the notification cases,
  restored the setting and recorded the PG, A and B runs over TLS in the
  [live acceptance record](live-acceptance.md).

## v0.1.3 — 2026-12-09

Released from the tree that passed the eighteen-case live suite on openGauss
7.0.0 build 2397a86f in B mode on 2026-12-09. A `[]byte` parameter now means a
`bytea` value; see Changed.

### Added

- **Arrays bind and scan through `Array`.** `Array` returns a `driver.Valuer`
  and `sql.Scanner` pair, like lib/pq's `pq.Array`: encoding accepts `[]bool`,
  `[]float32`, `[]float64`, `[]int32`, `[]int64`, `[]string`, `[][]byte` and any
  other slice or array through `GenericArray`, a multidimensional value is
  written as nested braces, and `ArrayDelimiter` overrides the comma. Scanning
  accepts one dimension; `GenericArray` scans `sql.Scanner` element types such
  as `sql.NullInt64` and primitive kinds. Covered by `array_test.go`, including
  the `database/sql` parameter path against the scripted peer, and by
  `TestLiveArrays`, which passed on 2026-12-02 against openGauss 7.0.0 build
  2397a86f in B mode.
- **`NewConnectorFromConfig` builds a Connector from a `Config`** without
  rendering a DSN. It applies the same defaults and cross-field checks as
  `ParseDSN` — a missing user, an unsupported `sslmode`, `target_session_attrs`
  or `vector_types`, a half-specified certificate pair, an invalid target, a
  negative `connect_timeout` or a NUL byte are rejected at construction — and
  loads local TLS material as `NewConnector` does. `Targets` is authoritative
  when set; otherwise `Host` and `Port` (default localhost:5432) are expanded
  into targets. Covered by `TestNewConnectorFromConfig`,
  `TestNewConnectorFromConfigRejectsInvalidSettings`,
  `TestNewConnectorFromConfigFromParseDSN` and
  `TestNewConnectorFromConfigConnects`. This function is not part of `v0.1.1`
  or `v0.1.2`; it ships in `v0.1.3`.
- **A DSN without `user` uses the OS user name**, as libpq and the upstream
  driver do, and the passfile is matched against that name.
  `NewConnectorFromConfig` still requires an explicit `User`. Covered by
  `TestEmptyDSNUsesTheOSUser`.
- **A `sslkey` file readable by group or others is rejected on Unix** when the
  Connector is built, as libpq does; Windows has no equivalent file mode.
  Covered by `TestSSLKeyFilePermissionsAreChecked` (skipped on Windows).
- **A DSN key that is not a connection setting is sent as a startup runtime
  parameter**, as the upstream driver's `RuntimeParams` does, so a migrated DSN
  with `TimeZone` or `search_path` works and the server validates the name. The
  libpq connection keywords that the server cannot accept (`sslcrl`,
  `gssencmode`, `client_encoding`, the TCP keepalive settings and the rest of
  the recorded list) are still rejected locally, as is a key the driver already
  sets (`user`, `password`, `database`, `options`, ...). `Config.RuntimeParams`
  exposes the same setting to `NewConnectorFromConfig`, and the map is copied
  so a caller cannot change later connections. Covered by
  `TestRuntimeParametersReachTheStartupPacket`, `TestParseDSN`,
  `TestNewConnectorFromConfigCopiesRuntimeParams` and three rejection cases in
  `TestNewConnectorFromConfigRejectsInvalidSettings`; `TestLiveRuntimeParameters`
  passed on 2026-12-02 against openGauss 7.0.0 build 2397a86f in B mode.

### Changed

- **A `[]byte` parameter is now a bytea value** and is written in the `\x` hex
  form, matching lib/pq, pgx and the upstream driver, so `INSERT INTO t (b)
  VALUES ($1)` with a `[]byte` stores the raw bytes instead of failing with
  SQLSTATE 22021. A text parameter must be a `string`. This reverses the
  documented `[]byte`-is-text rule of `v0.1.1` and is a breaking change for a
  caller that wrote the hex text by hand. Covered by
  `TestByteaParameterUsesTheHexInputForm` and
  `TestNonASCIITextByteaAndNullRoundTrip`; a binary `COPY` row still takes the
  raw bytes, while a text or CSV row writes the hex form like a parameter.
  `TestLiveByteaParameter` passed on 2026-12-02 against openGauss 7.0.0 build
  2397a86f in B mode, including a raw round trip, an empty bytea and the hex
  text in a text column.
- README value mapping and the package documentation describe array binding and
  scanning, the `[]byte` bytea rule, runtime parameters, the OS-user default and
  the key-file check. The feature matrix gains an upstream parity table that
  records which capabilities the reference client has, and why the remaining
  ones are absent here.

### Fixed

- A quoted empty element in an array result is an empty string instead of NULL,
  so `{"","a"}` scans into `StringArray{"", "a"}`; found by the live array round
  trip. Covered by `TestTypedArrayScan`.
- `ExecuteMultiSearch`'s local query check now skips dollar-quoted bodies, so a
  vector operator or a comment marker inside `$$...$$` or `$tag$...$tag$` no
  longer changes the statement count or the operator detection. The server's
  Parse remains the final authority. Covered by `TestValidateVectorQuery`; the
  shared dollar-quote scanner now handles a tagged quote in `COPY` detection
  too.

## v0.1.2 — 2026-12-02

Tagged from the commit that records the 2026-12-02 openGauss 7.0.0 B-mode live
pass of the fifteen `TestLive` cases.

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
protocol (3.51), SHA256/MD5/MD5-SHA256/SM3/GSSAPI authentication, simple and
extended query protocols, prepared statements, multiple result sets, COPY in
both directions, LISTEN/NOTIFY, TLS policies and vector helpers. Live
acceptance covers openGauss 7.0.0 in the A and B compatibility modes; see the
[live acceptance runbook](live-acceptance.md).

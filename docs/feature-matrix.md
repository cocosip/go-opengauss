# Server and driver feature matrix

Reviewed on 2026-12-31. A server release note dates a database feature. A project feature ID identifies work on the new module. Live 7.0.0 runs through 2026-12-30 cover PG, A, B, C and D modes (the 2026-12-30 suite ran in all five databases; see the [live acceptance record](live-acceptance.md#result-record)); no other server/feature pair below has passed live acceptance in this repository. See [changelog.md](changelog.md) for release history, [driver-design.md](driver-design.md) for public contracts, and [live-acceptance.md](live-acceptance.md) for the runbook and open coverage.

## Upstream Go history

The reference is the upstream `openGauss-connector-go-pq` checkout at commit `1b2ca1e`; its branches include 5.0.0, 7.0.0 and master. Dates below are commit dates. Server versions must be recorded independently. [Official Go repository](https://gitcode.com/opengauss/openGauss-connector-go-pq)

| Driver reference | Commit | Evidence in the snapshot |
| --- | --- | --- |
| v1.0.0 | 5febca5 | openGauss SHA256 authentication |
| v1.0.1, v1.0.2 | df86a6d | Same commit, with multiple-host support |
| v1.0.3 | 08e63f9 | sslpassword support |
| v3.0.0 | 2095cf3 | BLOB support |
| v1.0.4 | 0632413 | CopyData and SQLState added after the v3 snapshot |
| 5.0.0 branch, v5.0.0, v1.0.5 | dff0b18, 2023-06-13 | OID names for anyset, pg_subscription_rel and gs_sql_patch. A name mapping alone does not establish a codec. |
| v6.0.0, v1.0.6 | 873ff28, 2024-02-21 | B-mode text boolean fix accepting 1 as true. No local 6.0.0 branch. |
| v1.0.7 | 00d6fd5 | Log-level environment variable fix |
| 7.0.0 and master branches, v7.0.0, v1.0.8, v1.0.9 | 1b2ca1e, 2025-08-20 | Multi-node connection timeout fix and client-side ExecuteMultiSearch with subsequent fixes |

To reproduce the comparison in that checkout:

```sh
git branch -avv
git log --all --simplify-by-decoration --format="%h %as %d %s"
git diff v5.0.0 v6.0.0 -- encode.go
git log --no-merges --oneline v6.0.0..v7.0.0
```

## Server release evidence

The table lists changes relevant to clients. It does not infer support on every patch, edition or configuration from a major version. [Historical documentation branches](https://github.com/opengauss-mirror/docs/branches/all) and [official downloads](https://opengauss.org/zh/download/).

| Target | Documented change or baseline | Acceptance consequence | Source |
| --- | --- | --- | --- |
| 1.0.x, 1.1.0 | Documentation branches include 1.0.0, 1.0.1 and 1.1.0. The 1.0.0 protocol header declares 3.51. | Capture startup/authentication and basic type samples for each line. | [1.0 docs](https://github.com/opengauss-mirror/docs/tree/1.0.0), [protocol header](https://raw.gitcode.com/opengauss/openGauss-server/raw/1.0.0/src/include/libpq/pqcomm.h) |
| 2.0.x, 2.1.x | 2.0.0 adds delayed standby, standby logical replication and rolling upgrade capabilities. | Distinguish a readable standby from a writable session. Sample 2.1 independently. | [2.0.0 notes][s20] |
| 3.0.x, 3.1.x | 3.0.0 adds publication/subscription and parallel logical decoding. 3.1.0 enhances subscriptions and rolling upgrades. | Test reconnect and refreshed capabilities. Replication wire support requires its own client. | [3.0.0][s30], [3.1.0][s31] |
| 5.0.x | 5.0.0 expands MySQL syntax compatibility. JSONB, fully encrypted databases and national cryptographic algorithms appear under inherited features. | Exercise B-mode boolean values, parameter binding and metadata. Evaluate client-side encryption independently. | [5.0.0 notes][s50] |
| 5.1.x | 5.1.0 adds readable extreme-RTO standbys and transparent forwarding of standby writes in resource pooling. | Verify server role separately from session write policy. | [5.1.0 notes][s51] |
| 6.0.0-RC1 | Adds the dataVec extension. | Run vector discovery with the extension installed and basic SQL without it. | [RC1 notes][s6rc] |
| 6.0.x LTS | 6.0.0 lists dataVec as inherited and adds HNSW, negative numeric scale and MySQL 8.0 protocol compatibility. The download site separately lists 6.0.6. | Test 6.0.0 and 6.0.6 independently on native ports. Record dataVec configuration and numeric metadata. | [6.0.0 notes][s60], [downloads](https://opengauss.org/zh/download/) |
| 7.0.0-RC1 | Integrates vector storage and IVF-FLAT, IVF-PQ, HNSW and HNSW-PQ indexes into the kernel. | Discover actual types and OIDs for both extension and built-in deployments. | [RC1 notes][s7r1] |
| 7.0.0-RC2 | Adds BM25, DiskANN and multi-vector retrieval. | Test server search results separately from Go-side concurrent queries. | [RC2 notes][s7r2] |
| 7.0.0-RC3 | Adds JSONB path functions and RaBitQ. Changes B-mode user/host authentication defaults, with upgrade-specific behavior. | Test JSONB result types and authentication on fresh and upgraded instances. | [RC3 notes](https://github.com/opengauss-mirror/docs/blob/7.0.0-RC3/docs/zh/release_notes/release_notes.md) |
| 7.0.0 LTS | Lists LISTEN/NOTIFY, pg_stat_progress_copy, INSERT ON CONFLICT, identity columns and BM25 enhancements relative to RC3. | Test two-session delivery, COPY progress, parameterized conflict handling and returned identity values. | [LTS release notes](https://docs.opengauss.org/zh/docs/7.0.0/release_notes/release_notes.html) |
| 7.0.0 oGRAC | The separate release guide lists JDBC and ODBC interfaces. | Investigate the protocol before claiming native Go connectivity. | [oGRAC release notes](https://docs.opengauss.org/zh/docs/7.0.0/ograc/release_notes/release_notes.html) |

## Client capabilities

| ID | Capability | Upstream evidence | New driver work and limits |
| --- | --- | --- | --- |
| F01 | Connector, DSN and TLS | config.go, connector.go, ssl.go, pgpassfile and pgservicefile. The active TLS configuration defaults to prefer. | TCP and Unix-domain socket dialing (`host` starting with `/`), URL (`postgres://`, `postgresql://`, `opengauss://`) and keyword DSNs, service/passfile handling, TLS modes, inline certificates, encrypted private keys and custom TLS config. Verify precedence and errors. Startup `application_name`/`fallback_application_name`/`PGAPPNAME` and `options`/`PGOPTIONS` are sent in the startup packet; `sslinline` and `sslpassword` are supported, `Config.Passfile` and `Config.SSLPassword` expose the passfile path and encrypted-key passphrase to `NewConnectorFromConfig`, `RegisterTLSConfig` supplies a programmatic TLS config by name, and `NewConnectorWithDialer` accepts a custom dialer. A DSN without `user` defaults to the OS user name, and on Unix a private key file readable by group or others is rejected, both as in libpq; `NewConnectorFromConfig` still requires an explicit `User`. `Config.CompatibilityMode` and `compatibilityMode` (`compatibility_mode` alias) declare `auto` (default), `A`, `B`, `C`, `PG` or `D` locally without sending a startup parameter, validating concrete modes at connect and caching `auto` per connection. A key that is not a connection setting becomes a startup runtime parameter, as in the upstream driver's `RuntimeParams`, so `TimeZone` and `search_path` survive a migration; the libpq connection keywords the server cannot accept are rejected locally. Live-tested: `TestLiveRuntimeParameters` (7.0.0 PG, A, B, C, D), `TestLiveCompatibilityMode` (7.0.0 PG, A, B, C, D) and `TestLiveTLS` (`sslmode=require`, `verify-full`, inline PEM material and an encrypted `sslkey`); `TestLiveClientCertificate` passed live on 2026-12-30 with a temporary CA-signed client certificate and cert-HBA user (client certificate accepted, missing certificate rejected). |
| F02 | Startup and authentication | conn.go handles 0/3/5/7/8/10/11/13. The 6.0 and 7.0 headers also define request 12. The 7.0 C client handles it under ENABLE_LITE_MODE. | Implement supported exchanges in Go: cleartext, MD5, SHA256 (stored plain/md5/sha256), MD5-SHA256 and SM3 are implemented offline; the SM3 hash lives in `internal/auth`. GSSAPI requests 7/8 frame a context from a provider registered with `RegisterGSSProvider` and the module ships none; SSPI 9 and Lite 12 stay rejected. Test stored-password variants, GSS with real Kerberos (a KDC is needed), unknown methods and edition-specific startup. Live on 2026-12-30: SHA256 (request 10) is the default for the existing accounts; MD5 (5) passed with HBA `md5` and combined storage; MD5-SHA256 (11) passed with HBA `md5` and a SHA256-stored user; SM3 (13) passed with HBA `sm3` and SM3 storage. Request 11 sends no iteration count, so the client uses the server's 10000-iteration default and encoded suffix; custom per-role iteration counts are untested. GSSAPI has no live KDC evidence yet. [6.0 header](https://raw.gitcode.com/opengauss/openGauss-server/raw/6.0.0/src/include/libpq/pqcomm.h), [7.0 header](https://raw.gitcode.com/opengauss/openGauss-server/raw/7.0.0/src/include/libpq/pqcomm.h), [authentication](https://raw.gitcode.com/opengauss/openGauss-server/raw/7.0.0/src/common/interfaces/libpq/fe-auth.cpp), [startup](https://raw.gitcode.com/opengauss/openGauss-server/raw/7.0.0/src/common/interfaces/libpq/fe-connect.cpp) |
| F03 | Capability discovery | conn.go sends a fixed startup version and processes ParameterStatus. | `DetectServerVersion` parses the `SELECT version()` banner once per physical session into a product plus major, minor and patch, because openGauss keeps a PostgreSQL-compatible `server_version`; a missing component, a release suffix and an unknown product are recorded as observed, and the probe is refused inside a transaction. `DetectVectorTypes` resolves the `vector`, `halfvec` and `sparsevec` OIDs from `pg_catalog.pg_type` and caches their names per physical connection, so a 6.x dataVec build is named too; `vector_types=auto` runs that probe once at connect time, while `off` is the default. `DetectCapabilities` records available/unavailable/unknown with evidence for version, hstore, vector types, logical decoding, LISTEN/NOTIFY and COPY progress; the report is cached per physical connection, restricted catalogs leave a state unknown, and a second release in one process is covered offline by two scripted peers. Still open: live runs against a second release (5.x/6.x) and more capability entries as the need is measured. |
| F04 | Queries, results and transactions | conn.go, conn_go18.go, rows.go and the official Go guide | Cover DDL, repeated prepared inserts, updates, scalar functions, row iteration, JSONB, transactions, multiple results, RowsAffected and RETURNING. LastInsertId is unsupported upstream. Scalar SELECT does not establish OUT/INOUT or cursor support. Multiple result sets are implemented for parameterless simple queries. The official Go examples are reproduced offline and `TestLiveOfficialExamples` passed on the recorded 7.0.0 run; JSONB stays text. Transactions with explicit isolation and read-only options are covered live in PG, A, B, C and D modes; the command-tag counts and LastInsertId's explicit error are covered offline. [Official examples](https://docs.opengauss.org/zh/docs/7.0.0/developer_guide/example_common_operations_go.html) |
| F05 | Types and metadata | oid/types.go, rows.go, encode.go, array.go, uuid.go and hstore | Extend dynamic OID handling. Test B-mode booleans, negative numeric scale, arrays, NULL, BLOB/bytea, UUID, JSON/JSONB, timezone, column names and typmods. Declared lengths (including nvarchar2 and character-semantic lengths) and numeric precision/scale are reported from the typmod. Arrays, UUID, JSONB, enums, domains and vectors keep the server text, while the named types and the array and vector families report their name through `DatabaseTypeName`; the B-mode raw/blob OIDs are named but stay text. `Array` binds and scans arrays explicitly; a bare value stays text. The offline suite covers B-mode booleans, negative scale, arrays (including NULL elements, quoting, nested encoding and the multidimension refusal), UUID, JSONB, BLOB/bytea, timezones, NULL and unknown OIDs, and `TestLiveTypes` runs the whole matrix on 7.0.0 PG, A, B, C and D databases, including B mode's `decimal(10,0)` and `timestamptz` rules for the bare spellings and A mode's empty-string-is-NULL and date-as-timestamp rules. `TestLiveArrays` round-trips `bigint[]` and `text[]` parameters (quoting, a NULL array, a NULL element through `GenericArray` and an empty array) and `TestLiveByteaParameter` writes a raw `[]byte` to `bytea`; both passed on 2026-12-02 against 7.0.0 build 2397a86f in B mode. |
| F06 | Context, errors and reuse | conn_go18.go and error.go, SQLState in v1.0.4 | Preserve SQLSTATE and cancellation. Test safe pool return and unknown commit outcomes without duplicate writes. Session reuse is gated by `driver.Validator`, and a canceled transaction rolls back and keeps the session. A live `pg_sleep` cancellation reports the deadline; when the server does not acknowledge inside the grace period the pinned session is discarded and the pool opens a fresh one. |
| F07 | Multi-host HA | config.go handles prefer-standby like any. conn_validate.go checks transaction_read_only and pg_is_in_recovery(). The README documents the `target_session_attrs` limits. | Implemented offline: ordered multi-host dialing bounded per target by `connect_timeout`, `target_session_attrs` (`any`, `read-write`, `read-only`, `primary`, `standby`, `prefer-standby`) checked via `pg_is_in_recovery()` and `current_setting('transaction_read_only')`, `prefer-standby` fallback keeping the first acceptable non-standby connection, and fast-fail across remaining hosts on authentication failures (`conn_test.go`, `config_test.go`). `TestLiveTargetSessionAttrs` now verifies the role probe against the real 7.0.0 single-node primary in all five compatibility databases (2026-12-30); the test adapts if the endpoint is read-only or a standby. Open: live primary/standby HA endpoints. |
| F08 | Text COPY input and progress | copy.go and CopyData support text FROM STDIN. | Implemented and live-tested: `CopyIn` and `CopyInWithOptions` stream text, CSV and binary `COPY ... FROM STDIN` inside a transaction, apply mode-aware identifier quoting (backticks or `U&"..."` in B mode, double quotes in PG/A/C/D), handle `CopyFail`/`CancelRequest` resynchronization and preserve row counts (`copy_test.go`, `compatibility_test.go`). Live on 7.0.0: `TestLiveCopyProgress` observes an open stream in `pg_stat_progress_copy`, `TestLiveCopyBinaryIn` round-trips binary input, and `TestLiveQuotedIdentifiers` passes in PG, A, B, C and D modes (2026-12-30). Open: `FROM FILE/PIPE` and very large streams. [Progress view](https://docs.opengauss.org/zh/docs/7.0.0/database_reference/pg_stat_progress_copy.html) |
| F09 | Notices and notifications | notice.go and notify.go predate the 7.0 LTS server announcement. | Implemented: `Config.NoticeHandler` delivers NOTICE/WARNING on pooled connections and `Listener.SetNoticeHandler` on the dedicated session. `TestLiveNoticeHandler` passed; notifications passed live in all five compatibility databases on 2026-12-30 with `enable_thread_pool=off`, and skip with `enable_thread_pool=on` because LISTEN returns SQLSTATE 0A000. [LISTEN](https://docs.opengauss.org/zh/docs/7.0.0/sql_reference/listen.html), [NOTIFY](https://docs.opengauss.org/zh/docs/7.0.0/sql_reference/notify.html) |
| F10 | Vector types and SQL | dataVec extension in 6.0.0-RC1, official DataVec from 6.0.3, kernel integration in 7.0.0-RC1 | New type-aware binding and scans, dynamic OIDs, missing extension, dimensions, NULL and nearest-neighbor ordering. | Implemented: the 7.x `vector`/`halfvec`/`sparsevec` OIDs are named so a column reports its type, text is the binding and reading form, and NULL, a wrong width and `<->` ordering are covered live. `DetectVectorTypes` resolves the OIDs from `pg_catalog.pg_type` for a 6.x dataVec build, and `vector_types=auto` runs it at connect time. Open: a non-text codec and scan-setting timing. |
| F11 | Concurrent vector queries | v7.0.0 parallel.go accepts a DSN and returns nested slices. | Implemented and live-tested: `ExecuteMultiSearch` reuses the caller's `*sql.DB` pool, bounds concurrency, honors context cancellation, validates single-SELECT vector queries, saves and restores per-session scan parameters, preserves input order and returns per-item `VectorSearchResult` errors (`vector_test.go`). The signature intentionally takes `*sql.DB` and returns `[]VectorSearchResult` instead of opening its own pools from a DSN. `TestLiveMultiVectorSearch` passed on 7.0.0. [Official RC3 Go vector guide](https://github.com/opengauss-mirror/docs/blob/7.0.0-RC3/docs/zh/datavec/integration_go.md) |
| F12 | New SQL features | RC3 JSONB path functions and LTS identity/conflict syntax | Use ordinary parameterized SQL. Verify values, returned metadata and errors against older servers. Live on 7.0.0: JSONB path functions passed in PG, A, B, C and D modes (2026-12-30); identity with `RETURNING` and `ON CONFLICT` passed in PG and B (rejected in B_FORMAT with SQLSTATE 0A000) and were not exercised in A, C and D by the test. |
| F13 | Separate protocols and editions | Fully encrypted databases, logical replication, MySQL listeners and oGRAC | Research recorded. The SQL logical decoding path now has helpers (`CreateLogicalSlot`, `DropLogicalSlot`, `ReadLogicalChanges`, `PeekLogicalChanges`) and a live test; the streaming replication protocol, fully encrypted databases, MySQL listener and oGRAC remain out of scope. |
| F14 | COPY output and binary streams | Text `COPY ... TO STDOUT` is now read through `QueryContext`; upstream copy.go rejects CopyOutResponse and binary CopyInResponse. | Implemented: text, CSV and binary output streaming with `column1..N`, NULL and escape decoding, binary fields as raw `[]byte`, cancel-based early stop, `ENCODING` limited to the UTF-8/SQL_ASCII text the driver exchanges, `FORCE_QUOTE` accepted on output, and the per-column `FORCE_NOT_NULL`/`FORCE_NULL` forms refused with an explanation; text, CSV and binary input through `CopyIn` and `CopyInWithOptions`, with the statement's own `HEADER`, `DELIMITER`, `QUOTE`, `ESCAPE` and `NULL` parsed back from its SQL. In binary input every field is the raw value (`[]byte` or `string`) because the protocol carries no type OIDs; a text/CSV option with binary is refused. [COPY](https://docs.opengauss.org/zh/docs/7.0.0/sql_reference/copy.html) |
| F15 | Encoding and database modes | The startup packet requests `client_encoding=UTF8`; every ParameterStatus is stored, and a session reporting any other encoding than UTF8 or SQL_ASCII is rejected. 7.0 lists A, B, C, PG and D; some MySQL syntax requires the dolphin plugin. | Implemented: UTF-8 client contract enforced at startup and at runtime, SQL_ASCII byte passthrough, non-ASCII and raw-bytea round trips. Open: live databases with a different server encoding; all five compatibility modes (PG, A, B, C, D) passed live on 7.0.0. [CREATE DATABASE](https://docs.opengauss.org/zh/docs/7.0.0/sql_reference/create_database.html) |
| F16 | Pure Go implementation | The reference root and optional Kerberos modules build with cgo disabled. Windows Kerberos still invokes SSPI in that reference. | Implemented: `go.mod` declares no external dependencies, `internal/auth/sm3.go` implements SM3 in pure Go, and `krb.go` provides only the `RegisterGSSProvider` hook without shipping native Kerberos or Windows SSPI code. [.github/workflows/ci.yml](../.github/workflows/ci.yml) builds with `CGO_ENABLED=0` across `linux/amd64`, `linux/arm64`, `windows/amd64`, `darwin/amd64` and `darwin/arm64` and runs tests on Linux (amd64/arm64), macOS and Windows. |

## Live validation

On 2026-12-30 the full 31-function suite (29 core cases plus the opt-in
authentication and client-certificate cases) ran against openGauss 7.0.0 build
2397a86f at `172.16.2.101:5432` in `appdb` (PG), `appdb_a` (A), `appdb_b` (B),
`appdb_c` (C) and `appdb_d` (D), as `ogadmin`, over TLS `verify-full` with the
server CA. With `enable_thread_pool` temporarily off, 30 passed and only the
opt-in `TestLiveClientCertificate` skipped per database; the 29 core cases
include `TestLiveNotifications`, and `TestLiveAuthenticationVariant` passed
against a temporary md5-HBA user. `TestLiveClientCertificate` passed
separately with a temporary client certificate, and the MD5 (5), MD5-SHA256
(11) and SM3 (13) exchanges were verified with temporary accounts. All
temporary server settings and accounts were removed; after restoring the
original configuration, `appdb` as `ogadmin` passed 28 with 3 skips
(thread-pool notifications and the two opt-in cases), and as `appuser` 27 with
4 skips (adding logical decoding). The 2026-12-17 28-case run in PG/A/B over
`sslmode=require` (27 passed, one thread-pool skip) remains the earlier
baseline. 5.x/6.x remain unmeasured. See the [live acceptance record](live-acceptance.md#result-record)
for the run history and [live-acceptance.md](live-acceptance.md) for the
runbook and [open coverage](live-acceptance.md#open-coverage).

## Upstream feature parity

The reference client is `openGauss-connector-go-pq` at `1b2ca1e` (see the
history above). This section records which capabilities it ships, so a missing
feature is a decision rather than an unknown. "Same" means the two drivers reach
the same result with different API names.

| Capability | Upstream driver | This module |
| --- | --- | --- |
| DSN, environment, service file, passfile, TLS modes, multi-host, Unix socket, `target_session_attrs` | Yes | Same, with `ParseDSN`/`NewConnectorFromConfig` instead of `ParseConfig`/`NewConnectorConfig` and `NewConnectorWithDialer` instead of `DialOpen` |
| Default user from the OS | Yes | Now yes, for the DSN path; `NewConnectorFromConfig` needs an explicit user |
| `sslkey` file permission check | Yes (`ssl_permissions.go`, Unix only) | Now yes, Unix only |
| Array binding and scanning | Yes: `Array`, typed arrays, `GenericArray`, `ArrayDelimiter`, one-dimensional scanning, nested encoding | Now yes: same surface, plus primitive element kinds in `GenericArray`; multidimensional scanning is still refused |
| Startup runtime parameters (`RuntimeParams`: `TimeZone`, `search_path`, ...) | Yes: every DSN key that is not a connection setting is sent in the startup packet | Now yes: same rule, but the libpq-only connection keywords are rejected locally instead of being sent |
| `[]byte` parameter | Yes: `encodeBytea` sends the hex form (`\x...`) for server 9.0 and later, the escape form otherwise | Now yes: the hex form, which every supported openGauss release accepts; use a `string` for text |
| `ColumnTypeNullable` | No: `rows.go` implements scan type, database type name, length and precision/scale, but not nullability | No: same; the not-null flag is not in RowDescription, so reporting it would add a catalog query to every statement |
| Notification delivery to an idle listener | No idle probe: `Listener` blocks on the socket until a response arrives | `NewListener` sends an empty statement once a second, because the 7.0 server delivers a notification with the next response instead of waking an idle client |
| hstore | Ships `hstore.Hstore` | `hstore.Hstore` in the `hstore` subpackage; `TestLiveHstore` round-trips a map and NULL on the 7.0.0 databases |
| Binary result format (int2/int4/int8, bytea, uuid) | Yes: `decideColumnFormats` requests binary in the extended protocol and `binaryDecode` decodes it | Opt-in: `Config.PreparedBinaryResults` requests binary on prepared statements; one-shot queries stay text, and the decoded Go values match the text path |
| Windows integrated logon | Not request 9 (the upstream switch has no case for it). It ships an `auth/kerberos` provider backed by Windows SSPI for GSSAPI requests 7/8, which pulls in the native `sspi` dependency | No provider is shipped: requests 7/8 take a provider from `RegisterGSSProvider`, request 9 is rejected by method name, and the module must build with `CGO_ENABLED=0` and no native library |
| Real GSSAPI/Kerberos credentials | Yes, through the separate `auth/kerberos` module (gokrb5 on Unix, SSPI on Windows) | Provider hook only (`RegisterGSSProvider`); the module ships no Kerberos implementation |
| SCRAM-SHA-256 (SASL) | Ships a `scram` package, but no authentication path uses it | Absent; openGauss servers request its own codes 3/5/10/11/13, not SASL |
| Lite authentication (request 12) | No handler; the exchange is unknown to the driver | Rejected with the method name and a hint that a Lite build is needed |
| `NOTICE` handler on pooled connections | Yes: `SetNoticeHandler`, `ConnectorNoticeHandler` | `Config.NoticeHandler` on pooled connections; `Listener.SetNoticeHandler` on the dedicated session. A nil handler discards them |
| Notification helpers | Yes: `ListenerConn`, `NewDialListener`, `ConnectorWithNotificationHandler` | `Listener`/`NewListenerWithCallback` with the same delivery and reconnect semantics, different API |
| Logger (`LogLevel`, `NewPrintfLogger`) | Yes | Yes, with a different API: `Config.Logger *slog.Logger` (nil silent); connection, prepare, query and command events carry stage, duration and SQLSTATE, while passwords and SQL text are omitted |
| `NullTime`, `EnableInfinityTs`, `FormatTimestamp`, `ParseTimestamp` | Yes | All four are implemented. Without `EnableInfinityTs`, infinity text stays text; BC result text also stays text, while `ParseTimestamp` can parse it |
| `QuoteIdentifier`, `QuoteLiteral` | Exported | Exported; `QuoteIdentifier` returns standard double quotes, so a B-mode caller needs backticks |
| `COPY ... TO STDOUT` (text/CSV/binary) and binary `COPY ... FROM STDIN` | No: `CopyOutResponse` and binary `CopyInResponse` are refused | Yes, both directions |
| `CopyInSchema` | Yes, as a SQL-string helper | Yes, through the `schema.table` form of `CopyIn` and `CopyInWithOptions` |
| Server-version and vector-OID discovery | No | `DetectServerVersion`, `DetectVectorTypes`, `vector_types=auto` |

## Pure Go audit

At `1b2ca1e`, the tracked upstream source contained no direct cgo import, #cgo directive or tracked C/C++ client library. With Go 1.27.0, CGO_ENABLED=0 and GOARCH=amd64, both `go build -mod=readonly ./...` and the dependency listing succeeded for the root module and the separate auth/kerberos module, targeting Windows and Linux. The selected package graphs had no CgoFiles. These are cross-build results; no authentication or live SQL operation was run.

The paths below name the upstream reference checkout, not this module. This
module keeps the provider hook in `krb.go` and ships no Kerberos implementation.

| Reference path | Runtime evidence | Treatment |
| --- | --- | --- |
| Core | Native Go wire code in conn.go, TLS in ssl.go, authentication in rfcdigest.go. The Go package name pq does not imply that it links the C libpq library. | Reuse reviewed Go behavior. Keep client C libraries out of the dependency graph. |
| Unix Kerberos | auth/kerberos/krb_unix.go imports gokrb5/v8 and uses configuration and a credential cache. | Evaluate the Go provider on both target platforms with supported credential sources. |
| Windows Kerberos | krb_windows.go calls sspi/negotiate. The pinned sspi dependency's zsyscall_windows.go loads secur32.dll via syscall.NewLazyDLL. | Replace this platform-specific provider with Go Kerberos/SPNEGO. Track current-user Windows logon separately from ticket-cache authentication. |
| Future features | Native dependencies can enter through optional build tags, dynamically loaded SDKs or external tools without appearing in CgoFiles. | Inspect new dependencies and tagged/platform-specific files in addition to building with CGO_ENABLED=0. Apply the same rule to encryption and other optional features. |

## Protocol and edition research (F13)

This section records the F13 investigation: fully encrypted databases, logical
replication, MySQL listeners and oGRAC. For each area it states what the
feature is, how it reaches the client, which dependencies a pure-Go driver
would need, and whether the project should implement it. Sources are the
official openGauss documentation, mostly the 7.0 line; the 6.0.0-RC1 page is
cited where a client-version detail is stated only there, and the lite-edition
pages are labelled as such.

The native driver targets the openGauss wire protocol on the normal database
port. Nothing below changes that; this section exists so a later milestone does
not start from assumptions.

### Fully encrypted database (全密态)

What it is: data is encrypted on the client before it leaves the machine, stays
encrypted while the server stores and computes on it, and is decrypted by the
client. A client without the encryption switch sees ciphertext such as
`\x011aef...` for an encrypted column.

How a client uses it:

- Only two clients are documented: `gsql -C` and the JDBC driver with
  `enable_ce=1`. It is a client capability: the client creates and stores the
  keys locally and encrypts values before sending them.
- Keys are client objects. `CREATE CLIENT MASTER KEY` creates a CMK in a key
  store (`localkms` is the only supported store; the key files live under
  `$LOCALKMS_FILE_PATH` or `$GAUSSHOME/etc/localkms/`), wrapping the CEK with
  RSA_2048, RSA3072 or SM2. `CREATE COLUMN ENCRYPTION KEY` creates the CEK that
  encrypts column data with AEAD_AES_256_CBC_HMAC_SHA256,
  AEAD_AES_128_CBC_HMAC_SHA256 or SM4_SM3.
- A table declares `ENCRYPTED WITH (COLUMN_ENCRYPTION_KEY = ..., ENCRYPTION_TYPE = DETERMINISTIC | RANDOMIZED)`.
  `DETERMINISTIC` keeps equality usable in `WHERE`; an encrypted equality
  query is not supported on a `RANDOMIZED` column.
- The server keeps the column metadata in `gs_encrypted_columns` and never sees
  the plaintext or the CMK.

Wire protocol impact: none documented. The statements are ordinary SQL, and the
server stores the key objects and ciphertext that the client sends. The client
work is the key management and the column codec: localkms file format, CMK
unwrap, CEK wrap/unwrap, deterministic IV derivation and the ciphertext
framing.

Pure-Go feasibility: possible in principle (AES-CBC, HMAC-SHA256 and RSA are in
the standard library; SM3 exists in the auth package, while SM2 and SM4 would
add dependencies), but the openGauss
docs describe CE only for `gsql` and JDBC and give no protocol or specification
document, so an implementation would have to be derived from those clients'
sources. That is a large, unverifiable offline effort with its own security
review.

Decision: not planned. A non-CE client can read an encrypted table and sees
ciphertext, which is enough to export or back it up, but the documentation says
inserts and DDL/DML changes on an encrypted table require CE mode, so the driver
cannot write them, and creating a CMK/CEK is documented only for `gsql` and
JDBC. The driver cannot encrypt or decrypt column values. A future milestone
should treat this as a separate security feature with its own threat model, not
as a codec.

### Logical replication

What it is: openGauss decodes its xlog into per-transaction logical changes.
The server provides decoding only; a consumer replays the changes.

How a client uses it: the documented tool-free path is the SQL function
interface. The official overview says openGauss provides logical decoding
"through the SQL function interface" and does not need a separate tool. The
functions are `pg_create_logical_replication_slot`,
`pg_logical_slot_get_changes` (consumes), `pg_logical_slot_peek_changes` (does
not consume) and `pg_drop_replication_slot`. openGauss also documents a
streaming client, `pg_recvlogical --start`, which keeps receiving the decoding
result in real time, and a JDBC streaming mode with parallel decoding; the
replication-protocol messages of that stream are not described in the 7.0 SQL
and operations guides, so a streaming consumer has to be treated as unverified
until a server can be measured.

Prerequisites, from the same pages: `wal_level=logical`, enough
`max_replication_slots`, `ssl=on` for logical replication, and the initial user
or a user with REPLICATION or SYSADMIN permission (or the `gs_role_replication`
role); with separation of powers disabled, the database administrator may also
do it. Only the primary can create or drop a slot; standby decoding is
documented with `enable_slot_log=on` on the primary, and a primary/standby/cascade
deployment is not supported by default. Limits: no DDL decoding, and a DDL
statement can lose physical logs that were not yet decoded; no column-store or
data-page decoding; no decoding on a cascade standby.

Output: the change-reading functions return `(location, xid, data)` rows; `data`
is produced by the output plugin of the slot. The built-in plugin is
`mppdb_decoding`, whose example output is delimited `BEGIN`/`COMMIT` lines
around JSON change objects; openGauss also documents a `wal2json` output plugin
(lite and latest extension references), so a consumer can ask for JSON
directly.

Wire protocol impact: none for the SQL-function path. `QueryContext` calls the
functions; the exported helpers wrap slot creation, slot reads and slot drop,
and return the plugin output in `LogicalChange.Data`. The risk is in the
polling loop (slot retention, backpressure, restart at the last LSN), not in
the protocol.

Pure-Go feasibility: high for the SQL-function path, with no new dependency.
Live-tested on 7.0.0 with `wal_level=logical`; the scripted peer does not
exercise slot decoding because the server owns it.

Decision: `CreateLogicalSlot`, `PeekLogicalChanges`, `ReadLogicalChanges` and
`DropLogicalSlot` are implemented and live-tested on 7.0.0. The streaming path
is not planned until its protocol messages are documented or measured.

### MySQL protocol compatibility (dolphin)

What it is: the dolphin plugin adds a MySQL wire listener. Clients that speak
the MySQL protocol (the MySQL JDBC driver or the `mysql` command line) connect
to a separate port and openGauss answers with MySQL framing. The SQL surface of
a B-compatibility database is MySQL-like.

How it is enabled: `enable_dolphin_proto=on`, `dolphin_server_port` set to a
port different from the openGauss port, a database created with
`DBCOMPATIBILITY 'B'`, a user prepared with `set_native_password` for MySQL
native authentication, and `dolphin.default_database_name` when several
B-compatibility databases exist. On a MySQL-protocol connection,
`dolphin.b_compatibility_mode` and `enable_set_variable_b_format` are enabled
automatically.

Documented clients and limits: the 7.0-RC2 page lists the MySQL JDBC driver
8.0.28 and below and the `mysql` command line 8.0.28 and below; the 6.0.0-RC1
page lists the MySQL JDBC driver 5.1.47 and the `mysql` command line
5.7.26–5.7.42. TLS 1.2 only, so clients limited to TLS 1.0 or 1.1 cannot use
SSL; cursors (`useCursorFetch`/`setFetchSize`) and stored procedures are not
supported.

Wire protocol impact: this is the MySQL protocol by definition (handshake,
native password auth, query/resultset commands), not the openGauss protocol. A
Go client for it is a separate implementation; `go-sql-driver/mysql` already
speaks it, so a caller can use that driver against the dolphin port. This
project's native driver has no reason to duplicate it.

Decision: out of scope. The native driver remains the supported path, and the
B-mode SQL semantics it already handles (bool `1/0`, B-mode type text) are what
matters for it. Testing would need a live server with the dolphin plugin
enabled.

### oGRAC

What it is: a shared-storage multi-instance cluster. Every node runs a database
instance, CMS and DSS; instances read the same data files through DSS and
coordinate in-memory state through DMS/DTC. From the application view any
normally opened instance accepts reads and writes: there is no fixed primary
write node.

Client side: the official architecture page lists the JDBC driver, the oGRAC C
driver and the ODBC driver as supported, and says Go and Python drivers "will be
supported in the future". Whether a plain openGauss wire-protocol client can
connect to an oGRAC instance is not stated by that page, so it must be measured,
not assumed.

Driver impact: because there is no fixed primary, the F07 role probe
(`pg_is_in_recovery()` and `transaction_read_only`) does not describe an oGRAC
node the way it describes a primary/standby pair, and `target_session_attrs`
selection needs a cluster-aware design. A multi-writer cluster also changes
failover, retry and transaction-affinity expectations, so this is an HA design
task, not a protocol extension.

Pure-Go feasibility: unknown without a cluster and without a published protocol
description; the upstream project itself plans a Go driver. Not planned here
until that driver or a cluster is available.

Decision: track upstream. No code until a cluster can be tested.

### Summary

| Area | Protocol | Client work | Pure-Go now | Decision |
| --- | --- | --- | --- | --- |
| Fully encrypted database | openGauss wire protocol, client-side crypto | Key store, CMK/CEK management, deterministic/randomized column codec | Possible but unspecified; needs a port and security review | Not planned |
| Logical replication | SQL-function polling on the normal connection; a documented streaming client whose messages are not described | Poll the slot functions, decode plugin output, advance the slot | High for the SQL-function path, no new dependency | SQL helpers implemented and live-tested; streaming unverified |
| MySQL listeners (dolphin) | MySQL protocol on a separate port | None for this driver; use `go-sql-driver/mysql` | n/a | Out of scope; documented client versions differ per release |
| oGRAC | Connection protocol not documented for this client | Cluster-aware HA and role handling | Unknown | Track upstream |

### Sources

- Fully encrypted database, openGauss 7.0:
  [全密态数据库](https://docs.opengauss.org/zh/docs/7.0.0/characteristic_description/advanced_features/full_encrypted_database.html)
- Logical decoding overview, openGauss 7.0:
  [逻辑解码概述](https://docs.opengauss.org/zh/docs/7.0.0-RC3/database_om_guide/logical_decoding_overview.html)
- Logical decoding through SQL functions, openGauss 7.0:
  [使用SQL函数接口进行逻辑解码](https://docs.opengauss.org/zh/docs/7.0.0/database_om_guide/logical_decoding_by_sql_function_interfaces.html)
- Streaming decoding client, openGauss 7.0:
  [pg_recvlogical](https://docs.opengauss.org/zh/docs/7.0.0/tool_and_commandreference/pg_recvlogical.html)
- `wal2json` output plugin, openGauss 7.0 lite and latest:
  [wal2json](https://docs.opengauss.org/zh/docs/7.0.0-lite/extension_reference/extension_reference/server/wal2json.html)
  and [wal2json (latest)](https://docs.opengauss.org/en/docs/latest/extension_reference/extension_reference/server/wal2json.html)
- MySQL protocol compatibility, openGauss 7.0-RC2:
  [MySQL协议兼容](https://docs.opengauss.org/zh/docs/7.0.0-RC2/docs/ExtensionReference/dolphin-MySQL%E5%8D%8F%E8%AE%AE%E5%85%BC%E5%AE%B9.html)
  and openGauss 6.0.0-RC1:
  [MySQL协议兼容](https://docs.opengauss.org/zh/docs/6.0.0-RC1/docs/ExtensionReference/dolphin-MySQL%E5%8D%8F%E8%AE%AE%E5%85%BC%E5%AE%B9.html)
- oGRAC architecture, latest:
  [Architecture Overview](https://docs.opengauss.org/en/docs/latest/ograc/about_ograc/product_architecture/architecture_description.html)

[s20]: https://github.com/opengauss-mirror/docs/blob/2.0.0/content/zh/docs/Releasenotes/%E7%89%88%E6%9C%AC%E4%BB%8B%E7%BB%8D.md
[s30]: https://github.com/opengauss-mirror/docs/blob/3.0.0/content/zh/docs/Releasenotes/%E7%89%88%E6%9C%AC%E4%BB%8B%E7%BB%8D.md
[s31]: https://github.com/opengauss-mirror/docs/blob/3.1.0/content/zh/docs/Releasenotes/%E7%89%88%E6%9C%AC%E4%BB%8B%E7%BB%8D.md
[s50]: https://github.com/opengauss-mirror/docs/blob/5.0.0/content/zh/docs/ReleaseNotes/%E7%89%88%E6%9C%AC%E4%BB%8B%E7%BB%8D.md
[s51]: https://github.com/opengauss-mirror/docs/blob/5.1.0/content/zh/docs/ReleaseNotes/%E7%89%88%E6%9C%AC%E4%BB%8B%E7%BB%8D.md
[s6rc]: https://github.com/opengauss-mirror/docs/blob/6.0.0-RC1/content/zh/docs/ReleaseNotes/%E7%89%88%E6%9C%AC%E4%BB%8B%E7%BB%8D.md
[s60]: https://github.com/opengauss-mirror/docs/blob/6.0.0/content/zh/docs/ReleaseNotes/%E7%89%88%E6%9C%AC%E4%BB%8B%E7%BB%8D.md
[s7r1]: https://github.com/opengauss-mirror/docs/blob/7.0.0-RC1/content/zh/docs/ReleaseNotes/%E7%89%88%E6%9C%AC%E4%BB%8B%E7%BB%8D.md
[s7r2]: https://github.com/opengauss-mirror/docs/blob/7.0.0-RC2/content/zh/docs/ReleaseNotes/%E7%89%88%E6%9C%AC%E4%BB%8B%E7%BB%8D.md

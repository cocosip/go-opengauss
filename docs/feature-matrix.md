# Server and driver feature matrix

Reviewed on 2026-12-14. A server release note dates a database feature. A driver tag dates a client implementation. A project feature ID identifies work on the new module. Eight 7.0.0 runs were recorded (B mode on 2026-11-27, 2026-12-01, 2026-12-02, 2026-12-09 and 2026-12-14, A mode on 2026-12-01 and 2026-12-14, PG mode on 2026-12-14; see the tracker); no other server/feature pair below has passed live acceptance in this repository. Releases are `v0.1.0`, `v0.1.1`, `v0.1.2` and `v0.1.3`. See the [design](driver-design.md) and [development tracker](development-progress.md).

## Upstream Go history

The reference checkout is `D:\Code\go-source\openGauss-connector-go-pq`. Its local branches are 5.0.0, 7.0.0 and master. Dates below are commit dates. Server versions must be recorded independently. [Official Go repository](https://gitcode.com/opengauss/openGauss-connector-go-pq)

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
| F01 | Connector, DSN and TLS | config.go, connector.go, ssl.go, pgpassfile and pgservicefile. The active TLS configuration defaults to prefer. | TCP and Unix-domain socket dialing (`host` starting with `/`), URL and keyword DSNs, service/passfile handling, TLS modes, inline certificates, encrypted private keys and custom TLS config. Verify precedence and errors. Startup `application_name`/`fallback_application_name`/`PGAPPNAME` and `options`/`PGOPTIONS` are sent in the startup packet; `sslinline` and `sslpassword` are supported, `RegisterTLSConfig` supplies a programmatic TLS config by name, and `NewConnectorWithDialer` accepts a custom dialer. A DSN without `user` defaults to the OS user name, and on Unix a private key file readable by group or others is rejected, both as in libpq; `NewConnectorFromConfig` still requires an explicit `User`. A key that is not a connection setting becomes a startup runtime parameter, as in the upstream driver's `RuntimeParams`, so `TimeZone` and `search_path` survive a migration; the libpq connection keywords the server cannot accept are rejected locally. The runtime parameter path is live-tested by `TestLiveRuntimeParameters` (2026-12-02, 7.0.0 B mode). TLS live work and live evidence are deferred, and the next test environment excludes TLS. |
| F02 | Startup and authentication | conn.go handles 0/3/5/7/8/10/11/13. The 6.0 and 7.0 headers also define request 12. The 7.0 C client handles it under ENABLE_LITE_MODE. | Implement supported exchanges in Go: cleartext, MD5, SHA256 (stored plain/md5/sha256), MD5-SHA256 and SM3 are implemented offline; the SM3 hash lives in `internal/auth`. GSSAPI requests 7/8 frame a context from a provider registered with `RegisterGSSProvider` and the module ships none; SSPI 9 and Lite 12 stay rejected. Test stored-password variants, GSS with real Kerberos (a KDC is needed), unknown methods and edition-specific startup. MD5 (request 5) is live-tested: the 2026-12-09 server reports `password_encryption_type=1` and asks for MD5. No live server has exercised MD5-SHA256, SM3 or GSS. [6.0 header](https://raw.gitcode.com/opengauss/openGauss-server/raw/6.0.0/src/include/libpq/pqcomm.h), [7.0 header](https://raw.gitcode.com/opengauss/openGauss-server/raw/7.0.0/src/include/libpq/pqcomm.h), [authentication](https://raw.gitcode.com/opengauss/openGauss-server/raw/7.0.0/src/common/interfaces/libpq/fe-auth.cpp), [startup](https://raw.gitcode.com/opengauss/openGauss-server/raw/7.0.0/src/common/interfaces/libpq/fe-connect.cpp) |
| F03 | Capability discovery | conn.go sends a fixed startup version and processes ParameterStatus. | `DetectServerVersion` parses the `SELECT version()` banner once per physical session into a product plus major, minor and patch, because openGauss keeps a PostgreSQL-compatible `server_version`; a missing component, a release suffix and an unknown product are recorded as observed, and the probe is refused inside a transaction. `DetectVectorTypes` resolves the `vector`, `halfvec` and `sparsevec` OIDs from `pg_catalog.pg_type` and caches their names per physical connection, so a 6.x dataVec build is named too; `vector_types=auto` runs that probe once at connect time, while `off` is the default. `DetectCapabilities` records available/unavailable/unknown with evidence for version, hstore, vector types, logical decoding, LISTEN/NOTIFY and COPY progress; the report is cached per physical connection, restricted catalogs leave a state unknown, and a second release in one process is covered offline by two scripted peers. Still open: live runs against a second release (5.x/6.x) and more capability entries as the need is measured. |
| F04 | Queries, results and transactions | conn.go, conn_go18.go, rows.go and the official Go guide | Cover DDL, repeated prepared inserts, updates, scalar functions, row iteration, JSONB, transactions, multiple results, RowsAffected and RETURNING. LastInsertId is unsupported upstream. Scalar SELECT does not establish OUT/INOUT or cursor support. Multiple result sets are implemented for parameterless simple queries. The official Go examples are reproduced offline and `TestLiveOfficialExamples` passed on the recorded 7.0.0 run; JSONB stays text. Transactions with explicit isolation and read-only options are covered live in A and B modes; the command-tag counts and LastInsertId's explicit error are covered offline. [Official examples](https://docs.opengauss.org/zh/docs/7.0.0/developer_guide/example_common_operations_go.html) |
| F05 | Types and metadata | oid/types.go, rows.go, encode.go, array.go, uuid.go and hstore | Extend dynamic OID handling. Test B-mode booleans, negative numeric scale, arrays, NULL, BLOB/bytea, UUID, JSON/JSONB, timezone, column names and typmods. Declared lengths (including nvarchar2 and character-semantic lengths) and numeric precision/scale are reported from the typmod. Arrays, UUID, JSONB, enums, domains and vectors keep the server text, while the named types and the array and vector families report their name through `DatabaseTypeName`; the B-mode raw/blob OIDs are named but stay text. `Array` binds and scans arrays explicitly; a bare value stays text. The offline suite covers B-mode booleans, negative scale, arrays (including NULL elements, quoting, nested encoding and the multidimension refusal), UUID, JSONB, BLOB/bytea, timezones, NULL and unknown OIDs, and `TestLiveTypes` runs the whole matrix on 7.0.0 B-mode and A-mode databases, including B mode's `decimal(10,0)` and `timestamptz` rules for the bare spellings and A mode's empty-string-is-NULL and date-as-timestamp rules. `TestLiveArrays` round-trips `bigint[]` and `text[]` parameters (quoting, a NULL array, a NULL element through `GenericArray` and an empty array) and `TestLiveByteaParameter` writes a raw `[]byte` to `bytea`; both passed on 2026-12-02 against 7.0.0 build 2397a86f in B mode. |
| F06 | Context, errors and reuse | conn_go18.go and error.go, SQLState in v1.0.4 | Preserve SQLSTATE and cancellation. Test safe pool return and unknown commit outcomes without duplicate writes. Session reuse is gated by `driver.Validator`, and a canceled transaction rolls back and keeps the session. A live `pg_sleep` cancellation reports the deadline; when the server does not acknowledge inside the grace period the pinned session is discarded and the pool opens a fresh one. |
| F07 | Multi-host HA | config.go handles prefer-standby like any. conn_validate.go checks transaction_read_only and pg_is_in_recovery(). The README flags read-only limitations. | Implement standby preference, strict roles, overall deadlines and failover. Test primary-first ordering and fallback when only a primary is available. |
| F08 | Text COPY input and progress | copy.go and CopyData support text FROM STDIN. | Test stream completion, cancellation and constraints. 7.0 reports FILE/PIPE and limits bytes_total to FROM FILE. STDIN progress can report processed bytes/rows with unknown total. [Progress view](https://docs.opengauss.org/zh/docs/7.0.0/database_reference/pg_stat_progress_copy.html) |
| F09 | Notices and notifications | notice.go and notify.go predate the 7.0 LTS server announcement. | Test NOTICE separately. Test LISTEN/NOTIFY between sessions after commit, rollback, UNLISTEN, reconnect, and thread-pool restrictions. [LISTEN](https://docs.opengauss.org/zh/docs/7.0.0/sql_reference/listen.html), [NOTIFY](https://docs.opengauss.org/zh/docs/7.0.0/sql_reference/notify.html) |
| F10 | Vector types and SQL | dataVec extension in 6.0.0-RC1, official DataVec from 6.0.3, kernel integration in 7.0.0-RC1 | New type-aware binding and scans, dynamic OIDs, missing extension, dimensions, NULL and nearest-neighbor ordering. | Implemented: the 7.x `vector`/`halfvec`/`sparsevec` OIDs are named so a column reports its type, text is the binding and reading form, and NULL, a wrong width and `<->` ordering are covered live. `DetectVectorTypes` resolves the OIDs from `pg_catalog.pg_type` for a 6.x dataVec build, and `vector_types=auto` runs it at connect time. Open: a non-text codec and scan-setting timing. |
| F11 | Concurrent vector queries | v7.0.0 parallel.go accepts a DSN and returns nested slices. | Add context, pool reuse, bounded concurrency and per-input errors. Keep scan settings on the query session. Document signature changes. [Official RC3 Go vector guide](https://github.com/opengauss-mirror/docs/blob/7.0.0-RC3/docs/zh/datavec/integration_go.md) |
| F12 | New SQL features | RC3 JSONB path functions and LTS identity/conflict syntax | Use ordinary parameterized SQL. Verify values, returned metadata and errors against older servers. Live on 7.0.0: JSONB path functions passed in A and B modes, identity with `RETURNING` passed in B mode; `ON CONFLICT` is rejected in B_FORMAT with SQLSTATE 0A000, so it remains open for the PG/C/D modes. |
| F13 | Separate protocols and editions | Fully encrypted databases, logical replication, MySQL listeners and oGRAC | Research recorded. The SQL logical decoding path now has helpers (`CreateLogicalSlot`, `DropLogicalSlot`, `ReadLogicalChanges`, `PeekLogicalChanges`) and a live test; the streaming replication protocol, fully encrypted databases, MySQL listener and oGRAC remain out of scope. |
| F14 | COPY output and binary streams | Text `COPY ... TO STDOUT` is now read through `QueryContext`; upstream copy.go rejects CopyOutResponse and binary CopyInResponse. | Implemented: text, CSV and binary output streaming with `column1..N`, NULL and escape decoding, binary fields as raw `[]byte`, cancel-based early stop, `ENCODING` limited to the UTF-8/SQL_ASCII text the driver exchanges, `FORCE_QUOTE` accepted on output, and the per-column `FORCE_NOT_NULL`/`FORCE_NULL` forms refused with an explanation; text, CSV and binary input through `CopyIn` and `CopyInWithOptions`, with the statement's own `HEADER`, `DELIMITER`, `QUOTE`, `ESCAPE` and `NULL` parsed back from its SQL. In binary input every field is the raw value (`[]byte` or `string`) because the protocol carries no type OIDs; a text/CSV option with binary is refused. [COPY](https://docs.opengauss.org/zh/docs/7.0.0/sql_reference/copy.html) |
| F15 | Encoding and database modes | The startup packet requests `client_encoding=UTF8`; every ParameterStatus is stored, and a session reporting any other encoding than UTF8 or SQL_ASCII is rejected. 7.0 lists A, B, C, PG, D and requires dolphin for B. | Implemented: UTF-8 client contract enforced at startup and at runtime, SQL_ASCII byte passthrough, non-ASCII and raw-bytea round trips. Open: live databases with a different server encoding, the C, PG and D modes; A and B (with dolphin) passed live on 7.0.0. [CREATE DATABASE](https://docs.opengauss.org/zh/docs/7.0.0/sql_reference/create_database.html) |
| F16 | Pure Go implementation | The reference root and optional Kerberos modules build with cgo disabled. Windows Kerberos still invokes SSPI in that reference. | Require pure Go for core, optional features and dependencies. Replace the native authentication path. Build and audit every shipped module. |

## 2026-12-14 live update

The 172.16.2.101 environment runs a single-node openGauss 7.0.0 build
2397a86f with `ssl=on`, `enable_thread_pool=on` and `wal_level=logical`, and
provides `appdb` (PG), `appdb_a` (A) and `appdb_b` (B). This run supersedes the
earlier TLS deferral and advances these rows:

- **F01 TLS:** `TestLiveTLS` passed with `sslmode=require`, `verify-full`
  against the server CA, a `RegisterTLSConfig` policy, an unrelated-root-pool
  failure and a mismatched-host-name failure. The remaining live gaps are a
  client-certificate pair, inline PEM material from real files and an encrypted
  `sslkey`/`sslpassword`, because the server does not require a client
  certificate.
- **F04, F05, F12, F15 PG mode:** the full live suite passed in `appdb`,
  including identity and `ON CONFLICT` in `TestLiveModernSQL` (B mode still
  rejects `ON CONFLICT` with SQLSTATE 0A000), so the PG compatibility mode is
  now measured alongside A and B.
- **F05 negative scale and time with time zone:** A mode declares
  `numeric(10,-2)` and `ColumnTypes` reports precision 10 and scale -2;
  `timetz` stays the server text in all three modes.
- **F09 thread pool:** with `enable_thread_pool=on` the server rejects `LISTEN`
  with `LISTEN is not supported in thread pool mode` (SQLSTATE 0A000), so
  `TestLiveNotifications` records a skip. The run then set
  `enable_thread_pool=off`, restarted, passed the notification cases and
  restored the setting, so both states are now measured on this build.
- **F13 logical decoding:** `TestLiveLogicalDecoding` created an
  `mppdb_decoding` slot, read the committed INSERT change and dropped the slot
  through the SQL function interface. A polling helper remains future work.
- **F14 COPY progress and B-mode identifiers:** `TestLiveCopyProgress` sees an
  open `COPY ... FROM STDIN` in `pg_stat_progress_copy` by relation OID. The
  driver now leaves simple lower-case identifiers unquoted, because B mode
  reads `"name"` as a string and rejected `COPY "table"`/`LISTEN "channel"`;
  reserved or mixed-case names keep double quotes. The 2026-12-15 update adds
  a compatibility probe and backticks for B mode.

## 2026-12-15 feature update

- **B-mode quoted identifiers:** `CopyIn`/`CopyInWithOptions` and `Listener`
  now probe `SHOW sql_compatibility` only when a table, column or channel name
  needs quoting. B mode gets backticks and PG/A mode keeps double quotes;
  simple lower-case names still skip the probe. Covered by
  `TestCopyInSQLIdentifierModes`, `TestListenerCommandsQuoteNamesInBMode` and
  `TestLiveQuotedIdentifiers` (PG, A, B).
- **Pooled NOTICE handler:** `Config.NoticeHandler` delivers NOTICE and WARNING
  messages on pooled connections (nil discards). Covered offline by
  `TestConnectionNoticeHandler` and live by `TestLiveNoticeHandler`.
- **Logical replication helper:** `CreateLogicalSlot`, `DropLogicalSlot`,
  `ReadLogicalChanges` and `PeekLogicalChanges` wrap the SQL decoding
  functions; `TestLiveLogicalDecoding` exercises create, peek, read and drop.
- **Quote helpers:** `QuoteIdentifier` and `QuoteLiteral` are exported for
  callers building SQL by hand.
- **Prepared binary results:** `Config.PreparedBinaryResults` requests the
  binary result format for int2/int4/int8, bytea and uuid on prepared
  statements; other types and one-shot queries stay text. Covered by
  `TestDecodeBinary`, `TestStmtResultFormats` and
  `TestLivePreparedBinaryResults` (PG, A, B).
- **hstore and NullTime:** the `hstore` subpackage provides `Hstore` for the
  hstore text form, and `NullTime` wraps nullable date/timestamp values.
  `TestLiveHstore` passed in PG, A and B (the extension is installed in all
  three databases); `TestLiveNullTime` passed in PG, A and B.
- **Timestamp helpers:** `EnableInfinityTs` maps infinity text on decode and
  encode, and `FormatTimestamp`/`ParseTimestamp` expose the server timestamp
  format (including a numeric offset and BC). Covered by
  `TestTimestampFormatAndParse` and the internal infinity decoder test.
- **TLS inline material:** `TestLiveTLS` now also connects with inline PEM
  root/certificate/key material and an encrypted key unlocked by
  `sslpassword`, and rejects a wrong password. The server does not request a
  client certificate, so mutual authentication is not exercised.
- **Logger:** `Config.Logger *slog.Logger` records connection lifecycle,
  prepare, query and command events; nil is silent, and passwords, DSN text
  and SQL text are not logged. Covered by
  `TestLoggerRecordsLifecycleWithoutSecrets` and `TestLoggerLevelFiltersDebug`.
- **Capability discovery:** `DetectCapabilities` reports version, hstore,
  vector types, logical decoding, LISTEN/NOTIFY and COPY progress as
  available/unavailable/unknown with evidence; the report is cached per
  physical connection, permission errors become unknown, and a transaction or
  open COPY stream is refused. Covered by the offline capability tests
  (including two fake releases in one process) and `TestLiveCapabilities`.

## 2026-12-16 compatibilityMode update

- **Mode declaration:** `Config.CompatibilityMode` and
  `compatibilityMode=auto|A|B|C|PG|D` (with `compatibility_mode` also accepted)
  are implemented. Values are case-insensitive and never
  enter the startup packet; invalid or conflicting declarations fail locally.
  Covered by `TestCompatibilityModeFromDSN`,
  `TestCompatibilityModeConfigCanonicalizesAndDefaults`,
  `TestCompatibilityModeRejectsInvalidAndConflictingDeclarations`,
  `TestCompatibilityModeDuplicateKeywordValues`,
  `TestCompatibilityModeServiceFileAliasPrecedence`,
  `TestCompatibilityModeRejectsServiceFileAliasConflict` and
  `TestCompatibilityModeIsNotSentInStartupPacket`.
- **Server validation and pinning:** an explicit mode is checked once when a
  physical connection opens; `auto` caches it per physical connection, lazily
  for quoted COPY and at dedicated-session open for Listener. Mismatches,
  empty/unknown/`auto` server reports, and conflicting modes across one
  connector are errors. Probe completion is drained before caching or pinning,
  so a dropped session, context cancellation or unusable result cannot yield a
  successful `Connect` or a pinned mode. The per-connection cache and pin are
  covered
  by `TestCompatibilityModeAutoProbesOncePerConnection`,
  `TestCompatibilityModeExplicitDeclarationMatchesServer`,
  `TestCompatibilityModeExplicitDeclarationRejectsServerMismatch`,
  `TestCompatibilityModeRejectsIncompleteProbeBeforePinning`,
  `TestExplicitCompatibilityModeConnectHonorsCancellation`,
  `TestCompatibilityModeRejectsEmptyOrNonTextServerReports`,
  `TestCompatibilityModeRejectsUnknownServerReport` and
  `TestConnectorRejectsConflictingObservedCompatibilityModes`.
- **Generated identifiers and COPY failures:** `CopyIn`, `CopyInWithOptions`
  and `Listener` use the resolved mode (B backticks, PG/A/C/D double quotes).
  A quoted COPY name no longer falls back to double quotes when the probe
  fails; the probe error is returned. Covered by
  `TestListenerUsesExplicitCompatibilityMode`,
  `TestListenerRejectsServerCompatibilityMismatch` and
  `TestCopyInQuotedNamesDoNotGuessCompatibilityMode`. `CopyIn` of simple
  lower-case names and ordinary parameterized `$n` queries skip the probe
  (`TestAutoModeSimpleCopyInSkipsCompatibilityProbe`,
  `TestAutoModeParameterizedQuerySkipsCompatibilityProbe`,
  `TestAutoModeSimpleQuerySkipsCompatibilityProbe`), while the dedicated
  `Listener` session resolves auto mode once at open before even a simple
  first channel (`TestListenerAutoResolvesAtSessionOpenBeforeSimpleChannel`).
  COPY reuses the
  connection's explicit validation or auto cache without a second probe,
  covered by `TestCopyInReusesConnectionCompatibilityCache` and
  `TestCopyInAutoModeCachesAfterFirstProbe`. Under `auto`, a quoted COPY that
  resolves the mode for the first time probes on its transaction's pinned
  session after `BEGIN`; a server-side probe failure aborts that transaction.
  An explicit mode is validated before any transaction and avoids this probe.
  The internal COPY request uses a private context marker; an aborted
  transaction still sends `SHOW sql_compatibility` to the server and preserves
  SQLSTATE `25P02` (`TestCopyInPreservesAbortedTransactionErrorAfterCachingMode`);
  a caller's own SHOW is never intercepted
  (`TestCallerCompatibilityQueryIsNotIntercepted`).
- **Placeholders unchanged:** `$n` remains canonical in every mode and the
  driver does not rewrite `?` or `:name`. `compatibilityMode` never selects a
  placeholder syntax or changes the wire protocol.
- **Live run:** on 2026-12-16 against openGauss 7.0.0 build 2397a86f at
  `172.16.2.101:5432` over TLS `sslmode=require`, `TestLiveCompatibilityMode`
  and `TestLiveQuotedIdentifiers` passed in each of `appdb` (PG), `appdb_a`
  (A) and `appdb_b` (B) as the database owner. This server has no C or D
  database, so those declarations remain offline-only; 5.x/6.x remain
  unmeasured. The full `TestLive` suite also passed in all three databases as
  `ogadmin` over `sslmode=require`; each run had two environment skips:
  `TestLiveNotifications` (LISTEN is rejected in thread-pool mode) and
  `TestLiveTLS` (`OPENGAUSS_SSLROOTCERT` was not supplied).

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

At `1b2ca1e`, the tracked upstream source contained no direct cgo import, #cgo directive or tracked C/C++ client library. With Go 1.26.0, CGO_ENABLED=0 and GOARCH=amd64, both `go build -mod=readonly ./...` and the dependency listing succeeded for the root module and the separate auth/kerberos module, targeting Windows and Linux. The selected package graphs had no CgoFiles. These are cross-build results; no authentication or live SQL operation was run.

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

Wire protocol impact: none for the SQL-function path. The existing
`QueryContext` can call the functions today; a helper would poll them, decode
the plugin output and advance the slot. The risk is in the polling loop (slot
retention, backpressure, restart at the last LSN), not in the protocol.

Pure-Go feasibility: high for the SQL-function path, with no new dependency.
Testing needs a live server with `wal_level=logical`; the slot functions are not
exercised by the scripted peer because the server owns the decoding.

Decision: the raw functions are usable now; a dedicated polling helper is a
small future module once a live server can verify slot behaviour. The streaming
path is not planned until its protocol messages are documented or measured.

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
| Logical replication | SQL-function polling on the normal connection; a documented streaming client whose messages are not described | Poll the slot functions, decode plugin output, advance the slot | High for the SQL-function path, no new dependency | Raw functions usable now; polling helper later; streaming unverified |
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

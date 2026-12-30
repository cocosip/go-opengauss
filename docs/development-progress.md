# Development and compatibility tracker

Baseline: 2026-11-24. Target module: `github.com/cocosip/go-opengauss` (minimum Go version declared in [go.mod](../go.mod)). See [changelog.md](changelog.md) for release history. Live acceptance covers openGauss 7.0.0 in PG, A, B, C and D modes. Remaining gaps are listed under Open items; the [feature matrix](feature-matrix.md) records implementation and the [driver design](driver-design.md) records public contracts.

## Updating status

Change `[ ]` to `[x]` only when its acceptance conditions are met, and append the implementation commit, command or report. Record partial work and missing environments on the unchecked line. Track live server results separately from implementation and cross-builds. For research or proposed extensions, record the scope decision and keep unimplemented capabilities visible.

## Open items

- **Server coverage:** 5.x/6.x builds, non-UTF8/SQL_ASCII server encodings and primary/standby HA endpoints still need endpoints. The 2026-12-30 run covered PG, A, B, C and D and single-node `target_session_attrs` role selection (`TestLiveTargetSessionAttrs`).
- **TLS:** mutual TLS is live-covered by `TestLiveClientCertificate` (2026-12-30) with a temporary client certificate signed by the server CA and a temporary cert-HBA user; the test is opt-in through `OPENGAUSS_MTLS_*`.
- **Authentication:** MD5 (request 5), SHA256 (request 10), MD5-SHA256 (request 11) and SM3 (request 13) are live-covered on 7.0.0 (2026-12-30). Request 11 carries no iteration count, so the driver uses the server default 10000-iteration PBKDF2 derivation and its encoded iteration suffix; custom per-role iteration counts and Lite's 2048-iteration variant remain untested. GSSAPI still relies on a caller-provided `RegisterGSSProvider` (no shipped Kerberos provider); Windows SSPI and Lite request 12 are unsupported.
- **COPY and listener limits:** `COPY FROM FILE/PIPE`, very large COPY streams, long listener outages and silent peer loss remain unmeasured. Thread-pool mode rejects `LISTEN` with SQLSTATE 0A000; notifications passed live on 2026-12-30 in all five compatibility databases with the thread pool temporarily off.
- **Out of scope:** the streaming replication protocol, fully encrypted databases, the dolphin MySQL-wire listener and oGRAC are not implemented. See [the feature matrix](feature-matrix.md#protocol-and-edition-research-f13).
- **Known API limits:** `ColumnTypeNullable` stays unknown; `LastInsertId` is unsupported; JSON/UUID and other unmapped values stay text; vectors use text binding with no typed codec.

## Compatibility mode work (2026-12-16)

- [x] **Mode declaration and DSN parsing.** `Config.CompatibilityMode` and
  `compatibilityMode` accept `auto` (default), `A`, `B`, `C`, `PG` and `D`;
  values are case-insensitive and `compatibility_mode` is accepted as an
  alias. The setting is validated locally, conflicts are rejected and it is
  never sent in the startup packet. Offline:
  `TestCompatibilityModeFromDSN`,
  `TestCompatibilityModeConfigCanonicalizesAndDefaults`,
  `TestCompatibilityModeRejectsInvalidAndConflictingDeclarations`,
  `TestCompatibilityModeDuplicateKeywordValues`,
  `TestCompatibilityModeServiceFileAliasPrecedence`,
  `TestCompatibilityModeRejectsServiceFileAliasConflict`,
  `TestCompatibilityModeIsNotSentInStartupPacket`.
- [x] **Explicit validation and auto resolution.** An explicit concrete mode
  is checked once when a physical connection opens; a conflict fails at the
  `compatibility_mode` stage with both values. `auto` caches the mode per
  physical connection, resolving lazily for quoted COPY and once at open for a
  dedicated Listener session. Probe completion is drained before caching or
  pinning; incomplete, canceled, empty/null, unknown or `auto` reports fail
  without pinning the connector. The first valid observed mode pins the
  connector. Offline:
  `TestCompatibilityModeAutoProbesOncePerConnection`,
  `TestCompatibilityModeExplicitDeclarationMatchesServer`,
  `TestCompatibilityModeExplicitDeclarationRejectsServerMismatch`,
  `TestCompatibilityModeRejectsIncompleteProbeBeforePinning`,
  `TestExplicitCompatibilityModeConnectHonorsCancellation`,
  `TestCompatibilityModeRejectsEmptyOrNonTextServerReports`,
  `TestCompatibilityModeRejectsUnknownServerReport`,
  `TestConnectorRejectsConflictingObservedCompatibilityModes`.
- [x] **Identifier quoting and COPY failures.** Generated identifiers remain
  backtick-quoted in B mode (or `U&"..."` when a B-mode name contains a
  backtick) and double-quoted in PG/A/C/D; Listener and COPY use the resolved
  mode. A quoted COPY identifier returns a failed probe instead of silently
  guessing double quotes. Offline:
  `TestListenerUsesExplicitCompatibilityMode`,
  `TestListenerAutoResolvesAtSessionOpenBeforeSimpleChannel`,
  `TestListenerRejectsServerCompatibilityMismatch`,
  `TestCopyInQuotedNamesDoNotGuessCompatibilityMode`,
  `TestCopyInReusesConnectionCompatibilityCache`,
  `TestCopyInAutoModeCachesAfterFirstProbe`,
  `TestAutoModeSimpleCopyInSkipsCompatibilityProbe`,
  `TestAutoModeParameterizedQuerySkipsCompatibilityProbe`,
  `TestAutoModeSimpleQuerySkipsCompatibilityProbe`. Under `auto`, the first
  quoted COPY on an unresolved connection probes on the transaction's pinned
  session after `BEGIN`; a server-side probe failure aborts that transaction.
  An explicit mode is validated before any transaction and avoids the probe.
  The internal transaction marker is private and only used for a usable
  transaction; an aborted transaction forwards `SHOW sql_compatibility` to the
  server and preserves SQLSTATE `25P02`, covered by
  `TestCopyInPreservesAbortedTransactionErrorAfterCachingMode`; a caller's own
  SHOW is never intercepted, covered by
  `TestCallerCompatibilityQueryIsNotIntercepted`.
- [x] **Placeholders stay `$n`.** No `?`/`:name` rewriting was added:
  `compatibilityMode` describes server SQL semantics, not a client placeholder
  style. This decision is recorded in the README and driver design.
- [x] **Live acceptance.** On 2026-12-30 the full `TestLive` suite ran in all
  five compatibility databases (`appdb` PG, `appdb_a` A, `appdb_b` B,
  `appdb_c` C and `appdb_d` D) against openGauss 7.0.0 build 2397a86f at
  `172.16.2.101:5432`, as `ogadmin`, over `sslmode=verify-full` with the server
  CA. With `enable_thread_pool=off`, every database passed all 29 core cases,
  including `TestLiveNotifications`, and `TestLiveAuthenticationVariant`
  passed against a temporary md5-HBA/combined-storage account; the opt-in
  client-certificate case was skipped in that run and passed separately with a
  temporary certificate. `TestLiveModernSQL` exercised JSONB path functions in
  all five modes and reported identity/`ON CONFLICT` as not exercised in A, C
  and D (passed in PG and B). The 2026-12-17 run covered PG/A/B over
  `sslmode=require` with 27 of 28 cases passed; those earlier results remain in
  the record below.

## Live acceptance

The full live suite is the release gate. Run it against a disposable database
for each compatibility mode; a skip is not a pass. The
[runbook](live-acceptance.md) records prerequisites, commands, skip reasons and
the result template.

### Result record

Append one row per run. Use passed, failed, not applicable on server, or
environment unavailable. For failures, include the failing case and SQLSTATE or
protocol stage. Redact connection secrets.

| Date | Driver tree / Go | Server build / modes | Environment | Suite | Result |
| --- | --- | --- | --- | --- | --- |
| 2026-12-14 | working tree after `fdf9dd7` / Go 1.27.4 windows/amd64 | openGauss 7.0.0 build 2397a86f, PG, A and B | `sslmode=verify-full` with server CA; `enable_thread_pool=on` (temporarily off for notifications); `wal_level=logical`; `ogadmin` | `TestLive*` (21 cases) | passed; thread-pool `TestLiveNotifications` skipped, notifications passed after restart with the thread pool off |
| 2026-12-16 | `feat/compatibility-mode` tree / Go 1.27.4 windows/amd64 | openGauss 7.0.0 build 2397a86f, PG, A and B | `sslmode=require`; `appuser` | `TestLiveCompatibilityMode`, `TestLiveQuotedIdentifiers` | passed 2/2 in each database |
| 2026-12-16 | `feat/compatibility-mode` tree / Go 1.27.4 windows/amd64 | openGauss 7.0.0 build 2397a86f, PG, A and B | `sslmode=require`; `ogadmin` | full `TestLive` (28 cases per database) | 27 passed, 1 skipped per database (`TestLiveNotifications`); `TestLiveTLS` skipped without CA |
| 2026-12-17 | `bebe775` tree / Go 1.27.4 windows/amd64 | openGauss 7.0.0 build 2397a86f, PG, A and B | `sslmode=require` with server CA (`OPENGAUSS_SSLROOTCERT`); `enable_thread_pool=on`; `wal_level=logical`; `ogadmin`; explicit `compatibilityMode` | full `TestLive` (28 cases per database) | 27 passed, 1 skipped per database (`TestLiveNotifications`, thread-pool LISTEN; `TestLiveTLS` passed) |
| 2026-12-30 | working tree after `574c810` / Go 1.27.5 windows/amd64 | openGauss 7.0.0 build 2397a86f, PG, A, B, C and D | `sslmode=verify-full` with server CA; temporary `enable_thread_pool=off`; `wal_level=logical`; `ogadmin`; explicit `compatibilityMode`; temporary MD5 user via `OPENGAUSS_AUTH_DSN` | full `TestLive` (31 functions: 29 core + 2 opt-in) | 30 passed, 1 skipped per database (`TestLiveClientCertificate`, env unset); all core cases including `TestLiveNotifications` passed, and `TestLiveAuthenticationVariant` passed; server restored afterwards |
| 2026-12-30 | working tree after `574c810` / Go 1.27.5 windows/amd64 | openGauss 7.0.0 build 2397a86f, `appdb` PG | temporary mTLS HBA user and client certificate; `sslmode=verify-full`; restored afterwards | `TestLiveClientCertificate`; `TestLiveAuthenticationVariant` for requests 11/5/13 | mTLS passed (client certificate accepted, missing certificate rejected); MD5-SHA256 (11), MD5 (5) and SM3 (13) variants passed live |
| 2026-12-30 | working tree after `574c810` / Go 1.27.5 windows/amd64 | openGauss 7.0.0 build 2397a86f, `appdb` PG after restoring the original configuration | `enable_thread_pool=on`; `password_encryption_type=2`; `sslmode=verify-full`; `ogadmin` and `appuser` | full `TestLive` (31 functions) | `ogadmin`: 28 passed, 3 skipped (`TestLiveNotifications`, opt-in auth/mTLS); `appuser`: 27 passed, 4 skipped (adds `TestLiveLogicalDecoding`) |

The latest run used `go test -run '^TestLive' -count=1 -timeout 8m -v .` with
`OPENGAUSS_DSN` pointing at the five mode databases; passwords and the CA path
are redacted here. `OPENGAUSS_AUTH_DSN` was set only for the temporary
authentication-variant account, and `OPENGAUSS_MTLS_*` only for the separate
client-certificate check.

## Release checks

- [x] Run builds and unit tests with `CGO_ENABLED=0`, the race detector and cross-builds in CI, and the live suite in 7.0.0 PG, A and B modes.
- [x] Review direct, transitive and optional dependencies: `go.mod` requires no external module, and the shipped code imports only the standard library and `internal/` packages.
- [x] Link every published version/feature claim to live evidence, and list the limitations and untested configurations in the README, feature matrix and this tracker.
- [x] Cover the migration surface: upstream DSNs and `database/sql` calls are exercised by `config_compat_test.go` and `examples_test.go`, and the only renamed helper surface is the `mogdb` driver alias documented in [driver-design.md](driver-design.md#migration-notes-for-unimplemented-settings).

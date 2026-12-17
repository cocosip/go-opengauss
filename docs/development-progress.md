# Development and compatibility tracker

Baseline: 2026-11-24. Releases: `v0.1.0`, 2026-12-01; `v0.1.1`, 2026-12-01; `v0.1.2`, 2026-12-02; `v0.1.3`, 2026-12-09; `v0.2.0`, 2026-12-15; `v0.3.0`, 2026-12-17. Target module: `github.com/cocosip/go-opengauss`. Target toolchain: Go 1.26.0. Live acceptance covers openGauss 7.0.0 in PG, A and B modes. Remaining gaps are listed under Open items; the [feature matrix](feature-matrix.md) records implementation and the [driver design](driver-design.md) records public contracts.

## Updating status

Change `[ ]` to `[x]` only when its acceptance conditions are met, and append the implementation commit, command or report. Record partial work and missing environments on the unchecked line. Track live server results separately from implementation and cross-builds. For research or proposed extensions, record the scope decision and keep unimplemented capabilities visible.

## Open items

- **Server coverage:** 5.x/6.x builds, C/D compatibility databases, non-UTF8/SQL_ASCII server encodings, primary/standby HA and live `target_session_attrs` role probes still need endpoints.
- **TLS:** a mutually authenticated client-certificate exchange is unmeasured because the test server does not request a client certificate.
- **Authentication:** GSSAPI still relies on a caller-provided `RegisterGSSProvider` (no shipped Kerberos provider); Windows SSPI and Lite request 12 are unsupported.
- **COPY and listener limits:** `COPY FROM FILE/PIPE`, very large COPY streams, long listener outages and silent peer loss remain unmeasured. Thread-pool mode rejects `LISTEN` with SQLSTATE 0A000; notifications passed live on 2026-12-14 with the thread pool temporarily off.
- **Out of scope:** the streaming replication protocol, fully encrypted databases, the dolphin MySQL-wire listener and oGRAC are not implemented. See [the feature matrix](feature-matrix.md#protocol-and-edition-research-f13).
- **Known API limits:** `ColumnTypeNullable` stays unknown; `LastInsertId` is unsupported; JSON/UUID and other unmapped values stay text; vectors use text binding with no typed codec.

## v0.3.0 compatibilityMode work (2026-12-16)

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
  backtick-quoted in B mode and double-quoted in PG/A/C/D; Listener and COPY
  use the resolved mode. A quoted COPY identifier returns a failed probe
  instead of silently guessing double quotes. Offline:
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
- [x] **Live acceptance.** On 2026-12-17 the full 28-case `TestLive` suite ran
  in `appdb` (PG), `appdb_a` (A) and `appdb_b` (B) against openGauss 7.0.0
  build 2397a86f at `172.16.2.101:5432`, as `ogadmin`, over `sslmode=require`
  with `OPENGAUSS_SSLROOTCERT` set to the server CA: 27 passed per database,
  and only `TestLiveNotifications` was skipped because LISTEN is rejected in
  thread-pool mode with SQLSTATE 0A000. `TestLiveTLS` and
  `TestLiveCompatibilityMode` passed. C/D databases are not available on this
  server, so those modes have offline coverage only.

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

The latest run used `go test -run '^TestLive' -count=1 -timeout 5m -v .` with
`OPENGAUSS_DSN` pointing at `appdb`, `appdb_a` and `appdb_b`; passwords and the
CA path are redacted here.

## Release checks

- [x] Run builds and unit tests with Go 1.26.0 and `CGO_ENABLED=0`; run the race detector and the cross-builds with Go 1.27.4; run the live suite in 7.0.0 PG, A and B modes.
- [x] Review direct, transitive and optional dependencies: `go.mod` requires no external module, and the shipped code imports only the standard library and `internal/` packages.
- [x] Link every published version/feature claim to live evidence, and list the limitations and untested configurations in the README, feature matrix and this tracker.
- [x] Cover the migration surface: upstream DSNs and `database/sql` calls are exercised by `config_compat_test.go` and `examples_test.go`, and the only renamed helper surface is the `mogdb` driver alias documented in [driver-design.md](driver-design.md#migration-notes-for-unimplemented-settings).

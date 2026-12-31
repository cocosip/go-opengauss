# Live acceptance runbook

This runbook provisions a disposable openGauss endpoint and records the live
evidence cited by the README, feature matrix and changelog. It was executed
against the 172.16.2.101 single-node environment in PG, A, B, C
and D modes. That environment runs openGauss 7.0.0 with `ssl=on`,
`enable_thread_pool=on` and `wal_level=logical`, and needs
`OPENGAUSS_SSLROOTCERT` for the TLS cases. The 2026-12-30 run covered all five
mode databases: with `enable_thread_pool` temporarily off, 30 of the 31
`TestLive` functions passed per database and only the opt-in
`TestLiveClientCertificate` skipped; the 29 core cases (including
notifications) and the MD5 authentication variant passed. The 2026-12-17 run
passed 27 of 28 cases per PG/A/B database over `sslmode=require` with the
server CA; only the thread-pool `TestLiveNotifications` case skipped. All
temporary server HBA/GUC changes, users and certificates were removed and the
original configuration restored after the run. The Docker recipe below is kept
for a clean endpoint; TLS is excluded from the container recipe unless
certificates are provisioned with it. The commands follow the official 7.0
container guide and must be adjusted to the build you actually run. Anything
not observed on a real server stays listed under Open coverage below.

## Minimum acceptance

`TestLiveFirstMilestone` is the smallest gate for a new endpoint and covers the
original first-run plan: `NewConnector`/`sql.OpenDB`, `PingContext` under a
deadline, `SELECT version()` plus `DetectServerVersion`, a bound integer, a
temporary table on a pinned `sql.Conn`, a rolled-back transaction and a reused
session. The full live suite also exercises `sql.Open("opengauss", dsn)`;
rejected-login handling is covered by the offline startup tests. Run the gate
first with `-run '^TestLiveFirstMilestone$'`; the full suite below is the
release gate.

The scripted-peer tests in the ordinary `go test ./...` run cover wire cases a
live server cannot force reliably, such as truncated frames, unknown
authentication methods, stalled startup and cancellation. They do not replace
live evidence.

## 1. Prerequisites

- A Linux host, or Docker Desktop using the Linux engine (WSL2). The image is a
  Linux container; Windows containers will not run it.
- Room for the image (about 1.8 GB) and a disposable database.
- A Go toolchain matching or newer than [go.mod](../go.mod) and this checkout.
- `gsql` is not required on the host; the commands below run it in the
  container.

## 2. Start the container

```bash
docker pull opengauss/opengauss-server:latest

# If Docker Hub is unreachable, the official guide offers a mirror:
# docker pull quay.io/opengauss/opengauss-server:latest

docker run --name opengauss-live --privileged=true -d \
  -e GS_PASSWORD='LiveTest#2026' \
  -p 8888:5432 \
  opengauss/opengauss-server:latest
```

`GS_PASSWORD` is required. It must be at least 8 characters and contain upper
case, lower case, a digit and one of `#?!@$%^&*-`. The image creates the `omm`
superuser and trusts local connections; connections from the host must supply
the password, which is the path the driver exercises.

Wait for startup, then confirm the server answers:

```bash
docker logs -f opengauss-live
# The database logs its startup; stop following with Ctrl+C once it is up.

docker exec -u omm opengauss-live bash -lc \
  'gsql -d postgres -p 5432 -c "select version();"'
```

If `gsql` is not on `PATH`, use `/usr/local/opengauss/bin/gsql`. The data
directory is normally `/usr/local/opengauss/data`.

## 3. Create a disposable database and account

```bash
docker exec -u omm opengauss-live bash -lc \
  'gsql -d postgres -p 5432 -c "CREATE DATABASE opengauss_live;"'

docker exec -u omm opengauss-live bash -lc \
  "gsql -d postgres -p 5432 -c \"CREATE USER live_test IDENTIFIED BY 'LiveTest#2026';\""

docker exec -u omm opengauss-live bash -lc \
  'gsql -d postgres -p 5432 -c "GRANT ALL PRIVILEGES ON DATABASE opengauss_live TO live_test;"'

# The database owner still needs CREATE on the public schema on this build:
# the default ACL grants only USAGE to PUBLIC. The function example also
# requires sysadmin for a function in public, so run TestLiveOfficialExamples
# as a sysadmin account (or create the function in an owned schema).
docker exec -u omm opengauss-live bash -lc \
  'gsql -d opengauss_live -p 5432 -c "GRANT CREATE ON SCHEMA public TO live_test;"'
```

Record the authentication the server will request:

```bash
docker exec -u omm opengauss-live bash -lc \
  'gsql -d postgres -p 5432 -c "SHOW password_encryption_type;"'
```

The GUC values are `0` (MD5), `1` (combined SHA256+MD5), `2` (SHA256) and `3`
(SM3) on builds that support it. The actual AuthenticationRequest also depends
on the HBA method: `sha256` requests code 10 for SHA256/combined storage, `md5`
requests code 5 for MD5/combined storage but code 11 (MD5-SHA256) for SHA256
storage, and `sm3` requests code 13 for SM3 storage. The first live report
should use the default; record the GUC, the HBA method, the observed request
code and the server banner instead of assuming them.

## 4. Run the live suite

PowerShell with TLS:

```powershell
$env:OPENGAUSS_DSN = 'host=172.16.2.101 port=5432 user=ogadmin password=... dbname=appdb sslmode=verify-full sslrootcert=C:/path/to/ca.crt connect_timeout=10'
$env:OPENGAUSS_SSLROOTCERT = 'C:\path\to\ca.crt'
go test -run '^TestLiveFirstMilestone$' -v .
```

bash:

```bash
export OPENGAUSS_DSN='host=172.16.2.101 port=5432 user=ogadmin password=... dbname=appdb sslmode=verify-full sslrootcert=/path/to/ca.crt connect_timeout=10'
export OPENGAUSS_SSLROOTCERT=/path/to/ca.crt
go test -run '^TestLiveFirstMilestone$' -v .
```

Without TLS, keep `sslmode=disable` and leave `OPENGAUSS_SSLROOTCERT` unset;
`TestLiveTLS` skips, and the rest of the suite runs unchanged. Run the same
suite against PG, A, B, C and D databases to cover all five modes; the
2026-12-30 run used `appdb`, `appdb_a`, `appdb_b`, `appdb_c` and `appdb_d`.
Then run the full suite:

```bash
go test -run '^TestLive' -v .
```

The 2026-12-17 release run used `sslmode=require` with
`OPENGAUSS_SSLROOTCERT` set and an explicit `compatibilityMode` matching each
database (`PG`, `A`, `B`). The 2026-12-30 run used `sslmode=verify-full`,
explicit `compatibilityMode` values `PG`, `A`, `B`, `C` and `D`, and the same
TLS root.

`TestLiveMultiVectorSearch` skips itself when the server lacks the vector type,
and `TestLiveCopyOut` skips when the account cannot create a table. The same
suite includes `TestLiveCopyBinaryIn`, which round-trips binary COPY input, and
`TestLiveVectorTypes`, which calls `DetectVectorTypes` before checking the
vector column; `TestLiveAutoVectorTypes` opens a connection with
`vector_types=auto` and checks the cached probe. `TestLiveTransactionOptions`
covers isolation and read-only options, `TestLiveCancellation` cancels a
`pg_sleep` and verifies pool recovery, and `TestLiveModernSQL` exercises JSONB
path functions plus identity and `ON CONFLICT` where the mode supports them.
`TestLiveTargetSessionAttrs` reads the server role once and checks that
`target_session_attrs` accepts the eligible policies and rejects the
ineligible ones (the single-node 7.0.0 endpoint is a primary read-write
server). A skip is not a pass; keep the matching feature row open and record
the reason.
On a thread-pool server `TestLiveNotifications` skips because `LISTEN` fails
with SQLSTATE 0A000; on a thread-pool-off server it runs the delivery,
rollback, commit and UNLISTEN cases. `TestLiveCopyProgress` skips when the
server does not publish `pg_stat_progress_copy`, and `TestLiveTLS` skips when
`OPENGAUSS_SSLROOTCERT` is unset. `TestLiveLogicalDecoding` skips when the
account lacks replication rights or the build lacks `mppdb_decoding`.

`TestLiveRuntimeParameters` opens a connection from `ParseDSN` with
`RuntimeParams{"TimeZone":"UTC"}` and checks the session default,
`TestLiveArrays` round-trips `bigint[]` and `text[]` parameters (quoting, a
NULL array, a NULL element through `GenericArray` and an empty array), and
`TestLiveByteaParameter` writes a raw `[]byte` to a `bytea` column, reads it
back and checks the hex text a `[]byte` leaves in a `text` column.

### Optional authentication and mTLS cases

Two cases skip in an ordinary run and are enabled by environment variables:

- `TestLiveAuthenticationVariant` reads `OPENGAUSS_AUTH_DSN` for a temporary
  account that exercises a different authentication exchange and optionally
  `OPENGAUSS_AUTH_USER` for the expected `SELECT current_user`; it defaults to
  the DSN user. On 2026-12-30 it passed for code 11 (HBA `md5` with a
  SHA256-stored user), code 5 (HBA `md5` with combined storage) and code 13
  (HBA `sm3` with SM3 storage). The request-11 proof uses the server's
  10000-iteration PBKDF2 default and encoded iteration suffix; request 11 sends
  no iteration count, so custom per-role counts are not inferable.
- `TestLiveClientCertificate` reads `OPENGAUSS_MTLS_DSN`, `OPENGAUSS_MTLS_CERT`,
  `OPENGAUSS_MTLS_KEY` and optionally `OPENGAUSS_MTLS_USER`, with
  `OPENGAUSS_SSLROOTCERT` as the fallback root CA. It checks that a client
  certificate authenticates the session and that the same account is rejected
  without one. On 2026-12-30 it passed with a temporary certificate whose CN
  matched the temporary account, a `hostssl ... cert` HBA rule and a server
  signed by the server CA; all were removed afterwards.

## 5. TLS verification

`TestLiveTLS` runs with `OPENGAUSS_SSLROOTCERT` set to the server CA PEM and
covers `sslmode=require`, `verify-full` against that CA, a `RegisterTLSConfig`
policy, an unrelated-root-pool failure and a mismatched host name (the last
one dials the real address through a custom dialer while claiming a name the
certificate does not cover). To provision a new endpoint:

1. Copy the CA that signed the server certificate to the client. On the
   172.16.2.101 host it is `/opt/opengauss/data/single_node/ca.crt`; the server
   certificate names `172.16.2.101` in its subject alternative names.
2. Set `OPENGAUSS_SSLROOTCERT` to that file and use a host name that appears in
   the certificate, for example `sslmode=verify-full sslrootcert=/path/to/ca.crt`.
3. Run `TestLiveTLS`, then the full suite. An `sslmode=disable` run is still
   valid for non-TLS evidence and sets the TLS column to "not exercised".

`TestLiveTLS` now also covers inline PEM root, certificate and key material and
an encrypted `sslkey` unlocked by `sslpassword`. Mutual TLS is covered by the
optional `TestLiveClientCertificate` case described above: set
`OPENGAUSS_MTLS_DSN` to a `verify-full` DSN for an account whose HBA line uses
`cert`, point `OPENGAUSS_MTLS_CERT`/`OPENGAUSS_MTLS_KEY` at a certificate whose
CN matches the account name and is signed by the server CA, and optionally set
`OPENGAUSS_MTLS_USER`. The test checks the authenticated session and that the
same account is rejected without a client certificate.

## 6. Record the result

Append one row per server build to the Result record below, with enough detail
to reproduce it:

| Field | Example |
| --- | --- |
| Date and commit | 2026-12-17, `bebe775` tree |
| Go and target | Output of `go version`, `<os>/<arch>`, `CGO_ENABLED=0` |
| Banner | `SELECT version()` verbatim |
| Edition and mode | Lite/full and compatibility mode |
| Authentication | SHA256, MD5, MD5-SHA256, SM3 or GSSAPI, with HBA method and observed request code |
| TLS | `verify-full` with the server CA, or `disable` when no TLS material is available |
| Command | `OPENGAUSS_DSN=... go test -run '^TestLive' -v .` with the password redacted |
| Results | Which `TestLive*` passed, skipped or failed |
| Notes | Extensions, missing privileges, certificate caveats |

### Result record

One row is appended per run. Use passed, failed, not applicable on server, or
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

Record a result only for conditions actually observed on a real server. An
offline suite, a cross-build or a scripted peer does not replace this evidence.

## 7. Clean up

```bash
docker rm -f opengauss-live
```

## 8. Other environments

- **GSSAPI**: needs a KDC, a ticket and a provider registered with
  `RegisterGSSProvider`; the image alone cannot exercise it. The module ships no
  Kerberos provider.
- **Lite**: needs a Lite server build; request 12 is still unimplemented.
- **HA and `target_session_attrs`**: needs a primary and a standby; see F07.
- **Thread pool**: with `enable_thread_pool=on` the server rejects `LISTEN`
  with SQLSTATE 0A000. Set it off and restart (`gs_guc set -D <data dir> -c
  "enable_thread_pool = off"`, then `gs_ctl restart`) to run
  `TestLiveNotifications`; restore it afterwards. The 2026-12-14 run did this
  and passed the notification cases; the 2026-12-30 run did the same in all
  five compatibility databases, then restored `enable_thread_pool=on`.
- **Authentication variants**: temporarily set `password_encryption_type`
  (0/1/2/3), add the matching HBA rule, reload and create a disposable user;
  run `TestLiveAuthenticationVariant` with `OPENGAUSS_AUTH_DSN`. Drop the user,
  restore `pg_hba.conf` and `postgresql.conf`, and restart before recording the
  default run.
- **Compatibility databases**: PG, A, B, C and D passed on 2026-12-30. In A, C
  and D `TestLiveModernSQL` exercises JSONB path functions but skips the
  identity/`ON CONFLICT` tail; those passed in PG and B.
- **B mode**: the database rejects double-quoted identifiers. COPY and listener
  helpers write backticks for a name that needs quoting in B mode (or `U&"..."`
  when the name itself contains a backtick), while PG, A, C and D use double
  quotes. `CopyIn` probes `sql_compatibility` only when a name needs quoting;
  `Listener` resolves auto mode once when its dedicated session opens.
  `TestLiveQuotedIdentifiers` covers a mixed-case table, a table name with an
  embedded backtick, and a reserved column in PG, A, B, C and D modes.
- **Cross-version**: repeat the run with a 6.0.x image or endpoint and keep the
  two reports separate.

## Open coverage

- **Server coverage:** 5.x/6.x builds, non-UTF8/SQL_ASCII server encodings and
  primary/standby HA endpoints still need endpoints. The 2026-12-30 run covered
  PG, A, B, C and D and single-node `target_session_attrs` role selection
  (`TestLiveTargetSessionAttrs`).
- **TLS:** mutual TLS is live-covered by `TestLiveClientCertificate` with a
  temporary client certificate signed by the server CA and a temporary cert-HBA
  user; the test is opt-in through `OPENGAUSS_MTLS_*`.
- **Authentication:** MD5 (request 5), SHA256 (request 10), MD5-SHA256
  (request 11) and SM3 (request 13) are live-covered on 7.0.0. Request 11
  carries no iteration count, so the driver uses the server default
  10000-iteration PBKDF2 derivation and its encoded iteration suffix; custom
  per-role iteration counts and Lite's 2048-iteration variant remain untested.
  GSSAPI still relies on a caller-provided `RegisterGSSProvider` (no shipped
  Kerberos provider); Windows SSPI and Lite request 12 are unsupported.
- **COPY and listener limits:** `COPY FROM FILE/PIPE`, very large COPY streams,
  long listener outages and silent peer loss remain unmeasured. Thread-pool
  mode rejects `LISTEN` with SQLSTATE 0A000; notifications passed live in all
  five compatibility databases with the thread pool temporarily off.
- **Out of scope:** the streaming replication protocol, fully encrypted
  databases, the dolphin MySQL-wire listener and oGRAC are not implemented. See
  [the feature matrix](feature-matrix.md#protocol-and-edition-research-f13).
- **Known API limits:** `ColumnTypeNullable` stays unknown; `LastInsertId` is
  unsupported; JSON/UUID and other unmapped values stay text; vectors use text
  binding with no typed codec.

Sources: [openGauss 7.0 container installation](https://docs.opengauss.org/zh/docs/7.0.0/installation_guide/installing_the_container_image.html)
and [7.0.0-RC1 container guide](https://docs.opengauss.org/zh/docs/7.0.0-RC1/docs/InstallationGuide/%E5%AE%B9%E5%99%A8%E9%95%9C%E5%83%8F%E5%AE%89%E8%A3%85.html).

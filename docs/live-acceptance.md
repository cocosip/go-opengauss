# Live acceptance runbook

This runbook provisions a disposable openGauss endpoint and records the live
evidence that [development-progress.md](development-progress.md) requires. It
was executed for `v0.1.0` on 2026-12-01 against openGauss 7.0.0 B- and A-mode
databases, and again on 2026-12-14 against the 172.16.2.101 single-node
environment in PG, A and B modes over TLS `verify-full`. That environment has
`ssl=on`, `enable_thread_pool=on` and `wal_level=logical`, and needs
`OPENGAUSS_SSLROOTCERT` for the TLS cases. The Docker recipe below is kept for a
clean endpoint; TLS is excluded from the container recipe unless certificates
are provisioned with it. The commands follow the official 7.0 container guide
and must be adjusted to the build you actually run. Anything not observed on a
real server stays unchecked in the tracker.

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
- Go 1.26 or newer and this checkout.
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

`2` is SHA256 (request 10), `1` is MD5 (request 5) and `3` is SM3 (request 13)
on builds that support it. The first live report should use the default;
record the actual value and the server banner instead of assuming them.

## 4. Run the live suite

PowerShell with TLS (the 2026-12-14 shape):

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
suite against a PG, A and B database to cover all three modes; the 2026-12-14
run used `appdb`, `appdb_a` and `appdb_b`. Then run the full suite:

```bash
go test -run '^TestLive' -v .
```

`TestLiveMultiVectorSearch` skips itself when the server lacks the vector type,
and `TestLiveCopyOut` skips when the account cannot create a table. The same
suite includes `TestLiveCopyBinaryIn`, which round-trips binary COPY input, and
`TestLiveVectorTypes`, which calls `DetectVectorTypes` before checking the
vector column; `TestLiveAutoVectorTypes` opens a connection with
`vector_types=auto` and checks the cached probe. `TestLiveTransactionOptions`
covers isolation and read-only options, `TestLiveCancellation` cancels a
`pg_sleep` and verifies pool recovery, and `TestLiveModernSQL` exercises JSONB
path functions plus identity and `ON CONFLICT` where the mode supports them. A
skip is not a pass; keep the matching feature row open and record the reason.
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
back and checks the hex text a `[]byte` leaves in a `text` column. All three
passed on 2026-12-02 against openGauss 7.0.0 build 2397a86f in B mode with the
Dolphin plugin and `enable_thread_pool=off`; that run found the quoted-empty
array element bug fixed in the array parser.

The 2026-12-09 run used a B-mode, Dolphin-enabled 7.0.0 server
(`sql_compatibility=B`, `enable_thread_pool=off`, schema `risdb`) with
`sslmode=disable` over a site-to-site tunnel, so the DSN pointed at a local
forward of the native port and the TLS column stays deferred. That server asks
for MD5 (`password_encryption_type=1`), which gave request 5 its first live
run, and all eighteen cases passed, including arrays, a raw `[]byte` bytea
round trip and runtime parameters. B mode still refuses `ON CONFLICT` with
SQLSTATE 0A000, which the test records as a skip rather than a pass.

## 5. TLS verification (deferred)

TLS was resumed on 2026-12-14. `TestLiveTLS` runs with `OPENGAUSS_SSLROOTCERT`
set to the server CA PEM and covers `sslmode=require`, `verify-full` against
that CA, a `RegisterTLSConfig` policy, an unrelated-root-pool failure and a
mismatched host name (the last one dials the real address through a custom
dialer while claiming a name the certificate does not cover). To provision a
new endpoint:

1. Copy the CA that signed the server certificate to the client. On the
   172.16.2.101 host it is `/opt/opengauss/data/single_node/ca.crt`; the server
   certificate names `172.16.2.101` in its subject alternative names.
2. Set `OPENGAUSS_SSLROOTCERT` to that file and use a host name that appears in
   the certificate, for example `sslmode=verify-full sslrootcert=/path/to/ca.crt`.
3. Run `TestLiveTLS`, then the full suite. An `sslmode=disable` run is still
   valid for non-TLS evidence and sets the TLS column to "not exercised".

`TestLiveTLS` now also covers inline PEM root, certificate and key material and
an encrypted `sslkey` unlocked by `sslpassword`. A mutually authenticated
client-certificate exchange remains open because the test server does not
request a client certificate.

The 2026-12-15 feature run added `TestLiveQuotedIdentifiers` (a mixed-case
table and reserved column in PG, A and B), `TestLiveNoticeHandler`,
`TestLivePreparedBinaryResults` (int2/int4/int8/bytea/uuid plus a text column),
`TestLiveHstore` (hstore is installed in all three databases),
`TestLiveNullTime`, `TestLiveCapabilities` and the helper-based
`TestLiveLogicalDecoding`. In each of `appdb`, `appdb_a` and `appdb_b` the
suite had 28 `TestLive*` cases: 27 passed
and only `TestLiveNotifications` skipped because the server has the thread pool
enabled.

## 6. Record the result

Append one row per server build to the tracker, with enough detail to reproduce
it:

| Field | Example |
| --- | --- |
| Date and commit | 2026-12-14, working tree after `fdf9dd7` |
| Go and target | Go 1.26.0, linux/amd64, CGO disabled |
| Banner | `SELECT version()` verbatim |
| Edition and mode | Lite/full and compatibility mode |
| Authentication | SHA256, MD5, SM3 or GSSAPI |
| TLS | `verify-full` with the server CA, or `disable` when no TLS material is available |
| Command | `OPENGAUSS_DSN=... go test -run '^TestLive' -v .` with the password redacted |
| Results | Which `TestLive*` passed, skipped or failed |
| Notes | Extensions, missing privileges, certificate caveats |

Mark a tracker box only when its acceptance conditions are actually observed.
An offline suite, a cross-build or a scripted peer does not replace this
evidence.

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
  and passed the notification cases.
- **B mode**: the database rejects double-quoted identifiers. COPY and listener
  helpers write backticks for a name that needs quoting in B mode, while PG,
  A, C and D use double quotes. `CopyIn` probes `sql_compatibility` only when a
  name needs quoting; `Listener` resolves auto mode once when its dedicated
  session opens. `TestLiveQuotedIdentifiers` covers a mixed-case table and a
  reserved column in PG, A and B mode.
- **Cross-version**: repeat the run with a 6.0.x image or endpoint and keep the
  two reports separate.

Sources: [openGauss 7.0 container installation](https://docs.opengauss.org/zh/docs/7.0.0/installation_guide/installing_the_container_image.html)
and [7.0.0-RC1 container guide](https://docs.opengauss.org/zh/docs/7.0.0-RC1/docs/InstallationGuide/%E5%AE%B9%E5%99%A8%E9%95%9C%E5%83%8F%E5%AE%89%E8%A3%85.html).

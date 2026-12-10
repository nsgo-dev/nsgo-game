---
title: Deploying backend services
description: Put the services into production with Postgres, backups and monitoring.
group: Multiplayer & Online
order: 135
---

Production runs on Postgres. Embedded stores are for development, tests, or a single machine you back up yourself, and memory stores are for tests only.

## Choosing a store

| Environment | Accounts (`accountsd`) | Cloud save (`cloudsaved`) | Leaderboard (`leaderboardd`) |
| --- | --- | --- | --- |
| Production | Postgres (`pgstore`, `-postgres`) | Postgres (`pgstore`, `-postgres`) | Postgres (`pgstore`, `-postgres` or `LEADERBOARD_POSTGRES_DSN`) |
| Single node you back up yourself, local development, tests | SQLite (`sqlitestore`, `-sqlite`) | SQLite (`sqlitestore`, `-sqlite`) | SQLite (`sqlitestore`, `-sqlite`) or JSON Lines (`-data`) |
| Tests only | `accounts.NewMemoryStore` | `cloudsave.NewMemoryStore` | `selfhost.NewMemoryStore` |

All three services prefix their table names (`accounts`, `account_identities`, `account_sessions`, `accounts_schema`; `cloudsave_slots`, `cloudsave_versions`, `cloudsave_schema`; `leaderboard_records`, `leaderboard_period_counts`, `leaderboard_hidden`, `leaderboard_resets`, `leaderboard_schema`). You can point them at one Postgres database (either in the default schema or in one schema per service via `search_path` in the DSN) or at separate databases when you want separate credentials or independent scaling.

Each daemon takes its Postgres connection string from the environment so secrets stay off process command lines:

- `ACCOUNTS_POSTGRES_DSN` — required by `accountsd serve -postgres`.
- `CLOUDSAVE_POSTGRES_DSN` — required by `cloudsaved serve -postgres`.
- `LEADERBOARD_POSTGRES_DSN` — read by `leaderboardd serve` when `-data`, `-sqlite` and `-postgres` are omitted (or passed via `-postgres <dsn>`).

## SQLite limits

SQLite (`sqlitestore`) is pure Go and requires no external server, which makes it convenient on a laptop or on one small VM. Know what it cannot survive before putting player data on it:

- **One process per file**: every `sqlitestore` opens a single writer connection in write-ahead logging (WAL) mode. You cannot run a second replica of the daemon against the same file behind a load balancer, and placing a SQLite file on a network filesystem (NFS, EFS) corrupts it.
- **No point-in-time recovery**: recovery granularity is only as recent as your last full backup.
- **WAL files must be backed up together**: SQLite writes `<file>-wal` and `<file>-shm` beside `<file>`. Never copy the main `.db` file alone while the daemon is running. Either stop the daemon and copy all three files together, or take a consistent online snapshot with SQLite's backup API (such as `sqlite3 saves.db ".backup saves-backup.db"`).
- **The volume must outlive the container**: a container with an ephemeral disk loses every account and save the moment the orchestrator reschedules it onto another node. Mount a durable volume with regular off-node backups.

## Leaderboard persistence and ranking

`leaderboardd` supports three stores:

- **File store (`-data <dir>`)**: keeps one JSON Lines file per board period plus `_admin.yaml`. It ranks in memory (`selfhost.MemoryRanker`) for a single process, loads every active period at startup, and its startup time grows with the number of stored entries. Pass `-sync` to flush every score to disk before acknowledging it on a machine that may lose power.
- **SQL stores (`-sqlite <file>`, `-postgres` / `LEADERBOARD_POSTGRES_DSN`)**: persist scores, period counts, hidden accounts and manual resets transactionally and execute ranking queries directly in SQL (`selfhost.Ranker`) without loading entries into memory at startup.

With Postgres (`-postgres` / `LEADERBOARD_POSTGRES_DSN`), **several `leaderboardd` replicas can serve the same board concurrently** behind a load balancer: atomic upserts preserve the best score and increments across processes, and scores, deletions, hidings and manual resets made through one process are immediately visible to every other process. SQLite remains single-process per file as noted above.

## Backups, restores and schema upgrades

Back up Postgres with managed snapshots (with point-in-time recovery enabled) or `pg_dump`, and rehearse restoring a backup into a fresh database before launch and after major upgrades.

Each SQL store records its schema version in its own table: `accounts_schema` (accounts), `cloudsave_schema` (cloud save) and `leaderboard_schema` (leaderboard). When a daemon opens its database, it creates missing tables or migrates older schemas automatically. On Postgres the migration takes an advisory lock, so several instances may start at once during a rolling deploy.

Every daemon refuses a database whose schema version is newer than the version it knows. Upgrades are **roll forward only**: do not start an older binary against a database a newer binary has migrated. Take a backup before deploying a release that bumps a schema version so you can restore it if you must roll back.

## Reference layout

The HTTP handlers of `accounts`, `cloudsave` and `leaderboard/selfhost` do not terminate TLS and do not enforce rate limits. Run all three daemons behind one TLS-terminating reverse proxy (such as Caddy, nginx, Envoy or a cloud load balancer) that enforces per-IP and per-route rate limits and routes paths or hostnames to each daemon's player-facing listener.

Give each daemon an explicit listen address (`accountsd` defaults to `:8080`, `cloudsaved` to `:8081` and `leaderboardd` to `:8082`) and keep `metrics` and `admin` listeners bound to private addresses the public proxy never forwards:

```sh
ACCOUNTS_POSTGRES_DSN="$ACCOUNTS_DSN" \
  accountsd serve -config accounts.yaml -key key.pem -keyset keys.yaml -postgres -addr 127.0.0.1:8080

CLOUDSAVE_POSTGRES_DSN="$CLOUDSAVE_DSN" \
  cloudsaved serve -config cloudsave.yaml -keyset keys.yaml -postgres -addr 127.0.0.1:8081

LEADERBOARD_POSTGRES_DSN="$LEADERBOARD_DSN" \
  leaderboardd serve -config leaderboards.yaml -keyset keys.yaml -addr 127.0.0.1:8082
```

Pair this with separate private `metrics` addresses (for example `127.0.0.1:9101`, `127.0.0.1:9102` and `127.0.0.1:9103`) so the proxy and Prometheus reach `/healthz`, `/readyz` and `/metrics` without exposing them to players. For web builds served from another origin, list the game page's origin in each daemon's `allowedOrigins`.

### Key sharing and rotation

`accountsd genkey` creates a private signing key (`0600` PEM) and atomically appends its public key to `keys.yaml`. Keep the private key readable only by `accountsd`, and distribute `keys.yaml` to `cloudsaved`, `leaderboardd` and game servers through a protected secret store.

`cloudsaved` and `leaderboardd` read `-keyset` once at startup. To rotate the signing key without invalidating live tokens:

1. Run `accountsd genkey -config accounts.yaml -key key-new.pem -keyset keys.yaml` to generate the new key and add its public half to `keys.yaml`.
2. Distribute the updated `keys.yaml` to `cloudsaved`, `leaderboardd` and game servers, and restart `cloudsaved` and `leaderboardd` so they load the new public key.
3. Restart `accountsd` with `-key key-new.pem -keyset keys.yaml`; it signs new tokens with the new key while still accepting and serving every key in `keys.yaml`.
4. Once `tokenTTL` has elapsed so every token signed with the old key has expired, remove the old key from `keys.yaml`, redistribute it and delete the old private key.

### Operator admin listener

Give operators an [admin listener](admin.md) by adding an `admin:` block to each daemon's configuration. Bind it to a private address, never the public one the proxy forwards players to, and expose it only through a VPN or an access-controlled proxy that terminates TLS and sets `X-Forwarded-Proto: https`, so the session cookie is `Secure`. Keep each operators file in version control and its `.totp.yaml` secrets file and the audit directory on protected storage, and let every daemon that shares an operators file write the `.totp-used` directory beside it, where accepted TOTP codes are recorded; the audit directory is append-only text, so ship it to your log store like other logs.

## Health and metrics

Each daemon serves its deployment endpoints when its configuration sets `metrics` to a listen address. They are absent otherwise, and they never share the listener players reach:

```yaml
metrics: 127.0.0.1:9101
```

| Endpoint | Answers |
| --- | --- |
| `GET /healthz` | `200` while the process runs |
| `GET /readyz` | `200` while the database answers a ping within 2 seconds, else `503`; `leaderboardd -data` checks that its score directory is there |
| `GET /metrics` | The series below, in the Prometheus text format |

Point a load balancer's readiness probe at `/readyz`, so an instance that loses its database leaves rotation until the database is back, and a liveness probe at `/healthz`, which does not depend on the database, so the orchestrator does not restart every instance during a database outage. On SQLite, `/readyz`, `GET /admin/v1/health` and the store counts read through a second, read-only handle on the database file whenever `metrics` or `admin` is set, so a long write on the store's single connection, such as a large cloud save on a slow disk, neither fails the probe nor waits behind a scrape. The `metrics` endpoints have no authentication: bind `metrics` to `127.0.0.1`, a private interface or a port the proxy does not forward. A daemon whose `metrics` address is not loopback, such as `:9101` for an in-cluster Prometheus, logs a warning at startup to remind you. When an `admin:` block is configured, its listener also serves the same readiness check and Prometheus metrics at authenticated `GET /admin/v1/health` for operators with `health.read`.

| Series | Daemon | Meaning |
| --- | --- | --- |
| `nsgo_http_requests_total{route,code}` | all | Requests served, by route pattern (such as `POST /v1/guest`) and status code; requests no route matched count under `route="unmatched"` |
| `nsgo_http_request_duration_seconds{route}` | all | Histogram of the time to serve a request, from 5 ms to 10 s |
| `nsgo_accounts_signins_total{method}` | `accountsd` | Sign-ins that returned credentials, `method` one of `guest`, `register`, `email` and `identity` |
| `nsgo_accounts_signin_failures_total{method}` | `accountsd` | Sign-ins answered with an error status |
| `nsgo_accounts_accounts`, `nsgo_accounts_sessions` | `accountsd` | Accounts, and device sessions signed in and not yet signed out |
| `nsgo_cloudsave_accounts` | `cloudsaved` | Accounts with at least one slot, live or deleted |
| `nsgo_cloudsave_slots` | `cloudsaved` | Slots whose newest version is a save, not a deletion |
| `nsgo_cloudsave_stored_bytes` | `cloudsaved` | Payload bytes of every kept version of every slot |
| `nsgo_leaderboard_entries{board}` | `leaderboardd` | Accounts with a score in the board's current period |
| `nsgo_audit_dropped_total` | all (with `admin:`) | Audit records dropped before they reached the audit log |

The account, session, slot and byte counts scan their tables in full, so a daemon runs them at most once every 15 seconds and answers the scrapes in between with the last count; a scrape interval shorter than that sees the same values repeated. Each count gives up after 5 seconds and leaves its series out until the next count, with a warning in the log. A program that builds its own server around `accounts.New`, `cloudsave.New` or `selfhost.New` gets the same endpoints from package `servicehealth`: wrap the player handler in a `servicehealth.Requests`, add collectors to a `servicehealth.Health`, and serve it with `servicehealth.Listen` or mount it on another listener with `Register`. `servicehealth.AuditCollector` exports an `audit.Writer`'s dropped records as `nsgo_audit_dropped_total`.

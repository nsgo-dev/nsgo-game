---
title: admin
description: An operator console for the services, with roles and an audit log.
group: Multiplayer & Online
order: 148
---

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/admin"
```

`admin` gives the self-hosted services an operator door of their own: who the operators are, what each may do, how they sign in, a command registry, and an audit record of every operator call that changes something. `accountsd`, `cloudsaved`, `leaderboardd` and dedicated game servers (`server.yaml`) serve it on a second listener when their configuration has an `admin:` block, and a dedicated server can mount `gameserver.Inspector` and server commands on the same foundation. Operator routes never mount on a player-facing listener.

It is server-side code and does not depend on NSGo.

## Turning it on

Add an `admin:` block at the end of the daemon's or dedicated server's configuration file (`accounts.yaml`, `cloudsave.yaml`, `leaderboards.yaml` or `server.yaml`):

```yaml
admin:
  addr: 127.0.0.1:9090
  operators: operators.yaml
  audit: audit
  allowedOrigins:
    - https://console.example.com
  sessionTTL: 8h
  idleTimeout: 30m
  console: console.yaml
```

| Field | Meaning |
| --- | --- |
| `addr` | Address of the admin listener. It must differ from the daemon's `-addr`; keep it on a private network or behind a proxy only operators reach. |
| `operators` | The operators file. Its TOTP secrets, when an operator needs them, are in the file of the same name ending in `.totp.yaml`. |
| `audit` | Directory of the audit log, one JSON Lines file per UTC day ([audit log](formats.md#audit-log)). |
| `allowedOrigins` | Web origins of an operator console allowed to use a session from a browser. Command-line tools that use tokens need no entry. |
| `sessionTTL` | How long a session lasts from sign-in, 1m to 24h; 8h when omitted. |
| `idleTimeout` | How long a session lasts without a request, 1m to the session TTL; 30m (or the TTL, when shorter) when omitted. |
| `console` | The [operator console](#operator-console)'s `console.yaml`, for services whose admin listeners are on several origins. Without it the console manages this listener's service alone. |

Relative paths are relative to the configuration file's directory. Without the block the daemon has no admin listener and answers 404 for every `/admin/` path. The daemon reloads the operators and secrets files within a few seconds of a change; if the new files do not load, it logs why and keeps the previous ones.

## Operators and roles

`operators.yaml` lists the operators, each with a role and an argon2id password hash, never a plaintext password:

```yaml
version: 1
operators:
  - id: ada
    role: owner
    password: $argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g
    totp: required
  - id: ci
    role: viewer
    tokensNotBefore: "2026-11-30T12:00:00Z"
roles:
  support-lead:
    - '*.read'
    - accounts.*
```

An operator ID is 1 to 64 characters of `a-z`, `0-9`, `.`, `_` and `-`; audit records name it as `op:<id>`. An operator without a password cannot sign in with a session and uses bearer tokens only, as a CI job does. `totp: required` adds a code from an authenticator app at sign-in. `tokensNotBefore`, a UTC time in whole seconds, refuses the operator's bearer tokens issued before it.

A permission is a `service.action` string, such as `accounts.suspend` or `cloudsave.restore`. A role grants a list of patterns: `*` (everything), `service.*` (every action of one service), `*.action` (one action of every service) or an exact permission. `*.read` grants `accounts.read` but not `cloudsave.read.payload`, so reading a save's contents, which may hold personal data, needs its own grant. The built-in roles:

| Role | Patterns |
| --- | --- |
| `viewer` | `*.read`, which includes `audit.read`: the audit log, with every operator's actions and failed sign-ins |
| `support` | `*.read`, `accounts.export`, `accounts.revoke`, `accounts.suspend`, `cloudsave.read.payload`, `cloudsave.restore` |
| `moderator` | `*.read`, `accounts.revoke`, `accounts.suspend`, `leaderboard.delete`, `leaderboard.hide`, `server.kick` |
| `operator` | `*.read`, `accounts.*`, `cloudsave.*`, `leaderboard.*`, `server.*` |
| `owner` | `*` |

A file may define more roles under `roles:`, but not redefine a built-in one. The permissions this package, `gameserver.Inspector` and the game server's built-in commands check are `audit.read` (the audit log), `server.read` (runtime, matches, rooms, peers, and the `rooms` and `version` commands), `server.pprof` (profiles), `server.kick` (`kick`), `server.broadcast` (`broadcast`), `server.drain` (`drain`) and `server.reload` (`tables reload`); each service names its own operator routes' permissions on its page, such as cloud save's [operator routes](cloudsave.md#operator-routes).

## Managing operators

`game admin` edits the files, so no one writes a hash or a secret by hand:

```sh
printf '%s\n' "$ADA_PASSWORD" | go tool game admin operator add -role owner -totp ada
go tool game admin operator add -role viewer -no-password ci
printf '%s\n' "$NEW_PASSWORD" | go tool game admin operator passwd ada
go tool game admin operator totp ada
go tool game admin operator totp -off ada
go tool game admin operator revoke-tokens ci
```

`-file` names the operators file (`operators.yaml` by default). A password is read from the first line of standard input, 12 to 1024 characters; the line is echoed on a terminal, so pipe it in from a password manager or a secret store. `add -totp` and `totp` write a new 160-bit secret to the `.totp.yaml` file, readable by its owner alone, and print it with its `otpauth://` URI for an authenticator app (`-issuer` sets the name the app shows). `revoke-tokens` sets the operator's `tokensNotBefore` to now, so every bearer token issued for it until then is refused; `add` sets it too, so the tokens of an earlier operator with the same ID stay refused. Keep the `.totp.yaml` file out of version control; the operators file holds no secret in the clear and may be reviewed like any other text file. Both formats are on [File Formats](formats.md#operators).

## Signing in

A browser console signs in with a session:

```http
POST /admin/v1/session
Content-Type: application/json

{"operator": "ada", "password": "...", "totp": "123456"}
```

The answer is `{"service", "operator", "role", "permissions", "via": "session", "csrf", "expires"}` and a `nsgo_admin_<service>` cookie (such as `nsgo_admin_accounts`, so the listeners of several services on one host keep their sessions apart) that is `HttpOnly`, `SameSite=Strict`, limited to `/admin/` and `Secure` behind TLS (or a proxy that sets `X-Forwarded-Proto: https`). A wrong operator, password or code all answer 401 `invalid_credentials`. A TOTP code is good for its 30-second step and one step on either side, and is accepted once: signing in again with the same code, even within its window, is refused, on every service that shares the operators file and after a restart. The listeners record the codes they accept in the `.totp-used` directory beside the operators file (`operators.totp-used` for `operators.yaml`), which each daemon needs to be able to write; a TOTP sign-in that cannot be recorded there answers 503. Five refusals in a row lock the operator ID for five minutes (429 `locked`), and an ID never has more sign-ins in flight than it has refusals left, so attempts sent at once are refused with 429 rather than checked. Sessions live in the daemon's memory, so a restart signs everyone out; a session also ends when its operator leaves the operators file or changes password.

Every state-changing request made with the cookie must carry the session's CSRF token in `X-CSRF-Token` and an `Origin` header naming an allowed origin or the listener itself; otherwise it gets 403 `csrf`. A sign-in from a browser must come from such an origin too. `GET /admin/v1/whoami` returns the operator, its role and permissions, and for a session the CSRF token again, so a reloaded console page can pick it up. `DELETE /admin/v1/session` signs out.

## Tokens for tools and CI

A command-line tool or a CI job sends `Authorization: Bearer <token>` instead, with a token for the `admin` audience signed by the account service's key. Mint one where the key is:

```sh
accountsd admin-token -config accounts.yaml -key key.pem -operator ci -ttl 24h
```

The operator must be in the operators file the configuration's `admin:` block names, or the one `-operators` names when `accounts.yaml` has no such block. The token's subject is `op:ci`; every daemon's admin listener accepts it with the key set it already verifies players with, for as long as `-ttl` (1m to 720h), the operator stays in its operators file and the token was issued no earlier than the operator's `tokensNotBefore`. A password change does not end tokens: `game admin operator revoke-tokens` does. A request with a token needs no CSRF token, since a browser never attaches one by itself. The account service never issues a player a token for the `admin` audience: every service's configuration refuses `admin` as its audience.

## Operator console

Every admin listener of `accountsd`, `cloudsaved` and `leaderboardd` serves an operator console at `/admin/`, such as `http://127.0.0.1:9090/admin/`: a web app written with NSGo whose build package `console` (`github.com/nsgo-dev/nsgo-game/pkg/online/admin/console`) embeds, served from the listener's own origin so the session cookie works without CORS. A player-facing listener never serves it, and a daemon without an `admin:` block serves nothing.

The console signs in to each service's admin listener with the operator's password and TOTP code. Each listener accepts a TOTP code once, so when the services need TOTP the console signs in to the first one and asks for the next code for the rest. Each page asks `whoami` and shows only what the operator's role allows:

| Page | What it does | Permissions |
| --- | --- | --- |
| Dashboard | Each service's session, readiness and metrics totals (`GET /admin/v1/health`), the cloud save totals, the boards and the game server's runtime | `health.read`, `cloudsave.read`, `leaderboard.read`, `server.read` |
| Players | Search accounts; an account's identities, sessions, suspension, saves and scores; suspend and lift, unlink, revoke sessions, export and delete | `accounts.*`, `cloudsave.read`, `leaderboard.read` |
| Cloud save | An account's slots and kept versions; download a version and restore one | `cloudsave.read`, `cloudsave.read.payload`, `cloudsave.restore` |
| Leaderboards | Boards and their entries per period; delete, hide and unhide an account's entries and reset a board | `leaderboard.*` |
| Live server | The game server's runtime, matches, rooms and peers (`gameserver.Inspector`) | `server.read` |
| Audit log | One service's audit log, filtered by actor, action and time | `audit.read` |
| Operators | The operators and roles of the operators file in force (`GET /admin/v1/operators`), read-only: `operators.yaml` stays the source of truth | `operators.read` |

A destructive action opens a confirmation that asks for a reason. The console sends the reason in the `X-Admin-Reason` header, percent-encoded since browsers send header values as Latin-1; the listener writes it into the call's audit record as `reason` unless the route records a reason of its own, as suspensions and hidings do, and refuses with 400 a reason that is longer than 500 bytes or holds control characters; the confirmation does not let an operator send a longer one. A tool may send the header too. The reason is optional at the API level: the listener never requires one, so a tool or a bearer-token caller may make a destructive call without it, and only the console insists on one.

When each service's admin listener is on an origin of its own, give the listener that serves the console a `console.yaml` ([format](formats.md#operator-console)) with the origin of each other listener, and list the console's origin in each other listener's `allowedOrigins`:

```yaml
version: 1
title: Star Catcher
services:
  cloudsave: https://admin-cloudsave.example.com
  leaderboard: https://admin-leaderboard.example.com
  server: https://admin-server.example.com
```

The browser sends each listener's session cookie to it only when the console and the listener are on the same site, since the cookies are `SameSite=Strict`. So every origin in `console.yaml` must use the scheme of the console's own origin and share its registrable domain (the part one level below a public suffix, whatever the port): `admin-accounts.example.com` and `admin-cloudsave.example.com` are one site, but `admin-accounts.internal` and `admin-cloudsave.internal` are two, because `.internal` is not a public suffix and each name counts as its own domain, and `http://` and `https://` origins are never one site. With origins that break this, signing in seems to work but every later call to the other listeners answers 401. When the services need TOTP, signing in takes one fresh code per listener, since each code is accepted once across the listeners that share the operators file. A game server serves the console by building its `admin.Server` with `Options.Console` set to a `console.Handler`. The page refuses to be framed, and its `Content-Security-Policy` lets it load scripts only from its own origin and connect only to its own origin and the ones `console.yaml` lists.

CI runs `tools/adminconsole-smoke/browser-smoke.mjs` with Chromium on a Linux runner whenever a change touches `pkg/online/admin/**`, the online service packages, or the `accountsd`, `cloudsaved`, and `leaderboardd` daemons. The smoke test builds and runs those daemons with their admin listeners on distinct `*.admin.localhost` origins of one site (`accounts.admin.localhost`, `cloudsave.admin.localhost`, and `leaderboard.admin.localhost`), loads the embedded console, fails on unexpected CSP violations, signs in across origins with `SameSite=Strict` cookies and `credentials: include`, suspends a seeded account with a non-Latin-1 reason, restores a save version across origins with preflighted `X-CSRF-Token` and percent-encoded `X-Admin-Reason` headers, reads both the accounts and cloudsave audit records back, and shuts down every browser and daemon process before exiting.

The console's WebAssembly module is 23.2 MiB, 5.5 MiB gzipped, and the whole build a browser downloads on its first load is 5.8 MiB, the module sent gzipped; [`tools/benchmarks/admin-console-budget.json`](../../../tools/benchmarks/admin-console-budget.json) budgets it and the package's tests fail beyond it. Hashed files are cached for a year, so a later load fetches only the page and its configuration. `go generate ./pkg/online/admin/console` rebuilds it and records what it was built from in `dist.inputs`, and CI fails when the console's sources or dependencies change without a rebuild.

## Audit log

Every state-changing request, refused or not, writes an `audit.Record`: the actor `op:<id>`, the route's action (such as `accounts.suspend`), what it acted on, and the method, path, status and whether it came with a session or a token. A missing permission writes `admin.denied` for reads too. Sign-in writes `admin.signin` or `admin.signin.failed`, and sign-out `admin.signout`. A request with no session or token is refused with 401, and recorded as `admin.denied` by `anonymous` when it would have changed something. Every record the listener writes has the remote address in `remote`; behind a proxy that is the proxy's.

Anonymous requests cost their sender nothing, so their records (`admin.denied` by `anonymous` and `admin.signin.failed`) are limited to 30 a minute per remote address; the next record from that address once a minute has passed counts the ones left out in `suppressed`. Operators' records are never left out: they wait up to ten seconds for room in the audit log's queue. A sign-in whose record cannot be queued in that time is refused with 503 `audit_unavailable`; the record of a call already made is written to the daemon's log instead. The daemon also logs an error whenever the audit log drops records.

`GET /admin/v1/audit` reads the records back for operators with `audit.read`:

| Parameter | Meaning |
| --- | --- |
| `from`, `to` | RFC 3339 times; records at or after `from` and before `to`. |
| `actor` | Only this actor, such as `op:ada`. |
| `action` | Only this action, or with a trailing `*` (`accounts.*`) every action that starts with it. |
| `limit` | At most this many records, 1 to 1000 (the default). |
| `cursor` | Continue from the `next` of the previous answer. |

The answer is `{"records": [{"time", "actor", "action", "subject", "data"}], "next", "corrupt"}` in the order the records were written; `next` is absent once there is nothing more, and `corrupt`, present when not zero, counts lines skipped because they are not records, such as one torn by a crash. A last line still being written is left for a later read.

Two more routes serve the console and tools. `GET /admin/v1/operators`, for operators with `operators.read`, answers `{"operators": [{"id", "role", "password", "totp", "tokensNotBefore"}], "roles": {"<role>": ["<pattern>"]}}`: the operators of the file in force, never the hash, and the patterns of every role, built-in ones included. Whether each operator has a password and needs TOTP is listed only to an operator that also has `operators.read.auth`, since it tells which accounts lack a second factor; otherwise `password` and `totp` are absent. `GET /admin/v1/health`, for operators with `health.read`, answers `{"service", "ready", "error", "metrics"}`: the service's readiness check, why it failed (only to an operator that also has `health.read.detail`, since the error may name internal hosts; the daemon logs it for everyone else), and its metrics in the Prometheus text format, the same ones its metrics listener serves; the daemons pass their `servicehealth.Health` in `ListenOptions.Health` (and `admin.Listen` attaches `servicehealth.AuditCollector` for its audit writer so both `/metrics` and `GET /admin/v1/health` export `nsgo_audit_dropped_total`), and a listener without one answers 404. The built-in `viewer` role's `*.read` grants `operators.read` and `health.read` but not `operators.read.auth` or `health.read.detail`, which only `owner` of the built-in roles has.

## Routes of a service

A service registers its operator routes on the listener's `Server`, each with the one permission it requires (the account service's are listed in [accounts](accounts.md#operator-routes)):

```go
err := srv.Handle(admin.Route{
	Method:     http.MethodPost,
	Path:       "/admin/v1/accounts/{id}/suspend",
	Permission: "accounts.suspend",
	Handler: func(w http.ResponseWriter, r *http.Request, c *admin.Call) {
		c.SetSubject("account:" + r.PathValue("id"))
		c.Set("until", until)
		// ...
	},
})
```

`leaderboardd` serves the leaderboard's routes this way: listing boards and entries, deleting and hiding an account's entries and resetting a board (see [leaderboard/selfhost](leaderboard-selfhost.md#operator-routes)).

The `Server` authenticates the request, checks the CSRF token and the permission, runs the handler and writes the audit record with the handler's subject and details and the status it answered; `AuditReads` audits a `GET` route too, for reads of personal data. A daemon passes its routes to `admin.Listen` in `ListenOptions.Routes`. A handler that authorizes requests itself, such as `gameserver.Inspector`, mounts with `Server.Mount`; `admin.Require(authorizer, w, r, permission)` is the same check for any handler, and `*admin.Server` is the `Authorizer` it takes. With a `*admin.Server`, `Require` records the refusals a route records; a mounted handler that changes state writes the audit record of each call it makes itself:

```go
insp := gameserver.NewOperatorInspector(srv) // server.read; server.pprof for profiles
insp.Pprof = true
_ = srv.Mount("/admin/v1/runtime", insp)
_ = srv.Mount("/admin/v1/pprof/", insp)
```

## Command registry

`admin.Registry` stores named operator commands with help text, a required `service.action` permission and a `func(ctx context.Context, args []string) (string, error)` handler. It is core-free; `pkg/tooling/gamedebug`'s `Console` reuses `Registry` locally with empty permissions, while HTTP exposure refuses any command without a permission.

Pass the registry in `Options.Commands` (or `ListenOptions.Commands` for `admin.Listen`), or build a standalone handler with `admin.CommandHandler(reg, auth, auditLog)` and serve it on a separate listener or mount it with `Server.Mount`:

- `GET /admin/v1/commands` returns `{"commands": [{"name", "help", "permission"}]}` sorted by name, filtered to the commands the authenticated operator has permission to run (401 when unauthenticated).
- `POST /admin/v1/run` accepts `{"command": "<name>", "args": ["..."]}` (up to 64 KiB, unknown JSON fields refused):
  - `200 OK` with `{"command", "output"}` on success.
  - `400 Bad Request` with `{"error": "command_failed", "command", "message"}` when the command returns an error, or `bad_request` on malformed JSON or an invalid `X-Admin-Reason` header.
  - `401 Unauthorized` when unauthenticated, `403 Forbidden` (`csrf` or `forbidden` with `permission`) on a CSRF failure or missing permission, and `404 Not Found` when no command with that name is registered.
  - Every invocation writes an `audit.Record` (`Action: "admin.run"`, `Subject: "command:<name>"`, with `command`, `args`, `permission`, `reason`, `status`, `error`, `method`, `path`, `via` and `remote`), and every refusal writes `admin.denied`.

For dedicated servers, [`gameserver.RegisterAdminCommands`](gameserver.md#admin-commands) registers the built-in `rooms`, `kick`, `broadcast`, `drain`, `tables reload` and `version` commands on a `Registry`.

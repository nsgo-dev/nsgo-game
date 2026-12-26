# Agent Note: Browser smoke test for the operator console

Status: implemented

## Problem

The operator console had a headless in-process smoke test (`pkg/online/admin/console/internal/web/smoke_test.go`), and the initial browser harness wired in-process memory services on `127.0.0.1:<port>` without building the real daemons, without listening for DOM CSP violations, without verifying the cross-origin cloudsave audit record, and without verifying that browser and daemon processes actually exited. Regressions in `cmd/accountsd`, `cmd/cloudsaved`, `cmd/leaderboardd`, cross-host same-site `SameSite=Strict` cookies, CORS preflight headers (`X-CSRF-Token`, `X-Admin-Reason`), percent-encoded non-Latin-1 reason headers, or CSP enforcement could still slip through CI.

## Decision

The `Admin browser smoke` workflow (`.github/workflows/admin-browser.yml`) runs on a Depot Linux runner (`ubuntu-24.04`) on every PR and `main` push touching `pkg/online/admin/**`, the online service packages, `cmd/accountsd/**`, `cmd/cloudsaved/**`, `cmd/leaderboardd/**`, or the smoke harness. It builds the real `accountsd`, `cloudsaved`, and `leaderboardd` binaries (`ADMIN_SMOKE_BIN_DIR`, with automatic fallback build in `tools/adminconsole-smoke/main.go` for standalone local runs), runs them against real SQLite stores and YAML configs with admin listeners on separate hostnames of one site (`accounts.admin.localhost`, `cloudsave.admin.localhost`, and `leaderboard.admin.localhost`), and seeds a player account, two cloud-save versions, and a leaderboard entry through the daemons' player HTTP APIs.

Playwright launches Chromium via `chromium.launchServer`, attaches a `securitypolicyviolation` listener before navigation via `page.addInitScript`, verifies the `/admin/` CSP header (requiring `script-src 'self' 'wasm-unsafe-eval'`, `connect-src` for the configured cross-origin listeners, `frame-ancestors 'none'`, and rejecting `'unsafe-eval'`), signs in across origins with `credentials: include`, suspends the seeded account with a non-Latin-1 reason, restores a save version on `cloudsave.admin.localhost` with a non-Latin-1 `X-Admin-Reason` (asserting HTTP 200 and the presence of `X-CSRF-Token` and `X-Admin-Reason`), checks the seeded leaderboard entry, and reads both the `accounts` and `cloudsave` audit records back on the Audit page.

NSGo's current web renderer (`github.com/nsgo-dev/nsgo/internal/platform/web/dom.go`, `newDOM`) attempts one `new Function` probe inside `recover()` and falls back when CSP refuses it, emitting a single `script-src` / `blockedURI: "eval"` violation from `wasm_exec.<hash>.js`. The harness allows at most that one known fallback event and fails on any other `securitypolicyviolation`, CSP console error, or uncaught `pageerror`. When upstream NSGo removes the `new Function` probe, the check continues to pass with zero violations and the single-event exemption can be deleted.

When the test fails, the harness prints what the page logged to its console and threw. An app that exits before it draws leaves the page blank and says why only there, and without those lines the job reports nothing but a timeout waiting for the sign-in form.

In `finally`, the harness closes the browser and browser server, tracks the Chromium PID from `browserServer.process().pid`, force-kills if still alive, and fails if the browser process remains; it also shuts down the Go helper process group and every daemon subprocess and deletes the temporary work directory.

## Alternatives considered

Keeping the in-process memory-store fixture on `127.0.0.1:<port>` avoids spawning daemon binaries and SQLite files, but misses regressions in the real `cmd/accountsd`, `cmd/cloudsaved`, and `cmd/leaderboardd` configuration and admin wiring, and shares a single cookie host across ports instead of exercising cross-host same-site `SameSite=Strict` cookies.

Failing unconditionally on the `wasm_exec.<hash>.js` `eval` violation without an upstream `nsgo-dev/nsgo` release would break the job immediately on the known `newDOM()` fallback; scoping the exemption strictly to one `script-src` `eval` event from the console's own `wasm_exec.<hash>.js` while forbidding `'unsafe-eval'` in the CSP header still fails on any `connect-src`, `style-src`, `worker-src`, inline-script, or unexpected `eval` violation.

## Consequences

- **Benefits**: Every relevant PR tests the real shipped daemons, real SQLite stores, real cross-host same-site `SameSite=Strict` cookies, CORS preflight for `X-CSRF-Token` and `X-Admin-Reason`, non-Latin-1 percent-encoded reason headers, both accounts and cloudsave audit readbacks, CSP violation detection, and deterministic browser/daemon process cleanup.
- **Costs**: The job builds three Go daemon binaries and runs SQLite-backed subprocesses, adding a few seconds compared to an in-process memory fixture, and carries a tightly scoped one-event exemption for upstream NSGo's `newDOM()` `new Function` fallback probe until NSGo removes it.

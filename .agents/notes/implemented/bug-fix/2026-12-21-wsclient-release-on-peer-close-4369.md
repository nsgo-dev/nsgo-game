# Agent Note: Release the browser WebSocket client's callbacks when the peer or the network closes it

Status: implemented

## Problem

The browser `wsclient.Client` (`pkg/online/wsclient/ws_js.go`) registers four `js.Func` handlers on its socket, and `release` detached and released them only from a failed or cancelled `Dial` and from `Close` (#4369). When the server or the network closed the socket, `onClose` marked the client Closed and recorded the code but did not release, and a later `Close` returned early because the client was already Closed. The oversized-message path, which closes the socket itself with 1009, had the same gap. The handlers stayed in the Go runtime's function table, and their closures kept the `Client`, its inbox and the JS socket alive with no API left to free them, so a game that reconnects after every network blip, server restart or rate-limit close grew without bound over a long session.

## Decision

- `onClose` calls `release` after recording the state, code and reason and after resolving a pending `Dial`. `syscall/js` allows releasing a `Func` while it runs, so the close handler releases itself.
- The oversized-message branch of `onMessage` releases before it calls the socket's `close` (with 1000 and a reason, since the browser refuses 1009; see `2026-12-21-wsclient-browser-close-codes.md`): the close event that follows would find the client already Closed and change nothing, so it no longer needs to reach Go.
- `release` runs at most once. It takes `c.funcs` under the mutex and returns when it is already nil, because a socket that closes before it opens reaches `release` from both `onClose` and the failed `Dial`, and `Close` or a cancelled `Dial` may follow other paths. The inbox, `CloseStatus` and `Err` live in Go fields and stay readable after release; `Close` on a client already Closed still returns nil without touching the socket.
- `ws_js_release_test.go` defines a stub WebSocket constructor in JavaScript whose handler attributes are accessors that count assignments of null. Dial opens on the next event-loop turn, as a browser does, so the tests exercise the real blocking `Dial`. They cover a peer close with 1006 and with 4503 over three reconnects, the oversized-message close, `Close` followed by the peer's close event, and a socket that closes before opening; each asserts `c.funcs` is nil and every handler was detached exactly once. The first two fail without the `onClose` and oversized-message releases, and the last fails without the once guard.

## Alternatives considered

- **Release in `Close` even when the client is already Closed**: it would free the handles only for callers that remember to call `Close` after a peer close, which the API never required, so a game that just drops the client on `State() == Closed` would still leak.
- **A `sync.Once` around `release`**: equivalent, but `c.funcs` already says whether there is anything to release, and swapping it under the mutex the client already holds keeps one source of truth that the tests can read.
- **Run the tests in a browser with `nsgo test -target web`**: closer to production, but a stub constructor under Node (`go_js_wasm_exec`) drives the exact callback order the fix depends on, deterministically and without a browser process.

## Consequences

- Every way a browser client ends (peer close, network drop, oversized message, `Close`, failed or cancelled `Dial`) frees its four handles once, and an abandoned closed client is collectable.
- The js/wasm tests run with `GOOS=js GOARCH=wasm go test -exec "$(go env GOROOT)/lib/wasm/go_js_wasm_exec" ./pkg/online/wsclient/` under a minimal environment (`env -i`, as nightly's wasm benchmark does, since Node refuses a long environment); like the repository's other js-only tests in `pkg/online/netplay` and `pkg/online/lan`, no CI job runs them yet.

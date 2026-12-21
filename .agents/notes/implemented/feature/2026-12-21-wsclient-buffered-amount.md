# Agent Note: wsclient reports send backpressure with BufferedAmount

Status: implemented

## Problem

The browser `wsclient.Client.Send` copied the payload into a `Uint8Array` and called `ws.send` without ever reading `ws.bufferedAmount`, and the only `Buffered` method counts the receive inbox, so a caller could not tell how much it had queued for sending (#4370). On a slow link the browser queues every send without limit and each queued message adds latency to the ones behind it; a realtime game streaming input many times a second had no signal to coalesce or skip a batch, so it could only keep sending stale input ahead of fresh.

## Decision

- `Client.BufferedAmount() int` exists on every target. In the browser (`ws_js.go`) it returns the WebSocket's `bufferedAmount` while the client is `Open` and 0 once it is `Closed`, whether the client or the peer closed it: after a close `Send` already refuses with `ErrClosed`, so bytes the browser still holds are no longer a signal the caller can act on, and bytes still queued when the socket closed are never sent, so the browser's count would read as a backlog that never drains.
- On native targets (`ws_native.go`) it always returns 0, because `Send` writes the frame under `writeMu` before it returns, so nothing it accepted waits in the client. Its purpose there is that throttling code written for the web compiles and runs unchanged.
- The name mirrors the browser property and counts bytes, unlike `Buffered`, which counts received messages; the documentation table states both units next to each other.
- The policy stays with the game: `docs/public/en/wsclient.md` (and its `zh` twin) shows the coalesce-or-skip pattern, sending only while `BufferedAmount` is under a threshold and otherwise merging input into the next batch.

## Alternatives considered

- **A send-side bound in `Options` that makes `Send` fail with a new error** past a byte threshold: it would change `Send`'s contract for every caller and pick one policy (refuse) where games want different ones (coalesce input, drop a cosmetic update, queue a chat line). A query leaves the choice to the caller.
- **A native send queue with a writer goroutine, so `BufferedAmount` means the same thing on both targets**: it would turn the synchronous native `Send` into an asynchronous one with its own failure reporting, for a number the kernel's socket buffer would still hide. Native backpressure already shows up as `Send` blocking, up to `writeTimeout`.
- **Reporting the browser's `bufferedAmount` after close as well**: rejected for the reason in the decision; 0 after close is what the issue's acceptance asks for.

## Consequences

- A web game can keep its input latency bounded on a slow link by merging input while the socket is backed up, with no change to `Send`.
- On native targets the value carries no information; a slow peer there still stalls `Send` itself, as before.
- The browser half is covered by `ws_js_test.go` against a stub `WebSocket` whose `send` adds to `bufferedAmount` as a browser does; a headless-browser end-to-end harness for wsclient remains a separate follow-up, as the [wsclient feature note](2026-11-27-wsclient-plain-websocket.md) already records. CI compiles that test with `go tool nsgo check -target web` but does not run it, like the other `js && wasm` tests under `pkg/online`.

## Verification

- `GOOS=js GOARCH=wasm go test -exec "$(go env GOROOT)/lib/wasm/go_js_wasm_exec" ./pkg/online/wsclient/`, run under `env -i` as `nightly.yml` does, because Node refuses a large environment: `TestBufferedAmountReadsTheBrowserSendQueue` and `TestBufferedAmountIsZeroOnceThePeerCloses` pass; returning 0 unconditionally fails both on the open-socket assertions, and dropping the `Closed` check fails both on the after-close assertions.
- `go tool nsgo test ./pkg/online/wsclient/`: `TestBufferedAmountIsZeroOnceSendReturns` sends 1 MiB and a text message and reads 0 after each.
- `go tool nsgo check ./pkg/online/wsclient/` and `go tool nsgo check -target web ./pkg/online/wsclient/`.

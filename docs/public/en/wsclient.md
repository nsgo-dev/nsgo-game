---
title: wsclient
description: Connect to a WebSocket server this engine did not write.
group: Multiplayer & Online
order: 132
---

`game/online/wsclient` is a plain RFC 6455 WebSocket client for servers that are not a [netplay](netplay.md) `WebSocketServer`: third-party game backends, a Node or Elixir game server, Twitch or YouTube chat integration for a streamer game, a hosted realtime database, or a custom JSON protocol shared with a web dashboard. The same API works on native targets and in the browser (`js/wasm`).

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/wsclient"
```

To talk to a server written with this repository's netplay package, keep using `netplay.DialWebSocket`: it speaks netplay's own handshake and channel framing on top of WebSocket, which a plain client does not.

```go
ws, err := wsclient.Dial(ctx, "wss://chat.example.com/socket", wsclient.Options{
	Protocols:  []string{"v1.json"},
	Header:     map[string][]string{"Authorization": {"Bearer " + tok}}, // native only
	MaxMessage: 1 << 20,
})
if err != nil {
	return err
}
// Each tick, on the engine goroutine:
for msg, ok := ws.Recv(); ok; msg, ok = ws.Recv() {
	if msg.Text {
		handle(string(msg.Data))
	}
}
_ = ws.SendText(`{"op":"join"}`)
if ws.State() == wsclient.Closed {
	code, reason := ws.CloseStatus()
	_ = code
	_ = reason
}
```

`Dial` blocks until the connection is open or fails, on every target, and returns a ready client. The client is `Open` until either side closes the connection or the network drops it; a plain client does not reconnect, so a `Closed` client is done and a new `Dial` takes its place.

## API

| Method | Meaning |
| --- | --- |
| `Send(data)` | Send one binary message. |
| `SendText(text)` | Send one UTF-8 text message. |
| `Recv()` | Pop the oldest received message without blocking; drain it every tick. |
| `State()` | `Open` or `Closed`. |
| `Close(code, reason)` | Send a close frame with an RFC 6455 status code (the `Close*` constants) and end the connection. A zero code sends no code. |
| `CloseStatus()` | The code and reason of the close that ended the connection: the peer's when it closed first, otherwise the ones `Close` was called with. `CloseNoStatus` (1005) means the close frame carried no code, `CloseAbnormal` (1006) that the connection dropped with no close frame at all. |
| `Err()` | Why the connection closed: nil for a clean close, `ErrMessageTooLarge` or `ErrProtocol` for one the client ended, or the read error for a dropped connection. |
| `Protocol()` | The subprotocol the server selected, or `""` for none. |
| `Buffered()` | How many received messages wait for `Recv`. |
| `Dropped()` | How many received messages were dropped because the inbox was full (see `MaxInbox`). |
| `BufferedAmount()` | How many bytes `Send` and `SendText` queued that have not reached the network yet: the browser WebSocket's `bufferedAmount` on the web, 0 once closed, and always 0 on native targets, where `Send` returns only after the frame is written. |

## Send backpressure

On a slow link the browser queues every `Send` without limit, and each queued message waits behind the ones before it. A game that streams input many times a second should send only while `BufferedAmount` is under a threshold and otherwise merge the input into the next batch, so it never sends stale input ahead of fresh:

```go
const maxQueued = 16 << 10 // bytes

pending = pending.Merge(input) // the game's own coalescing, e.g. latest stick position, OR of buttons
if ws.BufferedAmount() < maxQueued {
	_ = ws.Send(pending.Encode())
	pending = Batch{}
}
```

The same code runs unchanged on native targets, where `BufferedAmount` is always 0 and every batch is sent.

## Options

| Option | Meaning |
| --- | --- |
| `Protocols` | Subprotocols offered in preference order; the server picks one or none. Works on every target. |
| `Header` | Extra handshake headers such as an `Authorization` token. Native only: the browser WebSocket API cannot set headers, so a browser `Dial` with a non-empty `Header` fails with `ErrHeadersUnsupported` instead of silently dropping them. On the web, put credentials in a cookie the browser attaches, or in a subprotocol or query parameter the server accepts. The field is a plain `map[string][]string`, so a browser build does not link `net/http`; an `http.Header` value is assignable to it in native code. |
| `MaxMessage` | The largest message, in bytes, the client receives or sends (4 MiB when zero). A larger incoming message is refused: the connection closes with 1009 and `Err` reports `ErrMessageTooLarge`. |
| `MaxInbox` | The most received messages queued for `Recv` (256 when zero, negative for unbounded). Past the bound the oldest queued message is dropped to make room and `Dropped` counts the loss, so a game that stops draining loses the stalest state first rather than growing memory without bound. |

## Behavior notes

- The client masks its frames and answers the server's pings with pongs on its own, as RFC 6455 asks of clients; browsers do both by themselves. There is no client-initiated ping or idle timeout, because a third-party server may stay silent for as long as it likes.
- Fragmented messages are reassembled before `Recv` returns them, up to `MaxMessage` across all fragments. A peer that starts a new message before finishing a fragmented one is a protocol error: the connection closes with 1002 and `Err` reports `ErrProtocol`.
- `Close` waits at most a second for a server that does not read, then closes the socket anyway, so the game loop never hangs on a close. Once its close frame is written, it keeps reading until the server answers it, for at most another second, so a server still sending to the client gets the close frame rather than a dropped connection. A `Send` blocked on a server that does not read is broken by `Close` and returns `ErrClosed`.
- `Close` returns nil when the server answers the close frame or drops the connection before `Close` closes the socket itself; any other error from closing the socket is returned.
- `Send` and `SendText` are safe from any goroutine; writes are serialized.
- The handshake is only as private as the scheme: use `wss://` in production so the handshake headers and the traffic are encrypted.
- On the web, `Dial` suspends its goroutine until the browser finishes the asynchronous connect; the page's event loop keeps running, but dial during loading or from a worker, not inside a frame callback that must return.
- On the web, the browser's `close` accepts only 1000 and 3000-4999, so the client sends 1000 with a reason where it would send another code: `message too big` for an oversized incoming message, and the caller's reason for a `Close` with a code such as `CloseGoingAway`. `CloseStatus` still reports 1009 or the code passed to `Close`.
- `permessage-deflate` and other extensions are not negotiated; the framing is plain RFC 6455.

## Testing

`pkg/online/wsclient/ws_test.go` runs the native client against an in-process server: text and binary echoes, server pings answered, fragmented messages reassembled, close codes and reasons in both directions, a close reaching a server still sending, subprotocol negotiation and its mismatch, handshake headers, refused upgrades, oversized messages refused, the bounded inbox dropping oldest, and context-canceled dials. The browser client shares the same API and compiles under `go tool nsgo check -target web`; under Node against a stub WebSocket, `ws_js_release_test.go` checks that every way a connection ends (a peer or network close, an oversized message, `Close`, a failed `Dial`) releases its callbacks once while the queued messages and the close status stay readable and that `Close` passes the browser only codes its `close` accepts, and `ws_js_test.go` checks `BufferedAmount` and that `Dial` refuses headers; there is no end-to-end test against a real browser socket.

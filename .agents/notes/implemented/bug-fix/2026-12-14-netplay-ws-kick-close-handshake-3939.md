# Agent Note: WebSocket server graceful close handshake on Kick and Close

Status: implemented

## Problem

`WebSocketServer.Kick` and `WebSocketServer.Close` (and duplicate-login replacement in `admit`) end a client via `wsClientConn.shutdown`. After `writeClientLoop` flushed queued frames and wrote the RFC 6455 close frame (carrying `wsCloseKicked` and the kick reason), it closed the underlying socket immediately without half-closing or waiting for the client's close frame. When the client still had unread frames in flight (such as input packets sent every few milliseconds), closing the socket with unread data in the kernel receive buffer caused the server's TCP stack to emit a `RST` instead of a `FIN`. On Windows, Winsock responds to `RST` by failing `recv` with `WSAECONNABORTED`/`WSAECONNRESET` and discarding unread buffered bytes, which lost the close frame and left `errors.Is(tr.Err(), netplay.ErrKicked)` false (#3939).

## Decision

The server's `item.final` close path in `pkg/online/netplay/ws_native.go` follows RFC 6455 §7.1.1 before closing the socket, extending the outbox shutdown design in [Per-client outboxes for the WebSocket and WebTransport servers](2026-11-28-netplay-server-outbox.md):

- Under `c.writeMu`, once `c.closing.Swap(true)` transitions the connection into closing state and `writeWSFrame` writes the close frame with `item.flushBy` as the write deadline, `closeWriteConn` half-closes the write side: `(*tls.Conn).CloseWrite` followed by `CloseWrite` on `tc.NetConn()` for TLS, or `CloseWrite` directly on `*net.TCPConn` (and any other `CloseWrite() error` connection).
- `wsClientConn.readDone` closes when `readClientLoop` finishes (or in `handleConn`'s early exit if the welcome write fails). Once `c.closing` is set, `readClientLoop` drains and discards non-close frames until `wsOpClose` or a read error/EOF arrives, and keeps draining if an in-flight `wsOpPing` hits `ErrClosed` while acquiring `c.writeMu`.
- After releasing `c.writeMu`, if both the close frame write and half-close succeeded, `writeClientLoop` waits on `wsproto.AwaitCloseReply(c.readDone, time.Until(item.flushBy))` before calling `c.conn.Close()`. Unresponsive clients (silent or continuing to send data frames) are still cut off at `flushBy`.

## Alternatives considered

### Drain incoming frames directly inside `writeClientLoop`

Reading from `c.br` in `writeClientLoop` would race with `readClientLoop`, which already owns all reads on the connection. Letting `readClientLoop` keep draining once `c.closing` is set preserves single-reader ownership and reuses `wsproto.AwaitCloseReply` (the same mechanism `WebSocketTransport.Close` uses).

### Close the socket after a fixed sleep without waiting for the peer's close frame

A fixed sleep adds unconditional latency to every kick and server close, and still sends a `RST` whenever the client's frames arrive during the sleep because nothing drains the receive buffer.

### Call `(*tls.Conn).CloseWrite` without half-closing the underlying TCP connection

Sending only TLS `close_notify` leaves the server's TCP write direction open until `c.conn.Close()`, whereas half-closing the underlying TCP connection right after `close_notify` delivers a clean TCP `FIN` immediately while keeping the server's receive side open for the client's close reply.

## Consequences

- Kicked clients that are actively sending frames receive `ErrKicked` and its reason reliably on Windows as well as macOS and Linux, over both `ws://` and `wss://`.
- Cooperative clients finish the closing handshake in one round trip (sub-millisecond on loopback); clients that never send a close frame or EOF keep the connection open until `flushBy` (`wsCloseFlushTimeout`, 1 s) and are then closed.
- Verified with `-race` by `TestWebSocketServerKickWhileClientKeepsSending`, `TestWebSocketServerKickHalfClosesAndDrainsBeforeClose` (TCP and TLS), and `TestWebSocketServerKickDisconnectsUnresponsiveClientWithinFlushBy` (silent and continuously sending) in `pkg/online/netplay/kick_native_internal_test.go`.

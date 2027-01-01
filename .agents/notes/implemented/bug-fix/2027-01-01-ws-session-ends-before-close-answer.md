# Agent Note: WebSocket servers end a session before answering its close frame

Status: implemented

## Problem

`TestWebSocketPreAuthMaxActivePerIPAndDynamicBanlist` failed once in CI with `client 3 after kick: net: websocket handshake read: unexpected EOF`. The test fills `PreAuth.MaxActivePerIP`, closes one client and dials again. `WebSocketTransport.Close` waits for the server to answer its close frame, and its comment promises that the server answers only once it took the frame as a leave. `WebSocketServer.readClientLoop` did it the other way round: it wrote the answer, returned, and only then ran `clientGone` in a deferred call, which removes the session and its `activeByIP` count. When the client read the answer and its new connection reached `acceptLoop` before that deferred call took the server's lock, `tryBeginHandshake` still counted the old connection and closed the new one. A real client that leaves and rejoins hits the same window, and not only on the IP cap: a full server and `DuplicateLogin: RejectNew` refused it for its own old seat or account.

`realtime.Service` had the same order: `readLoop` started the close answer, and `handleSocket` unregistered the session after the writer had sent it, so `DuplicateRejectNew` could answer a reconnect with 409 for the session the client had just closed.

## Decision

`readClientLoop` calls `endSession` before it writes the answer, for a leave and for a `wsCloseReconnect` drop alike; `clientGone` still covers every other way a connection ends and does nothing for a session that is already over. Once the session is gone, `Kick` and `Close` cannot find the connection any more, so `readClientLoop` closes it itself when the answer has not gone out within `wsCloseFlushTimeout`, which is also as long as a native client waits for it. `handleSocket` unregisters the session and sends its offline status before it lets the writer answer, so a later online status cannot overtake the offline one.

`TestWebSocketServerEndsSessionBeforeAnsweringClose` dials again from inside the server's write of the answer, and `TestSessionEndsBeforeCloseFrameIsAnswered` counts the sessions there, so both fail every time without the fix. `TestWebSocketServerCutsOffClientThatDoesNotReadCloseAnswer` covers the cut.

`WebTransportServer` already ends the session before it closes the connection its client waits on, and a `UDPClient` waits for no answer, so neither changes.

## Alternatives considered

- Poll `PreAuthStats` or `Peers` in the test before dialing again: it hides the window that real clients can hit.
- Release only the per-IP count before the answer: a full server and a duplicate login would still refuse the client.

## Consequences

A client whose `Close` got the server's answer can dial again at once. `Kick` reports `ErrUnknownPeer` for a client whose close frame has arrived, even while the answer is still being written.

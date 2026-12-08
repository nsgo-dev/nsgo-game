### Fixed

- `pkg/online/netplay`: a native `WebSocketTransport`'s `Close` waits up to a second for the server to answer its close frame, so a server that was still sending to the client reports `PeerLeft` rather than `PeerDropped`, which held the player's seat for the grace period and made the coop2d template's seat test flaky on Linux.
- `pkg/online/wsclient`: a native `Client`'s `Close` waits up to a second for the server to answer its close frame, so a server that was still sending to the client receives the close code and reason instead of seeing the connection drop.

### Fixed

- `online/netplay`: `WebSocketServer.Kick` and `Close` half-close the write side after writing the WebSocket close frame and drain incoming frames until the peer's close frame or EOF arrives (bounded by `flushBy`), preventing a TCP reset from discarding the close frame on Windows while the client is still sending (#3939).

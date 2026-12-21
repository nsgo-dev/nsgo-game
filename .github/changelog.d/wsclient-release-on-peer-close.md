### Fixed

- `game/pkg/online/wsclient`: in the browser, a client closed by the server, the network or an oversized message releases its WebSocket callbacks instead of leaking them with the client (#4369).

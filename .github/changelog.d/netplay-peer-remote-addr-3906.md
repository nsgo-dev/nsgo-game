### Added

- `game/online/netplay`: add `AddrReporter` (`RemoteAddr(peer PeerID) (netip.AddrPort, bool)`) on `WebSocketServer`, `UDPServer`, `WebTransportServer`, `UDPTransport`, and forwarding wrappers, populate `Hello.RemoteAddr` during `Auth.VerifyHello`, and add opt-in `Auth.TrustedProxies` for right-to-left `Forwarded` and `X-Forwarded-For` resolution (#3906).

# Agent Note: Netplay peer remote address and trusted proxy resolution

Status: implemented

## Problem

Authoritative game servers built on `pkg/online/netplay` need each peer's network IP address to implement controls that survive reconnects: per-IP join rate limits, room-creation quotas, IP bans, and abuse forensics. Keying by `PeerID` resets on every reconnect, and keying by account lets an attacker rotate identities. Previously `WebSocketServer`, `UDPServer`, and `WebTransportServer` exposed no way to inspect a connected peer's remote address, `Hello` carried only `Peer`, `Token`, and `ClientVersion`, and servers behind a TLS-terminating reverse proxy had no way to recover the forwarded client address from the WebSocket upgrade request (#3906).

## Decision

`pkg/online/netplay/remote_addr.go` introduces the `AddrReporter` interface (`RemoteAddr(peer PeerID) (netip.AddrPort, bool)`), implemented by `WebSocketServer`, `UDPServer`, `WebTransportServer`, and `UDPTransport`, and forwarded by `ListenServerTransport`, `Router`, `SubTransport`, and `NewCaptureTransport`:

- `RemoteAddr` returns the canonical `netip.AddrPort` (IPv4-mapped IPv6 addresses unmapped to IPv4, IPv6 zone identifiers stripped) for a connected peer, and `(netip.AddrPort{}, false)` for unknown peers, pending handshakes still in `Verify`, dropped peers inside their grace period (matching `LinkStats` and `Peers`), `ListenHost`'s local in-process peer, or a closed server. Calling `RemoteAddr` on session-backed servers expires idle/grace sessions before reading `sess.connected`.
- `Hello.RemoteAddr` carries the same resolved `netip.AddrPort` when `Auth.VerifyHello` runs, so servers can rate-limit or ban by IP before admitting a session. On session resume (`Reconnect`), the server replaces the session link with the new connection/address so `RemoteAddr(peer)` reflects the peer's updated endpoint.
- `Auth.TrustedProxies []string` accepts reverse-proxy IP addresses or CIDR ranges (such as `"127.0.0.1"`, `"10.0.0.0/8"`, or `"fc00::/7"`), validated at server construction by `validateAuth` and parsed once into canonical masked `[]netip.Prefix` entries (unmapping IPv4-mapped IPv6 `/96..128` prefixes to IPv4 so dual-stack listeners match consistently). Mutating the caller's slice after construction does not affect the server.
- Forwarded headers (`Forwarded` per RFC 7239 and `X-Forwarded-For`) are honored on `WebSocketServer` and `WebTransportServer` only when `Auth.TrustedProxies` is non-empty and the immediate socket peer is inside `Auth.TrustedProxies`. The resolver walks header lines and elements right-to-left, skips hops inside `Auth.TrustedProxies`, and returns the rightmost untrusted client address (or the leftmost trusted hop if every hop is trusted). Entries without a port return `Port() == 0`; malformed headers, obfuscated identifiers, `"unknown"`, or zoned IPv6 entries fail closed to the immediate socket peer. When both headers are present, RFC 7239 `Forwarded` takes precedence over `X-Forwarded-For`, and malformed `Forwarded` fails closed without falling back to `X-Forwarded-For`. `UDPServer` ignores `Auth.TrustedProxies` and always reports the cookie-verified UDP source `AddrPort`.

### Build-tag boundary

`remote_addr.go` has no `!js` build tag and avoids importing `net/http` by accepting `forwarded, xForwardedFor []string` slices directly, keeping `js/wasm` builds free of the Go HTTP stack while exposing `AddrReporter`, `Hello.RemoteAddr`, and `Auth.TrustedProxies` uniformly across targets.

## Alternatives considered

- **Placing `TrustedProxies` only on `WebSocketOptions`**: `WebSocketOptions` is accepted only by `ServeWebSocketWith`, leaving `ListenWebSocket`, `ListenWebSocketTLS`, `ListenWebSocketTLSFiles`, `ServeWebSocket`, and `ListenWebTransport` unable to configure trusted proxies. Putting `TrustedProxies` on `Auth` gives every server constructor one canonical option beside `VerifyHello` and mirrors `Auth.StaticKey` and `Auth.Congestion`.
- **Typing `Auth.TrustedProxies` as `[]netip.Prefix` instead of `[]string`**: `[]netip.Prefix` avoids parse errors at runtime, but requires callers to write `/32` or `/128` for single hosts and diverges from `pkg/online/backend.Options.TrustedProxies` and `pkg/online/liveops/inbox`. Using `[]string` with startup validation in `validateAuth` keeps every `pkg/online/*` package consistent.
- **Returning the last known address during a grace period**: a dropped peer has no active socket (`sess.link == nil`) and may resume from a different network address. Matching `LinkStats` and `Peers` by returning `(netip.AddrPort{}, false)` while disconnected avoids reporting stale endpoints.
- **Falling back from malformed `Forwarded` to `X-Forwarded-For`**: if a reverse proxy emits `Forwarded: for=unknown` without stripping client-supplied `X-Forwarded-For`, falling through would let the client spoof its IP. Failing closed to the immediate socket peer prevents header smuggling.

## Consequences

- **Benefits**: Game servers on WebSocket, UDP, and WebTransport can enforce per-IP rate limits and bans in `Auth.VerifyHello` and query any connected peer's address via `AddrReporter.RemoteAddr` (including through `ListenHost`, `Router`, `SubTransport`, and `NewCaptureTransport`), with spoof-resistant opt-in proxy support.
- **Costs and operational requirements**: When `Auth.TrustedProxies` is enabled behind a proxy that only sets `X-Forwarded-For`, the proxy must strip any client-supplied `Forwarded` header (and vice versa) because `Forwarded` takes precedence when both are present.
- **Testing**: `remote_addr_internal_test.go` verifies proxy CIDR parsing, dual-stack IPv4-mapped IPv6 unmapping, `addrPortFromNetAddr`, RFC 7239 `Forwarded` quoted-string/escape/port handling, right-to-left `X-Forwarded-For` traversal, precedence, fail-closed behavior, and `sessionTable.verify`. `remote_addr_native_internal_test.go` and `remote_addr_native_test.go` test live IPv4/IPv6 WebSocket, UDP, and WebTransport servers under `-race`, spoofed vs trusted proxy headers, concurrent handshakes, grace-period expiry, resume port updates, per-IP rejection in `VerifyHello`, and all `AddrReporter` wrappers.

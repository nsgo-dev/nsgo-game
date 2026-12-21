# Agent Note: Pure-Go STUN/ICE UDP NAT hole-punching and browser WebRTC P2P transport in netplay

Status: implemented

## Problem

Peer-to-peer multiplayer in `pkg/online/netplay` previously required either manual router port forwarding (or `pkg/online/portmap` PCP/NAT-PMP/UPnP, which fails behind CGNAT and locked routers) or routing all game traffic through `RelayTransport`. Native `UDPTransport` had no STUN reflexive-address discovery, simultaneous hole-punching, or reliable channel support, and `js/wasm` browser builds had only client-server `WebSocketTransport` and `WebTransportTransport` with no WebRTC `RTCPeerConnection`/`RTCDataChannel` P2P transport.

## Decision

Add pure-Go, zero-new-dependency P2P traversal and signaling primitives inside `pkg/online/netplay`:

- **Cross-platform signaling (`signal.go`, `KindSignaling = 10` in `router.go`)**:
  - `SignalMessage` (`SignalVersion = 1`, strict JSON refusing unknown fields and trailing tokens) carries `offer`, `answer`, `candidate`, `candidates_done`, and `bye` messages for both native UDP and browser WebRTC negotiation.
  - `Signaler` is a minimal context-aware interface (`SendSignal`/`RecvSignal`) with three built-in implementations: `MemorySignaler` (in-process test pair), `TransportSignaler` (over any `netplay.Transport` or `Router.Sub(KindSignaling)` such as a `gameserver` room), and `RealtimeSignaler` (matching `(*realtime/client.Client).Send` structurally via `RealtimeEnvelopeSender` + `Push`, avoiding any import dependency or cycle with `pkg/online/realtime`).
- **Pure-Go RFC 5389 STUN (`stun.go`, `stun_native.go`)**:
  - Encodes and decodes Binding Requests, Binding Success Responses (`XOR-MAPPED-ADDRESS` preferred over `MAPPED-ADDRESS` for IPv4 and IPv6, handling padded unknown attributes), and `ERROR-CODE` responses while rejecting malformed, truncated, wrong-cookie, and mismatched-transaction-ID packets.
  - `DiscoverReflexiveAddr(ctx, conn, STUNConfig)` runs directly on the caller's bound `net.PacketConn` with exponential retransmission backoff so the discovered reflexive port matches the active NAT mapping used for hole-punching.
- **Native simultaneous ICE-lite UDP hole-punching (`p2p.go`, `p2p_native.go`)**:
  - `DialP2P` binds one UDP socket (or takes ownership of `P2PConfig.Conn`), discovers local and STUN server-reflexive candidates on that socket, exchanges ephemeral X25519 public keys and candidates via `Signaler`, derives directional ChaCha20-Poly1305 keys and an HMAC-SHA256 probe key (bound to optional `SessionToken`), and sends concurrent authenticated probes (`0xD0`/`0xD1`, cleanly demultiplexed from RFC 5389 STUN and `0xB1..0xC1` AEAD game datagrams) while learning peer-reflexive (`prflx`) addresses.
  - Established direct links (`PathDirect`) reuse `udpCipher`, `replayWindow`, `udpPeerState`, `udpLinkMetrics`, and `packetQueue` to deliver reliable ordered lanes, below-MTU fragmentation, congestion pacing, compression, `InboxReporter`, `LinkReporter`, and `AddrReporter`. If punching times out (such as behind symmetric NATs), `DialP2P` closes the temporary UDP socket without leaking goroutines and transparently wraps `RelayFallback` (`PathRelay`).
- **Browser WebRTC P2P transport (`webrtc.go`, `webrtc_js.go`, `webrtc_other.go`)**:
  - `WebRTCTransport` wraps `RTCPeerConnection` and two `RTCDataChannel`s: `nsgo-reliable` (`ordered: true`) for `ChannelReliableOrdered`, extra reliable lanes, and RTT ping/pong probes, and `nsgo-unreliable` (`ordered: false, maxRetransmits: 0`) for `ChannelUnreliable` and `ChannelUnreliableSequenced`.
  - `webrtc.go` houses the role resolver (`WebRTCRoleAuto` by `PeerID` order), SDP offer/answer and trickle-ICE state machine (including buffering early ICE candidates received before `SetRemoteDescription` and accepting early data messages arriving before both channels open), framing, and `RelayFallback` over an internal `rtcBackend` interface so the full state machine is verified under `-race` on native builds.
  - `webrtc_js.go` implements `jsRTCBackend` via `syscall/js` and tracks every registered `js.Func`, detaching all handlers and calling `.Release()` on `Close()` or fallback to prevent WebAssembly memory leaks. `webrtc_other.go` preserves cross-target compilation on `!js` (returning `ErrWebRTCUnavailable` unless `RelayFallback` is configured).

## Alternatives considered

- **Adding `pion/webrtc` / `pion/ice` / `pion/stun` to `go.mod`**: Brings full native WebRTC/ICE/DTLS/SCTP interoperability with browsers, at the cost of a large transitive dependency tree and substantial binary size growth. Keeping STUN, ICE-lite UDP hole-punching, and browser `syscall/js` WebRTC in pure Go adds zero dependencies and reuses `netplay`'s existing ChaCha20-Poly1305 AEAD and `udpPeerState` reliability stack.
- **Building hole-punching directly on raw `UDPTransport`**: Raw `UDPTransport` intentionally refuses `ChannelReliableOrdered` with `ErrUnsupportedChannel`. Exposing `P2PTransport` with `udpPeerState` gives direct UDP peers and `RelayFallback` identical `Transport` semantics (both reliable and unreliable channels) so games switch between direct and relay paths transparently.
- **Importing `pkg/online/realtime` from `pkg/online/netplay` for signaling**: Would pull the `realtime` package tree and HTTP/WebSocket client dependencies into every game importing `netplay`, violating package independence and WebAssembly size budgets. Defining `RealtimeEnvelopeSender` structurally in `netplay` lets `*realtime/client.Client` plug in directly with zero added imports.

## Consequences

- **Benefits**: Native peers punch full-cone, address-restricted, and port-restricted NATs directly with forward-secret AEAD encryption and full reliable/unreliable support, automatically falling back to `RelayTransport` behind symmetric NATs; browser peers gain direct dual-channel `RTCDataChannel` P2P with deterministic signaling and clean WASM callback cleanup; zero new third-party dependencies are added.
- **Costs**: Native `P2PTransport` speaks `netplay`'s AEAD UDP protocol rather than DTLS/SCTP, so native-to-browser sessions still connect via `RelayTransport` (or WebTransport/WebSocket) rather than direct native-to-browser WebRTC. `Router` reserves one additional built-in ID (`KindSignaling = 10`).
- **Verification**: Verified with RFC 5389/5769 STUN unit vectors, local loopback STUN retry/timeout/cancel tests, in-process simulated full-cone/address-restricted/port-restricted/symmetric NAT proxy integration tests (including transparent `RelayTransport` fallback and goroutine-leak checks), native `-race` WebRTC state-machine tests, `GOOS=js GOARCH=wasm` build + test compilation, `staticcheck` on native and `js/wasm`, `gameschema -check`, `changelog check`, `internal/repocheck`, and note verification scripts.

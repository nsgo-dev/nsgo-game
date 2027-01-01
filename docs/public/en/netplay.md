---
title: netplay
description: Connect players over WebSocket or UDP, with lockstep, rollback or server authority.
group: Multiplayer & Online
order: 128
---

`game/online/netplay` provides cross-target multiplayer networking for NSGo games: a unified `Transport` across WebTransport (HTTP/3 QUIC, native + WebAssembly), WebSocket (native + WebAssembly), native UDP, and simulated loopback; server-authoritative delta snapshot replication with client prediction and interpolation; and deterministic lockstep and rollback netcode.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
```

## Cross-target transports (`Transport`)

Every transport implements the same non-blocking `Transport` interface (`Send`, `Recv`, `LocalID`, `Peers`, `Close`) with `ChannelReliableOrdered`, `ChannelUnreliable`, `ChannelUnreliableSequenced`, optional extra reliable lanes (`ChannelConfig{Lanes: n}`), and `PeerBroadcast` (`PeerID(0)`):

| Transport | Constructor | Targets & use case |
| --- | --- | --- |
| `WebTransportServer` / `WebTransportTransport` | `ListenWebTransport`, `ListenWebTransportFiles`, `DialWebTransport` | Native + browser (`js/wasm`); sends `ChannelUnreliable` and `ChannelUnreliableSequenced` as QUIC datagrams (no TCP head-of-line blocking) and reliable channels over one bidirectional QUIC stream, encrypted with TLS 1.3. |
| `WebSocketServer` / `WebSocketTransport` | `ListenWebSocket`, `ListenWebSocketTLS`, `ServeWebSocket`, `ServeWebSocketWith`, `DialWebSocket` | Native + browser (`js/wasm`); works across NATs, TCP-only networks, and older browsers. Every channel shares one ordered TCP stream (`ChannelUnreliableSequenced` arrives in send order like reliable while staying droppable on inbox/outbox pressure). Clients authenticate with a token and the server assigns their IDs (see below). |
| `UDPServer` / `UDPClient` | `ListenUDPServer`, `NewUDPServer`, `DialUDP`, `DialUDPWith` | Native targets (desktop/mobile) for low-latency encrypted datagrams to a server, using an address-checking cookie round trip, a Noise NK key exchange (handshake version 3), ChaCha20-Poly1305 AEAD, end-to-end reliable ordered delivery (with selective ACKs and independent lanes), sequenced delivery, and below-MTU fragmentation. |
| `UDPTransport` | `ListenUDP` + `AddPeerKey` / `AddPeer` | Native peer-to-peer unreliable and sequenced datagrams between endpoints that know each other's addresses: `AddPeerKey` authenticates and encrypts with a pre-shared key; plain `AddPeer` is unauthenticated for LAN use and tests. Refuses reliable channels with `ErrUnsupportedChannel`. |
| `P2PTransport` | `DialP2P` | Native peer-to-peer encrypted UDP via pure-Go RFC 5389 STUN discovery and simultaneous ICE-lite hole-punching over a shared bound socket, supporting reliable ordered, extra lanes, unreliable, and sequenced channels with automatic `RelayFallback` behind symmetric NATs. |
| `WebRTCTransport` | `DialWebRTC` | Browser (`js/wasm`) peer-to-peer `RTCPeerConnection` with dual `RTCDataChannel`s (`nsgo-reliable` ordered and `nsgo-unreliable` unordered with `maxRetransmits: 0`), SDP/trickle-ICE negotiation over `Signaler`, and automatic `RelayFallback`. |
| `Relay` / `RelayTransport` | `NewRelay`, `NewRelayTransport` | Peer-to-peer sessions between players who cannot reach each other: each connects to a relay over WebTransport, WebSocket, or UDP, and the relay forwards between members of the same session (see [the server guide](gameserver.md#peer-to-peer-relay)). |
| `LoopbackHub` / `LoopbackTransport` | `NewLoopbackHub` + `AddPeer` | In-memory deterministic tests with configurable `Latency`, `Jitter`, `LossRate`, `DuplicateRate`, `Channels`, and `Seed`. |
| `ListenHost` / `ListenServerTransport` / `ListenLocalTransport` | `NewListenHost` | Wraps any server `Transport` (`UDPServer`, `WebSocketServer`, `WebTransportServer`, or loopback) with an in-process local player peer so the host plays on its own server with no socket overhead. |

`UDPServer` and `UDPClient` support `ChannelReliableOrdered` (plus extra reliable lanes) directly over UDP using cumulative and 64-bit selective acknowledgements with an RFC 6298 retransmission timeout, 3-SACK fast retransmit, piggybacked ACKs, small-message coalescing, and per-peer delay/rate congestion pacing (`Auth.Congestion`, `DialOptions.Congestion`), so `LockstepSession` and `RollbackSession` run directly on `UDPServer`/`UDPClient` without a relay. `RelayTransport` supports the same congestion pacing, coalescing, and piggybacked ACKs when `RelayTransportConfig.Congestion` (or `SetCongestionConfig`) is configured. Raw peer-to-peer `UDPTransport` has no retransmission and still refuses reliable channels with `ErrUnsupportedChannel`. See [`Congestion pacing and piggyback acknowledgements`](#congestion-pacing-and-piggyback-acknowledgements).

### Channels, lanes and UDP MTU fragmentation

- **`ChannelReliableOrdered` (0)**: guaranteed in-order delivery. Over `UDPServer`/`UDPClient`, each lane maintains its own 1024-segment window, 64-bit SACK mask, RFC 6298 RTO, and survives `UDPClient.Reconnect` when the server resumes the session. Sending when a peer's reliable window is full returns `ErrReliableBacklog`.
- **`ChannelUnreliable` (1)**: best-effort datagrams that may be dropped or reordered.
- **`ChannelUnreliableSequenced` (2)**: delivered at most once; any packet older than the newest already delivered from that peer on this channel is dropped. Accepted by `UDPServer`, `UDPClient`, `UDPTransport`, `WebTransportServer`/`WebTransportTransport`, `WebSocketServer`/`WebSocketTransport` (where TCP already preserves order), and `LoopbackTransport`.
- **Independent reliable lanes (`ChannelConfig{Lanes: n}`)**: declare up to `MaxReliableLanes` (64) extra reliable ordered lanes starting at `FirstReliableLane` (`3`, accessed via `ReliableLane(0)` .. `ReliableLane(n-1)`). Configure via `Auth.Channels`, `DialOptions.Channels`, `LoopbackConfig.Channels`, or `SetChannelConfig`. Each lane tracks sequence numbers and retransmissions independently, so a burst or lost packet on one lane (such as chat) never stalls another lane (such as gameplay inputs). Sending on an undeclared lane returns `ErrInvalidPacket`.
- **Below-MTU fragmentation (`ChannelConfig.MTU`)**: `UDPServer` and `UDPClient` split any payload whose sealed datagram would exceed `MTU` (default `DefaultMTU` = `1200` bytes, minimum `MinMTU` = `256` bytes) into numbered fragments so large snapshots and reliable messages avoid IP fragmentation. Each fragment of a reliable message is acknowledged and retransmitted independently; an unreliable or sequenced message loses all its fragments if any single fragment is lost. Incomplete partial messages are capped per peer at `ChannelConfig.MaxReassemblyBytes` (default `DefaultMaxReassemblyBytes` = `1 MiB`) and expire after 5 seconds. `ServerWorld` keeps working unchanged while its datagrams stay at or below `MTU`.

```go
chCfg := netplay.ChannelConfig{
	Lanes:              2,    // ReliableLane(0) for chat, ReliableLane(1) for control RPCs
	MTU:                1200, // default 1200 bytes (below IPv6 1280 path MTU)
	MaxReassemblyBytes: 1 << 20,
}
srv, _ := netplay.ListenUDPServer(":7777", 1, netplay.Auth{Channels: chCfg})
cli, _ := netplay.DialUDPWith(srv.Addr().String(), srv.PublicKey(), netplay.DialOptions{
	Token:    token,
	Channels: chCfg,
})
_ = cli.Send(srv.LocalID(), netplay.ReliableLane(0), []byte("glhf"))
_ = cli.Send(srv.LocalID(), netplay.ChannelUnreliableSequenced, snapshotBytes)
```

`DialWebSocket` speaks netplay's own handshake and framing, so it connects only to a `WebSocketServer`. To talk to a WebSocket server that is not part of this repository — a third-party backend, a chat service, a custom protocol — use [wsclient](wsclient.md) instead.

A transport has a single consumer. `Recv` hands each packet to one caller, and `ServerWorld`, `ClientWorld`, the lockstep and rollback sessions, `Relay` and `RelayTransport` all drain every waiting packet and discard the ones that are not theirs, so two of them on one transport steal each other's packets. To share one transport across multiple consumers and application messages, wrap it in [`NewRouter`](#message-router) and give each consumer a `r.Sub(...)` view. `Recv` costs the same however many packets are queued, so draining a burst stays linear.

If the socket under a `UDPTransport` or `UDPServer` fails, `Err` returns `ErrReceiveFailed` wrapping the socket's error and `Send` returns it too; close the transport and listen again; after `Close`, `Err` returns nil. Errors about a single datagram, such as an ICMP port unreachable for an earlier send, do not stop it. A `UDPClient` likewise keeps reading after an ICMP error, for example while its server restarts, and leaves it to its idle timeout to decide whether the server is gone.

```go
hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
	Latency:  40 * time.Millisecond,
	Jitter:   10 * time.Millisecond,
	LossRate: 0.02,
	Seed:     7,
})
serverTx := hub.AddPeer(1)
clientTx := hub.AddPeer(2)
_ = serverTx.Send(2, netplay.ChannelReliableOrdered, []byte("hello"))
hub.Advance(60 * time.Millisecond)
pkt, ok := clientTx.Recv()
_, _ = pkt, ok
```

`LoopbackConfig` also accepts `Bandwidth` (directional byte/s serialization rate), `MaxQueueBytes`, `MaxQueuePackets` (bottleneck tail-drop queue limits when `Bandwidth > 0`), and `ImpairReliable` (apply `LossRate`, `DuplicateRate`, `Jitter` reordering, and queue-overflow drops to reliable channels as well when testing transports that add reliability above `LoopbackHub`). All fields can be updated at runtime via `SetConfig`.

### WebTransport (unreliable browser transport)

Over WebSocket, `ChannelUnreliable` still rides on TCP, so a single lost packet stalls every newer snapshot or rollback input behind it until TCP retransmits. `WebTransportServer` and `WebTransportTransport` run over HTTP/3 and QUIC:

- `ChannelUnreliable` packets travel as independent QUIC datagrams (RFC 9221 / RFC 9297), so a lost packet never blocks newer unreliable updates and stale datagrams are not retransmitted. Each unreliable payload must fit inside the QUIC datagram MTU (typically ~1100–1200 bytes; `Send` returns `ErrPayloadTooLarge` past it). When replicating over WebTransport, keep `ServerWorld.SetMaxSnapshotSize` around 1000 bytes.
- `ChannelReliableOrdered` packets and the connection handshake travel on one client-opened bidirectional QUIC stream using 4-byte big-endian length-prefixed frames (up to 4 MiB each). Both channels work side by side without a relay, and `WebTransportServer` implements `RelayServer` so a `Relay` can serve browser players over QUIC datagrams too.
- On `js/wasm`, `WebTransportTransport` calls the browser's `WebTransport` API directly through `syscall/js` and does not link `quic-go` or `webtransport-go` into the WebAssembly binary.

#### Browser support

WebTransport reached Baseline Newly Available across all major engines in March 2026:

| Browser | Minimum version |
| --- | --- |
| Chrome / Chromium | 97+ |
| Edge | 98+ |
| Firefox | 114+ |
| Safari / iOS Safari | 26.4+ |

Older Safari releases, embedded WebViews, and corporate networks that block UDP port 443 still need WebSocket as a fallback.

#### Certificates and local development

WebTransport always encrypts with TLS 1.3 (`https://`), so the handshake token and resume secret are protected in transit.

- **Production**: pass a CA-signed certificate (for example from Let's Encrypt) to `ListenWebTransport` or `ListenWebTransportFiles`, and leave `WebTransportOptions.ServerCertificateHashes` empty.
- **Local development**: browsers accept self-signed certificates when `WebTransportOptions.ServerCertificateHashes` carries the 32-byte SHA-256 digest (`sha256.Sum256(leafCertDER)`) of the server's leaf X.509 certificate. Per the W3C WebTransport specification, self-signed pinned certificates must use an ECDSA (such as P-256) or Ed25519 key (or RSA) and have a validity period of at most 14 days.

```go
srv, err := netplay.ListenWebTransportFiles(":4433", 1, auth, "cert.pem", "key.pem",
	[]string{"https://play.example.com"})
```

```go
// Local dev with a pinned self-signed cert hash (leave ServerCertificateHashes empty in production):
cli, err := netplay.DialWebTransport("https://localhost:4433/game", token, netplay.WebTransportOptions{
	ServerCertificateHashes: [][]byte{certSHA256[:]},
})
```

#### Fallback to WebSocket

Use `WebTransportSupported` or `DialWebTransportWithFallback` to feature-detect WebTransport and fall back to WebSocket automatically:

```go
tx, err := netplay.DialWebTransportWithFallback(
	"https://play.example.com:4433/game",
	"wss://play.example.com/game",
	token,
	netplay.WebTransportOptions{},
)
```

- When `WebTransportSupported()` is false (such as an older browser), `DialWebTransportWithFallback` dials `wsURL` with `DialWebSocket` immediately.
- On native targets, a connection failure (other than `ErrRejected` or `ErrTokenTooLarge`) falls back to `DialWebSocket`.
- In browsers, `DialWebTransport` returns immediately with `State() == ConnConnecting`. If UDP/443 is blocked by a firewall, the session moves to `ConnDisconnected` with `LocalID() == 0` and an error that does not match `ErrRejected`; close it and call `DialWebSocket(wsURL, token)` as a runtime fallback.

### Inbox limits

A transport keeps each packet that arrives until `Recv` takes it, and bounds what it keeps by channel and by peer. Each peer's `ChannelUnreliable` packets are capped at `DefaultUnreliableInbox` (4096): when one arrives from a peer that already has that many queued, that peer's oldest queued unreliable packet is dropped, so a game that falls behind keeps the newest state, a peer that floods a server evicts only its own packets, and `InboxStats().UnreliableDropped` counts the loss.

`ChannelReliableOrdered` (and extra reliable lane) packets are never dropped, since that would break the channel's guarantee. A transport whose peers cannot be trusted caps each peer's reliable packets at `DefaultReliableInbox` (16384) instead and refuses the one that goes past it, counting it in `InboxStats().ReliableRefused`: a `WebSocketServer` or `WebTransportServer` ends that client's session, as if it had left, so the packets it did deliver stay in order, and a `UDPServer` or `RelayTransport` stops acknowledging that peer, which resends its messages once `Recv` has made room. The other transports receive reliable packets only from their server or from the same process and keep them all. Every transport also counts `InboxStats().ReliableWarnings` once each time its whole reliable backlog passes `DefaultReliableInboxWarning` (4096), and `ReliableBacklog` stays true until the backlog falls to half of it, so a queue hovering at the threshold does not warn on every packet. `Recv` still returns packets in arrival order across all channels and every peer. `UDPTransport` never sends reliable packets, so it drops a datagram that claims to be one.

Every transport implements `InboxReporter`: `SetInboxLimits` changes the limits at any time (lowering the unreliable cap drops each peer's oldest unreliable packets at once), and `InboxStats` reads the counters, which only grow, so a game or a debug overlay compares them with the previous frame's. `LoopbackConfig.Inbox` sets the limits of the peers a hub adds, and `RelayTransportConfig.Inbox` those of a `RelayTransport`. In `InboxLimits`, zero uses the default and a negative value removes the cap or turns the warning off. A `RelayTransport`'s inner transport has its own limits, and every relayed peer arrives on it from the relay, so they share its per-peer cap; a reliable message it drops there is sent again.

```go
ir := tx.(netplay.InboxReporter)
ir.SetInboxLimits(netplay.InboxLimits{Unreliable: 512, ReliableWarning: 1024})

var lastWarnings, lastDropped uint64

// Each frame, after draining Recv:
st := ir.InboxStats()
if st.ReliableWarnings != lastWarnings {
	log.Printf("reliable backlog of %d packets", st.Reliable)
}
if st.UnreliableDropped != lastDropped {
	log.Printf("dropped %d stale unreliable packets", st.UnreliableDropped-lastDropped)
}
lastWarnings, lastDropped = st.ReliableWarnings, st.UnreliableDropped
```

### Outbox limits

`WebSocketServer.Send` and `WebTransportServer.Send` never write to a client's connection on the caller's goroutine. Each client has an outbox: `Send` encodes the frame, queues it and returns, and a goroutine of that client's own writes the queue out in order, so a player on a slow link, or a client that stops reading, delays only its own frames and never the match's tick or the other players. `WebTransportServer` gives each client two outboxes with the same limits: one for the `ChannelReliableOrdered` frames, which share one QUIC stream, and one for the `ChannelUnreliable` datagrams, so a client that stops acknowledging QUIC packets cannot hold `Send` either. `Send` still checks a datagram's size when it queues it and returns `ErrPayloadTooLarge` at once.

`netplay.SendMany` sends one payload to an ordered peer slice and returns the IDs whose send failed and the first error. A transport may implement `Multicaster` to resolve every session once and queue the batch under one lock, as `LoopbackTransport` does; on any other transport it calls `Send` for each peer in order.

Each outbox holds at most `DefaultOutboxFrames` (256) frames and `DefaultOutboxBytes` (4 MiB) of them. A frame that does not fit first makes room by dropping that client's oldest queued `ChannelUnreliable` frames, counted in `OutboxStats().UnreliableDropped`; an unreliable frame that still does not fit is dropped itself. A `ChannelReliableOrdered` frame that does not fit ends the client's session, because dropping it would break the channel's order: `NextEvent` reports `PeerLeft` with `Reason` `"outbox full"`, `Send` returns `ErrDisconnected` for that client, and `OutboxStats().Overflows` counts it. A frame always fits an empty outbox, whatever its size. A write that fails, or takes longer than the 10-second write timeout, closes the client's connection instead of leaving part of a frame on the wire, and `NextEvent` reports `PeerDropped` as for any lost connection.

Because `Send` returns before anything is written, it reports only `ErrDisconnected`, `ErrUnknownPeer`, `ErrPayloadTooLarge` and `ErrClosed`. A write that fails later is reported by `NextEvent` as `PeerDropped`, never by `Send`, and the frames still queued for that client are discarded. `WebSocketServer.Kick` and `Close` let each client's writer flush the frames already queued for it, then the close frame, so a result or a goodbye sent just before them arrives; they return without waiting for the connection (`Close` waits at most a second for all clients together), and a client that has not taken its frames within a second is cut off.

Both servers implement `OutboxReporter`: `SetOutboxLimits` changes the limits at any time, for the frames queued afterwards, and `OutboxStats` reports the frames and bytes queued across the connected clients with the counters, which only grow. In `OutboxLimits`, zero uses the default and a negative value removes the cap. Raise the limits for a game that sends large reliable bursts, such as a level's initial state, rather than remove them: without a cap a client that stops reading holds every frame sent to it in the server's memory until the write timeout closes its connection.

```go
srv.SetOutboxLimits(netplay.OutboxLimits{Frames: 512, Bytes: 8 << 20})

st := srv.OutboxStats()
log.Printf("%d frames (%d bytes) queued, %d sessions ended for overflow", st.Frames, st.Bytes, st.Overflows)
```

### Compression

Payload compression is opt-in and built on the standard library's `compress/flate` with pooled writers, readers, and bounded scratch buffers:

- **WebSocket (`permessage-deflate`, RFC 7692)**: set `CompressionConfig{Enabled: true}` on `Auth.Compression` (`WebSocketServer`) and `DialOptions.Compression` (native `WebSocketTransport`), or call `SetCompression`. The server negotiates `permessage-deflate; server_no_context_takeover; client_no_context_takeover` so per-connection memory stays bounded, and falls back to uncompressed frames when a peer does not offer or accept the extension. Browser WebAssembly builds (`ws_js.go`) automatically negotiate `permessage-deflate` through the browser's WebSocket stack whenever the server enables it.
- **UDP and Relay (opt-in per-packet deflate)**: set `CompressionConfig{Enabled: true}` on `Auth.Compression` (`UDPServer`), `DialOptions.Compression` (`UDPClient`), `RelayTransportConfig.Compression` (`RelayTransport`), or via `SetCompression` (`UDPServer`, `UDPClient`, `UDPTransport`, `RelayTransport`). Payloads smaller than `MinSize` (`DefaultCompressionMinSize` = 256 bytes when zero) or whose deflated form is not strictly smaller are sent uncompressed with zero overhead.
  - On `UDPServer`, `UDPClient`, and `UDPTransport`, bit 7 (`0x80`) of the channel byte marks a raw deflate-compressed payload (authenticated as AEAD associated data on sealed datagrams; compressed before below-MTU fragmentation and inflated after reassembly).
  - On `RelayTransport`, bit 7 (`0x80`) of the `RelayBody` discriminator byte marks a raw deflate-compressed payload (`0x81` unreliable, `0x82` reliable).
  - Because compression is flagged per packet, a receiver with `Enabled: false` still transparently inflates compressed packets from peers that enable it.
- **Decompression-bomb protection**: every decoder streams inflated bytes through an `io.LimitReader` capped at `MaxInflated + 1` (defaulting to the transport's ceiling: 4 MiB on WebSocket, 65000 bytes on UDP, 64000 bytes on relay) before allocating the full output buffer. Malformed or over-cap payloads are refused (`ErrDecompressionLimit`) and counted in `InboxStats().DecompressionRefused`.

```go
comp := netplay.CompressionConfig{
	Enabled:     true,
	MinSize:     256,
	MaxInflated: 64 << 10,
	Level:       1, // flate.BestSpeed
}
wsSrv, _ := netplay.ListenWebSocket(":8080", 1, netplay.Auth{Compression: comp})
udpSrv, _ := netplay.ListenUDPServer(":7777", 1, netplay.Auth{Compression: comp})
_ = wsSrv
_ = udpSrv
```

Measured on a 64-entity `ServerWorld` full snapshot (`go tool nsgo test -bench BenchmarkNetplaySnapshotCompression ./pkg/online/netplay`, Apple Silicon):

| Mode | Wire bytes / snapshot | Ratio | Round-trip CPU / packet (compress + inflate) | UDP datagrams at 1200 B MTU |
| --- | --- | --- | --- | --- |
| Uncompressed | 2595 B | 1.00x | ~2.1 µs (copy) | 3 |
| Deflate level 1 (`BestSpeed`) | 463 B | 5.60x | ~49 µs | 1 |
| Deflate default (level 6) | 449 B | 5.78x | ~115 µs | 1 |

### Per-peer link statistics (RTT, jitter and loss)

Every transport in `netplay` implements `LinkReporter`:

```go
type LinkReporter interface {
	LinkStats(peer PeerID) (LinkStats, bool)
}
```

`LinkStats` reports smoothed round-trip time (`RTT`, zero until one is measured), RFC 6298 RTT variance (`RTTVar`), recent packet loss ratio in `[0, 1]` (`Loss`), per-peer `BytesSent`, `BytesRecv`, `PacketsSent`, and `PacketsRecv` counters, and pacing telemetry (`SendRate` in bytes/second, `QueuedBytes` waiting in the outbound pacing queue, and estimated `DrainTime`). It returns `false` when `peer` is not connected or the transport is closed.

- **WebSocket (`WebSocketServer`, `WebSocketTransport`)**: Native peers measure RTT by sending an 8-byte monotonic ping token inside WebSocket control `Ping` frames and matching the echoed `Pong`. Browser clients (`js/wasm`), where the WebSocket API does not expose control frames, send periodic application-level ping frames (`0xFE`) that `WebSocketServer` echoes as `0xFF` without delivering them to `Recv`. Because WebSocket runs over TCP, `Loss` is `0`.
- **UDP (`UDPServer`, `UDPClient`, `UDPTransport`)**: `UDPClient` captures an initial RTT sample from the handshake cookie round trip, and both `UDPClient` and `UDPServer` exchange periodic 8-byte monotonic ping tokens (encrypted inside sealed `udpPing`/`udpPong` and `udpServerPing`/`udpClientPong` frames) alongside reliable-channel ACK timings. Packet loss is estimated from a 256-packet sliding window of sequence-number gaps on received datagrams. `UDPServer` and `UDPClient` also populate `SendRate`, `QueuedBytes`, and `DrainTime` from each peer's pacer.
- **WebTransport (`WebTransportServer`, `WebTransportTransport`)**: Measures RTT over periodic stream ping/pong frames (on both native and `js/wasm` peers) and tracks datagram loss from sequence-number gaps on `ChannelUnreliable`.
- **Relay (`RelayTransport`)**: Exposes its RFC 6298 smoothed RTT and RTT variance together with combined unreliable-gap and reliable-retransmission loss, plus `SendRate`, `QueuedBytes`, and `DrainTime` when `Congestion` pacing is enabled.
- **Loopback (`LoopbackTransport`)**: Reports `2 * Latency` as `RTT`, `(2/3) * Jitter` as `RTTVar`, the sliding-window observed loss rate (falling back to the configured `LossRate` before packets are exchanged), and `Bandwidth`/`QueuedBytes`/`DrainTime` when `LoopbackConfig.Bandwidth > 0`.

`Router`, `SubTransport`, and `NewCaptureTransport` forward `LinkReporter` to their underlying transport. See [gamedebug](gamedebug.md#network-inspector) to render per-peer RTT and loss in the debug overlay, and [gameserver](gameserver.md#tls-origins-health-and-metrics) to export them to Prometheus with `gameserver.LinkCollector`.
## Connection handshake and reconnect

`WebSocketServer`, `WebTransportServer`, and `UDPServer` admit a client only after a handshake: the client presents an app-defined token, `Auth.Verify` checks it, and the server assigns the client's `PeerID` and sends it back, or refuses with a reason. A refused client never reaches `Recv` or `Peers`.

```go
auth := netplay.Auth{
	// Check a signed token locally; the error text is sent to the client.
	Verify: func(peer netplay.PeerID, token []byte) error {
		if !validToken(token) {
			return errors.New("invalid token")
		}
		return nil
	},
	GracePeriod: 15 * time.Second, // a dropped client keeps its ID this long
}
srv, _ := netplay.ListenWebSocket(":8080", 1, auth) // or netplay.ListenUDPServer(":7777", 1, auth)

// Each server tick:
for ev, ok := srv.NextEvent(); ok; ev, ok = srv.NextEvent() {
	switch ev.Kind {
	case netplay.PeerJoined: // new ID
	case netplay.PeerDropped: // connection lost; ID and state kept for GracePeriod
	case netplay.PeerResumed: // same ID back within GracePeriod
	case netplay.PeerLeft: // closed, GracePeriod ran out, Kick removed it, or its outbox overflowed (then ev.Reason says why)
		roomMgr.Leave(roomOf(ev.Peer), ev.Peer)
		guard.Reset(ev.Peer)
	}
}
```

```go
cli, err := netplay.DialWebSocket("wss://play.example.com/game", token) // or netplay.DialUDP(addr, serverPubKey, token)
if errors.Is(err, netplay.ErrRejected) {
	// err is a *netplay.RejectError carrying the server's reason
}
me := cli.LocalID() // assigned by the server

// After a network drop (State() == netplay.ConnDisconnected):
_ = cli.Reconnect() // cli.Resumed() reports whether it kept its ID
```

- `NextEvent` checks grace periods and idle timeouts when it is called, so a server polls it every tick alongside `Recv`. Queued lifecycle events (`PeerJoined`, `PeerDropped`, `PeerResumed`, `PeerLeft`) drain in FIFO order in constant amortized time per event without silently dropping any. While a peer is inside its grace period, `Send` to it returns `ErrDisconnected` and `Peers` leaves it out.
- `Close` on a client is a goodbye: the server reports `PeerLeft` at once instead of holding the session. A native `WebSocketTransport`'s `Close` keeps reading until the server answers its close frame, for at most a second, so a server still sending to it cannot take the goodbye for a drop. The server ends the session before it answers, so a client whose `Close` got the answer can dial again at once without being refused for its old seat, account or `MaxActivePerIP` slot. `Reconnect` is not, even while the connection is still open: the browser closes its old socket with a code the server counts as a drop.
- `WebSocketServer.Kick(peer, reason)` and `UDPServer.Kick(peer, reason)` end one peer's session now and report `PeerLeft` with the reason in `PeerEvent.Reason`: the session's resume secret is gone, so the client's `Reconnect` cannot resume it and joins as a new peer only if `Verify` accepts its token again. A connected WebSocket client receives the frames already sent to it and then a close frame with the application close code 4001 and the reason, a connected UDP client an encrypted kick datagram sent three times (UDP may drop one); both then report a `*KickError`, matching `netplay.ErrKicked`, from `Err` — in the browser too. A peer inside its grace period gets no message; its next handshake simply cannot resume. `Kick` returns `ErrUnknownPeer` for an ID with no session.
- `WebSocketServer.SetDraining(reason, retryAfter)`, `UDPServer.SetDraining(reason, retryAfter)` and `WebTransportServer.SetDraining(reason, retryAfter)` put the server into draining mode: new handshakes (including any still waiting in `Verify`) are refused with `RejectMaintenance`, `reason` (`"draining"` when empty) and `retryAfter`, while already-connected peers keep their sessions and dropped peers may still resume within their grace period. `gameserver.Drain` calls it during ordered shutdown.
- `WebSocketServer.ExtendGrace(peer, d)` and `UDPServer.ExtendGrace(peer, d)` raise one peer's grace period to at least `d` from its drop, capped by `Auth.MaxGracePeriod` when that is nonzero, so a room can hold one seat longer than `Auth.GracePeriod` for a ranked match. Called while the peer is connected it sets the window for its next drop; called inside the grace period it extends the current one. It never shortens a window, and returns `ErrUnknownPeer` for an ID with no session.
- A server holds at most `Auth.MaxPeers` sessions (1024 by default), counting peers inside their grace period; past it, clients are rejected with the reason `server full`. Without `Verify` anyone may join, so set it on any server reachable from the internet.
- A resume proves itself with a secret from the previous welcome, which the server replaces on every handshake; an ID alone cannot take over a session. Past the grace period, `Reconnect` joins again as a new peer when the token is still valid.
- In the browser, `DialWebSocket` and `DialWebTransport` return at once: `State` is `ConnConnecting` and `LocalID` is 0 until the welcome arrives, and packets sent before then are queued. A refusal moves them to `ConnDisconnected` with the `*RejectError` in `Err`.
- A `WebTransportServer` derives its QUIC `MaxIdleTimeout` from `Auth.IdleTimeout` (10 seconds by default, never less than 3) and sends QUIC keepalive pings every third of it; a native `WebTransportTransport` pings every 2 seconds with a 10-second idle timeout. Closing with `Close` sends a goodbye (`PeerLeft` at once); `Reconnect` closes with code `4000` so the server keeps the session for `Auth.GracePeriod`.
- A `WebSocketServer` pings each client every third of `Auth.IdleTimeout` (10 seconds by default, never less than 3) and drops a client from which no byte arrives, not even a pong, for that long, so a client whose network vanished without closing the TCP connection does not hold its session and ID forever. Browsers answer pings on their own. A native `WebSocketTransport` pings the server every 2 seconds and moves to `ConnDisconnected` when no byte arrives for 10 seconds. A large frame that arrives slowly is read whole as long as its bytes keep coming. These timeouts use the wall clock, not `Auth.Now`. `WebSocketServer.Close` sends every client its close frame at once and waits at most a second for clients that do not read.
- A WebSocket frame's payload is read as it arrives rather than allocated from the length the frame announces, and a hello may be no longer than a valid one, so a client that announces a large frame and then trickles it cannot reserve memory it has not sent. Control frames (`Close`, `Ping`, `Pong`) follow RFC 6455 §5.5: fragmented control frames, control frames over 125 payload bytes, and reserved control opcodes (`0xB`–`0xF`) are rejected.
- UDP sessions run handshake version 3 using `Noise_NK_25519_ChaChaPoly_SHA256`: `DialUDP(addr, serverKey, token)` authenticates the server against its static X25519 public key without certificates, encrypts the client's token and resume secret in message 1, and receives the assigned ID and fresh resume secret encrypted in message 2 (the welcome carries no packet key). Hellos of versions 1 and 2 receive the existing version rejection, so clients and servers must be upgraded together.
- Before message 1 a UDP client asks for a cookie and the server answers with one: an HMAC of the client's address, its handshake nonce and a 5-second time window under a random key, for which the server keeps no state. Message 1 carries the cookie and binds it into the Noise prologue. Only a hello with a cookie issued to its source address in the current or previous window is decrypted, reserves a session slot and reaches `Auth.Verify`; any other hello gets a fresh cookie, smaller than the hello. A sender with a spoofed source address never sees its cookie, so it cannot fill `Auth.MaxPeers` or make the server run `Verify`, and a captured hello replayed from another address does not decrypt. A hello replayed from the client's own address while its cookie is valid joins nobody: the server ignores a nonce it admitted in the last two windows, and a client that rebuilt its hello for a newer cookie is rebound to its existing session rather than admitted twice. `DialUDP` and `Reconnect` run this round trip themselves; it adds one round trip to each handshake.
- Distribute the server's static X25519 public key out of band: either set a persistent `Auth.StaticKey` (`*ecdh.PrivateKey` from `ecdh.X25519()`) when clients load the key from configuration or reconnect across server restarts, or leave `Auth.StaticKey` nil to generate a fresh key pair per server and ship `srv.PublicKey().Bytes()` in matchmaking tickets (parsed on the client with `ecdh.X25519().NewPublicKey`). Missing or non-X25519 keys fail with `ErrInvalidKey`.
- After the UDP handshake, every datagram is encrypted and authenticated with ChaCha20-Poly1305 using the two directional keys from the Noise split: a 10-byte cleartext header (`type`, `peer`, `seq`, `channel`) is authenticated as associated data, followed by ciphertext and a 16-byte Poly1305 tag (26 bytes of overhead), with an implicit `direction || peer || seq` nonce and a 64-entry replay window. Sending or receiving refuses to wrap the 32-bit sequence counter (`ErrSequenceExhausted`); calling `Reconnect` runs a fresh Noise NK handshake to rekey the session and reset sequence numbers. A `UDPClient` pings every second while idle; a client silent for `Auth.IdleTimeout` (10 seconds by default, never less than 3) counts as dropped. The server answers only hellos of at least 128 bytes and never replies with more than it received.
- On `UDPTransport`, `AddPeerKey(id, addr, key)` protects direct peer-to-peer datagrams with a 32-byte pre-shared key using the same 26-byte ChaCha20-Poly1305 framing, replay window, reflection protection and sequence-wrap refusal (re-registering with a fresh key rekeys the peer); plaintext datagrams claiming a keyed peer's ID are dropped. Plain `AddPeer` remains unauthenticated and unencrypted for trusted LAN use and tests.
- The WebSocket handshake (version 2) is not encrypted at the application layer, so use `wss://` (`ListenWebSocketTLS` / `ListenWebSocketTLSFiles`) in production.

`ReconnectSupervisor.Run(ctx, connect)` retries a connection function with bounded exponential backoff: it calls `connect` up to `MaxAttempts` times (5 when zero), waiting `BaseDelay` (250 ms when zero) doubled per failure, at most 32 times `BaseDelay`, plus up to one `BaseDelay` of jitter. It returns nil once `connect` succeeds, `ctx.Err()` when the context ends during a wait, and the last `connect` error, wrapped, when the attempts run out; every `Run` starts counting from zero. `Run` blocks, so call it from its own goroutine to keep the game loop stepping, and read `State` and `Attempts` only after it returns.

### Structured rejects and the client build gate
The connection handshake is version 2: the hello carries the client's build string and a refusal carries a code and an optional retry hint, so a client branches on `netplay.RejectCode` instead of matching reason text, and can show "update the game" or "the server is under maintenance, back in a minute" without guessing.

```go
auth := netplay.Auth{
	// The client's build reaches the verifier, and the code the client sees is yours to choose.
	VerifyHello: func(h netplay.Hello) error {
		if !validToken(h.Token) {
			return &netplay.RejectError{Code: netplay.RejectInvalidToken, Reason: "invalid token"}
		}
		if banned(h.Peer) {
			return &netplay.RejectError{Code: netplay.RejectBanned, Reason: "banned"}
		}
		return nil
	},
	MinClientVersion: "1.4.0", // older or unparsable builds get RejectUpdateRequired
}

cli, err := netplay.DialWebSocketWith(url, netplay.DialOptions{Token: token, ClientVersion: "1.4.2"})
// DialUDPWith(addr, serverPubKey, opts) and DialWebTransportWith(url, opts, wtOpts) take the same options.
var rejected *netplay.RejectError
if errors.As(err, &rejected) {
	switch rejected.Code {
	case netplay.RejectUpdateRequired: // open the store
	case netplay.RejectMaintenance:    // wait rejected.RetryAfter, or show nothing to do yet
	}
}
```

- `Auth.VerifyHello` takes precedence over `Auth.Verify` and sees the client's build in `Hello.ClientVersion` and canonical remote address in `Hello.RemoteAddr`. Returning a `*RejectError` sets the code, reason and retry hint; any other error is reported as `RejectInvalidToken`.
- `Auth.MinClientVersion` is dotted numbers: a client that reports a lower one, no build or an unparsable one is refused with `RejectUpdateRequired`. A `MinClientVersion` that is not dotted numbers leaves the gate off rather than refusing everyone.
- The codes are `RejectUnspecified`, `RejectServerFull`, `RejectMaintenance`, `RejectUpdateRequired`, `RejectBanned`, `RejectInvalidToken`, `RejectHandshakeVersion` and `RejectAlreadySignedIn`; `RejectError.RetryAfter` is zero when the server does not know.
- A version-1 client cannot read a version-2 reject, so the server answers a version-1 hello with the old layout, which a client still reads as `RejectHandshakeVersion`. A version-1 server refuses a version-2 client, so both ends upgrade together.

### Peer remote addresses and trusted proxies

`WebSocketServer`, `UDPServer`, `WebTransportServer`, and `UDPTransport` implement `AddrReporter`, and `ListenServerTransport`, `Router`, `SubTransport`, and `NewCaptureTransport` forward it to their underlying transport:

```go
auth := netplay.Auth{
	TrustedProxies: []string{"127.0.0.1", "10.0.0.0/8"},
	VerifyHello: func(h netplay.Hello) error {
		if rateLimited(h.RemoteAddr.Addr()) {
			return &netplay.RejectError{
				Code:       netplay.RejectBanned,
				Reason:     "too many connections",
				RetryAfter: 30 * time.Second,
			}
		}
		return nil
	},
}
srv, err := netplay.ListenWebSocket(":8080", 1, auth)
if err == nil {
	if addr, ok := srv.RemoteAddr(peer); ok {
		log.Printf("peer %d connected from %s", peer, addr)
	}
}
```

- `RemoteAddr(peer)` returns the canonical `netip.AddrPort` (IPv4-mapped IPv6 addresses unmapped to IPv4, IPv6 zones stripped) of a connected peer, or `(netip.AddrPort{}, false)` for an unknown peer, a peer inside its grace period, a handshake still in `Verify`, the local in-process peer of `ListenHost`, or a closed server. When a client reconnects and resumes on a new socket, `RemoteAddr(peer)` reflects the new address.
- `Hello.RemoteAddr` carries the same resolved address during `Auth.VerifyHello`, so a server can enforce per-IP join rate limits or IP bans before admitting a peer.
- On `WebSocketServer` and `WebTransportServer`, forwarded HTTP headers (`Forwarded` per RFC 7239 and `X-Forwarded-For`) are **ignored by default**. Set `Auth.TrustedProxies` to the IP addresses or CIDR ranges of your reverse proxies to enable header resolution; invalid IPs, invalid CIDRs, or zoned IPv6 entries fail at server construction.
- When the immediate socket peer matches `Auth.TrustedProxies`, the server walks the header right-to-left, skips hops inside `Auth.TrustedProxies`, and returns the rightmost untrusted client address (or the leftmost trusted hop if every hop is trusted). Malformed headers fail closed to the immediate socket peer, and entries without a client port yield `Port() == 0`. When both `Forwarded` and `X-Forwarded-For` are present, `Forwarded` takes precedence; configure reverse proxies that emit only one header to strip client-supplied values of the other.
- `UDPServer` ignores `Auth.TrustedProxies` and always reports the authenticated UDP source address and port (after the stateless cookie check).

### One live session per account

To bind each session to a player account and prevent one account from holding two live sessions (for example after a client restarts without its resume secret, or signs in from a second device), set `Auth.Identify` instead of `Auth.Verify` or `Auth.VerifyHello`:

```go
auth := netplay.Auth{
	// Return the account ID the token stands for, or "" for an anonymous session.
	Identify: func(peer netplay.PeerID, token []byte) (string, error) {
		account, err := verifyPlayerToken(token)
		if err != nil {
			return "", err
		}
		return account, nil
	},
	DuplicateLogin: netplay.ReplaceOld, // default; or netplay.RejectNew
	GracePeriod:    15 * time.Second,
}
srv, err := netplay.ListenWebSocket(":8080", 1, auth) // or netplay.ListenUDPServer / ListenWebTransport
```

- `Auth.Identify` runs off-lock between reserving a slot and committing the session, just like `Verify`. Returning a `*RejectError` sets the reject code and retry hint; any other error maps to `RejectInvalidToken`. Setting `Identify` alongside `Verify` or `VerifyHello` returns an error from the server constructor.
- Returning an empty account (`""`) marks the session anonymous: anonymous sessions are never deduplicated, `PeerEvent.Account` stays empty, `Account(peer)` returns `("", false)`, and `PeerByAccount("")` returns `(0, false)`.
- For a non-empty account, the duplicate check runs under the server mutex at commit time across connected sessions and sessions inside their grace period, so two concurrent handshakes for the same account leave exactly one live session.
- `ReplaceOld` (the default) ends the existing session as a kick with reason `"replaced"` before admitting the newcomer: the old session's resume secret is discarded so it cannot resume, a connected old client receives a `*KickError` with reason `"replaced"`, and `NextEvent` reports `PeerLeft` (with `Account` and `Reason: "replaced"`) strictly before the new session's `PeerJoined`.
- `RejectNew` refuses the incoming handshake with `RejectAlreadySignedIn` (`"already signed in"`) and leaves the existing session (connected or in its grace period) untouched.
- A resume with a valid secret (`Reconnect` or `Dial*Resume`) is the same session, never a duplicate, and does not re-run `Identify`. The binding is server-local and does not change the handshake wire bytes.
- Every `PeerEvent` for a bound session (`PeerJoined`, `PeerDropped`, `PeerResumed`, `PeerLeft`) carries `Account`. `Account(peer)` and `PeerByAccount(account)` on `WebSocketServer`, `UDPServer` and `WebTransportServer` inspect the active mapping (including sessions inside their grace period).
## Message router

`Router` wraps a single `Transport`, becomes the sole caller of `tx.Recv`, and demultiplexes incoming packets by a leading `uvarint` `MessageID` to per-consumer `SubTransport` views and typed application handlers in arrival order:

```go
r := netplay.NewRouter(serverTx)
world := netplay.NewServerWorld(r.Sub(netplay.KindReplication))
lockstep := netplay.NewLockstepSession(netplay.LockstepConfig{
	Transport: r.Sub(netplay.KindLockstep),
	Sim:       sim,
	Peers:     []netplay.PeerID{1, 2},
})
r.HandleRaw(3001, func(id netplay.MessageID, pkt netplay.Packet) error {
	// Or use netplay.Handle(r, chatpb.SayID, func(from netplay.PeerID, m *chatpb.Say) error { ... })
	// with types generated by `game wire`.
	_, _ = id, pkt
	return nil
})
r.Use(func(next netplay.Handler) netplay.Handler {
	return func(id netplay.MessageID, pkt netplay.Packet) error {
		// Guard, auth, or audit check before handing off.
		return next(id, pkt)
	}
})

// Once per tick: drain serverTx and dispatch in arrival order.
r.Poll()
_, _ = world, lockstep
```

- **Wire envelope**: every routed packet begins with a `uvarint`-encoded `MessageID` followed immediately by the payload bytes (`AppendEnvelope` / `DecodeEnvelope`). ID `0` is invalid (counted in `Stats().Malformed`). IDs `1`–`15` (`ReservedMessageIDMax`) are reserved for `pkg/online/netplay`'s own consumers (`KindReplication = 1`, `KindLockstep = 2`, `KindRollback = 3`, `KindMembership = 4`, `KindRelay = 5`, `KindRPCRequest = 6`, `KindRPCResponse = 7`, `KindRoomState = 8`, `KindHostMigration = 9`, `KindSignaling = 10`, `KindVoice = 11`); application schemas declare explicit IDs `>= 16` via `module.base` in `*.wire.yaml` (see [netplay/wire](netplay-wire.md#routed-modules-and-explicit-message-ids)), and `game check` refuses duplicate, out-of-range, reserved, and retired IDs.
- **Per-consumer `Transport` views (`Sub`)**: `r.Sub(id)` returns a `*SubTransport` implementing `Transport`, `Multicaster`, `InboxReporter`, and `LinkReporter`. Outgoing sends prepend `uvarint(id)` and incoming packets arrive in the view's inbox with the envelope stripped, so `ServerWorld`, `ClientWorld`, `LockstepSession`, `RollbackSession`, `Relay`, and `RelayTransport` can share one connection without stealing packets. Calling `Close` on a `SubTransport` closes only that view and leaves the router and underlying transport open; `r.Close()` closes all views and the underlying transport.
- **Typed zero-allocation dispatch (`Handle` / `Send`)**: `netplay.Handle(r, msgID, fn)` accepts any pointer type implementing `WireDecoder` (generated automatically as `DecodeWire` / `AppendWire` by `game wire`) and reuses one message value per handler so steady-state `Poll` and `Send` perform zero heap allocations. Handlers must copy any slice they retain past their return.
- **Middleware (`Use`)**: `r.Use(mw...)` wraps handlers and `Sub` views outer-to-inner in registration order (first `Use` runs outermost) and applies regardless of whether `Use` is called before or after `Handle` and `Sub`. Returning an error without calling `next` blocks the packet, increments `Stats().HandlerErrors`, and invokes `SetOnError` without halting the rest of `Poll`.
- **Unknown IDs**: packets whose `MessageID` has no registered handler or open `Sub` view are counted in `Stats().UnknownIDs` and dropped without running handlers.

### Request/response RPC

`netplay.Serve` and `netplay.Call` layer non-blocking request/response RPC onto a `Router` with correlation IDs, deadlines, structured status codes, and idempotent retry across session resumes:

```go
const buyItemID netplay.MessageID = 3101

// Server: handler runs from serverRouter.Poll on the match tick.
serverRouter := netplay.NewRouter(serverTx)
serverRouter.SetRPCCacheSize(64)
netplay.Serve(serverRouter, buyItemID, func(from netplay.PeerID, req *wire.InputFrame) (*wire.InputFrame, error) {
	if req.Bits == 0 {
		return nil, netplay.StatusError(netplay.CodeInvalidArgument, "missing item")
	}
	return &wire.InputFrame{Tick: req.Tick, Peer: uint32(from), Bits: req.Bits}, nil
})

// Client: never blocks; done runs from clientRouter.Poll on a later tick.
clientRouter := netplay.NewRouter(clientTx)
netplay.Call(clientRouter, 1, buyItemID, &wire.InputFrame{Tick: 1, Peer: 2, Bits: 7},
	netplay.CallOptions{Timeout: 5 * time.Second},
	func(res *wire.InputFrame, err error) {
		var st *netplay.Status
		if errors.As(err, &st) {
			log.Printf("rpc failed (%v): %s", st.Code, st.Message)
			return
		}
		_ = res
	})

// Each server tick: drain peer events via serverRouter.NextEvent (or pass
// srv.NextEvent results to serverRouter.HandlePeerEvent) so PeerLeft clears
// that peer's deduplication cache.
for ev, ok := serverRouter.NextEvent(); ok; ev, ok = serverRouter.NextEvent() {
	_ = ev
}
serverRouter.Poll()
clientRouter.Poll()
```

- **Wire format**: requests travel on `ChannelReliableOrdered` inside the `KindRPCRequest` (`6`) router envelope as `methodID(uvarint) | requestID(uvarint) | body` (`AppendRPCRequest` / `DecodeRPCRequest`). Responses travel on `ChannelReliableOrdered` inside `KindRPCResponse` (`7`) as `requestID(uvarint) | code(uvarint) | msgLen(uvarint) | msg(UTF-8) | body` (`AppendRPCResponse` / `DecodeRPCResponse`). Request IDs are per-peer monotonic `uvarint` counters starting at `1`.
- **Status codes and error hiding**: built-in `Code` values are `CodeOK` (`0`), `CodeInvalidArgument` (`1`), `CodeNotFound` (`2`), `CodePermissionDenied` (`3`), `CodeRateLimited` (`4`), `CodeUnavailable` (`5`), `CodeDeadlineExceeded` (`6`), and `CodeInternal` (`7`); games define custom codes starting at `CodeCustomMin` (`1000`). Returning a `*Status` (or wrapping one) sends its `Code` and `Message` (truncated to `MaxStatusMessageBytes` = `1024` bytes on a UTF-8 rune boundary) to the client; returning any other plain `error` sends `CodeInternal` with an empty message so server internals never leak, while still reporting the original error to `Router.SetOnError`. `StatusCode(err)` extracts the code, and `CodeDeadlineExceeded` matches `context.DeadlineExceeded` via `errors.Is`.
- **Deduplication cache and `PeerLeft`**: the server caches the last `N` encoded results per peer (default `DefaultRPCCacheSize` = `64`, configured via `SetRPCCacheSize`; negative disables caching) keyed by `requestID`. A repeated `requestID` from the same peer returns the cached response without executing the handler again, preventing double purchases after a mid-flight disconnect. The cache is cleared on `PeerLeft` when events are drained via `Router.NextEvent()` or forwarded to `Router.HandlePeerEvent(ev)`.
- **Resume retries and deterministic deadlines**: `CallOptions.Timeout` (default `DefaultRPCTimeout` = `5s`; negative disables the deadline) runs on the router's clock (`Router.Now`, overridden via `Router.SetClock`), which automatically defaults to `LoopbackHub.Now()` for `*LoopbackTransport` so loopback tests stay deterministic. When a client transport (`WebSocketTransport`, `WebTransportTransport`, `UDPClient`) resumes within the server's grace period—or when `HandlePeerEvent(PeerEvent{Kind: PeerResumed, Peer: server})` is called—`Router.Poll()` resends unexpired pending requests with their original request IDs. If a reconnect starts a fresh session instead of resuming, pending calls fail with `CodeUnavailable` rather than risking duplicate execution under a new `PeerID`.
- **Middleware and raw variants**: `Router.Use` wraps `KindRPCRequest` and `KindRPCResponse`. If middleware short-circuits a `KindRPCRequest` by returning a `*Status` (such as `CodeRateLimited` or `CodePermissionDenied`), the router immediately sends that status response without caching it. `Router.ServeRaw` and `Router.CallRaw` provide byte-slice counterparts to generic `Serve` and `Call`, and `Router.RPCStats()` reports handled calls, cache hits, evictions, resends, timeouts, and cache occupancy.

## Server-authoritative delta replication

Use `ServerWorld` and `ClientWorld` for action, co-op, or arena games where the server owns authoritative entity state. `ServerWorld.Step(tick)` tracks per-peer acknowledged snapshots and sends compact field-level deltas (falling back to full snapshots when needed):

```go
// Server:
server := netplay.NewServerWorld(serverTx)
heroID := server.Spawn(netplay.EntityState{
	ComponentState: netplay.ComponentState{Kind: 1, X: 100, Y: 50},
})
server.Update(heroID, updatedState)
_ = server.Step(tick)

// Client:
client := netplay.NewClientWorld(clientTx, serverID)
client.OnSpawn = func(e netplay.EntityState) { /* attach visuals */ }
client.OnDespawn = func(id netplay.EntityID) { /* remove visuals */ }

client.Poll()
client.Predict(heroID, localCmd, applyInput)
renderEntities := client.Interpolate(renderTick) // smooth remote entity motion
_ = renderEntities
```

Inspect bandwidth and reconciliation behavior with `server.Stats()`, `client.PredictedState(id)`, `client.PredictedRenderState(id)`, `client.LastProcessedInputSeq()`, `client.Reconciliations()`, and `client.LastReconcileError()`.

- **Input-sequence acknowledgement & smooth reconciliation**: for server-authoritative gameplay under RTT and packet loss, call `server.SetPeerInputSeq(peer, seq)` as the server processes each client input command so snapshots echo `LastProcessedInputSeq` atomically alongside entity state, and buffer local inputs via `client.PredictInput(entityID, seq, cmd, apply)` (bounded by `ReconciliationConfig.MaxPendingInputs`, default 128). Configure `client.SetReconciliationConfig(ReconciliationConfig{SmoothingRate, MaxSmoothDistance})` and call `client.StepPredictionSmoothing(dt)` each frame so `client.PredictedState(id)` stays exact for simulation while `client.PredictedRenderState(id)` exponentially decays visual errors within `MaxSmoothDistance` and teleports past it.
- **Hermite interpolation & bounded extrapolation**: call `client.InterpolateHermite(renderTick)` (or set `InterpolationConfig.Mode = SnapshotInterpolateHermite`) to follow curved trajectories using position and velocity (`VX`/`VY`). Set `InterpolationConfig.MaxExtrapolationTicks` (with optional `ExtrapolationVelocityDamping` and `ConvergenceTicks`) to dead-reckon moving entities across brief packet-loss gaps and converge smoothly once snapshots resume.

- `Step` never passes `Transport.Send` a payload larger than `DefaultMaxSnapshotSize` (60000 bytes, which fits UDP, relay and WebSocket packets), or the size set with `server.SetMaxSnapshotSize(n)`. A larger full snapshot is split into parts that `ClientWorld` reassembles before applying, and a delta larger than the limit is replaced by a split full snapshot. A lost part costs that snapshot only: the client does not acknowledge it, so the next `Step` sends a whole one again. `Stats().PacketsSent` counts parts, `SnapshotsSent` whole snapshots. An entity that does not fit in a part on its own makes `Step` return `ErrPayloadTooLarge` naming it.
- Ticks are `uint32` and compared in serial-number order, so replication keeps working when the counter wraps after 2^32 ticks (about 2.27 years at 60 Hz). `Interpolate` reads `renderTick` relative to the latest snapshot's tick, modulo 2^32, so `float64(latest) - delay` works on either side of the wrap. A server that starts its ticks over in the same epoch sends ticks the client takes as stale: call `client.Reset()`, which forgets every snapshot, prediction and the epoch and reports each known entity through `OnDespawn`, before the new match's first snapshot, or start the match with `server.SetEpoch` so clients follow on their own.

### Server clock and adaptive interpolation

`ClientWorld` tracks the server's simulation clock from snapshot arrival times and the transport's `LinkStats`:

- `client.ServerTick()` returns a smoothed, monotonic estimate of the server's *current* simulation tick (`float64`, compensated by half the transport RTT), or `0` before the first snapshot arrives or after `Reset`.
- `client.RenderTick(opts RenderTickOptions)` returns a tick ready to pass straight to `client.Interpolate`: it positions the render cursor behind the arriving snapshot stream by an adaptive delay (`MinDelay + JitterMultiplier * max(arrivalJitter, RTTVar)` in ticks, clamped to `[MinDelay, MaxDelay]`, widening quickly on jitter spikes and tightening slowly as the link calms).
- Call `client.SetTickRate(hz)` when the server's simulation rate is known; otherwise `ClientWorld` estimates it from snapshot arrival intervals (defaulting to 60 Hz until enough snapshots arrive). `client.SetClock(now)` overrides the wall clock (defaulting to `LoopbackHub.Now` on `*LoopbackTransport` for deterministic tests).

```go
client.SetTickRate(60)
client.Poll()
renderTick := client.RenderTick(netplay.RenderTickOptions{
	MinDelay:         2,
	MaxDelay:         10,
	JitterMultiplier: 2,
})
renderEntities := client.Interpolate(renderTick)
```

### Client-owned entities and authority transfer

Not every replicated entity needs a full server simulation: a player's cosmetic state, aim direction, camera target, or vehicle in a co-op or casual game can be authored by its owning client while the server validates and relays it over the same delta-compressed snapshot stream.

```go
// Server: spawn with initial client ownership, validate updates, transfer at runtime.
id := server.Spawn(state, netplay.Owner(peerA)) // default owner is 0 (server)
server.OnOwnerUpdate = func(peer netplay.PeerID, id netplay.EntityID, next *netplay.EntityState) bool {
	prev, ok := server.Entity(id)
	return ok && validMove(prev, *next) // false: server's copy wins and the owner is corrected
}
server.SetOwner(id, peerB) // authority transfer, replicated at the next Step

// Client: publish only while this client owns the entity.
client.OnOwnerChanged = func(id netplay.EntityID, prev, next netplay.PeerID) {
	// React to gaining or losing authority.
}
if client.Owns(id) {
	client.Publish(id, localState) // sent unreliable, newest wins
}
```

- **Ownership lifecycle**: every `EntityState` carries `Owner` (`PeerID(0)` for server-owned, or a client's `PeerID`), replicated in full, delta, and split snapshots so `ClientWorld.Owns` and `ClientWorld.OnOwnerChanged` work on every client. `ServerWorld.Update` preserves `Owner` (use `SetOwner` to transfer authority) and sends the new state back to the owner if the server overrode a client-owned field. When an owning peer disconnects (no longer in `Transport.Peers()`), the next `Step` returns its entities to the server (`Owner = 0`) even if no other peers remain connected.
- **Unreliable, newest-wins, echo-free**: `ClientWorld.Publish` sends an unreliable `OwnerUpdate` carrying the client's latest acknowledged tick and a per-entity sequence number. `ServerWorld.Step` refuses updates from any peer other than the current owner, drops stale or reordered packets, and runs `OnOwnerUpdate` at most once per tick per entity with the newest packet. Accepted updates replicate to other peers in the next delta, while client-owned fields are omitted from the owner's own delta so the owner does not see its own echo.
- **Validation and correction**: if `OnOwnerUpdate` returns `false`, the server keeps its copy; if `OnOwnerUpdate` clamps fields on `*next` and returns `true`, the server keeps the clamped copy. In both cases the server forces the client-owned fields into the owner's subsequent deltas until the owner acknowledges a tick at or after the correction, resetting the client even across packet loss or bandwidth deferral.
- **Reconnects**: when a peer disconnects and reconnects, its peer tracking is pruned so the server sends a fresh full snapshot. Any stale `OwnerUpdate` sent before that snapshot arrives is refused if ownership moved away, and applying the snapshot updates `Owns` and fires `OnOwnerChanged`.
- **Per-field ownership with entity layouts**: attach a `LayoutDocument` via `ServerWorld.SetLayouts` and `ClientWorld.SetLayouts`. Fields marked `owner: client` in the entity's layout may be updated by the owning client; all other fields (default `owner: server`, plus `ID`, `Kind`, and `Owner`) remain strictly server-only and are never accepted from a client.
- **Rate limiting**: wrap the server transport with `gameserver.Guard.WrapTransport` and set `gameserver.Limits.OwnerUpdatesPerSecond` (and optional `BurstOwnerUpdates`) to rate-limit `OwnerUpdate` packets per peer without throttling snapshot acknowledgments.

#### Trust model

Client ownership trades strict server simulation for responsiveness and simpler gameplay code—it does **not** make the client trusted:

1. **Identity and authority gate**: `ServerWorld` checks `pkt.From == entity.Owner` (with `Owner != 0`) and the replication epoch on every `OwnerUpdate`. Non-owners, former owners after `SetOwner`, and disconnected peers cannot mutate an entity.
2. **Server-only fields are immutable from clients**: `ID`, `Kind`, `Owner`, and every field not marked `owner: client` in the entity's layout are never copied from a client packet, preventing clients from spoofing entity kinds, escalating privileges, or editing server-authoritative fields such as health or score.
3. **Server validation is mandatory for gameplay invariants**: a nil `OnOwnerUpdate` accepts any value in client-owned fields from the current owner. Any game with competitive rules, physics bounds, or anti-cheat requirements must set `OnOwnerUpdate` to validate or clamp deltas (speed, teleport distance, NaN/Inf, bounds) and use `gameserver.Guard` (`OwnerUpdatesPerSecond` and `MaxMessageSize`) to bound per-peer packet and CPU load.

### Per-peer bandwidth budget, priority scheduling, and dormancy

By default `Step` sends every peer a snapshot every tick, so a peer that has not acknowledged yet gets the whole world each time. `server.SetPeerBudget(bytesPerSecond, ticksPerSecond)` caps what each peer receives on average: every peer has a bucket that fills by `bytesPerSecond/ticksPerSecond` on each `Step` and holds at most one second's worth. Full snapshots are sent whole when the bucket covers them (or once the bucket is full for snapshots larger than a second's worth, leaving it in debt), and a new peer starts with a full bucket so its first snapshot goes out at once.

For delta snapshots under `SetPeerBudget`, `ServerWorld` uses **priority-accumulator partial delta packing** rather than starving the whole tick:

- **Per-entity priority and dynamic weighting**: call `server.SetPriority(id, p)` (default `DefaultEntityPriority = 1.0`) and optional `server.SetPriorityFunc(fn)` (for example `grid3D.Priority` or `grid.Priority` for distance and view-cone weighting). Each tick, dirty entities add their effective priority to a per-peer accumulator, sort descending, and pack up to the peer's available budget bytes while preserving head-of-line reservation so larger high-priority entities are never starved behind small ones. Packed entities reset their accumulator to 0; deferred entities keep their accumulated priority so low-priority entities rise over ticks without starving and retain exact per-peer delta baselines.
- **Per-entity update frequency**: call `server.SetUpdateFrequency(id, hz)` (with optional `server.SetTickRate(hz)`, defaulting to 60 Hz or `SetPeerBudget`'s tick rate) to cap steady-state updates for distant or slowly changing entities while still replicating new spawns, owner corrections, and flushed dormancy immediately.
- **Entity dormancy**: call `server.SetDormant(id, true)` / `server.SetDormancy(id, DormancyDormant)` for idle or static world objects so `Step` skips cloning and diffing them every tick (zero per-tick diff CPU) while keeping them alive on clients and included in full snapshots for late joiners. Call `server.FlushDormancy(id)` (`DormancyFlush`) to replicate a one-shot change and return automatically to dormancy, or `server.SetDormant(id, false)` (`DormancyActive`) to wake the entity permanently.
- **Diagnostics**: `Stats()` reports `SnapshotsDeferred` (ticks where no snapshot fit), `PartialSnapshotsSent`, `EntitiesDeferred`, and `BytesDeferred`. A `ticksPerSecond` of 0 means 60, and a `bytesPerSecond` of 0 removes the limit.

### Interest management

By default `ServerWorld.Step` replicates every entity to every peer and shares one encoded full snapshot across peers that need one. For open-world, large-arena, or fog-of-war games, attach an interest filter so each peer receives only the entities it is allowed to see:

```go
avatarOf := map[netplay.PeerID]netplay.EntityID{}
grid := &netplay.GridInterest{
	CellSize: 200, // uniform grid cell width/height in world units
	Radius:   2,   // peer sees a (2*Radius+1)x(2*Radius+1) cell square around Focus
	Focus: func(peer netplay.PeerID) (float32, float32, bool) {
		id, ok := avatarOf[peer]
		if !ok {
			return 0, 0, false
		}
		e, ok := server.Entity(id)
		return e.X, e.Y, ok
	},
	Always: func(e netplay.EntityState) bool {
		return e.Kind == 999 // global entities such as scoreboard or match state
	},
}
server.SetInterestProvider(grid)

// Or use a custom predicate (passing nil restores unfiltered replication):
server.SetInterest(func(peer netplay.PeerID, e netplay.EntityState) bool {
	return grid.Visible(peer, e)
})
```

- **Per-peer delta baselines without a protocol change**: while a filter is active, `ServerWorld` records the sorted set of entity IDs actually sent to each peer per tick inside the snapshot history window (pruned in lockstep with world history and discarded on disconnect or `SetEpoch`). A peer's delta baseline at its acknowledged tick is the authoritative world snapshot restricted to that peer's sent IDs: an entity leaving a peer's interest becomes a despawn for that peer only, and an entity entering or re-entering arrives with complete full state (all non-zero fields diffed from zero). `ReplicationVersion` and the wire bytes are unchanged, so `ClientWorld` needs no protocol changes.
- **Per-peer full snapshots and pruned-baseline fallback**: full snapshots (including split snapshots under `SetMaxSnapshotSize`) are built per peer when a filter is active rather than shared. If a peer's acknowledged baseline falls out of the history window or was never sent to that peer, `Step` falls back to a filtered full snapshot for that peer.
- **Once-per-step spatial bucketing (`GridInterest` and `GridInterest3D`)**: passing `*GridInterest` (2D) or `*GridInterest3D` (3D) to `SetInterestProvider` buckets all entities into uniform grid cells once per `Step` in `O(entities)` time with zero steady-state allocations and queries only nearby cells plus `Always` entities per peer, avoiding an `O(peers * entities)` scan. `GridInterest3D` adds spherical `MaxDistance`, forward view-cone filtering (`ConeHalfAngle` in radians with 360-degree `CloseRadius` close awareness), custom 3D `Position` extraction (such as `WorldReplicator.Position3D`), and `Priority` distance/cone scoring for `SetPriorityFunc`. `Visible` evaluates the exact same rule directly for standalone checks or composition inside `SetInterest`. Negative coordinates use floor division (`int64` cell keys), non-finite coordinates and invalid `CellSize` (`<= 0`, `NaN`, `Inf`) or negative `Radius` safely restrict visibility to `Always` entities, and a peer whose `Focus` returns `ok == false` receives only `Always` entities.
- **Unfiltered fast path**: calling `SetInterest(nil)` or `SetInterestProvider(nil)` restores the default unfiltered behavior (shared full-snapshot cache, byte-identical output, and no per-peer ID history). When switching from filtered back to unfiltered mid-session, `ServerWorld` resets peer baselines so every peer receives a fresh full snapshot before resuming unfiltered deltas.

### Replication epoch

Every snapshot carries the server's replication epoch, a number `NewServerWorld` picks at random, so a restarted server's snapshots are told apart from the previous run's even when their ticks overlap. A `ClientWorld` that receives a complete full snapshot of a new epoch forgets every snapshot, partial snapshot and prediction of the old one, reports each entity it knew through `OnDespawn`, and continues from the new epoch, without the game calling `Reset`. The snapshot is parsed whole first, so a corrupt packet cannot wipe the world. A delta of a new epoch cannot be applied to anything the client holds, so it only makes the client ask the server for a full snapshot of that epoch. The client remembers the last 16 epochs it left and ignores their snapshots, so a snapshot of the old run that arrives late cannot pull the client back. `client.Epoch()` returns the epoch the client follows.

- A server that keeps running but starts a new match with its ticks back at zero calls `server.SetEpoch(server.Epoch() + 1)`: the next `Step` sends every peer a full snapshot, and clients drop the old match as they would after a restart. A server that numbers its runs itself, or a test that needs fixed epochs, sets one the same way. An epoch should not repeat, because clients ignore the epochs they have left until 32 of their snapshots arrive in a row.
- Random epochs cannot be ordered, so a late snapshot of an epoch the client never saw, arriving after the live epoch's first one, moves the client to that dead epoch. A left epoch that keeps sending, 32 snapshots in a row with none of the current epoch between them, is therefore taken as the live one and followed again; a late burst of a finished run is far shorter. The same recovers a restart that draws one of the 16 left epochs.
- Two runs pick the same random epoch with a chance of one in 2^32; such a restart looks like a server that went back in ticks, which `Reset` or `SetEpoch` handles.
- Acknowledgments carry the epoch too, and the server ignores those of another epoch, so a client's ack of the old run never becomes a delta baseline in the new one.

### Wire format

Replication speaks version 4 of its wire protocol (`ReplicationVersion`); version 2 added the epoch, version 3 widened the entity presence mask to 16 bits, added `EntityState.Owner`, and added client-to-server `OwnerUpdate` messages, and version 4 added per-peer `lastInputSeq` to full, delta, and split-full snapshots for server-authoritative client-side prediction. Every message starts with one byte holding the protocol version in its high four bits and the message type in its low four, then the epoch as 4 little-endian bytes. `uv` is an unsigned varint as `encoding/binary` writes it.

| Message | Type | Direction | Layout after the 5-byte header |
| --- | --- | --- | --- |
| Full snapshot | 1 | server to client | `tick(uv) lastInputSeq(uv) count(uv) entity...` |
| Delta snapshot | 2 | server to client | `tick(uv) baselineTick(uv) lastInputSeq(uv) despawnCount(uv) id(uv)... updateCount(uv) entity...` |
| Acknowledgment | 3 | client to server | `tick(uv)` |
| Resync request | 4 | client to server | nothing |
| Full snapshot part | 5 | server to client | `tick(uv) index(uv) total(uv) lastInputSeq(uv) count(uv) entity...` |
| Owner update | 6 | client to server | `ackedTick(uv) seq(uv) entity` |

An entity is `id(uv) mask(2 LE)` followed by the fields whose mask bit is set, in bit order: kind (uv), x, y, vx, vy and rotation (4-byte little-endian floats), flags (uv), props (a uv length, then the bytes), and owner (uv, bit 8). A full snapshot sets the bit of every field that is not zero; a delta sets the bits of the fields that changed since the baseline, and of every non-zero field of an entity the baseline did not have.

Version 1 (before the epoch) had bare types 1 to 5 with no version nibble, version 2 used a 1-byte mask without owner fields or type 6, and version 3 omitted `lastInputSeq` from snapshot headers. Peers of different versions cannot replicate to each other, and neither misreads the other's messages. A client refuses snapshots of another version and reports it through `client.Err()`, a server refuses acknowledgments, resync requests, and owner updates of another version and reports it through `server.PeerErr(peer)`; both errors wrap `ErrReplicationVersion` and name the two versions, so a game can tell the player to update instead of waiting for a world that never arrives.

Every `pkg/online/netplay` wire format—transport frames, UDP sealed datagrams, connection handshake, relay frames and control bodies, replication v4, lockstep/rollback inputs, and mid-match membership—is also specified as a versioned YAML schema under `pkg/online/netplay/wire/` (`*.wire.yaml`), with zero-allocation Go codecs (`AppendX` / `DecodeX`, plus `DiffX` / `ApplyX` for delta masks) and dependency-free TypeScript codecs (`encodeX` / `decodeX`, plus `diffX` / `applyX`) generated by `game wire`. Games can define their own schemas for typed `EntityState.Props` or custom messages with bit packing and integer-only `qfloat`/`fixed` quantization; see [netplay/wire](netplay-wire.md).

## Cross-language clients

Web dashboards, spectator views, bots, and clients not written in Go can speak every `pkg/online/netplay` protocol directly in TypeScript without hand-writing binary parsers. `game wire -lang ts` generates deterministic, dependency-free TypeScript modules backed by a `DataView` over a caller-owned `Uint8Array` that run identically in browsers, Node, and Bun:

```sh
go run ./cmd/game wire -lang ts -in pkg/online/netplay/wire -out pkg/online/netplay/wire/ts
```

The committed TypeScript codecs for all seven built-in protocols live under `pkg/online/netplay/wire/ts/` and are checked in CI with `-check`. Every message `X` generates `createX()`, `encodeX(m: X, w: Writer): void`, and `decodeX(r: Reader, m: X): void` (filling a reusable object so a 60 Hz client avoids per-packet allocations), and delta `mask` groups generate `diffX(base, cur)` and `applyX(base, delta)`:

```ts
import {
  Reader,
  ReplicationMessageTagFull,
  Writer,
  createReplicationMessage,
  decodeReplicationMessage,
  encodeReplicationMessage,
} from "./pkg/online/netplay/wire/ts/index.ts";

const msg = createReplicationMessage();
const reader = new Reader(packetBytes);
decodeReplicationMessage(reader, msg);
if (msg.tag === ReplicationMessageTagFull) {
  console.log(msg.full.epoch, msg.full.tick, msg.full.entities.length);
}
```

- 64-bit unsigned and signed fields (`u64`, `i64`, 64-bit `uvarint`/`svarint`, and `bits` wider than 32) map to `bigint`, so values above `Number.MAX_SAFE_INTEGER` such as `InputFrame.bits`, `ChecksumMsg.checksum`, and `RelayAck.mask` remain exact.
- `qfloat` and `fixed` quantize and dequantize with pure `BigInt` integer arithmetic matching Go's `wire.QuantizeFloat` / `wire.DequantizeFloat` / `wire.QuantizeFixed` bit for bit, and `diffX` compares IEEE-754 float bit patterns (`-0.0` differs from `+0.0`, `NaN` equals `NaN`).
- Shared YAML golden vectors under `pkg/online/netplay/wire/testdata/vectors/` are verified in both Go and TypeScript (`bun test pkg/online/netplay/wire/testdata/ts`) on every PR, alongside a live end-to-end test where a Go `ServerWorld` sends full, delta, and split snapshots to the TypeScript decoder.
- See `examples/ts-replication-client/` for a complete TypeScript client that decodes a replication v2 stream (`SnapshotFull`, `SnapshotDelta`, and `SnapshotFullPart`) and encodes `SnapshotAck` / `ResyncRequest` replies.

## Deterministic lockstep and rollback netcode

For fighting games, RTS titles, or tight arcade co-op, implement `SimState` (`Step`, `Save`, `Load`, `Checksum`) and drive it with `LockstepSession` or `RollbackSession`:

```go
session := netplay.NewRollbackSession(netplay.RollbackConfig{
	Transport:        peerTx,
	Sim:              sim,
	Peers:            []netplay.PeerID{1, 2},
	MaxRollback:      8,
	InputDelay:       1,
	ChecksumInterval: 30,
	OnDesync: func(ev netplay.DesyncEvent) {
		log.Printf("desync at tick %d: local=%x remote=%x", ev.Tick, ev.LocalChecksum, ev.RemoteChecksum)
	},
})

// Each fixed step in gameloop.Loop.Update:
if err := session.Poll(); err != nil {
	return err
}
err := session.Step(netplay.InputFrame{Tick: session.Tick(), Peer: peerTx.LocalID(), Bits: buttons})
if err != nil && !errors.Is(err, netplay.ErrRollbackStalled) {
	return err
}
```

- `RollbackSession` predicts missing remote inputs, saves snapshots per tick, and automatically rewinds and resimulates when a late remote input disagrees with prediction. It never runs more than `MaxRollback` ticks past the oldest tick still waiting for a remote peer's input: there `Step` simulates nothing and returns `ErrRollbackStalled`, which matches `ErrRollbackWindowExceeded` with `errors.Is`, until the input arrives or the host removes the peer, so a peer that stops sending stalls the match instead of growing its history every tick. The error names each peer the session waits for, and `Waiting()` returns their IDs. A stalled session sends a peer nothing more, so an unreachable peer it waits for is never reported with `ErrSessionBacklog`: the host removes a peer that keeps the match stalled for longer than the game tolerates. Treat `ErrRollbackStalled` as a frame to wait, as above; any other `ErrRollbackWindowExceeded`, a late input that disagrees with a tick beyond the window, is fatal to the match.
- `LockstepSession` (`SubmitInput`, `Poll`, `Step`) advances only when every peer's input for the current tick has arrived, ideal for RTS or turn-synchronized play. `SubmitInput` ignores an input for a tick already run or more than 256 ticks ahead.
- Both sessions keep checksums for a bounded window only: a lockstep session ignores a peer's checksum for a tick more than 256 ticks behind or ahead of its own, and a rollback session one for a tick older than its checksum history (256 ticks, or further back while ticks there wait for confirmation) or more than 512 ticks ahead.
- Both sessions exchange periodic checksums (use `ChecksumBytes` helper) to surface determinism bugs immediately via `OnDesync` and `Desyncs()`. A session compares only the checksum ticks, those its `ChecksumInterval` sends for, and ignores a peer's checksum for any other tick. `OnDesync` and `RollbackSession`'s `Stats().Desyncs` see every desync, while `Desyncs()` returns only the latest 256.
- Both sessions compare `uint32` ticks in serial-number order (RFC 1982), including membership windows and pending joins/leaves, so long matches continue seamlessly across the 2^32 tick wraparound. `RollbackSession` keeps unconfirmed history until the first tick confirms, so a peer whose first input arrives after the session has stalled can still confirm and advance.

### Time synchronization

Even small clock differences between machines cause one rollback peer to drift ahead of another until `Step` stalls at `MaxRollback`. `RollbackSession` continuously exchanges each peer's local frame advantage (`localTick - latestRemoteTick`) alongside its input bundles (`InputSync`) and exposes `session.SuggestedWait() int`:

- When peers are synchronized within half a frame, `SuggestedWait()` returns `0`.
- When this peer is running ahead of the slowest active remote peer, `SuggestedWait()` returns how many fixed ticks (`1..MaxRollback`) to hold back so both clocks reconverge without overshooting.
- Either skip a `Step` call while `SuggestedWait() > 0` (still calling `Poll()` so incoming inputs keep draining), or slow the fixed loop slightly with `loop.SetTimeScale`:

```go
if err := session.Poll(); err != nil {
	return err
}
if wait := session.SuggestedWait(); wait > 0 {
	// Gently slow the fixed-step loop, or return early to skip one Step.
	loop.SetTimeScale(max(0.5, 1.0-0.15*float64(wait)))
} else {
	loop.SetTimeScale(1.0)
}
```

### Players joining and leaving mid-match

A match's peers are not fixed when the session is created. One peer, the host (`Host` in the config, the lowest peer ID by default), admits and removes peers while the match runs, and every peer applies each change at the same tick:

```go
// On the host, when its transport reports a new player (PeerJoined, or a new ID in RelayTransport.Peers):
joinTick, err := session.AddPeer(newPeer)

// On the new player's machine; Step it every frame as usual, it only polls until Active reports true:
session := netplay.NewRollbackSession(netplay.RollbackConfig{Transport: peerTx, Sim: sim, Host: hostID, Join: true})

// On the host, once its transport reports the player gone (PeerLeft, or the ID missing from Peers):
leaveTick, err := session.RemovePeer(oldPeer)
```

- The join tick is the one the host's next own input is for: the later of `Tick` and the tick after its latest submitted input for lockstep, `Tick + InputDelay` for rollback. No peer can have run (lockstep) or confirmed (rollback) that tick yet, since that takes the host's input for it, and the change travels on the reliable channel ahead of that input. A rollback peer that has already predicted past the tick rolls back to it.
- Once the host's simulation stands at the start of the join tick (lockstep), or every tick before it is confirmed (rollback), the host sends the newcomer `Sim.Save()` at that tick together with the tick, the peers and, for each peer already leaving, the inputs the host declared for it from the join tick to its leave, in parts of 48000 bytes. The newcomer loads the state into its own `Sim`, its `Tick` starts at the join tick, and from then on it plays like the others, including the ticks of a peer the host removed before the newcomer had its state. A state larger than `MaxJoinStateSize` (16 MiB) makes `AddPeer` return `ErrPayloadTooLarge`, and one that has grown past it by the join tick turns the join into a leave, so nobody waits for the newcomer.
- Inputs before the join tick are not expected from the newcomer. In rollback its first `InputDelay` ticks are zero inputs on every peer, as every peer's are at the start of a match. Each peer sends the newcomer the inputs it had already sent for the join tick and later, and an input from the newcomer that reaches a peer before the host's announcement is kept until the announcement arrives.
- The leave tick is the host's next own input tick, or the peer's join tick if that is later. The change carries the inputs the host holds from the leaving peer for the ticks before it, and a zero input for each tick the host never received from it, so every peer runs those ticks alike; inputs arriving straight from the leaving peer are ignored from then on. Remove a peer after it has stopped sending: one removed while still sending may have reached another peer with an input the host never saw, which shows up as a desync. The removed peer's own session stops at the leave tick, and its `Active` reports false.
- `Members` lists the peers taking part in the current tick. Only the host may call `AddPeer` and `RemovePeer` (`ErrNotHost` elsewhere), the host cannot leave (`ErrHostLeave`), and a peer that left comes back under a new ID (`ErrPeerRejoin`, however long ago it left), as relays and servers assign one. `RemovePeer` of a peer that left returns its leave tick.
- A message the transport cannot deliver yet, because a relay has not told the sender of the newcomer or a peer is reconnecting, waits in the session and is sent again by the next `Poll`, in order with the messages that follow it. A session keeps up to 4096 such messages per peer; past that the peer has missed part of the match, every later message to it is dropped, and the next `SubmitInput` (lockstep) or `Step` or `Poll` (rollback) returns `ErrSessionBacklog` once for it, so the host removes it or the match ends.
- A joining session finds its host in `Host`, or else as the lowest other ID in `Peers`; when neither names another peer it takes the lowest other ID its transport reports, on each `Poll`, until its join state arrives. Over a relay, whose peer list may still be empty or include other newcomers, set `Host` explicitly.

## Room state (`roomstate`)

Entity replication carries spatial entities, and join-state transfer gives a late peer the whole simulation. State that is not a moving entity—the scoreboard, round timer, player names, team assignments, ready flags, hands of cards, turn order, or shop stock—lives in `github.com/nsgo-dev/nsgo-game/pkg/online/netplay/roomstate`.

### Schema-driven room state and automatic binary deltas

Declare the room's state tree in a versioned `*.roomstate.yaml` file (`version: 1`, JSON Schema `https://nsgo.games/schemas/roomstate.v1.json`, unknown fields refused) with enums, nested structs, ordered `list`s, `map`s keyed by string, and a per-field `view` (`all`, `owner`, `team`, or `server`):

```yaml
# yaml-language-server: $schema=https://nsgo.games/schemas/roomstate.v1.json
version: 1
package: cardtable
root: CardTable
order: le
structs:
  - name: Seat
    teamField: team
    fields:
      - name: name
        type: string
        view: all
      - name: team
        type: string
        view: all
      - name: hand
        type: list
        of: string
        view: owner
      - name: signal
        type: string
        view: team
  - name: CardTable
    fields:
      - name: round
        type: u32
        view: all
      - name: table_cards
        type: list
        of: string
        view: all
      - name: seats
        type: map
        of: Seat
        view: all
        ownerFromKey: true
      - name: draw_pile
        type: list
        of: string
        view: server
```

Generate Go types with `go tool game roomstate` (or `roomstate.GenerateGo`):

```sh
go tool game roomstate -in table.roomstate.yaml -out table_roomstate.go
go tool game roomstate -in . -out . -check
```

- **Server sync (`roomstate.Server`)**: `NewServer(transport, state)` wraps the generated root state (multiplex over a `netplay.Router` with `router.Sub(netplay.KindRoomState)` when sharing a connection). Mutate state with the generated setters and collection methods (`SetRound`, `TableCards().Append`, `Seats().Ensure`), assign each peer's visibility with `SetViewer(peer, roomstate.Viewer{Owner: id, Team: team})`, and call `Sync(tick)` each tick. `Sync` sends each acknowledged peer a binary delta carrying only dirty fields visible to that peer (or nothing when no visible field changed), and sends a full snapshot (automatically split into parts above `DefaultMaxSnapshotSize`) to new or resynchronizing peers using the same epoch, acknowledgement, and resync scheme as `ServerWorld`.
- **Per-player views and redaction**: Views filter at encode time so `view: server` fields and other players' `view: owner`/`view: team` fields never appear in wire bytes. When a field moves out of a viewer's visibility (because ownership, team, or `SetViewer` changed), the next delta carries an explicit redaction/removal for that viewer while viewers who never saw the field receive nothing.
- **Client callbacks (`roomstate.Client`)**: `NewClient(transport, serverID, state)` receives snapshots and deltas in `Poll`, validates every packet atomically before mutating state (rejecting truncated, oversized, mismatched-schema, or forged packets without partial corruption), rebases deltas across delayed acknowledgements, and dispatches `OnChange(field)`, typed `On<Field>Change`, collection `OnAdd`/`OnRemove`/`OnChange`, and `OnAnyChange` on the game loop in deterministic order (schema declaration order, then sorted map key or ascending list index order).
- **Late join (`gameserver.Rooms.Snapshot`)**: Wire `rooms.Snapshot = func(r *gameserver.Room) []byte { return srv.Snapshot(uint32(r.Tick()), roomstate.Viewer{}) }` to hand late joiners the public room state before their first `Sync`; the client applies it immediately with `Client.ApplySnapshot(join.Snapshot)`, and `Server.RecordSnapshot(peer, tick, viewer)` transitions the peer directly into personalized deltas without firing duplicate callbacks for unchanged public fields. A tick's state is captured the first time `Snapshot` or `Sync` records it, so a snapshot of a tick that `Sync` already sent carries the state that was sent, and mutations made since then ship with the next tick. See `examples/cardtable` for a runnable hidden-hand card table example.

### Transport-neutral JSON deltas (`roomstate.State`)

For lightweight ad-hoc rooms that manage their own transport and decoding without a YAML schema, `roomstate.New()` provides a flat key/value delta core:

```go
state := roomstate.New()
state.Set("round", 2, roomstate.ViewAll, "", "")
state.Set("alice.hand", []string{"A♠", "K♥"}, roomstate.ViewOwner, "alice", "")
state.Set("red.plan", "rush", roomstate.ViewTeam, "", "red")

// Per peer: send the bytes on your own channel and keep the version it acknowledged.
payload, version, err := state.Delta(peer.acked, peer.id, peer.team)
```

- `ViewAll` fields reach every viewer, `ViewOwner` fields only the viewer whose owner ID equals the field's `Owner`, `ViewTeam` fields only viewers of the field's `Team`, and `ViewServer` fields nobody. An empty `Owner` or `Team` matches no viewer, so a spectator without an ID or team sees neither.
- Every `Set` and `Delete` increments the state's version. `Delta(after, owner, team)` returns `{"version":V,"fields":{...}}` with the fields changed after `after` that the viewer may see, keys in sorted order so the bytes are the same on every run, and `V` to pass as `after` next time. `after` 0 is the full state, for a new peer, a late joiner, or a peer that lost a delta.
- A field the viewer could see and no longer can, because it was deleted or its view, owner or team changed, appears as `null`. A field the viewer has never been able to see is left out, so neither its value nor its name reaches that viewer.
- Values passed to `State.Set` must be JSON-marshalable; a slice or map mutated after `Set` is not marked dirty until it is set again.

## Packet capture and inspection

`netplay.NewCaptureTransport(inner, w, opts)` wraps any `Transport` and records each successful `Send` and each packet returned by `Recv` as one versioned JSON line (`version: 1`):

```json
{"version":1,"t":16000000,"dir":"send","peer":2,"ch":1,"seq":1,"payload":"IwEAAAAB"}
```

```go
f, _ := os.Create("session.capture.jsonl")
defer f.Close()

tr := netplay.NewCaptureTransport(inner, f, netplay.CaptureOptions{
	Channels:    []netplay.Channel{netplay.ChannelUnreliable},
	Peers:       []netplay.PeerID{2},
	SampleEvery: 1,
})
```

- **Plaintext above encryption.** Because `NewCaptureTransport` wraps the `Transport` interface, wrapping a `UDPClient` or `UDPServer` captures plaintext payloads after authentication and decryption, so offline inspection never needs session keys.
- **Filtering and sampling.** `CaptureOptions` can restrict capture to specific `Channels` or `Peers`, stride-sample one in every `SampleEvery` matching packets, or deterministically sample with `SampleRate` and `SampleSeed`. Capture write errors are reported via `OnError` and never fail `Send` or `Recv`.
- **InboxReporter passthrough.** The wrapper forwards `SetInboxLimits` and `InboxStats` to the underlying transport.
- **Privacy warning.** A packet capture contains raw player inputs, entity positions, and game state. Never ship capture files, commit player sessions, or collect captures from players without explicit consent.

### Decoding captures with `game net`

The `game net` CLI subcommand uses the [wire schemas](netplay-wire.md) to decode capture logs layer by layer (transport header, relay frame and control body, then replication, lockstep/rollback, membership, handshake, or custom game messages) and to compute traffic summaries:

```sh
# Decode a capture log layer by layer as YAML or JSON
go tool game net decode session.capture.jsonl
go tool game net decode --format json session.capture.jsonl

# Decode custom EntityState.Props using your game's *.wire.yaml schemas
go tool game net decode --schema ./proto session.capture.jsonl

# Track per-peer replication baselines so SnapshotDelta frames also print full resolved entity state
go tool game net decode --resolve-deltas session.capture.jsonl

# Decode a single hex or base64 frame from standard input
echo "230100000001" | go tool game net decode -

# Print packet and byte totals per message type, per peer, and mean delta size
go tool game net stats session.capture.jsonl
```

### Live network debug overlay

For live in-game inspection without per-frame allocations, wrap your transport with `netdebug.NewNetMonitor` (`pkg/tooling/gamedebug/netdebug`) and pass `mon.Snapshot` to `gamedebug.Options.Net`. The overlay panel displays bytes/s and packets/s per channel and per peer, per-peer RTT and packet loss from `LinkReporter`, `InboxStats` counters (queued, dropped, refused, warnings), and the most recent decoded message types using reused `wire` codec buffers. See [gamedebug](gamedebug.md#network-inspector).

## Listen host (host and play)

`netplay.NewListenHost(srv)` wraps any server `Transport` (`UDPServer`, `WebSocketServer`, `WebTransportServer`, or `LoopbackTransport`) and adds an in-process peer for the hosting player with the server's channel rules, inbox limits, and `PeerJoined`/`PeerLeft` events. For `UDPServer`, `WebSocketServer`, and `WebTransportServer`, the local player's `PeerID` is reserved in the server's session table so remote handshakes never collide with it.

- Pass `host.Server()` to `NewServerWorld`, `NewRouter`, `NewLockstepSession`, or `NewRollbackSession`. Its `Peers()` merges the local player with every remote client, and `Recv()` alternates between local and remote queues so neither side can starve the other.
- Pass `host.Local()` to `NewClientWorld` or `NewRouter` using `host.ServerID()` so the host runs the exact same client code path as remote players with no local socket or handshake overhead.
- Closing `host`, `host.Local()`, or `host.Server()` ends the match cleanly: the local peer emits `PeerLeft`, connected remote clients are disconnected via `Kick(peer, "host left")` when the wrapped server supports `Kick` (so remote UDP and WebSocket clients observe the match ending immediately rather than waiting for an idle timeout), and the wrapped server closes.

```go
srv, err := netplay.ListenUDPServer(":0", 1, netplay.Auth{})
if err != nil {
	return
}
host := netplay.NewListenHost(srv)
defer func() { _ = host.Close() }()

world := netplay.NewServerWorld(host.Server())
local := netplay.NewClientWorld(host.Local(), host.ServerID())
_ = world.Step(1)
local.Poll()
```

Pair `NewListenHost` with [`pkg/online/lan`](lan.md) to advertise the listen server over DNS-SD and let players on the same local network discover and join without typing an address. For peer-to-peer and `RelayTransport` sessions where the hosting player keeps its transport `PeerID` across migrations, wrap the transport with `NewListenHostWithLocalID(srv, srv.LocalID())`; use `CloseWithReason(ReasonHostMigrating)` when closing after a graceful handover, or `Detach()` when stepping down to a regular client over the same transport.

### Host migration (`HostMigrator`)

`HostMigrator` keeps player-hosted `ListenHost` and `RelayTransport` matches running across both graceful host exits (`LeaveGracefully` / `TransferHost`) and abrupt host disconnects:

- **Authoritative checkpointing**: the active host periodically (and immediately on `CheckpointNow`, `LeaveGracefully`, or `TransferHost`) replicates a bounded binary `MigrationCheckpoint` on `ChannelReliableOrdered` (multiplexed via `router.Sub(netplay.KindHostMigration)`), carrying `ServerWorld` entities and `NextEntityID`, optional `RoomState` and `SimState` bytes, replication epoch, tick, and an ordered `RosterEntry` list with host-observed RTTs. Checkpoints larger than `MaxPartSize` (default `48000` bytes) split cleanly into numbered chunks and enforce `MaxCheckpointSize` (default `4 MiB`) and strict wire validation (`EncodeCheckpoint` / `DecodeCheckpoint`).
- **Deterministic split-brain-free election**: `ElectNextHost` selects the exact same successor on every surviving peer using `ElectJoinOrder` (default), `ElectLowestPeerID`, or `ElectLowestRTT` (evaluating host-recorded RTTs from the shared checkpoint with deterministic `PeerID` tie-breaking). Chained drops, mid-election candidate drops (`ElectionTimeout` re-election), solo fallback, and zero-survivor termination (`MigrationEnded`) are handled without stalling, and stale old-epoch or non-host packets are rejected.
- **Promotion and seamless rebind**: on `OnPromote`, the elected peer restores `ServerWorld` via `migrator.RestoreServerWorld(world, promo.Checkpoint)` (applying `OwnershipReleaseToServer`, `OwnershipTransferToNewHost`, or `OwnershipDespawn` to departed hosts' entities while preserving a staying former host when `!promo.PrevHostLeft`, and advancing `SetEpoch(promo.NewEpoch)`), captures and restores full unfiltered room state (including `ViewOwner`, `ViewTeam`, and `ViewServer` fields) via `roomstate.Server.AuthoritativeSnapshot` / `RestoreSnapshot` when used, and rebinds its local `ClientWorld` (`migrator.RebindClientWorld`). Surviving peers react to `OnHostChanged` by calling `migrator.RebindClientWorld` (and `roomstate.Client.RetireEpoch` when `OldEpoch != NewEpoch` followed by `Rebind`, or `LockstepSession.SetHost` / `RollbackSession.SetHost` for deterministic sessions) so gameplay resumes cleanly under the new epoch while rejecting stale old-epoch snapshots.

```go
r := netplay.NewRouter(relayTx)
replSub := r.Sub(netplay.KindReplication)
migSub := r.Sub(netplay.KindHostMigration)

client := netplay.NewClientWorld(replSub, initialHost)
var migrator *netplay.HostMigrator
migrator = netplay.NewHostMigrator(netplay.HostMigrationConfig{
	Transport:       migSub,
	InitialHost:     initialHost,
	InitialEpoch:    1,
	ElectionPolicy:  netplay.ElectJoinOrder,
	OwnershipPolicy: netplay.OwnershipReleaseToServer,
	OnPromote: func(p netplay.MigrationPromotion) {
		lh := netplay.NewListenHostWithLocalID(replSub, migrator.LocalID())
		sw := netplay.NewServerWorld(lh.Server())
		_ = migrator.RestoreServerWorld(sw, p.Checkpoint)
		migrator.AttachServerWorld(sw)
		_ = migrator.RebindClientWorld(client, lh.Local())
	},
	OnHostChanged: func(h netplay.MigrationHandover) {
		_ = migrator.RebindClientWorld(client, nil)
	},
})
```

## Replication entity layout files

`pkg/online/netplay` validates version 1 `LayoutDocument` YAML files with named entity layouts and per-field `sync`, `every`, `interpolate`, `owner` (`server` by default, or `client`), and optional quantization settings. `ParseLayoutYAML` rejects unknown fields, duplicate names or kinds, invalid owners, and invalid quantization ranges, reporting the field and line at fault; attach a document with `ServerWorld.SetLayouts` and `ClientWorld.SetLayouts` to enforce which fields a client owner may update. [File Formats](formats.md) shows an example.

### Congestion pacing and piggyback acknowledgements

`UDPServer` and `UDPClient` pace, coalesce, and piggyback acknowledgements per peer by default using `Auth.Congestion` / `DialOptions.Congestion` (and runtime `SetCongestionConfig` / `CongestionConfig`); `RelayTransport` enables the same transport-level pacing when `RelayTransportConfig.Congestion` or `RelayTransport.SetCongestionConfig` is set with a non-zero `CongestionConfig`.

- **Shared rate budget across reliable and unreliable channels**: Both reliable and unreliable traffic share the peer's byte-rate controller (`RateMin`..`RateMax`, `InitialRate` from `CongestionConfig`; `DefaultCongestionConfig` starts at `256 KiB/s` with bounds `32 KiB/s`..`8 MiB/s` and `1200`-byte MTU). When over budget, reliable segments queue and eventually fail with `ErrReliableBacklog` if the 1024-segment reliable window fills, while unreliable sends (`ChannelUnreliable` / `ChannelUnreliableSequenced`) exceeding `MaxUnreliableQueueBytes` (`max(8*MTU, rate/10)` when zero) follow `CongestionConfig.UnreliablePolicy`: `UnreliableDrop` (default, silent drop so stale snapshots do not build queue bloat) or `UnreliableRefuse` (returns `ErrCongestionBudget`).
- **Coalescing, piggybacked ACKs, and 3-SACK fast retransmit**: Outbound packets coalesce small queued reliable messages (and up to one unreliable item) into packed datagrams (`udpPacked` `0xC0` / `udpServerPacked` `0xC1` on UDP sessions, `RelayPacked` `0x04` on relay) up to `MTU`, carrying per-lane cumulative + 64-bit selective ACK headers (`AckHeader`) on outgoing datagrams. Standalone ACK frames are sent only on out-of-order gaps, every 8 unacknowledged segments, or after a brief idle delay (`25 ms`) when no outgoing data piggybacks them. Three later SACKed segments trigger immediate fast retransmit without waiting for RFC 6298 RTO.
- **Delay- and delivery-rate-aware control**: The internal rate controller tracks baseline `minRTT`, smoothed queuing delay, and windowed delivery-rate estimates alongside loss recovery so queues drain quickly without saturating bottleneck buffers, exposing `SendRate`, `QueuedBytes`, and `DrainTime` in `LinkStats`.

`netplay.Pacer`, `SplitDatagram`, `AckTracker`, and `AckHeader` remain exported as deterministic, allocation-conscious building blocks for callers driving explicit fixed-step `time.Time` schedules: `Pacer.Acked(bytes)` raises the rate by an eighth of acknowledged bytes, `Pacer.Lost()` cuts it to 70%, and an idle pacer never spends past idle time as a burst.

### Persisted resume tokens

`WebSocketTransport.ResumeToken` and `UDPClient.ResumeToken` return an opaque base64url credential once the first welcome arrives, and an empty string before it on a fresh join; a client created with `DialWebSocketResume` or `DialUDPResume` reports the stored token until the first welcome replaces it. Every handshake replaces the secret inside it, so save it to `core.Storage` after each welcome, not only the first. After a browser reload or an app restart, create the client with `DialWebSocketResume(url, token, stored)` or `DialUDPResume(addr, serverKey, token, stored)` instead of `DialWebSocket` or `DialUDP`: within the server's `Auth.GracePeriod` it keeps the old peer ID and `Resumed` reports true. Past the grace period, or with a token the server has already replaced, the handshake is a fresh join that `Auth.Verify` checks as usual, so `LocalID` changes. A malformed token returns `ErrInvalidResumeToken` without dialing. Treat the token like a password and delete it after a deliberate `Close`, which ends the session at once.

A server can keep one peer's seat longer than the default: `WebSocketServer.ExtendGrace(peer, d)` and `UDPServer.ExtendGrace(peer, d)` raise that peer's grace period to at least `d` from its drop, capped by `Auth.MaxGracePeriod` when set. Calling it while the peer is connected sets the window for its next drop, which is how a room decides at join time that a ranked player gets more time; calling it after `PeerDropped` extends the current window. It never shortens a window, and returns `ErrUnknownPeer` for an ID with no session.

## Per-peer replication budgets

`ServerWorld.SetPeerBudget` limits average bytes per second with a per-peer token bucket, using priority-accumulator partial delta packing (`SetPriority`, `SetPriorityFunc`, `SetUpdateFrequency`) and entity dormancy (`SetDormancy`, `SetDormant`, `FlushDormancy`) while exposing `PartialSnapshotsSent`, `EntitiesDeferred`, `SnapshotsDeferred`, and `BytesDeferred` in `ReplicationStats`. `PeerBudget` reports the configured rate for diagnostics.

## World replication (worldsync)

`pkg/online/netplay/worldsync` bridges `entities.World` and `netplay`'s `ServerWorld` / `ClientWorld` without adding any NSGo dependency to headless `pkg/online/netplay` or `pkg/online/gameserver` servers:

```go
import (
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/worldsync"
)
```

- **Prefab table verification**: both server (`NewWorldReplicator`) and client (`NewWorldMirror`) pass a `worldsync.ReplicatorConfig` mapping non-zero `uint16` kinds to `*entities.Prefab` templates (or load `net/replication.yaml` with `netplay.ParseReplicationYAML` and `worldsync.PrefabsFromDocument`). Every replicated entity carries a 64-bit SHA-256 table fingerprint (`netplay.PrefabTableHash`), so a client whose prefab table disagrees with the server reports `ErrPrefabTableMismatch` instead of spawning the wrong prefab, and an unregistered kind reports `ErrUnknownKind`.
- **Spawn limits and custom spawn data**: `WorldReplicator.Spawn(kind, spawnData, opts...)` spawns the prefab locally, enforces `ReplicatorConfig.SpawnLimit` (returning `ErrSpawnLimitReached` rather than silently dropping), attaches optional `WithOwnerPeer(peer)` or `WithSetup(...)`, and delivers `spawnData` to `ReplicatorConfig.OnSpawnData` on every client (including late joiners). If `OnSpawnData` returns an error, `WorldMirror.Poll` rolls back and destroys the spawned entity.
- **Selective component syncing and compact binary codecs**: `worldsync.Sync[T](target, mode, opts...)` registers a component on either a `*WorldReplicator` or `*WorldMirror` with mode `Always`, `OnChange`, `OnSpawn`, or `Never`, optional `WithEvery[T](n)`, and optional `Interpolate[T]()` / `WithInterpolation[T](InterpolateHermite)` / `WithLerp[T](fn)` / `WithHermite[T](fn)` / `WithExtrapolate[T](fn)`. Components encode with an explicit `WithCodec[T]` binary codec or a matching quantized `LayoutDocument` field codec when present (bit-packed via `wire.BitWriter`, with smallest-three quaternion compression via `wire.QuantizeQuat`/`DequantizeQuat` packing `"quat"` fields into 4 bytes at 10 bits/component or 5 bytes at 12 bits/component), falling back to `entities.RegisterCodec[T]`. Set `ReplicatorConfig.WireVersion = worldsync.WireFormatV2` to replace per-entity UTF-8 component names with compact `uvarint` component ordinals verified by a 64-bit combined schema fingerprint (`SchemaHash`); both `WorldReplicator` and `WorldMirror` decode v1 and v2 frames seamlessly. Non-synced components remain purely local on both server and client.
- **2D/3D spatial interest and dormancy integration**: set `ReplicatorConfig.TransformExtractor` (or `WorldReplicator.SetTransformExtractor`) so `Spawn`, `Sync`, and validated owner updates populate `netplay.EntityState.X/Y` for 2D `netplay.GridInterest` and cache 3D positions for O(1) zero-allocation `WorldReplicator.Position3D` / `EntityPosition` lookups with `netplay.GridInterest3D`. Call `rep.SetPriority`, `rep.SetUpdateFrequency`, `rep.SetDormant`, or `rep.FlushDormancy` directly on `WorldReplicator`; dormant entities skip ECS component encoding as well as `ServerWorld` snapshot diffing until woken or flushed.
- **Server-authoritative 2D/3D ECS prediction and Hermite extrapolation**: record processed input sequences on the server via `rep.SetPeerInputSeq(peer, seq)`, submit and predict local ECS inputs with `worldsync.PredictInput(mirror, netID, seq, cmd, apply)`, register visual error smoothing on 2D or 3D position/transform components via `worldsync.SmoothPredicted[T](mirror)` (or custom `WithSmoothOps`), call `mirror.StepPredictionSmoothing(dt)`, and read smoothed render values via `worldsync.PredictedRenderState[T](mirror, netID)` while `entities.World` keeps exact simulation state. Remote entities support `mirror.InterpolateHermite(renderTick)` and bounded extrapolation with smooth convergence via `mirror.SetInterpolationConfig`.
- **Per-component owner authority**: mark a component `WithOwner[T](worldsync.OwnerClient)` (or `owner: client` in `net/replication.yaml` / `LayoutDocument`) so the owning peer can publish local updates through `WorldMirror.Publish()` / `PublishEntity(id)`. `WorldReplicator` validates incoming updates via `ReplicatorConfig.OnOwnerComponent`, refuses any client attempt to overwrite `OwnerServer` components, and sends authoritative corrections when an update is clamped or rejected.
- **Bidirectional mapping and cleanup**: `Entity(netID)` and `NetID(e)` map between `netplay.EntityID` and `entities.Entity` on both ends. Destroying an entity via `WorldReplicator.Despawn` or `world.Destroy` despawns it on clients, and server restarts (epoch changes) cleanly destroy old client entities before spawning the new epoch's entities.
- **End-to-end Host example**: see `examples/squadhost` for a complete `gameserver.Host` + `worldsync` + `net/replication.yaml` integration over loopback with late join, owner clamping, and despawn.

```go
// Server
rep, err := worldsync.NewWorldReplicator(serverWorld, ecsWorld, worldsync.ReplicatorConfig{
	Prefabs:    map[uint16]*entities.Prefab{1: soldierPrefab, 2: cratePrefab},
	SpawnLimit: 128,
})
_ = worldsync.Sync[Health](rep, worldsync.OnChange)
_ = worldsync.Sync[Transform3D](rep, worldsync.Always, worldsync.Interpolate[Transform3D]())
e, id, err := rep.Spawn(1, []byte("squad-alpha"))
_ = rep.Step(tick)

// Client
mirror, err := worldsync.NewWorldMirror(clientWorld, clientECS, cfg)
_ = worldsync.Sync[Health](mirror, worldsync.OnChange)
_ = worldsync.Sync[Transform3D](mirror, worldsync.Always, worldsync.Interpolate[Transform3D]())
if err := mirror.Poll(); err != nil {
	// reports ErrPrefabTableMismatch, ErrUnknownKind, or decode errors
}
mirror.Interpolate(renderTick)
```

## Server-side lag compensation

Import `github.com/nsgo-dev/nsgo-game/pkg/online/netplay/lagcomp` for the physics-backed lag compensator.

When a client fires a hitscan weapon or swings a melee attack at a moving target, the player aims at the interpolated past produced by `ClientWorld.Interpolate(renderTick)`. Without lag compensation, the server tests that attack against where targets are now, so shots that were on target on the client's screen miss once latency rises above a few tens of milliseconds.

`LagCompensator` keeps a fixed-size ring of recent authoritative 2D (`physics.Shape`) and 3D (`physics3d.Shape`) hit volumes recorded after each `ServerWorld.Step`. On the client, call `ClientWorld.RenderView(renderTick)` to extract the exact integer tick and interpolation fraction `[0, 1)` that `Interpolate` used and attach them to the action packet. On the server, bound each peer with `SetPeerRewindFromLink` (which caps rewind to `RTT + 4*RTTVar + interpDelay`, further clamped to `MaxWindow` and the ring size), call `Rewind`, and run allocation-free `*Into` raycast, shape/sphere cast, or overlap queries that exclude the acting entity.

### Worked hitscan and melee example

```go
// Client: capture the exact rendered tick and interpolation fraction alongside the aim ray.
rt := clientWorld.RenderTick(netplay.RenderTickOptions{MinDelay: 2, MaxDelay: 10, JitterMultiplier: 2})
viewTick, viewAlpha, ok := clientWorld.RenderView(rt)
entities := clientWorld.Interpolate(rt)
if ok && playerPressedFire {
	sendShotAction(viewTick, viewAlpha, aimOrigin, aimDir)
}

// Server setup: retain a 250 ms wall-clock rewind window at 60 Hz (16 ticks in a fixed-size ring).
history := lagcomp.NewLagCompensator(lagcomp.LagCompensationConfig{
	MaxWindow: 250 * time.Millisecond,
	TickRate:  60,
})

// Server step: record authoritative hurtboxes after ServerWorld.Step(tick).
_ = serverWorld.Step(tick)
history.Record(tick, twoDHitVolumes, threeDHitVolumes)
if stats, ok := serverWorld.PeerLinkStats(peer); ok {
	interpBudget := time.Duration(10 * float64(time.Second) / 60.0)
	history.SetPeerRewindFromLink(peer, stats, interpBudget)
}

// Server action handler: rewind once, then test hitscan or melee queries with reusable buffers.
view := history.Rewind(peer, action.ViewTick, action.ViewAlpha)
if view.Rewind().Clamped {
	// Client claimed a tick older than its RTT + interpolation budget, MaxWindow, or ring history.
	logClampedClaim(peer, view.Rewind())
}

// 3D hitscan weapon (zero allocations when hitBuf has capacity).
hitBuf = view.Raycast3DInto(hitBuf[:0], shooterID, physics3d.Ray{
	Origin:  action.Origin,
	Dir:     action.Dir,
	MaxDist: weaponRange,
})
if len(hitBuf) > 0 {
	applyDamage(hitBuf[0].Entity, hitBuf[0].Hit)
}

// 3D melee sweep (sphere cast) or instant melee arc (overlap).
swingBuf = view.SphereCast3DInto(swingBuf[:0], shooterID, handPos, 0.35, swingDelta)
meleeBuf = view.Overlap3DInto(meleeBuf[:0], shooterID, meleeHitbox)
```

For 2D games, use the parallel `Raycast2DInto`, `ShapeCast2DInto`, and `Overlap2DInto` methods with `physics.Shape` volumes. To visualize rewound hurtboxes in a server debug view, call `view.Volumes2DInto(buf[:0], shooterID)` or `view.Volumes3DInto(buf[:0], shooterID)` and pass the interpolated shapes to your debug draw pass.

### Favoring the shooter vs. favoring the target

Lag compensation is an explicit trade-off between **favoring the shooter** and **favoring the target**:

- **Favoring the shooter (rewinding targets)**: A player with 100–200 ms RTT hits what was under their crosshair on their screen. The cost is that a target who just ducked around a corner may still take damage for up to one rewind window after reaching cover on their own screen.
- **Favoring the target (tighter or zero rewind)**: A player who dodges, blocks, teleports, or steps behind cover is immediately safe once the server processes that state. The cost is that high-RTT attackers must lead hitscan shots or see apparent hits rejected.

Keep the trade-off fair and resistant to abuse:

1. **Cap the rewind window**: Configure `MaxWindow` (typically `150–250 ms` for fast shooters; lower for competitive fighters) and update per-peer bounds from measured transport stats with `SetPeerRewindFromLink` so a malicious client cannot claim an arbitrarily old tick.
2. **Inspect `Rewind().Clamped`**: Treat clamped claims according to your game's policy—either evaluate at the clamped bound (default) or reject the shot when a peer repeatedly claims ticks far outside its measured RTT.
3. **Never rewind the shooter or static cover**: Always pass the acting entity's `EntityID` as `shooter` so it cannot hit itself, validate the shot origin against the server's authoritative shooter position, and check static level geometry so a shooter cannot fire through walls.
4. **Mix policies per mechanic**: Rewind hitscan rays and normal melee swings to favor the attacker, while checking defensive states (parry frames, invulnerability, blink/dash) against the server's current authoritative state so defensive timing still feels responsive.

### Allocations and performance

Reusing destination slices with `*Into` methods (`Raycast2DInto`, `ShapeCast2DInto`, `Overlap2DInto`, `Raycast3DInto`, `ShapeCast3DInto`, `SphereCast3DInto`, `Overlap3DInto`, `Volumes2DInto`, `Volumes3DInto`) and calling `Record` in steady state performs **0 B/op and 0 allocs/op** for primitive shapes (`Box`, `Circle`, `Capsule`, `Segment`, `Polygon` in 2D; `Sphere`, `Box`/OBB, `Capsule`, `Cylinder`, `ConvexHull` in 3D). On a 64-entity, 32-tick window with full `alpha = 0.5` interpolation, a rewound raycast stays well within a 50 µs per-query budget. `physics.ShapeChain` and `physics3d.ShapeCompound` may allocate inside the physics package when translated, so prefer primitive or multi-volume per-entity hurtboxes on strict zero-allocation hot paths.

## Delayed spectator broadcast and killcam replay

`SnapshotBroadcaster` records authoritative `ServerWorld` snapshots (`RecordWorld` or `Record`) into a ring buffer bounded by both tick capacity (`MaxTicks` / `BufferDuration`) and memory (`MaxBytes`, defaulting to `16 MiB`; oversized single frames fail with `ErrSnapshotTooLarge`).

- **Anti-ghosting spectators**: Register spectators with `AddSpectator`, `AddSpectatorWithDelay`, or `AddSpectatorWithDelayTicks`, then call `StepSpectators(transport)` each tick. Delayed spectators receive standard `ClientWorld`-compatible full snapshots in strictly ascending tick order delayed by `Delay`/`DelayTicks` (30–180 s typical for competitive play) and never receive live ticks before the delay window has elapsed.
- **Killcam replay streams**: Call `StartKillcam(peer, KillcamOptions{Duration: 5 * time.Second, Speed: 0.5})` (or `CaptureKillcam`) to copy an immutable `KillcamClip` of the trailing K seconds stamped with a dedicated non-live replay epoch, then drive playback with `StepKillcam` / `StepAllKillcams`, `SetKillcamPaused`, `SetKillcamSpeed`, `SeekKillcam`, and `StopKillcam`. Because `SnapshotBroadcaster` never mutates `ServerWorld` peer ack or input-sequence state, killcam streaming does not interfere with live gameplay replication; route killcam packets to a dedicated replay `ClientWorld` (or call `ClientWorld.Reset()` when resuming live snapshots).

## Peer-to-peer NAT traversal (`P2PTransport` and `WebRTCTransport`)

Direct peer-to-peer matches run without router port forwarding across native and WebAssembly builds using one pluggable `Signaler` interface (`SignalMessage`, version `SignalVersion = 1`) and automatic fallback to `RelayTransport` when symmetric NATs or firewalls block direct connectivity:

- **Signaling adapters (`Signaler`)**:
  - `NewTransportSignaler(tx, TransportSignalerConfig{...})` sends versioned JSON `SignalMessage` frames over `ChannelReliableOrdered` on any `Transport` (such as a `gameserver` lobby connection or `router.Sub(netplay.KindSignaling)`), authenticating `pkt.From == RemotePeer` directly or via a trusted `ForwarderPeer`.
  - `NewRealtimeSignaler(RealtimeSignalerConfig{Sender: rtClient, Target: remoteAccount, Session: matchID})` bridges `pkg/online/realtime/client.Client` directly (without importing `realtime` into `netplay`): outbound envelopes use `RealtimeSignalType` (`"signal"`), and the game loop passes incoming notification bodies into `Push`.
  - `NewMemorySignalerPair()` pairs two in-process endpoints for deterministic tests.
- **Native STUN and UDP hole-punching (`DialP2P` / `P2PTransport`, `!js`; `js/wasm` stub returns `ErrP2PUnavailable` or delegates to `RelayFallback`)**:
  - `DiscoverReflexiveAddr(ctx, conn, STUNConfig{...})` speaks RFC 5389 STUN (`XOR-MAPPED-ADDRESS` for IPv4/IPv6 with `MAPPED-ADDRESS` fallback, per-server timeout budgets, socket IP-family filtering, and exponential retransmission backoff) directly on the bound `net.PacketConn` so the discovered public port matches the socket's active NAT mapping.
  - `DialP2P` exchanges ephemeral X25519 public keys and local/reflexive candidates via `Signaler`, derives directional ChaCha20-Poly1305 AEAD keys and an HMAC-SHA256 probe key (bound to ordered ephemeral public keys, `Session`, and optional `SessionToken`), and sends concurrent authenticated ICE-lite connectivity probes (`0xD0`/`0xD1`) followed by controlling-peer (`LocalID < RemoteID`) single-pair nomination (`0xD2`/`0xD3`) while learning peer-reflexive addresses.
  - Once punched (`Path() == PathDirect`), `P2PTransport` supports `ChannelReliableOrdered`, extra reliable lanes, `ChannelUnreliable`, `ChannelUnreliableSequenced`, below-MTU fragmentation, congestion pacing, `InboxReporter`, `LinkReporter`, and `AddrReporter`. If punching times out (such as behind symmetric NATs), `DialP2P` closes its temporary UDP socket and switches transparently to `RelayFallback` (`Path() == PathRelay`), delegating `State()` and `Err()` to the relay.
- **Browser WebRTC (`DialWebRTC` / `WebRTCTransport`, `js/wasm`)**:
  - Wraps `RTCPeerConnection` with two `RTCDataChannel`s: `nsgo-reliable` (`ordered: true`) for `ChannelReliableOrdered`, extra reliable lanes, and RTT ping/pong probes, and `nsgo-unreliable` (`ordered: false, maxRetransmits: 0`) for `ChannelUnreliable` and `ChannelUnreliableSequenced`.
  - `WebRTCRoleAuto` picks offerer (`LocalID < RemoteID`) and answerer (`LocalID > RemoteID`) deterministically, buffers trickle ICE candidates that arrive before `SetRemoteDescription`, queues early `Send` calls while `ConnConnecting`, switches to `RelayFallback` if ICE fails or `ConnectTimeout` expires, and detaches and `.Release()`s every `js.Func` callback on `Close()`.

```go
sig, err := netplay.NewRealtimeSignaler(netplay.RealtimeSignalerConfig{
	Sender:  rtSender,
	Target:  "peer-account",
	Session: "match-1",
})
if err != nil {
	return err
}
defer func() { _ = sig.Close() }()

tx, err := netplay.DialP2P(ctx, netplay.P2PConfig{
	LocalID:      1,
	RemoteID:     2,
	Session:      "match-1",
	SessionToken: matchSecret,
	STUN:         netplay.STUNConfig{Servers: []string{"stun:stun.example.com:3478"}},
	Signaler:     sig,
	PunchTimeout: 3 * time.Second,
	RelayFallback: func(ctx context.Context) (netplay.Transport, error) {
		ws, err := netplay.DialWebSocket("wss://relay.example.com/game", relayToken)
		if err != nil {
			return nil, err
		}
		return netplay.NewRelayTransport(ws, netplay.RelayTransportConfig{}), nil
	},
})
if err != nil {
	return err
}
defer func() { _ = tx.Close() }()
_ = tx.Path() // PathDirect or PathRelay
```



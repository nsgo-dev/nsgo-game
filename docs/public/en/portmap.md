---
title: Port mapping (portmap)
description: Open a port on the player's router to host a game.
group: Multiplayer & Online
order: 131
---

`game/pkg/online/portmap` opens, renews, and removes router port mappings so a player-hosted server (`netplay.NewListenHost`, `netplay.ListenUDPServer`, or `netplay.ListenWebSocket`) can accept direct connections from outside the local network without asking the player to configure their router by hand.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/portmap"
```

## Opening a mapping

Call `portmap.Open` with the protocol (`portmap.UDP` or `portmap.TCP`), the local listening port, a router description, and a lease lifetime. When `ctx` has no deadline, the native provider applies `portmap.DefaultTimeout` (5 seconds).

```go
ctx := context.Background()
m, err := portmap.Open(ctx, portmap.Request{
	Protocol:     portmap.UDP,
	InternalPort: 7777,
	Description:  "My Game host",
	Lifetime:     time.Hour,
})
if err == nil {
	addr := m.External() // netip.AddrPort to share with friends or a lobby
	fmt.Println("Friends can join at", addr)
	defer m.Close()
} else if errors.Is(err, portmap.ErrNoGateway) ||
	errors.Is(err, portmap.ErrRefused) ||
	errors.Is(err, portmap.ErrDoubleNAT) ||
	errors.Is(err, portmap.ErrUnsupported) {
	// Fall back to netplay.RelayTransport (see gameserver.md).
}
```

- **Protocol order**: on native targets (`!js`), the default provider tries **PCP** (RFC 6887), then **NAT-PMP** (RFC 6886), then **UPnP IGD v2/v1** (`WANIPConnection:2`, `WANIPConnection:1`, and `WANPPPConnection:1` via `github.com/huin/goupnp`) within a bounded overall timeout.
- **External port selection**: leave `ExternalPort` as `0` to let the gateway choose (or reuse `InternalPort` on IGD v1); read the actually assigned public `netip.AddrPort` from `m.External()`.
- **Automatic renewal and cleanup**: `portmap.Open` renews the lease in the background before expiry until `m.Close()` removes the mapping from the router. Call `portmap.CloseAll()` from a graceful shutdown hook to remove all open mappings in the process; if the process terminates abruptly, the mapping expires automatically when its `Lifetime` elapses.

## Double NAT and carrier-grade NAT detection

Before returning a mapping, `portmap` checks that the gateway's external address is globally routable. If the router reports an RFC 1918 private address (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`), carrier-grade NAT shared address space (`100.64.0.0/10`, RFC 6598), IPv6 ULA (`fc00::/7`), loopback, link-local, or reserved address, `Open` removes any mapping it created and returns `ErrDoubleNAT`.

## Falling back to a relay

Router mapping is an optimization for direct player-hosted sessions, not a guarantee: corporate firewalls, mobile carriers behind CGNAT, routers with UPnP/PCP disabled, and browser builds cannot accept direct inbound mappings. Keep [`netplay.RelayTransport`](gameserver.md#peer-to-peer-relay) as the fallback whenever `Open` fails with `ErrNoGateway`, `ErrRefused`, `ErrDoubleNAT`, or `ErrUnsupported`:

```go
var relayURL string
var token []byte

ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
defer cancel()

m, err := portmap.Open(ctx, portmap.Request{
	Protocol:     portmap.UDP,
	InternalPort: 7777,
	Description:  "Co-op Host",
	Lifetime:     time.Hour,
})
if err == nil {
	defer m.Close()
	fmt.Println("Direct host reachable at", m.External())
} else {
	cli, dialErr := netplay.DialWebSocket(relayURL, token)
	if dialErr == nil {
		peerTx := netplay.NewRelayTransport(cli, netplay.RelayTransportConfig{})
		defer peerTx.Close()
	}
}
```

## Platform requirements and web targets

- **Desktop (macOS, Linux, Windows)**: discovers the default IPv4 gateway in pure Go (routing socket on macOS/BSD, `/proc/net/route` on Linux, `iphlpapi.dll` `GetIpForwardTable` on Windows) and falls back to UPnP IGD SSDP multicast when needed.
- **iOS and Android**: requires the local network permission (`core.PermissionLocalNetwork`) so the OS allows LAN UDP/HTTP traffic to the home router.
- **Web (`js/wasm`)**: browsers cannot talk to LAN routers. `portmap.Open` returns `ErrUnsupported` and `portmap.CloseAll` is a no-op; `github.com/huin/goupnp` and socket code are excluded from web builds.

## Custom providers and testing

Install a custom `Provider` with `portmap.SetProvider(p)` in unit tests or specialized environments, and pass `nil` to restore the target's default provider. `SetProvider` is safe to call concurrently with `Open`.

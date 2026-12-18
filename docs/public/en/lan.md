---
title: LAN discovery (lan)
description: Find and join games on the same network without typing an address.
group: Multiplayer & Online
order: 130
---

`game/online/lan` advertises and discovers multiplayer games on the local network over DNS-SD. It wraps NSGo's `core.Scope.AdvertiseService` and `core.Scope.BrowseServices` with a validated `Game` record, deterministic RFC 6763 TXT metadata, live TXT refresh when lobby state changes, and a clean `ErrDiscoveryUnavailable` error on web targets.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/lan"
```

Pair `lan` with [`netplay.NewListenHost`](netplay.md#listen-host-host-and-play) so a hosting player runs the server and plays in-process while friends on the same Wi-Fi discover and join over UDP or WebSocket without typing an IP address.

## Hosting and advertising a game

Validate and publish a `lan.Game` on the engine goroutine with `lan.Advertise` (or `lan.AdvertiseWith` to receive asynchronous platform errors). Call `adv.SetPlayers`, `adv.SetLobby`, or `adv.Update` whenever the lobby changes; the wrapper republishes the DNS-SD TXT record only when a published field actually changed. Call `adv.Stop()` when closing the match; disposing the owning `core.Scope` also stops the advertisement.

```go
var cx *core.Scope
srv, err := netplay.ListenUDPServer(":0", 1, netplay.Auth{})
if err != nil {
	return
}
host := netplay.NewListenHost(srv)
defer func() { _ = host.Close() }()

port := srv.Addr().(*net.UDPAddr).Port
adv, err := lan.Advertise(cx, lan.Game{
	Name:      "Ana's Game",
	Type:      "_mygame._udp",
	Version:   "1.2.0",
	Port:      port,
	Transport: lan.TransportUDP,
	Players:   1,
	Capacity:  4,
	State:     "waiting",
	Info:      map[string]string{"mode": "coop", "map": "caverns"},
})
if err != nil {
	return
}
defer adv.Stop()

// Refresh TXT metadata when another player joins or lobby settings change.
_ = adv.SetPlayers(2)
_ = adv.SetLobby("running", 2, 4, false, map[string]string{"mode": "coop", "map": "caverns"})
_ = host.Local()
```

### Advertising WebSocket servers

`Game.Transport` records which netplay transport listens on `Port`: `TransportUDP` (`"udp"`), `TransportWebSocket` (`"ws"`), `TransportWebSocketTLS` (`"wss"`), or `TransportWebTransport` (`"webtransport"`). When `Transport` is left empty, `EffectiveTransport()` infers `TransportUDP` for `_udp` service types and `TransportWebSocket` for `_tcp` service types.

```go
var cx *core.Scope
wsSrv, err := netplay.ListenWebSocket(":0", 1, netplay.Auth{})
if err != nil {
	return
}
defer func() { _ = wsSrv.Close() }()

port := wsSrv.Addr().(*net.TCPAddr).Port
adv, err := lan.Advertise(cx, lan.Game{
	Name:      "LAN WebSocket Lobby",
	Type:      "_mygame._tcp",
	Version:   "1.2.0",
	Port:      port,
	Transport: lan.TransportWebSocket,
	Players:   1,
	Capacity:  4,
})
if err == nil {
	defer adv.Stop()
}
```

## Browsing and joining

`lan.Browse` watches one DNS-SD service type and delivers `lan.Event` values on the engine goroutine as games appear, update, or leave (`ev.Removed == true`). Use `ev.Game.Addr()` for `netplay.DialUDP` or `ev.Game.WebSocketURL("/play")` for `netplay.DialWebSocket`.

```go
var cx *core.Scope
stop, err := lan.Browse(cx, "_mygame._udp", func(ev lan.Event) {
	if ev.Err != nil {
		fmt.Println("browse error:", ev.Err)
		return
	}
	if ev.Removed {
		fmt.Println("game left:", ev.Game.Name)
		return
	}
	switch ev.Game.EffectiveTransport() {
	case lan.TransportUDP:
		fmt.Println("UDP game at", ev.Game.Addr(), ev.Game.Players, "/", ev.Game.Capacity)
	case lan.TransportWebSocket, lan.TransportWebSocketTLS:
		fmt.Println("WebSocket game at", ev.Game.WebSocketURL("/"))
	}
})
if err == nil {
	defer stop()
}
```

## TXT record contract

`Game.TXT()` and `Game.EncodeTXT()` serialize a deterministic RFC 6763 TXT record sorted by lowercase key:

| Key | Format | Description |
| --- | --- | --- |
| `name` | UTF-8 (`<= 63` bytes) | Display name of the game or lobby. |
| `version` | UTF-8 | Game or protocol build string. |
| `players` | `<players>/<capacity>` | Base-10 non-negative counts (`capacity == 0` means uncapped). |
| `password` | `"true"` or `"false"` | Whether joining requires a password. |
| `transport` | `"udp"`, `"ws"`, `"wss"`, `"webtransport"` | Netplay transport listening on `Port`. |
| `state` | UTF-8 (omitted when empty) | Lobby or match state (such as `"waiting"`, `"running"`, `"ended"`, matching `gameserver.RoomState.String()`). |
| Custom `Info` keys | Lowercase RFC 6763 printable ASCII | Optional lobby or game attributes (such as `mode`, `map`); may not collide with reserved keys. |

Limits enforced by `Game.Validate()` and `Game.EncodeTXT()`:

- `MaxNameBytes` (`63`): DNS-SD instance name byte limit.
- `MaxTXTEntryBytes` (`255`): RFC 6763 §6.1 limit for one `key=value` entry.
- `MaxTXTBytes` (`1300`): RFC 6763 §6.2 single-packet mDNS TXT limit.
- `MaxInfoKeys` (`32`): cap on custom `Info` keys.
- All TXT values must be valid UTF-8 with no NUL bytes (required by Android's `NsdManager`).

Untrusted remote records received during browsing are parsed by `FromService` and `ParseTXT` without panicking or unbounded allocation: malformed player counts clamp to `0/0`, unknown transports fall back to the service type suffix, oversized or non-UTF-8 attributes are skipped, and extra `Info` entries are capped at `MaxInfoKeys`.

## Platform requirements and web targets

- **macOS and iOS (Bonjour)**: declare your service type in `nsgo.yaml` under `apple.info.NSBonjourServices` along with `NSLocalNetworkUsageDescription`. NSGo's `core.PermissionLocalNetwork` prompts the user ahead of time if desired.
- **Android (`NsdManager`)**: standalone NSGo builds declare `CHANGE_WIFI_MULTICAST_STATE` and acquire the Wi-Fi multicast lock automatically.
- **Linux**: requires the Avahi daemon (`avahi-daemon`); if unavailable, `AdvertiseWith` / `Browse` reports the error asynchronously.
- **Web (`js/wasm`)**: browsers cannot run DNS-SD. Both `lan.Advertise` and `lan.Browse` return `lan.ErrDiscoveryUnavailable` (which matches `core.ErrDiscoveryUnavailable` via `errors.Is`).

## Testing with NSGo's test driver

In headless tests, pass synthetic services through `nsgotest.LocalServices` to test discovery and UI flows without a live LAN:

```go
var t *testing.T
svc, err := (lan.Game{
	Name:     "Desk",
	Type:     "_mygame._udp",
	Version:  "1.0.0",
	Port:     7777,
	Players:  1,
	Capacity: 4,
}).LocalService()
if err != nil {
	return
}
svc.Host = "desk.local."

var games []lan.Game
nsgotest.Start(t, func(cx *core.Scope) core.Node {
	_, _ = lan.Browse(cx, "_mygame._udp", func(ev lan.Event) {
		if ev.Err == nil && !ev.Removed {
			games = append(games, ev.Game)
		}
	})
	return core.View{}
}, nsgotest.LocalServices(svc))
```

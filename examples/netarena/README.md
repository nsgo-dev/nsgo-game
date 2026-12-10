# NetArena

[中文文档](README.zh.md)

NetArena is an end-to-end multiplayer example wired with [`gameserver.Host`](../../docs/public/en/gameserver.md#a-host-that-runs-a-match-per-room) and [`netplay`](../../docs/public/en/netplay.md). Players join rooms, steer around a 640×400 arena with `WASD` or the arrow keys, and race to collect energy orbs while the server runs one independent fixed-step match per room at run time.

## Architecture

- **`arena/`** — pure-Go simulation (`World`), binary wire protocol (`MsgJoin`, `MsgInput`, `MsgWelcome`, `MsgSnapshot`), transport-agnostic `Client`, `LoopbackServerTransport`, and `Server` wired over `gameserver.Host`, `gameserver.Rooms`, `gameserver.Runner`, and `gameserver.Guard`. No NSGo dependency.
- **`cmd/server/`** — standalone dedicated server binary listening on WebSocket (`netplay.ListenWebSocket`) and/or UDP (`netplay.ListenUDPServer`), one `gameserver.Host` per transport, with optional `-metrics` (`/healthz`, `/readyz`, `/metrics`) and `-token-prefix` flags.
- **`cmd/loadtest/`** — headless network load-test bot runner built with [`pkg/online/gameserver/loadtest`](../../docs/public/en/gameserver.md#network-load-testing), accompanied by `loadtest.yaml`, `loadtest-udp.yaml`, and recorded 16-client WebSocket and UDP reports in `reports/`.
- **Root package (`.` / `main.go`)** — playable NSGo client (`gameloop.Loop`, `input.Actions`, `core.Canvas`, native HUD) that connects to a server via `-ws` or runs an embedded loopback `gameserver.Host` when `-ws` is omitted.

## Running locally

Play immediately with the embedded in-process loopback `Host`:

```sh
cd examples/netarena
go tool nsgo dev
```

Or start the dedicated server in one terminal and connect one or more clients in others:

```sh
# Terminal 1: dedicated server (WebSocket + UDP)
cd examples/netarena
go run ./cmd/server -ws :8443 -udp :8444

# Terminal 2 & 3: clients joining the same room
cd examples/netarena
go tool nsgo dev -- -ws ws://127.0.0.1:8443 -room alpha
```

Pass an empty `-room` (the default) to quick-join rooms of up to `-room-size` (default 4) players; additional players automatically open new rooms and start new matches at run time.

## Tests

```sh
cd examples/netarena
go tool nsgo test ./...
```

The suite covers:

- **Loopback integration** (`arena/integration_test.go`): two isolated rooms, authoritative movement and orb scoring, per-peer guard kick on oversized packets, and idle-timeout match shutdown.
- **Real WebSocket & UDP integration** (`arena/integration_native_test.go`): the full `gameserver.Host` stack over `netplay.ListenWebSocket`/`DialWebSocket` and `netplay.ListenUDPServer`/`DialUDP`.
- **16-client load test** (`TestLoad16ClientsAcross4RoomsOverWebSocket`): 16 concurrent clients across 4 rooms of 4 players each with movement sync, zero cross-room leaks, and clean match shutdown.
- **Headless client app test** (`client_app_test.go`): drives the NSGo client view with `nsgotest` against an embedded loopback `Host`.

# Co-op 2D template

A networked 2D co-op room for one to four players, built with [NSGo](https://github.com/nsgo-dev/nsgo) and [`github.com/nsgo-dev/nsgo-game`](https://github.com/nsgo-dev/nsgo-game). Only the theme and the rules are meant to be replaced.

- **Rules** (`coop.go`): `Server` keeps rooms by code and advances each one fixed tick at a time. Players move in an arena by the directions they hold (`SetInput`) and clear a shared objective by standing in it for `holdTicks` ticks. A player who drops keeps their seat and state for the grace period; a downed player (`Down`) is revived after `reviveTicks` ticks while a standing teammate is within `reviveRadius`, and gets up alone at their spawn point after `respawnTicks` ticks when no one stands. The tuning, the arena, its spawn points and the objective live in `coop.yaml`, a versioned file that refuses unknown fields and that `EncodeCoopConfig` writes back unchanged.
- **Server** (`session.go`): `SessionServer` runs the rules over `pkg/online/gameserver`'s `Host`: it opens rooms with short codes, seats players by code, runs one match per room at `tickRate`, sends every player their own `View` each tick, and reports joins, rejoins, drops, departures and expired sessions. The game's own rules act on players through `SessionServer.Rules()`.
- **Client** (`client.go`, `game.go`, `controls.touch.yaml`): the lobby creates a room or joins one by code, the room screen draws the arena from the player's own view and sends the arrow keys, WASD, a controller's D-pad or the on-screen touch D-pad (`controls.touch.yaml`), and the game joins the room an invite link's `room` parameter names on start. `Session` saves the server, room and resume token after every welcome, resumes them after a reload or restart, and reconnects on its own when the connection drops. Leave frees the seat at once; closing the game or reloading the page keeps it for the grace period, so the next start resumes it.
- **Wire** (`wire.go`): the binary messages between them, which a game extends with its own inputs and state.
- **Playtest baselines** (`playtest.yaml`, `playtest_test.go`): declares the `coop-runner` reference bot, a degraded copy (`dropRate: 0.5`) and an idle run (`stall` within `16s`) over the authoritative server, runnable with `go tool game playtest`.

Run the dedicated server and two clients:

```sh
go tool nsgo dev -- -serve :8443
go tool nsgo dev
go tool nsgo dev -- -room <code>
```

`-server ws://host:8443/coop` points a client at another server; on the web, an invite link's `server` parameter does. The same binary is the server when started with `-serve`, so a release build ships both.

The game's settings live in `game.yaml`, its project file. Edit the name and identifier there before shipping it, then write them into `nsgo.yaml` and check the project:

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game project sync
go run github.com/nsgo-dev/nsgo-game/cmd/game project check
```

Debug the game's Go code with [Delve](https://github.com/go-delve/delve) (`dlv` on `PATH`):

```sh
go tool nsgo dev -target native -debug
```

Attach from VS Code with the `Attach to game` configuration in `.vscode/launch.json`, replacing `40000` with the port in Delve's `API server listening at` line, or from GoLand with a **Go Remote** configuration at the same host and port.

Run the tests, which drive the room rules and two or more clients against an in-process server over WebSocket headlessly, with:

```sh
go tool nsgo test ./...
```

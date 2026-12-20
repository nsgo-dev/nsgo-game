# Versus 2D template

An online one-on-one 2D duel with rollback netcode, built with [NSGo](https://github.com/nsgo-dev/nsgo) and [`github.com/nsgo-dev/nsgo-game`](https://github.com/nsgo-dev/nsgo-game). The netcode is the subject: the fighters are deliberately slim, so replace the moves, the art and the rules and keep the pattern.

- **Simulation** (`sim.go`): `Match` holds the whole duel (both fighters, the round, the timer, health and hitstop) and implements `netplay.SimState`. Fighters move in integer subpixels; the frame data's float boxes are placed from those integers only by exact conversions, so `amd64`, `arm64` and `wasm` players compute the same state bit for bit. `Save` packs the integers, `framedata.World`'s state and both `fighting.Recognizer`s into one byte slice, `Load` restores it and `Checksum` hashes it. Keep every new piece of state in `Save` and `Load`, and never read a clock, a map's order or a random source in `Step`.
- **Fighters** (`data/`): `versus.yaml` holds the rounds, the timer, the stage and the netcode settings (input delay, maximum rollback, checksum interval and disconnect timeout) and the two fighters; `moves.yaml` is the move set both share (light, heavy, a throw with both buttons and a special from a quarter circle forward), and `<fighter>.frames.yaml` each fighter's frame data. Holding back blocks; throws beat a block.
- **Netcode** (`online.go`): `Online` runs one player's side of a room: it finds the opponent among the relay session's members, runs the ready check, and starts each match as a `netplay.RollbackSession` on its own router view with the lower ID as host. The game loop slows down while `SuggestedWait` says this player runs ahead, a stall shows a waiting banner naming the opponent, and an opponent who stays away past `disconnectTimeout` forfeits, which the winner tells the opponent so both agree; a player whose own relay connection drops sees the lost connection instead. A checksum mismatch ends the match with a desync screen in development builds and is logged with its tick and checksums in every build.
- **Relay** (`serve.go`): started with `-serve`, the same binary is the relay: `netplay.ListenWebSocket` with `netplay.NewRelay`, whose `Join` turns the room code a player connects with into their relay session and refuses a third player. The web build is a client only.
- **Game** (`game.go`, `draw.go`): the title screen starts a local match for two players on one device, which runs the same `Match` without a session, creates a room or joins one by its code, and the game joins the room an invite link's `room` parameter names on start. F3, a controller's Back button or the HUD's Netcode button shows the netcode panel: round trip, input delay, rollbacks, their deepest depth, mispredictions and desyncs, which the profiler's `net/` monitors also sample.

Run the relay and two clients:

```sh
go tool nsgo dev -- -serve :8443
go tool nsgo dev
go tool nsgo dev -- -room <code>
```

`-server ws://host:8443/versus` points a client at another relay; on the web, an invite link's `server` parameter does.

Player 1 moves with WASD and strikes with J (light) and K (heavy); player 2 uses the arrow keys, period and slash. Online, either side of the keyboard plays. Controllers use the D-pad or left stick, and the face buttons; touch shows a stick and two buttons for each player.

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

Run the tests, which play local matches by keyboard, controller and touch, check the simulation's determinism against a golden checksum trace, run two rollback sessions over a simulated network with latency, jitter and loss, and play an online match through an in-process relay over WebSocket, with:

```sh
go tool nsgo test ./...
```

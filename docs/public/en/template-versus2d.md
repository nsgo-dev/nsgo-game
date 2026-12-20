---
title: The versus2d template
description: An online duel with rollback netcode and room codes.
group: Starter Templates
order: 188
---

`versus2d` is an online one-on-one 2D duel with rollback netcode: a deterministic integer simulation, room codes and invite links over a relay that the game's own binary serves, a ready check and rematches, a netcode panel, and a local two-player mode on one device. The fighters are deliberately slim so the netcode stays the subject; [`fighting2d`](template-fighting2d.md) is the full local fighting game. Create a project from it with:

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template versus2d mygame
```

or with NSGo's own command, `nsgo init -template github.com/nsgo-dev/nsgo-game/template/versus2d -module example.com/mygame mygame`. [Templates](templates.md) lists the others.

## Running it

The game's binary is also its relay. Start the relay, then two clients:

```sh
go tool nsgo dev -- -serve :8443
go tool nsgo dev
go tool nsgo dev -- -room <code>
```

A client connects to `ws://127.0.0.1:8443/versus` unless `-server` names another relay. On the web, the page's address is the invite link: its `room` parameter names the room to join on start, and a `server` parameter, when present, the relay. In a browser `-serve` is refused, since a page cannot listen for connections. **Local versus** on the title screen plays without a network.

Player 1 moves with WASD and strikes with J (light) and K (heavy); player 2 uses the arrow keys, period and slash; online, either side of the keyboard plays. Controllers use the D-pad or left stick and the face buttons, and touch shows a stick and two buttons per player. Holding back blocks, both buttons together throw, which beats a block, and a quarter circle forward with a button is the special. F3, a controller's Back button or the Netcode button above the fight toggles the netcode panel.

## What it holds

- **Simulation.** `Match` in `sim.go` is the whole duel, both fighters, the round, the timer, health and hitstop, and implements `netplay.SimState`. Positions and velocities are integer subpixels (256 to a pixel); the frame data's `float32` boxes are placed from them only by exact conversions, so every CPU and `wasm` computes the same state. `Save` packs the integers, `framedata.World.Save`'s state and each `fighting.Recognizer.AppendState` into one byte slice, `Load` restores them, refusing a malformed snapshot, and `Checksum` hashes the same bytes. Once the match is over its state stops changing, so both players end on the same checksum. Inputs are a numpad direction and the held buttons packed into `InputFrame.Bits`, which the recognizers read with `Feed`.
- **Data.** `data/versus.yaml` holds the rounds, the timer, the intro and outro, the stage, gravity, friction, hitstop, chip damage, the netcode settings (`inputDelay`, `maxRollback`, `checksumInterval` and `disconnectTimeout`) and the two fighters' health, speeds and special motion. `ParseVersusConfig` refuses unknown fields and values the match cannot run with. `data/moves.yaml` is the move set both fighters share, and `data/<fighter>.frames.yaml` each one's frame data in the [framedata](framedata.md) format.
- **Netcode.** `Online` in `online.go` is one player's side of a room over any `netplay.Transport` whose peers are the room's members. It takes the first other member as the opponent and runs a ready check through a `netplay.Router`'s control messages; each match runs as a `netplay.RollbackSession` on its own router view, registered before the player says they are ready, with both players' IDs and the lower one as `Host`. `SuggestedWait` slows the game loop with `SetTimeScale`, `ErrRollbackStalled` shows a banner naming the opponent, and an opponent whose input stays missing past `disconnectTimeout` forfeits; the winner tells the opponent through a control message, so both sides agree on the result, and a player whose own connection to the relay drops is told so instead of winning. `OnDesync` logs the tick and both checksums and, in development builds, ends the match with a desync screen. A match is over once its last tick is confirmed by both players' inputs; a new opponent starts the match count over on a fresh router, in the lobby.
- **Relay.** `ListenRelay` in `serve.go` listens with `netplay.ListenWebSocket` and serves `netplay.NewRelay`, whose `Join` turns the room code a client connects with into its relay session and refuses a third player (`MaxSessionPeers: 2`) or a malformed code. `DialRelay` connects with `netplay.DialWebSocket` and wraps it in `netplay.NewRelayTransport`. A room exists while someone is in it, so creating one is joining a fresh random code.
- **Screens.** `game.go` has a title screen with **Local versus**, **Create room** and joining by code; a room screen with the code, the invite link and a button that copies it on the web, the opponent and the ready check; the fight with the round wins, the timer, a banner, a Leave button and the netcode panel (round trip from the relay transport's `LinkStats`, input delay, and rollbacks, their deepest depth, mispredictions and desyncs from `Stats`, which the profiler's `net/` monitors also sample); and a result screen with Rematch and Leave. `draw.go` draws the stage, each fighter from its hurtboxes and strikes from its active hitboxes, hit sparks and health bars.

## Validation

`random.CheckSteps` runs the simulation twice from one input script, and a golden checksum trace in `testdata/checksums.golden` must match on amd64, arm64 and WebAssembly, which CI checks. Rewinding with `Save` and `Load` and replaying reaches the same state, and malformed snapshots are refused. Over a `netplay.LoopbackHub` with latency, jitter, loss on its unreliable channels and duplicates, two `Online`s play a match: both roll back, neither desyncs, and both end on the state an offline run of the confirmed inputs reaches; another closes one player's transport mid-round, sees the session wait for that player and gives the other the win by forfeit after the timeout; another holds a player back until it hears it lost by forfeit; another plays a rematch. A relay on `127.0.0.1:0` serves two clients over real WebSocket connections that play scripted inputs to a knockout with identical final checksums, and refuses a third client and a malformed code; a client the relay drops mid-round reports the lost connection rather than a forfeit win. `nsgotest` playthroughs win local matches with the keyboard, a controller and touch, and drive the lobby: creating a room, readying, winning and a rematch against a second client, a new opponent after a match, joining by code, joining an invite link's room on start and reporting a full room. A gallery test reproduces the cover from `store/capture.yaml`. CI tests the generated project and builds it for Linux desktop and WebAssembly.

## What it does not hold yet

There is no matchmaking, ranked play, spectating, WebTransport or UDP relay, fighter select (player 1 is always the first fighter), sound, reconnecting to a match after a dropped connection, or a playtest profile. Screenshots of the room screen and the netcode panel come from a running build: the software rasterizer behind the gallery cover draws the canvas only.

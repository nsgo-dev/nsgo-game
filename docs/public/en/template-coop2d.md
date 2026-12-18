---
title: The coop2d template
description: An online co-op game with rooms and a server that decides.
group: Starter Templates
order: 189
---

`coop2d` is a networked 2D co-op room for one to four players: room codes and invite links, an authoritative fixed tick on a server, players moving in a shared arena with per-player views, a shared objective, rejoining after a dropped connection or a reload within a grace period, a teammate standing near a downed player to revive them, and a solo respawn when no teammate is standing. Create a project from it with:

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template coop2d mygame
```

or with NSGo's own command, `nsgo init -template github.com/nsgo-dev/nsgo-game/template/coop2d -module example.com/mygame mygame`. [Templates](templates.md) lists the others.

## Running it

The game's binary is also its dedicated server. Start the server, then two clients:

```sh
go tool nsgo dev -- -serve :8443
go tool nsgo dev
go tool nsgo dev -- -room <code>
```

Move with the arrow keys, WASD, a controller's D-pad or the on-screen touch D-pad. A client connects to `ws://127.0.0.1:8443/coop` unless `-server` names another server. On the web, the page's address is the invite link: its `room` parameter names the room to join on start, and a `server` parameter, when present, the server. In a browser `-serve` is refused, since a page cannot listen for connections.

## What it holds

- **Rules.** `Server` in `coop.go` keeps rooms by code and advances each one fixed tick at a time. `Join` refuses an unknown code, a full room and a player already in it. `Leave` keeps a dropped player's seat and state, a downed player staying downed, for `rejoinGrace`, and `Rejoin` gives them back within it; `Remove` frees a seat at once. When the grace period runs out, `Tick` removes the player and returns their ID, and closes a room no one is left in.
- **Arena.** A player joins at the lowest spawn point no one in the room has, and `SetInput` sets the directions they hold, which `Tick` moves them by at `moveSpeed`, as fast diagonally, within the arena; a downed or dropped player stays put, and a dropped one lets go of their input. A player the game's rules mark with `Down` is revived where they fell after `reviveTicks` consecutive ticks with a standing teammate within `reviveRadius`, waits while teammates stand but none is near, and gets up alone at their spawn point after `respawnTicks` ticks while no one stands. Every tick a standing player is inside the objective's circle charges it by one, and `holdTicks` of charge clear it for the room; the charge stays while no one holds it. Who stands where is decided once a tick, after moving, so the result does not depend on the order of the players.
- **Server.** `SessionServer` in `session.go` runs the rules over a [gameserver](gameserver.md) `Host` on any server transport; the dedicated server uses `netplay.ListenWebSocket` with `Auth.GracePeriod` set to `rejoinGrace`, so the transport keeps a dropped peer's ID exactly as long as the room keeps its seat. A client's request opens a private room, whose six-character code `gameserver.Rooms` draws, or seats it by code; the room's match starts with its first player and runs at `tickRate`, ticking the rules and sending each connected player a `View` with their own ID, the objective's charge and every player's state and position. A client's input message sets its player's directions. A player is known by their peer ID, which `PlayerID` turns into the rules' ID, and the game's rules act on players through `SessionServer.Rules()`.
- **Membership.** The server reports each change to a room's players through the function given to `NewSessionServer`: `joined`, `rejoined` within the grace period, `dropped` when a connection is lost, `left` when a player leaves on purpose, and `expired` when a dropped player's grace period runs out. The dedicated server logs them.
- **Client.** `SessionClient` in `client.go` asks for a seat and keeps the latest view over any `netplay.Transport`. `OpenSession` dials the server over WebSocket off the UI goroutine and never touches `core.Storage`, which may only be used on the UI goroutine: the screens load the saved `Resume` there and pass it in; `Session` saves the server, the room and the transport's resume token in `core.Storage` after every welcome, and after a reload or restart resumes them with `netplay.DialWebSocketResume`, keeping the player's ID and so their seat and state. A dropped connection is retried off the game's goroutine with `netplay.ReconnectSupervisor`, and the client asks for its seat again once it is back. When the game starts with no room in its launch, the screens open the saved session's room. The Leave button closes the session, which frees the seat at once and forgets the saved session, as a refused join does; closing the game or reloading the page only detaches it, so the server holds the seat for the grace period.
- **Screens and touch controls.** `game.go` has a lobby that creates a room or joins one by code, and a room screen with the room's code, its invite link on the web, the arena drawn from the player's own view (the objective with its charge, every player, the viewer ringed, and a ring of reach around each downed player), the objective's charge, every seat, and a Leave button. The screen reads the movement actions of `game.yaml`'s input map and binds `controls.touch.yaml`'s eight-way touch D-pad through `input.TouchControls`, hiding the touch controls on desktop until touched.
- **Tuning and playtest baselines in YAML.** `coop.yaml` holds the version, the tick rate, the room size, the grace period, the revive time and reach, the respawn time, the movement speed, the arena's size, its spawn points, one per seat and written `[x, y]`, and the objective's position, radius and hold time. `ParseCoopConfig` refuses an unknown field, a second document and an out-of-range value, and `EncodeCoopConfig` writes the file back byte for byte. `playtest.yaml` declares the `coop-runner` reference bot (reading only the player's `View`, never hidden server state), its `brief.yaml`-backed revive and clear-time goals, and the reference, degraded (`dropRate: 0.5`) and idle (`stall` within `16s`) baselines; run it with `go tool game playtest`.

## Validation

The template's headless tests cover the rules in process: room creation and joining, invite links, leave and rejoin within the grace period, expiry, spawn points and movement within the arena, revival only within reach, solo respawn at the spawn point, charging and clearing the objective, YAML validation for `coop.yaml`, `controls.touch.yaml` and `playtest.yaml`, and concurrent snapshots during the authoritative tick. They also run a `SessionServer` on a real WebSocket listener with two or more clients: joining one room by code with a view per player, refusing a full room and an unknown code, a reloaded client resuming its seat with its state from a stored token and then being revived by a teammate, a solo respawn seen through the client's view, a client reconnecting on its own after a cut connection and sending its input again, two players moving, clearing the objective and reviving within reach as both views show, expired and departed players freeing their seats, and a resumed session getting its seat back, with a welcome that makes it send its input again, even when its request is drained before its drop. Screen tests with `nsgotest` drive creating a room and leaving it, moving the player with held keys and with the on-screen touch D-pad, validating that `Root` joins the room an invite link's `room` parameter names on start (including overriding a saved session on the same server, with a negative check that fails a client ignoring `?room=`), and returning to the saved session's room on a restart. Playtest tests run `playtest.yaml`'s reference, degraded and idle baselines and check that repeated runs write byte-identical reports. CI runs the tests, verifies deterministic playtest reports, and builds the generated project for Linux desktop and WebAssembly.

## What it does not hold yet

The room has no hazards or enemies that down players, which the game's rules add with `Down`, and nothing after the objective is cleared. There is no UDP or WebTransport server, which `netplay` offers and the game can add next to the WebSocket one.

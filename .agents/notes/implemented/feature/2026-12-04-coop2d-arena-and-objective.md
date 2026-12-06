# Agent Note: Arena and shared objective in coop2d

Status: implemented

## Problem

After [Networked sessions in the coop2d template](2026-12-03-coop2d-networked-session.md), players in a `coop2d` room had no position: any standing teammate anywhere revived a downed player, and the room had nothing to do together. Issue #1959 asks for a revive by a teammate standing near the downed player, a shared objective and per-player views, with the tuning in the versioned `coop.yaml`. A template that leaves positions to the game also leaves it the parts that are easy to get wrong online: who moves players, how input reaches the server, and in which order movement, revives and the objective are decided in a tick.

## Decision

The server owns positions and moves players by the directions their clients hold.

- **Input.** `Input` is a bit set of four directions. A client sends `msgInput` (`[6, bits]`) only when its directions change and again whenever it is seated, on the reliable channel where the transport has one; the server stores the latest directions per player (`Server.SetInput`) and `Server.Leave` clears them, so a dropped player stops and a resumed client's next welcome makes it send them again. The server welcomes a peer again when it gives a resumed session its seat back on its own: the host can drain the client's request, and the input it sends once welcomed, before the drop that clears that input, and without that welcome the client would hold a key the server had let go of. Sending on change keeps a client far under the guard's 120 packets a second however fast the game steps, which a test that steps every 5 ms does.
- **Tick order.** `Server.Tick` expires players, then moves every connected, standing player by `moveSpeed / tickRate` (diagonals normalized, clamped to the arena), then takes one snapshot of standing positions, then advances downed players against that snapshot, then charges the objective from the same snapshot. A downed player with a standing teammate within `reviveRadius` progresses toward a revive in place; with teammates standing but none in reach, both counters reset and the player waits; with no one standing, the solo respawn runs and puts the player back at their spawn point. A player revived in a tick neither revives others nor charges the objective until the next tick, so the result does not depend on map order.
- **Spawns.** A joining player takes the lowest spawn index no player in the room holds, and keeps it while seated, so a respawn has a fixed place and a freed seat's spawn is reused. `coop.yaml` must list at least `maxPlayers` spawns, all inside the arena.
- **Objective.** One circle (`objective.at`, `radius`). Every tick with a standing, connected player inside adds one charge; `holdTicks` of charge clear it for good. The charge never decays. The room reports `Charge` and `Cleared`; what clearing does is the game's.
- **View.** `View` carries `Charge` and `Cleared` in its header and each player's position as two big-endian float32s; `decodeView` refuses unknown room flags and positions that are not finite. The rules keep float64; float32 is enough on the wire for an arena measured in hundreds of units.
- **Ranges.** `reviveRadius`, `moveSpeed`, the arena's size and the objective's radius must be positive and at most the largest float32, as positions travel as float32: an infinite speed would move a player to NaN, and a larger arena would put a player at a position the client refuses.
- **Storage off the UI goroutine.** `roomClient.open` dials off the UI goroutine, and `OpenSession` read the saved session there through `core.Storage`, whose reads are tracked and belong to the UI goroutine. The race was already on main, and the room screen's extra work in this change made it corrupt the reactive graph often enough to panic in CI (`subscribers.remove` index out of range). `open` now reads the saved session on the UI goroutine and hands `OpenSession` an `openedStore` holding that copy; the session's writes still happen on the UI goroutine from `Step` and `Close`.
- **Format.** `coop.yaml` stays at version 1, since a project's parser and file ship together. Points are written `[x, y]` (a flow sequence through `Point.MarshalYAML`), because yaml.v3 quotes a `y` key, which YAML 1.1 reads as a boolean, so a mapping form could not round-trip unquoted. `EncodeCoopConfig` uses a two-space indent to match the file.
- **Screen.** The room screen binds `left`, `right`, `up` and `down` from `game.yaml`'s input map (arrows, WASD, D-pad), sends them every step through `SessionClient.SetInput`, and draws the arena on a `core.Canvas` from the player's own view.

## Alternatives considered

- **Client-reported positions**: simpler server and instant local movement. Rejected because the server decides revives and the objective from positions, so a client could teleport into reach or into the objective; authority is the point of the template.
- **Input every step on the unreliable channel**: self-healing if a packet is lost. Rejected because the step rate is the client's, and stepping faster than the guard's packet limit disconnects the client; reliable, on-change input with a resend after every welcome covers loss across reconnects.
- **Keep reviving while any teammate stands, and use reach only to speed it up**: matches the earlier rule. Rejected because the issue asks for a teammate standing near the downed player; a far teammate now means waiting, and the solo respawn still covers a room with no one standing.
- **Bump `coop.yaml` to version 2**: signals the new fields. Rejected because nothing reads a `coop.yaml` but the project that ships it; the version changes when a project has to migrate a file it already has.

## Consequences

- A game made from `coop2d` has authoritative movement, revives that need a teammate nearby, and a shared objective, covered by rule tests, a network test with two clients and a screen test that holds a key.
- Movement waits a round trip: there is no client-side prediction or interpolation, which a faster game adds over the same `View`.
- Nothing in the template downs players or reacts to a cleared objective; those stay the game's rules. Touch controls, playtest baselines and launch-link validation are in [Playtest baselines, touch controls, and launch-link validation in coop2d](2026-12-06-coop2d-baselines-touch-and-launch-validation.md).
- `View` grew by eight bytes per player and three in its header; at four players a view is 85 bytes at 20 Hz.

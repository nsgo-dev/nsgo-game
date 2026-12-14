# Agent Note: Build Host room matches asynchronously off the routing goroutine

Status: implemented

## Problem

`Host.start` called `Host.NewMatch(room)` synchronously inside `Host.lifecycle()`, which runs on the same goroutine as `Host.drain()` in `Host.Run`. Any game performing non-trivial world loading or entity seeding in `NewMatch` stalled transport event draining and packet routing across every connected room, and bursts of newly started rooms serialized those stalls back to back (#3937).

## Decision

`Host` dispatches `NewMatch` onto an on-demand bounded worker pool (`max(4, runtime.GOMAXPROCS(0))` workers) fed by a queue guarded by `Host.mu`:

- `Host.start` records `attemptedEpoch` and enqueues a `matchBuild{id, room, epoch, gen}` without blocking `Host.lifecycle()`, so `Host.drain()` keeps delivering packets to running rooms and queuing packets in the building room's inbox.
- Workers exist only while queued builds are present; when the queue drains or shutdown begins, workers decrement `buildWorkers` and exit.
- `Host.mu` remains a strict leaf lock. Every `hostedRoom` read and write in `lifecycle`, `start`, `stop`, `stopIdle`, `stopAll`, and `hosted` holds `Host.mu`; `hosted` returns a shallow copy so callers never race with worker attachment.
- Before calling `NewMatch` and again after it returns, the worker validates the room under `room.mu` (`!closed && state == RoomRunning && epoch == req.epoch`) and the host state under `Host.mu` (`!buildClosing && runGen == req.gen`, matching `attemptedEpoch`, not `idleStopped`, `match == nil`). Consistent with [stale host match epochs](./2026-12-01-host-stale-epoch.md), `room.mu` stays held across `Runner.Start(match)`; if `Host` stopped or invalidated the entry while `Runner.Start` ran, both locks are released before calling the returned `stop()`.
- `IdleTimeout` tracking (`emptySince`) starts only once `hosted.match != nil`, preventing a short `IdleTimeout` from canceling a match before its async build finishes while still letting `Rooms.Tick` close empty rooms past `EmptyTimeout`.
- If a room ends and restarts a new epoch between two host ticks while an older match is attached, `lifecycle` stops the stale match before queuing the new epoch's build.
- Panics inside `NewMatch` are recovered on the build worker and routed through `Runner.reportBuildPanic` (`Runner.OnPanic`), preserving `StopMatch` isolation and `Crash` shutdown semantics.
- On shutdown (`ctx.Done()` or `Runner.Run` returning), `Host.beginStop` marks `buildClosing`, bumps `runGen`, and drops unstarted queued builds immediately; `Host.stopAll` then waits on `buildWg` for in-flight builds before returning so no builder goroutine outlives `Host.Run`.

This extends the host lifecycle loop introduced in [Host owns the server loop and one match per room](../feature/2026-11-30-server-host-1318.md).

## Alternatives considered

- **Document that `NewMatch` runs on the routing goroutine and must be cheap.** Zero runtime code change, but real games that build worlds or load room content on open still have to invent their own placeholder-match / async-handoff boilerplate to avoid server-wide routing freezes.
- **Spawn one unbounded goroutine per room start.** Simpler than a queue and worker count, but an opening burst of hundreds of rooms could allocate hundreds of worlds simultaneously and spike memory and CPU contention.
- **Serialize all `NewMatch` calls on a single background goroutine.** Removes the routing stall and preserves sequential `NewMatch` execution, but a burst of slow room builds still queues behind a single slow room and delays all other rooms opening in parallel.

## Consequences

- Packet routing, `Guard`, `OnEvent`, and already-running rooms continue without stalling while new rooms build matches, and burst openings parallelize across the bounded worker pool.
- `Host.NewMatch` may now be invoked concurrently for different rooms (and for a new epoch of the same room if an earlier build is still in flight), so implementations must be safe for concurrent calls; `docs/public/en/gameserver.md`, `docs/public/zh/gameserver.md`, and the `Host.NewMatch` doc comment state this contract explicitly.
- `Host.Run` waits for in-flight `NewMatch` calls to return before exiting; a caller that blocks `NewMatch` indefinitely will delay `Host.Run` shutdown just as an uninterruptible `Match.Update` delays `Runner.Run`.

## Verification

`go tool nsgo test ./pkg/online/gameserver -- -race -count=1` and `go tool nsgo check ./pkg/online/gameserver` pass, including `TestHostRoutesPacketsWhileSlowNewMatchBuilds`, `TestHostBoundsConcurrentMatchBuilders`, `TestHostDiscardsInFlightBuildWhenRoomCloses`, `TestHostDiscardsInFlightBuildWhenRoomEnds`, `TestHostShutdownWaitsForInFlightBuildAndSkipsQueuedBuilds`, `TestHostRecoversPanicInNewMatch`, and `TestHostRapidEpochChangeReplacesRunningMatch`.

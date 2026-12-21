# Agent Note: Separate pause holds from game pause state in gameloop and hostbridge

Status: implemented

## Problem

`hostbridge.Bridge.HoldPause` previously snapshotted `loop.Paused` into `wasPaused` when acquiring the first hold and called `loop.SetPaused(false)` on the last release whenever `!wasPaused`. Any `loop.SetPaused(true)` called by the game while a host or portal hold was active was overwritten on release, silently resuming gameplay under the game's own pause screen (#4555). Conversely, calling `loop.SetPaused(false)` while a hold was active could resume the loop while the host still expected it paused, and concurrent `HoldPause`/release calls could race on `loop.Paused`.

## Decision

`gameloop.Loop` owns the composition between the game's own pause state (`gamePaused`) and reference-counted external holds (`pauseHolds`), and exposes `Loop.HoldPause() (release func())`:

- **Effective pause state**: `Loop.Paused` is maintained as `gamePaused || pauseHolds > 0`.
  - `SetPaused(paused)` updates `gamePaused` and recomputes `Paused`. Calling `SetPaused(true)` during a hold survives the last hold's release; calling `SetPaused(false)` during a hold clears `gamePaused` while keeping `Paused == true` until the last hold releases.
  - `HoldPause()` snapshots `l.Paused` into `gamePaused` when `pauseHolds == 0` (preserving backward compatibility for direct `loop.Paused = true` / `loop.Paused = false` before the first hold), clears `gamePaused` if a direct `l.Paused = false` was written while a hold was already active, increments `pauseHolds`, sets `Paused = true`, and returns a `sync.Once`-guarded idempotent release function.
  - Releasing a hold decrements `pauseHolds` and recomputes `Paused = gamePaused || pauseHolds > 0`, invoking `syncPause` and `postSync` outside the lock.
  - `syncPause(onRuntime)` keeps `gamePaused` in sync with direct `Paused` writes when `pauseHolds == 0`, treats a direct `Paused = false` while `pauseHolds > 0` as clearing `gamePaused` while re-asserting `Paused = true` until holds release, and serializes `OnPause` delivery with a `pauseNotifying` iterative drain loop (cleared under `pauseMu` with a panic-safe `defer`) so concurrent or re-entrant transitions never race or fire out of order.
- **Value-copyable synchronization and runtime marshaling**: `gameloop.Loop` is a Stable struct that callers and templates construct and pass by value (`g.loop = gameloop.Loop{...}`), so embedding a `sync.Mutex` or `sync/atomic` field directly would violate `go vet`'s `copylocks` check. All accesses to `Paused`, `gamePaused`, `pauseHolds`, `lastPaused`, `pauseNotifying`, `wakeStep`, `pendingSteps`, and `activeRun` across `pkg/gameloop/loop.go` and `loop_webbridge.go` synchronize on a package-level `pauseMu` (matching `immersiveMu`), and `pauseMu` is always released before invoking `OnPause` or `loopRun` helpers. External calls (`SetPaused`, `HoldPause`, release) marshal `loopRun` and `core.Scope` updates (`awakeIdle`, `syncAwake`, `syncFrameRate`) onto `r.cx.Post` (guarding `if r.ended`) so NSGo scopes are never touched off-goroutine.
- **Hostbridge delegation and cleanup**: `hostbridge.Bridge.HoldPause` delegates directly to `b.loop.HoldPause()` (mirroring `Bridge.SuspendAudio` -> `sound.Mixer.Suspend`), removing `wasPaused` and `pauseHolds` from `Bridge`. `Attach` guards `EventPause`/`EventResume` and `EventMute`/`EventUnmute` with monotonic `pauseGen`/`muteGen` counters to prevent TOCTOU leaks if a resume/unmute or cleanup interleaves while acquiring a hold, and registers a `cx.Cleanup` hook that marks the bridge detached and releases any active `hostPause` or `hostMute` holds without touching caller-owned holds or the game's pause state. See also [Web host bridge contract](../../implemented/feature/2026-11-29-web-host-bridge.md).

## Alternatives considered

- **Track `SetPaused` via a callback or wrapper inside `hostbridge` only**: would avoid adding a method to `gameloop.Loop`, but `hostbridge` has no way to intercept direct `loop.SetPaused` calls without wrapping `loop.OnPause` (which a game can overwrite or leave nil) and could not prevent `loop.SetPaused(false)` from unpausing while a hold is active.
- **Embed a `sync.Mutex` inside `gameloop.Loop`**: would avoid a shared package-level mutex across independent loops, but breaks value-copying of `gameloop.Loop` in existing tests and templates and is an incompatible change on a Stable package.
- **Name the `Loop` method `Suspend()` to match `sound.Mixer.Suspend()`**: rejected because `Mixer.Suspend` has distinct semantics from `Mixer.SetPaused` (silencing pause-exempt groups too), whereas `Loop` has only one paused state; `HoldPause()` matches `hostbridge.Bridge.HoldPause()` directly.

## Consequences

- **Benefits**: Host pauses, portal ad breaks, `PauseOnLeave`, and game pause menus compose cleanly regardless of ordering; `Bridge.HoldPause` mirrors `Bridge.SuspendAudio` with no duplicated state; concurrent `HoldPause`/`SetPaused` calls are race-free under `-race`; disposing an attached scope releases active host holds.
- **Costs and known limits**: A direct struct-field write `loop.Paused = true` performed *while* a hold is already active cannot be distinguished from the hold's own `Paused == true` in Go; games that pause during a hold must call `loop.SetPaused(true)` (direct `Paused = true` before the first hold still works). `pauseMu` is package-wide, which is negligible because pause transitions are rare and callbacks run unlocked.

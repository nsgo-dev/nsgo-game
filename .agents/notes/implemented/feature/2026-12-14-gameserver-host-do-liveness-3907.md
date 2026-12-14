# Agent Note: Host work queue and loop liveness

Status: implemented

## Problem

[`Host`](2026-11-30-server-host-1318.md) exposed only `Run`, calling only `OnEvent` and `Route` during each drain. Games could neither serialize room mutations (such as moving a party from a hub room into a private dungeon) against `Host.leaveEveryRoom` nor detect a stalled `Host` loop from `/readyz` or `/metrics` without wrapping `Host.Transport` and piggybacking on `NextEvent` (#3907).

## Decision

### Serialized game callbacks on the Host goroutine

`Host` adds a bounded FIFO work queue guarded by its own leaf mutex `queueMu` (never held across callbacks or other locks) plus a buffered wake channel:

- `Host.Do(fn func()) error` enqueues `fn` without blocking, capped at `Host.QueueSize` (`DefaultHostQueueSize`, 1024 when zero or negative). It returns `ErrHostQueueFull` when full and `ErrHostStopped` for a nil receiver, nil callback, or stopped host. It accepts work before `Host.Run` starts so callers launching `go host.Run(ctx)` do not race startup, and wakes the `Run` select loop immediately.
- `Host.Call(ctx, fn func() error) error` runs `fn` in the same queue and waits for its result, host shutdown (`ErrHostStopped`), or `ctx` cancellation (`ctx.Err()`). An already-canceled context returns before enqueuing, and a callback whose context expires before execution is skipped.
- `Host.OnDrain func()` optionally runs once per drain after queued callbacks.
- Inside `Host.drain()`, execution strictly follows:
  1. `Transport.NextEvent` (`PeerLeft`/`PeerDropped` sweep `leaveEveryRoom` and reset `Guard`, then `OnEvent`).
  2. `Transport.Recv` (`Guard.Check`, where `GuardDisconnect` kicks the peer, sweeps `leaveEveryRoom`, and resets `Guard`, then `Route` and `Room.Deliver`).
  3. `Host.drainWork()` (up to 64 queued `Do`/`Call` callbacks per drain, re-signaling `wake` if more remain so bursts cannot starve transport draining or cancellation).
  4. `Host.OnDrain` (when set).
  5. `Rooms.Tick()`, followed by recording the drain heartbeat.
- On shutdown (`ctx.Done()` or `Runner.Run` returning), `Host.Run` clears its running flag and calls `stopQueue()` before waiting on `<-runErr`, so any match `Update` or `OnStop` blocked in `Host.Call` immediately unblocks with `ErrHostStopped` instead of deadlocking `Runner.Run`.

### Lock-free loop liveness and Health integration

- `Host` records `lastDrain` (`atomic.Pointer[time.Time]`, preserving monotonic clock readings and honoring `Host.Now`), `drains` (`atomic.Uint64`), and `running` (`atomic.Bool`).
- `Host.LastDrain() time.Time` returns the last completed drain timestamp (zero before the first drain), and `Host.Alive(maxAge time.Duration) bool` returns true only while `Host.Run` is active and `now - lastDrain <= maxAge` (defaulting to `max(DefaultHostLivenessTimeout, 3*Step)` where `DefaultHostLivenessTimeout` is 5s). Because liveness reads are lock-free and `queueMu` is a leaf lock, probes never block even while the Host goroutine is wedged.
- `Host.Run` automatically registers the host on `Runner.Health` when non-nil, exporting `nsgo_server_host_running`, `nsgo_server_host_drains_total`, `nsgo_server_host_last_drain_timestamp_seconds`, and `nsgo_server_host_queue_len` labeled by `Host.Name` (defaulting to `host_<index>`, deduplicated by `*Host` pointer and disambiguated if names collide).
- `WithHostReadiness(host, maxAge)` and `Health.AddHostReadiness(host, maxAge)` AND `host.Alive(maxAge)` into `/readyz` (returning `503` while not running or stalled past `maxAge`, keeping `/healthz` at `200`) and share the same deduplicated host metric registry. `HostCollector(name, host)` provides a standalone collector when `Runner.Health` is unused.

## Alternatives considered

- **Expose only `Host.OnDrain` without `Host.Do`/`Host.Call`**: rejected because every game would have to build its own bounded thread-safe queue, wake signal, and shutdown cancellation to schedule transfers from match goroutines. Providing both `Do`/`Call` (push-based scheduling) and `OnDrain` (zero-allocation per-drain hook) covers both patterns cleanly.
- **Drain queued `Do` callbacks before `Transport.NextEvent`/`Recv`**: rejected because a peer disconnecting in the same drain would not yet be swept by `leaveEveryRoom`, allowing a scheduled room transfer to re-add a disconnected peer as a ghost member.
- **Fail `/healthz` instead of `/readyz` on a stalled Host loop**: rejected because `servicehealth.Serve` keeps `/healthz` as process liveness (`200`) across all services while `/readyz` carries readiness checks, matching #3907's readiness probe requirement and `WithLoadReadiness`.
- **Auto-register a standalone `HostCollector` via `Health.AddCollector`**: rejected because two `Host` instances sharing one `Runner.Health` (e.g. WebSocket and UDP) would emit duplicate `# HELP`/`# TYPE` blocks; storing registered hosts in `Health.hosts` emits one valid sorted family per metric and deduplicates `Runner.Health` with `WithHostReadiness`.

## Consequences

- Game code can schedule cross-room transfers and membership mutations on the Host goroutine without wrapping `Host.Transport`, eliminating the ghost-member race with `leaveEveryRoom`.
- Readiness probes and Prometheus scrapes detect a stopped or wedged Host loop without blocking on any lock held by the Host goroutine.
- `Host.Call` still must not be called from the Host goroutine itself (`OnEvent`, `Route`, `OnDrain`, or a `Do`/`Call` callback), nor with an uncanceled context from a match callback while `Host.lifecycle()` is stopping that match; callers on those paths should use non-blocking `Host.Do`.

## Verification

- `pkg/online/gameserver/host_do_liveness_test.go` verifies under `-race` that `Host.Do` transfers cannot resurrect peers disconnected via `PeerLeft`, `PeerDropped`, or `GuardDisconnect` in the same drain, concurrent transfers + disconnects leave zero ghost members, FIFO/budget/capacity/re-entrancy/context cancellation behave as specified, shutdown unblocks pending and match `OnStop` `Host.Call` callers without deadlocking, and `LastDrain`/`Alive` detect stalled loops and clean stops.
- `pkg/online/gameserver/host_health_test.go` verifies `/readyz`, `/healthz`, `WithHostReadiness`, automatic deduplicated `Runner.Health` registration (single and multi-host), and `HostCollector` against strict Prometheus exposition parsing.

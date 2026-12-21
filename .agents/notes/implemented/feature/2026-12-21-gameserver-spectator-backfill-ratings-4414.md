# Agent Note: Read-only spectator slots, delayed broadcast and killcam streaming, matchmaker backfill, and Elo/Glicko-2 ratings

Status: implemented

## Problem

Dedicated servers and competitive matches built on `pkg/online/gameserver` and `pkg/online/netplay` missed three core live-ops capabilities (#4414):

1. `gameserver.Room` counted every joined peer against player `Capacity` and routed their packets through `Room.Deliver`, leaving no read-only spectator seats or input gate, and `netplay` had no bounded delayed snapshot ring buffer for anti-ghosting spectating (30–180 s delay) or bounded last-K-seconds killcam clip streaming.
2. `gameserver.Matchmaker` only formed fresh rooms via `Match()` and had no backfill queue to place waiting tickets into open seats of in-progress matches while enforcing skill windows, team size/balance caps, and `Query` attributes.
3. `gameserver` had no pure-Go Elo or Glicko-2 rating calculator to pair with `ResultsBackend`.

## Decision

### Read-only spectator slots (`pkg/online/gameserver/rooms.go`, `lobby.go`, `spectators.go`)

- `RoomOptions.SpectatorCapacity` configures read-only spectator seats independently of player `Capacity` (default `0`, disabling spectators unless opted in). `Capacity.MaxSpectators` optionally caps process-wide spectators without touching `Capacity.MaxMembers` or `Rooms.MemberCount()`.
- `Rooms.JoinSpectator`, `JoinSpectatorPassword`, and `JoinSpectatorCode` admit spectators into a separate `r.spectators` / `r.spectatorOrder` set and `rs.spectatorSeats` index (`Rooms.SpectatorRoomOf`), keeping `Rooms.RoomOf` zero-allocation and strictly scoped to active players so `Host.drain` never routes spectator packets into a room inbox.
- `Room.Deliver` explicitly rejects spectator packets with `ErrSpectatorReadOnly` and counts them in `Room.SpectatorDroppedPackets()` without allocating per-peer inbox queues. Spectators cannot ready up (`SetReady` returns `ErrNotInRoom`), cannot become host, and cannot start matches (`StartBy`/`SetSetting` return `ErrNotHost`).
- A peer can never hold both roles in the same room: active players calling `JoinSpectator` receive `ErrAlreadyMember`, while a spectator admitted via `Join` releases its spectator slot under the same `r.mu` lock.
- Unified `Rooms.Leave` / `LeaveWithReason`, `Rooms.LeaveSpectator`, `Rooms.Close`, and `Rooms.Tick` empty-room expiry all release spectators and decrement `Rooms.SpectatorCount()`, ensuring `Host.leaveEveryRoom` cleans up spectators automatically on disconnect or `GuardDisconnect` without firing `MatchHandler.Left` for spectators or keeping empty player rooms alive.

### Delayed anti-ghosting broadcast and killcam replay (`pkg/online/netplay/broadcaster.go`)

- `SnapshotBroadcaster` sits alongside `ServerWorld` (consuming authoritative state via `RecordWorld(w, tick)` or `Record(tick, entities)`) instead of mutating `ServerWorld.peers`, guaranteeing zero interference with live peer acks, `LastProcessedInputSeq`, or delta baselines.
- Snapshots are stored as immutable full-snapshot frames in a fixed-capacity ring buffer strictly bounded by both `MaxTicks` (or `BufferDuration`) and `MaxBytes` (default `16 MiB`). Pushing a frame evicts the oldest frames until both caps hold; a single snapshot larger than `MaxBytes` returns `ErrSnapshotTooLarge` so `BufferedBytes() <= MaxBytes` is an invariant.
- Delayed spectators (`AddSpectator`, `AddSpectatorWithDelay`, `AddSpectatorWithDelayTicks`) never receive any snapshot before `delayTicks` have elapsed since the epoch's first recorded tick (`tickDelta(head, first) < delayTicks`) and never receive frames newer than `headTick - delayTicks`. Late-joining spectators start at the latest buffered frame at or before `headTick - delayTicks` and advance in strictly ascending RFC 1982 tick order. If buffer pressure evicts frames past `cutoffTick`, `BroadcasterStats.SpectatorUnderruns` increments rather than leaking live state.
- Killcam playback (`CaptureKillcam`, `StartKillcam`, `StepKillcam`, `StepAllKillcams`, `StopKillcam`, `SetKillcamPaused`, `SetKillcamSpeed`, `SeekKillcam`) copies an immutable `KillcamClip` covering the trailing `Duration`/`Ticks` and restamps its ReplicationVersion 4 full/multi-part payloads with a dedicated non-live replay epoch (`nextKillcamEpoch`), so ring buffer eviction or live epoch changes never corrupt an active replay and a killcam `ClientWorld` parses frames natively without colliding with live tick ordering.

### Matchmaker backfill (`pkg/online/gameserver/backfill.go`, `matchmaking.go`)

- `Matchmaker.EnqueueBackfill` registers open-seat requests (`BackfillRequest`) for running matches alongside the existing ticket queue under `m.mu`, with `CancelBackfill`, `WaitingBackfill`, `BackfillLen`, and `ExpireBackfill`.
- `Matchmaker.MatchBackfill` runs oldest-request-first, enforcing: (1) mode/region equality, (2) mutual time-expanded skill window `min(windowAt(req.EnqueuedAt), windowAt(ticket.EnqueuedAt))`, (3) bidirectional `Query` (`Must`/`MustNot` filtering and `Should` score ranking) plus mutual compatibility across tickets placed in the same pass, and (4) whole-party placement respecting `OpenSeats` and `BackfillTeam` `TeamCapacity` (assigning largest/highest-rated parties to the team with fewest players, breaking ties by lowest aggregate rating).
- Matched tickets are atomically deleted from `m.queue` and open seats/team rosters are updated under `m.mu` before returning `[]BackfillAssignment`, preventing double-assignment across backfill passes or `Match()` and auto-removing completed requests when `RemainingSeats == 0`.

### Elo and Glicko-2 rating calculators (`pkg/online/gameserver/ratings.go`)

- Pure-Go Elo helpers (`EloExpectedScore`, `UpdateElo`, `UpdateEloSeries`, `UpdateEloTeams`, `UpdateEloMultiplayer`) validate finite inputs, `[0, 1]` scores, and non-negative K-factors (`ErrInvalidRating`) while preserving zero-sum totals.
- `UpdateGlicko2` implements Mark Glickman's 8-step Glicko-2 specification (`glicko2Scale = 173.7178`, Illinois root-finder using the 2022 `fC*fB <= 0` bracket rule with `MaxIterations` and bracket-expansion caps, inactive-period RD growth, optional `MinRD`/`MaxRD` clamps, and overflow/underflow guards).

## Alternatives considered

- **Embedding delayed spectator ring buffers and killcam state directly inside `ServerWorld`**: Keeps one struct for live and delayed replication, but couples heavy 30–180 s snapshot memory and replay session state onto every live `ServerWorld` (including games that never use spectators or killcams) and risks mutating per-peer ack/delta baselines. A standalone `SnapshotBroadcaster` keeps `ServerWorld` lean, isolates live peer state completely, and still produces wire-identical `ClientWorld`-compatible payloads.
- **Returning backfill assignments from `Matchmaker.Match()`**: Would either break `Match() []Matchup`'s public return type or silently drop queued tickets into in-progress rooms without telling the caller which `RoomID`/`BackfillID` received them. Providing `MatchBackfill() []BackfillAssignment` sharing `m.mu` and `m.queue` keeps `Match()` backwards-compatible while remaining atomic against double-assignment.
- **Routing spectators through `Rooms.RoomOf`**: Would keep a single peer-to-room index, but breaks `Host.drain` (which assumes `RoomOf` peers may deliver packets) and existing `RoomOf` tests asserting parity with `Room.Members()`. Maintaining a separate `spectatorSeats` index preserves zero-allocation `RoomOf` for players while still giving O(1) spectator room lookup via `SpectatorRoomOf`.

## Consequences

- **Benefits**: Competitive dedicated servers gain isolated read-only spectator slots, bounded anti-ghosting delayed broadcast and killcam clip streaming compatible with `ClientWorld` on native and `js/wasm` targets, team-balanced matchmaker backfill, and reference-accurate pure-Go Elo/Glicko-2 ratings with zero new dependencies.
- **Costs and behavior notes**: Because `ClientWorld` retires old epochs upon switching epochs, applications playing a killcam to an active player should either route killcam payloads to a dedicated replay `ClientWorld` (for example on a separate `Router` message kind) or call `ClientWorld.Reset()` when resuming live snapshots. `Rooms.Leave` now removes spectators as well as players (returning `true` for either), while `MatchHandler.Left` continues to fire only for player members.
- **Verification**: Covered by `pkg/online/gameserver/{spectators,backfill,ratings}_test.go` (including Mark Glickman's canonical Glicko-2 paper test vector, `Host` Guard cleanup, and `-race` concurrency tests) and `pkg/online/netplay/broadcaster_test.go` (including byte/tick cap invariants, anti-ghosting delay, tick wraparound, multi-part split snapshots, and live `ServerWorld` peer-state isolation), verified with `go tool nsgo test -race`, `GOOS=js GOARCH=wasm go build ./pkg/online/netplay/...`, and `staticcheck`.

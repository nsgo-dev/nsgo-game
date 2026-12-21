# Agent Note: Netplay per-peer replication budget

Status: implemented

## Problem

`ServerWorld.Step` (`pkg/online/netplay/replication.go`) sends every connected peer a snapshot on every tick with no rate limit (#1716). A peer that has not acknowledged yet gets the whole world each tick: 5000 entities with 16-byte props cost 11 MB/s at 60 Hz, which a mobile link drops, so the peer never acknowledges and keeps receiving full snapshots.

## Decision

`ServerWorld.SetPeerBudget(bytesPerSecond, ticksPerSecond)` gives each peer a token bucket in bytes:

- Each `Step` adds `bytesPerSecond/ticksPerSecond`, capped at one second's worth (`bytesPerSecond`). The tick rate is a parameter because `ServerWorld` does not know how often the game calls `Step`; 0 means 60.
- A snapshot (a delta, a full snapshot, or every part of a split full snapshot) is sent whole when the bucket covers its total size and held back otherwise. Parts are never sent alone, because `ClientWorld` discards an incomplete full snapshot, so a partial send spends budget for nothing.
- A snapshot larger than the bucket's cap is sent when the bucket is full and leaves the bucket negative. Without that, a world whose snapshot exceeds one second of budget could never reach a peer. The long-run rate stays at `bytesPerSecond`; only one snapshot's overshoot is allowed.
- A new peer starts with a full bucket so a joining player gets its first snapshot on the first `Step`.
- A held-back snapshot is not queued: the next admitted `Step` encodes the current world, and the delta-against-ack logic is unchanged, so no wire format or `ReplicationVersion` change is needed.
- `ReplicationStats.SnapshotsDeferred` and `BytesDeferred` count held-back snapshots once per tick they were held back.

## Alternatives considered

### Per-entity priority packing with per-entity baselines (the full #1716 proposal)

Strongest argument: it keeps bandwidth constant while near entities update more often than far ones, and spreads a joining peer's baseline over several ticks. Deferred: it needs per-entity acknowledgment tracking and a new delta message, that is a `ReplicationVersion` bump with its own design. The bucket here is the rate limit that packing will spend, so it stays when packing lands. A standalone `SelectBudget` priority helper (#2187) was dropped with this decision because nothing in `ServerWorld` could call it before per-entity baselines exist.

### Bucket capped at one second without debt

Strongest argument: no tick ever exceeds the per-tick share plus the stored second. Rejected: a snapshot larger than the cap would never be sent, starving the peer that most needs a baseline.

### Hard-coding 60 Hz

The first draft refilled by `bytesPerSecond/60`. Rejected: a server stepping at 30 Hz would get half its configured budget and one at 120 Hz double.

## Consequences

Under a tight budget every entity updates less often, not distant ones first; `SetPriority` from the issue's proposal is left to the per-entity follow-up, which is now implemented in [netplay priority scheduling, entity dormancy, 3D spatial interest, and compact worldsync wire encoding](2026-12-21-netplay-priority-dormancy-wire.md). Encoding still runs on ticks whose snapshot is then held back, so the budget saves bandwidth, not server CPU.

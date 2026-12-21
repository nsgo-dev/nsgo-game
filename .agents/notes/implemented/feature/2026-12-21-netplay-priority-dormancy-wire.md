# Agent Note: Netplay priority scheduling, entity dormancy, 3D spatial interest, and compact worldsync wire encoding

Status: implemented

## Problem

Replication bandwidth scaling and 3D ECS efficiency across `pkg/online/netplay`, `pkg/online/netplay/wire`, and `pkg/online/netplay/worldsync` had four bottlenecks:

1. `ServerWorld.SetPeerBudget` deferred an entire peer delta whenever `ps.budget < float64(size)`, starving high-priority nearby entities until the token bucket covered every dirty entity in the world.
2. `ServerWorld.recordSnapshot` cloned every live `EntityState` and delta encoders diffed every entity on every tick, with no dormancy state to skip idle or static world objects.
3. `GridInterest` indexed only 2D `EntityState.X/Y`, there was no 3D spatial interest provider with spherical distance or view-cone culling, and `WorldReplicator` left `EntityState.X/Y` at `0` while keeping transforms inside `Props`.
4. `worldsync` repeated full UTF-8 component name strings for every component of every entity on every snapshot, encoded `"quat"` layout fields as 8–16 bytes instead of 4–5-byte smallest-three quaternions, and byte-padded each quantized scalar instead of bit-packing across multi-scalar vectors via `wire.BitWriter`.

## Decision

Extend `netplay`, `netplay/wire`, and `netplay/worldsync` without bumping `ReplicationVersion` (which remains 4; see [netplay client prediction](2026-12-21-netplay-client-prediction-ecs.md)), building on [per-peer replication budget](2026-11-28-net-peer-budget.md), [per-peer interest management](2026-12-02-netplay-interest-management-1325.md), and [world replication](2026-12-02-netplay-world-replication-1444.md):

- **Priority-accumulator partial delta packing and `UpdateFrequency` (`pkg/online/netplay/scheduling.go`)**:
  - `ServerWorld` exposes `SetPriority`, `SetPriorityFunc`, `SetUpdateFrequency`, and `SetTickRate`.
  - Under `SetPeerBudget`, full snapshots remain whole-or-deferred, while deltas accumulate effective per-peer priority into `peerReplState.accum`, sort dirty candidates descending, and greedily pack up to `min(floor(ps.budget), w.maxSize)` with head-of-line reservation (so larger high-priority entities never starve behind small ones, and a single entity exceeding a full bucket is admitted once the bucket is full).
  - Because `ClientWorld` applies any subset delta on top of `baselineTick`, `ServerWorld` keeps per-peer baselines exact without changing wire v4 by storing `peerReplState.sentDeferred[tick]` only for entities whose updates or spawns were deferred on `tick` (pruned in lockstep with `w.historyOrder`).
  - `UpdateFrequency` throttles steady-state updates per peer via `peerReplState.entityLastStep` while allowing initial spawns, owner corrections, and dormancy flushes immediately.
  - `ReplicationStats` adds `PartialSnapshotsSent` and `EntitiesDeferred`, while `BytesDeferred` accounts for both deferred whole snapshots and deferred partial-delta entity bytes.
- **Zero-diff entity dormancy (`DormancyActive`, `DormancyDormant`, `DormancyFlush`)**:
  - `SetDormancy`, `SetDormant`, and `FlushDormancy` manage per-entity dormancy. When `w.dormantCount > 0`, `ServerWorld` maintains `w.activeIDs` so `recordSnapshot` clones only active/flushing entities and unfiltered delta encoding iterates only `w.activeIDs`, `w.recentDormant`, `w.despawnLog`, and `baseDeferred`.
  - Freezing captures `m.frozen` once; waking records a `dormantSpan` covering `[dormantStartTick, nextTick)` so peers with older acked ticks still diff cleanly against the frozen state. Late-joining full snapshots serve `m.frozen` for dormant entities.
  - `SetOwner`, `releasePeerOwnership`, and `SetEpoch` preserve scheduling and dormancy configuration instead of wiping entity metadata.
- **3D spatial interest and `WorldReplicator` transform extraction (`pkg/online/netplay/interest3d.go`, `pkg/online/netplay/worldsync/replicator.go`)**:
  - `GridInterest3D` implements `InterestProvider` with a uniform 3D cell grid (`CellSize`, `Radius`, auto-derived from `MaxDistance` when `Radius == 0`), spherical `MaxDistance`, forward view-cone `ConeHalfAngle` (zero disables cone filtering), 360-degree `CloseRadius`, custom 3D `Position` extractor, and zero steady-state allocations in `Prepare`/`Query`. Both `GridInterest` and `GridInterest3D` provide a `Priority` method compatible with `ServerWorld.SetPriorityFunc`.
  - `ReplicatorConfig.TransformExtractor` (and `SetTransformExtractor`) syncs ECS transforms into `EntityState.X/Y` (making 2D `GridInterest` work automatically) and caches 3D coordinates for O(1) zero-allocation `WorldReplicator.Position3D` / `EntityPosition` lookups. `WorldReplicator.Sync` skips dormant entities so ECS component encoding also costs zero CPU while dormant.
- **Compact wire encoding (`pkg/online/netplay/wire/quantize.go`, `pkg/online/netplay/worldsync/codec.go`)**:
  - `wire.QuantizeQuat` and `wire.DequantizeQuat` implement smallest-three unit quaternion compression into `2 + 3*bits` bits (`DefaultQuatBits = 10` -> 32 bits / 4 bytes; 12 bits -> 38 bits / 5 bytes) over `[-quatComponentBound, +quatComponentBound]` using `QuantizeFloat`/`DequantizeFloat` with zero allocations.
  - `worldsync` `"quat"` layout codecs use smallest-three compression (12-bit / 5-byte default when `Quant` is omitted, or `Quant.Bits` when in `1..20`), and quantized `f32`/`vec2`/`vec3` layout codecs bit-pack scalars contiguously via `wire.BitWriter`/`BitReader` with strict length and zero-padding (`Align`) validation.
  - `ReplicatorConfig.WireVersion = WireFormatV2` enables v2 Props framing (`'W', 0x02`) replacing UTF-8 component name strings with `uvarint` component ordinals (alphabetically sorted by name) verified up front via a 64-bit combined prefab-and-component `SchemaHash`. Both `WorldReplicator` and `WorldMirror` decode v1 (`0x01`) and v2 (`0x02`) frames seamlessly, checking header hashes before resolving ordinals so schema mismatches report `ErrPrefabTableMismatch`.

## Alternatives considered

- **Bump `ReplicationVersion` to 5 to add explicit per-entity ack bitmasks or a `Z` field on `EntityState`**: rejected because replication v4 deltas already preserve unmentioned entities from `baselineTick`, so per-peer `sentDeferred` overrides deliver exact partial deltas with zero wire-format breakage for Go and TypeScript v4 clients, and `GridInterest3D.Position` keeps 3D coordinates decoupled from the 2D `ComponentState` wire record.
- **Make `WireFormatV2` ordinal frames the unconditional default in `worldsync`**: rejected because existing v1 callers and tests may register asymmetric component subsets across temporary or legacy peers (relying on name matching and ignoring unknown names). Gating v2 emission behind `ReplicatorConfig.WireVersion = WireFormatV2` while decoding both v1 and v2 preserves full backwards compatibility and protects v2 peers with `SchemaHash` verification.
- **Use a cosine threshold `ConeCos` instead of `ConeHalfAngle` on `GridInterest3D`**: rejected because Go's zero value `0.0` equals `cos(90 deg)`, which would silently enable hemisphere culling whenever a caller supplies a view direction without intending cone filtering. `ConeHalfAngle == 0` unambiguously disables cone filtering.

## Consequences

- **Benefits**: under tight `SetPeerBudget`, high-priority nearby entities replicate continuously while low-priority entities throttle smoothly without full-snapshot starvation; dormant entities consume zero per-tick snapshot clone, diff, or ECS encode CPU; 3D `worldsync` worlds plug directly into `GridInterest3D` (distance + view cone) and 2D `GridInterest`; and v2 ordinal frames + bit-packed quantized vectors + 4–5-byte smallest-three quaternions substantially reduce per-entity wire size (for example, a 5-component quantized 3D entity packs into 48 bytes total in v2, and a 4-component named entity drops by >80 bytes per entity vs v1).
- **Costs**: when partial delta packing or `UpdateFrequency` defers entities, `ServerWorld` keeps per-peer `sentDeferred` maps for those ticks until evicted from `historyCap`, and peers with active scheduling bypass the shared broadcast delta cache. Enabling `WireFormatV2` requires server and client to register matching synced component sets so `SchemaHash` agrees.

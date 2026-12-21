# Agent Note: Netplay client-side prediction, smooth reconciliation, ECS harness, and Hermite extrapolation

Status: implemented

## Problem

`pkg/online/netplay` and `pkg/online/netplay/worldsync` previously had four gaps that prevented jitter-free server-authoritative action gameplay under real internet RTT and packet loss:

1. Replication v3 snapshot headers carried no per-peer `LastProcessedInputSeq`, forcing `ClientWorld.Predict` to synthesize local target ticks and prune inputs against snapshot `authTick`, which drifted out of phase under RTT and jitter.
2. `ClientWorld` reconciliation immediately overwrote `tr.state` with no visual correction offset, causing visible snaps on minor mispredictions.
3. `worldsync.WorldMirror` supported only passive mirroring and client-authoritative `OwnerClient` publish, with no server-authoritative input ring buffer, reconciliation, or visual smoothing for 2D or 3D ECS entities.
4. `ClientWorld.Interpolate` and `WorldMirror.Interpolate` hard-clamped at the latest snapshot (`at >= last.ext`), freezing remote entities during brief packet loss, and lacked velocity-aware cubic Hermite interpolation.

## Decision

We upgrade the replication wire protocol to version 4 and add four cohesive capabilities across `pkg/online/netplay`, `pkg/online/netplay/wire`, and `pkg/online/netplay/worldsync` (extending [netplay authority](../architecture/2026-11-29-net-authority-1443.md) and [netplay world replication](2026-12-02-netplay-world-replication-1444.md)):

- **Atomic per-peer `LastProcessedInputSeq` echo (replication v4)**: `SnapshotFull`, `SnapshotDelta`, and `SnapshotFullPart` each carry a `uvarint` (`uint32`) `lastInputSeq` immediately after the snapshot tick (or `baselineTick` / `total`). `ServerWorld.SetPeerInputSeq` advances each peer's sequence monotonically in RFC 1982 serial-number order and resets it on disconnect or `SetEpoch`. Unfiltered snapshots continue to reuse the shared full/delta cache whenever a peer's `lastInputSeq` is 0.
- **Explicit sequenced prediction ring buffer and visual smoothing**: `ClientWorld.PredictInput` and `worldsync.PredictInput` store sequenced commands in a bounded ring buffer (`DefaultMaxPendingInputs = 128`, oldest evicted on overflow), auto-assigning non-zero wrapping sequences (`0xFFFFFFFF -> 1`) when `seq == 0`. Reconciliation prunes inputs with `seq <= LastProcessedInputSeq` in serial-number order and replays all remaining commands on exact simulation state. When `ReconciliationConfig.SmoothingRate > 0`, visual deltas (`prevRender - reconciledSim`) within `MaxSmoothDistance` decay exponentially in `StepPredictionSmoothing(dt)`, keeping `PredictedState` (and `entities.World`) exact while `PredictedRenderState` remains visually continuous across consecutive reconciliations and snaps immediately on teleports exceeding `MaxSmoothDistance`.
- **2D and 3D ECS prediction harness**: `worldsync.WorldMirror` bypasses its `sameBytes` decode optimization on predicted entities during `Poll` so unchanged authoritative components (such as wall collisions) always reset simulation state before input replay, skips predicted entities during `Interpolate`, invalidates those cached bytes whenever a prediction ends (`ClearPrediction`, or `Poll` dropping it after ownership is lost) so the next decode restores authoritative values over replayed inputs, and supports reflection-free automatic Euclidean smoothing (`SmoothPredicted[T]`) for float scalars and 2D/3D/N-D float structs alongside custom `WithSmoothOps[T]`.
- **Cubic Hermite interpolation and bounded extrapolation with smooth convergence**: `ClientWorld.InterpolateHermite` uses `ComponentState.X/Y` and `VX/VY` with the effective tick rate (`ClientWorld.TickRate()`). `worldsync.WorldMirror.InterpolateHermite` (and `InterpolateHermite` layout/component mode) uses custom `WithHermite[T]` when provided or automatic centered Catmull-Rom cubic Hermite over buffered samples; components with a custom `WithLerp[T]` keep that blend instead, because per-field Catmull-Rom and linear dead-reckoning would break angle wrap or quaternion normalisation, and they hold the latest snapshot when extrapolating unless `WithExtrapolate[T]` is given. When `InterpolationConfig.MaxExtrapolationTicks > 0`, both `ClientWorld` and `WorldMirror` dead-reckon past `last.ext` up to that cap (with optional analytical exponential velocity damping) and blend smoothly back onto authoritative trajectories over `ConvergenceTicks` using a C1 smoothstep weight once snapshots resume.

## Wire contract

- `ReplicationVersion` is 4 (`highValue: 4` in `pkg/online/netplay/wire/replication.wire.yaml`).
- `SnapshotFull`: `header tick(uv) lastInputSeq(uv) count(uv) entity...`
- `SnapshotDelta`: `header tick(uv) baselineTick(uv) lastInputSeq(uv) despawnCount(uv) id(uv)... updateCount(uv) entity...`
- `SnapshotFullPart`: `header tick(uv) index(uv) total(uv) lastInputSeq(uv) count(uv) entity...`; parts of the same tick that disagree on `lastInputSeq` drop assembly.
- `ClientWorld.Predict` remains supported with legacy tick-based pruning for callers that do not use `PredictInput`.

## Alternatives considered

- **Send `LastProcessedInputSeq` in a separate packet without bumping `ReplicationVersion`**: avoids a protocol version bump, but under unreliable UDP delivery and reordering, an input acknowledgement packet can arrive for a different tick than the snapshot it corresponds to, causing false mispredictions or dropped inputs during reconciliation. Embedding `lastInputSeq` in the snapshot header makes world state and acknowledged input atomic.
- **Apply visual smoothing directly onto `entities.World` components**: eliminates a separate `PredictedRenderState[T]` lookup, but pollutes exact physics/gameplay state with visual decay offsets and causes compounding drift across subsequent predicted ticks. Keeping `entities.World` exact and serving smoothed values through `PredictedRenderState[T]` preserves deterministic simulation.
- **Estimate `ClientWorld` extrapolation velocity from finite differences when `VX`/`VY` are zero**: lets callers omit velocity fields, but falsely extrapolates entities that intentionally stopped (`VX == 0, VY == 0`) through walls. `ClientWorld` uses explicit `ComponentState.VX/VY`, while `worldsync` allows explicit `WithExtrapolate[T]` and falls back to sample finite differences for position-only ECS components without a custom `WithLerp[T]`.

## Consequences

- **Benefits**: deterministic zero-drift reconciliation under RTT, jitter, and packet loss; jitter-free visual error decay with teleport snapping; full 2D and 3D ECS prediction support; significantly lower interpolation error on curved trajectories via cubic Hermite; smooth bounded motion through brief packet-loss gaps.
- **Costs**: bumping `ReplicationVersion` from 3 to 4 breaks wire compatibility with v3 peers (reported cleanly via `ErrReplicationVersion`) and adds 1 byte per snapshot when `lastInputSeq == 0` (up to 5 bytes for large sequences). Peers with distinct non-zero `lastInputSeq` values encode their own snapshot headers instead of sharing one broadcast delta buffer.

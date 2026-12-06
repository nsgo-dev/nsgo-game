# Agent Note: Bounded netplay lag compensation

Status: implemented

## Problem

Server-authoritative action games need to test hitscan weapons and melee attacks against the recent world state a client actually rendered. Replication already exposes ticks, adaptive `RenderTick`, `Interpolate`, and transport `LinkStats`, but without server-side hit-volume history, client view-tick extraction, and bounded rewound physics queries, shots aimed at moving targets miss once latency rises above tens of milliseconds.

## Decision

`pkg/online/netplay/lagcomp` stays isolated from `pkg/online/netplay` so pure headless servers linking `netplay` do not pull in `pkg/physics` or `nsgo/core`. `pkg/online/netplay` adds pure-Go timing and link-inspection helpers: `ClientWorld.RenderView(renderTick)` decomposes the exact rendered tick and `[0, 1)` interpolation fraction matching `Interpolate` (including `uint32` wraparound and buffer clamping), `ClientWorld.InterpolationDelay()` exposes the adaptive delay in ticks, and `ServerWorld.PeerAckedTick` / `ServerWorld.PeerLinkStats` expose per-peer replication and transport metrics.

`lagcomp.LagCompensator` stores recent 2D (`physics.Shape`) and 3D (`physics3d.Shape`) hit volumes in a fixed-size wraparound-safe circular ring that reuses per-slot slice backing storage so steady-state `Record` performs zero heap allocations. Volumes are stably sorted by `EntityID` to support multi-hitbox entities deterministically and allow O(N) two-pointer matching across bracketing ticks.

`LagCompensationConfig` bounds rewind by ring capacity (`MaxTicks`) and optional wall-clock window (`MaxWindow` with `TickRate`, defaulting to `250ms` when `TickRate` is supplied alone). `SetPeerRewindFromLink` further caps each peer to `RTT + 4*RTTVar + interpDelay` (RFC 6298 variance margin, clamped to at least 1 tick and to the global window). `Rewind(peer, tick, alpha)` clamps out-of-range ticks, future requests, and non-finite/out-of-range alphas, reports `LagRewind{RequestedTick, RequestedAlpha, Tick, Alpha, Clamped}`, handles tick gaps accurately across bracketing snapshots, and returns a stack-allocated `RewindView`. `RewindView` and convenience methods on `LagCompensator` provide 2D and 3D raycast, shape cast, 3D sphere cast, overlap, and debug volume inspection (`Volumes2DInto` / `Volumes3DInto`), all excluding the acting entity and offering zero-allocation `*Into` variants. Shape interpolation lerps primitive geometry directly and slerps 3D orientations (`Box` OBB and `ConvexHull`) via `physics3d.Quat.Slerp`.

## Alternatives considered

A server-wide physics-world rewind was considered, but it would couple netplay to one simulation ownership model and make rollback of user-defined colliders impossible. Keeping only `EntityState` transforms was considered, but it cannot represent 2D polygons, capsules, or 3D oriented boxes and compounds. Putting `lagcomp` directly inside `pkg/online/netplay` was rejected because `pkg/physics` depends on `nsgo/core`, which would violate `internal/repocheck/headless_deps_test.go` for headless servers. Computing rewind time on the server solely from RTT instead of passing the client's `RenderView` tick and alpha was rejected because adaptive interpolation delay and jitter make RTT-only estimates drift from what the player actually saw.

## Consequences

The package compiles and runs on both native and `js/wasm` targets without breaking headless `netplay` dependencies. Reusing destination slices with `*Into` queries and calling `Record` in steady state achieves 0 B/op and 0 allocs/op for all primitive 2D and 3D shapes (measured at ~34 µs per 64-entity, 32-tick rewound raycast with full `alpha = 0.5` interpolation, well within a 50 µs budget). `physics.ShapeChain` and `physics3d.ShapeCompound` fall back to center translation and may allocate inside the physics packages, so strict zero-allocation hot paths should use primitive shapes or multiple primitive hit volumes per entity. `LagCompensator` remains application-owned and never mutates `ServerWorld` automatically.

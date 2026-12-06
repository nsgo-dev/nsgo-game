# Agent Note: Placement files as a pipeline of named point sets

Status: implemented

## Problem

`procgen.Placement` read `*.placement.yaml` files whose steps each ran one grid sampler over the area and spawned one prefab. A level designer could not scatter props with a minimum spacing, place them inside a drawn area, keep them away from a road or out of a village, thin them in patches, randomize their rotation and scale, or mix prefabs by weight, which issue #1729 asks for. The file has a version field and refuses unknown fields, and existing version 1 files must keep giving the same points.

## Decision

A placement step writes a point set named by its `id`. It has exactly one of `sampler` (`grid`, `poisson`, `shape`), which creates points, or `filter` (`density`, `distanceTo`, `subtract`), which keeps some points of the set named by `input`; `distanceTo` also reads the set named by `to`. Both names must be earlier steps, so the pipeline is acyclic by construction and runs in file order.

The schema stays at version 1 and grows additively: every old file parses and gives the same points, because the grid sampler still draws from `root.Fork(id)` exactly as before. The one rule that relaxes is that `prefab` is no longer required on every step: a step with neither `prefab` nor `spawn` only feeds later steps, and `Validate` requires at least one step that spawns, so a file that places nothing is still refused.

The fields stay flat on the step, as `spacing` and `count` already were, and `Validate` refuses a field that the step's sampler or filter does not read (the `kindReads` table in `pkg/procgen/placement.go`), so a misspelt intent such as `minDistance` on a grid step fails at load instead of being ignored. Transform (`rotation`, `scale`, `jitter`) and spawning (`prefab`, or a weighted `spawn` list) are fields of any step rather than steps of their own, because they never change which points a set holds.

### Randomness and determinism

- Each step forks one stream from `seed` by its `id`. Samplers draw from it directly; density, noise, transform and spawn each fork a child by purpose (`density`, `noise`, `transform`, `spawn`). `Fork` derives from the seed without consuming state, so adding a transform or a spawn list to a step never moves its points, and removing a branch of steps leaves the other steps' points unchanged (`TestPlacementPipelineStepsAreIndependent`).
- Every product that is added to something goes through `detmath.MulAdd64` or an explicit `float64(...)` conversion, so Go cannot fuse it into an FMA on arm64. Directions come from `random.Stream.OnCircle` and offsets from `InCircle`, which use no trigonometry. `testdata/village.points.txt` pins every point's float32 bits; it passed unchanged on darwin/amd64 and darwin/arm64 before merge, and CI runs it on both architectures.
- Every set is ordered by Y and then X (stable), and jitter re-sorts, so a filter's per-point draws happen in an order that does not depend on how the sampler produced the points.

### Semantics worth knowing

- `poisson` is Bridson's algorithm over `[0, width) × [0, height)` with 30 candidates per active point. `shape` throws darts over the shapes' bounding box, up to 30 per requested point, and returns fewer than `count` points when the shapes are full; it is not clipped to the area.
- `distanceTo` keeps a point when its nearest point in `to` is at least `minDistance` away and, with a `maxDistance`, at most that far (inclusive). With an empty `to` set, `minDistance` alone keeps every point and any `maxDistance` keeps none.
- Shapes are circles (edge inside) and polygons by the even-odd rule.
- `Points` runs `Validate` first and panics with its error, because a `Placement` built in code skips `ParsePlacement` and an invalid step such as a poisson sampler with no `minDistance` would otherwise add points until memory runs out. `Validate` also refuses spawn weights whose sum overflows, which `random.Stream.WeightedIndex` would panic on.

## Alternatives considered

- **One step kind per operation (`transform` and `spawn` steps beside samplers and filters)**: closest to the issue's list and to a node graph. Rejected because a transform or spawn never changes which points a set holds, so separate steps only add intermediate set names; fields on the step keep a typical file to one step per set.
- **Nested per-kind blocks (`poisson: {minDistance: 2}`)**: makes irrelevant fields impossible by construction. Rejected for this slice because the existing `grid` step already keeps `spacing` and `count` flat, and changing that would break every version 1 file; the `kindReads` check gives the same protection for flat fields.
- **`subtract` taking point sets as well as shapes**: the issue lists sets as exclusions. Rejected because removing points near another set is exactly `distanceTo` with `minDistance`; two spellings for one operation would diverge.
- **Bump the schema to version 2**: rejected because every change is additive and old files keep their points; a version bump would only force a migration.

## Consequences

- **Benefits**: designers and agents write readable pipelines that scatter, exclude, thin, randomize and mix prefabs in one diffable file, with bit-identical results on every machine, and every misplaced field is refused with its path and line.
- **Costs**: `Points` keeps every intermediate set in memory, and an area far larger than `minDistance` squared makes many points; there is no cap. `PlacementPoint` gained `Rotation` and `Scale`.
- **Follow-up (#1729)**: the `tiles` sampler and `attribute` filter landed in `2026-12-04-placement-tilemap-steps-1729.md`, and the `surface` and `path` samplers, `slope`/`height`/`densityMap` filters, `alignToNormal`, `mesh`/`tile` spawns, per-cell streaming, foliage bridge, `game placement run`, editor preview/rerun, and 2D/3D screenshots landed in `2026-12-06-placement-surface-path-scene-1729.md`.
- **Verification**: `pkg/procgen/placement_pipeline_test.go` (golden bits of the village fixture, Poisson spacing and coverage, shape containment, each filter's exact result on a lattice, transform and spawn not moving points, every validation error's field and line), the conformance round trip of `testdata/canonical/village.placement.yaml`, and the unchanged grid golden in `placement_test.go`.

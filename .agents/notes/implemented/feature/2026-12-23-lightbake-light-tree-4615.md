# Agent Note: Many-light sampling with a light tree in RenderCamera

Status: implemented

## Problem

`RenderCamera` evaluated every light in `rt.lights` at every shading point in `directLight`, tracing a shadow ray per light regardless of distance, orientation, or cone visibility. Scenes with dozens or hundreds of local lights (street lamps, interiors, signage) scaled linearly in light count per shading point (#4615).

## Decision

- **SAOH binary BVH over local lights** (`light_tree.go`): `buildLightTree` builds a flat binary BVH over active local lights (`LightPoint`, `LightSpot`, `LightArea`) with per-node AABB, orientation cone `(axis, thetaO, thetaE)`, total energy (`luminance(Color) * Intensity`), and bitwise-OR `lightMask`, using 12-bin Surface Area Orientation Heuristic (SAOH) splits with axis regularization `Kr` following Conty Estevez and Kulla (2018). Collinear 1D light arrays add a small linear term to the spatial measure so street-lamp rows stay balanced instead of degenerating into chains.
- **Distant lights and emissive triangles stay outside the tree**: `LightDirectional` indices are stored in `lightTree.distant` and evaluated directly, and `rt.emissives` keeps its existing O(1) power-weighted CDF sampler and `emissiveHitPdf`.
- **Small-count bypass for byte-identical legacy renders**: when the active local light count is at or below `lightTreeThreshold` (8), `buildLightTree` returns `nil` and `directLight` executes its original exhaustive loop untouched, so small scenes (including 1-light scenes) remain byte-identical.
- **Exact MIS parity via shared context and parent links**: `cameraRadiance` records `lightTreeContext` (`pos`, `n`, `hasNormal`, `layer`) before each `directLight` call that can spawn a continuation ray (`bsdfPdf > 0`) and passes that same context to `areaLightsAlong`, `shapedLightsAlong`, `lightsPast`, `emittersAlong`, and `exhaustedEmitters`. `lightTree.sample` (top-down with single-draw float64 hierarchical rescaling) and `lightTree.pdf` (bottom-up via `lightToLeaf` and `parent` links) share `childProb` and `nodeImportance`, keeping sampled `pmf` and BSDF-hit `pdf` exact.
- **Mask-aware and normal-safe importance**: subtrees whose OR-ed `lightMask` misses `ctx.layer` receive importance 0 without biasing remaining lights or dividing by zero; wrapped/thin subsurface lobes disable normal culling (`hasNormal = false`) and normal-mapped microsurfaces cull against the face normal `fn`.
- **Deterministic per-sample RNG**: `setLightTree` uses a fixed high `sampleSet` ID (`1 << 30`) so existing `CameraSamplerSobol` sets (`setPixel..setLight`) keep their exact values.

## Alternatives considered

- **Adaptive tree splitting (evaluating multiple lights per shading point by splitting variance)**: lowers single-sample variance when many lights are equally important, at the cost of variable-length traversal, extra shadow rays, and a more complex MIS PDF that must mirror the split threshold. Rejected for now because single-light stochastic traversal already cuts 256-light cost by an order of magnitude with a simple O(log N) exact PDF.
- **Putting emissive triangles into the same light tree**: would unify area lights and emissive meshes, but `rt.emissives` is already O(1) per shading point and interacts with per-object ray visibility (`seenEmitters` / `strayEmitters`). Kept separate to avoid entangling ray-visibility MIS.
- **Power-weighted CDF without spatial/orientation hierarchy**: O(log N) to sample and simple to implement, but ignores distance, surface normal, spot cones, and light masks, causing high variance in spatially spread scenes.

## Consequences

- Scenes with many local lights (e.g. 256 point lights) render several times faster at equal spp while converging to the same mean as the exhaustive loop, and remain bit-identical across `Workers` and repeated runs with the same `Seed`.
- Scenes with 8 or fewer local lights incur zero runtime overhead and render byte-identically to before.
- `light_tree_internal_test.go` verifies cone union/measure, BVH invariants (including 1D collinear balance), PMF sum and MIS PDF parity, light-mask isolation, 256-light unbiasedness and speedup, glossy area+sphere MIS unbiasedness, small-count byte-identity, and multi-worker determinism.

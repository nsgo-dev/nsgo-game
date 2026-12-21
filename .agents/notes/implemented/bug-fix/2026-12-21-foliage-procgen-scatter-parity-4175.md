# Agent Note: Make procgen's foliage conversion place what world3d.Scatter places, with explicit-zero limits

Status: implemented

## Problem

`foliage.v1` layers reach the player through `world3d.Scatter` (the scene renderer calls it per layer), while tools preview and count them through `procgen.PlacementFromFoliage` (#4175). The two disagreed. The conversion seeded the whole placement from `doc.Layers[0].Seed`, so no other layer's `seed` mattered, and its `surface` sampler drew positions from `random.Stream` forks on a world-aligned 16-unit grid while `Scatter` draws them from a per-chunk SplitMix64 stream on a grid anchored at the heightmap's minimum corner, so even a single layer placed different instances. The limits also meant different things: `world3d` read `maxSlopeDeg: 0` as "any slope" and `minHeight: 0` with `maxHeight: 0` as "no height limit" (the runtime `FoliageLayer` used `float32` with 0 as a sentinel), while procgen read the height pointers as real bounds. "Only flat ground" and "only below the waterline" are ordinary foliage rules, and Kiln (nsgo-dev/headless-kiln#2622) had to refuse ranges ending at 0 to stay out of the ambiguity.

## Decision

- Slope and height limits are pointers end to end. `FoliageLayerDoc.MinSlopeDeg` and `MaxSlopeDeg` become `*float32` like the height limits, and `FoliageLayer.MinSlopeDeg`, `MaxSlopeDeg`, `MinHeight` and `MaxHeight` are `*float32`. nil leaves that end open (slope 0 or 90, height unbounded) and an explicit 0 is a bound. `ToLayer` and `FoliageLayerToDoc` copy the pointers, so the `-math.MaxFloat32` sentinels are gone. The version stays 1: `EncodeFoliage` never wrote a zero slope (the old fields were `omitempty` floats), so only a hand-written explicit `maxSlopeDeg: 0` or `minHeight: 0` with `maxHeight: 0` changes meaning, and those are the cases the issue calls wrong.
- `world3d` draws a layer's candidates in one place. `foliageGrid` holds the chunk grid and `drawChunk` draws a chunk's candidates (position, density sample, yaw, scale, in that order) and applies the density map and the on-terrain check. `Scatter` adds the height and slope limits and builds transforms on top, and the new `world3d.FoliageCandidates(hm, layer, clip)` returns the same candidates for chunks overlapping a clip rectangle (one chunk of margin each side for rounding).
- Procgen reproduces a foliage layer through a new `foliageSeed` field on `surface` steps. With it, `sampleFoliageSurface` takes the step's density or spacing, `scale` range and `densityMap`, calls `FoliageCandidates`, keeps each candidate's yaw (in degrees) and scale, and `transform` does not redraw the scale. Validation refuses `foliageSeed` off `surface`, with `minDistance`, or with `rotation`, and refuses `densityMap` on a `surface` step without it. `PlacementFromFoliage` gives each layer's surface step `foliageSeed: <layer seed>`, its scale range and its density map (named after the layer), keeps `slope` and `height` filters only for the ends the layer sets, and no longer emits a `density` filter or sets the placement seed.
- The candidate path avoids fused multiply-add so procgen's bit-identical promise still holds: grid corners, chunk origins, positions, scales and the expected count are rounded with explicit conversions, and `DensityMap.Sample` rounds each product before its add. `Scatter`'s slope tolerance drops from 1e-5 to procgen's 1e-6 on `normal.Y`, so both keep the same ground for `maxSlopeDeg: 0`.

## Alternatives considered

- **Only seed each procgen layer from its own seed, as the issue proposed**: the smallest change, but the two paths use different random streams and chunk grids, so per-layer seeds alone still place different instances; the acceptance asks for the same instance sets.
- **Port `Scatter`'s SplitMix64 grid into procgen's ordinary `surface` sampler**: one sampler, but every existing placement's surface points would move and the pinned `hillside.points.txt` golden would change; `foliageSeed` keeps existing files stable and states the foliage semantics where they apply.
- **Have procgen call `world3d.Scatter` and read the transforms back**: no new world3d API, but `FoliageField` hides its transforms, the slope and height limits would bypass procgen's filter steps, and per-cell runs would scatter the whole terrain for every cell.
- **Bump `foliage.v1` to v2 for the zero meaning**: keeps old hand-written zeros as they were, but the encoder never wrote them, Kiln refuses them, and a version bump would make every tool and file migrate for two edge values.
- **Keep the runtime `FoliageLayer` on `float32` with `±MaxFloat32` sentinels**: no API break, but a layer built in code still could not say "max height 0" without knowing the sentinel trick, and the 0/0 case stayed ambiguous; `world3d` is Experimental.

## Consequences

- **Benefits**: for any `foliage.v1` file, `PlacementFromFoliage(doc).Points` gives each layer the X and Z `Scatter` gives it, with matching rotation and scale, and per-cell runs reproduce the full run. `maxHeight: 0`, `minHeight: 0` with `maxHeight: 0`, and `maxSlopeDeg: 0` are bounds in both paths, and an omitted limit is open in both.
- **Costs and known limits**: code that set the runtime limits as plain floats must use pointers. Heights are still sampled in float64 by procgen and float32 by `world3d`, so a point lying exactly on a slope or height bound could still fall on different sides, and an aligned layer's orientation is a blended normal in procgen and a slerped quaternion in `world3d`. `Scatter` on arm64 can move a position by one float32 ulp now that its products are no longer fused.

## Verification

- `pkg/procgen/placement_foliage_test.go`: `TestPlacementFromFoliageMatchesScatter` compares three layers with different seeds (one `maxHeight: 0`, one `maxSlopeDeg: 0` with a density map, one unconstrained and aligned) point by point against `ScatterAll`, and fails with the old first-layer seeding; `TestPlacementFromFoliageCellsMatchFullRun` checks per-cell runs.
- `pkg/world3d/foliage_limits_test.go`: explicit-zero height and slope limits keep exactly the matching subset of the unconstrained scatter, survive `FoliageLayerToDoc` and `EncodeFoliage`, and `FoliageCandidates` matches `Scatter` with and without a clip.

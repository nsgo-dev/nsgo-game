# Agent Note: Placement runs are seamless across cells, load density maps from files, and tilt and offset points

Status: implemented

## Problem

Kiln writes scatter rules as `*.placement.yaml` files that a game re-runs per streamed cell through `sceneformat.RunPlacementForCell` (#4209). Four gaps showed up. A cell redid Bridson's Poisson sampling inside its own rectangle and a `distanceTo` filter saw only the cell's points, so `minDistance` and layer clearance broke at cell borders and the result changed with the cell size. Per-point randomness came from a stream forked by the cell, so rotations, scales and density rolls also differed between a cell run and a whole-area run, and point IDs (`trees-3` versus `trees@1,2-3`) never matched. A density filter's `densityMap` was only looked up in maps the game passed in. A point carried a single yaw and the scene runner stood every instance on the terrain, so tilt and sink could not be expressed.

## Decision

- **Seamless steps.** `planPlacement` (`pkg/procgen/placement_seamless.go`) marks a step seamless when its sampler is `grid`, `poisson`, `tiles`, `surface` or `path` without a `count`, or when it is a filter whose input is seamless. A seamless sampler gives every point a key naming its world anchor: the lattice or tile cell, a world-aligned poisson tile or 16-unit surface chunk plus an index, or a path sample index. The point's ID is `step@key` in every run, and its rotation, scale, jitter, tilt, height offset, density roll and weighted spawn come from the purpose's stream forked by the key (`pointDraws`), so a point's values do not depend on which run produced it.
- **World-anchored Poisson tiling.** `poissonTiler` covers the plane with square tiles of side `4 × minDistance` anchored at the origin. A tile is filled after its lower-phase neighbours, the phase being the parity of its two coordinates. It keeps clear of their points and grows Bridson's active list from the ones near its border. Same-phase tiles are a whole tile apart, so they never interact, and a tile depends on tiles at most three away. Tiles are memoised per run. Poisson steps and `surface` steps with `minDistance` use it, the latter clipped to the heightmap footprint, so a point exists or not independent of the area asked for.
- **Halo.** Walking the steps backward, each step's margin is what its readers need: a filter needs its input right as far out as its own points plus its own jitter, and `distanceTo` needs its `to` set a further `max(minDistance, maxDistance)`. In a cell run a seamless sampler samples the cell grown by its margin, and spawning seamless steps output only points inside the cell.
- **Points is a window.** `Points` evaluates grid and poisson roots over the area grown by the same margins and crops the seamless steps rooted in them to the area, so the union of `PointsForCell` over cells tiling the area equals `Points` point for point. Other roots (tiles, surface, path) already cover their own domain.
- **Steps that are not seamless keep their behaviour.** `shape` steps and steps with a `count` choose among their own candidates, so they still sample per run, draw from a stream forked by the cell and keep index IDs, as do filters reading them. The density filter's noise field is now always seeded from the step's ID stream, which removes a per-cell noise seam for them too.
- **Tilt and height offset.** `PlacementStep.Tilt` (`[min, max]` degrees in `[0, 180]`) and `HeightOffset` (`[min, max]` world units) are transform fields on any step. They are drawn from their own `tilt` and `heightOffset` child streams, so adding them never shifts existing draws. `PlacementPoint` gains `Tilt`, `TiltAxis` and `HeightOffset`. `Euler3D` composes align-to-normal × tilt about the horizontal axis × yaw with an FMA-free `quatMul`, so tilt is relative to the aligned up vector. `sceneformat.PlacementPointToObject` places 3D objects at `Height + HeightOffset`.
- **Density maps from files.** `sceneformat.ResolvePlacementDensityMaps` loads every `densityMap` name that neither `PlacementInput.DensityMaps` nor `Heightmap.FoliageDensity` holds as a grayscale PNG from `opts.FS`, relative to the directory of `opts.Source`. `ApplyPlacement`, `RunPlacementForCell` and the editor preview call it. It copies the map instead of mutating the caller's, and a game can call it once and pass the result to every cell to avoid reloading.

## Alternatives considered

- **A per-cell seed plus a halo of neighbouring cells' points**, the issue's second option: it ties the pattern to the streaming cell size, so changing the partition moves every point, and a neighbour's own result depends on its neighbours without bound. The world-anchored tiling makes the pattern independent of the cell grid and bounds the dependency to three tiles.
- **Opt-in seamless mode behind a placement field**: it would leave the default per-cell runs wrong, which is the reported bug, and leave two behaviours to maintain. `pkg/procgen` is Experimental, so the change is recorded as breaking instead.
- **Making `count` steps seamless**: keeping exactly `count` points is a global choice over the run's candidates and has no per-cell equivalent without the whole world.
- **Storing a full quaternion on `PlacementPoint`**: `Tilt` and `TiltAxis` stay readable in tests and tools, and `Euler3D` already owns the conversion the scene format needs.

## Consequences

- Existing placement files place different poisson points, and seamless steps get new IDs and per-point transforms. The `village`, `hillside` and `meadow` goldens were regenerated. Near the edge of a `Points` area, poisson points just outside the area now constrain points inside it, as a neighbouring cell would.
- A cell run computes the tiles up to three rings outside the cell plus the halo, so it does a few times the work of the cell alone; tiles are memoised within the run only.
- `RunPlacementForCell` reloads file density maps on each call unless the game resolves them once.

## Verification

- `go tool nsgo test ./pkg/procgen/ ./pkg/sceneformat/`: `TestPlacementCellsMatchWholeArea` runs two poisson samplers, `distanceTo` with `minDistance` and `maxDistance`, a noisy density filter with every transform and a jittered grid over 2×2, 4×4 and 5×5 cells and the whole 40×40 area, and requires identical point sets and IDs plus rock spacing and clearance. `TestPlacementPoissonSeamlessAcrossBorders` and `TestPlacementSurfacePoissonCellsMatchWhole` cover spacing across borders and surface `minDistance`. `TestPlacementTiltAndHeightOffset` and `TestPlacementTiltRelativeToAlignedNormal` check up-axis angles from `Euler3D`. `TestRunPlacementForCellLoadsDensityMapsBesideThePlacement` checks file loading, override, the missing-file error and object heights.
- `go tool nsgo test -run Placement ./pkg/editor/ ./internal/gamecli/` and `go tool nsgo check`.

### Added

- `anim3d`: `SolveSplineIK` lays a chain of joints of any length along an arc-length curve, keeping every bone's length, continuing along the tangent past the ends of an open curve and wrapping on a closed one (#3262).
- `cutscene`: a `kind: splineik` timeline track lays a `chain` of 3D scene objects along a `Path3D` clip `path` and slides it from `distance` to `toDistance`, with `easeIn`/`easeOut` blending; `NewTimelinePlayer` and `game check` refuse missing or unparented chain objects, non-uniformly scaled joints and paths that are not `Path3D` objects, and `tooling/refs` lists the chain IDs (#3262).

### Added

- `game/math2d`: add `Skew`, `TRSSkew`, and skew-preserving `Affine.Decompose` for exact 2D shear transforms (#4324).
- `game/sprite`, `game/scene`, `game/entities`, `game/sceneformat`: add `SkewX`/`SkewY` 2D skew fields across `Sprite`, `Transform2D`, `WorldTransform2D`, `ObjectDoc`, and `ObjectOverride` with full rendering, bounds, hit-testing, and YAML support (#4324).

### Changed

- `game/entities`: `Hierarchy2D.SetParent` and `Detach` with `keepWorld: true` now preserve sheared relative transforms via `SkewX`/`SkewY` instead of returning `ErrNotDecomposable` (#4324).
- `game/sceneformat`: lift the sheared-sprite validation and build restriction so rotated sprites, skeletal rigs, tiling sprites, and vector graphics under non-uniformly scaled parents validate, build, instantiate, render, hit-test, and sync cleanly (#4324).

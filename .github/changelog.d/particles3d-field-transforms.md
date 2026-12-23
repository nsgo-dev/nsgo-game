### Added

- `game/particles`: a vector-field `Attractor3D` takes `tightness`, which pulls particle velocity toward the field velocity instead of accelerating, so `tightness: 1` locks particles to the field in one step (#4235).
- `game/particles`: an `sdf` `Collider3D` takes `position`, `rotation` and a uniform `scale` that place its grid or function in the world, so a baked mesh SDF follows its object (#4235).
- `game/particles`: `vectorField` and `sdf` grids can name a headerless little-endian `float32` or `float16` binary `file` from the project root instead of listing samples inline; `LoadConfig3DFS`, `LoadConfig3DFile`, scenes, cutscenes, effects and cues load it, the asset check reports a missing or malformed one, and `LoadFieldFiles3D`, `VectorField3D.MarshalBinary` and `SDFGrid3D.MarshalBinary` read and write it (#4235).

### Fixed

- `game/particles`: a rotated vector-field `Attractor3D` without a `size` samples its field in its own frame, and `VectorFieldFn` gets the same rotated sample position and has its result rotated, so its vectors match the cell under the particle (#4235).

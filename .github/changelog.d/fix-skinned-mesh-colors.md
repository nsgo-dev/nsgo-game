### Fixed

- `render3d`: `SubdivideSkinned` keeps a skinned mesh's `Colors`, `LinearColors` and `UV2s`, interpolated per corner as `Mesh.Subdivide` does, and regenerates its `Tangents`, instead of dropping them (#3648).

### Added

- `render3d`: `SkinnedMesh.LinearColors` holds linear vertex colors (glTF `COLOR_0`); `SkinnedMeshFromGLTF` and `scenemodel`'s `Skin.PartSkinnedMesh` fill it, and `SimplifySkinnedMesh` and `SubdivideSkinned` interpolate it in linear floating point.

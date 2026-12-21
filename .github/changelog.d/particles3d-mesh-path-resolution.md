### Added

- `particles`: `Config3DOptions.ResolveMeshSurface` with `UnmarshalConfig3DYAMLWith`, `UnmarshalConfig3DJSONWith`, `LoadConfig3DFileWith` and `LoadConfig3DFSWith` load the surface of a `mesh` shape's `meshPath`, and `EffectFiles.MeshSurface3D` does so for an effect's inline 3D configs (#4135).
- `gltf`: `Document.DrawableTriangles` returns the default scene's drawable geometry as one world-space triangle list (#4135).
- `scenemodel`: `Assets.ParticleMeshSurface` loads a model as a particle emission surface (#4135).

### Fixed

- `particles`: a 3D emitter with a `mesh` shape loaded from a file, scene, effect or cutscene emits from its model instead of loading without a surface, and loading fails with an error naming `meshPath` when the model cannot be resolved (#4135).

### Changed

- `particles`: `UnmarshalConfig3DYAML`, `UnmarshalConfig3DJSON`, `LoadConfig3DFile` and `LoadConfig3DFS` refuse a `mesh` shape, `kind: mesh` without `meshPath` no longer loads, and saving a mesh shape without a path fails (#4135).

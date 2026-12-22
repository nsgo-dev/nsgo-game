### Added

- `pkg/sprite`: add deformable 2D mesh primitives (`Mesh2D`, `MeshPlane`, `MeshRope`) submitting directly via `Drawing.DrawVertices` with zero steady-state allocations on in-place vertex updates (#4323).
- `pkg/sprite`, `pkg/sceneformat`: add multi-hole `Polygon.Holes` ear-clipping (`polygon2d.holes`) and `Line` dashed strokes (`Dash`/`DashOffset`), `TextureOffset` UV scrolling, and `Antialiased` 1-point outer edge feathering (`line2d.{dash,dashOffset,textureOffset,antialiased}`) with matching `BuiltScene.HitTest` exclusion (#4323).

### Added

- `render3d`, `scenemodel`: add `PointCloud`, `GPUPointCloud`, `PointsMaterial`, and `PointsPipeline` (instanced camera-aligned quad expansion with per-point color/size, perspective `SizeAttenuation`, circular discs, textured alpha-masked/blended sprites, `ReversedZ` depth testing, and a 1 px `TopologyPointList` fast path) and ingest/render glTF `ModePoints` primitives via `Built.PointClouds` (#4257).

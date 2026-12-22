### Added

- `game/world3d`, `game/physics3d`, `game/scenemodel`: per-cell terrain hole masks (`Heightmap.SetHole`, `TerrainDoc.HoleMap`, crack-free hole-aware `TerrainLOD` meshing, `HeightfieldCollider.Holes`), matched anti-diagonal quad triangulation (`HeightfieldDiagonalAnti`/`HeightfieldDiagonalMain`), and in-place `HeightfieldCollider.UpdateRegion` / `Heightmap.SyncColliderRegion` / `scenemodel.Terrain.SetHole` with broadphase refresh and sleeping-body wakeup (#4390).

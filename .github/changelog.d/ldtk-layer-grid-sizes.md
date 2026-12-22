### Fixed

- `tilemap`: `LoadLDtk` takes the map's cell size from the level's tile layers and its dimensions from the level's pixel size, so a half-size `IntGrid` collision layer no longer doubles the map, each `IntGrid` cell sets the map cells it overlaps (honouring the layer's pixel offset, rounded to whole map cells unless the layer is finer than the map), a coarser tile layer lands on the map grid, and a layer whose grid size neither divides nor is a multiple of the map's is a load error at its `__gridSize` (#4119).

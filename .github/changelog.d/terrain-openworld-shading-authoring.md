### Added

- `render3d`: per-layer hex-grid stochastic anti-tiling (`TerrainLayer.StochasticAntiTiling`, `StochasticScale`) and distance-blended macro/micro detail scaling plus optional macro albedo and normal variation textures (`TerrainMacro`, `EvaluateTerrainMacroFactor`, `TerrainMaterialFromDoc`) with CPU `EvaluateTerrainMaterial` parity (#4392).
- `world3d`: procedural rule-based auto-splat generator (`GenerateAutoSplatMap`, `AutoSplatRule`) deriving normalized 8-layer splat maps from elevation, slope, aspect, curvature, and seeded noise, and spline road/river/trail terrain stamping (`StampSpline`, `SplineStampOptions`, `SplineHeightMode`, `TerrainWorldRect`) conforming heights, painting splat layers, and clearing foliage density maps (#4392).

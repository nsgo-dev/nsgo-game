### Added

- `game/mesh3d`: add reusable, zero-steady-state-allocation `MarchingCubes` isosurface polygonizer (`Extract`, `ExtractInto`), `MetaballField` implicit primitive builder (`AddBall`, `AddCapsule`, `AddBox`, `AddPlane` / `AddPlaneX` / `AddPlaneY` / `AddPlaneZ`, `Evaluate`, `EvaluateWithColors`), and `ExtractLiquidSurface` / `ExtractLiquidSurfaceInto` adapter for meshing `fluid3d.LiquidDomain.SurfaceSDF` into closed watertight `mesh3d.Mesh` geometry (#4317).

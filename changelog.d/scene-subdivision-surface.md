### Added

- `game/sceneformat`, `game/scenemodel`: an object with a built-in `mesh` or a CSG root can set `subdivide: {levels: 1..3}` (version 4) to draw its geometry smoothed by Loop subdivision; CSG roots subdivide their whole combined result with materials kept, `BakeCSG` bakes the subdivided mesh, and generated CSG colliders keep the unsubdivided one (#3208).
- `game/render3d`: `Mesh.Subdivide` applies Loop subdivision to a triangle mesh, welding split vertices, treating open and non-manifold edges as creases and interpolating UVs and colors per corner, and refuses results above `MaxSubdivideTriangles` with `ErrSubdivideTooLarge` (#3208).

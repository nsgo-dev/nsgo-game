### Added

- `game/camera`: `Confiner2D` and `NewPolygonConfiner2D` keep a 2D virtual camera's whole view inside a rectangle or convex polygon before the Director blends, so per-room cameras blend across a door without a jump (#4163).
- `game/sceneformat`: a 2D `vcam` reads its `confiner`, holding the view inside the object's `polygon2d` outline, `collider2d` or `trigger2d` box, or scaled square, intersected with the scene camera bounds; a 3D `vcam` confiner object may give a convex hull through its `path3d` points or a convex `collider3d` or `trigger3d` (#4163).

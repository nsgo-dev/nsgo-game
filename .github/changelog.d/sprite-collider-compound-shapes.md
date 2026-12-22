### Added

- `pkg/sprite`: `CheckShape` and `MaxShapeVertices` report why a frame collision polygon cannot be used (#4231).

### Fixed

- `pkg/sceneformat`: a `dynamic` sprite collider collides on all of its frame's shapes as one `physics.CompoundShape` instead of their trimmed convex hull, so a concave sprite keeps its notches, and a frame shape physics cannot use fails `BuildPhysics` with the frame and the shape's index instead of being dropped (#4231).
- `pkg/sprite`, `pkg/tooling/assetcheck`: `LoadAtlas` and `game check` refuse a frame shape that is concave, crosses itself, has no area or has more than 8 vertices, naming the frame and the shape's index (#4231).

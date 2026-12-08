### Changed

- **Breaking**: `game/pkg/scene3d` uses `scene3d.Node.SetParent(parent, keepWorld)` as the single node reparenting API. The duplicate `Reparent` and `ReparentKeepWorld` methods were removed, and `Scene.QueryFrustumVolume` was removed in favour of `CullFrustum` and `QueryFrustum` (#3124).

### Fixed

- `pkg/sceneformat`, `pkg/pathfind3d`: 3D `path_agent` components can follow the area costs and excluded areas of the scene's navMesh file, through `BuiltScene.NavFilter3D` and `NavAgent.SetFilter` (#5107).

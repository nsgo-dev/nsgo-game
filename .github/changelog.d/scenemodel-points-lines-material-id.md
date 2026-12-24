### Added

- `game/scenemodel`: `PointCloudDrawable` and `LineDrawable` export `MaterialID` and `HasMaterialID`, so point clouds and lines built in code share one `ExportGLB` material with the parts of the same ID, and copies with equal geometry share one mesh (#5070).

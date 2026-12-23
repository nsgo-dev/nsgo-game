### Fixed

- `scenemodel`: objects `Built.SetDataLayer` loads no longer take a MeshID that `Built.GeometryChanged` or `BuildSoftBodies` already gave a part, and `BuildSoftBodies` counts its MeshIDs in `Built.Meshes` (#5010).

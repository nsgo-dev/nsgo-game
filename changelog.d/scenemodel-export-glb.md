### Added

- `game/pkg/scenemodel`: `ExportGLB` exports a built (and optionally posed via `cutscene.TimelinePlayer.Seek`) 3D scene to a deterministic binary glTF 2.0 (`.glb`) asset with node hierarchy or flattened world transforms, visibility filtering, shared `MeshID` geometry accessors, PBR materials, embedded PNG base color textures with samplers, and structured omission reporting in `ExportOptions.Report` (#3273).

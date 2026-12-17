### Added

- `scenemodel`: `Built.GeometryChanged` refreshes a drawable's mesh IDs, shared mesh keys and LOD level counts after its parts' geometry is edited, so `AppendDrawItems` and `Renderer` draw the edited geometry, dropping morph targets from a part whose vertex count changed (#4048).

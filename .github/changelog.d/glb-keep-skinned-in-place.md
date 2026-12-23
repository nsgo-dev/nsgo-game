### Added

- `game/scenemodel`: `ExportOptions.KeepSkinnedInPlace` keeps each skinned mesh node at its place in the exported glTF hierarchy with its own name and transform, without splitting off a `_mesh` or `_transform` node, so converters can reproduce another tool's node tree (#4971).

### Fixed

- `game/scenemodel`: `ExportGLB` no longer writes an empty `_transform` node for a glTF-sourced skinned node whose only animation channels are morph `weights` channels (#4971).

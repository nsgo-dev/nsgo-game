### Added

- `pkg/world3d`: grid map orientations 24 to 47 place the mirror image of a tile, with `MirrorGridOrientation` and `GridOrientationIsMirrored`, and mirrored cells render and collide with outward-facing triangles (#4165).
- `pkg/sceneformat`, `pkg/scenemodel`: a version 4 `gridMap` object's `gridMapColliders: boxes|mesh` builds the grid map's static colliders when the scene's physics is built (#4165).

### Changed

- `pkg/world3d`: `LoadMeshLibraryFromGLTF` makes one tile per top-level node, merging its child nodes as `MeshTileDef.Parts` placed by their node transforms, so child mesh nodes are no longer tiles of their own (#4165).

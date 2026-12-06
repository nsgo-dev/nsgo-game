### Added

- `sceneformat`, `scenemodel`: a version 4 scene object can list `deform` entries (`twist`, `bend` and `taper`, with an axis, limits and slices) that `Build` applies to its built primitive, CSG root or glTF `modelMesh` geometry, its LOD levels, model occluder, bounds and pick colliders; changing a static object's deforms marks its baked lightmaps stale (#3209).

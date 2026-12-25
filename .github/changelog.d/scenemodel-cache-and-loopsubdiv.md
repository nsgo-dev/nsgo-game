### Changed

- `scenemodel`: cache non-morph glTF primitive meshes (including MikkTSpace/authored tangent variants), immutable `PartSkin` buffers, and per-primitive `SkinInfluenceLoss` on `builder` across repeated glTF instances within a `Build` (#5174).
- `loopsubdiv`: replace per-level maps and un-preallocated slices with flat open-addressed hash tables, exact two-pass `buildMesh` output allocation, and pooled scratch buffers across Loop subdivision levels (#5175).

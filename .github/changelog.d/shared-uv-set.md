### Fixed

- `scenemodel`: a material whose maps all read one UV set other than the first, such as `TEXCOORD_1`, keeps its shadows and clear coat, and one without a base color texture reads that set on skinned meshes and from `TEXCOORD_2` up (#5170).

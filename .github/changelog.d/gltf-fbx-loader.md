### Added

- `pkg/gltf`: pure-Go binary (v7100–v7700 with zlib-compressed arrays) and ASCII FBX loader (`LoadFBX`, `LoadFBXBytes`, `LoadFBXFS`, and `.fbx` dispatch in `LoadModelFS`) converting meshes, Phong/Lambert/PBR materials, embedded/external textures, coordinate systems, skeletal skins, BlendShape morph targets, and keyframe animations into `*gltf.Document` (#4314).

### Added

- `pkg/gltf`, `pkg/scenemodel`, `pkg/animclip`, `pkg/cutscene`: resolve glTF morph target names from primitive extras and target accessors (`Mesh.MorphTargetNames`), upload morphed primitives as per-instance `render3d.GPUMorphMesh` with `Drawable.SetMorphWeights`, `Drawable.MorphWeights`, `Drawable.MorphTargetNames`, and `Drawable.MorphTargetIndex`, and animate `morph.<targetName>` (with `morph.<index>` fallback) from 3D timeline cutscene animation tracks (#3194).

### Fixed

- `gltf`, `scenemodel`, `render3d`: a skinned vertex with more than four joint influences keeps its four largest across every `JOINTS_n` / `WEIGHTS_n` set, renormalized, instead of only `JOINTS_0` / `WEIGHTS_0` rescaled; `gltf.Load` decodes and validates `JOINTS_1` / `WEIGHTS_1` and later sets like set 0, and `game check` warns about a skinned model that drops weight this way (#3676).

### Added

- `gltf`: `Primitive.Joints` and `Primitive.Weights` hold every skinning set; `Joints0` and `Weights0` remain set 0 (#3676).
- `render3d`: `GLTFSkinInfluences`, `GLTFSkinInfluenceLoss`, `SkinInfluenceLoss` and `MaxSkinInfluences` select a vertex's four largest influences across sets and report the weight dropped; `scenemodel`'s `Model.SkinInfluenceLoss` reports it for a built model (#3676).

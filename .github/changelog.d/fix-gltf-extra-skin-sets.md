### Fixed

- `game/gltf`, `game/scenemodel`, `game/render3d`: glTF `JOINTS_1`/`WEIGHTS_1` and later skinning sets are decoded (`Primitive.JointSets`/`WeightSets`, validated like set 0) instead of dropped, and each vertex keeps its four strongest influences across all sets (`Primitive.Influences`) before renormalizing, so a joint whose weight lives in `WEIGHTS_1` still moves the mesh. `scenemodel.Model.InfluenceLoss` reports the vertices that had more than four influences and the largest share of weight dropped (#3676).

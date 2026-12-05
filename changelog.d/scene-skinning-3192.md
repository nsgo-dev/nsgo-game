### Added

- `game/scenemodel`: skinned glTF models draw skinned: `Drawable.Skin` names the joint nodes Build made, moving a joint node (or `Skin.ApplyPose` with an `anim3d` pose) deforms the mesh, and `Renderer` draws the pose in the main and shadow passes and uses the posed bounds for culling, the directional shadow fit and probe sampling, for scenes built with `Build` and objects added with `Renderer.Add` (#3192).

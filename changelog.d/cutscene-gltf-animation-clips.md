### Added

- `game/scenemodel`: `Built.Models` exposes each `model:` object's parsed `*gltf.Document` and glTF node-index-to-`scene3d.Node` mapping (`*scenemodel.Model`) (#3193).
- `game/cutscene`: `animation` track clips accept `gltfClip` (mutually exclusive with `animation`), honoring the clip's `clipOffset`, `speed` and `loop`, to play and deterministically seek a scene-file glTF model's own animation clips with ease blending, overlap blending and rest-pose restoration (#3193).

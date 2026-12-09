### Fixed

- `game/pkg/tooling/refs`: `game check` reports a missing `label3d.font` or `sprite3d.texture` at the scene, override or prefab line that names it, and `game mv`, `game index` and the editor's `MoveFile` rewrite both fields when the font or texture moves, through the new `FieldLabel3DFont` and `FieldSprite3DTexture`; the CSG `text` shape's `font` was already covered (#3720).

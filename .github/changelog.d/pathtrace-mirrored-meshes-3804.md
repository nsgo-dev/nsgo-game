### Added

- `game/scenemodel`: `Drawable.PartMirrored` reports whether a part's world matrix and skin joints together reverse its winding, as `Renderer` draws it with clockwise front faces (#3804).

### Fixed

- `game/render3d/lightbake`: `RenderCamera` and `BakeScene` keep the outside of a part mirrored by a negative scale, or by its skin's joints in `RenderCamera`, as the front face, where it used to be culled and render or bake black (#3804).

### Added

- `game/pkg/sceneformat`, `game/pkg/scenemodel`: `label3d` takes `width` to wrap text at word boundaries within a box centered on its node, `align` (`left`, `center`, `right`), `lineSpacing` as a multiple of the font's line height, and `fit: shrink` with `width` and `height` to scale text down until it fits, so runtime strings stay on their signs (#4250).

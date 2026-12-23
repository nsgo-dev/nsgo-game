### Added

- `game/scene`: `Layer.RepeatRanges` reports the columns and rows of copies a repeating layer draws over a view (#4240).

### Fixed

- `game/scene`, `game/sceneformat`: `repeatX` / `repeatY` layers cover the whole view wherever their content sits in layer space, such as a backdrop centred on the origin, instead of leaving empty columns or rows at the view's edge (#4240).

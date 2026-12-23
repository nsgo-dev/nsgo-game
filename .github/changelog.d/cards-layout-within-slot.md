### Fixed

- `game/cards`: a `Stack` with a negative offset grows from the slot's far edge, and a `Fan` with `Arc` or `Sag` keeps its tilted and dropped cards' corners inside the slot (#4253).

### Added

- `game/cards`: `Bounds` returns the footprint of a layout's arranged cards, rotation included (#4253).

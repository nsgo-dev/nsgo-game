### Fixed

- `game/assets`: `Manager.AcquireAtlas` shares an atlas only between calls whose image source also matches in `Variants`, `Version` and `Size`, not just in its URI and `Scales` (#1630).

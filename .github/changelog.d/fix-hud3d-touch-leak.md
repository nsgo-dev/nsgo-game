### Fixed

- `game/scene`: an anchored `HUD3D` slot added with `AddAt` now stops touches from bubbling through `OnTouch`, so a viewport that holds the HUD layer and orbits or picks from `OnTouch` no longer also hears a tap on a HUD button (#3679).

### Fixed

- `game/scene`: an anchored `HUD3D` slot added with `AddAt` now stops touches from bubbling through `OnTouch`, so a viewport that holds the HUD layer and orbits or picks from `OnTouch` no longer also hears a tap on a HUD button (#3679). An event that also changes a finger outside the slot, such as iOS reporting both thumbs moving in one frame, still reaches the viewport, so holding a HUD button does not drop another finger's orbit drag.

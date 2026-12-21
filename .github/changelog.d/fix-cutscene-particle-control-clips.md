### Fixed

- `game/cutscene`: bind target atlases before resolving 2D particle control-clip frames, step 2D and 3D control-track emitters incrementally on the 60 Hz grid without replaying at non-60 Hz update rates, and place 2D emitters at their target's world position and rotation (#4567).

### Added

- `game/sceneformat`: the built-in `joint3d` component describes a hinge, ball, slider, fixed, distance or swing-twist constraint between two `body3d` objects, so scene files, validation and the editor inspector accept it; `BuildPhysics` still refuses a scene that uses it until joints are built (#3267).

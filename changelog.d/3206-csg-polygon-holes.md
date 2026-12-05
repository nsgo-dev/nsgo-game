### Added

- `pkg/sceneformat`, `pkg/world3d/csg`: a CSG `polygon` can cut inner `holes` out of its profile in depth, spin and path modes, with a wall around each hole and holed caps; `sceneformat.Validate` and the new `csg.ValidatePolygonHoles` share the hole rules and report a broken one at `csg.holes.<h>.<i>` or `csg.holes.<h>` (#3206).

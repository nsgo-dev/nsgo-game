### Added

- `game/fluid3d`: `SourceMask` sources emit in caller-supplied per-cell weights, so any mesh or plane can emit (#4036).
- `game/fluid3d`: `EmitReplace` sources hold their cells at `Source.Density` and `Source.Temperature` after every step, whatever the step size, decay or flow (#4036).

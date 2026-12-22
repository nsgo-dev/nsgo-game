### Added

- `game/sound`: `Mixer.Blend` plays a parameter-driven blend container of looping layers, crossfaded by a parameter with equal-power or linear curves, pitched by `parameter / value`, and with a second set crossfaded in by `SetCrossfade` (#4143).
- `game/resource`: a `soundBlend` resource kind (`*.soundblend.yaml`) with a JSON Schema, and `ParseKilnEngine` reads a Kiln `kiln enginesound` manifest as one (#4143).
- `game/vehicle3d`: an optional `engine` block (idle and redline RPM, gear ratios, final drive, shift points) and `Vehicle.RPM`, `Vehicle.Gear` and `Vehicle.Throttle` for engine sound (#4143).

### Added

- `game/sound`: `Mixer.Blend` plays a parameter-driven blend container of looping layers, crossfaded by a parameter with equal-power or linear curves, pitched by `parameter / value`, and with a second set crossfaded in by `SetCrossfade` (#4143).
- `game/resource`: a `soundBlend` resource kind (`*.soundblend.yaml`) with a JSON Schema, and `ParseKilnEngine` reads a Kiln `kiln enginesound` manifest as one (#4143).

### Added

- `game/cutscene`: `action: shake` adds deterministic seeded camera shake clips to 3D camera tracks, layered over the other camera clips' pose and scaled by a `Director`'s reduced-motion impulse setting (#3252).
- `game/camera`: `SampleImpulse` samples an impulse's shake as a pure function of profile, seed, elapsed time and power, and `Director.ImpulseScale` reports the gain and reduced-motion factor its impulses use (#3252).

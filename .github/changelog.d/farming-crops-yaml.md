### Added

- `game/pkg/farming`: crop kinds load from a versioned crops YAML document (`ParseCrops`, `LoadCropsFS`, `EncodeCrops`, schema `crops.v1.json`) with optional per-stage `frames`, `witheredFrame`, `seasons`, `regrows` and `yield`; `CropKind` has `yaml`/`json` tags, `Crop.Frame` returns the current stage's sprite frame, and `game check` reports a crop whose frame count differs from its stage count (#4251).

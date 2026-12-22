### Added

- `game/sprite`: add `Batch.Alpha`, which multiplies into every sprite's `Alpha` so a group of opaque and faded sprites fades alike, where `Drawing.SetAlpha` around `Batch.Draw` fades only the opaque ones (#4760).

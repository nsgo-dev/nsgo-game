### Removed

- `game/pkg/farming`: `Calendar`, `Season`, `Calendar.Validate` and `Calendar.Advance` are removed because their `float32` hour counter drifted about 6% per day at 60 Hz; advance days and seasons with `gametime.Clock` and call `Crop.WateredDay` from its day rollover (#4195).

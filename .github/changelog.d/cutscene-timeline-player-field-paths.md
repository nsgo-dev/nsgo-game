### Fixed

- `game/cutscene`: every NewTimelinePlayer refusal, including nested cutscene and control clip loads, custom track kinds and ik tracks, now exposes the path of the field at fault through `errors.As` while preserving existing error messages (#3175).

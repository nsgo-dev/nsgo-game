### Fixed

- `game/loaderr`: `Locate` fills in `Field` for an error that has a line and column but no field, as a format's own `UnmarshalYAML` returns for a value it refuses, so a cutscene's `length: soon` reports `length` and a bad clip duration reports `tracks[0].clips[1].duration` (#3162).

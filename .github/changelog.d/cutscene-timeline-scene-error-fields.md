### Fixed

- `game/cutscene`: NewTimelinePlayer scene-mismatch diagnostics now expose `tracks[i]` and `tracks[i].clips[j]` field paths through `errors.As` while preserving existing error messages.

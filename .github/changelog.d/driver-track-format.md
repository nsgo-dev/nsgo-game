### Added

- `game/cutscene`: the `driver` timeline track format (`target`, `property`, `expr` and optional `vars`), which `Parse` validates, `game check` checks against the scene and `cutscene.v2.json` describes; `NewTimelinePlayer` refuses driver tracks with an error wrapping `errors.ErrUnsupported` until their evaluation lands (#3254).

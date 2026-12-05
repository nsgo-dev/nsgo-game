### Added

- `cutscene`: the `ragdoll` track kind and its clip `velocity` field are reserved and validated, so cutscene files can carry ragdoll tracks ahead of the simulation; `NewTimelinePlayer` refuses them until it lands (#3270).

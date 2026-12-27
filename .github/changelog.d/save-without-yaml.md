### Changed

- `pkg/save`: errors about a damaged save are located with the JSON reader alone, so a game that saves and loads no longer links the YAML parser unless something else in it reads YAML (#5225).

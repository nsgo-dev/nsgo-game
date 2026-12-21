### Changed

- `editor/agentdir`: `ValidateModelID` and the agent cache refuse a model ID or effort level that starts with `-`, and the local agent runners check models and reasoning efforts against the same rule, which now also accepts `@` and `+` (#4200).

### Added

- `editor`: local agent discovery probes every agent table binary's version in the background, keeps it in `agents-cache.yaml` beside `agents.yaml` for a day, and shows it beside Claude Code and Codex in the Connect step and Settings (#4200).

### Added

- `pkg/cutscene`, `pkg/tooling/assetcheck`, `pkg/tooling/refs`: added the built-in 3D `kind: parent` timeline track (`target`, clip `parent`, optional `keepWorld` defaulting to `true`, `pos`/`euler` with `keepWorld: false`, and `hold`) for deterministic seekable pick-up, carry, handoff and drop without mutating the scene document hierarchy, with schema, `game check` and `CutsceneObjects` support (#3246).

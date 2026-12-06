### Fixed

- `pkg/sceneformat`, `pkg/tooling/assetcheck`, `pkg/editor`: resolve forward `FieldObject` references across two-pass `Streamer` cell/data-layer batches and guard nil component maps when prefixing `FieldObject` defaults; resolve instanced `FieldObject` IDs with `ResolveWith` in `assetcheck` and across editor rebuild, override, paste, connection, `AddComponent`, and problem-fix validation; deduplicate `assetcheck` diagnostics on typed component fields; and validate `Editor.PlaceObject` `FieldObject` targets against existing scene objects (#1358).

### Fixed

- `game/pkg/tooling/refs`, `game/pkg/tooling/assetcheck`: a `*.prefab.yaml` file shaped like a scene (a list of `layers`, or a field only a scene has such as `environment`), which loads as a scene when an object instances it with `scene:`, has its scene-level references scanned, so `game check` reports a missing file its `overrides` or `environment` names at its line and checks the file as a scene, and `game mv`, `game index` and the editor's `MoveFile` rewrite them; `refs.File.SceneShaped` marks such a file (#3729).

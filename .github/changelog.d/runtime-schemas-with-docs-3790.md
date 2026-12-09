### Added

- `jsonschema/schemadocs`: `Docs(pkg)` returns the doc comments of each package with a published schema from a copy embedded at build time, so a program without the source tree describes schemas as the published ones do; `gameschema` writes it and its `-check` fails when it is stale, and `go/parser` stays out of runtime builds (#3790).
- `cutscene`: `Schema(version, opts)` returns the published version 1 or 2 cutscene schema, including the rules only `gameschema` used to add (version 1 requires `source`, version 2 restricts marker `args`, copy axis masks and `pole`/`poleTarget`), byte for byte with zero options (#3790).

### Changed

- `sceneformat`: `SceneSchema`, and so `game schema`, describes the scene's types and fields, including `components`, as the published `scene.v4.json` does (#3790).

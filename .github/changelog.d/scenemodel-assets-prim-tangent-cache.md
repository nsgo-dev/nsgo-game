### Changed

- `scenemodel`: `Assets` caches built non-morph glTF primitive meshes, generated MikkTSpace tangents, skin influences, skin influence loss, and bind-pose bounds across `Build`, `BuildObject`, and `BuildPrefab` calls with `Assets.Clear` invalidation while preserving per-instance slice isolation (#5216).

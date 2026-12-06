### Added

- `game/resource`, `game/sceneformat`, `game/scenemodel`, `game/render3d`: optional `rim`, `backlight` and `anisotropy` fields in `*.material.yaml` files (validated, deterministically round-tripped, deep-cloned and hot-reloaded on `localMaterial` copies) and shaded end to end by `scenemodel.Renderer`'s lit pass through lazily compiled storage-buffer and uniform-fallback pipeline variants with matching `render3d.EvaluatePBR`/`ShadePoint` CPU reference, while keeping default materials' shader and `PBRDrawUniform` unchanged (#3224).

### Added

- `pkg/scenemodel`: `Renderer` samples a material's metallic-roughness, occlusion and emissive textures in `ShadingLit` (occlusion on ambient and image-based light only) and the emissive texture in `ShadingUnlit`, on the storage-buffer and fallback paths, for glTF materials and material files alike; a material file's `metallicMap` and `roughnessMap` are composed into one metallic-roughness texture at build time, whose values multiply `metallic` and `roughness`, so a `metallicMap` needs `metallic` set (usually to `1`). Materials without these maps render as before (#3212).

### Changed

- `pkg/resource`: `resource.Parse` rejects a material that sets `ormMap` together with `metallicMap` or `roughnessMap` (#3212).
- `pkg/scenemodel`: `Build` fails with a `sceneformat.FieldError` at the offending field when a material file's `metallicMap` or `roughnessMap` is a KTX2 texture (use `ormMap` for one) or when the two maps differ in size; `game check` reports the same problems (#3212).

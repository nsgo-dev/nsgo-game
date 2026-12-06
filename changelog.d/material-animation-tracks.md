### Added

- `animclip`, `cutscene`, `scenemodel`: key 3D material properties (`material.baseColor`, `material.opacity`, `material.metallic`, `material.roughness`, `material.emissive`, `material.emissiveStrength`) and `alpha` per object in timeline animation tracks, drawn by `scenemodel.Renderer` on both unbaked and lightmapped parts with automatic `AlphaBlend` switching and snapshot restore; timeline animation tracks also sample 2D `tint` and `FieldColor` component `colors` tracks, while 2D `animclip.BindScene` and `animclip.BindDoc` refuse `material.*` properties by name (#3225).

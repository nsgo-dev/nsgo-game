### Fixed

- `game/render3d` and `game/scenemodel`: alpha-masked (`cutout`) and alpha-hashed (`hash`) parts cast shadows with the holes their main pass discards, for directional lights with one map or cascades, spot lights and point lights, instead of solid shadows; `DrawCutoutCaster` and `ShadowCutout` draw such a caster into any shadow map, and opaque casters keep the vertex-only depth pipeline (#3800).

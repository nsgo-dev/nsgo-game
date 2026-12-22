### Added

- `game/pkg/scenemodel`: a custom WGSL material shader can light itself with the scene's lights, shadows, ambient, sky and probe light, SSAO and fog by calling `scene_light_pbr`, `scene_lighting` or `scene_fog`, write the target's encoding with `scene_output`, read it with `scene_output_linear`, and decode `params.color` with `scene_srgb_to_linear`; the scene bind group is bound at group 3 for it (#4242).
- `game/pkg/resource`: a material's `params.texture` entry can be a `{path, colorSpace}` mapping, where `colorSpace: srgb` samples the image decoded to linear light; a plain path keeps today's linear sampling (#4242).

### Changed

- `game/pkg/resource`: `ShaderParams.Textures` holds `ShaderTexture` values (`Path`, `ColorSpace`) instead of path strings (#4242).

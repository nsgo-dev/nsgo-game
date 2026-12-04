# Agent Note: Scene model glTF material maps

Status: implemented

## Problem

`scenemodel.Material` kept only a glTF material's base color texture, so a renderer drawing a `Built` could not use the model's metallic-roughness, normal, occlusion or emissive maps without parsing the model again.

## Decision

`Build` copies every standard glTF PBR map into the part's `Material` (`MetallicRoughnessTexture`, `NormalTexture` with `NormalScale`, `OcclusionTexture` with `OcclusionStrength`, `EmissiveTexture`), decoded through the same per-image-and-sampler cache as the base color texture, so a map that names the same image shares one `*Texture`. A bad texture index fails the build with the material named, as the base color slot does.

The first version also added a `VertexColors` field that nothing set; it was removed rather than left always false, because glTF vertex colors are a primitive attribute, not a material property, and a field that never changes misleads a renderer.

## Alternatives considered

- Sampling the maps in `scenemodel.Renderer` in the same change was deferred: the renderer's shader binds one texture today, and normal mapping needs tangents and each map's own UV set, which `Build` does not apply yet (only the base color texture's UV set and transform are).

## Consequences

Custom renderers can upload every map. `scenemodel.Renderer` samples the metallic-roughness, occlusion and emissive maps ([renderer PBR maps](2026-12-05-scenemodel-renderer-pbr-maps-3212.md)) but not yet the normal map, so drawing scene models with normal maps, vertex colors, skinning and morph targets remains open work.

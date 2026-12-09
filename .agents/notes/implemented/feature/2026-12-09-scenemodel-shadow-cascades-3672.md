# Agent Note: scenemodel reads light shadow cascades

Status: implemented

## Problem

The scene format validates `shadow.cascades` (0 to 4) on a light, and the schema documents it, but `scenemodel.Renderer` did not read it: [scenemodel reads light shadow settings](2026-12-04-scenemodel-shadow-settings-3084.md) left it for a follow-up. A scene setting `cascades: 4` rendered byte for byte like one without it, so authors saw no effect and headless tools had to lint the fields as parsed but ignored. One directional map with `maxDistance` still trades sharpness near the camera against coverage, which cascades exist to fix.

## Decision

When the first shadow-casting directional light in document order sets `cascades`, `NewRenderer` creates a `render3d.CascadedShadowMap` with that many cascades instead of the `render3d.DirectionalShadowMap`, each cascade a `RendererOptions.ShadowResolution` tile (default 512) of one depth atlas, from `render3d.DefaultCSMConfig` (split lambda 0.75, 10% cascade blend, texel snapping, 3x3 PCF). The atlas's layout is fixed at creation, so later lights, or a later change of which directional light is shadowing, use that cascade count.

Each frame `fitSceneCascades` fits the cascades with `render3d.FitCascadesFromCamera` to the camera's view out to `maxDistance` (the camera's far plane when 0), applying the light's non-zero `bias` and `normalBias`. Texel snapping uses each cascade's bounding sphere, so the texel size does not change while the camera turns, the instability the #3084 note gave for not fitting the single map to the frustum. `cascadeCasterPadding` then sets `CasterPadding` to how far the visible scene's bounds reach toward the light beyond the nearest point of any cascade's sphere (less one texel of snapping), and the cascades are fitted again with it, so every visible caster lies inside every cascade's depth range without stretching it by the scene's whole diagonal. `opacity` becomes the cascaded shadow strength.

### One shader path

The scene shaders do not get a second pipeline or bind group layout. The scene bind group (group 1) gains one uniform binding, `sceneCSMBinding` (20, after the clustered lights' 16 to 19), holding the cascade uniforms; the cascades' depth atlas and comparison sampler are bound at the directional map's bindings 6 and 7, since a renderer holds one map or the other. `sceneDirShadowWGSL` builds the WGSL from `render3d.CSMWGSLAt`, removes its texture and sampler declarations and renames them to the directional map's, and drops the unused debug tint helpers. Every lit scene shader (parts, features, toon, transmission, terrain, foliage) calls `scene_dir_shadow`, which samples the cascades when `scene_env.extra.w`, the cascaded shadow strength, is positive and the single map otherwise. A renderer without cascades binds a zero 416-byte buffer at binding 20 and writes 0 to `extra.w`, so its shaders take the single-map branch and its images do not change.

`RecordShadows` draws each cascade's pass with `CascadedShadowMap.DrawCaster`, which culls no faces, so winding and double-sided modes need no pipelines of their own; `ShadowOff` casters are skipped as before. `ShadowInfo().Directional` reports the cascade count as `TileCount`, the atlas size in the new `AtlasWidth` and `AtlasHeight`, the nearest cascade's `Extent` and `TexelSize`, and every cascade's view depths and texel size in the new `Cascades` array; `RenderStats.TextureBytes` counts the atlas.

## Alternatives considered

- **A second shader variant and bind group layout per pipeline for the cascades**, as the #3084 note expected — it keeps the single-map shaders unchanged byte for byte, but doubles every lit pipeline family (parts, features, colored, normal-mapped, toon, transmission, terrain, foliage) and the pipeline-selection code for a choice fixed per renderer. A runtime branch on a uniform costs one comparison per fragment and leaves default images identical.
- **Binding the cascades at render3d's `CSMGroup` (group 3)** — the scene shaders already use group 3 for material textures, and WebGPU allows four bind groups.
- **Keeping the directional map's `maxDistance` cube region for the cascades' casters, with `CasterPadding` set to the scene's diagonal** as the single map does — simpler, but the padding is shared by all cascades, so a 100 m scene would stretch the nearest cascade's depth range from a few meters to over 100 m and lose the depth precision its receiver bias depends on.

## Consequences

- **Benefits**: `cascades` and `maxDistance` give near-camera shadows texels many times finer than one map over the same distance (in the test scene, the nearest of four cascades is over 4x finer than the single map with `maxDistance: 40`), with no change to scenes that leave `cascades` at 0.
- **Costs and known limits**: every lit scene shader carries the cascade sampling code (about 3 KB of WGSL), which the 64 KiB source limit (nsgo-dev/nsgo#3308) makes tight. Fog volume light shafts sample only the single directional map, so they are unshadowed while the light is cascaded. Off-screen casters that the camera queue culls cast no cascade shadow, as with the single map.

## Verification

`pkg/scenemodel/shadow_cascades_test.go` renders #3672's repro (a 100 m ground and a 1 m cube 5 m from the camera) on the software device with `cascades: 0` and `cascades: 4` under `maxDistance: 40`, compares both with the `shadow_cascades_off` and `shadow_cascades_on` goldens, and checks that the cascades leave at most half as many soft pixels along the cube's shadow edge. It also checks the cascade count, `ShadowInfo` before and after a frame, the atlas's texture bytes, consecutive cascade depth ranges ending at `maxDistance`, the opacity reaching the shaders, and that every cascade's depth range holds the visible scene. The existing goldens cover the unchanged single-map path.

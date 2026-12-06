# Agent Note: Multi-spot shadow atlas in render3d and scenemodel

Status: implemented

## Problem

Follow-up to #1387 (#3232): scenes with more than one spot light marked `shadows: true` shadowed only the first spot light in document order. Every subsequent spot light illuminated surfaces without casting shadows, clustered local lights had no shadow tile field, and nothing reported dropped shadow casters.

Adding multi-spot shadows across `render3d` and `scenemodel` must satisfy four cross-module constraints:

1. **Preserve existing `LightRigUniform` and `ClusterLightGPU` sizes and layouts**: `LightUniformSize` (1168 bytes) and `ClusterLightGPUSize` (80 bytes) are asserted by tests and shared across all lit shaders.
2. **Keep `LightWGSL` and `ClusteredBindingsWGSL` standalone**: existing pipelines (`LitPBRWGSL`, `LitPBRShadowWGSL`, `LitPBRPointShadowWGSL`, `LitPBRSpotShadowWGSL`, `LitPBRCSMWGSL`, `ClusteredLitWGSL`) do not bind a spot shadow atlas and must keep compiling without referencing atlas symbols.
3. **Stay portable across WebGPU, WebGL 2 / GLES 3.0, and the software GPU**: no `texture_depth_2d_array`, no non-uniform `textureSampleCompare`, and no dynamic indexing of uniform struct arrays.
4. **Zero steady-state allocations in `scenemodel.Renderer.PrepareScene`**: `TestRendererSteadyStateZeroAllocs` enforces 0.00 allocs/run during scene preparation.

## Decision

`pkg/render3d/spot_shadow_atlas.go` adds `SpotShadowAtlas` holding up to `MaxShadowedSpotLights` (4) perspective tiles in a single `(2 * Resolution) × (2 * Resolution)` `Depth32Float` 2D texture, and `pkg/scenemodel` switches its single spot shadow map to this atlas:

- **2×2 depth atlas and uniform block**: `SpotShadowAtlasUniform` (464 bytes, `SpotShadowAtlasUniformSize`) holds a `vec4<u32>` header (`info.x = tile_count`) and four 112-byte `SpotShadowAtlasTile` entries (`view_proj`, `params = (depth_bias, normal_bias, inv_tile_res, filter_mode)`, `uv_rect = (u0, v0, uScale, vScale)`, `settings = (strength, 0, 0, 0)`). `BeginTilePass(dev, target, tile)` clears the entire atlas on `tile == 0` (`LoadClear`), preserves prior tiles on `tile` 1..3 (`LoadLoad`), and locks viewport and scissor to the tile. Each tile owns `MaxCasters` 256-byte dynamic-offset caster slots.
- **Portable WGSL sampling without dynamic struct-array indexing**: `sample_spot_shadow_tile` selects `spot_shadow_atlas.tiles[0..3]` via constant-index branches, clamps every tap inside `[0.51/tileRes, 1 - 0.51/tileRes]` mapped through `uv_rect`, and calls only `textureSampleCompareLevel`. `sample_spot_shadow_atlas` samples only active tiles (`count > 0u..3u` in uniform control flow) and returns `vec4<f32>` visibilities (inactive tiles = 1.0).
- **Decoupled shading via `spot_vis: vec4<f32>`**: `LightWGSL` adds `shade_pbr_layered_spots` / `shade_pbr_visibility_spots`, and `ClusteredBindingsWGSL` / `ClusteredFallbackBindingsWGSL` add `shade_pbr_clustered_layered_spots` / `shade_pbr_clustered_visibility_spots` taking `spot_vis: vec4<f32>`. Existing scalar `spot0_vis` entry points delegate with `vec4<f32>(spot0_vis, 1.0, 1.0, 1.0)`.
- **Zero-size-change tile-index packing**:
  - `LightRig.SpotShadowTiles []int32` packs into the unused `LightRigUniform.counts.w` (`0` when nil for default identity mapping `0..3`, keeping existing uniform tests byte-identical; bit 31 set with eight 3-bit codes `0 = unshadowed, 1..4 = tiles 0..3` when explicit).
  - `ClusterLight.ShadowTile int32` (default `-1` in all constructors) packs into `ClusterLightGPU.mask_pad.y` (`0 = unshadowed, 1..4 = tiles 0..3`; point lights always encode `0`), so shadowed spot lights in clustered storage buffers or WebGL 2 / GLES 3.0 fallback uniforms sample their atlas tile.
- **CPU reference parity**: `EvaluateSpotShadowTile`, `EvaluateSpotShadowAtlas`, `LightVisibility.SpotTiles` (nil falls back to `Spot0` for compatibility), `ShadePointVisibility`, and `ShadeClusteredPointVisibility` mirror the WGSL.
- **`scenemodel` integration and diagnostics**:
  - `Built.ShadowedSpotLights()` returns up to `MaxShadowedSpotLights` visible, enabled shadowed spot lights in document order (`Built.ShadowLights()` stays compatible). `Built.SceneLights()` and `Built.LightRigNear()` place them first in `rig.Spot` with explicit `rig.SpotShadowTiles`.
  - Unexported `Built.shadowLights(cameraPos)` returns stack-allocated `[MaxShadowedSpotLights]shadowedSpot` with per-light `ShadowSettings`, distance fade (`LightFade`), and dropped counts, keeping `PrepareScene` at zero allocations. Shadow-faded spot lights (`shadowFade <= 0`) hand off their atlas tile to subsequent casters while staying lit in `ClusterLight` lists; each active tile receives its own `shadow.bias`, `shadow.normalBias`, `Strength` (`fade * opacity`), and `ShadowMask`.
  - `Renderer.ShadowInfo()` reports `TileCount` and `Dropped` per kind; `Built.ShadowDiagnostics()` reports dropped object IDs without needing a GPU device; `pkg/tooling/assetcheck` warns when shadowed spot lights exceed `MaxShadowedSpotLights`.
  - Related earlier decisions: [Point and Spot Light Shadow Maps in render3d](2026-11-24-render3d-local-shadows.md) and [scenemodel reads light shadow settings and shadow map sizes](2026-12-04-scenemodel-shadow-settings-3084.md).

## Alternatives considered

### Have `LightWGSL` call `sample_spot_shadow_tile` directly inside the spot loop

Calling the atlas sampler directly inside `shade_pbr_layered` avoids passing a `vec4<f32>` visibility parameter. It was rejected because `LightWGSL` and `ClusteredBindingsWGSL` are used by many pipelines without any spot shadow atlas bound (`LitPBRWGSL`, `LitPBRShadowWGSL`, `LitPBRPointShadowWGSL`, `LitPBRCSMWGSL`, `ClusteredLitWGSL`); referencing `spot_shadow_atlas` inside `LightWGSL` would break every non-atlas shader or force duplicating the entire PBR loop. Pre-sampling active tiles once in uniform control flow into a `vec4<f32>` keeps `LightWGSL` and `ClusteredBindingsWGSL` self-contained and shares the exact same visibility vector between `LightRig.Spot` and clustered/fallback `ClusterLight`s.

### Use `texture_depth_2d_array` with one layer per spot light

A 4-layer depth array avoids tile UV clamping and atlas rect math. It was rejected because NSGo's `gpu.DepthStencilAttachment` targets a 2D texture without an `ArrayLayer` selector (the same constraint documented in [Point and Spot Light Shadow Maps in render3d](2026-11-24-render3d-local-shadows.md)) and `texture_depth_2d_array` comparison sampling is less uniform across WebGL 2 / GLES 3.0 targets.

### Extend `SpotShadowMap` in place instead of adding `SpotShadowAtlas`

Replacing `SpotShadowMap`'s 96-byte uniform and `sample_spot_shadow` signature with a 4-tile atlas would avoid a second type. It was rejected because `SpotShadowMap`, `SpotShadowUniform`, `SpotShadowUniformSize`, and `SpotShadowWGSL` are public APIs covered by existing callers and golden tests; adding `SpotShadowAtlas` keeps single-spot callers completely backwards-compatible while letting `scenemodel` and multi-spot `render3d` callers use the 2×2 atlas.

## Consequences

- **Benefits**:
  - Up to 4 shadowed spot lights cast independent shadows in `scenemodel` scenes (including meshes, terrain, and foliage) and direct `render3d` pipelines, with per-light `bias`, `normalBias`, `opacity`, `fade.shadow`, and `ShadowMask`, across full clustered, `NoGPUCompute` fallback, and WebGL 2 / GLES 3.0 targets.
  - Shadowed spot lights placed in `ClusterLight` lists (beyond `MaxSpotLights`) also sample their atlas tile in both clustered and fallback modes.
  - Extra shadowed spot lights beyond 4 stay lit without shadows in deterministic document order and are surfaced via `Built.ShadowDiagnostics()`, `Renderer.ShadowInfo().Spot.Dropped`, and `assetcheck`.
- **Costs**:
  - A scene with at least one shadowed spot light allocates a `(2 * ShadowResolution) × (2 * ShadowResolution)` `Depth32Float` atlas (4× the depth memory of the single-spot map, e.g. 4 MiB at default `ShadowResolution = 512`). On devices with `MaxTextureDimension2D = 4096` (such as the software GPU), the largest usable `ShadowResolution` for a scene with shadowed spot lights is 2048.
  - Point and directional shadows remain limited to one shadowed light each; multi-point and multi-directional shadow atlases remain future work.
  - `sample_spot_shadow_atlas` samples active tiles once per shaded fragment regardless of whether the fragment lies inside each spot's cone (out-of-frustum projections early-out before texture taps).

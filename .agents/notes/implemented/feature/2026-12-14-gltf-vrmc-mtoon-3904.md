# Agent Note: Import `VRMC_materials_mtoon` per material as toon shading

Status: implemented

## Problem

`scenemodel.Material` supports per-part cel shading (`Shading: MaterialToon`, `Toon: ToonShading`) and inverted-hull outlines ([scenemodel toon cel shading](2026-12-06-scenemodel-toon-cel-shading-3217.md), [toon controls](2026-12-10-toon-controls-thresholded-shadows.md), [outline width source](2026-12-13-outline-width-source-3947.md)), but `pkg/gltf` never parsed `VRMC_materials_mtoon` and `scenemodel.gltfMaterial` left every imported glTF material as `MaterialPBR` (or `Unlit` when VRM 1.0 exports carried `KHR_materials_unlit` as a fallback). A single object-level material file or `materialOverlay` cannot express distinct toon looks per character part (skin, face, hair, clothes) (#3904).

## Decision

`pkg/gltf` parses VRM 1.0 `VRMC_materials_mtoon` (`ExtVRMCMaterialsMToon`, `specVersion: "1.0"`) into `Material.MToon` (`*MToon`) and accepts it in both `extensionsUsed` and `extensionsRequired`. Unsupported MToon properties (`shadeMultiplyTexture`, `shadingShiftTexture`, `giEqualizationFactor`, `matcapFactor`, `matcapTexture`, `rimMultiplyTexture`, `rimLightingMixFactor`, `outlineLightingMixFactor`, `renderQueueOffsetNumber`, and `uvAnimation*`) are ignored during unmarshaling without failing the load. `Material.Unlit` remains true when `KHR_materials_unlit` is also present so callers that ignore `Material.MToon` keep the VRM-specified unlit fallback.

`scenemodel.gltfMaterial` converts each `gm.MToon != nil` material to `MaterialToon` while keeping object-level `material` and `materialOverlay` as the stronger choice:

- **Precedence over `KHR_materials_unlit`**: `m.Unlit` and the glTF `materialKey`'s `unlit` bit are cleared when `gm.MToon != nil`, following the VRM 1.0 rule that `VRMC_materials_mtoon` overrides `KHR_materials_unlit`. Overlaying a material file via `materialOverlay` therefore never inherits a stale `Unlit: true` from the fallback extension.
- **2-band cel shading (`mtoonToToonShading`)**:
  - `Bands`: `2` (matching MToon's lit/shade interpolation).
  - `Threshold`: non-nil pointer to `clamp(-shadingShiftFactor, -1, 0.999)` so the band midpoint lies at `N·L + shadingShiftFactor = 0` (explicit `0` rather than `nil`, which would default to `1/Bands = 0.5`).
  - `Smoothness`: `(1 - shadingToonyFactor) * 0.5`, mapping MToon's `[0, 1]` toony range onto `ToonShading.Smoothness`'s `[0, 0.5]` range (`1.0` hard step -> `0`, default `0.9` -> `0.05`, `0.0` -> `0.5`).
  - `ShadowColor`: per-channel `clamp(shadeColorFactor / baseColorFactor, 0, 1)` (`0` where a base channel is `<= 0`), so `scenemodel`'s `baseColor * ShadowColor` reproduces `shadeColorFactor` for both untextured colored materials and white-factored textured materials.
  - `Rim`: Rec. 709 linear luminance of `parametricRimColorFactor` scaled by `pow(clamp(0.85 + parametricRimLiftFactor, 0, 1), max(parametricRimFresnelPowerFactor, 1e-5))`, matching the midpoint of `scenemodel`'s `[0.61, 0.69]` grazing rim band while avoiding `0^0` NaN.
- **Outlines**: `outlineWidthMode` `"worldCoordinates"` sets `OutlineScreen: false` and `OutlineWidth: outlineWidthFactor` (meters); `"screenCoordinates"` sets `OutlineScreen: true` and scales `outlineWidthFactor` (a viewport-height ratio) by `mtoonScreenOutlineReferenceHeight` (`1080` px); `"none"` or non-positive width leaves outlines disabled. Active outlines set `OutlineColor` to linear `(outlineColorFactor, 1)` and map `outlineWidthMultiplyTexture` onto `OutlineWidthSource` with `ColorChannelG` ([outline width source](2026-12-13-outline-width-source-3947.md)).
- **Depth write**: `transparentWithZWrite: true` on `AlphaBlend` sets `DepthWriteOn`.

## Alternatives considered

- **Copying `shadeColorFactor` directly into `ToonShading.ShadowColor`**: works only when `baseColorFactor` is white; on untextured dark parts (such as hair or clothing), multiplying `baseColor * shadeColorFactor` squares the darkening and crushes shadows near black. Dividing per channel by `baseColorFactor` matches MToon on solid colors and reduces to `shadeColorFactor` when `baseColorFactor` is white.
- **Adding a screen-height-ratio outline mode to `scenemodel.Material` and `outline.go`**: widens the public `Material` struct and shader uniform contract for one glTF extension; converting MToon's ratio at 1080p keeps `OutlineWidth` in pixels as documented and scales cleanly with `RendererOptions.OutlinePixelScale`.
- **Clearing `gltf.Material.Unlit` inside `pkg/gltf`**: would break non-MToon consumers (`render3d.UploadGLTFMaterials`, GLB export) that expect VRM 1.0's `KHR_materials_unlit` fallback when they do not shade MToon.
- **Validating or failing on unsupported MToon fields**: violates the goal of importing real VRM 1.0 assets (which routinely carry `shadeMultiplyTexture`, `matcapTexture`, or UV animation metadata) cleanly.

## Consequences

- Models with mixed `VRMC_materials_mtoon` and plain PBR materials import per part into `MaterialToon` and `MaterialPBR` without scene-level workarounds, while `material` and `materialOverlay` keep overriding them.
- Unsupported MToon features (shade/shift/rim multiply textures, matcap, UV animation, outline lighting mix, non-0 UV set on `outlineWidthMultiplyTexture`) are not drawn, and colored parametric rim is collapsed to scalar luminance because `ToonShading.Rim` is scalar.
- Testing: `pkg/gltf/material_mtoon_test.go` verifies MToon 1.0 defaults, full parsing, `extensionsRequired`, ignored unsupported properties, and validation errors; `pkg/scenemodel/mtoon_test.go` verifies mixed MToon/PBR imports, `KHR_materials_unlit` precedence, every factor mapping, world/screen outlines with `outlineWidthMultiplyTexture`, `transparentWithZWrite`, and material file replacement/overlay precedence.

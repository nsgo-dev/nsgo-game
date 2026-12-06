# Agent Note: Material file outline drawn by scenemodel as an inverted-hull pass

Status: implemented

## Problem

`render3d` already provides inverted-hull silhouette outlines (`ToonOutlineWGSL`, `SmoothOutlineNormals`, `NewToonOutlinePipeline`), but they were reachable only from Go through `ToonRenderer`. Material YAML files rejected `outline` as an unknown field ([material file maps](../architecture/2026-11-29-material-file-maps-1384.md)), `scenemodel.Material` carried no outline fields, and `scenemodel.Renderer.DrawOpaque` had no outline pass, so text-authored scenes and headless `RenderImage` renders could not draw silhouette lines (#3218).

## Decision

Add an optional top-level `outline` block (`OutlineSettings{Color, Width, Space}`) to `resource.Material`, independent of `shading` so PBR and unlit materials can be outlined too:

- **Format and validation (`pkg/resource/material.go`, `pkg/resource/clone.go`, `pkg/sceneformat/local_material.go`)**: `Material.Outline` is a pointer `*OutlineSettings` so an omitted block writes nothing and an explicit empty or zero-width block fails validation at `outline.width`. `Width` must be finite and greater than 0; `Color` parses as an sRGB CSS color (empty defaults to opaque black `#000000`; alpha 0 disables drawing); `Space` accepts `"screen"` (default, pixels at the render target's height) or `"world"` (world units). `outline` is refused alongside custom `shader` materials like the other built-in surface fields, deep-cloned in `resource.Clone`, merged field-by-field in `sceneformat`'s `localMaterial` hot-reload sync, and reflected into `website/public/schemas/resource.v1.json`.
- **Scene model and smoothed mesh cache (`pkg/scenemodel/build.go`, `pkg/scenemodel/dynamic.go`)**: `scenemodel.Material` carries linear `OutlineColor`, `OutlineWidth`, and `OutlineScreen` populated by `MaterialFromFile`, with `Material.HasOutline()` returning true only for opaque/cutout materials with finite positive width and positive outline alpha. In `Renderer`, each `sharedMesh` lazily builds and reference-counts one smoothed-normal GPU mesh via `render3d.SmoothOutlineNormals` when any outlined part (including LOD levels) uses that mesh, so hard-edged primitives and CSG corners stay closed without duplicating the primary mesh or allocating outline buffers for scenes without outlines. Each outlined `sharedMaterial` owns one 32-byte outline uniform buffer and bind group.
- **Inverted-hull pass (`pkg/scenemodel/outline.go`, `pkg/scenemodel/renderer.go`, `pkg/scenemodel/bake.go`)**: `outlineLitWGSL`, `outlineLinearWGSL`, and `outlineUnlitWGSL` bind `scenemodel`'s camera (`@group(0)`), fog + scene environment (`@group(1)`, reading viewport dimensions from `scene_env.extra.yz`), per-draw `PBRDrawUniform` (`@group(2)`, reusing `model`, `normal_matrix`, and `visibility` dither fade), and per-material `OutlineUniform` (`@group(3)`). Pipelines use `gpu.CullFront` (with a clockwise-front-face variant for negative-determinant mirrored transforms), `CompareLessEqual`, and depth writes enabled, created lazily on the first outlined material. `DrawOpaque` records `drawOutlines(pass)` right after `drawList(pass, r.plan.Opaque)`, so frustum culling, software occlusion, `visibilityRange`, LOD switching, `castShadow: only`, and alpha-blended skipping follow `r.plan.Opaque` automatically. `RenderImage` (direct, HDR, unlit, MSAA, and cropped regions) inherits the pass through `DrawOpaque`. Shadow passes do not call `DrawOpaque`, and probe baking sets `RendererOptions.DisableOutlines: true`.

## Alternatives considered

- **Reusing `render3d.ToonOutlineWGSL` directly**: rejected because `ToonOutlineWGSL` binds `ToonRenderer`'s material and scene uniform layouts (`ToonMaterialUniform` and `ToonSceneUniform`), which differ from `scenemodel`'s `PBRDrawUniform`, fog, tone-mapping, and visibility dither bindings.
- **Nesting `outline` inside `Material.Toon`**: rejected because PBR and unlit materials also need silhouette outlines for diagrams, highlights, and stylized scenes independent of cel-banded shading.
- **Passing `viewportHeight` in every material's outline uniform**: rejected because viewport dimensions change on resize and cropped `RenderImageOptions.Region` renders; storing `(vpW, vpH)` in the two spare slots of `SceneEnvUniform.extra` updates every outlined material in one per-frame write with zero extra buffers.

## Consequences

Scene and material YAML files can draw closed screen-space or world-space silhouette outlines across primitives, glTF models, CSG shapes, and LOD chains in both interactive viewports and headless `RenderImage`. Scenes without `outline` allocate no outline pipelines, buffers, or smoothed meshes and render byte-identically to before. Blended parts (`AlphaBlend`) are skipped and crease/edge-detection lines remain out of scope for a separate post-process pass.

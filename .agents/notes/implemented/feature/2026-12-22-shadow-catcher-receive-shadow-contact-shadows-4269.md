# Agent Note: ShadowCatcher material, per-object ReceiveShadow toggle, and orthographic ground ContactShadows

Status: implemented

## Problem

`pkg/render3d`, `pkg/sceneformat`, and `pkg/scenemodel` lacked three standard shadow-reception workflows (#4269):

1. Every lit mesh unconditionally sampled active scene shadow maps because `DrawItem`, `PBRDrawUniform`, `Material`, `scenemodel.Part`/`Material`, and `sceneformat.ObjectDoc` only carried shadow-casting flags (`CastShadow` / `ShadowMode`).
2. There was no transparent shadow-catcher material (`ShadowMaterial`) that renders alpha `0` where lit and `vec4(shadowColor, (1 - combinedVisibility) * shadowOpacity)` where directional/CSM, spot, or point shadows fall.
3. There was no orthographic ground-plane contact-shadow pass (`ContactShadows`) for grounding objects in IBL-only studio scenes with zero directional lights.

## Decision

### 1. Per-object `ReceiveShadow` opt-out bit

- Reserve bit 18 (`VisibilityNoReceiveShadowBit = 1 << 18 = 262144u`) of `visibility.y` in `PBRDrawUniform` and `MaterialUniforms` as an opt-out flag (`NoReceiveShadow`), preserving Go zero-value compatibility (objects receive shadows by default).
- Bump `decalOwnerShift` in `pkg/scenemodel/decal_lit.go` from 18 to 19 (12 bits, 4095 decal owners in bits 19–30, keeping bit 31 for `InvertDither`) so `NoReceiveShadow` and lit decal owner tags never collide.
- Guard directional, CSM, spot, spot-atlas, and point shadow-map sampling in `render3d` (`shadow.go`, `csm.go`, `local_shadows.go`, `spot_shadow_atlas.go`, `material.go`, `skin_texture.go`) and `scenemodel` (`renderer.go`, `transmission.go`, `toon.go`) with `(visibility.y & 262144u) == 0u`, keeping direct lighting, IBL, and shadow casting independent.
- Expose `sceneformat.ObjectDoc.ReceiveShadow *bool` and `ObjectOverride.ReceiveShadow *bool` gated to v4 scenes with lossless YAML round-trip, 3-way merge coverage, and regenerated JSON schemas.

### 2. `ShadowCatcherMaterial` and `ShadowCatcherPipeline`

- Add `render3d.ShadowCatcherMaterial`, `ShadowCatcherShadows`, `ShadowCatcherWGSL`, `EvaluateShadowCatcher`, and `ShadowCatcherPipeline` (`pkg/render3d/shadow_catcher.go`).
- Bind directional/CSM, spot/spot-atlas, and point shadow maps in `@group(2)` (3 sampled depth textures + 3 comparison samplers, well under the 16-per-stage WebGPU limit) with module-scope texture bindings (zero `texture_depth_2d` function parameters, avoiding `nsgo-dev/nsgo#5335`).
- Integrate `scenemodel.Material.ShadowCatcher` (`ShadowColor`, `ShadowOpacity`) via `scenemodel`'s per-material shading dispatch (`pkg/scenemodel/shadow_catcher.go`), caching pipelines by render-target/blend/cull state and resetting uniform rings in `BeginFrame()`.

### 3. Orthographic ground `ContactShadowPass`

- Add `render3d.ContactShadowConfig`, `ContactShadowOptions`, and `ContactShadowPass` (`pkg/render3d/contact_shadows.go`):
  1. Upward-looking orthographic depth pass into a depth-only `RenderTexture` (`Depth32Float`) covering `[Center.Y, Center.Y + Far]`.
  2. Depth-to-alpha conversion (`occ = clamp((1 - depth) * darkness, 0, 1)` for `depth < 0.9999`) into `pingRT` (`RGBA8Unorm`).
  3. Separable 9-tap Gaussian blur ping-pong (`pingRT -> pongRT -> pingRT`, doubled when `Blur > 2.5`) with out-of-bounds zero clamping.
  4. Alpha-blended ground quad projection (`DepthWrite: false`, lifted by `DepthBias`) into the main render pass.
- Support both static/framed bake modes (`Static: true` or `Frames > 0`, skipping depth+blur when clean until `Invalidate()`/`Bake()`) and dynamic per-frame updates (`Static: false, Frames: 0`).
- Integrate into `scenemodel.Renderer` (`pkg/scenemodel/contact_shadows.go`) via `SetContactShadows`, `ContactShadows`, `InvalidateContactShadows`, `BakeContactShadows`, `RecordContactShadows` (invoked from `RecordShadows`), and `DrawContactShadows` (invoked from `DrawTransparent`), working cleanly in IBL-only scenes with zero directional lights.

## Alternatives considered

- **Opt-in `ReceiveShadow bool` on Go structs**: rejected because Go's zero value (`false`) would break every existing caller and scene that expects shadows by default; opt-out `NoReceiveShadow bool` in Go and `*bool` (`ReceiveShadow`) in YAML preserves backward compatibility.
- **Adding a shadow-catcher branch inside the main monolithic PBR shader**: rejected to avoid inflating `scenemodel`'s PBR shader size budget (`< 65,536` bytes) and adding extra pipeline permutations; a dedicated `ShadowCatcherPipeline` stays small, standalone, and reusable in `render3d`.
- **Single-pass box blur or compute shader for `ContactShadowPass`**: rejected because fragment-shader separable 9-tap Gaussian ping-pong is portable across compute-free WebGL 2 / GLES 3.0 and software backends while producing smooth shadows.

## Consequences

- **Benefits**: AR/turntable shadow catchers, per-object shadow-reception opt-out, and IBL-only ground contact shadows work across both `render3d` and `scenemodel` with zero GPU leaks and WebGPU/WASM compatibility.
- **Costs**: `decalOwnerShift` moved from bit 18 to bit 19 (reducing max lit-decal owner tags from 8191 to 4095, still well above practical scene sizes); `ContactShadowPass` allocates one depth-only `RenderTexture` and two `RGBA8Unorm` ping-pong targets at `Resolution x Resolution` only when enabled.

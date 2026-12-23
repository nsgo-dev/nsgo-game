# Agent Note: Per-material pipeline and render state

Status: implemented

## Problem

`nsgo/gpu` v0.7.0 exposes full `BlendState` (`BlendPremultipliedAlpha`, `BlendSubtract`, `BlendReverseSubtract`, `BlendConstant`), `ColorWriteMask` (`ColorWriteNone` and per-channel masks), `DepthStencilState` (`StencilFront`, `StencilBack`, `StencilReadMask`, `StencilWriteMask`, `DepthBias`, `DepthBiasSlopeScale`, `DepthBiasClamp`, all `CompareFunc` values), and dynamic `RenderPass.SetStencilReference` / `SetBlendConstant`, but `pkg/render3d` and `pkg/scenemodel` hardcoded `ColorWriteAll`, omitted stencil/bias/compare overrides, left `render3d.StencilFeature` unwired, and provided no per-material opt-out for fog, tone mapping, flat shading, or 8-bit output dithering (#4262).

## Decision

- Introduce `render3d.PipelineRenderState`, `StencilState`, and `BlendPreset` in `pkg/render3d/render_state.go`, with an explicit `NoColorWrite` / `gpu.ColorWriteNone` distinction so the zero value defaults to `gpu.ColorWriteAll` with zero extra pipeline compilation.
- Wire `PipelineRenderState` into `MaterialPipelineOptions`, `ExtendedMaterialPipelineOptions`, `LitPBRPipelineOptions`, `CustomShaderDesc` (emitting `SetStencilReference` and `SetBlendConstant` in `CustomMaterial.Bind`), and `scenemodel.Material` (via `partRenderStateCache` in `pkg/scenemodel/render_state.go`, keying pipelines on static state while applying `Stencil.Reference` and `BlendConstant` dynamically per draw in `drawState.setPartPipeline`).
- Wire `render3d.StencilFeature` via `MaskRenderState(ref)` and `PassRenderState(ref)` (and convenience methods on `Material`) for `StencilOutline` and `StencilXRay`.
- Pack per-material `NoFog`, `NoToneMap`, `FlatShading`, and `Dithering` into existing uniform bitfields without growing `MaterialUniformSize` (80 B) or `PBRDrawUniformSize` (224 B):
  - `MaterialUniforms.visibility.z` bits 1..4 (above bit 0 `AlphaHash`).
  - `PBRDrawUniform.visibility.y` bits 19..22 (above bits 0..15 dissolve, bit 16 `AlphaHash`, bit 17 `Triplanar`, and bit 18 `VisibilityNoReceiveShadowBit`; shifting `scenemodel`'s `decalOwnerShift` from 19 to 23, leaving 8 bits / 255 owners for `MaxLitDecals = 64`, while preserving bit 31 for `InvertDither`).
- In `scenemodel`, keep default WGSL shaders free of `dpdx`/`dpdy` (preserving the 65,536-byte clearcoat/lit-decal shader budget and `TestClearcoatMappedShadersCompileAndRespectBudgets`) by recording compiled module sources in `compileCachedWGSL` and lazily transforming shaders via `flatShadedWGSL` only when `Material.FlatShading` is true, computing `dpdx`/`dpdy(in.world_pos)` in uniform control flow at the top of `fs_main` before any `discard`.
- Expose `noFog`, `noToneMap`, `flatShading`, and `dithering` on `resource.Material` YAML and regenerate `docs/public/schemas/resource.v1.json`.

## Alternatives considered

1. **Inject `dpdx`/`dpdy(in.world_pos)` unconditionally into `scenemodel`'s base lit fragment shaders.**
   - Strongest argument: avoids compiling a separate shader module for `FlatShading` parts and handles flat shading purely via a uniform bit.
   - Why rejected: `scenemodel`'s clearcoat-mapped lit shader budget test (`TestClearcoatMappedShadersCompileAndRespectBudgets`) explicitly forbids screen-space derivative calls in the default lit shader, and adding them to every variant adds bytes close to the 65,536-byte lit-decal shader ceiling. Lazy transformation on `m.FlatShading` keeps default shaders unchanged and zero-overhead.
2. **Add a new uniform field to `PBRDrawUniform` (growing it beyond 224 bytes).**
   - Strongest argument: avoids shifting `decalOwnerShift` from 19 to 23.
   - Why rejected: `PBRDrawUniformSize` is asserted to remain 224 bytes across `render3d` and `scenemodel` tests and custom shader contracts. Packing 4 bits into `visibility.y` bits 19..22 keeps `PBRDrawUniformSize == 224` and still leaves 255 decal owner tags (~4x `MaxLitDecals = 64`).

## Consequences

- Default materials incur zero extra pipeline compilations, zero shader size regressions, and zero `dpdx`/`dpdy` overhead in `scenemodel`.
- Custom `PipelineRenderState` variants in `scenemodel` are lazily created on first draw and deterministically released in `Renderer.Close()`, while materials differing only in `Stencil.Reference` or `BlendConstant` share a single GPU pipeline.
- `scenemodel` parts with non-default render flags or `PipelineRenderState` opt out of automatic instanced batching so per-part render state and shader flags are always honored accurately.

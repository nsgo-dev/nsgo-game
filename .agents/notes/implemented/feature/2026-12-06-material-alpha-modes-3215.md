# Agent Note: Material file alpha modes (opaque, cutout, hash, blend)

Status: implemented

## Problem

`resource.Material.Alpha` (`alpha.mode` and `alpha.cutoff`) has parsed and validated since [material file maps](../architecture/2026-11-29-material-file-maps-1384.md), but `scenemodel.MaterialFromFile` ignored it and inferred `AlphaBlend` solely from `baseColor` alpha times `opacity < 1`. As a result, `alpha: {mode: cutout, cutoff: 0.5}` rendered as an opaque quad, `alpha: {mode: blend}` on a textured material with `opacity: 1` stayed opaque, `alpha: {mode: opaque}` with `opacity < 1` still blended, and `alpha: {mode: hash}` had no renderer path in `scenemodel` or `render3d` PBR shaders.

## Decision

Map `rm.Alpha` in `scenemodel.MaterialFromFile`:

- Omitted `alpha.mode` keeps legacy behavior (`AlphaBlend` when `baseColor.a * opacity < 1`, `AlphaOpaque` otherwise).
- `opaque` forces `AlphaOpaque` even when `baseColor.a * opacity < 1`.
- `cutout` sets `AlphaMask` with `AlphaCutoff` from `alpha.cutoff` (defaulting to `0.5` when nil).
- `hash` keeps `AlphaOpaque` and sets a new `scenemodel.Material.AlphaHash` bool so `DrawPipeline` keeps the part on the opaque, depth-writing pipeline while `render3d.AlphaMode` and glTF switches stay unchanged.
- `blend` forces `AlphaBlend` even at `baseColor.a * opacity == 1` so texture alpha blends over the backdrop.
- `alpha.cutoff` remains validated in `[0, 1]` and is ignored for modes other than `cutout`, letting authors switch modes without deleting the threshold.

Both `Built.AppendDrawItems` and `Renderer.Prepare` assign `DrawItem.Blend` via `drawBlendMode`, routing `cutout` and `hash` to `render3d.BlendAlphaMask` (opaque, depth-writing pass sorted after solid opaque geometry and included in shadow passes, matching `render3d.BillboardHash`) and `blend` to `render3d.BlendAlphaBlend`.

Alpha-hash encoding reuses unused bits of existing 16-byte-aligned uniform blocks, keeping uniform buffer sizes unchanged:

- `render3d.PBRDrawUniform.AlphaHash` sets bit 16 (`0x10000`) of `visibility.y` (offset 180), leaving the low 16 bits for the visibility-range dissolve factor (`0..65535`), `visibility.z` (offset 184) untouched for `ObjectID`, and `visibility.w` (offset 188) untouched for `scenemodel`'s occlusion strength. `LightWGSL` defines `alpha_hash_threshold(frag_xy)` using interleaved gradient noise (`fract(52.9829189 * fract(dot(floor(frag_xy), vec2(0.06711056, 0.00583715))))`), matching `bb_alpha_hash` in `billboard_batch.go`. `scenemodel`'s lit (including normal-mapped), linear, material-unlit, unlit, auxiliary AOV (depth/normal/object-ID), SSR normal+roughness, fallback and foliage fragment bodies (plus `LitPBRWGSL`, shadowed, CSM and clustered variants) discard when `(visibility.y & 65536u) != 0u && base.a <= alpha_hash_threshold(in.clip.xy)`, and mask `visibility.y & 65535u` when reading visibility dissolve.
- `render3d.MaterialUniforms.AlphaHash` populates from `Material.Features.AlphaHash != nil && AlphaMode != AlphaBlend` and writes `1` into `material.visibility.z` (offset 72). `MaterialBindingsWGSL`, `PBRLightmapWGSL`, `ibl_hdr.go` and `ExtendedMaterial*WGSL` apply the same interleaved gradient noise discard, and `scenemodel`'s lightmap path sets `Features.AlphaHash` for hashed parts.

Shadow passes (`RecordShadows`) include `opaque`, `cutout` and `hash` casters and skip `blend` casters as before. Shadow depth maps remain vertex-only (opaque silhouette) because NSGo's WGSL compiler (`internal/shader/wgsl/pipeline.go`) currently requires every `@fragment` entry point to return a color value and WebGPU (`internal/platform/web/gpu_webgpu.go`) injects a default surface color target when `len(desc.Targets) == 0` with a fragment shader, preventing portable depth-only alpha-discard fragment shaders.

## Alternatives considered

- Adding `AlphaHash` to `render3d.AlphaMode`: would break exhaustive switches and glTF `AlphaMode` invariants across `render3d` where `AlphaMode` mirrors glTF 2.0's three modes. Keeping `AlphaHash` orthogonal (`scenemodel.Material.AlphaHash` and `render3d.MaterialFeatures.AlphaHash`) leaves glTF and pipeline IDs untouched.
- Reusing `visibility_dither_threshold` (4x4 Bayer matrix) for alpha hashing: produces visible 4x4 screen-door periodicity and correlates with `visibilityRange` fading when both are active on the same object. Interleaved gradient noise is deterministic, byte-identical across runs, matches `bb_alpha_hash`, and stays uncorrelated with the Bayer visibility fade.
- Rejecting `alpha.cutoff` when `alpha.mode` is not `cutout`: would break existing material files and make toggling `mode` in YAML error-prone. Documenting it as ignored outside `cutout` matches glTF's `alphaCutoff` convention.

## Consequences

All four `alpha.mode` values work end-to-end from `.material.yaml` through `scenemodel.Build` and `scenemodel.Renderer` on primitives, CSG, glTF `model` material overrides, lightmapped parts and terrain foliage, with zero uniform buffer growth and no change to existing goldens. Per-texel alpha-tested shadows for `cutout` and `hash` wait on upstream NSGo support for void fragment shaders in depth-only render passes.

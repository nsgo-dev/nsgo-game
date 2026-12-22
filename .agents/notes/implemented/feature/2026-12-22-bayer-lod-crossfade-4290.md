# Agent Note: Complementary Bayer-dithered LOD cross-fade

Status: implemented

## Problem

`render3d.SelectLOD` and `render3d.Queue.BuildWithLODViewProj` performed discrete single-level LOD switching (with optional hysteresis), causing visible silhouette popping on hero props and landmarks (#4290). Although `render3d` and `scenemodel` already supported 4x4 Bayer screen-door dithering via `ResolvedDraw.Fade` and `visibility.y` bits 0..15 (`encodeDissolveU16`), dithering was only wired to `VisibilityRange` cutoffs and lacked an inverted threshold mode needed to partition pixels cleanly between two overlapping opaque LOD meshes with zero background holes.

## Decision

Smooth LOD cross-fading is implemented end-to-end across `pkg/render3d` and `pkg/scenemodel` using complementary 4x4 Bayer screen-door dithering:

- **Selection & Queue (`pkg/render3d/lod.go`, `pkg/render3d/queue.go`)**:
  - `LODLevel.CrossFade` and `Queue.LODCrossFade` accept a relative transition band width clamped to `[0, 0.5]` (zero by default, preserving discrete `SelectLOD` behavior identically).
  - `SelectLODCrossFade` returns a `LODCrossFadeSelection` with one level outside transition bands and two adjacent levels `(idx, 1-t)` and `(idx+1, t)` inside `[max(MaxDistance*(1-w), prevMaxDistance), MaxDistance]` (distance) or `[MinScreenRatio, min(MinScreenRatio*(1+w), prevMinScreenRatio, 1)]` (screen ratio), taking `max(tDist, tRatio)` when both metrics are active. Clamping each band against preceding thresholds prevents 3-way overlaps on closely spaced LOD chains while staying `C^0`-continuous across every threshold.
  - `Queue.BuildWithLODViewProj` emits two `ResolvedDraw` entries inside transition bands with `Fade` multiplied by any active `VisibilityRange` fade `v`: `(v*(1-t), InvertDither: false)` and `(v*t, InvertDither: true)`. Because `v*(1-t) <= 1 - v*t` for all `v in (0, 1]`, the two Bayer pixel subsets never overlap and cover exact fraction `v` (1.0 with zero background holes when `v == 1`). `RenderStats.VisibleItems` counts surviving input `DrawItem`s once so `VisibleItems + CulledItems == TotalItems` holds during cross-fade, while `OpaqueDraws` / `TransparentDraws` count emitted draws. `canInstanceTogether` compares `InvertDither` so opposite-polarity draws never merge into one `InstanceBatch`.
- **Uniform wire layout & hole-free quantization (`pkg/render3d/visibility.go`, `pkg/render3d/light.go`, `pkg/render3d/shadow.go`, `pkg/render3d/csm.go`, `pkg/render3d/local_shadows.go`, `pkg/render3d/spot_shadow_atlas.go`, `pkg/render3d/clustered.go`, `pkg/render3d/material.go`, `pkg/render3d/material_ext.go`, `pkg/render3d/pbr_lightmap.go`, `pkg/render3d/ibl_hdr.go`)**:
  - `InvertDither` is packed in bit 31 (`0x80000000`) of `visibility.y` on both `PBRDrawUniform` and `MaterialUniforms` only when the low 16-bit dissolve value is non-zero, leaving bits 0..15 dissolve (`0..65535`), bit 16 (`AlphaHash`), and bit 17 (`Triplanar`) undisturbed (`InvertDither == false` is 100% bit-identical). `pkg/scenemodel/decal_lit.go` masks `(visibility.y & 0x7fffffffu) >> 18u` and caps `maxDecalOwnerTag = 1<<(31-decalOwnerShift) - 1` (8191) so lit decal self-exclusion stays exact on inverted cross-fade draws.
  - Standard dissolve encodes `dA = encodeDissolveU16(fadeA)` while inverted dissolve derives `dB = 65535 - encodeDissolveU16(1 - fadeB)` directly from the same float32 complement `1 - fadeB`, guaranteeing `dA + dB == 65535` across every single IEEE-754 `float32` value `t in (0, 1)` (eliminating all float32 rounding gaps across Bayer thresholds). Shaders evaluate `visibility_dither_discard` (or the matching bit-31 check in standalone material/IBL/depth/SSR/outline shaders) with `cutoff = 1.0 - f32(65535u - vis_dissolve) / 65535.0` when bit 31 is set, producing bit-identical cutoffs and exact logical negation (`threshold < cutoff` vs `cutoff <= threshold`) across all 16 Bayer cells.
- **Renderer integration (`pkg/scenemodel/renderer.go`, `pkg/scenemodel/dynamic.go`, `pkg/scenemodel/ssao.go`, `pkg/scenemodel/ssr.go`, `pkg/scenemodel/transmission.go`, `pkg/scenemodel/outline.go`, `pkg/scenemodel/toon.go`)**:
  - `RendererOptions.LODCrossFade` configures `r.queue.LODCrossFade`.
  - Fragment shaders across the main, auxiliary, depth/SSAO, SSR, transmission, outline, and toon/MToon passes evaluate bit 31 while preserving the exact `\tlet vis_dissolve = pbr_draw.visibility.y & 65535u;` line anchored by `pkg/scenemodel/renderer_terrain.go`.
  - `partRecord.crossFade` lazily holds a secondary `partDraw` uniform buffer pair for parts currently emitting an inverted cross-fade draw; `r.partDrawFor(pr, rd)` selects it across all passes, `releasePart` frees it on both `Renderer.Remove` and `Renderer.Close` with accurate `residentBufferBytes` accounting, and baked lightmap draws skip `rd.InvertDither` to avoid double-drawing `pr.lmMesh`.

## Alternatives considered

- **Packing `InvertDither` into bit 18 (`1 << 18`) of `visibility.y`**: Rejected because `pkg/scenemodel/decal_lit.go` already claims bits 18..31 (`decalOwnerShift = 18`) for lit decal owner tags (`tag >= 1`); bit 18 would collide immediately on the first lit decal in a scene.
- **Shrinking `vis_dissolve` from 16 bits to 15 bits and using bit 15 (`0x8000`) for `InvertDither`**: Rejected because other shaders outside this change's file scope (`toon.go`, `ssao.go`, `ssr.go`, `shadow.go`, `csm.go`, `clustered.go`) divide `visibility.y & 65535u` by `65535.0` and would misread normal `VisibilityRange` fades.
- **Using centered transition bands `[D_i*(1-w/2), D_i*(1+w/2)]`**: Rejected because finer LOD meshes would remain drawn past their declared `MaxDistance` and closely spaced thresholds could produce 3-way overlaps that 2-way complementary Bayer masks cannot partition cleanly.
- **Using `math.Round((1 - fade) * 65535)` symmetrically for both normal and inverted draws**: Rejected because at exact half-integers such as `t = 63487.5/65535`, both sides round away from zero (`dA + dB = 65536`), opening a 1-step gap that straddles a 4x4 Bayer threshold and leaves a background hole.

## Consequences

- **Benefits**: Smooth, hole-free, zero-overlap LOD cross-fading in opaque passes without alpha blending; 100% bit-identical backward compatibility when `CrossFade == 0` / `InvertDither == false`; zero steady-state heap allocations in `Queue.Build`; clean composition with `VisibilityRange` fades and `scenemodel.Renderer` lifecycle.
- **Costs**: Parts actively inside a transition band render both adjacent LOD meshes (doubling draw calls and lazily caching a secondary `partDraw` uniform buffer pair on `partRecord.crossFade` until `Remove` or `Close`), and reserving bit 31 of `visibility.y` reduces `decal_lit.go`'s owner tag space from 14 bits (16,383) to 13 bits (8,191), still well above `MaxLitDecals == 64`.

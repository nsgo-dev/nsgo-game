# Agent Note: Complementary Bayer-dithered LOD cross-fade

Status: implemented

## Problem

`render3d.SelectLOD` and `render3d.Queue.BuildWithLODViewProj` performed discrete single-level LOD switching (with optional hysteresis), causing visible silhouette popping on hero props and landmarks (#4290). Although `render3d` and `scenemodel` already supported 4x4 Bayer screen-door dithering via `ResolvedDraw.Fade` and `visibility.y` bits 0..15 (`encodeDissolveU16`), dithering was only wired to `VisibilityRange` cutoffs and lacked an inverted threshold mode needed to partition pixels cleanly between two overlapping opaque LOD meshes with zero background holes.

## Decision

Smooth LOD cross-fading is implemented end-to-end across `pkg/render3d` and `pkg/scenemodel` using complementary 4x4 Bayer screen-door dithering:

- **Selection & Queue (`pkg/render3d/lod.go`, `pkg/render3d/queue.go`)**:
  - `LODLevel.CrossFade` and `Queue.LODCrossFade` accept a relative transition band width clamped to `[0, 0.5]` (zero by default, preserving discrete `SelectLOD` behavior identically).
  - `SelectLODCrossFade` returns a `LODCrossFadeSelection` with one level outside transition bands and two adjacent levels `(idx, 1-t)` and `(idx+1, t)` inside `[max(MaxDistance*(1-w), prevMaxDistance), MaxDistance]` (distance) or `[MinScreenRatio, min(MinScreenRatio*(1+w), prevMinScreenRatio, 1)]` (screen ratio), taking `max(tDist, tRatio)` when both metrics are active. Clamping each band against preceding thresholds prevents 3-way overlaps on closely spaced LOD chains while staying `C^0`-continuous across every threshold.
  - `Queue.BuildWithLODViewProj` emits two `ResolvedDraw` entries inside transition bands with `Fade` multiplied by any active `VisibilityRange` fade `v`: `(v*(1-t), InvertDither: false)` and `(v*t, InvertDither: true)`. Because `v*(1-t) <= 1 - v*t` for all `v in (0, 1]`, the two Bayer pixel subsets never overlap and cover exact fraction `v` (1.0 with zero background holes when `v == 1`). `canInstanceTogether` compares `InvertDither` so opposite-polarity draws never merge into one `InstanceBatch`.
- **Uniform wire layout & hole-free quantization (`pkg/render3d/visibility.go`, `pkg/render3d/light.go`, `pkg/render3d/material.go`, `pkg/render3d/material_ext.go`, `pkg/render3d/pbr_lightmap.go`)**:
  - `InvertDither` is packed in bit 31 (`0x80000000`) of `visibility.y` on both `PBRDrawUniform` and `MaterialUniforms`, leaving low 16-bit dissolve (`0..65535`), bit 16 (`AlphaHash`), bit 17 (`Triplanar`), and `scenemodel/decal_lit.go`'s decal owner tags starting at bit 18 (`decalOwnerShift = 18`) undisturbed for all existing scenes (`InvertDither == false` is 100% bit-identical).
  - Standard dissolve encodes `dA = round((1 - fadeA) * 65535)` while inverted dissolve encodes `dB = 65535 - round(fadeB * 65535)`, guaranteeing `dA + dB == 65535` for every `t in (0, 1)` (eliminating half-integer `math.Round` rounding gaps where both draws could otherwise discard the same pixel near a Bayer threshold). Shaders evaluate `visibility_dither_discard` with `cutoff = 1.0 - f32(65535u - vis_dissolve) / 65535.0` when bit 31 is set, producing bit-identical cutoffs and exact logical negation (`threshold < cutoff` vs `cutoff <= threshold`) across all 16 Bayer cells.
- **Renderer integration (`pkg/scenemodel/renderer.go`)**:
  - `RendererOptions.LODCrossFade` configures `r.queue.LODCrossFade`.
  - Fragment shaders call `visibility_dither_discard` while preserving the exact `\tlet vis_dissolve = pbr_draw.visibility.y & 65535u;` line anchored by `pkg/scenemodel/renderer_terrain.go`.
  - `Renderer.crossFadeDraws` lazily holds a secondary `partDraw` uniform buffer pair per cross-fading `rd.ID` so primary and secondary LOD draws uploaded during `Prepare` never overwrite each other's `Fade` and `InvertDither` before `Draw`, and releases all entries in `Renderer.Close`.

## Alternatives considered

- **Packing `InvertDither` into bit 18 (`1 << 18`) of `visibility.y`**: Rejected because `pkg/scenemodel/decal_lit.go` already claims bits 18..31 (`decalOwnerShift = 18`) for lit decal owner tags (`tag >= 1`); bit 18 would collide immediately on the first lit decal in a scene.
- **Shrinking `vis_dissolve` from 16 bits to 15 bits and using bit 15 (`0x8000`) for `InvertDither`**: Rejected because other shaders outside this change's file scope (`toon.go`, `ssao.go`, `ssr.go`, `shadow.go`, `csm.go`, `clustered.go`) divide `visibility.y & 65535u` by `65535.0` and would misread normal `VisibilityRange` fades.
- **Using centered transition bands `[D_i*(1-w/2), D_i*(1+w/2)]`**: Rejected because finer LOD meshes would remain drawn past their declared `MaxDistance` and closely spaced thresholds could produce 3-way overlaps that 2-way complementary Bayer masks cannot partition cleanly.
- **Using `math.Round((1 - fade) * 65535)` symmetrically for both normal and inverted draws**: Rejected because at exact half-integers such as `t = 63487.5/65535`, both sides round away from zero (`dA + dB = 65536`), opening a 1-step gap that straddles a 4x4 Bayer threshold and leaves a background hole.

## Consequences

- **Benefits**: Smooth, hole-free, zero-overlap LOD cross-fading in opaque passes without alpha blending; 100% bit-identical backward compatibility when `CrossFade == 0` / `InvertDither == false`; zero steady-state heap allocations in `Queue.Build`; clean composition with `VisibilityRange` fades and `scenemodel.Renderer` lifecycle.
- **Costs**: Parts actively inside a transition band render both adjacent LOD meshes (doubling draw calls and per-part GPU uniform buffers lazily cached in `scenemodel.Renderer.crossFadeDraws` until `Close`); scenes with `>= 8192` lit decals would share bit 31 of `visibility.y` (unreachable in practice since `MaxLitDecals == 64`), and auxiliary/toon/shadow passes outside `renderer.go` ignore bit 31 until wired separately.

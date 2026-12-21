# Agent Note: GPU 1D shadow maps (PCF5/PCF13), GPU shadowed NormalSprite, and 2D occluder SDF

Status: implemented

## Problem

Soft 2D shadows and shadowed normal-mapped sprites in `pkg/lights2d` (introduced in [2D lighting light buffer, layer masks, soft shadows, GPU normal maps, and light2d v2](2026-12-02-lights2d-buffer-masks-normalmaps-1375.md)) hit three quality and performance cliffs (#4335):

1. `Light.ShadowSoftness > 0` computed 7 discrete CPU `VisibilityPolygon`s on a hexagonal ring and drew the light 7 times at `1/7` opacity, creating visible 7-band ghosting at larger softness values and 7× CPU raycast cost; `DirectionalLight.ShadowSoftness > 0` allocated 5–10 full-viewport `core.OffscreenCanvas` surfaces per directional light.
2. `normalMapKageSource` had no shadow-map texture input, forcing `NormalSprite.Draw` to drop back to per-pixel CPU raycasting whenever any shadow-casting light and occluder were present.
3. `pkg/lights2d` lacked an opt-in 2D occluder signed distance field texture for custom Kage shaders (raymarched soft shadows, 2D AO, or 2D Radiance Cascades GI).

## Decision

Extend `pkg/lights2d` in place with zero new external dependencies while keeping `ShadowSoftness` 100% backward-compatible when `ShadowFilter == ShadowFilterNone`:

- **16-bit RG8 1D polar and linear shadow maps with PCF5/PCF13 (`pkg/lights2d/shadowmap.go`, `lights.go`)**:
  - Add `ShadowFilter` (`ShadowFilterNone`, `ShadowFilterPCF5`, `ShadowFilterPCF13`) and `ShadowFilterSmooth float32` on both `Light` and `DirectionalLight`.
  - Rasterize occluder segments into compact 1024-texel 1D textures (`1024×1` polar for `Light`, `1024×2` linear storing `(fStart, fEnd)` for `DirectionalLight` with `clipDownwind = true` so offscreen downwind occluders never shadow sunlit pixels or collapse precision, plus an explicit `fStart >= 0.999` empty-column sentinel). Normalized distances in `[0, 1]` are encoded as 16-bit RG8 with `A = 255` (premultiplied-safe); NSGo's Kage `imageNAt` compiles to exact integer texel fetch across MSL, GLSL, GLES, and HLSL, so high/low byte carries are never corrupted by hardware filtering.
  - Polar segment rasterization iterates only the angular bins covered by each segment via precomputed `polarCosLUT`/`polarSinLUT` tables and wraps bin indices cleanly across the `±π` seam.
  - PCF5 (5-tap weighted) and PCF13 (13-tap Gaussian) evaluate per-tap sub-texel linear interpolation (`mix(cmp(x0), cmp(x0+1), fract)`) with wrapped polar indices (`wrapIdx`) and self-shadowing bias (directional min bias `4/65535` so bias stays sub-pixel when upwind occluders are distant), producing smooth monotonic penumbras without banding. On `DirectionalLight`, `ShadowFilterSmooth` is converted from world points per tap into shadow-map texels (`smooth * shadowMapWidth / pSpan`) so `Scene.Draw`, `NormalSprite.Draw`, and `EvaluateAt` (which projects a tight local window around the query point) share identical physical penumbra widths regardless of viewport or sprite size.
  - `Scene.Draw` renders filtered lights with lazily compiled Kage shaders (`pointLightShadowShader`, `dirLightShadowShader`) via `Drawing.DrawShader` with zero per-directional-light offscreen canvases, passing unclamped `Intensity`/`Energy > 1` into `BlendMix`/non-`Lighter` passes and multi-passing `CompositeLighter`/`BlendSubtract` up to `4.0`. On `nsgo_noshader` builds it falls back deterministically to CPU rasterization of the same 1D shadow map, PCF kernel, and multi-pass intensity scaling (capped at `1024×1024` to guard against OOM, and delegating non-`Pixels` cookie sources to visibility-clipped `drawTexturedLight`). `Scene.EvaluateAtMask` and `Scene.bufferHash` share the same filter evaluation and cache keys.
- **GPU shadowed `NormalSprite` via `image2` shadow atlas (`pkg/lights2d/normalmap_gpu.go`, `normalmap.go`)**:
  - Extend `normalMapKageSource` with a 1D shadow-distance atlas on `image2` (1 row per active shadow-casting point/spot light, 2 rows per active shadow-casting directional light; 1×1 default white pixel when no shadows are active) and per-light shadow parameter uniforms (~2.5 KB total uniforms, well under Metal's 4 KB `setFragmentBytes` limit).
  - Remove the blanket CPU shadow fallback in `NormalSprite.Draw` so shadowed sprites stay on the GPU Kage path within `MaxGPUNormalLights` (32) and `MaxGPUDirectionalLights` (4). `gpuNormalSpriteCache` caches immutable (`Frozen: true`) shadow atlases by content hash and allocates a fresh `*image.RGBA` on cache miss so earlier draw ops recorded into the same `core.Drawing` are never mutated in place.
  - CPU `ShadeNormalMapWithOccluders` and `NormalSprite.ImageSource` evaluate the same 1D shadow-map PCF5/PCF13 filter when `ShadowFilter != ShadowFilterNone` so GPU and CPU parity holds for hard and filtered shadows alike.
- **Opt-in 2D occluder SDF (`pkg/lights2d/sdf.go`)**:
  - `Scene.BuildOccluderSDF(bounds core.Bounds, resolution int) *OccluderSDF` computes exact Euclidean distances to occluder segments (with AABB lower-bound rejection) and classifies interior points of closed polygons (`RectOccluder`, `PolygonOccluder`) negative via even-odd ray casting while leaving open `SegmentOccluder` chains non-negative.
  - Resolution is clamped to `MaxOccluderSDFResolution = 1024` (preserving `bounds` aspect ratio) to prevent OOM; invalid/non-finite/empty bounds or `resolution <= 0` return `nil`; empty occluders fill with `+MaxDist`.
  - `OccluderSDF.ImageSource()` encodes `norm = clamp(0.5 + 0.5*(dist/MaxDist), 0, 1)` into 16-bit RG8 (plus 8-bit preview in B and `A = 255`, `Frozen: true`) so custom Kage shaders decode exact signed distance via `((tex.r*65280.0 + tex.g*255.0)/65535.0*2.0 - 1.0) * MaxDist`. `SampleSDF(x, y)` provides bilinearly interpolated CPU queries with finite out-of-bounds clamping and exterior distance extension.

## Alternatives considered

### 8-bit single-channel shadow distance encoding instead of 16-bit RG8

Storing normalized distance in a single 8-bit channel (`R`) simplifies shader decoding to `tex.r`, but limits precision to `reach / 255` (~1.2 px quantization error at `Radius = 300`), causing visible shadow acne or light leaks on thin 4 px walls. Packing 16-bit normalized distance into RG8 with `A = 255` delivers `reach / 65535` precision (~0.005 px at `Radius = 300`) with zero premultiplied-alpha distortion because NSGo's Kage `imageNAt` performs exact integer texel fetch.

### Replacing `ShadowSoftness` directly with PCF5/PCF13

Silently routing `ShadowSoftness > 0` through Kage shaders in `Scene.Draw` would break backward compatibility for existing tests and callers inspecting visibility-polygon draw ops or relying on `ShadowSoftness`'s world-point emitter-radius geometry. Adding explicit `ShadowFilter` and `ShadowFilterSmooth` fields preserves existing `ShadowSoftness` behavior when `ShadowFilter == ShadowFilterNone` while letting callers opt into GPU 1D shadow maps.

### Jump Flooding Algorithm (JFA) approximation for `BuildOccluderSDF`

Approximate grid JFA is faster on very large grids, but produces pixel-quantization errors near diagonal edges and requires seeding polygon interiors separately. Because `BuildOccluderSDF` is opt-in and capped at `MaxOccluderSDFResolution = 1024`, exact segment projection with AABB lower-bound rejection is simple, deterministic, pure Go, and exact to sub-pixel precision on arbitrary polygons and open segment chains.

## Consequences

- **Benefits**: Smooth, banding-free PCF5/PCF13 soft shadows on point, spot, cookie, and directional lights without 7-pass visibility-polygon ghosting or 5–10 viewport offscreen canvases; `NormalSprite.Draw` stays on the GPU even in shadowed dungeons with tight CPU parity; custom 2D shaders gain a high-precision 16-bit signed distance field texture; `nsgo_noshader` builds retain deterministic CPU fallbacks for every feature.
- **Costs**: `normalMapKageSource` uniform payload grows from ~1.7 KB to ~2.5 KB and binds a third texture slot (`image2`); directional 1D linear shadow maps with `MaxDistance > 0` represent each perpendicular column by a single `[fStart, fEnd + MaxDistance]` interval (exact for single walls, overlapping walls, and clipped `NormalSprite` corridors; two widely separated walls in the same column merge into one span in `Scene.Draw`); `BuildOccluderSDF` is CPU-computed and intended to be cached/rebuilt when occluders change rather than called every frame at `1024×1024`.

## Verification

- `gofmt -l ./pkg/lights2d`
- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go tool nsgo check ./pkg/lights2d/...`
- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go tool nsgo test ./pkg/lights2d/... -- -race`
- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go tool nsgo test ./pkg/lights2d/... -- -tags nsgo_noshader -race`
- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./pkg/lights2d/...`
- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go run ./tools/gameschema -check`
- `GOCACHE="$HOME/Library/Caches/go-build" go run ./tools/changelog check`
- `GOCACHE="$HOME/Library/Caches/go-build" GOMAXPROCS=2 go tool nsgo test ./internal/repocheck -- -run 'TestAgentSkillValid|TestNoPrivateFindings|TestStabilityTable|TestPackageCatalog|TestFormatPackagesRunConformance|TestDocGoSamples|TestCLI'`
- `bun .agents/skills/write-notes-like-deepseek/scripts/verify-{agent-note-tree,agent-note-format,archived-agent-notes}.ts`

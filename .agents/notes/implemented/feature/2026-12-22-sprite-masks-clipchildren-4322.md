# Agent Note: Alpha/Inverse/Path Masks, Godot-Style clipChildren, and Softraster Blend/Clip Parity

Status: implemented

## Problem

2D masking, compositing, and deterministic CPU testing across `pkg/sprite`, `pkg/scene`, `pkg/sceneformat`, and `pkg/softraster` had four linked gaps (#4322):

1. `sprite.Mask` only supported hard geometric positive masks (`Rect`, `Circle`, `Ellipse`, `Polygon`) and lacked rounded rectangles, arbitrary `*core.Path` fill-rule masks, soft alpha/texture masks, and inverse cutout masks.
2. `scene.Layer` had no `Mask` and only honored `Blend` when `Isolate` or `CacheAsTexture` was enabled; `sprite.Line` and `sprite.Polygon` lacked `Blend` and `Mask`; and `sceneformat` lacked Godot-style `clipChildren` (`only` / `andDraw`) as well as consistent `ObjectDoc.Material.Blend` propagation across `line2d`, `polygon2d`, `mesh2d`, `tiling_sprite`, `nineslice`, `graphics2d`, skeletons, and particles.
3. `softraster.RenderOps` only implemented `CompositeSourceOver` and `CompositeLighter` and ignored `DrawClip` / `Drawing.ClipPath` and Bezier curves (`DrawQuadTo` / `DrawCubicTo`), making pixel-exact headless verification of blend modes, path clips, `AlphaMask`, and `clipChildren` impossible.

## Decision

### Extended `sprite.Mask` and drawable `Blend` / `Mask` (`pkg/sprite`)

- `sprite.Mask` adds `Inverse bool` along with `RoundRectMask(bounds, radius)`, `PathMask(path, rule)`, `AlphaMask(src, dst)`, and `InvertMask(m)`.
- Normal geometric masks (`Rect`, `RoundRect`, `Circle`, `Ellipse`, `Polygon`, `Path`) continue to emit direct `core.Drawing` clip operations with zero offscreen allocations.
- Inverted geometric masks (`Rect`, `RoundRect`, `Circle`, `Ellipse`, and `EvenOdd` `Path`) emit a single `EvenOdd` clip combining a large outer box (`[-1e6, 1e6]`) with the inner shape so the shape punches a clean transparent hole without an offscreen pass.
- `AlphaMask` (both normal and inverse), inverted `PolygonMask`, and inverted `NonZero` `PathMask` render masked content into a reusable mutex-guarded `core.OffscreenCanvas` (reusing `spriteFilterOffscreenIDBase = 1<<60` via `nextSpriteFilterOffscreenID` / `nextSpriteFilterOffscreenVer` for zero offscreen surface leaks and race safety), then apply `CompositeDestinationIn` (normal) or `CompositeDestinationOut` (inverse) with the alpha image or filled shape before blitting back onto the target drawing.
- `Mask.Contains` evaluates all seven mask kinds, `Inverse`, and in-memory `AlphaMask` alpha sampling (supporting `Pixels`), and `sprite.Line` / `sprite.Polygon` gain `Blend` and `Mask` fields routed through `DrawMasked` and `Save`/`SetComposite`/`Restore`.

### Layer `Mask`/`Blend`, Godot-style `clipChildren`, and 2D drawable `Blend` (`pkg/scene`, `pkg/sceneformat`)

- `scene.Layer` adds `Mask *sprite.Mask`, applied in layer coordinates during `drawLayerContent` (composing cleanly with `Isolate`, `Filters`, and `CacheAsTexture`) and checked in `Scene.walkHits`. Non-isolated layers now honor `Layer.Blend` directly via `Save`/`SetComposite`/`Restore`.
- `sceneformat.ObjectDoc` and `ObjectOverride` add `ClipChildren ClipChildrenMode` (`""` / `"disabled"`, `"only"`, `"andDraw"`), wired through strict YAML validation, `Clone`, `Resolve`, `Merge`, `PartitionScene`, and generated JSON schemas (`tools/gameschema`).
- During `BuiltScene.Draw`, an object with `clipChildren: only` or `andDraw` builds an isolated offscreen subtree using the `builtSceneCanvasGroupOffscreenBase` offscreen namespace (`(1<<63)|(1<<61)` from [CanvasGroup Offscreen Subtree Compositing, CacheAsTexture, and Mid-Frame BackBufferCopy](2026-12-21-scene-canvasgroup-cache-backbuffer-4321.md)):
  - The parent's mask silhouette draws at full mask opacity (`pushMaskSilhouetteAppearance`) while preserving inherited `WorldAlpha` / `Modulate` on children only once (avoiding double-multiplication).
  - Child subtrees draw into a bounded offscreen buffer and are masked by the parent silhouette via `CompositeDestinationIn`; `"only"` blits only the masked children, while `"andDraw"` draws the parent first and composites the clipped children on top.
  - `BuiltScene.HitTest` / `HitTestAll` restrict descendant hits to points contained by the clipping parent (and skip the parent itself as a hit target under `"only"` unless a child hits).
- `line2d` and `polygon2d` add optional `blend` fields, and `ObjectDoc.Material.BlendOp()` propagates across all 2D drawables (`sprite`, `line2d`, `polygon2d`, `mesh2d`, `tiling_sprite`, `nineslice`, `graphics2d`, skeletons, and particles) both at build time and in `syncMaterial`.

### W3C blend modes and polygon clipping in `softraster.RenderOps` (`pkg/softraster`)

- `pkg/softraster/blend.go` implements all 26 W3C Compositing & Blending Level 1 `core.CompositeOp` formulas (11 Porter-Duff operators, 11 separable Photoshop blend modes, and 4 non-separable HSL modes using W3C `lum`, `clipColor`, `setLum`, `sat`, and `setSat`) on premultiplied 8-bit RGBA with safe zero-alpha and division-by-zero handling.
- Unbounded Porter-Duff operators (`SourceIn`, `SourceOut`, `DestinationIn`, `DestinationAtop`, `Copy`) rasterize the incoming draw op into a temporary buffer and composite across every pixel inside the active clip region, matching Canvas 2D and NSGo's reference semantics so `AlphaMask` and `clipChildren` produce exact pixels.
- `RenderOps` adds `DrawQuadTo` / `DrawCubicTo` recursive Bezier flattening and scanline `DrawClip` / `Drawing.ClipPath` supporting both `NonZero` and `EvenOdd` fill rules, transforms, nested intersection, and `Save`/`Restore` stack restoration via immutable cropped `*clipMask` instances (fast axis-aligned rect path plus bitmask path for arbitrary polygons/curves).

## Alternatives considered

### Putting `AlphaMask` and `Inverse` solely in GPU shaders

Using a Kage fragment shader for `AlphaMask` and `clipChildren` would avoid a temporary offscreen pass on GPU backends. Rejected because `-tags nsgo_noshader` targets and headless `softraster.RenderOps` tests do not execute Kage shaders, whereas `core.OffscreenCanvas` with `CompositeDestinationIn` / `CompositeDestinationOut` uses standard NSGo Canvas 2D primitives supported uniformly across native GPU/CPU backends and `softraster`.

### Using `EvenOdd` outer-rect punch for inverted `NonZero` `PathMask`

Reusing the zero-offscreen `EvenOdd` outer-rect clip for inverted `NonZero` paths would avoid an offscreen pass. Rejected because switching a self-overlapping `NonZero` path to `EvenOdd` flips internal overlapping regions from solid to hollow, breaking fill-rule fidelity. Using `CompositeDestinationOut` over an offscreen canvas preserves exact `NonZero` winding semantics while keeping `EvenOdd` and simple convex/simple geometric masks on the zero-offscreen fast path.

### Modifying `softraster.Rasterize` instead of `softraster.RenderOps`

Adding all 26 W3C blend modes and offscreen compositing to `softraster.Rasterize` was considered, but per [Move the software 2D rasterizers into pkg/softraster](../architecture/2026-12-09-softraster-package.md), `RenderOps` already owns offscreen drawing playback, vertices, ellipses, round rects, and `gametest.RenderOps` pixel goldens. Completing W3C compositing, Bezier flattening, and `DrawClip` in `RenderOps` gives full feature parity without disturbing `Rasterize`'s MCP/storecapture golden output.

## Consequences

- **Benefits**: Games and YAML scenes gain soft alpha feathering masks, arbitrary path and inverse cutout masks, layer masks/blends, Godot-style `clipChildren` (`only` and `andDraw`), consistent 2D blend propagation, and full 26-mode W3C compositing plus `NonZero`/`EvenOdd` clipping in headless `softraster.RenderOps` tests.
- **Costs**: `AlphaMask`, inverted `NonZero` `PathMask`, and `clipChildren` allocate bounded per-frame offscreen passes proportional to the masked content bounds (reusing offscreen IDs across frames). Unbounded Porter-Duff ops in `RenderOps` evaluate every pixel within the active clip bounds; standard `CompositeSourceOver` and axis-aligned rect clips stay on fast paths with zero regression.
- **Verification**: Pixel-exact unit and race tests across `pkg/softraster`, `pkg/sprite`, `pkg/scene`, and `pkg/sceneformat`, `go tool nsgo check`, `tools/gameschema -check`, `GOOS=js GOARCH=wasm go build`, `staticcheck`, `tools/changelog check`, `internal/repocheck`, and agent-note verification scripts.

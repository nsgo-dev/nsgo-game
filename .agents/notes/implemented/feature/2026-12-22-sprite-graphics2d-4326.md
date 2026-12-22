# Agent Note: Retained 2D vector Graphics API and `sceneformat` `graphics2d`

Status: implemented

## Problem

Retained 2D vector drawables in `pkg/sprite` and `pkg/sceneformat` were limited to straight-segment `Line` (`line2d`) and single-ring `Polygon` (`polygon2d`) triangle meshes (see [sprite line2d/polygon2d](2026-12-02-sprite-line2d-polygon2d.md)). Authoring resolution-independent icons, badges, shields, gauges, curved cutouts, and SVG paths required immediate-mode `core.Drawing` callbacks that could not be placed declaratively in `*.scene.yaml`, shared across multiple transformed instances without re-parsing geometry, or hit-tested in `BuiltScene`.

## Decision

`pkg/sprite` provides `GraphicsContext` (a shareable retained vector command list), `Graphics` (a transformed, styled instance referencing a `*GraphicsContext`), `GraphicsFill`, `GraphicsStroke`, and `ValidateSVGPath`. `pkg/sceneformat` adds a typed `ObjectDoc.Graphics2D` / `ObjectOverride.Graphics2D` (`yaml:"graphics2d,omitempty"`) field backed by `Graphics2DDoc`, built into `BuiltObject.Graphics`, interleaved in exact `BuiltLayer` Z order, and wired into `BuiltScene.Draw`, `RenderBuilt`, `BuiltScene.HitTest` / `HitTestAll`, `Resolve`, `Clone`, and `Merge`.

### Path representation, holes, and `softraster` parity

- **Native path replay via fundamental ops**: `GraphicsContext` compiles all primitives (`Rect`, `RoundRect`, `RoundRectCorners`, `Circle`, `Ellipse`, `RegularPoly`, `Star`, `Polygon`), explicit path ops (`MoveTo`, `LineTo`, `QuadTo`, `CubicTo`, `Arc`, `ArcTo`, `Close`), and SVG `d` paths into a flat slice of six vector path operations (`MoveTo`, `LineTo`, `QuadTo`, `CubicTo`, `Arc`, `Close`). Emitting `MoveTo`/`LineTo`/`CubicTo`/`Arc`/`Close` instead of `DrawRect`/`DrawRoundRect`/`DrawEllipse` keeps vectors resolution-independent on all native NSGo backends while guaranteeing that `softraster.Rasterize` (used by `sceneformat.RenderBuilt`) rasterizes rounded rectangles, ellipses, SVG arcs, and multi-subpath holes without skipping ops or separating rectangles from hole subpaths.
- **Exact hole winding**: `Hole()` marks subsequent subpaths in the pending path, and `Cut()` appends pending subpaths to the immediately preceding committed fill command. Hole subpaths whose signed area matches the outer subpath are reversed analytically across lines, quadratic/cubic Beziers, and arcs so both `core.NonZero` and `core.EvenOdd` carve holes cleanly without approximating curves.
- **Lock-free shared context caching**: `GraphicsContext` stores its lazily flattened bounds and hit-test geometry in an `atomic.Pointer[graphicsGeomCache]`, invalidated on context mutation. Multiple `Graphics` instances sharing one immutable `*GraphicsContext` can call `Draw`, `Bounds`, and `Contains` concurrently with zero data races and zero steady-state allocations on untinted non-dashed `Draw`.
- **Atomic SVG 1.1 / SVG 2 `d` parser**: `GraphicsContext.SVGPath` and `ValidateSVGPath` parse `M/m`, `L/l`, `H/h`, `V/v`, `C/c`, `S/s`, `Q/q`, `T/t`, `A/a`, and `Z/z` (including implicit repeated commands, compact sign/decimal/scientific numbers, compact arc flags such as `a5 5 0 0110 0`, smooth control-point reflection, and SVG F.6.5-F.6.6 endpoint-to-center elliptical arc conversion to cubic Beziers) into a temporary buffer before appending, so malformed paths never mutate the context.

### Declarative `sceneformat` `graphics2d`

- **Typed struct field on `ObjectDoc` and `ObjectOverride`**: `Graphics2D *Graphics2DDoc` lives directly on `ObjectDoc` and `ObjectOverride` (rather than inside the untyped `Components map[string]any`), so `yaml.Decoder.KnownFields(true)` refuses unknown keys at every nesting depth (shapes, subpaths, holes, fills, strokes, gradients, stops), `tools/gameschema` publishes exact JSON Schema definitions in `docs/public/schemas/scene.v*.json`, and `Resolve`, `Clone`, and `Merge` handle overrides and three-way merges directly.
- **Picking and Z-order integration**: `BuiltObject.Graphics` syncs world TRS, origin, alpha, tint, and visibility on `Build` and `Sync` (falling back cleanly to a `d.Transform(bo.World)` wrapper when a parent hierarchy introduces shear). `BuiltScene.HitTest` / `HitTestAll` delegate to `Graphics.Contains` (or `Graphics.Bounds` when `HitMode == HitBounds`) while honoring `EventMode` and `Visible` (see [scene pointer events and alpha picking](2026-12-22-scene-pointer-events-alpha-picking-4328.md)).

## Alternatives considered

### Storing `graphics2d` inside `ObjectDoc.Components` as a `ComponentType`

Putting `graphics2d` in `ObjectDoc.Components` would mirror `line2d` and `polygon2d`. Rejected because `ComponentType.Fields` only supports flat scalar and point-list field kinds, whereas `graphics2d` requires arbitrarily nested shapes, holes, gradients, color stops, and strokes with strict unknown-field rejection and JSON Schema validation; a typed `ObjectDoc.Graphics2D` field matches `CanvasGroup` and `BackBufferCopy` and gives compile-time safety and `KnownFields(true)` enforcement throughout.

### Tessellating all shapes into triangle meshes (`DrawVertices`)

Tessellating curves and strokes into `core.CanvasVertex` triangles like `sprite.Line` and `sprite.Polygon` would reuse `DrawVertices` everywhere. Rejected because `core.Drawing` natively supports resolution-independent Bezier paths, arcs, `FillEvenOdd`, linear/radial `CanvasGradient` fills and strokes, caps, joins, miter limits, and dashes; replaying native path commands stays crisp under arbitrary camera zoom and avoids per-gradient mesh tessellation complexity.

## Consequences

- **Benefits**: resolution-independent retained vector graphics shareable across transformed instances, complete SVG `d` path support, exact hole/stroke bounds and hit testing, headless `RenderBuilt` pixel parity, strict YAML validation and deterministic round-trips, and full `ObjectOverride`/`Merge` support.
- **Costs**: `GraphicsContext` maintains an internal flattened geometry cache on first `Bounds()`/`Contains()` call (bounded by `maxGraphicsOps = 65536` and `maxGraphicsFlattenDepth = 10`), and `ObjectDoc` / `ObjectOverride` gain one additional pointer field tracked by `Merge` and JSON Schema generation.
- **Verification**: covered by `pkg/sprite/graphics_test.go` (primitives, holes/cuts/fill rules, shared-context concurrency under `-race`, gradients, dashed strokes, SVG grammar and error atomicity, masks, zero-alloc steady-state `Draw`), `pkg/sceneformat/graphics2d_test.go` (YAML round-trip determinism, strict validation errors, `RenderBuilt` hole/Z-order pixels, `HitTest`/`HitTestAll`, `Resolve`, `Merge`, and `SceneSchema`), `tools/gameschema -check`, `GOOS=js GOARCH=wasm` build, and `staticcheck`.

# Agent Note: 2D Pointer Event Lifecycle, Propagation, Cursors, and Alpha/Shape Picking

Status: implemented

## Problem

2D hit testing and input dispatch in `pkg/scene` and `pkg/sceneformat` only supported stateless press/touch callbacks on untrimmed sprite rectangles:

1. `Scene.DispatchPress` and `Scene.DispatchTouch` queried only the single topmost hit via `Scene.HitTest`, so the only way to let a decorative foreground sprite pass clicks through was `HitOptions.Ignore`, which also hid it from `HitTest`.
2. Neither `pkg/scene` nor `pkg/sceneformat` tracked multi-pointer hover state (`PointerEnter`/`PointerLeave`), drag pointer capture, wheel events, `StopPropagation()`, or resolved hover `core.Cursor` hints.
3. Sprite hit testing (`SpriteContains`) checked only untrimmed frame rects with no pixel alpha-threshold picking.
4. `sceneformat.builtObjectContains` ignored `BuiltObject.Polygon`, `BuiltObject.Line`, `BuiltObject.Sprite.Frame.Shapes`, sprite/frame flips around non-centered origins, and `RepeatX`/`RepeatY` layers, and `BuiltScene` had no parent-child capture/target/bubble propagation.

## Decision

### Stateful 2D pointer dispatch and `EventMode` (`pkg/scene/pointer.go`, `pkg/scene/hit.go`, `pkg/scene/scene.go`)

- `EventMode` (`EventAuto`, `EventPassive`, `EventNone`) controls pointer participation on `Drawable`, `HitOptions`, `Layer`, and `sceneformat.BuiltObject`:
  - `EventNone` excludes the item (and its subtree on containers/layers) from hit testing and pointer dispatch so events pass through.
  - `EventPassive` skips the item itself as a direct pointer target while allowing child subtrees in `BuiltScene` (or items in a `Layer`) to remain interactive.
  - `EventAuto` (zero value) keeps full backward compatibility with `Scene.HitTest` / `BuiltScene.HitTest`. `PointerDispatcher` treats items without any pointer/press/touch handler or non-auto `Cursor` as pass-through. `DispatchPress` and `DispatchTouch` on `Scene`, `SplitScreen`, and `Overlay3D` keep the Stable topmost-target contract: they skip only `EventPassive` / `EventNone` targets and stop at the first `EventAuto` hit even when it has no handler, so handler-less modal backdrops still block presses below them.
- `PointerDispatcher` tracks per-`PointerID` hover target, capture target, repeat tile offset, last view position, and held button bitmask:
  - Hover transitions clear exited hover state before firing `PointerLeave` (with a monotonic generation guard against re-entrant `Leave`/`DispatchCancel`), strip transient button/click/wheel fields from synthetic enter/leave events, and fire exact `PointerLeave` / `PointerEnter` pairs as pointers cross overlapping targets or when a hovered target hides, disappears, or becomes `EventNone`.
  - `Capture(pointerID, target)` verifies `target` is live and visible in the scene, records any repeated-layer tile offset so captured drags stay continuous across repeated tiles, and locks `PointerMove`, `PointerUp`, `PointerWheel`, and secondary `PointerDown` directly to `target` without corrupting hover state. Capture invalidates automatically if the target is removed, hidden, culled, disabled (`EventNone`), or faded to `Alpha <= 0`, and auto-releases after `PointerUp` (reconciling hover at the release position) and `PointerCancel`.
  - Touch pointers lifted (`TouchEnd`) or cancelled (`TouchCancel`) fire `PointerLeave` and delete their state map entry so increasing touch IDs never leak memory or leave hover/cursor stuck.
  - `Cursor()` / `CursorFor(pointerID)` resolves the active captured or hovered target's `Cursor` after checking live layer/group/target visibility and `EventMode` (falling back to `Layer.Cursor`, then `core.CursorDefault`).
  - `Overlay3D.HitTest`, `DispatchPress`, and `DispatchTouch` honor `EventMode` consistently with `Scene` and `SplitScreen`.
  - Non-finite positions and wheel deltas (`NaN`/`Inf`) are rejected cleanly without mutating dispatcher state.

### Alpha-threshold pixel picking (`pkg/scene/pointer.go`)

- `FrameAlphaAt`, `SpriteAlphaContains`, `AlphaHit`, and `AlphaHitAffine` map layer coordinates into stored unmirrored untrimmed frame space (via `SpriteToLocal` or inverting an arbitrary `math2d.Affine` including skew/shear), reject trimmed padding outside `[OffsetX, OffsetX+W) x [OffsetY, OffsetY+H)`, validate finite positive `Image.Size` DPI scaling, bounds-check float coordinates before integer conversion, and compare the sampled pixel's alpha channel against `alphaThreshold` (with `0` defaulting to `1`).
- Encoded `core.ImageSource.Data` (PNG/JPEG) is decoded lazily into an `*image.RGBA` in a bounded `sync.RWMutex`-guarded cache keyed by `weak.Pointer[sprite.Atlas]` with `runtime.AddCleanup` eviction so garbage-collected atlases and decoded buffers are never retained.

### Exact `BuiltScene` picking and hierarchical capture/bubble dispatch (`pkg/sceneformat/modulate.go`, `pkg/sceneformat/pointer.go`, `pkg/sceneformat/build.go`)

- `builtObjectContainsWithScene` and `BuiltScene.hitTestDetailed` evaluate:
  - `bo.Sprite`: rejects `Alpha <= 0`, composes `bo.World` with exact sprite/frame `FlipX`/`FlipY` and `OriginX`/`OriginY` local transform (matching `sprite.Sprite.Transform()` while preserving arbitrary affine shear), then selects alpha picking (`HitAlpha` inheriting `BuiltScene.AlphaHitThreshold` when 0, or non-zero `AlphaHitThreshold` on object/scene), `Sprite.Frame.Shapes` point-in-polygon (`HitShapes` / `HitAuto`), or untrimmed frame bounds (`HitBounds` / fallback).
  - `bo.Polygon`: validates all vertices finite and non-zero signed area before point-in-polygon testing, supporting concave rings, boundary hits, and `Polygon.Invert` with `InvertBorder`.
  - `bo.Line`: hit-tests `line.Bounds()` and `line.Vertices()` (the cached triangle mesh built by `sprite.Line`) for exact geometric parity across sharp miters, bevels, round joints, 180-degree foldbacks, end caps, closed loops, and width curves with zero steady-state allocations.
  - `RepeatX`/`RepeatY` layers: repeats only when `layer.usesCamera(s.Camera)` (matching `BuiltScene.Draw`) and expands the tested tile range to cover boundary-straddling sprites while deduplicating hits per object and preserving repeat tile offsets for `WorldPos`, `LocalPos`, and captured drags.
  - Stack-allocated cycle guards on `BuiltObject.Children` and `BuiltObject.Parent` avoid per-move heap map allocations while preventing infinite recursion on mutated graphs.
- `BuiltScene.PointerDispatcher()` returns a cached `*BuiltPointerDispatcher` that propagates `PointerDown`, `PointerUp`, `PointerMove`, `PointerCancel`, and `PointerWheel` in `PhaseCapture -> PhaseTarget -> PhaseBubble` order along `BuiltObject.Parent`, updating `CurrentTarget`, `Phase`, and per-node `LocalPos` at every step and honoring `StopPropagation()` / `StopImmediatePropagation()`.
- `PointerEnter` and `PointerLeave` track only actually entered `EventAuto` nodes in `hoverChain`, popping exited nodes bottom-up before firing each `PointerLeave` (with re-entrancy guards) and pushing newly entered nodes top-down before each `PointerEnter`.

## Alternatives considered

### Adding YAML schema fields for `eventMode`, `cursor`, and `hitMode` on `ObjectDoc`

Adding YAML fields would allow authoring interaction flags directly in `.scene.yaml`, but requires updating `ObjectOverride`, `Clone`, `Resolve`, `Merge`, `Validate`, and regenerated JSON schemas across all scene format versions. Issue #4328 scopes this change to runtime Go APIs on `scene` and `sceneformat.BuiltScene`/`BuiltObject`, keeping YAML documents and schemas unchanged and backward compatible.

### Reusing a single `PointerDispatcher` type for both `scene.Scene` and `sceneformat.BuiltScene`

Unifying both behind an interface would avoid a second dispatcher struct, but would erase concrete target types (`PointerTarget` vs `*BuiltObject`) and complicate ancestor-chain `Parent` traversal and per-node `LocalPos` computation. Sharing the core enums (`EventMode`, `PointerEventType`, `EventPhase`) from `pkg/scene` while exposing typed `*BuiltPointerDispatcher` and `*BuiltPointerEvent` in `pkg/sceneformat` keeps both APIs idiomatic and type-safe.

## Consequences

- **Benefits**: Full PixiJS/DOM-style 2D pointer lifecycle, multi-pointer tracking, drag capture, cursor resolution, opt-in pass-through decorative layers (`EventPassive` / `EventNone`), pixel-accurate alpha picking under arbitrary transforms/flips/trimming, and exact `BuiltScene` polygon/line/shape/repeat picking with hierarchical capture/target/bubble propagation.
- **Costs**: `Drawable`, `HitOptions`, `Layer`, and `BuiltObject` gain optional runtime pointer callback and hint fields (zero-cost when unset). Alpha picking on PNG-backed `ImageSource.Data` performs a one-time CPU decode cached per atlas.
- **Verification**: Covered with `-race` in `pkg/scene/pointer_test.go` and `pkg/sceneformat/pointer_test.go`, plus `GOOS=js GOARCH=wasm` compilation and `staticcheck`.

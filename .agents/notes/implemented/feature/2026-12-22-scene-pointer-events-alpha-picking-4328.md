# Agent Note: 2D Pointer Event Lifecycle, Propagation, Cursors, and Alpha/Shape Picking

Status: implemented

## Problem

2D hit testing and input dispatch in `pkg/scene` and `pkg/sceneformat` only supported stateless press/touch callbacks on untrimmed sprite rectangles:

1. `Scene.DispatchPress` and `Scene.DispatchTouch` queried only the single topmost hit via `Scene.HitTest`, so decorative foreground sprites without `HitOptions.Ignore` swallowed clicks meant for interactive targets beneath them.
2. Neither `pkg/scene` nor `pkg/sceneformat` tracked multi-pointer hover state (`PointerEnter`/`PointerLeave`), drag pointer capture, wheel events, `StopPropagation()`, or resolved hover `core.Cursor` hints.
3. Sprite hit testing (`SpriteContains`) checked only untrimmed frame rects with no pixel alpha-threshold picking.
4. `sceneformat.builtObjectContains` ignored `BuiltObject.Polygon`, `BuiltObject.Line`, `BuiltObject.Sprite.Frame.Shapes`, sprite/frame flips around non-centered origins, and `RepeatX`/`RepeatY` layers, and `BuiltScene` had no parent-child capture/target/bubble propagation.

## Decision

### Stateful 2D pointer dispatch and `EventMode` (`pkg/scene/pointer.go`, `pkg/scene/hit.go`, `pkg/scene/scene.go`)

- `EventMode` (`EventAuto`, `EventPassive`, `EventNone`) controls pointer participation on `Drawable`, `HitOptions`, `Layer`, and `sceneformat.BuiltObject`:
  - `EventNone` excludes the item (and its subtree on containers/layers) from hit testing and pointer dispatch so events pass through.
  - `EventPassive` skips the item itself as a direct pointer target while allowing child subtrees in `BuiltScene` (or items in a `Layer`) to remain interactive.
  - `EventAuto` (zero value) keeps full backward compatibility with `Scene.HitTest` / `BuiltScene.HitTest` while treating items without any pointer/press/touch handler or non-auto `Cursor` as pass-through in `PointerDispatcher`, `DispatchPress`, and `DispatchTouch`.
- `PointerDispatcher` tracks per-`PointerID` hover target, capture target, last view position, and held button bitmask:
  - Hover transitions fire exact `PointerLeave` / `PointerEnter` pairs as pointers cross overlapping targets or when a hovered target hides, disappears, or becomes `EventNone`.
  - `Capture(pointerID, target)` locks `PointerMove`, `PointerUp`, and `PointerCancel` directly to `target` without triggering hover transitions on other targets; capture auto-releases after `PointerUp` (reconciling hover at the release position) and on `PointerCancel`.
  - `Cursor()` / `CursorFor(pointerID)` resolves the active captured or hovered target's `Cursor` (falling back to `Layer.Cursor`, then `core.CursorDefault`).
  - Non-finite positions and wheel deltas (`NaN`/`Inf`) are rejected cleanly without mutating dispatcher state.

### Alpha-threshold pixel picking (`pkg/scene/pointer.go`)

- `FrameAlphaAt`, `SpriteAlphaContains`, `AlphaHit`, and `AlphaHitAffine` map layer coordinates into stored unmirrored untrimmed frame space (via `SpriteToLocal` or inverting an arbitrary `math2d.Affine` including skew/shear), reject trimmed padding outside `[OffsetX, OffsetX+W) x [OffsetY, OffsetY+H)`, scale by `Image.Size` DPI ratio when set, and compare the sampled pixel's alpha channel against `alphaThreshold` (with `0` defaulting to `1`).
- Encoded `core.ImageSource.Data` (PNG/JPEG) is decoded lazily into an `*image.RGBA` in a bounded `sync.RWMutex`-guarded cache keyed by atlas pointer, slice header pointer/length, and `Image.Version`, while `Image.Pixels` is read directly with zero decoding overhead.

### Exact `BuiltScene` picking and hierarchical capture/bubble dispatch (`pkg/sceneformat/modulate.go`, `pkg/sceneformat/pointer.go`, `pkg/sceneformat/build.go`)

- `builtObjectContainsWithScene` and `BuiltScene.hitTestDetailed` evaluate:
  - `bo.Sprite`: composes `bo.World` with exact sprite/frame `FlipX`/`FlipY` and `OriginX`/`OriginY` local transform (matching `sprite.Sprite.Transform()` while preserving arbitrary affine shear), then selects alpha picking (`HitAlpha` or non-zero `AlphaHitThreshold` on object/scene), `Sprite.Frame.Shapes` point-in-polygon (`HitShapes` / `HitAuto`), or untrimmed frame bounds (`HitBounds` / fallback).
  - `bo.Polygon`: exact point-in-polygon supporting concave rings, boundary hits, and `Polygon.Invert` with `InvertBorder`.
  - `bo.Line`: exact distance-to-polyline within half stroke width, honoring `Closed`, consecutive duplicate vertex collapse, `WidthCurve`, and `BeginCap`/`EndCap` (`LineCapNone`, `LineCapBox`, `LineCapRound`).
  - `RepeatX`/`RepeatY` layers: evaluates visible repeat tile ranges in reverse draw order (plus containing-tile fallback when virtual dimensions are zero), deduplicating per object while retaining the matched repeat tile's layer coordinates for `WorldPos` and `LocalPos`.
  - Cycle guards on `BuiltObject.Children` and `BuiltObject.Parent` prevent infinite recursion on mutated graphs.
- `BuiltScene.PointerDispatcher()` returns a cached `*BuiltPointerDispatcher` that propagates `PointerDown`, `PointerUp`, `PointerMove`, `PointerCancel`, and `PointerWheel` in `PhaseCapture -> PhaseTarget -> PhaseBubble` order along `BuiltObject.Parent`, updating `CurrentTarget`, `Phase`, and per-node `LocalPos` at every step and honoring `StopPropagation()` / `StopImmediatePropagation()`.
- `PointerEnter` and `PointerLeave` compute the longest common ancestor prefix between the old and new root-to-target hover chains so `Leave` fires bottom-up only on exited nodes and `Enter` fires top-down only on newly entered nodes.

## Alternatives considered

### Adding YAML schema fields for `eventMode`, `cursor`, and `hitMode` on `ObjectDoc`

Adding YAML fields would allow authoring interaction flags directly in `.scene.yaml`, but requires updating `ObjectOverride`, `Clone`, `Resolve`, `Merge`, `Validate`, and regenerated JSON schemas across all scene format versions. Issue #4328 scopes this change to runtime Go APIs on `scene` and `sceneformat.BuiltScene`/`BuiltObject`, keeping YAML documents and schemas unchanged and backward compatible.

### Reusing a single `PointerDispatcher` type for both `scene.Scene` and `sceneformat.BuiltScene`

Unifying both behind an interface would avoid a second dispatcher struct, but would erase concrete target types (`PointerTarget` vs `*BuiltObject`) and complicate ancestor-chain `Parent` traversal and per-node `LocalPos` computation. Sharing the core enums (`EventMode`, `PointerEventType`, `EventPhase`) from `pkg/scene` while exposing typed `*BuiltPointerDispatcher` and `*BuiltPointerEvent` in `pkg/sceneformat` keeps both APIs idiomatic and type-safe.

## Consequences

- **Benefits**: Full PixiJS/DOM-style 2D pointer lifecycle, multi-pointer tracking, drag capture, cursor resolution, pass-through decorative layers, pixel-accurate alpha picking under arbitrary transforms/flips/trimming, and exact `BuiltScene` polygon/line/shape/repeat picking with hierarchical capture/target/bubble propagation.
- **Costs**: `Drawable`, `HitOptions`, `Layer`, and `BuiltObject` gain optional runtime pointer callback and hint fields (zero-cost when unset). Alpha picking on PNG-backed `ImageSource.Data` performs a one-time CPU decode cached per atlas.
- **Verification**: Covered with `-race` in `pkg/scene/pointer_test.go` and `pkg/sceneformat/pointer_test.go`, plus `GOOS=js GOARCH=wasm` compilation and `staticcheck`.

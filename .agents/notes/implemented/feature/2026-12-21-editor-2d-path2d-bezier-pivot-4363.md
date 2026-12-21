# Agent Note: Interactive 2D Path2D Bézier editing and on-canvas 2D pivot handle (#4363)

Status: implemented

## Problem

`pkg/sceneformat` already defines `path2d` with `FieldBezierPoints` and `ObjectDoc.OriginX`/`OriginY`, and `pkg/editor/shapes2d.go` plus `pkg/editor/gizmo2d.go` provide interactive 2D handles for points, rects, circles, polygons, `line2d`/`polygon2d`, lights, occluders, navigation regions, and smart objects. However:

1. `FieldBezierPoints` components (`path2d` and custom Bézier components) had no 2D viewport curve rendering or interactive anchor/tangent/insertion handles; authors could only edit raw numbers in the Inspector.
2. `GizmoHandle2D` had no interactive on-canvas pivot handle (`Handle2DPivot`), so adjusting a sprite's `OriginX`/`OriginY` required manual Inspector edits and manual `X`/`Y` compensation to keep the sprite visually stationary.

## Decision

Extend `pkg/editor/shapes2d.go`, `pkg/editor/gizmo2d.go`, `pkg/editor/viewport.go`, `pkg/editor/commands.go`, and `pkg/editor/menubar.go` with two tightly integrated 2D viewport editing workflows that preserve all existing gizmo/shape contracts:

- **2D `FieldBezierPoints` / `path2d` spline editing (`pkg/editor/shapes2d.go`)**:
  - `isEditableShapeField` and `shapeFieldValue` recognize `sceneformat.FieldBezierPoints`, and all 2D shape transforms now use `layerAffineFor(space, parallaxX, parallaxY).Mul(bo.World)` so shapes and splines align accurately across parent hierarchies, rotation, non-uniform/negative scale, `SpaceScreen`, and parallax layers.
  - `VisibleShapes2D` and `drawComponentShapes2D` tessellate cubic Bézier segments (24 samples/segment, open or closed per `closed` field) without being suppressed when `OverlayCollisionShapes` is active.
  - `ShapeHandles2D` emits `ShapeHandleBezierAnchor` (diamonds), `ShapeHandleBezierIn` / `ShapeHandleBezierOut` (tangent lines + circles), and `ShapeHandleBezierInsert` (segment midpoints). `PickShapeHandle2D` prioritizes discrete anchor/tangent handles first, then performs continuous closest-point-on-cubic search (32 coarse samples + 16 golden-section refinements clamped to `[0.02, 0.98]`) returning `ShapeHandleBezierInsert` with exact parameter `Param`.
  - `UpdateShapeDrag2DWith(x, y, breakTangent)` moves anchors rigidly (preserving relative `In`/`Out` offsets) with `SnapSettings`, and drags `In`/`Out` tangent handles mirrored across the anchor by default or independently when `breakTangent` (`Alt`) is held.
  - `InsertBezierPoint` and dragging `ShapeHandleBezierInsert` subdivide the cubic segment via exact De Casteljau subdivision (`subdivideBezierPoints`), updating neighbor `Out`/`In` tangents and inserting the split knot so the curve geometry is mathematically identical before and after insertion.
  - `RemoveBezierPoint` (minimum 2 points), `DeleteSelectedBezierPoint2D` (wired into `CmdDelete` when a Bézier knot is selected and `CmdDeleteBezierPoint`), and `SetPath2DClosed` / `TogglePath2DClosed` (`CmdTogglePath2DClosed`) all commit single undoable `SetComponentField` steps and enforce `ViewMode2D`, `HistoryPreviewActive`, `playing`, `viewportFrozen`, and agent touch-lock guards.

- **On-canvas 2D Pivot Edit Mode (`Handle2DPivot` in `pkg/editor/gizmo2d.go`)**:
  - Add `PivotEditMode2D()` / `SetPivotEditMode2D(bool)` toggled via `CmdTogglePivotMode2D` (`gizmo.2d.pivotMode`, shortcut `shift+p` in `ScopeViewport2D`, zero collisions).
  - When active on a single non-frozen 2D object (not playing, not history preview, transform tool active), `drawGizmo2D` draws an origin crosshair at the object's pivot, `PickGizmo2D` picks `Handle2DPivot`, and `shapeHandlesEnabled` pauses shape handles so `(0, 0)` knots do not fight the pivot crosshair.
  - Dragging `Handle2DPivot` computes local displacement `(dox, doy)` through the inverted pre-drag `layerAffineFor(space, px, py).Mul(bo.World)` matrix, snaps `OriginX`/`OriginY` via `SnapAxis2D`, and by default compensates local `(X, Y)` by `M * [dox, doy]^T` where `M = R(Rotation) * S(ScaleX, ScaleY)` is the linear part of `LocalTransform`. Because `W = P * T(X, Y) * M`, compensating in local space keeps every sprite corner visually stationary across arbitrary rotation, non-uniform or negative scale, arbitrary parent chains, and `SpaceScreen`/parallax layers. Holding `Alt` (`UpdateDrag2DWith(..., alt=true)`) moves `OriginX`/`OriginY` without position compensation.
  - `transform2D` captures `OriginX`/`OriginY` alongside `X`/`Y`/`Rotation`/`ScaleX`/`ScaleY`, so each pivot drag commits as one atomic `transform2DCmd` (or `objectOverrideCmd` for instanced/inherited objects) and cancels cleanly via `CancelDrag2D`.

## Alternatives considered

- **Adding a dedicated `ToolPivot` enum value to `Tool`**: would alter header toolbar tool-radio layout assertions (`main_layout_test.go`) and complicate 2D/3D tool sharing (`Tool` is shared with 3D gizmos). A 2D-scoped `PivotEditMode2D` toggle (`shift+p`) keeps the header toolbar uncluttered, matches Godot's 2D pivot-mode toggle ergonomics, and works seamlessly with Select/Move/Rotate/Scale tools without breaking existing `Handle2DMove` tests.
- **Showing `Handle2DPivot` simultaneously with `Handle2DMove` at the origin**: both handles live at `g.origin`, so they would overlap and steal drags from normal free-move workflows. Gating `Handle2DPivot` behind `PivotEditMode2D` eliminates hit-test ambiguity completely.
- **Snapping the De Casteljau split point to grid on click-insertion**: snapping the inserted anchor on click would deform the curve away from its original trajectory, violating geometric invariance. Click-insertion now performs exact un-snapped De Casteljau subdivision, while subsequent anchor dragging applies `SnapSettings`.

## Consequences

- **Benefits**: 2D `path2d` splines and custom `FieldBezierPoints` components are directly visible and interactively editable on the 2D canvas with exact De Casteljau subdivision, mirrored/broken tangents, deletion, and loop toggling; 2D sprite pivots can be dragged visually on canvas while keeping sprites stationary across rotated/scaled/parented/screen-space transforms, with single-step Undo/Redo.
- **Costs**: `shapes2d.go` carries continuous cubic hit testing (`closestPointOnCubicBezierCanvas`) invoked only when no discrete shape handle is hit on the selected object; `transform2D` grows by two `float32` fields (`OriginX`, `OriginY`).
- **Verification**: Covered by `pkg/editor/path2d_pivot_2d_test.go` (tessellation, hit testing, anchor drag + snap + undo/redo, mirrored vs Alt-broken tangents, 20-sample `< 1e-4` De Casteljau geometric invariance, knot delete/min-count/closed toggle, rotated+negatively-scaled+parented and `SpaceScreen` stationary-corner `< 1e-3` pivot drags, and 3D/frozen/history-preview/NaN guards) plus `TestLocaleCatalogsComplete`, `TestBuiltinCommandsHaveNoShortcutClashesAndEditMenuContextMenuWork`, and `TestShortcutDocsMatchRegistry`.

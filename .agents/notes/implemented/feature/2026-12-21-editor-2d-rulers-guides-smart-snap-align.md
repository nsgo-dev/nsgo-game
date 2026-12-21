# Agent Note: 2D viewport rulers, draggable guides, smart sibling snapping, and multi-object align/distribute

Status: implemented

## Problem

The 2D viewport previously supported only uniform grid snap (`SnapToGrid`, `GridSize`, `ShowGrid`), pixel snap, rotation snap, and scale snap (`pkg/editor/snap.go`, `gizmo2d.go`, `viewport.go`, `view2d.go`), leaving authors without four standard 2D layout ergonomics (`nsgo-dev/nsgo-game#4365`):

1. Top and left world-coordinate rulers aligned to `View2D` across zoom and pan with live cursor indicators.
2. Draggable horizontal/vertical guide lines stored as editor viewstate (never dirtying scene YAML) that snap 2D object move/scale drags.
3. Magnetic smart snapping (`SmartSnap`) to visible sibling bounds edges and centers with crisp temporary alignment lines and modifier bypass.
4. Atomic, single-step undoable multi-object Align (6 modes) and Distribute (2 axes) commands.

## Decision

Implement the four capabilities inside `pkg/editor` in `pkg/editor/rulers_guides_2d.go` and `pkg/editor/align_2d.go`, wired into `snap.go`, `state.go`, `viewstate.go`, `tabs.go`, `gizmo2d.go`, `viewport.go`, `shapes2d.go`, `spec_feedback_ui.go`, `main_layout_ui.go`, `commands.go`, `menubar.go`, `project.go`, `demo.go`, `play.go`, and `scenefile.go`, following the viewstate and ergonomics patterns established in [3D viewport ergonomics](./2026-12-21-editor-viewport3d-ergonomics.md):

- **Top/Left 2D Rulers (`ShowRulers` in `SnapSettings` / `.game/editor.yaml`)**:
  - `drawRulers2D` renders 20 pt (`RulerThickness2D`) top (X) and left (Y) ruler strips directly on the 2D edit canvas using 1-2-5 zoom-adaptive intervals (`RulerStep2D`, `RulerTicks2D`) bounded to 512 ticks per axis so extreme zoom values never stall, suppressing world-axis ticks when `View2D.Rotation` is non-zero and guarding `formatRulerLabel2D` against `int64` overflow for huge coordinates.
  - `ViewportView` subscribes `pointerRev` and reads it inside `Draw` only when `ShowRulers && ViewMode == ViewMode2D && !Playing()` so moving the pointer updates live ruler cursor markers (`RulerCursor2D`) immediately with zero redraw overhead when rulers are off. Ruler chrome (`pointInRulerChrome2D`) blocks canvas clicks, corner drags, and object context menus behind the 20 pt ruler strips and stays consistently disabled during `HistoryPreviewActive()`.
  - `viewportOverlayLegendView` (`spec_feedback_ui.go`) and `viewportCameraCaptionView` (`main_layout_ui.go`) offset by `RulerThickness2D` when `ShowRulers` is active so rulers never overlap top-left viewport chrome, while `snap-show-rulers` and `snap-smart-toggle` live inside `snapSettingsPopover` to preserve the single-row bottom bar layout.
- **Draggable Guides (`Guides2D` in `.game/editor.yaml`, per scene tab)**:
  - `sceneViewState` adds optional `guides2D: {horizontal, vertical}` (version 1 viewstate, omitted when empty). `parseViewState` rejects non-finite (`NaN`/`±Inf`) guide coordinates and arrays exceeding `MaxGuidesPerAxis2D` (256); `Guides2D.canonical()` sorts and deduplicates coordinates (`slices.Compact`) for deterministic output, and `AddGuide2D`/`SetGuide2D` coalesce duplicates and enforce the cap.
  - Pulling from the top ruler (`PickRuler2D == GuideHorizontal`) creates a horizontal guide, pulling from the left ruler (`GuideVertical`) creates a vertical guide, dragging an existing guide moves it, dragging back onto/past the ruler strip or right-clicking (`HandleCanvasSecondaryPress`) deletes it, and `CancelGuideDrag2D` aborts cleanly on Escape, Play, Save, tab switch, `SetViewMode`, Undo/Redo, secondary drag cancellations, and `cancelTransientInteraction`.
- **Smart Sibling Snapping (`SmartSnap` in `SnapSettings`) & Guide Snapping**:
  - During 2D move and scale drags (`gizmo2d.go`, both single- and multi-object), `computeSmartAndGuideSnapMove2D` and `computeSmartAndGuideSnapEdge2D` snap dragged layer-space bounds (`min`/`center`/`max` on X and Y) against active guides and visible, non-hidden sibling objects on the active layer (excluding the dragged objects and all descendants) within 6 canvas points (`smartSnapTolerancePx / strokeScale`).
  - Snapped layer-space deltas are converted back through `toParent` (`parentChain.invert()`) so parented and rotated children snap accurately. For single-object scale drags, the exact handle Jacobian wrt `(sx, sy)` derives world-axis snap eligibility and solves exact scale adjustments across 0°/90°/45° rotations, negative scales, and transformed parents; multi-object drags resolve the anchor consistently and union bounds only across targets sharing the anchor's space and parallax.
  - Active visual alignment lines (`ActiveSnapLines2D`, drawn by `drawSmartSnapLines2D`) are filtered against the final applied edge (dropping discarded axes under `keepAspect`), committed only after all scale/transform checks succeed, cleared on every drag begin/end/cancel/refusal, and suppressed whenever temporary modifier bypass (`e.snapInvert`, held `Ctrl`/`Cmd`) is active.
- **Undoable Multi-Object Align & Distribute (`AlignObjects2D`, `DistributeObjects2D`)**:
  - Both guard `ViewMode == ViewMode2D`, operate on `draggableSelectedIDs()` (which filters out hidden/locked objects and skips descendants when an ancestor is selected to prevent double-moves), compute exact world bounding boxes from `objectWorldCorners` (handling rotation, scale, origin, and parent chains), convert world deltas back to each object's parent space, and commit all moves via `MoveObject` inside one `History.Group` step (supporting both local and instanced/inherited overrides).
  - `DistributeObjects2D` uses equal-gap bounding-box distribution between the outer sorted objects (matching equal-center spacing for uniform-size objects while avoiding overlaps for unequal sizes) and returns a clean no-op for `< 2` (align) or `< 3` (distribute) movable objects.

## Alternatives considered

- **Render 2D rulers as separate layout `core.View` strips outside `core.Canvas`**: would shrink the canvas bounds when toggling rulers on/off, shifting `CanvasSize()` and causing the 2D camera center to jump whenever rulers toggle. Drawing the 20 pt ruler strips as top/left overlays on the canvas keeps `CanvasSize()`, `WorldToCanvas`, and object screen positions invariant when toggling `ShowRulers`, while offsetting top-left HUD chrome by `RulerThickness2D` prevents any overlap.
- **Store `Guides2D` inside scene YAML (`SceneDoc`)**: rejected because guides are personal authoring aids, not game runtime data; storing them in `.game/editor.yaml` matches `Camera3D` and 3D camera bookmarks and never dirties scene diffs in Git.
- **Equal-center spacing instead of equal-gap spacing in `DistributeObjects2D`**: simpler arithmetic, but causes unequal-width HUD buttons or platforms to overlap unevenly. Equal-gap spacing across bounding boxes preserves clean visual gutters for mixed-size objects and produces identical results to equal-center spacing when sizes match.
- **Snap scale drags by shifting only raw pointer coordinates**: slightly inaccurate whenever the user grabs off-center inside the 10×10 scale handle square. Computing the exact axis multiplier `(rel + delta) / rel` for axis-aligned transforms lands the dragged edge directly on the guide or sibling coordinate to float precision.

## Consequences

- **Benefits**:
  - 2D authors get world-aligned zoom-adaptive rulers with live cursor markers, persistent per-scene draggable guides, magnetic sibling edge/center snapping with visual alignment lines and modifier bypass, and atomic single-step Align/Distribute commands across menus, shortcuts, and the Command Palette (EN & ZH).
  - Scene YAML files remain completely untouched by ruler, guide, and snap preferences.
- **Costs**:
  - `.game/editor.yaml` adds optional `guides2D` on scene entries and optional `showRulers`/`smartSnap` on `snap`; older editors that strictly reject unknown fields in `.game/editor.yaml` rewrite the file on save (same forward-compatibility trade-off as `bookmarks` and `snap`).
  - While `ShowRulers` is enabled in 2D edit mode, pointer motion triggers canvas redraws via `pointerRev` to keep the ruler cursor markers live (disabled when `ShowRulers` is false).
- **Verification**:
  - `pkg/editor/rulers_guides_align_2d_test.go` verifies ruler world-coordinate alignment across zoom/pan, cursor marker rendering, non-overlap chrome bounds at `1120x680` and `1440x900`, guide creation/move/drag-off-ruler/right-click deletion, cancellation on Play/Save/tab switch/Escape, `.game/editor.yaml` persistence and `NaN`/`±Inf` rejection, smart sibling snapping (edges/centers, hidden/other-layer/descendant filtering, parented/scale drags, visual line lifecycle, modifier bypass), and all 6 Align + 2 Distribute modes with single-step undo/redo.

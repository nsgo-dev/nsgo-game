# Agent Note: 3D viewport ergonomics (marquee, quad-view, drop/vertex snap, pivot modes, camera bookmarks)

Status: implemented

## Problem

The 3D viewport already supported orbit/pan/zoom/fly navigation, World/Local transform gizmos, shading modes, and model placement, but lacked five everyday 3D authoring capabilities (`nsgo-dev/nsgo-game#4402`):

1. Marquee box selection (`pkg/editor/marquee.go`) gated strictly on `ViewMode2D`, leaving no way to drag-select groups of 3D objects.
2. `Editor` maintained a single `OrbitCamera3D` and rendered one 3D viewport pane, with no split or quad-view layout (Perspective + Top/Front/Right orthographic views).
3. Ground placement (`PlacementAt3D` / `PlaceAlign3D`) only ran when spawning new models, and `SnapSettings` lacked vertex-to-vertex snapping for moving existing 3D objects.
4. Multi-object 3D transforms (`gizmo3DOrigin` / `updateMultiGizmoDrag3D`) hardcoded the combined bounding-box centroid with no Individual Origins or Active Element pivot switch.
5. `navigate3d.go` offered fixed axis presets and `ResetView3D` but no user-saved per-scene 3D camera bookmark slots.

## Decision

Extend `pkg/editor` cleanly in `pkg/editor/viewport3d_ergonomics.go` alongside targeted hooks in `viewport3d.go`, `viewport3d_ui.go`, `viewport3d_gpu.go`, `viewport.go`, `snap.go`, `viewstate.go`, `state.go`, `tabs.go`, `commands.go`, `shortcuts.go`, and `menubar.go`, complementing [3D viewport navigation](./2026-11-25-editor-3d-viewport-navigation.md), [3D navigation mouse mappings](../bug-fix/2026-11-28-editor-3d-navigation-mappings.md), [multi-object selection and marquee](./2026-11-25-editor-multi-select-marquee.md), [3D transform gizmos](./2026-11-26-editor-3d-gizmos-local-plane-snap.md), and [3D viewport on GPU](./2026-11-25-editor-3d-viewport-on-gpu.md):

- **Exact 6-plane 3D frustum marquee selection (`BeginMarquee3D*`, `UpdateMarquee3D`, `EndMarquee3D`, `SelectMarquee3D`)**:
  - Builds a world-space 6-plane sub-frustum (`near`, `far`, `left`, `right`, `top`, `bottom`) matching `OrbitCamera3D.toCamera64` (including orthographic parallel rays and perspective lens shift).
  - Tests each visible, unlocked 3D object's oriented bounding box (`ObjectCorners3D`) against the sub-frustum using 6-plane rejection, 3-axis OBB separating-axis checks against the frustum corners, 12-edge Liang-Barsky clipping, and 5 sub-frustum pierce rays (`4 corners + center`), rejecting objects behind the camera and never matching hidden/locked layers or screen-space layers.
  - Tiny drags (< 4 pt) fall back to `Select3DAtWithModifiers`; larger drags support replace, additive `Shift`, and toggle `Ctrl`/`Cmd`.
  - Interactive left-drag on empty space starts a 3D marquee automatically whenever `Navigation3D.Resolve` returns `Navigation3DActionNone` (`Navigation3DBlender` and `Navigation3DMaya`), preserving `Navigation3DDefault`'s existing left-drag orbit contract.
- **Multi-viewport 1 / 2 / 4-pane layout (`Viewport3DLayoutSingle`, `Viewport3DLayoutSplit`, `Viewport3DLayoutQuad`)**:
  - `Editor.Camera3D` holds the active pane's camera so camera commands, MCP, and existing callers target the pane the user works in; `syncActiveTab` and `SaveViewState` still record pane `0`'s camera as the scene's `camera3D`, and each tab keeps its own pane cameras. Panes `1..3` hold independent `OrbitCamera3D` instances initialized to Top, Front, and Right orthographic views centered on `Camera3D.Target`.
  - `viewport.go` mounts a layout-keyed `core.Dynamic` switching between single-pane and `viewport3DMultiPaneView` so NSGo automatically runs each pane's `cx.Cleanup` (`r.Close()`) when leaving Split/Quad mode or unmounting, preventing GPU renderer leaks (tracked by `gpuRenderers3D` in tests).
  - Outer `editor-viewport-frame` pointer/wheel/pinch/pan handlers short-circuit in multi-pane 3D mode so each pane handles its own local coordinates and updates `ActiveViewport3DPane` without double-handling events.
  - Each pane's canvas `OnPress` mirrors the single-pane canvas routing in `viewport.go`: a press with Space held edits nothing, remote pick mode picks on the connected game, a GridMap tool press without a pointer stroke paints one cell, and a history preview blocks edits.
- **Drop-to-Ground & Vertex/Surface Snapping**:
  - `DropSelectedToGround3D(alignNormal bool)` casts a downward ray (`-Y`) from each top-level selected object's world position against all visible scene meshes and terrain heightmaps (including locked ground/terrain meshes, excluding hidden objects and all selected objects + descendants), falling back to `PlaceHeight3D`. It rests each object's unpadded bottom bounds onto the hit point, optionally aligns `+Y` to the surface normal via `shortestArcMat3`, and commits every moved object (including instanced/inherited overrides) as one `History.Group` step.
  - Vertex snapping (`SetSnapVertex`, `SetVertexSnapHold`, `BeginVertexSnapDrag3D` / `UpdateVertexSnapDrag3D` / `EndVertexSnapDrag3D`) collects world-space mesh vertices (`ObjectWorldVertices3D`, with stride capping for very dense meshes and 8-corner world AABB fallback when an object has no mesh), anchors the source vertex closest to the drag start, and snaps to the nearest non-selected visible target vertex in screen space, committing in one undoable step. Holding `V` during a 3D drag (`core.KeyHeld(cx, "v")`) activates vertex snap on the fly.
- **Multi-object pivot modes (`GizmoPivot3D`: `GizmoPivotMedian`, `GizmoPivotIndividual`, `GizmoPivotActive`)**:
  - `gizmo3DOrigin()` places the gizmo at the primary selected object's world position in `GizmoPivotActive` and at the combined bounding-box centroid in `GizmoPivotMedian` and `GizmoPivotIndividual`.
  - During multi-object Rotate and Scale drags (`updateMultiGizmoDrag3D`), `GizmoPivotIndividual` transforms each selected object in place around its own origin (and around its own local basis when `GizmoSpaceLocal` is active), while `GizmoPivotMedian` and `GizmoPivotActive` orbit/scale positions around the active gizmo pivot.
- **Persisted 3D camera bookmarks (`1..9`)**:
  - `SaveCameraBookmark3D`, `RecallCameraBookmark3D`, `ClearCameraBookmark3D`, `CameraBookmark3D`, and `CameraBookmarks3D` store up to 9 `OrbitCamera3D` snapshots per scene tab (`tabs.go`) and persist them under optional `bookmarks` in `.game/editor.yaml` (`ViewStateFile`, schema version 1, backwards-compatible when omitted).
  - `parseViewState` refuses out-of-range (`< 1` or `> 9`), duplicate, or non-finite bookmark entries; `encodeViewState` sorts slots ascending for deterministic YAML output.
  - Because `1`, `ctrl+1`, `3`, `ctrl+3`, `7`, `ctrl+7`, `5`, `0` are already bound to axis/ortho/camera commands in `ScopeViewport3D`, bookmarks bind `ctrl+shift+1..9` (save) and `alt+shift+1..9` (recall) in `ScopeViewport3D` alongside the compact `view3d-bookmarks` HUD menu and Command Palette entries.

## Alternatives considered

- **Make plain left-drag start a 3D marquee in `Navigation3DDefault`**: intuitive for users coming from CAD tools, but breaks `Navigation3DDefault`'s documented contract (`TestViewport3DPansWithMiddleShiftAndTouchpad` expects plain left-drag on empty space to orbit). Keeping `Navigation3D.Resolve` untouched and wiring interactive empty-space marquee to `Navigation3DActionNone` (Blender & Maya) preserves existing presets while keeping `BeginMarquee3D*` / `SelectMarquee3D` available in every mode.
- **Bind camera bookmarks directly to `ctrl+1..9` / `1..9`**: mirrors some DCC tools, but directly collides with existing `ScopeViewport3D` axis-view bindings (`1`, `ctrl+1`, `3`, `ctrl+3`, `7`, `ctrl+7`, `5`, `0`) enforced by `TestShortcutRegistryNoDuplicates`. Binding `ctrl+shift+1..9` and `alt+shift+1..9` avoids every conflict across macOS, Windows, and Linux.
- **Project only 8 AABB corners into 2D screen space for 3D marquee selection**: simpler than building a 6-plane frustum, but misses large meshes whose corners fall outside the marquee rectangle while their faces cross through it, and requires fragile near-plane clipping special cases. The 6-plane frustum + OBB/edge/pierce test handles large crossing objects cleanly and never falsely selects geometry behind the camera.
- **Add new text-labeled segmented buttons directly onto `view3d-bottom-bar` and `view3d-bar`**: more immediately visible, but overflows the single-row 38 pt height and horizontal non-overlap budgets enforced by `TestViewportChromeNoOverlapAtCompactAndDesktopSizes` at `1120x680` and `1440x900`. Compact 28×28 icon menu buttons (`view3d-layout`, `view3d-bookmarks`, `view3d-pivot`) and adding `snap-vertex-toggle` inside `snapSettingsPopover` keep the HUD clean and overlap-free.

## Consequences

- **Benefits**:
  - 3D authors gain frustum marquee selection across perspective and orthographic cameras, 1/2/4-pane quad-view editing with synchronized scene updates and leak-free GPU cleanup, one-step undoable Drop-to-Ground (with optional surface-normal alignment) and Vertex Snapping (mesh vertices + AABB fallback), Median/Individual/Active multi-object pivots, and 9 per-scene persisted camera bookmarks.
  - All new commands, menus, and HUD controls are localized in both `en.yaml` and `zh.yaml` and synced with `TestShortcutDocsMatchRegistry`.
- **Costs**:
  - Multi-pane Split and Quad layouts allocate one `viewport3DRenderer` per visible GPU pane (up to 4 in Quad view), increasing GPU memory proportional to pane count while Quad view is active.
  - `.game/editor.yaml` adds optional `bookmarks` on scene entries and optional `vertex` on `snap`; older editors that reject unknown fields in `.game/editor.yaml` treat a file containing bookmarks as unparseable and rewrite it on save (same forward-compatibility trade-off as `snap`).
- **Verification**:
  - `pkg/editor/viewport3d_ergonomics_test.go` and `pkg/editor/viewport3d_ergonomics_internal_test.go` verify perspective/orthographic marquee selection (including behind-camera rejection, hidden/locked skipping, Shift/Mod modes, and tiny-click fallback), split/quad-view synchronization and zero GPU renderer leaks on layout toggle/unmount, pane presses routed like the single viewport (`TestMultiPanePressRoutesLikeSingleViewport`), drop-to-ground with surface-normal alignment and single-step undo, vertex snap with mesh vertices, AABB fallback, and V-hold, Median/Individual/Active pivot transforms, and camera bookmark shortcuts plus strict `.game/editor.yaml` validation and round-trip persistence.

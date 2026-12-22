# Agent Note: Interactive 3D Path3D cubic Bézier spline rendering and handle editing (#4403)

Status: implemented

## Problem

`sceneformat.Path3DDoc` and `Path3DPoint` already store full 3D cubic Bézier knots (`P`, relative `In`/`Out` tangent handles, `Tilt` in degrees, and `Closed`), consumed at runtime by `pkg/scenemodel/csg.go` and `pkg/sceneformat/vcam.go`. However, the 3D scene editor could neither visualize nor author curved 3D paths:

1. `pkg/editor/handles3d.go` returned early from `drawSceneHandles3D` whenever an object lacked a light, camera, or probe, and its Path3D block drew only straight chords between `pt.P` with non-interactive dots while `Handle3DKind` exposed zero Path3D handles.
2. `pkg/editor/inspector_objects_ext.go` exposed only `Closed`, `Add Point`, and `Remove Point`, leaving authors unable to edit knot positions `P`, `In`/`Out` tangents, or `Tilt` roll angles.

## Decision

Extend `pkg/editor` (`path3d_handles.go`, `handles3d.go`, `viewport3d.go`, `viewport3d_ui.go`, `viewport.go`, `state.go`, `selection.go`, `commands.go`, `menubar.go`, `inspector.go`, `inspector_objects_ext.go`) as the 3D counterpart to [2D Path2D editing](./2026-12-21-editor-2d-path2d-bezier-pivot-4363.md) while keeping all edits strictly inside `pkg/editor` and reusing `sceneformat.Path3DDoc`:

- **Tessellated 3D Bézier rendering and parallel-transport tilt ticks (`pkg/editor/path3d_handles.go`)**:
  - `tessellatePath3DWorld` and `SamplePath3DWorld` transform cubic segment control points (`P0=a.P`, `P1=a.P+a.Out`, `P2=b.P+b.In`, `P3=b.P`) through the object's full 3D world matrix (`parentWorld3D * local3(posed)`), tessellate 24 segments per span (open `n-1` or closed `n`), advance a rotation-minimizing parallel-transport frame across samples, and roll each frame's `Up` vector around the unit tangent via Rodrigues' formula by the linearly interpolated `Tilt` angle (degrees), matching `pkg/camera/path.go`.
  - `drawPath3DHandles3D` draws the curve, optional tilt ticks (`ShowPath3DTiltTicks` defaulting to `true`), tangent handle stems, segment midpoint markers, tangent circles (`Handle3DPathIn`, `Handle3DPathOut`), and diamond knots (`Handle3DPathKnot`) with selected/active highlight.
- **Interactive 3D handles, ray-plane dragging, and De Casteljau subdivision**:
  - `Handle3DKind` adds `Handle3DPathKnot`, `Handle3DPathIn`, `Handle3DPathOut`, and `Handle3DPathInsert`. `PickPath3DHandle` prioritizes discrete knot/tangent handles within `handle3DHitRadius`, then runs a continuous 3D projected screen-space closest-point search (32 coarse samples + 16 golden-section refinements clamped to `[0.02, 0.98]`) returning exact segment index and parameter `t`.
  - `BeginPath3DHandleDrag` inverts the full 3D world matrix (returning `false` safely on singular/zero-scale transforms without NaN), intersects screen rays against the camera-facing plane through the grabbed handle, and converts deltas into local space with `SnapPosition3D`.
  - `UpdateHandleDrag3DWith(sx, sy, breakTangent)` (wired to live `altHeld()` in `viewport3d_ui.go`) mirrors opposite tangents (`In == -Out`) by default and breaks tangents independently when `Alt` is held, computing from the immutable pre-drag snapshot so dynamic mid-drag `Alt` toggling cleanly reverts or re-mirrors the opposite handle.
  - `InsertPath3DPoint` and curve-insert drags apply exact 3D De Casteljau subdivision (`subdividePath3DPoints`), updating neighboring `Out`/`In` handles and linearly interpolating `Tilt` on both open segments and the closing segment when `Closed == true`.
  - Local and prefab/inherited objects are both supported: live drags write to `obj.Path3D` (local) or `ObjectOverride.Path3D` (`setOverrideOnDoc`), `CancelHandleDrag3D` restores exact pre-drag state with zero `History` entries, and `EndHandleDrag3D` commits one undoable `EditObjectDoc` step.
- **3D-scoped knot selection and per-knot Inspector UI**:
  - `SelectedPath3DPoint`, `SelectPath3DPoint`, `ClearPath3DPointSelection`, `RemovePath3DPoint` (minimum 2 knots, shifting or clamping selected knot index), `DeleteSelectedPath3DPoint`, `SetPath3DClosed`, `TogglePath3DClosed`, `CmdDeletePath3DPoint`, and `CmdTogglePath3DClosed` are strictly gated on `ViewMode3D`, `!playing`, `!HistoryPreviewActive()`, `!gizmo3DBlocked()`, `OverlayLegendSelection`, non-frozen objects, and agent touch-lock. `CmdDelete` and `Escape` handle selected Path3D knots only in `ViewMode3D` and clear cleanly on mode switch, tool switch, `pruneSelection`, and `renameSelectionID`.
  - `inspector_objects_ext.go` adds compact knot selector chips (`#0..#N-1`, synced with `SelectedPath3DPoint`), `Add`/`Split Segment`/`Remove` controls, and per-knot `P` (X/Y/Z), `In` (X/Y/Z), `Out` (X/Y/Z), and `Tilt (°)` fields backed by undoable `SetPath3DPoint`, with `len(obj.Path3D.Points)` added to `inspector.go`'s structure key so chip strips rebuild when knot counts change.

## Alternatives considered

- **Reusing the 3D transform gizmo (`GizmoMode3D`) per knot instead of camera-facing ray-plane dragging**: gives axis-constrained movement at the cost of extra clicks to select a knot before dragging and visual overlap with the object-origin gizmo when a knot sits near `(0, 0, 0)`. Camera-facing ray-plane dragging matches `Handle3DLightDirection` and lets authors click-drag any knot or tangent handle in one gesture while the Inspector provides exact per-axis numeric control.
- **Adding a `Clone()` method or helper to `pkg/sceneformat.Path3DDoc`**: would widen the public `pkg/sceneformat` API surface across packages when only `pkg/editor` needs deep copies during live drags. A private `clonePath3DDoc` helper keeps the change strictly scoped to `pkg/editor`.
- **Rendering an expanded form for every knot simultaneously in the Inspector**: becomes unwieldy on paths with dozens of waypoints. A compact knot chip selector synced with 3D viewport selection keeps the Inspector compact and uncluttered while giving immediate access to every knot's `P`, `In`, `Out`, and `Tilt`.

## Consequences

- **Benefits**: 3D `Path3D` splines render true cubic Bézier curves and roll tilt ticks in the 3D viewport and support full viewport handle dragging, mirrored/Alt-broken tangents, exact De Casteljau insertion, knot deletion, loop toggling, and per-knot Inspector editing with deterministic YAML round-trips and prefab override support.
- **Costs**: `PickPath3DHandle` runs continuous projected curve search on the selected `Path3D` object when no discrete handle is hit, and `drag3DState` adds Path3D drag snapshot fields.
- **Verification**: Covered by `pkg/editor/path3d_handles_test.go` (cubic tessellation vs straight chord, open/closed loops, 90° tilt roll verification, parented/rotated/negatively-scaled and singular zero-scale transforms, discrete & continuous curve picking, knot drag + grid snap + cancel + undo/redo, mirrored vs mid-drag Alt-broken tangents, 20-sample `< 1e-4` De Casteljau invariance on open and closing segments, knot deletion index shifting & 2D/3D isolation, live Inspector controls, YAML round-trip, locked/hidden/playing/history-preview/NaN/agent-touch guards, and prefab instance overrides).

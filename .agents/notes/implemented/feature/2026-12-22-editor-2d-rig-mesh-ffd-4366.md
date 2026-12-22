# Agent Note: 2D skeletal rig editor mesh editing, bone weight painting, and FFD keyframing

Status: implemented

## Problem

`pkg/skeletal` already supports weighted `MeshAttachment`s and `SlotTimeline.Deform` FFD keyframes, and `pkg/editor` rendered deformed mesh wireframes as read-only overlays, but the 2D skeletal rig editor lacked interactive tools to convert rigid sprite attachments into triangulated meshes, edit mesh vertices/triangles/UVs, bind or paint normalized bone weights, or keyframe FFD vertex offsets in animate mode (#4366). Authors had to hand-edit `.skel.yaml` coordinate, triangle, and weight arrays.

## Decision

Extend the 2D skeletal rig editor strictly inside `pkg/editor` (`rig_mesh.go`, `rig.go`, `rig_handles.go`, `rig_ui.go`) without altering the `.skel.yaml` schema or `pkg/skeletal`:

- **Canvas tool modes and handles (`RigToolMode`, `RigHandleMeshVertex`, `RigHandleMeshDeform`)**:
  - `RigToolPose` preserves existing bone and attachment-origin handle picking and drag behavior unchanged.
  - `RigToolMeshEdit` prioritizes mesh vertex picking on the selected slot, entering `RigHandleMeshVertex` in bind pose (Setup mode) and `RigHandleMeshDeform` when an animation is selected (Animate mode), with single and multi-vertex selection, zero-delta early-out in `EndRigDrag`, and exact world-delta inversion through each vertex's composite linear-blend-skinning + bind-slot 2x2 Jacobian (`computeRigVertexInvLinear`) so dragged deformed vertices land at the exact dragged canvas position after saving and reloading in `pkg/skeletal`.
  - `RigToolWeightPaint` routes canvas press/pan gestures into coalesced weight brush strokes (`BeginRigWeightStroke` / `PaintRigWeightAt` / `EndRigWeightStroke` / `CancelRigWeightStroke`) and renders a theme-aware bone-weight heatmap overlay (`rigWeightHeatmapColor`) built exclusively from `Editor.activePalette()` Spec tokens (`AxisZ`, `AxisY`, `Warning.Fg`, `AxisX`).
- **Mesh geometry and deform-track synchronization (`pkg/editor/rig_mesh.go`)**:
  - `ConvertRigAttachmentToMesh` turns a rigid sprite attachment into a triangulated `MeshAttachment` with boundary hull + configurable grid subdivisions (`SubdivX`/`SubdivY`) and optional normalized interior Steiner points triangulated deterministically via Bowyer-Watson Delaunay triangulation (`delaunayTriangulate2D`), computing exact `[0, 1]` UVs and initial 1.0 weight on the slot's bone.
  - `InsertRigMeshVertex`, `SplitRigMeshEdge`, and `DeleteRigMeshVertex` (enforcing minimum 3 vertices and filling interior vertex holes via ear-clipping or Delaunay fallback) synchronize every animation's non-empty `SlotTimeline.Deform` offset slice for that slot so `.skel.yaml` always satisfies `SkeletonData.Compile`.
  - `AddMeshTriangle`, `RemoveMeshTriangle`, `RetriangulateMesh`, and `SetMeshVertexUV` validate finite inputs, bounds, distinct non-degenerate winding, and uniqueness, committing undoable `swapRigCmd` entries through `editRig`.
- **Normalized bone weights and brush strokes**:
  - `normalizeMeshWeights` deduplicates bones, drops non-positive/non-finite entries, keeps the top `RigMeshMaxWeights` (`4`) deterministically (descending weight, ascending bone name), normalizes sums to `1.0`, and cleans `-0.0` to `0.0`.
  - `AutoBindMeshWeights` computes inverse-distance weights to bind-pose bone segments; `BindRigMeshBone` / `UnbindRigMeshBone` manage bound bones and safely redistribute weights; paint/subtract/smooth strokes coalesce multiple dabs into one undo command with zero-delta early-out.
- **Interaction lifecycle hygiene**:
  - `cancelRigInteractions` (cancelling both `CancelRigDrag` and `CancelRigWeightStroke`) runs before programmatic rig edits, `SaveRigYAML`/`SaveRigFile`/`SaveTab`, `Undo`/`Redo`, `Play`, `OpenProject`, `OpenDemo`, tab switches, skin/slot/tool switches, and Setup <-> Animate transitions (`SelectRigAnimation`).
  - `IsDragging()` reports active weight strokes alongside drags, and `rig_ui.go` scopes its `Escape` key handler via `core.Show` strictly while a drag or weight stroke is active.

## Alternatives considered

- **Exporting internal triangulation helpers from `pkg/sprite`**: rejected to keep file changes strictly isolated to `pkg/editor` while parallel PRs are active and because `pkg/sprite`'s ear-clipper only triangulates simple polygon rings, whereas mesh editing also needs interior Steiner-point Delaunay triangulation.
- **Adding a `boundBones` field to `.skel.yaml`**: rejected because it would change the version-1 `.skel.yaml` schema and break runtime round-trips; tracking explicit bound bones transiently in `rigState.meshBoundBones` unioned with `MeshAttachment.Weights` keeps `.skel.yaml` strictly schema-compatible.
- **Approximating FFD drag deltas via only the slot bone's inverse transform**: rejected because multi-bone weighted vertices bend away from the slot bone under rotated child bones; inverting each vertex's exact blended skinning + bind-slot 2x2 Jacobian guarantees dragged vertices match `pkg/skeletal`'s `DeformedMesh` exactly.

## Consequences

- **Benefits**: Authors can convert sprites to meshes, edit vertices/triangles/UVs, auto-bind and paint/smooth bone weights with live heatmap feedback, and keyframe FFD deformations interactively with full Undo/Redo and valid `.skel.yaml` saves.
- **Costs**: `delaunayTriangulate2D` and per-vertex Jacobian inversion run in `pkg/editor` on edit/drag actions rather than runtime playback, leaving `pkg/skeletal`'s zero-allocation hot path untouched.
- **Related notes audited**: [2D skeletal rig editor](2026-11-25-editor-skeletal-rig.md) and [skeletal weighted mesh attachments](2026-12-04-skeletal-mesh-attachments.md) remain accurate and complementary.

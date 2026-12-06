# Agent Note: Skeletal weighted mesh attachments

Status: implemented

## Problem

Skeletal attachments previously rendered atlas frames only as rigid sprites. Joints on capes, torsos, faces, and tails could not bend smoothly, rigs had no way to author weighted meshes or free-form vertex deform keys in `.skel.yaml`, and bounds, hit testing, and the editor rig viewport had no awareness of deformed mesh geometry.

## Decision

The version-1 `.skel.yaml` schema stays at version `1` and adds two optional fields: `mesh` on `Attachment` (`Mesh *MeshAttachment`) and `deform` on `SlotTimeline` (`Deform []DeformKeyframe`).

- **Wire format and canonical encoding**: `mesh` stores `frame`, flow lists `uvs`, `vertices` (bind pose in attachment space), and `triangles`, and `weights` with one flow line per vertex (`[{bone, w}, ...]`). `deform` stores flow keyframes `{time, offsets, curve, bezier}` where empty `offsets: []` means zero deformation. `Encode` writes rigid attachments as one-line flow mappings and mesh attachments as block mappings without emitting an empty top-level `frame: ""`.
- **Validation and compilation**: `SkeletonData.Compile` validates finite vertex/UV/offset values, triangle index bounds, one to four non-negative weights per vertex summing to `1 ± 0.001`, valid bone references, and that every slot with `deform` keys has a mesh attachment and that non-empty offsets match the vertex count of every mesh the slot has in any skin. The per-slot deform buffer is sized for the slot's largest mesh and its offsets apply as a prefix, so accepting offsets that fit only one skin's mesh would shift another skin's vertices with the wrong deltas; the error names the skin whose mesh does not match. It precomputes bind-pose world bone inverses (`B_i^-1`), slot attachment bind transforms, and flat bone-indexed weight tables (`compiledMesh`) plus per-slot buffer capacities.
- **CPU skinning and drawing**: `UpdateWorldTransforms` updates per-bone skin matrices `S_i = W_i * B_i^-1` so bind pose renders every vertex at its exact bind position and rotated bones deform weighted vertices proportionally around their joints. `Skeleton.Update` and `Crossfade` sample and blend `deform` keyframes into pre-allocated per-slot buffers with zero allocations. `Skeleton.Draw` preserves back-to-front slot draw order by flushing consecutive rigid sprites (`sprite.Batch`) and consecutive mesh attachments (`core.Drawing.DrawVertices`), remaps normalized UVs through trimmed atlas frames (`OffsetX`, `OffsetY`, `Width`, `Height`) clamped inside the packed rectangle to prevent atlas bleeding, and modulates vertex color by slot/skeleton alpha and tint.
- **Bounds, hit testing, and editor wireframes**: `Skeleton.Bounds()` and `Skeleton.HitTest(x, y)` (and `sceneformat.BuiltScene.HitTest`) evaluate deformed mesh vertices and triangles front-to-back with zero allocations. `Skeleton.DeformedMesh(slot, dst)` exposes world-space deformed vertices and triangle indices so `editor.DrawRigViewport` overlays live deduplicated triangle wireframes (and vertex dots on the selected mesh slot) without duplicating skinning math.

## Alternatives considered

- Replacing `Skin map[string]Attachment` with a separate mesh map would split slot lookups and complicate skin fallback. Keeping `Mesh` as an optional field on `Attachment` preserves one lookup and existing rigid rigs.
- Skinning by passing a `map[string]BoneTransform` into `DeformMeshInto` inside `Skeleton.Draw` previously copied bones into a map, allocated a validation map per call, and lacked bind-pose inverses (shifting child-weighted bind vertices). Precompiling bone indices and bind inverses on `SkeletonData` fixes bind-pose correctness and brings CPU skinning, bounds, and hit testing to zero allocations while keeping `DeformMesh`/`DeformMeshInto` backwards-compatible (and also allocation-free for `DeformMeshInto`).
- Clamping trimmed UVs inside the packed frame rect vs leaving out-of-frame UVs unclamped: leaving them unclamped would sample neighboring packed sprites in an atlas when a mesh has vertices in trimmed margins; clamping keeps interior trimmed UVs exact and guarantees no atlas bleeding.

## Consequences

Weighted mesh attachments and deform keyframes round-trip deterministically in `.skel.yaml`, validate against `website/public/schemas/skeletal.v1.json`, render through `core.Drawing.DrawVertices` in exact slot order with trimmed frame UV remapping, drive `Bounds()` and `HitTest()`, and display live wireframes in the editor rig view.

CPU skinning of 10 rigs with 3 meshes of 50 vertices allocates `0 B/op, 0 allocs/op`. Full `Draw` adds zero allocations in `pkg/skeletal` beyond NSGo's `core.Drawing.DrawVertices` itself (which copies vertices into a new `[]CanvasVertex` and `*CanvasMesh` per call in `internal/driver/canvas_vertices.go`). Tests cover bind pose, weighted bone rotation, deform interpolation and crossfading, trimmed UVs, interleaved draw order, alpha/tint, validation errors, canonical round-trip, zero-allocation benchmarks, before/after cape renders, scene hit testing, and editor rig wireframes.

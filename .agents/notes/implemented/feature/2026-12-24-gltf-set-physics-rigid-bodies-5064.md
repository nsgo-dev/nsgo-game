# Agent Note: Write KHR_physics_rigid_bodies into an existing GLB (#5064)

Status: implemented

## Problem

`Document.PhysicsRigidBodies` reads `KHR_physics_rigid_bodies` and `KHR_implicit_shapes` ([reader](2026-12-21-gltf-khr-physics-rigid-bodies-4103.md)), and `scenemodel.ExportGLB` writes them for a built scene ([writer](2026-12-23-scenemodel-export-glb-physics-4911.md)), but nothing wrote them into a GLB as it stands. A physics authoring step, such as headless Kiln's `physprop`, had to re-export the whole model, which rewrites materials, accessors, compression and extensions `scenemodel` does not keep, or patch the JSON with its own writer.

## Decision

- **`gltf.SetPhysicsRigidBodies(data, p)` edits only the physics members.** It parses the GLB JSON as an ordered member list (the `jsonObject` `DecompressGLB` uses), rewrites the two root extensions, the `KHR_physics_rigid_bodies` member of each node whose physics is added, changed or removed, and the two names in `extensionsUsed`; every other member keeps its bytes and the BIN chunk is copied. A name leaves `extensionsRequired` when its extension is no longer written and is never added there. Extension names inside `extensions` match exactly, as a decoded map reads them. A nil or empty `p` removes both extensions, and a file without either comes back unchanged.
- **Validation reuses the reader.** After writing, a minimal `Document` (node parents, extensions, mesh count) built from the new JSON runs `PhysicsRigidBodies`, so writing accepts exactly what loading accepts. The error keeps the reader's field path and gets a fix that names `SetPhysicsRigidBodies`. Node order and range are checked before writing because they decide which JSON node is edited.
- **Lossless for what the reader models.** Presence that the typed values record (`HasMass`, `HasMin`, a nil versus empty filter list, a nil versus empty `Materials`) decides what is written, so `Load(SetPhysicsRigidBodies(glb, p)).PhysicsRigidBodies()` equals `p`. Fields without a presence flag are left out at their reader default (gravity factor 1, identity orientation, zero velocities, zero drive targets, stiffness and damping, zero limit damping); materials always write all three numbers. A shape is written as its `Raw` while `Raw` still parses to the shape's fields, which keeps extras and unknown shape types; an edited shape is written from its fields.
- **One JSON schema for both writers.** The property structs moved from `scenemodel` to `internal/khrphysics`, which `scenemodel` uses through type aliases and `gltf` fills from `PhysicsRigidBodies`. Enumerations there are strings because `gltf` imports the package. Collision filter lists use `omitzero` so an empty `collideWithSystems` (collide with nothing) is written; `scenemodel` never builds an empty list, so its output is unchanged.

## Alternatives considered

- **Let `ExportGLB` build a `PhysicsRigidBodies` and call the new encoder**, as the issue suggests: one mapping instead of two. Rejected because `PhysicsJointDrive` has no presence flags for `positionTarget`, `velocityTarget`, `stiffness` and `damping`, and `ExportGLB` writes explicit zeros for some of them (a position drive's zero target, a damping-only drive's zero stiffness), so its output would change bytes; the export must stay byte-identical. Adding presence flags would change an existing exported type for a byte-level detail.
- **Validate by loading the whole result with `Load`**: the strongest check, but it decodes every buffer and fails on problems unrelated to physics, such as external buffers without a resolver.
- **Re-marshal the whole JSON through `map[string]json.RawMessage`**: simpler, but it reorders every object's members, which the "only that node's extensions" acceptance rules out.

## Consequences

- **Benefits**: tools add, replace or strip physics without touching the visual asset; the reader and both writers share one schema and one set of validation rules.
- **Costs and known limits**: extras or unknown properties inside physics materials, filters, joints and node extensions are not kept, since `PhysicsRigidBodies` has no place for them; a non-unit `InertiaOrientation` is written as given and loads normalized; a `PhysicsMotion` built by hand needs `GravityFactor` 1 for full gravity; trailing GLB chunks other than BIN are dropped, as `DecompressGLB` does.
- **Verification**: `pkg/gltf/physics_write_test.go` round-trips a file with every property next to unrelated extensions, extras and unknown members (identical BIN chunk, identical JSON outside physics, equal `PhysicsRigidBodies`, idempotent second pass), removes the data with nil and with an empty value, adds a box collider and dynamic motion to node 2 of a file without physics and checks that only that node's `extensions`, the root `extensions` and `extensionsUsed` change, checks shape `Raw` handling, and covers 18 validation errors. The existing `pkg/scenemodel` physics export tests pass unchanged, and the GLB bytes of every export in them hash the same before and after the move of the JSON types.

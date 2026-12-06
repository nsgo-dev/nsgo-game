# Agent Note: Scene cloth3d component, deterministic SimulateTo, and in-place deforming mesh upload

Status: implemented

## Problem

`pkg/physics3d` already provides a deterministic XPBD cloth solver (`SoftWorld`, `ClothConfig`, `AddCloth`, `ClothGrid`, `PinParticle`), but scene YAML files could not declare cloth and `scenemodel.Renderer` had no path to deform or re-upload mesh vertices after `NewRenderer`. Headless renderers (such as `kiln-app`) pose frames at arbitrary or repeated timestamps `t` and require bit-identical geometry and pixels regardless of call order.

## Decision

1. **Built-in `cloth3d` component and schema (`pkg/sceneformat`)**:
   - `Cloth3DComponent()` (`"cloth3d"`) is registered alongside the physics components in `RegisterPhysicsComponents` / `PhysicsComponentRegistry`, added to `SceneSchema(nil)`, `tools/gameschema`, and `isLayeredPhysicsComponent` (so `layer`/`mask` validate against `PhysicsLayerTable`).
   - `FieldVec3` (`[3]float64`), `Field.ExclusiveMin`, and `Field.Enum` on `FieldStringList` were added to `sceneformat` so `wind`, strictly positive dimensions/mass/radius/rate, and `pins` (`topLeft`, `topRight`, `bottomLeft`, `bottomRight`, `top`, `bottom`, `left`, `right`) are enforced both by the component registry and by the draft-07 JSON Schema.
   - `validateCloth3D` runs inside `validateDoc`, and `validateModel` refuses `cloth3d` combined with `mesh`, `model`, `gridMap`, `terrain`, or `csg`. Returning `*FieldError` lets `ParseWith` convert every invalid `cloth3d` field or combination into a `*loaderr.Error` carrying file, line, and column whether or not `ParseOptions.Components` is supplied.
   - `BuildStaticColliders3D` reuses `buildShape3D`, `buildTriMesh3D`, `buildHeightfield3D`, and layer/material helpers from `BuildPhysics` to extract static non-trigger `collider3d` shapes (objects without `body3d` or with `body3d.kind: static`) while excluding dynamic, kinematic, and trigger bodies.

2. **Deterministic simulation and local-space deforming mesh (`pkg/scenemodel`)**:
   - `Build` / `BuildWith` leaves `Built.Cloths` and `Built.ClothList` nil and skips static collider construction when a scene has no `cloth3d` objects, keeping zero allocation and byte-identical rendering for existing scenes.
   - Each `cloth3d` object gets its own `physics3d.SoftWorld` populated with the scene's static colliders plus `Built.CSGColliders`, an unshared `render3d.Mesh` (`meshKey.cloth`), double-sided shading (`Material.DoubleSided = true`), and `ShadowDoubleSided` when `castShadow` is unset.
   - `(*Cloth).SimulateTo(t)` advances in fixed steps of `round(1s / rate)` to `floor(t * rate)` steps. Rewinding below the current step count restores the immutable `restParticles` snapshot and resimulates from step 0; unchanged step counts are no-ops; advancing calls reuse the live state.
   - Particle positions live in world space for collision with world-space static colliders and are mapped back into the object node's local space through the inverse of its built world matrix (`worldToLocal`), recomputing area-weighted smooth normals in place and updating `Node.SetLocalBounds`.
   - `Built.SimulateTo(t)` drives every cloth in `Built.ClothList`.

3. **In-place GPU vertex rewrite (`pkg/render3d`, `pkg/scenemodel`)**:
   - `(*render3d.GPUMesh).UpdateVertices(dev, m, scratch)` validates the vertex count and attributes, writes interleaved vertices via `dev.WriteBuffer(g.vertices, 0, scratch)` without reallocating GPU buffers, and updates `g.bounds`.
   - `scenemodel.Renderer.prepare` checks each visible part's `cloth` revision and calls `UpdateVertices` only when `pr.clothRev != pr.cloth.revision`, reusing `r.clothVertexScratch`. Updated mesh bounds flow into `r.worldBounds()` (directional shadow fit) and `render3d.DrawItem.WorldBounds` (frustum culling).

## Alternatives considered

1. **Rebuilding and swapping `GPUMesh` via `Renderer.Remove` / `Renderer.Add` each frame**: simpler in `Renderer`, but allocates and destroys GPU buffers every frame and churns bind groups and draw records. Rejected in favor of rewriting the existing `gpu.UsageCopyDst` vertex buffer in place via `GPUMesh.UpdateVertices`.
2. **Storing cloth vertices in world space on a detached root-level node**: avoids `worldToLocal` multiplication per vertex, but breaks the invariant that a scene object's `*Drawable` and `LocalBounds` live on `Built.Objects[id]` (used by visibility, layer masks, picking, and `AttachmentKey`). Rejected; multiplying by the fixed `worldToLocal` matrix preserves all node tree invariants.
3. **Validating `cloth3d` only through `ParseOptions.Components`**: requires callers to pass `PhysicsComponentRegistry()` and returns `*ComponentError` instead of `*loaderr.Error`. Rejected because scene loaders without a custom registry (including `scenemodel` and headless renderers) must still reject malformed `cloth3d` with `*loaderr.Error` carrying file, line, and column.

## Consequences

- **Benefits**: scene files can author draping cloth, curtains, and flags in YAML with full JSON Schema validation and `loaderr` diagnostics; `SimulateTo(t)` guarantees bit-identical particle positions and rendered pixels for arbitrary out-of-order or repeated timestamps; `Renderer` rewrites only dirty cloth vertex buffers in place with zero overhead for scenes without cloth.
- **Costs**: each cloth holds its own `physics3d.World` wrapper (reusing shared `TriMeshCollider` and `HeightfieldCollider` pointers) and re-simulates from step 0 when seeking backward; object transforms are baked at build time and dynamic/kinematic body collisions are deferred to future work.
- **Verification**: `pkg/sceneformat/cloth3d_test.go` (schema, round-trip, and `loaderr` line/column checks with and without a registry), `pkg/render3d/mesh_test.go` (`TestGPUMeshUpdateVerticesInPlace`), `pkg/scenemodel/cloth3d_test.go` (repro build/drape goldens at `t=0` and `t=2s`, curtain pins/wind, determinism across fresh/rewind/incremental paths, CSG/static collider filtering, zero-overhead regression), and `pkg/scenemodel/cloth3d_internal_test.go` (in-place GPU buffer identity, frustum culling, and moving cast shadows).

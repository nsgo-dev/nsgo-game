# Agent Note: Scene mesh deforms (twist, bend, taper) applied at build time

Status: implemented

## Problem

A scene object could draw a primitive, a CSG tree or a glTF mesh, but nothing could bend, twist or taper that geometry, so a twisted column or a bent pipe needed a pre-deformed glTF made in another tool, which defeats text-only authoring (#3209). Primitives are shared through one cached `render3d.Mesh` and one `MeshID` per shape, and CSG results through a content-hashed cache, so a per-object change to their vertices must not leak into other objects or into the GPU meshes the renderer shares by canonical mesh key.

## Decision

`sceneformat.ObjectDoc.Deform` and `ObjectOverride.Deform` hold an ordered list of `DeformDoc` (`kind` twist, bend or taper; `axis`; `angle`; `factor`; `limits`; `slices`), version 4 only. Semantics follow Blender's Simple Deform: the angle or taper covers the deformed range (the bounds along the axis narrowed by `limits`), the mesh below the range is unchanged and above it follows rigidly, and a bend keeps the deformed range's length on a circular arc.

`scenemodel.builder.object` calls `deformObject` after the geometry switch and before shadow settings, occluders and pick colliders are derived. `deformObject` measures each deform's bounds once over all finest parts of the object, so multi-material parts, every LOD level and the CSG collision mesh bend as one shape. `meshDeform.apply` works on a copy: it cuts triangles at evenly spaced planes along the axis (shared edges share the new vertex; every attribute is interpolated), moves positions, transforms normals by the cofactor of a central-difference Jacobian and tangents by the Jacobian, re-orthogonalised. Each deformed part and LOD level gets a fresh `MeshID` from `allocUniqueMeshID` and a zero `meshKey` through `refreshPartGeometry`, which `Built.GeometryChanged` shares, so the renderer keys it per `Built` instead of sharing the undeformed GPU mesh. `BuildObject` now reports `Built.Meshes` as `nextMeshID`, as `Build` does, so those IDs are in range.

Validation is split in two. `validateDeform` checks values and the version on documents and override probes alike. `validateDeformSource` runs only on objects in the document, where children are visible: it allows `mesh`, a CSG root (combiner or standalone primitive) and `model` with `modelMesh`, and refuses `gridMap`, `terrain`, `modelNode`, a whole model and a CSG operand of a combiner. An override cannot see the object it changes, so `Resolve`'s final validation applies the source rule to the merged scene.

`LightmapSceneHash` hashes a static object's deform list in order (kind, axis, angle, factor, limits, slices) behind a `deform` tag written only when the list is non-empty, so changing a deform marks a baked lightmap sidecar stale while the digest of every scene without deforms stays as it was.

With `array` on the same object, each copy is built in its own local space and `deformObject` measures the bounds over all copies' parts, which share that local frame, so every copy is deformed the same way rather than the array bending as one shape.

Merging treats the list as one value: one side's change wins, and different changes on both sides are a field conflict, like `mergeStringSlice`. Clones and override application copy the list and each `Limits` pointer.

## Alternatives considered

- Ship the YAML contract first and the runtime later. It keeps the PR small, but a scene that validates and silently renders an undeformed mesh is worse than one that is refused, so the field lands with the builder.
- Deform each part against its own bounds. It is simpler, but a multi-material CSG result or glTF mesh would tear apart along material seams, and LOD levels would bend differently from the finest level.
- Analytic Jacobians per kind. They are exact, but three hand-derived matrices with the limit clamps are easy to get subtly wrong; a central difference in float64 is accurate well beyond float32 output and works for every kind, at six extra evaluations per vertex at build time.
- Keep the canonical mesh key with a fresh `MeshID`, as the lightmap UV2 path does. The renderer shares GPU meshes by canonical key across `Built` instances, so a deformed box would draw as the shared undeformed one; a zero key avoids that.

## Consequences

- Deformed objects do not share geometry: ten objects with the same deform on `mesh: box` upload ten meshes. Sharing identical deforms would need a key over the deform list and is left out until it matters.
- Slicing multiplies triangles (up to 256 bands), also on coarse LOD levels and the CSG collider.
- `deform` on `modelNode`, whole models, grid maps, terrains and CSG operands, lattice deforms and animated deforms remain follow-ups; validation refuses them instead of ignoring them.
- Tests: value and source validation with field paths, YAML round trip, override and clone isolation, merge conflicts, lightmap hash coverage, twist, bend, taper and limits geometry, slicing attribute interpolation, LOD and node bounds, shared-geometry isolation, picking and occluders, and the `deform.png` golden render.

Related: [CSG scene format](../architecture/2026-11-29-csg-scene-format-1394.md).

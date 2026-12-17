# Agent Note: Refresh a drawable's cached mesh IDs and LOD levels after a geometry edit

Status: implemented

## Problem

`scenemodel.Part` keeps private caches derived from its public geometry: `lodLevels`, the prebuilt `render3d.LODLevel` slice `Built.AppendDrawItems` hands out for a rigid part, and `meshKey` on the part and each `PartLOD`, which `Renderer` uses to share GPU meshes across `Built` instances. Tools on top of `scenemodel` (mirroring, symmetrizing, decimating, re-skinning) edit `Built` drawables after `Build`, and only internal code (`deformObject`) could refresh those caches, so `AppendDrawItems` kept the old level counts and `Renderer` could reuse the GPU mesh cached under the old key (#4048).

## Decision

- `Built.GeometryChanged(d *Drawable)` refreshes every part of `d`: each part and each coarser level gets a fresh `MeshID` taken from `Built.Meshes` (which grows, so `Renderer`'s range check holds), the canonical `meshKey`s are cleared so `Renderer` keys the meshes per `Built` and ID, level 0 takes the part's `Mesh`, `MeshID` and `VertexColors`, each level's `Triangles` and `Vertices` are recounted, and `lodLevels` is rebuilt for a rigid part and left nil for a skinned one, as `attachPartLODs` does. A rigid drawable's node bounds become its parts' bounds; a skinned drawable's are left to `UpdateSkinBounds`.
- `refreshPartGeometry(p, alloc)` holds that per-part logic and `deformObject` calls it with `builder.allocUniqueMeshID`, so the build-time and public paths cannot drift apart.
- The method works on a whole drawable rather than one part because the node bounds belong to the drawable and fresh IDs need the `Built`.
- `lodLevels` is rebuilt as a new slice, so draw items appended before the call keep the levels they were built with.
- A `Built` already registered with a `Renderer` is removed and added again; `Renderer` acquires a part's GPU meshes at `Add`.

## Alternatives considered

- **Derive `lodLevels` lazily in `AppendDrawItems`**: it would fix the counts without a call, but `lodLevels` exists so frame submission does not allocate, and it would not fix the stale `meshKey`, which `Renderer` needs refreshed anyway.
- **`(*Part).GeometryChanged()`**: the shape the issue suggests first, but a part cannot allocate a `MeshID` that is unique in its `Built`, and keeping the old ID with a cleared key would let `Renderer` reuse the mesh cached for the old geometry under that `Built` and ID.

## Consequences

- Tools that edit `Built` geometry get correct draw item counts and fresh GPU uploads with one call; `Built.Meshes` grows by the number of refreshed meshes, and refreshed parts no longer share GPU meshes with identical geometry elsewhere.
- Morph targets are not rebuilt: a part whose base `Mesh` is edited keeps its morph targets as they were.
- Verification: `pkg/scenemodel/geometry_changed_internal_test.go` covers a rigid part with LOD levels (`TestGeometryChangedRigidLODs`), a part without levels (`TestGeometryChangedPartWithoutLODs`) and `Renderer.Add` uploading the edited part and level rather than the shared box mesh (`TestGeometryChangedRendererUploadsNewGeometry`); `TestDeformObjectLODs` covers the shared helper on the deform path.

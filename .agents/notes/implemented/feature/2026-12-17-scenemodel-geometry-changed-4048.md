# Agent Note: Refresh a drawable's cached mesh IDs and LOD levels after a geometry edit

Status: implemented

## Problem

`scenemodel.Part` keeps private caches derived from its public geometry: `lodLevels`, the prebuilt `render3d.LODLevel` slice `Built.AppendDrawItems` hands out for a rigid part, and `meshKey` on the part and each `PartLOD`, which `Renderer` uses to share GPU meshes across `Built` instances. Tools on top of `scenemodel` (mirroring, symmetrizing, decimating, re-skinning) edit `Built` drawables after `Build`, and only internal code (`deformObject`) could refresh those caches, so `AppendDrawItems` kept the old level counts and `Renderer` could reuse the GPU mesh cached under the old key (#4048).

## Decision

- `Built.GeometryChanged(d *Drawable)` refreshes every part of `d`: each part and each coarser level gets a fresh `MeshID` taken from `Built.Meshes` (which grows, so `Renderer`'s range check holds), the canonical `meshKey`s are cleared so `Renderer` keys the meshes per `Built` and ID, level 0 takes the part's `Mesh`, `MeshID` and `VertexColors`, each level's `Triangles` and `Vertices` are recounted, and `lodLevels` is rebuilt for a rigid part and left nil for a skinned one, as `attachPartLODs` does. A rigid drawable's node bounds become its parts' bounds; a skinned drawable's are left to `UpdateSkinBounds`.
- `refreshPartGeometry(p, alloc)` holds that per-part logic and `deformObject` calls it with `builder.allocUniqueMeshID`, so the build-time and public paths cannot drift apart.
- The method works on a whole drawable rather than one part because the node bounds belong to the drawable and fresh IDs need the `Built`.
- `lodLevels` is rebuilt as a new slice, so draw items appended before the call keep the levels they were built with.
- A part whose `Mesh` no longer matches its morph base's vertex count loses its targets through `Drawable.SetMorphTargets(i, nil)`, and a coarser level in the same state drops its own: `Renderer` uploads a morph part from the morph base, so stale targets would draw the unedited geometry, and deltas for the old vertices cannot be mapped onto new ones. Level 0 takes the part's targets. A coarser level that kept its vertex count is rebased on its edited `Mesh` through `partMorph`, because `Renderer` uploads a level's morph base without substituting its `Mesh`. The part itself needs no rebase; `partMorph` already substitutes `Mesh` at `Add`.
- `Renderer` acquires a part's GPU meshes when it registers a `Built`, so a `Built` added with `Renderer.Add` is removed and added again; the base `Built` passed to `NewRenderer` has no handle and `Remove` ignores base handles, so it needs a new `Renderer`.

## Alternatives considered

- **Derive `lodLevels` lazily in `AppendDrawItems`**: it would fix the counts without a call, but `lodLevels` exists so frame submission does not allocate, and it would not fix the stale `meshKey`, which `Renderer` needs refreshed anyway.
- **`(*Part).GeometryChanged()`**: the shape the issue suggests first, but a part cannot allocate a `MeshID` that is unique in its `Built`, and keeping the old ID with a cleared key would let `Renderer` reuse the mesh cached for the old geometry under that `Built` and ID.

## Consequences

- Tools that edit `Built` geometry get correct draw item counts and fresh GPU uploads with one call; `Built.Meshes` grows by the number of refreshed meshes, and refreshed parts no longer share GPU meshes with identical geometry elsewhere.
- A decimated or remeshed part loses its morph targets and `Drawable`'s weights reset, as `SetMorphTargets` resets them; a tool that wants to keep a rig reads `MorphTargets` before the edit and sets transferred targets after it.
- Verification: `pkg/scenemodel/geometry_changed_internal_test.go` covers a rigid part with LOD levels (`TestGeometryChangedRigidLODs`), a part without levels (`TestGeometryChangedPartWithoutLODs`) `Renderer.Add` uploading the edited part and level rather than the shared box mesh (`TestGeometryChangedRendererUploadsNewGeometry`) and morph targets dropped or rebased by vertex count (`TestGeometryChangedMorphTargets`); `TestDeformObjectLODs` covers the shared helper on the deform path.

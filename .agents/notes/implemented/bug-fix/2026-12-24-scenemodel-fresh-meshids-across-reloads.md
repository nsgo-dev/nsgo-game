# Agent Note: Fresh MeshIDs across data layer reloads cost only the count, and every MeshID source shares one numbering

Status: implemented

## Problem

[2026-12-24-scenemodel-sublevel-ids-and-capture-stats.md](2026-12-24-scenemodel-sublevel-ids-and-capture-stats.md) keeps unloaded objects' MeshIDs reserved and leaves parts with geometry of their own (skinned, deformed, sidecar-lightmapped, generated LODs) taking a fresh MeshID on each build, so every data layer reload of such an object raises `Built.Meshes`. Whether that was only a counter or a leak depended on whether anything a `Renderer` holds is keyed by the builder's MeshID and outlives the object.

It is not. `Renderer` uploads each part into a refcounted slot found by `meshResKey` (`dynamic.go`): the canonical `meshKey` for shared geometry, otherwise the `(*Built, MeshID)` pair, where the `*Built` is the segment view `newSegment` makes for each load, or the `*Part` for a skinned part. `syncDataLayers` removes the handle of an unloaded segment, `releaseHandle` drops each part's slot refs, and `releaseMesh` frees the GPU buffers, deletes the `meshByKey` entry and returns the slot to `freeMeshSlots`. The lightmap mesh cache keyed by MeshID lives in one handle (`setupHandleLightmaps`) and `releaseHandleLightmaps` closes it; the ray tracing BLAS cache drops entries a frame does not use; `mtoonParts`, the surface map parts and the matcap bindings are keyed by `*Part` and released with the part. Nothing sizes an allocation by `Built.Meshes`.

Reading the numbering turned up a real reuse: `Built.GeometryChanged` gives out IDs by raising `Built.Meshes`, and `BuildSoftBodies` gave them from the largest live part MeshID plus one without raising `Built.Meshes`. The data layer builder kept counting from its own `nextMeshID`, so a later `SetDataLayer` load handed an edited or soft-body part's ID to other geometry and lowered `Built.Meshes` below live IDs. GLB export deduplicates geometry by MeshID within one `Built`, so it would write one mesh for both.

## Decision

- `Built.Meshes` documents that fresh IDs raise it on every reload and that it counts IDs, not memory, because a `Renderer` frees an unloaded object's GPU meshes.
- `loadDataLayerObjects` moves the builder's `nextMeshID` up to `Built.Meshes` before it builds, so every ID source continues one numbering.
- `BuildSoftBodies` starts its IDs at `Built.Meshes` (or above the largest part MeshID, for a `Built` assembled by hand) and raises `Built.Meshes` past each one.
- Build steps that replace a part's geometry after it has an ID (deform, a sidecar's UV2, the envelope skin bake) take it through `builder.replacedMeshID`: a part keeps an ID `allocUniqueMeshID` gave it, which no other part holds and no `Renderer` has seen, and takes a fresh one only in place of a shared canonical ID. An envelope-skinned primitive, deformed or not, so holds one ID per copy, and a deformed or skinned part whose LODs were generated from geometry without a canonical key keeps their IDs. `GeometryChanged` runs after the build, when a `Renderer` may hold the old geometry, and still gives every part and level a fresh ID (#5024 and its follow-up).
- `TestRendererFreesFreshMeshIDsAcrossDataLayerReloads` reloads a deformed box, an envelope-skinned box and a shared sphere four times on the software renderer and checks that `Built.Meshes` rises by the same amount on every reload while the live resource summary and the renderer's `RenderStats` byte totals match the first cycle's when loaded and when unloaded. `TestSetDataLayerKeepsMeshIDsGeometryChangedAndSoftBodiesGaveOut` checks that no MeshID names two meshes after `GeometryChanged`, `BuildSoftBodies` and a load.

## Alternatives considered

- **Give a reloaded object's fresh parts their previous IDs**: the count would stay flat, but an object's geometry can differ between builds (a lightmap sidecar or deform parameters edited between loads), and any cache a caller keys by MeshID would then serve the old mesh; the count costs nothing to keep rising.
- **Have `GeometryChanged` and `BuildSoftBodies` allocate through the data layer builder**: it would cover only those two callers, while syncing at load time covers anything that raises `Built.Meshes`, the exported field a caller may also set.

## Consequences

- `Built.Meshes` can grow without bound over many reloads of objects with fresh IDs; it stays a `uint32` ID space, so four billion part builds are the limit.
- `BuildSoftBodies` now changes `Built.Meshes`.
- Ray tracing, export and picking paths were checked by reading, not by a reload test.
- IDs still go unused in two cases: the LOD levels of an envelope-skinned object, which the bake drops after they got IDs, and the canonical ID a deformed or skinned object reserves for its source geometry when nothing else draws that geometry.

# Agent Note: a part's Mesh is the base its morph targets add to

Status: implemented

## Problem

A part with morph targets kept its base shape in the internal `render3d.MorphMesh`, separate from `Part.Mesh`. `Renderer`, `Drawable.PosedMesh`, CPU skinning and `ExportGLB` all read that internal base, so a caller that edited `Part.Mesh` after `Build` (normalize, center, ground, any same-count reshape) drew and exported the old shape without a report. Nothing returned the target deltas either, so tools recovered them by evaluating each target alone through `PosedMesh` (nsgo-dev/nsgo-game#3881).

## Decision

- `Part.Mesh` is authoritative: `partMorph` in `pkg/scenemodel/build.go` returns the morph mesh with its base taken from `Mesh`, and every reader of the base (`acquireMorphMesh`, `PosedMesh`, `posePart`, `poseSkinnedPart`, `exportPartGeometry`) goes through it. It never writes the `Part`, so `ExportGLB` and `PosedMesh` stay read-only.
- `Renderer` records the morph mesh it built an unskinned part's `GPUMorphMesh` from on the `partRecord` (`partRecord.morph`) and rebuilds the colored, outline and tangent buffers from that record, not from the current `Mesh`, so those passes draw the shape the shadow and depth passes do after a later edit.
- `Renderer.poseSkinnedPart` runs every frame for an animated character, so it calls `partMorphCached` with a cache on its `partSkinState`: the cache keeps copies of the `Mesh` positions and normals it derived from and is reused while they compare equal, which catches edits in place and costs one comparison instead of an evaluation and up to four vertex arrays per part per frame.
- `Mesh` is the shape at the targets' initial weights (glTF `mesh.weights`). With all of them zero, the base is `Mesh` itself and the check is a slice identity test. Otherwise the internal base is kept while `Mesh` equals its evaluation at those weights, so an unedited glTF exports its source base bit for bit, and an edited `Mesh` gives the base positions `Mesh`'s less the weighted deltas. Normals are handled apart: the built `Mesh.Normals` are the morphed normals renormalized (`evalMorphMeshCPU`), so subtracting the weighted normal deltas does not give the source normals back (for a normal (0,0,1) with delta (2,0,0) at weight 1 it gives a normal 68 degrees off and flipped in X). While `Mesh.Normals` still equal the evaluation, the internal base normals are kept, so an edit to positions alone keeps the right shading; edited normals are taken as the base as they are.
- A `Mesh` whose vertex count changed still keeps the internal base, and `ExportGLB` reports `morph_targets` as before: the deltas cannot follow new vertices.
- `Drawable.MorphTargets(pi)` returns copies in `SetMorphTargets`'s form, with raw names (`""` for unnamed) and zero position deltas for a glTF target without `POSITION`, so the two round-trip.

## Alternatives considered

- **Report `morph_targets` when `Mesh` differs from the base**: the issue's fallback. It keeps the old shape and only reports the loss, while the deltas are still valid on the edited vertices.
- **Sync `Part.morph` from `Mesh` on first use**: cheaper on repeat reads, but it makes `ExportGLB` and `PosedMesh` mutate the `Built`, which callers may share across goroutines.
- **Cache the derived base on the `Part`, keyed on the identity of `Mesh.Positions` and `Mesh.Normals`**: an edit in place keeps the slice, so the cache would go stale, and writing it from `PosedMesh`, `WorldBounds` or `ExportGLB` mutates the `Built` for the same reason as above. The cache lives on the `Renderer`'s per-part state instead.
- **Subtract the weighted normal deltas from the built normals**: the first version did this; renormalization makes it wrong in direction, not only in length.

## Consequences

- **Benefits**: same-count edits reach drawing, posing and export without calling `SetMorphTargets` again, and tools read deltas directly.
- **Costs and known limits**: with non-zero initial weights each uncached read (`PosedMesh`, `Drawable` posing for `WorldBounds` and `UpdateSkinBounds`, `ExportGLB`) evaluates the targets once to compare; `Renderer`'s skinned posing keeps a per-part cache and a copy of the part's positions and normals. Edited normals cannot be told apart from the default pose, so they are the base as written, not less the deltas. A `Renderer` keeps the base it uploaded for an unskinned part, so an edit after that part's first `Prepare` is not drawn; the changelog and both docs say so. A skinned part is posed from its current `Mesh` every frame, so its edits are drawn.

## Verification

`pkg/scenemodel/morph_targets_test.go`: `TestMorphTargetsReadBack` round-trips named and unnamed targets with and without normal deltas; `TestMorphTargetsFollowEditedMesh` doubles a code-built box after `SetMorphTargets` and checks `PosedMesh` and the exported base and deltas; `TestMorphTargetsEditedMeshDefaultWeights` checks a glTF mesh with weights `[0.1 0.2]` exports its source base unedited and `Mesh` less the weighted deltas after an edit; `TestMorphTargetsEditedMeshNormals` uses a glTF target with normal deltas at weight 1 and checks the exported base normals stay the source normals when only positions are edited, that `PosedMesh` at weight 0.5 blends from them, that an edit in place is seen, and that edited normals are exported as written; `TestMorphTargetsNormalOnlyTargetRoundTrips` reads back a glTF target without `POSITION` as zero position deltas and passes it to `SetMorphTargets`; `TestMorphTargetsEditedMeshRenders` and `TestMorphTargetsEditedSkinnedMesh` check that `Renderer` draws a doubled unskinned box and a doubled skinned glTF quad, and that `Built.WorldBounds` poses the skinned quad from the edit at its default weight and at another. Turning `acquireMorphMesh`, `poseSkinnedPart` or `posePart` back to the internal base, or the normal base back to the subtraction, fails one of them.

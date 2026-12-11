# Agent Note: a part's Mesh is the base its morph targets add to

Status: implemented

## Problem

A part with morph targets kept its base shape in the internal `render3d.MorphMesh`, separate from `Part.Mesh`. `Renderer`, `Drawable.PosedMesh`, CPU skinning and `ExportGLB` all read that internal base, so a caller that edited `Part.Mesh` after `Build` (normalize, center, ground, any same-count reshape) drew and exported the old shape without a report. Nothing returned the target deltas either, so tools recovered them by evaluating each target alone through `PosedMesh` (nsgo-dev/nsgo-game#3881).

## Decision

- `Part.Mesh` is authoritative: `partMorph` in `pkg/scenemodel/build.go` returns the morph mesh with its base taken from `Mesh`, and every reader of the base (`acquireMorphMesh`, `updateMorphAuxBuffers`, `PosedMesh`, `posePart`, `poseSkinnedPart`, `exportPartGeometry`) goes through it. It never writes `Part.morph`, so `ExportGLB` and `PosedMesh` stay read-only.
- `Mesh` is the shape at the targets' initial weights (glTF `mesh.weights`). With all of them zero, the base is `Mesh` itself and the check is a slice identity test. Otherwise the internal base is kept while `Mesh` equals its evaluation at those weights, so an unedited glTF exports its source base bit for bit, and an edited `Mesh` gives the base `Mesh` less the weighted deltas.
- A `Mesh` whose vertex count changed still keeps the internal base, and `ExportGLB` reports `morph_targets` as before: the deltas cannot follow new vertices.
- `Drawable.MorphTargets(pi)` returns copies in `SetMorphTargets`'s form, with raw names (`""` for unnamed) and zero position deltas for a glTF target without `POSITION`, so the two round-trip.

## Alternatives considered

- **Report `morph_targets` when `Mesh` differs from the base**: the issue's fallback. It keeps the old shape and only reports the loss, while the deltas are still valid on the edited vertices.
- **Sync `Part.morph` from `Mesh` on first use**: cheaper on repeat reads, but it makes `ExportGLB` and `PosedMesh` mutate the `Built`, which callers may share across goroutines.

## Consequences

- **Benefits**: same-count edits reach drawing, posing and export without calling `SetMorphTargets` again, and tools read deltas directly.
- **Costs and known limits**: with non-zero initial weights each read evaluates the targets once to compare, and the derived normal base is `Mesh`'s normals less the weighted normal deltas, which is not renormalized. A `Renderer` still keeps the geometry it uploaded, so an edit after `Prepare` is not drawn.

## Verification

`pkg/scenemodel/morph_targets_test.go`: `TestMorphTargetsReadBack` round-trips named and unnamed targets with and without normal deltas; `TestMorphTargetsFollowEditedMesh` doubles a code-built box after `SetMorphTargets` and checks `PosedMesh` and the exported base and deltas; `TestMorphTargetsEditedMeshDefaultWeights` checks a glTF mesh with weights `[0.1 0.2]` exports its source base unedited and `Mesh` less the weighted deltas after an edit.

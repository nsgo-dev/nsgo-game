# Agent Note: Coarser LOD levels get morph targets after Build

Status: implemented

## Problem

`scenemodel.PartLOD` keeps a level's morph targets in the unexported field `morph`, which only the glTF loader filled. Tools that build or edit LOD chains after `Build` (splitting parts by texture set, regenerating levels after an edit) could set every other `PartLOD` field but not the targets, so their coarser levels stopped morphing while level 0 still did, and a character's face popped at the switch distance (nsgo-dev/nsgo-game#4080). Writing a test for the fix also showed that `Drawable.SetMorphTargets` on a part with levels left `LODs[0].morph` empty, and `Renderer` draws such a part through its levels, so level 0 drew unmorphed until `Built.GeometryChanged` synced it.

## Decision

- `Drawable.SetLODMorphTargets(pi, level, targets)` in `pkg/scenemodel/build.go` gives coarser level `level` (1 or more) of part `pi` a `render3d.MorphMesh` over the level's `Mesh` with zero initial weights. It takes the same `MorphTarget` form as `SetMorphTargets`, validated by the shared `newMorphMesh` (delta counts match the level's vertex count, finite deltas, unique names, `MorphMesh.Validate`).
- A level's targets are driven by the drawable's weights: `Renderer` (`dynamic.go`, `poseSkinnedLOD`) applies `d.morphWeights` to a level only when its target count matches, and `ExportGLB` (`lodMorphExportable`) writes a level's targets only when it has the drawable's count. So the call requires the drawable to have targets and the level's names to equal `Drawable.morphRawNames` in order, and it leaves the drawable's names and weights alone, unlike `SetMorphTargets`, which resets them.
- Level 0 is refused with a pointer to `SetMorphTargets`: level 0 is the part, and setting it through the level would bypass the drawable-wide name and weight reset `SetMorphTargets` performs.
- `SetMorphTargets` assigns the new morph mesh to `LODs[0].morph` as well, matching what `GeometryChanged` does.
- `Drawable.LODMorphTargets(pi, level)` reads a level's targets back through `morphTargetsOf`, shared with `MorphTargets`, naming them with the drawable's names when the counts match.
- `Drawable.SetLODExtraMorphTargets(pi, level, extra, targets)` and `LODExtraMorphTargets(pi, level, extra)` do the same for a level's `PartLOD.Extra` parts (#5164), sharing `coarserLOD`, `setLevelMorph` and `levelMorphTargets` with the level's own, so both follow one set of rules. A tool that edits an extra part's geometry needs them: `ExportGLB` writes a level's targets only when every part of the level has them, so one extra part without targets costs the whole level its own.
- `Renderer.syncMorphMeshes` in `pkg/scenemodel/dynamic.go` walks a part's coarser level slots even when the part's own slot is not a morph mesh, so a level given targets on a part without targets of its own follows `SetMorphWeights` and cutscene morph tracks instead of staying at the pose from `Renderer` registration.
- `Build` keeps a level whose number of targets differs from the drawable's, and the drawable's weights do not drive it: it is drawn in the shape of its own default weights, which `PartLOD.Mesh` holds. `Renderer.registerBuilt` drops the targets from the record of such a level that draws as an item of its own (own material, extra part, or rigid under a skin), since those took the drawable's weights unchecked: `NewRenderer` failed for a rigid level, and a skinned one was morphed by weights meant for other targets. `Renderer.wireframeMeshFor` makes the same comparison, since it blends a level's vertices itself.
- `Built.GeometryChanged` needs no change: it already rebases a coarser level's targets on an edited `Mesh` with the same vertex count and drops them when the count changes.

## Alternatives considered

- **Export the field as `PartLOD.Morph *render3d.MorphMesh`**: the issue's first suggestion, and the most direct for tools that already build `render3d` values. It would let callers set targets whose count or names disagree with the drawable's, which the renderer silently stops driving and the exporter reports as lost, and it would expose `render3d.MorphMesh`'s initial weights, which the drawable's weights replace anyway. A method validates at the call, like `SetMorphTargets`.
- **A `PartLOD.SetMorph` method**: it cannot see the drawable, so it cannot check the names against the targets that drive the level. Passing the drawable (`lv.SetMorphTargets(d, targets)`) would reach extra parts without an index, but accepts a drawable the level does not belong to.
- **One method with an extra index for both a level and its extra parts**: it changes the signature callers of `SetLODMorphTargets` use, and needs a magic index for the level itself.

## Consequences

- **Benefits**: a tool that rebuilds a part's LOD chain keeps its blend shapes on every level, drawn and exported, with the same validation the part's own targets get.
- **Costs and known limits**: a level cannot carry targets the drawable does not have; a level-only shape key would need its own weight channel. As with `SetMorphTargets`, a `Renderer` that already holds the drawable keeps the geometry it uploaded.

## Verification

`pkg/scenemodel/lod_morph_targets_test.go`: `TestSetLODMorphTargetsDrawsCoarserLevelMorphed` renders near and far on the software GPU and checks both levels draw raised at weight 1, with the targets from the model or from `SetMorphTargets` on level 0, and that a level left without targets draws as built; `TestSetLODMorphTargetsOnPartWithoutTargets` checks a level of a part without its own targets follows weights set after the `Renderer` prepared the drawable; `TestSetLODMorphTargetsValidates`, `TestExportGLBWritesSetLODMorphTargets` and `TestGeometryChangedKeepsSetLODMorphTargets` cover validation, export round trip and `GeometryChanged`. `pkg/scenemodel/lod_extra_access_test.go` covers the same for extra parts, and `TestLODMorphTargetCountMismatchDraws` a level with more, fewer or the only targets, rigid and skinned, and `TestWireframeLODMorphTargetCountMismatch` its wireframe.

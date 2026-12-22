# Agent Note: LOD levels keep their own material and pair by drawable

Status: implemented

## Problem

`attachPartLODs` in `pkg/scenemodel/lod.go` folded each coarser level into the base drawable's parts by part index, and `PartLOD` carried no material, so every coarser level drew with its base part's material (#4076). A billboard card replacing a trunk and a canopy was drawn with the trunk's material while the canopy kept drawing its last decimated level, and a level that merges materials drew with the wrong one. `render3d.Queue` chooses one level per `DrawItem` and keeps the item's material and pipeline, so a level could not switch material inside one item.

## Decision

- `PartLOD.Material` (`*Material`, nil meaning the part's) and `PartLOD.MaterialID` hold a coarser level's own material; `attachPartLODs` sets them when the coarser glTF part's `MaterialID` differs from the base part's, and `Part.LODMaterial(k)` returns what level k draws with. Level 0 always draws with `Part.Material`, so hand-built levels and user edits to `Part.Material` behave as before.
- Levels pair by drawable: coarser part i becomes level k of base part i, and a level with fewer parts gives the remaining base parts a hidden level, an empty `PartLOD.Mesh`. A level with no parts is still left out, as a failed or empty target was before, and so is a level a skinned drawable cannot bind (`matchLODSkins`): it hides no base part, so a rigid card next to a skinned character leaves every part drawing its own chain.
- `render3d.LODLevel.Hidden` makes `Queue.Build` cull an item while it selects that level, after recording the level for hysteresis, and, inside a cross-fade band, drop only the hidden level's share, so the item drawing the other level covers the band with it (`TestHiddenLODLevelCrossFadesWithItsPair`); `ShouldCastShadow` and `BuildShadowCasters` skip an item hidden at level 0, since shadow passes draw an item's finest level.
- A level with its own material is drawn as an item of its own that is hidden at every other level, and the part's item is hidden at that level. `Renderer` registers one `partRecord` per such level (`partRecordLevels`, `lodItemPart`), right after its part so a drawable's records stay contiguous; `Built.AppendDrawItems` emits the extra item with the part's ID, so `Built.Part` and `ResolvedDraw.LODIndex` still name the part and level.
- Every record or item of a drawable with any hidden level takes the union of its parts' (and own-material levels') bounds as `WorldBounds` (`partRecord.lodSync`, `lodSynced`). Equal bounds, thresholds and culling inputs make `Queue` select the same level for all of them each frame, including through hysteresis, so a card never draws together with the canopy it replaces.
- `ExportGLB` with `ExportOptions.LODs` writes each level's parts with `Part.LODMaterial` and leaves hidden parts out of the level's mesh, so the chain reloads with the same pairing.

## Alternatives considered

- **Switch material per resolved draw inside one item**: keeps one item per part, but the material decides the pipeline, blend list (opaque or transparent), draw uniform and outline, transmission and shadow-cutout handling, all fixed before `Queue.Build`; every pass would have to re-resolve them from `LODIndex`.
- **Add extra public `Part`s for coarse-only materials**: no renderer change, but such a part has an empty level 0 `Mesh`, which export, physics, picking and bounds code would all need to special-case.
- **A `LODGroup` field on `DrawItem` with group-keyed hysteresis**: keeps per-part culling boxes, but needs another `render3d` contract; sharing `WorldBounds` gets the same synchronisation from existing behaviour at the cost of coarser culling for those drawables only.

## Consequences

- `TestCoarserLODLevelDrawsWithItsOwnMaterial`, `TestBillboardLODReplacesEveryPart` and `TestExportGLBKeepsLODLevelMaterials` in `pkg/scenemodel/lod_material_test.go` and `TestHiddenLODLevelDrawsNothing` in `pkg/render3d/render3d_test.go` cover the three acceptance cases and the queue contract; `TestSkinnedDrawableLeavesOutUnboundFewerPartLevel` in `pkg/scenemodel/lod_material_internal_test.go` covers the skinned rule.
- A coarser level with more parts than the base still drops the extra parts; a base part has no empty level 0 to give them.
- A skinned part's own-material level is a record with its own skin state that `poseSkinnedParts` does not skin: `poseSkinnedLODs` skins it only when the plan draws its level, as it does a part's other coarser levels, so near characters pay for no extra mesh (`TestRendererSkinsOwnMaterialLODOnlyWhenDrawn`). Its box is stale until then, so the drawable's shared box and `worldBounds` leave it out (`partRecord.posedOnDraw`), and it records only the frame's joints and winding ahead of selection.
- A level record draws a copy of the level's material (`lodItemPart`), so `Renderer.Prepare` copies `PartLOD.Material` into it each frame (`partRecord.lodSrc`), and `cutscene.TimelinePlayer` (`materials3D`), `BindAnimClip` (`collectMaterialsForTarget`) and `ApplyPointers` (`PartLOD.gltfMatIndexPlus1`) animate each object's level materials alongside its parts'; without both, a fade or a glTF material animation would leave a distant tree's card unchanged (`TestTimeline3DMaterialAnimatesLODLevelMaterials`, `TestBindAnimClipAnimatesLODLevelMaterials`, `TestApplyPointersReachLODLevelMaterials`).
- The decal overlay projects onto level 0 meshes, so a record hidden at level 0 receives no projected decal (`TestDecalSkipsLODLevelRecords`); otherwise a decal near a tree would float on the card plane inside the canopy.
- Drawables with hidden levels are culled as one box and their parts switch together; other drawables keep per-part bounds and switching. Shadows still use level 0, so a card casts none and the base parts cast theirs at every distance.
- Related notes: [scene3d LOD and occluders](2026-11-25-scene3d-lod-occluders.md), [skinned LODs](2026-12-11-skinned-lods-3866.md).

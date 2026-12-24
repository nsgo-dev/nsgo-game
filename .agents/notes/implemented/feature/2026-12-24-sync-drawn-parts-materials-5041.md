# Agent Note: Material feature sync covers only the part records a frame draws

Status: implemented

## Problem

[Post-build material feature changes](2026-12-24-material-feature-gpu-sync-5009.md) are found by comparing every active part record's live `Material` with the key of its GPU material on every frame. Even when nothing changes, that pass read each record's 1.6 KB `Material` and cost about 1.6 to 1.9 ms for 10,000 plain parts and 3.6 to 5.6 ms for 10,000 sheen and anisotropy parts on the shared build host, 10 to 35 percent of a 60 Hz frame, whether the camera saw ten of those parts or all of them (#5041).

## Decision

1. **`Renderer.prepareView` calls `syncDrawnMaterialFeatures` (`pkg/scenemodel/material_sync.go`) right after `render3d.Queue` has culled the view**, when it writes to the GPU, before `OnBeforeRender` callbacks and before anything reads the GPU material of a planned draw (draw and probe uploads, outlines, transmission, surface maps, the draw lists). `prepareFrame` no longer syncs.
2. **The records it compares are the ones the frame's color passes draw**: those of the view's opaque and transparent draws and, while a planar reflection is active, every item `drawsInPlanarReflections` admits, the same filter the planar draw list uses, since planar reflection passes draw unculled. Reflection probe bakes and `ImageRenderer` prepare each view through `prepareView` and are covered the same way.
3. **Each record is compared at most once per frame**: `partRecord.matSyncSeq` holds the `frameSeq` of its last comparison, so a record both eyes of `PrepareEye` draw, or the main view and the planar reflection draw, is compared once.
4. **Shadow passes are not a reason to compare a record.** They draw every shadow-casting item with its mesh, transform, alpha and base color texture and sampler (`shadowCutout`), which a sync never changes, because the key it moves a record to differs from the old one in the fields `setMaterialFeatureResKey` sets alone. Counting them would make every lit scene with shadows compare every caster again. Shadows recorded before `PrepareEye` therefore need no ordering against the sync.
5. **A GPU material whose stale drawn records all want one key but are fewer than its holders gets its undrawn holders compared too** (`addUndrawnHolders`). The grouping of the #5009 decision then sees every record holding it, so instances changing in step stay one in-place upload however many of them are culled, instead of the drawn ones forking a new GPU material that the camera's movement would replace frame after frame. This walks all active records, reading `matSlot`, only on frames with such a material.
6. **A frame that moves a record to another GPU material re-points the planned draws** (`refreshDrawMaterials`): the `MaterialID` of every base draw item and of the view's opaque and transparent draws follows its record's `matSlot`, since `releaseMaterial` frees or reuses the slot a record left, and the opaque instance batches are regrouped with `rebuildOpaqueBatches`, which `invokeBeforeRender` shares. In-place uploads keep the slot and touch no draw.

A record no pass draws keeps its GPU material, stale or not, until a frame draws it; nothing it draws in the meantime reads the fields that are stale.

## Alternatives considered

### Compare in `prepareFrame`'s draw item loop

That loop already reads every visible record's `Material` to choose its pipeline, so a comparison there would find the lines in cache and need no draw re-pointing. Rejected because it still runs for every visible part, culled or not, so an unchanged frame would keep scaling with the scene rather than the view.

### Let the drawn records rewrite a shared material in place for its culled holders

Cheaper than `addUndrawnHolders`, because it needs no walk over the records. Rejected because `refs` also counts instanced drawables and terrain, which no sync compares, so an in-place write could change what they draw; telling them apart would need a separate reference count kept at every acquire and release site.

### Re-run culling after a rebind

`Queue.BuildWithLODViewProj` would sort and batch the draws by their new materials. Rejected because a second build repeats culling, LOD selection and sorting over every item and runs the queue's LOD and visibility range hysteresis twice in one frame; patching the draws and regrouping the batches, as `invokeBeforeRender` already does after its callbacks, costs one pass over the draws and leaves that state alone.

### Walk every record in memory order once the view draws most of them

Reaching records through the planned draws visits them out of memory order, and a first set of runs put that at up to 1.4 times the old pass with every part drawn. Rejected because a version that walked every active record in order once the view drew at least half of the visible records measured no consistent difference over three alternating runs on the build host: the medians favored the planned walk at 1,000 parts and the ordered walk at 10,000, both within the host's run-to-run spread of up to two times, and the fastest planned-walk runs matched the old pass. It would have added a second walk and an equivalence test for no measured gain.

## Consequences

- **Benefits**: on frames without changes, the sync costs per drawn record. `BenchmarkSyncMaterialFeaturesUnchanged` with about 100 of 10,000 instances drawn takes 7 to 15 µs for plain parts and 20 to 70 µs for sheen and anisotropy parts, about what 100 of 1,000 drawn take, where comparing every record took 2.2 to 6.8 ms and 5.4 to 23 ms (three runs each, Ryzen 9 3900X, shared and heavily loaded build host).
- **Costs and known limits**: with every part drawn it costs about what comparing every record did: the fastest of three runs at 1,000 parts was 77 against 74 µs plain and 225 against 212 µs with features, and single runs on the shared host vary by up to twice that. The draw item loop in `prepareFrame` still reads every visible record's `Material` once per frame. Planar reflections draw unculled, so a scene with an active one compares every opaque record it draws. A material changed from an `OnBeforeRender` callback reaches the GPU on the next frame that draws the record, as before. A frame that rebinds records draws the opaque list in the order culling sorted it by the old materials, regrouped but not re-sorted.

## Verification

`pkg/scenemodel/material_sync_internal_test.go` on the software GPU: `TestRendererSyncsACulledPartWhenDrawnAgain` writes a sheen into a part while the camera looks away, checks that the culled frames upload nothing and leave the GPU material stale, and that the first frame drawing the part again uploads once and draws the bytes a renderer built with the changed sheen draws; `TestRendererSyncsAPartOnlyAPlanarReflectionDraws` checks that a part outside the view is synced once a planar reflection is active and not before; `TestRendererRewritesASharedMaterialInPlaceWhenAHolderIsCulled` checks one in-place upload and no rebind for two instances changing in step with one culled. The #5009 and #5008 sync tests run unchanged. `material_sync_bench_test.go` times unchanged frames with all or about 100 instances drawn.

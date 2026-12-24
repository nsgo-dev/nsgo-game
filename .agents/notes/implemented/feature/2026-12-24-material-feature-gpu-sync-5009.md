# Agent Note: Post-build material feature changes reach the GPU, per instance

Status: implemented

## Problem

`scenemodel.Renderer` writes a part's base color, emissive, clearcoat and other `PBRMaterial` factors into its draw uniform every frame, but the rim, backlight, anisotropy, sheen and subsurface values live in the feature uniform of the shared GPU material (`sharedMaterial.featureBuf`), written once by `acquireMaterial`. Since #5002 `Model.ApplyPointers` writes animated sheen and anisotropy into the live `Material`, so those clips played without changing the picture; a material without any of these lobes at `Renderer.Add` stayed off the feature pipeline; and instances of one model share one GPU material, so any in-place write would have changed all of them (#5009).

## Decision

1. **`Renderer.prepareFrame` calls `syncMaterialFeatures` (`pkg/scenemodel/material_sync.go`) before planning, when it writes to the GPU.** It compares each active part record's live material (`recordMaterial`, the level's own material for a level record) with the key of the GPU material the record draws with: `liveFeatureKey` against `key.features`, and whether it draws lobe maps or clearcoat maps against `sharedMaterial.lobeMaps` and `clearcoatMaps`. Dirty tracking is this value comparison, so changes from `ApplyPointers`, cutscene code or user code all count and nothing in `pointer.go` marks materials. Custom shader, node shader and still-uploading materials are skipped.
2. **Stale records are grouped by GPU material.** When every holder (`refs`) of a material is a stale record wanting the same key, the key differs from the old one in `features` alone, the material already has a feature buffer when the new values need one, and no other material holds the new key, `updateMaterialInPlace` writes the feature uniform with `WriteBuffer` and re-keys the material in `matByKey`. Otherwise `rebindRecordMaterial` acquires the material of the new key, which is shared when another record already holds it and created when none does, and releases the old one. This is the copy-on-write: one diverging instance gets a material of its own, instances reaching the same values share again, and a lobe appearing or disappearing brings the bind groups of the pipeline variant `drawsFeatures` and `drawsLobeMaps` now select, which the planning loop already reads per frame.
3. **A record that starts drawing lobe maps gets a draw buffer sized for the tint colors** (`growTintDrawBuffer`), since `tinted` sized it at registration; transmissive and lightmapped records never draw the feature pipeline and keep theirs.
4. **`setMaterialFeatureResKey` is the one place that fills the key fields following these values** (`features`, `lobeMaps`, `clearcoatMaps`, `clearcoatNormalScale`); `makeMaterialResKey` and the sync both call it, so a rebound material is keyed exactly as registering the edited material would key it.

## Alternatives considered

### Re-acquire on every change

Rejected: two parts of one model sharing a glTF material animate in step, so each frame one of them would create a new GPU material (buffer, bind groups, possibly a lobe map array) and the other would release the previous one. Grouping by material lets in-step changes stay one `WriteBuffer`.

### A dirty flag or version counter set by `ApplyPointers`

Rejected: it misses edits made directly on `Part.Material` and needs hooks in `pointer.go`; the value comparison costs a feature-key encode per feature-bearing part and frame and no GPU work.

### A private GPU material per instance from the start

Rejected for the reason [material animation tracks](../architecture/2026-12-06-material-animation-tracks.md) gave for lightmapped parts: static scenes with many instances of few materials would multiply buffers and bind groups that copy-on-write leaves shared.

## Consequences

- **Benefits**: animated sheen and anisotropy draw, per instance, and lobes can appear after build; a frame without such a change writes nothing to the GPU.
- **Costs**: each Prepare reads every active part's live material and encodes the feature key of every feature-bearing part. `BenchmarkSyncMaterialFeaturesUnchanged` puts an unchanged frame at about 0.06 ms for 1,000 plain parts and 0.15 ms for 1,000 feature parts, and 1.6 to 1.9 ms and 3.6 to 5.6 ms for 10,000, without allocating (Ryzen 9 3900X, shared build host); it was 1.6 to 5 times that until the pass stopped copying the 1.6 KB `Material` through `HasFeatures`' value receiver and `makeMaterialFeatureKey`'s value parameter. What remains at 10,000 parts is mostly cache misses on each part's `Material`, which only a change signal on `Material` or syncing just the records a frame draws would avoid. A lobe toggling on or off with lobe or clearcoat maps rebuilds those map arrays once per toggle. Specular and iridescence are not drawn by `Renderer` (#5008); normal scale, transmission switching and alpha-coverage mips still follow the values at `Renderer.Add`. Instanced drawables and terrain hold their own material references, so a record sharing a material with them always takes the copy-on-write path.
- **Verification**: `pkg/scenemodel/material_sync_internal_test.go` on the software GPU: `TestRendererUploadsAnimatedSheenAndAnisotropy` plays sheen and anisotropy channels through `anim3d` and `Built.ApplyPointers` over four frames and checks one in-place upload per frame with the live values and a changing picture, then an unchanged frame that uploads nothing and draws the same bytes; `TestRendererGivesAnAnimatedInstanceItsOwnMaterial` checks the fork, the untouched instance's identical pixels, re-sharing and the in-step single upload; `TestRendererSwitchesVariantWhenALobeAppears` and `TestRendererGrowsDrawBufferWhenLobeMapsAppear` cover the variant switch and tint buffer; `TestRendererLeavesUnchangedMaterialsAlone` checks that static scenes and a base color animation never touch feature uniforms; `material_sync_bench_test.go` checks that unchanged frames rebind and upload nothing while it times them. Related: [KHR_animation_pointer material extensions](2026-12-24-anim-pointer-material-extensions-5002.md).

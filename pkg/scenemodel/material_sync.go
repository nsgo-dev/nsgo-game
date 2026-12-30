package scenemodel

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// materialSyncEntry is a part record whose live Material no longer matches the rim, backlight, anisotropy, sheen, subsurface, specular, iridescence or clearcoat map fields of the key of the GPU material it draws with, and want is that key with those fields brought up to date (setMaterialFeatureResKey).
type materialSyncEntry struct {
	pr    *partRecord
	hSlot uint32
	mat   *Material
	want  materialResKey
}

// recordMaterial returns the Material pr draws with: the coarser level's own material for a level record (lodSrc), which Prepare copies into pr.part later in the frame, otherwise pr.part's.
func recordMaterial(pr *partRecord) *Material {
	if m := pr.levelMaterial(); m != nil {
		return m
	}
	return &pr.part.Material
}

// levelMaterial returns the live Material of the coarser level or Extra part that the level record pr draws, the part's when a rigid level has none, or nil for a part's own record.
func (pr *partRecord) levelMaterial() *Material {
	if pr.lodSrc == nil {
		return nil
	}
	lv := pr.lodSrc.lodItem(pr.lodLevel, pr.lodItem)
	switch {
	case lv == nil:
		return nil
	case lv.Material == nil:
		return &pr.lodSrc.Material
	}
	return lv.Material
}

// syncDrawnMaterialFeatures brings the GPU materials of the part records this view draws up to date with changes made to their Material after Renderer.Add, such as Model.ApplyPointers writing an animated sheen or anisotropy: a record whose feature uniform, lobe maps or clearcoat maps no longer match its material's key is stale. prepareView calls it once culling has planned the view and before anything reads the GPU material of a planned draw. The records it compares are those of the view's opaque and transparent draws and, while a planar reflection is active, those every planar reflection pass draws (drawsInPlanarReflections), each once per frame however many views draw it. Shadow passes draw records with the mesh, alpha and base color texture alone, which no change it makes touches, so they need not be compared. A record no view draws keeps its GPU material, stale or not, until a view draws it, unless it shares that material with drawn records that changed (addUndrawnHolders).
//
// When every holder of a stale GPU material is a stale record wanting the same key, the material keeps its bind groups, and no other material holds that key, its feature uniform is rewritten in place; holders no view draws are compared too (addUndrawnHolders), so instances changing in step share one upload however many of them are culled. Otherwise each stale record moves to the GPU material of its new key, sharing one when another record already holds it and creating one when none does, so a change made to one instance of a shared model leaves the others as they were, instances reaching the same values share again, and a material that gains or loses a lobe gets the bind groups of the pipeline variant it now draws with. A frame in which no record is stale writes nothing. Which fields count is setMaterialFeatureResKey's.
func (r *Renderer) syncDrawnMaterialFeatures(viewMask uint32) error {
	r.materialSync = r.materialSync[:0]
	for _, draws := range [2][]render3d.ResolvedDraw{r.plan.Opaque, r.plan.Transparent} {
		for i := range draws {
			r.checkDrawnMaterial(draws[i].ID)
		}
	}
	if r.hasActivePlanarReflections() {
		for i := range r.items {
			if drawsInPlanarReflections(&r.items[i], viewMask) {
				r.checkDrawnMaterial(r.items[i].ID)
			}
		}
	}
	if len(r.materialSync) == 0 {
		return nil
	}
	defer clear(r.materialSync)
	r.addUndrawnHolders()
	rebinds := r.materialRebinds
	if err := r.resolveMaterialSync(); err != nil {
		return err
	}
	if r.materialRebinds != rebinds {
		r.refreshDrawMaterials()
	}
	return nil
}

// checkDrawnMaterial compares the part record draw item id names with its GPU material (checkMaterialFeatures) unless this frame already did. Fog volumes and other items that name no part record are skipped.
func (r *Renderer) checkDrawnMaterial(id uint64) {
	if pr := r.partRecordFor(id); pr != nil && pr.matSyncSeq != r.frameSeq {
		hSlot, _ := splitDrawItemID(id)
		r.checkMaterialFeatures(pr, uint32(hSlot))
	}
}

// checkMaterialFeatures marks pr, a record of handle hSlot, compared this frame and appends it to r.materialSync when its live Material no longer matches the key of the GPU material it draws with. Custom shader, node shader and still-uploading materials are left alone.
func (r *Renderer) checkMaterialFeatures(pr *partRecord, hSlot uint32) {
	pr.matSyncSeq = r.frameSeq
	if int(pr.matSlot) >= len(r.materials) {
		return
	}
	sm := r.materials[pr.matSlot]
	if sm == nil || sm.state != resReady || sm.custom != nil || sm.nodeShader != nil {
		return
	}
	mat := recordMaterial(pr)
	if mat.Shader != nil || mat.ShaderGraph != nil {
		return
	}
	// The same tests liveFeatureKey, drawsLobeMaps and drawsClearcoatMaps make, with drawsFeatures evaluated once: this runs for every drawn part on every frame.
	feat := drawsFeatures(mat)
	var fk materialFeatureKey
	if feat {
		fk = makeMaterialFeatureKey(mat)
	}
	if fk == sm.key.features && (feat && drawsLobeMaps(mat)) == (sm.lobeMaps != nil) && (!feat && drawsClearcoatMaps(mat)) == (sm.clearcoatMaps != nil) {
		return
	}
	want := sm.key
	setMaterialFeatureResKey(&want, mat)
	r.materialSync = append(r.materialSync, materialSyncEntry{pr: pr, hSlot: hSlot, mat: mat, want: want})
}

// addUndrawnHolders compares the records not yet compared this frame that hold a GPU material whose stale records in r.materialSync all want one key but are fewer than its holders. Without them the drawn records would leave the culled ones behind on a material of their own even when every holder changed in step, and as the camera moves each frame would create another one; with them the material is rewritten in place exactly when it would be were every record compared. It walks every active record only on frames where such a material exists.
func (r *Renderer) addUndrawnHolders() {
	stale := r.materialSync
	slices.SortFunc(stale, func(a, b materialSyncEntry) int { return cmp.Compare(a.pr.matSlot, b.pr.matSlot) })
	slots := r.materialSyncSlots[:0]
	for i := 0; i < len(stale); {
		slot := stale[i].pr.matSlot
		j := i + 1
		agree := true
		for ; j < len(stale) && stale[j].pr.matSlot == slot; j++ {
			agree = agree && stale[j].want == stale[i].want
		}
		if agree && j-i < r.materials[slot].refs {
			slots = append(slots, slot)
		}
		i = j
	}
	r.materialSyncSlots = slots
	if len(slots) == 0 {
		return
	}
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for pi := range he.parts {
			pr := &he.parts[pi]
			if pr.matSyncSeq == r.frameSeq {
				continue
			}
			if _, held := slices.BinarySearch(slots, pr.matSlot); held {
				r.checkMaterialFeatures(pr, hSlot)
			}
		}
	}
}

// resolveMaterialSync brings the GPU materials of the stale records in r.materialSync up to date, grouped by the GPU material they hold: in place when the whole group agrees on one key and holds every reference to it (updateMaterialInPlace), otherwise by moving each record to the material of its new key (rebindRecordMaterial).
func (r *Renderer) resolveMaterialSync() error {
	stale := r.materialSync
	slices.SortFunc(stale, func(a, b materialSyncEntry) int { return cmp.Compare(a.pr.matSlot, b.pr.matSlot) })
	for i := 0; i < len(stale); {
		slot := stale[i].pr.matSlot
		j := i + 1
		agree := true
		for ; j < len(stale) && stale[j].pr.matSlot == slot; j++ {
			agree = agree && stale[j].want == stale[i].want
		}
		run := stale[i:j]
		i = j
		if sm := r.materials[slot]; agree && len(run) == sm.refs && r.updateMaterialInPlace(slot, sm, run[0].want, run[0].mat) {
			continue
		}
		for k := range run {
			if err := r.rebindRecordMaterial(&run[k]); err != nil {
				return err
			}
		}
	}
	return nil
}

// refreshDrawMaterials points the draw items and the planned draws at the GPU materials their records draw with once resolveMaterialSync has moved some records, which also frees or reuses the slots they left, and regroups the opaque instance batches, each of which draws with one material.
func (r *Renderer) refreshDrawMaterials() {
	for i := range r.items[:r.baseItemCount] {
		if pr := r.partRecordFor(r.items[i].ID); pr != nil {
			r.items[i].MaterialID = pr.matSlot
		}
	}
	for _, draws := range [2][]render3d.ResolvedDraw{r.plan.Opaque, r.plan.Transparent} {
		for i := range draws {
			if pr := r.partRecordFor(draws[i].ID); pr != nil {
				draws[i].MaterialID = pr.matSlot
			}
		}
	}
	r.rebuildOpaqueBatches()
	r.plan.Stats.InstancedBatches = len(r.plan.Batches)
	r.plan.Stats.TotalDrawCalls = r.plan.Stats.InstancedBatches + r.plan.Stats.TransparentDraws
}

// updateMaterialInPlace rewrites the feature uniform of sm, held only by records drawing mat, and keys sm by want, when want differs from sm.key in the feature uniform alone, sm already has the feature buffer, of the size, mat needs, and no other GPU material is keyed by want. It reports whether it did.
func (r *Renderer) updateMaterialInPlace(slot uint32, sm *sharedMaterial, want materialResKey, mat *Material) bool {
	same := want
	same.features = sm.key.features
	if same != sm.key {
		return false
	}
	features := drawsFeatures(mat)
	// A specular layer appearing or going changes the feature uniform's size and the pipeline variant its bind groups follow.
	if features && (sm.featureBuf == nil || sm.featureBuf.Size() != featureUniformBytes(mat)) {
		return false
	}
	// Records reaching the values another GPU material already holds share it rather than keep a copy.
	if s, taken := r.matByKey[want]; taken && s != slot {
		return false
	}
	if features {
		enc := encodeFeatureUniform(*mat, r.featureScratch[:])
		encodeLobeMapLayers(enc, sm.lobeMaps)
		r.dev.WriteBuffer(sm.featureBuf, 0, enc)
		r.materialFeatureUploads++
	}
	if cur, ok := r.matByKey[sm.key]; ok && cur == slot {
		delete(r.matByKey, sm.key)
	}
	sm.key = want
	r.matByKey[want] = slot
	return true
}

// rebindRecordMaterial moves e's record to the GPU material keyed e.want, acquiring it (shared when it exists, created from e.mat otherwise) and releasing the one the record held. A record whose new key names a material still uploading waits for a later frame.
func (r *Renderer) rebindRecordMaterial(e *materialSyncEntry) error {
	if s, ok := r.matByKey[e.want]; ok && int(s) < len(r.materials) {
		if sm := r.materials[s]; sm != nil && sm.state == resPending {
			return nil
		}
	}
	pr := e.pr
	he := &r.handles[e.hSlot]
	slot, pending, err := r.acquireMaterial(pr.drawable.Object, e.want, e.mat, handleRef{slot: e.hSlot, gen: he.gen}, false)
	if err != nil {
		return err
	}
	if pending {
		he.pending++
	}
	r.releaseMaterial(pr.matSlot)
	pr.matSlot = slot
	r.materialRebinds++
	if drawsLobeMaps(e.mat) && !pr.tinted && !pr.trans && pr.draw.lm == nil {
		return r.growTintDrawBuffer(pr, he.isBase)
	}
	return nil
}

// growTintDrawBuffer replaces the draw buffer of pr, registered before its material drew the lobe-mapped feature pipelines, with one sized for the tint colors those pipelines read after the draw uniform, and rebinds its draw bind group to it.
func (r *Renderer) growTintDrawBuffer(pr *partRecord, isBase bool) error {
	u := drawUniform(pr.drawable, pr.part, pr.drawable.EffectiveLightLayer(), 1)
	data := encodeTintDrawUniform(r.tintDrawScratch[:], &u, recordMaterial(pr), pr.faceNode)
	r.tagDecalOwner(data, pr.drawable.Object, isBase)
	buf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
		Label:    fmt.Sprintf("%s.draw.tint.%s", r.label, pr.drawable.Object),
		Size:     tintDrawUniformSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Data:     data,
		Retained: r.opts.Retained,
	})
	if err != nil {
		return fmt.Errorf("scenemodel: object %q draw buffer: %w", pr.drawable.Object, err)
	}
	old, oldSize := pr.draw.drawBuf, drawUniformSize(pr.trans, pr.tinted)
	pr.draw.drawBuf = buf
	pr.draw.drawWritten = false
	pr.draw.drawUploaded = nil
	pr.tinted = true
	if pr.draw.group != nil {
		_ = pr.draw.group.Close()
		pr.draw.group = nil
	}
	if err := r.rebindPartDraw(&pr.draw, pr.draw.tex0, pr.draw.tex1, pr.draw.texSky); err != nil {
		return fmt.Errorf("scenemodel: object %q draw bind group: %w", pr.drawable.Object, err)
	}
	if old != nil {
		_ = old.Close()
	}
	r.residentBufferBytes += tintDrawUniformSize
	r.residentBufferBytes -= min(r.residentBufferBytes, oldSize)
	return nil
}

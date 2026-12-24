package scenemodel

import (
	"cmp"
	"fmt"
	"slices"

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
	if pr.lodSrc != nil && pr.lodLevel < len(pr.lodSrc.LODs) {
		if m := pr.lodSrc.LODs[pr.lodLevel].Material; m != nil {
			return m
		}
	}
	return &pr.part.Material
}

// syncMaterialFeatures brings the GPU materials of the active handles' part records up to date with changes made to their Material after Renderer.Add, such as Model.ApplyPointers writing an animated sheen or anisotropy: a record whose feature uniform, lobe maps or clearcoat maps no longer match its material's key is stale. When every holder of a stale GPU material is a stale record wanting the same key, the material keeps its bind groups, and no other material holds that key, its feature uniform is rewritten in place. Otherwise each stale record moves to the GPU material of its new key, sharing one when another record already holds it and creating one when none does, so a change made to one instance of a shared model leaves the others as they were, instances reaching the same values share again, and a material that gains or loses a lobe gets the bind groups of the pipeline variant it now draws with. A frame in which no record is stale writes nothing. Which fields count is setMaterialFeatureResKey's.
func (r *Renderer) syncMaterialFeatures() error {
	stale := r.materialSync[:0]
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for pi := range he.parts {
			pr := &he.parts[pi]
			if int(pr.matSlot) >= len(r.materials) {
				continue
			}
			sm := r.materials[pr.matSlot]
			if sm == nil || sm.state != resReady || sm.custom != nil || sm.nodeShader != nil {
				continue
			}
			mat := recordMaterial(pr)
			if mat.Shader != nil || mat.ShaderGraph != nil {
				continue
			}
			// The same tests liveFeatureKey, drawsLobeMaps and drawsClearcoatMaps make, with drawsFeatures evaluated once: this runs for every part on every frame.
			feat := drawsFeatures(mat)
			var fk materialFeatureKey
			if feat {
				fk = makeMaterialFeatureKey(mat)
			}
			if fk == sm.key.features && (feat && drawsLobeMaps(mat)) == (sm.lobeMaps != nil) && (!feat && drawsClearcoatMaps(mat)) == (sm.clearcoatMaps != nil) {
				continue
			}
			want := sm.key
			setMaterialFeatureResKey(&want, mat)
			stale = append(stale, materialSyncEntry{pr: pr, hSlot: hSlot, mat: mat, want: want})
		}
	}
	r.materialSync = stale
	if len(stale) == 0 {
		return nil
	}
	defer clear(r.materialSync)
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

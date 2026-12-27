package scenemodel

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// syncVertexUVSets makes the meshes of every part whose material moved to other UV sets since they were uploaded hold the set the standard pipelines read from the vertices now (vertexUVSet), so a live change draws as the same material does from the start. The surface-map pipeline takes set 0 from the same vertex UVs. It runs before the frame's poses and morphs, which write the meshes it puts in place; a frame in which no part moved uploads nothing.
func (r *Renderer) syncVertexUVSets() error {
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		ref := handleRef{slot: hSlot, gen: he.gen}
		for pi := range he.parts {
			pr := &he.parts[pi]
			if set := vertexUVSet(recordMaterial(pr)); set != pr.uvSet {
				if err := r.movePartToUVSet(he, pr, set, ref); err != nil {
					return err
				}
			}
		}
		for ii := range he.instanced {
			gi := &he.instanced[ii]
			for pi := range gi.parts {
				gp := &gi.parts[pi]
				if set := vertexUVSet(&gp.part.Material); set != gp.uvSet {
					if err := r.moveInstancedPartToUVSet(gi.src, gp, set, ref); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// movePartToUVSet replaces the meshes of pr with ones whose vertex UVs hold set. A part with a custom shader keeps its meshes, whose vertex inputs were uploaded for it, and one with a mesh still uploading waits for a later frame.
func (r *Renderer) movePartToUVSet(he *handleEntry, pr *partRecord, set uint8, ref handleRef) error {
	if int(pr.matSlot) < len(r.materials) {
		if mat := r.materials[pr.matSlot]; mat != nil && (mat.custom != nil || mat.nodeShader != nil) {
			return nil
		}
	}
	p, d := pr.part, pr.drawable
	if !r.meshReadyForUVSet(pr.meshSlot, set, p) {
		return nil
	}
	for _, ls := range pr.lodSlots {
		if !r.meshReadyForUVSet(ls, set, p) {
			return nil
		}
	}
	if err := p.checkNotDropped(); err != nil {
		return fmt.Errorf("object %q: %w", d.Object, err)
	}
	mat := recordMaterial(pr)
	acquire := func(old uint32, mesh *render3d.Mesh, colors []math3d.Vec4, mm *render3d.MorphMesh, weights []float32) (uint32, error) {
		sm := r.meshes[old]
		if sm.deferredSkin {
			return r.allocDeferredSkinMeshSlot(sm.key.withUVSet(set, p)), nil
		}
		if sm.morph != nil && mm != nil {
			return r.acquireMorphMesh(d.Object, *mm, weights, *mesh, colors, sm.colored != nil, pr.hasOutline, mat, set)
		}
		slot, _, err := r.acquireMesh(d.Object, sm.key.withUVSet(set, p), *mesh, colors, sm.colored != nil, pr.hasOutline, sm.tangents != nil, ref, false)
		return slot, err
	}
	meshSlot, err := acquire(pr.meshSlot, &p.Mesh, p.VertexColors, pr.morph, d.morphWeights)
	if err != nil {
		return err
	}
	var lodSlots []uint32
	if len(pr.lodSlots) > 0 {
		lodSlots = make([]uint32, 0, len(pr.lodSlots))
	}
	release := func() {
		for _, ls := range lodSlots {
			r.releaseMesh(ls, pr.hasOutline)
		}
		r.releaseMesh(meshSlot, pr.hasOutline)
	}
	for li, old := range pr.lodSlots {
		slot := meshSlot
		if old == pr.meshSlot || li >= len(p.LODs) {
			r.meshes[meshSlot].refs++
			if pr.hasOutline && !r.meshes[meshSlot].deferredSkin {
				r.meshes[meshSlot].outlineRefs++
			}
		} else {
			lv := &p.LODs[li]
			var weights []float32
			if lv.morph != nil {
				if weights = lv.morph.Weights; len(lv.morph.Targets) == len(d.morphWeights) {
					weights = d.morphWeights
				}
			}
			if slot, err = acquire(old, &lv.Mesh, lv.VertexColors, lv.morph, weights); err != nil {
				release()
				return err
			}
		}
		lodSlots = append(lodSlots, slot)
	}
	if pr.lmMesh != nil {
		if err := r.movePartLightmapToUVSet(he, pr, set); err != nil {
			release()
			return err
		}
	}
	for _, ls := range pr.lodSlots {
		r.releaseMesh(ls, pr.hasOutline)
	}
	r.releaseMesh(pr.meshSlot, pr.hasOutline)
	pr.meshSlot, pr.lodSlots, pr.uvSet = meshSlot, lodSlots, set
	for li := range pr.lodLevels {
		pr.lodLevels[li].MeshID = lodSlots[li]
	}
	if pr.skin != nil {
		// The new meshes are at rest, and the GPU-skinned ones hold the old set: the part is posed from nothing.
		_ = r.releasePartSkinGPU(pr.skin)
		delete(r.gpuSkin.states, pr.skin)
		pr.skin = newPartSkinState(true, set)
	}
	for li, s := range pr.lodSkins {
		pr.lodSkins[li] = newPartSkinState(s != nil, set)
	}
	// A cloth or soft body writes its vertices again, since the mesh of the set may be another handle's with older ones.
	if pr.cloth != nil {
		pr.clothRev = pr.cloth.revision - 1
	}
	if pr.softBody != nil {
		pr.softRev = pr.softBody.revision - 1
	}
	return nil
}

// moveInstancedPartToUVSet is movePartToUVSet for part gp of the instanced drawable d.
func (r *Renderer) moveInstancedPartToUVSet(d *Drawable, gp *gpuInstancedPart, set uint8, ref handleRef) error {
	if !r.meshReadyForUVSet(gp.meshSlot, set, gp.part) {
		return nil
	}
	if err := gp.part.checkNotDropped(); err != nil {
		return fmt.Errorf("object %q: %w", d.Object, err)
	}
	var (
		p    = gp.part
		sm   = r.meshes[gp.meshSlot]
		slot uint32
		err  error
	)
	if sm.morph != nil {
		slot, err = r.acquireMorphMesh(d.Object, *partMorph(p), d.morphWeights, p.Mesh, nil, false, false, nil, set)
	} else {
		slot, _, err = r.acquireMesh(d.Object, sm.key.withUVSet(set, p), p.Mesh, nil, false, false, sm.tangents != nil, ref, false)
	}
	if err != nil {
		return err
	}
	r.releaseMesh(gp.meshSlot, false)
	gp.meshSlot, gp.uvSet = slot, set
	return nil
}

// meshReadyForUVSet reports whether mesh slot slot is uploaded and the mesh of set that takes its place for p is not still uploading for another handle.
func (r *Renderer) meshReadyForUVSet(slot uint32, set uint8, p *Part) bool {
	if int(slot) >= len(r.meshes) || r.meshes[slot] == nil || r.meshes[slot].state != resReady {
		return false
	}
	if r.meshes[slot].morph != nil {
		return true
	}
	s, ok := r.meshByKey[r.meshes[slot].key.withUVSet(set, p)]
	return !ok || r.meshes[s] == nil || r.meshes[s].state != resPending && (r.meshes[s].outlineRefs == 0 || r.meshes[s].outlineState != resPending)
}

// movePartLightmapToUVSet gives lightmapped part pr of he the lightmap mesh whose vertex UVs hold set and the UV transform of its material.
func (r *Renderer) movePartLightmapToUVSet(he *handleEntry, pr *partRecord, set uint8) error {
	lm, err := r.handleLightmapMesh(he, pr.drawable.Object, pr.part, set)
	if err != nil {
		return err
	}
	next := pr.draw.lm.Config()
	next.TextureUVTransform = lightmapTextureTransform(recordMaterial(pr))
	if err := pr.draw.lm.Update(r.dev, next); err != nil {
		return fmt.Errorf("scenemodel: object %q lightmap uniform: %w", pr.drawable.Object, err)
	}
	pr.lmMesh = lm
	return nil
}

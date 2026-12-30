package scenemodel

import (
	"cmp"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// PartLOD is one level of detail of a Part, ordered from finest (index 0) to coarsest.
type PartLOD struct {
	// Mesh is the triangle geometry in the space of the node that draws it. An empty Mesh (no positions) hides the part at this level: the coarser level authored for the part's drawable has fewer parts, which replace all of the drawable's parts there, so this part draws nothing.
	Mesh render3d.Mesh
	// MeshID identifies Mesh among the meshes of one Built, matching render3d.LODLevel.MeshID.
	MeshID uint32
	// VertexColors holds the per-vertex linear RGBA colors (glTF COLOR_0) matching Mesh.Positions one-to-one, or nil when this LOD has none.
	VertexColors []math3d.Vec4
	// MinScreenRatio is the minimum viewport-height fraction in [0, 1] at which this level is drawn (render3d.LODLevel.MinScreenRatio).
	MinScreenRatio float32
	// MaxDistance is the optional maximum camera distance in world units at which this level is drawn (render3d.LODLevel.MaxDistance).
	MaxDistance float32
	// Triangles and Vertices are the geometry counts of Mesh.
	Triangles uint32
	Vertices  uint32
	// Skin holds the level's joint influences, indexing the drawable's Skin.Joints like the base part's, when the part is skinned. A coarser level of a skinned part without a Skin is rigid, such as a far card: Renderer draws its Mesh unskinned at the drawable's node or the level's own (Drawable.LODNodes; in world space under a WorldSpace skin, as such a drawable's parts are), as an item of its own hidden at the part's other levels, and ExportGLB with ExportOptions.LODs writes it without a skin.
	Skin *PartSkin
	// SkinJoints, when not empty, lists the joints a coarser level of a skinned part is skinned to, as indices into the drawable's Skin.Joints: a far level bound to a smaller skeleton, whose fingers and face follow their parents. Skin still indexes the drawable's Skin.Joints, and every joint it gives a weight must be listed. Renderer skins the level again only when a listed joint moves, and ExportGLB with ExportOptions.LODs gives the level a glTF skin with these joints only when all of its parts list theirs. Build sets it for a level whose glTF skin has fewer joints than the base part's.
	SkinJoints []int
	// Material, when not nil, is the surface a coarser level draws with instead of the part's Material: Build sets it to the coarser glTF part's own material when that differs from the part's, such as the alpha-cutout material of a billboard card or the atlas material of a level that merges materials, and for a rigid level of a skinned part. Renderer and AppendDrawItems draw such a level as an item of its own, hidden at the part's other levels, and pick up edits to *Material each frame as they do Part.Material's (cutscene material tracks animate both), and ExportGLB with ExportOptions.LODs writes it as the level's material. Level 0 always draws with the part's Material.
	Material *Material
	// MaterialID identifies Material among the materials of one Built, as Part.MaterialID does; it is unused when Material is nil.
	MaterialID uint32

	// meshKey carries the canonical mesh cache key from Build/BuildObject/BuildPrefab.
	meshKey meshKey
	// morph carries the base mesh and morph targets when this LOD level has morph targets, from the model, from SetMorphTargets on level 0, from Drawable.SetLODMorphTargets on a coarser level or from Drawable.SetLODExtraMorphTargets on an Extra part.
	morph *render3d.MorphMesh
	// morphBounds caches the bounds of Mesh at the drawable's morph weights for AppendDrawItems.
	morphBounds morphBoundsCache
	// materialKey and materialName are Material's resource key and source glTF material name, and gltfMatIndexPlus1 its glTF material index plus 1, as Part's are.
	materialKey       materialKey
	materialName      string
	gltfMatIndexPlus1 int
	// Extra holds the parts of a coarser level beyond the drawable's own part count, such as the further quads of an impostor or the pieces of a level split under a vertex limit. Build puts them on the drawable's first part, and they are drawn only at this level. Each has Mesh, MeshID, VertexColors, Triangles, Vertices, Material, MaterialID and, at a skinned level, Skin set; its thresholds are the level's, and its own MinScreenRatio, MaxDistance and Extra are ignored. Drawable.SetLODExtraMorphTargets gives one morph targets.
	Extra []PartLOD
	// Variants, when not nil, are the KHR_materials_variants materials the level draws with, as Part.Variants are the part's; an empty slice is a level that maps none. Build sets it only when the level's glTF primitive maps others than the part's, and nil stands for the part's Variants, or for none on an Extra part.
	Variants []PartVariant
	// gpuSkinUploaded is set once a Renderer uploaded this skinned LOD's immutable GPU skin buffers.
	// cpuSkinRequired is set if any Renderer needs this LOD's CPU skinning attributes at runtime.
	gpuSkinUploaded bool
	cpuSkinRequired bool
	// droppedVariants is Part.droppedVariants for the level.
	droppedVariants []string
	// apart reports that the level is drawn at a node, or with morph weights, of its own (Drawable.lodApart), so it is an item separate from its part's.
	apart bool
	// drawLevels is the prebuilt render3d.LODLevel chain AppendDrawItems hands out with the item of a rigid part's level that has its own Material or is drawn apart, or of one of its Extra parts: every other level is hidden.
	drawLevels []render3d.LODLevel
}

// hidden reports whether the part draws nothing at the level (PartLOD.Mesh).
func (lv *PartLOD) hidden() bool {
	return len(lv.Mesh.Positions) == 0
}

// ownMaterial reports whether coarser level lv draws with its own Material, as an item separate from its part's.
func (lv *PartLOD) ownMaterial() bool {
	return lv.Material != nil && !lv.hidden()
}

// rigidLOD reports whether coarser level k of p draws unskinned while p is skinned, so it is drawn as an item separate from p's even in p's own material.
func (p *Part) rigidLOD(k int) bool {
	return p.Skin != nil && p.LODs[k].Skin == nil && !p.LODs[k].hidden()
}

// drawsLOD reports whether p's own item draws level k: not when the level is hidden or drawn as an item of its own (ownLODItems).
func (p *Part) drawsLOD(k int) bool {
	return k == 0 || !p.LODs[k].hidden() && p.LODs[k].Material == nil && !p.LODs[k].apart && !p.rigidLOD(k)
}

// lodItem returns what p draws at coarser level k as item x: the level itself for x 0 and its part Extra[x-1] otherwise, or nil when p has no such item.
func (p *Part) lodItem(k, x int) *PartLOD {
	if k < 1 || k >= len(p.LODs) || x < 0 || x > len(p.LODs[k].Extra) {
		return nil
	}
	if x == 0 {
		return &p.LODs[k]
	}
	return &p.LODs[k].Extra[x-1]
}

// ownLODItems calls yield with the level, item index and value (lodItem) of everything the coarser levels of p draw as an item separate from p's: each level with its own material, each rigid level of a skinned p, each level drawn at a node of its own and each Extra part that has geometry.
func (p *Part) ownLODItems(yield func(k, x int, lv *PartLOD)) {
	for k := 1; k < len(p.LODs); k++ {
		for x := range 1 + len(p.LODs[k].Extra) {
			if lv := p.lodItem(k, x); lv.ownMaterial() || x == 0 && (p.rigidLOD(k) || lv.apart && !lv.hidden()) {
				yield(k, x, lv)
			}
		}
	}
}

// OwnLODMaterials returns the materials the coarser LOD levels of p draw with instead of p's Material: each level's own PartLOD.Material and that of each of its Extra parts. A change meant for the whole surface, such as a fade, applies to these as well as to Material.
func (p *Part) OwnLODMaterials() []*Material {
	var out []*Material
	for k := 1; k < len(p.LODs); k++ {
		for x := range 1 + len(p.LODs[k].Extra) {
			if m := p.lodItem(k, x).Material; m != nil {
				out = append(out, m)
			}
		}
	}
	return out
}

// lodItemChain returns the LOD chain of the record or draw item for item x of coarser level k of p: p's own levels, with level k standing for the item.
func (p *Part) lodItemChain(k, x int) []PartLOD {
	if x == 0 {
		return p.LODs
	}
	lods := slices.Clone(p.LODs)
	lv := *p.lodItem(k, x)
	lv.MinScreenRatio, lv.MaxDistance = lods[k].MinScreenRatio, lods[k].MaxDistance
	lods[k] = lv
	return lods
}

// lodItemPart returns the part Renderer registers to draw item x (lodItem) of coarser level k of p, which ownLODItems lists, as a record of its own: the item's geometry, skin, morph targets and material, p's when it has none, with a chain whose levels line up with p's.
func lodItemPart(p *Part, k, x int) *Part {
	lv := p.lodItem(k, x)
	out := &Part{
		Mesh:            lv.Mesh,
		VertexColors:    lv.VertexColors,
		MeshID:          lv.MeshID,
		Material:        p.Material,
		MaterialID:      p.MaterialID,
		Variants:        lv.Variants,
		LODs:            p.lodItemChain(k, x),
		Skin:            lv.Skin,
		NoReceiveShadow: p.NoReceiveShadow,
		skinJoints:      lv.SkinJoints,
		meshKey:         lv.meshKey,
		materialKey:     p.materialKey,
		morph:           lv.morph,
		materialName:    p.materialName,
	}
	if lv.Material != nil {
		out.Material, out.MaterialID, out.materialKey, out.materialName = *lv.Material, lv.MaterialID, lv.materialKey, lv.materialName
	}
	return out
}

// LODMaterial returns the material and material ID that LOD level k of p draws with: the level's own Material for a coarser level that has one (PartLOD.Material), and p's Material and MaterialID otherwise.
func (p *Part) LODMaterial(k int) (*Material, uint32) {
	if k > 0 && k < len(p.LODs) && p.LODs[k].Material != nil {
		return p.LODs[k].Material, p.LODs[k].MaterialID
	}
	return &p.Material, p.MaterialID
}

// defaultLODMinScreenRatios are the viewport-height fractions used when LOD levels
// are discovered via the _LOD1/_LOD2 naming convention without an import sidecar.
var defaultLODMinScreenRatios = []float32{0.25, 0.10, 0.04, 0.015}

// DefaultLODScreenRatio returns the default MinScreenRatio threshold for level
// (0-indexed from finest to coarsest) in an LOD chain of count levels. The
// coarsest level (level >= count-1) always returns 0 (unbounded fallback).
func DefaultLODScreenRatio(level, count int) float32 {
	if count <= 1 || level < 0 || level >= count-1 {
		return 0
	}
	if level < len(defaultLODMinScreenRatios) {
		return defaultLODMinScreenRatios[level]
	}
	r := defaultLODMinScreenRatios[len(defaultLODMinScreenRatios)-1]
	for i := len(defaultLODMinScreenRatios); i <= level; i++ {
		r *= 0.5
	}
	return r
}

func meshTriCount(m render3d.Mesh) uint32 {
	if len(m.Indices) > 0 {
		return uint32(len(m.Indices) / 3)
	}
	return uint32(len(m.Positions) / 3)
}

func partLODEntry(p Part, minScreenRatio, maxDistance float32) PartLOD {
	return PartLOD{
		Mesh:           p.Mesh,
		MeshID:         p.MeshID,
		VertexColors:   p.VertexColors,
		MinScreenRatio: minScreenRatio,
		MaxDistance:    maxDistance,
		Triangles:      meshTriCount(p.Mesh),
		Vertices:       uint32(len(p.Mesh.Positions)),
		Skin:           p.Skin,
		SkinJoints:     p.skinJoints,
		meshKey:        p.meshKey,
		morph:          p.morph,
	}
}

// setMaterial makes lv draw with a copy of p's material instead of its part's.
func (lv *PartLOD) setMaterial(p *Part) {
	m := p.Material
	lv.Material, lv.MaterialID, lv.materialKey, lv.materialName, lv.gltfMatIndexPlus1 = &m, p.MaterialID, p.materialKey, p.materialName, p.gltfMatIndexPlus1
}

// sameVariants reports whether a and b map the same materials to the same variants.
func sameVariants(a, b []PartVariant) bool {
	return slices.EqualFunc(a, b, func(x, y PartVariant) bool { return x.Variant == y.Variant && x.MaterialID == y.MaterialID })
}

// GeometryChanged tells b that the geometry of d's parts changed after Build: a part's Mesh or VertexColors, or the Mesh, VertexColors or thresholds of its LODs, or which levels it has. Each part and each level gets a fresh MeshID and stops sharing a GPU mesh with other parts and Built instances, level 0 takes the part's Mesh, MeshID and VertexColors, each level's Triangles and Vertices are counted again, and the levels AppendDrawItems hands out for a rigid part are rebuilt, including which levels draw nothing (an empty Mesh) or with their own Material; a rigid drawable's node bounds are set to its parts' bounds at the current morph weights (at every instance for an instanced drawable, Drawable.Instances), and a skinned one's are left to UpdateSkinBounds. Morph targets hold one delta per vertex, so a part whose Mesh no longer has as many vertices as its targets' base loses them, as SetMorphTargets(i, nil) removes them (read them first with MorphTargets and set new ones afterwards to keep a face rig), and a coarser level whose Mesh changed vertex count loses its own; a part or level that kept its vertex count keeps its targets over the edited Mesh. Call it before passing b to NewRenderer or Renderer.Add: a Built added with Renderer.Add must be removed and added again, and the Built passed to NewRenderer needs a new Renderer.
func (b *Built) GeometryChanged(d *Drawable) {
	if b == nil || d == nil {
		return
	}
	for i := range d.Parts {
		p := &d.Parts[i]
		if p.morph != nil && len(p.morph.Base.Positions) != len(p.Mesh.Positions) {
			// Removing targets cannot fail.
			_ = d.SetMorphTargets(i, nil)
		}
		for k := range p.LODs {
			lv := &p.LODs[k]
			switch {
			case k == 0:
				lv.morph = p.morph
			case lv.morph == nil:
			case len(lv.morph.Base.Positions) != len(lv.Mesh.Positions):
				lv.morph = nil
			default:
				// Renderer uploads a coarser level's morph base rather than its Mesh, so rebase the targets on the edited Mesh as partMorph does for the part.
				lv.morph = partMorph(&Part{Mesh: lv.Mesh, morph: lv.morph})
			}
			for x := range lv.Extra {
				ex := &lv.Extra[x]
				if ex.morph == nil {
					continue
				}
				if len(ex.morph.Base.Positions) != len(ex.Mesh.Positions) {
					ex.morph = nil
				} else {
					ex.morph = partMorph(&Part{Mesh: ex.Mesh, morph: ex.morph})
				}
			}
		}
		// A Renderer may hold the old geometry under any of the IDs, so every one is fresh.
		refreshPartGeometry(p, func(uint32, meshKey) uint32 {
			return b.allocRuntimeMeshID()
		})
	}
	d.syncLODNodes()
	if d.Node != nil && d.Skin == nil {
		bounds := math3d.AABBEmpty()
		var scratch skinScratch
		for i := range d.Parts {
			bounds = bounds.Union(d.morphedPartBounds(i, &scratch))
		}
		if d.Instances != nil {
			bounds = d.Instances.bounds(bounds)
		}
		d.Node.SetLocalBounds(bounds)
	}
}

// refreshPartGeometry gives p and its LODs the MeshIDs newID returns for their current IDs and mesh keys, drops their shared mesh keys, syncs level 0 with p, recounts each level, clears the cached morphed bounds and rebuilds the level chains of a rigid part (setPartLODLevels).
func refreshPartGeometry(p *Part, newID func(id uint32, key meshKey) uint32) {
	p.MeshID = newID(p.MeshID, p.meshKey)
	p.meshKey = meshKey{}
	p.sharedMorphMesh = false
	p.morphBounds = morphBoundsCache{}
	for k := range p.LODs {
		lv := &p.LODs[k]
		if k == 0 {
			lv.Mesh, lv.MeshID, lv.VertexColors = p.Mesh, p.MeshID, p.VertexColors
		} else {
			lv.MeshID = newID(lv.MeshID, lv.meshKey)
		}
		lv.meshKey = meshKey{}
		lv.morphBounds = morphBoundsCache{}
		lv.Triangles, lv.Vertices = meshTriCount(lv.Mesh), uint32(len(lv.Mesh.Positions))
		for x := range lv.Extra {
			ex := &lv.Extra[x]
			ex.MeshID = newID(ex.MeshID, ex.meshKey)
			ex.meshKey = meshKey{}
			ex.morphBounds = morphBoundsCache{}
			ex.Triangles, ex.Vertices = meshTriCount(ex.Mesh), uint32(len(ex.Mesh.Positions))
		}
	}
	setPartLODLevels(p)
}

// setPartLODLevels rebuilds the render3d.LODLevel chains AppendDrawItems hands out for rigid part p: p.lodLevels draws level 0 and the coarser levels drawn with p's Material and hides the others, and each coarser level with its own Material, and each Extra part, gets drawLevels that draw only that level, so the items of one part switch level together. A skinned part, whose levels only Renderer skins, keeps none. A part limited to one level (Part.lodGate) gets a chain that draws its Mesh at that level only, skinned or not.
func setPartLODLevels(p *Part) {
	p.lodLevels = nil
	if p.lodGate != nil {
		p.lodLevels = p.lodGate.levels(p.MeshID)
		return
	}
	for k := range p.LODs {
		p.LODs[k].drawLevels = nil
		for x := range p.LODs[k].Extra {
			p.LODs[k].Extra[x].drawLevels = nil
		}
	}
	if p.Skin != nil || len(p.LODs) == 0 {
		return
	}
	p.lodLevels = lodLevelChain(p.LODs, p.drawsLOD)
	p.ownLODItems(func(k, x int, lv *PartLOD) {
		lv.drawLevels = lodLevelChain(p.lodItemChain(k, x), func(i int) bool { return i == k })
	})
}

// lodLevelChain returns the render3d.LODLevel of each of lods, hidden where draws reports false.
func lodLevelChain(lods []PartLOD, draws func(k int) bool) []render3d.LODLevel {
	levels := make([]render3d.LODLevel, len(lods))
	for k := range lods {
		lv := &lods[k]
		levels[k] = render3d.LODLevel{
			MeshID:         lv.MeshID,
			MaxDistance:    lv.MaxDistance,
			MinScreenRatio: lv.MinScreenRatio,
			Triangles:      lv.Triangles,
			Vertices:       lv.Vertices,
			Hidden:         !draws(k),
		}
	}
	return levels
}

// attachPartLODs gives each of baseParts, the parts of one drawable, its LOD chain from coarseParts, the parts of each coarser level in order. Levels pair with the drawable rather than with each part on its own: coarser part i becomes level k of base part i, drawn with its own material when that differs from the base part's (PartLOD.Material), and a level with fewer parts than the base, such as one billboard card replacing a trunk and a canopy, hides the base parts beyond them there. The parts of a level beyond the base's count go to PartLOD.Extra of base part 0. A level with nil parts is left out, and one with an empty slice hides every base part.
func attachPartLODs(baseParts []Part, coarseParts [][]Part, ratios []float32, dists []float32) {
	if len(baseParts) == 0 || len(coarseParts) == 0 {
		return
	}
	for pi := range baseParts {
		base := &baseParts[pi]
		// A skinned part takes the levels matchLODSkins has bound to its joints, which it draws skinned, and rigid ones, which it draws at its node.
		skinned := base.Skin != nil
		lods := make([]PartLOD, 0, 1+len(coarseParts))
		lods = append(lods, partLODEntry(*base, ratios[0], dists[0]))
		droppedCoarsest := false
		// usable reports whether coarser part cp can be a level of base.
		usable := func(cp *Part) bool {
			return !skinned || !cp.skinUnbound && (cp.Skin == nil || len(cp.Skin.Joints) == len(cp.Mesh.Positions))
		}
		// levelUsable reports whether every part of a coarser level can be a level of base.
		levelUsable := func(cparts []Part) bool {
			for i := range cparts {
				if !usable(&cparts[i]) {
					return false
				}
			}
			return true
		}
		for k, cparts := range coarseParts {
			// A level with fewer parts hides base parts beyond them only when it is a level of the drawable at all: a skinned drawable leaves out a level that matchLODSkins could not bind, rather than hiding some of its parts there.
			if pi >= len(cparts) && cparts != nil && levelUsable(cparts) {
				lods = append(lods, PartLOD{MinScreenRatio: ratios[k+1], MaxDistance: dists[k+1]})
				continue
			}
			if pi >= len(cparts) || !usable(&cparts[pi]) {
				if k == len(coarseParts)-1 {
					droppedCoarsest = true
				}
				continue
			}
			cp := &cparts[pi]
			lv := partLODEntry(*cp, ratios[k+1], dists[k+1])
			if !skinned {
				lv.Skin = nil
			}
			// A rigid level of a skinned part keeps its own copy even of the same glTF material, since a skinned part has the material's texture transform baked into its UVs and a rigid one does not.
			if cp.MaterialID != base.MaterialID || skinned && cp.Skin == nil {
				lv.setMaterial(cp)
			}
			if lv.droppedVariants = cp.droppedVariants; !sameVariants(cp.Variants, base.Variants) {
				lv.Variants = append([]PartVariant{}, cp.Variants...)
			}
			if pi == 0 {
				for i := len(baseParts); i < len(cparts); i++ {
					if !usable(&cparts[i]) {
						continue
					}
					ex := partLODEntry(cparts[i], ratios[k+1], dists[k+1])
					if !skinned {
						ex.Skin = nil
					}
					ex.setMaterial(&cparts[i])
					ex.Variants, ex.droppedVariants = cparts[i].Variants, cparts[i].droppedVariants
					lv.Extra = append(lv.Extra, ex)
				}
			}
			lods = append(lods, lv)
		}
		if len(lods) < 2 {
			continue
		}
		// Ensure the last level is reachable even if coarser levels dropped out.
		if droppedCoarsest {
			lods[len(lods)-1].MinScreenRatio = 0
			lods[len(lods)-1].MaxDistance = 0
		}
		base.LODs = lods
		// AppendDrawItems hands lodLevels to renderers that draw a level's mesh as it is, so a skinned part, whose levels only Renderer skins, keeps none there.
		setPartLODLevels(base)
	}
}

// matchLODSkins binds the parts of a coarser LOD level built from glTF node lodNode of doc to the joints of the base part's skin baseSkin (an index into doc.Skins), for a skinned base. A level none of whose parts has joint influences, such as a far card, is rigid and stays as it is. When lodNode has a skin whose joints are all joints of baseSkin, each part's joint indices are rewritten to index baseSkin's joints, so the level follows the same skeleton; otherwise, and when lodNode is -1 or out of range (such as a skinned level taken from another model, whose skin indexes that model's joints), the parts lose their skin and are marked skinUnbound, so attachPartLODs leaves the level out. It reports whether the level can be used. LODSkinProblem gives the reason for a level of the same model that cannot.
func matchLODSkins(doc *gltf.Document, baseSkin, lodNode int, parts []Part) bool {
	if !slices.ContainsFunc(parts, func(p Part) bool { return p.Skin != nil || p.skinUnbound }) {
		return true
	}
	var remap []uint16
	ok := lodNode >= 0 && lodNode < len(doc.Nodes) && baseSkin >= 0 && baseSkin < len(doc.Skins)
	if ok {
		var problem string
		remap, problem = lodJointRemap(doc, baseSkin, doc.Nodes[lodNode].Skin)
		ok = problem == ""
	}
	if ok {
		for i := range parts {
			if parts[i].Skin == nil {
				ok = false
				break
			}
		}
	}
	if !ok {
		for i := range parts {
			parts[i].Skin, parts[i].skinUnbound = nil, true
		}
		return false
	}
	for i := range parts {
		ps := parts[i].Skin
		if remap == nil {
			continue
		}
		joints := make([][4]uint16, len(ps.Joints))
		for v, js := range ps.Joints {
			for k, j := range js {
				if int(j) < len(remap) {
					joints[v][k] = remap[j]
				}
			}
		}
		parts[i].Skin = &PartSkin{Joints: joints, Weights: ps.Weights}
		if len(remap) < len(doc.Skins[baseSkin].Joints) {
			parts[i].skinJoints = make([]int, len(remap))
			for k, j := range remap {
				parts[i].skinJoints[k] = int(j)
			}
		}
	}
	return true
}

// checkSkinJoints reports why lv, a level of a drawable whose skin has joints joints, cannot be limited to its SkinJoints: an index out of range, or a vertex weighted to a joint they leave out.
func (lv *PartLOD) checkSkinJoints(joints int) error {
	if len(lv.SkinJoints) == 0 || lv.Skin == nil {
		return nil
	}
	listed := make([]bool, joints)
	for i, j := range lv.SkinJoints {
		if j < 0 || j >= joints {
			return fmt.Errorf("SkinJoints[%d] = %d is out of range for %d joints", i, j, joints)
		}
		listed[j] = true
	}
	for v, js := range lv.Skin.Joints {
		if v >= len(lv.Skin.Weights) {
			break
		}
		w := lv.Skin.Weights[v]
		for k, wk := range [4]float32{w.X, w.Y, w.Z, w.W} {
			if wk != 0 && (int(js[k]) >= joints || !listed[js[k]]) {
				return fmt.Errorf("vertex %d is weighted to joint %d, which SkinJoints does not list", v, js[k])
			}
		}
	}
	return nil
}

// keepListedJoints sets each of joints that listed, when not empty, leaves out to the identity, so a level's pose changes only with the joints it uses.
func keepListedJoints(joints []math3d.Mat4, listed []int) {
	if len(listed) == 0 {
		return
	}
	for i := range joints {
		if !slices.Contains(listed, i) {
			joints[i] = math3d.Mat4Identity()
		}
	}
}

// LODSkinProblem returns why Build leaves glTF node lod of doc out of the levels of the skinned node base, whose coarser _LOD<n> sibling or MSFT_lod alternate it is, as the rest of a sentence about lod such as "is skinned to joint node 8, which the finest level's skin does not have", or "" when Build uses it: a level is skinned to joints of base's skin in the same bind pose, or has no joint influences at all and draws rigidly at its own node's place.
func LODSkinProblem(doc *gltf.Document, base, lod int) string {
	if doc == nil || base < 0 || base >= len(doc.Nodes) || lod < 0 || lod >= len(doc.Nodes) {
		return ""
	}
	baseSkin, n := doc.Nodes[base].Skin, &doc.Nodes[lod]
	if baseSkin < 0 || baseSkin >= len(doc.Skins) || n.Mesh < 0 || n.Mesh >= len(doc.Meshes) {
		return ""
	}
	influenced, rigid := false, false
	for i := range doc.Meshes[n.Mesh].Primitives {
		prim := &doc.Meshes[n.Mesh].Primitives[i]
		if prim.Mode != gltf.ModeTriangles && prim.Mode != gltf.ModeTriangleStrip && prim.Mode != gltf.ModeTriangleFan {
			continue
		}
		influenced = influenced || len(prim.Joints0) > 0
		rigid = rigid || len(prim.Joints0) != len(prim.Positions) || len(prim.Weights0) != len(prim.Positions)
	}
	if !influenced {
		return ""
	}
	if _, problem := lodJointRemap(doc, baseSkin, n.Skin); problem != "" {
		return problem
	}
	if rigid {
		return "has primitives with and without joint influences"
	}
	return ""
}

// lodJointRemap returns, for glTF skin lodSkin, the index in baseSkin's joints of each of its joints, or nil when the two skins are the same, and "" when every joint of lodSkin is a joint of baseSkin with the same inverse bind matrix, or why it cannot be posed with baseSkin's joints (LODSkinProblem).
func lodJointRemap(doc *gltf.Document, baseSkin, lodSkin int) ([]uint16, string) {
	if lodSkin < 0 || lodSkin >= len(doc.Skins) {
		return nil, "has no skin for its mesh's joint influences"
	}
	if lodSkin == baseSkin {
		return nil, ""
	}
	bs, ls := &doc.Skins[baseSkin], &doc.Skins[lodSkin]
	at := make(map[int]uint16, len(bs.Joints))
	for i, ni := range bs.Joints {
		if _, ok := at[ni]; !ok {
			at[ni] = uint16(i)
		}
	}
	remap := make([]uint16, len(ls.Joints))
	for i, ni := range ls.Joints {
		j, ok := at[ni]
		if !ok {
			return nil, fmt.Sprintf("is skinned to joint node %d, which the finest level's skin does not have", ni)
		}
		// The level is posed with the base skin's joint matrices, which carry the base skin's inverse bind matrices, so a joint bound with a different bind pose would draw the level displaced.
		if !mat4Near(skinInverseBind(ls, i), skinInverseBind(bs, int(j))) {
			return nil, fmt.Sprintf("is skinned to joint node %d in another bind pose than the finest level", ni)
		}
		remap[i] = j
	}
	if slices.Equal(ls.Joints, bs.Joints) {
		return nil, ""
	}
	return remap, ""
}

// skinInverseBind returns the inverse bind matrix of joint i of skin s, the identity when the skin has none, as glTF 2.0 defines.
func skinInverseBind(s *gltf.Skin, i int) math3d.Mat4 {
	if i < len(s.InverseBindMatrices) {
		return s.InverseBindMatrices[i]
	}
	return math3d.Mat4Identity()
}

// mat4Near reports whether a and b differ by at most a small tolerance in every element, relative to the larger magnitude, so float noise from an exporter does not split one bind pose into two.
func mat4Near(a, b math3d.Mat4) bool {
	for i := range a {
		d, m := a[i]-b[i], max(abs32(a[i]), abs32(b[i]), 1)
		if abs32(d) > 1e-4*m {
			return false
		}
	}
	return true
}

func (b *builder) loadImportSettings(modelPath string) (*importsettings.File, error) {
	if b.sidecarLoaded[modelPath] {
		return b.sidecars[modelPath], nil
	}
	isr, ok := b.models.(ImportSettingsResolver)
	if !ok {
		if b.sidecarLoaded == nil {
			b.sidecarLoaded = make(map[string]bool)
		}
		b.sidecarLoaded[modelPath] = true
		return nil, nil
	}
	f, err := isr.ImportSettings(modelPath)
	if err != nil {
		return nil, err
	}
	if b.sidecarLoaded == nil {
		b.sidecarLoaded = make(map[string]bool)
	}
	if f != nil {
		if b.sidecars == nil {
			b.sidecars = make(map[string]*importsettings.File)
		}
		b.sidecars[modelPath] = f
	}
	b.sidecarLoaded[modelPath] = true
	return f, nil
}

func hasExplicitLODTargets(lods []importsettings.ModelLOD) bool {
	for _, lv := range lods {
		if lv.Model != "" || lv.Node != "" || lv.Mesh != "" || lv.Ratio != nil {
			return true
		}
	}
	return false
}

func lodFloat32Bits(f float32) uint32 {
	if f == 0 {
		return 0
	}
	return math.Float32bits(f)
}

func makeSimplifiedMeshKey(base meshKey, ratio, maxError float32) meshKey {
	k := base
	k.lodRatio = lodFloat32Bits(ratio)
	k.lodMaxError = lodFloat32Bits(maxError)
	return k
}

func (b *builder) simplifiedMesh(key meshKey, compute func() (render3d.Mesh, error)) (render3d.Mesh, error) {
	if b.assets != nil && key.valid {
		return b.assets.simplifiedMesh(key, compute)
	}
	if key.valid {
		if m, ok := b.simplifiedMeshes[key]; ok {
			return m, nil
		}
	}
	m, err := compute()
	if err != nil {
		return render3d.Mesh{}, err
	}
	if key.valid {
		if b.simplifiedMeshes == nil {
			b.simplifiedMeshes = make(map[meshKey]render3d.Mesh)
		}
		b.simplifiedMeshes[key] = m
	}
	return m, nil
}

// simplifyParts generates simplified copies of srcParts using Garland-Heckbert QEM edge collapse,
// caching each simplified mesh per (model, mesh, primitive, uvFrom, weights, ratio, maxError) in Assets.
func (g *gltfObject) simplifyParts(srcParts []Part, ratio, maxError float32) ([]Part, error) {
	out := make([]Part, len(srcParts))
	for i, p := range srcParts {
		if p.Skin != nil {
			// Simplifying drops the joint influences, so a skinned part gets no generated level: attachPartLODs leaves out its unbound copy.
			out[i] = p
			out[i].Skin, out[i].skinUnbound = nil, true
			continue
		}
		key := makeSimplifiedMeshKey(p.meshKey, ratio, maxError)
		// When the source glTF primitive had no authored normals, primitiveMesh expanded it with flatShaded;
		// strip generated face normals before simplifying so adjacent faces can collapse, then re-apply flatShaded.
		flatWithoutAuthoredNormals := false
		srcDoc := g.doc
		if p.meshKey.modelPath != "" && p.meshKey.modelPath != g.modelPath {
			srcDoc = g.docs[p.meshKey.modelPath]
		}
		if srcDoc != nil && p.meshKey.valid && p.meshKey.mesh >= 0 && int(p.meshKey.mesh) < len(srcDoc.Meshes) {
			gm := &srcDoc.Meshes[p.meshKey.mesh]
			if p.meshKey.prim >= 0 && int(p.meshKey.prim) < len(gm.Primitives) && len(gm.Primitives[p.meshKey.prim].Normals) == 0 {
				flatWithoutAuthoredNormals = true
			}
		}
		mesh, err := g.builder.simplifiedMesh(key, func() (render3d.Mesh, error) {
			src := p.Mesh
			if len(p.VertexColors) > 0 {
				src.LinearColors = p.VertexColors
			}
			if flatWithoutAuthoredNormals {
				src.Normals = nil
			}
			simplified, err := render3d.SimplifyMesh(src, render3d.SimplifyOptions{
				Ratio:    ratio,
				MaxError: maxError,
			})
			if err != nil {
				return render3d.Mesh{}, err
			}
			if flatWithoutAuthoredNormals {
				simplified = flatShaded(simplified)
			}
			// SimplifyMesh regenerates a simplified mesh's tangents with GenerateTangents, whose handedness is the opposite of glTF's, so a normal-mapped level gets MikkTSpace tangents as its source part does and its normal map shades the same across the LOD switch (#4047). A level SimplifyMesh left unchanged keeps the source tangents, authored ones included.
			if len(simplified.Tangents) > 0 && len(simplified.Tangents) == len(simplified.Positions) && len(simplified.UVs) == len(simplified.Positions) && !slices.Equal(simplified.Tangents, src.Tangents) {
				if err := generateTangents(&simplified, tangentUVSet(&p.Material)); err != nil {
					return render3d.Mesh{}, err
				}
			}
			return simplified, nil
		})
		if err != nil {
			return nil, err
		}
		var meshID uint32
		if key.valid {
			meshID = g.meshID(key)
		} else {
			meshID = g.allocUniqueMeshID()
		}
		out[i] = Part{
			Mesh:         mesh,
			VertexColors: mesh.LinearColors,
			MeshID:       meshID,
			Material:     p.Material,
			MaterialID:   p.MaterialID,
			Lightmap:     p.Lightmap,
			meshKey:      key,
			Variants:     p.Variants,
			materialKey:  p.materialKey,
			materialName: p.materialName,
		}
	}
	return out, nil
}

type lodCandidate struct {
	idx   int
	level int
}

// msftLODConsumed returns the set of glTF node indices referenced as coarser
// alternates by any node's MSFT_lod extension so scene traversal does not emit
// them as separate drawables.
func msftLODConsumed(doc *gltf.Document) map[int]bool {
	var consumed map[int]bool
	for i := range doc.Nodes {
		for _, id := range doc.Nodes[i].LODs {
			if id >= 0 && id < len(doc.Nodes) && id != i {
				if consumed == nil {
					consumed = make(map[int]bool)
				}
				consumed[id] = true
			}
		}
	}
	return consumed
}

// nodeCoarseLODs returns the coarser LOD node indices and optional
// MSFT_screencoverage thresholds for glTF node ni. An explicit MSFT_lod chain
// on the node takes precedence over _LOD<N> sibling pairing in primary.
func nodeCoarseLODs(doc *gltf.Document, ni int, primary map[int][]int) ([]int, []float32) {
	if ni >= 0 && ni < len(doc.Nodes) && len(doc.Nodes[ni].LODs) > 0 {
		gn := &doc.Nodes[ni]
		coarse := make([]int, 0, len(gn.LODs))
		for _, id := range gn.LODs {
			if id >= 0 && id < len(doc.Nodes) && id != ni {
				coarse = append(coarse, id)
			}
		}
		if len(coarse) > 0 {
			return coarse, gn.LODScreenCoverage
		}
	}
	return primary[ni], nil
}

// groupSiblingLODs inspects a list of sibling glTF node indices and pairs nodes
// that share a base name under the _LOD0/_LOD1/_LOD2 convention. Nodes present
// in exclude or declaring an explicit MSFT_lod chain are left out of sibling
// pairing.
//
// primary maps each finest (level-0) node index to its coarser sibling node indices
// in ascending LOD order. consumed marks those coarser sibling node indices so they
// are not emitted as separate scene nodes.
func groupSiblingLODs(doc *gltf.Document, siblings []int, exclude map[int]bool) (primary map[int][]int, consumed map[int]bool) {
	if len(siblings) < 2 {
		return nil, nil
	}
	// Fast zero-allocation pre-scan: an LOD group requires at least one sibling
	// with an explicit _LOD<N> suffix.
	anySuffixed := false
	for _, ni := range siblings {
		if ni < 0 || ni >= len(doc.Nodes) || exclude[ni] {
			continue
		}
		gn := &doc.Nodes[ni]
		if len(gn.LODs) > 0 || gn.Name == "" || gn.Mesh < 0 || gn.Mesh >= len(doc.Meshes) {
			continue
		}
		if _, _, ok := gltf.ParseLODNodeName(gn.Name); ok {
			anySuffixed = true
			break
		}
	}
	if !anySuffixed {
		return nil, nil
	}

	type group struct {
		cands []lodCandidate
	}
	byBase := make(map[string]*group)
	var order []string

	for _, ni := range siblings {
		if ni < 0 || ni >= len(doc.Nodes) || exclude[ni] {
			continue
		}
		gn := &doc.Nodes[ni]
		if len(gn.LODs) > 0 || gn.Name == "" || gn.Mesh < 0 || gn.Mesh >= len(doc.Meshes) {
			continue
		}
		base, lv, ok := gltf.ParseLODNodeName(gn.Name)
		if !ok {
			base = gn.Name
			lv = 0
		}
		g := byBase[base]
		if g == nil {
			g = &group{}
			byBase[base] = g
			order = append(order, base)
		}
		g.cands = append(g.cands, lodCandidate{idx: ni, level: lv})
	}

	for _, base := range order {
		g := byBase[base]
		if len(g.cands) < 2 {
			continue
		}
		// Only treat as an LOD group when at least one member has an explicit _LOD<N> suffix
		// and distinct LOD levels are present.
		hasSuffixed := false
		for _, c := range g.cands {
			if _, _, ok := gltf.ParseLODNodeName(doc.Nodes[c.idx].Name); ok {
				hasSuffixed = true
				break
			}
		}
		if !hasSuffixed {
			continue
		}
		slices.SortStableFunc(g.cands, func(a, b lodCandidate) int {
			return cmp.Compare(a.level, b.level)
		})
		// Deduplicate equal level numbers, keeping the first node at each level.
		var levels []lodCandidate
		for _, c := range g.cands {
			if len(levels) > 0 && levels[len(levels)-1].level == c.level {
				continue
			}
			levels = append(levels, c)
		}
		if len(levels) < 2 {
			continue
		}
		if primary == nil {
			primary = make(map[int][]int)
			consumed = make(map[int]bool)
		}
		finest := levels[0].idx
		coarse := make([]int, len(levels)-1)
		for i, c := range levels[1:] {
			coarse[i] = c.idx
			consumed[c.idx] = true
		}
		primary[finest] = coarse
	}
	return primary, consumed
}

// findSiblingLODsForNode finds coarser _LOD1/_LOD2 sibling nodes for node ni in doc.
func findSiblingLODsForNode(doc *gltf.Document, ni int, exclude map[int]bool) []int {
	if ni < 0 || ni >= len(doc.Nodes) {
		return nil
	}
	var siblings []int
	if parent := doc.Nodes[ni].Parent; parent >= 0 && parent < len(doc.Nodes) {
		siblings = doc.Nodes[parent].Children
	} else {
		siblings = sceneRoots(doc)
	}
	primary, _ := groupSiblingLODs(doc, siblings, exclude)
	return primary[ni]
}

// findLODMeshes finds coarser _LOD1/_LOD2 meshes matching mesh mi's base name in doc.Meshes.
func findLODMeshes(doc *gltf.Document, mi int) []int {
	if mi < 0 || mi >= len(doc.Meshes) {
		return nil
	}
	name := doc.Meshes[mi].Name
	if name == "" {
		return nil
	}
	base, baseLv, ok := gltf.ParseLODNodeName(name)
	if !ok {
		base = name
		baseLv = 0
	}
	var cands []lodCandidate
	for i := range doc.Meshes {
		if i == mi {
			continue
		}
		cb, clv, cok := gltf.ParseLODNodeName(doc.Meshes[i].Name)
		if cok && cb == base && clv > baseLv {
			cands = append(cands, lodCandidate{idx: i, level: clv})
		}
	}
	if len(cands) == 0 {
		return nil
	}
	slices.SortStableFunc(cands, func(a, b lodCandidate) int {
		return cmp.Compare(a.level, b.level)
	})
	var out []int
	lastLv := baseLv
	for _, c := range cands {
		if c.level == lastLv {
			continue
		}
		lastLv = c.level
		out = append(out, c.idx)
	}
	return out
}

func resolveThresholds(count int, sidecarLODs []importsettings.ModelLOD, screenCoverage []float32) (ratios, dists []float32) {
	ratios = make([]float32, count)
	dists = make([]float32, count)
	for i := range count {
		switch {
		case i < len(sidecarLODs):
			ratios[i] = sidecarLODs[i].MinScreenRatio
			dists[i] = sidecarLODs[i].MaxDistance
		case i < len(screenCoverage):
			ratios[i] = screenCoverage[i]
		default:
			ratios[i] = DefaultLODScreenRatio(i, count)
		}
	}
	return ratios, dists
}

// firstDrawableNode returns the first node index in doc's default scene (depth-first) that carries a valid mesh and is not collision-only (gltf.Node.IsDrawable) or an MSFT_lod alternate, or -1.
func firstDrawableNode(doc *gltf.Document) int {
	var found = -1
	visited := make([]bool, len(doc.Nodes))
	consumed := msftLODConsumed(doc)
	var walk func(ni int)
	walk = func(ni int) {
		if found >= 0 || ni < 0 || ni >= len(doc.Nodes) || visited[ni] || consumed[ni] {
			return
		}
		visited[ni] = true
		if doc.Nodes[ni].Mesh >= 0 && doc.Nodes[ni].Mesh < len(doc.Meshes) && doc.Nodes[ni].IsDrawable() {
			found = ni
			return
		}
		for _, c := range doc.Nodes[ni].Children {
			walk(c)
		}
	}
	for _, r := range sceneRoots(doc) {
		walk(r)
	}
	return found
}

// resolveSidecarLODParts builds the geometry parts for one explicit importsettings.ModelLOD entry.
func (g *gltfObject) resolveSidecarLODParts(modelPath string, lv importsettings.ModelLOD, lodIdx int, fallbackBase string) ([]Part, error) {
	parts, _, err := g.resolveSidecarLODNode(modelPath, lv, lodIdx, fallbackBase)
	return parts, err
}

// resolveSidecarLODNode is resolveSidecarLODParts also returning the index in g.doc of the node whose mesh the parts come from, with the parts skinned against its skin, or -1 when they come from a mesh or another model.
func (g *gltfObject) resolveSidecarLODNode(modelPath string, lv importsettings.ModelLOD, lodIdx int, fallbackBase string) ([]Part, int, error) {
	targetDoc := g.doc
	targetPath := modelPath
	if lv.Model != "" {
		d, err := g.loadModel(lv.Model)
		if err != nil {
			return nil, -1, fmt.Errorf("lod %d: %w", lodIdx, err)
		}
		targetDoc = d
		targetPath = lv.Model
	}
	sub := gltfObject{builder: g.builder, doc: targetDoc, modelPath: targetPath, object: g.object, override: g.override, overlay: g.overlay, morphWeights: g.morphWeights, matchedMorphKeys: g.matchedMorphKeys}
	switch {
	case lv.Mesh != "":
		mi := FindMesh(targetDoc, lv.Mesh)
		if mi < 0 {
			return nil, -1, fmt.Errorf("lod %d: model %q has no mesh %q", lodIdx, targetPath, lv.Mesh)
		}
		parts, err := sub.meshParts(mi, nil)
		return parts, -1, err
	case lv.Node != "":
		ni := FindNode(targetDoc, lv.Node)
		if ni < 0 {
			return nil, -1, fmt.Errorf("lod %d: model %q has no node %q", lodIdx, targetPath, lv.Node)
		}
		parts, src, err := sub.nodeFirstMeshNode(ni, targetPath, lodIdx)
		if lv.Model != "" {
			src = -1
		}
		return parts, src, err
	case lv.Model != "":
		ni := firstDrawableNode(targetDoc)
		if ni < 0 {
			if len(targetDoc.Meshes) == 0 {
				return nil, -1, fmt.Errorf("lod %d: model %q has no mesh", lodIdx, targetPath)
			}
			parts, err := sub.meshParts(0, nil)
			return parts, -1, err
		}
		gn := &targetDoc.Nodes[ni]
		parts, err := sub.meshParts(gn.Mesh, gn.Weights)
		return parts, -1, err
	default:
		if fallbackBase != "" {
			want := fmt.Sprintf("%s_LOD%d", fallbackBase, lodIdx)
			if ni := FindNode(targetDoc, want); ni >= 0 {
				return sub.nodeFirstMeshNode(ni, targetPath, lodIdx)
			}
		}
		return nil, -1, fmt.Errorf("lod %d: missing model, node or mesh target", lodIdx)
	}
}

// nodeFirstMeshNode returns the parts of the mesh of node ni, or of its first descendant with a mesh, skinned against that node's skin when it has one, and the index of that node.
func (g *gltfObject) nodeFirstMeshNode(ni int, targetPath string, lodIdx int) ([]Part, int, error) {
	gn := &g.doc.Nodes[ni]
	if gn.Mesh >= 0 && gn.Mesh < len(g.doc.Meshes) {
		parts, err := g.lodNodeParts(ni)
		return parts, ni, err
	}
	visited := make([]bool, len(g.doc.Nodes))
	visited[ni] = true
	var walk func(idx int) int
	walk = func(idx int) int {
		for _, c := range g.doc.Nodes[idx].Children {
			if c < 0 || c >= len(g.doc.Nodes) || visited[c] {
				continue
			}
			visited[c] = true
			if g.doc.Nodes[c].Mesh >= 0 && g.doc.Nodes[c].Mesh < len(g.doc.Meshes) {
				return c
			}
			if found := walk(c); found >= 0 {
				return found
			}
		}
		return -1
	}
	if child := walk(ni); child >= 0 {
		parts, err := g.lodNodeParts(child)
		return parts, child, err
	}
	return nil, -1, fmt.Errorf("lod %d: node %q of model %q has no mesh", lodIdx, gn.Name, targetPath)
}

// buildExplicitSidecarLODs builds a model object whose *.import.yaml sidecar explicitly declares LOD targets.
func (g *gltfObject) buildExplicitSidecarLODs(o *sceneformat.ObjectDoc, n *scene3d.Node, lods []importsettings.ModelLOD) error {
	// Mark MSFT_lod alternate nodes and same-file nodes referenced by coarser sidecar LODs so whole-model traversal does not draw them twice.
	consumed := msftLODConsumed(g.doc)
	if consumed == nil {
		consumed = make(map[int]bool)
	}
	for _, lv := range lods[1:] {
		if lv.Model == "" && lv.Node != "" {
			if ni := FindNode(g.doc, lv.Node); ni >= 0 {
				consumed[ni] = true
			}
		}
	}

	// Build LOD 0.
	startDrawables := len(g.built.Drawables)
	lod0 := lods[0]
	var fallbackBase string
	switch {
	case o.ModelMesh != "":
		mi := FindMesh(g.doc, o.ModelMesh)
		if mi < 0 {
			return &objectFieldError{field: "modelMesh", err: fmt.Errorf("model %q has no mesh %q", o.Model, o.ModelMesh)}
		}
		parts, err := g.meshParts(mi, nil)
		if err != nil {
			return err
		}
		g.attachDrawable(o.ID, n, parts)
		fallbackBase = g.doc.Meshes[mi].Name
	case o.ModelNode != "":
		ni := FindNode(g.doc, o.ModelNode)
		if ni < 0 {
			return &objectFieldError{field: "modelNode", err: fmt.Errorf("model %q has no node %q", o.Model, o.ModelNode)}
		}
		inhLight, inhShadow := ancestorNodeMasks(g.doc, ni, g.nodeMasks)
		if err := g.nodeWithConsumedMasks(ni, n, isJoint(g.doc, ni), consumed, nil, inhLight, inhShadow); err != nil {
			return err
		}
		fallbackBase = g.doc.Nodes[ni].Name
	case lod0.Model != "" || lod0.Node != "" || lod0.Mesh != "":
		parts, err := g.resolveSidecarLODParts(o.Model, lod0, 0, "")
		if err != nil {
			return err
		}
		// The finest level drawn this way has no skin of its own to pose it, so it stays rigid.
		for i := range parts {
			parts[i].Skin = nil
		}
		if d := g.attachDrawable(o.ID, n, parts); d != nil && lod0.Model == "" && lod0.Node != "" {
			if ni := FindNode(g.doc, lod0.Node); ni >= 0 {
				inhLight, inhShadow := ancestorNodeMasks(g.doc, ni, g.nodeMasks)
				d.LightMask, d.ShadowMask = resolveNodeMasks(g.nodeMasks, g.doc.Nodes[ni].Name, inhLight, inhShadow)
			}
		}
		if lod0.Node != "" {
			fallbackBase = lod0.Node
		} else if lod0.Mesh != "" {
			fallbackBase = lod0.Mesh
		}
	default:
		roots := sceneRoots(g.doc)
		primary, autoConsumed := groupSiblingLODs(g.doc, roots, consumed)
		for k, v := range autoConsumed {
			consumed[k] = v
		}
		if len(lods) >= 2 {
			primary = nil
		}
		for _, root := range roots {
			if consumed[root] {
				continue
			}
			if err := g.nodeWithConsumed(root, n, true, consumed, primary); err != nil {
				return err
			}
		}
	}

	if b, _, ok := gltf.ParseLODNodeName(fallbackBase); ok {
		fallbackBase = b
	}

	if len(g.built.Drawables) == startDrawables {
		return nil
	}

	// Snapshot each drawable's authored LOD 0 parts so generated ratio levels always simplify from the original geometry.
	drawables := g.built.Drawables[startDrawables:]
	authoredParts := make([][]Part, len(drawables))
	for i, d := range drawables {
		authoredParts[i] = slices.Clone(d.Parts)
	}

	// LOD 0 is always the authored geometry that coarser levels are simplified from.
	if lod0.Ratio != nil {
		return fmt.Errorf("lod 0: ratio may not be set on the finest level")
	}

	if len(lods) < 2 {
		return nil
	}

	allCoarseGenerated := true
	for _, lv := range lods[1:] {
		if lv.Ratio == nil {
			allCoarseGenerated = false
			break
		}
	}

	ratios := make([]float32, len(lods))
	dists := make([]float32, len(lods))
	for k, lv := range lods {
		ratios[k], dists[k] = lv.MinScreenRatio, lv.MaxDistance
	}

	// Attach LOD chains: when all coarser levels are generated by ratio, simplify every drawable built for this object;
	// when explicit model/node/mesh targets are present, attach to the primary drawable built for this object.
	targetCount := 1
	if allCoarseGenerated {
		targetCount = len(drawables)
	}
	for di := range targetCount {
		d := drawables[di]
		baseSkin := -1
		for _, ps := range g.skinned {
			if ps.drawable == d {
				baseSkin = ps.skin
			}
		}
		coarseParts := make([][]Part, len(lods)-1)
		for k := 1; k < len(lods); k++ {
			lv := lods[k]
			var parts []Part
			var err error
			if lv.Ratio != nil {
				parts, err = g.simplifyParts(authoredParts[di], *lv.Ratio, lv.MaxError)
			} else {
				var src int
				parts, src, err = g.resolveSidecarLODNode(o.Model, lv, k, fallbackBase)
				if err == nil && baseSkin >= 0 {
					matchLODSkins(g.doc, baseSkin, src, parts)
				}
			}
			if err != nil {
				return fmt.Errorf("lod %d: %w", k, err)
			}
			coarseParts[k-1] = parts
		}
		for pi := range d.Parts {
			d.Parts[pi].LODs = nil
			d.Parts[pi].lodLevels = nil
		}
		attachPartLODs(d.Parts, coarseParts, ratios, dists)
	}
	return nil
}

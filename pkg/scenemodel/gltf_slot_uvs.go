package scenemodel

import (
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// gltfMapRefs returns the texture references of gm's maps in the order of the slotUV constants, with the anisotropy texture last, nil for one it does not have.
func gltfMapRefs(gm *gltf.Material) [slotUVCount + 1]*gltf.TextureRef {
	refs := [slotUVCount + 1]*gltf.TextureRef{
		slotUVBaseColor:         gm.BaseColorTexture,
		slotUVMetallicRoughness: gm.MetallicRoughnessTexture,
		slotUVNormal:            gm.NormalTexture,
		slotUVOcclusion:         gm.OcclusionTexture,
		slotUVEmissive:          gm.EmissiveTexture,
	}
	if e := gm.Clearcoat; e != nil {
		refs[slotUVClearcoat], refs[slotUVClearcoatRoughness], refs[slotUVClearcoatNormal] = e.Texture, e.RoughnessTexture, e.NormalTexture
	}
	if e := gm.Transmission; e != nil {
		refs[slotUVTransmission] = e.Texture
	}
	if e := gm.Volume; e != nil {
		refs[slotUVThickness] = e.ThicknessTexture
	}
	if e := gm.Sheen; e != nil {
		refs[slotUVSheenColor], refs[slotUVSheenRoughness] = e.ColorTexture, e.RoughnessTexture
	}
	if e := gm.DiffuseTransmission; e != nil {
		refs[slotUVSubsurface], refs[slotUVSubsurfaceColor] = e.Texture, e.ColorTexture
	}
	if e := gm.Specular; e != nil {
		refs[slotUVSpecular], refs[slotUVSpecularColor] = e.Texture, e.ColorTexture
	}
	if e := gm.Iridescence; e != nil {
		refs[slotUVIridescence], refs[slotUVIridescenceThickness] = e.Texture, e.ThicknessTexture
	}
	if e := gm.Anisotropy; e != nil {
		refs[slotUVCount] = e.Texture
	}
	return refs
}

// setGLTFSlotUVs gives m, read from gm, the UV set and transform of each of gm's maps, the sets numbered as sets orders them.
//
// A TEXCOORD_0 transform every core map shares also becomes UVTransform and UVRotation, which the passes and shaders without slots of their own read. The maps of the lobes take LobeUVs only when one of them reads other UVs than the vertices carry, as Renderer reads them without it.
func setGLTFSlotUVs(m *Material, gm *gltf.Material, sets gltfUVSets) {
	refs := gltfMapRefs(gm)
	uvOf := func(ref *gltf.TextureRef) render3d.TextureUV {
		uv := gltfTextureUV(ref)
		if ref != nil {
			uv.UVSet = sets.slot(ref.EffectiveTexCoord())
		}
		return uv
	}
	m.UVTransform, m.UVRotation, m.LobeUVs = render3d.UVTransform{}, 0, nil
	for i, slot := range [...]*render3d.TextureUV{&m.SlotUVs.BaseColor, &m.SlotUVs.MetallicRoughness, &m.SlotUVs.Normal, &m.SlotUVs.Occlusion, &m.SlotUVs.Emissive} {
		*slot = uvOf(refs[i])
	}
	var coreBuf [slotUVCoreCount]*gltf.TextureRef
	core := coreBuf[:0]
	for _, ref := range refs[:slotUVCoreCount] {
		if ref != nil {
			core = append(core, ref)
		}
	}
	if len(core) > 0 {
		first := uvOf(core[0])
		if first.UVSet == 0 && !first.Transform.IsIdentity() && first.Transform.Center == (math3d.Vec2{}) &&
			!slices.ContainsFunc(core, func(ref *gltf.TextureRef) bool { return !textureUVEqual(uvOf(ref), first) }) {
			n := first.Transform.Normalized()
			m.UVTransform = render3d.UVTransform{Scale: n.Scale, Offset: n.Offset}
			m.UVRotation = n.Rotation
		}
	}
	_, vertex := slotTextureUVs(m)
	var lobes MaterialLobeUVs
	differs := false
	for i, slot := range lobes.slots() {
		if ref := refs[slotUVCoreCount+i]; ref != nil {
			*slot = uvOf(ref)
			differs = differs || !textureUVEqual(withoutUVPivot(*slot), vertex)
		}
	}
	if differs {
		cp := lobes
		m.LobeUVs = &cp
	}
}

// gltfUVSets is the order a part's mesh takes its primitive's UV sets in: Mesh.UVs from set 0 of the pair and Mesh.UV2s from set 1. The zero value keeps the glTF file's.
type gltfUVSets struct{ first, second uint8 }

// slot returns the UV set of a render3d.TextureUV that reads TEXCOORD_tc. TextureUV numbers only two sets; any other reads set 0.
func (s gltfUVSets) slot(tc int) uint8 {
	if s == (gltfUVSets{}) {
		s.second = 1
	}
	if tc == int(s.second) {
		return 1
	}
	return 0
}

// primitive returns prim with its UV sets, and those its morph targets move, in the order of s, the sets s does not name keeping theirs after the two.
func (s gltfUVSets) primitive(doc *gltf.Document, prim *gltf.Primitive) (*gltf.Primitive, error) {
	order := []int{int(s.first), int(s.second)}
	for i := range prim.TexCoords {
		if i != order[0] && i != order[1] {
			order = append(order, i)
		}
	}
	p := *prim
	p.TexCoords = make([][]math3d.Vec2, len(order))
	for i, tc := range order {
		uvs, err := doc.PrimitiveTexCoords(*prim, tc)
		if err != nil {
			return nil, err
		}
		p.TexCoords[i] = uvs
	}
	p.TexCoords0, p.TexCoords1 = p.TexCoords[0], p.TexCoords[1]
	p.Targets = slices.Clone(prim.Targets)
	for ti := range p.Targets {
		t := &p.Targets[ti]
		if t.TexCoords == nil {
			continue
		}
		sets := make([][]math3d.Vec2, len(order))
		for i, tc := range order {
			if tc < len(t.TexCoords) {
				sets[i] = t.TexCoords[tc]
			}
		}
		t.TexCoords = sets
	}
	return &p, nil
}

// primitiveMapRefs appends the texture references of the maps of prim's material and of the KHR_materials_variants variants the part keeps for uvRef (partVariants) into dst.
func (g *gltfObject) primitiveMapRefs(prim *gltf.Primitive, uvRef *gltf.TextureRef, dst []*gltf.TextureRef) []*gltf.TextureRef {
	refs := dst
	add := func(gm *gltf.Material) {
		for _, ref := range gltfMapRefs(gm) {
			if ref != nil {
				refs = append(refs, ref)
			}
		}
	}
	add(&g.doc.Materials[prim.Material])
	if g.materialVariants {
		for _, mi := range prim.VariantMappings {
			if mi < 0 || mi >= len(g.doc.Materials) || mi == prim.Material {
				continue
			}
			if gm := &g.doc.Materials[mi]; gm.BaseColorTexture == nil || sameUVSource(gm.BaseColorTexture, uvRef) {
				add(gm)
			}
		}
	}
	return refs
}

// mixedUVSources reports whether refs read different UV sets or transforms.
func mixedUVSources(refs []*gltf.TextureRef) bool {
	if len(refs) < 2 {
		return false
	}
	first := refs[0]
	for _, ref := range refs[1:] {
		if !sameUVSource(ref, first) {
			return true
		}
	}
	return false
}

// orderUVSets returns the order that puts the UV sets refs read, among them one above TEXCOORD_1, into the two a material's maps can choose from: the lower set first when they read two, and base's first when they read more, the rest of which then read base's. ok is false when they read no set above 1.
func orderUVSets(base *gltf.TextureRef, refs []*gltf.TextureRef) (s gltfUVSets, ok bool) {
	maxTC := 0
	for _, ref := range refs {
		if tc := ref.EffectiveTexCoord(); tc > maxTC {
			maxTC = tc
		}
	}
	if maxTC < 2 || maxTC > 255 {
		return gltfUVSets{}, false
	}
	var usedBuf [8]int
	used := usedBuf[:0]
	for _, ref := range refs {
		if tc := ref.EffectiveTexCoord(); !slices.Contains(used, tc) {
			used = append(used, tc)
		}
	}
	slices.Sort(used)
	if len(used) == 0 || used[len(used)-1] < 2 || used[len(used)-1] > 255 {
		return gltfUVSets{}, false
	}
	if len(used) > 2 && base != nil {
		at := slices.Index(used, base.EffectiveTexCoord())
		used = slices.Insert(slices.Delete(used, at, at+1), 0, base.EffectiveTexCoord())
	}
	if len(used) == 1 {
		// The other maps' set is the primitive's first other one, to keep it on the part.
		used = append(used, 0)
	}
	return gltfUVSets{first: uint8(used[0]), second: uint8(used[1])}, true
}

package scenemodel

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Maps with UVs of their own on the standard pipelines (#5170). The standard pipelines sample every map at the one UV a vertex carries, which is the base color map's (vertexTextureUV), so the shadow, depth prepass, outline and picking passes, which read no other map's coordinates, need nothing more. A part with a map that reads other coordinates draws with the slot-UV variant of the pipeline it would otherwise use: the variant takes the second UV set the maps read from a vertex buffer of its own, passes both sets to the fragment stage untransformed, and samples each map at the set and through the transform of its row in slot_uvs, which follows the probe uniform in the part's own buffer. A part whose maps all read the vertex UVs compiles no variant and keeps its buffers, bind groups and picture.

// The maps with a row in the slot-UV uniform.
const (
	slotUVBaseColor = iota
	slotUVMetallicRoughness
	// slotUVNormal is the normal map's, and the height map's, which is marched in the normal map's tangent frame.
	slotUVNormal
	slotUVOcclusion
	slotUVEmissive
	slotUVClearcoat
	slotUVClearcoatRoughness
	slotUVClearcoatNormal
	slotUVTransmission
	slotUVThickness
	slotUVSheenColor
	slotUVSheenRoughness
	slotUVSubsurface
	slotUVSubsurfaceColor
	slotUVSpecular
	slotUVSpecularColor
	slotUVIridescence
	slotUVIridescenceThickness
	slotUVCount

	slotUVCoreCount = slotUVEmissive + 1
)

const (
	// slotUVRowsSize is the byte size of slot_uvs: two rows for each map, as render3d.TextureUV.EncodeRows writes them.
	slotUVRowsSize = slotUVCount * 32
	// slotUVProbeSize is the byte size of the probe buffer of a part drawn with the slot-UV variants, whose rows follow the probe uniform.
	slotUVProbeSize = render3d.ProbeIBLUniformSize + slotUVRowsSize
	// slotUVOwnFrame is added to the mirror flags of a clear coat's normal map that reads another set than the tangents of the mesh belong to (tangentUVSet), whose frame the fragment derives from that set.
	slotUVOwnFrame = 4
)

// MaterialLobeUVs gives the maps of a Material's extension lobes their own UV sets and transforms, as [render3d.MaterialSlotUVs] does for the core maps. Each is used as it is: a zero one reads TEXCOORD_0 untransformed, whatever Material.UVTransform and UVTexCoord say.
type MaterialLobeUVs struct {
	Clearcoat            render3d.TextureUV
	ClearcoatRoughness   render3d.TextureUV
	ClearcoatNormal      render3d.TextureUV
	Transmission         render3d.TextureUV
	Thickness            render3d.TextureUV
	SheenColor           render3d.TextureUV
	SheenRoughness       render3d.TextureUV
	Subsurface           render3d.TextureUV
	SubsurfaceColor      render3d.TextureUV
	Specular             render3d.TextureUV
	SpecularColor        render3d.TextureUV
	Iridescence          render3d.TextureUV
	IridescenceThickness render3d.TextureUV
	// Anisotropy is AnisotropyTexture's, which Renderer does not sample and ExportGLB writes back.
	Anisotropy render3d.TextureUV
}

// slots returns u's fields in the order of the slotUV constants from slotUVClearcoat, with Anisotropy last.
func (u *MaterialLobeUVs) slots() [slotUVCount - slotUVCoreCount + 1]*render3d.TextureUV {
	return [...]*render3d.TextureUV{
		&u.Clearcoat, &u.ClearcoatRoughness, &u.ClearcoatNormal, &u.Transmission, &u.Thickness, &u.SheenColor, &u.SheenRoughness,
		&u.Subsurface, &u.SubsurfaceColor, &u.Specular, &u.SpecularColor, &u.Iridescence, &u.IridescenceThickness, &u.Anisotropy,
	}
}

// lobeUVFields names MaterialLobeUVs' fields in the order of slots.
var lobeUVFields = [slotUVCount - slotUVCoreCount + 1]string{
	"Clearcoat", "ClearcoatRoughness", "ClearcoatNormal", "Transmission", "Thickness", "SheenColor", "SheenRoughness",
	"Subsurface", "SubsurfaceColor", "Specular", "SpecularColor", "Iridescence", "IridescenceThickness", "Anisotropy",
}

// slotUVTextures returns the texture of each map with a row in the slot-UV uniform, nil for one m does not have.
func slotUVTextures(m *Material) [slotUVCount]*Texture {
	ts := [slotUVCount]*Texture{
		slotUVBaseColor:            m.BaseColorTexture,
		slotUVMetallicRoughness:    m.MetallicRoughnessTexture,
		slotUVNormal:               m.NormalTexture,
		slotUVOcclusion:            m.OcclusionTexture,
		slotUVEmissive:             m.EmissiveTexture,
		slotUVClearcoat:            m.ClearcoatTexture,
		slotUVClearcoatRoughness:   m.ClearcoatRoughnessTexture,
		slotUVClearcoatNormal:      m.ClearcoatNormalTexture,
		slotUVTransmission:         m.TransmissionTexture,
		slotUVThickness:            m.ThicknessTexture,
		slotUVSheenColor:           m.SheenColorTexture,
		slotUVSheenRoughness:       m.SheenRoughnessTexture,
		slotUVSubsurface:           m.SubsurfaceTexture,
		slotUVSubsurfaceColor:      m.SubsurfaceColorTexture,
		slotUVSpecular:             m.SpecularTexture,
		slotUVSpecularColor:        m.SpecularColorTexture,
		slotUVIridescence:          m.IridescenceTexture,
		slotUVIridescenceThickness: m.IridescenceThicknessTexture,
	}
	if ts[slotUVMetallicRoughness] == nil {
		ts[slotUVMetallicRoughness] = m.RoughnessTexture
	}
	return ts
}

// withoutUVPivot returns uv with a transform that turns and scales about the origin and maps every coordinate where uv's does, whose Center the standard pipelines and glTF do not have.
func withoutUVPivot(uv render3d.TextureUV) render3d.TextureUV {
	uv = uv.Sanitized()
	uv.Transform = uv.Transform.Normalized()
	if uv.Transform.Center == (math3d.Vec2{}) {
		return uv
	}
	a := uv.Transform.Affine2x3()
	uv.Transform.Offset, uv.Transform.Center = [2]float32{a[2], a[5]}, math3d.Vec2{}
	return uv
}

// hasPlainUVs reports whether every core map of m reads UV set 0 through UVTransform and UVRotation.
func hasPlainUVs(m *Material) bool {
	s := &m.SlotUVs
	return m.UVTexCoord != 1 && m.UVTransform.Center == (math3d.Vec2{}) &&
		readsPlainUVs(&s.BaseColor) && readsPlainUVs(&s.MetallicRoughness) && readsPlainUVs(&s.Normal) && readsPlainUVs(&s.Occlusion) && readsPlainUVs(&s.Emissive)
}

// readsPlainUVs is uv.IsIdentity, which every frame asks of each part's maps, with a short way for the zero value nearly all of them have.
func readsPlainUVs(uv *render3d.TextureUV) bool {
	return *uv == (render3d.TextureUV{}) || uv.IsIdentity()
}

// vertexTextureUV returns the UV set the vertex UVs of the parts drawing m hold and the transform, without a Center, the standard pipelines put them through: the base color map's, or without one those the other core maps share. ok is false for a material whose parts carry set 0 and take UVTransform and UVRotation: one with nothing else set, one with a custom shader or triplanar projection, and one the surface-map pipeline draws from set 0 whose base color map reads set 1.
func vertexTextureUV(m *Material) (uv render3d.TextureUV, ok bool) {
	if hasPlainUVs(m) || m.Shader != nil || m.ShaderGraph != nil || m.Triplanar {
		return render3d.TextureUV{}, false
	}
	resolved := resolveMaterialSlotUVs(m)
	uv = resolved.BaseColor
	if m.BaseColorTexture == nil && m.SlotUVs.BaseColor.Sanitized().IsIdentity() {
		var shared render3d.TextureUV
		found, same := false, true
		for _, s := range [...]struct {
			tex *Texture
			uv  render3d.TextureUV
		}{
			{m.MetallicRoughnessTexture, resolved.MetallicRoughness},
			{m.NormalTexture, resolved.Normal},
			{m.OcclusionTexture, resolved.Occlusion},
			{m.EmissiveTexture, resolved.Emissive},
		} {
			switch {
			case s.tex == nil:
			case !found:
				shared, found = s.uv, true
			case !textureUVEqual(s.uv, shared):
				same = false
			}
		}
		if found && same {
			uv = shared
		}
	}
	if uv.UVSet != 0 && hasSurfaceExtras(m) {
		return render3d.TextureUV{}, false
	}
	return withoutUVPivot(uv), true
}

// vertexUVSet returns the UV set Renderer uploads as the vertex UVs of the parts drawing m (vertexTextureUV).
func vertexUVSet(m *Material) uint8 {
	uv, _ := vertexTextureUV(m)
	return uv.UVSet
}

// materialUVTransform returns the scale and offset, and the rotation in radians, the standard pipelines transform the vertex UVs of the parts drawing m by (vertexTextureUV).
func materialUVTransform(m *Material) (render3d.UVTransform, float32) {
	if uv, ok := vertexTextureUV(m); ok {
		return render3d.UVTransform{Scale: uv.Transform.Scale, Offset: uv.Transform.Offset}, uv.Transform.Rotation
	}
	tf := sanitizeUVTransform(m.UVTransform)
	switch {
	case isFinite32(m.UVRotation) && m.UVRotation != 0:
		return tf, m.UVRotation
	case isFinite32(m.UVTransform.Rotation):
		return tf, m.UVTransform.Rotation
	}
	return tf, 0
}

// slotTextureUVs returns the UV set and transform each map of m reads, without a Center, and the vertex UVs' own. A lobe's map reads the vertex UVs when m has no LobeUVs, and so does a missing normal map, for the height map.
func slotTextureUVs(m *Material) (uvs [slotUVCount]render3d.TextureUV, vertex render3d.TextureUV) {
	tf, rotation := materialUVTransform(m)
	vertex = render3d.TextureUV{Transform: tf, UVSet: vertexUVSet(m)}
	vertex.Transform.Rotation = rotation
	vertex = withoutUVPivot(vertex)
	core := resolveMaterialSlotUVs(m)
	uvs = [slotUVCount]render3d.TextureUV{
		slotUVBaseColor:         withoutUVPivot(core.BaseColor),
		slotUVMetallicRoughness: withoutUVPivot(core.MetallicRoughness),
		slotUVNormal:            withoutUVPivot(core.Normal),
		slotUVOcclusion:         withoutUVPivot(core.Occlusion),
		slotUVEmissive:          withoutUVPivot(core.Emissive),
	}
	if m.NormalTexture == nil {
		uvs[slotUVNormal] = vertex
	}
	for i := slotUVCoreCount; i < slotUVCount; i++ {
		uvs[i] = vertex
	}
	if m.LobeUVs != nil {
		for i, uv := range m.LobeUVs.slots() {
			if s := slotUVCoreCount + i; s < slotUVCount {
				uvs[s] = withoutUVPivot(*uv)
			}
		}
	}
	return uvs, vertex
}

// LobeTextureUVs returns the UV set and transform Renderer samples each of m's extension textures at: LobeUVs, or without them the base color texture's for every one.
func (m *Material) LobeTextureUVs() MaterialLobeUVs {
	var out MaterialLobeUVs
	uvs, vertex := slotTextureUVs(m)
	for i, uv := range out.slots() {
		if *uv = vertex; slotUVCoreCount+i < slotUVCount {
			*uv = uvs[slotUVCoreCount+i]
		}
	}
	if m.LobeUVs != nil {
		out.Anisotropy = withoutUVPivot(m.LobeUVs.Anisotropy)
	}
	return out
}

// drawsSlotUVs reports whether m has a map that reads other UVs than the vertices of its parts carry (vertexTextureUV), so its parts draw with the slot-UV variants of the standard pipelines. The surface-map pipeline, custom shaders and triplanar projection read or make the coordinates on their own, and the extended MToon shader animates one UV for all its maps.
func drawsSlotUVs(m *Material) bool {
	if hasPlainUVs(m) && m.LobeUVs == nil || m.Shader != nil || m.ShaderGraph != nil || m.Triplanar || hasSurfaceExtras(m) || drawsMToonExtended(m) {
		return false
	}
	uvs, vertex := slotTextureUVs(m)
	for i, t := range slotUVTextures(m) {
		if t != nil && !textureUVEqual(uvs[i], vertex) {
			return true
		}
	}
	return false
}

// drawsSlotUVs reports whether pr draws with the slot-UV variants. A part whose vertex UVs still hold another set than its material's does too, for the frames in which the mesh of the set is uploading (syncVertexUVSets). A lightmapped part does not: the lightmap shader reads every map at the vertex UVs.
func (pr *partRecord) drawsSlotUVs() bool {
	m := &pr.part.Material
	return pr.draw.lm == nil && (drawsSlotUVs(m) || pr.uvSet != vertexUVSet(m) && !drawsMToonExtended(m) && m.Shader == nil && m.ShaderGraph == nil)
}

// slotUVDraw is how a part draws with the slot-UV variants this frame: not at all, from the vertex UVs alone, or from them and UV set set.
type slotUVDraw struct {
	active, two bool
	set         uint8
}

// partMeshFor returns the mesh of pr that mesh slot slot was uploaded from.
func partMeshFor(pr *partRecord, slot uint32) *render3d.Mesh {
	if slot != pr.meshSlot {
		for li, ls := range pr.lodSlots {
			if ls == slot && li < len(pr.part.LODs) {
				return &pr.part.LODs[li].Mesh
			}
		}
	}
	return &pr.part.Mesh
}

// syncPartSlotUVs decides how pr draws with pd and mesh slot meshID this frame (slotUVDraw), giving pd a probe buffer with room for the rows of slot_uvs and writing them when it draws with the slot-UV variants. It runs before pd's bind groups are made.
func (r *Renderer) syncPartSlotUVs(pr *partRecord, pd *partDraw, meshID uint32, writeGPU bool) error {
	pd.slotUVs = slotUVDraw{}
	if !pr.drawsSlotUVs() {
		return nil
	}
	if err := r.ensureSlotUVProbeBuffer(pd); err != nil {
		return err
	}
	m := &pr.part.Material
	mesh := partMeshFor(pr, meshID)
	held := drawnUVSet(mesh, pr.uvSet)
	uvs, _ := slotTextureUVs(m)
	textures := slotUVTextures(m)
	pd.slotUVs.active = true
	tangents := drawnUVSet(mesh, tangentUVSet(m))
	var rows [slotUVRowsSize]byte
	for i, uv := range uvs {
		set := drawnUVSet(mesh, uv.UVSet)
		uv.UVSet = 0
		if set != held {
			uv.UVSet = 1
			if textures[i] != nil {
				pd.slotUVs.two, pd.slotUVs.set = true, uint8(set)
			}
		}
		row := uv.EncodeRows(rows[i*32:])
		if i == slotUVClearcoatNormal && set != tangents {
			mirror := math.Float32frombits(binary.LittleEndian.Uint32(row[28:]))
			binary.LittleEndian.PutUint32(row[28:], math.Float32bits(mirror+slotUVOwnFrame))
		}
	}
	if writeGPU {
		r.dev.WriteBuffer(pd.probeBuf, render3d.ProbeIBLUniformSize, rows[:])
	}
	return nil
}

// ensureSlotUVProbeBuffer replaces pd's probe buffer by one with room for the rows of slot_uvs, dropping the bind groups over the old one, unless it has it already.
func (r *Renderer) ensureSlotUVProbeBuffer(pd *partDraw) error {
	old := pd.probeBuf
	if old == nil || old.Size() >= slotUVProbeSize {
		return nil
	}
	buf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
		Label:    r.label + ".probe.slotuvs",
		Size:     slotUVProbeSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: r.opts.Retained,
	})
	if err != nil {
		return fmt.Errorf("scenemodel: slot UV uniform: %w", err)
	}
	r.residentBufferBytes += slotUVProbeSize - render3d.ProbeIBLUniformSize
	pd.probeBuf = buf
	pd.probeSeq = 0
	pd.probeWritten = false
	// An earlier view of the frame may have recorded draws with the old buffer.
	r.retireClipBuf(old)
	groups := []**gpu.BindGroup{&pd.group, &pd.transGroup}
	if pd.clip != nil {
		groups = append(groups, &pd.clip.group, &pd.clip.transGroup)
	}
	for _, g := range groups {
		r.retireClipGroup(*g)
		*g = nil
	}
	return nil
}

// probeUniformSize returns the size of pd's probe buffer that its draw groups bind.
func probeUniformSize(pd *partDraw) uint64 {
	if pd.probeBuf != nil && pd.probeBuf.Size() >= slotUVProbeSize {
		return slotUVProbeSize
	}
	return render3d.ProbeIBLUniformSize
}

// slotUVPartPipeline returns the pipeline pr draws mesh slot meshID with in place of base, one of the standard pipelines, when pd.slotUVs is active, and binds the vertex buffer of the second UV set to pass for it.
func (r *Renderer) slotUVPartPipeline(pass *gpu.RenderPass, pr *partRecord, pd *partDraw, meshID uint32, base *gpu.Pipeline) *gpu.Pipeline {
	pipe := r.slotUVPipeline(base, pd.slotUVs.two)
	if pipe == base || pipe == nil || !pd.slotUVs.two {
		return pipe
	}
	buf, err := r.slotUVBuffer(pr, meshID, pd.slotUVs.set)
	if err != nil {
		return nil
	}
	if pass != nil {
		pass.SetVertexBuffer(uint32(len(r.clip.descs[base].VertexBuffers)), buf, 0)
	}
	return pipe
}

// partMorphFor returns the morph targets of the mesh partMeshFor returns, or nil when it has none.
func partMorphFor(pr *partRecord, slot uint32) *render3d.MorphMesh {
	if slot != pr.meshSlot {
		for li, ls := range pr.lodSlots {
			if ls == slot && li < len(pr.part.LODs) {
				return pr.part.LODs[li].morph
			}
		}
	}
	if pr.morph != nil {
		return pr.morph
	}
	return pr.part.morph
}

// slotUVBuffer returns the vertex buffer of UV set set for mesh slot meshID of pr, uploading it on first use and when a morph moves the set. The mesh of the slot owns it. Every part sharing the slot has the same sets, but for lightmapped ones, which do not draw with the slot-UV variants.
func (r *Renderer) slotUVBuffer(pr *partRecord, meshID uint32, set uint8) (*gpu.Buffer, error) {
	if int(meshID) >= len(r.meshes) || r.meshes[meshID] == nil {
		return nil, fmt.Errorf("scenemodel: no mesh %d", meshID)
	}
	sm := r.meshes[meshID]
	uvs := meshUVSet(partMeshFor(pr, meshID), int(set))
	// A buffer of UVs that morph targets move is for one generation of the weights.
	var gen uint64
	mm := partMorphFor(pr, meshID)
	morphed := pr.drawable != nil && hasUVDeltas(mm, int(set)) && len(meshUVSet(&mm.Base, int(set))) == len(uvs)
	if morphed {
		gen = pr.drawable.morphGen
	}
	if sm.slotUVs != nil && sm.slotUVs.Valid() && sm.slotUVSet == set && sm.slotUVGen == gen && sm.slotUVs.Size() == uint64(8*len(uvs)) {
		return sm.slotUVs, nil
	}
	if morphed {
		if pr.morph == nil && mm == pr.part.morph {
			mm = partMorph(pr.part)
		}
		uvs = render3d.MorphTexCoords(nil, meshUVSet(&mm.Base, int(set)), int(set), mm.Targets, pr.drawable.morphWeights)
	}
	var (
		buf *gpu.Buffer
		err error
	)
	runInScopeScenemodel(r.cx, func() {
		buf, err = render3d.UploadUV2Buffer(nil, r.dev, uvs, render3d.MeshUpload{
			Label:    fmt.Sprintf("%s.mesh.%d.uvs%d", r.label, meshID, set),
			Retained: r.opts.Retained,
		})
	})
	if err != nil {
		return nil, err
	}
	if old := sm.slotUVs; old != nil {
		r.residentBufferBytes -= min(r.residentBufferBytes, old.Size())
		// The frame's recorded draws may still read it.
		r.retireClipBuf(old)
	}
	sm.slotUVs, sm.slotUVSet, sm.slotUVGen = buf, set, gen
	r.residentBufferBytes += buf.Size()
	return buf, nil
}

// releaseSlotUVBuffer closes sm's slot-UV vertex buffer.
func (r *Renderer) releaseSlotUVBuffer(sm *sharedMesh) {
	if sm.slotUVs == nil {
		return
	}
	r.residentBufferBytes -= min(r.residentBufferBytes, sm.slotUVs.Size())
	_ = sm.slotUVs.Close()
	sm.slotUVs = nil
}

// slotUVPipeKey names a slot-UV variant: the pipeline it was derived from and whether it reads a second UV set.
type slotUVPipeKey struct {
	base *gpu.Pipeline
	two  bool
}

// slotUVPipeline returns the slot-UV variant of base, with a vertex buffer for a second UV set after base's when two is set, made on first use. It returns base itself when base's shader samples nothing but the base color map, which reads the vertex UVs, and nil when the variant cannot be made.
func (r *Renderer) slotUVPipeline(base *gpu.Pipeline, two bool) *gpu.Pipeline {
	if base == nil || r.dev == nil || r.dev.IsLost() || r.closed || (r.cx != nil && r.cx.Disposed()) {
		return base
	}
	key := slotUVPipeKey{base: base, two: two}
	if p := r.clip.slotUVs[key]; p != nil && p.Valid() {
		return p
	}
	desc, ok := r.clip.descs[base]
	if !ok || desc.Fragment.Module == nil || desc.Vertex.Module != desc.Fragment.Module {
		return base
	}
	src, ok := compiledWGSLSource.Load(desc.Fragment.Module)
	if !ok {
		return base
	}
	if r.clip.slotUVs == nil {
		r.clip.slotUVs = make(map[slotUVPipeKey]*gpu.Pipeline)
	}
	vsrc, location, err := slotUVWGSL(src.(string), two)
	if err != nil {
		return nil
	}
	if vsrc == src.(string) {
		r.clip.slotUVs[key] = base
		return base
	}
	mod, err := compileCachedWGSL(vsrc)
	if err != nil {
		return nil
	}
	desc.Vertex.Module, desc.Fragment.Module = mod, mod
	desc.Label += ".slotuvs"
	if two {
		n := len(desc.VertexBuffers)
		desc.VertexBuffers = append(desc.VertexBuffers[:n:n], render3d.UV2VertexLayout(location))
	}
	var pipe *gpu.Pipeline
	runInScopeScenemodel(r.cx, func() {
		pipe, err = r.dev.CreatePipeline(nil, desc)
	})
	if err != nil || pipe == nil {
		return nil
	}
	r.clip.slotUVs[key] = pipe
	// The blend, render-state, flat-shaded and clipped variants derive from this one as they do from base.
	r.clip.recordDesc(pipe, desc)
	if _, ok := r.renderState.descs[base]; ok {
		r.renderState.record(pipe, desc)
	}
	if _, ok := r.blendDescs[base]; ok {
		r.blendDescs[pipe] = desc
	}
	return pipe
}

// pruneSlotUVs closes the slot-UV variants of base.
func (s *sceneClipState) pruneSlotUVs(base *gpu.Pipeline) {
	for _, two := range [...]bool{false, true} {
		key := slotUVPipeKey{base: base, two: two}
		if p := s.slotUVs[key]; p != nil && p != base {
			s.prune(p)
			_ = p.Close()
		}
		delete(s.slotUVs, key)
	}
}

// slotUVHelpersWGSL declares what the slot-UV variants sample with, for the rows at %[1]s: sm_slot_uv returns the coordinates of a map, sm_slot_sign the signs its transform gives the tangent frame of a map in tangent space (a negative U scale reverses the tangent, a negative V scale the bitangent), sm_slot_tangent the world tangent and handedness of the set a map reads when the mesh's are another set's, and sm_slot_shift moves the set the map of slot reads by delta in that map's coordinates, and with it every map on that set.
const slotUVHelpersWGSL = `
// The vertex's UVs in xy and the second set's in zw, untransformed.
var<private> sm_slot_uvs: vec4<f32>;

fn sm_slot_uv(slot: u32) -> vec2<f32> {
	let r0 = %[1]s[slot * 2u];
	let r1 = %[1]s[slot * 2u + 1u];
	let uv = select(sm_slot_uvs.xy, sm_slot_uvs.zw, r0.w > 0.5);
	return vec2<f32>(r0.x * uv.x + r0.y * uv.y + r0.z, r1.x * uv.x + r1.y * uv.y + r1.z);
}

fn sm_slot_sign(slot: u32) -> vec2<f32> {
	let flags = %[1]s[slot * 2u + 1u].w;
	let mirror = select(flags, flags - 4.0, flags > 3.5);
	let v = mirror > 1.5;
	let u = mirror - select(0.0, 2.0, v) > 0.5;
	return vec2<f32>(select(1.0, -1.0, u), select(1.0, -1.0, v));
}

fn sm_slot_tangent(slot: u32, tangent: vec4<f32>, world_pos: vec3<f32>, normal: vec3<f32>) -> vec4<f32> {
	let uv = select(sm_slot_uvs.xy, sm_slot_uvs.zw, %[1]s[slot * 2u].w > 0.5);
	let px = dpdx(world_pos);
	let py = dpdy(world_pos);
	let ux = dpdx(uv);
	let uy = dpdy(uv);
	let det = ux.x * uy.y - uy.x * ux.y;
	if (%[1]s[slot * 2u + 1u].w < 3.5 || det == 0.0) {
		return tangent;
	}
	let s = sign(det);
	let t = (px * uy.y - py * ux.y) * s;
	let b = (py * ux.x - px * uy.x) * s;
	let len = length(t);
	if (!(len > 0.0)) {
		return tangent;
	}
	// The bitangent points up the image, against V.
	return vec4<f32>(t / len, select(1.0, -1.0, dot(cross(normal, t), b) > 0.0));
}

fn sm_slot_shift(slot: u32, delta: vec2<f32>) {
	let r0 = %[1]s[slot * 2u];
	let r1 = %[1]s[slot * 2u + 1u];
	let det = r0.x * r1.y - r0.y * r1.x;
	if (abs(det) > 1e-12) {
		let d = vec2<f32>(r1.y * delta.x - r0.y * delta.y, r0.x * delta.y - r1.x * delta.x) / det;
		if (r0.w > 0.5) {
			sm_slot_uvs = vec4<f32>(sm_slot_uvs.xy, sm_slot_uvs.zw + d);
		} else {
			sm_slot_uvs = vec4<f32>(sm_slot_uvs.xy + d, sm_slot_uvs.zw);
		}
	}
}

`

// slotUVWGSL turns a scene shader that samples its maps at in.uv into its slot-UV variant, which takes a second UV set from the vertex attribute at the returned location when two is set. It returns src when the shader samples no map but the base color's. The flat-shaded, clipped and blend variants are made from what it returns.
func slotUVWGSL(src string, two bool) (variant string, location uint32, err error) {
	out := src
	replaceUV := func(call string, slot int) {
		for _, uv := range [...]string{"in.uv", "p_uv"} {
			out = strings.ReplaceAll(out, call+uv, fmt.Sprintf("%ssm_slot_uv(%du)", call, slot))
		}
	}
	for _, c := range [...]struct {
		call string
		slot int
	}{
		{"sample_mr(", slotUVMetallicRoughness},
		{"sample_occlusion(", slotUVOcclusion},
		{"sample_emissive(", slotUVEmissive},
		{"sample_trans(", slotUVTransmission},
		{"sample_thickness(", slotUVThickness},
		{"textureSample(rough_tex, rough_samp, ", slotUVMetallicRoughness},
		{"textureSample(occlusion_tex, occlusion_samp, ", slotUVOcclusion},
		{"textureSample(normal_tex, normal_samp, ", slotUVNormal},
	} {
		replaceUV(c.call, c.slot)
	}
	if out == src {
		return src, 0, nil
	}
	for _, call := range [...]string{"sample_base_color(", "sample_lobe_maps(", "sample_specular_layer_maps(", "sample_cc_maps("} {
		replaceUV(call, slotUVBaseColor)
	}
	// The optional parts of the shader: each old text must be there when the shader has the text that marks its part.
	for _, e := range slotUVWGSLEdits {
		if !strings.Contains(out, e.marker) {
			continue
		}
		if n := strings.Count(out, e.old); n != 1 {
			return "", 0, fmt.Errorf("scenemodel: slot-UV shader: %q occurs %d times, not once", e.old, n)
		}
		out = strings.Replace(out, e.old, e.new, 1)
	}
	for _, r := range [...][2]string{
		{"dpdx(in.uv)", fmt.Sprintf("dpdx(sm_slot_uv(%du))", slotUVNormal)},
		{"dpdy(in.uv)", fmt.Sprintf("dpdy(sm_slot_uv(%du))", slotUVNormal)},
		{"vec2<f32>(1.0 - in.uv.x, in.uv.y)", fmt.Sprintf("vec2<f32>(1.0 - sm_slot_uv(%[1]du).x, sm_slot_uv(%[1]du).y)", slotUVOcclusion)},
	} {
		out = strings.ReplaceAll(out, r[0], r[1])
	}

	rows := "probe_ibl.slot_uvs"
	decl := ""
	rowsField := fmt.Sprintf("\tslot_uvs: array<vec4<f32>, %d>,\n", 2*slotUVCount)
	if head := "struct ProbeIBLUniform {\n"; strings.Contains(out, head) {
		start := strings.Index(out, head)
		end := strings.Index(out[start:], "\n}")
		if end < 0 {
			return "", 0, fmt.Errorf("scenemodel: slot-UV shader: malformed %q", head)
		}
		at := start + end + 1
		out = out[:at] + rowsField + out[at:]
	} else {
		// The probe uniform is bound next to the draw uniform in every pass, at binding 1.
		const drawVar = " @binding(0) var<uniform> pbr_draw: "
		at := strings.Index(out, drawVar)
		group := strings.LastIndex(out[:max(at, 0)], "@group(")
		if at < 0 || group < 0 {
			return "", 0, fmt.Errorf("scenemodel: slot-UV shader: no draw uniform")
		}
		rows = "sm_slot_draw.slot_uvs"
		decl = fmt.Sprintf("struct SlotUVUniform {\n\tprobe: array<vec4<f32>, %d>,\n%s}\n%s @binding(1) var<uniform> sm_slot_draw: SlotUVUniform;\n", render3d.ProbeIBLUniformSize/16, rowsField, out[group:at])
	}
	head := "struct PBRDrawUniform {"
	if strings.Contains(out, "struct TransPBRDrawUniform {") {
		head = "struct TransPBRDrawUniform {"
	}
	second := "in.uv"
	if two {
		if out, location, err = addWGSLStructLocation(out, "VertexIn", "slot_uv", "vec2<f32>"); err != nil {
			return "", 0, err
		}
		second = "in.slot_uv"
	}
	if out, _, err = addWGSLStructLocation(out, "VertexOut", "slot_uvs", "vec4<f32>"); err != nil {
		return "", 0, err
	}
	const (
		vertexUV = "\tout.uv = sm_transform_uv(in.uv, pbr_draw.uv_transform, pbr_draw.emissive.w);\n"
		fragment = "@fragment\nfn fs_main("
	)
	for _, s := range [...]string{head, vertexUV, fragment} {
		if n := strings.Count(out, s); n != 1 {
			return "", 0, fmt.Errorf("scenemodel: slot-UV shader: %q occurs %d times, not once", s, n)
		}
	}
	out = strings.Replace(out, head, decl+fmt.Sprintf(slotUVHelpersWGSL, rows)+head, 1)
	out = strings.Replace(out, vertexUV, vertexUV+"\tout.slot_uvs = vec4<f32>(in.uv, "+second+");\n", 1)
	body := strings.Index(out, fragment)
	open := strings.Index(out[body:], "{\n")
	if open < 0 {
		return "", 0, fmt.Errorf("scenemodel: slot-UV shader: malformed fs_main")
	}
	at := body + open + 2
	return out[:at] + "\tsm_slot_uvs = in.slot_uvs;\n" + out[at:], location, nil
}

// slotUVWGSLEdits are the changes the slot-UV variant makes to the parts of a scene shader that only some have, each named by a text of that part.
var slotUVWGSLEdits = []struct{ marker, old, new string }{
	// The transforms' signs differ between maps, so the vertex stage leaves the tangent as the mesh has it and each map in tangent space takes its own.
	{
		"\tout.world_tangent = ",
		"\tout.world_tangent = vec4<f32>((pbr_draw.model * vec4<f32>(in.tangent.xyz * u_sign, 0.0)).xyz, in.tangent.w * u_sign * v_sign * det_sign);\n",
		"\tout.world_tangent = vec4<f32>((pbr_draw.model * vec4<f32>(in.tangent.xyz, 0.0)).xyz, in.tangent.w * det_sign);\n",
	},
	{
		"let tn = ",
		"\t\t\tlet tn = vec3<f32>((normal_texel.xy * 2.0 - 1.0) * normal_map.params.x, normal_texel.z * 2.0 - 1.0);\n",
		fmt.Sprintf("\t\t\tlet tn = vec3<f32>((normal_texel.xy * 2.0 - 1.0) * normal_map.params.x * sm_slot_sign(%du), normal_texel.z * 2.0 - 1.0);\n", slotUVNormal),
	},
	{
		"let cc_tn = ",
		"\t\t\tlet cc_tn = vec3<f32>((cc_maps.normal.xy * 2.0 - 1.0) * cc_params.params.z, cc_maps.normal.z * 2.0 - 1.0);\n",
		fmt.Sprintf("\t\t\tlet cc_tn = vec3<f32>((cc_maps.normal.xy * 2.0 - 1.0) * cc_params.params.z * sm_slot_sign(%du), cc_maps.normal.z * 2.0 - 1.0);\n", slotUVClearcoatNormal),
	},
	{
		"let cc_tn = ",
		"\tlet cc_maps = sample_cc_maps(sm_slot_uv(0u), in.local_pos, in.local_normal);\n",
		fmt.Sprintf("\tlet cc_maps = sample_cc_maps(sm_slot_uv(0u), in.local_pos, in.local_normal);\n\tlet cc_tangent = sm_slot_tangent(%du, in.world_tangent, in.world_pos, in.world_normal);\n", slotUVClearcoatNormal),
	},
	{
		"let cc_tn = ",
		"\t\tvar cc_t = in.world_tangent.xyz - cc_n0 * dot(cc_n0, in.world_tangent.xyz);\n",
		"\t\tvar cc_t = cc_tangent.xyz - cc_n0 * dot(cc_n0, cc_tangent.xyz);\n",
	},
	{
		"let cc_tn = ",
		"\t\t\tvar cc_b = cross(cc_n0, cc_t) * select(1.0, -1.0, in.world_tangent.w < 0.0);\n",
		"\t\t\tvar cc_b = cross(cc_n0, cc_t) * select(1.0, -1.0, cc_tangent.w < 0.0);\n",
	},
	// The height map shifts the maps on the UV set it reads; how far the other set moves along the surface is not known in the fragment.
	{"p_uv = parallax_occlusion_uv(", "\tvar p_uv = in.uv;\n", ""},
	{
		"p_uv = parallax_occlusion_uv(",
		"\t\t\tp_uv = parallax_occlusion_uv(in.uv, vec3<f32>(dot(pv, ptn), dot(pv, pbv), dot(pv, pn)), normal_map.params.y, normal_map.params.z, normal_map.params.w);\n",
		fmt.Sprintf(`			let h_uv = sm_slot_uv(%[1]du);
			let h_sign = sm_slot_sign(%[1]du);
			sm_slot_shift(%[1]du, parallax_occlusion_uv(h_uv, vec3<f32>(dot(pv, ptn) * h_sign.x, dot(pv, pbv) * h_sign.y, dot(pv, pn)), normal_map.params.y, normal_map.params.z, normal_map.params.w) - h_uv);
`, slotUVNormal),
	},
	// Maps packed into one layer are read once for each.
	{
		"fn sample_lobe_maps(",
		"\treturn SceneLobeMaps(sample_lobe_layer(l.y, uv, local_pos, local_normal), sample_lobe_layer(l.z, uv, local_pos, local_normal), sample_lobe_layer(l.w, uv, local_pos, local_normal).a, tint);\n",
		fmt.Sprintf(`	let sheen = vec4<f32>(sample_lobe_layer(l.y, sm_slot_uv(%du), local_pos, local_normal).rgb, sample_lobe_layer(l.y, sm_slot_uv(%du), local_pos, local_normal).a);
	let subsurface = vec4<f32>(sample_lobe_layer(l.z, sm_slot_uv(%du), local_pos, local_normal).rgb, sample_lobe_layer(l.z, sm_slot_uv(%du), local_pos, local_normal).a);
	return SceneLobeMaps(sheen, subsurface, sample_lobe_layer(l.w, sm_slot_uv(%du), local_pos, local_normal).a, tint);
`, slotUVSheenColor, slotUVSheenRoughness, slotUVSubsurfaceColor, slotUVSubsurface, slotUVThickness),
	},
	{
		"fn sample_specular_layer_maps(",
		"\treturn SceneSpecularLayerMaps(sample_lobe_layer(l.y, uv, local_pos, local_normal), sample_lobe_layer(l.z, uv, local_pos, local_normal).a, sample_lobe_layer(l.w, uv, local_pos, local_normal).a);\n",
		fmt.Sprintf(`	let specular = vec4<f32>(sample_lobe_layer(l.y, sm_slot_uv(%du), local_pos, local_normal).rgb, sample_lobe_layer(l.y, sm_slot_uv(%du), local_pos, local_normal).a);
	return SceneSpecularLayerMaps(specular, sample_lobe_layer(l.z, sm_slot_uv(%du), local_pos, local_normal).a, sample_lobe_layer(l.w, sm_slot_uv(%du), local_pos, local_normal).a);
`, slotUVSpecularColor, slotUVSpecular, slotUVIridescence, slotUVIridescenceThickness),
	},
	{
		"fn sample_cc_maps(",
		"\t\tsample_cc_layer(cc_params.params.x, uv, local_pos, local_normal),\n\t\tsample_cc_layer(cc_params.params.y, uv, local_pos, local_normal),\n",
		fmt.Sprintf(`		vec4<f32>(sample_cc_layer(cc_params.params.x, sm_slot_uv(%du), local_pos, local_normal).r, sample_cc_layer(cc_params.params.x, sm_slot_uv(%du), local_pos, local_normal).g, 1.0, 1.0),
		sample_cc_layer(cc_params.params.y, sm_slot_uv(%du), local_pos, local_normal),
`, slotUVClearcoat, slotUVClearcoatRoughness, slotUVClearcoatNormal),
	},
}

// addWGSLStructLocation adds field of WGSL type typ to struct name of src, at the location after the highest one the struct has, which it returns.
func addWGSLStructLocation(src, name, field, typ string) (string, uint32, error) {
	head := "struct " + name + " {\n"
	start := strings.Index(src, head)
	if start < 0 {
		return "", 0, fmt.Errorf("scenemodel: shader has no struct %s", name)
	}
	size := strings.Index(src[start:], "\n}")
	if size < 0 {
		return "", 0, fmt.Errorf("scenemodel: shader's struct %s is not closed", name)
	}
	end := start + size
	var location uint32
	for line := range strings.Lines(src[start:end]) {
		var n uint32
		if _, err := fmt.Sscanf(strings.TrimSpace(line), "@location(%d)", &n); err == nil {
			location = max(location, n+1)
		}
	}
	return src[:end] + fmt.Sprintf("\n\t@location(%d) %s: %s,", location, field, typ) + src[end:], location, nil
}

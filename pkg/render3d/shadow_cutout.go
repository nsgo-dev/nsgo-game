package render3d

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ShadowCutout is the alpha of an alpha-masked or alpha-hashed shadow caster, so a shadow map leaves out the fragments the main pass discards (#3800). The caster's alpha is Alpha times the alpha of Texture, sampled at the mesh UVs (or by box projection when Triplanar is set) through UVTransform, times the vertex color alpha of a [*GPUColoredMesh].
type ShadowCutout struct {
	// Texture is the base color texture whose alpha the caster's alpha is multiplied by; nil reads alpha 1.
	Texture *GPUTexture
	// Sampler samples Texture; nil samples it with nearest filtering and repeating coordinates.
	Sampler *GPUSampler
	// Alpha is the base color factor's alpha, clamped to [0, 1].
	Alpha float32
	// Cutoff leaves out fragments whose alpha is below it, as [AlphaMask] does; zero keeps every fragment.
	Cutoff float32
	// Hash leaves out fragments whose alpha is at or below the main pass's alpha-hash threshold, evaluated at the shadow map texel so the pattern stays fixed to the light.
	Hash bool
	// UVTransform scales, turns and offsets the texture coordinates; a zero Scale is the identity. Triplanar projection leaves out its Rotation and Center.
	UVTransform UVTransform
	// Triplanar samples Texture by object-space box projection of the vertex positions and normals through UVTransform instead of at the mesh UVs.
	Triplanar bool
	// ClipPlanes optionally clips shadow caster fragments in world space when non-nil with ClipShadows == true and at least one valid plane. Held as a pointer so ShadowCutout stays comparable.
	ClipPlanes *ClipPlanes
	// SecondaryClipPlanes optionally supplies a second independent set of world-space clipping planes (for example, per-material local planes paired with global scene planes). When non-nil with ClipShadows == true and active, fragments clipped by either ClipPlanes or SecondaryClipPlanes are discarded.
	SecondaryClipPlanes *ClipPlanes
}

// ShadowCutoutMesh is a mesh a shadow map draws as a [ShadowCutout] caster: a [*GPUMesh], a [*GPUColoredMesh] whose vertex color alpha multiplies the caster's alpha, or a [*SkinnedShadowCutoutMesh] the GPU skins.
type ShadowCutoutMesh interface {
	Valid() bool
	Draw(pass *gpu.RenderPass)
	shadowCutoutColored() bool
	// shadowCutoutBones returns the bone texture the mesh is skinned with, or nil for a mesh drawn as it is.
	shadowCutoutBones() *GPUBoneTexture
}

func (g *GPUMesh) shadowCutoutColored() bool        { return false }
func (g *GPUColoredMesh) shadowCutoutColored() bool { return true }

func (g *GPUMesh) shadowCutoutBones() *GPUBoneTexture        { return nil }
func (g *GPUColoredMesh) shadowCutoutBones() *GPUBoneTexture { return nil }

// SkinnedShadowCutoutMesh is a [ShadowCutoutMesh] that Bones poses in the vertex stage.
type SkinnedShadowCutoutMesh struct {
	Mesh  *GPUFullSkinnedMesh
	Bones *GPUBoneTexture
	// Colored multiplies the caster's alpha by Mesh's vertex color alpha, as a [*GPUColoredMesh] does.
	Colored bool
}

// Valid reports whether m has a mesh and a bone texture to draw with.
func (m *SkinnedShadowCutoutMesh) Valid() bool {
	return m != nil && m.Mesh.Valid() && m.Bones.Valid()
}

// Draw binds m's vertices and draws them; the shadow map has bound the bones.
func (m *SkinnedShadowCutoutMesh) Draw(pass *gpu.RenderPass) {
	if m.Valid() {
		m.Mesh.Draw(pass)
	}
}

func (m *SkinnedShadowCutoutMesh) shadowCutoutColored() bool          { return m.Colored }
func (m *SkinnedShadowCutoutMesh) shadowCutoutBones() *GPUBoneTexture { return m.Bones }

// shadowCutoutVertex indexes a cutout caster's pipelines by the vertices it reads: bit 0 is set for vertex colors and bit 1 for a skinned mesh.
type shadowCutoutVertex int

const (
	shadowCutoutVertexColored shadowCutoutVertex = 1
	shadowCutoutVertexSkinned shadowCutoutVertex = 2
	shadowCutoutVertexCount                      = 4
)

func shadowCutoutVertexOf(mesh ShadowCutoutMesh) shadowCutoutVertex {
	var v shadowCutoutVertex
	if mesh.shadowCutoutColored() {
		v |= shadowCutoutVertexColored
	}
	if mesh.shadowCutoutBones() != nil {
		v |= shadowCutoutVertexSkinned
	}
	return v
}

// stage returns v's vertex entry point and layout, and the shader holding it, of the cutout casters whose unskinned shader is shader and whose textures and bones are at @group(texGroup).
func (v shadowCutoutVertex) stage(shader string, texGroup int) (src, entry string, layout gpu.VertexBufferLayout, label string, err error) {
	src, entry, layout = shader, "vs_shadow_cutout", MeshVertexLayout()
	if v&shadowCutoutVertexColored != 0 {
		entry, layout, label = "vs_shadow_cutout_colored", ColoredVertexLayout(), " colored"
	}
	if v&shadowCutoutVertexSkinned != 0 {
		layout = FullSkinnedVertexLayout()
		label += " skinned"
		src, err = SkinVertexStageWGSL(shader, entry, BoneTextureWGSLAt(uint32(texGroup), 2, 3), false)
	}
	return src, entry, layout, label, err
}

// shadowCutoutDataSize is the byte size of the cutout block that follows a caster's matrices in its uniform slot: params (alpha, cutoff, triplanar or UV rotation, hash) and the UV scale and offset. Params.z is 1 for triplanar projection, and otherwise the UV rotation less whole turns, so that it is never positive.
const shadowCutoutDataSize = 32

// encodeShadowCutout writes c's params and UV transform into dst[:shadowCutoutDataSize], with every value made safe for the shader: a NaN alpha becomes 1, a NaN cutoff 0.5 and an infinite one 2 (discarding every fragment), and non-finite UV scale components 1 and offset and rotation ones 0.
func encodeShadowCutout(dst []byte, c ShadowCutout) {
	alpha := c.Alpha
	if alpha != alpha {
		alpha = 1
	}
	cutoff := c.Cutoff
	switch {
	case cutoff != cutoff:
		cutoff = 0.5
	case cutoff <= 0:
		cutoff = 0
	case math.IsInf(float64(cutoff), 1):
		cutoff = 2
	}
	uvt := c.UVTransform.withoutCenter()
	var mapping, hash float32
	if c.Triplanar {
		uvt = c.UVTransform.Sanitized().Normalized()
		mapping = 1
	} else if mapping = float32(math.Mod(float64(uvt.Rotation), 2*math.Pi)); mapping > 0 {
		mapping -= 2 * math.Pi
	}
	if c.Hash {
		hash = 1
	}
	putVec4(dst[0:16], math3d.Vec4{X: clamp01f(alpha), Y: cutoff, Z: mapping, W: hash})
	putVec4(dst[16:32], math3d.Vec4{X: uvt.Scale[0], Y: uvt.Scale[1], Z: uvt.Offset[0], W: uvt.Offset[1]})
}

// shadowCutoutUVWGSL declares shadow_cutout_uv, which takes a vertex's UVs through the transform encodeShadowCutout writes, scaling before turning as KHR_texture_transform does.
const shadowCutoutUVWGSL = `fn shadow_cutout_uv(uv: vec2<f32>, params: vec4<f32>, uv_transform: vec4<f32>) -> vec2<f32> {
	let s = uv * uv_transform.xy;
	if (params.z < 0.0) {
		let c = cos(params.z);
		let sn = sin(params.z);
		return vec2<f32>(c * s.x + sn * s.y, -sn * s.x + c * s.y) + uv_transform.zw;
	}
	return s + uv_transform.zw;
}

`

// shadowCutoutCommonWGSL declares the cutout vertex inputs and output and shadow_cutout_vertex, which each shadow map's cutout vertex entries vs_shadow_cutout and vs_shadow_cutout_colored return through.
const shadowCutoutCommonWGSL = shadowCutoutUVWGSL + `struct ShadowCutoutVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct ShadowCutoutColoredVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) color: vec4<f32>,
}

struct ShadowCutoutVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
	@location(1) local_pos: vec3<f32>,
	@location(2) local_normal: vec3<f32>,
	@location(3) params: vec4<f32>,
	@location(4) uv_transform: vec4<f32>,
}

fn shadow_cutout_vertex(clip: vec4<f32>, world_pos: vec3<f32>, pos: vec3<f32>, normal: vec3<f32>, uv: vec2<f32>, color_alpha: f32, params: vec4<f32>, uv_transform: vec4<f32>) -> ShadowCutoutVertexOut {
	var out: ShadowCutoutVertexOut;
	out.clip = clip;
	out.uv = shadow_cutout_uv(uv, params, uv_transform);
	out.local_pos = pos;
	out.local_normal = normal;
	out.params = vec4<f32>(params.x * color_alpha, params.y, params.z, params.w);
	out.uv_transform = uv_transform;
	return out;
}
`

// shadowCutoutFragmentWGSL is the cutout fragment entry fs_shadow_cutout with its texture and sampler at @group(%d). It discards as the main pass does: below the cutoff, and at or below the alpha-hash threshold of the shadow map texel. It samples mip level 0 because the projection branch is not uniform control flow.
const shadowCutoutFragmentWGSL = `
@group(%[1]d) @binding(0) var shadow_cutout_tex: texture_2d<f32>;
@group(%[1]d) @binding(1) var shadow_cutout_samp: sampler;

fn shadow_cutout_hash(frag_xy: vec2<f32>) -> f32 {
	let p = floor(frag_xy);
	return fract(52.9829189 * fract(dot(p, vec2<f32>(0.06711056, 0.00583715))));
}

fn shadow_cutout_triplanar_weights(local_n: vec3<f32>) -> vec3<f32> {
	var n = vec3<f32>(0.0, 1.0, 0.0);
	let len2 = dot(local_n, local_n);
	if (len2 > 1e-12 && len2 < 1e30) {
		n = local_n / sqrt(len2);
	}
	let an = max(abs(n), vec3<f32>(0.0001, 0.0001, 0.0001));
	let pw = pow(an, vec3<f32>(4.0, 4.0, 4.0));
	let sum = max(pw.x + pw.y + pw.z, 1e-6);
	return pw / sum;
}

@fragment
fn fs_shadow_cutout(in: ShadowCutoutVertexOut) {
	var texel: vec4<f32>;
	if (in.params.z > 0.5) {
		let tw = shadow_cutout_triplanar_weights(in.local_normal);
		let scale = in.uv_transform.xy;
		let offset = in.uv_transform.zw;
		let uv_x = vec2<f32>(in.local_pos.z, -in.local_pos.y) * scale + offset;
		let uv_y = vec2<f32>(in.local_pos.x, in.local_pos.z) * scale + offset;
		let uv_z = vec2<f32>(in.local_pos.x, -in.local_pos.y) * scale + offset;
		texel = textureSampleLevel(shadow_cutout_tex, shadow_cutout_samp, uv_x, 0.0) * tw.x
			+ textureSampleLevel(shadow_cutout_tex, shadow_cutout_samp, uv_y, 0.0) * tw.y
			+ textureSampleLevel(shadow_cutout_tex, shadow_cutout_samp, uv_z, 0.0) * tw.z;
	} else {
		texel = textureSampleLevel(shadow_cutout_tex, shadow_cutout_samp, in.uv, 0.0);
	}
	let alpha = in.params.x * texel.a;
	if (in.params.y > 0.0 && alpha < in.params.y) {
		discard;
	}
	if (in.params.w > 0.5 && alpha <= shadow_cutout_hash(in.clip.xy)) {
		discard;
	}
}
`

// shadowCutoutWGSL assembles a cutout caster shader from a shadow map's caster declarations and vertex entries (casterWGSL) and the texture group index texGroup.
func shadowCutoutWGSL(casterWGSL string, texGroup int) string {
	return shadowCutoutCommonWGSL + casterWGSL + fmt.Sprintf(shadowCutoutFragmentWGSL, texGroup)
}

// shadowCutoutPipe indexes a cutout caster's pipeline variants: the map's own face culling, no culling for [ShadowDoubleSided], and clockwise front faces for a mirrored caster.
const (
	shadowCutoutPipeCull = iota
	shadowCutoutPipeDoubleSided
	shadowCutoutPipeMirrored
	shadowCutoutPipeCount
)

type shadowCutoutTexKey struct {
	tex  *gpu.Texture
	samp *gpu.Sampler
	// boneBuf and boneTex are a skinned caster's bone bindings, nil for the others.
	boneBuf *gpu.Buffer
	boneTex *gpu.Texture
}

// shadowCutoutCasters draws a shadow map's [ShadowCutout] casters with a depth pipeline that has a fragment stage. Its layouts, caster bind group, pipelines, texture bind groups and fallback texture are created on the first cutout caster, so a map that draws only opaque casters keeps its vertex-only pipeline and owns none of them.
type shadowCutoutCasters struct {
	cx         *core.Scope
	label      string
	shader     string
	casterBuf  *gpu.Buffer
	casterSize uint64
	// pre are the bind group layouts the map binds before the caster group, such as the cascade group of a [CascadedShadowMap].
	pre []*gpu.BindGroupLayout
	// base is the map's own depth pipeline: its primitive, depth and retention settings carry over.
	base gpu.PipelineDesc

	ready        bool
	casterLayout *gpu.BindGroupLayout
	casterGroup  *gpu.BindGroup
	texLayout    *gpu.BindGroupLayout
	// skinTexLayout is texLayout followed by the bone bindings of a skinned caster, which share its group because the maps already use all four; created with the first skinned caster.
	skinTexLayout *gpu.BindGroupLayout
	pipes         [shadowCutoutVertexCount][shadowCutoutPipeCount]*gpu.Pipeline
	groups        map[shadowCutoutTexKey]*gpu.BindGroup
	white         *GPUTexture
	whiteSampler  *GPUSampler
	clip          shadowClipState
}

func newShadowCutoutCasters(cx *core.Scope, label, casterWGSL string, casterBuf *gpu.Buffer, casterSize uint64, base gpu.PipelineDesc, pre ...*gpu.BindGroupLayout) *shadowCutoutCasters {
	texGroup := len(pre) + 1
	return &shadowCutoutCasters{
		cx:         cx,
		label:      label + " cutout",
		shader:     shadowCutoutWGSL(casterWGSL, texGroup),
		casterBuf:  casterBuf,
		casterSize: casterSize,
		pre:        pre,
		base:       base,
		clip:       shadowClipState{shader: shadowCutoutClippedWGSL(casterWGSL, texGroup)},
	}
}

// prepare creates the caster and texture layouts and the caster bind group on first use.
func (c *shadowCutoutCasters) prepare(dev *gpu.Device) bool {
	if c.ready {
		return c.casterGroup.Valid()
	}
	var err error
	defer func() {
		if !c.ready {
			_ = c.close()
		}
	}()
	if c.casterLayout, err = dev.CreateBindGroupLayoutDesc(c.cx, gpu.BindGroupLayoutDesc{
		Label: c.label + " caster layout",
		Entries: []gpu.BindGroupLayoutEntry{{
			Binding:          0,
			Visibility:       gpu.StageVertex,
			Type:             gpu.BindingUniform,
			HasDynamicOffset: true,
		}},
	}); err != nil {
		return false
	}
	if c.casterGroup, err = dev.CreateBindGroupDesc(c.cx, gpu.BindGroupDesc{
		Label:   c.label + " caster group",
		Layout:  c.casterLayout,
		Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: c.casterBuf, Size: c.casterSize}},
	}); err != nil {
		return false
	}
	if c.texLayout, err = dev.CreateBindGroupLayoutDesc(c.cx, gpu.BindGroupLayoutDesc{
		Label: c.label + " texture layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	}); err != nil {
		return false
	}
	c.ready = true
	return true
}

// textureLayout returns the layout of the texture group of casters drawn with v, creating a skinned caster's on first use, or nil when it cannot be created.
func (c *shadowCutoutCasters) textureLayout(dev *gpu.Device, v shadowCutoutVertex) *gpu.BindGroupLayout {
	if v&shadowCutoutVertexSkinned == 0 {
		return c.texLayout
	}
	if c.skinTexLayout == nil {
		l, err := dev.CreateBindGroupLayoutDesc(c.cx, gpu.BindGroupLayoutDesc{
			Label: c.label + " skinned texture layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 2, Visibility: gpu.StageVertex, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 3, Visibility: gpu.StageVertex, Type: gpu.BindingTexture},
			},
		})
		if err != nil {
			return nil
		}
		c.skinTexLayout = l
	}
	return c.skinTexLayout
}

// pipeline returns the cutout pipeline for a caster drawn with the vertices of v, mode and winding mirrored, creating it on first use, or nil when it cannot be created.
func (c *shadowCutoutCasters) pipeline(dev *gpu.Device, v shadowCutoutVertex, mode ShadowMode, mirrored bool) *gpu.Pipeline {
	variant := shadowCutoutPipeCull
	if c.base.Primitive.CullMode != gpu.CullNone {
		if mode.DoubleSided() {
			variant = shadowCutoutPipeDoubleSided
		} else if mirrored {
			variant = shadowCutoutPipeMirrored
		}
	}
	if p := c.pipes[v][variant]; p != nil {
		return p
	}
	texLayout := c.textureLayout(dev, v)
	if texLayout == nil {
		return nil
	}
	src, vertexEntry, layout, suffix, err := v.stage(c.shader, len(c.pre)+1)
	if err != nil {
		return nil
	}
	mod, err := compileCachedWGSL(src)
	if err != nil {
		return nil
	}
	desc := c.base
	desc.Label = c.label + " pipeline" + suffix
	desc.Vertex = gpu.ShaderStage{Module: mod, EntryPoint: vertexEntry}
	desc.Fragment = gpu.ShaderStage{Module: mod, EntryPoint: "fs_shadow_cutout"}
	desc.VertexBuffers = []gpu.VertexBufferLayout{layout}
	desc.Layouts = append(append([]*gpu.BindGroupLayout(nil), c.pre...), c.casterLayout, texLayout)
	switch variant {
	case shadowCutoutPipeDoubleSided:
		desc.Label += " double-sided"
		desc.Primitive.CullMode = gpu.CullNone
	case shadowCutoutPipeMirrored:
		desc.Label += " mirrored"
		desc.Primitive.FrontFace = gpu.FrontCW
	}
	p, err := dev.CreatePipeline(c.cx, desc)
	if err != nil {
		return nil
	}
	c.pipes[v][variant] = p
	return p
}

// textureGroup returns the bind group of cut's texture and sampler, with the bones of a skinned caster when bones is not nil, creating it on first use, or nil when they are closed or cannot be bound. Creating a group drops those whose texture or sampler has since been closed.
func (c *shadowCutoutCasters) textureGroup(dev *gpu.Device, cut ShadowCutout, bones *GPUBoneTexture) *gpu.BindGroup {
	tex, samp := cut.Texture, cut.Sampler
	if tex == nil {
		if c.white == nil {
			white, err := UploadTexturePixels(c.cx, dev, PixelBuffer{Width: 1, Height: 1, Format: gpu.FormatRGBA8Unorm, Pixels: []byte{255, 255, 255, 255}}, TextureUpload{Label: c.label + " white", Retained: c.base.Retained})
			if err != nil {
				return nil
			}
			c.white = white
		}
		tex = c.white
	}
	if samp == nil {
		if c.whiteSampler == nil {
			opts := SamplerNearestRepeat()
			opts.Label = c.label + " sampler"
			opts.Retained = c.base.Retained
			s, err := NewGPUSampler(c.cx, dev, opts)
			if err != nil {
				return nil
			}
			c.whiteSampler = s
		}
		samp = c.whiteSampler
	}
	if !tex.Valid() || !samp.Valid() {
		return nil
	}
	key := shadowCutoutTexKey{tex: tex.Texture(), samp: samp.Sampler()}
	layout := c.texLayout
	if bones != nil {
		key.boneBuf, key.boneTex = bones.UniformBuffer(), bones.Texture()
		if layout = c.textureLayout(dev, shadowCutoutVertexSkinned); layout == nil {
			return nil
		}
	}
	if g := c.groups[key]; g.Valid() {
		return g
	}
	for k, g := range c.groups {
		if !k.tex.Valid() || !k.samp.Valid() || !g.Valid() || (k.boneTex != nil && (!k.boneTex.Valid() || !k.boneBuf.Valid())) {
			_ = g.Close()
			delete(c.groups, k)
		}
	}
	entries := []gpu.BindGroupEntry{
		{Binding: 0, Texture: key.tex},
		{Binding: 1, Sampler: key.samp},
	}
	if bones != nil {
		entries = append(entries, gpu.BindGroupEntry{Binding: 2, Buffer: key.boneBuf, Size: BoneTextureUniformSize}, gpu.BindGroupEntry{Binding: 3, Texture: key.boneTex})
	}
	g, err := dev.CreateBindGroupDesc(c.cx, gpu.BindGroupDesc{Label: c.label + " texture group", Layout: layout, Entries: entries})
	if err != nil {
		return nil
	}
	if c.groups == nil {
		c.groups = make(map[shadowCutoutTexKey]*gpu.BindGroup)
	}
	c.groups[key] = g
	return g
}

// bind sets the cutout pipeline for mesh, mode and mirrored (updating *cur, the pipeline the pass last had set), the caster group at casterOffset and cut's texture group, and reports false, having set nothing, when any of them cannot be created.
func (c *shadowCutoutCasters) bind(dev *gpu.Device, pass *gpu.RenderPass, cur **gpu.Pipeline, mesh ShadowCutoutMesh, cut ShadowCutout, mode ShadowMode, mirrored bool, casterOffset uint32) bool {
	if !c.prepare(dev) {
		return false
	}
	bones, vertex := mesh.shadowCutoutBones(), shadowCutoutVertexOf(mesh)
	texGroup := c.textureGroup(dev, cut, bones)
	if texGroup == nil {
		return false
	}
	slot := uint32(len(c.pre))
	if shadowCutoutHasActiveClip(cut) {
		clipOff, ok := c.clip.slotOffset(c.cx, dev, c.label, c.base.Retained, cut)
		if !ok {
			return false
		}
		pipe := c.clip.pipeline(c.cx, dev, c.label, c.base, c.pre, c.casterLayout, c.textureLayout(dev, vertex), vertex, mode, mirrored)
		if pipe == nil {
			return false
		}
		if pipe != *cur {
			pass.SetPipeline(pipe)
			*cur = pipe
		}
		pass.SetBindGroup(slot, c.casterGroup, casterOffset)
		bindShadowCutoutTextures(pass, slot+1, texGroup, bones)
		pass.SetBindGroup(slot+2, c.clip.group, clipOff)
		return true
	}
	pipe := c.pipeline(dev, vertex, mode, mirrored)
	if pipe == nil {
		return false
	}
	if pipe != *cur {
		pass.SetPipeline(pipe)
		*cur = pipe
	}
	pass.SetBindGroup(slot, c.casterGroup, casterOffset)
	bindShadowCutoutTextures(pass, slot+1, texGroup, bones)
	return true
}

// bindShadowCutoutTextures sets the group textureGroup returned for bones at slot.
func bindShadowCutoutTextures(pass *gpu.RenderPass, slot uint32, group *gpu.BindGroup, bones *GPUBoneTexture) {
	if bones == nil {
		pass.SetBindGroup(slot, group)
		return
	}
	bones.MarkBound()
	pass.SetBindGroup(slot, group, bones.DynamicOffset())
}

func (c *shadowCutoutCasters) resetClipSlots() {
	if c == nil {
		return
	}
	c.clip.resetSlots()
}

// pipelineCount returns how many cutout pipelines have been created.
func (c *shadowCutoutCasters) pipelineCount() int {
	if c == nil {
		return 0
	}
	n := c.clip.pipelineCount()
	for _, row := range c.pipes {
		for _, p := range row {
			if p != nil {
				n++
			}
		}
	}
	return n
}

func (c *shadowCutoutCasters) close() error {
	if c == nil {
		return nil
	}
	var err error
	err = errors.Join(err, c.clip.close())
	for k, g := range c.groups {
		err = errors.Join(err, g.Close())
		delete(c.groups, k)
	}
	for i := range c.pipes {
		for j, p := range c.pipes[i] {
			if p != nil {
				err = errors.Join(err, p.Close())
				c.pipes[i][j] = nil
			}
		}
	}
	if c.casterGroup != nil {
		err = errors.Join(err, c.casterGroup.Close())
	}
	if c.casterLayout != nil {
		err = errors.Join(err, c.casterLayout.Close())
	}
	if c.texLayout != nil {
		err = errors.Join(err, c.texLayout.Close())
	}
	if c.skinTexLayout != nil {
		err = errors.Join(err, c.skinTexLayout.Close())
	}
	if c.white != nil {
		err = errors.Join(err, c.white.Close())
	}
	if c.whiteSampler != nil {
		err = errors.Join(err, c.whiteSampler.Close())
	}
	c.casterGroup, c.casterLayout, c.texLayout, c.skinTexLayout, c.white, c.whiteSampler = nil, nil, nil, nil, nil, nil
	c.ready = false
	return err
}

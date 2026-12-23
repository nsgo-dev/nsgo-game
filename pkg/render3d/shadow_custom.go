package render3d

import (
	"errors"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// DefaultShadowEntry is the @vertex entry point a ShaderWGSL [CustomMaterial] whose [CustomShaderDesc].ShadowEntry is empty uses as its shadow entry when the source defines it (#4247).
const DefaultShadowEntry = "vs_shadow"

// customVertexBuffers returns the vertex buffer layouts of a custom material that declares inputs: [MeshVertexLayout] at slot 0 and, when inputs is not empty, [VertexInputLayout] at [VertexInputSlot].
func customVertexBuffers(inputs []VertexInput) []gpu.VertexBufferLayout {
	if len(inputs) == 0 {
		return []gpu.VertexBufferLayout{MeshVertexLayout()}
	}
	return []gpu.VertexBufferLayout{MeshVertexLayout(), VertexInputLayout(inputs)}
}

// CustomCaster is one mesh a shadow map's DrawCustomCaster, such as [DirectionalShadowMap.DrawCustomCaster], draws through its material's shadow entry ([CustomShaderDesc].ShadowEntry).
type CustomCaster struct {
	// Material draws Mesh through its shadow entry; it must have one ([CustomMaterial.ShadowEntry]).
	Material *CustomMaterial
	// Instance, when set, is an instance of Material whose @group(1) parameters the shadow entry reads instead of Material's, as [CustomMaterialInstance.Draw] does in the main pass.
	Instance *CustomMaterialInstance
	Mesh     *GPUMesh
	// Inputs holds Material's vertex inputs for Mesh, as for [CustomMaterial.DrawWithInputs]; it is nil for a material without vertex inputs.
	Inputs *GPUVertexInputs
	// Frame supplies the frame block at @group(0) binding [FrameBinding] to a material created with [CustomShaderDesc].Frame, which needs it; it is ignored for other materials.
	Frame *FrameBuffer
}

// valid reports whether c has what a custom caster draw needs: a material with a shadow entry, a valid mesh, inputs matching the material's vertex inputs, an instance of the material when one is set, and a frame buffer when the material reads one.
func (c CustomCaster) valid() bool {
	m := c.Material
	if !m.Valid() || m.shadowEntry == "" || !c.Mesh.Valid() || !m.inputsMatch(c.Mesh, c.Inputs) {
		return false
	}
	if c.Instance != nil && (c.Instance.mat != m || !c.Instance.Valid()) {
		return false
	}
	return !m.frame || (c.Frame != nil && c.Frame.Buffer().Valid())
}

// customCasterLayoutDesc describes the @group(0) layout a custom shadow caster reads its light camera from: one uniform buffer at binding 0 with a dynamic offset into the shadow map's caster buffer, and with frame the frame block at [FrameBinding], as [CustomShaderDesc].Frame puts it in group 0.
func customCasterLayoutDesc(label string, frame bool) gpu.BindGroupLayoutDesc {
	entries := []gpu.BindGroupLayoutEntry{{
		Binding:          0,
		Visibility:       gpu.StageVertex | gpu.StageFragment,
		Type:             gpu.BindingUniform,
		HasDynamicOffset: true,
	}}
	if frame {
		entries = append(entries, gpu.BindGroupLayoutEntry{Binding: FrameBinding, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform})
	}
	return gpu.BindGroupLayoutDesc{Label: label, Entries: entries}
}

// customShadowCheckBase is the depth state [CompileCheckDesc] checks a shadow entry with, as the shadow maps draw it.
func customShadowCheckBase() gpu.PipelineDesc {
	return gpu.PipelineDesc{
		Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullBack},
		DepthStencil: &gpu.DepthStencilState{
			Format:       gpu.FormatDepth32Float,
			DepthWrite:   true,
			DepthCompare: gpu.CompareLess,
		},
	}
}

// customShadowFragmentWGSL holds the fragment stages of custom shadow pipelines: fs_custom_shadow writes nothing, for depth maps, and fs_custom_vsm writes the depth moments a [VSMShadowMap] stores, from the fragment depth, which equals the clip z / w its own caster passes on. A depth-only pipeline needs no fragment stage, but NSGo's renderPipelineIR dereferences a nil fragment module when a pipeline without a fragment stage selects a module's second @vertex entry (gpu/device.go:3065 in the pinned nightly; https://github.com/nsgo-dev/nsgo/issues/5532), as a shadow entry next to the main vertex entry is, so depth pipelines carry the empty one, from a module of its own.
const customShadowFragmentWGSL = `@fragment
fn fs_custom_shadow() {
}

@fragment
fn fs_custom_vsm(@builtin(position) pos: vec4<f32>) -> @location(0) vec4<f32> {
	let d = clamp(pos.z, 0.0, 1.0);
	return vec4<f32>(d, d * d, 0.0, 1.0);
}
`

// customShadowPipelineDesc returns base, a shadow map's caster pipeline, drawing with entry of mod, the vertex buffers of inputs and layouts. A base without color targets, a depth map's, gets a fragment stage that writes no color; one with targets, a [VSMShadowMap]'s moment target, gets the stage writing depth moments.
func customShadowPipelineDesc(label string, mod *gpu.ShaderModule, entry string, inputs []VertexInput, layouts []*gpu.BindGroupLayout, base gpu.PipelineDesc) (gpu.PipelineDesc, error) {
	frag, err := compileCachedWGSL(customShadowFragmentWGSL)
	if err != nil {
		return gpu.PipelineDesc{}, err
	}
	desc := base
	desc.Label = customMatLabel(label, "shadow-pipeline")
	desc.Vertex = gpu.ShaderStage{Module: mod, EntryPoint: entry}
	desc.Fragment = gpu.ShaderStage{Module: frag, EntryPoint: "fs_custom_shadow"}
	if len(base.Targets) > 0 {
		desc.Fragment.EntryPoint = "fs_custom_vsm"
		desc.Targets = slices.Clone(base.Targets)
	}
	desc.VertexBuffers = customVertexBuffers(inputs)
	desc.Layouts = layouts
	return desc, nil
}

// customShadowPipe is a shadow pipeline a [CustomMaterial] built for the shadow map whose caster layout is layout, in one of the shadowCutoutPipe variants.
type customShadowPipe struct {
	layout  *gpu.BindGroupLayout
	variant int
	pipe    *gpu.Pipeline
}

// shadowPipeline returns m's shadow pipeline for a shadow map whose caster group 0 layout is caster and whose depth pipeline is base, in variant (a shadowCutoutPipe value), creating it on first use. Pipelines built for a shadow map whose layout has since been closed are dropped. It returns nil when m has no shadow entry or the pipeline cannot be created.
func (m *CustomMaterial) shadowPipeline(dev *gpu.Device, caster *gpu.BindGroupLayout, base gpu.PipelineDesc, variant int) *gpu.Pipeline {
	if m.shadowEntry == "" || len(m.layouts) == 0 {
		return nil
	}
	for _, sp := range m.shadowPipes {
		if sp.layout == caster && sp.variant == variant && sp.pipe.Valid() {
			return sp.pipe
		}
	}
	m.shadowPipes = slices.DeleteFunc(m.shadowPipes, func(sp customShadowPipe) bool {
		if sp.layout.Valid() && sp.pipe.Valid() {
			return false
		}
		_ = sp.pipe.Close()
		return true
	})
	layouts := append([]*gpu.BindGroupLayout{caster}, m.layouts[1:]...)
	desc, err := customShadowPipelineDesc(m.label, m.module, m.shadowEntry, m.vertexInputs, layouts, base)
	if err != nil {
		return nil
	}
	desc.Retained = m.retained
	switch variant {
	case shadowCutoutPipeDoubleSided:
		desc.Label += " double-sided"
		desc.Primitive.CullMode = gpu.CullNone
	case shadowCutoutPipeMirrored:
		desc.Label += " mirrored"
		desc.Primitive.FrontFace = gpu.FrontCW
	}
	pipe, err := dev.CreatePipeline(m.scope, desc)
	if err != nil {
		return nil
	}
	m.shadowPipes = append(m.shadowPipes, customShadowPipe{layout: caster, variant: variant, pipe: pipe})
	return pipe
}

// shadowPipelineCount returns how many shadow pipelines m has built.
func (m *CustomMaterial) shadowPipelineCount() int {
	if m == nil {
		return 0
	}
	return len(m.shadowPipes)
}

// lightCamera returns the Camera a custom shadow entry reads at @group(0) for a light whose view-projection is viewProj and whose eye is eye: (direction toward the light, 0) for a directional light and (position, 1) for a spot or point light.
func lightCamera(viewProj math3d.Mat4, eye math3d.Vec4) CameraUniform {
	return CameraUniform{View: math3d.Mat4Identity(), Proj: viewProj, ViewProj: viewProj, Eye: eye}
}

// directionalLightEye returns the Camera eye of a directional light whose rays travel along dir: the unit direction toward the light, with w = 0.
func directionalLightEye(dir math3d.Vec3) math3d.Vec4 {
	to := dir.Neg()
	if l := to.Len(); l > 1e-6 && finite(l) {
		to = to.Scale(1 / l)
	} else {
		to = math3d.Vec3{Y: 1}
	}
	return math3d.Vec4{X: to.X, Y: to.Y, Z: to.Z}
}

// perspectiveLightEye returns the Camera eye of a spot light whose perspective view-projection is viewProj: its position, with w = 1, which viewProj maps to clip w = 0. It returns the origin when viewProj is not invertible.
func perspectiveLightEye(viewProj math3d.Mat4) math3d.Vec4 {
	inv, ok := viewProj.Inverse()
	if !ok {
		return math3d.Vec4{W: 1}
	}
	e := inv.MulVec4(math3d.Vec4{Z: 1})
	if e.W == 0 || !finite(e.W) {
		return math3d.Vec4{W: 1}
	}
	return math3d.Vec4{X: e.X / e.W, Y: e.Y / e.W, Z: e.Z / e.W, W: 1}
}

// shadowCustomCasters draws a shadow map's [CustomMaterial] casters through their shadow entries. Its caster layouts and groups, which bind the light camera written into the map's caster buffer, are created on the first custom caster that needs them, so a map that draws none owns none.
type shadowCustomCasters struct {
	cx        *core.Scope
	label     string
	casterBuf *gpu.Buffer
	// base is the map's own caster pipeline: its primitive, depth, bias and color target settings carry over.
	base gpu.PipelineDesc

	// layout and group bind the light camera alone, for materials without a frame block; frameLayout adds the frame block, and frameGroups hold one group per frame buffer drawn with.
	layout      *gpu.BindGroupLayout
	group       *gpu.BindGroup
	frameLayout *gpu.BindGroupLayout
	frameGroups []customCasterFrameGroup
	scratch     [CameraUniformSize]byte
}

// customCasterFrameGroup is the caster group a [shadowCustomCasters] built for one frame buffer.
type customCasterFrameGroup struct {
	frame *gpu.Buffer
	group *gpu.BindGroup
}

func newShadowCustomCasters(cx *core.Scope, label string, casterBuf *gpu.Buffer, base gpu.PipelineDesc) *shadowCustomCasters {
	return &shadowCustomCasters{cx: cx, label: label + " custom", casterBuf: casterBuf, base: base}
}

// casterGroup returns the group 0 layout and group a caster of a material reading frame (nil when it reads none) binds, creating them on first use, or nils when they cannot be created.
func (c *shadowCustomCasters) casterGroup(dev *gpu.Device, frame *gpu.Buffer) (*gpu.BindGroupLayout, *gpu.BindGroup) {
	var err error
	if frame == nil {
		if !c.layout.Valid() {
			if c.layout, err = dev.CreateBindGroupLayoutDesc(c.cx, customCasterLayoutDesc(c.label+" caster layout", false)); err != nil {
				c.layout = nil
				return nil, nil
			}
		}
		if !c.group.Valid() {
			if c.group, err = dev.CreateBindGroupDesc(c.cx, gpu.BindGroupDesc{
				Label:   c.label + " caster group",
				Layout:  c.layout,
				Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: c.casterBuf, Size: CameraUniformSize}},
			}); err != nil {
				c.group = nil
				return nil, nil
			}
		}
		return c.layout, c.group
	}
	if !c.frameLayout.Valid() {
		if c.frameLayout, err = dev.CreateBindGroupLayoutDesc(c.cx, customCasterLayoutDesc(c.label+" caster frame layout", true)); err != nil {
			c.frameLayout = nil
			return nil, nil
		}
	}
	for _, fg := range c.frameGroups {
		if fg.frame == frame && fg.group.Valid() {
			return c.frameLayout, fg.group
		}
	}
	// Drop groups of frame buffers closed since, so a map that outlives its renderers' frame buffers does not accumulate them.
	c.frameGroups = slices.DeleteFunc(c.frameGroups, func(fg customCasterFrameGroup) bool {
		if fg.frame.Valid() && fg.group.Valid() {
			return false
		}
		_ = fg.group.Close()
		return true
	})
	g, err := dev.CreateBindGroupDesc(c.cx, gpu.BindGroupDesc{
		Label:  c.label + " caster frame group",
		Layout: c.frameLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: c.casterBuf, Size: CameraUniformSize},
			{Binding: FrameBinding, Buffer: frame, Size: FrameUniformSize},
		},
	})
	if err != nil {
		return nil, nil
	}
	c.frameGroups = append(c.frameGroups, customCasterFrameGroup{frame: frame, group: g})
	return c.frameLayout, g
}

// variant returns the pipeline variant a caster drawn with mode and winding mirrored takes.
func (c *shadowCustomCasters) variant(mode ShadowMode, mirrored bool) int {
	if c.base.Primitive.CullMode == gpu.CullNone {
		return shadowCutoutPipeCull
	}
	if mode.DoubleSided() {
		return shadowCutoutPipeDoubleSided
	}
	if mirrored {
		return shadowCutoutPipeMirrored
	}
	return shadowCutoutPipeCull
}

// bind sets cc's material's shadow pipeline for mode and mirrored (updating *cur, the pipeline the pass last had set), writes cam into the caster buffer at offset and binds it at group 0, with cc's frame block when the material reads one, and the material's or cc's instance's group 1, and reports false, having set nothing, when the pipeline or caster group cannot be created. The caller has checked cc.valid().
func (c *shadowCustomCasters) bind(dev *gpu.Device, pass *gpu.RenderPass, cur **gpu.Pipeline, cc CustomCaster, mode ShadowMode, mirrored bool, offset uint64, cam CameraUniform) bool {
	mat := cc.Material
	var frame *gpu.Buffer
	if mat.frame {
		frame = cc.Frame.Buffer()
	}
	layout, group := c.casterGroup(dev, frame)
	if group == nil {
		return false
	}
	pipe := mat.shadowPipeline(dev, layout, c.base, c.variant(mode, mirrored))
	if pipe == nil {
		return false
	}
	if pipe != *cur {
		pass.SetPipeline(pipe)
		*cur = pipe
	}
	dev.WriteBuffer(c.casterBuf, offset, cam.Encode(c.scratch[:]))
	pass.SetBindGroup(0, group, uint32(offset))
	if cc.Instance != nil {
		pass.SetBindGroup(CustomMaterialGroup, cc.Instance.group.bg)
	} else if mat.bindGroup != nil {
		pass.SetBindGroup(CustomMaterialGroup, mat.bindGroup)
	}
	return true
}

// customCasterArgsValid reports whether a custom caster draw has what it needs (see [CustomCaster]) and mode casts a shadow.
func customCasterArgsValid(cc CustomCaster, mode ShadowMode) bool {
	return mode.CastsShadow() && cc.valid()
}

func (c *shadowCustomCasters) close() error {
	if c == nil {
		return nil
	}
	var err error
	if c.group != nil {
		err = errors.Join(err, c.group.Close())
	}
	for _, fg := range c.frameGroups {
		err = errors.Join(err, fg.group.Close())
	}
	for _, l := range []*gpu.BindGroupLayout{c.layout, c.frameLayout} {
		if l != nil {
			err = errors.Join(err, l.Close())
		}
	}
	c.group, c.layout, c.frameLayout, c.frameGroups = nil, nil, nil, nil
	return err
}

package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// nodeMaterialBindGroupCacheSize caps how many texture/sampler combinations a [NodeMaterial] retains bind groups for so ping-pong textures or alternating samplers allocate zero new GPU objects in steady state.
const (
	nodeMaterialBindGroupCacheSize    = 8
	nodeMaterialInitialUniformSlots   = 8
	nodeMaterialUnframedMaxSlots      = 64
	nodeMaterialUnframedRetiredBGCap  = 32
	nodeMaterialUnframedRetiredBufCap = 4
)

type nodeMatBindGroup struct {
	tex   []*GPUTexture
	samp  []*GPUSampler
	bg    *gpu.BindGroup
	scope *core.Scope
}

type nodeMatRetiredBuf struct {
	buf     *gpu.Buffer
	scope   *core.Scope
	trackID uint64
}

// NodeMaterialOptions configures [NewNodeMaterial].
type NodeMaterialOptions struct {
	// Label overrides the GPU debug label prefix (defaults to graph.Name).
	Label string

	// CameraLayout optionally supplies the @group(0) camera bind group layout ([CameraBuffer.Layout]). When nil, [NewNodeMaterial] creates a compatible camera layout (one uniform buffer at binding 0).
	CameraLayout *gpu.BindGroupLayout

	// Optional scene and per-draw bind group layouts assigned to @group(2) and @group(3). At most two external scene/draw layouts may be set simultaneously because NSGo guarantees 4 bind groups (0 = camera, 1 = NodeMaterial, 2..3 = external). Use [NodeMaterial.LightGroup], [NodeMaterial.ShadowGroup], [NodeMaterial.CSMGroup], [NodeMaterial.IBLGroup], [NodeMaterial.ProbeIBLGroup], [NodeMaterial.FogGroup], and [NodeMaterial.DrawGroup] to inspect each assigned slot.
	LightLayout       *gpu.BindGroupLayout // [GPULightBuffer.Layout] or [ClusteredLightSystem.Layout]
	ClusteredLights   bool                 // true when LightLayout comes from [ClusteredLightSystem] in storage-buffer clustered mode
	ClusteredFallback bool                 // true when LightLayout comes from [ClusteredLightSystem] in uniform fallback mode
	ShadowLayout      *gpu.BindGroupLayout // [DirectionalShadowMap.Layout]
	CSMLayout         *gpu.BindGroupLayout // [CascadedShadowMap.Layout]
	IBLLayout         *gpu.BindGroupLayout // [GPUIBLBuffer.Layout]
	ProbeIBLLayout    *gpu.BindGroupLayout // [GPUProbeIBLBuffer.Layout]
	FogLayout         *gpu.BindGroupLayout // [GPUFogBuffer.Layout]
	DrawLayout        *gpu.BindGroupLayout // [PBRDrawBuffer.Layout]

	// InlineFog embeds a [Fog] uniform block inside the NodeMaterial's @group(1) uniform buffer (updated via [NodeMaterial.SetFog]) without consuming a bind group slot, allowing fog alongside lights + shadows or lights + IBL.
	InlineFog bool

	// VertexColors selects [ColoredVertexLayout] (@location(3) linear RGBA color) so [NodeVertexColor] reads mesh vertex colors.
	VertexColors bool
	// ExtraVertexAttributes adds a secondary vertex buffer slot (slot 1, @location(4..)) for named [NodeVertexAttribute] inputs packed with [PackMeshVertexAttributes].
	ExtraVertexAttributes bool
	// FrontFaceCW reverses triangle front-face winding to clockwise for mirrored (negative-scale) draws.
	FrontFaceCW bool
	// LinearOutput skips sRGB/tone-mapping encoding and writes linear radiance for [HDRTarget] + [ToneMapPass].
	LinearOutput bool
	// ColorFormat sets the color attachment format (defaults to dev.SurfaceFormat()).
	ColorFormat gpu.TextureFormat
	// DepthFormat enables depth testing when non-zero.
	DepthFormat gpu.TextureFormat
	// SampleCount sets the MSAA sample count (resolved via [ClampSampleCount]).
	SampleCount int
	// ReversedZ selects [gpu.CompareGreater] depth comparison for reversed [1, 0] NDC depth buffers.
	ReversedZ bool
	// Retained opts GPU resources into automatic restoration across device loss.
	Retained bool
}

// NodeMaterial is a compiled, scope-owned GPU material built from a [ShaderGraph].
//
// Its pipeline, dynamic-offset uniform ring buffer, fallback 1x1 textures, default sampler, and cached @group(1) bind groups belong to the [*core.Scope] passed to [NewNodeMaterial] and are released automatically on scope disposal or earlier via [NodeMaterial.Close]. Call [NodeMaterial.BeginFrame] once per frame to reset the dynamic uniform ring cursor and dispose retired GPU objects from previous frames. Update parameters at runtime with [NodeMaterial.SetParam] (or the typed Set* setters), [NodeMaterial.SetTime], [NodeMaterial.SetModelMatrix], and [NodeMaterial.SetFog], upload dirty data with [NodeMaterial.UpdateUniforms] (or [NodeMaterial.Sync]) before each draw, then bind with [NodeMaterial.Bind] or draw with [NodeMaterial.Draw].
type NodeMaterial struct {
	label     string
	scope     *core.Scope
	baseScope *core.Scope
	compiled  *CompiledShaderGraph
	params    map[string]ShaderParam

	pipeline        *gpu.Pipeline
	ownGroup0Layout *gpu.BindGroupLayout
	matLayout       *gpu.BindGroupLayout
	uniformScope    *core.Scope
	uniformBuf      *gpu.Buffer
	uniformTrackID  uint64
	uniformStride   uint32
	uniformCap      uint32
	uniformSlot     uint32
	slotWritten     bool
	frameStarted    bool
	frameResetNext  bool
	defaultSamp     *GPUSampler

	texOrder    []string // sorted Texture2D param names
	texSlot     map[string]int
	fallbackTex []*GPUTexture
	boundTex    []*GPUTexture

	sampOrder []string // sorted Sampler param names
	sampSlot  map[string]int
	boundSamp []*GPUSampler

	bindGroup      *gpu.BindGroup
	bindGroups     []nodeMatBindGroup
	retiredBGs     []nodeMatBindGroup
	retiredBufs    []nodeMatRetiredBuf
	uniformData    []byte
	uniformDirty   bool
	bindGroupDirty bool
	retained       bool
	closed         bool
}

// NewNodeMaterial validates and compiles graph with opts, allocates GPU uniform buffers, fallback textures, bind group, and pipeline on dev owned by cx, and tracks owned GPU memory in [Resources] under owner "node_material".
func NewNodeMaterial(cx *core.Scope, dev *gpu.Device, graph *ShaderGraph, opts NodeMaterialOptions) (*NodeMaterial, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, &ShaderGraphError{Reason: "owning scope is disposed"}
	}
	if graph == nil {
		return nil, &ShaderGraphError{Reason: "nil shader graph"}
	}

	compileOpts := ShaderGraphCompileOptions{
		UseLightRig:           opts.LightLayout != nil,
		ClusteredLights:       opts.ClusteredLights,
		ClusteredFallback:     opts.ClusteredFallback,
		UseShadowMap:          opts.ShadowLayout != nil,
		UseCSM:                opts.CSMLayout != nil,
		UseIBL:                opts.IBLLayout != nil,
		UseProbeIBL:           opts.ProbeIBLLayout != nil,
		UseFogBuffer:          opts.FogLayout != nil,
		UseDrawBuffer:         opts.DrawLayout != nil,
		InlineFog:             opts.InlineFog,
		VertexColors:          opts.VertexColors,
		ExtraVertexAttributes: opts.ExtraVertexAttributes,
		LinearOutput:          opts.LinearOutput,
	}
	if (opts.ClusteredLights || opts.ClusteredFallback) && opts.LightLayout == nil {
		return nil, &ShaderGraphError{Graph: graph.Name, Reason: "ClusteredLights / ClusteredFallback requires LightLayout"}
	}

	compiled, err := graph.CompileWithOptions(compileOpts)
	if err != nil {
		return nil, err
	}
	mod, err := compileCachedWGSL(compiled.WGSL)
	if err != nil {
		return nil, &ShaderGraphError{Graph: graph.Name, Reason: "WGSL compilation failed", Err: err}
	}

	label := opts.Label
	if label == "" {
		label = graph.Name
	}

	m := &NodeMaterial{
		label:       label,
		scope:       cx,
		baseScope:   childScope(cx),
		compiled:    compiled,
		params:      make(map[string]ShaderParam, len(graph.Params)),
		texSlot:     make(map[string]int),
		sampSlot:    make(map[string]int),
		uniformData: make([]byte, compiled.UniformSize),
		retained:    opts.Retained,
	}
	resScope := m.baseScope
	for _, p := range graph.Params {
		m.params[p.Name] = p
	}

	cleanupOnErr := func() {
		_ = m.Close()
	}

	// Initialize fixed header: sg_builtin (time=0, alphaCutoff, alphaMode, doubleSided)
	// and sg_object_info (boundsMin=(0,0,0), objectRandom=0) + sg_object_size (boundsSize=(1,1,1), 0).
	m.putFloat32At(0, 0)
	m.putFloat32At(4, graph.EffectiveAlphaCutoff())
	m.putFloat32At(8, float32(compiled.AlphaMode))
	if compiled.DoubleSided {
		m.putFloat32At(12, 1)
	} else {
		m.putFloat32At(12, 0)
	}
	m.putFloat32At(compiled.ObjectInfoOffset+0, 0)
	m.putFloat32At(compiled.ObjectInfoOffset+4, 0)
	m.putFloat32At(compiled.ObjectInfoOffset+8, 0)
	m.putFloat32At(compiled.ObjectInfoOffset+12, 0)
	m.putFloat32At(compiled.ObjectInfoOffset+16, 1)
	m.putFloat32At(compiled.ObjectInfoOffset+20, 1)
	m.putFloat32At(compiled.ObjectInfoOffset+24, 1)
	m.putFloat32At(compiled.ObjectInfoOffset+28, 0)
	if compiled.ModelOffset >= 0 {
		m.writeMat4At(compiled.ModelOffset, math3d.Mat4Identity())
		m.writeMat4At(compiled.NormalMatOffset, math3d.Mat4Identity())
	}
	if compiled.InlineFogOffset >= 0 {
		var fogBytes [FogUniformSize]byte
		AppendFogUniforms(fogBytes[:0], (Fog{}).Uniforms())
		copy(m.uniformData[compiled.InlineFogOffset:compiled.InlineFogOffset+FogUniformSize], fogBytes[:])
	}

	// Initialize declared user parameters and collect sorted textures/samplers.
	for _, pl := range compiled.Params {
		p := m.params[pl.Name]
		switch pl.Type {
		case SocketTexture2D:
			m.texSlot[pl.Name] = len(m.texOrder)
			m.texOrder = append(m.texOrder, pl.Name)
		case SocketSampler:
			m.sampSlot[pl.Name] = len(m.sampOrder)
			m.sampOrder = append(m.sampOrder, pl.Name)
		default:
			m.applyDefaultUniformParam(pl, p)
		}
	}

	// Create default linear-repeat sampler if needed by any Texture2D or Sampler slot.
	if compiled.HasDefaultSampler || len(m.sampOrder) > 0 {
		sampOpts := SamplerLinearRepeat()
		sampOpts.Label = shaderGraphLabel(label, "default-sampler")
		sampOpts.Retained = opts.Retained
		m.defaultSamp, err = NewGPUSampler(resScope, dev, sampOpts)
		if err != nil {
			cleanupOnErr()
			return nil, err
		}
	}

	// Allocate 1x1 white fallback textures for every Texture2D parameter.
	if len(m.texOrder) > 0 {
		m.fallbackTex = make([]*GPUTexture, len(m.texOrder))
		m.boundTex = make([]*GPUTexture, len(m.texOrder))
		for i, name := range m.texOrder {
			fb, err := UploadTexturePixels(resScope, dev, PixelBuffer{
				Width:  1,
				Height: 1,
				Format: gpu.FormatRGBA8Unorm,
				Pixels: []byte{255, 255, 255, 255},
			}, TextureUpload{
				Label:    shaderGraphLabel(label, "fallback-"+name),
				Retained: opts.Retained,
			})
			if err != nil {
				cleanupOnErr()
				return nil, err
			}
			setGPUResourceOwner(fb.trackID, "node_material")
			m.fallbackTex[i] = fb
			m.boundTex[i] = fb
		}
	}
	if len(m.sampOrder) > 0 {
		m.boundSamp = make([]*GPUSampler, len(m.sampOrder))
		for i := range m.sampOrder {
			m.boundSamp[i] = m.defaultSamp
		}
	}

	// Create dynamic-offset GPU uniform ring buffer and track it in Resources().
	minAlign := max(uint32(256), dev.Limits().MinUniformBufferAlignment)
	m.uniformStride = uint32(alignUp(compiled.UniformSize, int(minAlign)))
	m.uniformCap = nodeMaterialInitialUniformSlots
	m.uniformBuf, m.uniformScope, m.uniformTrackID, err = m.allocUniformRing(dev, m.uniformCap, m.uniformData)
	if err != nil {
		cleanupOnErr()
		return nil, err
	}
	m.uniformSlot = 0
	m.slotWritten = true

	// Validate and assemble pipeline bind group layouts.
	var group0Layout *gpu.BindGroupLayout
	if opts.CameraLayout != nil {
		if !opts.CameraLayout.Valid() {
			cleanupOnErr()
			return nil, &ShaderGraphError{Graph: label, Reason: "CameraLayout is not valid"}
		}
		group0Layout = opts.CameraLayout
	} else {
		m.ownGroup0Layout, err = dev.CreateBindGroupLayoutDesc(resScope, gpu.BindGroupLayoutDesc{
			Label: shaderGraphLabel(label, "camera-layout"),
			Entries: []gpu.BindGroupLayoutEntry{{
				Binding:    0,
				Visibility: gpu.StageVertex | gpu.StageFragment,
				Type:       gpu.BindingUniform,
			}},
		})
		if err != nil {
			cleanupOnErr()
			return nil, err
		}
		group0Layout = m.ownGroup0Layout
	}

	m.matLayout, err = dev.CreateBindGroupLayoutDesc(resScope, gpu.BindGroupLayoutDesc{
		Label:   shaderGraphLabel(label, "material-layout"),
		Entries: compiledMaterialLayoutEntries(compiled),
	})
	if err != nil {
		cleanupOnErr()
		return nil, err
	}

	if err := m.selectBindGroup(dev); err != nil {
		cleanupOnErr()
		return nil, err
	}

	layouts := []*gpu.BindGroupLayout{group0Layout, m.matLayout}
	maxGroup := 1
	for _, g := range []int{compiled.LightGroup, compiled.ShadowGroup, compiled.CSMGroup, compiled.IBLGroup, compiled.ProbeIBLGroup, compiled.FogGroup, compiled.DrawGroup} {
		if g > maxGroup {
			maxGroup = g
		}
	}
	for slot := 2; slot <= maxGroup; slot++ {
		var ext *gpu.BindGroupLayout
		switch slot {
		case compiled.LightGroup:
			ext = opts.LightLayout
		case compiled.ShadowGroup:
			ext = opts.ShadowLayout
		case compiled.CSMGroup:
			ext = opts.CSMLayout
		case compiled.IBLGroup:
			ext = opts.IBLLayout
		case compiled.ProbeIBLGroup:
			ext = opts.ProbeIBLLayout
		case compiled.FogGroup:
			ext = opts.FogLayout
		case compiled.DrawGroup:
			ext = opts.DrawLayout
		}
		if ext == nil || !ext.Valid() {
			cleanupOnErr()
			return nil, &ShaderGraphError{Graph: label, Reason: fmt.Sprintf("bind group %d layout is not valid", slot)}
		}
		layouts = append(layouts, ext)
	}

	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
	}
	target := gpu.ColorTargetState{Format: colorFmt}
	if compiled.AlphaMode == AlphaBlend {
		target.Blend = gpu.BlendAlpha()
	}
	cull := gpu.CullBack
	if compiled.DoubleSided {
		cull = gpu.CullNone
	}
	vLayout := MeshVertexLayout()
	if opts.VertexColors {
		vLayout = ColoredVertexLayout()
	}
	vBufs := []gpu.VertexBufferLayout{vLayout}
	if opts.ExtraVertexAttributes && len(compiled.VertexAttributes) > 0 {
		vBufs = append(vBufs, ShaderGraphVertexAttrLayout(compiled.VertexAttributes))
	}
	frontFace := gpu.FrontCCW
	if opts.FrontFaceCW {
		frontFace = gpu.FrontCW
	}
	pdesc := gpu.PipelineDesc{
		Label:         shaderGraphLabel(label, "pipeline"),
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       layouts,
		VertexBuffers: vBufs,
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: cull},
		Targets:       []gpu.ColorTargetState{target},
		SampleCount:   ClampSampleCount(dev, opts.SampleCount),
	}
	if opts.DepthFormat != gpu.FormatUndefined {
		pdesc.DepthStencil = DepthStencilState(opts.DepthFormat, compiled.AlphaMode != AlphaBlend, opts.ReversedZ)
	}
	m.pipeline, err = dev.CreatePipeline(resScope, pdesc)
	if err != nil {
		cleanupOnErr()
		return nil, &ShaderGraphError{Graph: label, Reason: "create pipeline failed", Err: err}
	}
	if cx != nil {
		cx.Cleanup(func() {
			_ = m.Close()
		})
	}

	m.uniformDirty = false
	m.bindGroupDirty = false
	return m, nil
}

func (m *NodeMaterial) applyDefaultUniformParam(pl ShaderGraphParamLayout, p ShaderParam) {
	switch pl.Type {
	case SocketFloat:
		var v float32
		if len(p.Default) == 1 {
			v = p.Default[0]
		}
		m.putFloat32At(pl.Offset, v)
	case SocketVec2:
		var x, y float32
		if len(p.Default) == 2 {
			x, y = p.Default[0], p.Default[1]
		}
		m.putFloat32At(pl.Offset, x)
		m.putFloat32At(pl.Offset+4, y)
	case SocketVec3:
		var x, y, z float32
		if len(p.Default) == 3 {
			x, y, z = p.Default[0], p.Default[1], p.Default[2]
		}
		m.putFloat32At(pl.Offset, x)
		m.putFloat32At(pl.Offset+4, y)
		m.putFloat32At(pl.Offset+8, z)
		m.putFloat32At(pl.Offset+12, 0)
	case SocketVec4:
		var v [4]float32
		if len(p.Default) == 4 {
			copy(v[:], p.Default)
		}
		for i := range 4 {
			m.putFloat32At(pl.Offset+i*4, v[i])
		}
	case SocketColor:
		v := [4]float32{1, 1, 1, 1}
		if len(p.Default) == 4 {
			copy(v[:], p.Default)
		}
		for i := range 4 {
			m.putFloat32At(pl.Offset+i*4, v[i])
		}
	case SocketBool:
		var u uint32
		if p.Bool != nil && *p.Bool {
			u = 1
		}
		m.putUint32At(pl.Offset, u)
	case SocketMat4:
		mat := math3d.Mat4Identity()
		if len(p.Default) == 16 {
			copy(mat[:], p.Default)
		}
		m.writeMat4At(pl.Offset, mat)
	}
}

func (m *NodeMaterial) allocUniformRing(dev *gpu.Device, slots uint32, initial []byte) (*gpu.Buffer, *core.Scope, uint64, error) {
	ringScope := childScope(m.baseScope)
	bufSize := uint64(m.uniformStride) * uint64(slots)
	var data []byte
	if len(initial) > 0 {
		data = make([]byte, bufSize)
		copy(data, initial)
	}
	buf, err := dev.CreateBuffer(ringScope, gpu.BufferDesc{
		Label:    shaderGraphLabel(m.label, "uniforms"),
		Size:     bufSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Data:     data,
		Retained: m.retained,
	})
	if err != nil {
		disposeScope(ringScope)
		return nil, nil, 0, err
	}
	trackID := trackGPUResource(ringScope, GPUResource{
		Label: shaderGraphLabel(m.label, "uniforms"),
		Kind:  GPUResourceBuffer,
		Bytes: buf.Size(),
		Owner: "node_material",
	})
	return buf, ringScope, trackID, nil
}

// BeginFrame resets the dynamic uniform ring cursor for a new frame and releases any bind groups or uniform ring buffers retired during earlier frames. Call once per frame before recording draws when updating parameters across multiple draws per frame.
func (m *NodeMaterial) BeginFrame() {
	if m == nil || m.closed {
		return
	}
	_ = m.flushRetired()
	m.frameStarted = true
	m.frameResetNext = true
}

func (m *NodeMaterial) checkOpen() error {
	if m == nil || m.closed {
		return &ShaderGraphError{Reason: "node material is nil or closed"}
	}
	if m.scope != nil && m.scope.Disposed() {
		return &ShaderGraphError{Graph: m.label, Reason: "owning scope is disposed"}
	}
	return nil
}

// SetTime updates the built-in [NodeTime] uniform (in seconds). Call [NodeMaterial.UpdateUniforms] before drawing.
func (m *NodeMaterial) SetTime(seconds float32) error {
	if err := m.checkOpen(); err != nil {
		return err
	}
	if !finite(seconds) {
		return &ShaderGraphError{Graph: m.label, Reason: fmt.Sprintf("time %v must be finite", seconds)}
	}
	m.putFloat32At(0, seconds)
	return nil
}

// SetObjectBounds updates the local-space mesh AABB used by [NodeGeneratedUV]. Empty or degenerate bounds default to [0, 1]^3. Call [NodeMaterial.UpdateUniforms] before drawing.
func (m *NodeMaterial) SetObjectBounds(bounds math3d.AABB) error {
	if err := m.checkOpen(); err != nil {
		return err
	}
	off := m.compiled.ObjectInfoOffset
	if bounds.Empty() {
		m.putFloat32At(off+0, 0)
		m.putFloat32At(off+4, 0)
		m.putFloat32At(off+8, 0)
		m.putFloat32At(off+16, 1)
		m.putFloat32At(off+20, 1)
		m.putFloat32At(off+24, 1)
		return nil
	}
	sz := bounds.Max.Sub(bounds.Min)
	for _, v := range []float32{bounds.Min.X, bounds.Min.Y, bounds.Min.Z, sz.X, sz.Y, sz.Z} {
		if !finite(v) {
			return &ShaderGraphError{Graph: m.label, Reason: fmt.Sprintf("object bounds value %v must be finite", v)}
		}
	}
	m.putFloat32At(off+0, bounds.Min.X)
	m.putFloat32At(off+4, bounds.Min.Y)
	m.putFloat32At(off+8, bounds.Min.Z)
	m.putFloat32At(off+16, sz.X)
	m.putFloat32At(off+20, sz.Y)
	m.putFloat32At(off+24, sz.Z)
	return nil
}

// SetObjectRandom updates the deterministic per-object random value in [0, 1) read by [NodeObjectRandom]. Call [NodeMaterial.UpdateUniforms] before drawing.
func (m *NodeMaterial) SetObjectRandom(v float32) error {
	if err := m.checkOpen(); err != nil {
		return err
	}
	if !finite(v) {
		return &ShaderGraphError{Graph: m.label, Reason: fmt.Sprintf("objectRandom %v must be finite", v)}
	}
	m.putFloat32At(m.compiled.ObjectInfoOffset+12, v)
	return nil
}

// ResetUniformParams restores every declared uniform parameter to its graph default value. Call [NodeMaterial.UpdateUniforms] before drawing.
func (m *NodeMaterial) ResetUniformParams() {
	if m == nil || m.closed || m.compiled == nil {
		return
	}
	for _, pl := range m.compiled.Params {
		if pl.Type.IsUniform() {
			m.applyDefaultUniformParam(pl, m.params[pl.Name])
		}
	}
}

// SetModelMatrix updates the built-in per-material model and inverse-transpose normal matrices when the material was created without [NodeMaterialOptions.DrawLayout]. Call [NodeMaterial.UpdateUniforms] before drawing.
func (m *NodeMaterial) SetModelMatrix(model math3d.Mat4) error {
	if err := m.checkOpen(); err != nil {
		return err
	}
	if m.compiled.ModelOffset < 0 {
		return &ShaderGraphError{Graph: m.label, Reason: "material uses external DrawLayout; update PBRDrawBuffer instead"}
	}
	for i, v := range model {
		if !finite(v) {
			return &ShaderGraphError{Graph: m.label, Reason: fmt.Sprintf("model matrix[%d] is not finite (%v)", i, v)}
		}
	}
	nm4 := math3d.Mat4Identity()
	if nm, ok := math3d.NormalMatrix(model); ok {
		nm4 = math3d.Mat4{
			nm[0], nm[1], nm[2], 0,
			nm[3], nm[4], nm[5], 0,
			nm[6], nm[7], nm[8], 0,
			0, 0, 0, 1,
		}
	}
	m.writeMat4At(m.compiled.ModelOffset, model)
	m.writeMat4At(m.compiled.NormalMatOffset, nm4)
	return nil
}

// SetFog updates the inline fog parameters when the material was created with [NodeMaterialOptions.InlineFog]. Call [NodeMaterial.UpdateUniforms] before drawing.
func (m *NodeMaterial) SetFog(f Fog) error {
	if err := m.checkOpen(); err != nil {
		return err
	}
	if m.compiled.InlineFogOffset < 0 {
		return &ShaderGraphError{Graph: m.label, Reason: "material was not created with InlineFog"}
	}
	if err := f.Validate(); err != nil {
		return &ShaderGraphError{Graph: m.label, Reason: "invalid fog", Err: err}
	}
	var encoded [FogUniformSize]byte
	AppendFogUniforms(encoded[:0], f.Uniforms())
	dst := m.uniformData[m.compiled.InlineFogOffset : m.compiled.InlineFogOffset+FogUniformSize]
	if !slices.Equal(dst, encoded[:]) {
		copy(dst, encoded[:])
		m.uniformDirty = true
	}
	return nil
}

// SetParam updates any declared parameter by name, validating value type, finiteness, and declared [ShaderParam.Min]/[ShaderParam.Max] bounds without recompiling WGSL. Call [NodeMaterial.UpdateUniforms] before drawing.
func (m *NodeMaterial) SetParam(name string, value any) error {
	if err := m.checkOpen(); err != nil {
		return err
	}
	pl, ok := m.compiled.ParamByName[name]
	if !ok {
		return &ShaderGraphError{Graph: m.label, Param: name, Reason: "unknown parameter"}
	}
	switch pl.Type {
	case SocketFloat:
		v, err := sgAsFloat32(m.label, name, value)
		if err != nil {
			return err
		}
		return m.SetFloat(name, v)
	case SocketVec2:
		v, err := sgAsVec2(m.label, name, value)
		if err != nil {
			return err
		}
		return m.SetVec2(name, v)
	case SocketVec3:
		v, err := sgAsVec3(m.label, name, value)
		if err != nil {
			return err
		}
		return m.SetVec3(name, v)
	case SocketVec4:
		v, err := sgAsVec4(m.label, name, value)
		if err != nil {
			return err
		}
		return m.SetVec4(name, v)
	case SocketColor:
		switch c := value.(type) {
		case core.Color:
			return m.SetColor(name, c)
		default:
			v, err := sgAsVec4(m.label, name, value)
			if err != nil {
				return err
			}
			return m.SetVec4(name, v)
		}
	case SocketBool:
		b, ok := value.(bool)
		if !ok {
			return &ShaderGraphError{Graph: m.label, Param: name, Reason: fmt.Sprintf("expected bool, got %T", value)}
		}
		return m.SetBool(name, b)
	case SocketMat4:
		switch x := value.(type) {
		case math3d.Mat4:
			return m.SetMat4(name, x)
		case [16]float32:
			return m.SetMat4(name, math3d.Mat4(x))
		case []float32:
			if len(x) == 16 {
				var mat math3d.Mat4
				copy(mat[:], x)
				return m.SetMat4(name, mat)
			}
		case ShaderFloatList:
			if len(x) == 16 {
				var mat math3d.Mat4
				copy(mat[:], x)
				return m.SetMat4(name, mat)
			}
		}
		return &ShaderGraphError{Graph: m.label, Param: name, Reason: fmt.Sprintf("expected math3d.Mat4 or 16-element float slice, got %T", value)}
	case SocketTexture2D:
		if value == nil {
			return m.SetTexture(name, nil)
		}
		tex, ok := value.(*GPUTexture)
		if !ok {
			return &ShaderGraphError{Graph: m.label, Param: name, Reason: fmt.Sprintf("expected *GPUTexture or nil, got %T", value)}
		}
		return m.SetTexture(name, tex)
	case SocketSampler:
		if value == nil {
			return m.SetSampler(name, nil)
		}
		samp, ok := value.(*GPUSampler)
		if !ok {
			return &ShaderGraphError{Graph: m.label, Param: name, Reason: fmt.Sprintf("expected *GPUSampler or nil, got %T", value)}
		}
		return m.SetSampler(name, samp)
	default:
		return &ShaderGraphError{Graph: m.label, Param: name, Reason: fmt.Sprintf("unsupported parameter type %q", pl.Type)}
	}
}

// SetFloat sets a declared [SocketFloat] parameter.
func (m *NodeMaterial) SetFloat(name string, v float32) error {
	p, pl, err := m.lookupParam(name, SocketFloat)
	if err != nil {
		return err
	}
	if err := checkSGParamRange(m.label, p, v); err != nil {
		return err
	}
	m.putFloat32At(pl.Offset, v)
	return nil
}

// SetVec2 sets a declared [SocketVec2] parameter.
func (m *NodeMaterial) SetVec2(name string, v math3d.Vec2) error {
	p, pl, err := m.lookupParam(name, SocketVec2)
	if err != nil {
		return err
	}
	if err := checkSGParamRange(m.label, p, v.X, v.Y); err != nil {
		return err
	}
	m.putFloat32At(pl.Offset, v.X)
	m.putFloat32At(pl.Offset+4, v.Y)
	return nil
}

// SetVec3 sets a declared [SocketVec3] parameter.
func (m *NodeMaterial) SetVec3(name string, v math3d.Vec3) error {
	p, pl, err := m.lookupParam(name, SocketVec3)
	if err != nil {
		return err
	}
	if err := checkSGParamRange(m.label, p, v.X, v.Y, v.Z); err != nil {
		return err
	}
	m.putFloat32At(pl.Offset, v.X)
	m.putFloat32At(pl.Offset+4, v.Y)
	m.putFloat32At(pl.Offset+8, v.Z)
	m.putFloat32At(pl.Offset+12, 0)
	return nil
}

// SetVec4 sets a declared [SocketVec4] or [SocketColor] parameter.
func (m *NodeMaterial) SetVec4(name string, v math3d.Vec4) error {
	if err := m.checkOpen(); err != nil {
		return err
	}
	pl, ok := m.compiled.ParamByName[name]
	if !ok {
		return &ShaderGraphError{Graph: m.label, Param: name, Reason: "unknown parameter"}
	}
	if pl.Type != SocketVec4 && pl.Type != SocketColor {
		return &ShaderGraphError{Graph: m.label, Param: name, Reason: fmt.Sprintf("parameter has type %s, cannot set as vec4", pl.Type)}
	}
	p := m.params[name]
	if err := checkSGParamRange(m.label, p, v.X, v.Y, v.Z, v.W); err != nil {
		return err
	}
	m.putFloat32At(pl.Offset, v.X)
	m.putFloat32At(pl.Offset+4, v.Y)
	m.putFloat32At(pl.Offset+8, v.Z)
	m.putFloat32At(pl.Offset+12, v.W)
	return nil
}

// SetColor sets a declared [SocketColor] parameter from a [core.Color], decoding sRGB RGB channels to linear light while preserving linear alpha, and enforcing declared [ShaderParam.Min]/[ShaderParam.Max] bounds.
func (m *NodeMaterial) SetColor(name string, c core.Color) error {
	p, pl, err := m.lookupParam(name, SocketColor)
	if err != nil {
		return err
	}
	rgba := colorToVec4(c)
	v := math3d.Vec4{
		X: SRGBToLinearChannel(rgba.X),
		Y: SRGBToLinearChannel(rgba.Y),
		Z: SRGBToLinearChannel(rgba.Z),
		W: rgba.W,
	}
	if err := checkSGParamRange(m.label, p, v.X, v.Y, v.Z, v.W); err != nil {
		return err
	}
	m.putFloat32At(pl.Offset, v.X)
	m.putFloat32At(pl.Offset+4, v.Y)
	m.putFloat32At(pl.Offset+8, v.Z)
	m.putFloat32At(pl.Offset+12, v.W)
	return nil
}

// SetBool sets a declared [SocketBool] parameter.
func (m *NodeMaterial) SetBool(name string, v bool) error {
	_, pl, err := m.lookupParam(name, SocketBool)
	if err != nil {
		return err
	}
	var u uint32
	if v {
		u = 1
	}
	m.putUint32At(pl.Offset, u)
	return nil
}

// SetMat4 sets a declared [SocketMat4] parameter.
func (m *NodeMaterial) SetMat4(name string, mat math3d.Mat4) error {
	_, pl, err := m.lookupParam(name, SocketMat4)
	if err != nil {
		return err
	}
	for i, v := range mat {
		if !finite(v) {
			return &ShaderGraphError{Graph: m.label, Param: name, Reason: fmt.Sprintf("mat4[%d] is not finite (%v)", i, v)}
		}
	}
	m.writeMat4At(pl.Offset, mat)
	return nil
}

// SetTexture binds tex to a declared [SocketTexture2D] parameter (nil resets to the 1x1 white fallback texture). Rejects non-2D, array/cubemap, MSAA, non-sampled, and depth/stencil textures. Call [NodeMaterial.UpdateUniforms] before drawing.
func (m *NodeMaterial) SetTexture(name string, tex *GPUTexture) error {
	if _, _, err := m.lookupParam(name, SocketTexture2D); err != nil {
		return err
	}
	if tex != nil {
		if !tex.Valid() || tex.Texture() == nil {
			return &ShaderGraphError{Graph: m.label, Param: name, Reason: "texture is not valid", Err: ErrInvalidTexture}
		}
		desc := tex.Texture().Desc()
		if desc.Dimension != 0 && desc.Dimension != gpu.Dim2D {
			return &ShaderGraphError{Graph: m.label, Param: name, Reason: fmt.Sprintf("texture dimension %v is not 2D", desc.Dimension), Err: ErrInvalidTexture}
		}
		if desc.Layers > 1 {
			return &ShaderGraphError{Graph: m.label, Param: name, Reason: fmt.Sprintf("texture has %d array layers, expected single 2D layer", desc.Layers), Err: ErrInvalidTexture}
		}
		if desc.SampleCount > 1 {
			return &ShaderGraphError{Graph: m.label, Param: name, Reason: fmt.Sprintf("texture has sample count %d, expected non-MSAA texture", desc.SampleCount), Err: ErrInvalidTexture}
		}
		if desc.Usage&gpu.TextureSampled == 0 {
			return &ShaderGraphError{Graph: m.label, Param: name, Reason: "texture does not have TextureSampled usage", Err: ErrInvalidTexture}
		}
		if desc.Format.IsDepth() || desc.Format.HasStencil() || desc.Format.IsDepthStencil() {
			return &ShaderGraphError{Graph: m.label, Param: name, Reason: fmt.Sprintf("depth/stencil texture format %v cannot bind to texture_2d<f32>", desc.Format), Err: ErrInvalidTexture}
		}
	}
	slot := m.texSlot[name]
	target := tex
	if target == nil {
		target = m.fallbackTex[slot]
	}
	if m.boundTex[slot] != target {
		m.boundTex[slot] = target
		m.bindGroupDirty = true
	}
	return nil
}

// SetSampler binds samp to a declared [SocketSampler] parameter (nil resets to the default linear-repeat sampler). Call [NodeMaterial.UpdateUniforms] before drawing.
func (m *NodeMaterial) SetSampler(name string, samp *GPUSampler) error {
	if _, _, err := m.lookupParam(name, SocketSampler); err != nil {
		return err
	}
	if samp != nil && !samp.Valid() {
		return &ShaderGraphError{Graph: m.label, Param: name, Reason: "sampler is not valid", Err: ErrInvalidSampler}
	}
	slot := m.sampSlot[name]
	target := samp
	if target == nil {
		target = m.defaultSamp
	}
	if m.boundSamp[slot] != target {
		m.boundSamp[slot] = target
		m.bindGroupDirty = true
	}
	return nil
}

// UpdateUniforms uploads any dirty uniform bytes into the next dynamic-offset ring slot so multiple draws in the same command encoder never clobber each other, and updates the @group(1) bind group when texture or sampler bindings changed (retiring replaced GPU objects until [NodeMaterial.BeginFrame] or [NodeMaterial.Close]). Does not call dev.Submit.
func (m *NodeMaterial) UpdateUniforms(dev *gpu.Device) error {
	if err := m.checkOpen(); err != nil {
		return err
	}
	if !m.uniformDirty && !m.bindGroupDirty {
		return nil
	}
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if !m.resourcesLive(!m.bindGroupDirty) {
		return &ShaderGraphError{Graph: m.label, Reason: "node material resources are not valid"}
	}
	if m.uniformDirty && m.uniformBuf != nil {
		if err := m.uploadUniformSlot(dev); err != nil {
			return err
		}
		m.uniformDirty = false
	}
	if m.bindGroupDirty {
		if err := m.selectBindGroup(dev); err != nil {
			return err
		}
		m.bindGroupDirty = false
	}
	return nil
}

func (m *NodeMaterial) uploadUniformSlot(dev *gpu.Device) error {
	switch {
	case m.frameResetNext:
		m.uniformSlot = 0
		m.frameResetNext = false
	case m.slotWritten:
		nextSlot := m.uniformSlot + 1
		if nextSlot >= m.uniformCap {
			if !m.frameStarted && m.uniformCap >= nodeMaterialUnframedMaxSlots {
				m.uniformSlot = 0
			} else {
				newCap := m.uniformCap * 2
				if !m.frameStarted && newCap > nodeMaterialUnframedMaxSlots {
					newCap = nodeMaterialUnframedMaxSlots
				}
				newBuf, newScope, newTrackID, err := m.allocUniformRing(dev, newCap, m.uniformData)
				if err != nil {
					return err
				}
				m.retireUniformBuf(nodeMatRetiredBuf{
					buf:     m.uniformBuf,
					scope:   m.uniformScope,
					trackID: m.uniformTrackID,
				})
				for i := range m.bindGroups {
					m.retireBindGroup(m.bindGroups[i])
				}
				m.bindGroups = m.bindGroups[:0]
				m.bindGroup = nil
				m.bindGroupDirty = true

				m.uniformBuf = newBuf
				m.uniformScope = newScope
				m.uniformTrackID = newTrackID
				m.uniformCap = newCap
				m.uniformSlot = 0
				m.slotWritten = true
				return nil
			}
		} else {
			m.uniformSlot = nextSlot
		}
	}
	dev.WriteBuffer(m.uniformBuf, uint64(m.uniformSlot)*uint64(m.uniformStride), m.uniformData)
	m.slotWritten = true
	return nil
}

// Sync is an alias for [NodeMaterial.UpdateUniforms].
func (m *NodeMaterial) Sync(dev *gpu.Device) error {
	return m.UpdateUniforms(dev)
}

func (m *NodeMaterial) selectBindGroup(dev *gpu.Device) error {
	found := -1
	for i := 0; i < len(m.bindGroups); i++ {
		e := m.bindGroups[i]
		if !e.live() {
			m.retireBindGroup(e)
			m.bindGroups = slices.Delete(m.bindGroups, i, i+1)
			i--
			continue
		}
		if slices.Equal(e.tex, m.boundTex) && slices.Equal(e.samp, m.boundSamp) {
			found = i
		}
	}
	if found >= 0 {
		e := m.bindGroups[found]
		copy(m.bindGroups[found:], m.bindGroups[found+1:])
		m.bindGroups[len(m.bindGroups)-1] = e
		m.bindGroup = e.bg
		return nil
	}

	bgScope := childScope(m.baseScope)
	entries := make([]gpu.BindGroupEntry, 0, 2+len(m.texOrder)+len(m.sampOrder))
	entries = append(entries, gpu.BindGroupEntry{
		Binding: 0,
		Buffer:  m.uniformBuf,
		Size:    uint64(m.compiled.UniformSize),
	})
	if m.compiled.HasDefaultSampler {
		entries = append(entries, gpu.BindGroupEntry{
			Binding: m.compiled.DefaultSampBind,
			Sampler: m.defaultSamp.Sampler(),
		})
	}
	for i, name := range m.texOrder {
		pl := m.compiled.ParamByName[name]
		entries = append(entries, gpu.BindGroupEntry{
			Binding: pl.Binding,
			Texture: m.boundTex[i].Texture(),
		})
	}
	for i, name := range m.sampOrder {
		pl := m.compiled.ParamByName[name]
		entries = append(entries, gpu.BindGroupEntry{
			Binding: pl.Binding,
			Sampler: m.boundSamp[i].Sampler(),
		})
	}

	bg, err := dev.CreateBindGroupDesc(bgScope, gpu.BindGroupDesc{
		Label:   shaderGraphLabel(m.label, "bindgroup"),
		Layout:  m.matLayout,
		Entries: entries,
	})
	if err != nil {
		disposeScope(bgScope)
		return err
	}
	if len(m.bindGroups) >= nodeMaterialBindGroupCacheSize {
		m.retireBindGroup(m.bindGroups[0])
		m.bindGroups = slices.Delete(m.bindGroups, 0, 1)
	}
	m.bindGroups = append(m.bindGroups, nodeMatBindGroup{
		tex:   slices.Clone(m.boundTex),
		samp:  slices.Clone(m.boundSamp),
		bg:    bg,
		scope: bgScope,
	})
	m.bindGroup = bg
	return nil
}

func (m *NodeMaterial) retireBindGroup(e nodeMatBindGroup) {
	if e.bg == nil && e.scope == nil {
		return
	}
	m.retiredBGs = append(m.retiredBGs, e)
	if !m.frameStarted && len(m.retiredBGs) > nodeMaterialUnframedRetiredBGCap {
		drop := len(m.retiredBGs) - nodeMaterialUnframedRetiredBGCap
		for i := range drop {
			_ = m.retiredBGs[i].dispose()
		}
		copy(m.retiredBGs, m.retiredBGs[drop:])
		for i := len(m.retiredBGs) - drop; i < len(m.retiredBGs); i++ {
			m.retiredBGs[i] = nodeMatBindGroup{}
		}
		m.retiredBGs = m.retiredBGs[:nodeMaterialUnframedRetiredBGCap]
	}
}

func (m *NodeMaterial) retireUniformBuf(rb nodeMatRetiredBuf) {
	if rb.buf == nil && rb.scope == nil {
		return
	}
	m.retiredBufs = append(m.retiredBufs, rb)
	if !m.frameStarted && len(m.retiredBufs) > nodeMaterialUnframedRetiredBufCap {
		drop := len(m.retiredBufs) - nodeMaterialUnframedRetiredBufCap
		for i := range drop {
			_ = m.retiredBufs[i].dispose()
		}
		copy(m.retiredBufs, m.retiredBufs[drop:])
		for i := len(m.retiredBufs) - drop; i < len(m.retiredBufs); i++ {
			m.retiredBufs[i] = nodeMatRetiredBuf{}
		}
		m.retiredBufs = m.retiredBufs[:nodeMaterialUnframedRetiredBufCap]
	}
}

func (m *NodeMaterial) flushRetired() error {
	var err error
	for i := range m.retiredBGs {
		err = errors.Join(err, m.retiredBGs[i].dispose())
		m.retiredBGs[i] = nodeMatBindGroup{}
	}
	m.retiredBGs = m.retiredBGs[:0]
	for i := range m.retiredBufs {
		err = errors.Join(err, m.retiredBufs[i].dispose())
		m.retiredBufs[i] = nodeMatRetiredBuf{}
	}
	m.retiredBufs = m.retiredBufs[:0]
	return err
}

func (e nodeMatBindGroup) live() bool {
	if !e.bg.Valid() {
		return false
	}
	for _, t := range e.tex {
		if !t.Valid() {
			return false
		}
	}
	for _, s := range e.samp {
		if !s.Valid() {
			return false
		}
	}
	return true
}

func (e nodeMatBindGroup) dispose() error {
	if e.scope != nil {
		e.scope.Dispose()
		return nil
	}
	if e.bg != nil {
		return e.bg.Close()
	}
	return nil
}

func (rb nodeMatRetiredBuf) dispose() error {
	untrackGPUResource(rb.trackID)
	var err error
	if rb.buf != nil {
		err = rb.buf.Close()
	}
	disposeScope(rb.scope)
	return err
}

// DynamicOffset returns the active byte offset into the material's @group(1) dynamic uniform ring buffer for manual pass.SetBindGroup calls.
func (m *NodeMaterial) DynamicOffset() uint32 {
	if m == nil {
		return 0
	}
	return m.uniformSlot * m.uniformStride
}

// Bind sets the material's pipeline and binds its @group(1) bind group with the active dynamic uniform offset on pass. Callers bind group 0 (camera) and any active scene/draw groups at groups 2..3.
func (m *NodeMaterial) Bind(pass *gpu.RenderPass) {
	m.BindWithOffset(pass, m.DynamicOffset())
}

// BindWithOffset sets the material's pipeline and binds its @group(1) bind group using an explicit dynamic uniform byte offset previously returned by [NodeMaterial.DynamicOffset].
func (m *NodeMaterial) BindWithOffset(pass *gpu.RenderPass, offset uint32) {
	if pass == nil || !m.Valid() {
		return
	}
	pass.SetPipeline(m.pipeline)
	pass.SetBindGroup(MaterialGroup, m.bindGroup, offset)
}

// Draw binds the material on pass and draws mesh.
func (m *NodeMaterial) Draw(pass *gpu.RenderPass, mesh *GPUMesh) {
	m.DrawWithOffset(pass, mesh, m.DynamicOffset())
}

// DrawWithOffset binds the material with an explicit dynamic uniform offset and draws mesh.
func (m *NodeMaterial) DrawWithOffset(pass *gpu.RenderPass, mesh *GPUMesh, offset uint32) {
	if pass == nil || !m.Valid() || !mesh.Valid() {
		return
	}
	m.BindWithOffset(pass, offset)
	mesh.Draw(pass)
}

// DrawColored binds the material on pass and draws a [GPUColoredMesh] (for materials built with [NodeMaterialOptions.VertexColors]).
func (m *NodeMaterial) DrawColored(pass *gpu.RenderPass, mesh *GPUColoredMesh) {
	m.DrawColoredWithOffset(pass, mesh, m.DynamicOffset())
}

// DrawColoredWithOffset binds the material with an explicit dynamic uniform offset and draws a [GPUColoredMesh].
func (m *NodeMaterial) DrawColoredWithOffset(pass *gpu.RenderPass, mesh *GPUColoredMesh, offset uint32) {
	if pass == nil || !m.Valid() || !mesh.Valid() {
		return
	}
	m.BindWithOffset(pass, offset)
	mesh.Draw(pass)
}

// VertexAttributes returns the sorted list of named [NodeVertexAttribute] inputs referenced by this material's graph.
func (m *NodeMaterial) VertexAttributes() []string {
	if m == nil || m.compiled == nil {
		return nil
	}
	return m.compiled.VertexAttributes
}

// WGSL returns the deterministic WGSL source compiled for this material.
func (m *NodeMaterial) WGSL() string {
	if m == nil || m.compiled == nil {
		return ""
	}
	return m.compiled.WGSL
}

// Compiled returns the compiled layout metadata for this material.
func (m *NodeMaterial) Compiled() *CompiledShaderGraph {
	if m == nil {
		return nil
	}
	return m.compiled
}

// Pipeline returns the compiled [*gpu.Pipeline].
func (m *NodeMaterial) Pipeline() *gpu.Pipeline {
	if m == nil {
		return nil
	}
	return m.pipeline
}

// Layout returns the @group(1) [*gpu.BindGroupLayout].
func (m *NodeMaterial) Layout() *gpu.BindGroupLayout {
	if m == nil {
		return nil
	}
	return m.matLayout
}

// BindGroup returns the active @group(1) [*gpu.BindGroup].
func (m *NodeMaterial) BindGroup() *gpu.BindGroup {
	if m == nil {
		return nil
	}
	return m.bindGroup
}

// LightGroup returns the bind group slot assigned to LightLayout, or -1 if unused.
func (m *NodeMaterial) LightGroup() int {
	if m == nil || m.compiled == nil {
		return -1
	}
	return m.compiled.LightGroup
}

// ShadowGroup returns the bind group slot assigned to ShadowLayout, or -1 if unused.
func (m *NodeMaterial) ShadowGroup() int {
	if m == nil || m.compiled == nil {
		return -1
	}
	return m.compiled.ShadowGroup
}

// CSMGroup returns the bind group slot assigned to CSMLayout, or -1 if unused.
func (m *NodeMaterial) CSMGroup() int {
	if m == nil || m.compiled == nil {
		return -1
	}
	return m.compiled.CSMGroup
}

// IBLGroup returns the bind group slot assigned to IBLLayout, or -1 if unused.
func (m *NodeMaterial) IBLGroup() int {
	if m == nil || m.compiled == nil {
		return -1
	}
	return m.compiled.IBLGroup
}

// ProbeIBLGroup returns the bind group slot assigned to ProbeIBLLayout, or -1 if unused.
func (m *NodeMaterial) ProbeIBLGroup() int {
	if m == nil || m.compiled == nil {
		return -1
	}
	return m.compiled.ProbeIBLGroup
}

// FogGroup returns the bind group slot assigned to FogLayout, or -1 if unused.
func (m *NodeMaterial) FogGroup() int {
	if m == nil || m.compiled == nil {
		return -1
	}
	return m.compiled.FogGroup
}

// DrawGroup returns the bind group slot assigned to DrawLayout, or -1 if unused.
func (m *NodeMaterial) DrawGroup() int {
	if m == nil || m.compiled == nil {
		return -1
	}
	return m.compiled.DrawGroup
}

// Dirty reports whether uniform or texture/sampler updates are waiting for [NodeMaterial.UpdateUniforms].
func (m *NodeMaterial) Dirty() bool {
	if m == nil {
		return false
	}
	return m.uniformDirty || m.bindGroupDirty
}

// Valid reports whether the material's GPU pipeline, uniform buffer, bind group, bound textures/samplers, and owning scope are open and live.
func (m *NodeMaterial) Valid() bool {
	return m.resourcesLive(true)
}

func (m *NodeMaterial) resourcesLive(requireBindGroup bool) bool {
	if m == nil || m.closed {
		return false
	}
	if m.scope != nil && m.scope.Disposed() {
		return false
	}
	if m.pipeline == nil || !m.pipeline.Valid() {
		return false
	}
	if m.uniformBuf == nil || !m.uniformBuf.Valid() {
		return false
	}
	if requireBindGroup && (m.bindGroup == nil || !m.bindGroup.Valid()) {
		return false
	}
	if m.defaultSamp != nil && !m.defaultSamp.Valid() {
		return false
	}
	for _, t := range m.boundTex {
		if t == nil || !t.Valid() {
			return false
		}
	}
	for _, s := range m.boundSamp {
		if s == nil || !s.Valid() {
			return false
		}
	}
	return true
}

// ByteSize returns the GPU memory owned by m (its active and retired uniform ring buffers plus 1x1 fallback textures).
func (m *NodeMaterial) ByteSize() uint64 {
	if m == nil || m.closed {
		return 0
	}
	var total uint64
	if m.uniformBuf != nil {
		total += m.uniformBuf.Size()
	}
	for _, rb := range m.retiredBufs {
		if rb.buf != nil {
			total += rb.buf.Size()
		}
	}
	for _, fb := range m.fallbackTex {
		total += fb.ByteSize()
	}
	return total
}

// Close releases all GPU resources owned by m idempotently and removes its entries from [Resources]. Safe to call on nil or more than once.
func (m *NodeMaterial) Close() error {
	if m == nil || m.closed {
		return nil
	}
	m.closed = true
	untrackGPUResource(m.uniformTrackID)
	m.uniformTrackID = 0

	var err error
	err = errors.Join(err, m.flushRetired())
	for _, e := range m.bindGroups {
		err = errors.Join(err, e.dispose())
	}
	m.bindGroups = nil
	m.bindGroup = nil

	if m.pipeline != nil {
		err = errors.Join(err, m.pipeline.Close())
		m.pipeline = nil
	}
	if m.uniformBuf != nil {
		err = errors.Join(err, m.uniformBuf.Close())
		m.uniformBuf = nil
	}
	disposeScope(m.uniformScope)
	m.uniformScope = nil
	for i, fb := range m.fallbackTex {
		if fb != nil {
			err = errors.Join(err, fb.Close())
			m.fallbackTex[i] = nil
		}
	}
	m.fallbackTex = nil
	if m.defaultSamp != nil {
		err = errors.Join(err, m.defaultSamp.Close())
		m.defaultSamp = nil
	}
	if m.matLayout != nil {
		err = errors.Join(err, m.matLayout.Close())
		m.matLayout = nil
	}
	if m.ownGroup0Layout != nil {
		err = errors.Join(err, m.ownGroup0Layout.Close())
		m.ownGroup0Layout = nil
	}
	disposeScope(m.baseScope)
	m.baseScope = nil
	return err
}

func (m *NodeMaterial) lookupParam(name string, want ShaderSocketType) (ShaderParam, ShaderGraphParamLayout, error) {
	if err := m.checkOpen(); err != nil {
		return ShaderParam{}, ShaderGraphParamLayout{}, err
	}
	pl, ok := m.compiled.ParamByName[name]
	if !ok {
		return ShaderParam{}, ShaderGraphParamLayout{}, &ShaderGraphError{Graph: m.label, Param: name, Reason: "unknown parameter"}
	}
	if pl.Type != want {
		return ShaderParam{}, ShaderGraphParamLayout{}, &ShaderGraphError{
			Graph:  m.label,
			Param:  name,
			Reason: fmt.Sprintf("parameter has type %s, cannot set as %s", pl.Type, want),
		}
	}
	return m.params[name], pl, nil
}

func (m *NodeMaterial) putFloat32At(off int, v float32) {
	bits := math.Float32bits(v)
	if binary.LittleEndian.Uint32(m.uniformData[off:]) != bits {
		binary.LittleEndian.PutUint32(m.uniformData[off:], bits)
		m.uniformDirty = true
	}
}

func (m *NodeMaterial) putUint32At(off int, u uint32) {
	if binary.LittleEndian.Uint32(m.uniformData[off:]) != u {
		binary.LittleEndian.PutUint32(m.uniformData[off:], u)
		m.uniformDirty = true
	}
}

func (m *NodeMaterial) writeMat4At(off int, mat math3d.Mat4) {
	for i, f := range mat {
		m.putFloat32At(off+i*4, f)
	}
}

func checkSGParamRange(label string, p ShaderParam, vals ...float32) error {
	for i, v := range vals {
		if !finite(v) {
			return &ShaderGraphError{Graph: label, Param: p.Name, Reason: fmt.Sprintf("component[%d] is not finite (%v)", i, v)}
		}
		if p.Min != nil && v < *p.Min {
			return &ShaderGraphError{Graph: label, Param: p.Name, Reason: fmt.Sprintf("value %v is below min %v", v, *p.Min)}
		}
		if p.Max != nil && v > *p.Max {
			return &ShaderGraphError{Graph: label, Param: p.Name, Reason: fmt.Sprintf("value %v exceeds max %v", v, *p.Max)}
		}
	}
	return nil
}

func sgAsFloat32(label, param string, v any) (float32, error) {
	switch x := v.(type) {
	case float32:
		return x, nil
	case float64:
		return float32(x), nil
	case int:
		return float32(x), nil
	case ShaderFloatList:
		if len(x) == 1 {
			return x[0], nil
		}
	default:
	}
	return 0, &ShaderGraphError{Graph: label, Param: param, Reason: fmt.Sprintf("expected float32, got %T", v)}
}

func sgAsVec2(label, param string, v any) (math3d.Vec2, error) {
	switch x := v.(type) {
	case math3d.Vec2:
		return x, nil
	case [2]float32:
		return math3d.Vec2{X: x[0], Y: x[1]}, nil
	case []float32:
		if len(x) == 2 {
			return math3d.Vec2{X: x[0], Y: x[1]}, nil
		}
	case ShaderFloatList:
		if len(x) == 2 {
			return math3d.Vec2{X: x[0], Y: x[1]}, nil
		}
	}
	return math3d.Vec2{}, &ShaderGraphError{Graph: label, Param: param, Reason: fmt.Sprintf("expected math3d.Vec2 or [2]float32, got %T", v)}
}

func sgAsVec3(label, param string, v any) (math3d.Vec3, error) {
	switch x := v.(type) {
	case math3d.Vec3:
		return x, nil
	case [3]float32:
		return math3d.Vec3{X: x[0], Y: x[1], Z: x[2]}, nil
	case []float32:
		if len(x) == 3 {
			return math3d.Vec3{X: x[0], Y: x[1], Z: x[2]}, nil
		}
	case ShaderFloatList:
		if len(x) == 3 {
			return math3d.Vec3{X: x[0], Y: x[1], Z: x[2]}, nil
		}
	}
	return math3d.Vec3{}, &ShaderGraphError{Graph: label, Param: param, Reason: fmt.Sprintf("expected math3d.Vec3 or [3]float32, got %T", v)}
}

func sgAsVec4(label, param string, v any) (math3d.Vec4, error) {
	switch x := v.(type) {
	case math3d.Vec4:
		return x, nil
	case [4]float32:
		return math3d.Vec4{X: x[0], Y: x[1], Z: x[2], W: x[3]}, nil
	case []float32:
		if len(x) == 4 {
			return math3d.Vec4{X: x[0], Y: x[1], Z: x[2], W: x[3]}, nil
		}
	case ShaderFloatList:
		if len(x) == 4 {
			return math3d.Vec4{X: x[0], Y: x[1], Z: x[2], W: x[3]}, nil
		}
	}
	return math3d.Vec4{}, &ShaderGraphError{Graph: label, Param: param, Reason: fmt.Sprintf("expected math3d.Vec4 or [4]float32, got %T", v)}
}

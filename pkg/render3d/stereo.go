package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// StereoCompositeMode selects how [StereoCompositePass] combines left-eye and right-eye textures into a single output target.
type StereoCompositeMode uint8

const (
	// StereoSideBySide places the left eye in the left half [0, 0.5) and the right eye in the right half [0.5, 1] of the output.
	StereoSideBySide StereoCompositeMode = iota
	// StereoOverUnder places the left eye in the top half [0, 0.5) and the right eye in the bottom half [0.5, 1] of the output.
	StereoOverUnder
	// StereoAnaglyphRedCyan combines the left eye's red channel with the right eye's green and blue channels.
	StereoAnaglyphRedCyan
	// StereoAnaglyphDubois combines left and right eyes with Eric Dubois's least-squares red-cyan anaglyph projection matrices to reduce retinal rivalry while preserving color fidelity.
	StereoAnaglyphDubois
)

// Valid reports whether m is a recognized stereo composite mode.
func (m StereoCompositeMode) Valid() bool {
	return m <= StereoAnaglyphDubois
}

// String returns a stable lowercase name for m ("side-by-side", "over-under", "anaglyph-red-cyan", "anaglyph-dubois", or "unknown").
func (m StereoCompositeMode) String() string {
	switch m {
	case StereoSideBySide:
		return "side-by-side"
	case StereoOverUnder:
		return "over-under"
	case StereoAnaglyphRedCyan:
		return "anaglyph-red-cyan"
	case StereoAnaglyphDubois:
		return "anaglyph-dubois"
	default:
		return "unknown"
	}
}

// StereoCompositeUniformSize is the byte size of the StereoCompositeParams uniform block declared by [StereoCompositeWGSL] (one vec4<f32> = 16 bytes).
const StereoCompositeUniformSize = 16

// StereoCompositeWGSL is the portable full-screen WGSL shader module compiled by [NewStereoCompositePass].
//
// It draws a bufferless full-screen triangle via @builtin(vertex_index) (Draw(3, 0)) and uses textureSampleLevel(..., 0.0) so non-uniform branches remain valid across every GPU backend (Metal, Direct3D 11, OpenGL, WebGPU, WebGL 2, OpenGL ES 3, and the software device).
//
// Bind group 0 layout:
//   - @binding(0): uniform StereoCompositeParams (16 bytes: params.x = mode)
//   - @binding(1): texture_2d<f32> left-eye color texture (single-sampled)
//   - @binding(2): texture_2d<f32> right-eye color texture (single-sampled)
//   - @binding(3): sampler (FilterLinear, AddressClampToEdge)
const StereoCompositeWGSL = `struct StereoCompositeParams {
	params: vec4<f32>,
}

@group(0) @binding(0) var<uniform> stereo_params: StereoCompositeParams;
@group(0) @binding(1) var left_tex: texture_2d<f32>;
@group(0) @binding(2) var right_tex: texture_2d<f32>;
@group(0) @binding(3) var stereo_sampler: sampler;

struct StereoVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_main(@builtin(vertex_index) vid: u32) -> StereoVertexOut {
	var out: StereoVertexOut;
	let x = select(-1.0, 3.0, vid == 1u);
	let y = select(-1.0, 3.0, vid == 2u);
	out.clip = vec4<f32>(x, y, 0.0, 1.0);
	out.uv = vec2<f32>(x * 0.5 + 0.5, 0.5 - y * 0.5);
	return out;
}

fn stereo_dubois(left_rgb: vec3<f32>, right_rgb: vec3<f32>) -> vec3<f32> {
	let r = dot(left_rgb, vec3<f32>(0.456100, 0.500484, 0.176381)) +
		dot(right_rgb, vec3<f32>(-0.0434706, -0.0879388, -0.00155529));
	let g = dot(left_rgb, vec3<f32>(-0.0400822, -0.0378246, -0.0157589)) +
		dot(right_rgb, vec3<f32>(0.378476, 0.733640, -0.0184503));
	let b = dot(left_rgb, vec3<f32>(-0.0152161, -0.0205971, -0.00546856)) +
		dot(right_rgb, vec3<f32>(-0.0721527, -0.112961, 1.226400));
	return clamp(vec3<f32>(r, g, b), vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
}

@fragment
fn fs_main(in: StereoVertexOut) -> @location(0) vec4<f32> {
	let mode = stereo_params.params.x;
	if (mode < 0.5) {
		if (in.uv.x < 0.5) {
			let uv = vec2<f32>(in.uv.x * 2.0, in.uv.y);
			return textureSampleLevel(left_tex, stereo_sampler, uv, 0.0);
		}
		let uv = vec2<f32>((in.uv.x - 0.5) * 2.0, in.uv.y);
		return textureSampleLevel(right_tex, stereo_sampler, uv, 0.0);
	}
	if (mode < 1.5) {
		if (in.uv.y < 0.5) {
			let uv = vec2<f32>(in.uv.x, in.uv.y * 2.0);
			return textureSampleLevel(left_tex, stereo_sampler, uv, 0.0);
		}
		let uv = vec2<f32>(in.uv.x, (in.uv.y - 0.5) * 2.0);
		return textureSampleLevel(right_tex, stereo_sampler, uv, 0.0);
	}
	let left = textureSampleLevel(left_tex, stereo_sampler, in.uv, 0.0);
	let right = textureSampleLevel(right_tex, stereo_sampler, in.uv, 0.0);
	let alpha = max(left.a, right.a);
	if (mode < 2.5) {
		return vec4<f32>(left.r, right.g, right.b, alpha);
	}
	return vec4<f32>(stereo_dubois(left.rgb, right.rgb), alpha);
}
`

// StereoCompositePassDesc configures [NewStereoCompositePass].
type StereoCompositePassDesc struct {
	// Label names the pass's GPU resources in capture tools.
	Label string
	// TargetFormat is the color format of the render pass into which [StereoCompositePass] draws. FormatUndefined defaults to dev.SurfaceFormat() (or FormatRGBA8Unorm). Match the eye textures' color space (linear vs sRGB) to TargetFormat so colors are neither double-encoded nor decoded twice.
	TargetFormat gpu.TextureFormat
	// Mode selects the stereoscopic composite layout (defaults to StereoSideBySide).
	Mode StereoCompositeMode
	// Retained opts the pass's GPU resources into automatic recreation after a device loss.
	Retained bool
}

// StereoCompositePass owns the compiled pipeline, sampler, uniform buffer, and cached bind groups for compositing left-eye and right-eye single-sampled color textures into a single target.
//
// Create it once when the GPU device is ready and call [StereoCompositePass.Draw] (inside an open single-sampled render pass) or [StereoCompositePass.Encode] (to open and close the render pass automatically). Because Mode lives in a single uniform buffer and buffer writes apply before a submission's commands, every draw recorded by one pass in a single submission uses the last mode written; create separate passes to composite multiple modes in the same submission.
type StereoCompositePass struct {
	cx           *core.Scope
	dev          *gpu.Device
	label        string
	targetFormat gpu.TextureFormat
	mode         StereoCompositeMode
	retained     bool

	sampler    *gpu.Sampler
	uniformBuf *gpu.Buffer
	layout     *gpu.BindGroupLayout
	pipeline   *gpu.Pipeline

	bindings     []stereoBinding
	lastUniform  [StereoCompositeUniformSize]byte
	uniformValid bool
	uniformEpoch uint32
}

type stereoBinding struct {
	left  *gpu.Texture
	right *gpu.Texture
	group *gpu.BindGroup
}

func encodeStereoCompositeUniform(dst *[StereoCompositeUniformSize]byte, mode StereoCompositeMode) {
	vals := [4]float32{float32(mode), 0, 0, 0}
	for i, f := range vals {
		binary.LittleEndian.PutUint32(dst[i*4:], math.Float32bits(f))
	}
}

// NewStereoCompositePass compiles [StereoCompositeWGSL] and allocates the sampler, uniform buffer, bind group layout, and full-screen pipeline on dev, scoped to cx.
func NewStereoCompositePass(cx *core.Scope, dev *gpu.Device, desc StereoCompositePassDesc) (*StereoCompositePass, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if !desc.Mode.Valid() {
		return nil, gpu.Error{
			Code:    gpu.ErrInvalidDescriptor,
			Message: fmt.Sprintf("render3d: unknown StereoCompositeMode %d", desc.Mode),
		}
	}
	targetFmt := desc.TargetFormat
	if targetFmt == gpu.FormatUndefined {
		targetFmt = dev.SurfaceFormat()
		if targetFmt == gpu.FormatUndefined {
			targetFmt = gpu.FormatRGBA8Unorm
		}
	}
	if targetFmt.IsDepthStencil() {
		return nil, gpu.Error{
			Code:    gpu.ErrInvalidDescriptor,
			Message: fmt.Sprintf("render3d: StereoCompositePass target format %s must not be depth/stencil", targetFmt),
		}
	}
	label := desc.Label
	if label == "" {
		label = "render3d.stereo"
	}

	mod, err := compileCachedWGSL(StereoCompositeWGSL)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile stereo composite shader: %w", err)
	}

	sampler, err := dev.CreateSampler(cx, gpu.SamplerDesc{
		Label:     label + ".sampler",
		MinFilter: gpu.FilterLinear,
		MagFilter: gpu.FilterLinear,
		AddressU:  gpu.AddressClampToEdge,
		AddressV:  gpu.AddressClampToEdge,
		Retained:  desc.Retained,
	})
	if err != nil {
		return nil, err
	}

	uniformBuf, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + ".params",
		Size:     StereoCompositeUniformSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: desc.Retained,
	})
	if err != nil {
		_ = sampler.Close()
		return nil, err
	}

	layout, err := dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: label + ".layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
	if err != nil {
		_ = uniformBuf.Close()
		_ = sampler.Close()
		return nil, err
	}

	pipeline, err := dev.CreatePipeline(cx, gpu.PipelineDesc{
		Label:       label + ".pipeline",
		Vertex:      gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:    gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:     []*gpu.BindGroupLayout{layout},
		Primitive:   gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
		Targets:     []gpu.ColorTargetState{{Format: targetFmt, WriteMask: gpu.ColorWriteAll}},
		SampleCount: 1,
		Retained:    desc.Retained,
	})
	if err != nil {
		_ = layout.Close()
		_ = uniformBuf.Close()
		_ = sampler.Close()
		return nil, err
	}

	return &StereoCompositePass{
		cx:           cx,
		dev:          dev,
		label:        label,
		targetFormat: targetFmt,
		mode:         desc.Mode,
		retained:     desc.Retained,
		sampler:      sampler,
		uniformBuf:   uniformBuf,
		layout:       layout,
		pipeline:     pipeline,
	}, nil
}

// SetDevice updates the device pointer after NSGo restores a lost device onto a fresh [*gpu.Device] for a retained pass.
func (p *StereoCompositePass) SetDevice(dev *gpu.Device) {
	if p == nil {
		return
	}
	p.dev = dev
	p.uniformValid = false
}

// SetMode changes the composite mode used by subsequent draws. Unknown modes are ignored.
func (p *StereoCompositePass) SetMode(mode StereoCompositeMode) {
	if p == nil || !mode.Valid() {
		return
	}
	p.mode = mode
}

// Mode returns the pass's current composite mode.
func (p *StereoCompositePass) Mode() StereoCompositeMode {
	if p == nil {
		return StereoSideBySide
	}
	return p.mode
}

// Pipeline returns the underlying full-screen stereo composite pipeline.
func (p *StereoCompositePass) Pipeline() *gpu.Pipeline {
	if p == nil {
		return nil
	}
	return p.pipeline
}

// Layout returns the bind group layout at group 0 (uniform, left texture, right texture, sampler).
func (p *StereoCompositePass) Layout() *gpu.BindGroupLayout {
	if p == nil {
		return nil
	}
	return p.layout
}

// Sampler returns the linear clamp-to-edge sampler used by the pass.
func (p *StereoCompositePass) Sampler() *gpu.Sampler {
	if p == nil {
		return nil
	}
	return p.sampler
}

// TargetFormat returns the color format the pipeline was built for.
func (p *StereoCompositePass) TargetFormat() gpu.TextureFormat {
	if p == nil {
		return gpu.FormatUndefined
	}
	return p.targetFormat
}

// Retained reports whether the pass was created with device-loss retention.
func (p *StereoCompositePass) Retained() bool {
	if p == nil {
		return false
	}
	return p.retained
}

// Valid reports whether the pass's GPU resources are open and belong to a live device.
func (p *StereoCompositePass) Valid() bool {
	return p != nil &&
		p.pipeline != nil && p.pipeline.Valid() &&
		p.layout != nil && p.layout.Valid() &&
		p.uniformBuf != nil && p.uniformBuf.Valid() &&
		p.sampler != nil && p.sampler.Valid()
}

func validateStereoSource(name string, tex *gpu.Texture) error {
	if tex == nil || !tex.Valid() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: fmt.Sprintf("render3d: StereoCompositePass %s texture is nil or invalid", name)}
	}
	td := tex.Desc()
	if td.SampleCount > 1 {
		return gpu.Error{
			Code:    gpu.ErrInvalidDescriptor,
			Message: fmt.Sprintf("render3d: StereoCompositePass requires single-sampled %s texture (got SampleCount=%d)", name, td.SampleCount),
		}
	}
	if td.Width == 0 || td.Height == 0 {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: fmt.Sprintf("render3d: StereoCompositePass %s texture has zero size", name)}
	}
	return nil
}

func (p *StereoCompositePass) prepare(left, right *gpu.Texture) (*gpu.BindGroup, error) {
	if !p.Valid() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: StereoCompositePass is closed or device is lost"}
	}
	if err := validateStereoSource("left", left); err != nil {
		return nil, err
	}
	if err := validateStereoSource("right", right); err != nil {
		return nil, err
	}

	var encoded [StereoCompositeUniformSize]byte
	encodeStereoCompositeUniform(&encoded, p.mode)
	epoch := p.uniformBuf.Epoch()
	if !p.uniformValid || p.uniformEpoch != epoch || encoded != p.lastUniform {
		if p.dev == nil || p.dev.IsLost() {
			return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: StereoCompositePass device is lost; call SetDevice after restoration"}
		}
		p.dev.WriteBuffer(p.uniformBuf, 0, encoded[:])
		p.lastUniform = encoded
		p.uniformEpoch = epoch
		p.uniformValid = true
	}

	slot := -1
	for i := range p.bindings {
		b := &p.bindings[i]
		if b.left != left || b.right != right {
			continue
		}
		if b.group != nil && b.group.Valid() && b.group.Epoch() == left.Epoch() && b.group.Epoch() == right.Epoch() {
			return b.group, nil
		}
		slot = i
		break
	}
	if p.dev == nil || p.dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: StereoCompositePass device is lost; call SetDevice after restoration"}
	}
	bg, err := p.dev.CreateBindGroupDesc(p.cx, gpu.BindGroupDesc{
		Label:  p.label + ".bindgroup",
		Layout: p.layout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: p.uniformBuf, Size: StereoCompositeUniformSize},
			{Binding: 1, Texture: left},
			{Binding: 2, Texture: right},
			{Binding: 3, Sampler: p.sampler},
		},
	})
	if err != nil {
		return nil, err
	}
	if slot >= 0 {
		_ = p.bindings[slot].group.Close()
		p.bindings[slot].group = bg
		return bg, nil
	}
	kept := p.bindings[:0]
	for _, b := range p.bindings {
		if b.left.Valid() && b.right.Valid() {
			kept = append(kept, b)
			continue
		}
		_ = b.group.Close()
	}
	clear(p.bindings[len(kept):])
	p.bindings = append(kept, stereoBinding{left: left, right: right, group: bg})
	return bg, nil
}

// Draw binds the stereo composite pipeline and eye textures on pass and issues a bufferless full-screen triangle draw (Draw(3, 0)). The caller owns the render pass, which must target a single-sampled attachment matching [StereoCompositePass.TargetFormat].
func (p *StereoCompositePass) Draw(pass *gpu.RenderPass, left, right *gpu.Texture) error {
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: StereoCompositePass.Draw called with nil render pass"}
	}
	bg, err := p.prepare(left, right)
	if err != nil {
		return err
	}
	pushPassDebugGroup(pass, "render3d.post.stereo")
	defer popPassDebugGroup(pass)
	pass.SetPipeline(p.pipeline)
	pass.SetBindGroup(0, bg)
	pass.Draw(3, 0)
	return nil
}

// Encode opens a single-attachment render pass on enc targeting dst (or the view's swapchain when dst == nil), draws the composited stereo frame from left and right, and ends the pass. When dst is non-nil it must be valid, single-sampled, and match [StereoCompositePass.TargetFormat].
func (p *StereoCompositePass) Encode(enc *gpu.Encoder, left, right, dst *gpu.Texture) error {
	if enc == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: StereoCompositePass.Encode called with nil encoder"}
	}
	if dst != nil {
		if !dst.Valid() {
			return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: StereoCompositePass destination texture is invalid or closed"}
		}
		td := dst.Desc()
		if td.SampleCount > 1 {
			return gpu.Error{
				Code:    gpu.ErrInvalidDescriptor,
				Message: fmt.Sprintf("render3d: StereoCompositePass requires a single-sampled destination texture (got SampleCount=%d)", td.SampleCount),
			}
		}
		if td.Format != p.targetFormat {
			return gpu.Error{
				Code:    gpu.ErrInvalidDescriptor,
				Message: fmt.Sprintf("render3d: StereoCompositePass destination format %s does not match pipeline TargetFormat %s", td.Format, p.targetFormat),
			}
		}
	}
	bg, err := p.prepare(left, right)
	if err != nil {
		return err
	}
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label: p.label,
		ColorAttachments: []gpu.ColorAttachment{{
			Texture: dst,
			LoadOp:  gpu.LoadClear,
			StoreOp: gpu.StoreStore,
		}},
	})
	pushPassDebugGroup(pass, "render3d.post.stereo")
	pass.SetPipeline(p.pipeline)
	pass.SetBindGroup(0, bg)
	pass.Draw(3, 0)
	popPassDebugGroup(pass)
	pass.End()
	return nil
}

// Close releases the pass's GPU resources immediately instead of waiting for scope disposal. It is safe to call more than once or on a nil pass.
func (p *StereoCompositePass) Close() error {
	if p == nil {
		return nil
	}
	var err error
	for _, b := range p.bindings {
		err = errors.Join(err, b.group.Close())
	}
	p.bindings = nil
	if p.pipeline != nil {
		err = errors.Join(err, p.pipeline.Close())
		p.pipeline = nil
	}
	if p.layout != nil {
		err = errors.Join(err, p.layout.Close())
		p.layout = nil
	}
	if p.uniformBuf != nil {
		err = errors.Join(err, p.uniformBuf.Close())
		p.uniformBuf = nil
	}
	if p.sampler != nil {
		err = errors.Join(err, p.sampler.Close())
		p.sampler = nil
	}
	p.uniformValid = false
	return err
}

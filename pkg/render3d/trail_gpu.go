package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidTrail is wrapped by errors returned for malformed GPU trail renderers or options.
var ErrInvalidTrail = errors.New("render3d: invalid trail renderer")

// TrailBlendMode selects how [TrailRenderer] blends ribbon geometry over the scene.
type TrailBlendMode uint8

const (
	// TrailBlendAlpha uses straight-alpha blending ([gpu.BlendAlpha]).
	TrailBlendAlpha TrailBlendMode = iota
	// TrailBlendAdditive uses additive blending ([gpu.BlendAdditive]) for glowing beams and streaks.
	TrailBlendAdditive
)

// String returns a human-readable blend mode name.
func (m TrailBlendMode) String() string {
	switch m {
	case TrailBlendAlpha:
		return "alpha"
	case TrailBlendAdditive:
		return "additive"
	default:
		return "unknown"
	}
}

// TrailVertexStride is the byte size of one packed GPU trail vertex:
// position (float32x3, 12B) + normal (float32x3, 12B) + uv (float32x2, 8B) + color (unorm8x4, 4B) = 36 bytes.
const TrailVertexStride = 36

// TrailVertexLayout returns the slot-0 per-vertex layout matching [AppendTrailVertices] and [TrailWGSL].
func TrailVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   TrailVertexStride,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x3, Offset: 0, Location: 0},  // pos
			{Format: gpu.VertexFloat32x3, Offset: 12, Location: 1}, // normal
			{Format: gpu.VertexFloat32x2, Offset: 24, Location: 2}, // uv
			{Format: gpu.VertexUnorm8x4, Offset: 32, Location: 3},  // sRGB RGBA8 color
		},
	}
}

// AppendTrailVertices converts a triangle strip built by [Trail.Build] (2 vertices per point,
// left edge first) into packed triangle-list vertex records of [TrailVertexStride] bytes
// and appends them to dst. Degenerate zero-width segments are skipped. It allocates only when
// dst lacks capacity.
func AppendTrailVertices(dst []byte, strip []TrailVertex) []byte {
	if len(strip) < 4 {
		return dst
	}
	segs := 0
	for i := 0; i+3 < len(strip); i += 2 {
		if strip[i].Pos == strip[i+1].Pos && strip[i+2].Pos == strip[i+3].Pos {
			continue
		}
		segs++
	}
	if segs == 0 {
		return dst
	}
	start := len(dst)
	dst = grow(dst, segs*6*TrailVertexStride)
	off := start
	writeVert := func(v TrailVertex) {
		r := dst[off:]
		off += TrailVertexStride
		binary.LittleEndian.PutUint32(r[0:], math.Float32bits(v.Pos.X))
		binary.LittleEndian.PutUint32(r[4:], math.Float32bits(v.Pos.Y))
		binary.LittleEndian.PutUint32(r[8:], math.Float32bits(v.Pos.Z))
		binary.LittleEndian.PutUint32(r[12:], math.Float32bits(v.Normal.X))
		binary.LittleEndian.PutUint32(r[16:], math.Float32bits(v.Normal.Y))
		binary.LittleEndian.PutUint32(r[20:], math.Float32bits(v.Normal.Z))
		binary.LittleEndian.PutUint32(r[24:], math.Float32bits(v.U))
		binary.LittleEndian.PutUint32(r[28:], math.Float32bits(v.V))
		c := uint32(v.Color)
		if c == 0 {
			c = 0xffffffff
		}
		r[32] = byte(c >> 24)
		r[33] = byte(c >> 16)
		r[34] = byte(c >> 8)
		r[35] = byte(c)
	}
	for i := 0; i+3 < len(strip); i += 2 {
		l0, r0, l1, r1 := strip[i], strip[i+1], strip[i+2], strip[i+3]
		if l0.Pos == r0.Pos && l1.Pos == r1.Pos {
			continue
		}
		// CCW winding toward +normal (camera side): (l0, l1, r0) and (l1, r1, r0).
		writeVert(l0)
		writeVert(l1)
		writeVert(r0)
		writeVert(l1)
		writeVert(r1)
		writeVert(r0)
	}
	return dst[:off]
}

// TrailWGSL is the GPU ribbon trail shader module used by [TrailRenderer].
//
// Bind groups:
//   - @group(0) @binding(0): [CameraWGSL] camera uniform block ([CameraBuffer])
//   - @group(1) @binding(0..1): 2D texture and sampler ([BillboardTextureBindGroupLayout])
const TrailWGSL = CameraWGSL + linearToSRGBWGSL + `
@group(1) @binding(0) var trail_tex: texture_2d<f32>;
@group(1) @binding(1) var trail_samp: sampler;

struct TrailVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) color: vec4<f32>,
}

struct TrailVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
	@location(1) color: vec4<f32>,
}

fn trail_srgb_to_linear_ch(c: f32) -> f32 {
	let v = clamp(c, 0.0, 1.0);
	if (v <= 0.04045) {
		return v / 12.92;
	}
	return pow((v + 0.055) / 1.055, 2.4);
}

fn trail_srgb_to_linear(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		trail_srgb_to_linear_ch(rgb.x),
		trail_srgb_to_linear_ch(rgb.y),
		trail_srgb_to_linear_ch(rgb.z),
	);
}

@vertex
fn vs_main(in: TrailVertexIn) -> TrailVertexOut {
	var out: TrailVertexOut;
	out.clip = camera.view_proj * vec4<f32>(in.pos, 1.0);
	out.uv = in.uv;
	out.color = in.color;
	return out;
}

@fragment
fn fs_main(in: TrailVertexOut) -> @location(0) vec4<f32> {
	let texel = textureSample(trail_tex, trail_samp, in.uv);
	let rgb = trail_srgb_to_linear(in.color.rgb) * texel.rgb;
	let a = clamp(in.color.a * texel.a, 0.0, 1.0);
	return vec4<f32>(linear_to_srgb(rgb), a);
}

@fragment
fn fs_linear(in: TrailVertexOut) -> @location(0) vec4<f32> {
	let texel = textureSample(trail_tex, trail_samp, in.uv);
	let rgb = trail_srgb_to_linear(in.color.rgb) * texel.rgb;
	let a = clamp(in.color.a * texel.a, 0.0, 1.0);
	return vec4<f32>(rgb, a);
}
`

// TrailRendererOptions configures [NewTrailRenderer].
type TrailRendererOptions struct {
	Label string
	// ColorFormat sets the color attachment format; zero defaults to dev.SurfaceFormat().
	ColorFormat gpu.TextureFormat
	// DepthFormat enables depth testing (with depth writes off) when non-zero.
	DepthFormat gpu.TextureFormat
	// DepthCompare overrides the depth comparison function when DepthFormat is set and NoDepthTest is false; zero defaults to [gpu.CompareLess].
	DepthCompare gpu.CompareFunc
	// NoDepthTest opts out of depth testing; zero value keeps depth testing enabled.
	NoDepthTest bool
	// BlendMode selects [TrailBlendAlpha] or [TrailBlendAdditive].
	BlendMode TrailBlendMode
	// CullBackFace enables back-face culling when true; zero value draws ribbons double-sided.
	CullBackFace bool
	// Texture optionally maps a 2D texture along the ribbon (U from head to tail, V across width).
	// When nil, defaults.WhiteSRGB() (or an owned 1×1 white fallback when defaults is nil) is bound.
	Texture *GPUTexture
	// Sampler optionally configures Texture sampling; nil falls back to defaults.Sampler() or a linear clamp sampler.
	Sampler *GPUSampler
	// Capacity sets the initial vertex capacity of the dynamic GPU vertex buffer; <= 0 defaults to 512.
	Capacity     int
	LinearOutput bool
	SampleCount  int
	Retained     bool
}

// TrailRenderer uploads [Trail.Build] ribbon strips into a dynamic GPU vertex buffer
// and draws them depth-tested with alpha or additive blending and an optional texture.
//
// Call [TrailRenderer.UploadTrail] (for one trail) or [TrailRenderer.Reset], one or more
// [TrailRenderer.AppendTrail]/[TrailRenderer.AppendStrip] calls, and [TrailRenderer.Upload]
// (to batch multiple trails into one draw), then [TrailRenderer.Draw] inside a 3D render pass.
type TrailRenderer struct {
	cx        *core.Scope
	dev       *gpu.Device
	pipe      *gpu.Pipeline
	texLayout *gpu.BindGroupLayout
	texGroup  *gpu.BindGroup
	ownedTex  *GPUTexture
	ownedSamp *GPUSampler
	tex       *GPUTexture
	samp      *GPUSampler
	vbuf      *gpu.Buffer
	capacity  int
	verts     uint32
	label     string
	retained  bool
	scratch   []byte
}

// NewTrailRenderer creates a depth-tested GPU ribbon [TrailRenderer] on dev.
// defaults may be nil when Texture and Sampler are supplied or when an owned 1×1 white fallback is desired.
func NewTrailRenderer(cx *core.Scope, dev *gpu.Device, camLayout *gpu.BindGroupLayout, defaults *MaterialDefaults, opts TrailRendererOptions) (*TrailRenderer, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if camLayout == nil || !camLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid camera bind group layout"}
	}
	if opts.BlendMode > TrailBlendAdditive {
		return nil, fmt.Errorf("%w: invalid blend mode %d", ErrInvalidTrail, opts.BlendMode)
	}
	label := opts.Label
	if label == "" {
		label = "render3d.trail." + opts.BlendMode.String()
	}

	var ownedTex *GPUTexture
	var ownedSamp *GPUSampler
	cleanup := func(err error) (*TrailRenderer, error) {
		if ownedSamp != nil {
			_ = ownedSamp.Close()
		}
		if ownedTex != nil {
			_ = ownedTex.Close()
		}
		return nil, err
	}

	tex := opts.Texture
	if tex == nil {
		if defaults.Valid() {
			tex = defaults.WhiteSRGB()
		} else {
			img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
			img.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
			var err error
			ownedTex, err = UploadTexture(cx, dev, img, TextureUpload{
				Label:    label + " fallback white",
				SRGB:     true,
				Retained: opts.Retained,
			})
			if err != nil {
				return cleanup(err)
			}
			tex = ownedTex
		}
	} else if !tex.Valid() {
		return cleanup(fmt.Errorf("%w: texture is not valid", ErrInvalidTrail))
	}

	samp := opts.Sampler
	if samp == nil {
		if defaults.Valid() {
			samp = defaults.Sampler()
		} else {
			var err error
			ownedSamp, err = NewGPUSampler(cx, dev, SamplerOptions{
				Label:     label + " fallback sampler",
				MinFilter: gpu.FilterLinear,
				MagFilter: gpu.FilterLinear,
				AddressU:  gpu.AddressClampToEdge,
				AddressV:  gpu.AddressClampToEdge,
				Retained:  opts.Retained,
			})
			if err != nil {
				return cleanup(err)
			}
			samp = ownedSamp
		}
	} else if !samp.Valid() {
		return cleanup(fmt.Errorf("%w: sampler is not valid", ErrInvalidTrail))
	}

	texLayout, err := BillboardTextureBindGroupLayout(cx, dev)
	if err != nil {
		return cleanup(err)
	}
	texGroup, err := dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  label + " texture",
		Layout: texLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Texture: tex.Texture()},
			{Binding: 1, Sampler: samp.Sampler()},
		},
	})
	if err != nil {
		_ = texLayout.Close()
		return cleanup(err)
	}

	mod, err := compileCachedWGSL(TrailWGSL)
	if err != nil {
		_ = texGroup.Close()
		_ = texLayout.Close()
		return cleanup(err)
	}

	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
	}
	fragEntry := "fs_main"
	if opts.LinearOutput || colorFmt.IsSRGB() {
		fragEntry = "fs_linear"
	}
	blend := gpu.BlendAlpha()
	if opts.BlendMode == TrailBlendAdditive {
		blend = gpu.BlendAdditive()
	}
	cull := gpu.CullNone
	if opts.CullBackFace {
		cull = gpu.CullBack
	}
	desc := gpu.PipelineDesc{
		Label:         label,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: fragEntry},
		Layouts:       []*gpu.BindGroupLayout{camLayout, texLayout},
		VertexBuffers: []gpu.VertexBufferLayout{TrailVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: cull},
		Targets:       []gpu.ColorTargetState{{Format: colorFmt, Blend: blend}},
		SampleCount:   opts.SampleCount,
		Retained:      opts.Retained,
	}
	if opts.DepthFormat != gpu.FormatUndefined {
		depthCmp := opts.DepthCompare
		if opts.NoDepthTest {
			depthCmp = gpu.CompareAlways
		} else if depthCmp == 0 {
			depthCmp = gpu.CompareLess
		}
		desc.DepthStencil = &gpu.DepthStencilState{
			Format:       opts.DepthFormat,
			DepthWrite:   false,
			DepthCompare: depthCmp,
		}
	}
	pipe, err := dev.CreatePipeline(cx, desc)
	if err != nil {
		_ = texGroup.Close()
		_ = texLayout.Close()
		return cleanup(err)
	}

	capWant := opts.Capacity
	if capWant <= 0 {
		capWant = 512
	}
	vbuf, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + " vertices",
		Size:     uint64(capWant) * TrailVertexStride,
		Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
		Retained: opts.Retained,
	})
	if err != nil {
		_ = pipe.Close()
		_ = texGroup.Close()
		_ = texLayout.Close()
		return cleanup(err)
	}

	return &TrailRenderer{
		cx:        cx,
		dev:       dev,
		pipe:      pipe,
		texLayout: texLayout,
		texGroup:  texGroup,
		ownedTex:  ownedTex,
		ownedSamp: ownedSamp,
		tex:       tex,
		samp:      samp,
		vbuf:      vbuf,
		capacity:  capWant,
		label:     label,
		retained:  opts.Retained,
		scratch:   make([]byte, 0, capWant*TrailVertexStride),
	}, nil
}

// Reset clears the accumulated CPU ribbon vertices for a new frame without freeing scratch capacity.
func (r *TrailRenderer) Reset() {
	if r == nil {
		return
	}
	r.scratch = r.scratch[:0]
	r.verts = 0
}

// AppendStrip converts strip (from [Trail.Build]) into triangles in r's staging buffer and returns
// the number of triangles appended. Call [TrailRenderer.Upload] before [TrailRenderer.Draw].
func (r *TrailRenderer) AppendStrip(strip []TrailVertex) int {
	if r == nil || len(strip) < 4 {
		return 0
	}
	before := len(r.scratch)
	r.scratch = AppendTrailVertices(r.scratch, strip)
	addedVerts := (len(r.scratch) - before) / TrailVertexStride
	return addedVerts / 3
}

// AppendTrail builds trail facing cam and appends its ribbon triangles to r's staging buffer,
// returning the number of triangles appended.
func (r *TrailRenderer) AppendTrail(trail *Trail, cam CameraBasis) int {
	if r == nil || trail == nil {
		return 0
	}
	return r.AppendStrip(trail.Build(cam))
}

// Upload writes all staged vertices into the dynamic GPU vertex buffer, growing it only when needed.
// Steady-state calls with sufficient capacity perform zero heap allocations.
func (r *TrailRenderer) Upload() error {
	if !r.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: trail renderer is not valid"}
	}
	n := len(r.scratch) / TrailVertexStride
	if n > r.capacity {
		newCap := r.capacity * 2
		if newCap < n {
			newCap = n
		}
		next, err := r.dev.CreateBuffer(r.cx, gpu.BufferDesc{
			Label:    r.label + " vertices",
			Size:     uint64(newCap) * TrailVertexStride,
			Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
			Retained: r.retained,
		})
		if err != nil {
			return err
		}
		_ = r.vbuf.Close()
		r.vbuf = next
		r.capacity = newCap
	}
	if n > 0 {
		r.dev.WriteBuffer(r.vbuf, 0, r.scratch)
	}
	r.verts = uint32(n)
	return nil
}

// UploadStrip resets r, stages strip, and uploads it to the GPU in one call.
func (r *TrailRenderer) UploadStrip(strip []TrailVertex) error {
	if !r.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: trail renderer is not valid"}
	}
	r.Reset()
	r.AppendStrip(strip)
	return r.Upload()
}

// UploadTrail resets r, builds trail facing cam, and uploads it to the GPU in one call.
func (r *TrailRenderer) UploadTrail(trail *Trail, cam CameraBasis) error {
	if !r.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: trail renderer is not valid"}
	}
	r.Reset()
	r.AppendTrail(trail, cam)
	return r.Upload()
}

// Draw sets the trail pipeline, binds camBindGroup at group 0 (when non-nil) and the ribbon's
// texture at group 1, binds the dynamic vertex buffer, and draws every uploaded ribbon triangle.
func (r *TrailRenderer) Draw(pass *gpu.RenderPass, camBindGroup *gpu.BindGroup) {
	if !r.Valid() || pass == nil || r.verts == 0 {
		return
	}
	pass.SetPipeline(r.pipe)
	if camBindGroup != nil {
		pass.SetBindGroup(CameraGroup, camBindGroup)
	}
	pass.SetBindGroup(1, r.texGroup)
	pass.SetVertexBuffer(0, r.vbuf, 0)
	pass.Draw(r.verts, 0)
}

// VertexCount returns the number of vertices uploaded by the last Upload call.
func (r *TrailRenderer) VertexCount() uint32 {
	if r == nil {
		return 0
	}
	return r.verts
}

// TriangleCount returns the number of triangles uploaded by the last Upload call.
func (r *TrailRenderer) TriangleCount() uint32 {
	if r == nil {
		return 0
	}
	return r.verts / 3
}

// Valid reports whether r's pipeline, texture binding, and vertex buffer are live.
func (r *TrailRenderer) Valid() bool {
	return r != nil && r.pipe.Valid() && r.texGroup.Valid() && r.vbuf.Valid() && r.tex.Valid() && r.samp.Valid()
}

// Close releases all GPU resources owned by r (leaving caller-supplied textures and samplers untouched).
func (r *TrailRenderer) Close() error {
	if r == nil {
		return nil
	}
	r.verts = 0
	var err error
	if r.vbuf != nil {
		err = errors.Join(err, r.vbuf.Close())
	}
	if r.pipe != nil {
		err = errors.Join(err, r.pipe.Close())
	}
	if r.texGroup != nil {
		err = errors.Join(err, r.texGroup.Close())
	}
	if r.texLayout != nil {
		err = errors.Join(err, r.texLayout.Close())
	}
	if r.ownedSamp != nil {
		err = errors.Join(err, r.ownedSamp.Close())
	}
	if r.ownedTex != nil {
		err = errors.Join(err, r.ownedTex.Close())
	}
	return err
}

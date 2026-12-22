package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// GPU impostor layout and uniform sizing constants.
const (
	// ImpostorFrameGroup is the bind group index for the dynamic-offset per-draw frame uniform block (camera, lights, fog).
	ImpostorFrameGroup = 0
	// ImpostorAtlasGroup is the bind group index for a [GPUImpostorAtlas] (atlas metadata uniform, albedo, normal+depth, material, sampler).
	ImpostorAtlasGroup = 1

	// ImpostorInstanceStride is the byte size of one GPU impostor instance vertex record written by [AppendImpostorInstanceData].
	ImpostorInstanceStride = 52

	// ImpostorAtlasUniformSize is the byte size of ImpostorAtlasUniform (four vec4<f32> blocks = 64 bytes).
	ImpostorAtlasUniformSize = 64

	// ImpostorFrameUniformSize is the byte size of ImpostorFrameUniform (three mat4x4 + sixteen vec4 = 448 bytes).
	ImpostorFrameUniformSize = 3*64 + 16*16

	impostorInitialFrameSlots = 32
	impostorDefaultCapacity   = 256
	impostorResourceOwner     = "impostor"
)

// ImpostorInstance describes one world-space placement of a baked octahedral impostor.
type ImpostorInstance struct {
	// Position is the instance's world-space pivot position (the mesh origin around which the atlas was baked).
	Position math3d.Vec3
	// Rotation is the instance's world-space unit rotation quaternion; zero defaults to identity.
	Rotation math3d.Quat
	// Scale is the uniform world-space scale factor; <= 0 defaults to 1.
	Scale float32
	// Fade controls 4x4 Bayer screen-door dithering in (0, 1] (compatible with #4290); 0 or >= 1 renders fully visible without dithering.
	Fade float32
	// DitherInvert inverts the 4x4 Bayer screen-door test when Fade is in (0, 1) so an impostor cross-fading in against a fading-out 3D mesh covers complementary pixels without holes (#4290).
	DitherInvert bool
	// Tint multiplies the sampled albedo color (sRGB RGBA8); zero defaults to opaque white.
	Tint core.Color
}

// ImpostorInstanceFromMat4 converts a world-space transform matrix into an [ImpostorInstance].
// Non-uniform scales are approximated by the average positive axis scale; singular matrices fall back to identity rotation and unit scale.
func ImpostorInstanceFromMat4(m math3d.Mat4, fade float32, crossFadeIn bool, tint core.Color) ImpostorInstance {
	pos, rot, scale, ok := m.Decompose()
	var s float32 = 1
	if ok {
		s = (abs32(scale.X) + abs32(scale.Y) + abs32(scale.Z)) / 3
		if !finite(s) || s <= 1e-6 {
			s = 1
		}
	} else {
		pos = math3d.Vec3{X: m[12], Y: m[13], Z: m[14]}
		rot = math3d.QuatIdentity()
	}
	return ImpostorInstance{
		Position:     pos,
		Rotation:     rot,
		Scale:        s,
		Fade:         fade,
		DitherInvert: crossFadeIn,
		Tint:         tint,
	}
}

// ImpostorInstanceVertexLayout returns the slot-1 per-instance vertex buffer layout matching [AppendImpostorInstanceData] and [ImpostorWGSL].
func ImpostorInstanceVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   ImpostorInstanceStride,
		StepMode: gpu.StepInstance,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x4, Offset: 0, Location: 2},  // pos.xyz, scale
			{Format: gpu.VertexFloat32x4, Offset: 16, Location: 3}, // rot quat (x, y, z, w)
			{Format: gpu.VertexFloat32x4, Offset: 32, Location: 4}, // fade, dither_invert, 0, 0
			{Format: gpu.VertexUnorm8x4, Offset: 48, Location: 5},  // sRGB RGBA8 tint
		},
	}
}

// AppendImpostorInstanceData packs instances into little-endian [ImpostorInstanceStride]-byte records.
// It allocates only when dst lacks spare capacity.
func AppendImpostorInstanceData(dst []byte, instances []ImpostorInstance) []byte {
	start := len(dst)
	dst = grow(dst, len(instances)*ImpostorInstanceStride)
	for i := range instances {
		packImpostorInstance(dst[start+i*ImpostorInstanceStride:], &instances[i])
	}
	return dst
}

func packImpostorInstance(r []byte, inst *ImpostorInstance) {
	px, py, pz := finiteOr0(inst.Position.X), finiteOr0(inst.Position.Y), finiteOr0(inst.Position.Z)
	scale := inst.Scale
	if !finite(scale) || scale <= 0 {
		scale = 1
	}
	binary.LittleEndian.PutUint32(r[0:], math.Float32bits(px))
	binary.LittleEndian.PutUint32(r[4:], math.Float32bits(py))
	binary.LittleEndian.PutUint32(r[8:], math.Float32bits(pz))
	binary.LittleEndian.PutUint32(r[12:], math.Float32bits(scale))

	q := inst.Rotation
	if q == (math3d.Quat{}) || !finite(q.X) || !finite(q.Y) || !finite(q.Z) || !finite(q.W) {
		q = math3d.QuatIdentity()
	} else {
		q = q.Norm()
	}
	binary.LittleEndian.PutUint32(r[16:], math.Float32bits(q.X))
	binary.LittleEndian.PutUint32(r[20:], math.Float32bits(q.Y))
	binary.LittleEndian.PutUint32(r[24:], math.Float32bits(q.Z))
	binary.LittleEndian.PutUint32(r[28:], math.Float32bits(q.W))

	fade := inst.Fade
	if !finite(fade) || fade <= 0 || fade >= 1 {
		fade = 1
	}
	var invert float32
	if inst.DitherInvert && fade < 1 {
		invert = 1
	}
	binary.LittleEndian.PutUint32(r[32:], math.Float32bits(fade))
	binary.LittleEndian.PutUint32(r[36:], math.Float32bits(invert))
	binary.LittleEndian.PutUint32(r[40:], 0)
	binary.LittleEndian.PutUint32(r[44:], 0)

	c := uint32(inst.Tint)
	if c == 0 {
		c = 0xffffffff
	}
	r[48] = byte(c >> 24)
	r[49] = byte(c >> 16)
	r[50] = byte(c >> 8)
	r[51] = byte(c)
}

// ImpostorAtlasBindGroupLayout creates the canonical @group(1) bind group layout shared by every [GPUImpostorAtlas] and [ImpostorRenderer].
func ImpostorAtlasBindGroupLayout(cx *core.Scope, dev *gpu.Device) (*gpu.BindGroupLayout, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidImpostor)
	}
	return dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: "render3d.impostor.atlas",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
}

// ImpostorAtlasUpload configures [NewGPUImpostorAtlas].
type ImpostorAtlasUpload struct {
	// Label names GPU textures, buffers, and bind groups in capture tools.
	Label string
	// AlphaCutoff sets the alpha cutout coverage threshold in (0, 1]; zero defaults to [DefaultImpostorAlphaCutoff] (0.5).
	AlphaCutoff float32
	// ParallaxScale scales depth-parallax UV offset in [0, 2]; zero defaults to 1.0 unless DisableParallax is true.
	ParallaxScale float32
	// DisableParallax sets depth-parallax UV offset to 0.
	DisableParallax bool
	// Retained keeps CPU shadow copies so GPU resources recover across device loss.
	Retained bool
}

// GPUImpostorAtlas owns the uploaded GPU textures, linear-clamp sampler, metadata uniform, and bind group for one baked [ImpostorAtlas].
type GPUImpostorAtlas struct {
	cx           *core.Scope
	baseScope    *core.Scope
	albedo       *GPUTexture
	normalDepth  *GPUTexture
	material     *GPUTexture
	sampler      *GPUSampler
	uniformBuf   *gpu.Buffer
	layout       *gpu.BindGroupLayout
	group        *gpu.BindGroup
	mode         ImpostorMode
	gridSize     int
	cellSize     int
	boundsCenter math3d.Vec3
	boundsRadius float32
	trackID      uint64
	closed       bool
}

// NewGPUImpostorAtlas uploads a baked [ImpostorAtlas] onto dev, owned by cx.
// Pass a shared layout from [ImpostorAtlasBindGroupLayout] (or nil to create one owned by the atlas).
func NewGPUImpostorAtlas(cx *core.Scope, dev *gpu.Device, layout *gpu.BindGroupLayout, atlas *ImpostorAtlas, opts ImpostorAtlasUpload) (*GPUImpostorAtlas, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidImpostor)
	}
	if err := atlas.Validate(); err != nil {
		return nil, err
	}
	if !finite(opts.AlphaCutoff) || opts.AlphaCutoff < 0 || opts.AlphaCutoff > 1 {
		return nil, fmt.Errorf("%w: AlphaCutoff = %v must be finite in [0, 1]", ErrInvalidImpostor, opts.AlphaCutoff)
	}
	if !finite(opts.ParallaxScale) || opts.ParallaxScale < 0 || opts.ParallaxScale > 2 {
		return nil, fmt.Errorf("%w: ParallaxScale = %v must be finite in [0, 2]", ErrInvalidImpostor, opts.ParallaxScale)
	}

	cutoff := opts.AlphaCutoff
	if cutoff == 0 {
		cutoff = DefaultImpostorAlphaCutoff
	}
	parallax := opts.ParallaxScale
	if opts.DisableParallax {
		parallax = 0
	} else if parallax == 0 {
		parallax = 1
	}

	label := opts.Label
	if label == "" {
		label = "render3d.impostor.atlas"
	}

	baseScope := childScope(cx)
	g := &GPUImpostorAtlas{
		cx:           cx,
		baseScope:    baseScope,
		mode:         atlas.Mode,
		gridSize:     atlas.GridSize,
		cellSize:     atlas.CellSize,
		boundsCenter: atlas.BoundsCenter,
		boundsRadius: atlas.BoundsRadius,
	}
	cleanup := func(err error) (*GPUImpostorAtlas, error) {
		_ = g.Close()
		return nil, err
	}

	var err error
	g.albedo, err = UploadTexture(baseScope, dev, atlas.Albedo, TextureUpload{
		Label:    label + ".albedo",
		SRGB:     true,
		Retained: opts.Retained,
	})
	if err != nil {
		return cleanup(err)
	}
	setGPUResourceOwner(g.albedo.trackID, impostorResourceOwner)

	g.normalDepth, err = UploadTexture(baseScope, dev, atlas.NormalDepth, TextureUpload{
		Label:    label + ".normal_depth",
		Retained: opts.Retained,
	})
	if err != nil {
		return cleanup(err)
	}
	setGPUResourceOwner(g.normalDepth.trackID, impostorResourceOwner)

	if atlas.Material != nil {
		g.material, err = UploadTexture(baseScope, dev, atlas.Material, TextureUpload{
			Label:    label + ".material",
			Retained: opts.Retained,
		})
	} else {
		g.material, err = UploadTexturePixels(baseScope, dev, PixelBuffer{
			Width: 1, Height: 1, Format: gpu.FormatRGBA8Unorm,
			Pixels: []byte{204, 0, 255, 255},
		}, TextureUpload{
			Label:    label + ".material_default",
			Retained: opts.Retained,
		})
	}
	if err != nil {
		return cleanup(err)
	}
	setGPUResourceOwner(g.material.trackID, impostorResourceOwner)

	sampOpts := SamplerLinearClamp()
	sampOpts.Label = label + ".sampler"
	sampOpts.Retained = opts.Retained
	g.sampler, err = NewGPUSampler(baseScope, dev, sampOpts)
	if err != nil {
		return cleanup(err)
	}

	var uBytes [ImpostorAtlasUniformSize]byte
	encodeImpostorAtlasUniform(uBytes[:], atlas, cutoff, parallax)
	g.uniformBuf, err = dev.CreateBuffer(baseScope, gpu.BufferDesc{
		Label:    label + ".uniform",
		Size:     ImpostorAtlasUniformSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Data:     uBytes[:],
		Retained: opts.Retained,
	})
	if err != nil {
		return cleanup(err)
	}
	g.trackID = trackGPUResource(baseScope, GPUResource{
		Label: label + ".uniform",
		Kind:  GPUResourceBuffer,
		Bytes: g.uniformBuf.Size(),
		Owner: impostorResourceOwner,
	})

	useLayout := layout
	if useLayout == nil {
		g.layout, err = ImpostorAtlasBindGroupLayout(baseScope, dev)
		if err != nil {
			return cleanup(err)
		}
		useLayout = g.layout
	} else if !useLayout.Valid() {
		return cleanup(gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid impostor atlas bind group layout"})
	}

	g.group, err = dev.CreateBindGroupDesc(baseScope, gpu.BindGroupDesc{
		Label:  label + ".group",
		Layout: useLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: g.uniformBuf, Size: ImpostorAtlasUniformSize},
			{Binding: 1, Texture: g.albedo.Texture()},
			{Binding: 2, Texture: g.normalDepth.Texture()},
			{Binding: 3, Texture: g.material.Texture()},
			{Binding: 4, Sampler: g.sampler.Sampler()},
		},
	})
	if err != nil {
		return cleanup(err)
	}

	if cx != nil {
		cx.Cleanup(func() {
			_ = g.Close()
		})
	}
	return g, nil
}

func encodeImpostorAtlasUniform(dst []byte, atlas *ImpostorAtlas, alphaCutoff, parallaxScale float32) {
	putF32 := func(off int, v float32) {
		binary.LittleEndian.PutUint32(dst[off:], math.Float32bits(v))
	}
	putF32(0, atlas.BoundsCenter.X)
	putF32(4, atlas.BoundsCenter.Y)
	putF32(8, atlas.BoundsCenter.Z)
	putF32(12, atlas.BoundsRadius)

	putF32(16, float32(atlas.GridSize))
	putF32(20, 1.0/float32(atlas.GridSize))
	putF32(24, 0.5/float32(atlas.CellSize))
	putF32(28, float32(atlas.Mode))

	putF32(32, alphaCutoff)
	putF32(36, parallaxScale)
	putF32(40, 0)
	putF32(44, 0)

	putF32(48, 0)
	putF32(52, 0)
	putF32(56, 0)
	putF32(60, 0)
}

// Valid reports whether all GPU textures, buffers, and bind groups of g are live and its owning scope is not disposed.
func (g *GPUImpostorAtlas) Valid() bool {
	return g != nil && !g.closed &&
		(g.cx == nil || !g.cx.Disposed()) &&
		g.albedo.Valid() &&
		g.normalDepth.Valid() &&
		g.material.Valid() &&
		g.sampler.Valid() &&
		g.uniformBuf != nil && g.uniformBuf.Valid() &&
		g.group != nil && g.group.Valid()
}

// BindGroup returns the @group(1) GPU bind group for g, or nil when invalid.
func (g *GPUImpostorAtlas) BindGroup() *gpu.BindGroup {
	if !g.Valid() {
		return nil
	}
	return g.group
}

// BoundsCenter returns the baked object-space bounding sphere center.
func (g *GPUImpostorAtlas) BoundsCenter() math3d.Vec3 {
	if g == nil {
		return math3d.Vec3Zero()
	}
	return g.boundsCenter
}

// BoundsRadius returns the baked object-space bounding sphere radius.
func (g *GPUImpostorAtlas) BoundsRadius() float32 {
	if g == nil {
		return 0
	}
	return g.boundsRadius
}

// Mode returns the octahedral projection mode of g.
func (g *GPUImpostorAtlas) Mode() ImpostorMode {
	if g == nil {
		return ImpostorHemiOctahedral
	}
	return g.mode
}

// GridSize returns the NxN view grid dimension of g.
func (g *GPUImpostorAtlas) GridSize() int {
	if g == nil {
		return 0
	}
	return g.gridSize
}

// CellSize returns the pixel dimension of each view cell in g.
func (g *GPUImpostorAtlas) CellSize() int {
	if g == nil {
		return 0
	}
	return g.cellSize
}

// Close releases all GPU resources owned by g idempotently.
func (g *GPUImpostorAtlas) Close() error {
	if g == nil || g.closed {
		return nil
	}
	g.closed = true
	untrackGPUResource(g.trackID)
	g.trackID = 0

	var err error
	if g.group != nil {
		err = errors.Join(err, g.group.Close())
		g.group = nil
	}
	if g.layout != nil {
		err = errors.Join(err, g.layout.Close())
		g.layout = nil
	}
	if g.uniformBuf != nil {
		err = errors.Join(err, g.uniformBuf.Close())
		g.uniformBuf = nil
	}
	if g.sampler != nil {
		err = errors.Join(err, g.sampler.Close())
		g.sampler = nil
	}
	if g.material != nil {
		err = errors.Join(err, g.material.Close())
		g.material = nil
	}
	if g.normalDepth != nil {
		err = errors.Join(err, g.normalDepth.Close())
		g.normalDepth = nil
	}
	if g.albedo != nil {
		err = errors.Join(err, g.albedo.Close())
		g.albedo = nil
	}
	disposeScope(g.baseScope)
	g.baseScope = nil
	return err
}

// ImpostorDrawParams supplies per-draw camera, lighting, hemisphere/IBL, fog, and tone-mapping settings to [ImpostorRenderer.Draw].
type ImpostorDrawParams struct {
	// Camera is the active scene camera (required if CameraUniform is all-zero).
	Camera *scene3d.Camera
	// CameraUniform optionally overrides Camera when Camera is nil.
	CameraUniform CameraUniform
	// Lights provides scene ambient and directional lights (up to 4 directional lights are evaluated).
	Lights LightRig
	// Fog configures optional distance and height fog matching [FogWGSL].
	Fog Fog
	// HemisphereSky is the linear RGB sky hemisphere color for ambient/IBL shading.
	HemisphereSky math3d.Vec3
	// HemisphereGround is the linear RGB ground hemisphere color for ambient/IBL shading.
	HemisphereGround math3d.Vec3
	// HemisphereIntensity scales hemisphere diffuse lighting; zero disables hemisphere contribution.
	HemisphereIntensity float32
	// IBLIntensity scales approximate hemisphere/specular IBL shading.
	IBLIntensity float32
	// Exposure multiplies linear radiance before tone mapping; <= 0 defaults to 1.
	Exposure float32
	// ToneMap selects optional tone mapping before sRGB output (0 = none/clamp, 1 = Reinhard, 2 = ACES).
	ToneMap uint8
	// Unlit bypasses PBR lighting and outputs tinted albedo directly (still applying fog and Bayer fade).
	Unlit bool
	// AlphaCutoffOverride optionally overrides the atlas's alpha cutoff when in (0, 1].
	AlphaCutoffOverride float32
}

// ImpostorRendererOptions configures [NewImpostorRenderer].
type ImpostorRendererOptions struct {
	// Label names GPU buffers, layouts, and pipelines in capture tools.
	Label string
	// ColorFormat sets the color attachment format; zero defaults to dev.SurfaceFormat() (or FormatRGBA8Unorm).
	ColorFormat gpu.TextureFormat
	// DepthFormat enables depth testing and depth writes when non-zero (e.g. gpu.FormatDepth24Plus).
	DepthFormat gpu.TextureFormat
	// DepthCompare overrides the depth comparison function; zero defaults to CompareLess (or CompareGreater when ReversedZ is true).
	DepthCompare gpu.CompareFunc
	// ReversedZ selects reversed-Z depth comparison when DepthCompare is zero.
	ReversedZ bool
	// LinearOutput skips sRGB encoding (automatically enabled when ColorFormat.IsSRGB() is true).
	LinearOutput bool
	// SampleCount sets the MSAA sample count (0 or 1 = single-sampled; 2 or 4 = MSAA).
	SampleCount int
	// InitialCapacity sets the initial instance buffer capacity; zero defaults to 256.
	InitialCapacity int
	// Retained keeps CPU shadow copies for automatic recovery across device loss.
	Retained bool
}

// Validate checks that every option in o is supported. Errors wrap [ErrInvalidImpostor].
func (o ImpostorRendererOptions) Validate() error {
	if o.ColorFormat != gpu.FormatUndefined && (o.ColorFormat.IsDepthStencil() || o.ColorFormat.IsCompressed()) {
		return fmt.Errorf("%w: unsupported ColorFormat %s", ErrInvalidImpostor, o.ColorFormat)
	}
	if o.DepthFormat != gpu.FormatUndefined && !o.DepthFormat.IsDepthStencil() {
		return fmt.Errorf("%w: DepthFormat %s is not a depth format", ErrInvalidImpostor, o.DepthFormat)
	}
	if o.SampleCount != 0 && o.SampleCount != 1 && o.SampleCount != 2 && o.SampleCount != 4 {
		return fmt.Errorf("%w: SampleCount %d must be 0, 1, 2, or 4", ErrInvalidImpostor, o.SampleCount)
	}
	if o.InitialCapacity < 0 {
		return fmt.Errorf("%w: InitialCapacity %d must be non-negative", ErrInvalidImpostor, o.InitialCapacity)
	}
	return nil
}

// ImpostorWGSL is the portable instanced octahedral impostor WGSL shader module.
//
// Bind groups:
//   - @group(0) @binding(0): dynamic-offset ImpostorFrameUniform (camera, lights, hemisphere/IBL, fog)
//   - @group(1) @binding(0..4): [GPUImpostorAtlas] (atlas uniform, albedo, normal+depth, material, sampler)
//
// Vertex buffers:
//   - slot 0: [BillboardQuadVertexLayout] (unit quad [-0.5, 0.5]^2, UVs [0, 1]^2)
//   - slot 1: [ImpostorInstanceVertexLayout] (52-byte per-instance records)
const ImpostorWGSL = linearToSRGBWGSL + PBRReflectWGSL + FogWGSL + `
struct ImpostorFrameUniform {
	view: mat4x4<f32>,
	proj: mat4x4<f32>,
	view_proj: mat4x4<f32>,
	eye: vec4<f32>,
	ambient_ibl: vec4<f32>,
	hemi_sky: vec4<f32>,
	hemi_ground: vec4<f32>,
	dir_to_light: array<vec4<f32>, 4>,
	dir_color: array<vec4<f32>, 4>,
	fog_color_opacity: vec4<f32>,
	fog_distance_params: vec4<f32>,
	fog_height_params: vec4<f32>,
	flags: vec4<f32>,
}

struct ImpostorAtlasUniform {
	bounds_center_radius: vec4<f32>,
	grid_params: vec4<f32>,
	shading_params: vec4<f32>,
	reserved: vec4<f32>,
}

@group(0) @binding(0) var<uniform> imp_frame: ImpostorFrameUniform;
@group(1) @binding(0) var<uniform> imp_atlas: ImpostorAtlasUniform;
@group(1) @binding(1) var imp_albedo_tex: texture_2d<f32>;
@group(1) @binding(2) var imp_normal_depth_tex: texture_2d<f32>;
@group(1) @binding(3) var imp_material_tex: texture_2d<f32>;
@group(1) @binding(4) var imp_samp: sampler;

fn imp_srgb_to_linear_ch(c: f32) -> f32 {
	let v = clamp(c, 0.0, 1.0);
	if (v <= 0.04045) {
		return v / 12.92;
	}
	return pow((v + 0.055) / 1.055, 2.4);
}

fn imp_srgb_to_linear(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		imp_srgb_to_linear_ch(rgb.x),
		imp_srgb_to_linear_ch(rgb.y),
		imp_srgb_to_linear_ch(rgb.z),
	);
}

fn imp_safe_norm(v: vec3<f32>, fallback: vec3<f32>) -> vec3<f32> {
	let l2 = dot(v, v);
	if (l2 > 1e-12) {
		return v / sqrt(l2);
	}
	return fallback;
}

fn imp_quat_rotate(q: vec4<f32>, v: vec3<f32>) -> vec3<f32> {
	let t = 2.0 * cross(q.xyz, v);
	return v + q.w * t + cross(q.xyz, t);
}

fn imp_sign_not_zero(v: f32) -> f32 {
	if (v < 0.0) {
		return -1.0;
	}
	return 1.0;
}

struct ImpostorBasis {
	right: vec3<f32>,
	up: vec3<f32>,
	forward: vec3<f32>,
}

fn imp_view_basis(dir_in: vec3<f32>) -> ImpostorBasis {
	let d = imp_safe_norm(dir_in, vec3<f32>(0.0, 0.0, 1.0));
	var ref_up = vec3<f32>(0.0, 1.0, 0.0);
	if (abs(d.y) >= 0.999) {
		if (d.y >= 0.0) {
			ref_up = vec3<f32>(0.0, 0.0, -1.0);
		} else {
			ref_up = vec3<f32>(0.0, 0.0, 1.0);
		}
	}
	let r = imp_safe_norm(cross(ref_up, d), vec3<f32>(1.0, 0.0, 0.0));
	let u = imp_safe_norm(cross(d, r), vec3<f32>(0.0, 1.0, 0.0));
	return ImpostorBasis(r, u, d);
}

fn imp_oct_encode(dir: vec3<f32>, mode: f32) -> vec2<f32> {
	if (mode < 0.5) {
		let y = max(dir.y, 0.0);
		let s = abs(dir.x) + y + abs(dir.z);
		if (s <= 1e-12) {
			return vec2<f32>(0.5, 0.5);
		}
		let ox = dir.x / s;
		let oz = dir.z / s;
		let u = ox + oz;
		let v = ox - oz;
		return clamp(vec2<f32>(u * 0.5 + 0.5, v * 0.5 + 0.5), vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
	}
	let s = abs(dir.x) + abs(dir.y) + abs(dir.z);
	if (s <= 1e-12) {
		return vec2<f32>(0.5, 0.5);
	}
	var ox = dir.x / s;
	let oy = dir.y / s;
	var oz = dir.z / s;
	if (oy < 0.0) {
		let fx = (1.0 - abs(oz)) * imp_sign_not_zero(ox);
		let fz = (1.0 - abs(ox)) * imp_sign_not_zero(oz);
		ox = fx;
		oz = fz;
	}
	return clamp(vec2<f32>(ox * 0.5 + 0.5, oz * 0.5 + 0.5), vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
}

fn imp_oct_decode(uv_in: vec2<f32>, mode: f32) -> vec3<f32> {
	let uv = clamp(uv_in, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
	if (mode < 0.5) {
		let su = uv.x * 2.0 - 1.0;
		let sv = uv.y * 2.0 - 1.0;
		let ox = 0.5 * (su + sv);
		let oz = 0.5 * (su - sv);
		let oy = max(0.0, 1.0 - abs(ox) - abs(oz));
		return imp_safe_norm(vec3<f32>(ox, oy, oz), vec3<f32>(0.0, 1.0, 0.0));
	}
	var ox = uv.x * 2.0 - 1.0;
	var oz = uv.y * 2.0 - 1.0;
	let oy = 1.0 - abs(ox) - abs(oz);
	if (oy < 0.0) {
		let fx = (1.0 - abs(oz)) * imp_sign_not_zero(ox);
		let fz = (1.0 - abs(ox)) * imp_sign_not_zero(oz);
		ox = fx;
		oz = fz;
	}
	return imp_safe_norm(vec3<f32>(ox, oy, oz), vec3<f32>(0.0, 1.0, 0.0));
}

fn imp_bayer_threshold(frag_xy: vec2<f32>) -> f32 {
	let p = vec2<u32>(u32(max(floor(frag_xy.x), 0.0)), u32(max(floor(frag_xy.y), 0.0)));
	let x = p.x & 3u;
	let y = p.y & 3u;
	var row = vec4<f32>(0.0, 8.0, 2.0, 10.0);
	if (y == 1u) {
		row = vec4<f32>(12.0, 4.0, 14.0, 6.0);
	} else if (y == 2u) {
		row = vec4<f32>(3.0, 11.0, 1.0, 9.0);
	} else if (y == 3u) {
		row = vec4<f32>(15.0, 7.0, 13.0, 5.0);
	}
	var b: f32 = row.x;
	if (x == 1u) {
		b = row.y;
	} else if (x == 2u) {
		b = row.z;
	} else if (x == 3u) {
		b = row.w;
	}
	return (b + 0.5) / 16.0;
}

fn imp_fog_camera_pos(world_pos: vec3<f32>) -> vec3<f32> {
	if (imp_frame.eye.w > 0.5) {
		return imp_frame.eye.xyz;
	}
	let view_pos = imp_frame.view * vec4<f32>(world_pos, 1.0);
	return world_pos + imp_frame.eye.xyz * max(-view_pos.z, 0.0);
}

fn imp_tonemap(c: vec3<f32>, mode: f32) -> vec3<f32> {
	let x = max(c, vec3<f32>(0.0, 0.0, 0.0));
	if (mode > 1.5) {
		// ACES filmic approximation.
		let a = 2.51;
		let b = 0.03;
		let cc = 2.43;
		let d = 0.59;
		let e = 0.14;
		return clamp((x * (a * x + b)) / (x * (cc * x + d) + e), vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
	}
	if (mode > 0.5) {
		return x / (vec3<f32>(1.0, 1.0, 1.0) + x);
	}
	return x;
}

struct ImpostorCellSample {
	albedo: vec4<f32>,
	normal: vec3<f32>,
	mat: vec3<f32>,
}

fn imp_sample_cell(cell_xy: vec2<f32>, p0: vec3<f32>, view_dir: vec3<f32>, grid_size: f32, inv_grid: f32, half_texel: f32, mode: f32, parallax_scale: f32) -> ImpostorCellSample {
	let max_idx = max(grid_size - 1.0, 1.0);
	let cell_dir = imp_oct_decode(cell_xy / max_idx, mode);
	let basis = imp_view_basis(cell_dir);

	let v_dot_d = max(dot(view_dir, basis.forward), 0.15);
	let z0 = -dot(p0, basis.forward) / v_dot_d;
	let pm = p0 + view_dir * z0;

	let uv0 = vec2<f32>(
		0.5 + 0.5 * dot(pm, basis.right),
		0.5 - 0.5 * dot(pm, basis.up),
	);
	let uv0_clamped = clamp(uv0, vec2<f32>(half_texel, half_texel), vec2<f32>(1.0 - half_texel, 1.0 - half_texel));
	let atlas_uv0 = (cell_xy + uv0_clamped) * inv_grid;

	var uv1 = uv0;
	if (parallax_scale > 0.0) {
		let depth0 = textureSampleLevel(imp_normal_depth_tex, imp_samp, atlas_uv0, 0.0).a;
		let h = (0.5 - depth0) * 2.0 * parallax_scale;
		let dz = clamp(h / max(dot(view_dir, basis.forward), 0.25), -1.0, 1.0);
		let p1 = pm + view_dir * dz;
		uv1 = vec2<f32>(
			0.5 + 0.5 * dot(p1, basis.right),
			0.5 - 0.5 * dot(p1, basis.up),
		);
	}

	if (uv1.x < 0.0 || uv1.x > 1.0 || uv1.y < 0.0 || uv1.y > 1.0) {
		return ImpostorCellSample(
			vec4<f32>(0.0, 0.0, 0.0, 0.0),
			basis.forward,
			vec3<f32>(0.8, 0.0, 1.0),
		);
	}

	let uv1_clamped = clamp(uv1, vec2<f32>(half_texel, half_texel), vec2<f32>(1.0 - half_texel, 1.0 - half_texel));
	let atlas_uv1 = (cell_xy + uv1_clamped) * inv_grid;
	let alb = textureSampleLevel(imp_albedo_tex, imp_samp, atlas_uv1, 0.0);
	let nd = textureSampleLevel(imp_normal_depth_tex, imp_samp, atlas_uv1, 0.0);
	let mat = textureSampleLevel(imp_material_tex, imp_samp, atlas_uv1, 0.0);
	let n_obj = imp_safe_norm(nd.xyz * 2.0 - vec3<f32>(1.0, 1.0, 1.0), basis.forward);
	return ImpostorCellSample(alb, n_obj, mat.xyz);
}

struct ImpostorVertexIn {
	@location(0) quad_pos: vec2<f32>,
	@location(1) quad_uv: vec2<f32>,
	@location(2) pos_scale: vec4<f32>,
	@location(3) rot: vec4<f32>,
	@location(4) fade_flags: vec4<f32>,
	@location(5) tint: vec4<f32>,
}

struct ImpostorVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) local_uv: vec2<f32>,
	@location(1) world_pos: vec3<f32>,
	@location(2) view_dir_local: vec3<f32>,
	@location(3) inst_rot: vec4<f32>,
	@location(4) tint_fade: vec4<f32>,
	@location(5) quad_right: vec3<f32>,
	@location(6) quad_up: vec3<f32>,
	@location(7) flags: vec2<f32>,
}

@vertex
fn vs_main(in: ImpostorVertexIn) -> ImpostorVertexOut {
	let pos = in.pos_scale.xyz;
	let scale = max(in.pos_scale.w, 1e-6);
	let rot = in.rot;
	let inv_rot = vec4<f32>(-rot.xyz, rot.w);

	let center_local = imp_atlas.bounds_center_radius.xyz;
	let radius = imp_atlas.bounds_center_radius.w;
	let center_world = pos + imp_quat_rotate(rot, center_local * scale);

	let cam_back = imp_safe_norm(vec3<f32>(imp_frame.view[0][2], imp_frame.view[1][2], imp_frame.view[2][2]), vec3<f32>(0.0, 0.0, 1.0));
	let to_cam_world = imp_safe_norm(imp_frame.eye.xyz - center_world * imp_frame.eye.w, cam_back);
	let view_dir_local = imp_safe_norm(imp_quat_rotate(inv_rot, to_cam_world), vec3<f32>(0.0, 0.0, 1.0));

	let basis = imp_view_basis(view_dir_local);
	let local_offset = basis.right * (in.quad_pos.x * 2.0 * radius) + basis.up * (in.quad_pos.y * 2.0 * radius);
	let local_pos = center_local + local_offset;
	let world_pos = pos + imp_quat_rotate(rot, local_pos * scale);

	var out: ImpostorVertexOut;
	out.clip = imp_frame.view_proj * vec4<f32>(world_pos, 1.0);
	out.local_uv = in.quad_uv;
	out.world_pos = world_pos;
	out.view_dir_local = view_dir_local;
	out.inst_rot = rot;
	out.tint_fade = vec4<f32>(imp_srgb_to_linear(in.tint.rgb), clamp(in.fade_flags.x * in.tint.a, 0.0, 1.0));
	out.quad_right = basis.right;
	out.quad_up = basis.up;
	out.flags = vec2<f32>(in.fade_flags.y, scale);
	return out;
}

@fragment
fn fs_main(in: ImpostorVertexOut) -> @location(0) vec4<f32> {
	let fade = in.tint_fade.a;
	if (fade <= 0.0) {
		discard;
	}
	if (fade < 1.0) {
		let bayer = imp_bayer_threshold(in.clip.xy);
		if (in.flags.x > 0.5) {
			if (bayer < 1.0 - fade) {
				discard;
			}
		} else {
			if (fade <= bayer) {
				discard;
			}
		}
	}

	let grid_size = imp_atlas.grid_params.x;
	let inv_grid = imp_atlas.grid_params.y;
	let half_texel = imp_atlas.grid_params.z;
	let mode = imp_atlas.grid_params.w;
	let parallax_scale = imp_atlas.shading_params.y;

	let view_dir = imp_safe_norm(in.view_dir_local, vec3<f32>(0.0, 0.0, 1.0));
	let ndc_x = in.local_uv.x * 2.0 - 1.0;
	let ndc_y = 1.0 - in.local_uv.y * 2.0;
	let p0 = in.quad_right * ndc_x + in.quad_up * ndc_y;

	let oct_uv = imp_oct_encode(view_dir, mode);
	let max_idx = max(grid_size - 1.0, 1.0);
	let gpos = oct_uv * max_idx;
	let cell_base = clamp(floor(gpos), vec2<f32>(0.0, 0.0), vec2<f32>(max_idx - 1.0, max_idx - 1.0));
	let f = clamp(gpos - cell_base, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));

	var c0 = cell_base;
	var c1 = cell_base + vec2<f32>(1.0, 0.0);
	var c2 = cell_base + vec2<f32>(1.0, 1.0);
	var w0 = 1.0 - f.x;
	var w1 = f.x - f.y;
	var w2 = f.y;
	if (f.x < f.y) {
		c1 = cell_base + vec2<f32>(0.0, 1.0);
		w0 = 1.0 - f.y;
		w1 = f.y - f.x;
		w2 = f.x;
	}

	let s0 = imp_sample_cell(c0, p0, view_dir, grid_size, inv_grid, half_texel, mode, parallax_scale);
	let s1 = imp_sample_cell(c1, p0, view_dir, grid_size, inv_grid, half_texel, mode, parallax_scale);
	let s2 = imp_sample_cell(c2, p0, view_dir, grid_size, inv_grid, half_texel, mode, parallax_scale);

	let aw0 = w0 * s0.albedo.a;
	let aw1 = w1 * s1.albedo.a;
	let aw2 = w2 * s2.albedo.a;
	let alpha = aw0 + aw1 + aw2;

	var cutoff = imp_atlas.shading_params.x;
	if (imp_frame.flags.w > 0.0) {
		cutoff = imp_frame.flags.w;
	}
	if (alpha < cutoff) {
		discard;
	}

	let inv_alpha = 1.0 / max(alpha, 1e-4);
	let albedo = ((s0.albedo.rgb * aw0 + s1.albedo.rgb * aw1 + s2.albedo.rgb * aw2) * inv_alpha) * in.tint_fade.rgb;
	let n_obj = imp_safe_norm(s0.normal * aw0 + s1.normal * aw1 + s2.normal * aw2, view_dir);
	let mat_blend = (s0.mat * aw0 + s1.mat * aw1 + s2.mat * aw2) * inv_alpha;
	let roughness = clamp(mat_blend.x, 0.045, 1.0);
	let metallic = clamp(mat_blend.y, 0.0, 1.0);
	let ao = clamp(mat_blend.z, 0.0, 1.0);

	var rgb = albedo;
	if (imp_frame.flags.y < 3.5) {
		// Lit mode (flags.y >= 4.0 indicates unlit).
		let world_n = imp_safe_norm(imp_quat_rotate(in.inst_rot, n_obj), vec3<f32>(0.0, 1.0, 0.0));
		let cam_back = imp_safe_norm(vec3<f32>(imp_frame.view[0][2], imp_frame.view[1][2], imp_frame.view[2][2]), vec3<f32>(0.0, 0.0, 1.0));
		let v_world = imp_safe_norm(imp_frame.eye.xyz - in.world_pos * imp_frame.eye.w, cam_back);

		let hemi_t = clamp(world_n.y * 0.5 + 0.5, 0.0, 1.0);
		let hemi_col = mix(imp_frame.hemi_ground.xyz, imp_frame.hemi_sky.xyz, hemi_t) * imp_frame.hemi_sky.w;
		var lo = (imp_frame.ambient_ibl.xyz + hemi_col) * (albedo * (1.0 - metallic)) * ao;

		let ibl_int = imp_frame.ambient_ibl.w;
		if (ibl_int > 0.0) {
			let refl = reflect(-v_world, world_n);
			let refl_t = clamp(refl.y * 0.5 + 0.5, 0.0, 1.0);
			let env_spec = mix(imp_frame.hemi_ground.xyz, imp_frame.hemi_sky.xyz, refl_t);
			let f0 = mix(vec3<f32>(0.04, 0.04, 0.04), albedo, metallic);
			let ndotv = clamp(dot(world_n, v_world), 0.0, 1.0);
			let one_m = 1.0 - ndotv;
			let one_m2 = one_m * one_m;
			let fresnel = f0 + (max(vec3<f32>(1.0 - roughness, 1.0 - roughness, 1.0 - roughness), f0) - f0) * (one_m2 * one_m2 * one_m);
			lo = lo + env_spec * fresnel * (ibl_int * ao);
		}

		let dir_count = u32(imp_frame.flags.z + 0.5);
		for (var di: u32 = 0u; di < 4u; di = di + 1u) {
			if (di >= dir_count) {
				break;
			}
			let dl = imp_frame.dir_to_light[di];
			if (dl.w < 0.5) {
				continue;
			}
			let l = dl.xyz;
			let ndotl = max(dot(world_n, l), 0.0);
			if (ndotl > 0.0) {
				lo = lo + pbr_brdf(world_n, v_world, l, albedo, metallic, roughness) * (imp_frame.dir_color[di].xyz * ndotl);
			}
		}
		rgb = lo;
	}

	let fog = Fog(imp_frame.fog_color_opacity, imp_frame.fog_distance_params, imp_frame.fog_height_params);
	rgb = apply_fog(rgb, imp_fog_camera_pos(in.world_pos), in.world_pos, fog);

	// flags.x output mode: 0 = UNORM display (exposure+tonemap+sRGB), 1 = sRGB display (exposure+tonemap, HW sRGB), 2 = HDR linear (raw).
	if (imp_frame.flags.x < 1.5) {
		let exposure = imp_frame.hemi_ground.w;
		var tm_mode = imp_frame.flags.y;
		if (tm_mode >= 4.0) {
			tm_mode = tm_mode - 4.0;
		}
		rgb = imp_tonemap(rgb * exposure, tm_mode);
		if (imp_frame.flags.x < 0.5) {
			rgb = linear_to_srgb(rgb);
		}
	}
	return vec4<f32>(rgb, 1.0);
}
`

type impostorRetiredBuffer struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	group   *gpu.BindGroup
	trackID uint64
}

// ImpostorRenderer draws instanced octahedral impostors in a single draw call per atlas batch,
// using a dynamic-offset frame uniform ring and deferred buffer retirement so multi-camera and
// dynamically growing draws inside one encoder never clobber uniforms or close buffers mid-encoder.
type ImpostorRenderer struct {
	cx          *core.Scope
	baseScope   *core.Scope
	dev         *gpu.Device
	label       string
	colorFormat gpu.TextureFormat
	depthFormat gpu.TextureFormat
	outputMode  float32 // 0 = UNORM display (tonemap+sRGB), 1 = sRGB display (tonemap only), 2 = HDR linear (raw)
	retained    bool

	frameLayout *gpu.BindGroupLayout
	atlasLayout *gpu.BindGroupLayout
	pipe        *gpu.Pipeline
	quadVB      *gpu.Buffer
	quadIB      *gpu.Buffer
	quadTrackVB uint64
	quadTrackIB uint64

	// Dynamic-offset frame uniform ring buffer (isolated in frameScope; retired on grow).
	frameAlign   uint64
	frameStride  uint64
	frameCap     int
	frameNext    int
	frameScope   *core.Scope
	frameBuf     *gpu.Buffer
	frameGroup   *gpu.BindGroup
	frameTrackID uint64
	frameScratch [ImpostorFrameUniformSize]byte

	// Growable per-instance vertex buffer (isolated in instScope; retired on grow).
	instScope   *core.Scope
	instBuf     *gpu.Buffer
	instCap     int
	instUsed    int
	instTrackID uint64
	instScratch []byte

	retired []impostorRetiredBuffer

	frameDrawCalls uint32
	lastInstances  uint32
	closed         bool
}

// NewImpostorRenderer creates a scope-owned instanced octahedral [ImpostorRenderer] on dev.
func NewImpostorRenderer(cx *core.Scope, dev *gpu.Device, opts ImpostorRendererOptions) (*ImpostorRenderer, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidImpostor)
	}
	if err := opts.Validate(); err != nil {
		return nil, err
	}

	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
		if colorFmt == gpu.FormatUndefined {
			colorFmt = gpu.FormatRGBA8Unorm
		}
	}
	samples := opts.SampleCount
	if samples == 0 {
		samples = 1
	}
	initCap := opts.InitialCapacity
	if initCap == 0 {
		initCap = impostorDefaultCapacity
	}
	label := opts.Label
	if label == "" {
		label = "render3d.impostor"
	}

	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	stride := ((uint64(ImpostorFrameUniformSize) + align - 1) / align) * align

	var outputMode float32
	switch {
	case opts.LinearOutput:
		outputMode = 2
	case colorFmt.IsSRGB():
		outputMode = 1
	default:
		outputMode = 0
	}

	baseScope := childScope(cx)
	r := &ImpostorRenderer{
		cx:          cx,
		baseScope:   baseScope,
		dev:         dev,
		label:       label,
		colorFormat: colorFmt,
		depthFormat: opts.DepthFormat,
		outputMode:  outputMode,
		retained:    opts.Retained,
		frameAlign:  align,
		frameStride: stride,
		instScratch: make([]byte, 0, initCap*ImpostorInstanceStride),
	}
	cleanup := func(err error) (*ImpostorRenderer, error) {
		_ = r.Close()
		return nil, err
	}

	var err error
	r.frameLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
		Label: label + ".frame.layout",
		Entries: []gpu.BindGroupLayoutEntry{{
			Binding:          0,
			Visibility:       gpu.StageVertex | gpu.StageFragment,
			Type:             gpu.BindingUniform,
			HasDynamicOffset: true,
		}},
	})
	if err != nil {
		return cleanup(err)
	}

	r.atlasLayout, err = ImpostorAtlasBindGroupLayout(baseScope, dev)
	if err != nil {
		return cleanup(err)
	}

	mod, err := compileCachedWGSL(ImpostorWGSL)
	if err != nil {
		return cleanup(err)
	}

	desc := gpu.PipelineDesc{
		Label:         label + ".pipeline",
		Layouts:       []*gpu.BindGroupLayout{r.frameLayout, r.atlasLayout},
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		VertexBuffers: []gpu.VertexBufferLayout{BillboardQuadVertexLayout(), ImpostorInstanceVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		Targets:       []gpu.ColorTargetState{{Format: colorFmt, WriteMask: gpu.ColorWriteAll}},
		SampleCount:   samples,
		Retained:      opts.Retained,
	}
	if opts.DepthFormat != gpu.FormatUndefined {
		cmpFunc := opts.DepthCompare
		if cmpFunc == 0 {
			if opts.ReversedZ {
				cmpFunc = gpu.CompareGreater
			} else {
				cmpFunc = gpu.CompareLess
			}
		}
		desc.DepthStencil = &gpu.DepthStencilState{
			Format:       opts.DepthFormat,
			DepthWrite:   true,
			DepthCompare: cmpFunc,
		}
	}
	r.pipe, err = dev.CreatePipeline(baseScope, desc)
	if err != nil {
		return cleanup(err)
	}

	r.quadVB, r.quadIB, err = makeUnitQuadBuffers(baseScope, dev, label, opts.Retained)
	if err != nil {
		return cleanup(err)
	}
	r.quadTrackVB = trackGPUResource(baseScope, GPUResource{
		Label: label + " quad verts",
		Kind:  GPUResourceBuffer,
		Bytes: r.quadVB.Size(),
		Owner: impostorResourceOwner,
	})
	r.quadTrackIB = trackGPUResource(baseScope, GPUResource{
		Label: label + " quad indices",
		Kind:  GPUResourceBuffer,
		Bytes: r.quadIB.Size(),
		Owner: impostorResourceOwner,
	})

	if err := r.allocFrameRing(impostorInitialFrameSlots); err != nil {
		return cleanup(err)
	}
	if err := r.allocInstanceBuffer(initCap); err != nil {
		return cleanup(err)
	}

	if cx != nil {
		cx.Cleanup(func() {
			_ = r.Close()
		})
	}
	return r, nil
}

func (r *ImpostorRenderer) allocFrameRing(slots int) error {
	sc := childScope(r.baseScope)
	size := uint64(slots) * r.frameStride
	buf, err := r.dev.CreateBuffer(sc, gpu.BufferDesc{
		Label:    r.label + ".frame.ring",
		Size:     size,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: r.retained,
	})
	if err != nil {
		disposeScope(sc)
		return err
	}
	bg, err := r.dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
		Label:   r.label + ".frame.group",
		Layout:  r.frameLayout,
		Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: buf, Size: ImpostorFrameUniformSize}},
	})
	if err != nil {
		_ = buf.Close()
		disposeScope(sc)
		return err
	}
	tid := trackGPUResource(sc, GPUResource{
		Label: r.label + ".frame.ring",
		Kind:  GPUResourceBuffer,
		Bytes: buf.Size(),
		Owner: impostorResourceOwner,
	})
	if r.frameBuf != nil || r.frameGroup != nil {
		r.retired = append(r.retired, impostorRetiredBuffer{
			scope:   r.frameScope,
			buf:     r.frameBuf,
			group:   r.frameGroup,
			trackID: r.frameTrackID,
		})
	}
	r.frameScope = sc
	r.frameBuf = buf
	r.frameGroup = bg
	r.frameCap = slots
	r.frameNext = 0
	r.frameTrackID = tid
	return nil
}

func (r *ImpostorRenderer) allocInstanceBuffer(capacity int) error {
	sc := childScope(r.baseScope)
	buf, err := r.dev.CreateBuffer(sc, gpu.BufferDesc{
		Label:    r.label + ".instances",
		Size:     uint64(capacity) * ImpostorInstanceStride,
		Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
		Retained: r.retained,
	})
	if err != nil {
		disposeScope(sc)
		return err
	}
	tid := trackGPUResource(sc, GPUResource{
		Label: r.label + ".instances",
		Kind:  GPUResourceBuffer,
		Bytes: buf.Size(),
		Owner: impostorResourceOwner,
	})
	if r.instBuf != nil {
		r.retired = append(r.retired, impostorRetiredBuffer{
			scope:   r.instScope,
			buf:     r.instBuf,
			trackID: r.instTrackID,
		})
	}
	r.instScope = sc
	r.instBuf = buf
	r.instCap = capacity
	r.instUsed = 0
	r.instTrackID = tid
	return nil
}

func (r *ImpostorRenderer) releaseRetired() error {
	var err error
	for i := range r.retired {
		ret := &r.retired[i]
		untrackGPUResource(ret.trackID)
		if ret.group != nil {
			err = errors.Join(err, ret.group.Close())
		}
		if ret.buf != nil {
			err = errors.Join(err, ret.buf.Close())
		}
		disposeScope(ret.scope)
		*ret = impostorRetiredBuffer{}
	}
	r.retired = r.retired[:0]
	return err
}

// AtlasLayout returns the canonical @group(1) bind group layout expected for [GPUImpostorAtlas] instances drawn by r.
func (r *ImpostorRenderer) AtlasLayout() *gpu.BindGroupLayout {
	if r == nil || r.closed {
		return nil
	}
	return r.atlasLayout
}

// BeginFrame resets the per-frame uniform and instance write cursors and releases any buffers retired by growth during the prior frame.
// Call BeginFrame once before recording draws into a new frame/encoder.
func (r *ImpostorRenderer) BeginFrame() {
	if !r.Valid() {
		return
	}
	_ = r.releaseRetired()
	r.frameNext = 0
	r.instUsed = 0
	r.frameDrawCalls = 0
	r.lastInstances = 0
}

// FrameDrawCalls returns the number of instanced draw calls recorded since the most recent [ImpostorRenderer.BeginFrame].
func (r *ImpostorRenderer) FrameDrawCalls() uint32 {
	if r == nil {
		return 0
	}
	return r.frameDrawCalls
}

// LastInstanceCount returns the number of instances recorded by the most recent [ImpostorRenderer.Draw] call.
func (r *ImpostorRenderer) LastInstanceCount() uint32 {
	if r == nil {
		return 0
	}
	return r.lastInstances
}

// InstanceCapacity returns the current GPU instance buffer capacity in instances.
func (r *ImpostorRenderer) InstanceCapacity() int {
	if r == nil {
		return 0
	}
	return r.instCap
}

// Valid reports whether r is open, its owning scope is not disposed, and all GPU resources are live.
func (r *ImpostorRenderer) Valid() bool {
	return r != nil && !r.closed &&
		(r.cx == nil || !r.cx.Disposed()) &&
		r.dev != nil && !r.dev.IsLost() &&
		r.pipe != nil && r.pipe.Valid() &&
		r.quadVB != nil && r.quadVB.Valid() &&
		r.quadIB != nil && r.quadIB.Valid() &&
		r.frameBuf != nil && r.frameBuf.Valid() &&
		r.frameGroup != nil && r.frameGroup.Valid() &&
		r.instBuf != nil && r.instBuf.Valid()
}

// Draw uploads instances and records exactly 1 instanced draw call (2 triangles per instance) into pass for atlas.
// Multiple Draw calls within the same encoder (including with different cameras, lighting, fog, or atlases, and
// dynamic instance buffer growth) remain completely isolated via dynamic-offset uniforms and deferred buffer retirement.
func (r *ImpostorRenderer) Draw(pass *gpu.RenderPass, atlas *GPUImpostorAtlas, instances []ImpostorInstance, params ImpostorDrawParams) error {
	if !r.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: impostor renderer is not valid"}
	}
	if pass == nil || len(instances) == 0 {
		return nil
	}
	if !atlas.Valid() {
		return fmt.Errorf("%w: GPU impostor atlas is not valid", ErrInvalidImpostor)
	}

	// Ensure dynamic-offset frame uniform slot capacity (retiring old buffer on grow instead of closing mid-encoder).
	if r.frameNext >= r.frameCap {
		if err := r.allocFrameRing(r.frameCap * 2); err != nil {
			return err
		}
	}
	slotOffset := uint64(r.frameNext) * r.frameStride
	r.frameNext++

	encodeImpostorFrameUniform(r.frameScratch[:], params, r.outputMode)
	r.dev.WriteBuffer(r.frameBuf, slotOffset, r.frameScratch[:])

	// Ensure contiguous room in the active instance buffer without clobbering earlier draws in the same encoder.
	n := len(instances)
	if r.instUsed+n > r.instCap {
		newCap := r.instCap * 2
		if newCap < n {
			newCap = n
		}
		if err := r.allocInstanceBuffer(newCap); err != nil {
			return err
		}
	}
	firstInstance := uint32(r.instUsed)
	byteOffset := uint64(r.instUsed) * ImpostorInstanceStride
	r.instScratch = AppendImpostorInstanceData(r.instScratch[:0], instances)
	r.dev.WriteBuffer(r.instBuf, byteOffset, r.instScratch)
	r.instUsed += n

	pass.SetPipeline(r.pipe)
	pass.SetBindGroup(ImpostorFrameGroup, r.frameGroup, uint32(slotOffset))
	pass.SetBindGroup(ImpostorAtlasGroup, atlas.BindGroup())
	pass.SetVertexBuffer(0, r.quadVB, 0)
	pass.SetVertexBuffer(1, r.instBuf, 0)
	pass.SetIndexBuffer(r.quadIB, gpu.IndexUint16, 0)
	pass.DrawIndexedInstanced(6, uint32(n), 0, 0, firstInstance)

	r.frameDrawCalls++
	r.lastInstances = uint32(n)
	return nil
}

// Close releases all GPU resources and untracks all [Resources] entries idempotently.
func (r *ImpostorRenderer) Close() error {
	if r == nil || r.closed {
		return nil
	}
	r.closed = true

	var err error
	err = errors.Join(err, r.releaseRetired())

	untrackGPUResource(r.frameTrackID)
	r.frameTrackID = 0
	untrackGPUResource(r.instTrackID)
	r.instTrackID = 0
	untrackGPUResource(r.quadTrackVB)
	r.quadTrackVB = 0
	untrackGPUResource(r.quadTrackIB)
	r.quadTrackIB = 0

	if r.frameGroup != nil {
		err = errors.Join(err, r.frameGroup.Close())
		r.frameGroup = nil
	}
	if r.frameBuf != nil {
		err = errors.Join(err, r.frameBuf.Close())
		r.frameBuf = nil
	}
	disposeScope(r.frameScope)
	r.frameScope = nil

	if r.instBuf != nil {
		err = errors.Join(err, r.instBuf.Close())
		r.instBuf = nil
	}
	disposeScope(r.instScope)
	r.instScope = nil

	if r.quadIB != nil {
		err = errors.Join(err, r.quadIB.Close())
		r.quadIB = nil
	}
	if r.quadVB != nil {
		err = errors.Join(err, r.quadVB.Close())
		r.quadVB = nil
	}
	if r.pipe != nil {
		err = errors.Join(err, r.pipe.Close())
		r.pipe = nil
	}
	if r.atlasLayout != nil {
		err = errors.Join(err, r.atlasLayout.Close())
		r.atlasLayout = nil
	}
	if r.frameLayout != nil {
		err = errors.Join(err, r.frameLayout.Close())
		r.frameLayout = nil
	}
	disposeScope(r.baseScope)
	r.baseScope = nil
	return err
}

func encodeImpostorFrameUniform(dst []byte, p ImpostorDrawParams, outputMode float32) {
	clear(dst[:ImpostorFrameUniformSize])
	camU := p.CameraUniform
	if p.Camera != nil {
		camU = NewCameraUniform(p.Camera)
	}
	camU.Encode(dst[:CameraUniformSize])

	putVec4 := func(off int, x, y, z, w float32) {
		binary.LittleEndian.PutUint32(dst[off:], math.Float32bits(finiteOr0(x)))
		binary.LittleEndian.PutUint32(dst[off+4:], math.Float32bits(finiteOr0(y)))
		binary.LittleEndian.PutUint32(dst[off+8:], math.Float32bits(finiteOr0(z)))
		binary.LittleEndian.PutUint32(dst[off+12:], math.Float32bits(finiteOr0(w)))
	}

	amb := p.Lights.Ambient.Color.Scale(max(finiteOr0(p.Lights.Ambient.Intensity), 0))
	iblInt := max(finiteOr0(p.IBLIntensity), 0)
	putVec4(208, amb.X, amb.Y, amb.Z, iblInt)

	hemiInt := max(finiteOr0(p.HemisphereIntensity), 0)
	putVec4(224, max(finiteOr0(p.HemisphereSky.X), 0), max(finiteOr0(p.HemisphereSky.Y), 0), max(finiteOr0(p.HemisphereSky.Z), 0), hemiInt)

	exposure := p.Exposure
	if !finite(exposure) || exposure <= 0 {
		exposure = 1
	}
	putVec4(240, max(finiteOr0(p.HemisphereGround.X), 0), max(finiteOr0(p.HemisphereGround.Y), 0), max(finiteOr0(p.HemisphereGround.Z), 0), exposure)

	dirCount := 0
	for i := range p.Lights.Directional {
		if dirCount >= MaxDirectionalLights {
			break
		}
		dl := p.Lights.Directional[i]
		toLight, ok := unitVec(dl.Direction.Neg())
		if !ok {
			continue
		}
		intensity := max(finiteOr0(dl.Intensity), 0)
		col := dl.Color.Scale(intensity)
		putVec4(256+dirCount*16, toLight.X, toLight.Y, toLight.Z, 1)
		putVec4(320+dirCount*16, max(col.X, 0), max(col.Y, 0), max(col.Z, 0), 0)
		dirCount++
	}

	fogU := p.Fog.Uniforms()
	fogU.Encode(dst[384:])

	tmMode := float32(p.ToneMap)
	if tmMode > 2 {
		tmMode = 2
	}
	if p.Unlit {
		tmMode += 4
	}
	cutoffOverride := float32(0)
	if finite(p.AlphaCutoffOverride) && p.AlphaCutoffOverride > 0 && p.AlphaCutoffOverride <= 1 {
		cutoffOverride = p.AlphaCutoffOverride
	}
	putVec4(432, outputMode, tmMode, float32(dirCount), cutoffOverride)
}

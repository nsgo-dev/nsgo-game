package scene3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// DecalCameraUniformSize is the byte size of the camera uniform block declared
// in [DecalWGSL] (three column-major mat4x4 matrices plus a vec4 eye point),
// matching render3d.CameraUniformSize byte-for-byte.
const DecalCameraUniformSize = 3*64 + 16

// DecalWGSL is the mobile-compatible forward-rendering WGSL shader for
// box-projected decals (#385). It uses only standard vertex/fragment stages,
// a camera uniform at @group(0) @binding(0) (layout-compatible with
// render3d.CameraWGSL), and an albedo texture + sampler at @group(1). No
// compute shaders, storage buffers, or depth-buffer readback are required, so
// it runs identically on WebGPU, Metal, Vulkan, OpenGL ES 3.0, WebGL 2, and
// NSGo's software renderer.
const DecalWGSL = `struct DecalCamera {
	view: mat4x4<f32>,
	proj: mat4x4<f32>,
	view_proj: mat4x4<f32>,
	eye: vec4<f32>,
}

@group(0) @binding(0) var<uniform> camera: DecalCamera;
@group(1) @binding(0) var albedo_tex: texture_2d<f32>;
@group(1) @binding(1) var albedo_samp: sampler;

struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) color: vec4<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
	@location(1) color: vec4<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = camera.view_proj * vec4<f32>(in.pos, 1.0);
	out.uv = in.uv;
	out.color = in.color;
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	let tex = textureSample(albedo_tex, albedo_samp, in.uv);
	let out_color = tex * in.color;
	if (out_color.a <= 0.001) {
		discard;
	}
	return out_color;
}

fn decal_srgb_to_linear(c: vec3<f32>) -> vec3<f32> {
	let lo = c / 12.92;
	let hi = pow((c + vec3<f32>(0.055)) / 1.055, vec3<f32>(2.4));
	return select(hi, lo, c <= vec3<f32>(0.04045));
}

@fragment
fn fs_main_linear(in: VertexOut) -> @location(0) vec4<f32> {
	let tex = textureSample(albedo_tex, albedo_samp, in.uv);
	let a = tex.a * in.color.a;
	if (a <= 0.001) {
		discard;
	}
	return vec4<f32>(decal_srgb_to_linear(tex.rgb) * decal_srgb_to_linear(in.color.rgb), a);
}
`

// MaxDecalLights is the number of lights [GPUDecalRenderer.WriteLights] keeps for shading normal-mapped decals; it ignores the rest.
const MaxDecalLights = 16

// decalLightsUniformSize is the byte size of the DecalLights uniform in decalReliefWGSL: ambient and counts, then MaxDecalLights lights of three vec4s each.
const decalLightsUniformSize = 32 + MaxDecalLights*48

// decalTangentLocation is the shader @location of the tangent attribute in the relief pipeline's second vertex buffer.
const decalTangentLocation = 4

// decalTangentStride is the byte size of one tangent in the relief pipeline's second vertex buffer.
const decalTangentStride = 12

// decalReliefWGSL draws a normal-mapped decal's relief over the receiver its albedo already covers. The receiver's lit color is not available to a forward overlay, so it estimates how much the normal map changes the receiver's diffuse light: the luminance of the ambient light plus every light's radiance times max(N.L, 0), with N the normal map's normal over that with the receiver's normal. The ratio, clamped to 0..2 and blended toward 1 by the decal's alpha, multiplies the color already in the target through 2x multiply blending, so the fragment writes half of it. Shadows, light masks, spot cones, specular and image-based light are left out of the estimate; with no light at all the ratio is 1.
const decalReliefWGSL = `struct DecalCamera {
	view: mat4x4<f32>,
	proj: mat4x4<f32>,
	view_proj: mat4x4<f32>,
	eye: vec4<f32>,
}

struct DecalLight {
	position_range: vec4<f32>,
	direction_local: vec4<f32>,
	radiance: vec4<f32>,
}

struct DecalLights {
	ambient: vec4<f32>,
	counts: vec4<u32>,
	lights: array<DecalLight, 16>,
}

@group(0) @binding(0) var<uniform> camera: DecalCamera;
@group(1) @binding(0) var albedo_tex: texture_2d<f32>;
@group(1) @binding(1) var albedo_samp: sampler;
@group(1) @binding(2) var normal_tex: texture_2d<f32>;
@group(1) @binding(3) var<uniform> decal_lights: DecalLights;

struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) color: vec4<f32>,
	@location(4) tangent: vec3<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) alpha: f32,
	@location(4) tangent: vec3<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = camera.view_proj * vec4<f32>(in.pos, 1.0);
	out.world_pos = in.pos;
	out.normal = in.normal;
	out.uv = in.uv;
	out.alpha = in.color.a;
	out.tangent = in.tangent;
	return out;
}

fn decal_luma(c: vec3<f32>) -> f32 {
	return dot(c, vec3<f32>(0.2126, 0.7152, 0.0722));
}

fn decal_relief_ratio(in: VertexOut) -> f32 {
	// Sampled before any branch: textureSample is only allowed in uniform control flow.
	let s = textureSample(normal_tex, albedo_samp, in.uv).xyz * 2.0 - vec3<f32>(1.0);
	let n = normalize(in.normal);
	let t_raw = in.tangent - n * dot(n, in.tangent);
	if (dot(t_raw, t_raw) < 1e-8) {
		return 1.0;
	}
	let t = normalize(t_raw);
	let b = cross(n, t);
	let bumped_raw = t * s.x + b * s.y + n * s.z;
	if (dot(bumped_raw, bumped_raw) < 1e-8) {
		return 1.0;
	}
	let bumped = normalize(bumped_raw);
	let ambient = decal_luma(decal_lights.ambient.xyz);
	var flat_e = ambient;
	var bumped_e = ambient;
	let count = min(decal_lights.counts.x, 16u);
	for (var i = 0u; i < count; i = i + 1u) {
		let li = decal_lights.lights[i];
		var l = -li.direction_local.xyz;
		var atten = 1.0;
		if (li.direction_local.w > 0.5) {
			let to_light = li.position_range.xyz - in.world_pos;
			let dist_sq = max(dot(to_light, to_light), 1e-4);
			l = to_light / sqrt(dist_sq);
			atten = 1.0 / dist_sq;
			let range = li.position_range.w;
			if (range > 0.0) {
				let ratio = sqrt(dist_sq) / range;
				let window = clamp(1.0 - ratio * ratio * ratio * ratio, 0.0, 1.0);
				atten = atten * window * window;
			}
		}
		let e = decal_luma(li.radiance.xyz) * atten;
		flat_e = flat_e + e * max(dot(n, l), 0.0);
		bumped_e = bumped_e + e * max(dot(bumped, l), 0.0);
	}
	if (flat_e <= 1e-6) {
		return 1.0;
	}
	return clamp(bumped_e / flat_e, 0.0, 2.0);
}

@fragment
fn fs_relief(in: VertexOut) -> @location(0) vec4<f32> {
	let a = textureSample(albedo_tex, albedo_samp, in.uv).a * in.alpha;
	let ratio = decal_relief_ratio(in);
	if (a <= 0.001) {
		discard;
	}
	// The target holds display-encoded color, so scale it by the ratio's display-space equivalent.
	let k = mix(1.0, pow(ratio, 1.0 / 2.2), a) * 0.5;
	return vec4<f32>(k, k, k, 1.0);
}

@fragment
fn fs_relief_linear(in: VertexOut) -> @location(0) vec4<f32> {
	let a = textureSample(albedo_tex, albedo_samp, in.uv).a * in.alpha;
	let ratio = decal_relief_ratio(in);
	if (a <= 0.001) {
		discard;
	}
	let k = mix(1.0, ratio, a) * 0.5;
	return vec4<f32>(k, k, k, 1.0);
}
`

// DecalLight is one light [GPUDecalRenderer.WriteLights] shades normal-mapped decals with.
type DecalLight struct {
	// Local is true for a light at Position whose radiance falls off with distance, as a point or spot light's does, and false for a directional light whose rays travel along Direction.
	Local bool
	// Position is a local light's world-space position.
	Position math3d.Vec3
	// Range is a local light's range: its radiance falls smoothly to zero there. 0 leaves it unbounded.
	Range float32
	// Direction is the world-space direction a directional light's rays travel; it need not be unit length.
	Direction math3d.Vec3
	// Radiance is the light's linear color times its intensity.
	Radiance math3d.Vec3
}

// DecalVertexLayout returns the vertex buffer layout matching
// [DecalGeometry.AppendVertexData] and [DecalWGSL]. Each call returns a fresh
// Attributes slice.
func DecalVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   DecalVertexStride,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x3, Offset: DecalPositionOffset, Location: DecalPositionLocation},
			{Format: gpu.VertexFloat32x3, Offset: DecalNormalOffset, Location: DecalNormalLocation},
			{Format: gpu.VertexFloat32x2, Offset: DecalUVOffset, Location: DecalUVLocation},
			{Format: gpu.VertexFloat32x4, Offset: DecalColorOffset, Location: DecalColorLocation},
		},
	}
}

// GPUDecalOptions configures [NewGPUDecalRenderer].
type GPUDecalOptions struct {
	// Label prefixes GPU resource labels in capture tools.
	Label string
	// DepthFormat is the depth attachment format of the forward render pass, or
	// gpu.FormatUndefined when drawing without a depth buffer.
	DepthFormat gpu.TextureFormat
	// ColorFormat is the color attachment format of the forward render pass. Zero uses the device surface format.
	ColorFormat gpu.TextureFormat
	// SampleCount is the color/depth attachment sample count. Zero and one use single sampling.
	SampleCount int
	// LinearOutput draws with the fs_main_linear entry point of [DecalWGSL], which decodes the sRGB texture and tint to linear color for a floating-point HDR target that is tone mapped and sRGB-encoded later. False writes them unchanged, for a target that already holds display-encoded color.
	LinearOutput bool
	// CameraLayout is an optional bind group layout for @group(0) matching
	// [DecalWGSL] (such as render3d.CameraBuffer.Layout()). When nil, the
	// renderer owns its own camera uniform buffer updated via
	// [GPUDecalRenderer.WriteCamera].
	CameraLayout *gpu.BindGroupLayout
	// Retained opts owned GPU buffers, sampler, and textures into automatic
	// recreation across GPU device loss.
	Retained bool
	// DepthBias and DepthBiasSlopeScale push decal fragments slightly closer in
	// the depth buffer in addition to Decal.Bias along the surface normal. When
	// both are zero and DepthFormat is set, defaults of -1 and -1.0 are used.
	DepthBias           int32
	DepthBiasSlopeScale float32
	// DoubleSided disables back-face culling (gpu.CullNone) when true; the
	// default false uses gpu.CullBack.
	DoubleSided bool
}

type decalTexEntry struct {
	group *gpu.BindGroup
	owned *gpu.Texture
	// tex is the bound texture, owned or not.
	tex *gpu.Texture
}

// decalNormalEntry is a normal map bound to one TextureID: the texture and the relief bind group that pairs it with the ID's albedo texture and the light uniform.
type decalNormalEntry struct {
	owned *gpu.Texture
	group *gpu.BindGroup
}

// GPUDecalRenderer draws [DecalGeometry] on the forward rendering path with
// alpha blending, depth testing without depth writes, and optional per-TextureID
// albedo textures (#385).
//
// Create it once when the GPU device is ready (in gpu.View OnReady or on a
// software device), upload projected decals with [GPUDecalRenderer.Upload], and
// call [GPUDecalRenderer.Draw] (or [GPUDecalRenderer.DrawWithCamera] when
// sharing a render3d.CameraBuffer) inside the opaque/forward render pass after
// drawing scene geometry.
type GPUDecalRenderer struct {
	cx       *core.Scope
	dev      *gpu.Device
	label    string
	retained bool

	pipeline *gpu.Pipeline

	ownCamera    bool
	camBuf       *gpu.Buffer
	camLayout    *gpu.BindGroupLayout
	camGroup     *gpu.BindGroup
	camScratch   [DecalCameraUniformSize]byte
	texLayout    *gpu.BindGroupLayout
	defaultTex   *gpu.Texture
	defaultSamp  *gpu.Sampler
	defaultGroup *gpu.BindGroup
	textures     map[uint32]decalTexEntry

	// pipeDesc is the albedo pipeline's description, from which the relief pipeline is derived the first time a normal map is uploaded.
	pipeDesc     gpu.PipelineDesc
	linear       bool
	reliefPipe   *gpu.Pipeline
	reliefLayout *gpu.BindGroupLayout
	lightBuf     *gpu.Buffer
	lightScratch [decalLightsUniformSize]byte
	normals      map[uint32]decalNormalEntry
	tb           *gpu.Buffer
	tbCap        uint64
	tanBytes     []byte

	vb         *gpu.Buffer
	ib         *gpu.Buffer
	vbCap      uint64
	ibCap      uint64
	vertBytes  []byte
	idxBytes   []byte
	idxFormat  gpu.IndexFormat
	indexCount uint32
	batches    []DecalBatch
}

// NewGPUDecalRenderer compiles [DecalWGSL] and creates the forward decal
// pipeline, default white albedo texture, sampler, and (when opts.CameraLayout
// is nil) an internal camera uniform buffer on dev, scoped to cx.
func NewGPUDecalRenderer(cx *core.Scope, dev *gpu.Device, opts GPUDecalOptions) (*GPUDecalRenderer, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "scene3d: nil device"}
	}
	label := opts.Label
	if label == "" {
		label = "scene3d.decal"
	}

	r := &GPUDecalRenderer{
		cx:       cx,
		dev:      dev,
		label:    label,
		retained: opts.Retained,
		textures: make(map[uint32]decalTexEntry),
		normals:  make(map[uint32]decalNormalEntry),
		linear:   opts.LinearOutput,
	}
	cleanupOnErr := true
	defer func() {
		if cleanupOnErr {
			_ = r.Close()
		}
	}()

	mod, err := gpu.CompileWGSL(DecalWGSL)
	if err != nil {
		return nil, fmt.Errorf("scene3d: compile decal shader: %w", err)
	}

	if opts.CameraLayout != nil {
		r.camLayout = opts.CameraLayout
	} else {
		r.ownCamera = true
		r.camBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
			Label:    label + " camera",
			Size:     DecalCameraUniformSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: opts.Retained,
		})
		if err != nil {
			return nil, err
		}
		r.camLayout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
			Label: label + " camera layout",
			Entries: []gpu.BindGroupLayoutEntry{{
				Binding:    0,
				Visibility: gpu.StageVertex | gpu.StageFragment,
				Type:       gpu.BindingUniform,
			}},
		})
		if err != nil {
			return nil, err
		}
		r.camGroup, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
			Label:  label + " camera group",
			Layout: r.camLayout,
			Entries: []gpu.BindGroupEntry{{
				Binding: 0,
				Buffer:  r.camBuf,
				Size:    DecalCameraUniformSize,
			}},
		})
		if err != nil {
			return nil, err
		}
	}

	r.texLayout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: label + " albedo layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
	if err != nil {
		return nil, err
	}

	r.defaultTex, err = dev.CreateTexture(cx, gpu.TextureDesc{
		Label:    label + " white",
		Width:    1,
		Height:   1,
		Format:   gpu.FormatRGBA8Unorm,
		Usage:    gpu.TextureSampled | gpu.TextureCopyDst,
		Retained: opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	dev.WriteTexture(
		r.defaultTex,
		gpu.TextureCopy{Texture: r.defaultTex},
		[]byte{255, 255, 255, 255},
		gpu.DataLayout{BytesPerRow: 4, RowsPerImage: 1},
	)

	r.defaultSamp, err = dev.CreateSampler(cx, gpu.SamplerDesc{
		Label:        label + " sampler",
		MinFilter:    gpu.FilterLinear,
		MagFilter:    gpu.FilterLinear,
		MipmapFilter: gpu.FilterLinear,
		AddressU:     gpu.AddressClampToEdge,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
		Retained:     opts.Retained,
	})
	if err != nil {
		return nil, err
	}

	r.defaultGroup, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  label + " default albedo",
		Layout: r.texLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Texture: r.defaultTex},
			{Binding: 1, Sampler: r.defaultSamp},
		},
	})
	if err != nil {
		return nil, err
	}

	cull := gpu.CullBack
	if opts.DoubleSided {
		cull = gpu.CullNone
	}
	fragment := "fs_main"
	if opts.LinearOutput {
		fragment = "fs_main_linear"
	}
	colorFormat := opts.ColorFormat
	if colorFormat == gpu.FormatUndefined {
		colorFormat = dev.SurfaceFormat()
	}
	desc := gpu.PipelineDesc{
		Label:         label,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: fragment},
		Layouts:       []*gpu.BindGroupLayout{r.camLayout, r.texLayout},
		VertexBuffers: []gpu.VertexBufferLayout{DecalVertexLayout()},
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: gpu.FrontCCW,
			CullMode:  cull,
		},
		Targets: []gpu.ColorTargetState{{
			Format: colorFormat,
			Blend:  gpu.BlendAlpha(),
		}},
		SampleCount: opts.SampleCount,
	}
	if opts.DepthFormat != gpu.FormatUndefined {
		depthBias := opts.DepthBias
		slopeScale := opts.DepthBiasSlopeScale
		if depthBias == 0 && slopeScale == 0 {
			depthBias = -1
			slopeScale = -1
		}
		desc.DepthStencil = &gpu.DepthStencilState{
			Format:              opts.DepthFormat,
			DepthWrite:          false,
			DepthCompare:        gpu.CompareLessEqual,
			DepthBias:           depthBias,
			DepthBiasSlopeScale: slopeScale,
		}
	}

	r.pipeline, err = dev.CreatePipeline(cx, desc)
	if err != nil {
		return nil, err
	}
	r.pipeDesc = desc

	cleanupOnErr = false
	return r, nil
}

// Pipeline returns the renderer's forward decal pipeline.
func (r *GPUDecalRenderer) Pipeline() *gpu.Pipeline {
	if r == nil {
		return nil
	}
	return r.pipeline
}

// CameraLayout returns the bind group layout used at @group(0).
func (r *GPUDecalRenderer) CameraLayout() *gpu.BindGroupLayout {
	if r == nil {
		return nil
	}
	return r.camLayout
}

// TextureLayout returns the bind group layout used at @group(1).
func (r *GPUDecalRenderer) TextureLayout() *gpu.BindGroupLayout {
	if r == nil {
		return nil
	}
	return r.texLayout
}

// IndexCount returns the number of decal triangle indices currently uploaded.
func (r *GPUDecalRenderer) IndexCount() uint32 {
	if r == nil {
		return 0
	}
	return r.indexCount
}

// WriteCamera uploads cam's view, projection, view-projection, and eye point
// to the renderer's internal camera uniform buffer. It is a no-op if the
// renderer was constructed with an external CameraLayout or if cam is nil.
func (r *GPUDecalRenderer) WriteCamera(cam *Camera) {
	if r == nil || !r.ownCamera || cam == nil || r.camBuf == nil || !r.camBuf.Valid() {
		return
	}
	view := cam.ViewMatrix()
	proj := cam.ProjMatrix()
	r.WriteCameraMatrices(view, proj, cam.Eye())
}

// WriteCameraMatrices uploads explicit view, projection, and homogeneous eye
// values to the renderer's internal camera uniform buffer.
func (r *GPUDecalRenderer) WriteCameraMatrices(view, proj math3d.Mat4, eye math3d.Vec4) {
	if r == nil || !r.ownCamera || r.camBuf == nil || !r.camBuf.Valid() {
		return
	}
	vp := proj.Mul(view)
	off := 0
	for _, m := range [...]*math3d.Mat4{&view, &proj, &vp} {
		for _, f := range m {
			putF32(r.camScratch[off:], f)
			off += 4
		}
	}
	putF32(r.camScratch[off+0:], eye.X)
	putF32(r.camScratch[off+4:], eye.Y)
	putF32(r.camScratch[off+8:], eye.Z)
	putF32(r.camScratch[off+12:], eye.W)
	r.dev.WriteBuffer(r.camBuf, 0, r.camScratch[:])
}

// SetTexture associates a caller-managed GPU texture with id so decals with
// Decal.TextureID == id sample tex. Passing nil removes the binding and reverts
// id to the default 1x1 white texture.
func (r *GPUDecalRenderer) SetTexture(id uint32, tex *gpu.Texture) error {
	if r == nil || r.dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "scene3d: nil decal renderer"}
	}
	if tex == nil {
		r.releaseTexEntry(id)
		return r.refreshReliefGroup(id)
	}
	grp, err := r.dev.CreateBindGroupDesc(r.cx, gpu.BindGroupDesc{
		Label:  fmt.Sprintf("%s albedo %d", r.label, id),
		Layout: r.texLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Texture: tex},
			{Binding: 1, Sampler: r.defaultSamp},
		},
	})
	if err != nil {
		return err
	}
	r.releaseTexEntry(id)
	r.textures[id] = decalTexEntry{group: grp, tex: tex}
	return r.refreshReliefGroup(id)
}

// UploadTextureRGBA creates a FormatRGBA8Unorm texture of dimensions
// width x height, uploads rgba (4 bytes per pixel, tightly packed), and binds
// it to id. The renderer owns and closes the created texture on replacement or
// Close.
func (r *GPUDecalRenderer) UploadTextureRGBA(id uint32, width, height uint32, rgba []byte) error {
	if r == nil || r.dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "scene3d: nil decal renderer"}
	}
	if width == 0 || height == 0 {
		return errors.New("scene3d: decal texture dimensions must be positive")
	}
	wantBytes := uint64(width) * uint64(height) * 4
	if uint64(len(rgba)) != wantBytes {
		return fmt.Errorf("scene3d: decal texture data length %d does not match %dx%d RGBA (%d bytes)", len(rgba), width, height, wantBytes)
	}
	tex, err := r.dev.CreateTexture(r.cx, gpu.TextureDesc{
		Label:    fmt.Sprintf("%s tex %d", r.label, id),
		Width:    width,
		Height:   height,
		Format:   gpu.FormatRGBA8Unorm,
		Usage:    gpu.TextureSampled | gpu.TextureCopyDst,
		Retained: r.retained,
	})
	if err != nil {
		return err
	}
	// WriteTexture takes its bytes over; the caller keeps rgba and may reuse it as soon as this returns.
	r.dev.WriteTexture(
		tex,
		gpu.TextureCopy{Texture: tex},
		slices.Clone(rgba),
		gpu.DataLayout{BytesPerRow: width * 4, RowsPerImage: height},
	)
	grp, err := r.dev.CreateBindGroupDesc(r.cx, gpu.BindGroupDesc{
		Label:  fmt.Sprintf("%s albedo %d", r.label, id),
		Layout: r.texLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Texture: tex},
			{Binding: 1, Sampler: r.defaultSamp},
		},
	})
	if err != nil {
		_ = tex.Close()
		return err
	}
	r.releaseTexEntry(id)
	r.textures[id] = decalTexEntry{group: grp, owned: tex, tex: tex}
	return r.refreshReliefGroup(id)
}

// UploadNormalMapRGBA creates a FormatRGBA8Unorm texture of dimensions width x height from rgba (4 bytes per pixel, tightly packed), a tangent-space normal map in glTF's convention (+X toward growing UV.X, +Y toward shrinking UV.Y, decoded as RGB*2-1 without sRGB conversion), and binds it to id, so decals with Decal.TextureID == id also shade the receiver with the normal map's relief, weighted by their alpha (the texture's alpha times the vertex alpha). The first call compiles the relief pipeline; a renderer with no normal map draws exactly as before. Upload geometry after binding normal maps: [GPUDecalRenderer.Upload] uploads [DecalVertex.Tangent] only while one is bound. Light the relief with [GPUDecalRenderer.WriteLights]; until then it has no light and leaves the target unchanged. The renderer owns and closes the texture on replacement, [GPUDecalRenderer.RemoveNormalMap] or Close.
func (r *GPUDecalRenderer) UploadNormalMapRGBA(id uint32, width, height uint32, rgba []byte) error {
	if r == nil || r.dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "scene3d: nil decal renderer"}
	}
	if width == 0 || height == 0 {
		return errors.New("scene3d: decal normal map dimensions must be positive")
	}
	wantBytes := uint64(width) * uint64(height) * 4
	if uint64(len(rgba)) != wantBytes {
		return fmt.Errorf("scene3d: decal normal map data length %d does not match %dx%d RGBA (%d bytes)", len(rgba), width, height, wantBytes)
	}
	if err := r.ensureRelief(); err != nil {
		return err
	}
	tex, err := r.dev.CreateTexture(r.cx, gpu.TextureDesc{
		Label:    fmt.Sprintf("%s normal %d", r.label, id),
		Width:    width,
		Height:   height,
		Format:   gpu.FormatRGBA8Unorm,
		Usage:    gpu.TextureSampled | gpu.TextureCopyDst,
		Retained: r.retained,
	})
	if err != nil {
		return err
	}
	// WriteTexture takes its bytes over; the caller keeps rgba and may reuse it as soon as this returns.
	r.dev.WriteTexture(tex, gpu.TextureCopy{Texture: tex}, slices.Clone(rgba), gpu.DataLayout{BytesPerRow: width * 4, RowsPerImage: height})
	r.releaseNormalEntry(id)
	r.normals[id] = decalNormalEntry{owned: tex}
	return r.refreshReliefGroup(id)
}

// RemoveNormalMap unbinds and closes the normal map bound to id, if any, so its decals draw albedo only.
func (r *GPUDecalRenderer) RemoveNormalMap(id uint32) {
	if r == nil {
		return
	}
	r.releaseNormalEntry(id)
}

// WriteLights uploads the ambient radiance and up to [MaxDecalLights] lights that shade normal-mapped decals' relief, replacing the previous ones. It is a no-op until a normal map has been uploaded. With no lights and a zero ambient the relief leaves the target unchanged, as an unlit view needs.
func (r *GPUDecalRenderer) WriteLights(ambient math3d.Vec3, lights []DecalLight) {
	if r == nil || r.lightBuf == nil || !r.lightBuf.Valid() {
		return
	}
	n := min(len(lights), MaxDecalLights)
	b := r.lightScratch[:]
	clear(b)
	putF32(b[0:], ambient.X)
	putF32(b[4:], ambient.Y)
	putF32(b[8:], ambient.Z)
	binary.LittleEndian.PutUint32(b[16:], uint32(n))
	for i := range n {
		l := &lights[i]
		o := 32 + i*48
		local := float32(0)
		if l.Local {
			local = 1
		}
		dir := l.Direction
		if !l.Local {
			if dir.LenSq() > 1e-12 && dir.IsFinite() {
				dir = dir.Norm()
			} else {
				dir = math3d.Vec3{}
			}
		}
		putF32(b[o+0:], l.Position.X)
		putF32(b[o+4:], l.Position.Y)
		putF32(b[o+8:], l.Position.Z)
		putF32(b[o+12:], l.Range)
		putF32(b[o+16:], dir.X)
		putF32(b[o+20:], dir.Y)
		putF32(b[o+24:], dir.Z)
		putF32(b[o+28:], local)
		putF32(b[o+32:], l.Radiance.X)
		putF32(b[o+36:], l.Radiance.Y)
		putF32(b[o+40:], l.Radiance.Z)
	}
	r.dev.WriteBuffer(r.lightBuf, 0, b)
}

// ensureRelief creates the relief pipeline, its bind group layout and the light uniform the first time a normal map is uploaded.
func (r *GPUDecalRenderer) ensureRelief() error {
	if r.reliefPipe != nil {
		return nil
	}
	mod, err := gpu.CompileWGSL(decalReliefWGSL)
	if err != nil {
		return fmt.Errorf("scene3d: compile decal relief shader: %w", err)
	}
	if r.reliefLayout == nil {
		if r.reliefLayout, err = r.dev.CreateBindGroupLayoutDesc(r.cx, gpu.BindGroupLayoutDesc{
			Label: r.label + " relief layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			},
		}); err != nil {
			return err
		}
	}
	if r.lightBuf == nil {
		if r.lightBuf, err = r.dev.CreateBuffer(r.cx, gpu.BufferDesc{
			Label:    r.label + " relief lights",
			Size:     decalLightsUniformSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: r.retained,
		}); err != nil {
			return err
		}
		clear(r.lightScratch[:])
		r.dev.WriteBuffer(r.lightBuf, 0, r.lightScratch[:])
	}
	fragment := "fs_relief"
	if r.linear {
		fragment = "fs_relief_linear"
	}
	desc := r.pipeDesc
	desc.Label = r.label + " relief"
	desc.Vertex = gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"}
	desc.Fragment = gpu.ShaderStage{Module: mod, EntryPoint: fragment}
	desc.Layouts = []*gpu.BindGroupLayout{r.camLayout, r.reliefLayout}
	desc.VertexBuffers = []gpu.VertexBufferLayout{DecalVertexLayout(), {
		Stride:     decalTangentStride,
		StepMode:   gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{{Format: gpu.VertexFloat32x3, Offset: 0, Location: decalTangentLocation}},
	}}
	// 2x multiply: dst*src + src*dst, so a source of 0.5 leaves the target unchanged; the target's alpha is kept.
	desc.Targets = []gpu.ColorTargetState{{
		Format: r.pipeDesc.Targets[0].Format,
		Blend: &gpu.BlendState{
			Color: gpu.BlendComponent{SrcFactor: gpu.BlendDst, DstFactor: gpu.BlendSrc, Operation: gpu.BlendAdd},
			Alpha: gpu.BlendComponent{SrcFactor: gpu.BlendZero, DstFactor: gpu.BlendOne, Operation: gpu.BlendAdd},
		},
	}}
	if r.reliefPipe, err = r.dev.CreatePipeline(r.cx, desc); err != nil {
		return err
	}
	return nil
}

// refreshReliefGroup rebuilds the relief bind group of id after its normal map or albedo texture changed. It does nothing when id has no normal map.
func (r *GPUDecalRenderer) refreshReliefGroup(id uint32) error {
	entry, ok := r.normals[id]
	if !ok {
		return nil
	}
	albedo := r.defaultTex
	if t, ok := r.textures[id]; ok && t.tex != nil {
		albedo = t.tex
	}
	grp, err := r.dev.CreateBindGroupDesc(r.cx, gpu.BindGroupDesc{
		Label:  fmt.Sprintf("%s relief %d", r.label, id),
		Layout: r.reliefLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Texture: albedo},
			{Binding: 1, Sampler: r.defaultSamp},
			{Binding: 2, Texture: entry.owned},
			{Binding: 3, Buffer: r.lightBuf, Size: decalLightsUniformSize},
		},
	})
	if err != nil {
		return err
	}
	if entry.group != nil {
		_ = entry.group.Close()
	}
	entry.group = grp
	r.normals[id] = entry
	return nil
}

func (r *GPUDecalRenderer) releaseNormalEntry(id uint32) {
	if prev, ok := r.normals[id]; ok {
		if prev.group != nil {
			_ = prev.group.Close()
		}
		if prev.owned != nil {
			_ = prev.owned.Close()
		}
		delete(r.normals, id)
	}
}

func (r *GPUDecalRenderer) releaseTexEntry(id uint32) {
	if prev, ok := r.textures[id]; ok {
		if prev.group != nil {
			_ = prev.group.Close()
		}
		if prev.owned != nil {
			_ = prev.owned.Close()
		}
		delete(r.textures, id)
	}
}

// Upload copies geom's vertices, indices, and batch ranges to GPU buffers,
// reusing previously allocated buffers whenever they are large enough. A vertex whose [DecalVertex.Region] is part of its batch's texture is uploaded with its UV moved half a texel inside that region, so bind textures and normal maps before Upload.
func (r *GPUDecalRenderer) Upload(geom *DecalGeometry) error {
	if r == nil || r.dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "scene3d: nil decal renderer"}
	}
	if geom == nil || len(geom.Vertices) == 0 || len(geom.Indices) == 0 {
		r.indexCount = 0
		r.batches = r.batches[:0]
		return nil
	}

	r.vertBytes = geom.AppendVertexData(r.vertBytes[:0])
	r.insetRegionUVs(geom)
	r.idxBytes = geom.AppendIndexData(r.idxBytes[:0])
	r.idxFormat = geom.IndexFormat()

	vSize := uint64(len(r.vertBytes))
	if r.vb == nil || !r.vb.Valid() || vSize > r.vbCap {
		newCap := nextBufferCap(r.vbCap, vSize)
		buf, err := r.dev.CreateBuffer(r.cx, gpu.BufferDesc{
			Label:    r.label + " vertices",
			Size:     newCap,
			Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
			Retained: r.retained,
		})
		if err != nil {
			return err
		}
		if r.vb != nil {
			_ = r.vb.Close()
		}
		r.vb = buf
		r.vbCap = newCap
	}

	iSize := uint64(len(r.idxBytes))
	if r.ib == nil || !r.ib.Valid() || iSize > r.ibCap {
		newCap := nextBufferCap(r.ibCap, iSize)
		buf, err := r.dev.CreateBuffer(r.cx, gpu.BufferDesc{
			Label:    r.label + " indices",
			Size:     newCap,
			Usage:    gpu.UsageIndex | gpu.UsageCopyDst,
			Retained: r.retained,
		})
		if err != nil {
			return err
		}
		if r.ib != nil {
			_ = r.ib.Close()
		}
		r.ib = buf
		r.ibCap = newCap
	}

	if len(r.normals) > 0 {
		r.tanBytes = growBytes(r.tanBytes[:0], len(geom.Vertices)*decalTangentStride)
		for i := range geom.Vertices {
			t := geom.Vertices[i].Tangent
			putF32(r.tanBytes[i*decalTangentStride:], t.X)
			putF32(r.tanBytes[i*decalTangentStride+4:], t.Y)
			putF32(r.tanBytes[i*decalTangentStride+8:], t.Z)
		}
		tSize := uint64(len(r.tanBytes))
		if r.tb == nil || !r.tb.Valid() || tSize > r.tbCap {
			newCap := nextBufferCap(r.tbCap, tSize)
			buf, err := r.dev.CreateBuffer(r.cx, gpu.BufferDesc{
				Label:    r.label + " tangents",
				Size:     newCap,
				Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
				Retained: r.retained,
			})
			if err != nil {
				return err
			}
			if r.tb != nil {
				_ = r.tb.Close()
			}
			r.tb = buf
			r.tbCap = newCap
		}
		r.dev.WriteBuffer(r.tb, 0, r.tanBytes)
	} else {
		r.tanBytes = r.tanBytes[:0]
	}

	r.dev.WriteBuffer(r.vb, 0, r.vertBytes)
	r.dev.WriteBuffer(r.ib, 0, r.idxBytes)
	r.indexCount = uint32(len(geom.Indices))
	r.batches = append(r.batches[:0], geom.Batches...)
	if len(r.batches) == 0 {
		r.batches = append(r.batches, DecalBatch{
			FirstIndex: 0,
			IndexCount: r.indexCount,
		})
	}
	return nil
}

// insetRegionUVs rewrites, in r.vertBytes, the UV of every vertex of geom's batches whose Region is part of the texture: it maps the region onto the same region shrunk by half a texel on each side, so linear filtering at the region's edge reads only the region's own texels rather than a neighbouring atlas cell's. The texel is the larger of the batch's albedo texture's and normal map's; a region at most one texel across samples its center. Batches without a bound texture keep their UVs.
func (r *GPUDecalRenderer) insetRegionUVs(geom *DecalGeometry) {
	for _, b := range geom.Batches {
		hx, hy, ok := r.halfTexel(b.TextureID)
		if !ok {
			continue
		}
		first := min(int(b.FirstIndex), len(geom.Indices))
		end := min(first+int(b.IndexCount), len(geom.Indices))
		for _, idx := range geom.Indices[first:end] {
			if int(idx) >= len(geom.Vertices) {
				continue
			}
			v := &geom.Vertices[idx]
			rg := v.Region
			if rg == ([4]float32{}) || rg == ([4]float32{0, 0, 1, 1}) {
				continue
			}
			off := int(idx)*DecalVertexStride + DecalUVOffset
			putF32(r.vertBytes[off:], insetRegionCoord(v.UV.X, rg[0], rg[2], hx))
			putF32(r.vertBytes[off+4:], insetRegionCoord(v.UV.Y, rg[1], rg[3], hy))
		}
	}
}

// halfTexel returns half a texel, in texture coordinates, of the larger texel of the albedo texture and normal map bound to id, and false when id has no albedo texture.
func (r *GPUDecalRenderer) halfTexel(id uint32) (hx, hy float32, ok bool) {
	entry, found := r.textures[id]
	if !found || entry.tex == nil {
		return 0, 0, false
	}
	desc := entry.tex.Desc()
	if desc.Width == 0 || desc.Height == 0 {
		return 0, 0, false
	}
	hx, hy = 0.5/float32(desc.Width), 0.5/float32(desc.Height)
	if n, has := r.normals[id]; has && n.owned != nil {
		if nd := n.owned.Desc(); nd.Width > 0 && nd.Height > 0 {
			hx = max(hx, 0.5/float32(nd.Width))
			hy = max(hy, 0.5/float32(nd.Height))
		}
	}
	return hx, hy, true
}

// insetRegionCoord maps c, a coordinate in the span [origin, origin+size], onto the same span shrunk by half on each side, or onto its center when the span is at most 2*half wide.
func insetRegionCoord(c, origin, size, half float32) float32 {
	inner := size - 2*half
	if !(size > 0) {
		return c
	}
	if inner <= 0 {
		return origin + size*0.5
	}
	return origin + half + (c-origin)/size*inner
}

// Draw records the uploaded decal draws into pass using the renderer's internal
// camera bind group (updated via [GPUDecalRenderer.WriteCamera]). It is a no-op
// if no decals are uploaded or if the renderer was configured with an external
// CameraLayout (use [GPUDecalRenderer.DrawWithCamera] instead).
func (r *GPUDecalRenderer) Draw(pass *gpu.RenderPass) {
	if r == nil || !r.ownCamera {
		return
	}
	r.DrawWithCamera(pass, r.camGroup)
}

// DrawWithCamera records the uploaded decal draws into pass using cameraGroup
// at @group(0) (for example, render3d.CameraBuffer.BindGroup()). Consecutive
// batches that share the same TextureID are merged into a single DrawIndexed
// call. A run whose TextureID has a normal map is drawn a second time, right
// after its albedo, with the relief pipeline.
func (r *GPUDecalRenderer) DrawWithCamera(pass *gpu.RenderPass, cameraGroup *gpu.BindGroup) {
	if r == nil || pass == nil || r.indexCount == 0 || cameraGroup == nil || !cameraGroup.Valid() {
		return
	}
	if r.pipeline == nil || !r.pipeline.Valid() || r.vb == nil || !r.vb.Valid() || r.ib == nil || !r.ib.Valid() {
		return
	}

	pass.SetPipeline(r.pipeline)
	pass.SetBindGroup(0, cameraGroup)
	pass.SetVertexBuffer(0, r.vb, 0)
	pass.SetIndexBuffer(r.ib, r.idxFormat, 0)

	var boundGroup *gpu.BindGroup
	relief := len(r.normals) > 0 && r.reliefPipe != nil && r.reliefPipe.Valid() && r.tb != nil && r.tb.Valid() && uint64(len(r.tanBytes)) == uint64(len(r.vertBytes))/DecalVertexStride*decalTangentStride
	n := len(r.batches)
	for i := 0; i < n; {
		b := r.batches[i]
		first := b.FirstIndex
		count := b.IndexCount
		texID := b.TextureID
		j := i + 1
		for j < n && r.batches[j].TextureID == texID && r.batches[j].FirstIndex == first+count {
			count += r.batches[j].IndexCount
			j++
		}
		if count > 0 {
			grp := r.textureGroup(texID)
			if grp != nil && grp.Valid() {
				if grp != boundGroup {
					pass.SetBindGroup(1, grp)
					boundGroup = grp
				}
				pass.DrawIndexed(count, first, 0)
			}
			if entry, ok := r.normals[texID]; relief && ok && entry.group != nil && entry.group.Valid() {
				pass.SetPipeline(r.reliefPipe)
				pass.SetBindGroup(0, cameraGroup)
				pass.SetBindGroup(1, entry.group)
				pass.SetVertexBuffer(1, r.tb, 0)
				pass.DrawIndexed(count, first, 0)
				pass.SetPipeline(r.pipeline)
				pass.SetBindGroup(0, cameraGroup)
				boundGroup = nil
			}
		}
		i = j
	}
}

func (r *GPUDecalRenderer) textureGroup(id uint32) *gpu.BindGroup {
	if entry, ok := r.textures[id]; ok && entry.group != nil && entry.group.Valid() {
		return entry.group
	}
	return r.defaultGroup
}

// Close releases all GPU resources owned by r. It is safe to call more than
// once.
func (r *GPUDecalRenderer) Close() error {
	if r == nil {
		return nil
	}
	var err error
	for id, entry := range r.normals {
		if entry.group != nil {
			err = errors.Join(err, entry.group.Close())
		}
		if entry.owned != nil {
			err = errors.Join(err, entry.owned.Close())
		}
		delete(r.normals, id)
	}
	for id, entry := range r.textures {
		if entry.group != nil {
			err = errors.Join(err, entry.group.Close())
		}
		if entry.owned != nil {
			err = errors.Join(err, entry.owned.Close())
		}
		delete(r.textures, id)
	}
	closeIf := func(c interface{ Close() error }) {
		if c != nil {
			err = errors.Join(err, c.Close())
		}
	}
	closeIf(r.ib)
	closeIf(r.vb)
	closeIf(r.tb)
	closeIf(r.reliefPipe)
	closeIf(r.reliefLayout)
	closeIf(r.lightBuf)
	closeIf(r.pipeline)
	closeIf(r.defaultGroup)
	closeIf(r.defaultSamp)
	closeIf(r.defaultTex)
	closeIf(r.texLayout)
	if r.ownCamera {
		closeIf(r.camGroup)
		closeIf(r.camLayout)
		closeIf(r.camBuf)
	}
	r.ib, r.vb, r.pipeline = nil, nil, nil
	r.tb, r.reliefPipe, r.reliefLayout, r.lightBuf = nil, nil, nil, nil
	r.defaultGroup, r.defaultSamp, r.defaultTex, r.texLayout = nil, nil, nil, nil
	if r.ownCamera {
		r.camGroup, r.camLayout, r.camBuf = nil, nil, nil
	}
	r.indexCount = 0
	r.batches = r.batches[:0]
	return err
}

func nextBufferCap(cur, need uint64) uint64 {
	c := cur
	if c < 64 {
		c = 64
	}
	for c < need {
		c *= 2
	}
	return (c + 3) &^ 3
}

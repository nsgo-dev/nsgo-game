package render3d

import (
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	velocityResourceOwner   = "post_velocity"
	velocityDrawUniformSize = 4*64 + 16 // 272 bytes (curr_vp, prev_vp, curr_model, prev_model, params)
	velocityCamUniformSize  = 2*64 + 32 // 160 bytes (inv_vp, prev_vp, params, jitter_uv)
	velocityRingDefaultCap  = 32
	velocityMaxUnframedRet  = 32
	velocityMaxCachedBGs    = 8
)

// unjitteredCameraProjection returns cam's projection matrix with Jitter cleared
// (preserving Projection.Region) together with the region-scaled clip-space NDC jitter
// offset (+X right, +Y up) that cam.ProjMatrix() applies on top of it.
func unjitteredCameraProjection(cam *scene3d.Camera) (unjitProj math3d.Mat4, jitterNDC math3d.Vec2) {
	if cam == nil {
		return math3d.Mat4Identity(), math3d.Vec2{}
	}
	unjit := cam.Projection
	unjit.Jitter = math3d.Vec2{}
	unjitProj = unjit.Matrix()

	jx, jy := cam.Projection.Jitter.X, cam.Projection.Jitter.Y
	if !finite(jx) {
		jx = 0
	}
	if !finite(jy) {
		jy = 0
	}
	sx, sy := float32(1), float32(1)
	if r := cam.Projection.Region; !r.IsFull() && r.Validate() == nil {
		sx = 1 / (r.MaxX - r.MinX)
		sy = 1 / (r.MaxY - r.MinY)
	}
	jitterNDC = math3d.Vec2{X: jx * sx, Y: jy * sy}
	return unjitProj, jitterNDC
}

// VelocityPassOptions configures [NewVelocityPass].
type VelocityPassOptions struct {
	// Label prefixes debug labels on GPU textures, buffers, pipelines, and Resources() entries.
	Label string
	// Width and Height specify the velocity target dimensions in physical pixels (both > 0).
	Width  uint32
	Height uint32
	// Format selects the velocity color format. FormatUndefined chooses FormatRGBA16Float
	// when supported by the device and falls back to bias/scale-encoded FormatRGBA8Unorm otherwise.
	Format gpu.TextureFormat
	// DepthFormat selects the depth attachment format used by [VelocityPass.RecordObjects].
	// FormatUndefined defaults to FormatDepth32Float; any non-undefined format must satisfy Format.IsDepth().
	DepthFormat gpu.TextureFormat
	// ReversedZ configures depth comparison (CompareGreaterEqual) and clear value (0.0)
	// for [VelocityPass.RecordObjects], and initial reversed-Z mode for depth reprojection.
	ReversedZ bool
	// ZeroSkyVelocity forces sky pixels in [VelocityPass.ComputeCameraVelocity] to output
	// (0, 0) instead of rotation-only infinite-horizon sky velocity.
	ZeroSkyVelocity bool
	// CullMode sets backface culling for [VelocityPass.RecordObjects] (default gpu.CullNone).
	CullMode gpu.CullMode
	// Retained opts GPU resources into automatic recreation after a GPU device loss.
	Retained bool
}

// VelocityObjectDraw describes one mesh drawn into [VelocityPass.RecordObjects].
type VelocityObjectDraw struct {
	// Mesh is the uploaded GPU mesh to draw (must be valid).
	Mesh *GPUMesh
	// CurrModel is the object's current-frame world transform matrix (zero defaults to identity).
	CurrModel math3d.Mat4
	// PrevModel is the object's previous-frame world transform matrix (zero defaults to CurrModel, i.e. stationary).
	PrevModel math3d.Mat4
}

const velocityObjectWGSL = `
struct VelocityDrawUniform {
	curr_view_proj: mat4x4<f32>,
	prev_view_proj: mat4x4<f32>,
	curr_model: mat4x4<f32>,
	prev_model: mat4x4<f32>,
	params: vec4<f32>, // x=encode_unorm8 (0/1), y=reversed_z (0/1), z=jitter_ndc.x, w=jitter_ndc.y
}

@group(0) @binding(0) var<uniform> u: VelocityDrawUniform;

struct VelVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct VelVertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) curr_clip: vec4<f32>,
	@location(1) prev_clip: vec4<f32>,
}

@vertex
fn vs_velocity_obj(in: VelVertexIn) -> VelVertexOut {
	var out: VelVertexOut;
	let curr_world = u.curr_model * vec4<f32>(in.pos, 1.0);
	let prev_world = u.prev_model * vec4<f32>(in.pos, 1.0);
	let curr_clip = u.curr_view_proj * curr_world;
	let prev_clip = u.prev_view_proj * prev_world;
	// Rasterize at the jittered clip position to match the jittered scene color/depth buffer,
	// while interpolating unjittered curr_clip/prev_clip so screen-space velocity is jitter-free.
	out.pos = vec4<f32>(
		curr_clip.x + u.params.z * curr_clip.w,
		curr_clip.y + u.params.w * curr_clip.w,
		curr_clip.z,
		curr_clip.w,
	);
	out.curr_clip = curr_clip;
	out.prev_clip = prev_clip;
	return out;
}

@fragment
fn fs_velocity_obj(in: VelVertexOut) -> @location(0) vec4<f32> {
	var vel = vec2<f32>(0.0, 0.0);
	if (in.curr_clip.w > 1e-5 && in.prev_clip.w > 1e-5) {
		let curr_ndc = in.curr_clip.xy / in.curr_clip.w;
		let prev_ndc = in.prev_clip.xy / in.prev_clip.w;
		let curr_uv = vec2<f32>(curr_ndc.x * 0.5 + 0.5, 0.5 - curr_ndc.y * 0.5);
		let prev_uv = vec2<f32>(prev_ndc.x * 0.5 + 0.5, 0.5 - prev_ndc.y * 0.5);
		vel = curr_uv - prev_uv;
	}
	vel = vec2<f32>(
		select(0.0, vel.x, vel.x > -10.0 && vel.x < 10.0),
		select(0.0, vel.y, vel.y > -10.0 && vel.y < 10.0),
	);
	if (u.params.x > 0.5) {
		let enc = clamp(
			vel * (127.0 / 255.0) + vec2<f32>(128.0 / 255.0, 128.0 / 255.0),
			vec2<f32>(0.0, 0.0),
			vec2<f32>(1.0, 1.0),
		);
		return vec4<f32>(enc.x, enc.y, 0.0, 1.0);
	}
	return vec4<f32>(vel.x, vel.y, 0.0, 1.0);
}
`

const velocityCameraWGSL = postFullscreenVertexWGSL + `
struct CameraVelocityUniform {
	inv_view_proj: mat4x4<f32>,
	prev_view_proj: mat4x4<f32>,
	params: vec4<f32>,    // x=encode_unorm8 (0/1), y=reversed_z (0/1), z=zero_sky (0/1), w=is_ortho (0/1)
	jitter_uv: vec4<f32>, // xy=jitter_uv (dx/w, dy/h), zw=0
}

@group(0) @binding(0) var<uniform> u: CameraVelocityUniform;
@group(0) @binding(1) var depth_tex: texture_depth_2d;
@group(0) @binding(2) var depth_samp: sampler;

@fragment
fn fs_velocity_cam(in: PostVertexOut) -> @location(0) vec4<f32> {
	let encode_u8 = u.params.x > 0.5;
	let is_rev = u.params.y > 0.5;
	let zero_sky = u.params.z > 0.5;
	let is_ortho = u.params.w > 0.5;

	let d = textureSampleLevel(depth_tex, depth_samp, in.uv, 0);
	let is_sky = select(d >= 0.999999, d <= 1e-7, is_rev);

	var vel = vec2<f32>(0.0, 0.0);
	if (!(is_sky && (zero_sky || is_ortho))) {
		let unjit_uv = clamp(in.uv - u.jitter_uv.xy, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
		let ndc = vec4<f32>(unjit_uv.x * 2.0 - 1.0, 1.0 - unjit_uv.y * 2.0, d, 1.0);
		let world_h = u.inv_view_proj * ndc;

		var reproj_h = world_h;
		var valid_h = true;
		if (is_sky && abs(world_h.w) >= 1e-6) {
			// Finite perspective sky: construct direction vector at infinity (w=0) so
			// pure camera translation yields zero sky velocity while rotation tracks cleanly.
			let eye_h = u.inv_view_proj * vec4<f32>(0.0, 0.0, 1.0, 0.0);
			if (abs(eye_h.w) > 1e-6) {
				let ray_dir = world_h.xyz / world_h.w - eye_h.xyz / eye_h.w;
				reproj_h = vec4<f32>(ray_dir, 0.0);
			} else {
				valid_h = false;
			}
		}

		if (valid_h) {
			let prev_clip = u.prev_view_proj * reproj_h;
			if (prev_clip.w > 1e-5) {
				let prev_ndc = prev_clip.xy / prev_clip.w;
				let prev_uv = vec2<f32>(prev_ndc.x * 0.5 + 0.5, 0.5 - prev_ndc.y * 0.5);
				vel = unjit_uv - prev_uv;
			}
		}
	}

	vel = vec2<f32>(
		select(0.0, vel.x, vel.x > -10.0 && vel.x < 10.0),
		select(0.0, vel.y, vel.y > -10.0 && vel.y < 10.0),
	);
	if (encode_u8) {
		let enc = clamp(
			vel * (127.0 / 255.0) + vec2<f32>(128.0 / 255.0, 128.0 / 255.0),
			vec2<f32>(0.0, 0.0),
			vec2<f32>(1.0, 1.0),
		);
		return vec4<f32>(enc.x, enc.y, 0.0, 1.0);
	}
	return vec4<f32>(vel.x, vel.y, 0.0, 1.0);
}
`

type velocityPipeEntry struct {
	format  gpu.TextureFormat
	pipe    *gpu.Pipeline
	trackID uint64
}

type velocityBGKey struct {
	tex   *gpu.Texture
	texEp uint32
	buf   *gpu.Buffer
	bufEp uint32
	kind  uint8 // 1 = obj draw, 2 = cam depth
}

type velocityBGEntry struct {
	key   velocityBGKey
	group *gpu.BindGroup
	scope *core.Scope
}

type velocityRetired struct {
	scope *core.Scope
	buf   *gpu.Buffer
	rt    *gpu.RenderTarget
	bg    *gpu.BindGroup
}

// VelocityPass generates per-pixel 2D screen-space motion vectors (currUV - prevUV,
// with top-left UV origin: +X right, +Y down) for temporal anti-aliasing ([TAAPass])
// and motion blur ([MotionBlurPass]) (#4280).
//
// It supports both:
//   - Per-object geometry velocity via [VelocityPass.RecordObjects], tracking unjittered
//     current/previous camera view-projection matrices and per-object current/previous model
//     matrices into a FormatRGBA16Float (or bias/scale-encoded FormatRGBA8Unorm fallback) target.
//   - Full-screen depth-reprojection camera velocity via [VelocityPass.ComputeCameraVelocity],
//     using homogeneous coordinates (`prev_view_proj * (inv_view_proj * vec4(ndc, d, 1))`) so
//     standard-Z, finite reversed-Z, infinite reversed-Z (`Far = +Inf`), and orthographic
//     projections (including negative Near) all reproject accurately without per-object draws.
type VelocityPass struct {
	cx              *core.Scope
	baseScope       *core.Scope
	dev             *gpu.Device
	label           string
	objPassLabel    string
	camPassLabel    string
	objBGLabel      string
	camBGLabel      string
	width           uint32
	height          uint32
	format          gpu.TextureFormat
	depthFormat     gpu.TextureFormat
	reversedZ       bool
	zeroSkyVelocity bool
	cullMode        gpu.CullMode
	retained        bool

	currViewProj math3d.Mat4
	prevViewProj math3d.Mat4
	invViewProj  math3d.Mat4
	jitterNDC    math3d.Vec2
	isOrtho      bool
	hasCurr      bool

	vb          *gpu.Buffer
	nearestSamp *gpu.Sampler
	objLayout   *gpu.BindGroupLayout
	camLayout   *gpu.BindGroupLayout
	objMod      *gpu.ShaderModule
	objPipes    [2]*gpu.Pipeline // 0 = standard-Z (CompareLessEqual), 1 = reversed-Z (CompareGreaterEqual)
	objTrackIDs [2]uint64
	camMod      *gpu.ShaderModule
	camPipes    []velocityPipeEntry

	ringScope    *core.Scope
	ringBuf      *gpu.Buffer
	ringTrackID  uint64
	ringAlign    uint64
	ringCap      int
	ringCursor   int
	frameStarted bool

	targetScope *core.Scope
	velRT       *gpu.RenderTarget
	targetTrack trackedResourceSet

	bgCache  []velocityBGEntry
	retired  []velocityRetired
	baseTrk  trackedResourceSet
	drawBuf  [velocityDrawUniformSize]byte
	camBuf   [velocityCamUniformSize]byte
	dynOff   [1]uint32
	colorAtt [1]gpu.ColorAttachment
	closed   bool
}

func velocityResolveFormat(dev *gpu.Device, f gpu.TextureFormat) (gpu.TextureFormat, error) {
	if f == gpu.FormatUndefined {
		if dev != nil && dev.SupportsFormat(gpu.FormatRGBA16Float) {
			return gpu.FormatRGBA16Float, nil
		}
		return gpu.FormatRGBA8Unorm, nil
	}
	switch f {
	case gpu.FormatRGBA16Float, gpu.FormatRGBA32Float, gpu.FormatRGBA8Unorm:
		// TAA, TAAU and motion blur read the velocity through a sampler.
		if dev != nil && !samplerReadsFormat(dev, f) {
			return gpu.FormatUndefined, gpu.Error{Code: gpu.ErrUnsupported, Message: fmt.Sprintf("render3d: samplers cannot read velocity format %s on this device", f)}
		}
		return f, nil
	default:
		return gpu.FormatUndefined, fmt.Errorf("%w: unsupported velocity format %s (want RGBA16Float, RGBA32Float, or RGBA8Unorm)", ErrInvalidPostProcess, f)
	}
}

// DecodeVelocityRGBA8 decodes a bias/scale-encoded RGBA8Unorm velocity texel channel pair
// back into screen-space UV delta (currUV - prevUV) in [-1, 1]. Byte 128 decodes to exact 0.
func DecodeVelocityRGBA8(r, g byte) (vx, vy float32) {
	return (float32(r) - 128.0) / 127.0, (float32(g) - 128.0) / 127.0
}

// NewVelocityPass allocates a screen-space [VelocityPass] on dev scoped to cx.
func NewVelocityPass(cx *core.Scope, dev *gpu.Device, opts VelocityPassOptions) (*VelocityPass, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidPostProcess)
	}
	if err := postValidateSize(opts.Width, opts.Height); err != nil {
		return nil, err
	}
	if maxDim := dev.Limits().MaxTextureDimension2D; maxDim > 0 && (opts.Width > maxDim || opts.Height > maxDim) {
		return nil, fmt.Errorf("%w: velocity dimensions %dx%d exceed MaxTextureDimension2D %d", ErrInvalidPostProcess, opts.Width, opts.Height, maxDim)
	}
	velFmt, err := velocityResolveFormat(dev, opts.Format)
	if err != nil {
		return nil, err
	}
	depthFmt, err := postResolveDepthFormat(opts.DepthFormat)
	if err != nil {
		return nil, err
	}

	objMod, err := compileCachedWGSL(velocityObjectWGSL)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile velocity object shader: %w", err)
	}
	camMod, err := compileCachedWGSL(velocityCameraWGSL)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile velocity camera shader: %w", err)
	}

	label := opts.Label
	if label == "" {
		label = "render3d.velocity"
	}
	minAlign := uint64(dev.Limits().MinUniformBufferAlignment)
	if minAlign < 256 {
		minAlign = 256
	}
	ringAlign := ((velocityDrawUniformSize + minAlign - 1) / minAlign) * minAlign

	baseScope := ownedChildScope(cx)
	p := &VelocityPass{
		cx:              cx,
		baseScope:       baseScope,
		dev:             dev,
		label:           label,
		objPassLabel:    label + ".objects",
		camPassLabel:    label + ".camera",
		objBGLabel:      label + ".obj.bg",
		camBGLabel:      label + ".cam.bg",
		width:           opts.Width,
		height:          opts.Height,
		format:          velFmt,
		depthFormat:     depthFmt,
		reversedZ:       opts.ReversedZ,
		zeroSkyVelocity: opts.ZeroSkyVelocity,
		cullMode:        opts.CullMode,
		retained:        opts.Retained,
		currViewProj:    math3d.Mat4Identity(),
		prevViewProj:    math3d.Mat4Identity(),
		invViewProj:     math3d.Mat4Identity(),
		objMod:          objMod,
		camMod:          camMod,
		ringAlign:       ringAlign,
		ringCap:         velocityRingDefaultCap,
	}

	runInScope(baseScope, func() {
		p.vb, err = createPostFullscreenVB(baseScope, dev, opts.Retained)
		if err != nil {
			return
		}
		p.baseTrk.add(baseScope, GPUResource{Label: label + ".vb", Kind: GPUResourceBuffer, Bytes: p.vb.Size(), Owner: velocityResourceOwner})

		p.nearestSamp, err = dev.CreateSampler(baseScope, gpu.SamplerDesc{
			Label:        label + ".nearest",
			MinFilter:    gpu.FilterNearest,
			MagFilter:    gpu.FilterNearest,
			MipmapFilter: gpu.FilterNearest,
			AddressU:     gpu.AddressClampToEdge,
			AddressV:     gpu.AddressClampToEdge,
			AddressW:     gpu.AddressClampToEdge,
			Retained:     opts.Retained,
		})
		if err != nil {
			return
		}

		p.objLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".obj.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
			},
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}

		p.camLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".cam.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
			Retained: opts.Retained,
		})
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}

	if _, err := p.objPipelineFor(dev, opts.ReversedZ); err != nil {
		_ = p.Close()
		return nil, err
	}

	if err := p.initRing(dev); err != nil {
		_ = p.Close()
		return nil, err
	}
	if _, err := p.camPipelineFor(dev, velFmt); err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := p.allocTargets(dev, opts.Width, opts.Height, false); err != nil {
		_ = p.Close()
		return nil, err
	}

	if baseScope != nil {
		runInScope(baseScope, func() {
			baseScope.Cleanup(func() {
				_ = p.Close()
			})
		})
	}
	return p, nil
}

func (p *VelocityPass) initRing(dev *gpu.Device) error {
	sc := ownedChildScope(p.baseScope)
	total := uint64(p.ringCap) * p.ringAlign
	var (
		buf *gpu.Buffer
		err error
	)
	runInScope(sc, func() {
		buf, err = dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    p.label + ".ring",
			Size:     total,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: p.retained,
		})
	})
	if err != nil {
		disposeScope(sc)
		return err
	}
	runInScope(p.baseScope, func() {
		p.ringTrackID = trackGPUResource(p.baseScope, GPUResource{
			Label: p.label + ".ring",
			Kind:  GPUResourceBuffer,
			Bytes: total,
			Owner: velocityResourceOwner,
		})
	})
	p.ringScope = sc
	p.ringBuf = buf
	p.ringCursor = 0
	return nil
}

func (p *VelocityPass) allocRingSlot(dev *gpu.Device) (*gpu.Buffer, uint32, error) {
	if p.ringBuf == nil || !p.ringBuf.Valid() {
		return nil, 0, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: velocity uniform ring is not valid"}
	}
	if p.ringCursor >= p.ringCap {
		if !p.frameStarted && p.ringCap >= 256 {
			p.ringCursor = 0
		} else {
			newCap := p.ringCap * 2
			if newCap < velocityRingDefaultCap {
				newCap = velocityRingDefaultCap
			}
			newBytes := uint64(newCap) * p.ringAlign
			nextSc := ownedChildScope(p.baseScope)
			var (
				nextBuf *gpu.Buffer
				err     error
			)
			runInScope(nextSc, func() {
				nextBuf, err = dev.CreateBuffer(nextSc, gpu.BufferDesc{
					Label:    p.label + ".ring",
					Size:     newBytes,
					Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
					Retained: p.retained,
				})
			})
			if err != nil {
				disposeScope(nextSc)
				return nil, 0, err
			}
			p.retire(velocityRetired{buf: p.ringBuf, scope: p.ringScope})
			for i := range p.bgCache {
				p.retire(velocityRetired{bg: p.bgCache[i].group, scope: p.bgCache[i].scope})
				p.bgCache[i] = velocityBGEntry{}
			}
			p.bgCache = p.bgCache[:0]
			p.ringScope = nextSc
			p.ringBuf = nextBuf
			p.ringCap = newCap
			p.ringCursor = 0
			updateGPUResource(p.ringTrackID, GPUResource{
				Label: p.label + ".ring",
				Kind:  GPUResourceBuffer,
				Bytes: newBytes,
				Owner: velocityResourceOwner,
			})
		}
	}
	off := uint32(uint64(p.ringCursor) * p.ringAlign)
	p.ringCursor++
	return p.ringBuf, off, nil
}

func (p *VelocityPass) allocTargets(dev *gpu.Device, w, h uint32, deferOld bool) error {
	nextScope := ownedChildScope(p.baseScope)
	var (
		rt        *gpu.RenderTarget
		nextTrack trackedResourceSet
		err       error
	)
	runInScope(nextScope, func() {
		rt, err = dev.CreateRenderTarget(nextScope, gpu.RenderTargetDesc{
			Label:       p.label + ".target",
			Width:       w,
			Height:      h,
			ColorFormat: p.format,
			DepthFormat: p.depthFormat,
			Retained:    p.retained,
		})
		if err != nil {
			return
		}
		nextTrack.addRenderTarget(nextScope, p.label+".target", velocityResourceOwner, w, h, p.format, p.depthFormat, 1)
	})
	if err != nil {
		nextTrack.release()
		_ = postCloseAll(rt)
		disposeScope(nextScope)
		return err
	}

	if p.velRT != nil {
		if deferOld {
			p.retire(velocityRetired{rt: p.velRT, scope: p.targetScope})
			p.targetTrack.release()
		} else {
			p.targetTrack.release()
			_ = postCloseAll(p.velRT)
			disposeScope(p.targetScope)
		}
		for i := range p.bgCache {
			p.retire(velocityRetired{bg: p.bgCache[i].group, scope: p.bgCache[i].scope})
			p.bgCache[i] = velocityBGEntry{}
		}
		p.bgCache = p.bgCache[:0]
	}

	p.targetScope = nextScope
	p.velRT = rt
	p.targetTrack = nextTrack
	p.width = w
	p.height = h
	return nil
}

func (p *VelocityPass) objPipelineFor(dev *gpu.Device, reversedZ bool) (*gpu.Pipeline, error) {
	idx := 0
	depthCompare := gpu.CompareLessEqual
	suffix := ".std"
	if reversedZ {
		idx = 1
		depthCompare = gpu.CompareGreaterEqual
		suffix = ".rev"
	}
	if p.objPipes[idx] != nil && p.objPipes[idx].Valid() {
		return p.objPipes[idx], nil
	}
	pipeLabel := p.label + ".obj.pipe" + suffix
	var (
		pipe    *gpu.Pipeline
		trackID uint64
		err     error
	)
	runInScope(p.baseScope, func() {
		pipe, err = dev.CreatePipeline(p.baseScope, gpu.PipelineDesc{
			Label:         pipeLabel,
			Vertex:        gpu.ShaderStage{Module: p.objMod, EntryPoint: "vs_velocity_obj"},
			Fragment:      gpu.ShaderStage{Module: p.objMod, EntryPoint: "fs_velocity_obj"},
			Layouts:       []*gpu.BindGroupLayout{p.objLayout},
			VertexBuffers: []gpu.VertexBufferLayout{MeshVertexLayout()},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: p.cullMode},
			DepthStencil: &gpu.DepthStencilState{
				Format:       p.depthFormat,
				DepthWrite:   true,
				DepthCompare: depthCompare,
			},
			Targets:  []gpu.ColorTargetState{{Format: p.format, WriteMask: gpu.ColorWriteAll}},
			Retained: p.retained,
		})
		if err == nil {
			trackID = trackGPUPipeline(p.baseScope, pipeLabel, velocityResourceOwner)
		}
	})
	if err != nil {
		return nil, err
	}
	untrackGPUResource(p.objTrackIDs[idx])
	if p.objPipes[idx] != nil {
		_ = p.objPipes[idx].Close()
	}
	p.objPipes[idx] = pipe
	p.objTrackIDs[idx] = trackID
	return pipe, nil
}

func (p *VelocityPass) camPipelineFor(dev *gpu.Device, dstFmt gpu.TextureFormat) (*gpu.Pipeline, error) {
	if dstFmt == gpu.FormatUndefined {
		dstFmt = p.format
	}
	for i := range p.camPipes {
		if p.camPipes[i].format == dstFmt && p.camPipes[i].pipe.Valid() {
			return p.camPipes[i].pipe, nil
		}
	}
	pipeLabel := p.label + ".cam.pipe." + dstFmt.String()
	var (
		pipe    *gpu.Pipeline
		trackID uint64
		err     error
	)
	runInScope(p.baseScope, func() {
		pipe, err = createPostPipelineRetained(p.baseScope, dev, pipeLabel, p.camMod, "fs_velocity_cam", p.camLayout, dstFmt, p.retained)
		if err == nil {
			trackID = trackGPUPipeline(p.baseScope, pipeLabel, velocityResourceOwner)
		}
	})
	if err != nil {
		return nil, err
	}
	for i := range p.camPipes {
		if p.camPipes[i].format == dstFmt {
			untrackGPUResource(p.camPipes[i].trackID)
			if p.camPipes[i].pipe != nil {
				_ = p.camPipes[i].pipe.Close()
			}
			p.camPipes[i] = velocityPipeEntry{format: dstFmt, pipe: pipe, trackID: trackID}
			return pipe, nil
		}
	}
	p.camPipes = append(p.camPipes, velocityPipeEntry{format: dstFmt, pipe: pipe, trackID: trackID})
	return pipe, nil
}

func (p *VelocityPass) lookupBG(key velocityBGKey) (*gpu.BindGroup, int) {
	staleIdx := -1
	for i := range p.bgCache {
		if p.bgCache[i].key == key {
			if p.bgCache[i].group.Valid() {
				return p.bgCache[i].group, -1
			}
			return nil, i
		}
		if staleIdx < 0 && !p.bgCache[i].group.Valid() {
			staleIdx = i
		}
	}
	return nil, staleIdx
}

func (p *VelocityPass) storeBG(dev *gpu.Device, key velocityBGKey, staleIdx int, label string, layout *gpu.BindGroupLayout, entries []gpu.BindGroupEntry) (*gpu.BindGroup, error) {
	sc := ownedChildScope(p.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(sc, func() {
		bg, err = dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
			Label:   label,
			Layout:  layout,
			Entries: entries,
		})
	})
	if err != nil {
		disposeScope(sc)
		return nil, err
	}
	if staleIdx >= 0 {
		replaced := p.bgCache[staleIdx]
		p.bgCache[staleIdx] = velocityBGEntry{key: key, group: bg, scope: sc}
		p.retire(velocityRetired{bg: replaced.group, scope: replaced.scope})
		return bg, nil
	}
	if len(p.bgCache) >= velocityMaxCachedBGs {
		evicted := p.bgCache[0]
		copy(p.bgCache, p.bgCache[1:])
		p.bgCache[len(p.bgCache)-1] = velocityBGEntry{key: key, group: bg, scope: sc}
		p.retire(velocityRetired{bg: evicted.group, scope: evicted.scope})
		return bg, nil
	}
	p.bgCache = append(p.bgCache, velocityBGEntry{key: key, group: bg, scope: sc})
	return bg, nil
}

func (p *VelocityPass) retire(r velocityRetired) {
	if r.buf == nil && r.rt == nil && r.bg == nil && r.scope == nil {
		return
	}
	p.retired = append(p.retired, r)
	if !p.frameStarted && len(p.retired) > velocityMaxUnframedRet {
		drain := len(p.retired) / 2
		for i := range drain {
			_ = closeVelocityRetired(&p.retired[i])
			p.retired[i] = velocityRetired{}
		}
		rem := copy(p.retired, p.retired[drain:])
		for i := rem; i < len(p.retired); i++ {
			p.retired[i] = velocityRetired{}
		}
		p.retired = p.retired[:rem]
	}
}

func closeVelocityRetired(r *velocityRetired) error {
	var err error
	if r.bg != nil {
		err = errors.Join(err, r.bg.Close())
	}
	if r.rt != nil {
		err = errors.Join(err, r.rt.Close())
	}
	if r.buf != nil {
		err = errors.Join(err, r.buf.Close())
	}
	disposeScope(r.scope)
	return err
}

func (p *VelocityPass) drainRetired() error {
	var err error
	for i := range p.retired {
		err = errors.Join(err, closeVelocityRetired(&p.retired[i]))
		p.retired[i] = velocityRetired{}
	}
	p.retired = p.retired[:0]
	return err
}

// BeginFrame resets the per-frame dynamic uniform ring cursor and safely releases GPU
// resources retired by earlier frames. Call once per frame after submitting the previous encoder.
func (p *VelocityPass) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.frameStarted = true
	p.ringCursor = 0
	_ = p.drainRetired()
}

// ResetHistory clears previous-frame camera tracking so the next [VelocityPass.UpdateCamera]
// seeds prev_view_proj = curr_view_proj (zero velocity, e.g. after a camera cut).
func (p *VelocityPass) ResetHistory() {
	if p == nil {
		return
	}
	p.hasCurr = false
}

// SetDevice updates the active device pointer after a retained device-loss restoration.
func (p *VelocityPass) SetDevice(dev *gpu.Device) {
	if p != nil && dev != nil {
		p.dev = dev
	}
}

// SetZeroSkyVelocity controls whether sky pixels in [VelocityPass.ComputeCameraVelocity]
// output (0, 0) instead of rotation-only sky velocity.
func (p *VelocityPass) SetZeroSkyVelocity(zero bool) {
	if p != nil {
		p.zeroSkyVelocity = zero
	}
}

// UpdateCamera advances previous/current unjittered view-projection matrices from cam
// (preserving Projection.Region while excluding Jitter from velocity vectors, and retaining
// the region-scaled jitter offset so geometry rasterization and camera depth reprojection
// align cleanly with jittered scene buffers).
func (p *VelocityPass) UpdateCamera(cam *scene3d.Camera) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: velocity pass is not valid", ErrInvalidPostProcess)
	}
	if cam == nil {
		return fmt.Errorf("%w: nil camera", ErrInvalidPostProcess)
	}
	proj, jitterNDC := unjitteredCameraProjection(cam)
	vp := proj.Mul(cam.ViewMatrix())
	invVP, ok := vp.Inverse()
	if !ok {
		return fmt.Errorf("%w: camera view-projection matrix is singular", ErrInvalidPostProcess)
	}
	_, _, ortho, revZ := postClipPlanes(proj)
	if p.hasCurr {
		p.prevViewProj = p.currViewProj
	} else {
		p.prevViewProj = vp
		p.hasCurr = true
	}
	p.currViewProj = vp
	p.invViewProj = invVP
	p.jitterNDC = jitterNDC
	p.isOrtho = ortho
	p.reversedZ = revZ
	return nil
}

// SetMatrices explicitly configures unjittered currViewProj and prevViewProj matrices
// (and reversedZ flag) for subsequent [RecordObjects] and [ComputeCameraVelocity] calls.
func (p *VelocityPass) SetMatrices(currViewProj, prevViewProj math3d.Mat4, reversedZ bool) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: velocity pass is not valid", ErrInvalidPostProcess)
	}
	if !finiteMat4(currViewProj) || !finiteMat4(prevViewProj) {
		return fmt.Errorf("%w: velocity view-projection matrix contains non-finite value", ErrInvalidPostProcess)
	}
	invVP, ok := currViewProj.Inverse()
	if !ok {
		return fmt.Errorf("%w: current view-projection matrix is singular", ErrInvalidPostProcess)
	}
	p.currViewProj = currViewProj
	p.prevViewProj = prevViewProj
	p.invViewProj = invVP
	p.jitterNDC = math3d.Vec2{}
	p.reversedZ = reversedZ
	p.isOrtho = currViewProj[3] == 0 && currViewProj[7] == 0 && currViewProj[11] == 0 && currViewProj[15] != 0
	p.hasCurr = true
	return nil
}

// Resize transactionally reallocates the velocity render target to width x height.
// Existing targets remain intact if allocation fails.
func (p *VelocityPass) Resize(dev *gpu.Device, width, height uint32) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: velocity pass is not valid", ErrInvalidPostProcess)
	}
	if err := postValidateSize(width, height); err != nil {
		return err
	}
	if dev == nil {
		dev = p.dev
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if maxDim := dev.Limits().MaxTextureDimension2D; maxDim > 0 && (width > maxDim || height > maxDim) {
		return fmt.Errorf("%w: velocity dimensions %dx%d exceed MaxTextureDimension2D %d", ErrInvalidPostProcess, width, height, maxDim)
	}
	if p.width == width && p.height == height && p.velRT.Valid() {
		return nil
	}
	p.dev = dev
	return p.allocTargets(dev, width, height, true)
}

// Texture returns the pass's owned screen-space velocity color texture, or nil when closed.
func (p *VelocityPass) Texture() *gpu.Texture {
	if p == nil || p.closed || p.velRT == nil {
		return nil
	}
	return p.velRT.Color
}

// DepthTexture returns the depth attachment paired with [VelocityPass.Texture], or nil when closed.
func (p *VelocityPass) DepthTexture() *gpu.Texture {
	if p == nil || p.closed || p.velRT == nil {
		return nil
	}
	return p.velRT.Depth
}

// Format returns the velocity texture format (FormatRGBA16Float, FormatRGBA32Float, or FormatRGBA8Unorm).
func (p *VelocityPass) Format() gpu.TextureFormat {
	if p == nil {
		return gpu.FormatUndefined
	}
	return p.format
}

// Encoded reports whether velocity values are bias/scale-encoded into FormatRGBA8Unorm.
func (p *VelocityPass) Encoded() bool {
	return p != nil && !p.format.IsFloat()
}

// Width returns the velocity target width in pixels.
func (p *VelocityPass) Width() uint32 {
	if p == nil {
		return 0
	}
	return p.width
}

// Height returns the velocity target height in pixels.
func (p *VelocityPass) Height() uint32 {
	if p == nil {
		return 0
	}
	return p.height
}

// Valid reports whether the pass is open and its GPU resources are live.
func (p *VelocityPass) Valid() bool {
	if p == nil || p.closed || !p.vb.Valid() || !p.ringBuf.Valid() || !p.velRT.Valid() {
		return false
	}
	return p.objPipes[0].Valid() || p.objPipes[1].Valid()
}

// RecordObjects renders draws into the velocity pass's owned render target (clearing velocity
// to zero and depth to the far plane), outputting exact per-pixel screen-space UV deltas
// `(currUV - prevUV)` incorporating both camera motion and per-object model transforms.
func (p *VelocityPass) RecordObjects(dev *gpu.Device, rec RenderPassRecorder, draws []VelocityObjectDraw) error {
	pushDebugGroup(rec, "render3d.velocity.objects")
	defer popDebugGroup(rec)
	if p == nil || p.closed {
		return fmt.Errorf("%w: velocity pass is not valid", ErrInvalidPostProcess)
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: velocity pass GPU resources are not valid"}
	}
	if rec == nil {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}

	for i, d := range draws {
		if d.Mesh == nil || !d.Mesh.Valid() {
			return fmt.Errorf("%w: velocity draw[%d] has nil or invalid mesh", ErrInvalidPostProcess, i)
		}
	}

	encodeU8 := float32(0)
	var clearCol core.Color
	if !p.format.IsFloat() {
		encodeU8 = 1
		// RGBA8Unorm zero velocity encodes to (128, 128, 0, 255).
		clearCol = core.RGBA(0x808000, 1.0)
	}
	clearDepth := float32(1.0)
	revFlag := float32(0)
	if p.reversedZ {
		clearDepth = 0.0
		revFlag = 1
	}

	type preparedDraw struct {
		mesh *GPUMesh
		bg   *gpu.BindGroup
		off  uint32
	}
	var stackPrepared [16]preparedDraw
	prepared := stackPrepared[:0]
	if len(draws) > len(stackPrepared) {
		prepared = make([]preparedDraw, 0, len(draws))
	}

	for _, d := range draws {
		currModel := d.CurrModel
		if currModel == (math3d.Mat4{}) {
			currModel = math3d.Mat4Identity()
		}
		prevModel := d.PrevModel
		if prevModel == (math3d.Mat4{}) {
			prevModel = currModel
		}
		ringBuf, dynOff, err := p.allocRingSlot(dev)
		if err != nil {
			return err
		}
		postPutMat4(p.drawBuf[:], 0, p.currViewProj)
		postPutMat4(p.drawBuf[:], 64, p.prevViewProj)
		postPutMat4(p.drawBuf[:], 128, currModel)
		postPutMat4(p.drawBuf[:], 192, prevModel)
		postPutFloat32(p.drawBuf[:], 256, encodeU8)
		postPutFloat32(p.drawBuf[:], 260, revFlag)
		postPutFloat32(p.drawBuf[:], 264, p.jitterNDC.X)
		postPutFloat32(p.drawBuf[:], 268, p.jitterNDC.Y)
		dev.WriteBuffer(ringBuf, uint64(dynOff), p.drawBuf[:])

		key := velocityBGKey{buf: ringBuf, bufEp: ringBuf.Epoch(), kind: 1}
		bg, staleIdx := p.lookupBG(key)
		if bg == nil {
			bg, err = p.storeBG(dev, key, staleIdx, p.objBGLabel, p.objLayout, []gpu.BindGroupEntry{
				{Binding: 0, Buffer: ringBuf, Size: velocityDrawUniformSize},
			})
			if err != nil {
				return err
			}
		}
		prepared = append(prepared, preparedDraw{mesh: d.Mesh, bg: bg, off: dynOff})
	}

	objPipe, err := p.objPipelineFor(dev, p.reversedZ)
	if err != nil {
		return err
	}

	p.colorAtt[0] = gpu.ColorAttachment{
		Texture:    p.velRT.Color,
		LoadOp:     gpu.LoadClear,
		StoreOp:    gpu.StoreStore,
		ClearColor: clearCol,
	}
	pass := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            p.objPassLabel,
		ColorAttachments: p.colorAtt[:],
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      p.velRT.Depth,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   clearDepth,
		},
	})
	pass.SetPipeline(objPipe)
	for _, pd := range prepared {
		p.dynOff[0] = pd.off
		pass.SetBindGroup(0, pd.bg, p.dynOff[:]...)
		pass.SetVertexBuffer(0, pd.mesh.VertexBuffer(), 0)
		if pd.mesh.Indexed() {
			pass.SetIndexBuffer(pd.mesh.IndexBuffer(), pd.mesh.IndexFormat(), 0)
			pass.DrawIndexed(pd.mesh.IndexCount(), 0, 0)
		} else {
			pass.Draw(pd.mesh.VertexCount(), 0)
		}
	}
	pass.End()
	return nil
}

// ComputeCameraVelocity runs a full-screen depth-reprojection pass reading depthTex
// and writing screen-space camera motion vectors `(currUV - prevUV)` into dstVel
// (or into [VelocityPass.Texture] when dstVel is nil). Uses homogeneous reprojection so
// standard-Z, finite reversed-Z, infinite reversed-Z (`Far = +Inf`), and orthographic
// projections (including negative Near) all work without per-object geometry draws.
func (p *VelocityPass) ComputeCameraVelocity(dev *gpu.Device, rec RenderPassRecorder, depthTex, dstVel *gpu.Texture) error {
	pushDebugGroup(rec, "render3d.velocity.camera")
	defer popDebugGroup(rec)
	if p == nil || p.closed {
		return fmt.Errorf("%w: velocity pass is not valid", ErrInvalidPostProcess)
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: velocity pass GPU resources are not valid"}
	}
	if rec == nil {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	if err := gtaoValidateDepthTex(depthTex, p.width, p.height); err != nil {
		return err
	}
	target := dstVel
	if target == nil {
		target = p.velRT.Color
	} else {
		if err := gtaoValidateColorTex("velocity destination", target, p.width, p.height, true); err != nil {
			return err
		}
		if target.Desc().Format.IsSRGB() {
			return fmt.Errorf("%w: velocity destination texture must not use sRGB format %s", ErrInvalidPostProcess, target.Desc().Format)
		}
	}

	dstFmt := target.Desc().Format
	pipe, err := p.camPipelineFor(dev, dstFmt)
	if err != nil {
		return err
	}
	ringBuf, dynOff, err := p.allocRingSlot(dev)
	if err != nil {
		return err
	}

	var encodeU8, revFlag, zeroSkyFlag, orthoFlag float32
	if !dstFmt.IsFloat() {
		encodeU8 = 1
	}
	if p.reversedZ {
		revFlag = 1
	}
	if p.zeroSkyVelocity {
		zeroSkyFlag = 1
	}
	if p.isOrtho {
		orthoFlag = 1
	}

	postPutMat4(p.camBuf[:], 0, p.invViewProj)
	postPutMat4(p.camBuf[:], 64, p.prevViewProj)
	postPutFloat32(p.camBuf[:], 128, encodeU8)
	postPutFloat32(p.camBuf[:], 132, revFlag)
	postPutFloat32(p.camBuf[:], 136, zeroSkyFlag)
	postPutFloat32(p.camBuf[:], 140, orthoFlag)
	postPutFloat32(p.camBuf[:], 144, p.jitterNDC.X*0.5)
	postPutFloat32(p.camBuf[:], 148, -p.jitterNDC.Y*0.5)
	postPutFloat32(p.camBuf[:], 152, 0)
	postPutFloat32(p.camBuf[:], 156, 0)
	dev.WriteBuffer(ringBuf, uint64(dynOff), p.camBuf[:])

	key := velocityBGKey{
		tex:   depthTex,
		texEp: depthTex.Epoch(),
		buf:   ringBuf,
		bufEp: ringBuf.Epoch(),
		kind:  2,
	}
	bg, staleIdx := p.lookupBG(key)
	if bg == nil {
		bg, err = p.storeBG(dev, key, staleIdx, p.camBGLabel, p.camLayout, []gpu.BindGroupEntry{
			{Binding: 0, Buffer: ringBuf, Size: velocityCamUniformSize},
			{Binding: 1, Texture: depthTex},
			{Binding: 2, Sampler: p.nearestSamp},
		})
		if err != nil {
			return err
		}
	}

	p.colorAtt[0] = gpu.ColorAttachment{
		Texture: target,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            p.camPassLabel,
		ColorAttachments: p.colorAtt[:],
	})
	pass.SetPipeline(pipe)
	p.dynOff[0] = dynOff
	pass.SetBindGroup(0, bg, p.dynOff[:]...)
	pass.SetVertexBuffer(0, p.vb, 0)
	pass.Draw(3, 0)
	pass.End()
	return nil
}

// Close releases all GPU resources owned by p. Safe to call on nil or more than once.
func (p *VelocityPass) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	var err error
	err = errors.Join(err, p.drainRetired())
	for i := range p.bgCache {
		if p.bgCache[i].group != nil {
			err = errors.Join(err, p.bgCache[i].group.Close())
		}
		disposeScope(p.bgCache[i].scope)
		p.bgCache[i] = velocityBGEntry{}
	}
	p.bgCache = nil
	for i := range p.camPipes {
		untrackGPUResource(p.camPipes[i].trackID)
		if p.camPipes[i].pipe != nil {
			err = errors.Join(err, p.camPipes[i].pipe.Close())
		}
	}
	p.camPipes = nil
	for i := range 2 {
		untrackGPUResource(p.objTrackIDs[i])
		p.objTrackIDs[i] = 0
		if p.objPipes[i] != nil {
			err = errors.Join(err, p.objPipes[i].Close())
			p.objPipes[i] = nil
		}
	}
	p.targetTrack.release()
	p.baseTrk.release()
	untrackGPUResource(p.ringTrackID)
	p.ringTrackID = 0
	err = errors.Join(err, postCloseAll(
		p.velRT,
		p.ringBuf,
		p.objLayout, p.camLayout,
		p.nearestSamp, p.vb,
	))
	p.velRT = nil
	p.ringBuf = nil
	p.objLayout = nil
	p.camLayout = nil
	p.nearestSamp = nil
	p.vb = nil
	disposeScope(p.targetScope)
	p.targetScope = nil
	disposeScope(p.ringScope)
	p.ringScope = nil
	disposeScope(p.baseScope)
	p.baseScope = nil
	return err
}

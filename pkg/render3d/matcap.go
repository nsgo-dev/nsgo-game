package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image/color"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidMatcap is wrapped by validation and lifecycle errors returned by
// [MatcapMaterial.Validate], [NewMatcapPipeline], and [MatcapPipeline].
var ErrInvalidMatcap = errors.New("render3d: invalid matcap")

const (
	matcapResourceOwner        = "matcap"
	matcapDrawUniformSize      = 192
	matcapRingDefaultCap       = 64
	matcapRingUnframedMaxSlots = 256
	matcapRingMaxSlots         = 16384
	matcapBGCacheLimit         = 64
	matcapUnframedRetiredCap   = 16
	matcapUVScale              = 0.495
)

// MatcapTangentVertexLayout returns the per-vertex tangent buffer layout bound
// at slot 1 (@location(3) vec4<f32>, matching glTF TANGENT with handedness in W)
// for [MatcapPipeline.DrawWithTangents].
func MatcapTangentVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   16,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x4, Offset: 0, Location: 3},
		},
	}
}

func matcapColoredTangentVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   16,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x4, Offset: 0, Location: 4},
		},
	}
}

// UploadMatcapTangents uploads a slice of per-vertex tangent vectors (XYZ direction,
// W handedness sign) to a GPU vertex buffer suitable for [MatcapPipeline.DrawWithTangents].
func UploadMatcapTangents(cx *core.Scope, dev *gpu.Device, tangents []math3d.Vec4, opts MeshUpload) (*gpu.Buffer, error) {
	if len(tangents) == 0 {
		return nil, fmt.Errorf("%w: empty tangent slice", ErrInvalidMatcap)
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: scope is disposed", ErrInvalidMatcap)
	}
	data := make([]byte, len(tangents)*16)
	for i, t := range tangents {
		if !finite(t.X) || !finite(t.Y) || !finite(t.Z) || !finite(t.W) {
			return nil, fmt.Errorf("%w: tangent %d is not finite", ErrInvalidMatcap, i)
		}
		off := i * 16
		binary.LittleEndian.PutUint32(data[off+0:], math.Float32bits(t.X))
		binary.LittleEndian.PutUint32(data[off+4:], math.Float32bits(t.Y))
		binary.LittleEndian.PutUint32(data[off+8:], math.Float32bits(t.Z))
		binary.LittleEndian.PutUint32(data[off+12:], math.Float32bits(t.W))
	}
	var (
		buf *gpu.Buffer
		err error
	)
	runInScope(cx, func() {
		buf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
			Label:    bufferLabel(opts.Label, "matcap tangents"),
			Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
			Data:     data,
			Retained: opts.Retained,
		})
	})
	if err != nil {
		return nil, err
	}
	return buf, nil
}

// MatcapMaterial configures spherical view-space normal MatCap shading.
//
// Texture is sampled using perspective-accurate view-space spherical normal UVs
// (matching Three.js MeshMatcapMaterial), multiplied by linear RGBA Color, and
// optionally perturbed by NormalMap in tangent space. When Texture is nil,
// [MatcapPipeline] binds an internal 1x1 white fallback texture. When NormalMap
// is nil or NormalScale is zero, the geometric vertex normal is used directly.
type MatcapMaterial struct {
	// Texture is the spherical MatCap texture (typically uploaded with TextureUpload{SRGB: true}).
	// When nil, MatcapPipeline binds an internal 1x1 white fallback texture.
	Texture *GPUTexture
	// Sampler is an optional sampler for Texture. When nil, MatcapPipeline binds an
	// internal linear clamp-to-edge sampler.
	Sampler *GPUSampler
	// NormalMap is an optional linear tangent-space normal map.
	// When nil or NormalScale is 0, normal perturbation is disabled.
	NormalMap *GPUTexture
	// NormalSampler is an optional sampler for NormalMap. When nil, MatcapPipeline
	// binds an internal linear repeat sampler.
	NormalSampler *GPUSampler
	// NormalScale scales the tangent-space normal map's X and Y components.
	// Zero disables normal map perturbation. DefaultMatcapMaterial sets 1.
	NormalScale float32
	// Color is the linear RGBA tint and opacity multiplier (RGB >= 0, A in [0, 1]).
	// DefaultMatcapMaterial sets [1, 1, 1, 1].
	Color [4]float32
	// AlphaMode selects opaque, alpha-masked cutout, or alpha-blended transparency.
	AlphaMode AlphaMode
	// AlphaCutoff is the discard threshold for [AlphaMask] (default 0.5).
	AlphaCutoff float32
	// DoubleSided disables backface culling and flips the shading normal on back faces.
	DoubleSided bool
	// DepthWrite optionally overrides depth writing (nil defaults to AlphaMode != AlphaBlend && !NoDepthTest).
	DepthWrite *bool
	// NoDepthTest disables depth testing ([gpu.CompareAlways]).
	NoDepthTest bool
	// UVTransform optionally scales and offsets UVs used to sample NormalMap. Zero is identity.
	UVTransform UVTransform
	// UVRotation optionally rotates NormalMap UVs counter-clockwise in radians.
	UVRotation float32
}

// DefaultMatcapMaterial returns an opaque white [MatcapMaterial] with NormalScale 1 and AlphaCutoff 0.5.
func DefaultMatcapMaterial() MatcapMaterial {
	return MatcapMaterial{
		NormalScale: 1,
		Color:       [4]float32{1, 1, 1, 1},
		AlphaMode:   AlphaOpaque,
		AlphaCutoff: 0.5,
	}
}

// Validate checks that m's scalar parameters and any attached GPU texture or sampler
// handles are valid. Every error wraps [ErrInvalidMatcap].
func (m MatcapMaterial) Validate() error {
	for i := range 3 {
		if !finite(m.Color[i]) || m.Color[i] < 0 {
			return fmt.Errorf("%w: Color[%d] = %v must be finite and non-negative", ErrInvalidMatcap, i, m.Color[i])
		}
	}
	if !finite(m.Color[3]) || m.Color[3] < 0 || m.Color[3] > 1 {
		return fmt.Errorf("%w: Color[3] = %v must be finite in [0, 1]", ErrInvalidMatcap, m.Color[3])
	}
	if !finite(m.NormalScale) {
		return fmt.Errorf("%w: NormalScale = %v must be finite", ErrInvalidMatcap, m.NormalScale)
	}
	if !validAlphaMode(m.AlphaMode) {
		return fmt.Errorf("%w: invalid AlphaMode %d", ErrInvalidMatcap, m.AlphaMode)
	}
	if !finite(m.AlphaCutoff) || m.AlphaCutoff < 0 {
		return fmt.Errorf("%w: AlphaCutoff = %v must be finite and non-negative", ErrInvalidMatcap, m.AlphaCutoff)
	}
	if !finite(m.UVRotation) {
		return fmt.Errorf("%w: UVRotation = %v must be finite", ErrInvalidMatcap, m.UVRotation)
	}
	if !finite(m.UVTransform.Scale[0]) || !finite(m.UVTransform.Scale[1]) ||
		!finite(m.UVTransform.Offset[0]) || !finite(m.UVTransform.Offset[1]) {
		return fmt.Errorf("%w: UVTransform must be finite", ErrInvalidMatcap)
	}
	if m.Texture != nil && !m.Texture.Valid() {
		return fmt.Errorf("%w: Texture is not valid", ErrInvalidMatcap)
	}
	if m.Sampler != nil && !m.Sampler.Valid() {
		return fmt.Errorf("%w: Sampler is not valid", ErrInvalidMatcap)
	}
	if m.NormalMap != nil && !m.NormalMap.Valid() {
		return fmt.Errorf("%w: NormalMap is not valid", ErrInvalidMatcap)
	}
	if m.NormalSampler != nil && !m.NormalSampler.Valid() {
		return fmt.Errorf("%w: NormalSampler is not valid", ErrInvalidMatcap)
	}
	return nil
}

// EvaluateMatcapUV computes the perspective-accurate view-space spherical MatCap UV
// matching Three.js MeshMatcapMaterial and [MatcapPipeline]'s WGSL shader.
//
// viewDir points from the shaded surface toward the camera in view space (for an
// orthographic camera, pass Vec3{0, 0, 1}). viewNormal is the shading normal in view
// space. Degenerate vectors fall back to Vec3{0, 0, 1}, and viewDir near the vertical
// poles (|viewDir.Y| > 0.999) switches cleanly to the horizontal basis (1, 0, 0).
func EvaluateMatcapUV(viewDir, viewNormal math3d.Vec3) math3d.Vec2 {
	vd := safeNormalizeVec3(viewDir, math3d.Vec3{Z: 1})
	nv := safeNormalizeVec3(viewNormal, math3d.Vec3{Z: 1})

	var x math3d.Vec3
	if math.Abs(float64(vd.Y)) > 0.999 {
		x = math3d.Vec3{X: 1}
	} else {
		x = safeNormalizeVec3(math3d.Vec3{X: vd.Z, Z: -vd.X}, math3d.Vec3{X: 1})
	}
	y := safeNormalizeVec3(vd.Cross(x), math3d.Vec3{Y: 1})

	u := unlitClamp01(x.Dot(nv)*matcapUVScale + 0.5)
	v := unlitClamp01(-y.Dot(nv)*matcapUVScale + 0.5)
	return math3d.Vec2{X: u, Y: v}
}

// PerturbMatcapNormal perturbs a world-space geometric normal by a tangent-space normal
// map texel in [0, 1]^3 using the vertex tangent frame (with handedness in W) and optional
// double-sided back-face flip, matching [MatcapPipeline]'s WGSL shader.
func PerturbMatcapNormal(worldNormal math3d.Vec3, worldTangent math3d.Vec4, normalTexel [3]float32, normalScale float32, doubleSided, frontFacing bool) math3d.Vec3 {
	n := safeNormalizeVec3(worldNormal, math3d.Vec3{Y: 1})
	if !finite(normalScale) || normalScale == 0 {
		if doubleSided && !frontFacing {
			return n.Neg()
		}
		return n
	}

	tRaw := math3d.Vec3{X: worldTangent.X, Y: worldTangent.Y, Z: worldTangent.Z}
	tProj := tRaw.Sub(n.Scale(n.Dot(tRaw)))
	if tProj.LenSq() > 1e-12 {
		t := tProj.Norm()
		sign := float32(1)
		if worldTangent.W < 0 {
			sign = -1
		}
		b := n.Cross(t).Scale(sign)
		if doubleSided && !frontFacing {
			n = n.Neg()
			t = t.Neg()
			b = b.Neg()
		}
		tnX := (normalTexel[0]*2 - 1) * normalScale
		tnY := (normalTexel[1]*2 - 1) * normalScale
		tnZ := normalTexel[2]*2 - 1
		perturbed := t.Scale(tnX).Add(b.Scale(tnY)).Add(n.Scale(tnZ))
		return safeNormalizeVec3(perturbed, n)
	}
	if doubleSided && !frontFacing {
		return n.Neg()
	}
	return n
}

// MatcapSample holds the CPU reference shading result produced by [ShadeMatcapCPU].
type MatcapSample struct {
	// UV is the spherical MatCap texture coordinate produced by [EvaluateMatcapUV].
	UV math3d.Vec2
	// Linear holds the shaded linear RGBA color (with alpha 1.0 for opaque and surviving cutout fragments).
	Linear [4]float32
	// SRGB holds the IEC 61966-2-1 sRGB-encoded RGB and linear alpha in [0, 1].
	SRGB [4]float32
	// Discarded reports whether [AlphaMask] discarded the fragment.
	Discarded bool
}

// RGBA8 quantizes s.SRGB into an 8-bit [color.RGBA] matching an RGBA8Unorm framebuffer pixel.
func (s MatcapSample) RGBA8() color.RGBA {
	if s.Discarded {
		return color.RGBA{}
	}
	return color.RGBA{
		R: unlitUnitToByte(s.SRGB[0]),
		G: unlitUnitToByte(s.SRGB[1]),
		B: unlitUnitToByte(s.SRGB[2]),
		A: unlitUnitToByte(s.SRGB[3]),
	}
}

// ShadeMatcapCPU evaluates the MatCap shading equation on the CPU, matching
// [MatcapPipeline]'s WGSL fragment shaders.
//
// Pass matcapTexelLinear as the linear RGBA texel sampled from mat.Texture at
// EvaluateMatcapUV(viewDir, viewNormal) (or [1, 1, 1, 1] when Texture is nil).
func ShadeMatcapCPU(mat MatcapMaterial, matcapTexelLinear [4]float32, viewDir, viewNormal math3d.Vec3) MatcapSample {
	uv := EvaluateMatcapUV(viewDir, viewNormal)
	r := matcapTexelLinear[0] * mat.Color[0]
	g := matcapTexelLinear[1] * mat.Color[1]
	b := matcapTexelLinear[2] * mat.Color[2]
	a := matcapTexelLinear[3] * mat.Color[3]

	outAlpha := float32(1)
	switch mat.AlphaMode {
	case AlphaMask:
		if a < mat.AlphaCutoff {
			return MatcapSample{UV: uv, Discarded: true}
		}
		outAlpha = 1
	case AlphaBlend:
		outAlpha = unlitClamp01(a)
	default:
		outAlpha = 1
	}

	lin := [4]float32{r, g, b, outAlpha}
	srgb := [4]float32{
		unlitLinearToSRGB(r),
		unlitLinearToSRGB(g),
		unlitLinearToSRGB(b),
		outAlpha,
	}
	return MatcapSample{
		UV:     uv,
		Linear: lin,
		SRGB:   srgb,
	}
}

func safeNormalizeVec3(v, fallback math3d.Vec3) math3d.Vec3 {
	if !finite3(v) {
		return fallback
	}
	l2 := v.LenSq()
	if l2 <= 1e-12 || !finite(l2) {
		return fallback
	}
	inv := float32(1.0 / math.Sqrt(float64(l2)))
	return v.Scale(inv)
}

func matcapMat3Det(m math3d.Mat4) float32 {
	c0 := math3d.Vec3{X: m[0], Y: m[1], Z: m[2]}
	c1 := math3d.Vec3{X: m[4], Y: m[5], Z: m[6]}
	c2 := math3d.Vec3{X: m[8], Y: m[9], Z: m[10]}
	return c0.Cross(c1).Dot(c2)
}

const matcapCommonWGSL = CameraWGSL + `
struct MatcapDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	color: vec4<f32>,
	params: vec4<f32>,       // x=alpha_cutoff, y=alpha_mode, z=normal_scale, w=double_sided
	uv_transform: vec4<f32>, // xy=scale, zw=offset
	extra: vec4<f32>,        // x=uv_rotation, y=det_sign, z=has_normal_map, w=unused
}

@group(1) @binding(0) var<uniform> matcap_draw: MatcapDrawUniform;
@group(2) @binding(0) var matcap_tex: texture_2d<f32>;
@group(2) @binding(1) var matcap_samp: sampler;
@group(2) @binding(2) var matcap_norm_tex: texture_2d<f32>;
@group(2) @binding(3) var matcap_norm_samp: sampler;

fn matcap_transform_uv(uv: vec2<f32>, xform: vec4<f32>, rot: f32) -> vec2<f32> {
	var p = uv * xform.xy;
	if (abs(rot) > 1e-7) {
		let c = cos(rot);
		let s = sin(rot);
		p = vec2<f32>(p.x * c + p.y * s, -p.x * s + p.y * c);
	}
	return p + xform.zw;
}

fn matcap_safe_normalize(v: vec3<f32>, fallback: vec3<f32>) -> vec3<f32> {
	let l2 = dot(v, v);
	if (l2 > 1e-12 && l2 < 1e30) {
		return v * inverseSqrt(l2);
	}
	return fallback;
}

fn matcap_eval_uv(view_dir: vec3<f32>, n_view: vec3<f32>) -> vec2<f32> {
	var x: vec3<f32>;
	if (abs(view_dir.y) > 0.999) {
		x = vec3<f32>(1.0, 0.0, 0.0);
	} else {
		let raw_x = vec3<f32>(view_dir.z, 0.0, -view_dir.x);
		x = matcap_safe_normalize(raw_x, vec3<f32>(1.0, 0.0, 0.0));
	}
	let y = matcap_safe_normalize(cross(view_dir, x), vec3<f32>(0.0, 1.0, 0.0));
	let raw_uv = vec2<f32>(dot(x, n_view), -dot(y, n_view)) * 0.495 + vec2<f32>(0.5, 0.5);
	return clamp(raw_uv, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
}

fn matcap_linear_to_srgb_ch(c: f32) -> f32 {
	let v = clamp(c, 0.0, 1.0);
	if (v <= 0.0031308) {
		return v * 12.92;
	}
	return 1.055 * pow(max(v, 1e-5), 1.0 / 2.4) - 0.055;
}

fn matcap_linear_to_srgb(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		matcap_linear_to_srgb_ch(rgb.x),
		matcap_linear_to_srgb_ch(rgb.y),
		matcap_linear_to_srgb_ch(rgb.z),
	);
}
`

const matcapBaseWGSL = matcapCommonWGSL + `
struct MatcapVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct MatcapVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

@vertex
fn vs_main(in: MatcapVertexIn) -> MatcapVertexOut {
	var out: MatcapVertexOut;
	let world = matcap_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world;
	out.world_pos = world.xyz;
	out.world_normal = (matcap_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	out.uv = matcap_transform_uv(in.uv, matcap_draw.uv_transform, matcap_draw.extra.x);
	return out;
}

fn matcap_shade(in: MatcapVertexOut, front_facing: bool) -> vec4<f32> {
	let normal_texel = textureSample(matcap_norm_tex, matcap_norm_samp, in.uv);
	var n = matcap_safe_normalize(in.world_normal, vec3<f32>(0.0, 1.0, 0.0));
	if (matcap_draw.extra.z > 0.5 && abs(matcap_draw.params.z) > 1e-7) {
		var t_ref = vec3<f32>(1.0, 0.0, 0.0);
		if (abs(n.x) > 0.99) {
			t_ref = vec3<f32>(0.0, 0.0, 1.0);
		}
		var t = matcap_safe_normalize(t_ref - n * dot(n, t_ref), vec3<f32>(1.0, 0.0, 0.0));
		var b = matcap_safe_normalize(cross(n, t), vec3<f32>(0.0, 1.0, 0.0));
		if (matcap_draw.params.w > 0.5 && !front_facing) {
			n = -n;
			t = -t;
			b = -b;
		}
		let tn = vec3<f32>((normal_texel.xy * 2.0 - 1.0) * matcap_draw.params.z, normal_texel.z * 2.0 - 1.0);
		n = matcap_safe_normalize(t * tn.x + b * tn.y + n * tn.z, n);
	} else if (matcap_draw.params.w > 0.5 && !front_facing) {
		n = -n;
	}

	let n_view = matcap_safe_normalize((camera.view * vec4<f32>(n, 0.0)).xyz, vec3<f32>(0.0, 0.0, 1.0));
	var view_dir = vec3<f32>(0.0, 0.0, 1.0);
	if (camera.eye.w > 0.5) {
		let view_pos = (camera.view * vec4<f32>(in.world_pos, 1.0)).xyz;
		view_dir = matcap_safe_normalize(-view_pos, vec3<f32>(0.0, 0.0, 1.0));
	}
	let uv = matcap_eval_uv(view_dir, n_view);
	let texel = textureSample(matcap_tex, matcap_samp, uv);
	let base = texel * matcap_draw.color;

	var out_alpha = 1.0;
	if (matcap_draw.params.y > 0.5 && matcap_draw.params.y < 1.5) {
		if (base.a < matcap_draw.params.x) {
			discard;
		}
		out_alpha = 1.0;
	} else if (matcap_draw.params.y >= 1.5) {
		out_alpha = clamp(base.a, 0.0, 1.0);
	}
	return vec4<f32>(base.rgb, out_alpha);
}

@fragment
fn fs_main(in: MatcapVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	let c = matcap_shade(in, front_facing);
	return vec4<f32>(matcap_linear_to_srgb(c.rgb), c.a);
}

@fragment
fn fs_linear(in: MatcapVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	return matcap_shade(in, front_facing);
}
`

const matcapTangentWGSL = matcapCommonWGSL + `
struct MatcapVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) tangent: vec4<f32>,
}

struct MatcapVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) world_tangent: vec4<f32>,
}

@vertex
fn vs_main(in: MatcapVertexIn) -> MatcapVertexOut {
	var out: MatcapVertexOut;
	let world = matcap_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world;
	out.world_pos = world.xyz;
	out.world_normal = (matcap_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	out.uv = matcap_transform_uv(in.uv, matcap_draw.uv_transform, matcap_draw.extra.x);
	let u_sign = select(1.0, -1.0, matcap_draw.uv_transform.x < 0.0);
	let v_sign = select(1.0, -1.0, matcap_draw.uv_transform.y < 0.0);
	let det_sign = matcap_draw.extra.y;
	out.world_tangent = vec4<f32>((matcap_draw.model * vec4<f32>(in.tangent.xyz * u_sign, 0.0)).xyz, in.tangent.w * u_sign * v_sign * det_sign);
	return out;
}

fn matcap_shade(in: MatcapVertexOut, front_facing: bool) -> vec4<f32> {
	let normal_texel = textureSample(matcap_norm_tex, matcap_norm_samp, in.uv);
	var n = matcap_safe_normalize(in.world_normal, vec3<f32>(0.0, 1.0, 0.0));
	if (matcap_draw.extra.z > 0.5 && abs(matcap_draw.params.z) > 1e-7) {
		let t_proj = in.world_tangent.xyz - n * dot(n, in.world_tangent.xyz);
		if (dot(t_proj, t_proj) > 1e-12) {
			var t = normalize(t_proj);
			var b = cross(n, t) * select(1.0, -1.0, in.world_tangent.w < 0.0);
			if (matcap_draw.params.w > 0.5 && !front_facing) {
				n = -n;
				t = -t;
				b = -b;
			}
			let tn = vec3<f32>((normal_texel.xy * 2.0 - 1.0) * matcap_draw.params.z, normal_texel.z * 2.0 - 1.0);
			n = matcap_safe_normalize(t * tn.x + b * tn.y + n * tn.z, n);
		} else if (matcap_draw.params.w > 0.5 && !front_facing) {
			n = -n;
		}
	} else if (matcap_draw.params.w > 0.5 && !front_facing) {
		n = -n;
	}

	let n_view = matcap_safe_normalize((camera.view * vec4<f32>(n, 0.0)).xyz, vec3<f32>(0.0, 0.0, 1.0));
	var view_dir = vec3<f32>(0.0, 0.0, 1.0);
	if (camera.eye.w > 0.5) {
		let view_pos = (camera.view * vec4<f32>(in.world_pos, 1.0)).xyz;
		view_dir = matcap_safe_normalize(-view_pos, vec3<f32>(0.0, 0.0, 1.0));
	}
	let uv = matcap_eval_uv(view_dir, n_view);
	let texel = textureSample(matcap_tex, matcap_samp, uv);
	let base = texel * matcap_draw.color;

	var out_alpha = 1.0;
	if (matcap_draw.params.y > 0.5 && matcap_draw.params.y < 1.5) {
		if (base.a < matcap_draw.params.x) {
			discard;
		}
		out_alpha = 1.0;
	} else if (matcap_draw.params.y >= 1.5) {
		out_alpha = clamp(base.a, 0.0, 1.0);
	}
	return vec4<f32>(base.rgb, out_alpha);
}

@fragment
fn fs_main(in: MatcapVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	let c = matcap_shade(in, front_facing);
	return vec4<f32>(matcap_linear_to_srgb(c.rgb), c.a);
}

@fragment
fn fs_linear(in: MatcapVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	return matcap_shade(in, front_facing);
}
`

const matcapColoredBaseWGSL = matcapCommonWGSL + `
struct MatcapVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) color: vec4<f32>,
}

struct MatcapVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) color: vec4<f32>,
}

@vertex
fn vs_main(in: MatcapVertexIn) -> MatcapVertexOut {
	var out: MatcapVertexOut;
	let world = matcap_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world;
	out.world_pos = world.xyz;
	out.world_normal = (matcap_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	out.uv = matcap_transform_uv(in.uv, matcap_draw.uv_transform, matcap_draw.extra.x);
	out.color = in.color;
	return out;
}

fn matcap_shade(in: MatcapVertexOut, front_facing: bool) -> vec4<f32> {
	let normal_texel = textureSample(matcap_norm_tex, matcap_norm_samp, in.uv);
	var n = matcap_safe_normalize(in.world_normal, vec3<f32>(0.0, 1.0, 0.0));
	if (matcap_draw.extra.z > 0.5 && abs(matcap_draw.params.z) > 1e-7) {
		var t_ref = vec3<f32>(1.0, 0.0, 0.0);
		if (abs(n.x) > 0.99) {
			t_ref = vec3<f32>(0.0, 0.0, 1.0);
		}
		var t = matcap_safe_normalize(t_ref - n * dot(n, t_ref), vec3<f32>(1.0, 0.0, 0.0));
		var b = matcap_safe_normalize(cross(n, t), vec3<f32>(0.0, 1.0, 0.0));
		if (matcap_draw.params.w > 0.5 && !front_facing) {
			n = -n;
			t = -t;
			b = -b;
		}
		let tn = vec3<f32>((normal_texel.xy * 2.0 - 1.0) * matcap_draw.params.z, normal_texel.z * 2.0 - 1.0);
		n = matcap_safe_normalize(t * tn.x + b * tn.y + n * tn.z, n);
	} else if (matcap_draw.params.w > 0.5 && !front_facing) {
		n = -n;
	}

	let n_view = matcap_safe_normalize((camera.view * vec4<f32>(n, 0.0)).xyz, vec3<f32>(0.0, 0.0, 1.0));
	var view_dir = vec3<f32>(0.0, 0.0, 1.0);
	if (camera.eye.w > 0.5) {
		let view_pos = (camera.view * vec4<f32>(in.world_pos, 1.0)).xyz;
		view_dir = matcap_safe_normalize(-view_pos, vec3<f32>(0.0, 0.0, 1.0));
	}
	let uv = matcap_eval_uv(view_dir, n_view);
	let texel = textureSample(matcap_tex, matcap_samp, uv);
	let base = texel * matcap_draw.color * max(in.color, vec4<f32>(0.0));

	var out_alpha = 1.0;
	if (matcap_draw.params.y > 0.5 && matcap_draw.params.y < 1.5) {
		if (base.a < matcap_draw.params.x) {
			discard;
		}
		out_alpha = 1.0;
	} else if (matcap_draw.params.y >= 1.5) {
		out_alpha = clamp(base.a, 0.0, 1.0);
	}
	return vec4<f32>(base.rgb, out_alpha);
}

@fragment
fn fs_main(in: MatcapVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	let c = matcap_shade(in, front_facing);
	return vec4<f32>(matcap_linear_to_srgb(c.rgb), c.a);
}

@fragment
fn fs_linear(in: MatcapVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	return matcap_shade(in, front_facing);
}
`

const matcapColoredTangentWGSL = matcapCommonWGSL + `
struct MatcapVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) color: vec4<f32>,
	@location(4) tangent: vec4<f32>,
}

struct MatcapVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) world_tangent: vec4<f32>,
	@location(4) color: vec4<f32>,
}

@vertex
fn vs_main(in: MatcapVertexIn) -> MatcapVertexOut {
	var out: MatcapVertexOut;
	let world = matcap_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world;
	out.world_pos = world.xyz;
	out.world_normal = (matcap_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	out.uv = matcap_transform_uv(in.uv, matcap_draw.uv_transform, matcap_draw.extra.x);
	let u_sign = select(1.0, -1.0, matcap_draw.uv_transform.x < 0.0);
	let v_sign = select(1.0, -1.0, matcap_draw.uv_transform.y < 0.0);
	let det_sign = matcap_draw.extra.y;
	out.world_tangent = vec4<f32>((matcap_draw.model * vec4<f32>(in.tangent.xyz * u_sign, 0.0)).xyz, in.tangent.w * u_sign * v_sign * det_sign);
	out.color = in.color;
	return out;
}

fn matcap_shade(in: MatcapVertexOut, front_facing: bool) -> vec4<f32> {
	let normal_texel = textureSample(matcap_norm_tex, matcap_norm_samp, in.uv);
	var n = matcap_safe_normalize(in.world_normal, vec3<f32>(0.0, 1.0, 0.0));
	if (matcap_draw.extra.z > 0.5 && abs(matcap_draw.params.z) > 1e-7) {
		let t_proj = in.world_tangent.xyz - n * dot(n, in.world_tangent.xyz);
		if (dot(t_proj, t_proj) > 1e-12) {
			var t = normalize(t_proj);
			var b = cross(n, t) * select(1.0, -1.0, in.world_tangent.w < 0.0);
			if (matcap_draw.params.w > 0.5 && !front_facing) {
				n = -n;
				t = -t;
				b = -b;
			}
			let tn = vec3<f32>((normal_texel.xy * 2.0 - 1.0) * matcap_draw.params.z, normal_texel.z * 2.0 - 1.0);
			n = matcap_safe_normalize(t * tn.x + b * tn.y + n * tn.z, n);
		} else if (matcap_draw.params.w > 0.5 && !front_facing) {
			n = -n;
		}
	} else if (matcap_draw.params.w > 0.5 && !front_facing) {
		n = -n;
	}

	let n_view = matcap_safe_normalize((camera.view * vec4<f32>(n, 0.0)).xyz, vec3<f32>(0.0, 0.0, 1.0));
	var view_dir = vec3<f32>(0.0, 0.0, 1.0);
	if (camera.eye.w > 0.5) {
		let view_pos = (camera.view * vec4<f32>(in.world_pos, 1.0)).xyz;
		view_dir = matcap_safe_normalize(-view_pos, vec3<f32>(0.0, 0.0, 1.0));
	}
	let uv = matcap_eval_uv(view_dir, n_view);
	let texel = textureSample(matcap_tex, matcap_samp, uv);
	let base = texel * matcap_draw.color * max(in.color, vec4<f32>(0.0));

	var out_alpha = 1.0;
	if (matcap_draw.params.y > 0.5 && matcap_draw.params.y < 1.5) {
		if (base.a < matcap_draw.params.x) {
			discard;
		}
		out_alpha = 1.0;
	} else if (matcap_draw.params.y >= 1.5) {
		out_alpha = clamp(base.a, 0.0, 1.0);
	}
	return vec4<f32>(base.rgb, out_alpha);
}

@fragment
fn fs_main(in: MatcapVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	let c = matcap_shade(in, front_facing);
	return vec4<f32>(matcap_linear_to_srgb(c.rgb), c.a);
}

@fragment
fn fs_linear(in: MatcapVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	return matcap_shade(in, front_facing);
}
`

// MatcapPipelineOptions configures [NewMatcapPipeline].
type MatcapPipelineOptions struct {
	// Label prefixes debug labels on GPU resources and pipelines.
	Label string
	// ColorFormat sets the color attachment format; gpu.FormatUndefined defaults to dev.SurfaceFormat().
	// An sRGB format selects linear fragment output so the hardware encodes gamma once.
	ColorFormat gpu.TextureFormat
	// DepthFormat enables depth testing when non-zero.
	DepthFormat gpu.TextureFormat
	// SampleCount sets the MSAA sample count (0 or 1 disables multisampling).
	SampleCount int
	// LinearOutput outputs linear RGB without software sRGB encoding (for HDR targets).
	LinearOutput bool
	// ReversedZ selects gpu.CompareGreater depth comparison instead of gpu.CompareLess.
	ReversedZ bool
	// AlphaMode sets the default alpha mode for the initial precompiled pipeline variant.
	AlphaMode AlphaMode
	// BlendState optionally overrides the color blend state when AlphaMode is AlphaBlend.
	BlendState *gpu.BlendState
	// DoubleSided forces double-sided rendering across all draws on this pipeline (OR'd with MatcapMaterial.DoubleSided).
	DoubleSided bool
	// CullFront culls front faces instead of back faces.
	CullFront bool
	// Mirrored flips baseline front-face winding parity (XOR'd with negative-determinant model matrices).
	Mirrored bool
	// DepthWrite optionally sets the default depth-write behavior when MatcapMaterial.DepthWrite is nil.
	DepthWrite *bool
	// NoDepthTest forces depth testing off across all draws on this pipeline (OR'd with MatcapMaterial.NoDepthTest).
	NoDepthTest bool
	// Retained opts allocated GPU resources and pipelines into automatic device-loss restoration.
	Retained bool
}

type matcapPipeKey struct {
	hasTangents bool
	colored     bool
	alphaBlend  bool
	doubleSided bool
	cullFront   bool
	mirrored    bool
	depthWrite  bool
	noDepthTest bool
}

type matcapPipeEntry struct {
	key     matcapPipeKey
	pipe    *gpu.Pipeline
	trackID uint64
}

type matcapTexKey struct {
	matcapTex  *gpu.Texture
	matcapSamp *gpu.Sampler
	normalTex  *gpu.Texture
	normalSamp *gpu.Sampler
}

type matcapTexBGEntry struct {
	key   matcapTexKey
	scope *core.Scope
	group *gpu.BindGroup
}

type matcapRetired struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	group   *gpu.BindGroup
	trackID uint64
}

// MatcapPipeline renders meshes with view-space spherical MatCap textures and
// optional tangent-space normal maps.
//
// It manages its own bounded dynamic-offset draw uniform ring buffer, 1x1 fallback
// matcap and normal textures, cached texture bind groups, and lazily cached pipeline
// variants. Call [MatcapPipeline.BeginFrame] once per submitted frame to reset the
// ring cursor and release any deferred GPU retirements.
type MatcapPipeline struct {
	cx          *core.Scope
	baseScope   *core.Scope
	dev         *gpu.Device
	camLayout   *gpu.BindGroupLayout
	label       string
	colorFmt    gpu.TextureFormat
	depthFmt    gpu.TextureFormat
	sampleCount int
	linearOut   bool
	reversedZ   bool
	blendState  *gpu.BlendState
	defaultOpts MatcapPipelineOptions
	retained    bool
	closed      bool

	drawLayout *gpu.BindGroupLayout
	texLayout  *gpu.BindGroupLayout

	baseMod           *gpu.ShaderModule
	coloredBaseMod    *gpu.ShaderModule
	tangentMod        *gpu.ShaderModule
	coloredTangentMod *gpu.ShaderModule

	fallbackMatcapTex *gpu.Texture
	fallbackNormalTex *gpu.Texture
	fallbackMatcapSmp *gpu.Sampler
	fallbackNormalSmp *gpu.Sampler
	fallbackTrackIDs  [2]uint64

	ringScope    *core.Scope
	ringBuf      *gpu.Buffer
	ringBG       *gpu.BindGroup
	ringAlign    uint64
	ringCap      int
	ringCursor   int
	pinnedSlot   int
	ringTrackID  uint64
	frameStarted bool

	pipes   []matcapPipeEntry
	bgCache []matcapTexBGEntry
	retired []matcapRetired
	scratch [matcapDrawUniformSize]byte
}

// NewMatcapPipeline creates a [MatcapPipeline] on dev scoped to cx using camLayout
// at [CameraGroup] (@group(0)).
func NewMatcapPipeline(cx *core.Scope, dev *gpu.Device, camLayout *gpu.BindGroupLayout, opts MatcapPipelineOptions) (*MatcapPipeline, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: scope is disposed", ErrInvalidMatcap)
	}
	if camLayout == nil || !camLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid camera bind group layout"}
	}
	if !validAlphaMode(opts.AlphaMode) {
		return nil, fmt.Errorf("%w: invalid AlphaMode %d", ErrInvalidMatcap, opts.AlphaMode)
	}

	label := opts.Label
	if label == "" {
		label = "render3d.matcap"
	}
	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
		if colorFmt == gpu.FormatUndefined {
			colorFmt = gpu.FormatRGBA8Unorm
		}
	}
	sampleCount := ClampSampleCount(dev, opts.SampleCount)
	if sampleCount < 1 {
		sampleCount = 1
	}

	baseMod, err := compileCachedWGSL(matcapBaseWGSL)
	if err != nil {
		return nil, fmt.Errorf("%w: compile matcap shader: %v", ErrInvalidMatcap, err)
	}

	minAlign := uint64(dev.Limits().MinUniformBufferAlignment)
	if minAlign < 256 {
		minAlign = 256
	}
	align := alignUpU64(matcapDrawUniformSize, minAlign)

	baseScope := ownedChildScope(cx)
	var blendCopy *gpu.BlendState
	if opts.BlendState != nil {
		bc := *opts.BlendState
		blendCopy = &bc
	}
	p := &MatcapPipeline{
		cx:          cx,
		baseScope:   baseScope,
		dev:         dev,
		camLayout:   camLayout,
		label:       label,
		colorFmt:    colorFmt,
		depthFmt:    opts.DepthFormat,
		sampleCount: sampleCount,
		linearOut:   opts.LinearOutput || colorFmt.IsSRGB(),
		reversedZ:   opts.ReversedZ,
		blendState:  blendCopy,
		defaultOpts: opts,
		retained:    opts.Retained,
		baseMod:     baseMod,
		ringAlign:   align,
		ringCap:     matcapRingDefaultCap,
		pinnedSlot:  -1,
	}

	var initErr error
	runInScope(baseScope, func() {
		p.drawLayout, initErr = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".draw.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{
					Binding:          0,
					Visibility:       gpu.StageVertex | gpu.StageFragment,
					Type:             gpu.BindingUniform,
					HasDynamicOffset: true,
				},
			},
		})
		if initErr != nil {
			return
		}
		p.texLayout, initErr = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".tex.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		})
		if initErr != nil {
			return
		}

		// 1x1 fallback white sRGB matcap texture.
		p.fallbackMatcapTex, initErr = dev.CreateTexture(baseScope, gpu.TextureDesc{
			Label:    label + ".fallback.matcap",
			Width:    1,
			Height:   1,
			Format:   gpu.FormatRGBA8UnormSRGB,
			Usage:    gpu.TextureSampled | gpu.TextureCopyDst,
			Retained: opts.Retained,
		})
		if initErr != nil {
			return
		}
		dev.WriteTextureMip(p.fallbackMatcapTex, 0, 0, []byte{255, 255, 255, 255}, 4)
		p.fallbackTrackIDs[0] = trackGPUResource(baseScope, GPUResource{
			Label:  label + ".fallback.matcap",
			Kind:   GPUResourceTexture,
			Bytes:  4,
			Format: gpu.FormatRGBA8UnormSRGB.String(),
			Owner:  matcapResourceOwner,
		})

		// 1x1 fallback flat tangent-space normal texture (0.5, 0.5, 1.0).
		p.fallbackNormalTex, initErr = dev.CreateTexture(baseScope, gpu.TextureDesc{
			Label:    label + ".fallback.normal",
			Width:    1,
			Height:   1,
			Format:   gpu.FormatRGBA8Unorm,
			Usage:    gpu.TextureSampled | gpu.TextureCopyDst,
			Retained: opts.Retained,
		})
		if initErr != nil {
			return
		}
		dev.WriteTextureMip(p.fallbackNormalTex, 0, 0, []byte{128, 128, 255, 255}, 4)
		p.fallbackTrackIDs[1] = trackGPUResource(baseScope, GPUResource{
			Label:  label + ".fallback.normal",
			Kind:   GPUResourceTexture,
			Bytes:  4,
			Format: gpu.FormatRGBA8Unorm.String(),
			Owner:  matcapResourceOwner,
		})

		p.fallbackMatcapSmp, initErr = dev.CreateSampler(baseScope, gpu.SamplerDesc{
			Label:        label + ".fallback.matcap.sampler",
			MinFilter:    gpu.FilterLinear,
			MagFilter:    gpu.FilterLinear,
			MipmapFilter: gpu.FilterLinear,
			AddressU:     gpu.AddressClampToEdge,
			AddressV:     gpu.AddressClampToEdge,
			AddressW:     gpu.AddressClampToEdge,
			Retained:     opts.Retained,
		})
		if initErr != nil {
			return
		}
		p.fallbackNormalSmp, initErr = dev.CreateSampler(baseScope, gpu.SamplerDesc{
			Label:        label + ".fallback.normal.sampler",
			MinFilter:    gpu.FilterLinear,
			MagFilter:    gpu.FilterLinear,
			MipmapFilter: gpu.FilterLinear,
			AddressU:     gpu.AddressRepeat,
			AddressV:     gpu.AddressRepeat,
			AddressW:     gpu.AddressRepeat,
			Retained:     opts.Retained,
		})
	})
	if initErr != nil {
		_ = p.Close()
		return nil, initErr
	}

	if err := p.initRing(); err != nil {
		_ = p.Close()
		return nil, err
	}

	defDW := opts.AlphaMode != AlphaBlend && !opts.NoDepthTest
	if opts.DepthWrite != nil {
		defDW = *opts.DepthWrite
	}
	initKey := matcapPipeKey{
		alphaBlend:  opts.AlphaMode == AlphaBlend,
		doubleSided: opts.DoubleSided,
		cullFront:   opts.CullFront,
		mirrored:    opts.Mirrored,
		depthWrite:  defDW,
		noDepthTest: opts.NoDepthTest,
	}
	if _, err := p.pipelineFor(initKey); err != nil {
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

func (p *MatcapPipeline) initRing() error {
	sc := ownedChildScope(p.baseScope)
	total := uint64(p.ringCap) * p.ringAlign
	var (
		buf *gpu.Buffer
		bg  *gpu.BindGroup
		err error
	)
	runInScope(sc, func() {
		buf, err = p.dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    p.label + ".ring",
			Size:     total,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: p.retained,
		})
		if err != nil {
			return
		}
		bg, err = p.dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
			Label:  p.label + ".ring.bg",
			Layout: p.drawLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: buf, Size: matcapDrawUniformSize},
			},
		})
	})
	if err != nil {
		if bg != nil {
			_ = bg.Close()
		}
		if buf != nil {
			_ = buf.Close()
		}
		disposeScope(sc)
		return err
	}
	runInScope(sc, func() {
		p.ringTrackID = trackGPUResource(sc, GPUResource{
			Label: p.label + ".ring",
			Kind:  GPUResourceBuffer,
			Bytes: total,
			Owner: matcapResourceOwner,
		})
	})
	p.ringScope = sc
	p.ringBuf = buf
	p.ringBG = bg
	p.ringCursor = 0
	p.pinnedSlot = -1
	return nil
}

func (p *MatcapPipeline) allocUniformSlot() (*gpu.BindGroup, uint32, error) {
	if p.ringBuf == nil || !p.ringBuf.Valid() || p.ringBG == nil || !p.ringBG.Valid() {
		return nil, 0, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: matcap uniform ring is not valid"}
	}
	if p.ringCursor >= p.ringCap {
		if !p.frameStarted && p.ringCap >= matcapRingUnframedMaxSlots {
			p.ringCursor = 0
			if p.pinnedSlot == 0 && p.ringCap > 1 {
				p.ringCursor = 1
			}
		} else {
			newCap := p.ringCap * 2
			if newCap < matcapRingDefaultCap {
				newCap = matcapRingDefaultCap
			}
			if !p.frameStarted && newCap > matcapRingUnframedMaxSlots {
				newCap = matcapRingUnframedMaxSlots
			}
			if newCap > matcapRingMaxSlots {
				return nil, 0, fmt.Errorf("%w: draw uniform ring exceeded %d slots in one frame", ErrInvalidMatcap, matcapRingMaxSlots)
			}
			if err := p.growRing(newCap); err != nil {
				return nil, 0, err
			}
		}
	}
	slot := p.ringCursor
	p.ringCursor++
	if p.pinnedSlot < 0 {
		p.pinnedSlot = slot
	}
	return p.ringBG, uint32(uint64(slot) * p.ringAlign), nil
}

func (p *MatcapPipeline) growRing(newCap int) error {
	nextScope := ownedChildScope(p.baseScope)
	newBytes := uint64(newCap) * p.ringAlign
	var (
		nextBuf     *gpu.Buffer
		nextBG      *gpu.BindGroup
		nextTrackID uint64
		err         error
	)
	runInScope(nextScope, func() {
		nextBuf, err = p.dev.CreateBuffer(nextScope, gpu.BufferDesc{
			Label:    p.label + ".ring",
			Size:     newBytes,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: p.retained,
		})
		if err != nil {
			return
		}
		nextBG, err = p.dev.CreateBindGroupDesc(nextScope, gpu.BindGroupDesc{
			Label:  p.label + ".ring.bg",
			Layout: p.drawLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: nextBuf, Size: matcapDrawUniformSize},
			},
		})
		if err != nil {
			return
		}
		nextTrackID = trackGPUResource(nextScope, GPUResource{
			Label: p.label + ".ring",
			Kind:  GPUResourceBuffer,
			Bytes: newBytes,
			Owner: matcapResourceOwner,
		})
	})
	if err != nil {
		untrackGPUResource(nextTrackID)
		if nextBG != nil {
			_ = nextBG.Close()
		}
		if nextBuf != nil {
			_ = nextBuf.Close()
		}
		disposeScope(nextScope)
		return err
	}
	p.retire(matcapRetired{scope: p.ringScope, buf: p.ringBuf, group: p.ringBG, trackID: p.ringTrackID})
	p.ringScope = nextScope
	p.ringBuf = nextBuf
	p.ringBG = nextBG
	p.ringTrackID = nextTrackID
	p.ringCap = newCap
	p.ringCursor = 0
	p.pinnedSlot = -1
	return nil
}

func (p *MatcapPipeline) retire(item matcapRetired) {
	p.retired = append(p.retired, item)
	if !p.frameStarted && len(p.retired) > matcapUnframedRetiredCap {
		old := p.retired[0]
		copy(p.retired, p.retired[1:])
		p.retired[len(p.retired)-1] = matcapRetired{}
		p.retired = p.retired[:len(p.retired)-1]
		untrackGPUResource(old.trackID)
		if old.group != nil {
			_ = old.group.Close()
		}
		if old.buf != nil {
			_ = old.buf.Close()
		}
		disposeScope(old.scope)
	}
}

func (p *MatcapPipeline) flushRetired() error {
	var err error
	for i := range p.retired {
		item := p.retired[i]
		untrackGPUResource(item.trackID)
		if item.group != nil {
			err = errors.Join(err, item.group.Close())
		}
		if item.buf != nil {
			err = errors.Join(err, item.buf.Close())
		}
		disposeScope(item.scope)
		p.retired[i] = matcapRetired{}
	}
	p.retired = p.retired[:0]
	return err
}

func (p *MatcapPipeline) pipelineFor(key matcapPipeKey) (*gpu.Pipeline, error) {
	for i := range p.pipes {
		if p.pipes[i].key == key && p.pipes[i].pipe.Valid() {
			return p.pipes[i].pipe, nil
		}
	}

	var (
		mod *gpu.ShaderModule
		err error
	)
	switch {
	case key.hasTangents && key.colored:
		if p.coloredTangentMod == nil {
			p.coloredTangentMod, err = compileCachedWGSL(matcapColoredTangentWGSL)
			if err != nil {
				return nil, fmt.Errorf("%w: compile colored tangent matcap shader: %v", ErrInvalidMatcap, err)
			}
		}
		mod = p.coloredTangentMod
	case key.hasTangents:
		if p.tangentMod == nil {
			p.tangentMod, err = compileCachedWGSL(matcapTangentWGSL)
			if err != nil {
				return nil, fmt.Errorf("%w: compile tangent matcap shader: %v", ErrInvalidMatcap, err)
			}
		}
		mod = p.tangentMod
	case key.colored:
		if p.coloredBaseMod == nil {
			p.coloredBaseMod, err = compileCachedWGSL(matcapColoredBaseWGSL)
			if err != nil {
				return nil, fmt.Errorf("%w: compile colored matcap shader: %v", ErrInvalidMatcap, err)
			}
		}
		mod = p.coloredBaseMod
	default:
		mod = p.baseMod
	}

	fragEntry := "fs_main"
	if p.linearOut {
		fragEntry = "fs_linear"
	}

	target := gpu.ColorTargetState{Format: p.colorFmt, WriteMask: gpu.ColorWriteAll}
	if key.alphaBlend {
		if p.blendState != nil {
			bc := *p.blendState
			target.Blend = &bc
		} else {
			target.Blend = gpu.BlendAlpha()
		}
	}

	cull := gpu.CullBack
	if key.cullFront {
		cull = gpu.CullFront
	} else if key.doubleSided {
		cull = gpu.CullNone
	}
	frontFace := gpu.FrontCCW
	if key.mirrored {
		frontFace = gpu.FrontCW
	}

	var vLayouts []gpu.VertexBufferLayout
	switch {
	case key.colored && key.hasTangents:
		vLayouts = []gpu.VertexBufferLayout{ColoredVertexLayout(), matcapColoredTangentVertexLayout()}
	case key.colored:
		vLayouts = []gpu.VertexBufferLayout{ColoredVertexLayout()}
	case key.hasTangents:
		vLayouts = []gpu.VertexBufferLayout{MeshVertexLayout(), MatcapTangentVertexLayout()}
	default:
		vLayouts = []gpu.VertexBufferLayout{MeshVertexLayout()}
	}

	pipeLabel := p.label + ".pipeline"
	desc := gpu.PipelineDesc{
		Label:         pipeLabel,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: fragEntry},
		Layouts:       []*gpu.BindGroupLayout{CameraGroup: p.camLayout, 1: p.drawLayout, 2: p.texLayout},
		VertexBuffers: vLayouts,
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: cull},
		Targets:       []gpu.ColorTargetState{target},
		SampleCount:   p.sampleCount,
		Retained:      p.retained,
	}
	if p.depthFmt != gpu.FormatUndefined {
		cmp := DepthCompare(p.reversedZ)
		if key.noDepthTest {
			cmp = gpu.CompareAlways
		}
		desc.DepthStencil = &gpu.DepthStencilState{
			Format:       p.depthFmt,
			DepthWrite:   key.depthWrite,
			DepthCompare: cmp,
		}
	}

	var (
		pipe    *gpu.Pipeline
		trackID uint64
	)
	runInScope(p.baseScope, func() {
		pipe, err = p.dev.CreatePipeline(p.baseScope, desc)
		if err == nil {
			trackID = trackGPUPipeline(p.baseScope, pipeLabel, matcapResourceOwner)
		}
	})
	if err != nil {
		return nil, err
	}
	for i := range p.pipes {
		if p.pipes[i].key == key {
			untrackGPUResource(p.pipes[i].trackID)
			if p.pipes[i].pipe != nil {
				_ = p.pipes[i].pipe.Close()
			}
			p.pipes[i] = matcapPipeEntry{key: key, pipe: pipe, trackID: trackID}
			return pipe, nil
		}
	}
	p.pipes = append(p.pipes, matcapPipeEntry{key: key, pipe: pipe, trackID: trackID})
	return pipe, nil
}

func (p *MatcapPipeline) texBindGroupFor(mat MatcapMaterial) (*gpu.BindGroup, error) {
	mTex := p.fallbackMatcapTex
	if mat.Texture != nil {
		mTex = mat.Texture.Texture()
	}
	mSmp := p.fallbackMatcapSmp
	if mat.Sampler != nil {
		mSmp = mat.Sampler.Sampler()
	}
	nTex := p.fallbackNormalTex
	if mat.NormalMap != nil {
		nTex = mat.NormalMap.Texture()
	}
	nSmp := p.fallbackNormalSmp
	if mat.NormalSampler != nil {
		nSmp = mat.NormalSampler.Sampler()
	}

	key := matcapTexKey{
		matcapTex:  mTex,
		matcapSamp: mSmp,
		normalTex:  nTex,
		normalSamp: nSmp,
	}
	for i := range p.bgCache {
		if p.bgCache[i].key == key && p.bgCache[i].group.Valid() {
			return p.bgCache[i].group, nil
		}
	}

	sc := ownedChildScope(p.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(sc, func() {
		bg, err = p.dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
			Label:  p.label + ".tex.bg",
			Layout: p.texLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Texture: mTex},
				{Binding: 1, Sampler: mSmp},
				{Binding: 2, Texture: nTex},
				{Binding: 3, Sampler: nSmp},
			},
		})
	})
	if err != nil {
		disposeScope(sc)
		return nil, err
	}

	for i := range p.bgCache {
		if p.bgCache[i].key == key {
			p.retire(matcapRetired{scope: p.bgCache[i].scope, group: p.bgCache[i].group})
			p.bgCache[i] = matcapTexBGEntry{key: key, scope: sc, group: bg}
			return bg, nil
		}
	}
	if len(p.bgCache) >= matcapBGCacheLimit {
		evicted := p.bgCache[0]
		copy(p.bgCache, p.bgCache[1:])
		p.bgCache[len(p.bgCache)-1] = matcapTexBGEntry{key: key, scope: sc, group: bg}
		p.retire(matcapRetired{scope: evicted.scope, group: evicted.group})
		return bg, nil
	}
	p.bgCache = append(p.bgCache, matcapTexBGEntry{key: key, scope: sc, group: bg})
	return bg, nil
}

func (p *MatcapPipeline) encodeUniform(model math3d.Mat4, mat MatcapMaterial) []byte {
	out := p.scratch[:]
	off := 0
	put := func(f float32) {
		if !finite(f) {
			f = 0
		}
		binary.LittleEndian.PutUint32(out[off:], math.Float32bits(f))
		off += 4
	}
	if !finiteMat4(model) {
		model = math3d.Mat4Identity()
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
	for _, f := range model {
		put(f)
	}
	for _, f := range nm4 {
		put(f)
	}
	// color
	put(max(mat.Color[0], 0))
	put(max(mat.Color[1], 0))
	put(max(mat.Color[2], 0))
	put(unlitClamp01(mat.Color[3]))

	// params: x=alpha_cutoff, y=alpha_mode, z=normal_scale, w=double_sided
	put(max(mat.AlphaCutoff, 0))
	put(float32(mat.AlphaMode))
	put(mat.NormalScale)
	if mat.DoubleSided || p.defaultOpts.DoubleSided {
		put(1)
	} else {
		put(0)
	}

	// uv_transform: xy=scale, zw=offset
	sx, sy := mat.UVTransform.Scale[0], mat.UVTransform.Scale[1]
	if sx == 0 || !finite(sx) {
		sx = 1
	}
	if sy == 0 || !finite(sy) {
		sy = 1
	}
	ox, oy := mat.UVTransform.Offset[0], mat.UVTransform.Offset[1]
	if !finite(ox) {
		ox = 0
	}
	if !finite(oy) {
		oy = 0
	}
	put(sx)
	put(sy)
	put(ox)
	put(oy)

	// extra: x=uv_rotation, y=det_sign, z=has_normal_map, w=0
	put(mat.UVRotation)
	detSign := float32(1)
	if matcapMat3Det(model) < 0 {
		detSign = -1
	}
	put(detSign)
	if mat.NormalMap != nil && mat.NormalScale != 0 {
		put(1)
	} else {
		put(0)
	}
	put(0)
	return out
}

// SetDevice updates the live GPU device handle associated with p after a GPU
// device loss and restore (when p was created with Retained: true).
func (p *MatcapPipeline) SetDevice(dev *gpu.Device) {
	if p == nil || p.closed {
		return
	}
	p.dev = dev
}

// BeginFrame resets the dynamic uniform ring cursor for a new frame and releases
// GPU resources retired by earlier ring growth or bind group cache eviction.
// Call once per submitted frame before recording draws.
func (p *MatcapPipeline) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	_ = p.flushRetired()
	p.frameStarted = true
	p.ringCursor = 0
	p.pinnedSlot = -1
}

// Valid reports whether p is open and backed by live GPU resources on a live device.
func (p *MatcapPipeline) Valid() bool {
	if p == nil || p.closed || p.dev == nil || p.dev.IsLost() {
		return false
	}
	if p.cx != nil && p.cx.Disposed() {
		return false
	}
	return p.ringBuf.Valid() && p.ringBG.Valid() &&
		p.fallbackMatcapTex.Valid() && p.fallbackNormalTex.Valid() &&
		p.fallbackMatcapSmp.Valid() && p.fallbackNormalSmp.Valid() &&
		p.drawLayout.Valid() && p.texLayout.Valid()
}

func (p *MatcapPipeline) resolvePipeKey(model math3d.Mat4, mat MatcapMaterial, hasTangents, colored bool) matcapPipeKey {
	alphaBlend := mat.AlphaMode == AlphaBlend
	doubleSided := mat.DoubleSided || p.defaultOpts.DoubleSided
	noDepth := mat.NoDepthTest || p.defaultOpts.NoDepthTest
	depthWrite := !alphaBlend && !noDepth
	if p.defaultOpts.DepthWrite != nil {
		depthWrite = *p.defaultOpts.DepthWrite
	}
	if mat.DepthWrite != nil {
		depthWrite = *mat.DepthWrite
	}
	mirrored := p.defaultOpts.Mirrored != (matcapMat3Det(model) < 0)
	return matcapPipeKey{
		hasTangents: hasTangents,
		colored:     colored,
		alphaBlend:  alphaBlend,
		doubleSided: doubleSided,
		cullFront:   p.defaultOpts.CullFront,
		mirrored:    mirrored,
		depthWrite:  depthWrite,
		noDepthTest: noDepth,
	}
}

// Draw records one [GPUMesh] draw with mat into pass. The caller must have already
// bound [CameraBuffer.BindGroup] at [CameraGroup] (@group(0)) on pass.
func (p *MatcapPipeline) Draw(pass *gpu.RenderPass, mesh *GPUMesh, model math3d.Mat4, mat MatcapMaterial) error {
	return p.DrawWithTangents(pass, mesh, nil, model, mat)
}

// DrawWithTangents records one [GPUMesh] draw with mat and an optional per-vertex
// tangent buffer (matching [MatcapTangentVertexLayout] at slot 1) into pass.
func (p *MatcapPipeline) DrawWithTangents(pass *gpu.RenderPass, mesh *GPUMesh, tangentBuf *gpu.Buffer, model math3d.Mat4, mat MatcapMaterial) error {
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: matcap pipeline is not valid"}
	}
	if pass == nil {
		return fmt.Errorf("%w: nil render pass", ErrInvalidMatcap)
	}
	if !mesh.Valid() {
		return fmt.Errorf("%w: mesh is not valid", ErrInvalidMatcap)
	}
	if err := mat.Validate(); err != nil {
		return err
	}

	if tangentBuf != nil && !tangentBuf.Valid() {
		return fmt.Errorf("%w: tangent buffer is not valid", ErrInvalidMatcap)
	}
	useTangents := tangentBuf != nil && mat.NormalMap != nil && mat.NormalScale != 0
	key := p.resolvePipeKey(model, mat, useTangents, false)
	pipe, err := p.pipelineFor(key)
	if err != nil {
		return err
	}
	texBG, err := p.texBindGroupFor(mat)
	if err != nil {
		return err
	}
	ringBG, off, err := p.allocUniformSlot()
	if err != nil {
		return err
	}
	data := p.encodeUniform(model, mat)
	p.dev.WriteBuffer(p.ringBuf, uint64(off), data)

	pass.SetPipeline(pipe)
	pass.SetBindGroup(1, ringBG, off)
	pass.SetBindGroup(2, texBG)
	if useTangents {
		pass.SetVertexBuffer(1, tangentBuf, 0)
	}
	mesh.Draw(pass)
	return nil
}

// DrawColored records one [GPUColoredMesh] draw with mat and an optional per-vertex
// tangent buffer (at slot 1, @location(4)) into pass.
func (p *MatcapPipeline) DrawColored(pass *gpu.RenderPass, mesh *GPUColoredMesh, tangentBuf *gpu.Buffer, model math3d.Mat4, mat MatcapMaterial) error {
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: matcap pipeline is not valid"}
	}
	if pass == nil {
		return fmt.Errorf("%w: nil render pass", ErrInvalidMatcap)
	}
	if !mesh.Valid() {
		return fmt.Errorf("%w: colored mesh is not valid", ErrInvalidMatcap)
	}
	if err := mat.Validate(); err != nil {
		return err
	}

	if tangentBuf != nil && !tangentBuf.Valid() {
		return fmt.Errorf("%w: tangent buffer is not valid", ErrInvalidMatcap)
	}
	useTangents := tangentBuf != nil && mat.NormalMap != nil && mat.NormalScale != 0
	key := p.resolvePipeKey(model, mat, useTangents, true)
	pipe, err := p.pipelineFor(key)
	if err != nil {
		return err
	}
	texBG, err := p.texBindGroupFor(mat)
	if err != nil {
		return err
	}
	ringBG, off, err := p.allocUniformSlot()
	if err != nil {
		return err
	}
	data := p.encodeUniform(model, mat)
	p.dev.WriteBuffer(p.ringBuf, uint64(off), data)

	pass.SetPipeline(pipe)
	pass.SetBindGroup(1, ringBG, off)
	pass.SetBindGroup(2, texBG)
	if useTangents {
		pass.SetVertexBuffer(1, tangentBuf, 0)
	}
	mesh.Draw(pass)
	return nil
}

// Close releases all GPU buffers, textures, samplers, bind groups, layouts, and
// pipelines owned by p. Safe to call on nil or more than once.
func (p *MatcapPipeline) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	var err error
	err = errors.Join(err, p.flushRetired())
	for i := range p.bgCache {
		if p.bgCache[i].group != nil {
			err = errors.Join(err, p.bgCache[i].group.Close())
		}
		disposeScope(p.bgCache[i].scope)
		p.bgCache[i] = matcapTexBGEntry{}
	}
	p.bgCache = nil

	for i := range p.pipes {
		untrackGPUResource(p.pipes[i].trackID)
		if p.pipes[i].pipe != nil {
			err = errors.Join(err, p.pipes[i].pipe.Close())
		}
		p.pipes[i] = matcapPipeEntry{}
	}
	p.pipes = nil

	untrackGPUResource(p.ringTrackID)
	p.ringTrackID = 0
	if p.ringBG != nil {
		err = errors.Join(err, p.ringBG.Close())
		p.ringBG = nil
	}
	if p.ringBuf != nil {
		err = errors.Join(err, p.ringBuf.Close())
		p.ringBuf = nil
	}
	disposeScope(p.ringScope)
	p.ringScope = nil

	for i := range p.fallbackTrackIDs {
		untrackGPUResource(p.fallbackTrackIDs[i])
		p.fallbackTrackIDs[i] = 0
	}
	if p.fallbackMatcapTex != nil {
		err = errors.Join(err, p.fallbackMatcapTex.Close())
		p.fallbackMatcapTex = nil
	}
	if p.fallbackNormalTex != nil {
		err = errors.Join(err, p.fallbackNormalTex.Close())
		p.fallbackNormalTex = nil
	}
	if p.fallbackMatcapSmp != nil {
		err = errors.Join(err, p.fallbackMatcapSmp.Close())
		p.fallbackMatcapSmp = nil
	}
	if p.fallbackNormalSmp != nil {
		err = errors.Join(err, p.fallbackNormalSmp.Close())
		p.fallbackNormalSmp = nil
	}
	if p.texLayout != nil {
		err = errors.Join(err, p.texLayout.Close())
		p.texLayout = nil
	}
	if p.drawLayout != nil {
		err = errors.Join(err, p.drawLayout.Close())
		p.drawLayout = nil
	}
	disposeScope(p.baseScope)
	p.baseScope = nil
	return err
}

func alignUpU64(n, align uint64) uint64 {
	if align <= 1 {
		return n
	}
	rem := n % align
	if rem == 0 {
		return n
	}
	return n + (align - rem)
}

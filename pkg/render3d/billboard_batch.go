package render3d

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidBillboard is wrapped by errors returned for malformed billboard instances.
var ErrInvalidBillboard = errors.New("render3d: invalid billboard")

// BillboardAlphaMode controls billboard alpha composition.
type BillboardAlphaMode uint8

const (
	// BillboardBlend alpha-blends the quad over what is behind it.
	BillboardBlend BillboardAlphaMode = iota
	// BillboardCutout discards fragments whose alpha is below AlphaCutoff and draws the rest opaque.
	BillboardCutout
	// BillboardHash keeps or discards each fragment by comparing its alpha with a stable per-pixel threshold.
	BillboardHash
)

// String returns a human-readable alpha mode name.
func (m BillboardAlphaMode) String() string {
	switch m {
	case BillboardBlend:
		return "blend"
	case BillboardCutout:
		return "cutout"
	case BillboardHash:
		return "hash"
	default:
		return "unknown"
	}
}

// BlendMode maps m to the [Queue] blend bucket: [BillboardCutout] and [BillboardHash]
// run in the opaque/alpha-mask pass ([BlendAlphaMask]) with depth writes enabled,
// while [BillboardBlend] runs in the back-to-front transparent pass ([BlendAlphaBlend]).
func (m BillboardAlphaMode) BlendMode() BlendMode {
	switch m {
	case BillboardCutout, BillboardHash:
		return BlendAlphaMask
	default:
		return BlendAlphaBlend
	}
}

// BillboardInstance is one camera-facing or fixed-plane textured quad for GPU instanced drawing.
type BillboardInstance struct {
	Center                                    math3d.Vec3
	Size                                      math3d.Vec2
	Pivot                                     math3d.Vec2
	Rotation                                  float32
	UVRect                                    [4]float32
	Color                                     core.Color
	AlphaMode                                 BillboardAlphaMode
	AlphaCutoff                               float32
	Shaded, DepthTest, DoubleSided, FixedSize bool
	// Mode selects how the quad orients toward the camera ([BillboardViewPlane], [BillboardViewPoint], [BillboardAxial], or [BillboardFixed]).
	Mode BillboardMode
	// Axis is the world-space rotation axis for [BillboardAxial]; zero means +Y.
	Axis math3d.Vec3
	// Orientation is the world-space rotation for [BillboardFixed]; zero means identity (XY plane facing +Z).
	Orientation math3d.Quat
	// FlipH and FlipV mirror the sampled UV rectangle horizontally and vertically.
	FlipH, FlipV bool
	// OpaquePrePass marks a sprite/billboard for two-pass alpha pre-pass drawing (opaque core depth write + depth-tested translucent fringe).
	OpaquePrePass bool
	// Priority biases back-to-front draw order: lower values draw earlier and higher values draw later (on top).
	Priority int32
}

// Bounds returns a conservative world-space AABB enclosing the quad at any camera orientation.
func (v BillboardInstance) Bounds() math3d.AABB {
	if !v.Center.IsFinite() || !finite(v.Size.X) || !finite(v.Size.Y) || v.Size.X < 0 || v.Size.Y < 0 {
		return math3d.AABBEmpty()
	}
	px := finiteOr0(v.Pivot.X)
	py := finiteOr0(v.Pivot.Y)
	maxX := v.Size.X * (float32(math.Abs(float64(px))) + 0.5)
	maxY := v.Size.Y * (float32(math.Abs(float64(py))) + 0.5)
	r := float32(math.Hypot(float64(maxX), float64(maxY)))
	pad := math3d.Vec3{X: r, Y: r, Z: r}
	return math3d.AABB{Min: v.Center.Sub(pad), Max: v.Center.Add(pad)}
}

// DrawItem fills template with this instance's Transform, conservative WorldBounds,
// quad counts (2 triangles, 4 vertices), and Blend bucket for [Queue.Build].
func (v BillboardInstance) DrawItem(template DrawItem) DrawItem {
	template.Transform = math3d.Translate(v.Center)
	template.WorldBounds = v.Bounds()
	template.Triangles = 2
	template.Vertices = 4
	template.Blend = v.AlphaMode.BlendMode()
	return template
}

// BillboardBatch groups billboard instances for one depth-tested GPU draw.
type BillboardBatch struct{ Instances []BillboardInstance }

// Validate checks billboard geometry, UVs, orientation parameters and alpha controls.
func (b BillboardBatch) Validate() error {
	for i, v := range b.Instances {
		if !finite(v.Center.X) || !finite(v.Center.Y) || !finite(v.Center.Z) ||
			!finite(v.Size.X) || !finite(v.Size.Y) || v.Size.X < 0 || v.Size.Y < 0 ||
			!finite(v.Pivot.X) || !finite(v.Pivot.Y) || !finite(v.Rotation) ||
			v.AlphaMode > BillboardHash || !finite(v.AlphaCutoff) || v.AlphaCutoff < 0 || v.AlphaCutoff > 1 ||
			v.Mode > BillboardFixed ||
			!v.Axis.IsFinite() ||
			!finite(v.Orientation.X) || !finite(v.Orientation.Y) || !finite(v.Orientation.Z) || !finite(v.Orientation.W) {
			return fmt.Errorf("%w: invalid billboard instance %d", ErrInvalidBillboard, i)
		}
		u0, v0, u1, v1 := v.UVRect[0], v.UVRect[1], v.UVRect[2], v.UVRect[3]
		if !finite(u0) || !finite(v0) || !finite(u1) || !finite(v1) || u0 < 0 || v0 < 0 || u1 > 1 || v1 > 1 || u1 < u0 || v1 < v0 {
			return fmt.Errorf("%w: invalid billboard UV rect %d", ErrInvalidBillboard, i)
		}
	}
	return nil
}

// BlendMode returns [BlendAlphaMask] when every instance uses [BillboardCutout] or [BillboardHash]
// (so the batch routes through [Queue]'s opaque pass with depth writes), and [BlendAlphaBlend]
// when the batch is empty or contains any [BillboardBlend] instance.
func (b BillboardBatch) BlendMode() BlendMode {
	if len(b.Instances) == 0 {
		return BlendAlphaBlend
	}
	for _, v := range b.Instances {
		if v.AlphaMode == BillboardBlend {
			return BlendAlphaBlend
		}
	}
	return BlendAlphaMask
}

// Bounds returns a conservative world-space AABB containing every instance in b,
// or [math3d.AABBEmpty] when b has no instances.
func (b BillboardBatch) Bounds() math3d.AABB {
	box := math3d.AABBEmpty()
	for _, v := range b.Instances {
		ib := v.Bounds()
		if ib.Empty() {
			continue
		}
		box = box.Union(ib)
	}
	return box
}

// DrawItem returns template populated with an identity Transform, conservative WorldBounds,
// total triangle/vertex counts, and Blend bucket ([BlendAlphaMask] for cutout/hash batches,
// [BlendAlphaBlend] for blended batches) so the batch can be scheduled through [Queue.Build].
func (b BillboardBatch) DrawItem(template DrawItem) DrawItem {
	template.Transform = math3d.Mat4Identity()
	template.WorldBounds = b.Bounds()
	template.Triangles = uint32(2 * len(b.Instances))
	template.Vertices = uint32(4 * len(b.Instances))
	template.Blend = b.BlendMode()
	return template
}

// BillboardInstanceStride is the packed byte size of one compact billboard record written by [AppendBillboardData].
const BillboardInstanceStride = 64

// AppendBillboardData packs billboard instances deterministically into compact 64-byte records.
func AppendBillboardData(dst []byte, values []BillboardInstance) []byte {
	start := len(dst)
	dst = grow(dst, len(values)*BillboardInstanceStride)
	for i, v := range values {
		r := dst[start+i*BillboardInstanceStride:]
		put := func(off int, x float32) { binary.LittleEndian.PutUint32(r[off:], math.Float32bits(x)) }
		put(0, v.Center.X)
		put(4, v.Center.Y)
		put(8, v.Center.Z)
		put(12, v.Size.X)
		put(16, v.Size.Y)
		put(20, v.Pivot.X)
		put(24, v.Pivot.Y)
		put(28, v.Rotation)
		for j, x := range v.UVRect {
			put(32+j*4, x)
		}
		c := uint32(v.Color)
		r[48] = byte(c >> 24)
		r[49] = byte(c >> 16)
		r[50] = byte(c >> 8)
		r[51] = byte(c)
		r[52] = byte(v.AlphaMode)
		if v.Shaded {
			r[53] = 1
		}
		if v.DepthTest {
			r[54] = 1
		}
		if v.DoubleSided {
			r[55] = 1
		}
		if v.FixedSize {
			r[56] = 1
		}
		put(60, v.AlphaCutoff)
	}
	return dst
}

// BillboardGPUInstanceStride is the byte size of one GPU per-instance vertex record
// written by [AppendBillboardGPUData] and described by [BillboardInstanceVertexLayout].
const BillboardGPUInstanceStride = 100

// billboardQuadVertexStride is the byte size of one static unit-quad vertex (pos vec2 + uv vec2).
const billboardQuadVertexStride = 16

// BillboardQuadVertexLayout returns the slot-0 per-vertex layout for the shared unit quad:
// @location(0) quad_pos (float32x2, offset 0) and @location(1) quad_uv (float32x2, offset 8).
func BillboardQuadVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   billboardQuadVertexStride,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x2, Offset: 0, Location: 0},
			{Format: gpu.VertexFloat32x2, Offset: 8, Location: 1},
		},
	}
}

// BillboardInstanceVertexLayout returns the slot-1 per-instance layout matching [AppendBillboardGPUData]
// and [BillboardWGSL] / [BillboardLitWGSL].
func BillboardInstanceVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   BillboardGPUInstanceStride,
		StepMode: gpu.StepInstance,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x4, Offset: 0, Location: 2},  // center.xyz, rotation
			{Format: gpu.VertexFloat32x4, Offset: 16, Location: 3}, // size.xy, pivot.xy
			{Format: gpu.VertexFloat32x4, Offset: 32, Location: 4}, // uv_rect (u0, v0, u1, v1) with flips applied
			{Format: gpu.VertexFloat32x4, Offset: 48, Location: 5}, // axis.xyz, mode
			{Format: gpu.VertexFloat32x4, Offset: 64, Location: 6}, // orient quat (x, y, z, w)
			{Format: gpu.VertexFloat32x4, Offset: 80, Location: 7}, // alpha_cutoff, alpha_mode, fixed_size, shaded
			{Format: gpu.VertexUnorm8x4, Offset: 96, Location: 8},  // sRGB RGBA8 color
		},
	}
}

// AppendBillboardGPUData packs values into little-endian [BillboardGPUInstanceStride]-byte GPU instance
// records ready for a [GPUBillboardBatch] vertex buffer. Zero Color is treated as opaque white,
// an all-zero UVRect defaults to [0, 0, 1, 1], FlipH/FlipV swap the corresponding UV endpoints,
// and zero Orientation defaults to the identity quaternion. It allocates only when dst lacks capacity.
func AppendBillboardGPUData(dst []byte, values []BillboardInstance) []byte {
	start := len(dst)
	dst = grow(dst, len(values)*BillboardGPUInstanceStride)
	for i := range values {
		packBillboardGPUInstance(dst[start+i*BillboardGPUInstanceStride:], &values[i])
	}
	return dst
}

func packBillboardGPUInstance(r []byte, v *BillboardInstance) {
	binary.LittleEndian.PutUint32(r[0:], math.Float32bits(v.Center.X))
	binary.LittleEndian.PutUint32(r[4:], math.Float32bits(v.Center.Y))
	binary.LittleEndian.PutUint32(r[8:], math.Float32bits(v.Center.Z))
	binary.LittleEndian.PutUint32(r[12:], math.Float32bits(v.Rotation))

	binary.LittleEndian.PutUint32(r[16:], math.Float32bits(v.Size.X))
	binary.LittleEndian.PutUint32(r[20:], math.Float32bits(v.Size.Y))
	binary.LittleEndian.PutUint32(r[24:], math.Float32bits(v.Pivot.X))
	binary.LittleEndian.PutUint32(r[28:], math.Float32bits(v.Pivot.Y))

	u0, v0, u1, v1 := v.UVRect[0], v.UVRect[1], v.UVRect[2], v.UVRect[3]
	if u0 == 0 && v0 == 0 && u1 == 0 && v1 == 0 {
		u1, v1 = 1, 1
	}
	if v.FlipH {
		u0, u1 = u1, u0
	}
	if v.FlipV {
		v0, v1 = v1, v0
	}
	binary.LittleEndian.PutUint32(r[32:], math.Float32bits(u0))
	binary.LittleEndian.PutUint32(r[36:], math.Float32bits(v0))
	binary.LittleEndian.PutUint32(r[40:], math.Float32bits(u1))
	binary.LittleEndian.PutUint32(r[44:], math.Float32bits(v1))

	binary.LittleEndian.PutUint32(r[48:], math.Float32bits(v.Axis.X))
	binary.LittleEndian.PutUint32(r[52:], math.Float32bits(v.Axis.Y))
	binary.LittleEndian.PutUint32(r[56:], math.Float32bits(v.Axis.Z))
	binary.LittleEndian.PutUint32(r[60:], math.Float32bits(float32(v.Mode)))

	q := v.Orientation
	if q == (math3d.Quat{}) {
		q = math3d.QuatIdentity()
	} else {
		q = q.Norm()
	}
	binary.LittleEndian.PutUint32(r[64:], math.Float32bits(q.X))
	binary.LittleEndian.PutUint32(r[68:], math.Float32bits(q.Y))
	binary.LittleEndian.PutUint32(r[72:], math.Float32bits(q.Z))
	binary.LittleEndian.PutUint32(r[76:], math.Float32bits(q.W))

	var fixedSize, shaded float32
	if v.FixedSize {
		fixedSize = 1
	}
	if v.Shaded {
		shaded = 1
	}
	binary.LittleEndian.PutUint32(r[80:], math.Float32bits(v.AlphaCutoff))
	binary.LittleEndian.PutUint32(r[84:], math.Float32bits(float32(v.AlphaMode)))
	binary.LittleEndian.PutUint32(r[88:], math.Float32bits(fixedSize))
	binary.LittleEndian.PutUint32(r[92:], math.Float32bits(shaded))

	c := uint32(v.Color)
	if c == 0 {
		c = 0xffffffff
	}
	r[96] = byte(c >> 24)
	r[97] = byte(c >> 16)
	r[98] = byte(c >> 8)
	r[99] = byte(c)
}

func makeUnitQuadBuffers(cx *core.Scope, dev *gpu.Device, label string, retained bool) (*gpu.Buffer, *gpu.Buffer, error) {
	// Corners match BillboardQuad: BL, BR, TR, TL (CCW as seen from +normal), UVs (0,1), (1,1), (1,0), (0,0).
	verts := [...]float32{
		-0.5, -0.5, 0, 1,
		0.5, -0.5, 1, 1,
		0.5, 0.5, 1, 0,
		-0.5, 0.5, 0, 0,
	}
	vdata := make([]byte, len(verts)*4)
	for i, f := range verts {
		binary.LittleEndian.PutUint32(vdata[i*4:], math.Float32bits(f))
	}
	// 6 uint16 indices padded to 16 bytes (multiple of 4).
	idata := make([]byte, 16)
	indices := [...]uint16{0, 1, 2, 0, 2, 3}
	for i, idx := range indices {
		binary.LittleEndian.PutUint16(idata[i*2:], idx)
	}
	vb, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + " quad verts",
		Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
		Data:     vdata,
		Retained: retained,
	})
	if err != nil {
		return nil, nil, err
	}
	ib, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + " quad indices",
		Usage:    gpu.UsageIndex | gpu.UsageCopyDst,
		Data:     idata,
		Retained: retained,
	})
	if err != nil {
		_ = vb.Close()
		return nil, nil, err
	}
	return vb, ib, nil
}

// BillboardTextureBindGroupLayout creates the @group(1) bind group layout shared by
// [BillboardWGSL] and [BillboardLitWGSL]: binding 0 is the 2D texture and binding 1 is its sampler.
func BillboardTextureBindGroupLayout(cx *core.Scope, dev *gpu.Device) (*gpu.BindGroupLayout, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	return dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: "render3d.billboard.texture",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
}

// BillboardTextureBinding holds the @group(1) texture and sampler bind group for billboard drawing.
type BillboardTextureBinding struct {
	tex   *GPUTexture
	samp  *GPUSampler
	group *gpu.BindGroup
}

// NewBillboardTextureBinding binds tex and samp on layout (from [BillboardTextureBindGroupLayout]).
// When tex or samp is nil, the corresponding fallback from defaults is used.
func NewBillboardTextureBinding(cx *core.Scope, dev *gpu.Device, layout *gpu.BindGroupLayout, defaults *MaterialDefaults, tex *GPUTexture, samp *GPUSampler, label string) (*BillboardTextureBinding, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if layout == nil || !layout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid billboard texture bind group layout"}
	}
	if tex == nil {
		if !defaults.Valid() {
			return nil, fmt.Errorf("%w: nil texture and invalid material defaults", ErrInvalidBillboard)
		}
		tex = defaults.WhiteSRGB()
	}
	if !tex.Valid() {
		return nil, fmt.Errorf("%w: texture is not valid", ErrInvalidBillboard)
	}
	if samp == nil {
		if !defaults.Valid() {
			return nil, fmt.Errorf("%w: nil sampler and invalid material defaults", ErrInvalidBillboard)
		}
		samp = defaults.Sampler()
	}
	if !samp.Valid() {
		return nil, fmt.Errorf("%w: sampler is not valid", ErrInvalidBillboard)
	}
	if label == "" {
		label = "render3d.billboard.binding"
	}
	group, err := dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  label,
		Layout: layout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Texture: tex.Texture()},
			{Binding: 1, Sampler: samp.Sampler()},
		},
	})
	if err != nil {
		return nil, err
	}
	return &BillboardTextureBinding{tex: tex, samp: samp, group: group}, nil
}

// BindGroup returns the underlying GPU bind group, or nil for a nil receiver.
func (b *BillboardTextureBinding) BindGroup() *gpu.BindGroup {
	if b == nil {
		return nil
	}
	return b.group
}

// Valid reports whether the binding and its texture and sampler are live.
func (b *BillboardTextureBinding) Valid() bool {
	return b != nil && b.group.Valid() && b.tex.Valid() && b.samp.Valid()
}

// Bind binds this texture binding at group 1 on pass.
func (b *BillboardTextureBinding) Bind(pass *gpu.RenderPass) {
	b.BindAt(pass, 1)
}

// BindAt binds this texture binding at group on pass.
func (b *BillboardTextureBinding) BindAt(pass *gpu.RenderPass, group uint32) {
	if !b.Valid() || pass == nil {
		return
	}
	pass.SetBindGroup(group, b.group)
}

// Close releases the bind group (leaving caller-supplied textures and samplers open).
func (b *BillboardTextureBinding) Close() error {
	if b == nil || b.group == nil {
		return nil
	}
	return b.group.Close()
}

const billboardCommonWGSL = `
fn bb_srgb_to_linear_ch(c: f32) -> f32 {
	let v = clamp(c, 0.0, 1.0);
	if (v <= 0.04045) {
		return v / 12.92;
	}
	return pow((v + 0.055) / 1.055, 2.4);
}

fn bb_srgb_to_linear(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		bb_srgb_to_linear_ch(rgb.x),
		bb_srgb_to_linear_ch(rgb.y),
		bb_srgb_to_linear_ch(rgb.z),
	);
}

fn bb_quat_rotate(q: vec4<f32>, v: vec3<f32>) -> vec3<f32> {
	let t = 2.0 * cross(q.xyz, v);
	return v + q.w * t + cross(q.xyz, t);
}

fn bb_alpha_hash(p: vec2<f32>) -> f32 {
	return fract(52.9829189 * fract(dot(p, vec2<f32>(0.06711056, 0.00583715))));
}

fn bb_safe_norm(v: vec3<f32>, fallback: vec3<f32>) -> vec3<f32> {
	let l2 = dot(v, v);
	if (l2 > 1e-12) {
		return v / sqrt(l2);
	}
	return fallback;
}

struct BillboardAxes {
	right: vec3<f32>,
	up: vec3<f32>,
	normal: vec3<f32>,
}

fn bb_compute_axes(center: vec3<f32>, rot: f32, axis_in: vec3<f32>, mode: f32, orient_in: vec4<f32>) -> BillboardAxes {
	let cam_right_raw = vec3<f32>(camera.view[0][0], camera.view[1][0], camera.view[2][0]);
	let cam_up_raw = vec3<f32>(camera.view[0][1], camera.view[1][1], camera.view[2][1]);
	let cam_back = bb_safe_norm(vec3<f32>(camera.view[0][2], camera.view[1][2], camera.view[2][2]), vec3<f32>(0.0, 0.0, 1.0));
	let cam_right = bb_safe_norm(cross(cam_up_raw, cam_back), bb_safe_norm(cam_right_raw, vec3<f32>(1.0, 0.0, 0.0)));
	let cam_up = cross(cam_back, cam_right);

	let to_cam_raw = camera.eye.xyz - center * camera.eye.w;
	let to_cam = bb_safe_norm(to_cam_raw, cam_back);

	var right = cam_right;
	var up = cam_up;
	var normal = cam_back;

	if (mode > 2.5) {
		// BillboardFixed: world-space orientation quaternion.
		let qlen2 = dot(orient_in, orient_in);
		var q = vec4<f32>(0.0, 0.0, 0.0, 1.0);
		if (qlen2 > 1e-12) {
			q = orient_in / sqrt(qlen2);
		}
		right = bb_quat_rotate(q, vec3<f32>(1.0, 0.0, 0.0));
		up = bb_quat_rotate(q, vec3<f32>(0.0, 1.0, 0.0));
		normal = bb_quat_rotate(q, vec3<f32>(0.0, 0.0, 1.0));
		if (rot != 0.0) {
			let s = sin(rot);
			let c = cos(rot);
			let r2 = right * c + up * s;
			let u2 = up * c - right * s;
			right = r2;
			up = u2;
		}
	} else if (mode > 1.5) {
		// BillboardAxial: rotate about axis only; ignores roll rotation.
		let axis = bb_safe_norm(axis_in, vec3<f32>(0.0, 1.0, 0.0));
		var n_cand = to_cam - axis * dot(to_cam, axis);
		if (dot(n_cand, n_cand) <= 1e-12) {
			n_cand = cam_back - axis * dot(cam_back, axis);
		}
		if (dot(n_cand, n_cand) <= 1e-12) {
			n_cand = cam_up - axis * dot(cam_up, axis);
		}
		if (dot(n_cand, n_cand) <= 1e-12) {
			n_cand = cam_right - axis * dot(cam_right, axis);
		}
		if (dot(n_cand, n_cand) > 1e-12) {
			normal = normalize(n_cand);
			up = axis;
			right = cross(axis, normal);
		}
	} else if (mode > 0.5) {
		// BillboardViewPoint: face camera position directly.
		normal = to_cam;
		var r_cand = cross(cam_up, normal);
		if (dot(r_cand, r_cand) <= 1e-12) {
			r_cand = cam_right - normal * dot(cam_right, normal);
		}
		right = bb_safe_norm(r_cand, cam_right);
		up = cross(normal, right);
		if (rot != 0.0) {
			let s = sin(rot);
			let c = cos(rot);
			let r2 = right * c + up * s;
			let u2 = up * c - right * s;
			right = r2;
			up = u2;
		}
	} else {
		// BillboardViewPlane: parallel to the camera view plane.
		if (rot != 0.0) {
			let s = sin(rot);
			let c = cos(rot);
			let r2 = right * c + up * s;
			let u2 = up * c - right * s;
			right = r2;
			up = u2;
		}
	}
	return BillboardAxes(right, up, normal);
}
`

const billboardVertexWGSL = `
@group(1) @binding(0) var bb_tex: texture_2d<f32>;
@group(1) @binding(1) var bb_samp: sampler;

struct BillboardVertexIn {
	@location(0) quad_pos: vec2<f32>,
	@location(1) quad_uv: vec2<f32>,
	@location(2) center_rot: vec4<f32>,
	@location(3) size_pivot: vec4<f32>,
	@location(4) uv_rect: vec4<f32>,
	@location(5) axis_mode: vec4<f32>,
	@location(6) orient: vec4<f32>,
	@location(7) params: vec4<f32>,
	@location(8) color: vec4<f32>,
}

struct BillboardVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
	@location(1) color: vec4<f32>,
	@location(2) world_pos: vec3<f32>,
	@location(3) normal: vec3<f32>,
	@location(4) params: vec4<f32>,
}

@vertex
fn vs_main(in: BillboardVertexIn) -> BillboardVertexOut {
	let center = in.center_rot.xyz;
	let axes = bb_compute_axes(center, in.center_rot.w, in.axis_mode.xyz, in.axis_mode.w, in.orient);
	var size = in.size_pivot.xy;
	if (in.params.z > 0.5) {
		// FixedSize: constant screen size in screen-height units (1.0 = full viewport height).
		let clip_c = camera.view_proj * vec4<f32>(center, 1.0);
		let proj_y = max(abs(camera.proj[1][1]), 1e-6);
		let scale = 2.0 * abs(clip_c.w) / proj_y;
		size = size * scale;
	}
	let pivot = in.size_pivot.zw;
	let quad_center = center - axes.right * (size.x * pivot.x) - axes.up * (size.y * pivot.y);
	let world_pos = quad_center + axes.right * (in.quad_pos.x * size.x) + axes.up * (in.quad_pos.y * size.y);

	var out: BillboardVertexOut;
	out.clip = camera.view_proj * vec4<f32>(world_pos, 1.0);
	out.uv = vec2<f32>(
		mix(in.uv_rect.x, in.uv_rect.z, in.quad_uv.x),
		mix(in.uv_rect.y, in.uv_rect.w, in.quad_uv.y),
	);
	out.color = in.color;
	out.world_pos = world_pos;
	out.normal = axes.normal;
	out.params = in.params;
	return out;
}
`

const billboardUnlitFragmentWGSL = `
fn bb_eval_unlit(in: BillboardVertexOut) -> vec4<f32> {
	let texel = textureSample(bb_tex, bb_samp, in.uv);
	let tint = bb_srgb_to_linear(in.color.rgb);
	return vec4<f32>(texel.rgb * tint, clamp(texel.a * in.color.a, 0.0, 1.0));
}

@fragment
fn fs_main(in: BillboardVertexOut) -> @location(0) vec4<f32> {
	let c = bb_eval_unlit(in);
	var out_alpha = c.a;
	if (in.params.y > 1.5) {
		if (c.a <= bb_alpha_hash(floor(in.clip.xy))) {
			discard;
		}
		out_alpha = 1.0;
	} else if (in.params.y > 0.5) {
		if (c.a < in.params.x) {
			discard;
		}
		out_alpha = 1.0;
	}
	return vec4<f32>(linear_to_srgb(c.rgb), out_alpha);
}

@fragment
fn fs_linear(in: BillboardVertexOut) -> @location(0) vec4<f32> {
	let c = bb_eval_unlit(in);
	var out_alpha = c.a;
	if (in.params.y > 1.5) {
		if (c.a <= bb_alpha_hash(floor(in.clip.xy))) {
			discard;
		}
		out_alpha = 1.0;
	} else if (in.params.y > 0.5) {
		if (c.a < in.params.x) {
			discard;
		}
		out_alpha = 1.0;
	}
	return vec4<f32>(c.rgb, out_alpha);
}

@fragment
fn fs_prepass(in: BillboardVertexOut) -> @location(0) vec4<f32> {
	let c = bb_eval_unlit(in);
	var cutoff = in.params.x;
	if (cutoff <= 0.0) {
		cutoff = 0.95;
	}
	if (c.a < cutoff) {
		discard;
	}
	return vec4<f32>(linear_to_srgb(c.rgb), 1.0);
}

@fragment
fn fs_prepass_linear(in: BillboardVertexOut) -> @location(0) vec4<f32> {
	let c = bb_eval_unlit(in);
	var cutoff = in.params.x;
	if (cutoff <= 0.0) {
		cutoff = 0.95;
	}
	if (c.a < cutoff) {
		discard;
	}
	return vec4<f32>(c.rgb, 1.0);
}

@fragment
fn fs_prepass_blend(in: BillboardVertexOut) -> @location(0) vec4<f32> {
	let c = bb_eval_unlit(in);
	var cutoff = in.params.x;
	if (cutoff <= 0.0) {
		cutoff = 0.95;
	}
	if (c.a >= cutoff || c.a <= 0.0) {
		discard;
	}
	return vec4<f32>(linear_to_srgb(c.rgb), c.a);
}

@fragment
fn fs_prepass_blend_linear(in: BillboardVertexOut) -> @location(0) vec4<f32> {
	let c = bb_eval_unlit(in);
	var cutoff = in.params.x;
	if (cutoff <= 0.0) {
		cutoff = 0.95;
	}
	if (c.a >= cutoff || c.a <= 0.0) {
		discard;
	}
	return vec4<f32>(c.rgb, c.a);
}
`

const billboardLitFragmentWGSL = `
fn bb_eval_lit(in: BillboardVertexOut, front_facing: bool) -> vec4<f32> {
	let texel = textureSample(bb_tex, bb_samp, in.uv);
	let tint = bb_srgb_to_linear(in.color.rgb);
	var rgb = texel.rgb * tint;
	let a = clamp(texel.a * in.color.a, 0.0, 1.0);
	if (in.params.w > 0.5) {
		var n = bb_safe_norm(in.normal, vec3<f32>(0.0, 0.0, 1.0));
		if (!front_facing) {
			n = -n;
		}
		let to_eye = camera.eye.xyz - in.world_pos * camera.eye.w;
		let v = bb_safe_norm(to_eye, n);
		rgb = shade_pbr(in.world_pos, n, v, rgb, 0.0, 1.0);
	}
	return vec4<f32>(rgb, a);
}

@fragment
fn fs_main(in: BillboardVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	let c = bb_eval_lit(in, front_facing);
	var out_alpha = c.a;
	if (in.params.y > 1.5) {
		if (c.a <= bb_alpha_hash(floor(in.clip.xy))) {
			discard;
		}
		out_alpha = 1.0;
	} else if (in.params.y > 0.5) {
		if (c.a < in.params.x) {
			discard;
		}
		out_alpha = 1.0;
	}
	return vec4<f32>(linear_to_srgb(c.rgb), out_alpha);
}

@fragment
fn fs_linear(in: BillboardVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	let c = bb_eval_lit(in, front_facing);
	var out_alpha = c.a;
	if (in.params.y > 1.5) {
		if (c.a <= bb_alpha_hash(floor(in.clip.xy))) {
			discard;
		}
		out_alpha = 1.0;
	} else if (in.params.y > 0.5) {
		if (c.a < in.params.x) {
			discard;
		}
		out_alpha = 1.0;
	}
	return vec4<f32>(c.rgb, out_alpha);
}

@fragment
fn fs_prepass(in: BillboardVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	let c = bb_eval_lit(in, front_facing);
	var cutoff = in.params.x;
	if (cutoff <= 0.0) {
		cutoff = 0.95;
	}
	if (c.a < cutoff) {
		discard;
	}
	return vec4<f32>(linear_to_srgb(c.rgb), 1.0);
}

@fragment
fn fs_prepass_linear(in: BillboardVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	let c = bb_eval_lit(in, front_facing);
	var cutoff = in.params.x;
	if (cutoff <= 0.0) {
		cutoff = 0.95;
	}
	if (c.a < cutoff) {
		discard;
	}
	return vec4<f32>(c.rgb, 1.0);
}

@fragment
fn fs_prepass_blend(in: BillboardVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	let c = bb_eval_lit(in, front_facing);
	var cutoff = in.params.x;
	if (cutoff <= 0.0) {
		cutoff = 0.95;
	}
	if (c.a >= cutoff || c.a <= 0.0) {
		discard;
	}
	return vec4<f32>(linear_to_srgb(c.rgb), c.a);
}

@fragment
fn fs_prepass_blend_linear(in: BillboardVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	let c = bb_eval_lit(in, front_facing);
	var cutoff = in.params.x;
	if (cutoff <= 0.0) {
		cutoff = 0.95;
	}
	if (c.a >= cutoff || c.a <= 0.0) {
		discard;
	}
	return vec4<f32>(c.rgb, c.a);
}
`

// BillboardWGSL is the unlit instanced billboard shader module.
//
// Bind groups:
//   - @group(0) @binding(0): [CameraWGSL] camera uniform block ([CameraBuffer])
//   - @group(1) @binding(0..1): 2D texture and sampler ([BillboardTextureBindGroupLayout])
//
// Vertex slots:
//   - slot 0: [BillboardQuadVertexLayout]
//   - slot 1: [BillboardInstanceVertexLayout]
const BillboardWGSL = CameraWGSL + linearToSRGBWGSL + billboardCommonWGSL + billboardVertexWGSL + billboardUnlitFragmentWGSL

// BillboardLitWGSL is the lit instanced billboard shader module shaded by a scene [LightRig]
// bound at @group(2) @binding(0) via [LightWGSLForGroup](2).
var BillboardLitWGSL = CameraWGSL + LightWGSLForGroup(2) + billboardCommonWGSL + billboardVertexWGSL + billboardLitFragmentWGSL

// BillboardPipelineOptions configures [NewBillboardPipeline].
type BillboardPipelineOptions struct {
	Label string
	// ColorFormat sets the color attachment format; zero defaults to dev.SurfaceFormat().
	ColorFormat gpu.TextureFormat
	// DepthFormat enables depth attachment testing when non-zero.
	DepthFormat gpu.TextureFormat
	// DepthCompare overrides the depth comparison function when DepthFormat is set and NoDepthTest is false; zero defaults to [gpu.CompareLess] (or [gpu.CompareLessEqual] for the OpaquePrePass blend pass).
	DepthCompare gpu.CompareFunc
	// NoDepthTest opts out of depth testing ([gpu.CompareAlways] with depth writes off). Zero value enables depth testing by default.
	NoDepthTest bool
	// AlphaMode selects blending and depth-write state: [BillboardCutout] and [BillboardHash] write depth without color blending; [BillboardBlend] uses straight-alpha blending ([gpu.BlendAlpha]) with depth writes disabled.
	AlphaMode BillboardAlphaMode
	// OpaquePrePass enables two-pass alpha pre-pass mode: with [BillboardCutout] it runs the opaque depth-writing core pass (fs_prepass), and with [BillboardBlend] it runs the depth-tested translucent fringe pass (fs_prepass_blend).
	OpaquePrePass bool
	// Shaded compiles [BillboardLitWGSL] and requires a valid lightLayout at group 2.
	Shaded bool
	// DoubleSided disables backface culling ([gpu.CullNone]); when false, back faces are culled ([gpu.CullBack]).
	DoubleSided bool
	// LinearOutput outputs linear RGB directly (for HDR or sRGB targets).
	LinearOutput bool
	SampleCount  int
	Retained     bool
}

// NewBillboardPipeline compiles [BillboardWGSL] (or [BillboardLitWGSL] when opts.Shaded is true)
// and creates a render pipeline using [BillboardQuadVertexLayout] at slot 0 and [BillboardInstanceVertexLayout] at slot 1.
func NewBillboardPipeline(cx *core.Scope, dev *gpu.Device, camLayout, texLayout, lightLayout *gpu.BindGroupLayout, opts BillboardPipelineOptions) (*gpu.Pipeline, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if camLayout == nil || !camLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid camera bind group layout"}
	}
	if texLayout == nil || !texLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid billboard texture bind group layout"}
	}
	if opts.AlphaMode > BillboardHash {
		return nil, fmt.Errorf("%w: invalid alpha mode %d", ErrInvalidBillboard, opts.AlphaMode)
	}
	layouts := []*gpu.BindGroupLayout{camLayout, texLayout}
	src := BillboardWGSL
	if opts.Shaded {
		if lightLayout == nil || !lightLayout.Valid() {
			return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: shaded billboard pipeline requires a valid light bind group layout"}
		}
		layouts = append(layouts, lightLayout)
		src = BillboardLitWGSL
	}
	mod, err := compileCachedWGSL(src)
	if err != nil {
		return nil, err
	}

	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
	}
	linear := opts.LinearOutput || colorFmt.IsSRGB()
	fragEntry := "fs_main"
	if opts.OpaquePrePass {
		if opts.AlphaMode == BillboardBlend {
			fragEntry = "fs_prepass_blend"
			if linear {
				fragEntry = "fs_prepass_blend_linear"
			}
		} else {
			fragEntry = "fs_prepass"
			if linear {
				fragEntry = "fs_prepass_linear"
			}
		}
	} else if linear {
		fragEntry = "fs_linear"
	}

	target := gpu.ColorTargetState{Format: colorFmt}
	if opts.AlphaMode == BillboardBlend {
		target.Blend = gpu.BlendAlpha()
	}
	cull := gpu.CullBack
	if opts.DoubleSided {
		cull = gpu.CullNone
	}
	label := opts.Label
	if label == "" {
		label = "render3d.billboard." + opts.AlphaMode.String()
		if opts.OpaquePrePass {
			label += ".prepass"
		}
		if opts.Shaded {
			label += ".lit"
		}
	}

	desc := gpu.PipelineDesc{
		Label:         label,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: fragEntry},
		Layouts:       layouts,
		VertexBuffers: []gpu.VertexBufferLayout{BillboardQuadVertexLayout(), BillboardInstanceVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: cull},
		Targets:       []gpu.ColorTargetState{target},
		SampleCount:   opts.SampleCount,
		Retained:      opts.Retained,
	}
	if opts.DepthFormat != gpu.FormatUndefined {
		depthWrite := !opts.NoDepthTest && opts.AlphaMode != BillboardBlend
		depthCmp := opts.DepthCompare
		if opts.NoDepthTest {
			depthCmp = gpu.CompareAlways
			depthWrite = false
		} else if depthCmp == 0 {
			if opts.OpaquePrePass && opts.AlphaMode == BillboardBlend {
				depthCmp = gpu.CompareLessEqual
			} else {
				depthCmp = gpu.CompareLess
			}
		}
		desc.DepthStencil = &gpu.DepthStencilState{
			Format:       opts.DepthFormat,
			DepthWrite:   depthWrite,
			DepthCompare: depthCmp,
		}
	}
	return dev.CreatePipeline(cx, desc)
}

// GPUBillboardBatchOptions configures [NewGPUBillboardBatch].
type GPUBillboardBatchOptions struct {
	Label    string
	Capacity int
	Retained bool
}

type billboardSortEntry struct {
	priority int32
	depth    float32
	index    int
}

// GPUBillboardBatch owns the static unit-quad geometry and a growable per-instance
// GPU vertex buffer for zero-allocation steady-state instanced billboard drawing.
type GPUBillboardBatch struct {
	cx       *core.Scope
	dev      *gpu.Device
	quadVB   *gpu.Buffer
	quadIB   *gpu.Buffer
	instBuf  *gpu.Buffer
	capacity int
	count    uint32
	label    string
	retained bool
	scratch  []byte
	order    []billboardSortEntry
}

// NewGPUBillboardBatch allocates the shared quad buffers and a growable instance buffer on dev.
func NewGPUBillboardBatch(cx *core.Scope, dev *gpu.Device, opts GPUBillboardBatchOptions) (*GPUBillboardBatch, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	capWant := opts.Capacity
	if capWant <= 0 {
		capWant = 256
	}
	label := opts.Label
	if label == "" {
		label = "render3d.billboard.batch"
	}
	quadVB, quadIB, err := makeUnitQuadBuffers(cx, dev, label, opts.Retained)
	if err != nil {
		return nil, err
	}
	instBuf, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + " instances",
		Size:     uint64(capWant) * BillboardGPUInstanceStride,
		Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
		Retained: opts.Retained,
	})
	if err != nil {
		_ = quadVB.Close()
		_ = quadIB.Close()
		return nil, err
	}
	return &GPUBillboardBatch{
		cx:       cx,
		dev:      dev,
		quadVB:   quadVB,
		quadIB:   quadIB,
		instBuf:  instBuf,
		capacity: capWant,
		label:    label,
		retained: opts.Retained,
		scratch:  make([]byte, 0, capWant*BillboardGPUInstanceStride),
		order:    make([]billboardSortEntry, 0, capWant),
	}, nil
}

// Stage packs instances in slice order into b's reusable scratch buffer with zero steady-state
// allocations and returns the packed GPU vertex bytes.
func (b *GPUBillboardBatch) Stage(instances []BillboardInstance) []byte {
	if b == nil {
		return nil
	}
	b.scratch = AppendBillboardGPUData(b.scratch[:0], instances)
	return b.scratch
}

// StageSorted orders instances by ascending Priority and back-to-front view depth along cam
// (preserving slice order on ties) and packs them into b's reusable scratch buffer with zero
// steady-state allocations, returning the packed GPU vertex bytes.
func (b *GPUBillboardBatch) StageSorted(instances []BillboardInstance, cam CameraBasis) []byte {
	if b == nil || len(instances) == 0 {
		if b != nil {
			b.scratch = b.scratch[:0]
		}
		return nil
	}
	_, _, back := cameraAxes(cam)
	b.order = b.order[:0]
	for i := range instances {
		d := -instances[i].Center.Sub(cam.Pos).Dot(back)
		b.order = append(b.order, billboardSortEntry{
			priority: instances[i].Priority,
			depth:    d,
			index:    i,
		})
	}
	slices.SortStableFunc(b.order, func(a, c billboardSortEntry) int {
		if p := cmp.Compare(a.priority, c.priority); p != 0 {
			return p
		}
		return cmp.Compare(c.depth, a.depth)
	})
	need := len(instances) * BillboardGPUInstanceStride
	b.scratch = grow(b.scratch[:0], need)
	for i, e := range b.order {
		packBillboardGPUInstance(b.scratch[i*BillboardGPUInstanceStride:], &instances[e.index])
	}
	return b.scratch
}

// Upload packs instances in slice order and writes them into the GPU instance buffer.
// Steady-state calls allocate nothing beyond the byte copy queued by gpu.Device.WriteBuffer.
func (b *GPUBillboardBatch) Upload(instances []BillboardInstance) error {
	if !b.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: billboard batch is not valid"}
	}
	n := len(instances)
	if err := b.ensureCapacity(n); err != nil {
		return err
	}
	data := b.Stage(instances)
	if n > 0 {
		b.dev.WriteBuffer(b.instBuf, 0, data)
	}
	b.count = uint32(n)
	return nil
}

// UploadSorted orders instances by ascending Priority and back-to-front view depth along cam
// (preserving slice order on ties), then packs and uploads them.
// Steady-state calls allocate nothing beyond the byte copy queued by gpu.Device.WriteBuffer.
func (b *GPUBillboardBatch) UploadSorted(instances []BillboardInstance, cam CameraBasis) error {
	if !b.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: billboard batch is not valid"}
	}
	n := len(instances)
	if err := b.ensureCapacity(n); err != nil {
		return err
	}
	if n == 0 {
		b.count = 0
		return nil
	}
	data := b.StageSorted(instances, cam)
	b.dev.WriteBuffer(b.instBuf, 0, data)
	b.count = uint32(n)
	return nil
}

// UploadBatch validates batch and uploads its instances.
func (b *GPUBillboardBatch) UploadBatch(batch BillboardBatch) error {
	if err := batch.Validate(); err != nil {
		return err
	}
	return b.Upload(batch.Instances)
}

// UploadBatchSorted validates batch and uploads its instances sorted back to front by cam.
func (b *GPUBillboardBatch) UploadBatchSorted(batch BillboardBatch, cam CameraBasis) error {
	if err := batch.Validate(); err != nil {
		return err
	}
	return b.UploadSorted(batch.Instances, cam)
}

func (b *GPUBillboardBatch) ensureCapacity(n int) error {
	if n <= b.capacity {
		return nil
	}
	newCap := b.capacity * 2
	if newCap < n {
		newCap = n
	}
	next, err := b.dev.CreateBuffer(b.cx, gpu.BufferDesc{
		Label:    b.label + " instances",
		Size:     uint64(newCap) * BillboardGPUInstanceStride,
		Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
		Retained: b.retained,
	})
	if err != nil {
		return err
	}
	_ = b.instBuf.Close()
	b.instBuf = next
	b.capacity = newCap
	return nil
}

// Draw binds the unit quad and instance buffers and draws all uploaded instances in one instanced call.
func (b *GPUBillboardBatch) Draw(pass *gpu.RenderPass) {
	if !b.Valid() || pass == nil || b.count == 0 {
		return
	}
	b.DrawRange(pass, 0, b.count)
}

// DrawRange binds the unit quad and instance buffers and draws count instances starting at first.
func (b *GPUBillboardBatch) DrawRange(pass *gpu.RenderPass, first, count uint32) {
	if !b.Valid() || pass == nil || count == 0 || first >= b.count {
		return
	}
	if count > b.count-first {
		count = b.count - first
	}
	pass.SetVertexBuffer(0, b.quadVB, 0)
	pass.SetVertexBuffer(1, b.instBuf, 0)
	pass.SetIndexBuffer(b.quadIB, gpu.IndexUint16, 0)
	pass.DrawIndexedInstanced(6, count, 0, 0, first)
}

// Count returns the number of uploaded instances.
func (b *GPUBillboardBatch) Count() uint32 {
	if b == nil {
		return 0
	}
	return b.count
}

// Capacity returns the current instance capacity before the GPU buffer must grow.
func (b *GPUBillboardBatch) Capacity() int {
	if b == nil {
		return 0
	}
	return b.capacity
}

// ByteSize returns the GPU memory held by the quad and instance buffers.
func (b *GPUBillboardBatch) ByteSize() uint64 {
	if b == nil {
		return 0
	}
	var total uint64
	if b.quadVB != nil {
		total += b.quadVB.Size()
	}
	if b.quadIB != nil {
		total += b.quadIB.Size()
	}
	if b.instBuf != nil {
		total += b.instBuf.Size()
	}
	return total
}

// Valid reports whether all GPU buffers are live.
func (b *GPUBillboardBatch) Valid() bool {
	return b != nil && b.quadVB.Valid() && b.quadIB.Valid() && b.instBuf.Valid()
}

// Close releases the quad and instance GPU buffers.
func (b *GPUBillboardBatch) Close() error {
	if b == nil {
		return nil
	}
	b.count = 0
	var err error
	if b.quadVB != nil {
		err = errors.Join(err, b.quadVB.Close())
	}
	if b.quadIB != nil {
		err = errors.Join(err, b.quadIB.Close())
	}
	if b.instBuf != nil {
		err = errors.Join(err, b.instBuf.Close())
	}
	return err
}

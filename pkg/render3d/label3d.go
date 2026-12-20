package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidLabel3D is wrapped by errors returned for malformed 3D SDF text batches, atlases, or pipelines.
var ErrInvalidLabel3D = errors.New("render3d: invalid label3d")

// SDFGlyphInstanceStride is the byte size of one GPU SDF glyph instance record
// written by [AppendSDFGlyphData] and described by [SDFGlyphInstanceVertexLayout].
const SDFGlyphInstanceStride = 112

// SDFAtlasUniformSize is the byte size of the SDF atlas metrics uniform block at @group(1) @binding(0).
const SDFAtlasUniformSize = 32

// Label3D places signed-distance-field text in 3D space with the same billboard, alpha,
// shading, depth-test, double-sided, fixed-size and draw-priority controls as [Sprite3D].
//
// Call [Label3D.AppendQuads] to emit [text.WorldQuad] glyph quads into a [GPUSDFTextBatch].
type Label3D struct {
	// Font is the signed-distance-field font used to lay out Text.
	Font *text.SDFFont
	// Text is the label string, with "\n" between lines.
	Text string
	// Position is the anchor's world-space position.
	Position math3d.Vec3
	// Orientation orients the text when Billboard is [BillboardFixed]; zero means identity (+Z facing).
	Orientation math3d.Quat
	// Rotation rolls the label counter-clockwise in radians about its normal (ignored for [BillboardAxial]).
	Rotation float32
	// Billboard selects how the label turns toward the camera; zero is [BillboardViewPlane].
	Billboard BillboardMode
	// Axis is the world-space rotation axis for [BillboardAxial]; zero means +Y.
	Axis math3d.Vec3
	// Size is the em height in world units when FixedSize is false and ScreenSize is 0.
	Size float32
	// ScreenSize, when > 0, makes camera-facing labels keep a constant em height of ScreenSize points at every distance.
	ScreenSize float32
	// AnchorX and AnchorY place the point of the text box that sits at Position, from (0, 0) top-left to (0.5, 0.5) center and (0.5, 1) bottom-center.
	AnchorX, AnchorY float32
	// Options configures fill color, alpha, outline, alignment, wrapping, line spacing, and drop shadow.
	Options text.SDFOptions

	// AlphaMode selects [BillboardBlend] (smooth AA), [BillboardCutout] (depth-writing cutout), or [BillboardHash].
	AlphaMode BillboardAlphaMode
	// AlphaCutoff sets the discard threshold for [BillboardCutout]; zero defaults to 0.5.
	AlphaCutoff float32
	// Shaded enables lighting with the scene's [LightRig].
	Shaded bool
	// NoDepthTest opts out of depth testing; zero value keeps depth testing enabled.
	NoDepthTest bool
	// DoubleSided disables back-face culling (for [BillboardFixed] labels seen from behind).
	DoubleSided bool
	// FixedSize enables constant screen size (when ScreenSize == 0, uses Size as screen-height units).
	FixedSize bool
	// Priority biases back-to-front draw order.
	Priority int32
}

// WorldText converts l into a [text.WorldText] for [text.SDFFont.AppendWorldQuads] or [text.SDFFont.DrawWorld].
func (l Label3D) WorldText() text.WorldText {
	facing := text.FacingBillboard
	if l.Billboard == BillboardFixed {
		facing = text.FacingFixed
	}
	screenSize := l.ScreenSize
	size := l.Size
	if l.FixedSize && screenSize == 0 && facing == text.FacingBillboard {
		screenSize = size
	}
	return text.WorldText{
		Text:         l.Text,
		Pos:          l.Position,
		Facing:       facing,
		Rot:          l.Orientation,
		Size:         size,
		ScreenSize:   screenSize,
		AnchorX:      l.AnchorX,
		AnchorY:      l.AnchorY,
		CullBackFace: facing == text.FacingFixed && !l.DoubleSided,
		Options:      l.Options,
	}
}

// TextView returns the camera data [text.SDFFont.LayoutWorld], [text.SDFFont.DrawWorld] and [text.SDFFont.AppendWorldQuads] project world-space text through. A nil cam returns the zero [text.WorldView].
func TextView(cam *scene3d.Camera) text.WorldView {
	if cam == nil {
		return text.WorldView{}
	}
	return text.WorldView{
		ViewProj:     cam.ViewProj(),
		Proj:         cam.ProjMatrix(),
		Pos:          cam.Pos,
		Forward:      cam.Forward(),
		Orthographic: cam.Projection.Kind == scene3d.ProjectionOrthographic,
	}
}

// AppendQuads appends l's laid-out SDF glyph quads to dst via [text.SDFFont.AppendWorldQuads], seen through cam; a nil cam culls no back faces.
func (l Label3D) AppendQuads(dst []text.WorldQuad, cam *scene3d.Camera) []text.WorldQuad {
	if l.Font == nil {
		return dst
	}
	return l.Font.AppendWorldQuads(dst, TextView(cam), l.WorldText())
}

// SDFTextUploadOptions configures how [AppendSDFGlyphData] and [GPUSDFTextBatch.UploadQuads]
// convert [text.WorldQuad] values into GPU glyph instances.
type SDFTextUploadOptions struct {
	// ViewportHeight is the viewport height in points used to convert FixedSize WorldQuad.Size
	// (which is in points from WorldText.ScreenSize) into screen-height units.
	// When <= 0, FixedSize quad sizes are used directly as screen-height fractions.
	ViewportHeight float32
	// BillboardMode overrides the billboard mode used for FacingBillboard quads
	// ([BillboardViewPlane], [BillboardViewPoint], or [BillboardAxial]). FacingFixed quads always use [BillboardFixed].
	BillboardMode BillboardMode
	// Axis is the world-space axis used when BillboardMode is [BillboardAxial]; zero means +Y.
	Axis math3d.Vec3
	// Rotation rolls the glyphs counter-clockwise in radians about their normal.
	Rotation float32
	// AlphaMode selects [BillboardBlend], [BillboardCutout], or [BillboardHash].
	AlphaMode BillboardAlphaMode
	// AlphaCutoff sets the discard threshold for [BillboardCutout]; zero defaults to 0.5.
	AlphaCutoff float32
	// Shaded enables lighting with the scene's [LightRig] when drawn with a shaded SDF pipeline.
	Shaded bool
	// Page filters quads to one atlas page when FilterPage is true.
	Page int
	// FilterPage skips quads whose Page != opts.Page.
	FilterPage bool
}

// SDFGlyphInstanceVertexLayout returns the slot-1 per-instance layout matching [AppendSDFGlyphData]
// and [SDFTextWGSL] / [SDFTextLitWGSL].
func SDFGlyphInstanceVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   SDFGlyphInstanceStride,
		StepMode: gpu.StepInstance,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x4, Offset: 0, Location: 2},  // center.xyz, rotation
			{Format: gpu.VertexFloat32x4, Offset: 16, Location: 3}, // size.xy, pivot.xy
			{Format: gpu.VertexFloat32x4, Offset: 32, Location: 4}, // uv_rect (u0, v0, u1, v1)
			{Format: gpu.VertexFloat32x4, Offset: 48, Location: 5}, // axis.xyz, mode
			{Format: gpu.VertexFloat32x4, Offset: 64, Location: 6}, // orient quat (x, y, z, w)
			{Format: gpu.VertexFloat32x4, Offset: 80, Location: 7}, // alpha_cutoff, alpha_mode, fixed_size, shaded
			{Format: gpu.VertexUnorm8x4, Offset: 96, Location: 8},  // fill RGBA8
			{Format: gpu.VertexUnorm8x4, Offset: 100, Location: 9}, // outline RGBA8
			{Format: gpu.VertexFloat32, Offset: 104, Location: 10}, // outline_width (normalized field units)
		},
	}
}

// AppendSDFGlyphData packs quads into little-endian [SDFGlyphInstanceStride]-byte GPU instance records
// and returns the extended slice and the number of packed instances.
func AppendSDFGlyphData(dst []byte, quads []text.WorldQuad, opts SDFTextUploadOptions) ([]byte, int) {
	if len(quads) == 0 {
		return dst, 0
	}
	count := 0
	if !opts.FilterPage {
		count = len(quads)
	} else {
		for i := range quads {
			if quads[i].Page == opts.Page {
				count++
			}
		}
	}
	if count == 0 {
		return dst, 0
	}
	start := len(dst)
	dst = grow(dst, count*SDFGlyphInstanceStride)

	invVH := float32(1)
	if opts.ViewportHeight > 0 && finite(opts.ViewportHeight) {
		invVH = 1 / opts.ViewportHeight
	}
	cutoff := opts.AlphaCutoff
	if cutoff == 0 && opts.AlphaMode == BillboardCutout {
		cutoff = 0.5
	} else if !finite(cutoff) || cutoff < 0 {
		cutoff = 0
	} else if cutoff > 1 {
		cutoff = 1
	}
	var shaded float32
	if opts.Shaded {
		shaded = 1
	}
	bbMode := opts.BillboardMode
	if bbMode == BillboardFixed {
		bbMode = BillboardViewPlane
	}

	written := 0
	for i := range quads {
		q := &quads[i]
		if opts.FilterPage && q.Page != opts.Page {
			continue
		}
		r := dst[start+written*SDFGlyphInstanceStride:]
		written++

		binary.LittleEndian.PutUint32(r[0:], math.Float32bits(q.Center.X))
		binary.LittleEndian.PutUint32(r[4:], math.Float32bits(q.Center.Y))
		binary.LittleEndian.PutUint32(r[8:], math.Float32bits(q.Center.Z))
		binary.LittleEndian.PutUint32(r[12:], math.Float32bits(opts.Rotation))

		sx, sy := q.Size.X, q.Size.Y
		var fixed float32
		if q.FixedSize {
			fixed = 1
			sx *= invVH
			sy *= invVH
		}
		binary.LittleEndian.PutUint32(r[16:], math.Float32bits(sx))
		binary.LittleEndian.PutUint32(r[20:], math.Float32bits(sy))
		binary.LittleEndian.PutUint32(r[24:], math.Float32bits(q.Pivot.X))
		binary.LittleEndian.PutUint32(r[28:], math.Float32bits(q.Pivot.Y))

		binary.LittleEndian.PutUint32(r[32:], math.Float32bits(q.UVRect[0]))
		binary.LittleEndian.PutUint32(r[36:], math.Float32bits(q.UVRect[1]))
		binary.LittleEndian.PutUint32(r[40:], math.Float32bits(q.UVRect[2]))
		binary.LittleEndian.PutUint32(r[44:], math.Float32bits(q.UVRect[3]))

		mode := bbMode
		orient := math3d.QuatIdentity()
		if q.Facing == text.FacingFixed {
			mode = BillboardFixed
			if q.Rot != (math3d.Quat{}) {
				orient = q.Rot.Norm()
			}
		}
		binary.LittleEndian.PutUint32(r[48:], math.Float32bits(opts.Axis.X))
		binary.LittleEndian.PutUint32(r[52:], math.Float32bits(opts.Axis.Y))
		binary.LittleEndian.PutUint32(r[56:], math.Float32bits(opts.Axis.Z))
		binary.LittleEndian.PutUint32(r[60:], math.Float32bits(float32(mode)))

		binary.LittleEndian.PutUint32(r[64:], math.Float32bits(orient.X))
		binary.LittleEndian.PutUint32(r[68:], math.Float32bits(orient.Y))
		binary.LittleEndian.PutUint32(r[72:], math.Float32bits(orient.Z))
		binary.LittleEndian.PutUint32(r[76:], math.Float32bits(orient.W))

		binary.LittleEndian.PutUint32(r[80:], math.Float32bits(cutoff))
		binary.LittleEndian.PutUint32(r[84:], math.Float32bits(float32(opts.AlphaMode)))
		binary.LittleEndian.PutUint32(r[88:], math.Float32bits(fixed))
		binary.LittleEndian.PutUint32(r[92:], math.Float32bits(shaded))

		fc := uint32(q.Color)
		if fc == 0 {
			fc = 0xffffffff
		}
		r[96] = byte(fc >> 24)
		r[97] = byte(fc >> 16)
		r[98] = byte(fc >> 8)
		r[99] = byte(fc)

		oc := uint32(q.OutlineColor)
		r[100] = byte(oc >> 24)
		r[101] = byte(oc >> 16)
		r[102] = byte(oc >> 8)
		r[103] = byte(oc)

		binary.LittleEndian.PutUint32(r[104:], math.Float32bits(q.Outline))
		binary.LittleEndian.PutUint32(r[108:], 0)
	}
	return dst, written
}

// SDFTextAtlasBindGroupLayout creates the @group(1) bind group layout for [SDFTextWGSL] and [SDFTextLitWGSL]:
//   - binding 0: uniform buffer ([SDFAtlasUniformSize] bytes, fragment visible)
//   - binding 1: linear SDF 2D texture (fragment visible)
//   - binding 2: linear clamp sampler (fragment visible)
func SDFTextAtlasBindGroupLayout(cx *core.Scope, dev *gpu.Device) (*gpu.BindGroupLayout, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	return dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: "render3d.sdftext.atlas",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
}

// GPUSDFTextAtlasOptions configures [NewGPUSDFTextAtlas].
type GPUSDFTextAtlasOptions struct {
	Label    string
	Retained bool
}

// GPUSDFTextAtlas holds one uploaded distance-field atlas page of a [text.SDFFont],
// its linear clamp sampler, its metrics uniform buffer, and the @group(1) bind group.
type GPUSDFTextAtlas struct {
	tex    *GPUTexture
	samp   *GPUSampler
	buf    *gpu.Buffer
	layout *gpu.BindGroupLayout
	group  *gpu.BindGroup
	page   int
}

// NewGPUSDFTextAtlas uploads page of font as a linear (non-sRGB) RGBA8 GPU texture
// together with its linear clamp sampler, distance-field metrics uniform, and bind group.
func NewGPUSDFTextAtlas(cx *core.Scope, dev *gpu.Device, font *text.SDFFont, page int, opts GPUSDFTextAtlasOptions) (*GPUSDFTextAtlas, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if font == nil {
		return nil, fmt.Errorf("%w: nil SDFFont", ErrInvalidLabel3D)
	}
	if !(font.DistanceRange > 0) || !finite(font.DistanceRange) || !finite(font.DistanceRangeMiddle) {
		return nil, fmt.Errorf("%w: invalid SDF distance range %v", ErrInvalidLabel3D, font.DistanceRange)
	}
	img := font.PageImage(page)
	if img == nil {
		return nil, fmt.Errorf("%w: SDFFont has no page %d", ErrInvalidLabel3D, page)
	}
	label := opts.Label
	if label == "" {
		label = "render3d.sdftext.atlas"
	}
	tex, err := UploadTexture(cx, dev, img, TextureUpload{
		Label:    label + " texture",
		SRGB:     false,
		Mipmaps:  false,
		Retained: opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	samp, err := NewGPUSampler(cx, dev, SamplerOptions{
		Label:     label + " sampler",
		MinFilter: gpu.FilterLinear,
		MagFilter: gpu.FilterLinear,
		AddressU:  gpu.AddressClampToEdge,
		AddressV:  gpu.AddressClampToEdge,
		Retained:  opts.Retained,
	})
	if err != nil {
		_ = tex.Close()
		return nil, err
	}
	layout, err := SDFTextAtlasBindGroupLayout(cx, dev)
	if err != nil {
		_ = samp.Close()
		_ = tex.Close()
		return nil, err
	}

	var fieldCode float32
	switch font.Field {
	case text.FieldMSDF:
		fieldCode = 1
	case text.FieldMTSDF:
		fieldCode = 2
	default:
		fieldCode = 0
	}
	var udata [SDFAtlasUniformSize]byte
	binary.LittleEndian.PutUint32(udata[0:], math.Float32bits(float32(img.Bounds().Dx())))
	binary.LittleEndian.PutUint32(udata[4:], math.Float32bits(float32(img.Bounds().Dy())))
	binary.LittleEndian.PutUint32(udata[8:], math.Float32bits(font.DistanceRange))
	binary.LittleEndian.PutUint32(udata[12:], math.Float32bits(font.DistanceRangeMiddle))
	binary.LittleEndian.PutUint32(udata[16:], math.Float32bits(fieldCode))
	buf, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + " uniforms",
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Data:     udata[:],
		Retained: opts.Retained,
	})
	if err != nil {
		_ = layout.Close()
		_ = samp.Close()
		_ = tex.Close()
		return nil, err
	}
	group, err := dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  label + " bindgroup",
		Layout: layout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: buf, Size: SDFAtlasUniformSize},
			{Binding: 1, Texture: tex.Texture()},
			{Binding: 2, Sampler: samp.Sampler()},
		},
	})
	if err != nil {
		_ = buf.Close()
		_ = layout.Close()
		_ = samp.Close()
		_ = tex.Close()
		return nil, err
	}
	return &GPUSDFTextAtlas{
		tex:    tex,
		samp:   samp,
		buf:    buf,
		layout: layout,
		group:  group,
		page:   page,
	}, nil
}

// Layout returns the @group(1) bind group layout for [NewSDFTextPipeline].
func (a *GPUSDFTextAtlas) Layout() *gpu.BindGroupLayout {
	if a == nil {
		return nil
	}
	return a.layout
}

// BindGroup returns the @group(1) bind group.
func (a *GPUSDFTextAtlas) BindGroup() *gpu.BindGroup {
	if a == nil {
		return nil
	}
	return a.group
}

// Bind binds this SDF atlas at group 1 on pass.
func (a *GPUSDFTextAtlas) Bind(pass *gpu.RenderPass) {
	a.BindAt(pass, 1)
}

// BindAt binds this SDF atlas at group on pass.
func (a *GPUSDFTextAtlas) BindAt(pass *gpu.RenderPass, group uint32) {
	if !a.Valid() || pass == nil {
		return
	}
	pass.SetBindGroup(group, a.group)
}

// Page returns the SDFFont page index uploaded into this atlas.
func (a *GPUSDFTextAtlas) Page() int {
	if a == nil {
		return 0
	}
	return a.page
}

// Valid reports whether all GPU objects in a are live.
func (a *GPUSDFTextAtlas) Valid() bool {
	return a != nil && a.tex.Valid() && a.samp.Valid() && a.buf.Valid() && a.layout.Valid() && a.group.Valid()
}

// Close releases all GPU resources owned by a.
func (a *GPUSDFTextAtlas) Close() error {
	if a == nil {
		return nil
	}
	var err error
	if a.group != nil {
		err = errors.Join(err, a.group.Close())
	}
	if a.buf != nil {
		err = errors.Join(err, a.buf.Close())
	}
	if a.layout != nil {
		err = errors.Join(err, a.layout.Close())
	}
	if a.samp != nil {
		err = errors.Join(err, a.samp.Close())
	}
	if a.tex != nil {
		err = errors.Join(err, a.tex.Close())
	}
	return err
}

const sdfTextVertexWGSL = `
struct SDFAtlasUniform {
	metrics: vec4<f32>,
	params: vec4<f32>,
}

@group(1) @binding(0) var<uniform> sdf_atlas: SDFAtlasUniform;
@group(1) @binding(1) var sdf_tex: texture_2d<f32>;
@group(1) @binding(2) var sdf_samp: sampler;

struct SDFVertexIn {
	@location(0) quad_pos: vec2<f32>,
	@location(1) quad_uv: vec2<f32>,
	@location(2) center_rot: vec4<f32>,
	@location(3) size_pivot: vec4<f32>,
	@location(4) uv_rect: vec4<f32>,
	@location(5) axis_mode: vec4<f32>,
	@location(6) orient: vec4<f32>,
	@location(7) params: vec4<f32>,
	@location(8) color: vec4<f32>,
	@location(9) outline_color: vec4<f32>,
	@location(10) outline_width: f32,
}

struct SDFVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
	@location(1) color: vec4<f32>,
	@location(2) outline_color: vec4<f32>,
	@location(3) world_pos: vec3<f32>,
	@location(4) normal: vec3<f32>,
	@location(5) params: vec4<f32>,
	@location(6) outline_width: f32,
}

@vertex
fn vs_main(in: SDFVertexIn) -> SDFVertexOut {
	let center = in.center_rot.xyz;
	let axes = bb_compute_axes(center, in.center_rot.w, in.axis_mode.xyz, in.axis_mode.w, in.orient);
	var size = in.size_pivot.xy;
	if (in.params.z > 0.5) {
		let clip_c = camera.view_proj * vec4<f32>(center, 1.0);
		let proj_y = max(abs(camera.proj[1][1]), 1e-6);
		let scale = 2.0 * abs(clip_c.w) / proj_y;
		size = size * scale;
	}
	let pivot = in.size_pivot.zw;
	let quad_center = center - axes.right * (size.x * pivot.x) - axes.up * (size.y * pivot.y);
	let world_pos = quad_center + axes.right * (in.quad_pos.x * size.x) + axes.up * (in.quad_pos.y * size.y);

	var out: SDFVertexOut;
	out.clip = camera.view_proj * vec4<f32>(world_pos, 1.0);
	out.uv = vec2<f32>(
		mix(in.uv_rect.x, in.uv_rect.z, in.quad_uv.x),
		mix(in.uv_rect.y, in.uv_rect.w, in.quad_uv.y),
	);
	out.color = in.color;
	out.outline_color = in.outline_color;
	out.world_pos = world_pos;
	out.normal = axes.normal;
	out.params = in.params;
	out.outline_width = in.outline_width;
	return out;
}

fn sdf_median(a: f32, b: f32, c: f32) -> f32 {
	return max(min(a, b), min(max(a, b), c));
}

fn sdf_eval_glyph(in: SDFVertexOut) -> vec4<f32> {
	let texel = textureSample(sdf_tex, sdf_samp, in.uv);
	var edge = texel.r;
	var outer = texel.r;
	if (sdf_atlas.params.x > 1.5) {
		edge = sdf_median(texel.r, texel.g, texel.b);
		outer = texel.a;
	} else if (sdf_atlas.params.x > 0.5) {
		edge = sdf_median(texel.r, texel.g, texel.b);
		outer = edge;
	}

	let atlas_size = max(sdf_atlas.metrics.xy, vec2<f32>(1.0, 1.0));
	let dist_range = max(sdf_atlas.metrics.z, 1e-4);
	let dist_mid = sdf_atlas.metrics.w;
	let on = 0.5 - dist_mid / dist_range;

	let unit_range = vec2<f32>(dist_range, dist_range) / atlas_size;
	let duv_x = dpdx(in.uv);
	let duv_y = dpdy(in.uv);
	let tex_deriv = max(sqrt(duv_x * duv_x + duv_y * duv_y), vec2<f32>(1e-6, 1e-6));
	let screen_tex_size = vec2<f32>(1.0, 1.0) / tex_deriv;
	let screen_px_range = max(0.5 * dot(unit_range, screen_tex_size), 1.0);

	let fill_cov = clamp((edge - on) * screen_px_range + 0.5, 0.0, 1.0);
	let fill_rgb = bb_srgb_to_linear(in.color.rgb);
	let fa = in.color.a;
	var rgb = fill_rgb;
	var a = fa * fill_cov;
	if (in.outline_width > 0.0 && in.outline_color.a > 0.0) {
		let ol_px = min(in.outline_width * screen_px_range, max(on * screen_px_range - 0.5, 0.0));
		if (ol_px > 0.0) {
			let ol_cov = clamp((outer - on) * screen_px_range + ol_px + 0.5, 0.0, 1.0);
			let ol_rgb = bb_srgb_to_linear(in.outline_color.rgb);
			let oa = in.outline_color.a;
			let oA = oa * ol_cov * (1.0 - fill_cov * fa);
			a = fa * fill_cov + oA;
			if (a > 1e-5) {
				rgb = (fill_rgb * (fa * fill_cov) + ol_rgb * oA) / a;
			}
		}
	}
	return vec4<f32>(rgb, clamp(a, 0.0, 1.0));
}
`

const sdfTextUnlitFragmentWGSL = `
@fragment
fn fs_main(in: SDFVertexOut) -> @location(0) vec4<f32> {
	let c = sdf_eval_glyph(in);
	var out_alpha = c.a;
	if (in.params.y > 1.5) {
		if (c.a <= bb_alpha_hash(floor(in.clip.xy))) {
			discard;
		}
		out_alpha = 1.0;
	} else if (in.params.y > 0.5) {
		var cutoff = in.params.x;
		if (cutoff <= 0.0) {
			cutoff = 0.5;
		}
		if (c.a < cutoff) {
			discard;
		}
		out_alpha = 1.0;
	} else if (c.a <= 1e-4) {
		discard;
	}
	return vec4<f32>(linear_to_srgb(c.rgb), out_alpha);
}

@fragment
fn fs_linear(in: SDFVertexOut) -> @location(0) vec4<f32> {
	let c = sdf_eval_glyph(in);
	var out_alpha = c.a;
	if (in.params.y > 1.5) {
		if (c.a <= bb_alpha_hash(floor(in.clip.xy))) {
			discard;
		}
		out_alpha = 1.0;
	} else if (in.params.y > 0.5) {
		var cutoff = in.params.x;
		if (cutoff <= 0.0) {
			cutoff = 0.5;
		}
		if (c.a < cutoff) {
			discard;
		}
		out_alpha = 1.0;
	} else if (c.a <= 1e-4) {
		discard;
	}
	return vec4<f32>(c.rgb, out_alpha);
}
`

const sdfTextLitFragmentWGSL = `
fn sdf_eval_lit(in: SDFVertexOut, front_facing: bool) -> vec4<f32> {
	let c = sdf_eval_glyph(in);
	var rgb = c.rgb;
	if (in.params.w > 0.5) {
		var n = bb_safe_norm(in.normal, vec3<f32>(0.0, 0.0, 1.0));
		if (!front_facing) {
			n = -n;
		}
		let to_eye = camera.eye.xyz - in.world_pos * camera.eye.w;
		let v = bb_safe_norm(to_eye, n);
		rgb = shade_pbr(in.world_pos, n, v, rgb, 0.0, 1.0);
	}
	return vec4<f32>(rgb, c.a);
}

@fragment
fn fs_main(in: SDFVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	let c = sdf_eval_lit(in, front_facing);
	var out_alpha = c.a;
	if (in.params.y > 1.5) {
		if (c.a <= bb_alpha_hash(floor(in.clip.xy))) {
			discard;
		}
		out_alpha = 1.0;
	} else if (in.params.y > 0.5) {
		var cutoff = in.params.x;
		if (cutoff <= 0.0) {
			cutoff = 0.5;
		}
		if (c.a < cutoff) {
			discard;
		}
		out_alpha = 1.0;
	} else if (c.a <= 1e-4) {
		discard;
	}
	return vec4<f32>(linear_to_srgb(c.rgb), out_alpha);
}

@fragment
fn fs_linear(in: SDFVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	let c = sdf_eval_lit(in, front_facing);
	var out_alpha = c.a;
	if (in.params.y > 1.5) {
		if (c.a <= bb_alpha_hash(floor(in.clip.xy))) {
			discard;
		}
		out_alpha = 1.0;
	} else if (in.params.y > 0.5) {
		var cutoff = in.params.x;
		if (cutoff <= 0.0) {
			cutoff = 0.5;
		}
		if (c.a < cutoff) {
			discard;
		}
		out_alpha = 1.0;
	} else if (c.a <= 1e-4) {
		discard;
	}
	return vec4<f32>(c.rgb, out_alpha);
}
`

// SDFTextWGSL is the unlit depth-tested GPU SDF/MSDF/MTSDF world-text shader module.
const SDFTextWGSL = CameraWGSL + linearToSRGBWGSL + billboardCommonWGSL + sdfTextVertexWGSL + sdfTextUnlitFragmentWGSL

// SDFTextLitWGSL is the lit variant of [SDFTextWGSL] reading a scene [LightRig] at @group(2) @binding(0).
var SDFTextLitWGSL = CameraWGSL + LightWGSLForGroup(2) + billboardCommonWGSL + sdfTextVertexWGSL + sdfTextLitFragmentWGSL

// SDFTextPipelineOptions configures [NewSDFTextPipeline].
type SDFTextPipelineOptions struct {
	Label        string
	ColorFormat  gpu.TextureFormat
	DepthFormat  gpu.TextureFormat
	DepthCompare gpu.CompareFunc
	// NoDepthTest opts out of depth testing; zero value keeps depth testing enabled.
	NoDepthTest  bool
	AlphaMode    BillboardAlphaMode
	Shaded       bool
	DoubleSided  bool
	LinearOutput bool
	SampleCount  int
	Retained     bool
}

// NewSDFTextPipeline compiles [SDFTextWGSL] (or [SDFTextLitWGSL] when opts.Shaded is true)
// and builds a render pipeline for [GPUSDFTextBatch] and [GPUSDFTextAtlas].
func NewSDFTextPipeline(cx *core.Scope, dev *gpu.Device, camLayout, atlasLayout, lightLayout *gpu.BindGroupLayout, opts SDFTextPipelineOptions) (*gpu.Pipeline, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if camLayout == nil || !camLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid camera bind group layout"}
	}
	if atlasLayout == nil || !atlasLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid SDF atlas bind group layout"}
	}
	if opts.AlphaMode > BillboardHash {
		return nil, fmt.Errorf("%w: invalid alpha mode %d", ErrInvalidLabel3D, opts.AlphaMode)
	}
	layouts := []*gpu.BindGroupLayout{camLayout, atlasLayout}
	src := SDFTextWGSL
	if opts.Shaded {
		if lightLayout == nil || !lightLayout.Valid() {
			return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: shaded SDF text pipeline requires a valid light bind group layout"}
		}
		layouts = append(layouts, lightLayout)
		src = SDFTextLitWGSL
	}
	mod, err := compileCachedWGSL(src)
	if err != nil {
		return nil, err
	}
	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
	}
	fragEntry := "fs_main"
	if opts.LinearOutput || colorFmt.IsSRGB() {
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
		label = "render3d.sdftext." + opts.AlphaMode.String()
		if opts.Shaded {
			label += ".lit"
		}
	}
	desc := gpu.PipelineDesc{
		Label:         label,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: fragEntry},
		Layouts:       layouts,
		VertexBuffers: []gpu.VertexBufferLayout{BillboardQuadVertexLayout(), SDFGlyphInstanceVertexLayout()},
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
			depthCmp = gpu.CompareLess
		}
		desc.DepthStencil = &gpu.DepthStencilState{
			Format:       opts.DepthFormat,
			DepthWrite:   depthWrite,
			DepthCompare: depthCmp,
		}
	}
	return dev.CreatePipeline(cx, desc)
}

// GPUSDFTextBatchOptions configures [NewGPUSDFTextBatch].
type GPUSDFTextBatchOptions struct {
	Label    string
	Capacity int
	Retained bool
}

// GPUSDFTextBatch owns a shared unit quad and a growable GPU per-glyph instance buffer
// for depth-tested world-space SDF text drawing with zero steady-state allocations.
type GPUSDFTextBatch struct {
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
}

// NewGPUSDFTextBatch creates a growable GPU SDF text batch on dev.
func NewGPUSDFTextBatch(cx *core.Scope, dev *gpu.Device, opts GPUSDFTextBatchOptions) (*GPUSDFTextBatch, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	capWant := opts.Capacity
	if capWant <= 0 {
		capWant = 256
	}
	label := opts.Label
	if label == "" {
		label = "render3d.sdftext.batch"
	}
	quadVB, quadIB, err := makeUnitQuadBuffers(cx, dev, label, opts.Retained)
	if err != nil {
		return nil, err
	}
	instBuf, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + " glyphs",
		Size:     uint64(capWant) * SDFGlyphInstanceStride,
		Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
		Retained: opts.Retained,
	})
	if err != nil {
		_ = quadVB.Close()
		_ = quadIB.Close()
		return nil, err
	}
	return &GPUSDFTextBatch{
		cx:       cx,
		dev:      dev,
		quadVB:   quadVB,
		quadIB:   quadIB,
		instBuf:  instBuf,
		capacity: capWant,
		label:    label,
		retained: opts.Retained,
		scratch:  make([]byte, 0, capWant*SDFGlyphInstanceStride),
	}, nil
}

// StageQuads packs quads with opts into b's reusable scratch buffer with zero steady-state
// allocations and returns the packed GPU bytes and instance count.
func (b *GPUSDFTextBatch) StageQuads(quads []text.WorldQuad, opts SDFTextUploadOptions) ([]byte, int) {
	if b == nil {
		return nil, 0
	}
	var n int
	b.scratch, n = AppendSDFGlyphData(b.scratch[:0], quads, opts)
	return b.scratch, n
}

// UploadQuads packs quads with opts and uploads them to the GPU glyph instance buffer.
// Steady-state calls allocate nothing beyond the byte copy queued by gpu.Device.WriteBuffer.
func (b *GPUSDFTextBatch) UploadQuads(quads []text.WorldQuad, opts SDFTextUploadOptions) error {
	if !b.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: SDF text batch is not valid"}
	}
	data, n := b.StageQuads(quads, opts)
	if n > b.capacity {
		newCap := b.capacity * 2
		if newCap < n {
			newCap = n
		}
		next, err := b.dev.CreateBuffer(b.cx, gpu.BufferDesc{
			Label:    b.label + " glyphs",
			Size:     uint64(newCap) * SDFGlyphInstanceStride,
			Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
			Retained: b.retained,
		})
		if err != nil {
			return err
		}
		_ = b.instBuf.Close()
		b.instBuf = next
		b.capacity = newCap
	}
	if n > 0 {
		b.dev.WriteBuffer(b.instBuf, 0, data)
	}
	b.count = uint32(n)
	return nil
}

// Draw binds the shared unit quad and glyph instance buffer and draws all uploaded glyphs in one call.
func (b *GPUSDFTextBatch) Draw(pass *gpu.RenderPass) {
	if !b.Valid() || pass == nil || b.count == 0 {
		return
	}
	pass.SetVertexBuffer(0, b.quadVB, 0)
	pass.SetVertexBuffer(1, b.instBuf, 0)
	pass.SetIndexBuffer(b.quadIB, gpu.IndexUint16, 0)
	pass.DrawIndexedInstanced(6, b.count, 0, 0, 0)
}

// Count returns the number of uploaded glyph instances.
func (b *GPUSDFTextBatch) Count() uint32 {
	if b == nil {
		return 0
	}
	return b.count
}

// Valid reports whether all GPU buffers are live.
func (b *GPUSDFTextBatch) Valid() bool {
	return b != nil && b.quadVB.Valid() && b.quadIB.Valid() && b.instBuf.Valid()
}

// Close releases all GPU buffers owned by b.
func (b *GPUSDFTextBatch) Close() error {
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

package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidLensflare is wrapped by errors returned for malformed [Lensflare],
// [LensflareElement], [LensflarePassOptions], or invalid lens flare pass operations.
var ErrInvalidLensflare = errors.New("render3d: invalid lensflare")

// LensflareElementShape selects a built-in procedural optical sprite texture used
// when [LensflareElement.Texture] is nil.
type LensflareElementShape uint8

const (
	// LensflareShapeGlow is a soft radial core and corona glow.
	LensflareShapeGlow LensflareElementShape = iota
	// LensflareShapeRing is a thin luminous optical halo ring.
	LensflareShapeRing
	// LensflareShapeHex is a soft-edged 6-blade hexagonal aperture bokeh ghost.
	LensflareShapeHex
	// LensflareShapeStarburst is a central core with 6 symmetric diffraction spikes.
	LensflareShapeStarburst
)

const lensflareShapeCount = 4

// Valid reports whether s is a recognized built-in procedural lens flare shape.
func (s LensflareElementShape) Valid() bool {
	return s < lensflareShapeCount
}

// String returns a lowercase name for s ("glow", "ring", "hex", "starburst", or "unknown").
func (s LensflareElementShape) String() string {
	switch s {
	case LensflareShapeGlow:
		return "glow"
	case LensflareShapeRing:
		return "ring"
	case LensflareShapeHex:
		return "hex"
	case LensflareShapeStarburst:
		return "starburst"
	default:
		return "unknown"
	}
}

const (
	// DefaultLensflareApertureRadius is the default screen-space radius in pixels
	// used for 13-tap depth-buffer occlusion sampling around the light source.
	DefaultLensflareApertureRadius float32 = 10
	// DefaultLensflareEdgeFade is the default NDC border margin over which flares
	// fade smoothly to zero as they approach the viewport edge.
	DefaultLensflareEdgeFade float32 = 0.15
	// DefaultLensflareElementSize is the default screen-space element diameter in pixels.
	DefaultLensflareElementSize float32 = 128

	// LensflareUniformSize is the byte size of the LensflareUniform block in [LensflareWGSL]
	// (five vec4<f32> = 80 bytes).
	LensflareUniformSize = 80

	lensflareProceduralTexSize  = 128
	defaultLensflareParamCap    = 128
	defaultLensflareViewportW   = 1280
	defaultLensflareViewportH   = 720
	lensflareDepthCacheCap      = 8
	lensflareTexCacheCap        = 32
	maxLensflareUnframedRetired = 256
)

// LensflareElement describes one additive optical sprite drawn along the
// light-to-screen-center axis by [LensflarePass].
type LensflareElement struct {
	// Texture is an optional custom GPU texture for this element. When nil,
	// [LensflarePass] uses the lazily uploaded procedural preset selected by Shape.
	Texture *GPUTexture
	// Shape selects the built-in procedural preset texture used when Texture is nil
	// (defaults to [LensflareShapeGlow]).
	Shape LensflareElementShape
	// Size is the element's screen-space diameter in pixels (defaults to
	// [DefaultLensflareElementSize] when <= 0).
	Size float32
	// Distance places the element along the light-to-screen-center axis in NDC:
	// 0 = at the light source, 1 = viewport center, 2 = mirrored across the center,
	// and < 0 = beyond the light away from the center. Element NDC position is
	// lightNDC * (1 - Distance).
	Distance float32
	// Color is the element's linear RGB tint. A zero Color defaults to white (1, 1, 1).
	Color math3d.Vec3
	// Rotation rotates the element quad counter-clockwise in radians.
	Rotation float32
	// RotateToCenter adds the angle from the light source toward screen center onto
	// Rotation so directional streaks or anisotropic sprites align along the flare axis.
	RotateToCenter bool
}

// Validate checks that e has finite numeric fields, non-negative Color channels,
// and a valid Shape when Texture is nil. Errors wrap [ErrInvalidLensflare].
func (e LensflareElement) Validate() error {
	if e.Texture == nil && !e.Shape.Valid() {
		return fmt.Errorf("%w: unknown element shape %d", ErrInvalidLensflare, e.Shape)
	}
	if !finite(e.Size) {
		return fmt.Errorf("%w: element Size %v must be finite", ErrInvalidLensflare, e.Size)
	}
	if !finite(e.Distance) {
		return fmt.Errorf("%w: element Distance %v must be finite", ErrInvalidLensflare, e.Distance)
	}
	if !finite3(e.Color) || e.Color.X < 0 || e.Color.Y < 0 || e.Color.Z < 0 {
		return fmt.Errorf("%w: element Color %v must be finite and non-negative", ErrInvalidLensflare, e.Color)
	}
	if !finite(e.Rotation) {
		return fmt.Errorf("%w: element Rotation %v must be finite", ErrInvalidLensflare, e.Rotation)
	}
	return nil
}

// Lensflare defines a 3D world-space point light or infinitely distant directional
// sun lens flare rendered with multi-tap depth-buffer occlusion and additive optical
// ghost elements by [LensflarePass].
type Lensflare struct {
	// Position is the world-space light source position (used when Directional is false).
	Position math3d.Vec3
	// Direction is the world-space vector from the scene toward an infinitely distant
	// light such as the sun (used when Directional is true; need not be unit length).
	// To attach a flare to a [DirectionalLight] whose Direction is the ray travel
	// direction, pass light.Direction.Neg().
	Direction math3d.Vec3
	// Directional switches between a finite world-space point light (false) and an
	// infinitely distant directional light (true).
	Directional bool
	// Color is an optional overall linear RGB tint multiplied into each element's Color.
	// A zero Color defaults to white (1, 1, 1).
	Color math3d.Vec3
	// Intensity scales the flare's overall radiance. Values <= 0 hide the flare.
	// [NewPointLensflare] and [NewSunLensflare] initialize Intensity to 1.
	Intensity float32
	// ApertureRadius is the screen-space radius in pixels used for 13-tap depth
	// occlusion sampling around the projected light source. Zero defaults to
	// [DefaultLensflareApertureRadius]; negative values collapse sampling to a single
	// center tap.
	ApertureRadius float32
	// DepthBias overrides the [0, 1] NDC depth comparison tolerance. Zero selects an
	// automatic bias matched to forward-Z or reversed-Z and point vs directional flares.
	DepthBias float32
	// EdgeFade sets the NDC border margin in [0, 1] over which the flare fades smoothly
	// to zero as it approaches the viewport edge. Zero defaults to [DefaultLensflareEdgeFade];
	// negative values disable the smooth margin (clipping at the viewport border).
	EdgeFade float32
	// Elements is the ordered list of optical sprites drawn along the light-to-center axis.
	Elements []LensflareElement
}

// Validate checks that f has finite vectors and parameters, a non-zero Direction when
// Directional is true, non-negative colors, and valid Elements. Errors wrap [ErrInvalidLensflare].
func (f Lensflare) Validate() error {
	if f.Directional {
		lenSq := f.Direction.LenSq()
		if !finite3(f.Direction) || !finite(lenSq) || lenSq <= 1e-12 {
			return fmt.Errorf("%w: directional flare Direction %v must be finite and non-zero", ErrInvalidLensflare, f.Direction)
		}
	} else {
		if !finite3(f.Position) {
			return fmt.Errorf("%w: point flare Position %v must be finite", ErrInvalidLensflare, f.Position)
		}
	}
	if !finite3(f.Color) || f.Color.X < 0 || f.Color.Y < 0 || f.Color.Z < 0 {
		return fmt.Errorf("%w: flare Color %v must be finite and non-negative", ErrInvalidLensflare, f.Color)
	}
	if !finite(f.Intensity) {
		return fmt.Errorf("%w: flare Intensity %v must be finite", ErrInvalidLensflare, f.Intensity)
	}
	if !finite(f.ApertureRadius) {
		return fmt.Errorf("%w: flare ApertureRadius %v must be finite", ErrInvalidLensflare, f.ApertureRadius)
	}
	if !finite(f.DepthBias) || f.DepthBias < 0 {
		return fmt.Errorf("%w: flare DepthBias %v must be finite and non-negative", ErrInvalidLensflare, f.DepthBias)
	}
	if !finite(f.EdgeFade) {
		return fmt.Errorf("%w: flare EdgeFade %v must be finite", ErrInvalidLensflare, f.EdgeFade)
	}
	for i, elem := range f.Elements {
		if err := elem.Validate(); err != nil {
			return fmt.Errorf("%w: element[%d]: %v", ErrInvalidLensflare, i, err)
		}
	}
	return nil
}

// DefaultLensflareElements returns a balanced optical preset containing a central glow,
// diffraction starburst, and chromatic ring/hex ghosts distributed along the flare axis.
func DefaultLensflareElements() []LensflareElement {
	return []LensflareElement{
		{Shape: LensflareShapeGlow, Size: 220, Distance: 0.0, Color: math3d.Vec3{X: 1.0, Y: 0.97, Z: 0.92}},
		{Shape: LensflareShapeStarburst, Size: 180, Distance: 0.0, Color: math3d.Vec3{X: 1.0, Y: 0.95, Z: 0.86}},
		{Shape: LensflareShapeRing, Size: 96, Distance: 0.45, Color: math3d.Vec3{X: 1.0, Y: 0.82, Z: 0.58}},
		{Shape: LensflareShapeHex, Size: 64, Distance: 0.85, Color: math3d.Vec3{X: 0.55, Y: 0.88, Z: 1.0}},
		{Shape: LensflareShapeHex, Size: 112, Distance: 1.35, Color: math3d.Vec3{X: 0.42, Y: 0.72, Z: 1.0}},
		{Shape: LensflareShapeRing, Size: 148, Distance: 1.80, Color: math3d.Vec3{X: 0.85, Y: 0.52, Z: 1.0}},
	}
}

// NewPointLensflare constructs a world-space point-light [Lensflare] at pos with linear
// RGB tint color and Intensity 1. When no elements are provided, [DefaultLensflareElements]
// is used.
func NewPointLensflare(pos, color math3d.Vec3, elements ...LensflareElement) Lensflare {
	elems := elements
	if len(elems) == 0 {
		elems = DefaultLensflareElements()
	}
	return Lensflare{
		Position:       pos,
		Color:          color,
		Intensity:      1,
		ApertureRadius: DefaultLensflareApertureRadius,
		EdgeFade:       DefaultLensflareEdgeFade,
		Elements:       elems,
	}
}

// NewSunLensflare constructs an infinitely distant directional [Lensflare] toward dir
// (world-space vector from the scene toward the sun; pass light.Direction.Neg() for a
// [DirectionalLight]) with linear RGB tint color and Intensity 1. When no elements are
// provided, [DefaultLensflareElements] is used.
func NewSunLensflare(dir, color math3d.Vec3, elements ...LensflareElement) Lensflare {
	elems := elements
	if len(elems) == 0 {
		elems = DefaultLensflareElements()
	}
	return Lensflare{
		Direction:      dir,
		Directional:    true,
		Color:          color,
		Intensity:      1,
		ApertureRadius: DefaultLensflareApertureRadius,
		EdgeFade:       DefaultLensflareEdgeFade,
		Elements:       elems,
	}
}

// ProjectedLensflare holds the screen-space projection of a [Lensflare] source produced
// by [ProjectLensflare].
type ProjectedLensflare struct {
	// Visible reports whether the light source is in front of the camera and inside the
	// viewport depth and edge bounds.
	Visible bool
	// NDC is the projected light position in normalized device coordinates ([-1, 1], +Y up).
	NDC math3d.Vec2
	// UV is the projected light position in texture space ([0, 1], +Y down).
	UV math3d.Vec2
	// Screen is the projected light position in viewport pixels ([0, viewW] x [0, viewH], +Y down).
	Screen math3d.Vec2
	// Depth is the [0, 1] NDC depth of the source (1.0 for forward-Z directional flares,
	// 0.0 for reversed-Z directional flares).
	Depth float32
	// EdgeFade is the smooth viewport-border attenuation factor in [0, 1].
	EdgeFade float32
}

// LensflareElementNDC returns the NDC position of an element placed at distance along
// the light-to-screen-center axis: lightNDC * (1 - distance).
func LensflareElementNDC(lightNDC math3d.Vec2, distance float32) math3d.Vec2 {
	t := 1 - distance
	return math3d.Vec2{X: lightNDC.X * t, Y: lightNDC.Y * t}
}

// LensflareElementScreen returns the pixel-space center of an element at distance on a
// viewW x viewH viewport (+Y down).
func LensflareElementScreen(lightNDC math3d.Vec2, distance, viewW, viewH float32) math3d.Vec2 {
	ndc := LensflareElementNDC(lightNDC, distance)
	return math3d.Vec2{
		X: (ndc.X*0.5 + 0.5) * viewW,
		Y: (0.5 - ndc.Y*0.5) * viewH,
	}
}

// ProjectLensflare projects flare through viewProj onto a viewW x viewH viewport,
// computing NDC, UV, pixel coordinates, [0, 1] source depth, and smooth viewport-edge
// attenuation. Non-finite inputs, behind-camera sources (clip.W <= 0), out-of-range
// point depths, or out-of-viewport sources return Visible == false.
func ProjectLensflare(flare Lensflare, viewProj math3d.Mat4, viewW, viewH float32, reversedZ bool) ProjectedLensflare {
	if !finite(viewW) || !finite(viewH) || viewW <= 0 || viewH <= 0 {
		return ProjectedLensflare{}
	}
	for _, f := range viewProj {
		if !finite(f) {
			return ProjectedLensflare{}
		}
	}
	var clip math3d.Vec4
	if flare.Directional {
		if !finite3(flare.Direction) {
			return ProjectedLensflare{}
		}
		lenSq := flare.Direction.LenSq()
		if !finite(lenSq) || lenSq <= 1e-12 {
			return ProjectedLensflare{}
		}
		invLen := float32(1.0 / math.Sqrt(float64(lenSq)))
		d := flare.Direction.Scale(invLen)
		clip = viewProj.MulVec4(math3d.Vec4{X: d.X, Y: d.Y, Z: d.Z, W: 0})
	} else {
		if !finite3(flare.Position) {
			return ProjectedLensflare{}
		}
		clip = viewProj.MulVec4(math3d.Vec4{X: flare.Position.X, Y: flare.Position.Y, Z: flare.Position.Z, W: 1})
	}
	if !finite(clip.X) || !finite(clip.Y) || !finite(clip.Z) || !finite(clip.W) || clip.W <= 1e-6 {
		return ProjectedLensflare{}
	}
	invW := 1 / clip.W
	ndcX := clip.X * invW
	ndcY := clip.Y * invW
	if !finite(ndcX) || !finite(ndcY) {
		return ProjectedLensflare{}
	}

	var depth float32
	if flare.Directional {
		if reversedZ {
			depth = 0
		} else {
			depth = 1
		}
	} else {
		depth = clip.Z * invW
		if !finite(depth) || depth < 0 || depth > 1 {
			return ProjectedLensflare{}
		}
	}

	absX := float32(math.Abs(float64(ndcX)))
	absY := float32(math.Abs(float64(ndcY)))
	maxAbs := max(absX, absY)
	if maxAbs > 1 {
		return ProjectedLensflare{}
	}

	edgeFade := float32(1)
	margin := flare.EdgeFade
	if !finite(margin) {
		return ProjectedLensflare{}
	}
	if margin == 0 {
		margin = DefaultLensflareEdgeFade
	}
	if margin > 0 {
		if margin > 1 {
			margin = 1
		}
		start := 1 - margin
		if maxAbs > start {
			t := (1 - maxAbs) / margin
			if t <= 0 {
				return ProjectedLensflare{}
			}
			if t < 1 {
				edgeFade = t * t * (3 - 2*t)
			}
		}
	}

	uvX := ndcX*0.5 + 0.5
	uvY := 0.5 - ndcY*0.5
	return ProjectedLensflare{
		Visible:  true,
		NDC:      math3d.Vec2{X: ndcX, Y: ndcY},
		UV:       math3d.Vec2{X: uvX, Y: uvY},
		Screen:   math3d.Vec2{X: uvX * viewW, Y: uvY * viewH},
		Depth:    depth,
		EdgeFade: edgeFade,
	}
}

// LensflareTextureImage generates a deterministic linear RGBA8 procedural optical sprite
// image of size x size pixels for shape. Pixels reach zero intensity at the image border
// so additive quads never show hard square edges. Returns an error wrapping
// [ErrInvalidLensflare] for an unknown shape or non-positive size.
func LensflareTextureImage(shape LensflareElementShape, size int) (*image.NRGBA, error) {
	if !shape.Valid() {
		return nil, fmt.Errorf("%w: unknown element shape %d", ErrInvalidLensflare, shape)
	}
	if size <= 0 || size > 4096 {
		return nil, fmt.Errorf("%w: procedural texture size %d must be in [1, 4096]", ErrInvalidLensflare, size)
	}
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	invHalf := 2.0 / float64(size)
	rMax := 1.0
	if size >= 4 {
		rMax = 1.0 - invHalf
	}
	for py := range size {
		ny := (float64(py)+0.5)*invHalf - 1.0
		rowOff := py * img.Stride
		for px := range size {
			var v float64
			if size < 3 || (px > 0 && px < size-1 && py > 0 && py < size-1) {
				nx := (float64(px)+0.5)*invHalf - 1.0
				r := math.Hypot(nx, ny)
				if r < rMax {
					edgeMask := lfSmoothstep64(rMax, rMax*0.88, r)
					switch shape {
					case LensflareShapeGlow:
						t := 1.0 - r/rMax
						core := t * t * t * t
						halo := math.Pow(t, 1.8) * 0.35
						v = min(1.0, (core+halo)*edgeMask)
					case LensflareShapeRing:
						rn := r / rMax
						dr := (rn - 0.72) / 0.095
						ring := math.Exp(-dr * dr)
						inner := (1.0 - rn*rn) * 0.08 * lfSmoothstep64(0.75, 0.40, rn)
						v = min(1.0, (ring+inner)*edgeMask)
					case LensflareShapeHex:
						ax := math.Abs(nx) / rMax
						ay := math.Abs(ny) / rMax
						hexDist := max(ax*0.86602540378+ay*0.5, ay)
						fill := lfSmoothstep64(0.84, 0.72, hexDist)
						rim := math.Exp(-math.Pow((hexDist-0.72)/0.075, 2)) * 0.35
						body := (0.48 + 0.25*lfSmoothstep64(0.76, 0.0, hexDist)) * fill
						v = min(1.0, (body+rim)*edgeMask)
					case LensflareShapeStarburst:
						t := 1.0 - r/rMax
						core := math.Pow(t, 5.0)
						ang := math.Atan2(ny, nx)
						// 6 sharp diffraction rays (3 crossing axes at 0, 60, 120 degrees).
						spikeWave := math.Abs(math.Sin(3.0 * ang))
						spike := math.Pow(max(0.0, 1.0-spikeWave), 14.0) * math.Pow(t, 1.6) * 0.9
						// Subtle secondary 6-ray shimmer rotated by 30 degrees.
						spike2Wave := math.Abs(math.Cos(3.0 * ang))
						spike2 := math.Pow(max(0.0, 1.0-spike2Wave), 18.0) * math.Pow(t, 2.2) * 0.32
						v = min(1.0, (core+spike+spike2)*edgeMask)
					}
				}
			}
			u8 := uint8(math.Round(lfClamp64(v, 0, 1) * 255.0))
			off := rowOff + px*4
			img.Pix[off+0] = u8
			img.Pix[off+1] = u8
			img.Pix[off+2] = u8
			img.Pix[off+3] = 255
		}
	}
	return img, nil
}

func lfSmoothstep64(edge0, edge1, x float64) float64 {
	if edge0 == edge1 {
		if x < edge0 {
			return 0
		}
		return 1
	}
	t := lfClamp64((x-edge0)/(edge1-edge0), 0, 1)
	return t * t * (3 - 2*t)
}

func lfClamp64(x, lo, hi float64) float64 {
	if x < lo {
		return lo
	}
	if x > hi {
		return hi
	}
	return x
}

// LensflareWGSL is the portable WGSL shader module compiled by [NewLensflarePass].
//
// It renders bufferless screen-space quads via @builtin(vertex_index) (Draw(6, 0)),
// samples the scene depth buffer across a symmetric 13-tap disk aperture around the
// projected light source with textureSampleLevel(..., 0) to compute smooth [0, 1]
// occlusion visibility (supporting both forward-Z and reversed-Z as well as no-depth
// mode), and outputs additive linear radiance modulated by the element texture.
//
// Bind groups:
//   - @group(0) @binding(0): dynamic-offset uniform LensflareUniform ([LensflareUniformSize] bytes)
//   - @group(1) @binding(0): texture_depth_2d scene depth texture (or 1x1 dummy when absent)
//   - @group(1) @binding(1): nearest-clamp sampler for depth sampling
//   - @group(2) @binding(0): texture_2d<f32> element optical sprite texture
//   - @group(2) @binding(1): linear-clamp sampler for element texture
const LensflareWGSL = `struct LensflareUniform {
	// xy = element center in NDC, zw = element half-size in NDC (size_px / viewport_wh)
	elem_rect: vec4<f32>,
	// xy = projected light UV [0, 1], z = source NDC depth [0, 1], w = depth comparison bias
	source_info: vec4<f32>,
	// xy = aperture radius in UV space, z = reversed_z (0 or 1), w = has_depth (0 or 1)
	occ_params: vec4<f32>,
	// rgb = linear tint * intensity * edge_fade, w = rotation radians
	color_rot: vec4<f32>,
	// xy = half-texel UV clamp inset for depth sampling, z = unused, w = unused
	extra: vec4<f32>,
}

@group(0) @binding(0) var<uniform> lf: LensflareUniform;

@group(1) @binding(0) var lf_depth_tex: texture_depth_2d;
@group(1) @binding(1) var lf_depth_samp: sampler;

@group(2) @binding(0) var lf_elem_tex: texture_2d<f32>;
@group(2) @binding(1) var lf_elem_samp: sampler;

struct LensflareVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_main(@builtin(vertex_index) vid: u32) -> LensflareVertexOut {
	var lx = -1.0;
	var ly = -1.0;
	if (vid == 1u || vid == 2u || vid == 4u) {
		lx = 1.0;
	}
	if (vid == 2u || vid == 4u || vid == 5u) {
		ly = 1.0;
	}
	let rot = lf.color_rot.w;
	let c = cos(rot);
	let s = sin(rot);
	let rx = lx * c - ly * s;
	let ry = lx * s + ly * c;
	let ndc = lf.elem_rect.xy + vec2<f32>(rx * lf.elem_rect.z, ry * lf.elem_rect.w);

	var out: LensflareVertexOut;
	out.clip = vec4<f32>(ndc, 0.5, 1.0);
	out.uv = vec2<f32>(lx * 0.5 + 0.5, 0.5 - ly * 0.5);
	return out;
}

fn lf_tap_visible(uv: vec2<f32>, src_depth: f32, bias: f32, is_rev: bool) -> f32 {
	let inset = lf.extra.xy;
	let suv = clamp(uv, inset, vec2<f32>(1.0, 1.0) - inset);
	let d = textureSampleLevel(lf_depth_tex, lf_depth_samp, suv, 0);
	if (is_rev) {
		return select(0.0, 1.0, d <= src_depth + bias);
	}
	return select(0.0, 1.0, d >= src_depth - bias);
}

fn lf_occlusion_visibility() -> f32 {
	if (lf.occ_params.w < 0.5) {
		return 1.0;
	}
	let center = lf.source_info.xy;
	let src_depth = lf.source_info.z;
	let bias = lf.source_info.w;
	let is_rev = lf.occ_params.z > 0.5;
	let rad = lf.occ_params.xy;

	if (rad.x <= 1e-7 && rad.y <= 1e-7) {
		return lf_tap_visible(center, src_depth, bias, is_rev);
	}

	// Symmetric 13-tap disk aperture: center + 4 inner ring (r=0.5) + 8 outer ring (r=1.0).
	var vis = lf_tap_visible(center, src_depth, bias, is_rev);

	let d_in = rad * 0.35355339;
	vis = vis + lf_tap_visible(center + vec2<f32>( d_in.x,  d_in.y), src_depth, bias, is_rev);
	vis = vis + lf_tap_visible(center + vec2<f32>(-d_in.x,  d_in.y), src_depth, bias, is_rev);
	vis = vis + lf_tap_visible(center + vec2<f32>(-d_in.x, -d_in.y), src_depth, bias, is_rev);
	vis = vis + lf_tap_visible(center + vec2<f32>( d_in.x, -d_in.y), src_depth, bias, is_rev);

	vis = vis + lf_tap_visible(center + vec2<f32>( rad.x, 0.0), src_depth, bias, is_rev);
	vis = vis + lf_tap_visible(center + vec2<f32>(-rad.x, 0.0), src_depth, bias, is_rev);
	vis = vis + lf_tap_visible(center + vec2<f32>(0.0,  rad.y), src_depth, bias, is_rev);
	vis = vis + lf_tap_visible(center + vec2<f32>(0.0, -rad.y), src_depth, bias, is_rev);

	let d_out = rad * 0.70710678;
	vis = vis + lf_tap_visible(center + vec2<f32>( d_out.x,  d_out.y), src_depth, bias, is_rev);
	vis = vis + lf_tap_visible(center + vec2<f32>(-d_out.x,  d_out.y), src_depth, bias, is_rev);
	vis = vis + lf_tap_visible(center + vec2<f32>(-d_out.x, -d_out.y), src_depth, bias, is_rev);
	vis = vis + lf_tap_visible(center + vec2<f32>( d_out.x, -d_out.y), src_depth, bias, is_rev);

	return vis * (1.0 / 13.0);
}

@fragment
fn fs_main(in: LensflareVertexOut) -> @location(0) vec4<f32> {
	let vis = lf_occlusion_visibility();
	if (vis <= 0.0) {
		return vec4<f32>(0.0, 0.0, 0.0, 0.0);
	}
	let sample_col = textureSampleLevel(lf_elem_tex, lf_elem_samp, in.uv, 0.0);
	let rgb = sample_col.rgb * sample_col.a * lf.color_rot.rgb * vis;
	return vec4<f32>(rgb, 0.0);
}
`

// LensflarePassOptions configures [NewLensflarePass].
type LensflarePassOptions struct {
	// Label names GPU resources in capture tools.
	Label string
	// ColorFormat is the destination color attachment format. Zero defaults to
	// dev.SurfaceFormat() (or [gpu.FormatRGBA8Unorm]).
	ColorFormat gpu.TextureFormat
	// DepthFormat optionally sets the render pass's depth attachment format when Draw
	// is called inside a pass that carries a separate depth attachment (never the same
	// texture passed as sceneDepth). Zero configures a color-only pass (recommended).
	DepthFormat gpu.TextureFormat
	// SampleCount sets the MSAA sample count of the destination pass (0 or 1 = single-sampled, or 4).
	SampleCount int
	// ReversedZ configures reversed-Z depth comparisons ([1, 0] depth buffer, clear depth 0.0).
	ReversedZ bool
	// ViewportWidth and ViewportHeight set the pixel viewport dimensions used to size
	// flare elements and depth-aperture taps when calling Draw directly. Zero defaults
	// to dev.SurfaceSize() (or 1280x720). Encode automatically reads dstColor's dimensions.
	ViewportWidth  float32
	ViewportHeight float32
	// Retained opts the pass's GPU resources into automatic recreation after device loss.
	Retained bool
}

type lensflarePipeKey struct {
	colorFormat gpu.TextureFormat
	depthFormat gpu.TextureFormat
	sampleCount int
}

type lensflareScopedBG struct {
	tex   *gpu.Texture
	epoch uint32
	scope *core.Scope
	group *gpu.BindGroup
}

type lensflareRetiredBG struct {
	group *gpu.BindGroup
	scope *core.Scope
}

type lensflareRetiredParam struct {
	buf   *gpu.Buffer
	group *gpu.BindGroup
	scope *core.Scope
}

// LensflarePass renders 3D world-space [Lensflare] effects with multi-tap scene
// depth-buffer occlusion and additive optical ghost sprites across hardware and
// software GPU backends without requiring hardware occlusion queries.
//
// Call [LensflarePass.BeginFrame] once per submitted frame when drawing many flare
// elements or resizing targets so dynamic uniform slots reset cleanly and retired
// growth/cache resources are released after submission.
type LensflarePass struct {
	cx        *core.Scope
	baseScope *core.Scope
	dev       *gpu.Device

	label       string
	colorFormat gpu.TextureFormat
	depthFormat gpu.TextureFormat
	sampleCount int
	reversedZ   bool
	viewportW   float32
	viewportH   float32
	retained    bool
	closed      bool

	shaderMod   *gpu.ShaderModule
	paramLayout *gpu.BindGroupLayout
	depthLayout *gpu.BindGroupLayout
	elemLayout  *gpu.BindGroupLayout
	pipelines   map[lensflarePipeKey]*gpu.Pipeline

	paramScope *core.Scope
	paramBuf   *gpu.Buffer
	paramGroup *gpu.BindGroup
	paramAlign uint64
	paramCap   int
	paramNext  int

	depthSamp  *gpu.Sampler
	elemSamp   *gpu.Sampler
	dummyDepth *gpu.Texture

	// Lazily generated procedural preset textures and their bind groups.
	procScope [lensflareShapeCount]*core.Scope
	procTex   [lensflareShapeCount]*GPUTexture
	procGroup [lensflareShapeCount]*gpu.BindGroup

	// Bounded caches for scene depth bind groups and custom element texture bind groups.
	// Each entry owns a child scope so replacing or evicting a texture never accumulates
	// cleanups on p.cx (nsgo-dev/nsgo#2339).
	depthCache []lensflareScopedBG
	texCache   []lensflareScopedBG

	frameStarted  bool
	drawnSinceBF  bool
	retiredParams []lensflareRetiredParam
	retiredBGs    []lensflareRetiredBG
	retiredBytes  uint64

	paramTrackID   uint64
	dummyTrackID   uint64
	retiredTrackID uint64

	uniformScratch [LensflareUniformSize]byte
}

// NewLensflarePass creates a scope-owned [LensflarePass] on dev.
func NewLensflarePass(cx *core.Scope, dev *gpu.Device, opts LensflarePassOptions) (*LensflarePass, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidLensflare)
	}
	if opts.ColorFormat != gpu.FormatUndefined && opts.ColorFormat.IsDepthStencil() {
		return nil, fmt.Errorf("%w: color format %s must not be depth/stencil", ErrInvalidLensflare, opts.ColorFormat)
	}
	if opts.DepthFormat != gpu.FormatUndefined && !opts.DepthFormat.IsDepthStencil() {
		return nil, fmt.Errorf("%w: depth format %s must be a depth/stencil format", ErrInvalidLensflare, opts.DepthFormat)
	}
	if opts.SampleCount < 0 || (opts.SampleCount > 1 && opts.SampleCount != 4) {
		return nil, fmt.Errorf("%w: sample count %d must be 0, 1, or 4", ErrInvalidLensflare, opts.SampleCount)
	}
	if !finite(opts.ViewportWidth) || opts.ViewportWidth < 0 {
		return nil, fmt.Errorf("%w: viewport width %v must be finite and non-negative", ErrInvalidLensflare, opts.ViewportWidth)
	}
	if !finite(opts.ViewportHeight) || opts.ViewportHeight < 0 {
		return nil, fmt.Errorf("%w: viewport height %v must be finite and non-negative", ErrInvalidLensflare, opts.ViewportHeight)
	}

	label := opts.Label
	if label == "" {
		label = "render3d.lensflare"
	}
	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
		if colorFmt == gpu.FormatUndefined {
			colorFmt = gpu.FormatRGBA8Unorm
		}
	}
	sampleCount := opts.SampleCount
	if sampleCount < 1 {
		sampleCount = 1
	}
	vpW, vpH := opts.ViewportWidth, opts.ViewportHeight
	if vpW == 0 || vpH == 0 {
		sw, sh := dev.SurfaceSize()
		if vpW == 0 {
			if sw > 0 {
				vpW = float32(sw)
			} else {
				vpW = defaultLensflareViewportW
			}
		}
		if vpH == 0 {
			if sh > 0 {
				vpH = float32(sh)
			} else {
				vpH = defaultLensflareViewportH
			}
		}
	}

	paramAlign := uint64(dev.Limits().MinUniformBufferAlignment)
	if paramAlign < 256 {
		paramAlign = 256
	}
	paramAlign = ((LensflareUniformSize + paramAlign - 1) / paramAlign) * paramAlign

	mod, err := compileCachedWGSL(LensflareWGSL)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile lensflare shader: %w", err)
	}

	baseScope := childScope(cx)
	paramScope := childScope(baseScope)

	p := &LensflarePass{
		cx:          cx,
		baseScope:   baseScope,
		dev:         dev,
		label:       label,
		colorFormat: colorFmt,
		depthFormat: opts.DepthFormat,
		sampleCount: sampleCount,
		reversedZ:   opts.ReversedZ,
		viewportW:   vpW,
		viewportH:   vpH,
		retained:    opts.Retained,
		shaderMod:   mod,
		pipelines:   make(map[lensflarePipeKey]*gpu.Pipeline, 2),
		paramScope:  paramScope,
		paramAlign:  paramAlign,
		paramCap:    defaultLensflareParamCap,
	}

	if p.paramLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
		Label: label + ".param_layout",
		Entries: []gpu.BindGroupLayoutEntry{{
			Binding:          0,
			Visibility:       gpu.StageVertex | gpu.StageFragment,
			Type:             gpu.BindingUniform,
			HasDynamicOffset: true,
		}},
	}); err != nil {
		_ = p.Close()
		return nil, err
	}
	if p.depthLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
		Label: label + ".depth_layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	}); err != nil {
		_ = p.Close()
		return nil, err
	}
	if p.elemLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
		Label: label + ".elem_layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	}); err != nil {
		_ = p.Close()
		return nil, err
	}

	paramBytes := uint64(p.paramCap) * p.paramAlign
	if p.paramBuf, err = dev.CreateBuffer(paramScope, gpu.BufferDesc{
		Label:    label + ".params",
		Size:     paramBytes,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}
	p.paramTrackID = trackGPUResource(baseScope, GPUResource{
		Label: label + ".params",
		Kind:  GPUResourceBuffer,
		Bytes: paramBytes,
		Owner: "lensflare",
	})

	if p.paramGroup, err = dev.CreateBindGroupDesc(paramScope, gpu.BindGroupDesc{
		Label:  label + ".params",
		Layout: p.paramLayout,
		Entries: []gpu.BindGroupEntry{{
			Binding: 0,
			Buffer:  p.paramBuf,
			Size:    LensflareUniformSize,
		}},
	}); err != nil {
		_ = p.Close()
		return nil, err
	}

	if p.depthSamp, err = dev.CreateSampler(baseScope, gpu.SamplerDesc{
		Label:        label + ".depth_samp",
		MinFilter:    gpu.FilterNearest,
		MagFilter:    gpu.FilterNearest,
		MipmapFilter: gpu.FilterNearest,
		AddressU:     gpu.AddressClampToEdge,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
		Retained:     opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}
	if p.elemSamp, err = dev.CreateSampler(baseScope, gpu.SamplerDesc{
		Label:        label + ".elem_samp",
		MinFilter:    gpu.FilterLinear,
		MagFilter:    gpu.FilterLinear,
		MipmapFilter: gpu.FilterNearest,
		AddressU:     gpu.AddressClampToEdge,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
		Retained:     opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}

	if p.dummyDepth, err = dev.CreateTexture(baseScope, gpu.TextureDesc{
		Label:    label + ".dummy_depth",
		Width:    1,
		Height:   1,
		Format:   gpu.FormatDepth32Float,
		Usage:    gpu.TextureRenderAttachment | gpu.TextureSampled,
		Retained: opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}
	p.dummyTrackID = trackGPUResource(baseScope, GPUResource{
		Label:  label + ".dummy_depth",
		Kind:   GPUResourceTexture,
		Bytes:  gpu.FormatDepth32Float.ByteSize(1, 1),
		Format: gpu.FormatDepth32Float.String(),
		Owner:  "lensflare",
	})

	// Warm the default pipeline so invalid format/sample combinations fail eagerly.
	if _, err := p.pipelineFor(lensflarePipeKey{
		colorFormat: colorFmt,
		depthFormat: opts.DepthFormat,
		sampleCount: sampleCount,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}
	if cx != nil {
		cx.Cleanup(func() { _ = p.Close() })
	}
	return p, nil
}

// Valid reports whether p holds live GPU resources and has not been closed.
func (p *LensflarePass) Valid() bool {
	return p != nil && !p.closed && p.dev != nil && !p.dev.IsLost() && p.paramBuf.Valid() && p.paramGroup.Valid() && p.dummyDepth.Valid()
}

// SetViewport updates the pixel viewport dimensions used by [LensflarePass.Draw] and
// [LensflarePass.DrawWithViewProj]. Non-finite or non-positive values are ignored.
func (p *LensflarePass) SetViewport(width, height float32) {
	if p == nil || !finite(width) || width <= 0 || !finite(height) || height <= 0 {
		return
	}
	p.viewportW = width
	p.viewportH = height
}

// SetReversedZ updates whether depth occlusion compares against a reversed-Z ([1, 0])
// depth buffer when using explicit matrices or cameras with custom projection matrices.
func (p *LensflarePass) SetReversedZ(reversedZ bool) {
	if p == nil {
		return
	}
	p.reversedZ = reversedZ
}

// BeginFrame marks the start of a new submitted frame: it resets the dynamic uniform
// slot cursor, releases any buffers or bind groups retired during the prior frame,
// and prunes cached bind groups for closed textures.
func (p *LensflarePass) BeginFrame() {
	if !p.Valid() {
		return
	}
	_ = p.flushRetired()
	p.pruneCache(&p.depthCache, false)
	p.pruneCache(&p.texCache, false)
	p.paramNext = 0
	p.drawnSinceBF = false
	p.frameStarted = true
}

func (p *LensflarePass) pruneCache(cache *[]lensflareScopedBG, deferRetire bool) {
	s := *cache
	out := s[:0]
	for _, e := range s {
		if e.tex != nil && e.tex.Valid() && e.tex.Epoch() == e.epoch && e.group != nil && e.group.Valid() {
			out = append(out, e)
		} else if deferRetire {
			p.retireScopedBG(e)
		} else {
			if e.group != nil {
				_ = e.group.Close()
			}
			disposeScope(e.scope)
		}
	}
	for i := len(out); i < len(s); i++ {
		s[i] = lensflareScopedBG{}
	}
	*cache = out
}

func (p *LensflarePass) retireParam(buf *gpu.Buffer, group *gpu.BindGroup, scope *core.Scope, bytes uint64) {
	p.retiredParams = append(p.retiredParams, lensflareRetiredParam{
		buf:   buf,
		group: group,
		scope: scope,
	})
	p.retiredBytes += bytes
	if p.retiredTrackID == 0 {
		p.retiredTrackID = trackGPUResource(nil, GPUResource{
			Label: p.label + ".retired",
			Kind:  GPUResourceBuffer,
			Bytes: p.retiredBytes,
			Owner: "lensflare",
		})
	} else {
		updateGPUResource(p.retiredTrackID, GPUResource{
			Label: p.label + ".retired",
			Kind:  GPUResourceBuffer,
			Bytes: p.retiredBytes,
			Owner: "lensflare",
		})
	}
}

func (p *LensflarePass) retireScopedBG(e lensflareScopedBG) {
	if e.group == nil && e.scope == nil {
		return
	}
	if !p.drawnSinceBF {
		if e.group != nil {
			_ = e.group.Close()
		}
		disposeScope(e.scope)
		return
	}
	p.retiredBGs = append(p.retiredBGs, lensflareRetiredBG{group: e.group, scope: e.scope})
	// When the caller never calls BeginFrame(), keep recent unframed bind groups alive
	// for in-flight encoders while draining older half past a generous bound.
	if !p.frameStarted && len(p.retiredBGs) > maxLensflareUnframedRetired {
		drain := len(p.retiredBGs) / 2
		for i := range drain {
			if p.retiredBGs[i].group != nil {
				_ = p.retiredBGs[i].group.Close()
			}
			disposeScope(p.retiredBGs[i].scope)
		}
		rem := copy(p.retiredBGs, p.retiredBGs[drain:])
		for i := rem; i < len(p.retiredBGs); i++ {
			p.retiredBGs[i] = lensflareRetiredBG{}
		}
		p.retiredBGs = p.retiredBGs[:rem]
	}
}

func (p *LensflarePass) flushRetired() error {
	var err error
	for i := range p.retiredBGs {
		if p.retiredBGs[i].group != nil {
			err = errors.Join(err, p.retiredBGs[i].group.Close())
		}
		disposeScope(p.retiredBGs[i].scope)
		p.retiredBGs[i] = lensflareRetiredBG{}
	}
	p.retiredBGs = p.retiredBGs[:0]

	for i := range p.retiredParams {
		if p.retiredParams[i].group != nil {
			err = errors.Join(err, p.retiredParams[i].group.Close())
		}
		if p.retiredParams[i].buf != nil {
			err = errors.Join(err, p.retiredParams[i].buf.Close())
		}
		disposeScope(p.retiredParams[i].scope)
		p.retiredParams[i] = lensflareRetiredParam{}
	}
	p.retiredParams = p.retiredParams[:0]

	if p.retiredTrackID != 0 {
		untrackGPUResource(p.retiredTrackID)
		p.retiredTrackID = 0
	}
	p.retiredBytes = 0
	return err
}

func (p *LensflarePass) pipelineFor(key lensflarePipeKey) (*gpu.Pipeline, error) {
	if pipe, ok := p.pipelines[key]; ok && pipe.Valid() {
		return pipe, nil
	}
	blend := &gpu.BlendState{
		Color: gpu.BlendComponent{SrcFactor: gpu.BlendOne, DstFactor: gpu.BlendOne, Operation: gpu.BlendAdd},
		Alpha: gpu.BlendComponent{SrcFactor: gpu.BlendZero, DstFactor: gpu.BlendOne, Operation: gpu.BlendAdd},
	}
	desc := gpu.PipelineDesc{
		Label:       p.label + ".pipeline",
		Vertex:      gpu.ShaderStage{Module: p.shaderMod, EntryPoint: "vs_main"},
		Fragment:    gpu.ShaderStage{Module: p.shaderMod, EntryPoint: "fs_main"},
		Layouts:     []*gpu.BindGroupLayout{p.paramLayout, p.depthLayout, p.elemLayout},
		Primitive:   gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		Targets:     []gpu.ColorTargetState{{Format: key.colorFormat, Blend: blend, WriteMask: gpu.ColorWriteAll}},
		SampleCount: key.sampleCount,
		Retained:    p.retained,
	}
	if key.depthFormat != gpu.FormatUndefined {
		desc.DepthStencil = &gpu.DepthStencilState{
			Format:       key.depthFormat,
			DepthWrite:   false,
			DepthCompare: gpu.CompareAlways,
		}
	}
	pipe, err := p.dev.CreatePipeline(p.baseScope, desc)
	if err != nil {
		return nil, err
	}
	p.pipelines[key] = pipe
	return pipe, nil
}

func (p *LensflarePass) ensureProceduralGroup(shape LensflareElementShape) (*gpu.BindGroup, error) {
	if !shape.Valid() {
		return nil, fmt.Errorf("%w: unknown element shape %d", ErrInvalidLensflare, shape)
	}
	idx := int(shape)
	if p.procGroup[idx] != nil && p.procGroup[idx].Valid() && p.procTex[idx] != nil && p.procTex[idx].Valid() {
		return p.procGroup[idx], nil
	}
	if p.procGroup[idx] != nil {
		_ = p.procGroup[idx].Close()
		p.procGroup[idx] = nil
	}
	if p.procTex[idx] != nil {
		_ = p.procTex[idx].Close()
		p.procTex[idx] = nil
	}
	disposeScope(p.procScope[idx])
	p.procScope[idx] = nil

	img, err := LensflareTextureImage(shape, lensflareProceduralTexSize)
	if err != nil {
		return nil, err
	}
	sc := childScope(p.baseScope)
	gtex, err := UploadTexture(sc, p.dev, img, TextureUpload{
		Label:    p.label + ".preset." + shape.String(),
		SRGB:     false,
		Mipmaps:  false,
		Retained: p.retained,
	})
	if err != nil {
		disposeScope(sc)
		return nil, err
	}
	setGPUResourceOwner(gtex.trackID, "lensflare")
	bg, err := p.dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
		Label:  p.label + ".preset." + shape.String(),
		Layout: p.elemLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Texture: gtex.Texture()},
			{Binding: 1, Sampler: p.elemSamp},
		},
	})
	if err != nil {
		_ = gtex.Close()
		disposeScope(sc)
		return nil, err
	}
	p.procScope[idx] = sc
	p.procTex[idx] = gtex
	p.procGroup[idx] = bg
	return bg, nil
}

func (p *LensflarePass) ensureCachedTexGroup(cache *[]lensflareScopedBG, maxCap int, layout *gpu.BindGroupLayout, samp *gpu.Sampler, tex *gpu.Texture, label string) (*gpu.BindGroup, error) {
	epoch := tex.Epoch()
	s := *cache
	for i := range s {
		if s[i].tex == tex && s[i].epoch == epoch && s[i].group != nil && s[i].group.Valid() {
			return s[i].group, nil
		}
	}
	// Prune closed or epoch-stale entries before checking capacity so dead textures never evict live ones.
	p.pruneCache(cache, true)
	s = *cache

	sc := childScope(p.baseScope)
	bg, err := p.dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
		Label:  label,
		Layout: layout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Texture: tex},
			{Binding: 1, Sampler: samp},
		},
	})
	if err != nil {
		disposeScope(sc)
		return nil, err
	}
	if len(s) >= maxCap {
		p.retireScopedBG(s[0])
		copy(s, s[1:])
		s[len(s)-1] = lensflareScopedBG{tex: tex, epoch: epoch, scope: sc, group: bg}
		return bg, nil
	}
	*cache = append(s, lensflareScopedBG{tex: tex, epoch: epoch, scope: sc, group: bg})
	return bg, nil
}

func validateLensflareSceneDepth(tex *gpu.Texture) error {
	if tex == nil {
		return nil
	}
	if !tex.Valid() {
		return fmt.Errorf("%w: invalid scene depth texture", ErrInvalidLensflare)
	}
	d := tex.Desc()
	if d.Dimension != 0 && d.Dimension != gpu.Dim2D {
		return fmt.Errorf("%w: scene depth texture must be 2D (got dimension %d)", ErrInvalidLensflare, d.Dimension)
	}
	if d.Layers > 1 {
		return fmt.Errorf("%w: scene depth texture must not be an array texture (layers=%d)", ErrInvalidLensflare, d.Layers)
	}
	if d.SampleCount > 1 {
		return fmt.Errorf("%w: scene depth texture must be single-sampled (sampleCount=%d)", ErrInvalidLensflare, d.SampleCount)
	}
	if !d.Format.IsDepthStencil() {
		return fmt.Errorf("%w: scene depth texture format %s must be depth/stencil", ErrInvalidLensflare, d.Format)
	}
	if d.Usage&gpu.TextureSampled == 0 {
		return fmt.Errorf("%w: scene depth texture must include TextureSampled usage", ErrInvalidLensflare)
	}
	return nil
}

func validateLensflareElementTexture(gtex *GPUTexture) (*gpu.Texture, error) {
	if gtex == nil || !gtex.Valid() {
		return nil, fmt.Errorf("%w: element texture is closed or invalid", ErrInvalidLensflare)
	}
	tex := gtex.Texture()
	if tex == nil || !tex.Valid() {
		return nil, fmt.Errorf("%w: element underlying GPU texture is invalid", ErrInvalidLensflare)
	}
	d := tex.Desc()
	if d.Dimension != 0 && d.Dimension != gpu.Dim2D {
		return nil, fmt.Errorf("%w: element texture must be 2D (got dimension %d)", ErrInvalidLensflare, d.Dimension)
	}
	if d.Layers > 1 {
		return nil, fmt.Errorf("%w: element texture must not be an array texture (layers=%d)", ErrInvalidLensflare, d.Layers)
	}
	if d.SampleCount > 1 {
		return nil, fmt.Errorf("%w: element texture must be single-sampled (sampleCount=%d)", ErrInvalidLensflare, d.SampleCount)
	}
	if d.Format.IsDepthStencil() {
		return nil, fmt.Errorf("%w: element texture format %s must not be depth/stencil", ErrInvalidLensflare, d.Format)
	}
	if d.Usage&gpu.TextureSampled == 0 {
		return nil, fmt.Errorf("%w: element texture must include TextureSampled usage", ErrInvalidLensflare)
	}
	return tex, nil
}

func validateLensflareDstColor(tex *gpu.Texture) (gpu.TextureDesc, error) {
	if tex == nil || !tex.Valid() {
		return gpu.TextureDesc{}, fmt.Errorf("%w: invalid destination color texture", ErrInvalidLensflare)
	}
	d := tex.Desc()
	if d.Dimension != 0 && d.Dimension != gpu.Dim2D {
		return gpu.TextureDesc{}, fmt.Errorf("%w: destination color texture must be 2D (got dimension %d)", ErrInvalidLensflare, d.Dimension)
	}
	if d.Layers > 1 {
		return gpu.TextureDesc{}, fmt.Errorf("%w: destination color texture must not be an array texture (layers=%d)", ErrInvalidLensflare, d.Layers)
	}
	if d.Format.IsDepthStencil() {
		return gpu.TextureDesc{}, fmt.Errorf("%w: destination color texture format %s must not be depth/stencil", ErrInvalidLensflare, d.Format)
	}
	if d.Usage&gpu.TextureRenderAttachment == 0 {
		return gpu.TextureDesc{}, fmt.Errorf("%w: destination color texture must include TextureRenderAttachment usage", ErrInvalidLensflare)
	}
	if d.SampleCount < 0 || (d.SampleCount > 1 && d.SampleCount != 4) {
		return gpu.TextureDesc{}, fmt.Errorf("%w: destination color texture sample count %d must be 0, 1, or 4", ErrInvalidLensflare, d.SampleCount)
	}
	return d, nil
}

func (p *LensflarePass) ensureDepthGroup(sceneDepth *gpu.Texture) (*gpu.BindGroup, bool, error) {
	hasDepth := sceneDepth != nil
	tex := p.dummyDepth
	if hasDepth {
		tex = sceneDepth
	}
	bg, err := p.ensureCachedTexGroup(&p.depthCache, lensflareDepthCacheCap, p.depthLayout, p.depthSamp, tex, p.label+".depth_bg")
	return bg, hasDepth, err
}

func (p *LensflarePass) ensureElementGroup(elem LensflareElement) (*gpu.BindGroup, error) {
	if elem.Texture != nil {
		tex, err := validateLensflareElementTexture(elem.Texture)
		if err != nil {
			return nil, err
		}
		return p.ensureCachedTexGroup(&p.texCache, lensflareTexCacheCap, p.elemLayout, p.elemSamp, tex, p.label+".elem_bg")
	}
	return p.ensureProceduralGroup(elem.Shape)
}

func (p *LensflarePass) writeUniformSlot(vals [20]float32) (uint32, error) {
	if p.paramNext >= p.paramCap {
		if p.frameStarted {
			newCap := p.paramCap * 2
			newBytes := uint64(newCap) * p.paramAlign
			newScope := childScope(p.baseScope)
			newBuf, err := p.dev.CreateBuffer(newScope, gpu.BufferDesc{
				Label:    p.label + ".params",
				Size:     newBytes,
				Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
				Retained: p.retained,
			})
			if err != nil {
				disposeScope(newScope)
				return 0, err
			}
			newGroup, err := p.dev.CreateBindGroupDesc(newScope, gpu.BindGroupDesc{
				Label:  p.label + ".params",
				Layout: p.paramLayout,
				Entries: []gpu.BindGroupEntry{{
					Binding: 0,
					Buffer:  newBuf,
					Size:    LensflareUniformSize,
				}},
			})
			if err != nil {
				_ = newBuf.Close()
				disposeScope(newScope)
				return 0, err
			}
			oldBytes := uint64(p.paramCap) * p.paramAlign
			p.retireParam(p.paramBuf, p.paramGroup, p.paramScope, oldBytes)
			p.paramScope = newScope
			p.paramBuf = newBuf
			p.paramGroup = newGroup
			p.paramCap = newCap
			p.paramNext = 0
			updateGPUResource(p.paramTrackID, GPUResource{
				Label: p.label + ".params",
				Kind:  GPUResourceBuffer,
				Bytes: newBytes,
				Owner: "lensflare",
			})
		} else {
			p.paramNext = 0
		}
	}
	slot := p.paramNext
	p.paramNext++
	offset := uint64(slot) * p.paramAlign
	for i, f := range vals {
		binary.LittleEndian.PutUint32(p.uniformScratch[i*4:], math.Float32bits(f))
	}
	p.dev.WriteBuffer(p.paramBuf, offset, p.uniformScratch[:])
	return uint32(offset), nil
}

func lensflareEffectiveBias(flare Lensflare, srcDepth float32, reversedZ bool) float32 {
	if flare.DepthBias > 0 && finite(flare.DepthBias) {
		return flare.DepthBias
	}
	if flare.Directional {
		if reversedZ {
			return 1e-7
		}
		return 1e-6
	}
	if reversedZ {
		// Keep point bias proportional at very long distances so foreground occluders never slip through.
		return min(1e-5, max(srcDepth*0.02, 1e-7))
	}
	return min(1e-4, max((1-srcDepth)*0.02, 1e-6))
}

func lensflareResolveColor(c math3d.Vec3) math3d.Vec3 {
	if c == (math3d.Vec3{}) {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	return c
}

func (p *LensflarePass) resolveReversedZ(cam *scene3d.Camera) bool {
	if cam != nil && !cam.Projection.HasCustomMatrix {
		return cam.Projection.ReversedZ
	}
	return p.reversedZ
}

// Draw records additive lens flare draws for flares into an open render pass using cam's
// view-projection matrix and optional sceneDepth texture for multi-tap occlusion.
//
// Pass sceneDepth == nil to render flares without depth occlusion (full visibility).
// Never pass a depth texture that is simultaneously bound as the depth attachment of pass;
// call [LensflarePass.Encode] to automatically open a color-only pass over the scene target.
func (p *LensflarePass) Draw(pass *gpu.RenderPass, sceneDepth *gpu.Texture, cam *scene3d.Camera, flares ...Lensflare) error {
	if cam == nil {
		return nil
	}
	return p.drawInternal(pass, sceneDepth, cam.ViewProj(), p.viewportW, p.viewportH, p.colorFormat, p.depthFormat, p.sampleCount, p.resolveReversedZ(cam), flares)
}

// DrawWithViewProj records additive lens flare draws into an open render pass using an
// explicit viewProj matrix and p's configured viewport and reversed-Z state.
func (p *LensflarePass) DrawWithViewProj(pass *gpu.RenderPass, sceneDepth *gpu.Texture, viewProj math3d.Mat4, flares ...Lensflare) error {
	return p.drawInternal(pass, sceneDepth, viewProj, p.viewportW, p.viewportH, p.colorFormat, p.depthFormat, p.sampleCount, p.reversedZ, flares)
}

// Encode opens a color-only render pass targeting dstColor (LoadLoad / StoreStore, no depth
// attachment), draws flares with multi-tap occlusion against sceneDepth (which may be nil),
// and ends the pass. Viewport size, color format, and sample count are derived directly
// from dstColor.
func (p *LensflarePass) Encode(target RenderPassTarget, dstColor, sceneDepth *gpu.Texture, cam *scene3d.Camera, flares ...Lensflare) error {
	if cam == nil {
		return nil
	}
	return p.encodeInternal(target, dstColor, sceneDepth, cam.ViewProj(), p.resolveReversedZ(cam), flares)
}

// EncodeWithViewProj is like [LensflarePass.Encode] but takes an explicit viewProj matrix
// and uses p's configured reversed-Z setting.
func (p *LensflarePass) EncodeWithViewProj(target RenderPassTarget, dstColor, sceneDepth *gpu.Texture, viewProj math3d.Mat4, flares ...Lensflare) error {
	return p.encodeInternal(target, dstColor, sceneDepth, viewProj, p.reversedZ, flares)
}

func (p *LensflarePass) encodeInternal(target RenderPassTarget, dstColor, sceneDepth *gpu.Texture, viewProj math3d.Mat4, reversedZ bool, flares []Lensflare) error {
	if p == nil || p.closed {
		return nil
	}
	if p.dev == nil || p.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device lost"}
	}
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: lensflare pass resources invalid"}
	}
	if isNilPassTarget(target) {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass target"}
	}
	desc, err := validateLensflareDstColor(dstColor)
	if err != nil {
		return err
	}
	if err := validateLensflareSceneDepth(sceneDepth); err != nil {
		return err
	}
	if len(flares) == 0 {
		return nil
	}
	vpW := float32(desc.Width)
	vpH := float32(desc.Height)
	if vpW <= 0 || vpH <= 0 {
		vpW, vpH = p.viewportW, p.viewportH
	}
	colorFmt := desc.Format
	if colorFmt == gpu.FormatUndefined {
		colorFmt = p.colorFormat
	}
	samples := desc.SampleCount
	if samples < 1 {
		samples = 1
	}

	pass := target.BeginRenderPass(gpu.RenderPassDesc{
		Label: p.label,
		ColorAttachments: []gpu.ColorAttachment{{
			Texture: dstColor,
			LoadOp:  gpu.LoadLoad,
			StoreOp: gpu.StoreStore,
		}},
	})
	if pass == nil {
		return nil
	}
	err = p.drawInternal(pass, sceneDepth, viewProj, vpW, vpH, colorFmt, gpu.FormatUndefined, samples, reversedZ, flares)
	pass.End()
	return err
}

func (p *LensflarePass) drawInternal(
	pass *gpu.RenderPass,
	sceneDepth *gpu.Texture,
	viewProj math3d.Mat4,
	vpW, vpH float32,
	colorFmt, depthFmt gpu.TextureFormat,
	sampleCount int,
	reversedZ bool,
	flares []Lensflare,
) error {
	if p == nil || p.closed {
		return nil
	}
	if p.dev == nil || p.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device lost"}
	}
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: lensflare pass resources invalid"}
	}
	if err := validateLensflareSceneDepth(sceneDepth); err != nil {
		return err
	}
	if pass == nil || len(flares) == 0 {
		return nil
	}
	if !finite(vpW) || vpW <= 0 || !finite(vpH) || vpH <= 0 {
		vpW, vpH = defaultLensflareViewportW, defaultLensflareViewportH
	}

	pipe, err := p.pipelineFor(lensflarePipeKey{
		colorFormat: colorFmt,
		depthFormat: depthFmt,
		sampleCount: max(sampleCount, 1),
	})
	if err != nil {
		return err
	}
	depthBG, hasDepth, err := p.ensureDepthGroup(sceneDepth)
	if err != nil {
		return err
	}

	var insetX, insetY float32
	if hasDepth {
		dd := sceneDepth.Desc()
		if dd.Width > 0 && dd.Height > 0 {
			insetX = 0.5 / float32(dd.Width)
			insetY = 0.5 / float32(dd.Height)
		}
	}
	revFlag := float32(0)
	if reversedZ {
		revFlag = 1
	}
	hasDepthFlag := float32(0)
	if hasDepth {
		hasDepthFlag = 1
	}

	passBound := false
	var lastElemBG *gpu.BindGroup
	pushPassDebugGroup(pass, p.label)
	defer popPassDebugGroup(pass)

	for _, flare := range flares {
		if !finite(flare.Intensity) || flare.Intensity <= 0 || len(flare.Elements) == 0 {
			continue
		}
		if !finite3(flare.Color) || flare.Color.X < 0 || flare.Color.Y < 0 || flare.Color.Z < 0 {
			continue
		}
		proj := ProjectLensflare(flare, viewProj, vpW, vpH, reversedZ)
		if !proj.Visible || proj.EdgeFade <= 0 {
			continue
		}

		aperturePx := flare.ApertureRadius
		if !finite(aperturePx) {
			aperturePx = DefaultLensflareApertureRadius
		} else if aperturePx == 0 {
			aperturePx = DefaultLensflareApertureRadius
		} else if aperturePx < 0 {
			aperturePx = 0
		}
		apertureUVX := aperturePx / vpW
		apertureUVY := aperturePx / vpH

		bias := lensflareEffectiveBias(flare, proj.Depth, reversedZ)
		flareCol := lensflareResolveColor(flare.Color)
		scale := flare.Intensity * proj.EdgeFade

		// Compute screen-pixel axis direction because vs_main rotates in isotropic pixel space
		// before scaling by (1/vpW, 1/vpH).
		var axisAngle float32
		dx := -proj.NDC.X * vpW
		dy := -proj.NDC.Y * vpH
		if dx*dx+dy*dy > 1e-8 {
			axisAngle = float32(math.Atan2(float64(dy), float64(dx)))
		}

		for _, elem := range flare.Elements {
			if !finite(elem.Distance) || !finite(elem.Rotation) || !finite(elem.Size) {
				continue
			}
			if !finite3(elem.Color) || elem.Color.X < 0 || elem.Color.Y < 0 || elem.Color.Z < 0 {
				continue
			}
			elemBG, err := p.ensureElementGroup(elem)
			if err != nil {
				return err
			}
			sizePx := elem.Size
			if sizePx <= 0 {
				sizePx = DefaultLensflareElementSize
			}
			elemNDC := LensflareElementNDC(proj.NDC, elem.Distance)
			halfNDCX := sizePx / vpW
			halfNDCY := sizePx / vpH
			// Skip quads completely outside the viewport clip box (accounting for rotated diagonal sqrt(2)).
			diagX := halfNDCX * 1.42
			diagY := halfNDCY * 1.42
			if elemNDC.X+diagX < -1 || elemNDC.X-diagX > 1 || elemNDC.Y+diagY < -1 || elemNDC.Y-diagY > 1 {
				continue
			}

			elemCol := lensflareResolveColor(elem.Color)
			rgbR := flareCol.X * elemCol.X * scale
			rgbG := flareCol.Y * elemCol.Y * scale
			rgbB := flareCol.Z * elemCol.Z * scale
			if rgbR <= 0 && rgbG <= 0 && rgbB <= 0 {
				continue
			}

			rot := elem.Rotation
			if elem.RotateToCenter {
				rot += axisAngle
			}

			off, err := p.writeUniformSlot([20]float32{
				elemNDC.X, elemNDC.Y, halfNDCX, halfNDCY,
				proj.UV.X, proj.UV.Y, proj.Depth, bias,
				apertureUVX, apertureUVY, revFlag, hasDepthFlag,
				rgbR, rgbG, rgbB, rot,
				insetX, insetY, 0, 0,
			})
			if err != nil {
				return err
			}

			if !passBound {
				pass.SetPipeline(pipe)
				pass.SetBindGroup(1, depthBG)
				passBound = true
			}
			pass.SetBindGroup(0, p.paramGroup, off)
			if elemBG != lastElemBG {
				pass.SetBindGroup(2, elemBG)
				lastElemBG = elemBG
			}
			pass.Draw(6, 0)
			p.drawnSinceBF = true
		}
	}
	return nil
}

// Close releases all GPU textures, buffers, samplers, bind groups, layouts, cached
// pipelines, and child scopes owned by p. Safe to call on nil or more than once.
func (p *LensflarePass) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true

	untrackGPUResource(p.paramTrackID)
	untrackGPUResource(p.dummyTrackID)
	p.paramTrackID = 0
	p.dummyTrackID = 0

	err := p.flushRetired()

	for i := range p.depthCache {
		if p.depthCache[i].group != nil {
			err = errors.Join(err, p.depthCache[i].group.Close())
		}
		disposeScope(p.depthCache[i].scope)
	}
	p.depthCache = nil

	for i := range p.texCache {
		if p.texCache[i].group != nil {
			err = errors.Join(err, p.texCache[i].group.Close())
		}
		disposeScope(p.texCache[i].scope)
	}
	p.texCache = nil

	for i := range p.procGroup {
		if p.procGroup[i] != nil {
			err = errors.Join(err, p.procGroup[i].Close())
			p.procGroup[i] = nil
		}
		if p.procTex[i] != nil {
			err = errors.Join(err, p.procTex[i].Close())
			p.procTex[i] = nil
		}
		disposeScope(p.procScope[i])
		p.procScope[i] = nil
	}

	for k, pipe := range p.pipelines {
		if pipe != nil {
			err = errors.Join(err, pipe.Close())
		}
		delete(p.pipelines, k)
	}

	for _, c := range []interface{ Close() error }{
		p.paramGroup,
		p.paramBuf,
		p.dummyDepth,
		p.depthSamp,
		p.elemSamp,
		p.paramLayout,
		p.depthLayout,
		p.elemLayout,
	} {
		if c != nil {
			err = errors.Join(err, c.Close())
		}
	}
	disposeScope(p.paramScope)
	p.paramScope = nil
	disposeScope(p.baseScope)
	p.baseScope = nil

	p.paramGroup = nil
	p.paramBuf = nil
	p.dummyDepth = nil
	p.depthSamp = nil
	p.elemSamp = nil
	p.paramLayout = nil
	p.depthLayout = nil
	p.elemLayout = nil
	return err
}

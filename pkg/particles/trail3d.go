package particles

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	defaultTrail3DMaxPoints      = 32
	maxTrail3DMaxPoints          = 256
	defaultTrail3DLifetime       = 500 * time.Millisecond
	defaultTrail3DWidth          = float32(0.2)
	defaultTrail3DRadialSegments = 6
	maxTrail3DRadialSegments     = 32

	// Trail3DVertexStride is the byte size of one packed 3D trail vertex:
	// position (float32x3, 12B) + normal (float32x3, 12B) + uv (float32x2, 8B) + color (unorm8x4, 4B) = 36 bytes.
	// It matches render3d.TrailVertexStride byte for byte.
	Trail3DVertexStride = 36
	// Trail3DHDRVertexStride is the byte size of one packed HDR 3D trail vertex:
	// the 36-byte [Trail3DVertexStride] record followed by intensity (float32, 4B) = 40 bytes.
	Trail3DHDRVertexStride = 40
)

// Trail3DMode selects the cross-section geometry built for per-particle 3D trails.
type Trail3DMode uint8

const (
	// Trail3DRibbon builds a camera-facing ribbon strip along tangent × toCamera ("ribbon").
	Trail3DRibbon Trail3DMode = iota
	// Trail3DTube builds a 3D cylindrical tube around the trail centerline using a parallel-transport frame ("tube").
	Trail3DTube
)

// String returns the canonical string name of the 3D trail mode.
func (m Trail3DMode) String() string {
	switch m {
	case Trail3DTube:
		return "tube"
	default:
		return "ribbon"
	}
}

// Trail3DConfig configures automatic per-particle 3D ribbon or tube trails on an [Emitter3D].
type Trail3DConfig struct {
	// Mode selects Trail3DRibbon (camera-facing strip) or Trail3DTube (cylindrical tube mesh).
	Mode Trail3DMode
	// MaxPoints caps the recorded polyline vertices per particle trail; defaults to 32 when <= 0 (clamped to 256).
	MaxPoints int
	// Lifetime is how long each trail vertex lives before expiring; defaults to 500ms when <= 0.
	Lifetime time.Duration
	// MinDistance is the minimum world distance from the newest point before appending a new vertex.
	MinDistance float32
	// Width is the base ribbon width or tube diameter in world units; defaults to 0.2 when <= 0.
	Width float32
	// RadialSegments is the cross-section side count in Trail3DTube mode; defaults to 6 when < 3 (clamped to [3, 32]).
	RadialSegments int
	// WidthCurve scales Width from head (u=0, newest) to tail (u=1, oldest). Empty keeps 1.
	WidthCurve FloatCurve
	// ColorCurve evaluates trail color from head (u=0) to tail (u=1). Empty uses Color (or opaque white).
	ColorCurve ColorCurve
	// Color is the fallback solid color when ColorCurve is empty; zero uses opaque white.
	Color core.Color
	// Intensity scales trail RGB in the shader for HDR/emissive rendering while keeping packed color 8-bit; <= 0 defaults to 1.
	Intensity float32
	// IntensityCurve optionally scales Intensity from head (u=0) to tail (u=1); empty multiplies by 1.
	IntensityCurve FloatCurve
}

func (c Trail3DConfig) maxPoints() int {
	if c.MaxPoints <= 0 {
		return defaultTrail3DMaxPoints
	}
	if c.MaxPoints > maxTrail3DMaxPoints {
		return maxTrail3DMaxPoints
	}
	return c.MaxPoints
}

func (c Trail3DConfig) lifetimeSec() float32 {
	if c.Lifetime > 0 {
		return float32(c.Lifetime.Seconds())
	}
	return float32(defaultTrail3DLifetime.Seconds())
}

func (c Trail3DConfig) baseWidth() float32 {
	if c.Width > 0 && !isBadFloat(c.Width) {
		return c.Width
	}
	return defaultTrail3DWidth
}

func (c Trail3DConfig) radialSegments() int {
	if c.RadialSegments < 3 {
		return defaultTrail3DRadialSegments
	}
	if c.RadialSegments > maxTrail3DRadialSegments {
		return maxTrail3DRadialSegments
	}
	return c.RadialSegments
}

func (c Trail3DConfig) baseColor() core.Color {
	if c.Color != 0 {
		return c.Color
	}
	return core.RGB(0xffffff)
}

// EffectiveIntensity returns the trail's base HDR/emissive intensity multiplier, defaulting to 1 when <= 0 or non-finite.
func (c Trail3DConfig) EffectiveIntensity() float32 {
	if !(c.Intensity > 0) || isBadFloat(c.Intensity) {
		return 1
	}
	return c.Intensity
}

// HasHDRIntensity reports whether c uses a non-unit intensity or an intensity curve.
func (c Trail3DConfig) HasHDRIntensity() bool {
	return c.EffectiveIntensity() != 1 || len(c.IntensityCurve) > 0
}

func (c Trail3DConfig) clone() Trail3DConfig {
	out := c
	if len(c.WidthCurve) > 0 {
		out.WidthCurve = append(FloatCurve(nil), c.WidthCurve...)
	}
	if len(c.ColorCurve) > 0 {
		out.ColorCurve = append(ColorCurve(nil), c.ColorCurve...)
	}
	if len(c.IntensityCurve) > 0 {
		out.IntensityCurve = append(FloatCurve(nil), c.IntensityCurve...)
	}
	return out
}

// equal reports whether c and o describe the same trail, comparing the curves stop by stop.
func (c Trail3DConfig) equal(o Trail3DConfig) bool {
	return c.Mode == o.Mode && c.MaxPoints == o.MaxPoints && c.Lifetime == o.Lifetime && c.MinDistance == o.MinDistance && c.Width == o.Width && c.RadialSegments == o.RadialSegments && c.Color == o.Color && c.Intensity == o.Intensity && slices.Equal(c.WidthCurve, o.WidthCurve) && slices.Equal(c.ColorCurve, o.ColorCurve) && slices.Equal(c.IntensityCurve, o.IntensityCurve)
}

func (c Trail3DConfig) evaluateAt(u float32) (width float32, color core.Color) {
	u = clamp01(u)
	w := c.baseWidth()
	if len(c.WidthCurve) > 0 {
		w *= c.WidthCurve.At(u)
	}
	if !(w > 0) || isBadFloat(w) {
		w = 0
	}
	if len(c.ColorCurve) > 0 {
		return w, c.ColorCurve.At(u)
	}
	return w, c.baseColor()
}

func (c Trail3DConfig) evaluateIntensityAt(u float32) float32 {
	base := c.EffectiveIntensity()
	if len(c.IntensityCurve) == 0 {
		return base
	}
	v := base * c.IntensityCurve.At(clamp01(u))
	if v < 0 || isBadFloat(v) {
		return 0
	}
	return v
}

type trail3DPoint struct {
	pos    math3d.Vec3
	age    float32
	length float32
}

// particleTrail3D stores one particle's bounded 3D polyline history.
type particleTrail3D struct {
	points []trail3DPoint
	bounds math3d.AABB
	// style is the immutable style a fading trail keeps after it leaves its particle or its emitter's Trail is removed; live trails leave it nil and use the emitter's Trail.
	style *Trail3DConfig
}

// zeroTrail3DConfig is the default style for a trail whose emitter never had a Trail to snapshot.
var zeroTrail3DConfig Trail3DConfig

// fadeStyle returns the style a fading trail draws and ages with.
func (t *particleTrail3D) fadeStyle() *Trail3DConfig {
	if t.style != nil {
		return t.style
	}
	return &zeroTrail3DConfig
}

func (t *particleTrail3D) reset(capHint int) {
	if cap(t.points) < capHint {
		t.points = make([]trail3DPoint, 0, capHint)
	} else {
		t.points = t.points[:0]
	}
	t.bounds = math3d.AABBEmpty()
}

func (t *particleTrail3D) recomputeBounds() {
	b := math3d.AABBEmpty()
	for i := range t.points {
		b = b.ExpandPoint(t.points[i].pos)
	}
	t.bounds = b
}

func (t *particleTrail3D) addPoint(p math3d.Vec3, maxPts int, minDist float32) {
	if !p.IsFinite() {
		return
	}
	n := len(t.points)
	var dist float32
	if n > 0 {
		last := &t.points[n-1]
		dSq := p.Sub(last.pos).LenSq()
		if dSq == 0 {
			last.age = 0
			return
		}
		if minDist > 0 && dSq < minDist*minDist {
			return
		}
		dist = float32(math.Sqrt(float64(dSq)))
		if isBadFloat(dist) {
			return
		}
	}
	dropped := false
	if n >= maxPts {
		drop := n - maxPts + 1
		rem := copy(t.points, t.points[drop:])
		t.points = t.points[:rem]
		n = rem
		dropped = true
		if n > 0 {
			base := t.points[0].length
			if base != 0 {
				for i := range t.points {
					t.points[i].length -= base
				}
			}
		}
	}
	var length float32
	if n > 0 {
		length = t.points[n-1].length + dist
	}
	t.points = append(t.points, trail3DPoint{pos: p, age: 0, length: length})
	if dropped {
		t.recomputeBounds()
	} else {
		t.bounds = t.bounds.ExpandPoint(p)
	}
}

func (t *particleTrail3D) update(dtSec, lifeSec float32) {
	if dtSec <= 0 || len(t.points) == 0 {
		return
	}
	firstAlive := 0
	for i := range t.points {
		t.points[i].age += dtSec
		if t.points[i].age >= lifeSec {
			firstAlive = i + 1
		}
	}
	if firstAlive == 0 {
		return
	}
	if firstAlive >= len(t.points) {
		t.points = t.points[:0]
		t.bounds = math3d.AABBEmpty()
		return
	}
	rem := copy(t.points, t.points[firstAlive:])
	t.points = t.points[:rem]
	base := t.points[0].length
	if base != 0 {
		for i := range t.points {
			t.points[i].length -= base
		}
	}
	t.recomputeBounds()
}

func (t *particleTrail3D) trimMax(maxPts int) {
	if over := len(t.points) - maxPts; over > 0 {
		rem := copy(t.points, t.points[over:])
		t.points = t.points[:rem]
		if rem > 0 {
			base := t.points[0].length
			if base != 0 {
				for i := range t.points {
					t.points[i].length -= base
				}
			}
		}
		t.recomputeBounds()
	}
}

func (t *particleTrail3D) tangent(i int) math3d.Vec3 {
	n := len(t.points)
	switch i {
	case 0:
		d, _ := unitVec3(t.points[1].pos.Sub(t.points[0].pos))
		return d
	case n - 1:
		d, _ := unitVec3(t.points[n-1].pos.Sub(t.points[n-2].pos))
		return d
	}
	d1, _ := unitVec3(t.points[i].pos.Sub(t.points[i-1].pos))
	d2, _ := unitVec3(t.points[i+1].pos.Sub(t.points[i].pos))
	if d, ok := unitVec3(d1.Add(d2)); ok {
		return d
	}
	return d2
}

// Trail3DVertexLayout returns the slot-0 per-vertex layout matching [Emitter3D.AppendTrailVertices], [ParticleTrail3DWGSL], and render3d.TrailVertexLayout.
func Trail3DVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   Trail3DVertexStride,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x3, Offset: 0, Location: 0},
			{Format: gpu.VertexFloat32x3, Offset: 12, Location: 1},
			{Format: gpu.VertexFloat32x2, Offset: 24, Location: 2},
			{Format: gpu.VertexUnorm8x4, Offset: 32, Location: 3},
		},
	}
}

// Trail3DHDRVertexLayout returns the slot-0 per-vertex layout matching [Emitter3D.AppendTrailHDRVertices] (36-byte trail vertex + float32 intensity at @location(4)).
func Trail3DHDRVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   Trail3DHDRVertexStride,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x3, Offset: 0, Location: 0},
			{Format: gpu.VertexFloat32x3, Offset: 12, Location: 1},
			{Format: gpu.VertexFloat32x2, Offset: 24, Location: 2},
			{Format: gpu.VertexUnorm8x4, Offset: 32, Location: 3},
			{Format: gpu.VertexFloat32, Offset: 36, Location: 4},
		},
	}
}

func appendTrail3DVert(dst []byte, pos, normal math3d.Vec3, u, v float32, col core.Color, intensity float32, withHDR bool) []byte {
	stride := Trail3DVertexStride
	if withHDR {
		stride = Trail3DHDRVertexStride
	}
	start := len(dst)
	dst = growBytes(dst, stride)
	r := dst[start:]
	binary.LittleEndian.PutUint32(r[0:], math.Float32bits(pos.X))
	binary.LittleEndian.PutUint32(r[4:], math.Float32bits(pos.Y))
	binary.LittleEndian.PutUint32(r[8:], math.Float32bits(pos.Z))
	binary.LittleEndian.PutUint32(r[12:], math.Float32bits(normal.X))
	binary.LittleEndian.PutUint32(r[16:], math.Float32bits(normal.Y))
	binary.LittleEndian.PutUint32(r[20:], math.Float32bits(normal.Z))
	binary.LittleEndian.PutUint32(r[24:], math.Float32bits(u))
	binary.LittleEndian.PutUint32(r[28:], math.Float32bits(v))
	c := uint32(col)
	r[32] = byte(c >> 24)
	r[33] = byte(c >> 16)
	r[34] = byte(c >> 8)
	r[35] = byte(c)
	if withHDR {
		binary.LittleEndian.PutUint32(r[36:], math.Float32bits(intensity))
	}
	return dst
}

func (t *particleTrail3D) appendRibbon(dst []byte, cfg Trail3DConfig, reduceFlashes bool, camPos, camRight, camUp math3d.Vec3, withHDR bool) []byte {
	n := len(t.points)
	if n < 2 {
		return dst
	}
	lifeSec := cfg.lifetimeSec()
	totalLen := t.points[n-1].length
	cRight, cUp, _ := orthonormalCameraAxes(camRight, camUp)

	var prevL, prevR, prevN math3d.Vec3
	var prevU float32
	var prevCol core.Color
	var prevW, prevInten float32
	var prevSide math3d.Vec3

	for i := range n {
		p := t.points[i]
		tang := t.tangent(i)
		toCam, okCam := unitVec3(camPos.Sub(p.pos))
		if !okCam {
			toCam = cRight.Cross(cUp)
		}
		side, ok := unitVec3(tang.Cross(toCam))
		if !ok {
			side, ok = unitVec3(prevSide.Sub(tang.Scale(prevSide.Dot(tang))))
			if !ok {
				side, ok = unitVec3(cUp.Sub(tang.Scale(cUp.Dot(tang))))
			}
			if !ok {
				side, _ = unitVec3(cRight.Sub(tang.Scale(cRight.Dot(tang))))
			}
		}
		prevSide = side
		normal, okN := unitVec3(side.Cross(tang))
		if !okN {
			normal = toCam
		}

		var uLen float32
		if totalLen > 1e-6 {
			uLen = 1 - p.length/totalLen
		} else {
			uLen = 1 - float32(i)/float32(n-1)
		}
		u := max(clamp01(uLen), clamp01(p.age/lifeSec))
		w, col := cfg.evaluateAt(u)
		inten := float32(1)
		if withHDR {
			inten = cfg.evaluateIntensityAt(u)
		}
		if reduceFlashes {
			col = reduceFlashColor(col)
		}
		hw := side.Scale(w * 0.5)
		curL := p.pos.Add(hw)
		curR := p.pos.Sub(hw)

		if i > 0 && (prevW > 0 || w > 0) {
			// CCW winding toward +normal: (prevL, curL, prevR) and (curL, curR, prevR).
			dst = appendTrail3DVert(dst, prevL, prevN, prevU, 0, prevCol, prevInten, withHDR)
			dst = appendTrail3DVert(dst, curL, normal, u, 0, col, inten, withHDR)
			dst = appendTrail3DVert(dst, prevR, prevN, prevU, 1, prevCol, prevInten, withHDR)
			dst = appendTrail3DVert(dst, curL, normal, u, 0, col, inten, withHDR)
			dst = appendTrail3DVert(dst, curR, normal, u, 1, col, inten, withHDR)
			dst = appendTrail3DVert(dst, prevR, prevN, prevU, 1, prevCol, prevInten, withHDR)
		}

		prevL, prevR, prevN = curL, curR, normal
		prevU, prevCol, prevW, prevInten = u, col, w, inten
	}
	return dst
}

func (t *particleTrail3D) appendTube(dst []byte, cfg Trail3DConfig, reduceFlashes bool, withHDR bool) []byte {
	n := len(t.points)
	if n < 2 {
		return dst
	}
	segs := cfg.radialSegments()
	lifeSec := cfg.lifetimeSec()
	totalLen := t.points[n-1].length

	// Precompute unit circle table on the stack (maxTrail3DRadialSegments = 32).
	var cosTab, sinTab [maxTrail3DRadialSegments + 1]float32
	for s := 0; s <= segs; s++ {
		ang := float64(s) * (2 * math.Pi / float64(segs))
		sn, cs := math.Sincos(ang)
		cosTab[s] = float32(cs)
		sinTab[s] = float32(sn)
	}

	// Parallel-transport (Bishop) frame along the centerline to avoid twist singularities.
	var frameN, frameB math3d.Vec3
	var prevPos math3d.Vec3
	var prevN, prevB math3d.Vec3
	var prevR, prevU, prevInten float32
	var prevCol core.Color

	for i := range n {
		p := t.points[i]
		tang := t.tangent(i)
		if tang == (math3d.Vec3{}) {
			tang = math3d.Vec3Up()
		}
		if i == 0 {
			ref := math3d.Vec3Up()
			if math.Abs(float64(tang.Dot(ref))) > 0.9 {
				ref = math3d.Vec3Right()
			}
			frameN, _ = unitVec3(ref.Sub(tang.Scale(ref.Dot(tang))))
			frameB = tang.Cross(frameN)
		} else {
			// Project previous normal perpendicular to current tangent.
			proj := frameN.Sub(tang.Scale(frameN.Dot(tang)))
			if u, ok := unitVec3(proj); ok {
				frameN = u
			} else {
				ref := math3d.Vec3Up()
				if math.Abs(float64(tang.Dot(ref))) > 0.9 {
					ref = math3d.Vec3Right()
				}
				frameN, _ = unitVec3(ref.Sub(tang.Scale(ref.Dot(tang))))
			}
			frameB = tang.Cross(frameN)
		}

		var uLen float32
		if totalLen > 1e-6 {
			uLen = 1 - p.length/totalLen
		} else {
			uLen = 1 - float32(i)/float32(n-1)
		}
		u := max(clamp01(uLen), clamp01(p.age/lifeSec))
		w, col := cfg.evaluateAt(u)
		inten := float32(1)
		if withHDR {
			inten = cfg.evaluateIntensityAt(u)
		}
		if reduceFlashes {
			col = reduceFlashColor(col)
		}
		r := w * 0.5

		if i > 0 && (prevR > 0 || r > 0) {
			invSegs := 1 / float32(segs)
			for s := range segs {
				c0, s0 := cosTab[s], sinTab[s]
				c1, s1 := cosTab[s+1], sinTab[s+1]
				v0 := float32(s) * invSegs
				v1 := float32(s+1) * invSegs

				pn0 := prevN.Scale(c0).Add(prevB.Scale(s0))
				pn1 := prevN.Scale(c1).Add(prevB.Scale(s1))
				cn0 := frameN.Scale(c0).Add(frameB.Scale(s0))
				cn1 := frameN.Scale(c1).Add(frameB.Scale(s1))

				p00 := prevPos.Add(pn0.Scale(prevR))
				p01 := prevPos.Add(pn1.Scale(prevR))
				p10 := p.pos.Add(cn0.Scale(r))
				p11 := p.pos.Add(cn1.Scale(r))

				// Outward CCW triangles: (p00, p10, p01) and (p10, p11, p01).
				dst = appendTrail3DVert(dst, p00, pn0, prevU, v0, prevCol, prevInten, withHDR)
				dst = appendTrail3DVert(dst, p10, cn0, u, v0, col, inten, withHDR)
				dst = appendTrail3DVert(dst, p01, pn1, prevU, v1, prevCol, prevInten, withHDR)
				dst = appendTrail3DVert(dst, p10, cn0, u, v0, col, inten, withHDR)
				dst = appendTrail3DVert(dst, p11, cn1, u, v1, col, inten, withHDR)
				dst = appendTrail3DVert(dst, p01, pn1, prevU, v1, prevCol, prevInten, withHDR)
			}
		}

		prevPos = p.pos
		prevN, prevB = frameN, frameB
		prevR, prevU, prevCol, prevInten = r, u, col, inten
	}
	return dst
}

// ParticleTrail3DWGSL is a WGSL shader module for 3D particle ribbon and tube trails.
// It binds the standard 3D camera uniform at @group(0) @binding(0). Entry points are "vs_main", "fs_main", and "fs_main_premul", which multiplies RGB by alpha for [BlendPremultiplied].
const ParticleTrail3DWGSL = `struct Camera {
	view: mat4x4<f32>,
	proj: mat4x4<f32>,
	view_proj: mat4x4<f32>,
	eye: vec4<f32>,
}

@group(0) @binding(0) var<uniform> camera: Camera;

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
	return in.color;
}

@fragment
fn fs_main_premul(in: VertexOut) -> @location(0) vec4<f32> {
	return vec4<f32>(in.color.rgb * in.color.a, in.color.a);
}
`

// Trail3DPipelineOptions configures [NewTrail3DPipeline].
type Trail3DPipelineOptions struct {
	Label        string
	CameraLayout *gpu.BindGroupLayout
	ColorFormat  gpu.TextureFormat
	DepthFormat  gpu.TextureFormat
	DepthWrite   bool
	Blend        ParticleBlendMode
	// AlphaCutoff discards fragments whose final alpha is below this threshold in (0, 1]; 0 disables alpha clipping.
	AlphaCutoff float32
	// HDR enables per-vertex intensity multiplication via [Trail3DHDRVertexLayout].
	HDR         bool
	SampleCount int
	Retained    bool
}

// NewTrail3DPipeline compiles [ParticleTrail3DWGSL] and creates a [gpu.Pipeline] for [GPUParticleTrails3D.Draw].
func NewTrail3DPipeline(cx *core.Scope, dev *gpu.Device, opts Trail3DPipelineOptions) (*gpu.Pipeline, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "particles: nil device"}
	}
	if opts.CameraLayout == nil {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "particles: nil CameraLayout"}
	}
	src := buildTrail3DWGSL(opts.HDR, opts.AlphaCutoff)
	vbLayout := Trail3DVertexLayout()
	if opts.HDR {
		vbLayout = Trail3DHDRVertexLayout()
	}
	mod, err := gpu.CompileWGSL(src)
	if err != nil {
		return nil, fmt.Errorf("particles: compile trail3d shader: %w", err)
	}
	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
	}
	label := opts.Label
	if label == "" {
		label = "particles3d.trails"
	}
	fragEntry := "fs_main"
	if opts.Blend == BlendPremultiplied {
		fragEntry = "fs_main_premul"
	}
	desc := gpu.PipelineDesc{
		Label:         label,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: fragEntry},
		Layouts:       []*gpu.BindGroupLayout{opts.CameraLayout},
		VertexBuffers: []gpu.VertexBufferLayout{vbLayout},
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: gpu.FrontCCW,
			CullMode:  gpu.CullNone,
		},
		Targets: []gpu.ColorTargetState{{
			Format:    colorFmt,
			Blend:     opts.Blend.BlendState(),
			WriteMask: gpu.ColorWriteAll,
		}},
		SampleCount: opts.SampleCount,
		Retained:    opts.Retained,
	}
	if opts.DepthFormat != gpu.FormatUndefined {
		desc.DepthStencil = &gpu.DepthStencilState{
			Format:       opts.DepthFormat,
			DepthWrite:   opts.DepthWrite,
			DepthCompare: gpu.CompareLessEqual,
		}
	}
	return dev.CreatePipeline(cx, desc)
}

// GPUParticleTrails3DOptions configures [NewGPUParticleTrails3D].
type GPUParticleTrails3DOptions struct {
	Label    string
	Capacity int
	// HDR uses the 40-byte [Trail3DHDRVertexStride] layout with per-vertex intensity.
	HDR      bool
	Retained bool
}

// GPUParticleTrails3D owns a growable dynamic GPU vertex buffer for drawing an [Emitter3D]'s ribbon or tube trails in one draw call.
type GPUParticleTrails3D struct {
	cx       *core.Scope
	dev      *gpu.Device
	vbuf     *gpu.Buffer
	capacity int
	stride   int
	hdr      bool
	verts    uint32
	label    string
	retained bool
	scratch  []byte
}

// NewGPUParticleTrails3D allocates a growable vertex buffer for 3D particle trails on dev, scoped to cx.
func NewGPUParticleTrails3D(cx *core.Scope, dev *gpu.Device, opts GPUParticleTrails3DOptions) (*GPUParticleTrails3D, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "particles: nil device"}
	}
	capWant := opts.Capacity
	if capWant <= 0 {
		capWant = 512
	}
	label := opts.Label
	if label == "" {
		label = "particles3d.trails"
	}
	stride := Trail3DVertexStride
	if opts.HDR {
		stride = Trail3DHDRVertexStride
	}
	vbuf, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + " vertices",
		Size:     uint64(capWant) * uint64(stride),
		Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
		Retained: opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	return &GPUParticleTrails3D{
		cx:       cx,
		dev:      dev,
		vbuf:     vbuf,
		capacity: capWant,
		stride:   stride,
		hdr:      opts.HDR,
		label:    label,
		retained: opts.Retained,
		scratch:  make([]byte, 0, capWant*stride),
	}, nil
}

// Upload packs e's live and fading 3D particle trails (and any sub-emitter trails) and uploads them to the GPU buffer.
func (g *GPUParticleTrails3D) Upload(e *Emitter3D, camPos, camRight, camUp math3d.Vec3) error {
	if !g.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "particles: GPUParticleTrails3D buffer is not valid"}
	}
	if e == nil {
		g.verts = 0
		return nil
	}
	if g.hdr {
		g.scratch = e.AppendTrailHDRVertices(g.scratch[:0], camPos, camRight, camUp)
	} else {
		g.scratch = e.AppendTrailVertices(g.scratch[:0], camPos, camRight, camUp)
	}
	return g.UploadBytes(g.scratch)
}

// UploadBytes uploads pre-packed [Trail3DVertexStride] (or [Trail3DHDRVertexStride] when HDR is enabled) trail vertex bytes to the GPU vertex buffer.
func (g *GPUParticleTrails3D) UploadBytes(data []byte) error {
	if !g.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "particles: GPUParticleTrails3D buffer is not valid"}
	}
	stride := g.stride
	if stride <= 0 {
		stride = Trail3DVertexStride
	}
	if len(data)%stride != 0 {
		return fmt.Errorf("particles: trail vertex byte length %d is not a multiple of %d", len(data), stride)
	}
	n := len(data) / stride
	if n == 0 {
		g.verts = 0
		return nil
	}
	if n > g.capacity {
		newCap := max(n, g.capacity*2)
		next, err := g.dev.CreateBuffer(g.cx, gpu.BufferDesc{
			Label:    g.label + " vertices",
			Size:     uint64(newCap) * uint64(stride),
			Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
			Retained: g.retained,
		})
		if err != nil {
			return err
		}
		_ = g.vbuf.Close()
		g.vbuf = next
		g.capacity = newCap
	}
	g.dev.WriteBuffer(g.vbuf, 0, data)
	g.verts = uint32(n)
	return nil
}

// Draw binds the trail vertex buffer and records one non-indexed triangle-list draw call.
func (g *GPUParticleTrails3D) Draw(pass *gpu.RenderPass) {
	if pass == nil || !g.Valid() || g.verts == 0 {
		return
	}
	pass.SetVertexBuffer(0, g.vbuf, 0)
	pass.Draw(g.verts, 0)
}

// Valid reports whether the underlying GPU buffer is open and belongs to a live device.
func (g *GPUParticleTrails3D) Valid() bool { return g != nil && g.vbuf.Valid() }

// VertexCount returns the number of trail vertices currently uploaded.
func (g *GPUParticleTrails3D) VertexCount() uint32 {
	if g == nil {
		return 0
	}
	return g.verts
}

// Capacity returns the maximum number of vertices the current GPU buffer holds without growing.
func (g *GPUParticleTrails3D) Capacity() int {
	if g == nil {
		return 0
	}
	return g.capacity
}

// ByteSize returns the GPU memory held by the trail vertex buffer.
func (g *GPUParticleTrails3D) ByteSize() uint64 {
	if g == nil || g.vbuf == nil {
		return 0
	}
	return g.vbuf.Size()
}

// Close releases the trail GPU vertex buffer. Safe to call more than once.
func (g *GPUParticleTrails3D) Close() error {
	if g == nil || g.vbuf == nil {
		return nil
	}
	g.verts = 0
	return g.vbuf.Close()
}

func growBytes(dst []byte, extra int) []byte {
	start := len(dst)
	need := start + extra
	if cap(dst) < need {
		newCap := max(need, cap(dst)*2)
		next := make([]byte, need, newCap)
		copy(next, dst)
		return next
	}
	return dst[:need]
}

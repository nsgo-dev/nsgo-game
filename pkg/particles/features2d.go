package particles

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// Attractor2DKind selects the force field type of an [Attractor2D].
type Attractor2DKind uint8

const (
	// Attractor2DPoint pulls particles toward (X, Y) (or repels when Strength < 0) within Radius ("point").
	Attractor2DPoint Attractor2DKind = iota
	// Attractor2DVortex swirls particles clockwise around (X, Y) (or counter-clockwise when Strength < 0) within Radius ("vortex").
	Attractor2DVortex
	// Attractor2DBox pushes particles along Direction inside an oriented Width x Height rectangle centered at (X, Y) ("box").
	Attractor2DBox
	// Attractor2DVectorField accelerates particles using a 2D vector field grid or callback ("vectorField").
	Attractor2DVectorField
)

// String returns the canonical string name of the 2D attractor kind.
func (k Attractor2DKind) String() string {
	switch k {
	case Attractor2DVortex:
		return "vortex"
	case Attractor2DBox:
		return "box"
	case Attractor2DVectorField:
		return "vectorField"
	default:
		return "point"
	}
}

func parseAttractor2DKind(s string) (Attractor2DKind, error) {
	switch s {
	case "", "point":
		return Attractor2DPoint, nil
	case "vortex":
		return Attractor2DVortex, nil
	case "box":
		return Attractor2DBox, nil
	case "vectorField":
		return Attractor2DVectorField, nil
	default:
		return Attractor2DPoint, fmt.Errorf("particles: unknown 2D attractor kind %q", s)
	}
}

// VectorField2D is a serializable regular 2D vector grid sampled bilinearly over [Min, Max].
// Vectors are laid out in row-major order: index = y*SizeX + x.
type VectorField2D struct {
	Min     math2d.Vec2
	Max     math2d.Vec2
	SizeX   int
	SizeY   int
	Vectors []math2d.Vec2
}

func (f *VectorField2D) clone() *VectorField2D {
	if f == nil {
		return nil
	}
	out := *f
	if len(f.Vectors) > 0 {
		out.Vectors = append([]math2d.Vec2(nil), f.Vectors...)
	}
	return &out
}

func (f *VectorField2D) valid() bool {
	if f == nil || f.SizeX < 2 || f.SizeY < 2 {
		return false
	}
	if isBadFloat(f.Min.X) || isBadFloat(f.Min.Y) || isBadFloat(f.Max.X) || isBadFloat(f.Max.Y) {
		return false
	}
	if !(f.Max.X > f.Min.X) || !(f.Max.Y > f.Min.Y) {
		return false
	}
	return f.SizeX <= len(f.Vectors)/f.SizeY
}

func (f *VectorField2D) at(x, y int) math2d.Vec2 {
	v := f.Vectors[y*f.SizeX+x]
	if isBadFloat(v.X) || isBadFloat(v.Y) {
		return math2d.Vec2{}
	}
	return v
}

// Sample bilinearly interpolates the vector field at p.
// It returns (zero, false) when f is invalid or p lies outside [Min, Max].
func (f *VectorField2D) Sample(p math2d.Vec2) (math2d.Vec2, bool) {
	if !f.valid() || isBadFloat(p.X) || isBadFloat(p.Y) {
		return math2d.Vec2{}, false
	}
	if p.X < f.Min.X || p.X > f.Max.X || p.Y < f.Min.Y || p.Y > f.Max.Y {
		return math2d.Vec2{}, false
	}
	ux := clamp01((p.X-f.Min.X)/(f.Max.X-f.Min.X)) * float32(f.SizeX-1)
	uy := clamp01((p.Y-f.Min.Y)/(f.Max.Y-f.Min.Y)) * float32(f.SizeY-1)

	x0 := min(int(ux), f.SizeX-2)
	y0 := min(int(uy), f.SizeY-2)
	tx := ux - float32(x0)
	ty := uy - float32(y0)

	v00 := f.at(x0, y0)
	v10 := f.at(x0+1, y0)
	v01 := f.at(x0, y0+1)
	v11 := f.at(x0+1, y0+1)

	topX := v00.X + (v10.X-v00.X)*tx
	topY := v00.Y + (v10.Y-v00.Y)*tx
	botX := v01.X + (v11.X-v01.X)*tx
	botY := v01.Y + (v11.Y-v01.Y)*tx
	return math2d.Vec2{
		X: topX + (botX-topX)*ty,
		Y: topY + (botY-topY)*ty,
	}, true
}

// Attractor2D applies a world-space 2D force field (point attractor/repulsor, vortex/orbit, box wind, or 2D vector field) to live particles.
type Attractor2D struct {
	// Kind selects the force field shape and behavior.
	Kind Attractor2DKind
	// X and Y are the field's world-space center in points.
	X, Y float32
	// Rotation rotates a box wind or vector-field bounds and direction in radians, clockwise on screen.
	Rotation float32
	// Radius is the influence radius in points for point and vortex fields.
	Radius float32
	// Width and Height are the full extents in points for box wind and optional bounding box for vector fields.
	Width, Height float32
	// Strength scales the acceleration in points per second squared (point: +attracts/-repels; vortex: +clockwise/-counter-clockwise; box: wind strength; vectorField: multiplier).
	Strength float32
	// RadialStrength adds radial pull toward (X, Y) for vortex fields (positive pulls inward, negative pushes outward).
	RadialStrength float32
	// Attenuation is the falloff exponent from center to boundary (>= 0; 0 is constant, 1 is linear).
	Attenuation float32
	// DirectionX and DirectionY set the directional force axis for box wind (and point fields when Directionality > 0); (0, 0) defaults to (+1, 0).
	DirectionX, DirectionY float32
	// Directionality blends radial pull (0) with directional push (1) on point fields, clamped to [0, 1].
	Directionality float32
	// VectorField is an optional serializable 2D vector grid for Attractor2DVectorField.
	VectorField *VectorField2D
	// VectorFieldFn is an optional runtime vector field callback for Attractor2DVectorField. Not serialized.
	VectorFieldFn func(x, y float32) (ax, ay float32)
}

func (a Attractor2D) clone() Attractor2D {
	out := a
	out.VectorField = a.VectorField.clone()
	return out
}

// PointAttractor2D returns a circular point attractor (Strength > 0) or repulsor (Strength < 0) centered at (x, y).
func PointAttractor2D(x, y, radius, strength, attenuation float32) Attractor2D {
	return Attractor2D{
		Kind:        Attractor2DPoint,
		X:           x,
		Y:           y,
		Radius:      radius,
		Strength:    strength,
		Attenuation: attenuation,
	}
}

// VortexAttractor2D returns a circular vortex field centered at (x, y) that swirls particles clockwise for positive strength (counter-clockwise for negative).
func VortexAttractor2D(x, y, radius, strength, attenuation float32) Attractor2D {
	return Attractor2D{
		Kind:        Attractor2DVortex,
		X:           x,
		Y:           y,
		Radius:      radius,
		Strength:    strength,
		Attenuation: attenuation,
	}
}

// BoxWindAttractor2D returns a rectangular wind field centered at (x, y) pushing particles along (dirX, dirY).
func BoxWindAttractor2D(x, y, width, height, dirX, dirY, strength, attenuation float32) Attractor2D {
	return Attractor2D{
		Kind:        Attractor2DBox,
		X:           x,
		Y:           y,
		Width:       width,
		Height:      height,
		DirectionX:  dirX,
		DirectionY:  dirY,
		Strength:    strength,
		Attenuation: attenuation,
	}
}

// VectorFieldAttractor2D returns a 2D vector-field force region backed by field.
// Positive width and height bound and attenuate the region around (x, y); zero extents evaluate field across its full [Min, Max] bounds.
func VectorFieldAttractor2D(x, y, width, height float32, field *VectorField2D, strength float32) Attractor2D {
	return Attractor2D{
		Kind:        Attractor2DVectorField,
		X:           x,
		Y:           y,
		Width:       width,
		Height:      height,
		VectorField: field,
		Strength:    strength,
	}
}

func attFactor2D(normDist, attExp float32) float32 {
	rem := clamp01(1 - normDist)
	if attExp == 0 {
		return 1
	}
	if attExp == 1 {
		return rem
	}
	return float32(math.Pow(float64(rem), float64(attExp)))
}

func unitDir2D(dx, dy, rot float32) (ux, uy float32) {
	ux, uy = 1, 0
	if !isBadFloat(dx) && !isBadFloat(dy) {
		if d := float32(math.Hypot(float64(dx), float64(dy))); d > 1e-6 {
			ux, uy = dx/d, dy/d
		}
	}
	if rot != 0 && !isBadFloat(rot) {
		sn, cs := math.Sincos(float64(rot))
		s, c := float32(sn), float32(cs)
		ux, uy = c*ux-s*uy, s*ux+c*uy
	}
	return ux, uy
}

func (a *Attractor2D) accel(wx, wy float32) (ax, ay float32) {
	if isBadFloat(wx) || isBadFloat(wy) || isBadFloat(a.X) || isBadFloat(a.Y) || isBadFloat(a.Strength) {
		return 0, 0
	}
	attExp := a.Attenuation
	if isBadFloat(attExp) || attExp < 0 {
		attExp = 0
	}

	switch a.Kind {
	case Attractor2DPoint:
		if a.Strength == 0 || !(a.Radius > 0) || isBadFloat(a.Radius) {
			return 0, 0
		}
		dx, dy := a.X-wx, a.Y-wy
		distSq := dx*dx + dy*dy
		if distSq >= a.Radius*a.Radius {
			return 0, 0
		}
		dist := float32(math.Sqrt(float64(distSq)))
		var rx, ry float32
		if dist > 1e-6 {
			rx, ry = dx/dist, dy/dist
		}
		s := a.Strength * attFactor2D(dist/a.Radius, attExp)
		dirWeight := clamp01(a.Directionality)
		if isBadFloat(a.Directionality) {
			dirWeight = 0
		}
		if dirWeight > 0 {
			ux, uy := unitDir2D(a.DirectionX, a.DirectionY, a.Rotation)
			fx := rx*(1-dirWeight) + ux*dirWeight
			fy := ry*(1-dirWeight) + uy*dirWeight
			return fx * s, fy * s
		}
		return rx * s, ry * s

	case Attractor2DVortex:
		radStr := a.RadialStrength
		if isBadFloat(radStr) {
			radStr = 0
		}
		if (a.Strength == 0 && radStr == 0) || !(a.Radius > 0) || isBadFloat(a.Radius) {
			return 0, 0
		}
		dx, dy := wx-a.X, wy-a.Y
		distSq := dx*dx + dy*dy
		if distSq >= a.Radius*a.Radius {
			return 0, 0
		}
		dist := float32(math.Sqrt(float64(distSq)))
		if dist <= 1e-6 {
			return 0, 0
		}
		nx, ny := dx/dist, dy/dist
		// Clockwise tangent in Y-down screen space matches Emitter.TangentialAccel.
		tx, ty := -ny, nx
		att := attFactor2D(dist/a.Radius, attExp)
		tang := a.Strength * att
		rad := radStr * att
		return tx*tang - nx*rad, ty*tang - ny*rad

	case Attractor2DBox:
		if a.Strength == 0 || !(a.Width > 0) || !(a.Height > 0) || isBadFloat(a.Width) || isBadFloat(a.Height) {
			return 0, 0
		}
		hx, hy := a.Width*0.5, a.Height*0.5
		lx, ly := wx-a.X, wy-a.Y
		if a.Rotation != 0 && !isBadFloat(a.Rotation) {
			sn, cs := math.Sincos(float64(-a.Rotation))
			s, c := float32(sn), float32(cs)
			lx, ly = c*lx-s*ly, s*lx+c*ly
		}
		absX := float32(math.Abs(float64(lx)))
		absY := float32(math.Abs(float64(ly)))
		if absX > hx || absY > hy {
			return 0, 0
		}
		normDist := max(absX/hx, absY/hy)
		s := a.Strength * attFactor2D(normDist, attExp)
		ux, uy := unitDir2D(a.DirectionX, a.DirectionY, a.Rotation)
		return ux * s, uy * s

	case Attractor2DVectorField:
		if a.Strength == 0 {
			return 0, 0
		}
		att := float32(1)
		sampleX, sampleY := wx, wy
		hasRot := a.Rotation != 0 && !isBadFloat(a.Rotation)
		var sinR, cosR float32
		lx, ly := wx-a.X, wy-a.Y
		if hasRot {
			sn, cs := math.Sincos(float64(a.Rotation))
			sinR, cosR = float32(sn), float32(cs)
			lx, ly = cosR*lx+sinR*ly, -sinR*lx+cosR*ly
			sampleX, sampleY = a.X+lx, a.Y+ly
		}
		if !isBadFloat(a.Width) && !isBadFloat(a.Height) && a.Width > 0 && a.Height > 0 {
			hx, hy := a.Width*0.5, a.Height*0.5
			absX := float32(math.Abs(float64(lx)))
			absY := float32(math.Abs(float64(ly)))
			if absX > hx || absY > hy {
				return 0, 0
			}
			att = attFactor2D(max(absX/hx, absY/hy), attExp)
		}
		var fx, fy float32
		if a.VectorFieldFn != nil {
			fx, fy = a.VectorFieldFn(wx, wy)
			if isBadFloat(fx) || isBadFloat(fy) {
				return 0, 0
			}
		} else if a.VectorField != nil {
			v, ok := a.VectorField.Sample(math2d.Vec2{X: sampleX, Y: sampleY})
			if !ok {
				return 0, 0
			}
			fx, fy = v.X, v.Y
			if hasRot {
				fx, fy = cosR*fx-sinR*fy, sinR*fx+cosR*fy
			}
		} else {
			return 0, 0
		}
		scale := a.Strength * att
		return fx * scale, fy * scale

	default:
		return 0, 0
	}
}

// VelocityOverLifetime2D adds a per-axis velocity offset evaluated over normalized particle lifetime [0, 1].
type VelocityOverLifetime2D struct {
	// X is the horizontal velocity offset in points per second over normalized age [0, 1].
	X FloatCurve
	// Y is the vertical velocity offset in points per second over normalized age [0, 1].
	Y FloatCurve
	// Space selects whether the velocity offset is in world coordinates (SpaceWorld, default) or emitter-local coordinates (SpaceLocal).
	Space SimulationSpace
}

func (v VelocityOverLifetime2D) active() bool {
	return len(v.X) > 0 || len(v.Y) > 0
}

func (v VelocityOverLifetime2D) clone() VelocityOverLifetime2D {
	out := v
	if len(v.X) > 0 {
		out.X = append(FloatCurve(nil), v.X...)
	}
	if len(v.Y) > 0 {
		out.Y = append(FloatCurve(nil), v.Y...)
	}
	return out
}

// Turbulence2D applies deterministic seeded divergence-free 2D curl-of-value-noise turbulence to live particles.
type Turbulence2D struct {
	// Strength scales the turbulence acceleration in points per second squared; <= 0 disables turbulence.
	Strength float32
	// Scale controls spatial frequency in inverse points; <= 0 defaults to 1.
	Scale float32
	// Speed shifts the noise field smoothly over elapsed time; 0 produces a static deterministic field.
	Speed float32
	// Seed mixes into Emitter.Seed for deterministic field variation.
	Seed uint64
	// Octaves is the number of fractal noise octaves summed (1..8; 0 or 1 uses a single octave).
	Octaves int
	// OctaveScale multiplies the spatial frequency of each successive octave; <= 0 defaults to 2.
	OctaveScale float32
	// OctaveMultiplier multiplies the amplitude of each successive octave; <= 0 defaults to 0.5.
	OctaveMultiplier float32
	// Scroll drifts the noise field in points per second along (X, Y) over elapsed time.
	Scroll math2d.Vec2
}

func (t Turbulence2D) active() bool {
	return t.Strength > 0 && !isBadFloat(t.Strength) && !isBadFloat(t.Scale) && !isBadFloat(t.Speed) &&
		!isBadFloat(t.OctaveScale) && !isBadFloat(t.OctaveMultiplier) &&
		!isBadFloat(t.Scroll.X) && !isBadFloat(t.Scroll.Y)
}

func (t Turbulence2D) accel(wx, wy, elapsed float32, emitterSeed uint64) (ax, ay float32) {
	if !t.active() || isBadFloat(wx) || isBadFloat(wy) || isBadFloat(elapsed) {
		return 0, 0
	}
	scale := t.Scale
	if !(scale > 0) {
		scale = 1
	}
	octaves := t.Octaves
	if octaves <= 1 {
		octaves = 1
	} else if octaves > 8 {
		octaves = 8
	}
	hasScroll := t.Scroll.X != 0 || t.Scroll.Y != 0
	phase := elapsed * t.Speed
	seed := emitterSeed ^ t.Seed ^ pcgStream

	if octaves == 1 && !hasScroll {
		x := wx * scale
		y := wy * scale
		if isBadFloat(x) || isBadFloat(y) || isBadFloat(phase) {
			return 0, 0
		}
		cx, cy := curlValueNoise2D(x, y, phase, seed)
		return cx * t.Strength, cy * t.Strength
	}

	x := wx * scale
	y := wy * scale
	if hasScroll {
		x = (wx + t.Scroll.X*elapsed) * scale
		y = (wy + t.Scroll.Y*elapsed) * scale
	}
	if isBadFloat(x) || isBadFloat(y) || isBadFloat(phase) {
		return 0, 0
	}
	octScale := t.OctaveScale
	if !(octScale > 0) {
		octScale = 2
	}
	octMult := t.OctaveMultiplier
	if !(octMult > 0) {
		octMult = 0.5
	}
	var sumX, sumY float32
	freq := float32(1)
	amp := float32(1)
	for o := range octaves {
		octSeed := seed
		if o > 0 {
			octSeed = seed ^ (uint64(o) * pcgStream)
		}
		cx, cy := curlValueNoise2D(x*freq, y*freq, phase*freq, octSeed)
		sumX += cx * amp
		sumY += cy * amp
		freq *= octScale
		amp *= octMult
	}
	return sumX * t.Strength, sumY * t.Strength
}

// curlValueNoise2D computes a divergence-free 2D curl field (dpsi/dy, -dpsi/dx) from a seeded quintic value-noise potential.
// When phase == 0 it evaluates a 4-corner 2D slice identical to the z=0 plane of the 3D noise potential.
func curlValueNoise2D(x, y, phase float32, seed uint64) (cx, cy float32) {
	if phase == 0 {
		_, gx, gy := valueNoise2DGrad(x, y, seed)
		return gy, -gx
	}
	_, gx, gy, _ := valueNoise3DGrad(x, y, phase, seed)
	return gy, -gx
}

func valueNoise2DGrad(x, y float32, seed uint64) (val, gx, gy float32) {
	ix, fx := noiseFloor(x)
	iy, fy := noiseFloor(y)

	u := fx * fx * fx * (fx*(fx*6-15) + 10)
	v := fy * fy * fy * (fy*(fy*6-15) + 10)
	du := 30 * fx * fx * (fx - 1) * (fx - 1)
	dv := 30 * fy * fy * (fy - 1) * (fy - 1)

	a := hashLattice3D(ix, iy, 0, seed)
	b := hashLattice3D(ix+1, iy, 0, seed)
	c := hashLattice3D(ix, iy+1, 0, seed)
	d := hashLattice3D(ix+1, iy+1, 0, seed)

	k0 := a
	k1 := b - a
	k2 := c - a
	k3 := a - b - c + d

	val = k0 + k1*u + k2*v + k3*u*v
	gx = du * (k1 + k3*v)
	gy = dv * (k2 + k3*u)
	return val, gx, gy
}

// Flipbook2D configures animated frame playback for 2D particles.
//
// In grid mode (Columns > 1 or Rows > 1), each particle subdivides its base atlas frame into a Columns x Rows cell grid in row-major order.
// In sequential mode (Columns <= 1 and Rows <= 1), each particle steps through Frames (or Emitter.Frames when Frames is empty) in order.
// When FPS <= 0, frames span each particle's normalized lifetime [0, 1]; when FPS > 0, frames advance with age at FPS frames per second.
type Flipbook2D struct {
	// Enabled activates sequential playback when Columns/Rows, Frames, FPS, Offset, Loop, and RandomStart are all at their zero values.
	Enabled bool
	// Columns is the horizontal grid cell count; <= 1 means 1 column.
	Columns int
	// Rows is the vertical grid cell count; <= 1 means 1 row.
	Rows int
	// FPS is the playback rate in frames per second; <= 0 maps frames linearly across each particle's lifetime [0, 1].
	FPS float32
	// Offset is the starting frame index offset (>= 0).
	Offset float32
	// Loop wraps frame indices modulo total frames instead of clamping at the last frame.
	Loop bool
	// RandomStart picks a deterministic random starting frame per particle from the emitter's PRNG.
	RandomStart bool
	// Frames is an optional explicit sequence of atlas frames to animate; when empty, sequential mode uses Emitter.Frames.
	Frames []sprite.Frame
	// FrameNames lists atlas frame names for Frames when serialized to YAML/JSON and resolved against Emitter.Atlas.
	FrameNames []string
}

// Active reports whether flipbook animation is enabled on f.
func (f Flipbook2D) Active() bool {
	return f.Enabled || f.Columns > 1 || f.Rows > 1 || len(f.Frames) > 0 || len(f.FrameNames) > 0 || f.FPS > 0 || f.Offset > 0 || f.Loop || f.RandomStart
}

// IsGrid reports whether f subdivides a single frame into a Columns x Rows grid.
func (f Flipbook2D) IsGrid() bool {
	return f.Columns > 1 || f.Rows > 1
}

func (f Flipbook2D) cols() int {
	if f.Columns > 1 {
		return f.Columns
	}
	return 1
}

func (f Flipbook2D) rows() int {
	if f.Rows > 1 {
		return f.Rows
	}
	return 1
}

// GridFrames returns Columns * Rows (at least 1).
func (f Flipbook2D) GridFrames() int {
	c, r := f.cols(), f.rows()
	if c > math.MaxInt/r {
		return math.MaxInt
	}
	return c * r
}

// FrameIndex computes the frame index in [0, totalFrames-1] for a particle at ageSec and normalized age normT in [0, 1].
func (f Flipbook2D) FrameIndex(ageSec, normT float32, startFrame, totalFrames int) int {
	if totalFrames <= 1 {
		return 0
	}
	if isBadFloat(ageSec) || ageSec < 0 {
		ageSec = 0
	}
	offset := f.Offset
	if isBadFloat(offset) || offset < 0 {
		offset = 0
	}
	var raw float64
	if f.FPS > 0 && !isBadFloat(f.FPS) {
		raw = float64(startFrame) + float64(offset) + float64(ageSec)*float64(f.FPS)
	} else {
		raw = float64(startFrame) + float64(offset) + float64(clamp01(normT))*float64(totalFrames)
	}
	if math.IsNaN(raw) || math.IsInf(raw, 0) {
		if f.Loop {
			return 0
		}
		if math.IsInf(raw, 1) {
			return totalFrames - 1
		}
		return 0
	}
	fl := math.Floor(raw)
	if f.Loop {
		rem := math.Mod(fl, float64(totalFrames))
		idx := int(rem)
		if idx < 0 {
			idx += totalFrames
		}
		if idx >= totalFrames {
			idx %= totalFrames
		}
		return idx
	}
	if fl <= 0 {
		return 0
	}
	if fl >= float64(totalFrames-1) {
		return totalFrames - 1
	}
	return int(fl)
}

func (f Flipbook2D) gridCell(base sprite.Frame, idx int) sprite.Frame {
	if !(base.W > 0) || !(base.H > 0) {
		return base
	}
	cols := f.cols()
	rows := f.rows()
	total := f.GridFrames()
	if total <= 1 {
		return base
	}
	if idx < 0 {
		idx = 0
	} else if idx >= total {
		idx = total - 1
	}
	col := idx % cols
	row := idx / cols
	cellW := base.W / float32(cols)
	cellH := base.H / float32(rows)
	if base.Rotated || base.Mesh != nil {
		// SubRect finds a cell's turned part of the image and clips a mesh to it; the grid covers the trimmed rectangle, which starts at the frame's offset.
		return base.SubRect(base.OffsetX+float32(col)*cellW, base.OffsetY+float32(row)*cellH, cellW, cellH)
	}
	return sprite.Frame{
		Name:   base.Name,
		X:      base.X + float32(col)*cellW,
		Y:      base.Y + float32(row)*cellH,
		W:      cellW,
		H:      cellH,
		Width:  cellW,
		Height: cellH,
		FlipX:  base.FlipX,
		FlipY:  base.FlipY,
	}
}

func (f Flipbook2D) clone() Flipbook2D {
	out := f
	if len(f.Frames) > 0 {
		out.Frames = append([]sprite.Frame(nil), f.Frames...)
	}
	if len(f.FrameNames) > 0 {
		out.FrameNames = append([]string(nil), f.FrameNames...)
	}
	return out
}

func blend2DName(op core.CompositeOp) (string, error) {
	switch op {
	case core.CompositeSourceOver:
		return "", nil
	case core.CompositeLighter:
		return "additive", nil
	case core.CompositeMultiply:
		return "multiply", nil
	case core.CompositeScreen:
		return "screen", nil
	default:
		return "", fmt.Errorf("particles: unsupported 2D blend mode %d", op)
	}
}

func parseBlend2D(s string) (core.CompositeOp, error) {
	switch s {
	case "", "alpha":
		return core.CompositeSourceOver, nil
	case "additive":
		return core.CompositeLighter, nil
	case "multiply":
		return core.CompositeMultiply, nil
	case "screen":
		return core.CompositeScreen, nil
	default:
		return core.CompositeSourceOver, fmt.Errorf("particles: unknown 2D blend mode %q", s)
	}
}

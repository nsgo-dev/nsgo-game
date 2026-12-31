package render3d

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
)

// DefaultDeformSlices is the number of bands [TwistMesh], [BendMesh], and [TaperMesh]
// cut a mesh into along its deform axis when Slices is 0.
const DefaultDeformSlices = 16

// MaxDeformSlices is the maximum slice band count accepted by [TwistMesh], [BendMesh],
// [TaperMesh], and [DeformAlongCurve].
const MaxDeformSlices = 256

// DeformAxis selects a primary coordinate axis for mesh modifiers.
type DeformAxis uint8

const (
	// DeformAxisY is the Y axis (default zero value).
	DeformAxisY DeformAxis = iota
	// DeformAxisX is the X axis.
	DeformAxisX
	// DeformAxisZ is the Z axis.
	DeformAxisZ
)

// String returns the canonical lowercase axis name ("x", "y", or "z").
func (a DeformAxis) String() string {
	switch a {
	case DeformAxisX:
		return "x"
	case DeformAxisY:
		return "y"
	case DeformAxisZ:
		return "z"
	default:
		return fmt.Sprintf("DeformAxis(%d)", uint8(a))
	}
}

func (a DeformAxis) index() (int, error) {
	switch a {
	case DeformAxisX:
		return 0, nil
	case DeformAxisY:
		return 1, nil
	case DeformAxisZ:
		return 2, nil
	default:
		return 0, fmt.Errorf("%w: unknown deform axis %s", ErrInvalidMesh, a)
	}
}

// TwistOptions configures [TwistMesh].
type TwistOptions struct {
	// Axis is the axis the mesh twists around (default DeformAxisY).
	Axis DeformAxis
	// Angle is the total twist in radians across the deformed range.
	Angle float32
	// Limits optionally narrows the deformed range as normalized [lo, hi] fractions
	// in [0, 1] with lo < hi (defaults to [0, 1]). Geometry below lo stays fixed;
	// geometry above hi rotates rigidly by Angle.
	Limits *[2]float32
	// Slices is the number of evenly spaced bands to slice the mesh into along Axis
	// before twisting (0 uses DefaultDeformSlices = 16; 1 disables pre-slicing;
	// maximum MaxDeformSlices = 256).
	Slices int
	// Bounds optionally overrides the reference bounds along Axis (defaults to m.Bounds()).
	Bounds *math3d.AABB
}

// BendOptions configures [BendMesh].
type BendOptions struct {
	// Axis is the axis whose span is bent into a circular arc (default DeformAxisY).
	Axis DeformAxis
	// Direction optionally selects the axis the bend curves toward (must differ from Axis).
	// When nil, bends along Y or Z curve toward +X, and bends along X curve toward +Y.
	Direction *DeformAxis
	// Angle is the total arc angle in radians across the deformed range.
	Angle float32
	// Limits optionally narrows the deformed range as normalized [lo, hi] fractions
	// in [0, 1] with lo < hi (defaults to [0, 1]).
	Limits *[2]float32
	// Slices is the number of evenly spaced bands to slice the mesh into along Axis
	// before bending (0 uses DefaultDeformSlices = 16; 1 disables pre-slicing;
	// maximum MaxDeformSlices = 256).
	Slices int
	// Bounds optionally overrides the reference bounds along Axis (defaults to m.Bounds()).
	Bounds *math3d.AABB
}

// TaperOptions configures [TaperMesh].
type TaperOptions struct {
	// Axis is the axis along which the cross-section scales linearly (default DeformAxisY).
	Axis DeformAxis
	// Factor sets the cross-section scale change across the deformed range:
	// at the low limit scale is 1; at the high limit scale is 1 + Factor
	// (for example -1 collapses to a point, 0 is identity).
	Factor float32
	// Limits optionally narrows the deformed range as normalized [lo, hi] fractions
	// in [0, 1] with lo < hi (defaults to [0, 1]).
	Limits *[2]float32
	// Slices is the number of evenly spaced bands to slice the mesh into along Axis
	// before tapering (0 uses DefaultDeformSlices = 16; 1 disables pre-slicing;
	// maximum MaxDeformSlices = 256).
	Slices int
	// Bounds optionally overrides the reference bounds along Axis (defaults to m.Bounds()).
	Bounds *math3d.AABB
}

// CurveOutOfRange selects how [DeformAlongCurve] places vertices whose mapped arc-length
// distance lies outside [0, curve.Length()].
type CurveOutOfRange uint8

const (
	// CurveOutOfRangeExtend extends linearly along the curve's start or end tangent on
	// open curves and wraps periodically on closed curves (default).
	CurveOutOfRangeExtend CurveOutOfRange = iota
	// CurveOutOfRangeClamp clamps the arc-length distance to [0, curve.Length()].
	CurveOutOfRangeClamp
	// CurveOutOfRangeWrap wraps the arc-length distance modulo curve.Length() even on open curves.
	CurveOutOfRangeWrap
)

// CurveDeformOptions configures [DeformAlongCurve].
type CurveDeformOptions struct {
	// Axis selects which local mesh axis maps along the curve's arc length (default DeformAxisY).
	Axis DeformAxis
	// Up sets the initial world-up vector at t=0 for the curve's Rotation-Minimizing Frame.
	// Zero defaults to math3d.Vec3Up().
	Up math3d.Vec3
	// Offset shifts mapped vertices along the curve in arc-length units.
	Offset float32
	// Scale multiplies mapped arc-length distance (0 defaults to 1; negative values are rejected).
	Scale float32
	// FitToCurve stretches or compresses the mesh's span along Axis to match curve.Length()
	// (multiplied by Scale when Scale > 0).
	FitToCurve bool
	// UseRawAxisCoord maps local coordinate 0 directly to Offset instead of aligning
	// Bounds.Min[Axis] to Offset (ignored when FitToCurve is true).
	UseRawAxisCoord bool
	// Twist adds a linear roll in radians around the curve tangent across [0, curve.Length()].
	Twist float32
	// Bank adds a constant roll in radians around the curve tangent along the curve.
	Bank float32
	// OutOfRange controls behavior when mapped arc-length distance lies outside [0, curve.Length()].
	OutOfRange CurveOutOfRange
	// Slices optionally pre-slices the mesh into this many bands along Axis before deforming
	// (0 or 1 performs no pre-slicing; maximum MaxDeformSlices = 256).
	Slices int
	// Bounds optionally overrides the mesh bounds used for origin alignment, FitToCurve, and Slices.
	Bounds *math3d.AABB
}

// SliceMesh returns a copy of m with every triangle crossing the axis-aligned plane
// coord(axis) == plane split along it. Shared triangle edges produce one shared new vertex
// with all attributes (positions, normals, UVs, UV2s, ExtraUVs, tangents, colors, linear
// colors, ExtraColors, custom attributes) linearly interpolated and winding preserved. m is never mutated.
func SliceMesh(m Mesh, axis DeformAxis, plane float32) (Mesh, error) {
	if err := m.Validate(); err != nil {
		return Mesh{}, err
	}
	axisIdx, err := axis.index()
	if err != nil {
		return Mesh{}, err
	}
	if !finite(plane) {
		return Mesh{}, fmt.Errorf("%w: slice plane %v is not finite", ErrInvalidMesh, plane)
	}
	out := cloneMeshFull(m)
	ensureIndexed(&out)
	out = sliceMeshPlaneInPlace(out, axisIdx, plane)
	return out, nil
}

// TwistMesh returns a copy of m twisted smoothly around opts.Axis by opts.Angle radians
// across its deformed range, transforming normals via the inverse-transpose Jacobian cofactor
// and re-orthogonalizing tangents. m is never mutated.
func TwistMesh(m Mesh, opts TwistOptions) (Mesh, error) {
	if !finite(opts.Angle) {
		return Mesh{}, fmt.Errorf("%w: twist angle %v is not finite", ErrInvalidMesh, opts.Angle)
	}
	return applySimpleDeform(m, simpleDeformSpec{
		kind:   simpleDeformTwist,
		axis:   opts.Axis,
		angle:  float64(opts.Angle),
		limits: opts.Limits,
		slices: opts.Slices,
		bounds: opts.Bounds,
	})
}

// BendMesh returns a copy of m bent along opts.Axis into a circular arc of opts.Angle radians
// preserving arc length along the centerline, transforming normals via the inverse-transpose
// Jacobian cofactor and re-orthogonalizing tangents. m is never mutated.
func BendMesh(m Mesh, opts BendOptions) (Mesh, error) {
	if !finite(opts.Angle) {
		return Mesh{}, fmt.Errorf("%w: bend angle %v is not finite", ErrInvalidMesh, opts.Angle)
	}
	return applySimpleDeform(m, simpleDeformSpec{
		kind:   simpleDeformBend,
		axis:   opts.Axis,
		dir:    opts.Direction,
		angle:  float64(opts.Angle),
		limits: opts.Limits,
		slices: opts.Slices,
		bounds: opts.Bounds,
	})
}

// TaperMesh returns a copy of m tapered linearly along opts.Axis by opts.Factor across its
// deformed range, transforming normals via the inverse-transpose Jacobian cofactor and
// re-orthogonalizing tangents. m is never mutated.
func TaperMesh(m Mesh, opts TaperOptions) (Mesh, error) {
	if !finite(opts.Factor) {
		return Mesh{}, fmt.Errorf("%w: taper factor %v is not finite", ErrInvalidMesh, opts.Factor)
	}
	return applySimpleDeform(m, simpleDeformSpec{
		kind:   simpleDeformTaper,
		axis:   opts.Axis,
		factor: float64(opts.Factor),
		limits: opts.Limits,
		slices: opts.Slices,
		bounds: opts.Bounds,
	})
}

type simpleDeformKind uint8

const (
	simpleDeformTwist simpleDeformKind = iota
	simpleDeformBend
	simpleDeformTaper
)

type simpleDeformSpec struct {
	kind   simpleDeformKind
	axis   DeformAxis
	dir    *DeformAxis
	angle  float64
	factor float64
	limits *[2]float32
	slices int
	bounds *math3d.AABB
}

func applySimpleDeform(m Mesh, spec simpleDeformSpec) (Mesh, error) {
	if err := m.Validate(); err != nil {
		return Mesh{}, err
	}
	axisIdx, err := spec.axis.index()
	if err != nil {
		return Mesh{}, err
	}
	if spec.slices < 0 || spec.slices > MaxDeformSlices {
		return Mesh{}, fmt.Errorf("%w: deform slices %d must be in [0, %d]", ErrInvalidMesh, spec.slices, MaxDeformSlices)
	}
	limLo, limHi := 0.0, 1.0
	if spec.limits != nil {
		limLo, limHi = float64(spec.limits[0]), float64(spec.limits[1])
		if math.IsNaN(limLo) || math.IsInf(limLo, 0) || math.IsNaN(limHi) || math.IsInf(limHi, 0) || limLo < 0 || limHi > 1 || !(limLo < limHi) {
			return Mesh{}, fmt.Errorf("%w: deform limits [%v, %v] must satisfy 0 <= lo < hi <= 1", ErrInvalidMesh, spec.limits[0], spec.limits[1])
		}
	}

	dirIdx := 0
	if axisIdx == 0 {
		dirIdx = 1
	}
	if spec.dir != nil {
		d, err := spec.dir.index()
		if err != nil {
			return Mesh{}, err
		}
		if d == axisIdx {
			return Mesh{}, fmt.Errorf("%w: bend direction axis %s must differ from bend axis %s", ErrInvalidMesh, *spec.dir, spec.axis)
		}
		dirIdx = d
	}

	bounds := m.Bounds()
	if spec.bounds != nil {
		bounds = *spec.bounds
		if !finite3(bounds.Min) || !finite3(bounds.Max) {
			return Mesh{}, fmt.Errorf("%w: deform bounds are not finite", ErrInvalidMesh)
		}
	}

	// Identity deform returns an independent deep copy without slicing.
	switch spec.kind {
	case simpleDeformTwist, simpleDeformBend:
		if spec.angle == 0 {
			return cloneMeshFull(m), nil
		}
	case simpleDeformTaper:
		if spec.factor == 0 {
			return cloneMeshFull(m), nil
		}
	}

	lo := float64(vecAxis3(bounds.Min, axisIdx))
	hi := float64(vecAxis3(bounds.Max, axisIdx))
	length := hi - lo
	if !(length > 0) || math.IsNaN(length) || math.IsInf(length, 0) {
		return Mesh{}, fmt.Errorf("%w: deform bounds along axis %s have zero or invalid extent", ErrInvalidMesh, spec.axis)
	}

	slices := spec.slices
	if slices == 0 {
		slices = DefaultDeformSlices
	}

	from := lo + limLo*length
	to := lo + limHi*length
	span := to - from
	if !(span > 0) || math.IsNaN(span) || math.IsInf(span, 0) {
		return Mesh{}, fmt.Errorf("%w: deform limits [%g, %g] collapse span along axis %s", ErrInvalidMesh, limLo, limHi, spec.axis)
	}
	side := (axisIdx + 1) % 3
	other := (axisIdx + 2) % 3

	pointFn := func(p [3]float64) [3]float64 {
		u := p[axisIdx]
		clamped := min(max(u, from), to)
		t := (clamped - from) / span
		switch spec.kind {
		case simpleDeformTwist:
			s, c := math.Sincos(spec.angle * t)
			a, b := p[side], p[other]
			p[side], p[other] = a*c-b*s, a*s+b*c
		case simpleDeformTaper:
			k := 1 + spec.factor*t
			p[side] *= k
			p[other] *= k
		case simpleDeformBend:
			// The deformed range becomes a circular arc of radius r that keeps its length,
			// starting at from and curving toward +dir; beyond the range the mesh follows
			// the arc's end tangent. Using 2*r*sin^2(phi/2) + w*cos(phi) avoids catastrophic
			// cancellation in r - (r-w)*cos(phi) when angle is very small.
			r := span / spec.angle
			phi := spec.angle * t
			s, c := math.Sincos(phi)
			sinHalf := math.Sin(0.5 * phi)
			w := p[dirIdx]
			p[dirIdx] = 2*r*sinHalf*sinHalf + w*c
			p[axisIdx] = from + r*s - w*s
			if extra := u - clamped; extra != 0 {
				p[dirIdx] += extra * s
				p[axisIdx] += extra * c
			}
		}
		return p
	}

	out := cloneMeshFull(m)
	ensureIndexed(&out)
	for k := 1; k < slices; k++ {
		out = sliceMeshPlaneInPlace(out, axisIdx, float32(lo+length*float64(k)/float64(slices)))
	}

	h := length * 1e-4
	for i, p := range out.Positions {
		v := [3]float64{float64(p.X), float64(p.Y), float64(p.Z)}
		out.Positions[i] = vec3From64(pointFn(v))
		if len(out.Normals) == 0 && len(out.Tangents) == 0 {
			continue
		}
		var jac [3][3]float64
		for c := range 3 {
			a, b := v, v
			a[c] += h
			b[c] -= h
			pa, pb := pointFn(a), pointFn(b)
			for r := range 3 {
				jac[r][c] = (pa[r] - pb[r]) / (2 * h)
			}
		}
		var n [3]float64
		if len(out.Normals) > 0 {
			nv := out.Normals[i]
			n = transformNormalCofactor(jac, [3]float64{float64(nv.X), float64(nv.Y), float64(nv.Z)})
			out.Normals[i] = vec3From64(n)
		}
		if len(out.Tangents) > 0 {
			t := out.Tangents[i]
			tIn := [3]float64{float64(t.X), float64(t.Y), float64(t.Z)}
			tv := mulMat3x3(jac, tIn)
			if tv, ok := orthogonalizeUnitTangent(tv, tIn, n, len(out.Normals) > 0); ok {
				out.Tangents[i] = math3d.Vec4{X: float32(tv[0]), Y: float32(tv[1]), Z: float32(tv[2]), W: t.W}
			}
		}
	}
	return out, nil
}

// DeformAlongCurve bends a copy of m along an open or closed [math3d.Curve3D] using
// arc-length parameterization and Rotation-Minimizing Frames (parallel transport, avoiding
// Frenet torsion flips on inflection points, with closed-curve holonomy closure).
// Vertex normals are transformed by the inverse-transpose Jacobian cofactor and tangents
// are transformed by the Jacobian and re-orthogonalized. m is never mutated.
func DeformAlongCurve(m Mesh, curve math3d.Curve3D, opts CurveDeformOptions) (Mesh, error) {
	if err := m.Validate(); err != nil {
		return Mesh{}, err
	}
	if curve == nil {
		return Mesh{}, fmt.Errorf("%w: nil curve", ErrInvalidMesh)
	}
	axisIdx, err := opts.Axis.index()
	if err != nil {
		return Mesh{}, err
	}
	if opts.OutOfRange > CurveOutOfRangeWrap {
		return Mesh{}, fmt.Errorf("%w: unknown curve out-of-range mode %d", ErrInvalidMesh, opts.OutOfRange)
	}
	if !finite(opts.Offset) || !finite(opts.Scale) || !finite(opts.Twist) || !finite(opts.Bank) || !finite3(opts.Up) {
		return Mesh{}, fmt.Errorf("%w: non-finite curve deform option", ErrInvalidMesh)
	}
	if opts.Scale < 0 {
		return Mesh{}, fmt.Errorf("%w: curve deform scale %v must be >= 0", ErrInvalidMesh, opts.Scale)
	}
	if opts.Slices < 0 || opts.Slices > MaxDeformSlices {
		return Mesh{}, fmt.Errorf("%w: curve deform slices %d must be in [0, %d]", ErrInvalidMesh, opts.Slices, MaxDeformSlices)
	}

	curveLen32 := curve.Length()
	if !finite(curveLen32) || !(curveLen32 > 1e-6) {
		return Mesh{}, fmt.Errorf("%w: degenerate curve with length %v", ErrInvalidMesh, curveLen32)
	}
	curveLen := float64(curveLen32)

	// Probe curve endpoints and midpoint to catch degenerate/non-finite curves early.
	for _, probeT := range [3]float32{0, 0.5, 1} {
		p := curve.Point(probeT)
		t := curve.Tangent(probeT)
		if !finite3(p) || !finite3(t) {
			return Mesh{}, fmt.Errorf("%w: curve produced non-finite evaluation at t=%v", ErrInvalidMesh, probeT)
		}
	}
	if curve.Tangent(0).LenSq() < 1e-12 && curve.Tangent(0.5).LenSq() < 1e-12 {
		return Mesh{}, fmt.Errorf("%w: curve has zero tangent", ErrInvalidMesh)
	}

	bounds := m.Bounds()
	if opts.Bounds != nil {
		bounds = *opts.Bounds
		if !finite3(bounds.Min) || !finite3(bounds.Max) {
			return Mesh{}, fmt.Errorf("%w: curve deform bounds are not finite", ErrInvalidMesh)
		}
		if bounds.Min.X > bounds.Max.X || bounds.Min.Y > bounds.Max.Y || bounds.Min.Z > bounds.Max.Z {
			return Mesh{}, fmt.Errorf("%w: curve deform bounds are inverted", ErrInvalidMesh)
		}
	}
	lo := float64(vecAxis3(bounds.Min, axisIdx))
	hi := float64(vecAxis3(bounds.Max, axisIdx))
	meshSpan := hi - lo

	scale := float64(opts.Scale)
	if scale == 0 {
		scale = 1
	}

	var origin float64
	var dsDv float64
	if opts.FitToCurve {
		if !(meshSpan > 0) || math.IsNaN(meshSpan) || math.IsInf(meshSpan, 0) {
			return Mesh{}, fmt.Errorf("%w: FitToCurve requires positive mesh extent along axis %s", ErrInvalidMesh, opts.Axis)
		}
		origin = lo
		dsDv = (curveLen / meshSpan) * scale
	} else {
		if !opts.UseRawAxisCoord {
			origin = lo
		}
		dsDv = scale
	}

	worldUp := opts.Up
	if worldUp.LenSq() < 1e-12 {
		worldUp = math3d.Vec3Up()
	}
	closed := curve.Closed()
	offset := float64(opts.Offset)
	twist := float64(opts.Twist)
	bank := float64(opts.Bank)

	type curveBasis struct {
		pos [3]float64
		// cols[0], cols[1], cols[2] are the deformed local X, Y, Z basis vectors
		// arranged in right-handed order (det == +1).
		cols [3][3]float64
	}

	// evalBasis evaluates the curve frame and right-handed local-to-world basis at arc-length s.
	evalBasis := func(s float64) curveBasis {
		var frame math3d.CurveFrame
		var pos math3d.Vec3
		sAngle := s

		switch {
		case opts.OutOfRange == CurveOutOfRangeWrap || (closed && opts.OutOfRange == CurveOutOfRangeExtend):
			sw := wrapArcLength(s, curveLen)
			t := curve.DistanceToT(float32(sw))
			frame = curve.FrameAt(t, worldUp)
			pos = frame.Position
			if closed {
				// Keep twist continuous across s=0 and s=curveLen on closed loops even when Twist != 2*k*pi.
				sAngle = s
			} else {
				sAngle = sw
			}
		case opts.OutOfRange == CurveOutOfRangeClamp:
			sc := min(max(s, 0), curveLen)
			t := curve.DistanceToT(float32(sc))
			frame = curve.FrameAt(t, worldUp)
			pos = frame.Position
			sAngle = sc
		default: // open curve, CurveOutOfRangeExtend
			switch {
			case s < 0:
				frame = curve.FrameAt(0, worldUp)
				pos = frame.Position.Add(frame.Tangent.Scale(float32(s)))
				sAngle = 0
			case s > curveLen:
				frame = curve.FrameAt(1, worldUp)
				pos = frame.Position.Add(frame.Tangent.Scale(float32(s - curveLen)))
				sAngle = curveLen
			default:
				t := curve.DistanceToT(float32(s))
				frame = curve.FrameAt(t, worldUp)
				pos = frame.Position
				sAngle = s
			}
		}

		T := [3]float64{float64(frame.Tangent.X), float64(frame.Tangent.Y), float64(frame.Tangent.Z)}
		U := [3]float64{float64(frame.Up.X), float64(frame.Up.Y), float64(frame.Up.Z)}
		R := [3]float64{float64(frame.Right.X), float64(frame.Right.Y), float64(frame.Right.Z)}

		if bank != 0 || twist != 0 {
			phi := bank + twist*(sAngle/curveLen)
			sinP, cosP := math.Sincos(phi)
			uRot := [3]float64{
				U[0]*cosP + R[0]*sinP,
				U[1]*cosP + R[1]*sinP,
				U[2]*cosP + R[2]*sinP,
			}
			rRot := [3]float64{
				R[0]*cosP - U[0]*sinP,
				R[1]*cosP - U[1]*sinP,
				R[2]*cosP - U[2]*sinP,
			}
			U, R = uRot, rRot
		}

		// Right-handed basis mapping matching straight-line identity along each axis:
		//   AxisX: X->T,  Y->U, Z->R  (det [T, U, R] = +1)
		//   AxisY: X->R,  Y->T, Z->U  (det [R, T, U] = +1)
		//   AxisZ: X->-R, Y->U, Z->T  (det [-R, U, T] = +1)
		var cols [3][3]float64
		switch axisIdx {
		case 0:
			cols = [3][3]float64{T, U, R}
		case 1:
			cols = [3][3]float64{R, T, U}
		default:
			negR := [3]float64{-R[0], -R[1], -R[2]}
			cols = [3][3]float64{negR, U, T}
		}

		return curveBasis{
			pos:  [3]float64{float64(pos.X), float64(pos.Y), float64(pos.Z)},
			cols: cols,
		}
	}

	c1 := (axisIdx + 1) % 3
	c2 := (axisIdx + 2) % 3

	placePoint := func(b curveBasis, cross1, cross2 float64) [3]float64 {
		e1, e2 := b.cols[c1], b.cols[c2]
		return [3]float64{
			b.pos[0] + cross1*e1[0] + cross2*e2[0],
			b.pos[1] + cross1*e1[1] + cross2*e2[1],
			b.pos[2] + cross1*e1[2] + cross2*e2[2],
		}
	}

	out := cloneMeshFull(m)
	ensureIndexed(&out)
	if opts.Slices > 1 && meshSpan > 0 {
		for k := 1; k < opts.Slices; k++ {
			out = sliceMeshPlaneInPlace(out, axisIdx, float32(lo+meshSpan*float64(k)/float64(opts.Slices)))
		}
	}

	h := min(curveLen*1e-4, 1e-3)
	if h < curveLen*1e-6 {
		h = curveLen * 1e-6
	}

	for i, p := range out.Positions {
		v := [3]float64{float64(p.X), float64(p.Y), float64(p.Z)}
		var s float64
		if opts.FitToCurve {
			// Normalize before scaling so the far end of the span lands exactly on curveLen; (v-lo)*(curveLen/meshSpan) can overshoot it by an ulp, which CurveOutOfRangeWrap would wrap to the curve start.
			s = (v[axisIdx]-origin)/meshSpan*curveLen*scale + offset
		} else {
			s = (v[axisIdx]-origin)*dsDv + offset
		}
		cross1, cross2 := v[c1], v[c2]

		b := evalBasis(s)
		deformedPos := placePoint(b, cross1, cross2)
		out.Positions[i] = vec3From64(deformedPos)

		if len(out.Normals) == 0 && len(out.Tangents) == 0 {
			continue
		}

		// Cross-section partial derivatives are exact analytically (b.cols[c1], b.cols[c2]).
		// Primary-axis partial derivative uses finite difference in arc-length s to capture
		// tangent, curvature stretching, and frame twist simultaneously without crossing
		// open-curve endpoints or wrap seams.
		clampStencil := func(sc float64) (float64, float64) {
			switch {
			case sc <= h:
				return 0, min(2*h, curveLen)
			case sc >= curveLen-h:
				return max(0, curveLen-2*h), curveLen
			default:
				return sc - h, sc + h
			}
		}

		var dFdvAxis [3]float64
		if !closed && opts.OutOfRange == CurveOutOfRangeExtend && (s < 0 || s > curveLen) {
			// Linear tangent extension outside an open curve has exact derivative dsDv * Tangent.
			dFdvAxis = [3]float64{
				b.cols[axisIdx][0] * dsDv,
				b.cols[axisIdx][1] * dsDv,
				b.cols[axisIdx][2] * dsDv,
			}
		} else {
			var sLo, sHi float64
			switch {
			case opts.OutOfRange == CurveOutOfRangeClamp:
				sLo, sHi = clampStencil(min(max(s, 0), curveLen))
			case !closed && opts.OutOfRange == CurveOutOfRangeWrap:
				sLo, sHi = clampStencil(wrapArcLength(s, curveLen))
			case !closed && opts.OutOfRange == CurveOutOfRangeExtend:
				sLo, sHi = clampStencil(s)
			default: // closed curve with Extend or Wrap: smooth periodic curve and unwrapped twist angle
				sLo, sHi = s-h, s+h
			}

			pHi := placePoint(evalBasis(sHi), cross1, cross2)
			pLo := placePoint(evalBasis(sLo), cross1, cross2)
			invDelta := dsDv / (sHi - sLo)
			dFdvAxis = [3]float64{
				(pHi[0] - pLo[0]) * invDelta,
				(pHi[1] - pLo[1]) * invDelta,
				(pHi[2] - pLo[2]) * invDelta,
			}
		}

		// Build column-indexed Jacobian jac[row][col].
		var jac [3][3]float64
		for r := range 3 {
			jac[r][axisIdx] = dFdvAxis[r]
			jac[r][c1] = b.cols[c1][r]
			jac[r][c2] = b.cols[c2][r]
		}

		var n [3]float64
		if len(out.Normals) > 0 {
			nv := out.Normals[i]
			nIn := [3]float64{float64(nv.X), float64(nv.Y), float64(nv.Z)}
			// Fallback to rigid frame rotation if the Jacobian collapses at a tight bend center.
			n = transformNormalCofactorWithFallback(jac, nIn, b.cols)
			out.Normals[i] = vec3From64(n)
		}
		if len(out.Tangents) > 0 {
			t := out.Tangents[i]
			tIn := [3]float64{float64(t.X), float64(t.Y), float64(t.Z)}
			tv := mulMat3x3(jac, tIn)
			tFrame := mulCols3x3(b.cols, tIn)
			if tv, ok := orthogonalizeUnitTangent(tv, tFrame, n, len(out.Normals) > 0); ok {
				out.Tangents[i] = math3d.Vec4{X: float32(tv[0]), Y: float32(tv[1]), Z: float32(tv[2]), W: t.W}
			}
		}
	}

	return out, nil
}

func wrapArcLength(s, length float64) float64 {
	if s == length {
		return length
	}
	if s < 0 || s > length {
		w := math.Mod(s, length)
		if w < 0 {
			w += length
		}
		return w
	}
	return s
}

func ensureIndexed(m *Mesh) {
	if len(m.Indices) != 0 {
		return
	}
	m.Indices = make([]uint32, len(m.Positions)/3*3)
	for i := range m.Indices {
		m.Indices[i] = uint32(i)
	}
}

func sliceMeshPlaneInPlace(mesh Mesh, axis int, at float32) Mesh {
	eps := float32(1e-6) * max(1, abs32f(at))
	side := func(i uint32) int {
		d := vecAxis3(mesh.Positions[i], axis) - at
		switch {
		case d > eps:
			return 1
		case d < -eps:
			return -1
		}
		return 0
	}
	type edgeKey struct{ a, b uint32 }
	cut := make(map[edgeKey]uint32)
	split := func(a, b uint32) uint32 {
		if a > b {
			a, b = b, a
		}
		if v, ok := cut[edgeKey{a, b}]; ok {
			return v
		}
		pa, pb := vecAxis3(mesh.Positions[a], axis), vecAxis3(mesh.Positions[b], axis)
		f := float32((float64(at) - float64(pa)) / (float64(pb) - float64(pa)))
		v := appendLerpMeshVertex(&mesh, a, b, f)
		cut[edgeKey{a, b}] = v
		return v
	}
	idx := mesh.Indices
	out := make([]uint32, 0, len(idx))
	for t := 0; t+2 < len(idx); t += 3 {
		v := [3]uint32{idx[t], idx[t+1], idx[t+2]}
		s := [3]int{side(v[0]), side(v[1]), side(v[2])}
		pos, neg := 0, 0
		for _, x := range s {
			if x > 0 {
				pos++
			} else if x < 0 {
				neg++
			}
		}
		if pos == 0 || neg == 0 {
			out = append(out, v[0], v[1], v[2])
			continue
		}
		// Rotate triangle preserving winding so v0 is the vertex on the plane,
		// or else the lone vertex on its side.
		onPlane := pos+neg == 2
		for range 2 {
			if (onPlane && s[0] == 0) || (!onPlane && s[0] != s[1] && s[0] != s[2]) {
				break
			}
			v = [3]uint32{v[1], v[2], v[0]}
			s = [3]int{s[1], s[2], s[0]}
		}
		if s[0] == 0 {
			p12 := split(v[1], v[2])
			out = append(out, v[0], v[1], p12, v[0], p12, v[2])
			continue
		}
		p01, p02 := split(v[0], v[1]), split(v[0], v[2])
		out = append(out, v[0], p01, p02, p01, v[1], v[2], p01, v[2], p02)
	}
	if len(out) != len(idx) {
		mesh.Faces = nil
	}
	mesh.Indices = out
	return mesh
}

func appendLerpMeshVertex(mesh *Mesh, a, b uint32, f float32) uint32 {
	lerp := func(x, y float32) float32 { return x + (y-x)*f }
	lerp3 := func(x, y math3d.Vec3) math3d.Vec3 {
		return math3d.Vec3{X: lerp(x.X, y.X), Y: lerp(x.Y, y.Y), Z: lerp(x.Z, y.Z)}
	}
	lerp2 := func(x, y math3d.Vec2) math3d.Vec2 {
		return math3d.Vec2{X: lerp(x.X, y.X), Y: lerp(x.Y, y.Y)}
	}
	i := uint32(len(mesh.Positions))
	mesh.Positions = append(mesh.Positions, lerp3(mesh.Positions[a], mesh.Positions[b]))
	if len(mesh.Normals) > 0 {
		n := lerp3(mesh.Normals[a], mesh.Normals[b])
		if v, ok := normalize3d([3]float64{float64(n.X), float64(n.Y), float64(n.Z)}); ok {
			n = vec3From64(v)
		} else {
			n = mesh.Normals[a]
		}
		mesh.Normals = append(mesh.Normals, n)
	}
	if len(mesh.UVs) > 0 {
		mesh.UVs = append(mesh.UVs, lerp2(mesh.UVs[a], mesh.UVs[b]))
	}
	if len(mesh.UV2s) > 0 {
		mesh.UV2s = append(mesh.UV2s, lerp2(mesh.UV2s[a], mesh.UV2s[b]))
	}
	for k, set := range mesh.ExtraUVs {
		if len(set) > 0 {
			mesh.ExtraUVs[k] = append(set, lerp2(set[a], set[b]))
		}
	}
	if len(mesh.Tangents) > 0 {
		ta, tb := mesh.Tangents[a], mesh.Tangents[b]
		t := math3d.Vec4{X: lerp(ta.X, tb.X), Y: lerp(ta.Y, tb.Y), Z: lerp(ta.Z, tb.Z), W: ta.W}
		if v, ok := normalize3d([3]float64{float64(t.X), float64(t.Y), float64(t.Z)}); ok {
			t.X, t.Y, t.Z = float32(v[0]), float32(v[1]), float32(v[2])
		} else {
			t = ta
		}
		mesh.Tangents = append(mesh.Tangents, t)
	}
	if len(mesh.Colors) > 0 {
		ca, cb := uint32(mesh.Colors[a]), uint32(mesh.Colors[b])
		var c uint32
		for shift := 0; shift < 32; shift += 8 {
			x, y := float32(ca>>shift&0xff), float32(cb>>shift&0xff)
			c |= uint32(min(max(lerp(x, y)+0.5, 0), 255)) << shift
		}
		mesh.Colors = append(mesh.Colors, core.Color(c))
	}
	if len(mesh.LinearColors) > 0 {
		ca, cb := mesh.LinearColors[a], mesh.LinearColors[b]
		mesh.LinearColors = append(mesh.LinearColors, math3d.Vec4{
			X: lerp(ca.X, cb.X),
			Y: lerp(ca.Y, cb.Y),
			Z: lerp(ca.Z, cb.Z),
			W: lerp(ca.W, cb.W),
		})
	}
	for k, set := range mesh.ExtraColors {
		if len(set) > 0 {
			ca, cb := set[a], set[b]
			mesh.ExtraColors[k] = append(set, math3d.Vec4{
				X: lerp(ca.X, cb.X),
				Y: lerp(ca.Y, cb.Y),
				Z: lerp(ca.Z, cb.Z),
				W: lerp(ca.W, cb.W),
			})
		}
	}
	for name, attr := range mesh.Custom {
		c := attr.Components
		for k := range c {
			attr.Data = append(attr.Data, lerp(attr.Data[int(a)*c+k], attr.Data[int(b)*c+k]))
		}
		mesh.Custom[name] = attr
	}
	return i
}

// cloneMeshFull returns an independent deep copy of m sharing no slices or maps.
func cloneMeshFull(m Mesh) Mesh {
	var extraUVs [][]math3d.Vec2
	if len(m.ExtraUVs) > 0 {
		extraUVs = make([][]math3d.Vec2, len(m.ExtraUVs))
		for i, set := range m.ExtraUVs {
			if len(set) > 0 {
				extraUVs[i] = append([]math3d.Vec2(nil), set...)
			}
		}
	}
	var extraColors [][]math3d.Vec4
	if len(m.ExtraColors) > 0 {
		extraColors = make([][]math3d.Vec4, len(m.ExtraColors))
		for i, set := range m.ExtraColors {
			if len(set) > 0 {
				extraColors[i] = append([]math3d.Vec4(nil), set...)
			}
		}
	}
	var custom map[string]VertexAttribute
	if len(m.Custom) > 0 {
		custom = make(map[string]VertexAttribute, len(m.Custom))
		for name, attr := range m.Custom {
			custom[name] = VertexAttribute{
				Format:     attr.Format,
				Components: attr.Components,
				Data:       append([]float32(nil), attr.Data...),
			}
		}
	}
	return Mesh{
		Positions:    append([]math3d.Vec3(nil), m.Positions...),
		Normals:      append([]math3d.Vec3(nil), m.Normals...),
		UVs:          append([]math3d.Vec2(nil), m.UVs...),
		Indices:      append([]uint32(nil), m.Indices...),
		Colors:       append([]core.Color(nil), m.Colors...),
		LinearColors: append([]math3d.Vec4(nil), m.LinearColors...),
		Tangents:     append([]math3d.Vec4(nil), m.Tangents...),
		UV2s:         append([]math3d.Vec2(nil), m.UV2s...),
		ExtraUVs:     extraUVs,
		ExtraColors:  extraColors,
		Custom:       custom,
		Faces:        append([]uint32(nil), m.Faces...),
	}
}

func transformNormalCofactor(jac [3][3]float64, n [3]float64) [3]float64 {
	c0 := [3]float64{jac[0][0], jac[1][0], jac[2][0]}
	c1 := [3]float64{jac[0][1], jac[1][1], jac[2][1]}
	c2 := [3]float64{jac[0][2], jac[1][2], jac[2][2]}
	k0, k1, k2 := cross3d(c1, c2), cross3d(c2, c0), cross3d(c0, c1)
	out := [3]float64{
		k0[0]*n[0] + k1[0]*n[1] + k2[0]*n[2],
		k0[1]*n[0] + k1[1]*n[1] + k2[1]*n[2],
		k0[2]*n[0] + k1[2]*n[1] + k2[2]*n[2],
	}
	if v, ok := normalize3d(out); ok {
		return v
	}
	return n
}

func transformNormalCofactorWithFallback(jac [3][3]float64, n [3]float64, cols [3][3]float64) [3]float64 {
	c0 := [3]float64{jac[0][0], jac[1][0], jac[2][0]}
	c1 := [3]float64{jac[0][1], jac[1][1], jac[2][1]}
	c2 := [3]float64{jac[0][2], jac[1][2], jac[2][2]}
	k0, k1, k2 := cross3d(c1, c2), cross3d(c2, c0), cross3d(c0, c1)
	out := [3]float64{
		k0[0]*n[0] + k1[0]*n[1] + k2[0]*n[2],
		k0[1]*n[0] + k1[1]*n[1] + k2[1]*n[2],
		k0[2]*n[0] + k1[2]*n[1] + k2[2]*n[2],
	}
	if v, ok := normalize3d(out); ok {
		return v
	}
	rot := [3]float64{
		cols[0][0]*n[0] + cols[1][0]*n[1] + cols[2][0]*n[2],
		cols[0][1]*n[0] + cols[1][1]*n[1] + cols[2][1]*n[2],
		cols[0][2]*n[0] + cols[1][2]*n[1] + cols[2][2]*n[2],
	}
	if v, ok := normalize3d(rot); ok {
		return v
	}
	return n
}

func vecAxis3(v math3d.Vec3, axis int) float32 {
	switch axis {
	case 0:
		return v.X
	case 2:
		return v.Z
	default:
		return v.Y
	}
}

func vec3From64(v [3]float64) math3d.Vec3 {
	return math3d.Vec3{X: float32(v[0]), Y: float32(v[1]), Z: float32(v[2])}
}

func abs32f(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func dot3d(a, b [3]float64) float64 {
	return a[0]*b[0] + a[1]*b[1] + a[2]*b[2]
}

func cross3d(a, b [3]float64) [3]float64 {
	return [3]float64{
		a[1]*b[2] - a[2]*b[1],
		a[2]*b[0] - a[0]*b[2],
		a[0]*b[1] - a[1]*b[0],
	}
}

func mulMat3x3(m [3][3]float64, v [3]float64) [3]float64 {
	return [3]float64{
		m[0][0]*v[0] + m[0][1]*v[1] + m[0][2]*v[2],
		m[1][0]*v[0] + m[1][1]*v[1] + m[1][2]*v[2],
		m[2][0]*v[0] + m[2][1]*v[1] + m[2][2]*v[2],
	}
}

func mulCols3x3(cols [3][3]float64, v [3]float64) [3]float64 {
	return [3]float64{
		cols[0][0]*v[0] + cols[1][0]*v[1] + cols[2][0]*v[2],
		cols[0][1]*v[0] + cols[1][1]*v[1] + cols[2][1]*v[2],
		cols[0][2]*v[0] + cols[1][2]*v[1] + cols[2][2]*v[2],
	}
}

func orthogonalizeUnitTangent(tv, fallbackVec, n [3]float64, hasNormal bool) ([3]float64, bool) {
	proj := func(v [3]float64) ([3]float64, bool) {
		if hasNormal {
			d := dot3d(v, n)
			v = [3]float64{v[0] - n[0]*d, v[1] - n[1]*d, v[2] - n[2]*d}
		}
		return normalize3d(v)
	}
	if v, ok := proj(tv); ok {
		return v, true
	}
	if v, ok := proj(fallbackVec); ok {
		return v, true
	}
	if hasNormal {
		ref := [3]float64{1, 0, 0}
		if math.Abs(n[0]) > 0.9 {
			ref = [3]float64{0, 1, 0}
		}
		if v, ok := normalize3d(cross3d(n, ref)); ok {
			return v, true
		}
	}
	return tv, false
}

func normalize3d(v [3]float64) ([3]float64, bool) {
	l := math.Sqrt(dot3d(v, v))
	if !(l > 1e-12) || math.IsNaN(l) || math.IsInf(l, 0) {
		return v, false
	}
	return [3]float64{v[0] / l, v[1] / l, v[2] / l}, true
}

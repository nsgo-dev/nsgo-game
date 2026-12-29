package math3d

import (
	"errors"
	"fmt"
	"math"
	"slices"
)

// Compile-time interface check.
var _ Curve3D = (*NURBSCurve)(nil)

// vec4f64 stores a homogeneous 3D control point (w*x, w*y, w*z, w) in float64.
type vec4f64 struct {
	x, y, z, w float64
}

// validateKnots validates a NURBS knot vector of expected length n + degree + 1
// and returns a float64 copy along with the active domain [uMin, uMax].
func validateKnots(name string, degree, n int, knots []float32) ([]float64, float64, float64, error) {
	if degree < 1 {
		return nil, 0, 0, fmt.Errorf("math3d: %s degree must be >= 1, got %d", name, degree)
	}
	if n < degree+1 {
		return nil, 0, 0, fmt.Errorf("math3d: %s requires at least degree+1 (%d) control points, got %d", name, degree+1, n)
	}
	wantKnots := n + degree + 1
	if len(knots) != wantKnots {
		return nil, 0, 0, fmt.Errorf("math3d: %s requires %d knots (len(controlPoints)+degree+1), got %d", name, wantKnots, len(knots))
	}
	out := make([]float64, len(knots))
	for i, k := range knots {
		if !isFinite32(k) {
			return nil, 0, 0, fmt.Errorf("math3d: %s knot[%d] must be finite", name, i)
		}
		kf := float64(k)
		if i > 0 && kf < out[i-1] {
			return nil, 0, 0, fmt.Errorf("math3d: %s knots must be non-decreasing (knot[%d]=%v < knot[%d]=%v)", name, i, k, i-1, knots[i-1])
		}
		out[i] = kf
	}
	uMin := out[degree]
	uMax := out[n]
	if !(uMin < uMax) {
		return nil, 0, 0, fmt.Errorf("math3d: %s active domain [%v, %v] must be non-empty", name, uMin, uMax)
	}
	return out, uMin, uMax, nil
}

// findKnotSpan returns the knot span index span in [p, n-1] for parameter u in
// [U[p], U[n]] such that U[span] < U[span+1] and (for interior u)
// U[span] <= u < U[span+1]. At endpoints u <= U[p] or u >= U[n], it returns the
// first or last non-empty span so Cox-de Boor denominators are strictly positive.
func findKnotSpan(n, p int, u float64, U []float64) int {
	if u <= U[p] {
		span := p
		for span < n-1 && U[span+1] <= U[p] {
			span++
		}
		return span
	}
	if u >= U[n] {
		span := n - 1
		for span > p && U[span] >= U[n] {
			span--
		}
		return span
	}
	lo := p
	hi := n
	mid := int(uint(lo+hi) >> 1)
	for u < U[mid] || u >= U[mid+1] {
		if u < U[mid] {
			hi = mid
		} else {
			lo = mid
		}
		mid = int(uint(lo+hi) >> 1)
	}
	return mid
}

const nurbsStackCap = 8 // stack-backed scratch for degrees <= 7 (zero allocs)

// basisFuns1 evaluates the p+1 non-vanishing B-spline basis functions N_{span-p+r, p}(u)
// into n0[0..p] and, if n1 != nil, their first derivatives dN/du into n1[0..p]
// using Cox-de Boor recursion in float64 (Piegl & Tiller, Algorithms A2.2 & Eq. 2.9).
func basisFuns1(span int, u float64, p int, U []float64, n0, n1 []float64) {
	var leftStack, rightStack, prevStack [nurbsStackCap]float64
	var left, right, prev []float64
	if p+1 <= nurbsStackCap {
		left = leftStack[:p+1]
		right = rightStack[:p+1]
		prev = prevStack[:p+1]
	} else {
		left = make([]float64, p+1)
		right = make([]float64, p+1)
		prev = make([]float64, p+1)
	}

	n0[0] = 1.0
	for j := 1; j <= p; j++ {
		if j == p && n1 != nil {
			// Save degree p-1 basis functions before the final degree-elevation step.
			copy(prev[:p], n0[:p])
		}
		left[j] = u - U[span+1-j]
		right[j] = U[span+j] - u
		saved := 0.0
		for r := range j {
			temp := n0[r] / (right[r+1] + left[j-r])
			n0[r] = saved + right[r+1]*temp
			saved = left[j-r] * temp
		}
		n0[j] = saved
	}

	if n1 == nil {
		return
	}
	pf := float64(p)
	for r := 0; r <= p; r++ {
		var d float64
		if r > 0 {
			d += prev[r-1] / (U[span+r] - U[span+r-p])
		}
		if r < p {
			d -= prev[r] / (U[span+r+1] - U[span+r+1-p])
		}
		n1[r] = pf * d
	}
}

type nurbsSample struct {
	t   float32
	u   float64
	s   float64
	pos Vec3
	tan Vec3
	up  Vec3
}

// NURBSCurve is a 3D Non-Uniform Rational B-Spline curve implementing Curve3D.
//
// Control points are stored as unmultiplied 3D positions paired with strictly
// positive scalar weights; homogeneous coordinates (w*x, w*y, w*z, w) are built
// internally in float64. Normalized curve parameter t in [0, 1] maps linearly
// onto the active knot domain [knots[degree], knots[len(controlPoints)]], and
// out-of-range t values are clamped to [0, 1].
//
// All query methods are read-only and safe for concurrent use after construction.
type NURBSCurve struct {
	degree        int
	knots         []float64
	knots32       []float32
	controlPoints []Vec3
	weights       []float32
	pw            []vec4f64
	uMin          float64
	uMax          float64
	uSpan         float64
	degenerate    bool
	table         []nurbsSample
	length        float32
}

// NewNURBSCurve constructs and validates a 3D NURBS curve of the given degree.
//
// controlPoints holds unmultiplied 3D Cartesian positions (length >= degree+1,
// all finite). weights holds strictly positive finite scalar weights of the
// same length; if weights is nil, every control point receives weight 1.
// knots must be finite, non-decreasing, have length len(controlPoints)+degree+1,
// and define a non-empty active domain knots[degree] < knots[len(controlPoints)].
func NewNURBSCurve(degree int, knots []float32, controlPoints []Vec3, weights []float32) (*NURBSCurve, error) {
	n := len(controlPoints)
	knots64, uMin, uMax, err := validateKnots("NURBSCurve", degree, n, knots)
	if err != nil {
		return nil, err
	}
	if weights != nil && len(weights) != n {
		return nil, fmt.Errorf("math3d: NURBSCurve requires %d weights (matching controlPoints), got %d", n, len(weights))
	}

	cpCopy := make([]Vec3, n)
	wCopy := make([]float32, n)
	pw := make([]vec4f64, n)
	allEqual := true
	for i, p := range controlPoints {
		if !p.IsFinite() {
			return nil, fmt.Errorf("math3d: NURBSCurve controlPoints[%d] must be finite", i)
		}
		if p != controlPoints[0] {
			allEqual = false
		}
		w := float32(1)
		if weights != nil {
			w = weights[i]
			if !isFinite32(w) || w <= 0 {
				return nil, fmt.Errorf("math3d: NURBSCurve weights[%d] must be finite and > 0, got %v", i, w)
			}
		}
		cpCopy[i] = p
		wCopy[i] = w
		wf := float64(w)
		pw[i] = vec4f64{
			x: float64(p.X) * wf,
			y: float64(p.Y) * wf,
			z: float64(p.Z) * wf,
			w: wf,
		}
	}

	c := &NURBSCurve{
		degree:        degree,
		knots:         knots64,
		knots32:       slices.Clone(knots),
		controlPoints: cpCopy,
		weights:       wCopy,
		pw:            pw,
		uMin:          uMin,
		uMax:          uMax,
		uSpan:         uMax - uMin,
		degenerate:    allEqual,
	}
	if !c.degenerate {
		c.buildTable()
	}
	return c, nil
}

// Degree returns the polynomial degree of c, or 0 if c is nil or uninitialized.
func (c *NURBSCurve) Degree() int {
	if c == nil || len(c.pw) == 0 {
		return 0
	}
	return c.degree
}

// Knots returns a copy of c's knot vector, or nil if c is nil or uninitialized.
func (c *NURBSCurve) Knots() []float32 {
	if c == nil || len(c.pw) == 0 {
		return nil
	}
	return slices.Clone(c.knots32)
}

// ControlPoints returns a copy of c's unmultiplied 3D control points, or nil if c is nil or uninitialized.
func (c *NURBSCurve) ControlPoints() []Vec3 {
	if c == nil || len(c.pw) == 0 {
		return nil
	}
	return slices.Clone(c.controlPoints)
}

// Weights returns a copy of c's positive control-point weights, or nil if c is nil or uninitialized.
func (c *NURBSCurve) Weights() []float32 {
	if c == nil || len(c.pw) == 0 {
		return nil
	}
	return slices.Clone(c.weights)
}

func (c *NURBSCurve) clampTToU(t float32) float64 {
	tf := float64(t)
	if math.IsNaN(tf) || tf <= 0 {
		return c.uMin
	}
	if tf >= 1 {
		return c.uMax
	}
	return c.uMin + tf*c.uSpan
}

// evalU evaluates the rational curve point C(u) and, when wantDeriv is true,
// the exact analytical first derivative dC/du via the quotient rule
// C'(u) = (A'(u) - w'(u)*C(u)) / w(u).
func (c *NURBSCurve) evalU(u float64, wantDeriv bool) (pos, derivU vec3f64) {
	if c.degenerate {
		return v3f64(c.controlPoints[0]), vec3f64{}
	}
	p := c.degree
	span := findKnotSpan(len(c.pw), p, u, c.knots)

	var n0Stack, n1Stack [nurbsStackCap]float64
	var n0, n1 []float64
	if p+1 <= nurbsStackCap {
		n0 = n0Stack[:p+1]
		if wantDeriv {
			n1 = n1Stack[:p+1]
		}
	} else {
		n0 = make([]float64, p+1)
		if wantDeriv {
			n1 = make([]float64, p+1)
		}
	}
	basisFuns1(span, u, p, c.knots, n0, n1)

	var ax, ay, az, w float64
	base := span - p
	for j := 0; j <= p; j++ {
		nj := n0[j]
		pt := c.pw[base+j]
		ax += nj * pt.x
		ay += nj * pt.y
		az += nj * pt.z
		w += nj * pt.w
	}
	invW := 1.0 / w
	pos = vec3f64{ax * invW, ay * invW, az * invW}
	if !wantDeriv {
		return pos, vec3f64{}
	}

	var dax, day, daz, dw float64
	for j := 0; j <= p; j++ {
		dnj := n1[j]
		pt := c.pw[base+j]
		dax += dnj * pt.x
		day += dnj * pt.y
		daz += dnj * pt.z
		dw += dnj * pt.w
	}
	derivU = vec3f64{
		(dax - dw*pos.x) * invW,
		(day - dw*pos.y) * invW,
		(daz - dw*pos.z) * invW,
	}
	return pos, derivU
}

func (c *NURBSCurve) speedU(u float64) float64 {
	_, du := c.evalU(u, true)
	return du.len()
}

func (c *NURBSCurve) integrateU(u0, u1 float64) float64 {
	mid := 0.5 * (u0 + u1)
	half := 0.5 * (u1 - u0)
	var sum float64
	for i := range 5 {
		sum += gl5Weights[i] * c.speedU(mid+half*gl5Nodes[i])
	}
	return half * sum
}

func (c *NURBSCurve) tangentAtU(u float64) Vec3 {
	_, du := c.evalU(u, true)
	dt := du.scale(c.uSpan)
	if l := dt.len(); l > 1e-12 {
		return dt.scale(1.0 / l).vec3()
	}
	step := 1e-3 * c.uSpan
	if u+step <= c.uMax {
		_, du2 := c.evalU(u+step, true)
		dt2 := du2.scale(c.uSpan)
		if l := dt2.len(); l > 1e-12 {
			return dt2.scale(1.0 / l).vec3()
		}
	}
	if u-step >= c.uMin {
		_, du2 := c.evalU(u-step, true)
		dt2 := du2.scale(c.uSpan)
		if l := dt2.len(); l > 1e-12 {
			return dt2.scale(1.0 / l).vec3()
		}
	}
	u0 := clamp64(u-step, c.uMin, c.uMax)
	u1 := clamp64(u+step, c.uMin, c.uMax)
	p0, _ := c.evalU(u0, false)
	p1, _ := c.evalU(u1, false)
	chord := p1.sub(p0)
	if l := chord.len(); l > 1e-12 {
		return chord.scale(1.0 / l).vec3()
	}
	return Vec3Zero()
}

func (c *NURBSCurve) buildTable() {
	// Collect distinct knot breaks across [uMin, uMax] so Gauss-Legendre
	// intervals never straddle C^0 corners at repeated interior knots.
	breaks := make([]float64, 0, len(c.pw)-c.degree+1)
	breaks = append(breaks, c.uMin)
	for i := c.degree + 1; i <= len(c.pw); i++ {
		k := c.knots[i]
		if k > breaks[len(breaks)-1] {
			breaks = append(breaks, k)
		}
	}
	nSpans := len(breaks) - 1
	if nSpans <= 0 {
		return
	}

	subPerSpan := 32
	if nSpans == 1 {
		subPerSpan = 64
	} else if nSpans*subPerSpan > 4096 {
		subPerSpan = max(1, 4096/nSpans)
	}

	totalSteps := nSpans * subPerSpan
	table := make([]nurbsSample, totalSteps+1)

	p0, _ := c.evalU(c.uMin, false)
	table[0] = nurbsSample{
		t:   0,
		u:   c.uMin,
		s:   0,
		pos: p0.vec3(),
		tan: c.tangentAtU(c.uMin),
	}

	var cumLen float64
	invSub := 1.0 / float64(subPerSpan)
	idx := 0
	for sp := range nSpans {
		a, b := breaks[sp], breaks[sp+1]
		spanW := b - a
		for sub := 1; sub <= subPerSpan; sub++ {
			idx++
			u0 := a + float64(sub-1)*invSub*spanW
			u1 := a + float64(sub)*invSub*spanW
			if sub == subPerSpan {
				u1 = b
			}
			cumLen += c.integrateU(u0, u1)
			t := float32((u1 - c.uMin) / c.uSpan)
			if idx == totalSteps {
				t = 1
			}
			pos, _ := c.evalU(u1, false)
			table[idx] = nurbsSample{
				t:   t,
				u:   u1,
				s:   cumLen,
				pos: pos.vec3(),
				tan: c.tangentAtU(u1),
			}
		}
	}

	c.length = float32(cumLen)
	c.table = table

	if c.length <= 0 {
		return
	}
	firstTan := table[0].tan
	if firstTan.LenSq() < 1e-12 {
		for i := 1; i <= totalSteps; i++ {
			if table[i].tan.LenSq() >= 1e-12 {
				firstTan = table[i].tan
				break
			}
		}
	}
	if firstTan.LenSq() < 1e-12 {
		return
	}
	table[0].tan = firstTan
	table[0].up = orthoUp(firstTan, Vec3Up())
	for i := range totalSteps {
		if table[i+1].tan.LenSq() < 1e-12 {
			table[i+1].tan = table[i].tan
		}
		table[i+1].up = doubleReflectionStep(
			table[i].pos, table[i].tan, table[i].up,
			table[i+1].pos, table[i+1].tan,
		)
	}
}

// Point evaluates the 3D position on c at normalized parameter t in [0, 1].
func (c *NURBSCurve) Point(t float32) Vec3 {
	if c == nil || len(c.pw) == 0 {
		return Vec3Zero()
	}
	p, _ := c.evalU(c.clampTToU(t), false)
	return p.vec3()
}

// Derivative evaluates the unnormalized analytical first derivative dP/dt
// with respect to normalized parameter t in [0, 1].
func (c *NURBSCurve) Derivative(t float32) Vec3 {
	if c == nil || len(c.pw) == 0 {
		return Vec3Zero()
	}
	_, du := c.evalU(c.clampTToU(t), true)
	return du.scale(c.uSpan).vec3()
}

// Tangent evaluates the unit forward tangent vector at normalized parameter
// t in [0, 1] using the exact analytical rational derivative.
func (c *NURBSCurve) Tangent(t float32) Vec3 {
	if c == nil || len(c.pw) == 0 {
		return Vec3Zero()
	}
	return c.tangentAtU(c.clampTToU(t))
}

// Length returns the total arc length of c.
func (c *NURBSCurve) Length() float32 {
	if c == nil || len(c.pw) == 0 {
		return 0
	}
	return c.length
}

// DistanceToT maps an arc-length distance in [0, Length()] to normalized
// parameter t in [0, 1].
func (c *NURBSCurve) DistanceToT(dist float32) float32 {
	if c == nil || len(c.pw) == 0 || len(c.table) < 2 || c.length <= 0 {
		return 0
	}
	if math.IsNaN(float64(dist)) || dist <= 0 {
		return 0
	}
	if dist >= c.length {
		return 1
	}

	lo, hi := 0, len(c.table)-1
	for lo+1 < hi {
		mid := int(uint(lo+hi) >> 1)
		if c.table[mid].s <= float64(dist) {
			lo = mid
		} else {
			hi = mid
		}
	}

	s0 := c.table[lo].s
	s1 := c.table[lo+1].s
	ds := s1 - s0
	u0 := c.table[lo].u
	u1 := c.table[lo+1].u
	if ds <= 1e-12 {
		return Clamp(float32((u0-c.uMin)/c.uSpan), 0, 1)
	}

	targetDelta := float64(dist) - s0
	u := u0 + (u1-u0)*(targetDelta/ds)
	uLo, uHi := u0, u1
	tol := 1e-6 * ds
	if tol < 1e-12 {
		tol = 1e-12
	}

	for range 6 {
		curDelta := c.integrateU(u0, u)
		err := curDelta - targetDelta
		if math.Abs(err) <= tol {
			break
		}
		if err < 0 {
			uLo = u
		} else {
			uHi = u
		}
		speed := c.speedU(u)
		var nextU float64
		if speed*c.uSpan > 1e-9 {
			nextU = u - err/speed
		} else {
			nextU = 0.5 * (uLo + uHi)
		}
		if nextU <= uLo || nextU >= uHi {
			nextU = 0.5 * (uLo + uHi)
		}
		if math.Abs(nextU-u) < 1e-7*c.uSpan {
			u = nextU
			break
		}
		u = nextU
	}

	return Clamp(float32((u-c.uMin)/c.uSpan), 0, 1)
}

// PointAtDistance evaluates the 3D position at arc-length distance dist.
func (c *NURBSCurve) PointAtDistance(dist float32) Vec3 {
	if c == nil || len(c.pw) == 0 {
		return Vec3Zero()
	}
	return c.Point(c.DistanceToT(dist))
}

// TangentAtDistance evaluates the unit forward tangent at arc-length distance dist.
func (c *NURBSCurve) TangentAtDistance(dist float32) Vec3 {
	if c == nil || len(c.pw) == 0 {
		return Vec3Zero()
	}
	return c.Tangent(c.DistanceToT(dist))
}

// FrameAt evaluates the Rotation-Minimizing Frame at parameter t in [0, 1],
// initialized with worldUp at t=0.
func (c *NURBSCurve) FrameAt(t float32, worldUp Vec3) CurveFrame {
	if c == nil || len(c.pw) == 0 {
		return CurveFrame{Tangent: Vec3Forward(), Up: Vec3Up(), Right: Vec3Right()}
	}
	uParam := c.clampTToU(t)
	posF, _ := c.evalU(uParam, false)
	pos := posF.vec3()
	tan := c.tangentAtU(uParam)
	if tan.LenSq() < 1e-12 || c.length <= 0 || len(c.table) < 2 {
		up := orthoUp(Vec3Forward(), worldUp)
		return CurveFrame{
			Position: pos,
			Tangent:  Vec3Forward(),
			Up:       up,
			Right:    Vec3Forward().Cross(up),
		}
	}

	// Binary search the non-uniform knot table for the sample at or before uParam.
	lo, hi := 0, len(c.table)-1
	for lo+1 < hi {
		mid := int(uint(lo+hi) >> 1)
		if c.table[mid].u <= uParam {
			lo = mid
		} else {
			hi = mid
		}
	}
	k := lo
	if uParam >= c.table[len(c.table)-1].u {
		k = len(c.table) - 1
	}

	sample := c.table[k]
	var u Vec3
	if k == len(c.table)-1 || uParam == sample.u {
		u = sample.up.Sub(tan.Scale(tan.Dot(sample.up)))
		if u.LenSq() < 1e-12 {
			u = orthoUp(tan, sample.up)
		} else {
			u = u.Norm()
		}
	} else {
		u = doubleReflectionStep(sample.pos, sample.tan, sample.up, pos, tan)
	}
	r := tan.Cross(u)

	cRot, sRot := float32(1), float32(0)
	if worldUp.LenSq() > 1e-12 {
		baseU0 := c.table[0].up
		baseR0 := c.table[0].tan.Cross(baseU0)
		wantU0 := orthoUp(c.table[0].tan, worldUp)
		cRot = wantU0.Dot(baseU0)
		sRot = wantU0.Dot(baseR0)
	}
	if cRot != 1 || sRot != 0 {
		u = u.Scale(cRot).Add(r.Scale(sRot)).Norm()
		r = tan.Cross(u)
	}

	return CurveFrame{
		Position: pos,
		Tangent:  tan,
		Up:       u,
		Right:    r,
	}
}

// FrameAtDistance evaluates the Rotation-Minimizing Frame at arc-length distance dist.
func (c *NURBSCurve) FrameAtDistance(dist float32) CurveFrame {
	if c == nil || len(c.pw) == 0 {
		return CurveFrame{Tangent: Vec3Forward(), Up: Vec3Up(), Right: Vec3Right()}
	}
	return c.FrameAt(c.DistanceToT(dist), Vec3Up())
}

// Closed reports false; NURBS curves evaluate over their clamped parameter domain [0, 1].
func (c *NURBSCurve) Closed() bool { return false }

// NURBSSurface is a 3D tensor-product Non-Uniform Rational B-Spline surface.
//
// Control points are indexed as controlPoints[i][j] where i runs along U
// (0 <= i < numU) and j runs along V (0 <= j < numV), storing unmultiplied 3D
// positions paired with strictly positive scalar weights. Normalized surface
// parameters (u, v) in [0, 1] x [0, 1] map linearly onto the active knot domain
// [knotsU[degreeU], knotsU[numU]] x [knotsV[degreeV], knotsV[numV]].
//
// Point(u, v) matches func(u, v float32) Vec3 so a *NURBSSurface can be passed
// directly to parametric mesh generators. All methods are read-only and safe
// for concurrent use after construction.
type NURBSSurface struct {
	degreeU       int
	degreeV       int
	numU          int
	numV          int
	knotsU        []float64
	knotsV        []float64
	knotsU32      []float32
	knotsV32      []float32
	controlPoints []Vec3    // flat row-major [i*numV + j]
	weights       []float32 // flat row-major [i*numV + j]
	pw            []vec4f64 // flat row-major [i*numV + j]
	uMin, uMax    float64
	vMin, vMax    float64
	uSpan, vSpan  float64
}

// NewNURBSSurface constructs and validates a 3D tensor-product NURBS surface.
//
// controlPoints must be a rectangular grid [numU][numV] of finite 3D positions
// with numU >= degreeU+1 and numV >= degreeV+1. weights must either be nil (all
// weights default to 1) or match the exact [numU][numV] shape with strictly
// positive finite values. knotsU and knotsV must be finite, non-decreasing,
// have lengths numU+degreeU+1 and numV+degreeV+1 respectively, and each define
// a non-empty active domain.
func NewNURBSSurface(degreeU, degreeV int, knotsU, knotsV []float32, controlPoints [][]Vec3, weights [][]float32) (*NURBSSurface, error) {
	numU := len(controlPoints)
	if numU == 0 {
		return nil, errors.New("math3d: NURBSSurface requires non-empty controlPoints")
	}
	numV := len(controlPoints[0])
	if numV == 0 {
		return nil, errors.New("math3d: NURBSSurface requires non-empty controlPoints rows")
	}
	for i := range numU {
		if len(controlPoints[i]) != numV {
			return nil, fmt.Errorf("math3d: NURBSSurface controlPoints row %d has length %d, want %d", i, len(controlPoints[i]), numV)
		}
	}

	knotsU64, uMin, uMax, err := validateKnots("NURBSSurface U", degreeU, numU, knotsU)
	if err != nil {
		return nil, err
	}
	knotsV64, vMin, vMax, err := validateKnots("NURBSSurface V", degreeV, numV, knotsV)
	if err != nil {
		return nil, err
	}

	if weights != nil {
		if len(weights) != numU {
			return nil, fmt.Errorf("math3d: NURBSSurface requires %d weight rows, got %d", numU, len(weights))
		}
		for i := range numU {
			if len(weights[i]) != numV {
				return nil, fmt.Errorf("math3d: NURBSSurface weights row %d has length %d, want %d", i, len(weights[i]), numV)
			}
		}
	}

	total := numU * numV
	cpFlat := make([]Vec3, total)
	wFlat := make([]float32, total)
	pw := make([]vec4f64, total)

	for i := range numU {
		for j := range numV {
			p := controlPoints[i][j]
			if !p.IsFinite() {
				return nil, fmt.Errorf("math3d: NURBSSurface controlPoints[%d][%d] must be finite", i, j)
			}
			w := float32(1)
			if weights != nil {
				w = weights[i][j]
				if !isFinite32(w) || w <= 0 {
					return nil, fmt.Errorf("math3d: NURBSSurface weights[%d][%d] must be finite and > 0, got %v", i, j, w)
				}
			}
			idx := i*numV + j
			cpFlat[idx] = p
			wFlat[idx] = w
			wf := float64(w)
			pw[idx] = vec4f64{
				x: float64(p.X) * wf,
				y: float64(p.Y) * wf,
				z: float64(p.Z) * wf,
				w: wf,
			}
		}
	}

	return &NURBSSurface{
		degreeU:       degreeU,
		degreeV:       degreeV,
		numU:          numU,
		numV:          numV,
		knotsU:        knotsU64,
		knotsV:        knotsV64,
		knotsU32:      slices.Clone(knotsU),
		knotsV32:      slices.Clone(knotsV),
		controlPoints: cpFlat,
		weights:       wFlat,
		pw:            pw,
		uMin:          uMin,
		uMax:          uMax,
		vMin:          vMin,
		vMax:          vMax,
		uSpan:         uMax - uMin,
		vSpan:         vMax - vMin,
	}, nil
}

// DegreeU returns the polynomial degree along U, or 0 if s is nil or uninitialized.
func (s *NURBSSurface) DegreeU() int {
	if s == nil || len(s.pw) == 0 {
		return 0
	}
	return s.degreeU
}

// DegreeV returns the polynomial degree along V, or 0 if s is nil or uninitialized.
func (s *NURBSSurface) DegreeV() int {
	if s == nil || len(s.pw) == 0 {
		return 0
	}
	return s.degreeV
}

// KnotsU returns a copy of s's U knot vector, or nil if s is nil or uninitialized.
func (s *NURBSSurface) KnotsU() []float32 {
	if s == nil || len(s.pw) == 0 {
		return nil
	}
	return slices.Clone(s.knotsU32)
}

// KnotsV returns a copy of s's V knot vector, or nil if s is nil or uninitialized.
func (s *NURBSSurface) KnotsV() []float32 {
	if s == nil || len(s.pw) == 0 {
		return nil
	}
	return slices.Clone(s.knotsV32)
}

// ControlPoints returns a copy of s's [numU][numV] unmultiplied control point
// grid, or nil if s is nil or uninitialized.
func (s *NURBSSurface) ControlPoints() [][]Vec3 {
	if s == nil || len(s.pw) == 0 {
		return nil
	}
	out := make([][]Vec3, s.numU)
	for i := range s.numU {
		out[i] = slices.Clone(s.controlPoints[i*s.numV : (i+1)*s.numV])
	}
	return out
}

// Weights returns a copy of s's [numU][numV] weight grid, or nil if s is nil or uninitialized.
func (s *NURBSSurface) Weights() [][]float32 {
	if s == nil || len(s.pw) == 0 {
		return nil
	}
	out := make([][]float32, s.numU)
	for i := range s.numU {
		out[i] = slices.Clone(s.weights[i*s.numV : (i+1)*s.numV])
	}
	return out
}

func clampNorm64(v float32) float64 {
	f := float64(v)
	if math.IsNaN(f) || f <= 0 {
		return 0
	}
	if f >= 1 {
		return 1
	}
	return f
}

// evalUV evaluates the surface position S(u, v) and, when wantDerivs is true,
// the exact analytical rational partial derivatives dS/du and dS/dv (with
// respect to knot parameters u and v) in float64.
func (s *NURBSSurface) evalUV(uNorm, vNorm float64, wantDerivs bool) (pos, dU, dV vec3f64) {
	u := s.uMin + uNorm*s.uSpan
	v := s.vMin + vNorm*s.vSpan

	pU, pV := s.degreeU, s.degreeV
	spanU := findKnotSpan(s.numU, pU, u, s.knotsU)
	spanV := findKnotSpan(s.numV, pV, v, s.knotsV)

	var nu0Stack, nu1Stack, nv0Stack, nv1Stack [nurbsStackCap]float64
	var nu0, nu1, nv0, nv1 []float64
	if pU+1 <= nurbsStackCap {
		nu0 = nu0Stack[:pU+1]
		if wantDerivs {
			nu1 = nu1Stack[:pU+1]
		}
	} else {
		nu0 = make([]float64, pU+1)
		if wantDerivs {
			nu1 = make([]float64, pU+1)
		}
	}
	if pV+1 <= nurbsStackCap {
		nv0 = nv0Stack[:pV+1]
		if wantDerivs {
			nv1 = nv1Stack[:pV+1]
		}
	} else {
		nv0 = make([]float64, pV+1)
		if wantDerivs {
			nv1 = make([]float64, pV+1)
		}
	}

	basisFuns1(spanU, u, pU, s.knotsU, nu0, nu1)
	basisFuns1(spanV, v, pV, s.knotsV, nv0, nv1)

	baseU := spanU - pU
	baseV := spanV - pV

	var ax, ay, az, w float64
	if !wantDerivs {
		for a := 0; a <= pU; a++ {
			rowOff := (baseU+a)*s.numV + baseV
			var rx, ry, rz, rw float64
			for b := 0; b <= pV; b++ {
				pt := s.pw[rowOff+b]
				nb := nv0[b]
				rx += nb * pt.x
				ry += nb * pt.y
				rz += nb * pt.z
				rw += nb * pt.w
			}
			na := nu0[a]
			ax += na * rx
			ay += na * ry
			az += na * rz
			w += na * rw
		}
		invW := 1.0 / w
		return vec3f64{ax * invW, ay * invW, az * invW}, vec3f64{}, vec3f64{}
	}

	var aux, auy, auz, wu float64
	var avx, avy, avz, wv float64

	for a := 0; a <= pU; a++ {
		rowOff := (baseU+a)*s.numV + baseV
		var rx, ry, rz, rw float64
		var rvx, rvy, rvz, rwv float64
		for b := 0; b <= pV; b++ {
			pt := s.pw[rowOff+b]
			nb := nv0[b]
			dnb := nv1[b]
			rx += nb * pt.x
			ry += nb * pt.y
			rz += nb * pt.z
			rw += nb * pt.w
			rvx += dnb * pt.x
			rvy += dnb * pt.y
			rvz += dnb * pt.z
			rwv += dnb * pt.w
		}
		na := nu0[a]
		dna := nu1[a]
		ax += na * rx
		ay += na * ry
		az += na * rz
		w += na * rw
		aux += dna * rx
		auy += dna * ry
		auz += dna * rz
		wu += dna * rw
		avx += na * rvx
		avy += na * rvy
		avz += na * rvz
		wv += na * rwv
	}

	invW := 1.0 / w
	pos = vec3f64{ax * invW, ay * invW, az * invW}
	dU = vec3f64{
		(aux - wu*pos.x) * invW,
		(auy - wu*pos.y) * invW,
		(auz - wu*pos.z) * invW,
	}
	dV = vec3f64{
		(avx - wv*pos.x) * invW,
		(avy - wv*pos.y) * invW,
		(avz - wv*pos.z) * invW,
	}
	return pos, dU, dV
}

// Point evaluates the 3D surface position at normalized parameters (u, v) in
// [0, 1] x [0, 1].
func (s *NURBSSurface) Point(u, v float32) Vec3 {
	if s == nil || len(s.pw) == 0 {
		return Vec3Zero()
	}
	pos, _, _ := s.evalUV(clampNorm64(u), clampNorm64(v), false)
	return pos.vec3()
}

// DerivativeU evaluates the unnormalized analytical partial derivative dS/du
// with respect to normalized parameter u in [0, 1].
func (s *NURBSSurface) DerivativeU(u, v float32) Vec3 {
	if s == nil || len(s.pw) == 0 {
		return Vec3Zero()
	}
	_, dU, _ := s.evalUV(clampNorm64(u), clampNorm64(v), true)
	return dU.scale(s.uSpan).vec3()
}

// DerivativeV evaluates the unnormalized analytical partial derivative dS/dv
// with respect to normalized parameter v in [0, 1].
func (s *NURBSSurface) DerivativeV(u, v float32) Vec3 {
	if s == nil || len(s.pw) == 0 {
		return Vec3Zero()
	}
	_, _, dV := s.evalUV(clampNorm64(u), clampNorm64(v), true)
	return dV.scale(s.vSpan).vec3()
}

// TangentU evaluates the unit partial-derivative tangent vector along
// increasing u at normalized parameters (u, v) in [0, 1] x [0, 1], or Vec3Zero
// if the derivative vanishes.
func (s *NURBSSurface) TangentU(u, v float32) Vec3 {
	if s == nil || len(s.pw) == 0 {
		return Vec3Zero()
	}
	_, dU, _ := s.evalUV(clampNorm64(u), clampNorm64(v), true)
	dU = dU.scale(s.uSpan)
	if l := dU.len(); l > 1e-12 {
		return dU.scale(1.0 / l).vec3()
	}
	return Vec3Zero()
}

// TangentV evaluates the unit partial-derivative tangent vector along
// increasing v at normalized parameters (u, v) in [0, 1] x [0, 1], or Vec3Zero
// if the derivative vanishes.
func (s *NURBSSurface) TangentV(u, v float32) Vec3 {
	if s == nil || len(s.pw) == 0 {
		return Vec3Zero()
	}
	_, _, dV := s.evalUV(clampNorm64(u), clampNorm64(v), true)
	dV = dV.scale(s.vSpan)
	if l := dV.len(); l > 1e-12 {
		return dV.scale(1.0 / l).vec3()
	}
	return Vec3Zero()
}

// Normal evaluates the unit surface normal (dS/du x dS/dv).Norm() at normalized
// parameters (u, v) in [0, 1] x [0, 1]. At singular poles or pinched corners
// where one partial derivative vanishes, it steps slightly inward along the
// parameter domain to recover the limiting normal, returning Vec3Zero only if
// the surface is completely degenerate.
func (s *NURBSSurface) Normal(u, v float32) Vec3 {
	if s == nil || len(s.pw) == 0 {
		return Vec3Zero()
	}
	un := clampNorm64(u)
	vn := clampNorm64(v)

	evalNormal := func(uVal, vVal float64) (Vec3, bool) {
		_, dU, dV := s.evalUV(uVal, vVal, true)
		dU = dU.scale(s.uSpan)
		dV = dV.scale(s.vSpan)
		n := dU.cross(dV)
		maxD := max(dU.len(), dV.len())
		if maxD > 0 {
			if l := n.len(); l > 1e-12*maxD*maxD {
				return n.scale(1.0 / l).vec3(), true
			}
		}
		return Vec3Zero(), false
	}

	if n, ok := evalNormal(un, vn); ok {
		return n
	}

	// Pole or pinched-corner fallback: nudge inward toward the domain interior.
	duDir := 1.0
	if un >= 0.5 {
		duDir = -1.0
	}
	dvDir := 1.0
	if vn >= 0.5 {
		dvDir = -1.0
	}
	for _, eps := range [2]float64{1e-5, 1e-3} {
		uStep := clamp64(un+duDir*eps, 0, 1)
		vStep := clamp64(vn+dvDir*eps, 0, 1)
		if n, ok := evalNormal(un, vStep); ok {
			return n
		}
		if n, ok := evalNormal(uStep, vn); ok {
			return n
		}
		if n, ok := evalNormal(uStep, vStep); ok {
			return n
		}
	}
	return Vec3Zero()
}

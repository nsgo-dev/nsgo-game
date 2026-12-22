package render3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
)

// GizmoMode selects the transformation tool represented by a [Gizmo] (#287).
type GizmoMode uint8

const (
	GizmoTranslate GizmoMode = iota
	GizmoRotate
	GizmoScale
)

// GizmoAxis identifies a picked or active handle on a [Gizmo] (#287).
type GizmoAxis uint8

const (
	AxisNone GizmoAxis = iota
	AxisX
	AxisY
	AxisZ
	AxisXY
	AxisXZ
	AxisYZ
	AxisAll
	// AxisScreen is the view-aligned outer rotation ring perpendicular to [Gizmo.ViewDir].
	AxisScreen
)

// Standard 3D viewport gizmo colors.
var (
	gizmoColorX      = core.RGB(0xef4444)
	gizmoColorY      = core.RGB(0x22c55e)
	gizmoColorZ      = core.RGB(0x3b82f6)
	gizmoColorXY     = core.RGB(0xeab308)
	gizmoColorXZ     = core.RGB(0xd946ef)
	gizmoColorYZ     = core.RGB(0x06b6d4)
	gizmoColorAll    = core.RGB(0xffffff)
	gizmoColorScreen = core.RGB(0xe5e7eb)
	gizmoColorActive = core.RGB(0xfacc15)
)

// GizmoSegment is one colored 3D wireframe edge belonging to a [GizmoAxis].
type GizmoSegment struct {
	A, B  math3d.Vec3
	Axis  GizmoAxis
	Color core.Color
}

// Gizmo generates 3D translate/rotate/scale wireframe handles, performs ray
// picking against axes and rings, computes constrained drag deltas with
// optional snapping, and renders into [*core.Drawing] (#287).
//
// The zero value is ready to use with sensible defaults.
type Gizmo struct {
	// Orientation rotates the gizmo's handle frame from world space into local
	// space. The zero value and [math3d.QuatIdentity] both use world axes.
	Orientation math3d.Quat
	// ViewDir, when non-zero, enables the view-aligned outer rotation ring
	// ([AxisScreen]) perpendicular to ViewDir (typically cam.Forward().Neg() or
	// cam.Pos.Sub(origin).Norm()).
	ViewDir math3d.Vec3
	// RingSegments controls rotation ring tessellation (default 32).
	RingSegments int
	// PickThreshold is the ray-hit tolerance as a fraction of scale (default 0.12).
	PickThreshold float32
	// LineWidth is the stroke width in points for inactive axes (default 2.0).
	LineWidth float32
	// ActiveLineWidth is the stroke width in points for the active axis (default 3.5).
	ActiveLineWidth float32
	// DepthNO clips at the near plane of an OpenGL-style [-1, 1] depth projection, as [ProjectSegmentNO] does. By default handles clip for [0, 1] depth, matching [math3d.Perspective] and [math3d.Ortho].
	DepthNO bool
}

func gizmoFinite32(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}

func (g Gizmo) orientation() math3d.Quat {
	q := g.Orientation
	if !gizmoFinite32(q.X) || !gizmoFinite32(q.Y) || !gizmoFinite32(q.Z) || !gizmoFinite32(q.W) ||
		q.LenSq() <= 1e-12 {
		return math3d.QuatIdentity()
	}
	return q.Norm()
}

func (g Gizmo) viewAxis() (math3d.Vec3, bool) {
	if !g.ViewDir.IsFinite() || g.ViewDir.LenSq() <= 1e-12 {
		return math3d.Vec3Zero(), false
	}
	return g.ViewDir.Norm(), true
}

// GizmoCameraScale computes a world-space handle radius at pos so the gizmo
// spans roughly desiredScreenFraction of the viewport height under cam
// (supporting perspective, asymmetric perspective, symmetric and asymmetric
// orthographic cameras, and Projection.Zoom). When desiredScreenFraction <= 0
// or non-finite, 0.15 is used; when cam is nil or pos is non-finite, 1 is
// returned.
func GizmoCameraScale(cam *scene3d.Camera, pos math3d.Vec3, desiredScreenFraction float32) float32 {
	if cam == nil || !pos.IsFinite() {
		return 1
	}
	frac := desiredScreenFraction
	if !gizmoFinite32(frac) || frac <= 0 {
		frac = 0.15
	}
	zoom := cam.Projection.Zoom
	if !gizmoFinite32(zoom) || zoom <= 0 {
		zoom = 1
	}
	if cam.Projection.Kind == scene3d.ProjectionOrthographic {
		var h float32
		if cam.Projection.Asymmetric &&
			gizmoFinite32(cam.Projection.OrthoLeft) && gizmoFinite32(cam.Projection.OrthoRight) &&
			gizmoFinite32(cam.Projection.OrthoBottom) && gizmoFinite32(cam.Projection.OrthoTop) &&
			cam.Projection.OrthoLeft < cam.Projection.OrthoRight &&
			cam.Projection.OrthoBottom < cam.Projection.OrthoTop {
			h = cam.Projection.OrthoTop - cam.Projection.OrthoBottom
		} else {
			h = cam.Projection.OrthoHeight
			if !gizmoFinite32(h) || h <= 0 {
				h = 2
			}
		}
		h /= zoom
		if !gizmoFinite32(h) || h <= 0 {
			return 1
		}
		return max(h*frac, 1e-3)
	}
	depth := pos.Sub(cam.Pos).Dot(cam.Forward())
	if !gizmoFinite32(depth) || depth <= 1e-4 {
		depth = pos.Dist(cam.Pos)
	}
	if !gizmoFinite32(depth) || depth <= 1e-4 {
		depth = 1
	}
	var visH float32
	if cam.Projection.Asymmetric &&
		gizmoFinite32(cam.Projection.TanLeft) && gizmoFinite32(cam.Projection.TanRight) &&
		gizmoFinite32(cam.Projection.TanBottom) && gizmoFinite32(cam.Projection.TanTop) &&
		cam.Projection.TanLeft < cam.Projection.TanRight && cam.Projection.TanBottom < cam.Projection.TanTop {
		visH = depth * (cam.Projection.TanTop - cam.Projection.TanBottom) / zoom
	} else {
		fovY := cam.Projection.FOVY
		if !gizmoFinite32(fovY) || fovY <= 0 {
			fovY = math3d.DegToRad(60)
		}
		visH = 2 * depth * float32(math.Tan(float64(fovY)*0.5)) / zoom
	}
	s := visH * frac
	if !gizmoFinite32(s) || s <= 0 {
		return 1
	}
	return max(s, 1e-3)
}

func (g Gizmo) ringSegments() int {
	if g.RingSegments >= 8 {
		return g.RingSegments
	}
	return 32
}

func (g Gizmo) pickThreshold() float32 {
	if g.PickThreshold > 0 {
		return g.PickThreshold
	}
	return 0.12
}

func (g Gizmo) lineWidth() float32 {
	if g.LineWidth > 0 {
		return g.LineWidth
	}
	return 2.0
}

func (g Gizmo) activeLineWidth() float32 {
	if g.ActiveLineWidth > 0 {
		return g.ActiveLineWidth
	}
	return 3.5
}

// Segments generates the 3D wireframe line segments for a gizmo at origin
// scaled by scale in mode. It allocates a new slice; use [Gizmo.AppendSegments] to reuse one.
func (g Gizmo) Segments(origin math3d.Vec3, scale float32, mode GizmoMode) []GizmoSegment {
	return g.AppendSegments(nil, origin, scale, mode)
}

// AppendSegments appends the segments [Gizmo.Segments] would return to dst and returns the extended slice, allocating nothing when dst has room.
func (g Gizmo) AppendSegments(dst []GizmoSegment, origin math3d.Vec3, scale float32, mode GizmoMode) []GizmoSegment {
	if !gizmoFinite32(scale) || scale <= 0 {
		scale = 1
	}
	switch mode {
	case GizmoRotate:
		return g.rotateSegments(dst, origin, scale)
	case GizmoScale:
		return g.scaleSegments(dst, origin, scale)
	default:
		return g.translateSegments(dst, origin, scale)
	}
}

// Planar translate and scale handles are the squares [planarMin, planarMax]^2 * scale in each axis plane; drawing and picking share these bounds so a click lands where the handle is drawn (#546).
const (
	planarMin              = 0.05
	planarMax              = 0.32
	gizmoScreenRotateScale = 1.2
)

// gizmoSegmentBuf is enough stack room for the default gizmo in every mode (including optional screen rotate ring), so drawing and picking it allocate nothing.
const gizmoSegmentBuf = 4 * 32

func (g Gizmo) translateSegments(segs []GizmoSegment, origin math3d.Vec3, scale float32) []GizmoSegment {
	q := g.orientation()
	ux := q.RotateVec3(math3d.Vec3UnitX())
	uy := q.RotateVec3(math3d.Vec3UnitY())
	uz := q.RotateVec3(math3d.Vec3UnitZ())

	axes := [3]struct {
		axis  GizmoAxis
		dir   math3d.Vec3
		perp1 math3d.Vec3
		perp2 math3d.Vec3
		color core.Color
	}{
		{AxisX, ux, uy, uz, gizmoColorX},
		{AxisY, uy, uz, ux, gizmoColorY},
		{AxisZ, uz, ux, uy, gizmoColorZ},
	}

	headBase := 0.82 * scale
	headRad := 0.08 * scale
	for _, a := range axes {
		tip := origin.Add(a.dir.Scale(scale))
		base := origin.Add(a.dir.Scale(headBase))
		segs = append(segs, GizmoSegment{A: origin, B: tip, Axis: a.axis, Color: a.color})
		segs = append(segs,
			GizmoSegment{A: tip, B: base.Add(a.perp1.Scale(headRad)), Axis: a.axis, Color: a.color},
			GizmoSegment{A: tip, B: base.Sub(a.perp1.Scale(headRad)), Axis: a.axis, Color: a.color},
			GizmoSegment{A: tip, B: base.Add(a.perp2.Scale(headRad)), Axis: a.axis, Color: a.color},
			GizmoSegment{A: tip, B: base.Sub(a.perp2.Scale(headRad)), Axis: a.axis, Color: a.color},
		)
	}

	// Planar translate handles: the outline of the square that pickTranslate tests.
	lo, hi := planarMin*scale, planarMax*scale
	planes := [3]struct {
		axis  GizmoAxis
		u, v  math3d.Vec3
		color core.Color
	}{
		{AxisXY, ux, uy, gizmoColorXY},
		{AxisXZ, ux, uz, gizmoColorXZ},
		{AxisYZ, uy, uz, gizmoColorYZ},
	}
	for _, pl := range planes {
		corner := func(a, b float32) math3d.Vec3 { return origin.Add(pl.u.Scale(a)).Add(pl.v.Scale(b)) }
		c0, c1, c2, c3 := corner(lo, lo), corner(hi, lo), corner(hi, hi), corner(lo, hi)
		segs = append(segs,
			GizmoSegment{A: c0, B: c1, Axis: pl.axis, Color: pl.color},
			GizmoSegment{A: c1, B: c2, Axis: pl.axis, Color: pl.color},
			GizmoSegment{A: c2, B: c3, Axis: pl.axis, Color: pl.color},
			GizmoSegment{A: c3, B: c0, Axis: pl.axis, Color: pl.color},
		)
	}
	// Screen-space center translate handle at origin.
	segs = appendOrientedCubeSegments(segs, origin, ux, uy, uz, 0.07*scale, AxisAll, gizmoColorAll)
	return segs
}

func (g Gizmo) rotateSegments(segs []GizmoSegment, origin math3d.Vec3, scale float32) []GizmoSegment {
	q := g.orientation()
	ux := q.RotateVec3(math3d.Vec3UnitX())
	uy := q.RotateVec3(math3d.Vec3UnitY())
	uz := q.RotateVec3(math3d.Vec3UnitZ())

	n := g.ringSegments()
	step := (2 * math.Pi) / float64(n)
	for i := range n {
		a0 := float64(i) * step
		a1 := float64(i+1) * step
		c0, s0 := float32(math.Cos(a0))*scale, float32(math.Sin(a0))*scale
		c1, s1 := float32(math.Cos(a1))*scale, float32(math.Sin(a1))*scale

		// AxisX ring lies in local YZ plane.
		segs = append(segs, GizmoSegment{
			A:     origin.Add(uy.Scale(c0)).Add(uz.Scale(s0)),
			B:     origin.Add(uy.Scale(c1)).Add(uz.Scale(s1)),
			Axis:  AxisX,
			Color: gizmoColorX,
		})
		// AxisY ring lies in local XZ plane.
		segs = append(segs, GizmoSegment{
			A:     origin.Add(ux.Scale(c0)).Add(uz.Scale(s0)),
			B:     origin.Add(ux.Scale(c1)).Add(uz.Scale(s1)),
			Axis:  AxisY,
			Color: gizmoColorY,
		})
		// AxisZ ring lies in local XY plane.
		segs = append(segs, GizmoSegment{
			A:     origin.Add(ux.Scale(c0)).Add(uy.Scale(s0)),
			B:     origin.Add(ux.Scale(c1)).Add(uy.Scale(s1)),
			Axis:  AxisZ,
			Color: gizmoColorZ,
		})
	}
	if vn, ok := g.viewAxis(); ok {
		ru, rv := gizmoOrthoBasis(vn)
		outerR := gizmoScreenRotateScale * scale
		for i := range n {
			a0 := float64(i) * step
			a1 := float64(i+1) * step
			c0, s0 := float32(math.Cos(a0))*outerR, float32(math.Sin(a0))*outerR
			c1, s1 := float32(math.Cos(a1))*outerR, float32(math.Sin(a1))*outerR
			segs = append(segs, GizmoSegment{
				A:     origin.Add(ru.Scale(c0)).Add(rv.Scale(s0)),
				B:     origin.Add(ru.Scale(c1)).Add(rv.Scale(s1)),
				Axis:  AxisScreen,
				Color: gizmoColorScreen,
			})
		}
	}
	return segs
}

func (g Gizmo) scaleSegments(segs []GizmoSegment, origin math3d.Vec3, scale float32) []GizmoSegment {
	q := g.orientation()
	ux := q.RotateVec3(math3d.Vec3UnitX())
	uy := q.RotateVec3(math3d.Vec3UnitY())
	uz := q.RotateVec3(math3d.Vec3UnitZ())

	axes := [3]struct {
		axis  GizmoAxis
		dir   math3d.Vec3
		color core.Color
	}{
		{AxisX, ux, gizmoColorX},
		{AxisY, uy, gizmoColorY},
		{AxisZ, uz, gizmoColorZ},
	}

	tipHalf := 0.065 * scale
	for _, a := range axes {
		tip := origin.Add(a.dir.Scale(scale))
		segs = append(segs, GizmoSegment{A: origin, B: tip, Axis: a.axis, Color: a.color})
		segs = appendOrientedCubeSegments(segs, tip, ux, uy, uz, tipHalf, a.axis, a.color)
	}
	// Planar scale handles: XY, XZ, YZ squares matching pickScale.
	lo, hi := planarMin*scale, planarMax*scale
	planes := [3]struct {
		axis  GizmoAxis
		u, v  math3d.Vec3
		color core.Color
	}{
		{AxisXY, ux, uy, gizmoColorXY},
		{AxisXZ, ux, uz, gizmoColorXZ},
		{AxisYZ, uy, uz, gizmoColorYZ},
	}
	for _, pl := range planes {
		corner := func(a, b float32) math3d.Vec3 { return origin.Add(pl.u.Scale(a)).Add(pl.v.Scale(b)) }
		c0, c1, c2, c3 := corner(lo, lo), corner(hi, lo), corner(hi, hi), corner(lo, hi)
		segs = append(segs,
			GizmoSegment{A: c0, B: c1, Axis: pl.axis, Color: pl.color},
			GizmoSegment{A: c1, B: c2, Axis: pl.axis, Color: pl.color},
			GizmoSegment{A: c2, B: c3, Axis: pl.axis, Color: pl.color},
			GizmoSegment{A: c3, B: c0, Axis: pl.axis, Color: pl.color},
		)
	}
	// Uniform scale cube handle at origin.
	segs = appendOrientedCubeSegments(segs, origin, ux, uy, uz, 0.09*scale, AxisAll, gizmoColorAll)
	return segs
}

func appendOrientedCubeSegments(segs []GizmoSegment, center, ux, uy, uz math3d.Vec3, half float32, axis GizmoAxis, color core.Color) []GizmoSegment {
	hx := ux.Scale(half)
	hy := uy.Scale(half)
	hz := uz.Scale(half)
	c := [8]math3d.Vec3{
		center.Sub(hx).Sub(hy).Sub(hz),
		center.Add(hx).Sub(hy).Sub(hz),
		center.Add(hx).Add(hy).Sub(hz),
		center.Sub(hx).Add(hy).Sub(hz),
		center.Sub(hx).Sub(hy).Add(hz),
		center.Add(hx).Sub(hy).Add(hz),
		center.Add(hx).Add(hy).Add(hz),
		center.Sub(hx).Add(hy).Add(hz),
	}
	edges := [12][2]int{
		{0, 1}, {1, 2}, {2, 3}, {3, 0},
		{4, 5}, {5, 6}, {6, 7}, {7, 4},
		{0, 4}, {1, 5}, {2, 6}, {3, 7},
	}
	for _, e := range edges {
		segs = append(segs, GizmoSegment{A: c[e[0]], B: c[e[1]], Axis: axis, Color: color})
	}
	return segs
}

func gizmoOrthoBasis(n math3d.Vec3) (u, v math3d.Vec3) {
	ref := math3d.Vec3Up()
	if math.Abs(float64(n.Dot(ref))) > 0.95 {
		ref = math3d.Vec3UnitX()
	}
	u = ref.Cross(n).Norm()
	v = n.Cross(u).Norm()
	return u, v
}

// PickAxis tests ray against the gizmo handles at origin with size scale in
// mode and returns the picked [GizmoAxis] and the hit ray parameter t >= 0.
// If no handle lies within the pick threshold, it returns (AxisNone, 0).
func (g Gizmo) PickAxis(ray math3d.Ray, origin math3d.Vec3, scale float32, mode GizmoMode) (GizmoAxis, float32) {
	if ray.Dir.LenSq() == 0 {
		return AxisNone, 0
	}
	if !gizmoFinite32(scale) || scale <= 0 {
		scale = 1
	}
	nRay := math3d.Ray{Origin: ray.Origin, Dir: ray.Dir.Norm()}
	tol := g.pickThreshold() * scale
	q := g.orientation()
	invQ := q.Conj()
	localRay := math3d.Ray{
		Origin: invQ.RotateVec3(nRay.Origin.Sub(origin)),
		Dir:    invQ.RotateVec3(nRay.Dir),
	}

	switch mode {
	case GizmoRotate:
		return g.pickRotate(nRay, localRay, origin, scale, tol)
	case GizmoScale:
		return g.pickScale(localRay, math3d.Vec3Zero(), scale, tol)
	default:
		return g.pickTranslate(localRay, math3d.Vec3Zero(), scale, tol)
	}
}

func (g Gizmo) pickTranslate(ray math3d.Ray, origin math3d.Vec3, scale, tol float32) (GizmoAxis, float32) {
	// Test center screen-space translate handle (matches the 0.07*scale center cube).
	centerHit := false
	centerT := float32(math.Inf(1))
	centerSphere := math3d.Sphere{Center: origin, Radius: 0.08 * scale}
	if t, hit := ray.IntersectSphere(centerSphere); hit {
		centerHit = true
		centerT = t
	}

	shaftAxis := AxisNone
	shaftDist := float32(math.Inf(1))
	shaftT := float32(math.Inf(1))

	// Test primary axis shafts.
	axes := [3]struct {
		axis GizmoAxis
		dir  math3d.Vec3
	}{
		{AxisX, math3d.Vec3UnitX()},
		{AxisY, math3d.Vec3UnitY()},
		{AxisZ, math3d.Vec3UnitZ()},
	}
	for _, a := range axes {
		d, t := raySegmentDistance(ray, origin, origin.Add(a.dir.Scale(scale)))
		if d <= tol && (d < shaftDist-1e-5 || (math3d.ApproxEqual(d, shaftDist, 1e-5) && t < shaftT)) {
			shaftAxis = a.axis
			shaftDist = d
			shaftT = t
		}
	}

	// Test the planar translate handles, the squares translateSegments draws.
	planeAxis := AxisNone
	planeT := float32(math.Inf(1))
	minP := planarMin * scale
	maxP := planarMax * scale
	planes := [3]struct {
		axis   GizmoAxis
		normal math3d.Vec3
		u, v   math3d.Vec3
	}{
		{AxisXY, math3d.Vec3UnitZ(), math3d.Vec3UnitX(), math3d.Vec3UnitY()},
		{AxisXZ, math3d.Vec3UnitY(), math3d.Vec3UnitX(), math3d.Vec3UnitZ()},
		{AxisYZ, math3d.Vec3UnitX(), math3d.Vec3UnitY(), math3d.Vec3UnitZ()},
	}
	for _, p := range planes {
		t, hit := ray.IntersectPlane(math3d.PlaneFromPointNormal(origin, p.normal))
		if !hit || t >= planeT {
			continue
		}
		local := ray.At(t).Sub(origin)
		lu := local.Dot(p.u)
		lv := local.Dot(p.v)
		if lu >= minP && lu <= maxP && lv >= minP && lv <= maxP {
			planeAxis = p.axis
			planeT = t
		}
	}
	if centerHit {
		// If a planar handle lies clearly in front of the center handle along the view ray,
		// let the closer plane handle win; otherwise the center handle takes priority.
		if planeAxis != AxisNone && planeT < centerT-0.02*scale {
			return planeAxis, planeT
		}
		return AxisAll, centerT
	}
	if shaftAxis != AxisNone && planeAxis != AxisNone {
		if planeT < shaftT-tol {
			return planeAxis, planeT
		}
		return shaftAxis, shaftT
	}
	if shaftAxis != AxisNone {
		return shaftAxis, shaftT
	}
	if planeAxis != AxisNone {
		return planeAxis, planeT
	}
	return AxisNone, 0
}

func (g Gizmo) pickScale(ray math3d.Ray, origin math3d.Vec3, scale, tol float32) (GizmoAxis, float32) {
	// Center uniform-scale handle takes priority unless a planar handle lies clearly in front.
	centerHit := false
	centerT := float32(math.Inf(1))
	centerSphere := math3d.Sphere{Center: origin, Radius: 0.14 * scale}
	if t, hit := ray.IntersectSphere(centerSphere); hit {
		centerHit = true
		centerT = t
	}

	shaftAxis := AxisNone
	shaftDist := float32(math.Inf(1))
	shaftT := float32(math.Inf(1))

	axes := [3]struct {
		axis GizmoAxis
		dir  math3d.Vec3
	}{
		{AxisX, math3d.Vec3UnitX()},
		{AxisY, math3d.Vec3UnitY()},
		{AxisZ, math3d.Vec3UnitZ()},
	}
	for _, a := range axes {
		d, t := raySegmentDistance(ray, origin, origin.Add(a.dir.Scale(scale)))
		if d <= tol && (d < shaftDist-1e-5 || (math3d.ApproxEqual(d, shaftDist, 1e-5) && t < shaftT)) {
			shaftAxis = a.axis
			shaftDist = d
			shaftT = t
		}
	}

	// Planar scale handles: the squares scaleSegments draws.
	planeAxis := AxisNone
	planeT := float32(math.Inf(1))
	minP := planarMin * scale
	maxP := planarMax * scale
	planes := [3]struct {
		axis   GizmoAxis
		normal math3d.Vec3
		u, v   math3d.Vec3
	}{
		{AxisXY, math3d.Vec3UnitZ(), math3d.Vec3UnitX(), math3d.Vec3UnitY()},
		{AxisXZ, math3d.Vec3UnitY(), math3d.Vec3UnitX(), math3d.Vec3UnitZ()},
		{AxisYZ, math3d.Vec3UnitX(), math3d.Vec3UnitY(), math3d.Vec3UnitZ()},
	}
	for _, p := range planes {
		t, hit := ray.IntersectPlane(math3d.PlaneFromPointNormal(origin, p.normal))
		if !hit || t >= planeT {
			continue
		}
		local := ray.At(t).Sub(origin)
		lu := local.Dot(p.u)
		lv := local.Dot(p.v)
		if lu >= minP && lu <= maxP && lv >= minP && lv <= maxP {
			planeAxis = p.axis
			planeT = t
		}
	}

	if centerHit {
		if planeAxis != AxisNone && planeT < centerT-0.02*scale {
			return planeAxis, planeT
		}
		return AxisAll, centerT
	}
	if shaftAxis != AxisNone && planeAxis != AxisNone {
		if planeT < shaftT-tol {
			return planeAxis, planeT
		}
		return shaftAxis, shaftT
	}
	if shaftAxis != AxisNone {
		return shaftAxis, shaftT
	}
	if planeAxis != AxisNone {
		return planeAxis, planeT
	}
	return AxisNone, 0
}

func (g Gizmo) pickRotate(worldRay, localRay math3d.Ray, origin math3d.Vec3, scale, tol float32) (GizmoAxis, float32) {
	bestAxis := AxisNone
	bestDist := float32(math.Inf(1))
	bestT := float32(math.Inf(1))

	rings := [3]struct {
		axis   GizmoAxis
		normal math3d.Vec3
	}{
		{AxisX, math3d.Vec3UnitX()},
		{AxisY, math3d.Vec3UnitY()},
		{AxisZ, math3d.Vec3UnitZ()},
	}
	for _, r := range rings {
		t, hit := localRay.IntersectPlane(math3d.PlaneFromPointNormal(math3d.Vec3Zero(), r.normal))
		if !hit {
			continue
		}
		p := localRay.At(t)
		radialErr := float32(math.Abs(float64(p.Len() - scale)))
		if radialErr <= tol && (radialErr < bestDist-1e-5 || (math3d.ApproxEqual(radialErr, bestDist, 1e-5) && t < bestT)) {
			bestAxis = r.axis
			bestDist = radialErr
			bestT = t
		}
	}
	// Also test against the tessellated local ring segments so rays near an edge-on
	// ring are not stolen by a more distant face-on ring.
	localGizmo := Gizmo{RingSegments: g.RingSegments}
	var buf [gizmoSegmentBuf]GizmoSegment
	for _, seg := range localGizmo.rotateSegments(buf[:0], math3d.Vec3Zero(), scale) {
		d, t := raySegmentDistance(localRay, seg.A, seg.B)
		if d <= tol && (d < bestDist-1e-5 || (math3d.ApproxEqual(d, bestDist, 1e-5) && t < bestT)) {
			bestAxis = seg.Axis
			bestDist = d
			bestT = t
		}
	}
	// Test view-aligned outer rotate ring when ViewDir is set.
	if vn, ok := g.viewAxis(); ok {
		outerR := gizmoScreenRotateScale * scale
		if t, hit := worldRay.IntersectPlane(math3d.PlaneFromPointNormal(origin, vn)); hit {
			radialErr := float32(math.Abs(float64(worldRay.At(t).Dist(origin) - outerR)))
			if radialErr <= tol && (radialErr < bestDist-1e-5 || (math3d.ApproxEqual(radialErr, bestDist, 1e-5) && t < bestT)) {
				bestAxis = AxisScreen
				bestDist = radialErr
				bestT = t
			}
		}
	}
	if bestAxis == AxisNone {
		return AxisNone, 0
	}
	return bestAxis, bestT
}

// DragTranslate computes the exact constrained 3D world-space translation delta
// along axis (in g's Orientation frame, world space by default) from startRay
// to currentRay relative to origin.
// When snap > 0, each active delta component is rounded to the nearest multiple
// of snap.
func (g Gizmo) DragTranslate(origin math3d.Vec3, axis GizmoAxis, startRay, currentRay math3d.Ray, snap float32) math3d.Vec3 {
	if startRay.Dir.LenSq() == 0 || currentRay.Dir.LenSq() == 0 {
		return math3d.Vec3Zero()
	}
	r0 := math3d.Ray{Origin: startRay.Origin, Dir: startRay.Dir.Norm()}
	r1 := math3d.Ray{Origin: currentRay.Origin, Dir: currentRay.Dir.Norm()}
	q := g.orientation()

	switch axis {
	case AxisX, AxisY, AxisZ:
		u := q.RotateVec3(axisDirection(axis))
		s0, ok0 := closestParamOnLine(origin, u, r0)
		s1, ok1 := closestParamOnLine(origin, u, r1)
		if !ok0 || !ok1 {
			return math3d.Vec3Zero()
		}
		delta := snapFloat(s1-s0, snap)
		return u.Scale(delta)

	case AxisXY, AxisXZ, AxisYZ:
		u0, v0, n0 := planeBasisForAxis(axis)
		u := q.RotateVec3(u0)
		v := q.RotateVec3(v0)
		n := q.RotateVec3(n0)
		const minPlaneCos = 0.02
		if math.Abs(float64(r0.Dir.Dot(n))) < minPlaneCos || math.Abs(float64(r1.Dir.Dot(n))) < minPlaneCos {
			return math3d.Vec3Zero()
		}
		pl := math3d.PlaneFromPointNormal(origin, n)
		t0, ok0 := r0.IntersectPlane(pl)
		t1, ok1 := r1.IntersectPlane(pl)
		if !ok0 || !ok1 {
			return math3d.Vec3Zero()
		}
		delta := r1.At(t1).Sub(r0.At(t0))
		du := snapFloat(delta.Dot(u), snap)
		dv := snapFloat(delta.Dot(v), snap)
		return u.Scale(du).Add(v.Scale(dv))

	case AxisAll:
		n := r0.Dir.Neg()
		const minPlaneCos = 0.02
		if math.Abs(float64(r1.Dir.Dot(n))) < minPlaneCos {
			return math3d.Vec3Zero()
		}
		pl := math3d.PlaneFromPointNormal(origin, n)
		t0, ok0 := r0.IntersectPlane(pl)
		t1, ok1 := r1.IntersectPlane(pl)
		if !ok0 || !ok1 {
			return math3d.Vec3Zero()
		}
		delta := r1.At(t1).Sub(r0.At(t0))
		return snapVec3ForAxis(delta, AxisAll, snap)

	default:
		return math3d.Vec3Zero()
	}
}

func (g Gizmo) rotateAxisDir(axis GizmoAxis, fallbackRay math3d.Ray) math3d.Vec3 {
	if axis == AxisScreen {
		if vn, ok := g.viewAxis(); ok {
			return vn
		}
		if fallbackRay.Dir.LenSq() > 0 {
			return fallbackRay.Dir.Neg().Norm()
		}
		return math3d.Vec3Zero()
	}
	u := axisDirection(axis)
	if u.LenSq() == 0 {
		return math3d.Vec3Zero()
	}
	return g.orientation().RotateVec3(u)
}

// DragRotate computes the signed right-handed rotation angle in radians around
// axis (AxisX, AxisY, AxisZ in g's Orientation frame, or AxisScreen around
// ViewDir) from startRay to currentRay relative to origin.
// When snap > 0, the angle is rounded to the nearest multiple of snap radians.
func (g Gizmo) DragRotate(origin math3d.Vec3, axis GizmoAxis, startRay, currentRay math3d.Ray, snap float32) float32 {
	if startRay.Dir.LenSq() == 0 || currentRay.Dir.LenSq() == 0 {
		return 0
	}
	r0 := math3d.Ray{Origin: startRay.Origin, Dir: startRay.Dir.Norm()}
	r1 := math3d.Ray{Origin: currentRay.Origin, Dir: currentRay.Dir.Norm()}
	u := g.rotateAxisDir(axis, r0)
	if u.LenSq() == 0 {
		return 0
	}
	const minPlaneCos = 0.02
	if math.Abs(float64(r0.Dir.Dot(u))) < minPlaneCos || math.Abs(float64(r1.Dir.Dot(u))) < minPlaneCos {
		return 0
	}

	pl := math3d.PlaneFromPointNormal(origin, u)
	t0, ok0 := r0.IntersectPlane(pl)
	t1, ok1 := r1.IntersectPlane(pl)
	if !ok0 || !ok1 {
		return 0
	}

	v0 := r0.At(t0).Sub(origin)
	v1 := r1.At(t1).Sub(origin)
	if v0.LenSq() < 1e-8 || v1.LenSq() < 1e-8 {
		return 0
	}
	v0 = v0.Norm()
	v1 = v1.Norm()

	sinA := u.Dot(v0.Cross(v1))
	cosA := v0.Dot(v1)
	angle := float32(math.Atan2(float64(sinA), float64(cosA)))
	return snapFloat(angle, snap)
}

// DragRotateQuat is a convenience wrapper around [Gizmo.DragRotate] returning
// the rotation delta as a unit [math3d.Quat].
func (g Gizmo) DragRotateQuat(origin math3d.Vec3, axis GizmoAxis, startRay, currentRay math3d.Ray, snap float32) math3d.Quat {
	u := g.rotateAxisDir(axis, startRay)
	if u.LenSq() == 0 {
		return math3d.QuatIdentity()
	}
	return math3d.QuatFromAxisAngle(u, g.DragRotate(origin, axis, startRay, currentRay, snap))
}

// DragScale computes the constrained additive 3D scale delta along axis (in
// g's Orientation local axis coordinates) from startRay to currentRay relative
// to origin (zero when the rays match; apply as startScale.Add(delta)).
//
// For single axes (AxisX/AxisY/AxisZ) and planes (AxisXY/AxisXZ/AxisYZ), only
// the active local components vary. For AxisAll, all three components receive
// the same uniform delta. When snap > 0, active components are rounded to the
// nearest multiple of snap.
func (g Gizmo) DragScale(origin math3d.Vec3, axis GizmoAxis, startRay, currentRay math3d.Ray, snap float32) math3d.Vec3 {
	if startRay.Dir.LenSq() == 0 || currentRay.Dir.LenSq() == 0 {
		return math3d.Vec3Zero()
	}
	r0 := math3d.Ray{Origin: startRay.Origin, Dir: startRay.Dir.Norm()}
	r1 := math3d.Ray{Origin: currentRay.Origin, Dir: currentRay.Dir.Norm()}
	q := g.orientation()

	switch axis {
	case AxisX, AxisY, AxisZ:
		uLocal := axisDirection(axis)
		u := q.RotateVec3(uLocal)
		s0, ok0 := closestParamOnLine(origin, u, r0)
		s1, ok1 := closestParamOnLine(origin, u, r1)
		if !ok0 || !ok1 {
			return math3d.Vec3Zero()
		}
		return uLocal.Scale(snapFloat(s1-s0, snap))

	case AxisXY, AxisXZ, AxisYZ:
		u0, v0, n0 := planeBasisForAxis(axis)
		u := q.RotateVec3(u0)
		v := q.RotateVec3(v0)
		n := q.RotateVec3(n0)
		const minPlaneCos = 0.02
		if math.Abs(float64(r0.Dir.Dot(n))) < minPlaneCos || math.Abs(float64(r1.Dir.Dot(n))) < minPlaneCos {
			return math3d.Vec3Zero()
		}
		pl := math3d.PlaneFromPointNormal(origin, n)
		t0, ok0 := r0.IntersectPlane(pl)
		t1, ok1 := r1.IntersectPlane(pl)
		if !ok0 || !ok1 {
			return math3d.Vec3Zero()
		}
		delta := r1.At(t1).Sub(r0.At(t0))
		du := snapFloat(delta.Dot(u), snap)
		dv := snapFloat(delta.Dot(v), snap)
		return u0.Scale(du).Add(v0.Scale(dv))

	case AxisAll:
		normal := r0.Dir.Neg()
		const minPlaneCos = 0.02
		if math.Abs(float64(r1.Dir.Dot(normal))) < minPlaneCos {
			return math3d.Vec3Zero()
		}
		pl := math3d.PlaneFromPointNormal(origin, normal)
		t0, ok0 := r0.IntersectPlane(pl)
		t1, ok1 := r1.IntersectPlane(pl)
		if !ok0 || !ok1 {
			return math3d.Vec3Zero()
		}
		p0 := r0.At(t0)
		p1 := r1.At(t1)
		d0 := p0.Dist(origin)
		var uniform float32
		if d0 > 1e-4 {
			uniform = p1.Dist(origin) - d0
		} else {
			// Start ray hits right at origin: project motion onto a stable
			// view-plane right axis so dragging right increases uniform scale.
			up := math3d.Vec3Up()
			if math.Abs(float64(normal.Dot(up))) > 0.95 {
				up = math3d.Vec3UnitZ()
			}
			right := up.Cross(normal).Norm()
			uniform = p1.Sub(p0).Dot(right)
		}
		uniform = snapFloat(uniform, snap)
		return math3d.Vec3{X: uniform, Y: uniform, Z: uniform}
	default:
		return math3d.Vec3Zero()
	}
}

// DrawGizmo projects and draws a 3D gizmo into d using default [Gizmo] settings,
// clipping segments against the near plane and highlighting activeAxis on top.
func DrawGizmo(d *core.Drawing, viewProj math3d.Mat4, viewport core.Bounds, origin math3d.Vec3, scale float32, mode GizmoMode, activeAxis GizmoAxis) {
	(Gizmo{}).DrawGizmo(d, viewProj, viewport, origin, scale, mode, activeAxis)
}

// DrawGizmo projects and draws g's 3D wireframe handles into d with near-plane
// clipping, drawing activeAxis segments highlighted and thicker on top.
func (g Gizmo) DrawGizmo(d *core.Drawing, viewProj math3d.Mat4, viewport core.Bounds, origin math3d.Vec3, scale float32, mode GizmoMode, activeAxis GizmoAxis) {
	if d == nil || viewport.Size.Width <= 0 || viewport.Size.Height <= 0 {
		return
	}
	var buf [gizmoSegmentBuf]GizmoSegment
	segs := g.AppendSegments(buf[:0], origin, scale, mode)
	if len(segs) == 0 {
		return
	}

	d.Save()
	d.SetLineCap(core.CapRound).SetLineJoin(core.JoinRound)

	drawPass := func(wantActive bool) {
		var (
			open     bool
			curColor core.Color
			curWidth float32
		)
		flush := func() {
			if open {
				d.Stroke()
				open = false
			}
		}
		for _, seg := range segs {
			isActive := activeAxis != AxisNone && (activeAxis == AxisAll || seg.Axis == activeAxis)
			if isActive != wantActive {
				continue
			}
			ax, ay, bx, by, ok := projectSegment(seg.A, seg.B, viewProj, viewport, g.DepthNO)
			if !ok {
				continue
			}
			col := seg.Color
			w := g.lineWidth()
			if isActive {
				col = gizmoColorActive
				w = g.activeLineWidth()
			}
			if !open || col != curColor || w != curWidth {
				flush()
				curColor = col
				curWidth = w
				d.SetStrokeColor(curColor).SetLineWidth(curWidth).BeginPath()
				open = true
			}
			d.MoveTo(ax, ay).LineTo(bx, by)
		}
		flush()
	}

	// Draw inactive axes first, then active axis on top for clear visibility.
	drawPass(false)
	drawPass(true)
	d.Restore()
}

// DrawTransformControls draws a [scene3d.TransformControls]'s current gizmo
// handles into d for cam and viewport, automatically applying local/world
// orientation, camera-distance scaling, the view-aligned outer rotate ring,
// and active/hovered handle highlighting.
func DrawTransformControls(d *core.Drawing, cam *scene3d.Camera, viewport core.Bounds, tc *scene3d.TransformControls) {
	if d == nil || cam == nil || tc == nil || tc.Node == nil {
		return
	}
	g := Gizmo{
		Orientation:   tc.Orientation(),
		ViewDir:       cam.Forward().Neg(),
		PickThreshold: tc.PickThreshold,
	}
	axis := tc.ActiveAxis()
	if axis == scene3d.TransformAxisNone {
		axis = tc.HoverAxis()
	}
	g.DrawGizmo(d, cam.ViewProj(), viewport, tc.Origin(), tc.GizmoScale(cam), gizmoModeFromScene3D(tc.Mode), gizmoAxisFromScene3D(axis))
}

func gizmoModeFromScene3D(m scene3d.TransformMode) GizmoMode {
	switch m {
	case scene3d.TransformRotate:
		return GizmoRotate
	case scene3d.TransformScale:
		return GizmoScale
	default:
		return GizmoTranslate
	}
}

func gizmoAxisFromScene3D(a scene3d.TransformAxis) GizmoAxis {
	switch a {
	case scene3d.TransformAxisX:
		return AxisX
	case scene3d.TransformAxisY:
		return AxisY
	case scene3d.TransformAxisZ:
		return AxisZ
	case scene3d.TransformAxisXY:
		return AxisXY
	case scene3d.TransformAxisXZ:
		return AxisXZ
	case scene3d.TransformAxisYZ:
		return AxisYZ
	case scene3d.TransformAxisAll:
		return AxisAll
	case scene3d.TransformAxisScreen:
		return AxisScreen
	default:
		return AxisNone
	}
}

func axisDirection(axis GizmoAxis) math3d.Vec3 {
	switch axis {
	case AxisX:
		return math3d.Vec3UnitX()
	case AxisY:
		return math3d.Vec3UnitY()
	case AxisZ:
		return math3d.Vec3UnitZ()
	default:
		return math3d.Vec3Zero()
	}
}

func planeBasisForAxis(axis GizmoAxis) (u, v, n math3d.Vec3) {
	switch axis {
	case AxisXY:
		return math3d.Vec3UnitX(), math3d.Vec3UnitY(), math3d.Vec3UnitZ()
	case AxisXZ:
		return math3d.Vec3UnitX(), math3d.Vec3UnitZ(), math3d.Vec3UnitY()
	case AxisYZ:
		return math3d.Vec3UnitY(), math3d.Vec3UnitZ(), math3d.Vec3UnitX()
	default:
		return math3d.Vec3Zero(), math3d.Vec3Zero(), math3d.Vec3Zero()
	}
}

func snapFloat(v, snap float32) float32 {
	if snap <= 0 {
		return v
	}
	return float32(math.Round(float64(v)/float64(snap))) * snap
}

func snapVec3ForAxis(v math3d.Vec3, axis GizmoAxis, snap float32) math3d.Vec3 {
	switch axis {
	case AxisXY:
		return math3d.Vec3{X: snapFloat(v.X, snap), Y: snapFloat(v.Y, snap), Z: 0}
	case AxisXZ:
		return math3d.Vec3{X: snapFloat(v.X, snap), Y: 0, Z: snapFloat(v.Z, snap)}
	case AxisYZ:
		return math3d.Vec3{X: 0, Y: snapFloat(v.Y, snap), Z: snapFloat(v.Z, snap)}
	case AxisAll:
		return math3d.Vec3{X: snapFloat(v.X, snap), Y: snapFloat(v.Y, snap), Z: snapFloat(v.Z, snap)}
	default:
		return v
	}
}

// closestParamOnLine returns the parameter s on line L(s) = lineOrigin + s*lineDir
// (|lineDir| == 1) closest to ray (|ray.Dir| == 1). Returns false when nearly
// parallel or when the closest point on the ray lies behind ray.Origin (t < 0).
func closestParamOnLine(lineOrigin, lineDir math3d.Vec3, ray math3d.Ray) (float32, bool) {
	const minLineSinSq = 0.02 * 0.02
	w := ray.Origin.Sub(lineOrigin)
	b := ray.Dir.Dot(lineDir)
	denom := 1 - b*b
	if denom < minLineSinSq {
		return 0, false
	}
	wd := w.Dot(ray.Dir)
	wl := w.Dot(lineDir)
	tRay := (b*wl - wd) / denom
	if !gizmoFinite32(tRay) || tRay < 0 {
		return 0, false
	}
	s := (wl - b*wd) / denom
	if !gizmoFinite32(s) {
		return 0, false
	}
	return s, true
}

// raySegmentDistance computes the shortest Euclidean distance between a unit-dir
// ray (t >= 0) and line segment [a, b], returning (distance, rayT).
func raySegmentDistance(ray math3d.Ray, a, b math3d.Vec3) (dist, rayT float32) {
	u := ray.Dir
	v := b.Sub(a)
	w0 := ray.Origin.Sub(a)

	bv := u.Dot(v)
	c := v.LenSq()
	d := u.Dot(w0)
	e := v.Dot(w0)

	var s, t float32
	if c < 1e-10 {
		s = 0
		t = max(0, -d)
	} else {
		denom := c - bv*bv
		if denom < 1e-7 {
			s = math3d.Clamp(-e/c, 0, 1)
			t = max(0, bv*s-d)
		} else {
			s = math3d.Clamp((e-bv*d)/denom, 0, 1)
			t = bv*s - d
			if t < 0 {
				t = 0
				s = math3d.Clamp(-e/c, 0, 1)
			}
		}
	}

	pRay := ray.At(t)
	pSeg := a.Add(v.Scale(s))
	return pRay.Dist(pSeg), t
}

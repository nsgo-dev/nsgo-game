package camera

import (
	"errors"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// Confiner3DKind selects the bounding volume shape of a Confiner3D.
type Confiner3DKind uint8

const (
	// ConfinerBox confines the camera inside an axis-aligned math3d.AABB.
	ConfinerBox Confiner3DKind = iota
	// ConfinerOrientedBox confines the camera inside an oriented box (Center, Rot, HalfExtents).
	ConfinerOrientedBox
	// ConfinerConvex confines the camera inside the intersection of outward half-space Planes (Normal · p + D <= -Padding).
	ConfinerConvex
)

// ErrDegenerateConfiner is returned by NewConvexHullConfiner3D when the points do not span a 3D volume.
var ErrDegenerateConfiner = errors.New("camera: points do not span a convex 3D volume")

// Confiner3D keeps a 3D camera pose inside an axis-aligned box, an oriented box, or a convex polyhedron, with optional exponential smoothing.
type Confiner3D struct {
	Kind        Confiner3DKind
	Box         math3d.AABB
	Center      math3d.Vec3
	Rot         math3d.Quat
	HalfExtents math3d.Vec3
	// Planes holds the outward-facing half-space planes of a ConfinerConvex volume: a point p is inside when p.SignedDist(pos) <= -Padding for every plane.
	Planes []math3d.Plane
	// Padding shrinks every boundary inward by this distance (e.g. camera near-plane radius); negative values are treated as 0.
	Padding float32
	// Smoothing is the exponential damping rate (1/s) applied when clamping or entering the volume; <= 0 clamps immediately.
	Smoothing float32

	hasPrev bool
	prevPos math3d.Vec3
	// scratch buffers for zero-alloc Dykstra projection on convex volumes.
	dykstraInc []math3d.Vec3
}

// NewBoxConfiner3D returns a Confiner3D clamping poses inside box.
func NewBoxConfiner3D(box math3d.AABB) *Confiner3D {
	return &Confiner3D{
		Kind: ConfinerBox,
		Box:  box,
	}
}

// NewOrientedBoxConfiner3D returns a Confiner3D clamping poses inside an oriented box centered at center with orientation rot and half-extents halfExtents.
func NewOrientedBoxConfiner3D(center math3d.Vec3, rot math3d.Quat, halfExtents math3d.Vec3) *Confiner3D {
	if rot == (math3d.Quat{}) {
		rot = math3d.QuatIdentity()
	}
	return &Confiner3D{
		Kind:        ConfinerOrientedBox,
		Center:      center,
		Rot:         rot.Norm(),
		HalfExtents: halfExtents,
	}
}

// NewConvexConfiner3D returns a Confiner3D from outward half-space planes (Normal·p + D <= 0 inside).
func NewConvexConfiner3D(planes []math3d.Plane) *Confiner3D {
	normed := make([]math3d.Plane, 0, len(planes))
	for _, pl := range planes {
		if pl.Normal.LenSq() > 1e-12 && isFiniteVec3(pl.Normal) && isFinite32(pl.D) {
			normed = append(normed, pl.Normalized())
		}
	}
	return &Confiner3D{
		Kind:   ConfinerConvex,
		Planes: normed,
	}
}

// NewConvexHullConfiner3D builds a ConfinerConvex from the convex hull of points.
// Returns ErrDegenerateConfiner if points are fewer than 4 or coplanar/collinear/non-finite.
func NewConvexHullConfiner3D(points []math3d.Vec3) (*Confiner3D, error) {
	planes, err := convexHullPlanes(points)
	if err != nil {
		return nil, err
	}
	return &Confiner3D{
		Kind:   ConfinerConvex,
		Planes: planes,
	}, nil
}

// Reset clears the confiner's smoothed position history so the next Step initializes cleanly.
func (c *Confiner3D) Reset() {
	if c != nil {
		c.hasPrev = false
		c.prevPos = math3d.Vec3{}
	}
}

func (c *Confiner3D) effectivePadding() float32 {
	if !isFinite32(c.Padding) || c.Padding <= 0 {
		return 0
	}
	return c.Padding
}

// Contains reports whether p lies inside (or on the padded boundary of) the confiner volume.
func (c *Confiner3D) Contains(p math3d.Vec3) bool {
	if c == nil || !isFiniteVec3(p) {
		return true
	}
	pad := c.effectivePadding()
	switch c.Kind {
	case ConfinerBox:
		if !isFiniteVec3(c.Box.Min) || !isFiniteVec3(c.Box.Max) || c.Box.Empty() {
			return true
		}
		loX, hiX := clampedAxisRange(c.Box.Min.X, c.Box.Max.X, pad)
		loY, hiY := clampedAxisRange(c.Box.Min.Y, c.Box.Max.Y, pad)
		loZ, hiZ := clampedAxisRange(c.Box.Min.Z, c.Box.Max.Z, pad)
		const eps = 1e-4
		return p.X >= loX-eps && p.X <= hiX+eps &&
			p.Y >= loY-eps && p.Y <= hiY+eps &&
			p.Z >= loZ-eps && p.Z <= hiZ+eps
	case ConfinerOrientedBox:
		if !isFiniteVec3(c.Center) {
			return true
		}
		q := finiteQuatOrIdentity(c.Rot)
		local := q.Conj().RotateVec3(p.Sub(c.Center))
		hx := max(float32(0), finiteOrZero32(c.HalfExtents.X)-pad)
		hy := max(float32(0), finiteOrZero32(c.HalfExtents.Y)-pad)
		hz := max(float32(0), finiteOrZero32(c.HalfExtents.Z)-pad)
		const eps = 1e-4
		return math.Abs(float64(local.X)) <= float64(hx)+eps &&
			math.Abs(float64(local.Y)) <= float64(hy)+eps &&
			math.Abs(float64(local.Z)) <= float64(hz)+eps
	case ConfinerConvex:
		if len(c.Planes) == 0 {
			return true
		}
		const eps = 1e-4
		for _, pl := range c.Planes {
			if pl.Normal.LenSq() < 1e-12 {
				continue
			}
			n := pl.Normalized()
			if n.SignedDist(p)+pad > eps {
				return false
			}
		}
		return true
	default:
		return true
	}
}

// Clamp returns the closest point to p inside the confiner volume (without smoothing).
func (c *Confiner3D) Clamp(p math3d.Vec3) math3d.Vec3 {
	if c == nil || !isFiniteVec3(p) {
		return finiteVec3OrZero(p)
	}
	pad := c.effectivePadding()
	switch c.Kind {
	case ConfinerBox:
		if !isFiniteVec3(c.Box.Min) || !isFiniteVec3(c.Box.Max) || c.Box.Empty() {
			return p
		}
		loX, hiX := clampedAxisRange(c.Box.Min.X, c.Box.Max.X, pad)
		loY, hiY := clampedAxisRange(c.Box.Min.Y, c.Box.Max.Y, pad)
		loZ, hiZ := clampedAxisRange(c.Box.Min.Z, c.Box.Max.Z, pad)
		return math3d.Vec3{
			X: math3d.Clamp(p.X, loX, hiX),
			Y: math3d.Clamp(p.Y, loY, hiY),
			Z: math3d.Clamp(p.Z, loZ, hiZ),
		}
	case ConfinerOrientedBox:
		center := finiteVec3OrZero(c.Center)
		q := finiteQuatOrIdentity(c.Rot)
		local := q.Conj().RotateVec3(p.Sub(center))
		hx := max(float32(0), finiteOrZero32(c.HalfExtents.X)-pad)
		hy := max(float32(0), finiteOrZero32(c.HalfExtents.Y)-pad)
		hz := max(float32(0), finiteOrZero32(c.HalfExtents.Z)-pad)
		clamped := math3d.Vec3{
			X: math3d.Clamp(local.X, -hx, hx),
			Y: math3d.Clamp(local.Y, -hy, hy),
			Z: math3d.Clamp(local.Z, -hz, hz),
		}
		return center.Add(q.RotateVec3(clamped))
	case ConfinerConvex:
		return c.clampConvex(p, pad)
	default:
		return p
	}
}

func clampedAxisRange(lo, hi, pad float32) (float32, float32) {
	if lo > hi {
		lo, hi = hi, lo
	}
	a, b := lo+pad, hi-pad
	if a > b {
		mid := 0.5 * (lo + hi)
		return mid, mid
	}
	return a, b
}

func (c *Confiner3D) clampConvex(p math3d.Vec3, pad float32) math3d.Vec3 {
	n := len(c.Planes)
	if n == 0 {
		return p
	}
	// Quick exit when already inside every half-space.
	outside := false
	for i := range n {
		pl := c.Planes[i]
		if pl.Normal.LenSq() < 1e-12 {
			continue
		}
		np := pl.Normalized()
		if np.SignedDist(p)+pad > 1e-6 {
			outside = true
			break
		}
	}
	if !outside {
		return p
	}

	if cap(c.dykstraInc) < n {
		c.dykstraInc = make([]math3d.Vec3, n)
	} else {
		c.dykstraInc = c.dykstraInc[:n]
		clear(c.dykstraInc)
	}

	// Dykstra's alternating projection onto convex half-spaces finds the exact closest point.
	x := p
	const maxIter = 24
	for iter := range maxIter {
		maxChangeSq := float32(0)
		for i := range n {
			pl := c.Planes[i]
			if pl.Normal.LenSq() < 1e-12 {
				continue
			}
			np := pl.Normalized()
			y := x.Add(c.dykstraInc[i])
			sd := np.SignedDist(y) + pad
			var proj math3d.Vec3
			if sd > 0 {
				proj = y.Sub(np.Normal.Scale(sd))
			} else {
				proj = y
			}
			c.dykstraInc[i] = y.Sub(proj)
			diff := proj.Sub(x).LenSq()
			if diff > maxChangeSq {
				maxChangeSq = diff
			}
			x = proj
		}
		if iter >= 1 && maxChangeSq < 1e-10 {
			break
		}
	}
	// Final feasibility pass so tiny floating-point residuals never leave x slightly outside.
	for range 4 {
		fixed := true
		for i := range n {
			pl := c.Planes[i]
			if pl.Normal.LenSq() < 1e-12 {
				continue
			}
			np := pl.Normalized()
			sd := np.SignedDist(x) + pad
			if sd > 1e-5 {
				x = x.Sub(np.Normal.Scale(sd))
				fixed = false
			}
		}
		if fixed {
			break
		}
	}
	return x
}

// Snap immediately clamps p inside the confiner and resets smoothing history to the clamped point.
func (c *Confiner3D) Snap(p math3d.Vec3) math3d.Vec3 {
	clamped := c.Clamp(p)
	if c != nil {
		c.prevPos = clamped
		c.hasPrev = true
	}
	return clamped
}

// Step confines p over dt.
//
// Inside the volume, Step introduces zero lag when the previous position was also inside; when p leaves the volume or the previous position was outside (such as after switching confiners), Step eases smoothly toward Clamp(p) at rate Smoothing (or clamps immediately when Smoothing <= 0).
func (c *Confiner3D) Step(p math3d.Vec3, dt time.Duration) math3d.Vec3 {
	if c == nil {
		return finiteVec3OrZero(p)
	}
	if !isFiniteVec3(p) {
		if c.hasPrev {
			return c.prevPos
		}
		clamped := c.Clamp(finiteVec3OrZero(p))
		c.prevPos = clamped
		c.hasPrev = true
		return clamped
	}
	clamped := c.Clamp(p)
	if !isFinite32(c.Smoothing) || c.Smoothing <= 0 || !c.hasPrev {
		c.prevPos = clamped
		c.hasPrev = true
		return clamped
	}
	if dt <= 0 {
		return c.prevPos
	}
	if c.Contains(c.prevPos) && c.Contains(p) {
		c.prevPos = p
		return p
	}
	alpha := expAlpha(c.Smoothing, dt)
	out := c.prevPos.Lerp(clamped, alpha)
	c.prevPos = out
	return out
}

// convexHullPlanes builds outward unit planes for the 3D convex hull of points using deterministic incremental hull construction.
func convexHullPlanes(points []math3d.Vec3) ([]math3d.Plane, error) {
	if len(points) < 4 {
		return nil, ErrDegenerateConfiner
	}
	for _, p := range points {
		if !isFiniteVec3(p) {
			return nil, ErrDegenerateConfiner
		}
	}

	// 1. Find extreme X pair.
	minXIdx, maxXIdx := 0, 0
	for i := 1; i < len(points); i++ {
		if points[i].X < points[minXIdx].X {
			minXIdx = i
		}
		if points[i].X > points[maxXIdx].X {
			maxXIdx = i
		}
	}
	if minXIdx == maxXIdx || points[maxXIdx].Sub(points[minXIdx]).LenSq() < 1e-10 {
		return nil, ErrDegenerateConfiner
	}
	a, b := points[minXIdx], points[maxXIdx]
	ab := b.Sub(a)
	abLenSq := ab.LenSq()

	// 2. Find point farthest from line AB.
	cIdx := -1
	bestLineDistSq := float32(1e-10)
	for i, p := range points {
		ap := p.Sub(a)
		cross := ap.Cross(ab)
		d2 := cross.LenSq() / abLenSq
		if d2 > bestLineDistSq {
			bestLineDistSq = d2
			cIdx = i
		}
	}
	if cIdx < 0 {
		return nil, ErrDegenerateConfiner
	}
	c := points[cIdx]
	triNormal := b.Sub(a).Cross(c.Sub(a)).Norm()

	// 3. Find point farthest from plane ABC.
	dIdx := -1
	bestPlaneDist := float32(1e-5)
	for i, p := range points {
		dist := float32(math.Abs(float64(p.Sub(a).Dot(triNormal))))
		if dist > bestPlaneDist {
			bestPlaneDist = dist
			dIdx = i
		}
	}
	if dIdx < 0 {
		return nil, ErrDegenerateConfiner
	}

	type face struct {
		v [3]int
		n math3d.Vec3
		d float32
	}
	makeFace := func(i, j, k int, interior math3d.Vec3) face {
		p0, p1, p2 := points[i], points[j], points[k]
		n := p1.Sub(p0).Cross(p2.Sub(p0)).Norm()
		if n.Dot(interior.Sub(p0)) > 0 {
			j, k = k, j
			n = n.Neg()
		}
		return face{v: [3]int{i, j, k}, n: n, d: -n.Dot(p0)}
	}

	d := points[dIdx]
	centroid := a.Add(b).Add(c).Add(d).Scale(0.25)
	faces := []face{
		makeFace(minXIdx, maxXIdx, cIdx, centroid),
		makeFace(minXIdx, maxXIdx, dIdx, centroid),
		makeFace(minXIdx, cIdx, dIdx, centroid),
		makeFace(maxXIdx, cIdx, dIdx, centroid),
	}

	const eps = 1e-5
	for idx, p := range points {
		if idx == minXIdx || idx == maxXIdx || idx == cIdx || idx == dIdx {
			continue
		}
		var visible []int
		for fi, f := range faces {
			if f.n.Dot(p)+f.d > eps {
				visible = append(visible, fi)
			}
		}
		if len(visible) == 0 {
			continue
		}
		visSet := make([]bool, len(faces))
		for _, fi := range visible {
			visSet[fi] = true
		}

		// Directed edges on visible faces whose opposite directed edge belongs to a non-visible face form the horizon.
		type edge struct{ a, b int }
		visEdges := make(map[edge]bool, len(visible)*3)
		for _, fi := range visible {
			f := faces[fi]
			visEdges[edge{f.v[0], f.v[1]}] = true
			visEdges[edge{f.v[1], f.v[2]}] = true
			visEdges[edge{f.v[2], f.v[0]}] = true
		}
		var horizon []edge
		for _, fi := range visible {
			f := faces[fi]
			for k := range 3 {
				u, w := f.v[k], f.v[(k+1)%3]
				if !visEdges[edge{w, u}] {
					horizon = append(horizon, edge{u, w})
				}
			}
		}

		kept := faces[:0]
		for fi, f := range faces {
			if !visSet[fi] {
				kept = append(kept, f)
			}
		}
		faces = kept
		for _, e := range horizon {
			faces = append(faces, makeFace(e.a, e.b, idx, centroid))
		}
	}

	// Deduplicate coplanar faces.
	planes := make([]math3d.Plane, 0, len(faces))
	for _, f := range faces {
		dup := false
		for _, existing := range planes {
			if existing.Normal.Dot(f.n) > 0.9999 && math.Abs(float64(existing.D-f.d)) < 1e-4 {
				dup = true
				break
			}
		}
		if !dup {
			planes = append(planes, math3d.Plane{Normal: f.n, D: f.d})
		}
	}
	return planes, nil
}

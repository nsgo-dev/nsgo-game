package scene3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// SelectBoxMode controls how a node's world bounding box must relate to the
// marquee frustum in [Scene.SelectBox] and [Scene.SelectBoxInto].
type SelectBoxMode uint8

const (
	// SelectBoxTouch selects every node whose world AABB intersects or touches the selection frustum.
	SelectBoxTouch SelectBoxMode = iota
	// SelectBoxEnclose selects only nodes whose entire world AABB (all 8 corners) lies inside the selection frustum.
	SelectBoxEnclose
)

// SelectionFrustum constructs the exact 6-plane world-space sub-frustum
// corresponding to the 2D viewport marquee rectangle defined by corners (x0, y0)
// and (x1, y1) (in any drag order, top-left origin) in a viewport of size
// (viewW, viewH).
//
// It supports perspective, orthographic, asymmetric, lens-shifted, forward-Z
// ([0, 1]), finite reversed-Z ([1, 0]), and infinite reversed-Z (Far = +Inf)
// cameras. Rectangles extending past the viewport edges are clamped to
// [0, viewW] x [0, viewH]; degenerate, zero-area, completely off-screen, or
// non-finite inputs return (math3d.Frustum{}, false).
func SelectionFrustum(cam *Camera, x0, y0, x1, y1, viewW, viewH float32) (math3d.Frustum, bool) {
	if cam == nil || !validViewportSize(viewW) || !validViewportSize(viewH) ||
		!finite32(x0) || !finite32(y0) || !finite32(x1) || !finite32(y1) {
		return math3d.Frustum{}, false
	}

	minX, maxX := min(x0, x1), max(x0, x1)
	minY, maxY := min(y0, y1), max(y0, y1)

	// Reject rectangles that lie completely outside the viewport or have zero area.
	if maxX <= 0 || minX >= viewW || maxY <= 0 || minY >= viewH {
		return math3d.Frustum{}, false
	}
	if minX < 0 {
		minX = 0
	}
	if maxX > viewW {
		maxX = viewW
	}
	if minY < 0 {
		minY = 0
	}
	if maxY > viewH {
		maxY = viewH
	}
	if maxX-minX <= 1e-6 || maxY-minY <= 1e-6 {
		return math3d.Frustum{}, false
	}

	// Convert pixel bounds to NDC: X in [-1, 1] left->right, Y in [-1, 1] bottom->top.
	ndcMinX := 2*float64(minX)/float64(viewW) - 1
	ndcMaxX := 2*float64(maxX)/float64(viewW) - 1
	ndcMinY := 1 - 2*float64(maxY)/float64(viewH)
	ndcMaxY := 1 - 2*float64(minY)/float64(viewH)
	if !(ndcMaxX > ndcMinX) || !(ndcMaxY > ndcMinY) {
		return math3d.Frustum{}, false
	}

	vp := cam.ViewProj()
	for _, v := range vp {
		if !finite32(v) {
			return math3d.Frustum{}, false
		}
	}

	r0 := row64(vp, 0)
	r1 := row64(vp, 1)
	r2 := row64(vp, 2)
	r3 := row64(vp, 3)

	// Inside sub-frustum iff:
	//   ndcMinX * c.W <= c.X <= ndcMaxX * c.W
	//   ndcMinY * c.W <= c.Y <= ndcMaxY * c.W
	//   0 <= c.Z <= c.W  (Near/Far swap when ReversedZ is true)
	left, okL := normalizePlane64(subScaledRow64(r0, r3, ndcMinX))
	right, okR := normalizePlane64(scaledSubRow64(r3, ndcMaxX, r0))
	bottom, okB := normalizePlane64(subScaledRow64(r1, r3, ndcMinY))
	top, okT := normalizePlane64(scaledSubRow64(r3, ndcMaxY, r1))
	if !okL || !okR || !okB || !okT {
		return math3d.Frustum{}, false
	}

	var nearPlane, farPlane math3d.Plane
	var okNear, okFar bool
	if cam.Projection.ReversedZ {
		// Near is at NDC Z = 1 (c.W - c.Z >= 0); Far is at NDC Z = 0 (c.Z >= 0).
		nearPlane, okNear = normalizePlane64(subRow64(r3, r2))
		farPlane, okFar = normalizeFarPlane64(r2, true)
	} else {
		// Near is at NDC Z = 0 (c.Z >= 0); Far is at NDC Z = 1 (c.W - c.Z >= 0).
		nearPlane, okNear = normalizePlane64(r2)
		farPlane, okFar = normalizeFarPlane64(subRow64(r3, r2), false)
	}
	if !okNear || !okFar {
		return math3d.Frustum{}, false
	}

	return math3d.Frustum{
		Planes: [6]math3d.Plane{
			math3d.FrustumLeft:   left,
			math3d.FrustumRight:  right,
			math3d.FrustumBottom: bottom,
			math3d.FrustumTop:    top,
			math3d.FrustumNear:   nearPlane,
			math3d.FrustumFar:    farPlane,
		},
	}, true
}

// SelectBox returns all visible, enabled nodes in s matching layerMask that
// satisfy mode against the 2D viewport marquee rectangle (x0, y0)-(x1, y1),
// accelerated by the scene's dynamic BVH.
func (s *Scene) SelectBox(cam *Camera, x0, y0, x1, y1, viewW, viewH float32, mode SelectBoxMode, layerMask uint32) []*Node {
	return s.SelectBoxInto(cam, x0, y0, x1, y1, viewW, viewH, mode, layerMask, nil)
}

// SelectBoxInto appends all visible, enabled nodes in s matching layerMask
// that satisfy mode against the 2D viewport marquee rectangle (x0, y0)-(x1, y1)
// to out, returning the extended slice. Pass a reused slice (e.g. buf[:0]) for
// zero-allocation marquee selection queries.
func (s *Scene) SelectBoxInto(cam *Camera, x0, y0, x1, y1, viewW, viewH float32, mode SelectBoxMode, layerMask uint32, out []*Node) []*Node {
	if s == nil || cam == nil || layerMask == 0 {
		return out
	}
	root := s.Root()
	if !root.Visible || !root.Enabled {
		return out
	}
	frustum, ok := SelectionFrustum(cam, x0, y0, x1, y1, viewW, viewH)
	if !ok {
		return out
	}
	s.SyncBVH()
	bvh := s.ensureBVH()
	s.beginVisibilityQuery()
	handles := bvh.QueryFrustum(frustum, s.queryScratch[:0])
	s.queryScratch = handles
	for _, h := range handles {
		leaf := &bvh.leaves[h.index-1]
		n, ok := leaf.userData.(*Node)
		if !ok || n.Layer&layerMask == 0 || !s.activeVisible(n) {
			continue
		}
		if mode == SelectBoxEnclose && !frustumEnclosesAABB(&frustum, leaf.tight) {
			continue
		}
		out = append(out, n)
	}
	return out
}

// frustumEnclosesAABB reports whether all 8 corners of b lie inside or on the
// boundary of f (using the negative-vertex test against each plane with
// tolerance matching math3d.Frustum.ContainsPoint).
func frustumEnclosesAABB(f *math3d.Frustum, b math3d.AABB) bool {
	if b.Empty() {
		return false
	}
	for i := range 6 {
		p := &f.Planes[i]
		qx := b.Max.X
		if p.Normal.X >= 0 {
			qx = b.Min.X
		}
		qy := b.Max.Y
		if p.Normal.Y >= 0 {
			qy = b.Min.Y
		}
		qz := b.Max.Z
		if p.Normal.Z >= 0 {
			qz = b.Min.Z
		}
		tol := float32(1e-5) * (1 + float32(math.Abs(float64(p.D))))
		if p.Normal.X*qx+p.Normal.Y*qy+p.Normal.Z*qz+p.D < -tol {
			return false
		}
	}
	return true
}

func row64(m math3d.Mat4, row int) [4]float64 {
	return [4]float64{
		float64(m[row]),
		float64(m[4+row]),
		float64(m[8+row]),
		float64(m[12+row]),
	}
}

func subRow64(a, b [4]float64) [4]float64 {
	return [4]float64{a[0] - b[0], a[1] - b[1], a[2] - b[2], a[3] - b[3]}
}

func subScaledRow64(a, b [4]float64, s float64) [4]float64 {
	return [4]float64{a[0] - s*b[0], a[1] - s*b[1], a[2] - s*b[2], a[3] - s*b[3]}
}

func scaledSubRow64(a [4]float64, s float64, b [4]float64) [4]float64 {
	return [4]float64{s*a[0] - b[0], s*a[1] - b[1], s*a[2] - b[2], s*a[3] - b[3]}
}

func normalizePlane64(v [4]float64) (math3d.Plane, bool) {
	nLen := math.Sqrt(v[0]*v[0] + v[1]*v[1] + v[2]*v[2])
	if math.IsNaN(nLen) || math.IsInf(nLen, 0) || nLen <= 1e-12 {
		return math3d.Plane{}, false
	}
	inv := 1 / nLen
	p := math3d.Plane{
		Normal: math3d.Vec3{X: float32(v[0] * inv), Y: float32(v[1] * inv), Z: float32(v[2] * inv)},
		D:      float32(v[3] * inv),
	}
	if !p.Normal.IsFinite() || !finite32(p.D) {
		return math3d.Plane{}, false
	}
	return p, true
}

func normalizeFarPlane64(v [4]float64, allowInfinite bool) (math3d.Plane, bool) {
	nLen := math.Sqrt(v[0]*v[0] + v[1]*v[1] + v[2]*v[2])
	if math.IsNaN(nLen) || math.IsInf(nLen, 0) {
		return math3d.Plane{}, false
	}
	if nLen <= 1e-12 {
		// Infinite reversed-Z far plane has row (0, 0, 0, near) with near > 0:
		// every finite world point has SignedDist = near > 0 (never culled).
		if allowInfinite && !math.IsNaN(v[3]) && !math.IsInf(v[3], 0) && v[3] > 0 {
			return math3d.Plane{D: float32(v[3])}, true
		}
		return math3d.Plane{}, false
	}
	return normalizePlane64(v)
}

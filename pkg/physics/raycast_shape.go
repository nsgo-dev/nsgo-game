package physics

import "github.com/nsgo-dev/nsgo/core"

// RaycastShape tests the segment from from to to against a standalone shape.
// It returns the first intersection in the segment, including T == 0 hits when
// the ray starts inside shape. The helper is equivalent to a World raycast with
// one body and keeps callers that store shapes outside a physics world
// allocation-free.
func RaycastShape(from, to core.Point, shape Shape) (RaycastHit, bool) {
	return RaycastShapeWith(from, to, shape, RaycastOptions{HitFromInside: true})
}

// RaycastShapeWith tests the segment from from to to against a standalone shape
// using opts.HitFromInside. A segment with a non-finite endpoint hits nothing.
func RaycastShapeWith(from, to core.Point, shape Shape, opts RaycastOptions) (RaycastHit, bool) {
	if shape.Empty() || !segmentFinite(from, to) {
		return RaycastHit{}, false
	}
	fx, fy := float64(from.X), float64(from.Y)
	return raycastShapeOpt(fx, fy, float64(to.X)-fx, float64(to.Y)-fy, shape, opts.HitFromInside)
}

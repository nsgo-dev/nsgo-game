package navbake3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

// BakeNavVolume builds a 3D Sparse Voxel Octree navigation volume from g's triangles on the
// layers selected by layerMask (0 selects LayerAll). When cfg.Bounds is empty/zero, Bounds is
// derived automatically from the selected geometry padded by AgentRadius + VoxelSize.
func BakeNavVolume(g *Geometry, cfg pathfind3d.NavVolumeConfig, layerMask uint32) (*pathfind3d.NavVolume, error) {
	if layerMask == 0 {
		layerMask = LayerAll
	}
	if g == nil || len(g.layers) == 0 {
		return pathfind3d.NewNavVolume(cfg)
	}
	verts := make([]math3d.Vec3, 0, len(g.verts))
	autoBounds := math3d.AABBEmpty()
	for t, layer := range g.layers {
		if layer&layerMask == 0 {
			continue
		}
		a, b, c := g.verts[3*t], g.verts[3*t+1], g.verts[3*t+2]
		verts = append(verts, a, b, c)
		autoBounds = autoBounds.ExpandPoint(a).ExpandPoint(b).ExpandPoint(c)
	}
	if len(verts) == 0 {
		return pathfind3d.NewNavVolume(cfg)
	}
	if cfg.Bounds == (math3d.AABB{}) || cfg.Bounds.Empty() {
		pad := cfg.AgentRadius + cfg.VoxelSize
		if pad <= 0 {
			pad = pathfind3d.DefaultNavVolumeVoxelSize
		}
		padVec := math3d.Vec3{X: pad, Y: pad, Z: pad}
		cfg.Bounds = math3d.AABB{
			Min: autoBounds.Min.Sub(padVec),
			Max: autoBounds.Max.Add(padVec),
		}
	}
	return pathfind3d.BuildNavVolumeFromTriangles(cfg, verts, nil)
}

// BakeNavVolumeFromPhysicsWorld builds a 3D Sparse Voxel Octree navigation volume from the
// static colliders, triangle meshes, heightfields, and bounded voxel colliders of w matching
// layerMask (0 selects LayerAll). Static box, sphere, and capsule bodies are voxelized as filled
// solids (not hollow surface shells) so flying or underwater paths never enter sealed colliders.
func BakeNavVolumeFromPhysicsWorld(w *physics3d.World, cfg pathfind3d.NavVolumeConfig, layerMask uint32) (*pathfind3d.NavVolume, error) {
	if layerMask == 0 {
		layerMask = LayerAll
	}
	if w == nil {
		return pathfind3d.NewNavVolume(cfg)
	}

	pick := func(layer physics3d.LayerMask) bool {
		l := uint32(layer)
		if l == 0 {
			l = LayerAll
		}
		return l&layerMask != 0
	}

	type solidShape struct {
		shape  physics3d.Shape
		bounds math3d.AABB
	}
	var solids []solidShape
	var triVerts []math3d.Vec3
	autoBounds := math3d.AABBEmpty()

	for _, b := range w.Bodies() {
		if !b.Static || b.IsTrigger || !pick(b.Layer) {
			continue
		}
		s := b.WorldShape()
		sb := physicsShapeBounds(s)
		if sb.Empty() {
			continue
		}
		solids = append(solids, solidShape{shape: s, bounds: sb})
		autoBounds = autoBounds.Union(sb)
	}
	for _, tm := range w.TriMeshes() {
		if !pick(tm.Layer) {
			continue
		}
		for _, t := range tm.Triangles {
			a, b, c := vec(t.A), vec(t.B), vec(t.C)
			triVerts = append(triVerts, a, b, c)
			autoBounds = autoBounds.ExpandPoint(a).ExpandPoint(b).ExpandPoint(c)
		}
	}
	for _, hf := range w.Heightfields() {
		if !pick(hf.Layer) || hf.Cols < 2 || hf.Rows < 2 {
			continue
		}
		hf.QueryTriangles(hf.Bounds, func(t physics3d.Triangle) {
			a, b, c := vec(t.A), vec(t.B), vec(t.C)
			triVerts = append(triVerts, a, b, c)
			autoBounds = autoBounds.ExpandPoint(a).ExpandPoint(b).ExpandPoint(c)
		})
	}
	for _, vc := range w.VoxelColliders() {
		if !pick(vc.Layer) || vc.Grid == nil {
			continue
		}
		bg, ok := vc.Grid.(physics3d.VoxelBoundsGrid)
		if !ok {
			continue
		}
		lo, hi, ok := bg.VoxelBounds()
		if !ok {
			continue
		}
		bounds := physics3d.BoxFromMinMax(lo.Add(vc.Origin), hi.Add(vc.Origin))
		vc.QueryBlocks(bounds, func(_, _, _ int, box physics3d.Box) {
			s := physics3d.Shape{Kind: physics3d.ShapeBox, Box: box, Rot: physics3d.QuatIdentity()}
			sb := physicsShapeBounds(s)
			solids = append(solids, solidShape{shape: s, bounds: sb})
			autoBounds = autoBounds.Union(sb)
		})
	}

	if len(solids) == 0 && len(triVerts) == 0 {
		return pathfind3d.NewNavVolume(cfg)
	}

	if cfg.Bounds == (math3d.AABB{}) || cfg.Bounds.Empty() {
		pad := cfg.AgentRadius + cfg.VoxelSize
		if pad <= 0 {
			pad = pathfind3d.DefaultNavVolumeVoxelSize
		}
		padVec := math3d.Vec3{X: pad, Y: pad, Z: pad}
		cfg.Bounds = math3d.AABB{
			Min: autoBounds.Min.Sub(padVec),
			Max: autoBounds.Max.Add(padVec),
		}
	}

	// Build from triangles first (fast triangle SAT pruning), then overlay filled solid shapes
	// via predicate if any solid bodies exist; or build directly from predicate when no triangles.
	if len(triVerts) == 0 {
		return pathfind3d.BuildNavVolume(cfg, func(box math3d.AABB) bool {
			for i := range solids {
				if !box.Intersects(solids[i].bounds) {
					continue
				}
				if physicsShapeIntersectsAABB(solids[i].shape, box) {
					return true
				}
			}
			return false
		})
	}

	// Combine both solid colliders and triangles in a single BuildNavVolume pass so AgentRadius
	// clearance is applied uniformly across both.
	triBounds := make([]math3d.AABB, len(triVerts)/3)
	for i := range triBounds {
		a, b, c := triVerts[3*i], triVerts[3*i+1], triVerts[3*i+2]
		triBounds[i] = math3d.AABB{
			Min: a.Min(b).Min(c),
			Max: a.Max(b).Max(c),
		}
	}
	return pathfind3d.BuildNavVolume(cfg, func(box math3d.AABB) bool {
		for i := range solids {
			if !box.Intersects(solids[i].bounds) {
				continue
			}
			if physicsShapeIntersectsAABB(solids[i].shape, box) {
				return true
			}
		}
		for i := range triBounds {
			if !box.Intersects(triBounds[i]) {
				continue
			}
			if triIntersectsAABB(triVerts[3*i], triVerts[3*i+1], triVerts[3*i+2], box) {
				return true
			}
		}
		return false
	})
}

func physicsShapeBounds(s physics3d.Shape) math3d.AABB {
	switch s.Kind {
	case physics3d.ShapeBox:
		c := vec(s.Box.Center)
		h := vec(s.Box.HalfExtents)
		q := quat(s.Rot)
		if q == math3d.QuatIdentity() {
			return math3d.AABB{Min: c.Sub(h), Max: c.Add(h)}
		}
		ax := q.RotateVec3(math3d.Vec3{X: h.X})
		ay := q.RotateVec3(math3d.Vec3{Y: h.Y})
		az := q.RotateVec3(math3d.Vec3{Z: h.Z})
		ext := math3d.Vec3{
			X: float32(math.Abs(float64(ax.X)) + math.Abs(float64(ay.X)) + math.Abs(float64(az.X))),
			Y: float32(math.Abs(float64(ax.Y)) + math.Abs(float64(ay.Y)) + math.Abs(float64(az.Y))),
			Z: float32(math.Abs(float64(ax.Z)) + math.Abs(float64(ay.Z)) + math.Abs(float64(az.Z))),
		}
		return math3d.AABB{Min: c.Sub(ext), Max: c.Add(ext)}
	case physics3d.ShapeSphere:
		c := vec(s.Sphere.Center)
		r := math3d.Vec3{X: s.Sphere.Radius, Y: s.Sphere.Radius, Z: s.Sphere.Radius}
		return math3d.AABB{Min: c.Sub(r), Max: c.Add(r)}
	case physics3d.ShapeCapsule:
		a, b := vec(s.Capsule.A), vec(s.Capsule.B)
		r := math3d.Vec3{X: s.Capsule.Radius, Y: s.Capsule.Radius, Z: s.Capsule.Radius}
		return math3d.AABB{Min: a.Min(b).Sub(r), Max: a.Max(b).Add(r)}
	default:
		return math3d.AABBEmpty()
	}
}

func physicsShapeIntersectsAABB(s physics3d.Shape, box math3d.AABB) bool {
	switch s.Kind {
	case physics3d.ShapeBox:
		c := vec(s.Box.Center)
		h := vec(s.Box.HalfExtents)
		q := quat(s.Rot)
		if q == math3d.QuatIdentity() {
			return box.Intersects(math3d.AABB{Min: c.Sub(h), Max: c.Add(h)})
		}
		// OBB vs AABB SAT test in box's local space (conservative check via local AABB + rotated axes).
		invQ := q.Inverse()
		boxCenter := box.Center()
		boxHalf := box.HalfExtents()
		relC := invQ.RotateVec3(boxCenter.Sub(c))
		// Transform AABB half extents into OBB local frame.
		r0 := invQ.RotateVec3(math3d.Vec3{X: 1})
		r1 := invQ.RotateVec3(math3d.Vec3{Y: 1})
		r2 := invQ.RotateVec3(math3d.Vec3{Z: 1})
		projX := float32(math.Abs(float64(r0.X))*float64(boxHalf.X) + math.Abs(float64(r1.X))*float64(boxHalf.Y) + math.Abs(float64(r2.X))*float64(boxHalf.Z))
		projY := float32(math.Abs(float64(r0.Y))*float64(boxHalf.X) + math.Abs(float64(r1.Y))*float64(boxHalf.Y) + math.Abs(float64(r2.Y))*float64(boxHalf.Z))
		projZ := float32(math.Abs(float64(r0.Z))*float64(boxHalf.X) + math.Abs(float64(r1.Z))*float64(boxHalf.Y) + math.Abs(float64(r2.Z))*float64(boxHalf.Z))
		return float32(math.Abs(float64(relC.X))) <= h.X+projX &&
			float32(math.Abs(float64(relC.Y))) <= h.Y+projY &&
			float32(math.Abs(float64(relC.Z))) <= h.Z+projZ

	case physics3d.ShapeSphere:
		c := vec(s.Sphere.Center)
		clamped := box.ClampPoint(c)
		return clamped.DistSq(c) <= s.Sphere.Radius*s.Sphere.Radius

	case physics3d.ShapeCapsule:
		a, b := vec(s.Capsule.A), vec(s.Capsule.B)
		rSq := float64(s.Capsule.Radius) * float64(s.Capsule.Radius)
		return segmentDistSqToAABB(a, b, box) <= rSq
	default:
		return false
	}
}

func segmentDistSqToAABB(a, b math3d.Vec3, box math3d.AABB) float64 {
	// Closest distance between segment a..b and AABB using sampled golden-section minimization
	// over the convex function d^2(t) = distSq(a + t*(b-a), clamp(a + t*(b-a), box)).
	eval := func(t float64) float64 {
		px := float64(a.X) + t*float64(b.X-a.X)
		py := float64(a.Y) + t*float64(b.Y-a.Y)
		pz := float64(a.Z) + t*float64(b.Z-a.Z)
		cx := min(max(px, float64(box.Min.X)), float64(box.Max.X))
		cy := min(max(py, float64(box.Min.Y)), float64(box.Max.Y))
		cz := min(max(pz, float64(box.Min.Z)), float64(box.Max.Z))
		dx, dy, dz := px-cx, py-cy, pz-cz
		return dx*dx + dy*dy + dz*dz
	}
	lo, hi := 0.0, 1.0
	const phi = 0.6180339887498949
	x1 := hi - phi*(hi-lo)
	x2 := lo + phi*(hi-lo)
	f1, f2 := eval(x1), eval(x2)
	for range 24 {
		if f1 < f2 {
			hi = x2
			x2, f2 = x1, f1
			x1 = hi - phi*(hi-lo)
			f1 = eval(x1)
		} else {
			lo = x1
			x1, f1 = x2, f2
			x2 = lo + phi*(hi-lo)
			f2 = eval(x2)
		}
	}
	return min(min(eval(0), eval(1)), min(f1, f2))
}

func triIntersectsAABB(a, b, c math3d.Vec3, box math3d.AABB) bool {
	cx := 0.5 * (float64(box.Min.X) + float64(box.Max.X))
	cy := 0.5 * (float64(box.Min.Y) + float64(box.Max.Y))
	cz := 0.5 * (float64(box.Min.Z) + float64(box.Max.Z))
	hx := 0.5 * (float64(box.Max.X) - float64(box.Min.X))
	hy := 0.5 * (float64(box.Max.Y) - float64(box.Min.Y))
	hz := 0.5 * (float64(box.Max.Z) - float64(box.Min.Z))

	p0x, p0y, p0z := float64(a.X)-cx, float64(a.Y)-cy, float64(a.Z)-cz
	p1x, p1y, p1z := float64(b.X)-cx, float64(b.Y)-cy, float64(b.Z)-cz
	p2x, p2y, p2z := float64(c.X)-cx, float64(c.Y)-cy, float64(c.Z)-cz

	if min(p0x, min(p1x, p2x)) > hx || max(p0x, max(p1x, p2x)) < -hx {
		return false
	}
	if min(p0y, min(p1y, p2y)) > hy || max(p0y, max(p1y, p2y)) < -hy {
		return false
	}
	if min(p0z, min(p1z, p2z)) > hz || max(p0z, max(p1z, p2z)) < -hz {
		return false
	}

	e0x, e0y, e0z := p1x-p0x, p1y-p0y, p1z-p0z
	e1x, e1y, e1z := p2x-p1x, p2y-p1y, p2z-p1z
	e2x, e2y, e2z := p0x-p2x, p0y-p2y, p0z-p2z

	nx := e0y*e1z - e0z*e1y
	ny := e0z*e1x - e0x*e1z
	nz := e0x*e1y - e0y*e1x
	if nx*nx+ny*ny+nz*nz > 1e-24 {
		d := nx*p0x + ny*p0y + nz*p0z
		r := hx*math.Abs(nx) + hy*math.Abs(ny) + hz*math.Abs(nz)
		if math.Abs(d) > r {
			return false
		}
	}

	edges := [3][3]float64{{e0x, e0y, e0z}, {e1x, e1y, e1z}, {e2x, e2y, e2z}}
	for _, e := range edges {
		ex, ey, ez := e[0], e[1], e[2]
		aex, aey, aez := math.Abs(ex), math.Abs(ey), math.Abs(ez)

		v0, v1, v2 := -ez*p0y+ey*p0z, -ez*p1y+ey*p1z, -ez*p2y+ey*p2z
		r := hy*aez + hz*aey
		if min(v0, min(v1, v2)) > r || max(v0, max(v1, v2)) < -r {
			return false
		}
		v0, v1, v2 = ez*p0x-ex*p0z, ez*p1x-ex*p1z, ez*p2x-ex*p2z
		r = hx*aez + hz*aex
		if min(v0, min(v1, v2)) > r || max(v0, max(v1, v2)) < -r {
			return false
		}
		v0, v1, v2 = -ey*p0x+ex*p0y, -ey*p1x+ex*p1y, -ey*p2x+ex*p2y
		r = hx*aey + hy*aex
		if min(v0, min(v1, v2)) > r || max(v0, max(v1, v2)) < -r {
			return false
		}
	}
	return true
}

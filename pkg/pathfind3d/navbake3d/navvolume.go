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

type navVolSolidShape struct {
	shape  physics3d.Shape
	bounds math3d.AABB
}

func appendWorldPhysicsShapes(dst []navVolSolidShape, s physics3d.Shape, pos physics3d.Vec3, rot physics3d.Quat, parentLayer physics3d.LayerMask, layerMask uint32) []navVolSolidShape {
	if rot != (physics3d.Quat{}) {
		rot = rot.Norm()
	} else {
		rot = physics3d.QuatIdentity()
	}
	if s.Kind == physics3d.ShapeCompound {
		for _, child := range s.Children {
			if child.Trigger {
				continue
			}
			effLayer := child.EffectiveLayer(parentLayer)
			l := uint32(effLayer)
			if l == 0 {
				l = LayerAll
			}
			if l&layerMask == 0 {
				continue
			}
			if child.Shape.Kind == physics3d.ShapeCompound {
				cRot := child.Rot
				if cRot == (physics3d.Quat{}) {
					cRot = physics3d.QuatIdentity()
				} else {
					cRot = cRot.Norm()
				}
				childWorldPos := rot.RotateVec(child.Offset).Add(pos)
				childWorldRot := rot.Mul(cRot).Norm()
				dst = appendWorldPhysicsShapes(dst, child.Shape, childWorldPos, childWorldRot, effLayer, layerMask)
			} else {
				ws := child.WorldShape(pos, rot)
				dst = appendNormalizedPrimitive(dst, ws)
			}
		}
		return dst
	}
	l := uint32(parentLayer)
	if l == 0 {
		l = LayerAll
	}
	if l&layerMask == 0 {
		return dst
	}
	ws := s.Transformed(pos, rot)
	return appendNormalizedPrimitive(dst, ws)
}

func appendNormalizedPrimitive(dst []navVolSolidShape, ws physics3d.Shape) []navVolSolidShape {
	if ws.Rot != (physics3d.Quat{}) {
		ws.Rot = ws.Rot.Norm()
	}
	b := ws.Bounds()
	minV := vec(b.Min())
	maxV := vec(b.Max())
	if !finiteVec(minV) || !finiteVec(maxV) {
		return dst
	}
	aabb := math3d.AABB{Min: minV, Max: maxV}
	if aabb.Empty() || (aabb.Min.X == aabb.Max.X && aabb.Min.Y == aabb.Max.Y && aabb.Min.Z == aabb.Max.Z) {
		return dst
	}
	return append(dst, navVolSolidShape{shape: ws, bounds: aabb})
}

// BakeNavVolumeFromPhysicsWorld builds a 3D Sparse Voxel Octree navigation volume from all
// static non-trigger colliders of w matching layerMask (0 selects LayerAll): boxes (axis-aligned
// and oriented), spheres, capsules, convex hulls, cylinders, tapered capsules, tapered cylinders,
// compound shapes (respecting per-child triggers and layers), triangle meshes, heightfields, and
// bounded voxel colliders. Static solid colliders are filled rather than hollow shells, and
// large solid interiors collapse at coarse octree levels without depth-0 voxelization.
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

	var solids []navVolSolidShape
	var triVerts []math3d.Vec3
	autoBounds := math3d.AABBEmpty()

	for _, b := range w.Bodies() {
		if !b.Static || b.IsTrigger {
			continue
		}
		startLen := len(solids)
		solids = appendWorldPhysicsShapes(solids, b.Shape, b.Pos, b.Rot, b.Layer, layerMask)
		for i := startLen; i < len(solids); i++ {
			autoBounds = autoBounds.Union(solids[i].bounds)
		}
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
			s := physics3d.BoxShape(box)
			sb := math3d.AABB{Min: vec(box.Min()), Max: vec(box.Max())}
			solids = append(solids, navVolSolidShape{shape: s, bounds: sb})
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

	triBounds := make([]math3d.AABB, len(triVerts)/3)
	for i := range triBounds {
		a, b, c := triVerts[3*i], triVerts[3*i+1], triVerts[3*i+2]
		triBounds[i] = math3d.AABB{
			Min: a.Min(b).Min(c),
			Max: a.Max(b).Max(c),
		}
	}

	return pathfind3d.BuildNavVolumeClassified(cfg, func(nodeBox, expandedBox math3d.AABB) pathfind3d.NavVolumeCellState {
		hitAny := false
		for i := range solids {
			if !strictOverlapAABB(expandedBox, solids[i].bounds) {
				continue
			}
			// Fast coarse solid early-out: if nodeBox is wholly contained inside a solid convex
			// shape, the entire octree cell is blocked without subdividing to depth 0.
			if physicsShapeContainsBox(solids[i].shape, nodeBox) {
				return pathfind3d.NavVolumeCellBlocked
			}
			if !hitAny && physicsShapeOverlapsBoxStrict(solids[i].shape, expandedBox) {
				hitAny = true
			}
		}
		if hitAny {
			return pathfind3d.NavVolumeCellPartial
		}
		for i := range triBounds {
			if !expandedBox.Intersects(triBounds[i]) {
				continue
			}
			if triIntersectsAABB(triVerts[3*i], triVerts[3*i+1], triVerts[3*i+2], expandedBox) {
				return pathfind3d.NavVolumeCellPartial
			}
		}
		return pathfind3d.NavVolumeCellFree
	})
}

func strictOverlapAABB(a, b math3d.AABB) bool {
	return a.Min.X < b.Max.X && a.Max.X > b.Min.X &&
		a.Min.Y < b.Max.Y && a.Max.Y > b.Min.Y &&
		a.Min.Z < b.Max.Z && a.Max.Z > b.Min.Z
}

func physicsShapeOverlapsBoxStrict(s physics3d.Shape, box math3d.AABB) bool {
	pBox := physics3d.BoxShape(physics3d.BoxFromMinMax(
		physics3d.Vec3{X: box.Min.X, Y: box.Min.Y, Z: box.Min.Z},
		physics3d.Vec3{X: box.Max.X, Y: box.Max.Y, Z: box.Max.Z},
	))
	c := physics3d.TestShapes(s, pBox)
	return c.Hit && c.Depth > 1e-6
}

// physicsShapeContainsBox reports whether convex solid s completely contains box (all 8 corners
// inside s), allowing coarse octree cells inside large static colliders to terminate immediately.
func physicsShapeContainsBox(s physics3d.Shape, box math3d.AABB) bool {
	switch s.Kind {
	case physics3d.ShapeBox:
		c := vec(s.Box.Center)
		h := vec(s.Box.HalfExtents)
		q := quat(s.Rot)
		if q == math3d.QuatIdentity() {
			return c.X-h.X <= box.Min.X && c.X+h.X >= box.Max.X &&
				c.Y-h.Y <= box.Min.Y && c.Y+h.Y >= box.Max.Y &&
				c.Z-h.Z <= box.Min.Z && c.Z+h.Z >= box.Max.Z
		}
		invQ := q.Inverse()
		boxCenter := box.Center()
		boxHalf := box.HalfExtents()
		relC := invQ.RotateVec3(boxCenter.Sub(c))
		r0 := invQ.RotateVec3(math3d.Vec3{X: 1})
		r1 := invQ.RotateVec3(math3d.Vec3{Y: 1})
		r2 := invQ.RotateVec3(math3d.Vec3{Z: 1})
		projX := float32(math.Abs(float64(r0.X))*float64(boxHalf.X) + math.Abs(float64(r1.X))*float64(boxHalf.Y) + math.Abs(float64(r2.X))*float64(boxHalf.Z))
		projY := float32(math.Abs(float64(r0.Y))*float64(boxHalf.X) + math.Abs(float64(r1.Y))*float64(boxHalf.Y) + math.Abs(float64(r2.Y))*float64(boxHalf.Z))
		projZ := float32(math.Abs(float64(r0.Z))*float64(boxHalf.X) + math.Abs(float64(r1.Z))*float64(boxHalf.Y) + math.Abs(float64(r2.Z))*float64(boxHalf.Z))
		return float32(math.Abs(float64(relC.X)))+projX <= h.X &&
			float32(math.Abs(float64(relC.Y)))+projY <= h.Y &&
			float32(math.Abs(float64(relC.Z)))+projZ <= h.Z

	case physics3d.ShapeSphere:
		c := vec(s.Sphere.Center)
		dx := max(math.Abs(float64(c.X-box.Min.X)), math.Abs(float64(c.X-box.Max.X)))
		dy := max(math.Abs(float64(c.Y-box.Min.Y)), math.Abs(float64(c.Y-box.Max.Y)))
		dz := max(math.Abs(float64(c.Z-box.Min.Z)), math.Abs(float64(c.Z-box.Max.Z)))
		r := float64(s.Sphere.Radius)
		return dx*dx+dy*dy+dz*dz <= r*r

	case physics3d.ShapeCapsule:
		a, b := vec(s.Capsule.A), vec(s.Capsule.B)
		ab := b.Sub(a)
		abLenSq := float64(ab.LenSq())
		rSq := float64(s.Capsule.Radius) * float64(s.Capsule.Radius)
		xs := [2]float32{box.Min.X, box.Max.X}
		ys := [2]float32{box.Min.Y, box.Max.Y}
		zs := [2]float32{box.Min.Z, box.Max.Z}
		for _, x := range xs {
			for _, y := range ys {
				for _, z := range zs {
					p := math3d.Vec3{X: x, Y: y, Z: z}
					var closest math3d.Vec3
					if abLenSq <= 1e-18 {
						closest = a
					} else {
						t := float64(p.Sub(a).Dot(ab)) / abLenSq
						t = min(max(t, 0), 1)
						closest = a.Add(ab.Scale(float32(t)))
					}
					d := p.Sub(closest)
					if float64(d.X)*float64(d.X)+float64(d.Y)*float64(d.Y)+float64(d.Z)*float64(d.Z) > rSq {
						return false
					}
				}
			}
		}
		return true

	default:
		return false
	}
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
	if nx*nx+ny*ny+nz*nz <= 1e-24 {
		return false
	}
	d := nx*p0x + ny*p0y + nz*p0z
	r := hx*math.Abs(nx) + hy*math.Abs(ny) + hz*math.Abs(nz)
	if math.Abs(d) > r {
		return false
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

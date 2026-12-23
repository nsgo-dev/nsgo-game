package lightbake

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// strandCurves is one fur traced as curves instead of ribbons (see [CameraRenderOptions.Hair]): its strands in the space world maps to the scene, their linear colors from root to tip, and how they take part in shadows.
type strandCurves struct {
	strands   render3d.StrandSet
	world     math3d.Mat4
	root, tip math3d.Vec3
	shadow    render3d.ShadowMode
	// layer is the fur's effective render layer, which light and shadow masks match as they match a mesh's.
	layer uint32
	// rays is the fur's ray flags, which the fibers honor as the ribbons do.
	rays scenemodel.RayFlags
}

// furCurves returns f's strands as curves, colored like furRibbons colors the ribbons: from f.RootColor to f.TipColor, times the object's color.
func furCurves(f *scenemodel.Fur) strandCurves {
	c := strandCurves{strands: f.Strands, world: f.Node.WorldMatrix(), root: f.RootColor, tip: f.TipColor, shadow: f.Shadow, layer: render3d.EffectiveLayer(f.Node.Layer), rays: f.Rays}
	if oc, ok := f.ObjectColor(); ok {
		c.root, c.tip = mulVec3(c.root, oc), mulVec3(c.tip, oc)
	}
	return c
}

// curvePiece is a straight piece of a strand: the convex hull of the spheres of radius r0 at p0 and r1 at p1, which joins its neighbors without gaps. t0 and t1 are the unit tangents (toward the tip) of the strand's curve at its ends, u0 and u1 their places along the strand from root (0) to tip (1).
type curvePiece struct {
	p0, p1 math3d.Vec3
	t0, t1 math3d.Vec3
	r0, r1 float32
	u0, u1 float32
	// strand numbers the strand across the scene from 1, for Ray.skipStrand; fur indexes curveSet.furs.
	strand, fur int32
}

// curveSet is the curve primitives of a scene and the hierarchy over them, beside the triangles' in [BVH].
type curveSet struct {
	pieces []curvePiece // in the leaf order of nodes
	nodes  []bvhNode
	furs   []strandCurves
	model  hairModel
}

// buildCurves cuts the strands of furs into pieces as model says and builds the hierarchy over them; it returns nil when no strand has any extent. It is single-threaded and draws no random numbers.
func buildCurves(furs []strandCurves, model hairModel) *curveSet {
	set := &curveSet{furs: furs, model: model}
	var pieces []curvePiece
	strand := int32(0)
	for fi := range furs {
		f := &furs[fi]
		n := f.strands.Segments + 1
		scale := averageAxisScale(f.world)
		r0, r1 := 0.5*curveWidth(f.strands.RootWidth)*scale, 0.5*curveWidth(f.strands.TipWidth)*scale
		if !(r0 > 0 || r1 > 0) || !isFinite32(r0) || !isFinite32(r1) {
			continue
		}
		pts := make([]math3d.Vec3, n)
		for s := range f.strands.Count() {
			strand++
			finite := true
			for i := range pts {
				pts[i] = f.world.TransformPoint(f.strands.Points[s*n+i])
				finite = finite && isFiniteVec3(pts[i])
			}
			if finite {
				pieces = appendStrandPieces(pieces, pts, r0, r1, model.subdivisions, strand, int32(fi))
			}
		}
	}
	if len(pieces) == 0 {
		return nil
	}
	// buildBVH only reads the bounds and centroids of its triangles.
	boxes := make([]bvhTriangle, len(pieces))
	for i := range pieces {
		p := &pieces[i]
		// Pad by a few rounding steps of the coordinates, since the slab test runs in single precision.
		pad := max(p.r0, p.r1) + 4e-7*max(abs32(p.p0.X), abs32(p.p0.Y), abs32(p.p0.Z), abs32(p.p1.X), abs32(p.p1.Y), abs32(p.p1.Z))
		grow := math3d.Vec3{X: pad, Y: pad, Z: pad}
		boxes[i] = bvhTriangle{
			bounds:   math3d.AABBEmpty().ExpandPoint(p.p0.Sub(grow)).ExpandPoint(p.p0.Add(grow)).ExpandPoint(p.p1.Sub(grow)).ExpandPoint(p.p1.Add(grow)),
			centroid: p.p0.Add(p.p1).Scale(0.5),
			origIdx:  i,
		}
	}
	tree := buildBVH(boxes)
	set.nodes = tree.nodes
	set.pieces = make([]curvePiece, len(pieces))
	for i := range tree.leafTris {
		set.pieces[i] = pieces[tree.leafTris[i].origIdx]
	}
	return set
}

// curveWidth returns w, or 0 when it is negative or not finite, as the ribbons' widths are read.
func curveWidth(w float32) float32 {
	if !isFinite32(w) || w < 0 {
		return 0
	}
	return w
}

// averageAxisScale returns the mean length of m's axes, by which the ribbons scale a strand's width.
func averageAxisScale(m math3d.Mat4) float32 {
	return (math3d.Vec3{X: m[0], Y: m[1], Z: m[2]}.Len() + math3d.Vec3{X: m[4], Y: m[5], Z: m[6]}.Len() + math3d.Vec3{X: m[8], Y: m[9], Z: m[10]}.Len()) / 3
}

// maxCurveDeviation is how far, in strand radii, a piece may stray from the curve it stands for before the segment is cut into more pieces.
const maxCurveDeviation = 0.1

// appendStrandPieces appends the pieces of the strand through pts, whose radius goes linearly from r0 at the root to r1 at the tip. Between points the strand follows their uniform Catmull-Rom spline, each segment cut into as many equal steps as keep the pieces within maxCurveDeviation of it, at most subdivisions.
func appendStrandPieces(dst []curvePiece, pts []math3d.Vec3, r0, r1 float32, subdivisions int, strand, fur int32) []curvePiece {
	last := len(pts) - 1
	// slope is the spline's derivative at point i; the ends mirror their neighbor.
	slope := func(i int) math3d.Vec3 {
		switch i {
		case 0:
			return pts[1].Sub(pts[0])
		case last:
			return pts[last].Sub(pts[last-1])
		}
		return pts[i+1].Sub(pts[i-1]).Scale(0.5)
	}
	radius := func(u float32) float32 { return r0 + (r1-r0)*u }
	for i := range last {
		a, b := pts[i], pts[i+1]
		chord := b.Sub(a)
		if !(chord.LenSq() > 1e-16) {
			continue
		}
		ma, mb := slope(i), slope(i+1)
		// The second derivative is linear along the segment, so its larger end bounds the distance from a chord spanning 1/n of it by |P''| / (8 n^2).
		bend := max(chord.Scale(6).Sub(ma.Scale(4)).Sub(mb.Scale(2)).Len(), chord.Scale(-6).Add(ma.Scale(2)).Add(mb.Scale(4)).Len())
		steps := 1
		tol := maxCurveDeviation * radius((float32(i)+0.5)/float32(last))
		for steps < subdivisions && bend > 8*tol*float32(steps*steps) {
			steps++
		}
		at := func(s float32) (p, t math3d.Vec3) {
			s2, s3 := s*s, s*s*s
			p = a.Scale(2*s3 - 3*s2 + 1).Add(ma.Scale(s3 - 2*s2 + s)).Add(b.Scale(3*s2 - 2*s3)).Add(mb.Scale(s3 - s2))
			t = chord.Scale(6*s - 6*s2).Add(ma.Scale(3*s2 - 4*s + 1)).Add(mb.Scale(3*s2 - 2*s))
			return p, safeNorm(t.Scale(1/chord.Len()), chord.Norm())
		}
		p, t := a, safeNorm(ma.Scale(1/chord.Len()), chord.Norm())
		u := float32(i) / float32(last)
		for k := 1; k <= steps; k++ {
			q, qt := at(float32(k) / float32(steps))
			if k == steps {
				q = b
			}
			qu := (float32(i) + float32(k)/float32(steps)) / float32(last)
			if q.Sub(p).LenSq() > 1e-16 {
				dst = append(dst, curvePiece{p0: p, p1: q, t0: t, t1: qt, r0: radius(u), r1: radius(qu), u0: u, u1: qu, strand: strand, fur: fur})
			}
			p, t, u = q, qt, qu
		}
	}
	return dst
}

// vec3d is a double-precision vector: strands are far thinner than their distance to the camera, so single precision cannot place a hit across one.
type vec3d struct{ x, y, z float64 }

func toVec3d(v math3d.Vec3) vec3d     { return vec3d{float64(v.X), float64(v.Y), float64(v.Z)} }
func (a vec3d) add(b vec3d) vec3d     { return vec3d{a.x + b.x, a.y + b.y, a.z + b.z} }
func (a vec3d) sub(b vec3d) vec3d     { return vec3d{a.x - b.x, a.y - b.y, a.z - b.z} }
func (a vec3d) scale(s float64) vec3d { return vec3d{a.x * s, a.y * s, a.z * s} }
func (a vec3d) dot(b vec3d) float64   { return a.x*b.x + a.y*b.y + a.z*b.z }
func (a vec3d) length() float64       { return math.Sqrt(a.dot(a)) }
func (a vec3d) cross(b vec3d) vec3d {
	return vec3d{a.y*b.z - a.z*b.y, a.z*b.x - a.x*b.z, a.x*b.y - a.y*b.x}
}
func (a vec3d) vec3() math3d.Vec3 {
	return math3d.Vec3{X: float32(a.x), Y: float32(a.y), Z: float32(a.z)}
}

// intersectRound returns the distance along the ray from o in unit direction d at which it enters the piece from outside. A ray that starts inside gets a negative distance: the hair BSDF stands for the whole passage through a fiber, so a fiber's inner side is never a hit.
func (p *curvePiece) intersectRound(o, d vec3d) (float64, bool) {
	pa, pb := toVec3d(p.p0), toVec3d(p.p1)
	ra, rb := float64(p.r0), float64(p.r1)
	// Measure from the point nearest the piece, where the squared distances below keep their digits.
	shift := pa.add(pb).scale(0.5).sub(o).dot(d)
	o = o.add(d.scale(shift))
	ba, oa, ob := pb.sub(pa), o.sub(pa), o.sub(pb)
	best := math.Inf(1)
	// The near side of either sphere is never in front of the hull's, so the smallest candidate is the entry.
	sphere := func(oc vec3d, r float64) {
		b := oc.dot(d)
		if h := b*b - oc.dot(oc) + r*r; h >= 0 {
			best = min(best, -b-math.Sqrt(h))
		}
	}
	sphere(oa, ra)
	sphere(ob, rb)
	m0, m1, m2, m3, rr := ba.dot(ba), ba.dot(oa), ba.dot(d), d.dot(oa), ra-rb
	if d2 := m0 - rr*rr; d2 > 0 {
		// The cone tangent to both spheres, between its tangent circles.
		k2 := d2 - m2*m2
		k1 := d2*m3 - m1*m2 + m2*rr*ra
		k0 := d2*oa.dot(oa) - m1*m1 + 2*m1*rr*ra - m0*ra*ra
		if h := k1*k1 - k0*k2; h >= 0 {
			q := -(k1 + math.Copysign(math.Sqrt(h), k1))
			for _, t := range [2]float64{q / k2, k0 / q} {
				if y := m1 - ra*rr + t*m2; y > 0 && y < d2 {
					best = min(best, t)
				}
			}
		}
	}
	return shift + best, !math.IsInf(best, 1)
}

// intersectRibbon returns the distance at which the ray from o in unit direction d passes the piece's axis within its radius: the piece as a flat ribbon turned toward the ray, in the axis's depth.
func (p *curvePiece) intersectRibbon(o, d vec3d) (float64, bool) {
	pa, ba := toVec3d(p.p0).sub(o), toVec3d(p.p1).sub(toVec3d(p.p0))
	ap, bp := pa.sub(d.scale(pa.dot(d))), ba.sub(d.scale(ba.dot(d)))
	u := 0.0
	if l := bp.dot(bp); l > 0 {
		u = min(max(-ap.dot(bp)/l, 0), 1)
	}
	at := ap.add(bp.scale(u))
	r := float64(p.r0) + (float64(p.r1)-float64(p.r0))*u
	if !(at.dot(at) <= r*r) {
		return 0, false
	}
	return pa.add(ba.scale(u)).dot(d), true
}

// trace returns the index of the first piece ray meets within [tMin, tMax] and its distance, or -1; with anyHit the first found will do. A kind of scenemodel.RayShadow sees the fur shadow rays see, and any other what camera and bounce rays see, leaving out the furs whose ray flags hide them from that kind (0 hides none); a nonzero layers sees only the furs on those layers. The strand the ray says it leaves is passed through for the distance it says.
func (s *curveSet) trace(ray Ray, tMin, tMax float32, kind scenemodel.RayKinds, anyHit bool, layers uint32) (int, float32) {
	shadowView := kind == scenemodel.RayShadow
	length := toVec3d(ray.Dir).length()
	if !(length > 0) {
		return -1, 0
	}
	invDir := invRayDir(ray.Dir)
	if _, ok := intersectAABB(s.nodes[0].bounds, ray.Origin, invDir, tMin, tMax); !ok {
		return -1, 0
	}
	o, d := toVec3d(ray.Origin), toVec3d(ray.Dir).scale(1/length)
	best, bestT := -1, tMax
	var stack [64]int
	sp := 1
	for sp > 0 {
		sp--
		n := &s.nodes[stack[sp]]
		if n.triCount > 0 {
			for i := int(n.leftFirst); i < int(n.leftFirst+n.triCount); i++ {
				p := &s.pieces[i]
				if f := &s.furs[p.fur]; shadowView && !f.shadow.CastsShadow() || !shadowView && !f.shadow.DrawsMain() || f.rays.Hidden&kind != 0 || layers != 0 && f.layer&layers == 0 {
					continue
				}
				var dist float64
				var ok bool
				if s.model.shape == HairRibbon {
					dist, ok = p.intersectRibbon(o, d)
				} else {
					dist, ok = p.intersectRound(o, d)
				}
				t := float32(dist / length)
				if !ok || !(t >= tMin && t <= bestT) || (p.strand == ray.skipStrand && t < ray.skipDist) {
					continue
				}
				best, bestT = i, t
				if anyHit {
					return best, bestT
				}
			}
			continue
		}
		l, r := int(n.leftFirst), int(n.leftFirst)+1
		tl, okL := intersectAABB(s.nodes[l].bounds, ray.Origin, invDir, tMin, bestT)
		tr, okR := intersectAABB(s.nodes[r].bounds, ray.Origin, invDir, tMin, bestT)
		if okL && okR && tl < tr {
			l, r = r, l
		} else if !okL {
			l, okL, okR = r, okR, false
		}
		if okL {
			stack[sp] = l
			sp++
		}
		if okR {
			stack[sp] = r
			sp++
		}
	}
	return best, bestT
}

// nearest returns the hit of a ray of the given kind (see trace) on a curve if one lies before hit, the triangle hit within [tMin, tMax] that ok says was found, and otherwise that hit. A curve hit carries only its distance, position and curve; hairAt works out the rest.
func (s *curveSet) nearest(ray Ray, tMin, tMax float32, kind scenemodel.RayKinds, hit Hit, ok bool) (Hit, bool) {
	if ok {
		tMax = hit.T
	}
	i, t := s.trace(ray, tMin, tMax, kind, false, 0)
	if i < 0 {
		return hit, ok
	}
	return s.hit(ray, i, t), true
}

// hit is the Hit of ray on piece i at distance t.
func (s *curveSet) hit(ray Ray, i int, t float32) Hit {
	return Hit{T: t, TriIdx: -1, MatIdx: -1, Pos: ray.Origin.Add(ray.Dir.Scale(t)), curve: int32(i) + 1}
}

// shadowFlagged reports whether camera and shadow rays see s differently (see BVH.shadowFlagged).
func (s *curveSet) shadowFlagged() bool {
	for i := range s.furs {
		if !s.furs[i].shadow.CastsShadow() || !s.furs[i].shadow.DrawsMain() || s.furs[i].rays.Hidden != 0 {
			return true
		}
	}
	return false
}

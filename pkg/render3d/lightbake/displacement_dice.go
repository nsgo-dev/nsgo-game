package lightbake

import (
	"cmp"
	"errors"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// diceTarget measures world-space edges against the length they are diced to.
type diceTarget struct {
	// uniform is the world-space target length; 0 dices adaptively with the fields below.
	uniform float32
	// pixels is the target length in pixels, and offscreen what multiplies it outside the view.
	pixels, offscreen float32
	perspective       bool
	// radial measures an edge's pixels by its distance from the eye, for a panorama, whose pixels span about the same angle wherever they look; perspective is then false and nothing is offscreen.
	radial       bool
	eye, forward math3d.Vec3
	// pixel is the world size of a pixel: at unit depth in perspective, anywhere in an orthographic view.
	pixel float32
	// near is the least depth an edge is measured at, and corner the cosine between the view axis and the furthest image corner, which bounds a visible point's depth from below by its distance.
	near, corner float32
	viewProj     math3d.Mat4
}

// newDiceTarget returns the target opts sets for cam's view at width by height pixels, or for pano's view when pano is not nil.
func newDiceTarget(cam *scene3d.Camera, pano *panoramaCamera, width, height int, opts DisplacementOptions) (*diceTarget, error) {
	if opts.EdgeLength > 0 {
		return &diceTarget{uniform: opts.EdgeLength}, nil
	}
	if pano != nil {
		t := &diceTarget{pixels: opts.PixelEdge, offscreen: 1, radial: true, eye: cam.Pos, near: pano.near, pixel: panoramaPixelAngle(pano)}
		if !(t.pixel > 0) || !isFinite32(t.pixel) {
			return nil, errors.New("lightbake: cannot dice displaced meshes adaptively for this panorama")
		}
		return t, nil
	}
	t := &diceTarget{
		pixels:      opts.PixelEdge,
		offscreen:   opts.OffscreenScale,
		perspective: cam.Projection.Kind == scene3d.ProjectionPerspective,
		eye:         cam.Pos,
		forward:     cam.Forward(),
		viewProj:    cam.ViewProj(),
	}
	// Measured in view space, where the eye is the origin: in world space a near plane right in front of a camera far from the origin drowns in rounding.
	invProj, ok := cam.ProjMatrix().Inverse()
	if !ok {
		return nil, errors.New("lightbake: camera projection matrix is not invertible")
	}
	center := invProj.TransformPoint(math3d.Vec3{})
	px := invProj.TransformPoint(math3d.Vec3{X: 1}).Sub(center).Len() * 2 / float32(width)
	py := invProj.TransformPoint(math3d.Vec3{Y: 1}).Sub(center).Len() * 2 / float32(height)
	t.pixel = min(px, py)
	if t.perspective {
		// Both clip planes work, since a pixel grows in proportion to depth; a reversed depth range swaps them.
		depth := -center.Z
		t.pixel /= depth
		t.near = min(depth, -invProj.TransformPoint(math3d.Vec3{Z: 1}).Z)
		t.corner = 1
		for _, c := range [...]math3d.Vec3{{X: -1, Y: -1}, {X: 1, Y: -1}, {X: -1, Y: 1}, {X: 1, Y: 1}} {
			t.corner = min(t.corner, depth/invProj.TransformPoint(c).Len())
		}
	}
	if !(t.pixel > 0) || !isFinite32(t.pixel) || t.perspective && !(t.near > 0 && t.corner > 0) {
		return nil, errors.New("lightbake: cannot dice displaced meshes adaptively for this camera projection")
	}
	return t, nil
}

// targetAt returns the length an edge at p is diced to.
func (t *diceTarget) targetAt(p math3d.Vec3) float32 {
	size := t.pixel * t.pixels
	if t.radial {
		return size * max(p.Sub(t.eye).Len(), t.near)
	}
	if t.perspective {
		d := p.Sub(t.eye)
		size *= max(d.Dot(t.forward), d.Len()*t.corner, t.near)
	}
	if t.offscreen > 1 {
		beyond := float32(1)
		if c := t.viewProj.MulVec4(p.Vec4(1)); c.W > 0 {
			beyond = math3d.Clamp(max(abs32(c.X), abs32(c.Y))/c.W-1, 0, 1)
		}
		size *= 1 + (t.offscreen-1)*beyond
	}
	return size
}

// panoramaPixelAngle returns the angle, in radians, a typical pixel of p spans across its narrower side: the median over a grid across the frame, so the pixels a mapping squeezes, as an equirectangular one does near its poles, neither set it nor are left far coarser than it.
func panoramaPixelAngle(p *panoramaCamera) float32 {
	const n = 16
	angle := func(r0, u0, f0, r1, u1, f1 float64) float64 {
		cr, cu, cf := u0*f1-f0*u1, f0*r1-r0*f1, r0*u1-u0*r1
		return math.Atan2(math.Sqrt(cr*cr+cu*cu+cf*cf), r0*r1+u0*u1+f0*f1)
	}
	var sizes []float64
	for i := range n {
		for j := range n {
			x, y := (float64(i)+0.5)/n*p.width-p.width/2, (float64(j)+0.5)/n*p.height-p.height/2
			r, u, f, ok := p.direction(x, y)
			rx, ux, fx, okX := p.direction(x+1, y)
			ry, uy, fy, okY := p.direction(x, y+1)
			if !ok || !okX || !okY {
				continue
			}
			if a := min(angle(r, u, f, rx, ux, fx), angle(r, u, f, ry, uy, fy)); a > 0 {
				sizes = append(sizes, a)
			}
		}
	}
	if len(sizes) == 0 {
		return 0
	}
	slices.Sort(sizes)
	return float32(sizes[len(sizes)/2])
}

// ratio returns how many times longer than its target the edge from a to b is. An adaptive target is the smallest of those at the edge's ends, its middle and its point nearest the camera, so an edge that starts far away and passes close by is split.
func (t *diceTarget) ratio(a, b math3d.Vec3) float32 {
	ab := b.Sub(a)
	length := ab.Len()
	if !(length > 0) {
		return 0
	}
	if t.uniform > 0 {
		return length / t.uniform
	}
	target := min(t.targetAt(a), t.targetAt(b), t.targetAt(a.Add(ab.Scale(0.5))))
	if t.perspective || t.radial {
		s := math3d.Clamp(t.eye.Sub(a).Dot(ab)/(length*length), 0, 1)
		target = min(target, t.targetAt(a.Add(ab.Scale(s))))
	}
	return length / target
}

// longestEdge returns ratio in the unit DisplacementStats.LongestEdge reports.
func (t *diceTarget) longestEdge(ratio float32) float32 {
	if t.uniform > 0 {
		return ratio * t.uniform
	}
	return ratio * t.pixels
}

// dicedMesh is a mesh being diced. Its vertices carry the attributes and its points the positions: vertices that differ only in attributes, along a UV seam or a hard edge, share a point, which is what keeps the surface closed when it is split and displaced.
type dicedMesh struct {
	// normals are unit base normals, one per vertex; the other attributes are nil when the mesh has none.
	normals   []math3d.Vec3
	uvs, uv2s []math3d.Vec2
	tangents  []math3d.Vec4
	colors    []math3d.Vec4
	// point is each vertex's point.
	point []uint32
	// pos and world are the points' object-space and world-space positions, before displacement until displace moves pos.
	pos, world []math3d.Vec3
	tris       []dicedTri
	edges      []dicedEdge
	// triEdges are the indices in edges of each triangle's edges 0-1, 1-2 and 2-0, or -1 where both ends are one point.
	triEdges [][3]int32
}

// dicedTri is a triangle's vertices; reversed marks one wound against its vertex normals, as a mirroring skin leaves it.
type dicedTri struct {
	v        [3]uint32
	reversed bool
}

// dicedEdge is an edge between two points.
type dicedEdge struct {
	ratio float32
	uses  int32
	split bool
	// a and b are the lower- and higher-numbered points; mid is the point that splits the edge.
	a, b, mid uint32
}

// newDicedMesh returns m, placed by world, ready to dice. A mesh without normals gets flat ones, each corner a vertex of its own, as the tracer shades it; mirrored says that a skin reversed its winding.
func newDicedMesh(m *render3d.Mesh, world math3d.Mat4, mirrored bool) *dicedMesh {
	n := meshTriangles(m)
	corner := func(i int) uint32 {
		if len(m.Indices) > 0 {
			return m.Indices[i]
		}
		return uint32(i)
	}
	d := &dicedMesh{tris: make([]dicedTri, 0, n)}
	points := make(map[math3d.Vec3]uint32, len(m.Positions))
	addVertex := func(i uint32, normal math3d.Vec3) uint32 {
		p := m.Positions[i]
		// Adding zero turns -0 into 0; the map key already treats the two as equal.
		p = math3d.Vec3{X: p.X + 0, Y: p.Y + 0, Z: p.Z + 0}
		id, ok := points[p]
		if !ok {
			id = uint32(len(d.pos))
			points[p] = id
			d.pos = append(d.pos, p)
			d.world = append(d.world, world.TransformPoint(p))
		}
		d.point = append(d.point, id)
		d.normals = append(d.normals, normal)
		if len(m.UVs) > 0 {
			d.uvs = append(d.uvs, m.UVs[i])
		}
		if len(m.UV2s) > 0 {
			d.uv2s = append(d.uv2s, m.UV2s[i])
		}
		if len(m.Tangents) > 0 {
			d.tangents = append(d.tangents, m.Tangents[i])
		}
		if len(m.LinearColors) > 0 {
			d.colors = append(d.colors, m.LinearColors[i])
		}
		return uint32(len(d.point) - 1)
	}
	smooth := len(m.Normals) > 0
	if smooth {
		for i := range m.Positions {
			addVertex(uint32(i), m.Normals[i].Norm())
		}
	}
	for t := range n {
		tri := dicedTri{v: [3]uint32{corner(3 * t), corner(3*t + 1), corner(3*t + 2)}}
		p0, p1, p2 := m.Positions[tri.v[0]], m.Positions[tri.v[1]], m.Positions[tri.v[2]]
		face := p1.Sub(p0).Cross(p2.Sub(p0))
		if smooth {
			sum := d.normals[tri.v[0]].Add(d.normals[tri.v[1]]).Add(d.normals[tri.v[2]])
			tri.reversed = face.Dot(sum) < 0
		} else {
			face = face.Norm()
			if mirrored {
				face, tri.reversed = face.Scale(-1), true
			}
			for k := range 3 {
				tri.v[k] = addVertex(tri.v[k], face)
			}
		}
		d.tris = append(d.tris, tri)
	}
	return d
}

// diceMeshes splits the edges of meshes that are longer than target, all meshes in step, each pass the furthest above it, until none is or the next pass would take them over budget triangles together. It reports whether the budget stopped it and the longest edge left, in the unit of DisplacementStats.LongestEdge.
func diceMeshes(meshes []*dicedMesh, target *diceTarget, budget int) (limited bool, longest float32) {
	total := 0
	for _, d := range meshes {
		total += len(d.tris)
	}
	for !limited {
		// Splitting an edge adds one triangle to each triangle that uses it, so the count after a pass is known before it.
		added := 0
		var top float32
		for _, d := range meshes {
			d.measure(target)
			for i := range d.edges {
				if e := &d.edges[i]; e.split {
					top = max(top, e.ratio)
				}
			}
		}
		// Edges at most half as far above their target as the furthest wait for a later pass, so a budget that runs out leaves them all about equally coarse.
		for _, d := range meshes {
			for i := range d.edges {
				e := &d.edges[i]
				if e.split = e.split && e.ratio > top/2; e.split {
					added += int(e.uses)
				}
			}
		}
		if added == 0 {
			break
		}
		if total+added > budget {
			limited = true
			added = splitLongest(meshes, budget-total)
		}
		for _, d := range meshes {
			d.split()
		}
		total += added
	}
	var ratio float32
	for _, d := range meshes {
		if limited {
			d.measure(target)
		}
		for i := range d.edges {
			ratio = max(ratio, d.edges[i].ratio)
		}
		d.edges, d.triEdges = nil, nil
	}
	return limited, target.longestEdge(ratio)
}

// splitLongest keeps the split marks of the edges furthest above their target that together add at most room triangles, and returns how many they add. Edges of equal ratio are kept or dropped together, so symmetric meshes stay symmetric.
func splitLongest(meshes []*dicedMesh, room int) int {
	type candidate struct {
		ratio float32
		uses  int32
	}
	var all []candidate
	for _, d := range meshes {
		for i := range d.edges {
			if e := &d.edges[i]; e.split {
				all = append(all, candidate{e.ratio, e.uses})
			}
		}
	}
	slices.SortFunc(all, func(a, b candidate) int { return cmp.Compare(b.ratio, a.ratio) })
	added := 0
	least := float32(math.Inf(1))
	for i := 0; i < len(all); {
		group, j := 0, i
		for ; j < len(all) && all[j].ratio == all[i].ratio; j++ {
			group += int(all[j].uses)
		}
		if added+group > room {
			break
		}
		added += group
		least = all[i].ratio
		i = j
	}
	for _, d := range meshes {
		for i := range d.edges {
			e := &d.edges[i]
			e.split = e.split && e.ratio >= least
		}
	}
	return added
}

// edgeKey identifies the edge between a and b whichever way round they are given.
func edgeKey(a, b uint32) uint64 {
	if a > b {
		a, b = b, a
	}
	return uint64(a)<<32 | uint64(b)
}

// resolvable reports whether the edge from a to b is long enough for coordinates of its size to place a midpoint on it, at least a few of their rounding steps. Splitting a shorter one, as they get far from the origin, folds its triangles or leaves an edge as long as it was, pass after pass.
func resolvable(a, b math3d.Vec3) bool {
	far := max(abs32(a.X), abs32(a.Y), abs32(a.Z), abs32(b.X), abs32(b.Y), abs32(b.Z))
	return b.Sub(a).Len() > far/(1<<21)
}

// measure lists d's edges with their ratios to target, marking those to split.
func (d *dicedMesh) measure(target *diceTarget) {
	index := make(map[uint64]int32, len(d.tris)*3/2+3)
	d.edges = d.edges[:0]
	d.triEdges = d.triEdges[:0]
	for i := range d.tris {
		v := &d.tris[i].v
		var te [3]int32
		for k := range 3 {
			a, b := d.point[v[k]], d.point[v[(k+1)%3]]
			if a == b {
				te[k] = -1
				continue
			}
			key := edgeKey(a, b)
			e, ok := index[key]
			if !ok {
				if a > b {
					a, b = b, a
				}
				e = int32(len(d.edges))
				index[key] = e
				// The lower-numbered point goes first, so rounding cannot depend on which triangle came first.
				r := target.ratio(d.world[a], d.world[b])
				long := d.world[b].Sub(d.world[a]).LenSq() > minDicedEdge*minDicedEdge
				d.edges = append(d.edges, dicedEdge{ratio: r, split: r > 1 && long && isFinite32(r) && resolvable(d.world[a], d.world[b]) && resolvable(d.pos[a], d.pos[b]), a: a, b: b})
			}
			d.edges[e].uses++
			te[k] = e
		}
		d.triEdges = append(d.triEdges, te)
	}
}

// split cuts every marked edge at its midpoint and replaces each triangle by the two to four that cover it, in place and with its winding.
func (d *dicedMesh) split() {
	for i := range d.edges {
		e := &d.edges[i]
		if !e.split {
			continue
		}
		e.mid = uint32(len(d.pos))
		d.pos = append(d.pos, d.pos[e.a].Add(d.pos[e.b]).Scale(0.5))
		d.world = append(d.world, d.world[e.a].Add(d.world[e.b]).Scale(0.5))
	}
	mids := make(map[uint64]uint32, len(d.edges))
	midpoint := func(e int32, a, b uint32) uint32 {
		key := edgeKey(a, b)
		if v, ok := mids[key]; ok {
			return v
		}
		v := d.addMidpoint(d.edges[e].mid, uint32(key>>32), uint32(key))
		mids[key] = v
		return v
	}
	out := make([]dicedTri, 0, len(d.tris)*2)
	for i := range d.tris {
		t := d.tris[i]
		te := d.triEdges[i]
		var cut [3]bool
		n := 0
		for k := range 3 {
			if te[k] >= 0 && d.edges[te[k]].split {
				cut[k] = true
				n++
			}
		}
		emit := func(a, b, c uint32) {
			out = append(out, dicedTri{v: [3]uint32{a, b, c}, reversed: t.reversed})
		}
		// Rotate so that one cut edge is edge 0, and two are edges 0 and 1.
		r := 0
		for n == 1 && !cut[r] || n == 2 && cut[(r+2)%3] {
			r++
		}
		v0, v1, v2 := t.v[r], t.v[(r+1)%3], t.v[(r+2)%3]
		e0, e1, e2 := te[r], te[(r+1)%3], te[(r+2)%3]
		switch n {
		case 0:
			out = append(out, t)
		case 1:
			m0 := midpoint(e0, v0, v1)
			emit(v0, m0, v2)
			emit(m0, v1, v2)
		case 2:
			m0, m1 := midpoint(e0, v0, v1), midpoint(e1, v1, v2)
			emit(m0, v1, m1)
			// The shorter diagonal of the rest leaves the better-shaped triangles.
			if d.distSq(v0, m1) <= d.distSq(m0, v2) {
				emit(v0, m0, m1)
				emit(v0, m1, v2)
			} else {
				emit(v0, m0, v2)
				emit(m0, m1, v2)
			}
		default:
			m0, m1, m2 := midpoint(e0, v0, v1), midpoint(e1, v1, v2), midpoint(e2, v2, v0)
			emit(v0, m0, m2)
			emit(m0, v1, m1)
			emit(m2, m1, v2)
			emit(m0, m1, m2)
		}
	}
	d.tris = out
}

// distSq returns the squared world distance between vertices a and b.
func (d *dicedMesh) distSq(a, b uint32) float32 {
	return d.world[d.point[a]].Sub(d.world[d.point[b]]).LenSq()
}

// addMidpoint appends the vertex halfway between a and b, at point, and returns it.
func (d *dicedMesh) addMidpoint(point, a, b uint32) uint32 {
	d.point = append(d.point, point)
	n := d.normals[a].Add(d.normals[b])
	if n.LenSq() > 1e-12 {
		n = n.Norm()
	} else {
		n = d.normals[a]
	}
	d.normals = append(d.normals, n)
	if d.uvs != nil {
		d.uvs = append(d.uvs, d.uvs[a].Add(d.uvs[b]).Scale(0.5))
	}
	if d.uv2s != nil {
		d.uv2s = append(d.uv2s, d.uv2s[a].Add(d.uv2s[b]).Scale(0.5))
	}
	if d.tangents != nil {
		ta, tb := d.tangents[a], d.tangents[b]
		d.tangents = append(d.tangents, math3d.Vec4{X: (ta.X + tb.X) / 2, Y: (ta.Y + tb.Y) / 2, Z: (ta.Z + tb.Z) / 2, W: ta.W})
	}
	if d.colors != nil {
		ca, cb := d.colors[a], d.colors[b]
		d.colors = append(d.colors, math3d.Vec4{X: (ca.X + cb.X) / 2, Y: (ca.Y + cb.Y) / 2, Z: (ca.Z + cb.Z) / 2, W: (ca.W + cb.W) / 2})
	}
	return uint32(len(d.point) - 1)
}

// cornerAngle returns the angle at p between a and b, or 0 when it has none.
func cornerAngle(p, a, b math3d.Vec3) float32 {
	u, v := a.Sub(p), b.Sub(p)
	l := float64(u.LenSq()) * float64(v.LenSq())
	if !(l > 0) {
		return 0
	}
	return float32(math.Acos(min(max(float64(u.Dot(v))/math.Sqrt(l), -1), 1)))
}

// displace moves d's points by m's displacement, whose map is tex, and recomputes the shading normals and tangents from the moved surface.
//
// Every point moves along one direction, the average of its vertices' normals weighted by the angles of the triangles around it, and by the average of what the map says at each vertex's UV, so neither hard edges nor UV seams tear. Two sheets that share points but face opposite ways have no average normal; each then moves along its own.
func (d *dicedMesh) displace(m *Material, tex *cameraTex) {
	sums := make([]math3d.Vec3, len(d.pos))
	weights := make([]float32, len(d.pos))
	d.eachCorner(func(_ *dicedTri, v uint32, angle float32, _ math3d.Vec3) {
		p := d.point[v]
		sums[p] = sums[p].Add(d.normals[v].Scale(angle))
		weights[p] += angle
	})
	torn := make([]bool, len(d.pos))
	for p := range sums {
		if l := sums[p].Len(); l > 1e-3*weights[p] {
			sums[p] = sums[p].Scale(1 / l)
		} else {
			torn[p] = true
		}
	}
	cm := &cameraMaps{uv: m.UVTransform.Normalized(), triplanar: m.Triplanar}
	offset := func(v uint32, n math3d.Vec3) math3d.Vec3 {
		var tc texCoord
		switch {
		case m.Triplanar:
			tc = cm.triplanarCoord(d.pos[d.point[v]], n)
		default:
			tc = texCoord{uv0: d.uvs[v], uv1: d.uvs[v]}
			if d.uv2s != nil {
				tc.uv1 = d.uv2s[v]
			}
		}
		s := tc.sample(tex)
		scale, mid := m.Displacement.Scale, m.Displacement.Midlevel
		if !m.Displacement.Vector {
			return n.Scale((s.X - mid) * scale)
		}
		t, b := tangentFrame(n, d.tangents[v], tex.uv.scale[0] < 0, tex.uv.scale[1] < 0)
		return t.Scale((s.X - mid) * scale).Add(b.Scale((s.Y - mid) * scale)).Add(n.Scale((s.Z - mid) * scale))
	}
	moves := make([]math3d.Vec3, len(d.pos))
	counts := make([]float32, len(d.pos))
	for v, p := range d.point {
		if torn[p] {
			continue
		}
		moves[p] = moves[p].Add(offset(uint32(v), sums[p]))
		counts[p]++
	}
	// Give each vertex of a torn point a point of its own.
	for v, p := range d.point {
		if !torn[p] {
			continue
		}
		d.point[v] = uint32(len(d.pos))
		d.pos = append(d.pos, d.pos[p])
		moves = append(moves, offset(uint32(v), d.normals[v]))
		counts = append(counts, 1)
	}
	for p := range d.pos {
		if counts[p] > 0 {
			d.pos[p] = d.pos[p].Add(moves[p].Scale(1 / counts[p]))
		}
	}
	d.renormal()
}

// tangentFrame returns the tangent and bitangent a normal map read at UVs mirrored in U or V is applied with around normal n, or zero vectors where tangent is degenerate.
func tangentFrame(n math3d.Vec3, tangent math3d.Vec4, flipU, flipV bool) (t, b math3d.Vec3) {
	t = tangent.XYZ()
	t = t.Sub(n.Scale(n.Dot(t)))
	if t.LenSq() <= 1e-12 {
		return math3d.Vec3{}, math3d.Vec3{}
	}
	t = t.Norm()
	sign := tangent.W
	if flipU {
		t, sign = t.Scale(-1), -sign
	}
	if flipV {
		sign = -sign
	}
	b = n.Cross(t)
	if sign < 0 {
		b = b.Scale(-1)
	}
	return t, b
}

// eachCorner calls f for every corner of d's triangles that have an area, with the corner's vertex, its angle and the triangle's unit normal on the side the vertex normals point to.
func (d *dicedMesh) eachCorner(f func(t *dicedTri, v uint32, angle float32, face math3d.Vec3)) {
	for i := range d.tris {
		t := &d.tris[i]
		p := [3]math3d.Vec3{d.pos[d.point[t.v[0]]], d.pos[d.point[t.v[1]]], d.pos[d.point[t.v[2]]]}
		face := p[1].Sub(p[0]).Cross(p[2].Sub(p[0]))
		l := face.Len()
		if !(l > 0) || !isFinite32(l) {
			continue
		}
		if t.reversed {
			l = -l
		}
		face = face.Scale(1 / l)
		for k := range 3 {
			f(t, t.v[k], cornerAngle(p[k], p[(k+1)%3], p[(k+2)%3]), face)
		}
	}
}

// renormal replaces the vertex normals by those of the displaced surface, smooth where the base normals were continuous and hard where they were not, and turns the tangents to lie in it.
func (d *dicedMesh) renormal() {
	base := d.normals
	own := make([]math3d.Vec3, len(base))
	d.eachCorner(func(_ *dicedTri, v uint32, angle float32, face math3d.Vec3) {
		own[v] = own[v].Add(face.Scale(angle))
	})
	// Chain the vertices of each point.
	first := make([]int32, len(d.pos))
	for i := range first {
		first[i] = -1
	}
	next := make([]int32, len(base))
	for v, p := range d.point {
		next[v] = first[p]
		first[p] = int32(v)
	}
	normals := make([]math3d.Vec3, len(base))
	for v := range base {
		var sum math3d.Vec3
		for u := first[d.point[v]]; u >= 0; u = next[u] {
			// Vertices split by a UV seam have the same normal; a hard edge turns it.
			if int(u) == v || base[v].Dot(base[u]) > 0.999 {
				sum = sum.Add(own[u])
			}
		}
		if l := sum.Len(); l > 1e-6 {
			normals[v] = sum.Scale(1 / l)
		} else {
			normals[v] = base[v]
		}
		if d.tangents != nil {
			t := d.tangents[v]
			if u := t.XYZ().Sub(normals[v].Scale(normals[v].Dot(t.XYZ()))); u.LenSq() > 1e-12 {
				u = u.Norm()
				d.tangents[v] = math3d.Vec4{X: u.X, Y: u.Y, Z: u.Z, W: t.W}
			}
		}
	}
	d.normals = normals
}

// mesh returns d as an indexed mesh.
func (d *dicedMesh) mesh() render3d.Mesh {
	out := render3d.Mesh{
		Positions:    make([]math3d.Vec3, len(d.point)),
		Normals:      d.normals,
		UVs:          d.uvs,
		UV2s:         d.uv2s,
		Tangents:     d.tangents,
		LinearColors: d.colors,
		Indices:      make([]uint32, 0, 3*len(d.tris)),
	}
	for v, p := range d.point {
		out.Positions[v] = d.pos[p]
	}
	for i := range d.tris {
		out.Indices = append(out.Indices, d.tris[i].v[:]...)
	}
	return out
}

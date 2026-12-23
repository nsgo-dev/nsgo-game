package physics3d

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// ErrDegenerateTriMesh is returned by NewTriMesh and TriMeshFromMesh when the
// mesh contains non-finite coordinates, out-of-range indices, or no
// non-degenerate triangles.
var ErrDegenerateTriMesh = errors.New("physics3d: triangle mesh has no valid non-degenerate triangles")

// TriMesh is a triangle-mesh collision shape for kinematic or dynamic bodies
// (and static bodies wrapped in ShapeTriMesh). Build one with NewTriMesh or
// TriMeshFromMesh; the zero value is empty and collides with nothing.
//
// Runtime cost: kinematic triangle-mesh bodies are cheap because their BVH is
// queried against convex bodies in O(log N + k) per overlapping pair. Dynamic
// concave triangle-mesh bodies use a GImpact-style approach: their world-space
// BVH is refitted in O(N) whenever the body moves or rotates, and overlapping
// pairs emit per-triangle contacts (including triangle-vs-triangle contacts via
// dual-BVH traversal). Keep dynamic mesh triangle counts modest (tens to a few
// hundred triangles), or prefer convex hulls or convex decomposition for large
// high-poly moving meshes.
type TriMesh struct {
	// Center is where the mesh's local origin sits.
	Center Vec3
	geom   *triMeshGeom
}

type triMeshGeom struct {
	vertices    []Vec3
	indices     []uint32
	triangles   []Triangle
	nodes       []bvhNode
	triOrder    []int
	localBounds Box
	// volume, centroid, and inertia (per unit mass about centroid) are the
	// mesh's mass properties in local space. Closed meshes use signed-volume
	// integration; open or thin-shell meshes fall back to area-weighted shell
	// inertia.
	volume    float64
	centroid  Vec3
	inertia   [3][3]float64
	isClosed  bool
	radius    float64
	halfWidth float64
}

// NewTriMesh builds an immutable, BVH-accelerated TriMesh from local-space
// vertices and triangle indices. Degenerate zero-area triangles are skipped.
// Returns ErrDegenerateTriMesh if any coordinate is non-finite, len(indices) is
// less than 3 or not a multiple of 3, any index is out of range, or no valid
// triangles remain.
func NewTriMesh(vertices []Vec3, indices []uint32) (TriMesh, error) {
	for i, v := range vertices {
		if !isFiniteVec(v) {
			return TriMesh{}, fmt.Errorf("%w: vertex %d is not finite", ErrDegenerateTriMesh, i)
		}
	}
	if len(indices) < 3 || len(indices)%3 != 0 {
		return TriMesh{}, fmt.Errorf("%w: index count %d must be a positive multiple of 3", ErrDegenerateTriMesh, len(indices))
	}
	nVerts := uint64(len(vertices))
	for i, ix := range indices {
		if uint64(ix) >= nVerts {
			return TriMesh{}, fmt.Errorf("%w: index %d (%d) is out of range for %d vertices", ErrDegenerateTriMesh, i, ix, len(vertices))
		}
	}
	g, err := buildTriMeshGeom(vertices, indices)
	if err != nil {
		return TriMesh{}, err
	}
	return TriMesh{geom: g}, nil
}

// TriMeshFromMesh builds a TriMesh from a render/glTF mesh's positions and
// indices.
func TriMeshFromMesh(positions []math3d.Vec3, indices []uint32) (TriMesh, error) {
	verts := make([]Vec3, len(positions))
	for i, p := range positions {
		verts[i] = Vec3{X: p.X, Y: p.Y, Z: p.Z}
	}
	return NewTriMesh(verts, indices)
}

func buildTriMeshGeom(vertices []Vec3, indices []uint32) (*triMeshGeom, error) {
	triCap := len(indices) / 3
	tris := make([]Triangle, 0, triCap)
	keptIdx := make([]uint32, 0, triCap*3)
	used := make([]int, len(vertices))
	for i := range used {
		used[i] = -1
	}
	compactVerts := make([]Vec3, 0, len(vertices))

	for i := 0; i+2 < len(indices); i += 3 {
		ia, ib, ic := int(indices[i]), int(indices[i+1]), int(indices[i+2])
		tri := Triangle{A: vertices[ia], B: vertices[ib], C: vertices[ic]}
		if tri.B.Sub(tri.A).Cross(tri.C.Sub(tri.A)).LenSq() <= 1e-12 {
			continue
		}
		remap := func(orig int) uint32 {
			if idx := used[orig]; idx >= 0 {
				return uint32(idx)
			}
			idx := len(compactVerts)
			used[orig] = idx
			compactVerts = append(compactVerts, vertices[orig])
			return uint32(idx)
		}
		keptIdx = append(keptIdx, remap(ia), remap(ib), remap(ic))
		tris = append(tris, tri)
	}
	if len(tris) == 0 {
		return nil, ErrDegenerateTriMesh
	}

	g := &triMeshGeom{
		vertices:  compactVerts,
		indices:   keptIdx,
		triangles: tris,
	}
	g.buildLocalBVH()
	g.computeMassProperties()
	g.computeReach()
	return g, nil
}

func (g *triMeshGeom) buildLocalBVH() {
	n := len(g.triangles)
	if n == 0 {
		return
	}
	triBounds := make([]Box, n)
	triCentroids := make([]Vec3, n)
	g.triOrder = make([]int, n)
	for i, tri := range g.triangles {
		triBounds[i] = tri.Bounds()
		triCentroids[i] = tri.Centroid()
		g.triOrder[i] = i
	}
	g.nodes = make([]bvhNode, 0, 2*n)
	g.buildBVHNode(0, n, triBounds, triCentroids)
	g.localBounds = g.nodes[0].bounds
}

func (g *triMeshGeom) buildBVHNode(start, count int, triBounds []Box, triCentroids []Vec3) int {
	nodeIdx := len(g.nodes)
	g.nodes = append(g.nodes, bvhNode{left: -1, right: -1})

	b := triBounds[g.triOrder[start]]
	cMin := triCentroids[g.triOrder[start]]
	cMax := cMin
	for i := start + 1; i < start+count; i++ {
		idx := g.triOrder[i]
		b = unionBounds(b, triBounds[idx])
		c := triCentroids[idx]
		cMin = Vec3{X: min(cMin.X, c.X), Y: min(cMin.Y, c.Y), Z: min(cMin.Z, c.Z)}
		cMax = Vec3{X: max(cMax.X, c.X), Y: max(cMax.Y, c.Y), Z: max(cMax.Z, c.Z)}
	}
	g.nodes[nodeIdx].bounds = b

	if count <= bvhLeafSize {
		g.nodes[nodeIdx].firstTri = start
		g.nodes[nodeIdx].triCount = count
		return nodeIdx
	}

	ext := cMax.Sub(cMin)
	axis := 0
	if ext.Y > ext.X && ext.Y >= ext.Z {
		axis = 1
	} else if ext.Z > ext.X && ext.Z > ext.Y {
		axis = 2
	}
	coord := func(v Vec3) float32 {
		switch axis {
		case 1:
			return v.Y
		case 2:
			return v.Z
		default:
			return v.X
		}
	}
	midVal := (coord(cMin) + coord(cMax)) * 0.5
	i := start
	j := start + count - 1
	for i <= j {
		if coord(triCentroids[g.triOrder[i]]) < midVal {
			i++
		} else {
			g.triOrder[i], g.triOrder[j] = g.triOrder[j], g.triOrder[i]
			j--
		}
	}
	leftCount := i - start
	if leftCount < count/8 || leftCount > count-count/8 {
		slices.SortStableFunc(g.triOrder[start:start+count], func(x, y int) int {
			if c := cmp.Compare(coord(triCentroids[x]), coord(triCentroids[y])); c != 0 {
				return c
			}
			return cmp.Compare(x, y)
		})
		leftCount = count / 2
	}

	leftIdx := g.buildBVHNode(start, leftCount, triBounds, triCentroids)
	rightIdx := g.buildBVHNode(start+leftCount, count-leftCount, triBounds, triCentroids)
	g.nodes[nodeIdx].left = leftIdx
	g.nodes[nodeIdx].right = rightIdx
	return nodeIdx
}

func (g *triMeshGeom) computeReach() {
	var maxR2 float64
	for _, v := range g.vertices {
		vx, vy, vz := float64(v.X), float64(v.Y), float64(v.Z)
		r2 := float64(float64(vx*vx)+float64(vy*vy)) + float64(vz*vz)
		if r2 > maxR2 {
			maxR2 = r2
		}
	}
	g.radius = math.Sqrt(maxR2)
	he := g.localBounds.HalfExtents
	hw := math.MaxFloat64
	for _, x := range [3]float64{float64(he.X), float64(he.Y), float64(he.Z)} {
		if x > 1e-6 && x < hw {
			hw = x
		}
	}
	if hw == math.MaxFloat64 {
		hw = max(g.radius*0.1, 1e-3)
	}
	g.halfWidth = hw
}

// computeMassProperties computes exact signed-volume mass properties for closed
// meshes (Mirtich / Blow-Binstock tetrahedron integration) and falls back to
// exact area-weighted triangle-shell inertia for open or thin-shell meshes.
func (g *triMeshGeom) computeMassProperties() {
	if vol, cen, inertia, ok := computeTriMeshSolidMassProps(g.triangles); ok {
		g.volume = vol
		g.centroid = cen
		g.inertia = inertia
		g.isClosed = true
		return
	}
	cen, inertia := computeTriMeshShellMassProps(g.triangles)
	g.volume = 0
	g.centroid = cen
	g.inertia = inertia
	g.isClosed = false
}

type quantizedPt struct {
	x, y, z int64
}

func lessQuantizedPt(a, b quantizedPt) bool {
	if a.x != b.x {
		return a.x < b.x
	}
	if a.y != b.y {
		return a.y < b.y
	}
	return a.z < b.z
}

type quantizedEdge struct {
	lo, hi quantizedPt
}

// isClosedTriMesh verifies that tris forms a closed, consistently oriented
// surface: the net directed area vector vanishes relative to total surface area
// and every directed edge (matched by quantized vertex position so non-welded
// flat-shaded meshes still pass) is paired with an opposite directed edge.
func isClosedTriMesh(tris []Triangle) bool {
	if len(tris) < 4 {
		return false
	}
	var netCross dv
	var totalCrossLen float64
	var maxCoord float64
	for _, t := range tris {
		a, b, c := toDV(t.A), toDV(t.B), toDV(t.C)
		cr := b.sub(a).cross(c.sub(a))
		netCross = netCross.add(cr)
		totalCrossLen += cr.length()
		for _, p := range [3]dv{a, b, c} {
			maxCoord = max(maxCoord, math.Abs(p.x), math.Abs(p.y), math.Abs(p.z))
		}
	}
	if totalCrossLen <= 1e-12 || netCross.length() > float64(1e-4*totalCrossLen) {
		return false
	}
	scale := max(maxCoord, 1.0)
	invStep := 1e5 / scale
	quant := func(v Vec3) quantizedPt {
		return quantizedPt{
			x: int64(math.Round(float64(v.X) * invStep)),
			y: int64(math.Round(float64(v.Y) * invStep)),
			z: int64(math.Round(float64(v.Z) * invStep)),
		}
	}
	edgeBalance := make(map[quantizedEdge]int, len(tris)*2)
	addEdge := func(u, v quantizedPt) {
		if u == v {
			return
		}
		if lessQuantizedPt(u, v) {
			edgeBalance[quantizedEdge{lo: u, hi: v}]++
		} else {
			edgeBalance[quantizedEdge{lo: v, hi: u}]--
		}
	}
	for _, t := range tris {
		qa, qb, qc := quant(t.A), quant(t.B), quant(t.C)
		addEdge(qa, qb)
		addEdge(qb, qc)
		addEdge(qc, qa)
	}
	if len(edgeBalance) == 0 {
		return false
	}
	for _, bal := range edgeBalance {
		if bal != 0 {
			return false
		}
	}
	return true
}

func computeTriMeshSolidMassProps(tris []Triangle) (volume float64, centroid Vec3, inertia [3][3]float64, ok bool) {
	if !isClosedTriMesh(tris) {
		return 0, Vec3{}, [3][3]float64{}, false
	}
	// Shift reference origin to average vertex to improve floating-point accuracy.
	var ref dv
	for _, t := range tris {
		ref = ref.add(toDV(t.A)).add(toDV(t.B)).add(toDV(t.C))
	}
	ref = ref.scale(1.0 / float64(len(tris)*3))

	var vol6 float64
	var cSum dv
	for _, t := range tris {
		a := toDV(t.A).sub(ref)
		b := toDV(t.B).sub(ref)
		c := toDV(t.C).sub(ref)
		dv6 := a.dot(b.cross(c))
		vol6 += dv6
		cSum = cSum.add(a.add(b).add(c).scale(dv6))
	}
	if math.Abs(vol6) <= 1e-9 || math.IsNaN(vol6) || math.IsInf(vol6, 0) {
		return 0, Vec3{}, [3][3]float64{}, false
	}
	sign := 1.0
	if vol6 < 0 {
		sign = -1.0
	}
	absVol6 := vol6 * sign
	vol := absVol6 / 6.0
	cenLocal := cSum.scale(1.0 / (4.0 * vol6)) // sign cancels between cSum and vol6
	cen := ref.add(cenLocal)

	// Canonical tetrahedron covariance matrix: C_jk = (1/120) * sum(dv6 * (2*sum(v_j*v_k) + sum_{p!=q}(v_pj*v_qk))).
	var cov [3][3]float64
	for _, t := range tris {
		a := toDV(t.A).sub(cen)
		b := toDV(t.B).sub(cen)
		c := toDV(t.C).sub(cen)
		dv6 := a.dot(b.cross(c)) * sign
		pa := [3]float64{a.x, a.y, a.z}
		pb := [3]float64{b.x, b.y, b.z}
		pc := [3]float64{c.x, c.y, c.z}
		for i := range 3 {
			for j := i; j < 3; j++ {
				pij := float64(pa[i]*pa[j]) + float64(pb[i]*pb[j])
				pij = pij + float64(pc[i]*pc[j])
				sumTerm := float64((pa[i] + pb[i] + pc[i]) * (pa[j] + pb[j] + pc[j]))
				s := pij + sumTerm
				cov[i][j] += float64(dv6*s) / 120.0
			}
		}
	}
	cov[1][0] = cov[0][1]
	cov[2][0] = cov[0][2]
	cov[2][1] = cov[1][2]

	invVol := 1.0 / vol
	for i := range 3 {
		for j := range 3 {
			cov[i][j] *= invVol
		}
	}
	inertia[0][0] = cov[1][1] + cov[2][2]
	inertia[1][1] = cov[0][0] + cov[2][2]
	inertia[2][2] = cov[0][0] + cov[1][1]
	inertia[0][1] = -cov[0][1]
	inertia[1][0] = -cov[0][1]
	inertia[0][2] = -cov[0][2]
	inertia[2][0] = -cov[0][2]
	inertia[1][2] = -cov[1][2]
	inertia[2][1] = -cov[1][2]

	sym := SymMat3{
		XX: float32(inertia[0][0]),
		YY: float32(inertia[1][1]),
		ZZ: float32(inertia[2][2]),
		XY: float32(inertia[0][1]),
		XZ: float32(inertia[0][2]),
		YZ: float32(inertia[1][2]),
	}
	if !isPositiveDefiniteSymMat3(sym) {
		return 0, Vec3{}, [3][3]float64{}, false
	}
	return vol, cen.vec3(), inertia, true
}

func computeTriMeshShellMassProps(tris []Triangle) (centroid Vec3, inertia [3][3]float64) {
	var totalArea float64
	var cSum dv
	for _, t := range tris {
		a, b, c := toDV(t.A), toDV(t.B), toDV(t.C)
		area := float64(0.5 * b.sub(a).cross(c.sub(a)).length())
		if area <= 0 || math.IsNaN(area) || math.IsInf(area, 0) {
			continue
		}
		totalArea += area
		cSum = cSum.add(a.add(b).add(c).scale(area / 3.0))
	}
	if totalArea <= 1e-12 {
		return Vec3{}, [3][3]float64{
			{1e-4, 0, 0},
			{0, 1e-4, 0},
			{0, 0, 1e-4},
		}
	}
	cen := cSum.scale(1.0 / totalArea)

	var cov [3][3]float64
	for _, t := range tris {
		a := toDV(t.A).sub(cen)
		b := toDV(t.B).sub(cen)
		c := toDV(t.C).sub(cen)
		area := 0.5 * b.sub(a).cross(c.sub(a)).length()
		if area <= 0 {
			continue
		}
		w := area / totalArea
		pa := [3]float64{a.x, a.y, a.z}
		pb := [3]float64{b.x, b.y, b.z}
		pc := [3]float64{c.x, c.y, c.z}
		for i := range 3 {
			for j := i; j < 3; j++ {
				m := float64((pa[i] + pb[i] + pc[i]) * (pa[j] + pb[j] + pc[j]))
				pij := float64(pa[i]*pa[j]) + float64(pb[i]*pb[j])
				pij = pij + float64(pc[i]*pc[j])
				cov[i][j] += float64((w / 12.0) * (pij + m))
			}
		}
	}
	cov[1][0] = cov[0][1]
	cov[2][0] = cov[0][2]
	cov[2][1] = cov[1][2]

	inertia[0][0] = max(cov[1][1]+cov[2][2], 1e-4)
	inertia[1][1] = max(cov[0][0]+cov[2][2], 1e-4)
	inertia[2][2] = max(cov[0][0]+cov[1][1], 1e-4)
	inertia[0][1] = -cov[0][1]
	inertia[1][0] = -cov[0][1]
	inertia[0][2] = -cov[0][2]
	inertia[2][0] = -cov[0][2]
	inertia[1][2] = -cov[1][2]
	inertia[2][1] = -cov[1][2]
	return cen.vec3(), inertia
}

// IsEmpty reports whether tm has no geometry, as the zero TriMesh has.
func (tm TriMesh) IsEmpty() bool { return tm.geom == nil }

// NumTriangles returns the number of triangles in tm.
func (tm TriMesh) NumTriangles() int {
	if tm.geom == nil {
		return 0
	}
	return len(tm.geom.triangles)
}

// NumVertices returns the number of referenced vertices in tm.
func (tm TriMesh) NumVertices() int {
	if tm.geom == nil {
		return 0
	}
	return len(tm.geom.vertices)
}

// Vertices returns a copy of tm's local vertices relative to Center.
func (tm TriMesh) Vertices() []Vec3 {
	if tm.geom == nil {
		return nil
	}
	return slices.Clone(tm.geom.vertices)
}

// Indices returns a copy of tm's triangle indices into Vertices.
func (tm TriMesh) Indices() []uint32 {
	if tm.geom == nil {
		return nil
	}
	return slices.Clone(tm.geom.indices)
}

// Triangles returns a copy of tm's local triangles relative to Center.
func (tm TriMesh) Triangles() []Triangle {
	if tm.geom == nil {
		return nil
	}
	return slices.Clone(tm.geom.triangles)
}

// Volume returns tm's enclosed volume if it is a closed mesh, or 0 for an open
// thin-shell mesh.
func (tm TriMesh) Volume() float32 {
	if tm.geom == nil {
		return 0
	}
	return float32(tm.geom.volume)
}

// Centroid returns tm's center of mass in local space (Center plus the mesh's
// volume or surface-shell centroid).
func (tm TriMesh) Centroid() Vec3 {
	if tm.geom == nil {
		return tm.Center
	}
	return tm.Center.Add(tm.geom.centroid)
}

// InertiaTensor returns the inertia tensor of tm with the given mass about its
// centroid, in its local axes, as rows.
func (tm TriMesh) InertiaTensor(mass float32) [3]Vec3 {
	if tm.geom == nil {
		return [3]Vec3{}
	}
	m := float64(mass)
	var out [3]Vec3
	for i := range 3 {
		out[i] = Vec3{
			X: float32(tm.geom.inertia[i][0] * m),
			Y: float32(tm.geom.inertia[i][1] * m),
			Z: float32(tm.geom.inertia[i][2] * m),
		}
	}
	return out
}

// Translated returns a copy of tm shifted by offset.
func (tm TriMesh) Translated(offset Vec3) TriMesh {
	tm.Center = tm.Center.Add(offset)
	return tm
}

// Recentered returns tm with its local vertices shifted so that its centroid
// sits at the local origin and Center shifted by the same amount.
func (tm TriMesh) Recentered() TriMesh {
	if tm.geom == nil {
		return tm
	}
	c := tm.geom.centroid
	if c == (Vec3{}) {
		return tm
	}
	verts := make([]Vec3, len(tm.geom.vertices))
	for i, v := range tm.geom.vertices {
		verts[i] = v.Sub(c)
	}
	g, err := buildTriMeshGeom(verts, tm.geom.indices)
	if err != nil {
		return tm
	}
	return TriMesh{Center: tm.Center.Add(c), geom: g}
}

func (g *triMeshGeom) bounds(center Vec3, rot Quat) Box {
	if g == nil || len(g.vertices) == 0 {
		return Box{Center: center}
	}
	if rot.IsIdentity() {
		return g.localBounds.Translated(center)
	}
	rot = rot.Norm()
	p0 := rot.RotateVec(g.vertices[0]).Add(center)
	minV, maxV := p0, p0
	for _, v := range g.vertices[1:] {
		p := rot.RotateVec(v).Add(center)
		minV = Vec3{X: min(minV.X, p.X), Y: min(minV.Y, p.Y), Z: min(minV.Z, p.Z)}
		maxV = Vec3{X: max(maxV.X, p.X), Y: max(maxV.Y, p.Y), Z: max(maxV.Z, p.Z)}
	}
	return BoxFromMinMax(minV, maxV)
}

// TriMeshEdges returns the wireframe triangle edges of tm oriented by rot.
func TriMeshEdges(tm TriMesh, rot Quat) [][2]Vec3 {
	if tm.geom == nil || len(tm.geom.triangles) == 0 {
		return nil
	}
	r := normalizedQuat(rot)
	id := rot.IsIdentity()
	edges := make([][2]Vec3, 0, len(tm.geom.triangles)*3)
	for _, tri := range tm.geom.triangles {
		a, b, c := tri.A, tri.B, tri.C
		if !id {
			a = r.RotateVec(a)
			b = r.RotateVec(b)
			c = r.RotateVec(c)
		}
		a = a.Add(tm.Center)
		b = b.Add(tm.Center)
		c = c.Add(tm.Center)
		edges = append(edges, [2]Vec3{a, b}, [2]Vec3{b, c}, [2]Vec3{c, a})
	}
	return edges
}

type triMeshJSON struct {
	Center   Vec3     `json:"center"`
	Vertices []Vec3   `json:"vertices,omitempty"`
	Indices  []uint32 `json:"indices,omitempty"`
}

// MarshalJSON encodes tm so WorldSnapshot round-trips ShapeTriMesh bodies
// losslessly and deterministically.
func (tm TriMesh) MarshalJSON() ([]byte, error) {
	out := triMeshJSON{Center: tm.Center}
	if tm.geom != nil {
		out.Vertices = tm.geom.vertices
		out.Indices = tm.geom.indices
	}
	return json.Marshal(out)
}

// UnmarshalJSON decodes a TriMesh written by MarshalJSON. It refuses unknown
// fields, non-finite vertices, and out-of-range indices.
func (tm *TriMesh) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var in triMeshJSON
	if err := dec.Decode(&in); err != nil {
		return fmt.Errorf("physics3d: triMesh: %w", err)
	}
	if !isFiniteVec(in.Center) {
		return errors.New("physics3d: triMesh center is not finite")
	}
	if len(in.Vertices) == 0 && len(in.Indices) == 0 {
		*tm = TriMesh{Center: in.Center}
		return nil
	}
	built, err := NewTriMesh(in.Vertices, in.Indices)
	if err != nil {
		return err
	}
	built.Center = in.Center
	*tm = built
	return nil
}

// triMeshWorldCache caches a ShapeTriMesh body's transformed world-space
// triangles and refitted BVH nodes so moving or rotating a dynamic/kinematic
// triangle-mesh body refits in O(N) with zero steady-state allocations.
type triMeshWorldCache struct {
	geom      *triMeshGeom
	triangles []Triangle
	nodes     []bvhNode
	triOrder  []int
	bounds    Box
}

func (c *triMeshWorldCache) refit(s Shape) {
	if s.Kind != ShapeTriMesh || s.TriMesh.geom == nil || len(s.TriMesh.geom.triangles) == 0 {
		c.geom = nil
		c.triangles = c.triangles[:0]
		c.nodes = c.nodes[:0]
		c.triOrder = nil
		c.bounds = Box{Center: s.TriMesh.Center}
		return
	}
	g := s.TriMesh.geom
	if c.geom != g {
		c.geom = g
		c.triangles = make([]Triangle, len(g.triangles))
		c.nodes = slices.Clone(g.nodes)
		c.triOrder = g.triOrder
	}
	center := s.TriMesh.Center
	if s.Rot.IsIdentity() {
		for i, t := range g.triangles {
			c.triangles[i] = Triangle{
				A: t.A.Add(center),
				B: t.B.Add(center),
				C: t.C.Add(center),
			}
		}
	} else {
		rot := s.Rot.Norm()
		for i, t := range g.triangles {
			c.triangles[i] = Triangle{
				A: rot.RotateVec(t.A).Add(center),
				B: rot.RotateVec(t.B).Add(center),
				C: rot.RotateVec(t.C).Add(center),
			}
		}
	}
	// Bottom-up O(N) BVH refit in place with zero allocations.
	for i := len(c.nodes) - 1; i >= 0; i-- {
		node := &c.nodes[i]
		if node.triCount > 0 {
			b := c.triangles[c.triOrder[node.firstTri]].Bounds()
			for k := 1; k < node.triCount; k++ {
				b = unionBounds(b, c.triangles[c.triOrder[node.firstTri+k]].Bounds())
			}
			node.bounds = b
		} else {
			node.bounds = unionBounds(c.nodes[node.left].bounds, c.nodes[node.right].bounds)
		}
	}
	c.bounds = c.nodes[0].bounds
}

func (c *triMeshWorldCache) valid() bool {
	return c != nil && c.geom != nil && len(c.nodes) > 0 && len(c.triangles) > 0 && len(c.triOrder) == len(c.triangles)
}

func (c *triMeshWorldCache) queryTrianglesIndexed(bounds Box, visit func(triIdx int, tri Triangle)) {
	if !c.valid() || !aabbOverlap(bounds, c.nodes[0].bounds) {
		return
	}
	var buf [64]int
	stack := append(buf[:0], 0)
	for len(stack) > 0 {
		node := &c.nodes[stack[len(stack)-1]]
		stack = stack[:len(stack)-1]
		if node.triCount > 0 {
			for i := 0; i < node.triCount; i++ {
				triIdx := c.triOrder[node.firstTri+i]
				visit(triIdx, c.triangles[triIdx])
			}
			continue
		}
		if aabbOverlap(bounds, c.nodes[node.right].bounds) {
			stack = append(stack, node.right)
		}
		if aabbOverlap(bounds, c.nodes[node.left].bounds) {
			stack = append(stack, node.left)
		}
	}
}

func worldTriangleForShape(s Shape, triIdx int) (Triangle, bool) {
	if s.Kind != ShapeTriMesh || s.TriMesh.geom == nil || triIdx < 0 || triIdx >= len(s.TriMesh.geom.triangles) {
		return Triangle{}, false
	}
	t := s.TriMesh.geom.triangles[triIdx]
	if s.Rot.IsIdentity() {
		return Triangle{
			A: t.A.Add(s.TriMesh.Center),
			B: t.B.Add(s.TriMesh.Center),
			C: t.C.Add(s.TriMesh.Center),
		}, true
	}
	rot := s.Rot.Norm()
	return Triangle{
		A: rot.RotateVec(t.A).Add(s.TriMesh.Center),
		B: rot.RotateVec(t.B).Add(s.TriMesh.Center),
		C: rot.RotateVec(t.C).Add(s.TriMesh.Center),
	}, true
}

func queryShapeTriMeshLocal(s Shape, localBounds Box, visit func(triIdx int, localTri Triangle)) {
	if s.Kind != ShapeTriMesh || s.TriMesh.geom == nil {
		return
	}
	g := s.TriMesh.geom
	if len(g.nodes) == 0 || !aabbOverlap(localBounds, g.nodes[0].bounds) {
		return
	}
	var buf [64]int
	stack := append(buf[:0], 0)
	for len(stack) > 0 {
		node := &g.nodes[stack[len(stack)-1]]
		stack = stack[:len(stack)-1]
		if node.triCount > 0 {
			for i := 0; i < node.triCount; i++ {
				triIdx := g.triOrder[node.firstTri+i]
				visit(triIdx, g.triangles[triIdx])
			}
			continue
		}
		if aabbOverlap(localBounds, g.nodes[node.right].bounds) {
			stack = append(stack, node.right)
		}
		if aabbOverlap(localBounds, g.nodes[node.left].bounds) {
			stack = append(stack, node.left)
		}
	}
}

const triOpposingMargin = 0.08

func aabbOverlapMargin(a, b Box, margin float32) bool {
	return abs32(a.Center.X-b.Center.X) <= a.HalfExtents.X+b.HalfExtents.X+margin &&
		abs32(a.Center.Y-b.Center.Y) <= a.HalfExtents.Y+b.HalfExtents.Y+margin &&
		abs32(a.Center.Z-b.Center.Z) <= a.HalfExtents.Z+b.HalfExtents.Z+margin
}

func expandBox(b Box, pad float32) Box {
	return Box{
		Center: b.Center,
		HalfExtents: Vec3{
			X: b.HalfExtents.X + pad,
			Y: b.HalfExtents.Y + pad,
			Z: b.HalfExtents.Z + pad,
		},
	}
}

// queryDualBVH performs a deterministic iterative dual-BVH traversal over two
// world-space BVHs, calling visit for each overlapping triangle pair (padded
// by triOpposingMargin so flat opposing faces with shallow penetration are not
// culled by zero-thickness triangle AABBs).
func queryDualBVH(
	nodesA []bvhNode, orderA []int, trisA []Triangle,
	nodesB []bvhNode, orderB []int, trisB []Triangle,
	visit func(triIdxA int, triA Triangle, triIdxB int, triB Triangle),
) {
	if len(nodesA) == 0 || len(nodesB) == 0 || len(trisA) == 0 || len(trisB) == 0 {
		return
	}
	if !aabbOverlapMargin(nodesA[0].bounds, nodesB[0].bounds, triOpposingMargin) {
		return
	}
	type pair struct{ a, b int }
	var buf [128]pair
	stack := append(buf[:0], pair{0, 0})
	for len(stack) > 0 {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		na := &nodesA[top.a]
		nb := &nodesB[top.b]
		if !aabbOverlapMargin(na.bounds, nb.bounds, triOpposingMargin) {
			continue
		}
		leafA := na.triCount > 0
		leafB := nb.triCount > 0
		if leafA && leafB {
			for i := 0; i < na.triCount; i++ {
				idxA := orderA[na.firstTri+i]
				triA := trisA[idxA]
				bA := triA.Bounds()
				for j := 0; j < nb.triCount; j++ {
					idxB := orderB[nb.firstTri+j]
					triB := trisB[idxB]
					if aabbOverlapMargin(bA, triB.Bounds(), triOpposingMargin) {
						visit(idxA, triA, idxB, triB)
					}
				}
			}
			continue
		}
		if leafA {
			stack = append(stack, pair{top.a, nb.right}, pair{top.a, nb.left})
		} else if leafB {
			stack = append(stack, pair{na.right, top.b}, pair{na.left, top.b})
		} else {
			// Descend the larger node first for tighter culling.
			volA := boxDiagSq(na.bounds)
			volB := boxDiagSq(nb.bounds)
			if volA >= volB {
				stack = append(stack, pair{na.right, top.b}, pair{na.left, top.b})
			} else {
				stack = append(stack, pair{top.a, nb.right}, pair{top.a, nb.left})
			}
		}
	}
}

func boxDiagSq(b Box) float32 {
	e := b.HalfExtents
	return float32(float32(e.X*e.X)+float32(e.Y*e.Y)) + float32(e.Z*e.Z)
}

// clipTriToPrism clips polygon poly (starting as a triangle) against the 3
// outward side planes of triangle ref extruded along unit normal refN.
func clipTriToPrism(poly []dv, ref0, ref1, ref2, refN dv) ([]dv, bool) {
	var bufA, bufB [8]dv
	cur := append(bufA[:0], poly...)
	verts := [3]dv{ref0, ref1, ref2}
	for edge := range 3 {
		v0 := verts[edge]
		v1 := verts[(edge+1)%3]
		// Outward edge normal in the plane of ref: (v1 - v0) x refN.
		edgeN := v1.sub(v0).cross(refN)
		l := edgeN.length()
		if l <= 1e-12 {
			continue
		}
		edgeN = edgeN.scale(1.0 / l)
		planeD := edgeN.dot(v0)

		var next []dv
		if edge%2 == 0 {
			next = bufB[:0]
		} else {
			next = bufA[:0]
		}
		const eps = 1e-9
		n := len(cur)
		for i := range n {
			a := cur[i]
			b := cur[(i+1)%n]
			da := a.dot(edgeN) - planeD
			db := b.dot(edgeN) - planeD
			if da <= eps {
				next = append(next, a)
			}
			if (da < -eps && db > eps) || (da > eps && db < -eps) {
				t := da / (da - db)
				next = append(next, a.lerp(b, t))
			}
		}
		cur = next
		if len(cur) == 0 {
			return nil, false
		}
	}
	out := make([]dv, len(cur))
	copy(out, cur)
	return out, true
}

// TestTriangleTriangle tests two 3D triangles for intersection or thin-shell
// opposing-face contact using a deterministic GImpact-style prism-clipping
// algorithm in float64. The returned Contact normal points from triB toward
// triA.
func TestTriangleTriangle(triA, triB Triangle) Contact {
	if !aabbOverlapMargin(triA.Bounds(), triB.Bounds(), triOpposingMargin) {
		return Contact{}
	}
	a0, a1, a2 := toDV(triA.A), toDV(triA.B), toDV(triA.C)
	b0, b1, b2 := toDV(triB.A), toDV(triB.B), toDV(triB.C)
	nA := a1.sub(a0).cross(a2.sub(a0))
	lenA := nA.length()
	nB := b1.sub(b0).cross(b2.sub(b0))
	lenB := nB.length()
	if lenA <= 1e-9 || lenB <= 1e-9 {
		return Contact{}
	}
	nA = nA.scale(1.0 / lenA)
	nB = nB.scale(1.0 / lenB)

	dA0 := a0.sub(b0).dot(nB)
	dA1 := a1.sub(b0).dot(nB)
	dA2 := a2.sub(b0).dot(nB)
	minDA := min(dA0, min(dA1, dA2))
	maxDA := max(dA0, max(dA1, dA2))

	// Early out: all vertices of triA strictly in front of triB, or too far behind.
	if minDA > 1e-6 || maxDA < -triOpposingMargin {
		return Contact{}
	}

	dB0 := b0.sub(a0).dot(nA)
	dB1 := b1.sub(a0).dot(nA)
	dB2 := b2.sub(a0).dot(nA)
	minDB := min(dB0, min(dB1, dB2))
	maxDB := max(dB0, max(dB1, dB2))
	if minDB > 1e-6 || maxDB < -triOpposingMargin {
		return Contact{}
	}

	// Opposing-face thin-shell contact (e.g., flat bottom of a dynamic mesh
	// resting on a horizontal floor triangle with shallow penetration).
	dotN := nA.dot(nB)
	straddlesB := minDA <= 1e-6 && maxDA >= -1e-6
	straddlesA := minDB <= 1e-6 && maxDB >= -1e-6
	if !straddlesB || !straddlesA {
		if dotN < -0.1 && maxDA <= 1e-6 && maxDA >= -triOpposingMargin && maxDB <= 1e-6 && maxDB >= -triOpposingMargin {
			polyA, ok := clipTriToPrism([]dv{a0, a1, a2}, b0, b1, b2, nB)
			if !ok || len(polyA) == 0 {
				return Contact{}
			}
			var sum dv
			deepest := 0.0
			for _, p := range polyA {
				sum = sum.add(p)
				pen := -p.sub(b0).dot(nB)
				if pen > deepest {
					deepest = pen
				}
			}
			if deepest <= 0 {
				deepest = 1e-4
			}
			pt := sum.scale(1.0 / float64(len(polyA)))
			return Contact{
				Hit:    true,
				Normal: nB.vec3().Norm(),
				Depth:  float32(deepest),
				Point:  pt.vec3(),
			}
		}
		return Contact{}
	}

	// Clip triA to triB's prism and triB to triA's prism.
	polyA, okA := clipTriToPrism([]dv{a0, a1, a2}, b0, b1, b2, nB)
	if !okA || len(polyA) == 0 {
		return Contact{}
	}
	pMinA := math.Inf(1)
	pMaxA := math.Inf(-1)
	var deepPtA, highPtA dv
	for _, p := range polyA {
		d := p.sub(b0).dot(nB)
		if d < pMinA {
			pMinA = d
			deepPtA = p
		}
		if d > pMaxA {
			pMaxA = d
			highPtA = p
		}
	}
	if pMinA > 1e-6 || pMaxA < -1e-6 {
		return Contact{}
	}

	polyB, okB := clipTriToPrism([]dv{b0, b1, b2}, a0, a1, a2, nA)
	pMinB := math.Inf(1)
	pMaxB := math.Inf(-1)
	var deepPtB, highPtB dv
	if okB && len(polyB) > 0 {
		for _, p := range polyB {
			d := p.sub(a0).dot(nA)
			if d < pMinB {
				pMinB = d
				deepPtB = p
			}
			if d > pMaxB {
				pMaxB = d
				highPtB = p
			}
		}
	}

	// Choose the shallowest valid separation among piercing candidates,
	// preferring front-face normals (+nB and -nA) on ties. Grazing boundary
	// contacts (<= 1e-6) are ignored so coplanar edges on adjacent box faces do
	// not emit spurious zero-depth normals. When faces are opposing (dotN < -0.1),
	// restrict to front-face separation first so slightly tilted opposing faces
	// never flip to a smaller backface push-through normal.
	bestScore := math.Inf(1)
	bestDepth := 0.0
	var bestN, bestPt dv
	consider := func(depth float64, normal, pt dv, bias float64) {
		if depth <= 1e-6 {
			return
		}
		score := float64(depth * bias)
		if score < bestScore {
			bestScore = score
			bestDepth = depth
			bestN = normal
			bestPt = pt
		}
	}
	piercesB := pMinA < -1e-6 && pMaxA > 1e-6
	piercesA := okB && len(polyB) > 0 && pMinB < -1e-6 && pMaxB > 1e-6
	if dotN < -0.1 {
		if piercesB {
			consider(-pMinA, nB, deepPtA, 0.99)
		}
		if piercesA {
			consider(-pMinB, nA.neg(), deepPtB, 0.99)
		}
		if math.IsInf(bestScore, 1) {
			if piercesB {
				consider(pMaxA, nB.neg(), highPtA, 1.01)
			}
			if piercesA {
				consider(pMaxB, nA, highPtB, 1.01)
			}
		}
	} else {
		if piercesB {
			consider(-pMinA, nB, deepPtA, 0.99)
			consider(pMaxA, nB.neg(), highPtA, 1.01)
		}
		if piercesA {
			consider(-pMinB, nA.neg(), deepPtB, 0.99)
			consider(pMaxB, nA, highPtB, 1.01)
		}
	}
	if math.IsInf(bestScore, 1) {
		return Contact{}
	}
	return Contact{
		Hit:    true,
		Normal: bestN.vec3().Norm(),
		Depth:  float32(bestDepth),
		Point:  bestPt.vec3(),
	}
}

// testTriMeshShapes tests two shapes where at least one is ShapeTriMesh.
// Returned Contact normal points from b toward a.
func testTriMeshShapes(a, b Shape) Contact {
	if a.Kind == ShapeTriMesh && b.Kind == ShapeTriMesh {
		if a.TriMesh.geom == nil || b.TriMesh.geom == nil {
			return Contact{}
		}
		var ca, cb triMeshWorldCache
		ca.refit(a)
		cb.refit(b)
		var best Contact
		bestA, bestB := -1, -1
		queryDualBVH(ca.nodes, ca.triOrder, ca.triangles, cb.nodes, cb.triOrder, cb.triangles,
			func(idxA int, triA Triangle, idxB int, triB Triangle) {
				if c := TestTriangleTriangle(triA, triB); c.Hit {
					if !best.Hit || c.Depth > best.Depth ||
						(c.Depth == best.Depth && (idxA < bestA || (idxA == bestA && idxB < bestB))) {
						best = c
						bestA, bestB = idxA, idxB
					}
				}
			})
		return best
	}
	if b.Kind == ShapeTriMesh {
		if b.TriMesh.geom == nil {
			return Contact{}
		}
		f := newBoxFrame(b.TriMesh.Center, normalizedQuat(b.Rot))
		localA := f.localShape(a)
		lb := localA.Bounds()
		var best Contact
		bestIdx := -1
		queryShapeTriMeshLocal(b, lb, func(triIdx int, localTri Triangle) {
			if !aabbOverlap(lb, localTri.Bounds()) {
				return
			}
			if c := TestShapeTriangle(localA, localTri); c.Hit {
				if !best.Hit || c.Depth > best.Depth || (c.Depth == best.Depth && triIdx < bestIdx) {
					best = c
					bestIdx = triIdx
				}
			}
		})
		if !best.Hit {
			return Contact{}
		}
		return f.contactToWorld(best)
	}
	return testTriMeshShapes(b, a).flipped()
}

func raycastTriMeshShape(ray Ray, s Shape, backfaceCulling bool) (RaycastHit, bool) {
	if s.Kind != ShapeTriMesh || s.TriMesh.geom == nil || len(s.TriMesh.geom.nodes) == 0 ||
		!isFiniteVec(s.TriMesh.Center) || !isFiniteQuat(s.Rot) ||
		ray.MaxDist <= 0 || !isFinite32(ray.MaxDist) || !isFiniteVec(ray.Origin) || !isFiniteVec(ray.Dir) {
		return RaycastHit{}, false
	}
	dir := ray.Dir.Norm()
	if dir.LenSq() == 0 {
		return RaycastHit{}, false
	}
	f := newBoxFrame(s.TriMesh.Center, normalizedQuat(s.Rot))
	localOrigin := f.toLocal(ray.Origin)
	localDir := f.inv.RotateVec(dir).Norm()
	g := s.TriMesh.geom
	if _, _, hit := rayIntersectsBoxDist(localOrigin, localDir, ray.MaxDist, g.nodes[0].bounds); !hit {
		return RaycastHit{}, false
	}

	var buf [64]int
	stack := append(buf[:0], 0)
	var best RaycastHit
	bestDist := ray.MaxDist
	bestTriIdx := -1
	found := false

	for len(stack) > 0 {
		node := &g.nodes[stack[len(stack)-1]]
		stack = stack[:len(stack)-1]
		if node.triCount > 0 {
			for i := 0; i < node.triCount; i++ {
				triIdx := g.triOrder[node.firstTri+i]
				tri := g.triangles[triIdx]
				if h, ok := raycastTriangleNormOpt(localOrigin, localDir, bestDist, tri, backfaceCulling); ok {
					if !found || h.Distance < bestDist || (h.Distance == bestDist && triIdx < bestTriIdx) {
						bestDist = h.Distance
						bestTriIdx = triIdx
						h.T = clamp32(h.Distance/ray.MaxDist, 0, 1)
						best = h
						found = true
					}
				}
			}
			continue
		}
		tL, _, hitL := rayIntersectsBoxDist(localOrigin, localDir, bestDist, g.nodes[node.left].bounds)
		tR, _, hitR := rayIntersectsBoxDist(localOrigin, localDir, bestDist, g.nodes[node.right].bounds)
		if hitL && hitR {
			if tL <= tR {
				stack = append(stack, node.right, node.left)
			} else {
				stack = append(stack, node.left, node.right)
			}
		} else if hitL {
			stack = append(stack, node.left)
		} else if hitR {
			stack = append(stack, node.right)
		}
	}
	if !found {
		return RaycastHit{}, false
	}
	best.Point = f.toWorld(best.Point)
	best.Normal = f.dirToWorld(best.Normal).Norm()
	return best, true
}

func sweepShapeVsTriMesh3D(moving Shape, delta Vec3, target Shape) (RaycastHit, bool) {
	if target.Kind != ShapeTriMesh || target.TriMesh.geom == nil {
		return RaycastHit{}, false
	}
	f := newBoxFrame(target.TriMesh.Center, normalizedQuat(target.Rot))
	localMoving := f.localShape(moving)
	localDelta := f.inv.RotateVec(delta)
	b0 := localMoving.Bounds()
	swept := unionBounds(b0, b0.Translated(localDelta))
	var best RaycastHit
	bestTriIdx := -1
	found := false
	queryShapeTriMeshLocal(target, swept, func(triIdx int, localTri Triangle) {
		if !aabbOverlap(swept, localTri.Bounds()) {
			return
		}
		if h, ok := sweepShapeVsTriangle3D(localMoving, localDelta, localTri); ok {
			if !found || h.T < best.T || (h.T == best.T && triIdx < bestTriIdx) {
				best = h
				bestTriIdx = triIdx
				found = true
			}
		}
	})
	if !found {
		return RaycastHit{}, false
	}
	best.Point = f.toWorld(best.Point)
	best.Normal = f.dirToWorld(best.Normal).Norm()
	best.ChildIndex = -1
	best.MaterialIndex = -1
	return best, true
}

// containsLocalPoint reports whether local-space point p lies inside a closed
// triMeshGeom using BVH-accelerated odd-even ray parity along an oblique axis.
func (g *triMeshGeom) containsLocalPoint(p Vec3) bool {
	if g == nil || !g.isClosed || len(g.nodes) == 0 || !isFiniteVec(p) {
		return false
	}
	bMin, bMax := g.localBounds.Min(), g.localBounds.Max()
	if p.X < bMin.X || p.X > bMax.X || p.Y < bMin.Y || p.Y > bMax.Y || p.Z < bMin.Z || p.Z > bMax.Z {
		return false
	}
	// Oblique unit direction unlikely to graze axis-aligned edges/vertices.
	dir := Vec3{X: 0.9173, Y: 0.3127, Z: 0.2469}.Norm()
	maxDist := float32(float64(g.radius*2) + 1)
	var buf [64]int
	stack := append(buf[:0], 0)
	hits := 0
	for len(stack) > 0 {
		node := &g.nodes[stack[len(stack)-1]]
		stack = stack[:len(stack)-1]
		if _, _, ok := rayIntersectsBoxDist(p, dir, maxDist, node.bounds); !ok {
			continue
		}
		if node.triCount > 0 {
			for i := 0; i < node.triCount; i++ {
				tri := g.triangles[g.triOrder[node.firstTri+i]]
				if _, ok := raycastTriangleNormOpt(p, dir, maxDist, tri, false); ok {
					hits++
				}
			}
			continue
		}
		stack = append(stack, node.right, node.left)
	}
	return hits%2 == 1
}

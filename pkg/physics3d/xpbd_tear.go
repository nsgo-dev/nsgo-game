package physics3d

import "slices"

// TearableMesh tracks triangle mesh topology bound to a SoftWorld so torn edges and
// broken DistanceConstraints split vertices cleanly and keep render triangles,
// ContactTriangles, DistanceConstraints, and BendingConstraints consistent without
// dangling or out-of-range indices.
//
// Note: vertex duplication updates TearableMesh, DistanceConstraint, BendingConstraint,
// and SoftWorld.ContactTriangles; it does not rewrite VolumeConstraint, PressureConstraint,
// ShapeMatchingConstraint, or RigidAttachment particle indices.
type TearableMesh struct {
	Particles       []int
	Triangles       [][3]int
	SyncContactTris bool

	// synced fingerprints the state TearBrokenConstraints last left the mesh in, so later calls with no new breaks return without scanning bendings and triangles.
	synced tearSyncState
}

// tearSyncState records the SoftWorld, its DistanceConstraint and broken counts, and the mesh's triangle and particle counts after a TearBrokenConstraints pass. Breaking a constraint, replacing Distances, or editing the mesh changes one of them.
type tearSyncState struct {
	world                       *SoftWorld
	distances, broken           int
	triangles, particles, bends int
}

func (sw *SoftWorld) brokenDistanceCount() int {
	n := 0
	for i := range sw.Distances {
		if sw.Distances[i].Broken {
			n++
		}
	}
	return n
}

func (sw *SoftWorld) tearSyncStateOf(mesh *TearableMesh, broken int) tearSyncState {
	return tearSyncState{
		world:     sw,
		distances: len(sw.Distances),
		broken:    broken,
		triangles: len(mesh.Triangles),
		particles: len(mesh.Particles),
		bends:     len(sw.Bendings),
	}
}

// NewTearableCloth wraps a ClothGrid into a TearableMesh initialized with the grid's
// triangles. When syncContactTris is true, tearing updates SoftWorld.ContactTriangles
// alongside TearableMesh.Triangles.
func NewTearableCloth(grid ClothGrid, syncContactTris bool) *TearableMesh {
	return &TearableMesh{
		Particles:       slices.Clone(grid.Particles),
		Triangles:       grid.Triangles(),
		SyncContactTris: syncContactTris,
	}
}

// AddTearableCloth builds a cloth grid using AddCloth and returns both the ClothGrid and
// a TearableMesh ready for TearEdge and TearBrokenConstraints.
func (sw *SoftWorld) AddTearableCloth(cfg ClothConfig) (ClothGrid, *TearableMesh) {
	grid := sw.AddCloth(cfg)
	return grid, NewTearableCloth(grid, cfg.MeshSelfContact)
}

// TearEdge breaks any DistanceConstraint between particles a and b, removes any
// BendingConstraint across edge (a, b), removes triangles spanning the torn edge from
// mesh (and ContactTriangles when SyncContactTris is enabled), duplicates pinch vertices
// whose remaining incident triangles split into disconnected fans, and breaks any
// orphaned structural or cross-shear constraints that would bridge across the cut.
// It returns any newly created duplicate particle indices and whether a tear occurred.
func (sw *SoftWorld) TearEdge(mesh *TearableMesh, a, b int) ([]int, bool) {
	if sw == nil || !sw.validParticle(a) || !sw.validParticle(b) || a == b {
		return nil, false
	}
	ek := [2]int{min(a, b), max(a, b)}
	torn := false
	for i := range sw.Distances {
		c := &sw.Distances[i]
		if !c.Broken && [2]int{min(c.A, c.B), max(c.A, c.B)} == ek {
			c.Broken = true
			c.lambda = 0
			torn = true
		}
	}
	brokenEdges := map[[2]int]struct{}{ek: {}}
	if sw.removeBendingsForEdges(brokenEdges) > 0 {
		torn = true
	}
	if mesh == nil {
		return nil, torn
	}
	splits, meshEdgesTorn := sw.applyMeshTears(mesh, brokenEdges)
	return splits, torn || meshEdgesTorn > 0
}

// TearBrokenConstraints synchronizes mesh (and SoftWorld.ContactTriangles / Bendings /
// bridging DistanceConstraints) with every DistanceConstraint marked Broken in sw,
// removing triangles spanning broken edges and cleanly duplicating vertices whose
// remaining triangle fans disconnect.
// It returns newly created duplicate particle indices and the number of newly torn edges
// processed on this call. A call that finds no constraint broken, and no change to
// Distances, Bendings, or mesh, since the previous call for mesh returns after one pass
// over Distances.
func (sw *SoftWorld) TearBrokenConstraints(mesh *TearableMesh) ([]int, int) {
	if sw == nil || len(sw.Distances) == 0 {
		return nil, 0
	}
	if mesh != nil {
		if mesh.synced == sw.tearSyncStateOf(mesh, sw.brokenDistanceCount()) {
			return nil, 0
		}
		defer func() { mesh.synced = sw.tearSyncStateOf(mesh, sw.brokenDistanceCount()) }()
	}
	brokenEdges := make(map[[2]int]struct{})
	for i := range sw.Distances {
		c := &sw.Distances[i]
		if !c.Broken || !sw.validParticle(c.A) || !sw.validParticle(c.B) || c.A == c.B {
			continue
		}
		brokenEdges[[2]int{min(c.A, c.B), max(c.A, c.B)}] = struct{}{}
	}
	if len(brokenEdges) == 0 {
		return nil, 0
	}
	bendRemovedEdges := sw.removeBendingsForEdges(brokenEdges)
	if mesh == nil {
		return nil, bendRemovedEdges
	}
	splits, meshTornEdges := sw.applyMeshTears(mesh, brokenEdges)
	return splits, max(bendRemovedEdges, meshTornEdges)
}

// removeBendingsForEdges filters sw.Bendings in a single deterministic pass, returning
// the number of distinct broken edges whose bending constraints were removed.
func (sw *SoftWorld) removeBendingsForEdges(brokenEdges map[[2]int]struct{}) int {
	if len(sw.Bendings) == 0 || len(brokenEdges) == 0 {
		return 0
	}
	kept := sw.Bendings[:0]
	var removedEdges map[[2]int]struct{}
	for _, b := range sw.Bendings {
		ek := [2]int{min(b.A, b.B), max(b.A, b.B)}
		if _, broken := brokenEdges[ek]; broken {
			if removedEdges == nil {
				removedEdges = make(map[[2]int]struct{})
			}
			removedEdges[ek] = struct{}{}
			continue
		}
		kept = append(kept, b)
	}
	if len(removedEdges) > 0 {
		sw.Bendings = kept
	}
	return len(removedEdges)
}

func (sw *SoftWorld) applyMeshTears(mesh *TearableMesh, brokenEdges map[[2]int]struct{}) ([]int, int) {
	if mesh == nil || len(mesh.Triangles) == 0 {
		return nil, 0
	}
	removedTris := make(map[[3]int]struct{})
	tornEdgesHit := make(map[[2]int]struct{})
	affectedVerts := make(map[int]struct{})
	var affectedList []int
	markAffected := func(v int) {
		if _, ok := affectedVerts[v]; !ok {
			affectedVerts[v] = struct{}{}
			affectedList = append(affectedList, v)
		}
	}

	// 1. Remove any triangle containing a broken edge.
	keptTris := mesh.Triangles[:0]
	removedAny := false
	for _, t := range mesh.Triangles {
		a, b, c := t[0], t[1], t[2]
		if !sw.validParticle(a) || !sw.validParticle(b) || !sw.validParticle(c) || a == b || a == c || b == c {
			removedAny = true
			continue
		}
		e0 := [2]int{min(a, b), max(a, b)}
		e1 := [2]int{min(b, c), max(b, c)}
		e2 := [2]int{min(c, a), max(c, a)}
		_, b0 := brokenEdges[e0]
		_, b1 := brokenEdges[e1]
		_, b2 := brokenEdges[e2]
		if b0 || b1 || b2 {
			if b0 {
				tornEdgesHit[e0] = struct{}{}
			}
			if b1 {
				tornEdgesHit[e1] = struct{}{}
			}
			if b2 {
				tornEdgesHit[e2] = struct{}{}
			}
			removedTris[canonicalTriKey(a, b, c)] = struct{}{}
			markAffected(a)
			markAffected(b)
			markAffected(c)
			removedAny = true
			continue
		}
		keptTris = append(keptTris, t)
	}
	mesh.Triangles = keptTris

	if !removedAny {
		return nil, 0
	}

	// 2. Remove matching deleted triangles from ContactTriangles.
	if mesh.SyncContactTris && len(sw.ContactTriangles) > 0 && len(removedTris) > 0 {
		keptCT := sw.ContactTriangles[:0]
		for _, ct := range sw.ContactTriangles {
			if _, del := removedTris[canonicalTriKey(ct[0], ct[1], ct[2])]; del {
				continue
			}
			keptCT = append(keptCT, ct)
		}
		sw.ContactTriangles = keptCT
	}

	// 3. Remove any BendingConstraint whose incident triangle was deleted.
	if len(sw.Bendings) > 0 && len(removedTris) > 0 {
		keptB := sw.Bendings[:0]
		for _, b := range sw.Bendings {
			t1 := canonicalTriKey(b.A, b.B, b.C)
			t2 := canonicalTriKey(b.B, b.A, b.D)
			if _, d1 := removedTris[t1]; d1 {
				continue
			}
			if _, d2 := removedTris[t2]; d2 {
				continue
			}
			keptB = append(keptB, b)
		}
		sw.Bendings = keptB
	}

	// 4. Split any affected vertex whose remaining incident triangles split into >= 2
	// disconnected fans across unbroken edges. Process in deterministic ascending order.
	slices.Sort(affectedList)
	var splitParticles []int
	for _, v := range affectedList {
		if !sw.validParticle(v) {
			continue
		}
		newParts := sw.splitPinchVertex(mesh, v, brokenEdges)
		splitParticles = append(splitParticles, newParts...)
	}

	// 5. Prune any orphaned structural or off-diagonal shear DistanceConstraint whose
	// endpoints both belong to this mesh when it is neither a live triangle edge nor a
	// shear diagonal across two live triangles sharing an edge.
	sw.pruneBridgingConstraints(mesh)

	// 6. Prune any BendingConstraint whose triangles no longer exist in mesh after splits.
	if len(splitParticles) > 0 && len(sw.Bendings) > 0 {
		liveTris := make(map[[3]int]struct{}, len(mesh.Triangles))
		for _, t := range mesh.Triangles {
			liveTris[canonicalTriKey(t[0], t[1], t[2])] = struct{}{}
		}
		meshVerts := make(map[int]struct{}, len(mesh.Particles))
		for _, p := range mesh.Particles {
			meshVerts[p] = struct{}{}
		}
		keptB := sw.Bendings[:0]
		for _, b := range sw.Bendings {
			if !sw.validParticle(b.A) || !sw.validParticle(b.B) || !sw.validParticle(b.C) || !sw.validParticle(b.D) {
				continue
			}
			if _, inMesh := meshVerts[b.A]; inMesh {
				t1 := canonicalTriKey(b.A, b.B, b.C)
				t2 := canonicalTriKey(b.B, b.A, b.D)
				if _, ok1 := liveTris[t1]; !ok1 {
					continue
				}
				if _, ok2 := liveTris[t2]; !ok2 {
					continue
				}
			}
			keptB = append(keptB, b)
		}
		sw.Bendings = keptB
	}

	return splitParticles, len(tornEdgesHit)
}

func (sw *SoftWorld) pruneBridgingConstraints(mesh *TearableMesh) {
	if len(sw.Distances) == 0 || len(mesh.Particles) == 0 {
		return
	}
	meshVerts := make(map[int]struct{}, len(mesh.Particles))
	for _, p := range mesh.Particles {
		meshVerts[p] = struct{}{}
	}
	liveEdges := make(map[[2]int]struct{}, len(mesh.Triangles)*2)
	edgeOpp := make(map[[2]int][]int, len(mesh.Triangles)*2)
	for _, t := range mesh.Triangles {
		a, b, c := t[0], t[1], t[2]
		for _, te := range [3][3]int{{a, b, c}, {b, c, a}, {c, a, b}} {
			ek := [2]int{min(te[0], te[1]), max(te[0], te[1])}
			liveEdges[ek] = struct{}{}
			edgeOpp[ek] = append(edgeOpp[ek], te[2])
		}
	}
	liveQuadDiags := make(map[[2]int]struct{}, len(mesh.Triangles))
	for _, opps := range edgeOpp {
		if len(opps) < 2 {
			continue
		}
		for i := 0; i < len(opps); i++ {
			for j := i + 1; j < len(opps); j++ {
				if opps[i] != opps[j] {
					liveQuadDiags[[2]int{min(opps[i], opps[j]), max(opps[i], opps[j])}] = struct{}{}
				}
			}
		}
	}
	for di := range sw.Distances {
		c := &sw.Distances[di]
		if c.Broken {
			continue
		}
		_, inA := meshVerts[c.A]
		_, inB := meshVerts[c.B]
		if !inA || !inB {
			continue
		}
		ek := [2]int{min(c.A, c.B), max(c.A, c.B)}
		if _, isEdge := liveEdges[ek]; isEdge {
			continue
		}
		if _, isDiag := liveQuadDiags[ek]; isDiag {
			continue
		}
		c.Broken = true
		c.lambda = 0
	}
}

func (sw *SoftWorld) splitPinchVertex(mesh *TearableMesh, v int, brokenEdges map[[2]int]struct{}) []int {
	// Gather indices in mesh.Triangles incident to v.
	var inc []int
	for ti, t := range mesh.Triangles {
		if t[0] == v || t[1] == v || t[2] == v {
			inc = append(inc, ti)
		}
	}
	if len(inc) < 2 {
		return nil
	}

	// Two incident triangles share an unbroken edge incident to v iff they share a second
	// vertex w != v and edge (v, w) is not broken.
	visited := make([]bool, len(inc))
	var components [][]int
	queue := make([]int, 0, len(inc))

	otherVerts := func(ti int) (int, int) {
		t := mesh.Triangles[ti]
		if t[0] == v {
			return t[1], t[2]
		}
		if t[1] == v {
			return t[0], t[2]
		}
		return t[0], t[1]
	}
	sharesIntactEdge := func(tiA, tiB int) bool {
		a1, a2 := otherVerts(tiA)
		b1, b2 := otherVerts(tiB)
		check := func(w int) bool {
			_, broken := brokenEdges[[2]int{min(v, w), max(v, w)}]
			return !broken
		}
		if (a1 == b1 || a1 == b2) && check(a1) {
			return true
		}
		if (a2 == b1 || a2 == b2) && check(a2) {
			return true
		}
		return false
	}

	for start := range inc {
		if visited[start] {
			continue
		}
		visited[start] = true
		queue = append(queue[:0], start)
		var comp []int
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			comp = append(comp, inc[cur])
			for nxt := range inc {
				if !visited[nxt] && sharesIntactEdge(inc[cur], inc[nxt]) {
					visited[nxt] = true
					queue = append(queue, nxt)
				}
			}
		}
		components = append(components, comp)
	}
	if len(components) < 2 {
		return nil
	}

	// Conservation of mass across split copies: divide v's mass equally among components.
	orig := sw.Particles[v]
	kSplit := len(components)
	if !orig.IsPinned() && orig.InvMass > 0 {
		sw.Particles[v].InvMass = orig.InvMass * float32(kSplit)
	}

	// Collect vertex sets of each component for constraint rewiring.
	compVerts := make([]map[int]struct{}, kSplit)
	for ci, comp := range components {
		set := make(map[int]struct{}, len(comp)*2)
		for _, ti := range comp {
			t := mesh.Triangles[ti]
			for _, u := range t {
				if u != v {
					set[u] = struct{}{}
				}
			}
		}
		compVerts[ci] = set
	}

	// Keep component 0 on v; create a duplicate particle for each component 1..kSplit-1.
	newVerts := make([]int, kSplit)
	newVerts[0] = v
	created := make([]int, 0, kSplit-1)
	for ci := 1; ci < kSplit; ci++ {
		dup := sw.Particles[v]
		dup.force = vec3d{}
		vNew := len(sw.Particles)
		sw.Particles = append(sw.Particles, dup)
		mesh.Particles = append(mesh.Particles, vNew)
		newVerts[ci] = vNew
		created = append(created, vNew)

		// Rewrite triangles in component ci (and matching entries in ContactTriangles).
		rewritten := make(map[[3]int][3]int, len(components[ci]))
		for _, ti := range components[ci] {
			oldTri := mesh.Triangles[ti]
			newTri := oldTri
			for slot := range 3 {
				if newTri[slot] == v {
					newTri[slot] = vNew
				}
			}
			mesh.Triangles[ti] = newTri
			rewritten[canonicalTriKey(oldTri[0], oldTri[1], oldTri[2])] = newTri
		}
		if mesh.SyncContactTris && len(sw.ContactTriangles) > 0 {
			for idx, ct := range sw.ContactTriangles {
				if nt, ok := rewritten[canonicalTriKey(ct[0], ct[1], ct[2])]; ok {
					sw.ContactTriangles[idx] = nt
				}
			}
		}
	}

	// Rewire intact DistanceConstraints incident to v to the component owning their other endpoint.
	for di := range sw.Distances {
		c := &sw.Distances[di]
		if c.Broken || (c.A != v && c.B != v) {
			continue
		}
		other := c.B
		isA := true
		if c.B == v {
			other = c.A
			isA = false
		}
		owner := -1
		multi := false
		for ci := range kSplit {
			if _, ok := compVerts[ci][other]; ok {
				if owner < 0 {
					owner = ci
				} else {
					multi = true
				}
			}
		}
		if multi {
			c.Broken = true
			c.lambda = 0
		} else if owner > 0 {
			if isA {
				c.A = newVerts[owner]
			} else {
				c.B = newVerts[owner]
			}
		}
	}

	// Rewire BendingConstraints referencing v when all of their non-v vertices belong to one new component.
	for bi := range sw.Bendings {
		b := &sw.Bendings[bi]
		if b.A != v && b.B != v && b.C != v && b.D != v {
			continue
		}
		owner := -1
		ambiguous := false
		for _, u := range [4]int{b.A, b.B, b.C, b.D} {
			if u == v {
				continue
			}
			found := -1
			for ci := range kSplit {
				if _, ok := compVerts[ci][u]; ok {
					if found < 0 {
						found = ci
					} else {
						ambiguous = true
					}
				}
			}
			if found < 0 {
				continue
			}
			if owner < 0 {
				owner = found
			} else if owner != found {
				ambiguous = true
			}
		}
		if !ambiguous && owner > 0 {
			vn := newVerts[owner]
			if b.A == v {
				b.A = vn
			}
			if b.B == v {
				b.B = vn
			}
			if b.C == v {
				b.C = vn
			}
			if b.D == v {
				b.D = vn
			}
		}
	}

	return created
}

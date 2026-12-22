package physics3d

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// PressureConstraint enforces global enclosed volume conservation and internal gas pressure
// on a closed triangle mesh: C(x) = V(x) - Pressure * RestVolume, where V(x) is the signed
// volume of Triangles.
type PressureConstraint struct {
	Triangles  [][3]int
	RestVolume float32
	Pressure   float32 // target volume multiplier (1.0 preserves RestVolume; <= 0 defaults to 1.0)
	Compliance float32

	lambda float64
}

// ShapeMatchingConstraint pulls a cluster of particles toward its polar-decomposed rigid
// rest configuration g_i = c + R * (q_i - c_0), producing stable rubber or jelly elasticity
// that recovers cleanly even from inverted or collapsed states.
type ShapeMatchingConstraint struct {
	Particles   []int
	RestOffsets []Vec3    // rest offsets relative to rest center of mass
	RestMasses  []float32 // per-particle positive weights used for COM and covariance A
	Stiffness   float32   // per-step blend stiffness in (0, 1]; <= 0 defaults to 1.0 when Compliance == 0
	Compliance  float32   // optional XPBD compliance (>= 0)

	rot     quatd
	lambdas []vec3d
}

// TetMeshOptions configures a volumetric tetrahedral soft body built by SoftWorld.AddTetMesh.
type TetMeshOptions struct {
	TotalMass        float32 // <= 0 defaults to 1.0
	ParticleRadius   float32 // <= 0 defaults to 0.04
	EdgeCompliance   float32 // distance-constraint compliance on unique tet edges (>= 0)
	VolumeCompliance float32 // tetrahedral signed-volume compliance (>= 0)
	BreakStretch     float32 // optional relative stretch threshold on edges (<= 0 unbreakable)
	MaxForce         float32 // optional XPBD tension force threshold on edges (<= 0 disabled)
	SurfaceContact   bool    // register boundary surface triangles in SoftWorld.ContactTriangles
	Friction         float32 // <= 0 defaults to 0.4
	Restitution      float32 // clamped to [0, 1]
	Layer            LayerMask
	Mask             LayerMask
}

// TetMesh holds the particles, positively-oriented tetrahedra, and outward-facing boundary
// surface triangles created by SoftWorld.AddTetMesh.
type TetMesh struct {
	Particles        []int
	Tetrahedra       [][4]int
	SurfaceTriangles [][3]int
}

// PressureMeshOptions configures an inflatable closed-surface soft body built by SoftWorld.AddPressureMesh.
type PressureMeshOptions struct {
	TotalMass          float32 // <= 0 defaults to 1.0
	ParticleRadius     float32 // <= 0 defaults to 0.04
	Pressure           float32 // target volume multiplier (<= 0 defaults to 1.0)
	PressureCompliance float32 // global volume/pressure XPBD compliance (>= 0)
	StretchCompliance  float32 // unique edge distance-constraint compliance (>= 0)
	BendCompliance     float32 // dihedral bending compliance across shared edges (<= 0 defaults to 0.01 unless DisableBending)
	DisableBending     bool
	BreakStretch       float32 // optional relative stretch threshold on edges (<= 0 unbreakable)
	MaxForce           float32 // optional XPBD tension force threshold on edges (<= 0 disabled)
	SurfaceContact     bool    // register surface triangles in SoftWorld.ContactTriangles
	Friction           float32 // <= 0 defaults to 0.4
	Restitution        float32 // clamped to [0, 1]
	Layer              LayerMask
	Mask               LayerMask
}

// PressureMesh holds the particle indices, outward-oriented triangle topology, and
// PressureConstraint index created by SoftWorld.AddPressureMesh.
type PressureMesh struct {
	Particles       []int
	Triangles       [][3]int
	ConstraintIndex int
}

// ShapeMatchingOptions configures a polar shape-matching constraint added via SoftWorld.AddShapeMatching.
type ShapeMatchingOptions struct {
	Stiffness  float32 // per-step blend stiffness in (0, 1]; <= 0 defaults to 1.0 when Compliance == 0
	Compliance float32 // optional XPBD compliance (>= 0)
}

// AddPressure adds a global closed-mesh PressureConstraint to sw. If restVolume <= 0,
// the current signed volume of triangles is computed from sw.Particles, flipping triangle
// winding automatically when the mesh is inward-wound (negative signed volume).
func (sw *SoftWorld) AddPressure(triangles [][3]int, restVolume, pressure, compliance float32) int {
	tris := make([][3]int, len(triangles))
	copy(tris, triangles)
	if restVolume <= 0 {
		v := sw.meshSignedVolume(tris)
		if v < 0 {
			for i := range tris {
				tris[i][1], tris[i][2] = tris[i][2], tris[i][1]
			}
			restVolume = float32(-v)
		} else if v > 0 {
			restVolume = float32(v)
		}
	}
	if pressure <= 0 || !isFinite32(pressure) {
		pressure = 1
	}
	if compliance < 0 || !isFinite32(compliance) {
		compliance = 0
	}
	idx := len(sw.Pressures)
	sw.Pressures = append(sw.Pressures, PressureConstraint{
		Triangles:  tris,
		RestVolume: restVolume,
		Pressure:   pressure,
		Compliance: compliance,
	})
	return idx
}

// AddTetMesh constructs a volumetric tetrahedral soft body from arbitrary vertex positions
// and 4-vertex tetrahedron indices, creating particles, unique edge distance constraints,
// positively-oriented tetrahedral volume constraints, and outward boundary surface triangles.
func (sw *SoftWorld) AddTetMesh(positions []math3d.Vec3, tets [][4]int, opts TetMeshOptions) (TetMesh, error) {
	if sw == nil {
		return TetMesh{}, errors.New("physics3d: AddTetMesh requires a non-nil SoftWorld")
	}
	if len(positions) < 4 {
		return TetMesh{}, errors.New("physics3d: AddTetMesh requires at least 4 positions")
	}
	if len(tets) == 0 {
		return TetMesh{}, errors.New("physics3d: AddTetMesh requires at least 1 tetrahedron")
	}
	for i, p := range positions {
		if !isFinite32(p.X) || !isFinite32(p.Y) || !isFinite32(p.Z) {
			return TetMesh{}, fmt.Errorf("physics3d: AddTetMesh position %d is not finite", i)
		}
	}
	if !isFinite32(opts.TotalMass) || !isFinite32(opts.ParticleRadius) ||
		!isFinite32(opts.EdgeCompliance) || !isFinite32(opts.VolumeCompliance) ||
		!isFinite32(opts.BreakStretch) || !isFinite32(opts.MaxForce) ||
		!isFinite32(opts.Friction) || !isFinite32(opts.Restitution) {
		return TetMesh{}, errors.New("physics3d: AddTetMesh options contain non-finite float")
	}

	nVerts := len(positions)
	orientedTets := make([][4]int, len(tets))
	vertVol := make([]float64, nVerts)
	var totalVol float64

	for ti, tet := range tets {
		a, b, c, d := tet[0], tet[1], tet[2], tet[3]
		if a < 0 || a >= nVerts || b < 0 || b >= nVerts || c < 0 || c >= nVerts || d < 0 || d >= nVerts {
			return TetMesh{}, fmt.Errorf("physics3d: AddTetMesh tet %d index out of range [0, %d): %v", ti, nVerts, tet)
		}
		if a == b || a == c || a == d || b == c || b == d || c == d {
			return TetMesh{}, fmt.Errorf("physics3d: AddTetMesh tet %d has duplicate vertex indices: %v", ti, tet)
		}
		pa := vec3d{float64(positions[a].X), float64(positions[a].Y), float64(positions[a].Z)}
		pb := vec3d{float64(positions[b].X), float64(positions[b].Y), float64(positions[b].Z)}
		pc := vec3d{float64(positions[c].X), float64(positions[c].Y), float64(positions[c].Z)}
		pd := vec3d{float64(positions[d].X), float64(positions[d].Y), float64(positions[d].Z)}
		vol := tetVolume3D(pa, pb, pc, pd)
		if math.IsNaN(vol) || math.IsInf(vol, 0) || math.Abs(vol) <= 1e-12 {
			return TetMesh{}, fmt.Errorf("physics3d: AddTetMesh tet %d is degenerate (volume=%g)", ti, vol)
		}
		if vol < 0 {
			c, d = d, c
			vol = -vol
		}
		orientedTets[ti] = [4]int{a, b, c, d}
		share := float64(vol * 0.25)
		vertVol[a] += share
		vertVol[b] += share
		vertVol[c] += share
		vertVol[d] += share
		totalVol += vol
	}

	totalMass := opts.TotalMass
	if totalMass <= 0 {
		totalMass = 1
	}
	radius := opts.ParticleRadius
	if radius <= 0 {
		radius = 0.04
	}
	friction := opts.Friction
	if friction <= 0 {
		friction = 0.4
	}
	edgeComp := max(float32(0), opts.EdgeCompliance)
	volComp := max(float32(0), opts.VolumeCompliance)

	particles := make([]int, nVerts)
	uniformMass := float64(totalMass) / float64(nVerts)
	for i, p := range positions {
		m := uniformMass
		if totalVol > 0 && vertVol[i] > 0 {
			m = float64(totalMass) * (vertVol[i] / totalVol)
		}
		invM := float32(1.0 / m)
		if !isFinite32(invM) || invM <= 0 {
			invM = float32(1.0 / uniformMass)
		}
		particles[i] = sw.AddParticle(Particle{
			Pos:         Vec3{X: p.X, Y: p.Y, Z: p.Z},
			InvMass:     invM,
			Radius:      radius,
			Friction:    friction,
			Restitution: opts.Restitution,
			Layer:       opts.Layer,
			Mask:        opts.Mask,
		})
	}

	// Collect unique undirected edges in deterministic traversal order.
	seenEdge := make(map[[2]int]struct{}, len(orientedTets)*3)
	edgePairs := [6][2]int{{0, 1}, {0, 2}, {0, 3}, {1, 2}, {1, 3}, {2, 3}}
	worldTets := make([][4]int, len(orientedTets))

	// Track faces to extract outward boundary triangles (faces shared by 1 tet).
	type faceEntry struct {
		tri   [3]int
		count int
	}
	faceMap := make(map[[3]int]int, len(orientedTets)*2)
	faceList := make([]faceEntry, 0, len(orientedTets)*2)

	for ti, t := range orientedTets {
		wa, wb, wc, wd := particles[t[0]], particles[t[1]], particles[t[2]], particles[t[3]]
		worldTets[ti] = [4]int{wa, wb, wc, wd}
		for _, ep := range edgePairs {
			u, v := worldTets[ti][ep[0]], worldTets[ti][ep[1]]
			key := [2]int{min(u, v), max(u, v)}
			if _, ok := seenEdge[key]; !ok {
				seenEdge[key] = struct{}{}
				ci := sw.AddDistance(u, v, -1, edgeComp)
				sw.Distances[ci].BreakStretch = opts.BreakStretch
				sw.Distances[ci].MaxForce = opts.MaxForce
			}
		}
		sw.AddVolume(wa, wb, wc, wd, volComp)

		// Four outward-facing CCW faces for positively-oriented tet (wa, wb, wc, wd).
		faces := [4][3]int{
			{wa, wc, wb},
			{wa, wb, wd},
			{wa, wd, wc},
			{wb, wc, wd},
		}
		for _, f := range faces {
			key := canonicalTriKey(f[0], f[1], f[2])
			if idx, ok := faceMap[key]; ok {
				faceList[idx].count++
			} else {
				faceMap[key] = len(faceList)
				faceList = append(faceList, faceEntry{tri: f, count: 1})
			}
		}
	}

	surfaceTris := make([][3]int, 0, len(faceList))
	for _, fe := range faceList {
		if fe.count == 1 {
			surfaceTris = append(surfaceTris, fe.tri)
		}
	}
	if opts.SurfaceContact && len(surfaceTris) > 0 {
		sw.ContactTriangles = append(sw.ContactTriangles, surfaceTris...)
	}

	return TetMesh{
		Particles:        particles,
		Tetrahedra:       worldTets,
		SurfaceTriangles: surfaceTris,
	}, nil
}

// AddPressureMesh constructs an inflatable closed-surface soft body from vertex positions
// and closed triangle mesh indices, creating particles, unique edge distance constraints,
// optional dihedral bending constraints, and a global PressureConstraint.
// Returns an error if the mesh is open (any undirected edge has an odd incident triangle count),
// has degenerate zero volume, or contains invalid/non-finite data.
func (sw *SoftWorld) AddPressureMesh(positions []math3d.Vec3, tris [][3]int, opts PressureMeshOptions) (PressureMesh, error) {
	if sw == nil {
		return PressureMesh{}, errors.New("physics3d: AddPressureMesh requires a non-nil SoftWorld")
	}
	if len(positions) < 4 {
		return PressureMesh{}, errors.New("physics3d: AddPressureMesh requires at least 4 positions")
	}
	if len(tris) < 4 {
		return PressureMesh{}, errors.New("physics3d: AddPressureMesh requires at least 4 triangles")
	}
	for i, p := range positions {
		if !isFinite32(p.X) || !isFinite32(p.Y) || !isFinite32(p.Z) {
			return PressureMesh{}, fmt.Errorf("physics3d: AddPressureMesh position %d is not finite", i)
		}
	}
	if !isFinite32(opts.TotalMass) || !isFinite32(opts.ParticleRadius) ||
		!isFinite32(opts.Pressure) || !isFinite32(opts.PressureCompliance) ||
		!isFinite32(opts.StretchCompliance) || !isFinite32(opts.BendCompliance) ||
		!isFinite32(opts.BreakStretch) || !isFinite32(opts.MaxForce) ||
		!isFinite32(opts.Friction) || !isFinite32(opts.Restitution) {
		return PressureMesh{}, errors.New("physics3d: AddPressureMesh options contain non-finite float")
	}

	nVerts := len(positions)
	origin := vec3d{float64(positions[0].X), float64(positions[0].Y), float64(positions[0].Z)}
	vertArea := make([]float64, nVerts)
	var totalArea float64
	var signedVol6 float64
	edgeOrder := make([][2]int, 0, len(tris)*2)
	edgeCount := make(map[[2]int]int, len(tris)*2)

	for ti, tri := range tris {
		a, b, c := tri[0], tri[1], tri[2]
		if a < 0 || a >= nVerts || b < 0 || b >= nVerts || c < 0 || c >= nVerts {
			return PressureMesh{}, fmt.Errorf("physics3d: AddPressureMesh triangle %d index out of range [0, %d): %v", ti, nVerts, tri)
		}
		if a == b || a == c || b == c {
			return PressureMesh{}, fmt.Errorf("physics3d: AddPressureMesh triangle %d has duplicate vertex indices: %v", ti, tri)
		}
		for _, e := range [3][2]int{{a, b}, {b, c}, {c, a}} {
			key := [2]int{min(e[0], e[1]), max(e[0], e[1])}
			if edgeCount[key] == 0 {
				edgeOrder = append(edgeOrder, key)
			}
			edgeCount[key]++
		}
		pa := vec3d{float64(positions[a].X), float64(positions[a].Y), float64(positions[a].Z)}.sub(origin)
		pb := vec3d{float64(positions[b].X), float64(positions[b].Y), float64(positions[b].Z)}.sub(origin)
		pc := vec3d{float64(positions[c].X), float64(positions[c].Y), float64(positions[c].Z)}.sub(origin)
		signedVol6 += pa.cross(pb).dot(pc)
		area := float64(pb.sub(pa).cross(pc.sub(pa)).len() * 0.5)
		if area > 0 && !math.IsNaN(area) && !math.IsInf(area, 0) {
			share := float64(area / 3.0)
			vertArea[a] += share
			vertArea[b] += share
			vertArea[c] += share
			totalArea += area
		}
	}

	for _, ek := range edgeOrder {
		if edgeCount[ek]%2 != 0 {
			return PressureMesh{}, fmt.Errorf("physics3d: AddPressureMesh requires a closed surface (boundary edge %v has %d incident triangles)", ek, edgeCount[ek])
		}
	}

	signedVol := signedVol6 / 6.0
	if math.IsNaN(signedVol) || math.IsInf(signedVol, 0) || math.Abs(signedVol) <= 1e-12 {
		return PressureMesh{}, fmt.Errorf("physics3d: AddPressureMesh has degenerate volume (%g)", signedVol)
	}
	flipWinding := signedVol < 0
	if flipWinding {
		signedVol = -signedVol
	}

	totalMass := opts.TotalMass
	if totalMass <= 0 {
		totalMass = 1
	}
	radius := opts.ParticleRadius
	if radius <= 0 {
		radius = 0.04
	}
	friction := opts.Friction
	if friction <= 0 {
		friction = 0.4
	}
	pressure := opts.Pressure
	if pressure <= 0 {
		pressure = 1
	}
	pressComp := max(float32(0), opts.PressureCompliance)
	stretchComp := max(float32(0), opts.StretchCompliance)
	bendComp := opts.BendCompliance
	if bendComp <= 0 {
		bendComp = 0.01
	}

	particles := make([]int, nVerts)
	uniformMass := float64(totalMass) / float64(nVerts)
	for i, p := range positions {
		m := uniformMass
		if totalArea > 0 && vertArea[i] > 0 {
			m = float64(totalMass) * (vertArea[i] / totalArea)
		}
		invM := float32(1.0 / m)
		if !isFinite32(invM) || invM <= 0 {
			invM = float32(1.0 / uniformMass)
		}
		particles[i] = sw.AddParticle(Particle{
			Pos:         Vec3{X: p.X, Y: p.Y, Z: p.Z},
			InvMass:     invM,
			Radius:      radius,
			Friction:    friction,
			Restitution: opts.Restitution,
			Layer:       opts.Layer,
			Mask:        opts.Mask,
		})
	}

	worldTris := make([][3]int, len(tris))
	type edgeAdj struct {
		oppA   int
		hasOpp bool
	}
	edges := make(map[[2]int]edgeAdj, len(tris)*2)
	seenEdge := make(map[[2]int]struct{}, len(tris)*2)

	for ti, tri := range tris {
		a, b, c := particles[tri[0]], particles[tri[1]], particles[tri[2]]
		if flipWinding {
			b, c = c, b
		}
		worldTris[ti] = [3]int{a, b, c}

		triEdges := [3][3]int{
			{a, b, c},
			{b, c, a},
			{c, a, b},
		}
		for _, te := range triEdges {
			u, v, opp := te[0], te[1], te[2]
			key := [2]int{min(u, v), max(u, v)}
			if _, ok := seenEdge[key]; !ok {
				seenEdge[key] = struct{}{}
				ci := sw.AddDistance(u, v, -1, stretchComp)
				sw.Distances[ci].BreakStretch = opts.BreakStretch
				sw.Distances[ci].MaxForce = opts.MaxForce
			}
			if !opts.DisableBending {
				if adj, ok := edges[key]; !ok {
					edges[key] = edgeAdj{oppA: opp, hasOpp: true}
				} else if adj.hasOpp && adj.oppA != opp {
					sw.AddBending(u, v, opp, adj.oppA, bendComp)
					edges[key] = edgeAdj{hasOpp: false}
				}
			}
		}
	}

	cIdx := sw.AddPressure(worldTris, float32(signedVol), pressure, pressComp)
	if opts.SurfaceContact {
		sw.ContactTriangles = append(sw.ContactTriangles, worldTris...)
	}

	return PressureMesh{
		Particles:       particles,
		Triangles:       worldTris,
		ConstraintIndex: cIdx,
	}, nil
}

// AddShapeMatching registers a polar-decomposed rest-shape matching constraint over particles,
// capturing their current positions in sw.Particles as the rest shape.
func (sw *SoftWorld) AddShapeMatching(particles []int, opts ShapeMatchingOptions) (int, error) {
	if sw == nil {
		return -1, errors.New("physics3d: AddShapeMatching requires a non-nil SoftWorld")
	}
	if len(particles) < 3 {
		return -1, errors.New("physics3d: AddShapeMatching requires at least 3 particles")
	}
	if !isFinite32(opts.Stiffness) || !isFinite32(opts.Compliance) {
		return -1, errors.New("physics3d: AddShapeMatching options contain non-finite float")
	}

	seen := make(map[int]struct{}, len(particles))
	ids := make([]int, 0, len(particles))
	masses := make([]float32, 0, len(particles))
	var sumUnpinnedMass float64
	var unpinnedCount int
	for _, idx := range particles {
		if !sw.validParticle(idx) {
			return -1, fmt.Errorf("physics3d: AddShapeMatching particle %d out of range", idx)
		}
		if _, dup := seen[idx]; dup {
			continue
		}
		seen[idx] = struct{}{}
		ids = append(ids, idx)
		p := &sw.Particles[idx]
		if p.InvMass > 0 && isFinite32(p.InvMass) {
			m := 1.0 / float64(p.InvMass)
			masses = append(masses, float32(m))
			sumUnpinnedMass += m
			unpinnedCount++
		} else {
			masses = append(masses, 0)
		}
	}
	if len(ids) < 3 {
		return -1, errors.New("physics3d: AddShapeMatching requires at least 3 distinct particles")
	}
	fallbackMass := float32(1)
	if unpinnedCount > 0 {
		fallbackMass = float32(sumUnpinnedMass / float64(unpinnedCount))
	}

	var com vec3d
	var totalM float64
	for k, idx := range ids {
		if masses[k] <= 0 {
			masses[k] = fallbackMass
		}
		m := float64(masses[k])
		com = com.add(toVec3d(sw.Particles[idx].Pos).scale(m))
		totalM += m
	}
	if totalM <= 1e-12 {
		return -1, errors.New("physics3d: AddShapeMatching total mass must be positive")
	}
	com = com.scale(1.0 / totalM)

	restOffsets := make([]Vec3, len(ids))
	for k, idx := range ids {
		restOffsets[k] = toVec3d(sw.Particles[idx].Pos).sub(com).toVec3()
	}

	stiff := opts.Stiffness
	comp := max(float32(0), opts.Compliance)
	if stiff <= 0 && comp == 0 {
		stiff = 1
	} else if stiff > 1 {
		stiff = 1
	}

	cIdx := len(sw.ShapeMatchings)
	sw.ShapeMatchings = append(sw.ShapeMatchings, ShapeMatchingConstraint{
		Particles:   ids,
		RestOffsets: restOffsets,
		RestMasses:  masses,
		Stiffness:   stiff,
		Compliance:  comp,
		rot:         quatd{w: 1},
		lambdas:     make([]vec3d, len(ids)),
	})
	return cIdx, nil
}

func canonicalTriKey(a, b, c int) [3]int {
	if a > b {
		a, b = b, a
	}
	if b > c {
		b, c = c, b
	}
	if a > b {
		a, b = b, a
	}
	return [3]int{a, b, c}
}

func (sw *SoftWorld) meshSignedVolume(tris [][3]int) float64 {
	if sw == nil || len(tris) == 0 {
		return 0
	}
	haveOrigin := false
	var origin vec3d
	var vol6 float64
	for _, t := range tris {
		if !sw.validParticle(t[0]) || !sw.validParticle(t[1]) || !sw.validParticle(t[2]) {
			continue
		}
		if !haveOrigin {
			origin = toVec3d(sw.Particles[t[0]].Pos)
			haveOrigin = true
		}
		pa := toVec3d(sw.Particles[t[0]].Pos).sub(origin)
		pb := toVec3d(sw.Particles[t[1]].Pos).sub(origin)
		pc := toVec3d(sw.Particles[t[2]].Pos).sub(origin)
		vol6 += pa.cross(pb).dot(pc)
	}
	return vol6 / 6.0
}

// solvePressure3D projects the closed-mesh signed volume toward Pressure * RestVolume using XPBD.
func (sw *SoftWorld) solvePressure3D(
	c *PressureConstraint,
	pos []vec3d,
	invHSq float64,
	rigidAttachForParticle []int,
	gradBuf []vec3d,
	usedBuf []int,
	markBuf []int,
	markGen int,
) []int {
	if len(c.Triangles) == 0 || c.RestVolume <= 0 || !isFinite32(c.RestVolume) {
		return usedBuf[:0]
	}
	used := usedBuf[:0]
	haveOrigin := false
	var origin vec3d
	var vol6 float64
	const inv6 = 1.0 / 6.0

	for _, tri := range c.Triangles {
		a, b, d := tri[0], tri[1], tri[2]
		if !sw.validParticle(a) || !sw.validParticle(b) || !sw.validParticle(d) {
			continue
		}
		if !haveOrigin {
			origin = pos[a]
			haveOrigin = true
		}
		pa := pos[a].sub(origin)
		pb := pos[b].sub(origin)
		pd := pos[d].sub(origin)

		// Gradient of (1/6) (pa x pb) . pd wrt pa, pb, pd.
		gA := pb.cross(pd).scale(inv6)
		gB := pd.cross(pa).scale(inv6)
		gD := pa.cross(pb).scale(inv6)
		vol6 += pa.cross(pb).dot(pd)

		if markBuf[a] != markGen {
			markBuf[a] = markGen
			gradBuf[a] = gA
			used = append(used, a)
		} else {
			gradBuf[a] = gradBuf[a].add(gA)
		}
		if markBuf[b] != markGen {
			markBuf[b] = markGen
			gradBuf[b] = gB
			used = append(used, b)
		} else {
			gradBuf[b] = gradBuf[b].add(gB)
		}
		if markBuf[d] != markGen {
			markBuf[d] = markGen
			gradBuf[d] = gD
			used = append(used, d)
		} else {
			gradBuf[d] = gradBuf[d].add(gD)
		}
	}
	if len(used) == 0 {
		return used
	}

	pressure := float64(c.Pressure)
	if pressure <= 0 || math.IsNaN(pressure) || math.IsInf(pressure, 0) {
		pressure = 1.0
	}
	vol := float64(vol6 * inv6)
	targetVol := float64(float64(c.RestVolume) * pressure)
	err := vol - targetVol

	var sumWGradSq float64
	for _, idx := range used {
		if rigidAttachForParticle[idx] >= 0 {
			continue
		}
		w := sw.Particles[idx].effectiveInvMass()
		if w > 0 {
			sumWGradSq += float64(w * gradBuf[idx].lenSq())
		}
	}
	alphaTilde := float64(float64(max(float32(0), c.Compliance)) * invHSq)
	denom := sumWGradSq + alphaTilde
	if denom <= 1e-12 || math.IsNaN(denom) || math.IsInf(denom, 0) {
		return used
	}
	dLambda := (-err - float64(alphaTilde*c.lambda)) / denom
	if math.IsNaN(dLambda) || math.IsInf(dLambda, 0) {
		return used
	}
	c.lambda += dLambda

	for _, idx := range used {
		if rigidAttachForParticle[idx] >= 0 {
			continue
		}
		w := sw.Particles[idx].effectiveInvMass()
		if w > 0 {
			pos[idx] = pos[idx].add(gradBuf[idx].scale(dLambda * w))
		}
	}
	return used
}

// extractPolarRotation finds the proper rotation R in SO(3) (as unit quaternion q)
// maximizing tr(R^T * A) for 3x3 covariance matrix A = [a0, a1, a2] (columns).
// Evaluating the 5 candidate orientations {warm, I, Rx(pi), Ry(pi), Rz(pi)} before
// Müller's iterative quaternion extraction avoids 180-degree saddle points and
// handles reflected/inverted states (det(A) < 0) without flipping inside out.
func extractPolarRotation(a0, a1, a2 vec3d, warm quatd) quatd {
	if warm.x == 0 && warm.y == 0 && warm.z == 0 && warm.w == 0 {
		warm = quatd{w: 1}
	}
	normSq := a0.lenSq() + a1.lenSq() + a2.lenSq()
	if normSq <= 1e-24 || math.IsNaN(normSq) || math.IsInf(normSq, 0) {
		return warm.norm()
	}

	candidates := [5]quatd{
		warm.norm(),
		{w: 1},
		{x: 1},
		{y: 1},
		{z: 1},
	}
	q := candidates[0]
	bestTrace := -math.MaxFloat64
	for _, cand := range candidates {
		r0, r1, r2 := quatColumns(cand)
		tr := r0.dot(a0) + r1.dot(a1) + r2.dot(a2)
		if tr > bestTrace {
			bestTrace = tr
			q = cand
		}
	}

	const maxPolarIters = 16
	for range maxPolarIters {
		r0, r1, r2 := quatColumns(q)
		num := r0.cross(a0).add(r1.cross(a1)).add(r2.cross(a2))
		tr := r0.dot(a0) + r1.dot(a1) + r2.dot(a2)
		den := math.Abs(tr) + 1e-9
		omega := num.scale(1.0 / den)
		wLen := omega.len()
		if wLen < 1e-9 {
			break
		}
		if wLen > 1.5 {
			omega = omega.scale(1.5 / wLen)
		}
		q = integrateQuatd(q, omega)
	}
	return q.norm()
}

func quatColumns(q quatd) (r0, r1, r2 vec3d) {
	xx := float64(q.x * q.x)
	yy := float64(q.y * q.y)
	zz := float64(q.z * q.z)
	xy := float64(q.x * q.y)
	xz := float64(q.x * q.z)
	yz := float64(q.y * q.z)
	wx := float64(q.w * q.x)
	wy := float64(q.w * q.y)
	wz := float64(q.w * q.z)

	r0 = vec3d{
		x: 1.0 - float64(2.0*(yy+zz)),
		y: float64(2.0 * (xy + wz)),
		z: float64(2.0 * (xz - wy)),
	}
	r1 = vec3d{
		x: float64(2.0 * (xy - wz)),
		y: 1.0 - float64(2.0*(xx+zz)),
		z: float64(2.0 * (yz + wx)),
	}
	r2 = vec3d{
		x: float64(2.0 * (xz + wy)),
		y: float64(2.0 * (yz - wx)),
		z: 1.0 - float64(2.0*(xx+yy)),
	}
	return r0, r1, r2
}

// normalizedPerPassStiffness returns 1 - (1 - s)^(1/passes) computed via FMA-free
// Newton iteration so stiffness mode is consistent across Substeps and Iterations
// and bit-identical across architectures.
func normalizedPerPassStiffness(s float64, passes int) float64 {
	if s <= 0 {
		return 0
	}
	if s >= 1 || passes <= 1 {
		return min(s, 1.0)
	}
	y := 1.0 - s
	nf := float64(passes)
	nm1 := float64(passes - 1)
	r := 1.0
	for range 24 {
		rp := powInt64(r, passes-1)
		if rp <= 1e-30 {
			break
		}
		next := (float64(nm1*r) + (y / rp)) / nf
		if math.Abs(next-r) <= 1e-15 {
			r = next
			break
		}
		r = next
	}
	res := 1.0 - r
	if res < 0 {
		return 0
	}
	if res > 1 {
		return 1
	}
	return res
}

func powInt64(base float64, exp int) float64 {
	res := 1.0
	b := base
	for e := exp; e > 0; e >>= 1 {
		if e&1 == 1 {
			res = float64(res * b)
		}
		b = float64(b * b)
	}
	return res
}

func (sw *SoftWorld) solveShapeMatching3D(
	c *ShapeMatchingConstraint,
	pos []vec3d,
	invHSq float64,
	substeps, iters int,
	rigidAttachForParticle []int,
	deltaBuf []vec3d,
) []vec3d {
	n := len(c.Particles)
	if n < 3 || len(c.RestOffsets) != n {
		return deltaBuf
	}
	var com vec3d
	var totalM float64
	hasAnchored := false
	for k, idx := range c.Particles {
		if !sw.validParticle(idx) {
			return deltaBuf
		}
		m := 1.0
		if k < len(c.RestMasses) && c.RestMasses[k] > 0 && isFinite32(c.RestMasses[k]) {
			m = float64(c.RestMasses[k])
		}
		com = com.add(pos[idx].scale(m))
		totalM += m
		if rigidAttachForParticle[idx] >= 0 || sw.Particles[idx].effectiveInvMass() <= 0 {
			hasAnchored = true
		}
	}
	if totalM <= 1e-12 {
		return deltaBuf
	}
	com = com.scale(1.0 / totalM)

	// Covariance matrix A = sum m_i (x_i - c) q_i^T, stored by columns a0, a1, a2.
	var a0, a1, a2 vec3d
	for k, idx := range c.Particles {
		m := 1.0
		if k < len(c.RestMasses) && c.RestMasses[k] > 0 && isFinite32(c.RestMasses[k]) {
			m = float64(c.RestMasses[k])
		}
		d := pos[idx].sub(com).scale(m)
		q := toVec3d(c.RestOffsets[k])
		a0 = a0.add(d.scale(q.x))
		a1 = a1.add(d.scale(q.y))
		a2 = a2.add(d.scale(q.z))
	}

	c.rot = extractPolarRotation(a0, a1, a2, c.rot)

	stiff := float64(c.Stiffness)
	comp := float64(max(float32(0), c.Compliance))
	if stiff <= 0 && comp == 0 {
		stiff = 1.0
	} else if stiff > 1.0 {
		stiff = 1.0
	}
	alphaTilde := float64(comp * invHSq)
	if alphaTilde > 0 && len(c.lambdas) != n {
		c.lambdas = make([]vec3d, n)
	}

	if cap(deltaBuf) < n {
		deltaBuf = make([]vec3d, n)
	} else {
		deltaBuf = deltaBuf[:n]
	}

	perPassStiff := 1.0
	if alphaTilde == 0 {
		substepStiff := stiff
		if stiff > 0 && stiff < 1 && substeps > 1 {
			// Match second-order XPBD spring dynamics across substep counts:
			// c_sub = s / (s + (1 - s) * substeps^2) keeps natural frequency invariant.
			sSq := float64(substeps * substeps)
			substepStiff = stiff / (stiff + float64((1.0-stiff)*sSq))
		}
		perPassStiff = normalizedPerPassStiffness(substepStiff, max(1, iters))
	}

	var meanDisp vec3d
	var freeMassSum float64
	for k, idx := range c.Particles {
		deltaBuf[k] = vec3d{}
		if rigidAttachForParticle[idx] >= 0 {
			continue
		}
		w := sw.Particles[idx].effectiveInvMass()
		if w <= 0 {
			continue
		}
		goal := com.add(c.rot.rotate(toVec3d(c.RestOffsets[k])))
		var delta vec3d
		if alphaTilde > 0 {
			// Per-substep XPBD vector constraint with Lagrange multiplier c.lambdas[k].
			errVec := pos[idx].sub(goal)
			denom := w + alphaTilde
			if denom <= 1e-12 {
				continue
			}
			dLam := errVec.scale(-1).sub(c.lambdas[k].scale(alphaTilde)).scale(1.0 / denom)
			if !isFiniteVec3d(dLam) {
				continue
			}
			c.lambdas[k] = c.lambdas[k].add(dLam)
			delta = dLam.scale(w)
		} else {
			if perPassStiff <= 0 {
				continue
			}
			delta = goal.sub(pos[idx]).scale(perPassStiff)
		}
		if !isFiniteVec3d(delta) {
			continue
		}
		deltaBuf[k] = delta
		if !hasAnchored {
			m := 1.0 / w
			meanDisp = meanDisp.add(delta.scale(m))
			freeMassSum += m
		}
	}

	// Subtract mass-weighted mean displacement for unanchored clusters so sum(m_k * dx_k) == 0
	// holds exactly even when particle masses are non-uniform.
	if !hasAnchored && freeMassSum > 1e-12 {
		meanDisp = meanDisp.scale(1.0 / freeMassSum)
		for k, idx := range c.Particles {
			if rigidAttachForParticle[idx] >= 0 || sw.Particles[idx].effectiveInvMass() <= 0 {
				continue
			}
			corr := deltaBuf[k].sub(meanDisp)
			if isFiniteVec3d(corr) {
				pos[idx] = pos[idx].add(corr)
			}
		}
		return deltaBuf
	}

	for k, idx := range c.Particles {
		if deltaBuf[k] != (vec3d{}) {
			pos[idx] = pos[idx].add(deltaBuf[k])
		}
	}
	return deltaBuf
}

package ai

import (
	"cmp"
	"math"
	"slices"
	"time"
)

// ORCAObstacle3DKind identifies the primitive shape of an ORCAObstacle3DVolume.
type ORCAObstacle3DKind uint8

const (
	// ORCAObstacle3DSphere is a static solid sphere centered at A with radius Radius.
	ORCAObstacle3DSphere ORCAObstacle3DKind = iota
	// ORCAObstacle3DCapsule is a static solid capsule spanning segment A..B with radius Radius.
	ORCAObstacle3DCapsule
	// ORCAObstacle3DAABB is a static axis-aligned bounding box spanning corners A and B.
	ORCAObstacle3DAABB
)

// ORCAObstacle3DVolume describes a static 3D obstacle (sphere, capsule, or AABB) for full
// volumetric 3D ORCA local avoidance (Solve3D, SolveAgent3D, Step3D, SolveIndex3D).
//
// Layer is a bitmask of avoidance layers this obstacle occupies (0 defaults to ORCAMaskAll).
type ORCAObstacle3DVolume struct {
	Kind   ORCAObstacle3DKind
	A, B   Vec3
	Radius float32
	Layer  uint32
}

// NewORCASphereObstacle constructs a spherical static 3D obstacle centered at center with radius.
func NewORCASphereObstacle(center Vec3, radius float32, layer uint32) ORCAObstacle3DVolume {
	return ORCAObstacle3DVolume{
		Kind:   ORCAObstacle3DSphere,
		A:      center,
		Radius: radius,
		Layer:  layer,
	}
}

// NewORCACapsuleObstacle constructs a capsule static 3D obstacle along segment a..b with radius.
func NewORCACapsuleObstacle(a, b Vec3, radius float32, layer uint32) ORCAObstacle3DVolume {
	return ORCAObstacle3DVolume{
		Kind:   ORCAObstacle3DCapsule,
		A:      a,
		B:      b,
		Radius: radius,
		Layer:  layer,
	}
}

// NewORCAAABBObstacle constructs an axis-aligned bounding box static 3D obstacle from minPt to maxPt.
func NewORCAAABBObstacle(minPt, maxPt Vec3, layer uint32) ORCAObstacle3DVolume {
	return ORCAObstacle3DVolume{
		Kind:  ORCAObstacle3DAABB,
		A:     minPt,
		B:     maxPt,
		Layer: layer,
	}
}

// orcaPlane3D represents a 3D half-space {v : (v - point) · normal >= 0}, with unit normal.
type orcaPlane3D struct {
	point  vec3
	normal vec3
}

// orcaLine3D represents an infinite 3D line {point + t * dir : t in R}, with unit dir.
type orcaLine3D struct {
	point vec3
	dir   vec3
}

type orcaObst3DCand struct {
	distSq     float64
	kind       ORCAObstacle3DKind
	ax, ay, az float64
	bx, by, bz float64
	radius     float64
	layer      uint32
}

type orcaObst3DBound struct {
	valid            bool
	kind             ORCAObstacle3DKind
	minX, minY, minZ float64
	maxX, maxY, maxZ float64
	ax, ay, az       float64
	bx, by, bz       float64
	radius           float64
	layer            uint32
}

func sanitizeVec3(v Vec3) vec3 {
	x, y, z := float64(v.X), float64(v.Y), float64(v.Z)
	if !isFinite64(x) {
		x = 0
	}
	if !isFinite64(y) {
		y = 0
	}
	if !isFinite64(z) {
		z = 0
	}
	return vec3{x, y, z}
}

func isFiniteVec3(v Vec3) bool {
	return isFinite32(v.X) && isFinite32(v.Y) && isFinite32(v.Z)
}

// SolveAgent3D computes a single collision-free volumetric 3D velocity for agent across all
// three axes (X, Y, Z) given its 3D neighbors and optional static 3D volume obstacles.
// Results are deterministic and independent of neighbor or obstacle slice order.
func (s *ORCASolver) SolveAgent3D(agent ORCAAgent3D, neighbors []ORCAAgent3D, obstacles []ORCAObstacle3DVolume, dt time.Duration) Vec3 {
	if s == nil {
		var tmp ORCASolver
		return tmp.SolveAgent3D(agent, neighbors, obstacles, dt)
	}
	cfg := sanitizeORCAConfig(s.cfg)
	dtSecs := dt.Seconds()
	if !(dtSecs > 0) || !isFinite64(dtSecs) {
		return Vec3{}
	}
	maxSpeed := sanitizeNonNeg32(agent.MaxSpeed)
	if agent.Stationary || maxSpeed <= 0 {
		return Vec3{}
	}

	aPos := sanitizeVec3(agent.Pos)
	aRadius := sanitizeNonNeg32(agent.Radius)
	aMask := effectiveAgentMask(agent.Mask)

	searchDist := float64(cfg.NeighborDist)
	if searchDist <= 0 {
		maxNR := aRadius
		maxNS := maxSpeed
		for i := range neighbors {
			nr := sanitizeNonNeg32(neighbors[i].Radius)
			ns := sanitizeNonNeg32(neighbors[i].MaxSpeed)
			if nr > maxNR {
				maxNR = nr
			}
			if ns > maxNS {
				maxNS = ns
			}
		}
		searchDist = (maxSpeed+maxNS)*float64(cfg.TimeHorizon) + aRadius + maxNR
		if minD := 4 * max(aRadius, maxNR); searchDist < minD {
			searchDist = minD
		}
	}
	searchDistSq := searchDist * searchDist

	s.candidates = s.candidates[:0]
	for i := range neighbors {
		n := neighbors[i]
		if agent.ID != 0 && n.ID == agent.ID {
			continue
		}
		if aMask&effectiveAgentLayer(n.Layer) == 0 {
			continue
		}
		nPos := sanitizeVec3(n.Pos)
		dSq := distSq3(aPos, nPos)
		if dSq > searchDistSq || math.IsNaN(dSq) {
			continue
		}
		if len(s.candidates) == cfg.MaxNeighbors && dSq > s.candidates[0].distSq {
			continue
		}
		s.pushCandidate3D(orcaCandidate{idx: int32(i), distSq: dSq}, cfg.MaxNeighbors, neighbors)
	}
	s.sortCandidates3D(neighbors)

	s.collectObstacles3D(aPos, aRadius, maxSpeed, aMask, float64(cfg.TimeHorizonObst), obstacles, nil)

	return s.solveFromCandidates3D(agent, neighbors, dtSecs, cfg)
}

// Prepare3D builds the internal 3D spatial hash grid and global radius/speed bounds for
// volumetric 3D agents so callers with per-agent obstacle lists can call SolveIndex3D
// with zero heap allocations after warm-up.
func (s *ORCASolver) Prepare3D(agents []ORCAAgent3D) {
	if s == nil {
		return
	}
	n := len(agents)
	s.preparedCount = n
	s.preparedXZ = false
	s.prepared3D = true
	s.gridOverflow = false
	if n == 0 {
		s.preparedMaxRadius = 0
		s.preparedMaxSpeed = 0
		return
	}
	cfg := sanitizeORCAConfig(s.cfg)

	maxRadius := 0.0
	maxSpeed := 0.0
	for i := range agents {
		r := sanitizeNonNeg32(agents[i].Radius)
		sp := sanitizeNonNeg32(agents[i].MaxSpeed)
		if r > maxRadius {
			maxRadius = r
		}
		if sp > maxSpeed {
			maxSpeed = sp
		}
	}
	s.preparedMaxRadius = maxRadius
	s.preparedMaxSpeed = maxSpeed

	autoDist := 2*maxSpeed*float64(cfg.TimeHorizon) + 2*maxRadius
	if minD := 4 * maxRadius; autoDist < minD {
		autoDist = minD
	}
	if autoDist <= 0 {
		autoDist = 1
	}

	cellSize := float64(cfg.CellSize)
	if cellSize <= 0 {
		if cfg.NeighborDist > 0 {
			cellSize = max(float64(cfg.NeighborDist)*0.5, 2*maxRadius)
		} else {
			cellSize = max(autoDist*0.5, 2*maxRadius)
		}
		if cellSize <= 0 {
			cellSize = 1
		}
	}

	s.rebuildGrid3D(agents, cellSize)
}

// SolveIndex3D computes a collision-free volumetric 3D velocity for agents[index] using the
// 3D spatial hash built by the most recent Prepare3D(agents) call and that agent's local
// static 3D obstacles. Returns zero when s is nil, Prepare3D was not called, index is out
// of range, len(agents) does not match Prepare3D, or dt <= 0.
func (s *ORCASolver) SolveIndex3D(index int, agents []ORCAAgent3D, obstacles []ORCAObstacle3DVolume, dt time.Duration) Vec3 {
	if s == nil || !s.prepared3D || index < 0 || index >= len(agents) || len(agents) != s.preparedCount {
		return Vec3{}
	}
	dtSecs := dt.Seconds()
	if !(dtSecs > 0) || !isFinite64(dtSecs) {
		return Vec3{}
	}
	cfg := sanitizeORCAConfig(s.cfg)
	a := agents[index]
	aMaxSpeed := sanitizeNonNeg32(a.MaxSpeed)
	if a.Stationary || aMaxSpeed <= 0 {
		return Vec3{}
	}
	aPos := sanitizeVec3(a.Pos)
	aRadius := sanitizeNonNeg32(a.Radius)
	aMask := effectiveAgentMask(a.Mask)

	searchDist := float64(cfg.NeighborDist)
	if searchDist <= 0 {
		searchDist = (aMaxSpeed+s.preparedMaxSpeed)*float64(cfg.TimeHorizon) + aRadius + s.preparedMaxRadius
		if minD := 4 * max(aRadius, s.preparedMaxRadius); searchDist < minD {
			searchDist = minD
		}
	}

	s.queryNeighbors3D(index, aPos, aMask, searchDist, cfg.MaxNeighbors, agents)
	s.collectObstacles3D(aPos, aRadius, aMaxSpeed, aMask, float64(cfg.TimeHorizonObst), obstacles, nil)
	return s.solveFromCandidates3D(a, agents, dtSecs, cfg)
}

// Solve3D computes collision-free volumetric 3D velocities (across X, Y, and Z) for every
// agent in agents and writes them into dst[:len(agents)]. Neighbor lookups use an internal
// 3D spatial hash grid; results are deterministic and independent of input order, with zero
// heap allocations after warm-up.
func (s *ORCASolver) Solve3D(dst []Vec3, agents []ORCAAgent3D, obstacles []ORCAObstacle3DVolume, dt time.Duration) []Vec3 {
	if s == nil {
		var tmp ORCASolver
		return tmp.Solve3D(dst, agents, obstacles, dt)
	}
	n := len(agents)
	if cap(dst) < n {
		dst = make([]Vec3, n)
	} else {
		dst = dst[:n]
	}
	if n == 0 {
		return dst
	}
	cfg := sanitizeORCAConfig(s.cfg)
	dtSecs := dt.Seconds()
	if !(dtSecs > 0) || !isFinite64(dtSecs) {
		clear(dst)
		return dst
	}

	s.Prepare3D(agents)
	maxRadius := s.preparedMaxRadius
	maxSpeed := s.preparedMaxSpeed
	s.buildObstacleBounds3D(obstacles)

	for i := range agents {
		a := agents[i]
		aMaxSpeed := sanitizeNonNeg32(a.MaxSpeed)
		if a.Stationary || aMaxSpeed <= 0 {
			dst[i] = Vec3{}
			continue
		}
		aPos := sanitizeVec3(a.Pos)
		aRadius := sanitizeNonNeg32(a.Radius)
		aMask := effectiveAgentMask(a.Mask)

		searchDist := float64(cfg.NeighborDist)
		if searchDist <= 0 {
			searchDist = (aMaxSpeed+maxSpeed)*float64(cfg.TimeHorizon) + aRadius + maxRadius
			if minD := 4 * max(aRadius, maxRadius); searchDist < minD {
				searchDist = minD
			}
		}

		s.queryNeighbors3D(i, aPos, aMask, searchDist, cfg.MaxNeighbors, agents)
		s.collectObstacles3D(aPos, aRadius, aMaxSpeed, aMask, float64(cfg.TimeHorizonObst), obstacles, s.obst3DBounds)
		dst[i] = s.solveFromCandidates3D(a, agents, dtSecs, cfg)
	}
	return dst
}

// Step3D computes collision-free volumetric 3D velocities for all agents and synchronously
// integrates Vel and Pos across X, Y, and Z by dt. Stationary agents keep zero velocity
// and fixed position.
func (s *ORCASolver) Step3D(agents []ORCAAgent3D, obstacles []ORCAObstacle3DVolume, dt time.Duration) {
	if s == nil {
		var tmp ORCASolver
		tmp.Step3D(agents, obstacles, dt)
		return
	}
	if len(agents) == 0 || dt <= 0 {
		return
	}
	secs := float32(dt.Seconds())
	s.step3D = s.Solve3D(s.step3D, agents, obstacles, dt)
	for i := range agents {
		if agents[i].Stationary || !(agents[i].MaxSpeed > 0) || !isFinite32(agents[i].MaxSpeed) {
			agents[i].Vel = Vec3{}
			continue
		}
		v := s.step3D[i]
		agents[i].Vel = v
		agents[i].Pos.X += v.X * secs
		agents[i].Pos.Y += v.Y * secs
		agents[i].Pos.Z += v.Z * secs
	}
}

// --- 3D spatial hash grid ---

func (s *ORCASolver) rebuildGrid3D(agents []ORCAAgent3D, cellSize float64) {
	s.cellSize = cellSize
	s.invCellSize = 1.0 / cellSize
	s.gridOverflow = false
	needBuckets := len(agents) * 2
	if len(s.buckets) == 0 || needBuckets > len(s.buckets) {
		s.initBuckets(needBuckets)
	} else {
		for _, b := range s.touched {
			s.buckets[b] = -1
		}
		s.touched = s.touched[:0]
	}
	if cap(s.next) < len(agents) {
		s.next = make([]int32, len(agents))
	} else {
		s.next = s.next[:len(agents)]
	}
	if cap(s.touched) < len(agents) {
		s.touched = make([]int32, 0, len(agents))
	}
	for i := len(agents) - 1; i >= 0; i-- {
		p := sanitizeVec3(agents[i].Pos)
		fx := p.x * s.invCellSize
		fy := p.y * s.invCellSize
		fz := p.z * s.invCellSize
		if !isFinite64(fx) || !isFinite64(fy) || !isFinite64(fz) ||
			math.Abs(fx) > orcaMaxGridCoord || math.Abs(fy) > orcaMaxGridCoord || math.Abs(fz) > orcaMaxGridCoord {
			s.gridOverflow = true
			return
		}
		cx := int(math.Floor(fx))
		cy := int(math.Floor(fy))
		cz := int(math.Floor(fz))
		b := hashCell3D(cx, cy, cz, s.mask)
		head := s.buckets[b]
		if head == -1 {
			s.touched = append(s.touched, int32(b))
		}
		s.next[i] = head
		s.buckets[b] = int32(i)
	}
}

func (s *ORCASolver) queryNeighbors3D(selfIdx int, pos vec3, mask uint32, radius float64, maxNeighbors int, agents []ORCAAgent3D) {
	s.candidates = s.candidates[:0]
	if len(agents) <= 1 || maxNeighbors <= 0 {
		return
	}
	rSq := radius * radius
	cellSize := s.cellSize
	overflowCoords := s.gridOverflow ||
		!isFinite64(pos.x) || !isFinite64(pos.y) || !isFinite64(pos.z) || !isFinite64(radius) ||
		math.Abs(pos.x)*s.invCellSize > orcaMaxGridCoord ||
		math.Abs(pos.y)*s.invCellSize > orcaMaxGridCoord ||
		math.Abs(pos.z)*s.invCellSize > orcaMaxGridCoord ||
		radius*s.invCellSize > orcaMaxGridCoord

	var minCX, maxCX, minCY, maxCY, minCZ, maxCZ int
	useLinear := overflowCoords
	if !useLinear {
		minCX = int(math.Floor((pos.x - radius) * s.invCellSize))
		maxCX = int(math.Floor((pos.x + radius) * s.invCellSize))
		minCY = int(math.Floor((pos.y - radius) * s.invCellSize))
		maxCY = int(math.Floor((pos.y + radius) * s.invCellSize))
		minCZ = int(math.Floor((pos.z - radius) * s.invCellSize))
		maxCZ = int(math.Floor((pos.z + radius) * s.invCellSize))
		spanX := maxCX - minCX + 1
		spanY := maxCY - minCY + 1
		spanZ := maxCZ - minCZ + 1
		n64 := int64(len(agents))
		useLinear = spanX <= 0 || spanY <= 0 || spanZ <= 0 ||
			int64(spanX) > n64 || int64(spanY) > n64 || int64(spanZ) > n64 ||
			int64(spanX)*int64(spanY) > n64 || int64(spanX)*int64(spanY)*int64(spanZ) > n64
	}
	if useLinear {
		for j := range agents {
			if j == selfIdx {
				continue
			}
			o := &agents[j]
			if mask&effectiveAgentLayer(o.Layer) == 0 {
				continue
			}
			dSq := distSq3(pos, sanitizeVec3(o.Pos))
			if dSq > rSq || math.IsNaN(dSq) {
				continue
			}
			if len(s.candidates) == maxNeighbors && dSq > s.candidates[0].distSq {
				continue
			}
			s.pushCandidate3D(orcaCandidate{idx: int32(j), distSq: dSq}, maxNeighbors, agents)
		}
		s.sortCandidates3D(agents)
		return
	}

	s.queryStamp++
	if s.queryStamp == 0 {
		clear(s.bucketStamp)
		s.queryStamp = 1
	}
	stamp := s.queryStamp

	for cz := minCZ; cz <= maxCZ; cz++ {
		cellMinZ := float64(cz) * cellSize
		cellMaxZ := cellMinZ + cellSize
		var dzCell float64
		if pos.z < cellMinZ {
			dzCell = cellMinZ - pos.z
		} else if pos.z > cellMaxZ {
			dzCell = pos.z - cellMaxZ
		}
		dzCellSq := dzCell * dzCell
		if dzCellSq > rSq {
			continue
		}
		for cy := minCY; cy <= maxCY; cy++ {
			cellMinY := float64(cy) * cellSize
			cellMaxY := cellMinY + cellSize
			var dyCell float64
			if pos.y < cellMinY {
				dyCell = cellMinY - pos.y
			} else if pos.y > cellMaxY {
				dyCell = pos.y - cellMaxY
			}
			dyzSq := dyCell*dyCell + dzCellSq
			if dyzSq > rSq {
				continue
			}
			for cx := minCX; cx <= maxCX; cx++ {
				cellMinX := float64(cx) * cellSize
				cellMaxX := cellMinX + cellSize
				var dxCell float64
				if pos.x < cellMinX {
					dxCell = cellMinX - pos.x
				} else if pos.x > cellMaxX {
					dxCell = pos.x - cellMaxX
				}
				if dxCell*dxCell+dyzSq > rSq {
					continue
				}
				b := hashCell3D(cx, cy, cz, s.mask)
				if s.bucketStamp[b] == stamp {
					continue
				}
				s.bucketStamp[b] = stamp
				for idx := s.buckets[b]; idx != -1; idx = s.next[idx] {
					j := int(idx)
					if j == selfIdx {
						continue
					}
					o := &agents[j]
					if mask&effectiveAgentLayer(o.Layer) == 0 {
						continue
					}
					dSq := distSq3(pos, sanitizeVec3(o.Pos))
					if dSq > rSq || math.IsNaN(dSq) {
						continue
					}
					if len(s.candidates) == maxNeighbors && dSq > s.candidates[0].distSq {
						continue
					}
					s.pushCandidate3D(orcaCandidate{idx: idx, distSq: dSq}, maxNeighbors, agents)
				}
			}
		}
	}
	s.sortCandidates3D(agents)
}

func candidate3DLess(a, b orcaCandidate, agents []ORCAAgent3D) bool {
	if c := cmp.Compare(a.distSq, b.distSq); c != 0 {
		return c < 0
	}
	return agent3DCanonicalLess(agents[a.idx], agents[b.idx])
}

func agent3DCanonicalLess(a, b ORCAAgent3D) bool {
	if c := cmp.Compare(a.ID, b.ID); c != 0 {
		return c < 0
	}
	if c := cmp.Compare(a.Pos.X, b.Pos.X); c != 0 {
		return c < 0
	}
	if c := cmp.Compare(a.Pos.Y, b.Pos.Y); c != 0 {
		return c < 0
	}
	if c := cmp.Compare(a.Pos.Z, b.Pos.Z); c != 0 {
		return c < 0
	}
	if c := cmp.Compare(a.Vel.X, b.Vel.X); c != 0 {
		return c < 0
	}
	if c := cmp.Compare(a.Vel.Y, b.Vel.Y); c != 0 {
		return c < 0
	}
	if c := cmp.Compare(a.Vel.Z, b.Vel.Z); c != 0 {
		return c < 0
	}
	if c := cmp.Compare(a.Radius, b.Radius); c != 0 {
		return c < 0
	}
	if c := cmp.Compare(a.Priority, b.Priority); c != 0 {
		return c < 0
	}
	if c := cmp.Compare(a.MaxSpeed, b.MaxSpeed); c != 0 {
		return c < 0
	}
	if c := cmp.Compare(a.Layer, b.Layer); c != 0 {
		return c < 0
	}
	if c := cmp.Compare(a.Mask, b.Mask); c != 0 {
		return c < 0
	}
	if a.Stationary != b.Stationary {
		return !a.Stationary && b.Stationary
	}
	if c := cmp.Compare(a.PrefVel.X, b.PrefVel.X); c != 0 {
		return c < 0
	}
	if c := cmp.Compare(a.PrefVel.Y, b.PrefVel.Y); c != 0 {
		return c < 0
	}
	return cmp.Compare(a.PrefVel.Z, b.PrefVel.Z) < 0
}

func (s *ORCASolver) pushCandidate3D(c orcaCandidate, maxK int, agents []ORCAAgent3D) {
	if maxK <= 0 {
		return
	}
	n := len(s.candidates)
	if n < maxK {
		s.candidates = append(s.candidates, c)
		i := n
		for i > 0 {
			parent := (i - 1) >> 1
			if !candidate3DLess(s.candidates[parent], s.candidates[i], agents) {
				break
			}
			s.candidates[parent], s.candidates[i] = s.candidates[i], s.candidates[parent]
			i = parent
		}
		return
	}
	if !candidate3DLess(c, s.candidates[0], agents) {
		return
	}
	s.candidates[0] = c
	i := 0
	for {
		left := 2*i + 1
		if left >= maxK {
			break
		}
		best := left
		if right := left + 1; right < maxK && candidate3DLess(s.candidates[left], s.candidates[right], agents) {
			best = right
		}
		if !candidate3DLess(s.candidates[i], s.candidates[best], agents) {
			break
		}
		s.candidates[i], s.candidates[best] = s.candidates[best], s.candidates[i]
		i = best
	}
}

func (s *ORCASolver) sortCandidates3D(agents []ORCAAgent3D) {
	n := len(s.candidates)
	if n <= 1 {
		return
	}
	if n <= 32 {
		for i := 1; i < n; i++ {
			cur := s.candidates[i]
			j := i - 1
			for j >= 0 && candidate3DLess(cur, s.candidates[j], agents) {
				s.candidates[j+1] = s.candidates[j]
				j--
			}
			s.candidates[j+1] = cur
		}
		return
	}
	slices.SortFunc(s.candidates, func(a, b orcaCandidate) int {
		if candidate3DLess(a, b, agents) {
			return -1
		}
		if candidate3DLess(b, a, agents) {
			return 1
		}
		return 0
	})
}

// --- 3D static obstacle preprocessing & query ---

func normalizeObstacle3D(o ORCAObstacle3DVolume) (orcaObst3DBound, bool) {
	switch o.Kind {
	case ORCAObstacle3DSphere:
		if !isFiniteVec3(o.A) || !isFinite32(o.Radius) || o.Radius < 0 {
			return orcaObst3DBound{}, false
		}
		r := float64(o.Radius)
		ax, ay, az := float64(o.A.X), float64(o.A.Y), float64(o.A.Z)
		return orcaObst3DBound{
			valid: true,
			kind:  ORCAObstacle3DSphere,
			minX:  ax - r, minY: ay - r, minZ: az - r,
			maxX: ax + r, maxY: ay + r, maxZ: az + r,
			ax: ax, ay: ay, az: az,
			radius: r,
			layer:  effectiveObstacleLayer(o.Layer),
		}, true

	case ORCAObstacle3DCapsule:
		if !isFiniteVec3(o.A) || !isFiniteVec3(o.B) || !isFinite32(o.Radius) || o.Radius < 0 {
			return orcaObst3DBound{}, false
		}
		a := vec3{float64(o.A.X), float64(o.A.Y), float64(o.A.Z)}
		b := vec3{float64(o.B.X), float64(o.B.Y), float64(o.B.Z)}
		if vec3Less(b, a) {
			a, b = b, a
		}
		r := float64(o.Radius)
		return orcaObst3DBound{
			valid: true,
			kind:  ORCAObstacle3DCapsule,
			minX:  min(a.x, b.x) - r, minY: min(a.y, b.y) - r, minZ: min(a.z, b.z) - r,
			maxX: max(a.x, b.x) + r, maxY: max(a.y, b.y) + r, maxZ: max(a.z, b.z) + r,
			ax: a.x, ay: a.y, az: a.z,
			bx: b.x, by: b.y, bz: b.z,
			radius: r,
			layer:  effectiveObstacleLayer(o.Layer),
		}, true

	case ORCAObstacle3DAABB:
		if !isFiniteVec3(o.A) || !isFiniteVec3(o.B) {
			return orcaObst3DBound{}, false
		}
		minX, maxX := min(float64(o.A.X), float64(o.B.X)), max(float64(o.A.X), float64(o.B.X))
		minY, maxY := min(float64(o.A.Y), float64(o.B.Y)), max(float64(o.A.Y), float64(o.B.Y))
		minZ, maxZ := min(float64(o.A.Z), float64(o.B.Z)), max(float64(o.A.Z), float64(o.B.Z))
		return orcaObst3DBound{
			valid: true,
			kind:  ORCAObstacle3DAABB,
			minX:  minX, minY: minY, minZ: minZ,
			maxX: maxX, maxY: maxY, maxZ: maxZ,
			ax: minX, ay: minY, az: minZ,
			bx: maxX, by: maxY, bz: maxZ,
			layer: effectiveObstacleLayer(o.Layer),
		}, true
	default:
		return orcaObst3DBound{}, false
	}
}

func vec3Less(a, b vec3) bool {
	if a.x != b.x {
		return a.x < b.x
	}
	if a.y != b.y {
		return a.y < b.y
	}
	return a.z < b.z
}

func (s *ORCASolver) buildObstacleBounds3D(obstacles []ORCAObstacle3DVolume) {
	n := len(obstacles)
	if cap(s.obst3DBounds) < n {
		s.obst3DBounds = make([]orcaObst3DBound, n)
	} else {
		s.obst3DBounds = s.obst3DBounds[:n]
	}
	for i := range obstacles {
		b, _ := normalizeObstacle3D(obstacles[i])
		s.obst3DBounds[i] = b
	}
}

func closestPointOnSegment3D(p, a, b vec3) (vec3, float64) {
	ab := b.sub(a)
	l2 := ab.lenSq()
	if l2 <= 1e-18 {
		return a, 0
	}
	t := p.sub(a).dot(ab) / l2
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return a.add(ab.scale(t)), t
}

func (s *ORCASolver) testObstacle3DBound(pos vec3, reach, reachSq float64, agentMask uint32, b *orcaObst3DBound) {
	if !b.valid || agentMask&b.layer == 0 {
		return
	}
	if pos.x+reach < b.minX || pos.x-reach > b.maxX ||
		pos.y+reach < b.minY || pos.y-reach > b.maxY ||
		pos.z+reach < b.minZ || pos.z-reach > b.maxZ {
		return
	}
	var surfaceDistSq float64
	switch b.kind {
	case ORCAObstacle3DSphere:
		d := dist3(pos, vec3{b.ax, b.ay, b.az}) - b.radius
		if d > reach {
			return
		}
		if d > 0 {
			surfaceDistSq = d * d
		}
	case ORCAObstacle3DCapsule:
		c, _ := closestPointOnSegment3D(pos, vec3{b.ax, b.ay, b.az}, vec3{b.bx, b.by, b.bz})
		d := dist3(pos, c) - b.radius
		if d > reach {
			return
		}
		if d > 0 {
			surfaceDistSq = d * d
		}
	case ORCAObstacle3DAABB:
		cx := min(max(pos.x, b.ax), b.bx)
		cy := min(max(pos.y, b.ay), b.by)
		cz := min(max(pos.z, b.az), b.bz)
		dSq := distSq3(pos, vec3{cx, cy, cz})
		if dSq > reachSq {
			return
		}
		surfaceDistSq = dSq
	}
	s.obst3DCands = append(s.obst3DCands, orcaObst3DCand{
		distSq: surfaceDistSq,
		kind:   b.kind,
		ax:     b.ax, ay: b.ay, az: b.az,
		bx: b.bx, by: b.by, bz: b.bz,
		radius: b.radius,
		layer:  b.layer,
	})
}

func (s *ORCASolver) collectObstacles3D(pos vec3, radius, maxSpeed float64, agentMask uint32, timeHorizonObst float64, obstacles []ORCAObstacle3DVolume, bounds []orcaObst3DBound) {
	s.obst3DCands = s.obst3DCands[:0]
	if len(obstacles) == 0 {
		return
	}
	reach := radius + maxSpeed*timeHorizonObst
	reachSq := reach * reach
	if len(bounds) == len(obstacles) {
		for i := range bounds {
			s.testObstacle3DBound(pos, reach, reachSq, agentMask, &bounds[i])
		}
	} else {
		for i := range obstacles {
			b, ok := normalizeObstacle3D(obstacles[i])
			if !ok {
				continue
			}
			s.testObstacle3DBound(pos, reach, reachSq, agentMask, &b)
		}
	}
	s.sortObstacle3DCands()
}

func (s *ORCASolver) sortObstacle3DCands() {
	n := len(s.obst3DCands)
	if n <= 1 {
		return
	}
	if n <= 32 {
		for i := 1; i < n; i++ {
			cur := s.obst3DCands[i]
			j := i - 1
			for j >= 0 && obst3DCandLess(cur, s.obst3DCands[j]) {
				s.obst3DCands[j+1] = s.obst3DCands[j]
				j--
			}
			s.obst3DCands[j+1] = cur
		}
		return
	}
	slices.SortFunc(s.obst3DCands, func(a, b orcaObst3DCand) int {
		if obst3DCandLess(a, b) {
			return -1
		}
		if obst3DCandLess(b, a) {
			return 1
		}
		return 0
	})
}

func obst3DCandLess(a, b orcaObst3DCand) bool {
	if c := cmp.Compare(a.distSq, b.distSq); c != 0 {
		return c < 0
	}
	if c := cmp.Compare(a.kind, b.kind); c != 0 {
		return c < 0
	}
	if c := cmp.Compare(a.ax, b.ax); c != 0 {
		return c < 0
	}
	if c := cmp.Compare(a.ay, b.ay); c != 0 {
		return c < 0
	}
	if c := cmp.Compare(a.az, b.az); c != 0 {
		return c < 0
	}
	if c := cmp.Compare(a.bx, b.bx); c != 0 {
		return c < 0
	}
	if c := cmp.Compare(a.by, b.by); c != 0 {
		return c < 0
	}
	if c := cmp.Compare(a.bz, b.bz); c != 0 {
		return c < 0
	}
	if c := cmp.Compare(a.radius, b.radius); c != 0 {
		return c < 0
	}
	return a.layer < b.layer
}

// --- Core 3D ORCA plane construction & RVO2-3D 4-level LP ---

func (s *ORCASolver) solveFromCandidates3D(agent ORCAAgent3D, pool []ORCAAgent3D, dtSecs float64, cfg ORCAConfig) Vec3 {
	aPos := sanitizeVec3(agent.Pos)
	aVel := sanitizeVec3(agent.Vel)
	prefVel := sanitizeVec3(agent.PrefVel)
	aRadius := sanitizeNonNeg32(agent.Radius)
	maxSpeed := sanitizeNonNeg32(agent.MaxSpeed)
	aLayer := effectiveAgentLayer(agent.Layer)

	invTimeHorizon := 1.0 / float64(cfg.TimeHorizon)
	invTimeHorizonObst := 1.0 / float64(cfg.TimeHorizonObst)
	invTimeStep := 1.0 / dtSecs

	s.planes3D = s.planes3D[:0]

	// 1. Static 3D obstacle half-spaces come first so they act as hard constraints during LP4 fallback.
	for i := range s.obst3DCands {
		oc := s.obst3DCands[i]
		if plane, ok := buildObstacleORCAPlane3D(oc, aPos, aVel, aRadius, invTimeHorizonObst, invTimeStep); ok {
			s.planes3D = append(s.planes3D, plane)
		}
	}
	numObstPlanes := len(s.planes3D)

	// 2. Agent-agent 3D spherical ORCA half-spaces in canonical order.
	for i := range s.candidates {
		other := pool[s.candidates[i].idx]
		oPos := sanitizeVec3(other.Pos)
		oVel := sanitizeVec3(other.Vel)
		oRadius := sanitizeNonNeg32(other.Radius)
		oMaxSpeed := sanitizeNonNeg32(other.MaxSpeed)

		cooperative := !other.Stationary && oMaxSpeed > 0 && (effectiveAgentMask(other.Mask)&aLayer) != 0
		plane := buildAgentORCAPlane3D(
			agent, other,
			aPos, aVel, aRadius,
			oPos, oVel, oRadius,
			cooperative,
			invTimeHorizon, invTimeStep,
		)
		s.planes3D = append(s.planes3D, plane)
	}

	result, failedPlane := linearProgram3D(s.planes3D, maxSpeed, prefVel, false)
	if failedPlane < len(s.planes3D) {
		hardObst := numObstPlanes
		if failedPlane < numObstPlanes {
			hardObst = 0
		}
		result, s.projPlanes3D = linearProgram4D(s.planes3D, hardObst, failedPlane, maxSpeed, result, s.projPlanes3D)
	}
	result = clampVec3(result, maxSpeed)
	if !isFinite64(result.x) || !isFinite64(result.y) || !isFinite64(result.z) {
		return Vec3{}
	}
	return fromVec3(result)
}

// antisymmetricRight3D returns a unit vector perpendicular to unit vector pHat such that
// antisymmetricRight3D(-pHat) == -antisymmetricRight3D(pHat). Two agents facing each other
// therefore receive exact opposite world-space deflection directions, breaking head-on deadlocks
// reciprocally across all 3 axes (including purely vertical approaches along Y).
func antisymmetricRight3D(pHat vec3) vec3 {
	ref := vec3{0, 1, 0}
	if math.Abs(pHat.y) >= 0.99 {
		ref = vec3{0, 0, 1}
	}
	r := pHat.cross(ref)
	rl := r.len()
	if rl > orcaEps {
		return r.scale(1 / rl)
	}
	return vec3{1, 0, 0}
}

func buildStaticSphereORCAPlane3D(relPos, agentVel vec3, combinedRadius, invTauObst, invTimeStep float64) orcaPlane3D {
	dSq := relPos.lenSq()
	rSq := combinedRadius * combinedRadius
	if dSq <= rSq {
		var n vec3
		var d float64
		if dSq > 1e-18 {
			d = math.Sqrt(dSq)
			n = relPos.scale(-1 / d)
		} else {
			n = vec3{1, 0, 0}
		}
		return orcaPlane3D{
			point:  n.scale((combinedRadius - d) * invTimeStep),
			normal: n,
		}
	}

	d := math.Sqrt(dSq)
	pHat := relPos.scale(1 / d)
	w := agentVel.sub(relPos.scale(invTauObst))
	wLenSq := w.lenSq()
	dot1 := w.dot(relPos)

	if (dot1 < 0 && dot1*dot1 > rSq*wLenSq) || wLenSq <= orcaEps*orcaEps {
		cutoffR := combinedRadius * invTauObst
		var wLen float64
		var unitW vec3
		if wLenSq > orcaEps*orcaEps {
			wLen = math.Sqrt(wLenSq)
			unitW = w.scale(1 / wLen)
		} else {
			unitW = pHat.scale(-1)
		}

		back := pHat.scale(-1)
		right := antisymmetricRight3D(pHat)
		backDot := unitW.dot(back)
		lat := unitW.dot(right)
		if wLen <= cutoffR+1e-6 && (wLen <= orcaEps || (backDot > 0.85 && lat > -0.05 && lat < 0.25)) {
			maxArc := math.Acos(min(combinedRadius/d, 1.0))
			biasAngle := min(0.25, 0.5*maxArc)
			if biasAngle > 1e-4 {
				sn, cs := math.Sincos(biasAngle)
				n := back.scale(cs).add(right.scale(sn))
				n = n.scale(1 / n.len())
				u := n.scale(cutoffR - w.dot(n))
				return orcaPlane3D{point: agentVel.add(u), normal: n}
			}
		}
		u := unitW.scale(cutoffR - wLen)
		return orcaPlane3D{point: agentVel.add(u), normal: unitW}
	}

	// Project onto the 3D cone surface with apex at origin, axis pHat, half-angle asin(R/d).
	leg := math.Sqrt(max(dSq-rSq, 0))
	sinPhi := combinedRadius / d
	cosPhi := leg / d
	perp := w.sub(pHat.scale(w.dot(pHat)))
	perpLen := perp.len()
	var perpHat vec3
	if perpLen > orcaEps {
		perpHat = perp.scale(1 / perpLen)
	} else {
		perpHat = antisymmetricRight3D(pHat)
	}
	normal := perpHat.scale(cosPhi).sub(pHat.scale(sinPhi))
	normal = normal.scale(1 / normal.len())
	return orcaPlane3D{point: vec3{}, normal: normal}
}

func buildObstacleORCAPlane3D(oc orcaObst3DCand, aPos, aVel vec3, aRadius, invTauObst, invTimeStep float64) (orcaPlane3D, bool) {
	switch oc.kind {
	case ORCAObstacle3DSphere:
		relPos := vec3{oc.ax, oc.ay, oc.az}.sub(aPos)
		return buildStaticSphereORCAPlane3D(relPos, aVel, aRadius+oc.radius, invTauObst, invTimeStep), true

	case ORCAObstacle3DCapsule:
		p1 := vec3{oc.ax, oc.ay, oc.az}
		p2 := vec3{oc.bx, oc.by, oc.bz}
		seg := p2.sub(p1)
		segLenSq := seg.lenSq()
		if segLenSq <= 1e-18 {
			return buildStaticSphereORCAPlane3D(p1.sub(aPos), aVel, aRadius+oc.radius, invTauObst, invTimeStep), true
		}
		closest, t := closestPointOnSegment3D(aPos, p1, p2)
		relPos := closest.sub(aPos)
		combR := aRadius + oc.radius
		if t <= 0 || t >= 1 {
			return buildStaticSphereORCAPlane3D(relPos, aVel, combR, invTauObst, invTimeStep), true
		}
		// Along cylinder shaft: solve VO in the plane perpendicular to segHat so agents slide
		// freely parallel to the capsule axis and curve cleanly around the cylindrical shaft.
		segHat := seg.scale(1 / math.Sqrt(segLenSq))
		dSq := relPos.lenSq()
		rSq := combR * combR
		if dSq <= rSq {
			var n vec3
			var d float64
			if dSq > 1e-18 {
				d = math.Sqrt(dSq)
				n = relPos.scale(-1 / d)
			} else {
				n = antisymmetricRight3D(segHat)
			}
			return orcaPlane3D{
				point:  n.scale((combR - d) * invTimeStep),
				normal: n,
			}, true
		}
		velPerp := aVel.sub(segHat.scale(aVel.dot(segHat)))
		d := math.Sqrt(dSq)
		pHat := relPos.scale(1 / d)
		w := velPerp.sub(relPos.scale(invTauObst))
		wLenSq := w.lenSq()
		dot1 := w.dot(relPos)
		if (dot1 < 0 && dot1*dot1 > rSq*wLenSq) || wLenSq <= orcaEps*orcaEps {
			cutoffR := combR * invTauObst
			var wLen float64
			var unitW vec3
			if wLenSq > orcaEps*orcaEps {
				wLen = math.Sqrt(wLenSq)
				unitW = w.scale(1 / wLen)
			} else {
				unitW = pHat.scale(-1)
			}
			back := pHat.scale(-1)
			tang := segHat.cross(pHat)
			if tl := tang.len(); tl > orcaEps {
				tang = tang.scale(1 / tl)
			}
			backDot := unitW.dot(back)
			lat := unitW.dot(tang)
			if wLen <= cutoffR+1e-6 && (wLen <= orcaEps || (backDot > 0.85 && lat > -0.05 && lat < 0.25)) {
				maxArc := math.Acos(min(combR/d, 1.0))
				biasAngle := min(0.25, 0.5*maxArc)
				if biasAngle > 1e-4 {
					sn, cs := math.Sincos(biasAngle)
					n := back.scale(cs).add(tang.scale(sn))
					n = n.scale(1 / n.len())
					u := n.scale(cutoffR - w.dot(n))
					return orcaPlane3D{point: velPerp.add(u), normal: n}, true
				}
			}
			u := unitW.scale(cutoffR - wLen)
			return orcaPlane3D{point: velPerp.add(u), normal: unitW}, true
		}
		leg := math.Sqrt(max(dSq-rSq, 0))
		sinPhi := combR / d
		cosPhi := leg / d
		perp := w.sub(pHat.scale(w.dot(pHat)))
		perp = perp.sub(segHat.scale(perp.dot(segHat)))
		perpLen := perp.len()
		var perpHat vec3
		if perpLen > orcaEps {
			perpHat = perp.scale(1 / perpLen)
		} else {
			perpHat = segHat.cross(pHat)
			if tl := perpHat.len(); tl > orcaEps {
				perpHat = perpHat.scale(1 / tl)
			} else {
				perpHat = antisymmetricRight3D(pHat)
			}
		}
		normal := perpHat.scale(cosPhi).sub(pHat.scale(sinPhi))
		normal = normal.scale(1 / normal.len())
		return orcaPlane3D{point: vec3{}, normal: normal}, true

	case ORCAObstacle3DAABB:
		bMin := vec3{oc.ax, oc.ay, oc.az}
		bMax := vec3{oc.bx, oc.by, oc.bz}
		cx := min(max(aPos.x, bMin.x), bMax.x)
		cy := min(max(aPos.y, bMin.y), bMax.y)
		cz := min(max(aPos.z, bMin.z), bMax.z)
		closest := vec3{cx, cy, cz}
		diff := aPos.sub(closest)
		dSq := diff.lenSq()
		if dSq <= 1e-18 {
			// Agent center is inside or on the AABB: push out through the nearest face.
			dxLo := aPos.x - bMin.x
			dxHi := bMax.x - aPos.x
			dyLo := aPos.y - bMin.y
			dyHi := bMax.y - aPos.y
			dzLo := aPos.z - bMin.z
			dzHi := bMax.z - aPos.z
			best := dxLo
			n := vec3{-1, 0, 0}
			if dxHi < best {
				best = dxHi
				n = vec3{1, 0, 0}
			}
			if dyLo < best {
				best = dyLo
				n = vec3{0, -1, 0}
			}
			if dyHi < best {
				best = dyHi
				n = vec3{0, 1, 0}
			}
			if dzLo < best {
				best = dzLo
				n = vec3{0, 0, -1}
			}
			if dzHi < best {
				best = dzHi
				n = vec3{0, 0, 1}
			}
			push := (best + aRadius) * invTimeStep
			return orcaPlane3D{point: n.scale(push), normal: n}, true
		}
		d := math.Sqrt(dSq)
		n := diff.scale(1 / d)
		gap := d - aRadius
		if gap <= 0 {
			return orcaPlane3D{point: n.scale((-gap) * invTimeStep), normal: n}, true
		}
		// Separating supporting hyperplane of the rounded AABB: v · n >= -gap / tauObst.
		return orcaPlane3D{point: n.scale(-gap * invTauObst), normal: n}, true
	default:
		return orcaPlane3D{}, false
	}
}

func buildAgentORCAPlane3D(
	agent, other ORCAAgent3D,
	aPos, aVel vec3, aRadius float64,
	oPos, oVel vec3, oRadius float64,
	cooperative bool,
	invTimeHorizon, invTimeStep float64,
) orcaPlane3D {
	relPos := oPos.sub(aPos)
	relVel := aVel.sub(oVel)
	dSq := relPos.lenSq()
	combinedRadius := aRadius + oRadius
	combinedRadiusSq := combinedRadius * combinedRadius

	var normal vec3
	var u vec3

	if dSq > combinedRadiusSq {
		// No current overlap.
		d := math.Sqrt(dSq)
		pHat := relPos.scale(1 / d)
		w := relVel.sub(relPos.scale(invTimeHorizon))
		wLenSq := w.lenSq()
		dot1 := w.dot(relPos)

		if (dot1 < 0 && dot1*dot1 > combinedRadiusSq*wLenSq) || wLenSq <= orcaEps*orcaEps {
			// Project onto the cutoff sphere of radius combinedRadius / timeHorizon.
			cutoffR := combinedRadius * invTimeHorizon
			var wLen float64
			var unitW vec3
			if wLenSq > orcaEps*orcaEps {
				wLen = math.Sqrt(wLenSq)
				unitW = w.scale(1 / wLen)
			} else {
				unitW = pHat.scale(-1)
			}

			// Deterministic antisymmetric 3D symmetry breaking for nearly head-on approaches
			// inside the cutoff sphere, staying strictly within the valid cutoff spherical cap.
			back := pHat.scale(-1)
			right := antisymmetricRight3D(pHat)
			backDot := unitW.dot(back)
			lat := unitW.dot(right)
			if wLen <= cutoffR+1e-6 && (wLen <= orcaEps || (backDot > 0.85 && lat > -0.05 && lat < 0.25)) {
				maxArc := math.Acos(min(combinedRadius/d, 1.0))
				biasAngle := min(0.25, 0.5*maxArc)
				if biasAngle > 1e-4 {
					sn, cs := math.Sincos(biasAngle)
					normal = back.scale(cs).add(right.scale(sn))
					normal = normal.scale(1 / normal.len())
					u = normal.scale(cutoffR - w.dot(normal))
				} else {
					normal = unitW
					u = unitW.scale(cutoffR - wLen)
				}
			} else {
				normal = unitW
				u = unitW.scale(cutoffR - wLen)
			}
		} else {
			// Project onto the 3D velocity obstacle cone surface.
			leg := math.Sqrt(max(dSq-combinedRadiusSq, 0))
			sinPhi := combinedRadius / d
			cosPhi := leg / d
			perp := w.sub(pHat.scale(w.dot(pHat)))
			perpLen := perp.len()
			var perpHat vec3
			if perpLen > orcaEps {
				perpHat = perp.scale(1 / perpLen)
			} else {
				perpHat = antisymmetricRight3D(pHat)
			}
			normal = perpHat.scale(cosPhi).sub(pHat.scale(sinPhi))
			normal = normal.scale(1 / normal.len())
			// Cone boundary passes through origin: shortest shift from relVel to tangent plane.
			u = normal.scale(-relVel.dot(normal))
		}
	} else {
		// Currently overlapping: resolve penetration over one time step dt.
		w := relVel.sub(relPos.scale(invTimeStep))
		wLen := w.len()
		var unitW vec3
		if wLen > orcaEps {
			unitW = w.scale(1 / wLen)
		} else if dSq > orcaEps*orcaEps {
			d := math.Sqrt(dSq)
			unitW = relPos.scale(-1 / d)
		} else {
			unitW = coincidentSeparationDir3D(agent, other)
		}
		normal = unitW
		u = unitW.scale(combinedRadius*invTimeStep - wLen)
	}

	var factor float64
	if !cooperative {
		factor = 1.0
	} else {
		resp := orcaResponsibility(agent.Priority, other.Priority)
		if u.dot(normal) >= 0 {
			factor = resp
		} else {
			factor = min(max(1.0-resp, 0.1), 0.9)
		}
	}

	return orcaPlane3D{
		point:  aVel.add(u.scale(factor)),
		normal: normal,
	}
}

// coincidentSeparationDir3D returns an antisymmetric 3D unit vector for two agents occupying
// the exact same position and velocity, independent of input slice order.
func coincidentSeparationDir3D(a, b ORCAAgent3D) vec3 {
	if a.ID != b.ID {
		lo, hi := a.ID, b.ID
		sign := 1.0
		if a.ID > b.ID {
			lo, hi = b.ID, a.ID
			sign = -1.0
		}
		h := lo*0x9e3779b97f4a7c15 ^ hi*0xbf58476d1ce4e5b9
		h ^= h >> 30
		h *= 0xbf58476d1ce4e5b9
		h ^= h >> 27
		// Uniformly distributed point on unit sphere via azimuth + cosine elevation.
		az := (float64(h&0xFFFF) / 65536.0) * 2 * math.Pi
		cosEl := (float64((h>>16)&0xFFFF)/65535.0)*2.0 - 1.0
		sinEl := math.Sqrt(max(1.0-cosEl*cosEl, 0))
		sn, cs := math.Sincos(az)
		return vec3{sinEl * cs * sign, cosEl * sign, sinEl * sn * sign}
	}
	if a.PrefVel.X != b.PrefVel.X {
		if a.PrefVel.X < b.PrefVel.X {
			return vec3{-1, 0, 0}
		}
		return vec3{1, 0, 0}
	}
	if a.PrefVel.Y != b.PrefVel.Y {
		if a.PrefVel.Y < b.PrefVel.Y {
			return vec3{0, -1, 0}
		}
		return vec3{0, 1, 0}
	}
	if a.PrefVel.Z != b.PrefVel.Z {
		if a.PrefVel.Z < b.PrefVel.Z {
			return vec3{0, 0, -1}
		}
		return vec3{0, 0, 1}
	}
	return vec3{1, 0, 0}
}

// linearProgram1D solves the 1D LP along line (within sphere of radius) subject to planes[:planeNo].
func linearProgram1D(planes []orcaPlane3D, planeNo int, line orcaLine3D, radius float64, optVel vec3, directionOpt bool) (vec3, bool) {
	dotProduct := line.point.dot(line.dir)
	discriminant := dotProduct*dotProduct + radius*radius - line.point.lenSq()
	if discriminant < 0 {
		return vec3{}, false
	}
	sqrtDisc := math.Sqrt(discriminant)
	tLeft := -dotProduct - sqrtDisc
	tRight := -dotProduct + sqrtDisc

	for i := range planeNo {
		numer := planes[i].point.sub(line.point).dot(planes[i].normal)
		denom := line.dir.dot(planes[i].normal)
		if math.Abs(denom) <= orcaEps {
			if numer > orcaEps {
				return vec3{}, false
			}
			continue
		}
		t := numer / denom
		if denom > 0 {
			tLeft = max(tLeft, t)
		} else {
			tRight = min(tRight, t)
		}
		if tLeft > tRight+orcaEps {
			return vec3{}, false
		}
	}
	if tLeft > tRight {
		mid := 0.5 * (tLeft + tRight)
		tLeft, tRight = mid, mid
	}

	if directionOpt {
		if optVel.dot(line.dir) > 0 {
			return line.point.add(line.dir.scale(tRight)), true
		}
		return line.point.add(line.dir.scale(tLeft)), true
	}
	t := line.dir.dot(optVel.sub(line.point))
	t = min(max(t, tLeft), tRight)
	return line.point.add(line.dir.scale(t)), true
}

// linearProgram2D solves the 2D LP restricted to plane planes[planeNo] intersected with the
// speed sphere of radius and prior half-spaces planes[:planeNo].
func linearProgram2D(planes []orcaPlane3D, planeNo int, radius float64, optVel vec3, directionOpt bool) (vec3, bool) {
	p := planes[planeNo]
	planeDist := p.point.dot(p.normal)
	planeDistSq := planeDist * planeDist
	radiusSq := radius * radius
	if planeDistSq > radiusSq+orcaEps {
		return vec3{}, false
	}

	planeRadiusSq := max(radiusSq-planeDistSq, 0)
	planeRadius := math.Sqrt(planeRadiusSq)
	planeCenter := p.normal.scale(planeDist)

	var result vec3
	if directionOpt {
		proj := optVel.sub(p.normal.scale(optVel.dot(p.normal)))
		projLenSq := proj.lenSq()
		if projLenSq > orcaEps*orcaEps {
			result = planeCenter.add(proj.scale(planeRadius / math.Sqrt(projLenSq)))
		} else {
			result = planeCenter
		}
	} else {
		optOnPlane := optVel.add(p.normal.scale(p.point.sub(optVel).dot(p.normal)))
		diff := optOnPlane.sub(planeCenter)
		diffLenSq := diff.lenSq()
		if diffLenSq > planeRadiusSq {
			result = planeCenter.add(diff.scale(planeRadius / math.Sqrt(diffLenSq)))
		} else {
			result = optOnPlane
		}
	}

	for i := range planeNo {
		q := planes[i]
		if q.point.sub(result).dot(q.normal) > orcaEps {
			crossVec := q.normal.cross(p.normal)
			crossLenSq := crossVec.lenSq()
			if crossLenSq <= orcaEps*orcaEps {
				// Parallel planes: since result lies on p and violates q, p is wholly infeasible for q.
				return vec3{}, false
			}
			lineDir := crossVec.scale(1 / math.Sqrt(crossLenSq))
			lineNormal := lineDir.cross(p.normal)
			denom := lineNormal.dot(q.normal)
			if math.Abs(denom) <= orcaEps {
				return vec3{}, false
			}
			t := q.point.sub(p.point).dot(q.normal) / denom
			linePoint := p.point.add(lineNormal.scale(t))

			res, ok := linearProgram1D(planes, i, orcaLine3D{point: linePoint, dir: lineDir}, radius, optVel, directionOpt)
			if !ok {
				return vec3{}, false
			}
			result = res
		}
	}
	return result, true
}

// linearProgram3D solves the 3D LP over all half-space planes within the speed sphere of radius.
// Returns the optimal velocity and len(planes) on success, or the partial velocity and the index
// of the first failing plane when the half-space intersection is empty.
func linearProgram3D(planes []orcaPlane3D, radius float64, optVel vec3, directionOpt bool) (vec3, int) {
	var result vec3
	if directionOpt {
		result = optVel.scale(radius)
	} else if optVel.lenSq() > radius*radius {
		result = optVel.scale(radius / optVel.len())
	} else {
		result = optVel
	}

	for i := range planes {
		if planes[i].point.sub(result).dot(planes[i].normal) > orcaEps {
			tempResult := result
			res, ok := linearProgram2D(planes, i, radius, optVel, directionOpt)
			if !ok {
				return tempResult, i
			}
			result = res
		}
	}
	return result, len(planes)
}

// linearProgram4D is the RVO2-3D 4D-projection fallback when linearProgram3D fails at beginPlane:
// it finds the velocity within the speed sphere that minimizes maximum penetration across agent
// half-spaces while keeping planes[:numObstPlanes] as hard constraints.
func linearProgram4D(planes []orcaPlane3D, numObstPlanes, beginPlane int, radius float64, result vec3, projBuf []orcaPlane3D) (vec3, []orcaPlane3D) {
	distance := 0.0
	for i := beginPlane; i < len(planes); i++ {
		penetration := planes[i].point.sub(result).dot(planes[i].normal)
		if penetration <= distance+orcaEps {
			continue
		}
		projBuf = append(projBuf[:0], planes[:numObstPlanes]...)
		for j := numObstPlanes; j < i; j++ {
			crossVec := planes[i].normal.cross(planes[j].normal)
			crossLenSq := crossVec.lenSq()
			var pt vec3
			if crossLenSq <= orcaEps*orcaEps {
				if planes[i].normal.dot(planes[j].normal) > 0 {
					continue
				}
				pt = planes[i].point.add(planes[j].point).scale(0.5)
			} else {
				lineDir := crossVec.scale(1 / math.Sqrt(crossLenSq))
				lineNormal := lineDir.cross(planes[i].normal)
				denom := lineNormal.dot(planes[j].normal)
				if math.Abs(denom) <= orcaEps {
					if planes[i].normal.dot(planes[j].normal) > 0 {
						continue
					}
					pt = planes[i].point.add(planes[j].point).scale(0.5)
				} else {
					t := planes[j].point.sub(planes[i].point).dot(planes[j].normal) / denom
					pt = planes[i].point.add(lineNormal.scale(t))
				}
			}
			diff := planes[j].normal.sub(planes[i].normal)
			dl := diff.len()
			if dl <= orcaEps {
				continue
			}
			projBuf = append(projBuf, orcaPlane3D{
				point:  pt,
				normal: diff.scale(1 / dl),
			})
		}

		// Maximize velocity along planes[i].normal (minimizing penetration into planes[i]).
		if res, fail := linearProgram3D(projBuf, radius, planes[i].normal, true); fail >= len(projBuf) {
			result = res
		}
		distance = planes[i].point.sub(result).dot(planes[i].normal)
	}
	return result, projBuf
}

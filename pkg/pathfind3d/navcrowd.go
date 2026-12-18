package pathfind3d

import (
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const (
	defaultNavCrowdSeparationIterations3D = 4
	// sepMaxGridCoord3D caps scaled cell coordinates so floor((pos +/- radius) * invCell)
	// and maxC - minC + 1 never overflow signed 32-bit or 64-bit int on any architecture.
	sepMaxGridCoord3D = 5e8
)

// NavCrowdConfig configures a 3D NavCrowd that drives pathfind3d.NavAgent corridors through
// cached local navmesh boundary obstacles, XZ-plane ORCA local avoidance, and surface-constrained
// overlap separation. Zero or non-finite fields use sensible defaults.
type NavCrowdConfig struct {
	// Group configures budgeted and staggered full A* replanning across crowd agents.
	Group NavAgentGroupConfig
	// ORCA configures velocity-obstacle local avoidance against neighbors and boundary edges.
	// When ORCA.MaxVerticalDist is <= 0, it inherits VerticalSeparation so vertically stacked
	// floors (such as a bridge over a hallway) do not avoid one another.
	ORCA ai.ORCAConfig
	// BoundaryRadius is the horizontal distance around each agent within which impassable
	// navmesh edges are collected as static ORCA obstacles. When <= 0 or non-finite, a
	// conservative radius is derived per agent from its Radius, MaxSpeed, and ORCA.TimeHorizonObst.
	BoundaryRadius float32
	// BoundaryRefreshDist is how far an agent may move horizontally before its cached local
	// boundary segments are re-collected (mesh or tile revisions always trigger an immediate refresh).
	// Defaults to 0.25 * effective BoundaryRadius when <= 0 or non-finite.
	BoundaryRefreshDist float32
	// VerticalSeparation is the maximum vertical (Y) distance within which two 3D agents avoid
	// and separate from each other. Defaults to 2.0 when <= 0 or non-finite.
	VerticalSeparation float32
	// SeparationIterations caps the post-move surface separation passes used to resolve
	// residual agent-agent overlaps after ORCA integration. Defaults to 4 when <= 0.
	SeparationIterations int
	// DisableSeparation disables the post-move overlap separation pass when true.
	DisableSeparation bool
	// StaticObstacles holds optional extra 3D obstacle wall segments avoided by every crowd agent
	// in addition to its local navmesh boundary.
	StaticObstacles []ai.ORCAObstacle3D
}

// NavCrowdAgentOptions configures per-agent ORCA avoidance parameters inside a 3D NavCrowd.
type NavCrowdAgentOptions struct {
	// Priority controls reciprocal avoidance responsibility. Higher-priority agents yield
	// less to lower-priority agents; equal priorities split avoidance 50/50. Negative or
	// non-finite values are treated as 0.
	Priority float32
	// Stationary marks an agent holding its position: it outputs zero velocity and forces
	// avoiding neighbors to take full responsibility for steering around it.
	Stationary bool
	// Layer is a bitmask of avoidance layers this agent occupies (0 defaults to ai.ORCALayerDefault).
	Layer uint32
	// Mask is a bitmask of avoidance layers this agent avoids (0 defaults to ai.ORCAMaskAll).
	Mask uint32
}

type navCrowdEntry struct {
	agent         *NavAgent
	id            uint64
	opts          NavCrowdAgentOptions
	boundary      []ai.ORCAObstacle3D
	boundaryPos   math3d.Vec3
	boundaryRev   uint64
	boundaryValid bool
}

// NavCrowd owns a group of 3D pathfind3d.NavAgents on plain NavMeshes or dynamic TiledNavMeshes.
// On each Step it validates and replans corridors within the group's budget, refreshes each
// agent's cached local navmesh boundary segments when needed, solves deterministic XZ ORCA
// velocities against nearby same-level agents and boundary walls, advances every agent along
// the 3D navmesh surface (tracking exact elevation on ramps and stacked floors), and resolves
// residual overlaps without leaving the mesh.
//
// NavCrowd is deterministic on fixed steps, performs zero heap allocations per step after
// warm-up, and is not safe for concurrent use.
type NavCrowd struct {
	cfg             NavCrowdConfig
	group           *NavAgentGroup
	solver          ai.ORCASolver
	entries         []navCrowdEntry
	nextID          uint64
	staticObstacles []ai.ORCAObstacle3D

	// Per-step scratch buffers reused across calls.
	orcaAgents  []ai.ORCAAgent3D
	solvedVels  []math3d.Vec3
	segScratch  []NavBoundarySegment
	obstScratch []ai.ORCAObstacle3D

	// Separation spatial hash and displacement buffers.
	sepCellSize     float64
	sepInvCell      float64
	sepMask         uint32
	sepGridOverflow bool
	sepBuckets      []int32
	sepNext         []int32
	sepTouched      []int32
	sepStamp        []uint32
	sepQueryStamp   uint32
	sepPos          []math3d.Vec3
	sepRadii        []float64
	sepDisp         [][2]float64
}

func sanitizeNavCrowdConfig(cfg NavCrowdConfig) NavCrowdConfig {
	if !(cfg.VerticalSeparation > 0) || !isFinite32(cfg.VerticalSeparation) {
		cfg.VerticalSeparation = defaultVerticalTolerance
	}
	if !(cfg.ORCA.MaxVerticalDist > 0) || !isFinite32(cfg.ORCA.MaxVerticalDist) {
		cfg.ORCA.MaxVerticalDist = cfg.VerticalSeparation
	}
	var tmp ai.ORCASolver
	tmp.SetConfig(cfg.ORCA)
	cfg.ORCA = tmp.Config()
	if !(cfg.BoundaryRadius > 0) || !isFinite32(cfg.BoundaryRadius) {
		cfg.BoundaryRadius = 0
	}
	if !(cfg.BoundaryRefreshDist > 0) || !isFinite32(cfg.BoundaryRefreshDist) {
		cfg.BoundaryRefreshDist = 0
	}
	if cfg.SeparationIterations <= 0 {
		cfg.SeparationIterations = defaultNavCrowdSeparationIterations3D
	}
	return cfg
}

func sanitizeNavCrowdAgentOptions(opts NavCrowdAgentOptions) NavCrowdAgentOptions {
	if !isFinite32(opts.Priority) || opts.Priority < 0 {
		opts.Priority = 0
	}
	return opts
}

// NewNavCrowd creates a 3D NavCrowd configured with cfg.
func NewNavCrowd(cfg NavCrowdConfig) *NavCrowd {
	scfg := sanitizeNavCrowdConfig(cfg)
	var staticObs []ai.ORCAObstacle3D
	if len(cfg.StaticObstacles) > 0 {
		staticObs = slices.Clone(cfg.StaticObstacles)
	}
	scfg.StaticObstacles = nil
	c := &NavCrowd{
		cfg:             scfg,
		group:           NewNavAgentGroup(cfg.Group),
		staticObstacles: staticObs,
	}
	c.solver.SetConfig(scfg.ORCA)
	return c
}

// Config returns the crowd's effective configuration with defaults applied.
func (c *NavCrowd) Config() NavCrowdConfig {
	if c == nil {
		return sanitizeNavCrowdConfig(NavCrowdConfig{})
	}
	out := c.cfg
	if len(c.staticObstacles) > 0 {
		out.StaticObstacles = slices.Clone(c.staticObstacles)
	}
	return out
}

// Add creates a 3D NavAgent on mesh, registers it in the crowd with default avoidance options,
// and returns it.
func (c *NavCrowd) Add(mesh *NavMesh, pos math3d.Vec3, cfg NavAgentConfig) *NavAgent {
	return c.AddWithOptions(mesh, pos, cfg, NavCrowdAgentOptions{})
}

// AddWithOptions creates a 3D NavAgent on mesh, registers it in the crowd with opts, and returns it.
func (c *NavCrowd) AddWithOptions(mesh *NavMesh, pos math3d.Vec3, cfg NavAgentConfig, opts NavCrowdAgentOptions) *NavAgent {
	a := NewNavAgent(mesh, pos, cfg)
	if c != nil {
		c.AddAgent(a, opts)
	}
	return a
}

// AddTiled creates a 3D NavAgent on a dynamic TiledNavMesh, registers it in the crowd with
// default avoidance options, and returns it.
func (c *NavCrowd) AddTiled(mesh *TiledNavMesh, pos math3d.Vec3, cfg NavAgentConfig) *NavAgent {
	return c.AddTiledWithOptions(mesh, pos, cfg, NavCrowdAgentOptions{})
}

// AddTiledWithOptions creates a 3D NavAgent on a dynamic TiledNavMesh, registers it in the crowd
// with opts, and returns it.
func (c *NavCrowd) AddTiledWithOptions(mesh *TiledNavMesh, pos math3d.Vec3, cfg NavAgentConfig, opts NavCrowdAgentOptions) *NavAgent {
	a := NewNavAgentTiled(mesh, pos, cfg)
	if c != nil {
		c.AddAgent(a, opts)
	}
	return a
}

// AddAgent attaches an existing 3D NavAgent to the crowd with opts. Calling AddAgent for an
// agent already owned by this crowd updates its options without duplicating it.
func (c *NavCrowd) AddAgent(a *NavAgent, opts NavCrowdAgentOptions) {
	if c == nil || a == nil {
		return
	}
	opts = sanitizeNavCrowdAgentOptions(opts)
	for i := range c.entries {
		if c.entries[i].agent == a {
			c.entries[i].opts = opts
			return
		}
	}
	c.nextID++
	c.group.AddAgent(a)
	c.entries = append(c.entries, navCrowdEntry{
		agent: a,
		id:    c.nextID,
		opts:  opts,
	})
}

// Remove detaches a from the crowd while preserving deterministic ordering of remaining agents.
// Returns false if a is nil or not in the crowd (safe to call repeatedly).
func (c *NavCrowd) Remove(a *NavAgent) bool {
	if c == nil || a == nil {
		return false
	}
	idx := -1
	for i := range c.entries {
		if c.entries[i].agent == a {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}
	c.group.Remove(a)
	c.entries = slices.Delete(c.entries, idx, idx+1)
	return true
}

// SetAgentOptions updates the ORCA avoidance options for an agent in the crowd.
func (c *NavCrowd) SetAgentOptions(a *NavAgent, opts NavCrowdAgentOptions) bool {
	if c == nil || a == nil {
		return false
	}
	opts = sanitizeNavCrowdAgentOptions(opts)
	for i := range c.entries {
		if c.entries[i].agent == a {
			c.entries[i].opts = opts
			return true
		}
	}
	return false
}

// AgentOptions returns the ORCA avoidance options for an agent in the crowd.
func (c *NavCrowd) AgentOptions(a *NavAgent) (NavCrowdAgentOptions, bool) {
	if c == nil || a == nil {
		return NavCrowdAgentOptions{}, false
	}
	for i := range c.entries {
		if c.entries[i].agent == a {
			return c.entries[i].opts, true
		}
	}
	return NavCrowdAgentOptions{}, false
}

// SetStaticObstacles replaces the extra static 3D obstacle segments avoided by every crowd agent.
func (c *NavCrowd) SetStaticObstacles(obstacles []ai.ORCAObstacle3D) {
	if c == nil {
		return
	}
	if len(obstacles) == 0 {
		c.staticObstacles = c.staticObstacles[:0]
		return
	}
	c.staticObstacles = append(c.staticObstacles[:0], obstacles...)
}

// Agents returns the crowd's agents in deterministic registration order.
func (c *NavCrowd) Agents() []*NavAgent {
	if c == nil {
		return nil
	}
	return c.group.Agents()
}

// Len returns the number of agents in the crowd.
func (c *NavCrowd) Len() int {
	if c == nil {
		return 0
	}
	return len(c.entries)
}

// Steps returns the number of times Step has advanced this crowd.
func (c *NavCrowd) Steps() uint64 {
	if c == nil {
		return 0
	}
	return c.group.Steps()
}

// LastStepReplans returns how many full A* replans executed during the most recent Step.
func (c *NavCrowd) LastStepReplans() int {
	if c == nil {
		return 0
	}
	return c.group.LastStepReplans()
}

// TotalReplans returns the cumulative number of full A* replans executed across all Steps.
func (c *NavCrowd) TotalReplans() int {
	if c == nil {
		return 0
	}
	return c.group.TotalReplans()
}

// Close releases tile watchers on all crowd agents and clears the crowd. Safe to call repeatedly.
func (c *NavCrowd) Close() {
	if c == nil {
		return
	}
	for i := range c.entries {
		a := c.entries[i].agent
		c.group.Remove(a)
		a.Close()
	}
	clear(c.entries)
	c.entries = c.entries[:0]
}

func (c *NavCrowd) effectiveBoundaryRadius(acfg NavAgentConfig) float32 {
	if c.cfg.BoundaryRadius > 0 {
		return c.cfg.BoundaryRadius
	}
	r := float64(acfg.Radius)
	sp := float64(acfg.MaxSpeed)
	tau := float64(c.cfg.ORCA.TimeHorizonObst)
	br := max(r*4, r+sp*tau)
	if math.IsNaN(br) || math.IsInf(br, 0) || br <= 0 {
		return 2
	}
	return float32(br)
}

func (c *NavCrowd) effectiveRefreshDist(boundaryRadius float32) float64 {
	if c.cfg.BoundaryRefreshDist > 0 {
		return float64(c.cfg.BoundaryRefreshDist)
	}
	return float64(boundaryRadius) * 0.25
}

// Step advances the entire 3D crowd by dt: validates corridors and executes budgeted replans,
// refreshes cached local navmesh boundaries as agents move or meshes change, solves XZ ORCA
// velocities against same-level neighbors and boundary segments in deterministic order, moves
// agents along the 3D navmesh surface, and resolves any residual overlaps on the surface.
func (c *NavCrowd) Step(dt time.Duration) {
	if c == nil || dt <= 0 {
		return
	}
	c.group.PrepareStep(dt)
	n := len(c.entries)
	if n == 0 {
		return
	}

	if cap(c.orcaAgents) < n {
		c.orcaAgents = make([]ai.ORCAAgent3D, n)
	} else {
		c.orcaAgents = c.orcaAgents[:n]
	}
	if cap(c.solvedVels) < n {
		c.solvedVels = make([]math3d.Vec3, n)
	} else {
		c.solvedVels = c.solvedVels[:n]
	}

	// Phase 1: refresh cached local boundary segments and assemble ORCA agent snapshots.
	for i := range c.entries {
		e := &c.entries[i]
		a := e.agent
		acfg := a.Config()
		pos := a.Pos()
		vel := a.Vel()
		state := a.State()
		_, traversing := a.TraversingLink()

		bRadius := c.effectiveBoundaryRadius(acfg)
		refreshDist := c.effectiveRefreshDist(bRadius)
		rev := a.MeshRevision()
		dx := float64(pos.X - e.boundaryPos.X)
		dz := float64(pos.Z - e.boundaryPos.Z)
		dy := math.Abs(float64(pos.Y - e.boundaryPos.Y))
		if !e.boundaryValid || e.boundaryRev != rev || !(dx*dx+dz*dz <= refreshDist*refreshDist) || !(dy <= float64(c.cfg.VerticalSeparation)*0.5) {
			collectRadius64 := float64(bRadius) + refreshDist
			var collectRadius float32
			if collectRadius64 >= math.MaxFloat32 {
				collectRadius = math.MaxFloat32
			} else {
				collectRadius = float32(collectRadius64)
			}
			c.segScratch = a.CollectBoundarySegments(c.segScratch, collectRadius)
			e.boundary = e.boundary[:0]
			for j := range c.segScratch {
				seg := c.segScratch[j]
				e.boundary = append(e.boundary, ai.ORCAObstacle3D{
					A:     ai.Vec3(seg.A),
					B:     ai.Vec3(seg.B),
					Layer: ai.ORCAMaskAll,
				})
			}
			e.boundaryPos = pos
			e.boundaryRev = rev
			e.boundaryValid = true
		}

		des := a.DesiredVelocityWithClearance(acfg.Radius)
		stationary := e.opts.Stationary || state != NavAgentMoving || traversing || (des.X == 0 && des.Z == 0)
		c.orcaAgents[i] = ai.ORCAAgent3D{
			ID:         e.id,
			Pos:        ai.Vec3(pos),
			Vel:        ai.Vec3(vel),
			PrefVel:    ai.Vec3(des),
			Radius:     acfg.Radius,
			MaxSpeed:   acfg.MaxSpeed,
			Priority:   e.opts.Priority,
			Stationary: stationary,
			Layer:      e.opts.Layer,
			Mask:       e.opts.Mask,
		}
	}

	// Phase 2: build the ORCA spatial hash once and solve every agent deterministically.
	c.solver.PrepareXZ(c.orcaAgents)
	hasStatic := len(c.staticObstacles) > 0
	for i := range c.entries {
		if c.orcaAgents[i].Stationary {
			c.solvedVels[i] = math3d.Vec3{}
			continue
		}
		obs := c.entries[i].boundary
		if hasStatic {
			c.obstScratch = append(c.obstScratch[:0], obs...)
			c.obstScratch = append(c.obstScratch, c.staticObstacles...)
			obs = c.obstScratch
		}
		v := c.solver.SolveIndexXZ(i, obs, dt)
		c.solvedVels[i] = math3d.Vec3{X: v.X, Y: 0, Z: v.Z}
	}

	// Phase 3: integrate acceleration and move along the 3D navmesh surface.
	c.group.MoveWithVelocities(c.solvedVels, dt)

	// Phase 4: resolve any residual overlaps strictly along the 3D navmesh surface.
	if !c.cfg.DisableSeparation && n > 1 {
		c.separateAgents()
	}
}

func nextPow2Crowd3D(n int) int {
	p := 1
	for p < n {
		p <<= 1
	}
	return p
}

func hashCellCrowd3D(cx, cz int, mask uint32) uint32 {
	h := uint32(cx)*0x9e3779b1 ^ uint32(cz)*0x85ebca77
	h ^= h >> 16
	return h & mask
}

func effectiveCrowdLayer3D(layer uint32) uint32 {
	if layer == 0 {
		return ai.ORCALayerDefault
	}
	return layer
}

func effectiveCrowdMask3D(mask uint32) uint32 {
	if mask == 0 {
		return ai.ORCAMaskAll
	}
	return mask
}

func crowdResponsibility3D(pA, pB float32) float64 {
	a := float64(pA)
	b := float64(pB)
	if math.IsNaN(a) || math.IsInf(a, 0) || a < 0 {
		a = 0
	}
	if math.IsNaN(b) || math.IsInf(b, 0) || b < 0 {
		b = 0
	}
	if a == b {
		return 0.5
	}
	sum := a + b
	if sum <= 0 {
		return 0.5
	}
	return b / sum
}

func coincidentDirCrowd3D(idA, idB uint64) (float64, float64) {
	lo, hi := idA, idB
	sign := 1.0
	if idA > idB {
		lo, hi = idB, idA
		sign = -1.0
	}
	h := lo*0x9e3779b97f4a7c15 ^ hi*0xbf58476d1ce4e5b9
	h ^= h >> 30
	h *= 0xbf58476d1ce4e5b9
	h ^= h >> 27
	angle := float64(h&0xffff) / 65536.0 * (2 * math.Pi)
	sn, cs := math.Sincos(angle)
	return cs * sign, sn * sign
}

func (c *NavCrowd) initSepBuckets(minBuckets int) {
	size := nextPow2Crowd3D(max(minBuckets, 64))
	c.sepBuckets = make([]int32, size)
	for i := range c.sepBuckets {
		c.sepBuckets[i] = -1
	}
	c.sepStamp = make([]uint32, size)
	c.sepMask = uint32(size - 1)
	c.sepTouched = c.sepTouched[:0]
	c.sepQueryStamp = 0
}

func (c *NavCrowd) rebuildSepGrid(n int, cellSize float64) {
	c.sepCellSize = cellSize
	c.sepInvCell = 1.0 / cellSize
	c.sepGridOverflow = false
	needBuckets := n * 2
	if len(c.sepBuckets) == 0 || needBuckets > len(c.sepBuckets) {
		c.initSepBuckets(needBuckets)
	} else {
		for _, b := range c.sepTouched {
			c.sepBuckets[b] = -1
		}
		c.sepTouched = c.sepTouched[:0]
	}
	if cap(c.sepNext) < n {
		c.sepNext = make([]int32, n)
	} else {
		c.sepNext = c.sepNext[:n]
	}
	if cap(c.sepTouched) < n {
		c.sepTouched = make([]int32, 0, n)
	}
	for i := n - 1; i >= 0; i-- {
		p := c.sepPos[i]
		if !isFiniteVec3(p) {
			continue
		}
		fx := float64(p.X) * c.sepInvCell
		fz := float64(p.Z) * c.sepInvCell
		if math.IsNaN(fx) || math.IsInf(fx, 0) || math.IsNaN(fz) || math.IsInf(fz, 0) ||
			math.Abs(fx) > sepMaxGridCoord3D || math.Abs(fz) > sepMaxGridCoord3D {
			c.sepGridOverflow = true
			return
		}
		cx := int(math.Floor(fx))
		cz := int(math.Floor(fz))
		b := hashCellCrowd3D(cx, cz, c.sepMask)
		head := c.sepBuckets[b]
		if head == -1 {
			c.sepTouched = append(c.sepTouched, int32(b))
		}
		c.sepNext[i] = head
		c.sepBuckets[b] = int32(i)
	}
}

func (c *NavCrowd) accumulateSeparationPair(i, j int, posI math3d.Vec3, px, pz, rI, maxVert float64, ei *navCrowdEntry, layerI, maskI uint32) bool {
	rJ := c.sepRadii[j]
	if rJ <= 0 {
		return false
	}
	posJ := c.sepPos[j]
	if !isFiniteVec3(posJ) {
		return false
	}
	ej := &c.entries[j]
	if _, trav := ej.agent.TraversingLink(); trav {
		return false
	}
	layerJ := effectiveCrowdLayer3D(ej.opts.Layer)
	maskJ := effectiveCrowdMask3D(ej.opts.Mask)
	iAvoidsJ := (maskI & layerJ) != 0
	jAvoidsI := (maskJ & layerI) != 0
	if !iAvoidsJ && !jAvoidsI {
		return false
	}

	if maxVert > 0 && math.Abs(float64(posJ.Y-posI.Y)) > maxVert {
		return false
	}
	dx := float64(posJ.X) - px
	dz := float64(posJ.Z) - pz
	minDist := rI + rJ
	dSq := dx*dx + dz*dz
	if !(dSq < minDist*minDist) {
		return false
	}

	var nx, nz, pen float64
	if dSq > 1e-12 {
		d := math.Sqrt(dSq)
		nx, nz = dx/d, dz/d
		pen = minDist - d
	} else {
		nx, nz = coincidentDirCrowd3D(ei.id, ej.id)
		pen = minDist
	}

	iMov := !ei.opts.Stationary && iAvoidsJ
	jMov := !ej.opts.Stationary && jAvoidsI
	if !iMov && !jMov {
		return true
	}
	var wI, wJ float64
	if !iMov {
		wJ = 1
	} else if !jMov {
		wI = 1
	} else {
		wI = crowdResponsibility3D(ei.opts.Priority, ej.opts.Priority)
		wJ = 1 - wI
	}

	c.sepDisp[i][0] -= nx * pen * wI
	c.sepDisp[i][1] -= nz * pen * wI
	c.sepDisp[j][0] += nx * pen * wJ
	c.sepDisp[j][1] += nz * pen * wJ
	return true
}

func (c *NavCrowd) separateAgents() {
	n := len(c.entries)
	if cap(c.sepPos) < n {
		c.sepPos = make([]math3d.Vec3, n)
	} else {
		c.sepPos = c.sepPos[:n]
	}
	if cap(c.sepRadii) < n {
		c.sepRadii = make([]float64, n)
	} else {
		c.sepRadii = c.sepRadii[:n]
	}
	if cap(c.sepDisp) < n {
		c.sepDisp = make([][2]float64, n)
	} else {
		c.sepDisp = c.sepDisp[:n]
	}

	maxRadius := 0.0
	for i := range c.entries {
		r := float64(c.orcaAgents[i].Radius)
		if !(r > 0) || math.IsNaN(r) || math.IsInf(r, 0) {
			r = 0
		}
		c.sepRadii[i] = r
		if r > maxRadius {
			maxRadius = r
		}
	}
	if maxRadius <= 0 {
		return
	}
	cellSize := max(2*maxRadius, 1e-3)
	iters := c.cfg.SeparationIterations
	maxVert := float64(c.cfg.VerticalSeparation)

	for iter := 0; iter < iters; iter++ {
		for i := range c.entries {
			c.sepPos[i] = c.entries[i].agent.Pos()
		}
		clear(c.sepDisp)
		c.rebuildSepGrid(n, cellSize)

		anyOverlap := false
		for i := range c.entries {
			rI := c.sepRadii[i]
			if rI <= 0 {
				continue
			}
			ei := &c.entries[i]
			if _, trav := ei.agent.TraversingLink(); trav {
				continue
			}
			posI := c.sepPos[i]
			if !isFiniteVec3(posI) {
				continue
			}
			px, pz := float64(posI.X), float64(posI.Z)
			layerI := effectiveCrowdLayer3D(ei.opts.Layer)
			maskI := effectiveCrowdMask3D(ei.opts.Mask)
			searchR := rI + maxRadius
			if c.sepGridOverflow ||
				math.Abs(px)*c.sepInvCell > sepMaxGridCoord3D ||
				math.Abs(pz)*c.sepInvCell > sepMaxGridCoord3D ||
				searchR*c.sepInvCell > sepMaxGridCoord3D {
				for j := i + 1; j < n; j++ {
					if c.accumulateSeparationPair(i, j, posI, px, pz, rI, maxVert, ei, layerI, maskI) {
						anyOverlap = true
					}
				}
				continue
			}
			minCX := int(math.Floor((px - searchR) * c.sepInvCell))
			maxCX := int(math.Floor((px + searchR) * c.sepInvCell))
			minCZ := int(math.Floor((pz - searchR) * c.sepInvCell))
			maxCZ := int(math.Floor((pz + searchR) * c.sepInvCell))

			c.sepQueryStamp++
			if c.sepQueryStamp == 0 {
				clear(c.sepStamp)
				c.sepQueryStamp = 1
			}
			stamp := c.sepQueryStamp

			for cz := minCZ; cz <= maxCZ; cz++ {
				for cx := minCX; cx <= maxCX; cx++ {
					b := hashCellCrowd3D(cx, cz, c.sepMask)
					if c.sepStamp[b] == stamp {
						continue
					}
					c.sepStamp[b] = stamp
					for idx := c.sepBuckets[b]; idx != -1; idx = c.sepNext[idx] {
						j := int(idx)
						if j <= i {
							continue
						}
						if c.accumulateSeparationPair(i, j, posI, px, pz, rI, maxVert, ei, layerI, maskI) {
							anyOverlap = true
						}
					}
				}
			}
		}

		if !anyOverlap {
			break
		}
		for i := range c.entries {
			dx, dz := c.sepDisp[i][0], c.sepDisp[i][1]
			if (dx == 0 && dz == 0) || math.IsNaN(dx) || math.IsInf(dx, 0) || math.IsNaN(dz) || math.IsInf(dz, 0) {
				continue
			}
			maxStep := max(c.sepRadii[i], 0.5)
			if l := math.Hypot(dx, dz); l > maxStep {
				s := maxStep / l
				dx *= s
				dz *= s
			}
			pos := c.sepPos[i]
			c.entries[i].agent.MoveOnSurface(math3d.Vec3{
				X: pos.X + float32(dx),
				Y: pos.Y,
				Z: pos.Z + float32(dz),
			})
		}
	}
}

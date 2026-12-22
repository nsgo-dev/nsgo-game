package ai

import (
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo/core"
)

const defaultNavCrowdSeparationIterations = 4

// NavCrowdConfig configures a 2D NavCrowd that drives pathfind.NavAgent corridors through
// cached local navmesh boundary obstacles, ORCA local avoidance, and surface-constrained
// overlap separation. Zero or non-finite fields use sensible defaults.
type NavCrowdConfig struct {
	// Group configures budgeted and staggered full A* replanning across crowd agents.
	Group pathfind.NavAgentGroupConfig
	// ORCA configures velocity-obstacle local avoidance against neighbors and boundary edges.
	ORCA ORCAConfig
	// BoundaryRadius is the distance around each agent within which impassable navmesh edges
	// are collected as static ORCA obstacles. When <= 0 or non-finite, a conservative radius
	// is derived per agent from its Radius, MaxSpeed, and ORCA.TimeHorizonObst.
	BoundaryRadius float32
	// BoundaryRefreshDist is how far an agent may move before its cached local boundary
	// segments are re-collected (mesh or tile revisions always trigger an immediate refresh).
	// Defaults to 0.25 * effective BoundaryRadius when <= 0 or non-finite.
	BoundaryRefreshDist float32
	// SeparationIterations caps the post-move surface separation passes used to resolve
	// residual agent-agent overlaps after ORCA integration. Defaults to 4 when <= 0.
	SeparationIterations int
	// DisableSeparation disables the post-move overlap separation pass when true.
	DisableSeparation bool
	// StaticObstacles holds optional extra 2D obstacle segments avoided by every crowd agent
	// in addition to its local navmesh boundary.
	StaticObstacles []ORCAObstacle
}

// NavCrowdAgentOptions configures per-agent ORCA avoidance parameters inside a 2D NavCrowd.
type NavCrowdAgentOptions struct {
	// Priority controls reciprocal avoidance responsibility. Higher-priority agents yield
	// less to lower-priority agents; equal priorities split avoidance 50/50. Negative or
	// non-finite values are treated as 0.
	Priority float32
	// Stationary marks an agent holding its position: it outputs zero velocity, does not
	// advance or enter new off-mesh links, and forces avoiding neighbors to take full
	// responsibility for steering around it. An agent that is already mid-traversal across
	// an off-mesh link finishes its current link traversal before holding position.
	Stationary bool
	// Layer is a bitmask of avoidance layers this agent occupies (0 defaults to ORCALayerDefault).
	Layer uint32
	// Mask is a bitmask of avoidance layers this agent avoids (0 defaults to ORCAMaskAll).
	Mask uint32
	// DisableAvoidance excludes this agent from ORCA local avoidance and post-move overlap
	// separation while keeping it in the crowd's budgeted replanning group.
	DisableAvoidance bool
}

type navCrowdEntry struct {
	agent         *pathfind.NavAgent
	id            uint64
	opts          NavCrowdAgentOptions
	boundary      []ORCAObstacle
	boundaryPos   vec2
	boundaryRev   uint64
	boundaryValid bool
}

// NavCrowd owns a group of 2D pathfind.NavAgents on plain NavMeshes or dynamic TiledNavMeshes.
// On each Step it validates and replans corridors within the group's budget, refreshes each
// agent's cached local navmesh boundary segments when needed, solves deterministic ORCA
// velocities against nearby agents and boundary walls, advances every agent along the navmesh
// surface, and resolves residual overlaps without leaving the mesh.
//
// NavCrowd is deterministic on fixed steps, performs zero heap allocations per step after
// warm-up, and is not safe for concurrent use.
type NavCrowd struct {
	cfg             NavCrowdConfig
	group           *pathfind.NavAgentGroup
	solver          ORCASolver
	entries         []navCrowdEntry
	nextID          uint64
	staticObstacles []ORCAObstacle

	// Per-step scratch buffers reused across calls.
	orcaAgents  []ORCAAgent
	entryToORCA []int
	solvedVels  []core.Point
	skipMove    []bool
	segScratch  []pathfind.NavBoundarySegment
	obstScratch []ORCAObstacle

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
	sepPos          []vec2
	sepRadii        []float64
	sepDisp         []vec2
}

func sanitizeNavCrowdConfig(cfg NavCrowdConfig) NavCrowdConfig {
	cfg.ORCA = sanitizeORCAConfig(cfg.ORCA)
	if !(cfg.BoundaryRadius > 0) || !isFinite32(cfg.BoundaryRadius) {
		cfg.BoundaryRadius = 0
	}
	if !(cfg.BoundaryRefreshDist > 0) || !isFinite32(cfg.BoundaryRefreshDist) {
		cfg.BoundaryRefreshDist = 0
	}
	if cfg.SeparationIterations <= 0 {
		cfg.SeparationIterations = defaultNavCrowdSeparationIterations
	}
	return cfg
}

func sanitizeNavCrowdAgentOptions(opts NavCrowdAgentOptions) NavCrowdAgentOptions {
	if !isFinite32(opts.Priority) || opts.Priority < 0 {
		opts.Priority = 0
	}
	return opts
}

// NewNavCrowd creates a 2D NavCrowd configured with cfg.
func NewNavCrowd(cfg NavCrowdConfig) *NavCrowd {
	scfg := sanitizeNavCrowdConfig(cfg)
	var staticObs []ORCAObstacle
	if len(cfg.StaticObstacles) > 0 {
		staticObs = slices.Clone(cfg.StaticObstacles)
	}
	scfg.StaticObstacles = nil
	c := &NavCrowd{
		cfg:             scfg,
		group:           pathfind.NewNavAgentGroup(cfg.Group),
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

// Add creates a 2D NavAgent on mesh, registers it in the crowd with default avoidance options,
// and returns it.
func (c *NavCrowd) Add(mesh *pathfind.NavMesh, pos core.Point, cfg pathfind.NavAgentConfig) *pathfind.NavAgent {
	return c.AddWithOptions(mesh, pos, cfg, NavCrowdAgentOptions{})
}

// AddWithOptions creates a 2D NavAgent on mesh, registers it in the crowd with opts, and returns it.
func (c *NavCrowd) AddWithOptions(mesh *pathfind.NavMesh, pos core.Point, cfg pathfind.NavAgentConfig, opts NavCrowdAgentOptions) *pathfind.NavAgent {
	a := pathfind.NewNavAgent(mesh, pos, cfg)
	if c != nil {
		c.AddAgent(a, opts)
	}
	return a
}

// AddTiled creates a 2D NavAgent on a dynamic TiledNavMesh, registers it in the crowd with
// default avoidance options, and returns it.
func (c *NavCrowd) AddTiled(mesh *pathfind.TiledNavMesh, pos core.Point, cfg pathfind.NavAgentConfig) *pathfind.NavAgent {
	return c.AddTiledWithOptions(mesh, pos, cfg, NavCrowdAgentOptions{})
}

// AddTiledWithOptions creates a 2D NavAgent on a dynamic TiledNavMesh, registers it in the crowd
// with opts, and returns it.
func (c *NavCrowd) AddTiledWithOptions(mesh *pathfind.TiledNavMesh, pos core.Point, cfg pathfind.NavAgentConfig, opts NavCrowdAgentOptions) *pathfind.NavAgent {
	a := pathfind.NewNavAgentTiled(mesh, pos, cfg)
	if c != nil {
		c.AddAgent(a, opts)
	}
	return a
}

// AddAgent attaches an existing 2D NavAgent to the crowd with opts. Calling AddAgent for an
// agent already owned by this crowd updates its options without duplicating it.
func (c *NavCrowd) AddAgent(a *pathfind.NavAgent, opts NavCrowdAgentOptions) {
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
func (c *NavCrowd) Remove(a *pathfind.NavAgent) bool {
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
func (c *NavCrowd) SetAgentOptions(a *pathfind.NavAgent, opts NavCrowdAgentOptions) bool {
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
func (c *NavCrowd) AgentOptions(a *pathfind.NavAgent) (NavCrowdAgentOptions, bool) {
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

// SetStaticObstacles replaces the extra static 2D obstacle segments avoided by every crowd agent.
func (c *NavCrowd) SetStaticObstacles(obstacles []ORCAObstacle) {
	if c == nil {
		return
	}
	if len(obstacles) == 0 {
		c.staticObstacles = c.staticObstacles[:0]
		return
	}
	c.staticObstacles = append(c.staticObstacles[:0], obstacles...)
}

// InvalidateBoundaries marks every crowd agent's cached local navmesh boundary segments stale
// so they are re-collected on the next Step, even if a newly attached mesh shares the same Revision.
func (c *NavCrowd) InvalidateBoundaries() {
	if c == nil {
		return
	}
	for i := range c.entries {
		c.entries[i].boundaryValid = false
	}
}

// InvalidateAgentBoundary marks a single crowd agent's cached local navmesh boundary segments stale
// so they are re-collected on the next Step.
func (c *NavCrowd) InvalidateAgentBoundary(a *pathfind.NavAgent) bool {
	if c == nil || a == nil {
		return false
	}
	for i := range c.entries {
		if c.entries[i].agent == a {
			c.entries[i].boundaryValid = false
			return true
		}
	}
	return false
}

// Agents returns the crowd's agents in deterministic registration order.
func (c *NavCrowd) Agents() []*pathfind.NavAgent {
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

func (c *NavCrowd) effectiveBoundaryRadius(acfg pathfind.NavAgentConfig) float32 {
	if c.cfg.BoundaryRadius > 0 {
		return c.cfg.BoundaryRadius
	}
	r := float64(acfg.Radius)
	sp := float64(acfg.MaxSpeed)
	tau := float64(c.cfg.ORCA.TimeHorizonObst)
	br := max(r*4, r+sp*tau)
	if !isFinite64(br) || br <= 0 {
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

// Step advances the entire crowd by dt: validates corridors and executes budgeted replans,
// refreshes cached local navmesh boundaries as agents move or meshes change, solves ORCA
// velocities against neighbors and boundary segments in deterministic order, moves agents
// along the navmesh surface, and resolves any residual overlaps on the surface.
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
		c.orcaAgents = make([]ORCAAgent, 0, n)
	} else {
		c.orcaAgents = c.orcaAgents[:0]
	}
	if cap(c.entryToORCA) < n {
		c.entryToORCA = make([]int, n)
	} else {
		c.entryToORCA = c.entryToORCA[:n]
	}
	if cap(c.solvedVels) < n {
		c.solvedVels = make([]core.Point, n)
	} else {
		c.solvedVels = c.solvedVels[:n]
	}
	if cap(c.skipMove) < n {
		c.skipMove = make([]bool, n)
	} else {
		c.skipMove = c.skipMove[:n]
	}

	// Phase 1: refresh cached local boundary segments and assemble ORCA agent snapshots.
	anySkipMove := false
	for i := range c.entries {
		e := &c.entries[i]
		a := e.agent
		_, traversing := a.TraversingLink()
		hold := e.opts.Stationary && !traversing
		c.skipMove[i] = hold
		if hold {
			anySkipMove = true
			a.SetVelocity(core.Point{})
		}
		if e.opts.DisableAvoidance {
			c.entryToORCA[i] = -1
			if e.opts.Stationary {
				c.solvedVels[i] = core.Point{}
			} else {
				c.solvedVels[i] = a.DesiredVelocity()
			}
			continue
		}

		acfg := a.Config()
		pos := a.Pos()
		vel := a.Vel()
		state := a.State()
		posV := vec2{float64(pos.X), float64(pos.Y)}

		bRadius := c.effectiveBoundaryRadius(acfg)
		refreshDist := c.effectiveRefreshDist(bRadius)
		rev := a.MeshRevision()
		if !e.boundaryValid || e.boundaryRev != rev || !(distSq(posV, e.boundaryPos) <= refreshDist*refreshDist) {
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
				e.boundary = append(e.boundary, ORCAObstacle{
					A:     math2d.Vec2{X: float32(seg.A.X), Y: float32(seg.A.Y)},
					B:     math2d.Vec2{X: float32(seg.B.X), Y: float32(seg.B.Y)},
					Layer: ORCAMaskAll,
				})
			}
			e.boundaryPos = posV
			e.boundaryRev = rev
			e.boundaryValid = true
		}

		if hold {
			vel = core.Point{}
		}
		des := a.DesiredVelocityWithClearance(acfg.Radius)
		stationary := e.opts.Stationary || state != pathfind.NavAgentMoving || traversing || (des.X == 0 && des.Y == 0)
		c.entryToORCA[i] = len(c.orcaAgents)
		c.orcaAgents = append(c.orcaAgents, ORCAAgent{
			ID:         e.id,
			Pos:        math2d.Vec2{X: float32(pos.X), Y: float32(pos.Y)},
			Vel:        math2d.Vec2{X: float32(vel.X), Y: float32(vel.Y)},
			PrefVel:    math2d.Vec2{X: float32(des.X), Y: float32(des.Y)},
			Radius:     acfg.Radius,
			MaxSpeed:   acfg.MaxSpeed,
			Priority:   e.opts.Priority,
			Stationary: stationary,
			Layer:      e.opts.Layer,
			Mask:       e.opts.Mask,
		})
	}

	// Phase 2: build the ORCA spatial hash once and solve every avoiding agent deterministically.
	if len(c.orcaAgents) > 0 {
		c.solver.Prepare(c.orcaAgents)
		hasStatic := len(c.staticObstacles) > 0
		for i := range c.entries {
			oi := c.entryToORCA[i]
			if oi < 0 {
				continue
			}
			if c.orcaAgents[oi].Stationary {
				c.solvedVels[i] = core.Point{}
				continue
			}
			obs := c.entries[i].boundary
			if hasStatic {
				c.obstScratch = append(c.obstScratch[:0], obs...)
				c.obstScratch = append(c.obstScratch, c.staticObstacles...)
				obs = c.obstScratch
			}
			v := c.solver.SolveIndex(oi, c.orcaAgents, obs, dt)
			c.solvedVels[i] = core.Point{X: core.Points(v.X), Y: core.Points(v.Y)}
		}
	}

	// Phase 3: integrate acceleration and move along the navmesh surface.
	if anySkipMove {
		c.group.MoveWithVelocitiesMasked(c.solvedVels, c.skipMove, dt)
	} else {
		c.group.MoveWithVelocities(c.solvedVels, dt)
	}

	// Phase 4: resolve any residual overlaps strictly along the navmesh surface.
	if !c.cfg.DisableSeparation && len(c.orcaAgents) > 1 {
		c.separateAgents()
	}
}

func (c *NavCrowd) initSepBuckets(minBuckets int) {
	size := nextPow2(max(minBuckets, 64))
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
		if !isFinite64(p.x) || !isFinite64(p.y) {
			continue
		}
		fx := p.x * c.sepInvCell
		fy := p.y * c.sepInvCell
		if !isFinite64(fx) || !isFinite64(fy) || math.Abs(fx) > orcaMaxGridCoord || math.Abs(fy) > orcaMaxGridCoord {
			c.sepGridOverflow = true
			return
		}
		cx := int(math.Floor(fx))
		cy := int(math.Floor(fy))
		b := hashCell2D(cx, cy, c.sepMask)
		head := c.sepBuckets[b]
		if head == -1 {
			c.sepTouched = append(c.sepTouched, int32(b))
		}
		c.sepNext[i] = head
		c.sepBuckets[b] = int32(i)
	}
}

func (c *NavCrowd) accumulateSeparationPair(i, j int, posI vec2, rI float64, ei *navCrowdEntry, layerI, maskI uint32) bool {
	rJ := c.sepRadii[j]
	if rJ <= 0 {
		return false
	}
	posJ := c.sepPos[j]
	if !isFinite64(posJ.x) || !isFinite64(posJ.y) {
		return false
	}
	ej := &c.entries[j]
	if _, trav := ej.agent.TraversingLink(); trav {
		return false
	}
	layerJ := effectiveAgentLayer(ej.opts.Layer)
	maskJ := effectiveAgentMask(ej.opts.Mask)
	iAvoidsJ := (maskI & layerJ) != 0
	jAvoidsI := (maskJ & layerI) != 0
	if !iAvoidsJ && !jAvoidsI {
		return false
	}

	dx := posJ.x - posI.x
	dy := posJ.y - posI.y
	minDist := rI + rJ
	dSq := dx*dx + dy*dy
	if !(dSq < minDist*minDist) {
		return false
	}

	var nx, ny, pen float64
	if dSq > 1e-12 {
		d := math.Sqrt(dSq)
		nx, ny = dx/d, dy/d
		pen = minDist - d
	} else {
		dir := coincidentSeparationDir(c.orcaAgents[c.entryToORCA[i]], c.orcaAgents[c.entryToORCA[j]])
		nx, ny = -dir.x, -dir.y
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
		wI = orcaResponsibility(ei.opts.Priority, ej.opts.Priority)
		wJ = 1 - wI
	}

	c.sepDisp[i].x -= nx * pen * wI
	c.sepDisp[i].y -= ny * pen * wI
	c.sepDisp[j].x += nx * pen * wJ
	c.sepDisp[j].y += ny * pen * wJ
	return true
}

func (c *NavCrowd) separateAgents() {
	n := len(c.entries)
	if cap(c.sepPos) < n {
		c.sepPos = make([]vec2, n)
	} else {
		c.sepPos = c.sepPos[:n]
	}
	if cap(c.sepRadii) < n {
		c.sepRadii = make([]float64, n)
	} else {
		c.sepRadii = c.sepRadii[:n]
	}
	if cap(c.sepDisp) < n {
		c.sepDisp = make([]vec2, n)
	} else {
		c.sepDisp = c.sepDisp[:n]
	}

	maxRadius := 0.0
	for i := range c.entries {
		r := 0.0
		if oi := c.entryToORCA[i]; oi >= 0 {
			r = sanitizeNonNeg32(c.orcaAgents[oi].Radius)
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

	for iter := 0; iter < iters; iter++ {
		for i := range c.entries {
			p := c.entries[i].agent.Pos()
			c.sepPos[i] = vec2{float64(p.X), float64(p.Y)}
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
			if !isFinite64(posI.x) || !isFinite64(posI.y) {
				continue
			}
			layerI := effectiveAgentLayer(ei.opts.Layer)
			maskI := effectiveAgentMask(ei.opts.Mask)
			searchR := rI + maxRadius
			if c.sepGridOverflow ||
				math.Abs(posI.x)*c.sepInvCell > orcaMaxGridCoord ||
				math.Abs(posI.y)*c.sepInvCell > orcaMaxGridCoord ||
				searchR*c.sepInvCell > orcaMaxGridCoord {
				for j := i + 1; j < n; j++ {
					if c.accumulateSeparationPair(i, j, posI, rI, ei, layerI, maskI) {
						anyOverlap = true
					}
				}
				continue
			}
			minCX := int(math.Floor((posI.x - searchR) * c.sepInvCell))
			maxCX := int(math.Floor((posI.x + searchR) * c.sepInvCell))
			minCY := int(math.Floor((posI.y - searchR) * c.sepInvCell))
			maxCY := int(math.Floor((posI.y + searchR) * c.sepInvCell))

			c.sepQueryStamp++
			if c.sepQueryStamp == 0 {
				clear(c.sepStamp)
				c.sepQueryStamp = 1
			}
			stamp := c.sepQueryStamp

			for cy := minCY; cy <= maxCY; cy++ {
				for cx := minCX; cx <= maxCX; cx++ {
					b := hashCell2D(cx, cy, c.sepMask)
					if c.sepStamp[b] == stamp {
						continue
					}
					c.sepStamp[b] = stamp
					for idx := c.sepBuckets[b]; idx != -1; idx = c.sepNext[idx] {
						j := int(idx)
						if j <= i {
							continue
						}
						if c.accumulateSeparationPair(i, j, posI, rI, ei, layerI, maskI) {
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
			d := c.sepDisp[i]
			if (d.x == 0 && d.y == 0) || !isFinite64(d.x) || !isFinite64(d.y) {
				continue
			}
			maxStep := max(c.sepRadii[i], 0.5)
			if l := d.len(); l > maxStep {
				d = d.scale(maxStep / l)
			}
			target := c.sepPos[i].add(d)
			c.entries[i].agent.MoveOnSurface(core.Point{X: core.Points(target.x), Y: core.Points(target.y)})
		}
	}
}

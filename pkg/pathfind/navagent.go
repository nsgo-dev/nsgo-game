package pathfind

import (
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// NavAgentState reports the navigation status of a 2D NavAgent.
type NavAgentState uint8

const (
	// NavAgentIdle indicates the agent has no active navigation target.
	NavAgentIdle NavAgentState = iota
	// NavAgentMoving indicates the agent is actively following its polygon corridor toward its target.
	NavAgentMoving
	// NavAgentArrived indicates the agent reached its target within StoppingDistance.
	NavAgentArrived
	// NavAgentUnreachable indicates no valid corridor connects the agent to its target.
	NavAgentUnreachable
)

// String returns a human-readable state name.
func (s NavAgentState) String() string {
	switch s {
	case NavAgentIdle:
		return "idle"
	case NavAgentMoving:
		return "moving"
	case NavAgentArrived:
		return "arrived"
	case NavAgentUnreachable:
		return "unreachable"
	default:
		return "unknown"
	}
}

// NavLinkEvent describes a flagged shared-edge or off-mesh link transition encountered by a NavAgent.
type NavLinkEvent struct {
	FromPoly int
	ToPoly   int
	FromRef  NavPolyRef
	ToRef    NavPolyRef
	Start    core.Point
	End      core.Point
	Radius   float32
	Area     NavArea
	Flags    uint32
	LinkID   int
	UserData any
	OffMesh  bool
}

// NavAgentConfig configures steering, arrival, corridor repair, replan throttling, and off-mesh link traversal for a 2D NavAgent.
type NavAgentConfig struct {
	// MaxSpeed is the maximum movement speed in world units per second. Defaults to 100 when <= 0.
	MaxSpeed float32
	// MaxAcceleration caps how fast velocity changes in world units per second squared.
	// Defaults to 4 * MaxSpeed when <= 0.
	MaxAcceleration float32
	// Radius is the agent's body radius in world units. Defaults to 0.5 when <= 0.
	Radius float32
	// StoppingDistance is the distance from the goal within which the agent counts as arrived.
	// Defaults to max(Radius, 0.25) when <= 0.
	StoppingDistance float32
	// ArrivalRadius is the distance from the goal inside which the agent slows down smoothly.
	// Defaults to max(StoppingDistance*3, MaxSpeed*MaxSpeed/(2*MaxAcceleration)*2) when <= 0.
	ArrivalRadius float32
	// RecoveryRadius is the maximum distance to move an agent onto the nearest valid walkable point
	// when its current polygon on a TiledNavMesh is carved away or unloaded; if no valid polygon
	// lies within RecoveryRadius the agent reports NavAgentUnreachable.
	// Defaults to max(Radius*4, ArrivalRadius, 2) when <= 0.
	RecoveryRadius float32
	// ReplanInterval is the minimum simulation duration between automatic full A* replans.
	// Zero allows immediate replanning whenever the corridor becomes invalid.
	ReplanInterval time.Duration
	// MaxRepairDepth is the maximum number of adjacent bridge polygons searched locally when
	// repairing a displaced corridor start, stale gap, or moved target before falling back to a full A* replan.
	// Defaults to 2 when <= 0.
	MaxRepairDepth int
	// Filter optionally restricts which polygons this agent may traverse and sets per-area costs.
	// When nil, DefaultNavFilter() is used (all walkable non-disabled polygons at unit cost).
	Filter *NavFilter
	// PathOptions configures optional post-processing applied by NavAgent.Path()
	// (funnel, edge-centered, none, portal clearance inset, corner rounding, and simplification).
	// The zero value preserves the default zero-clearance funnel path.
	PathOptions NavPathOptions
	// OnLink is an optional callback invoked on each step while traversing an off-mesh link or
	// crossing a flagged shared-edge portal. Return true when the transition is complete; return
	// false to keep control of the agent on subsequent steps. When nil, off-mesh links traverse
	// linearly at MaxSpeed and flagged shared-edge portals are crossed automatically.
	OnLink func(agent *NavAgent, link NavLinkEvent, dt time.Duration) bool
}

func sanitizeNavAgentConfig(cfg NavAgentConfig) NavAgentConfig {
	if !isFinite32(cfg.MaxSpeed) || cfg.MaxSpeed <= 0 {
		cfg.MaxSpeed = 100
	}
	if !isFinite32(cfg.MaxAcceleration) || cfg.MaxAcceleration <= 0 {
		cfg.MaxAcceleration = 4 * cfg.MaxSpeed
	}
	if !isFinite32(cfg.Radius) || cfg.Radius <= 0 {
		cfg.Radius = 0.5
	}
	if !isFinite32(cfg.StoppingDistance) || cfg.StoppingDistance <= 0 {
		cfg.StoppingDistance = max(cfg.Radius, 0.25)
	}
	if !isFinite32(cfg.ArrivalRadius) || cfg.ArrivalRadius <= 0 {
		brakeDist := (cfg.MaxSpeed * cfg.MaxSpeed) / (2 * cfg.MaxAcceleration)
		if !isFinite32(brakeDist) || !isFinite32(brakeDist*2) {
			cfg.ArrivalRadius = cfg.StoppingDistance * 3
		} else {
			cfg.ArrivalRadius = max(cfg.StoppingDistance*3, brakeDist*2)
		}
	}
	if cfg.ArrivalRadius < cfg.StoppingDistance {
		cfg.ArrivalRadius = cfg.StoppingDistance
	}
	if !isFinite32(cfg.RecoveryRadius) || cfg.RecoveryRadius <= 0 {
		cfg.RecoveryRadius = max(cfg.Radius*4, cfg.ArrivalRadius, 2)
	}
	if cfg.ReplanInterval < 0 {
		cfg.ReplanInterval = 0
	}
	if cfg.MaxRepairDepth <= 0 {
		cfg.MaxRepairDepth = 2
	}
	cfg.PathOptions = sanitizeNavPathOptions(cfg.PathOptions)
	return cfg
}

func isFinite32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func clampVec2(v vec2, maxLen float64) vec2 {
	if maxLen <= 0 {
		return v
	}
	l := v.len()
	if l > maxLen {
		return v.scale(maxLen / l)
	}
	return v
}

func isFiniteVec2(v vec2) bool {
	return !math.IsNaN(v.x) && !math.IsInf(v.x, 0) && !math.IsNaN(v.y) && !math.IsInf(v.y, 0)
}

const navRepairLinearThreshold = 24

type navRepairBFSNode struct {
	poly      NavPolyRef
	parentIdx int
	portal    navAgentPortal
	depth     int
}

type navRefProbeSlot struct {
	ref   NavPolyRef
	val   int32
	epoch uint32
}

type navRepairScratch struct {
	queue         []navRepairBFSNode
	visited       []NavPolyRef
	neighbors     []navAgentPortal
	bridgePolys   []NavPolyRef
	bridgePortals []navAgentPortal
	corridorBuf   []NavPolyRef
	portalsBuf    []navAgentPortal

	probeTable []navRefProbeSlot
	probeMask  uint64
	probeEpoch uint32
}

func hashNavPolyRef(r NavPolyRef) uint64 {
	h := uint64(r.Tile.X)*0x9e3779b185ebca87 ^
		uint64(r.Tile.Y)*0xc2b2ae3d27d4eb4f ^
		(uint64(uint32(r.Poly))|(uint64(r.Salt)<<32))*0x165667b19e3779f9
	h ^= h >> 30
	h *= 0xbf58476d1ce4e5b9
	h ^= h >> 27
	h *= 0x94d049bb133111eb
	h ^= h >> 31
	return h
}

func (s *navRepairScratch) resetProbe(minItems int) {
	need := 64
	for need < minItems*2 {
		need <<= 1
	}
	if len(s.probeTable) < need {
		s.probeTable = make([]navRefProbeSlot, need)
		s.probeMask = uint64(need - 1)
		s.probeEpoch = 1
		return
	}
	s.probeEpoch++
	if s.probeEpoch == 0 {
		for i := range s.probeTable {
			s.probeTable[i].epoch = 0
		}
		s.probeEpoch = 1
	}
}

func (s *navRepairScratch) probePut(ref NavPolyRef, val int32) {
	mask := s.probeMask
	epoch := s.probeEpoch
	idx := hashNavPolyRef(ref) & mask
	for {
		slot := &s.probeTable[idx]
		if slot.epoch != epoch {
			slot.ref = ref
			slot.val = val
			slot.epoch = epoch
			return
		}
		if slot.ref == ref {
			slot.val = val
			return
		}
		idx = (idx + 1) & mask
	}
}

func (s *navRepairScratch) probeGet(ref NavPolyRef) (int32, bool) {
	mask := s.probeMask
	epoch := s.probeEpoch
	idx := hashNavPolyRef(ref) & mask
	for {
		slot := &s.probeTable[idx]
		if slot.epoch != epoch {
			return 0, false
		}
		if slot.ref == ref {
			return slot.val, true
		}
		idx = (idx + 1) & mask
	}
}

type navDetourTile struct {
	coord   NavTileCoord
	version uint64
}

// NavAgent navigates a 2D pathfind.NavMesh or pathfind.TiledNavMesh by maintaining an active
// corridor of NavPolyRef references, steering smoothly toward the next funnel corner, slowing
// cleanly to arrive, repairing its corridor locally when pushed, when the target shifts, or
// when watched tiles change, and invoking callbacks for off-mesh or flagged links.
//
// NavAgent is deterministic on fixed gameloop.Loop steps and is not safe for concurrent use.
type NavAgent struct {
	mesh         navAgentMesh
	meshRevision uint64
	cfg          NavAgentConfig

	pos       vec2
	vel       vec2
	target    vec2
	hasTarget bool
	state     NavAgentState

	corridor       []NavPolyRef
	corridorCap    []NavPolyRef
	portals        []navAgentPortal
	portalsCap     []navAgentPortal
	tailExtensions int

	needsReplan    bool
	replanCooldown time.Duration
	replanCount    int
	localRepairs   int

	traversingLink bool
	activeLink     NavLinkEvent
	activeLinkTo   NavPolyRef

	watch              NavPathWatchID
	watchFn            func(NavTileChange)
	watchedTiles       []NavTileCoord
	detourTiles        []navDetourTile
	corridorDirty      bool
	partialCorridor    bool
	partialGoal        vec2
	allowPartialOnFail bool
	failedRev          uint64
	boundaryScratch    navBoundaryScratch
	repairScratch      navRepairScratch

	group *NavAgentGroup
	id    uint64
}

// NewNavAgent constructs a 2D navigation agent placed at pos on mesh.
func NewNavAgent(mesh *NavMesh, pos core.Point, cfg NavAgentConfig) *NavAgent {
	var m navAgentMesh
	if mesh != nil {
		m = mesh
	}
	return newNavAgentWithMesh(m, pos, cfg)
}

// NewNavAgentTiled constructs a 2D navigation agent placed at pos on a dynamic TiledNavMesh.
// Call Close when discarding an agent attached to a long-lived TiledNavMesh to release its tile watcher.
func NewNavAgentTiled(mesh *TiledNavMesh, pos core.Point, cfg NavAgentConfig) *NavAgent {
	var m navAgentMesh
	if mesh != nil {
		m = mesh
	}
	return newNavAgentWithMesh(m, pos, cfg)
}

func newNavAgentWithMesh(mesh navAgentMesh, pos core.Point, cfg NavAgentConfig) *NavAgent {
	p := toVec2(pos)
	if !isFiniteVec2(p) {
		p = vec2{}
	}
	var rev uint64
	if mesh != nil {
		rev = mesh.Revision()
	}
	return &NavAgent{
		mesh:         mesh,
		meshRevision: rev,
		cfg:          sanitizeNavAgentConfig(cfg),
		pos:          p,
		state:        NavAgentIdle,
	}
}

// Config returns the sanitized configuration of the agent.
func (a *NavAgent) Config() NavAgentConfig {
	if a == nil {
		return NavAgentConfig{}
	}
	return a.cfg
}

// Pos returns the agent's current 2D position.
func (a *NavAgent) Pos() core.Point {
	if a == nil {
		return core.Point{}
	}
	return toPoint(a.pos)
}

// Vel returns the agent's current 2D velocity.
func (a *NavAgent) Vel() core.Point {
	if a == nil {
		return core.Point{}
	}
	return toPoint(a.vel)
}

// State returns the agent's current navigation state.
func (a *NavAgent) State() NavAgentState {
	if a == nil {
		return NavAgentIdle
	}
	return a.state
}

// Target returns the agent's current target position (zero when idle).
func (a *NavAgent) Target() core.Point {
	if a == nil {
		return core.Point{}
	}
	return toPoint(a.target)
}

// HasTarget reports whether the agent currently has a target.
func (a *NavAgent) HasTarget() bool { return a != nil && a.hasTarget }

// ReplanCount returns the total number of full A* replans performed by this agent.
func (a *NavAgent) ReplanCount() int {
	if a == nil {
		return 0
	}
	return a.replanCount
}

// LocalRepairCount returns the number of cheap local corridor repairs performed without a full A* replan.
func (a *NavAgent) LocalRepairCount() int {
	if a == nil {
		return 0
	}
	return a.localRepairs
}

// NeedsReplan reports whether the agent is waiting for a full A* replan.
func (a *NavAgent) NeedsReplan() bool { return a != nil && a.needsReplan }

// TraversingLink returns the active link event while the agent is traversing an off-mesh or flagged link.
func (a *NavAgent) TraversingLink() (NavLinkEvent, bool) {
	if a == nil || !a.traversingLink {
		return NavLinkEvent{}, false
	}
	return a.activeLink, true
}

// Corridor returns a copy of the agent's active polygon index corridor.
// On a TiledNavMesh, each entry is the tile-local polygon index; use CorridorRefs for full salted NavPolyRefs.
func (a *NavAgent) Corridor() []int {
	if a == nil || len(a.corridor) == 0 {
		return nil
	}
	out := make([]int, len(a.corridor))
	for i, ref := range a.corridor {
		out[i] = int(ref.Poly)
	}
	return out
}

// CorridorRefs returns a copy of the agent's active polygon reference corridor.
// On a plain NavMesh, each reference has Tile (0,0), Salt 1, and Poly set to the polygon index.
func (a *NavAgent) CorridorRefs() []NavPolyRef {
	if a == nil || len(a.corridor) == 0 {
		return nil
	}
	out := make([]NavPolyRef, len(a.corridor))
	copy(out, a.corridor)
	return out
}

// CurrentPolyRef returns the polygon reference currently occupied by the agent without allocating.
// When the agent has a valid active corridor, it returns corridor[0]; otherwise it queries the
// attached mesh at the agent's position.
func (a *NavAgent) CurrentPolyRef() (NavPolyRef, bool) {
	if a == nil || a.mesh == nil || a.mesh.isEmpty() {
		return NavPolyRef{}, false
	}
	if len(a.corridor) > 0 && a.mesh.validRef(a.corridor[0]) {
		return a.corridor[0], true
	}
	return a.mesh.findPolyRef(a.pos, a.navFilter())
}

// MeshRevision returns the current revision counter of the agent's attached NavMesh or TiledNavMesh,
// or 0 when no mesh is attached.
func (a *NavAgent) MeshRevision() uint64 {
	if a == nil || a.mesh == nil {
		return 0
	}
	return a.mesh.Revision()
}

// CollectBoundarySegments appends impassable boundary wall segments of the agent's navigation
// mesh within radius of the agent's current position to dst[:0], traversing only walkable
// shared-edge polygons allowed by the agent's NavFilter. Reuses dst and internal scratch storage
// for zero heap allocations after warm-up.
func (a *NavAgent) CollectBoundarySegments(dst []NavBoundarySegment, radius float32) []NavBoundarySegment {
	dst = dst[:0]
	if a == nil || a.mesh == nil || a.mesh.isEmpty() || !isFinite32(radius) || radius <= 0 || !isFiniteVec2(a.pos) {
		return dst
	}
	filter := a.navFilter()
	startRef, ok := a.CurrentPolyRef()
	if !ok {
		startRef, _, ok = a.mesh.nearestPolyRef(a.pos, filter)
		if !ok {
			return dst
		}
	}
	return a.mesh.collectBoundarySegments(startRef, a.pos, float64(radius), filter, &a.boundaryScratch, dst)
}

// MoveOnSurface displaces the agent from its current position toward target along the attached
// navmesh surface without leaving walkable polygons allowed by its NavFilter, advancing or
// locally repairing the active corridor as needed, and returns the resulting position.
// Non-finite targets and agents currently traversing a link are left unchanged.
func (a *NavAgent) MoveOnSurface(target core.Point) core.Point {
	if a == nil {
		return core.Point{}
	}
	nextPos := toVec2(target)
	if !isFiniteVec2(nextPos) || a.mesh == nil || a.mesh.isEmpty() || a.traversingLink {
		return toPoint(a.pos)
	}
	filter := a.navFilter()
	hasCorridor := len(a.corridor) > 0 && a.mesh.validRef(a.corridor[0])
	var curPoly NavPolyRef
	if hasCorridor {
		curPoly = a.corridor[0]
	} else {
		var ok bool
		curPoly, ok = a.mesh.findPolyRef(a.pos, filter)
		if !ok {
			var clamped vec2
			curPoly, clamped, ok = a.mesh.nearestPolyRef(a.pos, filter)
			if !ok {
				return toPoint(a.pos)
			}
			a.pos = clamped
		}
	}

	var preferRef NavPolyRef
	if hasCorridor && len(a.corridor) > 1 && !a.portals[0].offMesh && (a.portals[0].flags == 0 || a.cfg.OnLink == nil) {
		preferRef = a.corridor[1]
	}

	endRef, endPos := a.mesh.stepSurface(curPoly, nextPos, preferRef, filter)
	if endPos != a.pos {
		a.failedRev = 0
	}
	a.pos = endPos
	if hasCorridor && endRef != curPoly {
		if preferRef.Valid() && endRef == preferRef {
			a.corridor = a.corridor[1:]
			a.portals = a.portals[1:]
		} else if !a.repairCorridorStart(endRef, true) {
			a.needsReplan = true
		} else {
			a.rewatchTiledCorridorIfNeeded()
		}
	}
	if a.state == NavAgentArrived && a.hasTarget && dist(a.pos, a.target) > float64(a.cfg.StoppingDistance) {
		a.state = NavAgentMoving
	}
	return toPoint(a.pos)
}

// Close releases any tile watcher registered on a TiledNavMesh. It is safe to call more than once.
func (a *NavAgent) Close() {
	if a == nil {
		return
	}
	a.unwatch()
}

// SetVelocity overrides the agent's current velocity. Non-finite values are ignored.
func (a *NavAgent) SetVelocity(v core.Point) {
	if a == nil {
		return
	}
	vv := toVec2(v)
	if !isFiniteVec2(vv) {
		return
	}
	a.vel = vv
}

// SetPosition updates the agent's position (for example after physics knockback or external push).
// When the agent has an active corridor and is not mid-link, it attempts cheap local corridor
// repair immediately without running a full A* replan.
func (a *NavAgent) SetPosition(pos core.Point) {
	if a == nil {
		return
	}
	p := toVec2(pos)
	if !isFiniteVec2(p) {
		return
	}
	if p != a.pos {
		a.failedRev = 0
	}
	a.pos = p
	if !a.hasTarget || a.traversingLink {
		return
	}
	if a.mesh != nil && a.mesh.isTiled() && a.corridorDirty {
		a.validateTiledCorridor()
		if a.state == NavAgentUnreachable {
			return
		}
	}
	if a.state == NavAgentArrived && dist(a.pos, a.target) > float64(a.cfg.StoppingDistance) {
		a.state = NavAgentMoving
	}
	if len(a.corridor) > 0 {
		if !a.syncStartPolygon(true) {
			a.needsReplan = true
		}
	}
}

// SetMesh attaches a new NavMesh to the agent, invalidating any existing corridor so the agent replans.
func (a *NavAgent) SetMesh(mesh *NavMesh) {
	if a == nil {
		return
	}
	var m navAgentMesh
	if mesh != nil {
		m = mesh
	}
	a.setNavMesh(m)
}

// SetTiledMesh attaches a new TiledNavMesh to the agent, releasing any previous watcher and
// invalidating any existing corridor so the agent replans.
func (a *NavAgent) SetTiledMesh(mesh *TiledNavMesh) {
	if a == nil {
		return
	}
	var m navAgentMesh
	if mesh != nil {
		m = mesh
	}
	a.setNavMesh(m)
}

func (a *NavAgent) setNavMesh(mesh navAgentMesh) {
	a.unwatch()
	a.mesh = mesh
	if mesh != nil {
		a.meshRevision = mesh.Revision()
	} else {
		a.meshRevision = 0
	}
	a.corridor = a.corridor[:0]
	a.portals = a.portals[:0]
	a.tailExtensions = 0
	a.traversingLink = false
	a.corridorDirty = false
	a.partialCorridor = false
	a.allowPartialOnFail = false
	a.detourTiles = a.detourTiles[:0]
	a.failedRev = 0
	if a.hasTarget {
		if mesh == nil {
			a.state = NavAgentUnreachable
			a.needsReplan = false
		} else {
			a.state = NavAgentMoving
			a.needsReplan = true
		}
	}
}

// ClearTarget clears the agent's goal, resets its corridor, releases any tile watcher, stops velocity, and sets state to NavAgentIdle.
func (a *NavAgent) ClearTarget() {
	if a == nil {
		return
	}
	a.unwatch()
	a.hasTarget = false
	a.target = vec2{}
	a.vel = vec2{}
	a.corridor = a.corridor[:0]
	a.portals = a.portals[:0]
	a.tailExtensions = 0
	a.needsReplan = false
	a.traversingLink = false
	a.corridorDirty = false
	a.partialCorridor = false
	a.allowPartialOnFail = false
	a.detourTiles = a.detourTiles[:0]
	a.failedRev = 0
	a.state = NavAgentIdle
}

func (a *NavAgent) enterUnreachable() {
	a.unwatch()
	a.corridor = a.corridor[:0]
	a.portals = a.portals[:0]
	a.tailExtensions = 0
	a.traversingLink = false
	a.partialCorridor = false
	a.allowPartialOnFail = false
	a.needsReplan = false
	a.vel = vec2{}
	a.state = NavAgentUnreachable
	if a.mesh != nil {
		a.failedRev = a.mesh.Revision()
	} else {
		a.failedRev = 0
	}
}

func (a *NavAgent) navFilter() NavFilter {
	if a.cfg.Filter != nil {
		return *a.cfg.Filter
	}
	return DefaultNavFilter()
}

func (a *NavAgent) allowsRef(ref NavPolyRef) bool {
	return a.mesh != nil && a.mesh.allowsRef(ref, a.navFilter())
}

func (a *NavAgent) effectiveTarget() vec2 {
	if a.partialCorridor {
		return a.partialGoal
	}
	return a.target
}

func (a *NavAgent) unwatch() {
	if a.mesh != nil && a.watch != 0 {
		a.mesh.unwatchCorridor(a.watch)
	}
	a.watch = 0
	a.watchedTiles = a.watchedTiles[:0]
}

func (a *NavAgent) ensureWatchFn() func(NavTileChange) {
	if a.watchFn == nil {
		a.watchFn = func(NavTileChange) {
			a.watch = 0
			a.corridorDirty = true
		}
	}
	return a.watchFn
}

func (a *NavAgent) recordDetourTile(coord NavTileCoord) {
	var ver uint64
	if a.mesh != nil {
		ver = a.mesh.tileVersion(coord)
	}
	for i := range a.detourTiles {
		if a.detourTiles[i].coord == coord {
			a.detourTiles[i].version = ver
			return
		}
	}
	const maxDetourTiles = 8
	if len(a.detourTiles) >= maxDetourTiles {
		copy(a.detourTiles, a.detourTiles[1:])
		a.detourTiles[len(a.detourTiles)-1] = navDetourTile{coord: coord, version: ver}
		return
	}
	a.detourTiles = append(a.detourTiles, navDetourTile{coord: coord, version: ver})
}

func (a *NavAgent) collectWatchTiles() []NavTileCoord {
	a.watchedTiles = a.watchedTiles[:0]
	for _, ref := range a.corridor {
		a.watchedTiles = append(a.watchedTiles, ref.Tile)
	}
	for _, dt := range a.detourTiles {
		a.watchedTiles = append(a.watchedTiles, dt.coord)
	}
	if len(a.watchedTiles) <= 1 {
		return a.watchedTiles
	}
	slices.SortFunc(a.watchedTiles, compareNavTileCoord2D)
	a.watchedTiles = slices.Compact(a.watchedTiles)
	return a.watchedTiles
}

func (a *NavAgent) rewatchTiledCorridor() {
	if a.mesh == nil || !a.mesh.isTiled() {
		return
	}
	if a.watch != 0 {
		a.mesh.unwatchCorridor(a.watch)
		a.watch = 0
	}
	tiles := a.collectWatchTiles()
	if len(tiles) == 0 {
		return
	}
	a.watch = a.mesh.watchCorridor(tiles, a.ensureWatchFn())
}

func (a *NavAgent) rewatchTiledCorridorIfNeeded() {
	if a.mesh == nil || !a.mesh.isTiled() {
		return
	}
	if a.watch == 0 {
		a.rewatchTiledCorridor()
		return
	}
	for _, ref := range a.corridor {
		if _, found := slices.BinarySearchFunc(a.watchedTiles, ref.Tile, compareNavTileCoord2D); !found {
			a.rewatchTiledCorridor()
			return
		}
	}
}

// SetTarget sets or updates the agent's destination.
//
// When the agent already holds a valid corridor, SetTarget tries cheap local end-of-corridor
// repair (same polygon, corridor truncation, or bounded bridge extension) before scheduling a
// full A* replan. Agents managed by a NavAgentGroup defer full replans to NavAgentGroup.Step so
// MaxReplansPerStep is strictly respected.
func (a *NavAgent) SetTarget(target core.Point) {
	if a == nil {
		return
	}
	t := toVec2(target)
	if !isFiniteVec2(t) {
		return
	}
	prevHasTarget := a.hasTarget
	prevTarget := a.target
	a.target = t
	a.hasTarget = true

	if a.mesh == nil || a.mesh.isEmpty() {
		a.detourTiles = a.detourTiles[:0]
		a.enterUnreachable()
		return
	}

	if a.mesh.isTiled() {
		if a.corridorDirty {
			a.validateTiledCorridor()
		}
	} else {
		a.checkMeshRevision()
	}

	goalRef, ok := a.mesh.findPolyRef(t, a.navFilter())
	if !ok {
		a.detourTiles = a.detourTiles[:0]
		a.enterUnreachable()
		return
	}

	if a.mesh.isTiled() && prevHasTarget && prevTarget == t {
		if a.partialCorridor {
			return
		}
		if a.state == NavAgentUnreachable && a.failedRev == a.mesh.Revision() {
			return
		}
		if a.needsReplan {
			if a.group == nil && a.replanCooldown <= 0 {
				a.replanNow()
			}
			return
		}
		if len(a.corridor) > 0 {
			return
		}
	}

	// Already have a valid complete corridor: try cheap local end repair (preserving detourTiles).
	if len(a.corridor) > 0 && !a.needsReplan && !a.partialCorridor {
		if a.repairCorridorEnd(goalRef) {
			a.allowPartialOnFail = false
			a.rewatchTiledCorridorIfNeeded()
			if len(a.corridor) == 1 && dist(a.pos, a.target) <= float64(a.cfg.StoppingDistance) {
				a.state = NavAgentArrived
				a.vel = vec2{}
				a.detourTiles = a.detourTiles[:0]
			} else if a.state != NavAgentMoving {
				a.state = NavAgentMoving
			}
			// If tail extensions exceeded threshold and we can replan immediately (standalone, no cooldown), do so.
			if a.needsReplan && a.group == nil && a.replanCooldown <= 0 {
				a.replanNow()
			}
			return
		}
	}

	a.detourTiles = a.detourTiles[:0]
	a.allowPartialOnFail = false
	a.partialCorridor = false
	a.needsReplan = true
	if a.state == NavAgentIdle || a.state == NavAgentArrived || a.state == NavAgentUnreachable {
		a.state = NavAgentMoving
	}
	if a.group == nil && a.replanCooldown <= 0 {
		a.replanNow()
	}
}

// ForceReplan immediately executes a full A* replan from the agent's current position to its target,
// ignoring ReplanInterval and group throttling, and reports whether a valid corridor was found.
func (a *NavAgent) ForceReplan() bool {
	if a == nil || !a.hasTarget {
		return false
	}
	return a.replanNow()
}

// NextCorner returns the next funnel steering corner along the agent's remaining corridor.
// Returns (zero, false) when the agent has no valid corridor.
func (a *NavAgent) NextCorner() (core.Point, bool) {
	if a == nil || a.mesh == nil || !a.hasTarget || len(a.corridor) == 0 {
		return core.Point{}, false
	}
	if a.traversingLink {
		return a.activeLink.End, true
	}
	corner, _, _ := nextAgentFunnelCorner(a.pos, a.effectiveTarget(), a.portals)
	return toPoint(corner), true
}

// Path returns the full waypoint path from the agent's current position to its target along
// its active corridor using the agent's configured PathOptions, or nil when no valid corridor exists.
func (a *NavAgent) Path() []core.Point {
	if a == nil {
		return nil
	}
	return a.PathWithOptions(a.cfg.PathOptions)
}

// PathWithOptions returns the full post-processed waypoint path from the agent's current
// position to its target along its active corridor under opts, or nil when no valid corridor exists.
func (a *NavAgent) PathWithOptions(opts NavPathOptions) []core.Point {
	if a == nil || a.mesh == nil || !a.hasTarget || len(a.corridor) == 0 {
		return nil
	}
	goal := a.effectiveTarget()
	if len(a.corridor) == 1 {
		if vequal(a.pos, goal) {
			return []core.Point{toPoint(a.pos)}
		}
		return []core.Point{toPoint(a.pos), toPoint(goal)}
	}
	return a.mesh.finalizeAgentCorridor(a.pos, goal, a.corridor, a.portals, a.navFilter(), sanitizeNavPathOptions(opts))
}

// Step advances the agent by fixed duration dt: ticks replan cooldown, detects mesh or watched-tile changes,
// repairs the corridor locally or replans if needed, steers toward the next funnel corner,
// traverses off-mesh/flagged links, and settles cleanly on arrival.
func (a *NavAgent) Step(dt time.Duration) {
	if a == nil || dt <= 0 {
		return
	}
	a.tickPreStep(dt)
	if a.hasTarget && a.needsReplan && a.replanCooldown <= 0 {
		a.replanNow()
	}
	a.stepMovement(dt)
}

// DesiredVelocity returns the velocity Step would steer toward this step to follow the corridor: MaxSpeed toward the next funnel corner, slowed inside ArrivalRadius on the final segment. It is the preferred velocity to hand to an avoidance solver such as ai.ORCASolver before StepWithVelocity, and is zero while the agent has no corridor, is idle or unreachable, rests within StoppingDistance of its target, or is traversing a link.
func (a *NavAgent) DesiredVelocity() core.Point {
	return a.DesiredVelocityWithClearance(0)
}

// DesiredVelocityWithClearance returns the corridor-following desired velocity like
// DesiredVelocity, but shrinks intermediate shared-edge portals inward by up to clearance
// (capped at 45% of each portal's width) so agents with a physical radius steer cleanly past
// doorway jambs and wall corners instead of aiming directly at corner vertices. Non-finite or
// non-positive clearance behaves identically to DesiredVelocity.
func (a *NavAgent) DesiredVelocityWithClearance(clearance float32) core.Point {
	if a == nil || !a.hasTarget || a.mesh == nil || len(a.corridor) == 0 || a.traversingLink {
		return core.Point{}
	}
	if a.state == NavAgentIdle || a.state == NavAgentUnreachable {
		return core.Point{}
	}
	c := float64(clearance)
	if !isFinite32(clearance) || c <= 0 {
		c = 0
	}
	goal := a.effectiveTarget()
	corner, isGoal, offMeshIdx := nextAgentFunnelCornerInset(a.pos, goal, a.portals, c)
	if isGoal && dist(a.pos, goal) <= float64(a.cfg.StoppingDistance) {
		return core.Point{}
	}
	return toPoint(a.steerVelocity(corner, isGoal, offMeshIdx, 0))
}

// StepWithVelocity advances a standalone agent by dt like Step, but steers toward the externally chosen velocity v (such as an ORCA result) instead of DesiredVelocity. The velocity is reached under MaxAcceleration and clamped to MaxSpeed, and the move goes through the same corridor repair, surface sliding, link traversal and arrival handling as Step. Agents owned by a NavAgentGroup are moved by the group's Step; calling StepWithVelocity on them moves them without the group's replan budget. Non-finite velocities are treated as zero.
func (a *NavAgent) StepWithVelocity(v core.Point, dt time.Duration) {
	if a == nil || dt <= 0 {
		return
	}
	a.tickPreStep(dt)
	if a.hasTarget && a.needsReplan && a.replanCooldown <= 0 {
		a.replanNow()
	}
	vel := toVec2(v)
	if !isFiniteVec2(vel) {
		vel = vec2{}
	}
	a.stepMovementWith(dt, &vel)
}

// steerVelocity returns the corridor-following velocity toward corner. When secs > 0 the speed is also capped so one step of secs never overshoots the goal or an off-mesh link entry.
func (a *NavAgent) steerVelocity(corner vec2, isGoal bool, offMeshIdx int, secs float64) vec2 {
	toCorner := corner.sub(a.pos)
	d := toCorner.len()
	if d <= 1e-9 {
		return vec2{}
	}
	speed := float64(a.cfg.MaxSpeed)
	if isGoal {
		if slow := float64(a.cfg.ArrivalRadius); slow > 0 && d < slow {
			speed *= d / slow
		}
	}
	if secs > 0 && (isGoal || offMeshIdx >= 0) {
		// Never overshoot the target or a link entry in a single step.
		if maxStepSpeed := d / secs; speed > maxStepSpeed {
			speed = maxStepSpeed
		}
	}
	return toCorner.scale(speed / d)
}

func (a *NavAgent) tickPreStep(dt time.Duration) {
	if a.replanCooldown > 0 {
		a.replanCooldown -= dt
		if a.replanCooldown < 0 {
			a.replanCooldown = 0
		}
	}
	if !a.hasTarget {
		return
	}
	if a.mesh == nil {
		a.corridor = a.corridor[:0]
		a.portals = a.portals[:0]
		a.state = NavAgentUnreachable
		a.needsReplan = false
		return
	}
	if a.mesh.isTiled() {
		if a.state == NavAgentUnreachable {
			if !a.mesh.isEmpty() && a.mesh.Revision() != a.failedRev {
				a.needsReplan = true
				a.partialCorridor = false
				a.allowPartialOnFail = false
				a.state = NavAgentMoving
			}
			return
		}
		if a.corridorDirty {
			a.validateTiledCorridor()
		} else if a.partialCorridor && a.mesh.Revision() != a.failedRev {
			// A new tile may have streamed in while walking toward the edge: retry full path.
			a.needsReplan = true
			a.allowPartialOnFail = true
		}
		if a.mesh.isEmpty() {
			a.unwatch()
			a.corridor = a.corridor[:0]
			a.portals = a.portals[:0]
			a.partialCorridor = false
			a.state = NavAgentUnreachable
			a.needsReplan = false
			a.failedRev = a.mesh.Revision()
			return
		}
		if !a.traversingLink && len(a.corridor) > 0 && a.state != NavAgentUnreachable {
			if !a.syncStartPolygon(true) {
				a.needsReplan = true
			}
		}
		return
	}

	a.checkMeshRevision()
	if a.mesh.isEmpty() {
		a.corridor = a.corridor[:0]
		a.portals = a.portals[:0]
		a.state = NavAgentUnreachable
		a.needsReplan = false
		return
	}
	if !a.traversingLink && len(a.corridor) > 0 {
		if !a.syncStartPolygon(true) {
			a.needsReplan = true
		}
	}
}

func (a *NavAgent) checkMeshRevision() {
	if a.mesh == nil || a.mesh.isTiled() {
		return
	}
	rev := a.mesh.Revision()
	if rev != a.meshRevision {
		a.meshRevision = rev
		a.corridor = a.corridor[:0]
		a.portals = a.portals[:0]
		a.tailExtensions = 0
		a.traversingLink = false
		if a.hasTarget {
			a.needsReplan = true
			if a.state == NavAgentUnreachable {
				a.state = NavAgentMoving
			}
		}
	}
}

func (a *NavAgent) recoverToNearestValid(filter NavFilter) (NavPolyRef, vec2, bool) {
	r := float64(a.cfg.RecoveryRadius)
	if r <= 0 || a.mesh == nil {
		return NavPolyRef{}, vec2{}, false
	}
	ref, clamped, ok := a.mesh.nearestPointRef(a.pos, vec2{x: r, y: r}, filter)
	if !ok {
		return NavPolyRef{}, vec2{}, false
	}
	if dist(a.pos, clamped) > r+1e-4 {
		return NavPolyRef{}, vec2{}, false
	}
	return ref, clamped, true
}

func (a *NavAgent) validateTiledCorridor() {
	a.corridorDirty = false
	a.watch = 0

	if a.mesh == nil || a.mesh.isEmpty() {
		a.enterUnreachable()
		return
	}

	if len(a.corridor) == 0 {
		if a.hasTarget {
			a.needsReplan = true
		}
		return
	}

	filter := a.navFilter()
	firstStale := -1
	lastStale := -1
	tileUnloaded := false
	for i, ref := range a.corridor {
		if !a.mesh.allowsRef(ref, filter) {
			if firstStale < 0 {
				firstStale = i
			}
			lastStale = i
			if !a.mesh.hasTile(ref.Tile) {
				tileUnloaded = true
			}
		}
	}

	if firstStale < 0 {
		// Remaining corridor polygons are all still valid. Replan only if any previously blocking
		// detour tile changed version (e.g. obstacle removed or tile reloaded) so we can shorten the path.
		changed := false
		kept := a.detourTiles[:0]
		for _, dt := range a.detourTiles {
			if a.mesh.tileVersion(dt.coord) != dt.version {
				changed = true
				continue
			}
			kept = append(kept, dt)
		}
		a.detourTiles = kept
		if changed {
			a.needsReplan = true
			a.allowPartialOnFail = false
		}
		a.rewatchTiledCorridor()
		return
	}

	// Remember invalidated tiles so removing a door obstacle later notifies even if the detour left those tiles.
	for i := firstStale; i <= lastStale; i++ {
		if !a.mesh.allowsRef(a.corridor[i], filter) {
			a.recordDetourTile(a.corridor[i].Tile)
		}
	}

	if firstStale == 0 {
		a.traversingLink = false
		newStart, ok := a.mesh.findPolyRef(a.pos, filter)
		if !ok {
			var clamped vec2
			newStart, clamped, ok = a.recoverToNearestValid(filter)
			if !ok {
				a.enterUnreachable()
				return
			}
			a.pos = clamped
		}

		tailStart := lastStale + 1
		if tailStart < len(a.corridor) && !a.partialCorridor {
			a.corridor = a.corridor[tailStart:]
			a.portals = a.portals[tailStart:]
			if a.repairCorridorStart(newStart, true) {
				if a.state == NavAgentArrived && dist(a.pos, a.target) > float64(a.cfg.StoppingDistance) {
					a.state = NavAgentMoving
				}
				a.rewatchTiledCorridor()
				return
			}
		}

		a.corridor = append(a.corridor[:0], newStart)
		a.portals = a.portals[:0]
		a.tailExtensions = 0
		a.partialCorridor = false
		a.allowPartialOnFail = tileUnloaded
		a.needsReplan = true
		if a.state == NavAgentArrived || a.state == NavAgentUnreachable {
			a.state = NavAgentMoving
		}
		a.rewatchTiledCorridor()
		return
	}

	// firstStale > 0: current polygon and prefix[:firstStale] are still valid.
	if a.traversingLink && firstStale == 1 {
		a.traversingLink = false
	}

	tailStart := lastStale + 1
	if tailStart < len(a.corridor) && !a.partialCorridor {
		if a.repairCorridorGap(firstStale, tailStart) {
			a.rewatchTiledCorridor()
			return
		}
	}

	// Trim at the first stale reference.
	a.corridor = a.corridor[:firstStale]
	a.portals = a.portals[:firstStale-1]
	a.tailExtensions = 0

	if !tileUnloaded && !a.partialCorridor {
		if goalRef, ok := a.mesh.findPolyRef(a.target, filter); ok {
			if a.repairCorridorEnd(goalRef) {
				a.rewatchTiledCorridor()
				return
			}
		}
	}

	a.partialCorridor = false
	a.allowPartialOnFail = tileUnloaded
	a.needsReplan = true
	a.rewatchTiledCorridor()
}

func (a *NavAgent) assignCorridor(polys []NavPolyRef, portals []navAgentPortal) {
	if cap(a.corridorCap) < len(polys) {
		a.corridorCap = make([]NavPolyRef, len(polys))
	}
	a.corridor = a.corridorCap[:len(polys)]
	copy(a.corridor, polys)

	if cap(a.portalsCap) < len(portals) {
		a.portalsCap = make([]navAgentPortal, len(portals))
	}
	a.portals = a.portalsCap[:len(portals)]
	copy(a.portals, portals)
}

func (a *NavAgent) replanNow() bool {
	a.needsReplan = false
	a.replanCount++
	a.replanCooldown = a.cfg.ReplanInterval
	a.tailExtensions = 0
	a.traversingLink = false
	a.corridorDirty = false

	allowPartial := a.allowPartialOnFail
	a.allowPartialOnFail = false

	if a.mesh == nil || a.mesh.isEmpty() {
		a.unwatch()
		a.corridor = a.corridor[:0]
		a.portals = a.portals[:0]
		a.partialCorridor = false
		a.state = NavAgentUnreachable
		if a.mesh != nil {
			a.failedRev = a.mesh.Revision()
		}
		return false
	}
	a.meshRevision = a.mesh.Revision()

	filter := a.navFilter()
	start := a.pos
	if _, ok := a.mesh.findPolyRef(start, filter); !ok {
		if a.mesh.isTiled() {
			if _, clamped, found := a.recoverToNearestValid(filter); found {
				a.pos = clamped
				start = clamped
			} else {
				a.unwatch()
				a.corridor = a.corridor[:0]
				a.portals = a.portals[:0]
				a.partialCorridor = false
				a.vel = vec2{}
				a.state = NavAgentUnreachable
				a.failedRev = a.mesh.Revision()
				return false
			}
		} else {
			if _, clamped, found := a.mesh.nearestPolyRef(start, filter); found {
				start = clamped
			} else {
				a.corridor = a.corridor[:0]
				a.portals = a.portals[:0]
				a.state = NavAgentUnreachable
				return false
			}
		}
	}

	polys, portals, endPt, partial, ok := a.mesh.findCorridorRefs(start, a.target, filter, allowPartial)
	if !ok {
		a.unwatch()
		a.corridor = a.corridor[:0]
		a.portals = a.portals[:0]
		a.partialCorridor = false
		a.vel = vec2{}
		a.state = NavAgentUnreachable
		a.failedRev = a.mesh.Revision()
		return false
	}

	a.assignCorridor(polys, portals)
	a.partialCorridor = partial
	if partial {
		a.partialGoal = endPt
		a.failedRev = a.mesh.Revision()
		if len(a.corridor) == 1 && dist(a.pos, a.partialGoal) <= float64(a.cfg.StoppingDistance) {
			a.enterUnreachable()
			return false
		}
		a.state = NavAgentMoving
		a.rewatchTiledCorridor()
		return true
	}

	a.failedRev = 0
	if len(a.corridor) == 1 && dist(a.pos, a.target) <= float64(a.cfg.StoppingDistance) {
		a.state = NavAgentArrived
		a.vel = vec2{}
		a.detourTiles = a.detourTiles[:0]
	} else {
		a.state = NavAgentMoving
	}
	a.rewatchTiledCorridor()
	return true
}

func (a *NavAgent) stepMovement(dt time.Duration) {
	a.stepMovementWith(dt, nil)
}

// stepMovementWith moves the agent one step, steering toward override when it is non-nil and toward the corridor's desired velocity otherwise.
func (a *NavAgent) stepMovementWith(dt time.Duration, override *vec2) {
	if !a.hasTarget || a.mesh == nil || a.mesh.isEmpty() {
		return
	}
	if a.state == NavAgentIdle || a.state == NavAgentUnreachable {
		return
	}
	if len(a.corridor) == 0 {
		// Waiting for a throttled/staggered initial replan.
		return
	}

	if a.traversingLink {
		a.stepLinkTraversal(dt)
		return
	}

	// Check if arrived agent was pushed outside stopping distance.
	if a.state == NavAgentArrived {
		if dist(a.pos, a.target) <= float64(a.cfg.StoppingDistance) {
			a.vel = vec2{}
			return
		}
		a.state = NavAgentMoving
	}

	secs := dt.Seconds()
	goal := a.effectiveTarget()
	corner, isGoal, offMeshIdx := nextAgentFunnelCorner(a.pos, goal, a.portals)

	// Enter off-mesh link when reaching its entry point.
	if offMeshIdx == 0 && len(a.portals) > 0 {
		p := a.portals[0]
		entryRadius := max(float64(a.cfg.StoppingDistance), float64(a.cfg.MaxSpeed)*secs*0.5, float64(p.radius))
		if dist(a.pos, p.left) <= entryRadius {
			a.beginLinkTraversal(NavLinkEvent{
				FromPoly: int(p.from.Poly),
				ToPoly:   int(p.to.Poly),
				FromRef:  p.from,
				ToRef:    p.to,
				Start:    toPoint(p.left),
				End:      toPoint(p.endPos),
				Radius:   p.radius,
				Area:     p.area,
				Flags:    p.flags,
				LinkID:   p.linkID,
				UserData: p.userData,
				OffMesh:  true,
			})
			a.stepLinkTraversal(dt)
			return
		}
	}

	// Check arrival (or edge stop for a partial corridor) before moving.
	if isGoal && dist(a.pos, goal) <= float64(a.cfg.StoppingDistance) {
		if a.partialCorridor {
			a.enterUnreachable()
			return
		}
		if !a.needsReplan {
			a.state = NavAgentArrived
			a.vel = vec2{}
			a.detourTiles = a.detourTiles[:0]
			return
		}
	}

	desiredVel := a.steerVelocity(corner, isGoal, offMeshIdx, secs)
	if override != nil {
		desiredVel = clampVec2(*override, float64(a.cfg.MaxSpeed))
		if isGoal || offMeshIdx >= 0 {
			// Keep the overshoot guard of the corridor-following path for external velocities too.
			if d := corner.sub(a.pos).len(); d > 1e-9 {
				desiredVel = clampVec2(desiredVel, d/secs)
			} else {
				desiredVel = vec2{}
			}
		}
	}

	reqAccel := desiredVel.sub(a.vel).scale(1 / secs)
	accel := clampVec2(reqAccel, float64(a.cfg.MaxAcceleration))
	v := clampVec2(a.vel.add(accel.scale(secs)), float64(a.cfg.MaxSpeed))
	nextPos := a.pos.add(v.scale(secs))

	// Move along the navmesh surface, advancing or locally repairing the corridor and sliding along walls.
	a.advancePosition(nextPos, v, dt)

	// Re-check arrival (or edge stop for partial corridor) after moving.
	if !a.traversingLink && len(a.corridor) > 0 {
		goal = a.effectiveTarget()
		_, nowGoal, _ := nextAgentFunnelCorner(a.pos, goal, a.portals)
		if nowGoal && dist(a.pos, goal) <= float64(a.cfg.StoppingDistance) {
			if a.partialCorridor {
				a.enterUnreachable()
			} else if !a.needsReplan {
				a.state = NavAgentArrived
				a.vel = vec2{}
				a.detourTiles = a.detourTiles[:0]
			}
		}
	}
}

func (a *NavAgent) advancePosition(nextPos, nextVel vec2, dt time.Duration) {
	curPoly := a.corridor[0]

	// 1. Stayed inside current polygon.
	if a.mesh.containsRef(curPoly, nextPos) {
		a.pos = nextPos
		a.vel = nextVel
		return
	}

	// 2. Crossed into the next polygon in the corridor (most common transition).
	if len(a.corridor) > 1 {
		p := a.portals[0]
		if !p.offMesh && a.mesh.containsRef(a.corridor[1], nextPos) {
			if p.flags != 0 && a.cfg.OnLink != nil {
				cross := closestPointOnSegment(a.pos, p.left, p.right)
				a.beginLinkTraversal(NavLinkEvent{
					FromPoly: int(p.from.Poly),
					ToPoly:   int(p.to.Poly),
					FromRef:  p.from,
					ToRef:    p.to,
					Start:    toPoint(cross),
					End:      toPoint(nextPos),
					Flags:    p.flags,
					LinkID:   p.linkID,
					OffMesh:  false,
				})
				a.stepLinkTraversal(dt)
				return
			}
			a.corridor = a.corridor[1:]
			a.portals = a.portals[1:]
			a.pos = nextPos
			a.vel = nextVel
			return
		}
	}

	// 3. Crossed multiple thin polygons in one step along the corridor (up to first off-mesh or flagged link).
	for k := 2; k < len(a.corridor); k++ {
		prevP := a.portals[k-1]
		if prevP.offMesh || (prevP.flags != 0 && a.cfg.OnLink != nil) {
			break
		}
		if a.mesh.containsRef(a.corridor[k], nextPos) {
			a.corridor = a.corridor[k:]
			a.portals = a.portals[k:]
			a.pos = nextPos
			a.vel = nextVel
			return
		}
	}

	a.advancePositionOffCorridor(curPoly, nextPos, nextVel)
}

func (a *NavAgent) advancePositionOffCorridor(curPoly NavPolyRef, nextPos, nextVel vec2) {
	filter := a.navFilter()
	// 4. Stepped into an adjacent non-corridor neighbor polygon.
	var enteredRef NavPolyRef
	entered := false
	a.repairScratch.neighbors = a.mesh.appendNeighborPortals(curPoly, a.repairScratch.neighbors[:0])
	for i := range a.repairScratch.neighbors {
		p := a.repairScratch.neighbors[i]
		if p.offMesh || !a.mesh.allowsRef(p.to, filter) {
			continue
		}
		if a.mesh.containsRef(p.to, nextPos) {
			enteredRef = p.to
			entered = true
			break
		}
	}
	if entered {
		a.pos = nextPos
		a.vel = nextVel
		if !a.repairCorridorStart(enteredRef, true) {
			a.needsReplan = true
		} else {
			a.rewatchTiledCorridorIfNeeded()
		}
		return
	}

	// 5. Stepped into another polygon on the mesh (e.g. across a thin corner triangle).
	if fp, ok := a.mesh.findPolyRef(nextPos, filter); ok {
		a.pos = nextPos
		a.vel = nextVel
		if !a.repairCorridorStart(fp, true) {
			a.needsReplan = true
		} else {
			a.rewatchTiledCorridorIfNeeded()
		}
		return
	}

	// 6. Stepped slightly outside the navmesh boundary: clamp to closest point on curPoly or its
	// connected neighbors and slide velocity tangentially along the wall edge.
	bestPoly := curPoly
	bestPt := a.mesh.closestPointOnRef(curPoly, nextPos)
	bestDistSq := distSq(nextPos, bestPt)

	for i := range a.repairScratch.neighbors {
		p := a.repairScratch.neighbors[i]
		if p.offMesh || !a.mesh.allowsRef(p.to, filter) {
			continue
		}
		cp := a.mesh.closestPointOnRef(p.to, nextPos)
		d2 := distSq(nextPos, cp)
		// Prefer corridor[1] on ties so rounding an inner corner slides forward cleanly.
		better := d2 < bestDistSq-1e-12
		if !better && len(a.corridor) > 1 && p.to == a.corridor[1] && math.Abs(d2-bestDistSq) <= 1e-12 {
			better = true
		}
		if better {
			bestDistSq = d2
			bestPoly = p.to
			bestPt = cp
		}
	}

	push := bestPt.sub(nextPos)
	if plen := push.len(); plen > 1e-9 {
		n := push.scale(1 / plen)
		if vn := nextVel.dot(n); vn < 0 {
			nextVel = nextVel.sub(n.scale(vn))
		}
	}
	a.pos = bestPt
	a.vel = nextVel
	if bestPoly != curPoly {
		if !a.repairCorridorStart(bestPoly, false) {
			a.needsReplan = true
		} else {
			a.rewatchTiledCorridorIfNeeded()
		}
	}
}

func (a *NavAgent) beginLinkTraversal(ev NavLinkEvent) {
	a.traversingLink = true
	a.activeLink = ev
	a.activeLinkTo = ev.ToRef
	a.vel = vec2{}
}

func (a *NavAgent) stepLinkTraversal(dt time.Duration) {
	ev := a.activeLink
	toRef := a.activeLinkTo
	if a.cfg.OnLink != nil {
		if !a.cfg.OnLink(a, ev, dt) {
			return
		}
		a.traversingLink = false
		if a.mesh == nil || !a.hasTarget {
			return
		}
		// If callback returned true without moving the agent into ToRef, advance to link End.
		if a.mesh.validRef(toRef) && !a.mesh.containsRef(toRef, a.pos) {
			a.pos = toVec2(ev.End)
		}
		if len(a.corridor) > 1 && a.corridor[1] == toRef {
			a.corridor = a.corridor[1:]
			a.portals = a.portals[1:]
		} else if a.mesh.validRef(toRef) {
			if !a.repairCorridorStart(toRef, false) {
				a.needsReplan = true
			} else {
				a.rewatchTiledCorridorIfNeeded()
			}
		} else {
			a.needsReplan = true
		}
		return
	}

	// Default off-mesh link traversal: move linearly toward End at MaxSpeed.
	end := toVec2(ev.End)
	diff := end.sub(a.pos)
	d := diff.len()
	stepDist := float64(a.cfg.MaxSpeed) * dt.Seconds()
	if d <= stepDist || d <= 1e-6 {
		a.pos = end
		a.vel = vec2{}
		a.traversingLink = false
		if len(a.corridor) > 1 && a.corridor[1] == toRef {
			a.corridor = a.corridor[1:]
			a.portals = a.portals[1:]
		}
		return
	}
	a.vel = diff.scale(float64(a.cfg.MaxSpeed) / d)
	a.pos = a.pos.add(diff.scale(stepDist / d))
}

// syncStartPolygon resolves the polygon currently containing a.pos and repairs the corridor start locally.
func (a *NavAgent) syncStartPolygon(countRepair bool) bool {
	if a.mesh == nil || len(a.corridor) == 0 {
		return false
	}
	cur := a.corridor[0]
	if a.mesh.containsRef(cur, a.pos) {
		return true
	}

	// Check connected neighbors of corridor[0] first for locality.
	filter := a.navFilter()
	var foundPoly NavPolyRef
	found := false
	if a.mesh.validRef(cur) {
		a.repairScratch.neighbors = a.mesh.appendNeighborPortals(cur, a.repairScratch.neighbors[:0])
		for i := range a.repairScratch.neighbors {
			p := a.repairScratch.neighbors[i]
			if !p.offMesh && a.mesh.allowsRef(p.to, filter) && a.mesh.containsRef(p.to, a.pos) {
				foundPoly = p.to
				found = true
				break
			}
		}
	}
	if !found {
		foundPoly, found = a.mesh.findPolyRef(a.pos, filter)
	}
	if !found {
		if a.mesh.isTiled() {
			if ref, clamped, ok := a.recoverToNearestValid(filter); ok {
				a.pos = clamped
				foundPoly = ref
				found = true
			} else {
				return false
			}
		} else {
			if ref, _, ok := a.mesh.nearestPolyRef(a.pos, filter); ok {
				foundPoly = ref
				found = true
			} else {
				return false
			}
		}
	}
	if a.repairCorridorStart(foundPoly, countRepair) {
		a.rewatchTiledCorridorIfNeeded()
		return true
	}
	return false
}

// repairCorridorStart updates a.corridor so it begins at curPoly without running a full A* replan.
// It handles: (1) already at corridor[0], (2) jumping ahead to corridor[k], and (3) prepending a
// bounded BFS bridge of up to cfg.MaxRepairDepth adjacent polygons when pushed onto a neighbor.
func (a *NavAgent) repairCorridorStart(curPoly NavPolyRef, countRepair bool) bool {
	if len(a.corridor) == 0 || !a.mesh.validRef(curPoly) {
		return false
	}
	if a.corridor[0] == curPoly {
		return true
	}

	// Check if curPoly is already later in the corridor.
	for k := len(a.corridor) - 1; k >= 1; k-- {
		if a.corridor[k] == curPoly {
			a.corridor = a.corridor[k:]
			a.portals = a.portals[k:]
			if countRepair {
				a.localRepairs++
			}
			return true
		}
	}

	// Bounded BFS from curPoly to find a short bridge back into a.corridor.
	sc := &a.repairScratch
	useProbe := len(a.corridor) > navRepairLinearThreshold
	if useProbe {
		sc.resetProbe(len(a.corridor))
		for i, p := range a.corridor {
			sc.probePut(p, int32(i))
		}
	}

	maxDepth := a.cfg.MaxRepairDepth
	queue := append(sc.queue[:0], navRepairBFSNode{poly: curPoly, parentIdx: -1, depth: 0})
	visited := append(sc.visited[:0], curPoly)
	filter := a.navFilter()

	bestFound := false
	bestNodeIdx := -1
	bestCorridorK := -1
	bestTotalLen := math.MaxInt
	bestBridgeDepth := math.MaxInt

	for head := 0; head < len(queue); head++ {
		node := queue[head]
		if node.depth >= maxDepth {
			continue
		}
		sc.neighbors = a.mesh.appendNeighborPortals(node.poly, sc.neighbors[:0])
		for ni := range sc.neighbors {
			p := sc.neighbors[ni]
			if p.offMesh || !a.mesh.allowsRef(p.to, filter) {
				continue
			}
			nb := p.to
			k := -1
			if useProbe {
				if v, ok := sc.probeGet(nb); ok {
					k = int(v)
				}
			} else {
				for idx := len(a.corridor) - 1; idx >= 0; idx-- {
					if a.corridor[idx] == nb {
						k = idx
						break
					}
				}
			}
			if k >= 0 {
				bridgeDepth := node.depth + 1
				totalLen := bridgeDepth + (len(a.corridor) - 1 - k)
				if !bestFound ||
					totalLen < bestTotalLen ||
					(totalLen == bestTotalLen && bridgeDepth < bestBridgeDepth) ||
					(totalLen == bestTotalLen && bridgeDepth == bestBridgeDepth && k > bestCorridorK) {
					bestFound = true
					bestTotalLen = totalLen
					bestBridgeDepth = bridgeDepth
					bestCorridorK = k
					bestNodeIdx = len(queue)
					queue = append(queue, navRepairBFSNode{
						poly:      nb,
						parentIdx: head,
						portal:    p,
						depth:     bridgeDepth,
					})
				}
				continue
			}
			if slices.Contains(visited, nb) {
				continue
			}
			visited = append(visited, nb)
			queue = append(queue, navRepairBFSNode{
				poly:      nb,
				parentIdx: head,
				portal:    p,
				depth:     node.depth + 1,
			})
		}
	}
	sc.queue = queue
	sc.visited = visited

	if !bestFound {
		return false
	}

	// Reconstruct bridge from curPoly -> ... -> a.corridor[bestCorridorK].
	bridgePolys := sc.bridgePolys[:0]
	bridgePortals := sc.bridgePortals[:0]
	for idx := bestNodeIdx; idx >= 0; idx = queue[idx].parentIdx {
		n := queue[idx]
		if n.parentIdx >= 0 {
			bridgePortals = append(bridgePortals, n.portal)
		}
		if idx != bestNodeIdx {
			bridgePolys = append(bridgePolys, n.poly)
		}
	}
	slices.Reverse(bridgePolys)
	slices.Reverse(bridgePortals)
	sc.bridgePolys = bridgePolys
	sc.bridgePortals = bridgePortals

	corridorBuf := append(sc.corridorBuf[:0], bridgePolys...)
	corridorBuf = append(corridorBuf, a.corridor[bestCorridorK:]...)
	sc.corridorBuf = corridorBuf

	portalsBuf := append(sc.portalsBuf[:0], bridgePortals...)
	portalsBuf = append(portalsBuf, a.portals[bestCorridorK:]...)
	sc.portalsBuf = portalsBuf

	a.assignCorridor(corridorBuf, portalsBuf)
	if countRepair {
		a.localRepairs++
	}
	return true
}

// repairCorridorGap bridges the valid prefix a.corridor[:prefixLen] across a stale gap to the
// valid suffix a.corridor[tailStart:] using a bounded BFS up to cfg.MaxRepairDepth hops.
func (a *NavAgent) repairCorridorGap(prefixLen, tailStart int) bool {
	if prefixLen <= 0 || tailStart >= len(a.corridor) {
		return false
	}
	startRef := a.corridor[prefixLen-1]
	if !a.mesh.validRef(startRef) {
		return false
	}
	prefix := a.corridor[:prefixLen]
	tail := a.corridor[tailStart:]

	sc := &a.repairScratch
	useProbe := prefixLen+len(tail) > navRepairLinearThreshold
	if useProbe {
		sc.resetProbe(prefixLen + len(tail))
		for _, ref := range prefix {
			sc.probePut(ref, -1)
		}
		for i, ref := range tail {
			sc.probePut(ref, int32(i))
		}
	}

	maxDepth := a.cfg.MaxRepairDepth
	queue := append(sc.queue[:0], navRepairBFSNode{poly: startRef, parentIdx: -1, depth: 0})
	visited := append(sc.visited[:0], startRef)
	filter := a.navFilter()

	bestFound := false
	bestNodeIdx := -1
	bestTailK := -1
	bestTotalLen := math.MaxInt
	bestBridgeDepth := math.MaxInt

	for head := 0; head < len(queue); head++ {
		node := queue[head]
		if node.depth >= maxDepth {
			continue
		}
		sc.neighbors = a.mesh.appendNeighborPortals(node.poly, sc.neighbors[:0])
		for ni := range sc.neighbors {
			p := sc.neighbors[ni]
			if p.offMesh || !a.mesh.allowsRef(p.to, filter) {
				continue
			}
			nb := p.to
			tailK := -1
			inPrefix := false
			if useProbe {
				if v, ok := sc.probeGet(nb); ok {
					if v >= 0 {
						tailK = int(v)
					} else {
						inPrefix = true
					}
				}
			} else {
				for idx := len(tail) - 1; idx >= 0; idx-- {
					if tail[idx] == nb {
						tailK = idx
						break
					}
				}
				if tailK < 0 {
					inPrefix = slices.Contains(prefix, nb)
				}
			}
			if tailK >= 0 {
				bridgeDepth := node.depth + 1
				totalLen := bridgeDepth + (len(tail) - 1 - tailK)
				if !bestFound ||
					totalLen < bestTotalLen ||
					(totalLen == bestTotalLen && bridgeDepth < bestBridgeDepth) ||
					(totalLen == bestTotalLen && bridgeDepth == bestBridgeDepth && tailK > bestTailK) {
					bestFound = true
					bestTotalLen = totalLen
					bestBridgeDepth = bridgeDepth
					bestTailK = tailK
					bestNodeIdx = len(queue)
					queue = append(queue, navRepairBFSNode{
						poly:      nb,
						parentIdx: head,
						portal:    p,
						depth:     bridgeDepth,
					})
				}
				continue
			}
			if inPrefix || slices.Contains(visited, nb) {
				continue
			}
			visited = append(visited, nb)
			queue = append(queue, navRepairBFSNode{
				poly:      nb,
				parentIdx: head,
				portal:    p,
				depth:     node.depth + 1,
			})
		}
	}
	sc.queue = queue
	sc.visited = visited

	if !bestFound {
		return false
	}

	bridgeInterior := sc.bridgePolys[:0]
	bridgePortals := sc.bridgePortals[:0]
	for idx := bestNodeIdx; idx > 0; idx = queue[idx].parentIdx {
		n := queue[idx]
		bridgePortals = append(bridgePortals, n.portal)
		if idx != bestNodeIdx {
			bridgeInterior = append(bridgeInterior, n.poly)
		}
	}
	slices.Reverse(bridgeInterior)
	slices.Reverse(bridgePortals)
	sc.bridgePolys = bridgeInterior
	sc.bridgePortals = bridgePortals

	tailRem := tail[bestTailK:]
	tailPortalsRem := a.portals[tailStart+bestTailK:]

	corridorBuf := append(sc.corridorBuf[:0], prefix...)
	corridorBuf = append(corridorBuf, bridgeInterior...)
	corridorBuf = append(corridorBuf, tailRem...)
	sc.corridorBuf = corridorBuf

	portalsBuf := append(sc.portalsBuf[:0], a.portals[:prefixLen-1]...)
	portalsBuf = append(portalsBuf, bridgePortals...)
	portalsBuf = append(portalsBuf, tailPortalsRem...)
	sc.portalsBuf = portalsBuf

	a.assignCorridor(corridorBuf, portalsBuf)
	a.localRepairs++
	return true
}

// repairCorridorEnd updates the tail of a.corridor to reach goalPoly without a full A* replan.
func (a *NavAgent) repairCorridorEnd(goalPoly NavPolyRef) bool {
	n := len(a.corridor)
	if n == 0 || !a.mesh.validRef(goalPoly) {
		return false
	}
	lastPoly := a.corridor[n-1]
	if lastPoly == goalPoly {
		return true
	}

	// Target moved backward onto an earlier polygon already in the corridor: truncate tail.
	for k := 0; k < n-1; k++ {
		if a.corridor[k] == goalPoly {
			a.corridor = a.corridor[:k+1]
			a.portals = a.portals[:k]
			a.localRepairs++
			a.tailExtensions = 0
			return true
		}
	}

	// Bounded BFS from lastPoly up to MaxRepairDepth hops to reach goalPoly locally.
	sc := &a.repairScratch
	maxDepth := a.cfg.MaxRepairDepth
	queue := append(sc.queue[:0], navRepairBFSNode{poly: lastPoly, parentIdx: -1, depth: 0})
	visited := append(sc.visited[:0], lastPoly)
	filter := a.navFilter()

	foundIdx := -1
	for head := 0; head < len(queue) && foundIdx < 0; head++ {
		node := queue[head]
		if node.depth >= maxDepth {
			continue
		}
		sc.neighbors = a.mesh.appendNeighborPortals(node.poly, sc.neighbors[:0])
		for ni := range sc.neighbors {
			p := sc.neighbors[ni]
			if p.offMesh || !a.mesh.allowsRef(p.to, filter) {
				continue
			}
			nb := p.to
			if nb == goalPoly {
				foundIdx = len(queue)
				queue = append(queue, navRepairBFSNode{
					poly:      nb,
					parentIdx: head,
					portal:    p,
					depth:     node.depth + 1,
				})
				break
			}
			if slices.Contains(visited, nb) {
				continue
			}
			visited = append(visited, nb)
			queue = append(queue, navRepairBFSNode{
				poly:      nb,
				parentIdx: head,
				portal:    p,
				depth:     node.depth + 1,
			})
		}
	}
	sc.queue = queue
	sc.visited = visited

	if foundIdx < 0 {
		return false
	}

	extPolys := sc.bridgePolys[:0]
	extPortals := sc.bridgePortals[:0]
	for idx := foundIdx; idx > 0; idx = queue[idx].parentIdx {
		extPolys = append(extPolys, queue[idx].poly)
		extPortals = append(extPortals, queue[idx].portal)
	}
	slices.Reverse(extPolys)
	slices.Reverse(extPortals)
	sc.bridgePolys = extPolys
	sc.bridgePortals = extPortals

	for i, ep := range extPolys {
		// Trim loops if the extension re-enters an earlier corridor polygon.
		loopIdx := slices.Index(a.corridor, ep)
		if loopIdx >= 0 {
			a.corridor = a.corridor[:loopIdx+1]
			a.portals = a.portals[:loopIdx]
			continue
		}
		a.corridor = append(a.corridor, ep)
		a.portals = append(a.portals, extPortals[i])
	}

	a.localRepairs++
	a.tailExtensions++
	// Schedule a throttled full replan after repeated local tail extensions so the path stays optimal.
	if a.tailExtensions >= a.cfg.MaxRepairDepth {
		a.needsReplan = true
	}
	return true
}

// NavAgentGroupConfig configures budgeted and staggered replanning across a group of 2D NavAgents.
type NavAgentGroupConfig struct {
	// MaxReplansPerStep caps how many agents perform a full A* replan in a single Step.
	// Defaults to 4 when <= 0.
	MaxReplansPerStep int
	// ReplanInterval sets the minimum duration between full replans for agents whose own
	// NavAgentConfig.ReplanInterval is 0.
	ReplanInterval time.Duration
	// StaggerStride spreads full replan eligibility across steps using agentID%stride == step%stride.
	// Defaults to 1 (every agent is eligible in round-robin order up to MaxReplansPerStep).
	StaggerStride int
}

// NavAgentGroup coordinates multiple 2D NavAgents with throttled, round-robin budgeted, and
// optionally staggered replanning so large groups chasing moving targets never spike a single frame.
type NavAgentGroup struct {
	cfg             NavAgentGroupConfig
	agents          []*NavAgent
	nextID          uint64
	steps           uint64
	cursor          int
	lastStepReplans int
	totalReplans    int
}

// NewNavAgentGroup constructs a NavAgentGroup with the given replan budget and staggering settings.
func NewNavAgentGroup(cfg NavAgentGroupConfig) *NavAgentGroup {
	if cfg.MaxReplansPerStep <= 0 {
		cfg.MaxReplansPerStep = 4
	}
	if cfg.ReplanInterval < 0 {
		cfg.ReplanInterval = 0
	}
	if cfg.StaggerStride <= 0 {
		cfg.StaggerStride = 1
	}
	return &NavAgentGroup{cfg: cfg}
}

// Add creates a new NavAgent on mesh, registers it in the group, and returns it.
func (g *NavAgentGroup) Add(mesh *NavMesh, pos core.Point, cfg NavAgentConfig) *NavAgent {
	a := NewNavAgent(mesh, pos, cfg)
	g.AddAgent(a)
	return a
}

// AddTiled creates a new NavAgent on a dynamic TiledNavMesh, registers it in the group, and returns it.
func (g *NavAgentGroup) AddTiled(mesh *TiledNavMesh, pos core.Point, cfg NavAgentConfig) *NavAgent {
	a := NewNavAgentTiled(mesh, pos, cfg)
	g.AddAgent(a)
	return a
}

// AddAgent attaches an existing NavAgent to the group.
func (g *NavAgentGroup) AddAgent(a *NavAgent) {
	if g == nil || a == nil || a.group == g {
		return
	}
	if a.group != nil {
		a.group.Remove(a)
	}
	g.nextID++
	a.id = g.nextID
	a.group = g
	g.agents = append(g.agents, a)
}

// Remove detaches a from the group while preserving deterministic ordering of remaining agents.
func (g *NavAgentGroup) Remove(a *NavAgent) bool {
	if g == nil || a == nil || a.group != g {
		return false
	}
	idx := slices.Index(g.agents, a)
	if idx < 0 {
		return false
	}
	g.agents = slices.Delete(g.agents, idx, idx+1)
	a.group = nil
	if len(g.agents) == 0 {
		g.cursor = 0
	} else if g.cursor >= len(g.agents) {
		g.cursor = 0
	}
	return true
}

// Agents returns the group's agents in deterministic registration order.
func (g *NavAgentGroup) Agents() []*NavAgent { return g.agents }

// Len returns the number of agents in the group.
func (g *NavAgentGroup) Len() int { return len(g.agents) }

// Steps returns the number of times Step has advanced this group.
func (g *NavAgentGroup) Steps() uint64 { return g.steps }

// LastStepReplans returns how many full A* replans executed during the most recent Step.
func (g *NavAgentGroup) LastStepReplans() int { return g.lastStepReplans }

// TotalReplans returns the cumulative number of full A* replans executed by Step across all agents.
func (g *NavAgentGroup) TotalReplans() int { return g.totalReplans }

// Step advances every agent in the group by dt while strictly bounding full A* replans to
// MaxReplansPerStep in deterministic round-robin order.
func (g *NavAgentGroup) Step(dt time.Duration) {
	g.step(dt, nil)
}

// StepWithVelocities advances the group by dt like Step, with the same replan budget and stagger,
// but steers agent i toward velocities[i] instead of its DesiredVelocity, as StepWithVelocity does
// for a standalone agent. Agents past the end of velocities steer toward their DesiredVelocity,
// and non-finite velocities are treated as zero.
func (g *NavAgentGroup) StepWithVelocities(velocities []core.Point, dt time.Duration) {
	g.step(dt, velocities)
}

// PrepareStep runs the pre-step validation, local corridor repairs, and budgeted round-robin
// replans for dt without advancing agent positions yet. Pair with MoveWithVelocities when an
// avoidance solver (such as ai.NavCrowd) needs up-to-date corridors and DesiredVelocity values
// after budgeted replans before steering agents.
func (g *NavAgentGroup) PrepareStep(dt time.Duration) {
	if g == nil || dt <= 0 {
		return
	}
	g.steps++
	g.lastStepReplans = 0
	n := len(g.agents)
	if n == 0 {
		return
	}

	// Phase 1: tick cooldowns, detect mesh revisions or watched tile changes, and perform cheap local corridor repairs.
	for _, a := range g.agents {
		a.tickPreStep(dt)
	}

	// Phase 2: execute up to MaxReplansPerStep full replans in deterministic round-robin order.
	budget := g.cfg.MaxReplansPerStep
	stride := uint64(g.cfg.StaggerStride)
	startCursor := g.cursor % n
	nextCursor := startCursor

	for offset := 0; offset < n && budget > 0; offset++ {
		idx := (startCursor + offset) % n
		a := g.agents[idx]
		if !a.hasTarget || !a.needsReplan || a.replanCooldown > 0 {
			continue
		}
		if stride > 1 && (a.id%stride) != (g.steps%stride) {
			continue
		}
		a.replanNow()
		if a.cfg.ReplanInterval == 0 && g.cfg.ReplanInterval > 0 {
			a.replanCooldown = g.cfg.ReplanInterval
		}
		budget--
		g.lastStepReplans++
		g.totalReplans++
		nextCursor = (idx + 1) % n
	}
	g.cursor = nextCursor
}

// MoveWithVelocities runs the movement phase of a group step for dt after PrepareStep,
// steering agent i toward velocities[i] (or toward DesiredVelocity when i >= len(velocities)).
// Non-finite velocities are treated as zero.
func (g *NavAgentGroup) MoveWithVelocities(velocities []core.Point, dt time.Duration) {
	g.MoveWithVelocitiesMasked(velocities, nil, dt)
}

// MoveWithVelocitiesMasked runs the movement phase of a group step for dt after PrepareStep,
// like MoveWithVelocities, skipping any agent i where i < len(skip) && skip[i].
func (g *NavAgentGroup) MoveWithVelocitiesMasked(velocities []core.Point, skip []bool, dt time.Duration) {
	if g == nil || dt <= 0 {
		return
	}
	for i, a := range g.agents {
		if i < len(skip) && skip[i] {
			continue
		}
		if i >= len(velocities) {
			a.stepMovement(dt)
			continue
		}
		vel := toVec2(velocities[i])
		if !isFiniteVec2(vel) {
			vel = vec2{}
		}
		a.stepMovementWith(dt, &vel)
	}
}

func (g *NavAgentGroup) step(dt time.Duration, velocities []core.Point) {
	if g == nil || dt <= 0 {
		return
	}
	g.PrepareStep(dt)
	g.MoveWithVelocities(velocities, dt)
}

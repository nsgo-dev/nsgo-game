package pathfind3d

import (
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// NavAgentState reports the navigation status of a 3D NavAgent.
type NavAgentState uint8

const (
	// NavAgentIdle indicates the agent has no active navigation target.
	NavAgentIdle NavAgentState = iota
	// NavAgentMoving indicates the agent is actively following its 3D polygon corridor toward its target.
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

// NavLinkEvent describes a flagged shared-edge or off-mesh 3D link transition encountered by a NavAgent.
type NavLinkEvent struct {
	FromPoly int
	ToPoly   int
	FromRef  NavPolyRef
	ToRef    NavPolyRef
	Start    math3d.Vec3
	End      math3d.Vec3
	Radius   float32
	Area     NavArea
	Flags    uint32
	LinkID   int
	UserData any
	OffMesh  bool
}

// NavAgentConfig configures steering, arrival, corridor repair, replan throttling, and off-mesh link traversal for a 3D NavAgent.
type NavAgentConfig struct {
	// MaxSpeed is the maximum horizontal movement speed in world units per second. Defaults to 5 when <= 0.
	MaxSpeed float32
	// MaxAcceleration caps how fast horizontal velocity changes in world units per second squared.
	// Defaults to 4 * MaxSpeed when <= 0.
	MaxAcceleration float32
	// Radius is the agent's body radius in world units. Defaults to 0.4 when <= 0.
	Radius float32
	// StoppingDistance is the 3D distance from the goal within which the agent counts as arrived.
	// Defaults to max(Radius, 0.25) when <= 0.
	StoppingDistance float32
	// ArrivalRadius is the distance from the goal inside which the agent slows down smoothly.
	// Defaults to max(StoppingDistance*3, MaxSpeed*MaxSpeed/(2*MaxAcceleration)*2) when <= 0.
	ArrivalRadius float32
	// RecoveryRadius is the maximum horizontal distance to move an agent onto the nearest valid
	// walkable point when its current polygon on a TiledNavMesh is carved away or unloaded; if no
	// valid polygon lies within RecoveryRadius the agent reports NavAgentUnreachable.
	// Defaults to max(Radius*4, ArrivalRadius, 2) when <= 0.
	RecoveryRadius float32
	// ReplanInterval is the minimum simulation duration between automatic full A* replans.
	// Zero allows immediate replanning whenever the corridor becomes invalid.
	ReplanInterval time.Duration
	// MaxRepairDepth is the maximum number of adjacent bridge polygons searched locally when
	// repairing a displaced corridor start, stale gap, or moved target before falling back to a full A* replan.
	// Defaults to 2 when <= 0.
	MaxRepairDepth int
	// Filter optionally restricts which 3D polygons this agent may traverse and sets per-area costs.
	// When nil, DefaultNavFilter() is used (all walkable non-disabled polygons at unit cost).
	Filter *NavFilter
	// OnLink is an optional callback invoked on each step while traversing an off-mesh link or
	// crossing a flagged shared-edge portal. Return true when the transition is complete; return
	// false to keep control of the agent on subsequent steps. When nil, off-mesh links traverse
	// linearly in 3D at MaxSpeed and flagged shared-edge portals are crossed automatically.
	OnLink func(agent *NavAgent, link NavLinkEvent, dt time.Duration) bool
}

func sanitizeNavAgentConfig(cfg NavAgentConfig) NavAgentConfig {
	if !isFinite32(cfg.MaxSpeed) || cfg.MaxSpeed <= 0 {
		cfg.MaxSpeed = 5
	}
	if !isFinite32(cfg.MaxAcceleration) || cfg.MaxAcceleration <= 0 {
		cfg.MaxAcceleration = 4 * cfg.MaxSpeed
	}
	if !isFinite32(cfg.Radius) || cfg.Radius <= 0 {
		cfg.Radius = 0.4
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
	return cfg
}

func isFinite32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func isFiniteVec3(v math3d.Vec3) bool {
	return isFinite32(v.X) && isFinite32(v.Y) && isFinite32(v.Z)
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
		uint64(r.Tile.Z)*0xc2b2ae3d27d4eb4f ^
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
	coord   world3d.ChunkCoord
	version uint64
}

// NavAgent navigates a 3D NavMesh or TiledNavMesh by maintaining an active corridor of NavPolyRef
// references, steering smoothly along XZ toward the next funnel corner while tracking exact 3D
// surface height across sloped ramps and multi-level bridges, repairing its corridor locally when
// pushed, when the target shifts, or when watched tiles change, and invoking callbacks for
// off-mesh or flagged links.
//
// NavAgent is deterministic on fixed gameloop.Loop steps and is not safe for concurrent use.
type NavAgent struct {
	mesh         navAgentMesh
	meshRevision uint64
	cfg          NavAgentConfig

	pos       math3d.Vec3
	vel       math3d.Vec3
	target    math3d.Vec3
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
	watchedTiles       []world3d.ChunkCoord
	detourTiles        []navDetourTile
	corridorDirty      bool
	partialCorridor    bool
	partialGoal        math3d.Vec3
	allowPartialOnFail bool
	failedRev          uint64
	boundaryScratch    navBoundaryScratch
	repairScratch      navRepairScratch

	group *NavAgentGroup
	id    uint64
}

// NewNavAgent constructs a 3D navigation agent placed at pos on mesh.
// If pos lies over a walkable polygon within VerticalTolerance, its Y coordinate is snapped to the surface.
func NewNavAgent(mesh *NavMesh, pos math3d.Vec3, cfg NavAgentConfig) *NavAgent {
	var m navAgentMesh
	if mesh != nil {
		m = mesh
	}
	return newNavAgentWithMesh(m, pos, cfg)
}

// NewNavAgentTiled constructs a 3D navigation agent placed at pos on a dynamic TiledNavMesh.
// If pos lies over a walkable polygon within VerticalTolerance, its Y coordinate is snapped to the surface.
// Call Close when discarding an agent attached to a long-lived TiledNavMesh to release its tile watcher.
func NewNavAgentTiled(mesh *TiledNavMesh, pos math3d.Vec3, cfg NavAgentConfig) *NavAgent {
	var m navAgentMesh
	if mesh != nil {
		m = mesh
	}
	return newNavAgentWithMesh(m, pos, cfg)
}

func newNavAgentWithMesh(mesh navAgentMesh, pos math3d.Vec3, cfg NavAgentConfig) *NavAgent {
	if !isFiniteVec3(pos) {
		pos = math3d.Vec3{}
	}
	cfg = sanitizeNavAgentConfig(cfg)
	a := &NavAgent{
		mesh:  mesh,
		cfg:   cfg,
		pos:   pos,
		state: NavAgentIdle,
	}
	if mesh != nil {
		a.meshRevision = mesh.Revision()
		if ref, ok := mesh.findPolyRef(pos, a.navFilter()); ok {
			a.pos.Y = mesh.heightAtRef(ref, pos.X, pos.Z, pos.Y)
		}
	}
	return a
}

// Config returns the sanitized configuration of the agent.
func (a *NavAgent) Config() NavAgentConfig {
	if a == nil {
		return NavAgentConfig{}
	}
	return a.cfg
}

// Pos returns the agent's current 3D position.
func (a *NavAgent) Pos() math3d.Vec3 {
	if a == nil {
		return math3d.Vec3{}
	}
	return a.pos
}

// Vel returns the agent's current 3D velocity.
func (a *NavAgent) Vel() math3d.Vec3 {
	if a == nil {
		return math3d.Vec3{}
	}
	return a.vel
}

// State returns the agent's current navigation state.
func (a *NavAgent) State() NavAgentState {
	if a == nil {
		return NavAgentIdle
	}
	return a.state
}

// Target returns the agent's current target position (zero when idle).
func (a *NavAgent) Target() math3d.Vec3 {
	if a == nil {
		return math3d.Vec3{}
	}
	return a.target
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
// attached mesh at the agent's 3D position.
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

// CollectBoundarySegments appends impassable boundary wall segments of the agent's 3D navigation
// mesh within horizontal radius of the agent's current position to dst[:0], traversing only
// shared-edge walkable polygons allowed by the agent's NavFilter (so stacked floors above or
// below are never mixed). Reuses dst and internal scratch storage for zero heap allocations
// after warm-up.
func (a *NavAgent) CollectBoundarySegments(dst []NavBoundarySegment, radius float32) []NavBoundarySegment {
	dst = dst[:0]
	if a == nil || a.mesh == nil || a.mesh.isEmpty() || !isFinite32(radius) || radius <= 0 || !isFiniteVec3(a.pos) {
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

// MoveOnSurface displaces the agent from its current 3D position toward target along the attached
// navmesh surface without leaving walkable polygons allowed by its NavFilter or jumping between
// vertically separated floors, updates Y to the walked polygon's HeightAt, advances or locally
// repairs the active corridor as needed, and returns the resulting position.
// Non-finite targets and agents currently traversing a link are left unchanged.
func (a *NavAgent) MoveOnSurface(target math3d.Vec3) math3d.Vec3 {
	if a == nil {
		return math3d.Vec3{}
	}
	if !isFiniteVec3(target) || a.mesh == nil || a.mesh.isEmpty() || a.traversingLink {
		return a.pos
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
			var clamped math3d.Vec3
			curPoly, clamped, ok = a.mesh.nearestPolyRef(a.pos, filter)
			if !ok {
				return a.pos
			}
			a.pos = clamped
		}
	}

	var preferRef NavPolyRef
	if hasCorridor && len(a.corridor) > 1 && !a.portals[0].offMesh && (a.portals[0].flags == 0 || a.cfg.OnLink == nil) {
		preferRef = a.corridor[1]
	}

	endRef, endPos := a.mesh.stepSurface(curPoly, target, preferRef, filter)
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
	if a.state == NavAgentArrived && a.hasTarget && a.pos.Dist(a.target) > a.cfg.StoppingDistance {
		a.state = NavAgentMoving
	}
	return a.pos
}

// Close releases any tile watcher registered on a TiledNavMesh. It is safe to call more than once.
func (a *NavAgent) Close() {
	if a == nil {
		return
	}
	a.unwatch()
}

// SetVelocity overrides the agent's current velocity. Non-finite values are ignored.
func (a *NavAgent) SetVelocity(v math3d.Vec3) {
	if a == nil || !isFiniteVec3(v) {
		return
	}
	a.vel = v
}

// SetPosition updates the agent's 3D position (for example after physics knockback or external push).
// When the agent has an active corridor and is not mid-link, it attempts cheap local corridor
// repair immediately without running a full A* replan.
func (a *NavAgent) SetPosition(pos math3d.Vec3) {
	if a == nil || !isFiniteVec3(pos) {
		return
	}
	if pos != a.pos {
		a.failedRev = 0
	}
	a.pos = pos
	if !a.hasTarget || a.traversingLink {
		return
	}
	if a.mesh != nil && a.mesh.isTiled() && a.corridorDirty {
		a.validateTiledCorridor()
		if a.state == NavAgentUnreachable {
			return
		}
	}
	if a.state == NavAgentArrived && a.pos.Dist(a.target) > a.cfg.StoppingDistance {
		a.state = NavAgentMoving
	}
	if len(a.corridor) > 0 {
		if !a.syncStartPolygon(true) {
			a.needsReplan = true
		}
	}
}

// SetMesh attaches a new 3D NavMesh to the agent, releasing any previous watcher and invalidating
// any existing corridor so the agent replans.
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

// SetTiledMesh attaches a new 3D TiledNavMesh to the agent, releasing any previous watcher and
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

// SetFilter replaces the filter that restricts and prices the polygons the agent travels, nil for DefaultNavFilter, and invalidates any existing corridor so the agent replans. The agent keeps filter without copying it.
func (a *NavAgent) SetFilter(filter *NavFilter) {
	if a == nil {
		return
	}
	a.cfg.Filter = filter
	a.setNavMesh(a.mesh)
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
	a.target = math3d.Vec3{}
	a.vel = math3d.Vec3{}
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
	a.vel = math3d.Vec3{}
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

func (a *NavAgent) effectiveTarget() math3d.Vec3 {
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

func (a *NavAgent) recordDetourTile(coord world3d.ChunkCoord) {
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

func (a *NavAgent) collectWatchTiles() []world3d.ChunkCoord {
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
	slices.SortFunc(a.watchedTiles, compareChunkCoord)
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
		if _, found := slices.BinarySearchFunc(a.watchedTiles, ref.Tile, compareChunkCoord); !found {
			a.rewatchTiledCorridor()
			return
		}
	}
}

// SetTarget sets or updates the agent's 3D destination.
//
// When the agent already holds a valid corridor, SetTarget tries cheap local end-of-corridor
// repair (same polygon, corridor truncation, or bounded bridge extension) before scheduling a
// full A* replan. Agents managed by a NavAgentGroup defer full replans to NavAgentGroup.Step so
// MaxReplansPerStep is strictly respected.
func (a *NavAgent) SetTarget(target math3d.Vec3) {
	if a == nil || !isFiniteVec3(target) {
		return
	}
	prevHasTarget := a.hasTarget
	prevTarget := a.target
	a.target = target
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

	goalRef, ok := a.mesh.findPolyRef(target, a.navFilter())
	if !ok {
		a.detourTiles = a.detourTiles[:0]
		a.enterUnreachable()
		return
	}
	snapped := target
	snapped.Y = a.mesh.heightAtRef(goalRef, target.X, target.Z, target.Y)
	a.target = snapped

	if a.mesh.isTiled() && prevHasTarget && prevTarget == snapped {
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

	if len(a.corridor) > 0 && !a.needsReplan && !a.partialCorridor {
		if a.repairCorridorEnd(goalRef) {
			a.allowPartialOnFail = false
			a.rewatchTiledCorridorIfNeeded()
			if len(a.corridor) == 1 && a.pos.Dist(a.target) <= a.cfg.StoppingDistance {
				a.state = NavAgentArrived
				a.vel = math3d.Vec3{}
				a.detourTiles = a.detourTiles[:0]
			} else if a.state != NavAgentMoving {
				a.state = NavAgentMoving
			}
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

// NextCorner returns the next 3D funnel steering corner along the agent's remaining corridor.
// Returns (zero, false) when the agent has no valid corridor.
func (a *NavAgent) NextCorner() (math3d.Vec3, bool) {
	if a == nil || a.mesh == nil || !a.hasTarget || len(a.corridor) == 0 {
		return math3d.Vec3{}, false
	}
	if a.traversingLink {
		return a.activeLink.End, true
	}
	corner, _, _ := nextAgentFunnelCorner(a.pos, a.effectiveTarget(), a.portals)
	return corner, true
}

// Path returns the full 3D smoothed waypoint path (including slope/ramp transitions) from the
// agent's current position to its target along its active corridor, or nil when no valid corridor exists.
func (a *NavAgent) Path() []math3d.Vec3 {
	if a == nil || a.mesh == nil || !a.hasTarget || len(a.corridor) == 0 {
		return nil
	}
	goal := a.effectiveTarget()
	if len(a.corridor) == 1 {
		if a.pos.ApproxEqual(goal, 1e-5) {
			return []math3d.Vec3{a.pos}
		}
		return []math3d.Vec3{a.pos, goal}
	}
	return a.mesh.finalizeAgentCorridor(a.pos, goal, a.corridor, a.portals, a.navFilter())
}

// Step advances the 3D agent by fixed duration dt: ticks replan cooldown, detects mesh or watched-tile changes,
// repairs the corridor locally or replans if needed, steers toward the next funnel corner while
// tracking surface elevation, traverses off-mesh/flagged links, and settles cleanly on arrival.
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

// DesiredVelocity returns the horizontal (XZ) velocity Step would steer toward this step to follow the corridor: MaxSpeed toward the next funnel corner, slowed inside ArrivalRadius on the final segment. It is the preferred velocity to hand to an avoidance solver such as ai.ORCASolver's XZ step before StepWithVelocity, and is zero while the agent has no corridor, is idle or unreachable, rests within StoppingDistance of its target, or is traversing a link.
func (a *NavAgent) DesiredVelocity() math3d.Vec3 {
	return a.DesiredVelocityWithClearance(0)
}

// DesiredVelocityWithClearance returns the horizontal (XZ) desired velocity like DesiredVelocity,
// but shrinks intermediate shared-edge portals inward by up to clearance (capped at 45% of each
// portal's horizontal width) so agents with physical radius steer cleanly past doorway jambs and
// wall corners instead of aiming directly at corner vertices. Non-finite or non-positive clearance
// behaves identically to DesiredVelocity.
func (a *NavAgent) DesiredVelocityWithClearance(clearance float32) math3d.Vec3 {
	if a == nil || !a.hasTarget || a.mesh == nil || len(a.corridor) == 0 || a.traversingLink {
		return math3d.Vec3{}
	}
	if a.state == NavAgentIdle || a.state == NavAgentUnreachable {
		return math3d.Vec3{}
	}
	c := float64(clearance)
	if !isFinite32(clearance) || c <= 0 {
		c = 0
	}
	goal := a.effectiveTarget()
	corner, isGoal, offMeshIdx := nextAgentFunnelCornerInset(a.pos, goal, a.portals, c)
	if isGoal && a.pos.Dist(goal) <= a.cfg.StoppingDistance {
		return math3d.Vec3{}
	}
	vx, vz := a.steerVelocity(corner, isGoal, offMeshIdx, 0)
	return math3d.Vec3{X: float32(vx), Z: float32(vz)}
}

// StepWithVelocity advances a standalone agent by dt like Step, but steers toward the externally chosen horizontal velocity v (such as an ORCA result; v.Y is ignored because elevation follows the walked surface) instead of DesiredVelocity. The velocity is reached under MaxAcceleration and clamped to MaxSpeed, and the move goes through the same corridor repair, surface tracking, link traversal and arrival handling as Step. Agents owned by a NavAgentGroup are moved by the group's Step; calling StepWithVelocity on them moves them without the group's replan budget. Non-finite velocities are treated as zero.
func (a *NavAgent) StepWithVelocity(v math3d.Vec3, dt time.Duration) {
	if a == nil || dt <= 0 {
		return
	}
	a.tickPreStep(dt)
	if a.hasTarget && a.needsReplan && a.replanCooldown <= 0 {
		a.replanNow()
	}
	vel := [2]float64{float64(v.X), float64(v.Z)}
	if !isFinite32(v.X) || !isFinite32(v.Z) {
		vel = [2]float64{}
	}
	a.stepMovementWith(dt, &vel)
}

// steerVelocity returns the horizontal corridor-following velocity toward corner. When secs > 0 the speed is also capped so one step of secs never overshoots the goal or an off-mesh link entry.
func (a *NavAgent) steerVelocity(corner math3d.Vec3, isGoal bool, offMeshIdx int, secs float64) (float64, float64) {
	dx := float64(corner.X - a.pos.X)
	dz := float64(corner.Z - a.pos.Z)
	dXZ := math.Hypot(dx, dz)
	if dXZ <= 1e-9 {
		return 0, 0
	}
	speed := float64(a.cfg.MaxSpeed)
	if isGoal {
		d3 := float64(a.pos.Dist(a.effectiveTarget()))
		if slow := float64(a.cfg.ArrivalRadius); slow > 0 && d3 < slow {
			speed *= d3 / slow
		}
	}
	if secs > 0 && (isGoal || offMeshIdx >= 0) {
		// Never overshoot the target or a link entry in a single step.
		if maxStepSpeed := dXZ / secs; speed > maxStepSpeed {
			speed = maxStepSpeed
		}
	}
	return dx * (speed / dXZ), dz * (speed / dXZ)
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

func (a *NavAgent) recoverToNearestValid(filter NavFilter) (NavPolyRef, math3d.Vec3, bool) {
	r := a.cfg.RecoveryRadius
	if r <= 0 || a.mesh == nil {
		return NavPolyRef{}, math3d.Vec3{}, false
	}
	extY := a.mesh.verticalTol()
	if extY <= 0 {
		extY = defaultVerticalTolerance
	}
	ref, clamped, ok := a.mesh.nearestPointRef(a.pos, math3d.Vec3{X: r, Y: extY, Z: r}, filter)
	if !ok {
		return NavPolyRef{}, math3d.Vec3{}, false
	}
	dx := float64(clamped.X - a.pos.X)
	dz := float64(clamped.Z - a.pos.Z)
	if math.Hypot(dx, dz) > float64(r)+1e-4 {
		return NavPolyRef{}, math3d.Vec3{}, false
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

	for i := firstStale; i <= lastStale; i++ {
		if !a.mesh.allowsRef(a.corridor[i], filter) {
			a.recordDetourTile(a.corridor[i].Tile)
		}
	}

	if firstStale == 0 {
		a.traversingLink = false
		newStart, ok := a.mesh.findPolyRef(a.pos, filter)
		if !ok {
			var clamped math3d.Vec3
			newStart, clamped, ok = a.recoverToNearestValid(filter)
			if !ok {
				a.enterUnreachable()
				return
			}
			a.pos = clamped
		} else {
			a.pos.Y = a.mesh.heightAtRef(newStart, a.pos.X, a.pos.Z, a.pos.Y)
		}

		tailStart := lastStale + 1
		if tailStart < len(a.corridor) && !a.partialCorridor {
			a.corridor = a.corridor[tailStart:]
			a.portals = a.portals[tailStart:]
			if a.repairCorridorStart(newStart, true) {
				if a.state == NavAgentArrived && a.pos.Dist(a.target) > a.cfg.StoppingDistance {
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
				a.vel = math3d.Vec3{}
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
		a.vel = math3d.Vec3{}
		a.state = NavAgentUnreachable
		a.failedRev = a.mesh.Revision()
		return false
	}

	a.assignCorridor(polys, portals)
	a.partialCorridor = partial
	if partial {
		a.partialGoal = endPt
		a.failedRev = a.mesh.Revision()
		if len(a.corridor) == 1 && a.pos.Dist(a.partialGoal) <= a.cfg.StoppingDistance {
			a.enterUnreachable()
			return false
		}
		a.state = NavAgentMoving
		a.rewatchTiledCorridor()
		return true
	}

	a.failedRev = 0
	goalRef := a.corridor[len(a.corridor)-1]
	a.target.Y = a.mesh.heightAtRef(goalRef, a.target.X, a.target.Z, a.target.Y)
	if len(a.corridor) == 1 && a.pos.Dist(a.target) <= a.cfg.StoppingDistance {
		a.state = NavAgentArrived
		a.vel = math3d.Vec3{}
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

// stepMovementWith moves the agent one step, steering toward the horizontal velocity override when it is non-nil and toward the corridor's desired velocity otherwise.
func (a *NavAgent) stepMovementWith(dt time.Duration, override *[2]float64) {
	if !a.hasTarget || a.mesh == nil || a.mesh.isEmpty() {
		return
	}
	if a.state == NavAgentIdle || a.state == NavAgentUnreachable {
		return
	}
	if len(a.corridor) == 0 {
		return
	}

	if a.traversingLink {
		a.stepLinkTraversal(dt)
		return
	}

	if a.state == NavAgentArrived {
		if a.pos.Dist(a.target) <= a.cfg.StoppingDistance {
			a.vel = math3d.Vec3{}
			return
		}
		a.state = NavAgentMoving
	}

	secs := dt.Seconds()
	goal := a.effectiveTarget()
	corner, isGoal, offMeshIdx := nextAgentFunnelCorner(a.pos, goal, a.portals)

	if offMeshIdx == 0 && len(a.portals) > 0 {
		link := a.portals[0]
		entryRadius := max(float64(a.cfg.StoppingDistance), float64(a.cfg.MaxSpeed)*secs*0.5, float64(link.radius))
		if float64(a.pos.Dist(link.left)) <= entryRadius {
			a.beginLinkTraversal(NavLinkEvent{
				FromPoly: int(link.from.Poly),
				ToPoly:   int(link.to.Poly),
				FromRef:  link.from,
				ToRef:    link.to,
				Start:    link.left,
				End:      link.endPos,
				Radius:   link.radius,
				Area:     link.area,
				Flags:    link.flags,
				LinkID:   link.linkID,
				UserData: link.userData,
				OffMesh:  true,
			})
			a.stepLinkTraversal(dt)
			return
		}
	}

	if isGoal && a.pos.Dist(goal) <= a.cfg.StoppingDistance {
		if a.partialCorridor {
			a.enterUnreachable()
			return
		}
		if !a.needsReplan {
			a.state = NavAgentArrived
			a.vel = math3d.Vec3{}
			a.detourTiles = a.detourTiles[:0]
			return
		}
	}

	// Horizontal XZ steering; Y is driven by the walked polygon surface.
	desVX, desVZ := a.steerVelocity(corner, isGoal, offMeshIdx, secs)
	if override != nil {
		desVX, desVZ = clampXZ(override[0], override[1], float64(a.cfg.MaxSpeed))
		if isGoal || offMeshIdx >= 0 {
			// Keep the overshoot guard of the corridor-following path for external velocities too.
			if dXZ := math.Hypot(float64(corner.X-a.pos.X), float64(corner.Z-a.pos.Z)); dXZ > 1e-9 {
				desVX, desVZ = clampXZ(desVX, desVZ, dXZ/secs)
			} else {
				desVX, desVZ = 0, 0
			}
		}
	}

	reqAX := (desVX - float64(a.vel.X)) / secs
	reqAZ := (desVZ - float64(a.vel.Z)) / secs
	ax, az := clampXZ(reqAX, reqAZ, float64(a.cfg.MaxAcceleration))
	vx, vz := clampXZ(float64(a.vel.X)+ax*secs, float64(a.vel.Z)+az*secs, float64(a.cfg.MaxSpeed))

	nextPos := math3d.Vec3{
		X: float32(float64(a.pos.X) + vx*secs),
		Y: a.pos.Y,
		Z: float32(float64(a.pos.Z) + vz*secs),
	}
	nextVel := math3d.Vec3{X: float32(vx), Y: 0, Z: float32(vz)}

	a.advancePosition(nextPos, nextVel, dt)

	if !a.traversingLink && len(a.corridor) > 0 {
		goal = a.effectiveTarget()
		_, nowGoal, _ := nextAgentFunnelCorner(a.pos, goal, a.portals)
		if nowGoal && a.pos.Dist(goal) <= a.cfg.StoppingDistance {
			if a.partialCorridor {
				a.enterUnreachable()
			} else if !a.needsReplan {
				a.state = NavAgentArrived
				a.vel = math3d.Vec3{}
				a.detourTiles = a.detourTiles[:0]
			}
		}
	}
}

func clampXZ(x, z, maxLen float64) (float64, float64) {
	if maxLen <= 0 {
		return x, z
	}
	l := math.Hypot(x, z)
	if l > maxLen {
		s := maxLen / l
		return x * s, z * s
	}
	return x, z
}

func (a *NavAgent) advancePosition(nextPos, nextVel math3d.Vec3, dt time.Duration) {
	curPoly := a.corridor[0]

	// 1. Stayed inside current polygon on XZ.
	if a.mesh.containsRefXZ(curPoly, nextPos.X, nextPos.Z) {
		nextPos.Y = a.mesh.heightAtRef(curPoly, nextPos.X, nextPos.Z, nextPos.Y)
		a.pos = nextPos
		a.vel = nextVel
		return
	}

	// 2. Crossed into the next polygon in the corridor (shared-edge surface continuity preserves multi-level separation).
	if len(a.corridor) > 1 {
		link := a.portals[0]
		if !link.offMesh && a.mesh.containsRefXZ(a.corridor[1], nextPos.X, nextPos.Z) {
			if link.flags != 0 && a.cfg.OnLink != nil {
				cross := closestPointOnSegment3D(a.pos, link.left, link.right)
				endPt := nextPos
				endPt.Y = a.mesh.heightAtRef(a.corridor[1], endPt.X, endPt.Z, endPt.Y)
				a.beginLinkTraversal(NavLinkEvent{
					FromPoly: int(curPoly.Poly),
					ToPoly:   int(link.to.Poly),
					FromRef:  curPoly,
					ToRef:    link.to,
					Start:    cross,
					End:      endPt,
					Flags:    link.flags,
					LinkID:   link.linkID,
					OffMesh:  false,
				})
				a.stepLinkTraversal(dt)
				return
			}
			nextPoly := a.corridor[1]
			a.corridor = a.corridor[1:]
			a.portals = a.portals[1:]
			nextPos.Y = a.mesh.heightAtRef(nextPoly, nextPos.X, nextPos.Z, nextPos.Y)
			a.pos = nextPos
			a.vel = nextVel
			return
		}
	}

	// 3. Crossed multiple thin polygons in one step along the corridor (up to first off-mesh or flagged link).
	for k := 2; k < len(a.corridor); k++ {
		prevLink := a.portals[k-1]
		if prevLink.offMesh || (prevLink.flags != 0 && a.cfg.OnLink != nil) {
			break
		}
		if a.mesh.containsRefXZ(a.corridor[k], nextPos.X, nextPos.Z) {
			nextPoly := a.corridor[k]
			a.corridor = a.corridor[k:]
			a.portals = a.portals[k:]
			nextPos.Y = a.mesh.heightAtRef(nextPoly, nextPos.X, nextPos.Z, nextPos.Y)
			a.pos = nextPos
			a.vel = nextVel
			return
		}
	}

	a.advancePositionOffCorridor(curPoly, nextPos, nextVel)
}

func (a *NavAgent) advancePositionOffCorridor(curPoly NavPolyRef, nextPos, nextVel math3d.Vec3) {
	filter := a.navFilter()
	// 4. Stepped into an adjacent non-corridor shared-edge neighbor polygon.
	var enteredRef NavPolyRef
	entered := false
	a.repairScratch.neighbors = a.mesh.appendNeighborPortals(curPoly, a.repairScratch.neighbors[:0])
	for i := range a.repairScratch.neighbors {
		link := a.repairScratch.neighbors[i]
		if link.offMesh || !a.mesh.allowsRef(link.to, filter) {
			continue
		}
		if a.mesh.containsRefXZ(link.to, nextPos.X, nextPos.Z) {
			enteredRef = link.to
			entered = true
			break
		}
	}
	if entered {
		nextPos.Y = a.mesh.heightAtRef(enteredRef, nextPos.X, nextPos.Z, nextPos.Y)
		a.pos = nextPos
		a.vel = nextVel
		if !a.repairCorridorStart(enteredRef, true) {
			a.needsReplan = true
		} else {
			a.rewatchTiledCorridorIfNeeded()
		}
		return
	}

	// 5. Stepped into another polygon within VerticalTolerance (e.g. across a thin triangle).
	if fp, ok := a.mesh.findPolyRef(nextPos, filter); ok {
		nextPos.Y = a.mesh.heightAtRef(fp, nextPos.X, nextPos.Z, nextPos.Y)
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
	// connected non-off-mesh neighbors and slide XZ velocity tangentially along the wall edge.
	bestPoly := curPoly
	bestPt := a.mesh.closestPointOnRef(curPoly, nextPos)
	bestDistSq := distXZSq(nextPos, bestPt)

	for i := range a.repairScratch.neighbors {
		link := a.repairScratch.neighbors[i]
		if link.offMesh || !a.mesh.allowsRef(link.to, filter) {
			continue
		}
		cp := a.mesh.closestPointOnRef(link.to, nextPos)
		d2 := distXZSq(nextPos, cp)
		better := d2 < bestDistSq-1e-10
		if !better && len(a.corridor) > 1 && link.to == a.corridor[1] && math.Abs(float64(d2-bestDistSq)) <= 1e-10 {
			better = true
		}
		if better {
			bestDistSq = d2
			bestPoly = link.to
			bestPt = cp
		}
	}

	pushX := float64(bestPt.X - nextPos.X)
	pushZ := float64(bestPt.Z - nextPos.Z)
	if plen := math.Hypot(pushX, pushZ); plen > 1e-9 {
		nx, nz := pushX/plen, pushZ/plen
		vn := float64(nextVel.X)*nx + float64(nextVel.Z)*nz
		if vn < 0 {
			nextVel.X -= float32(vn * nx)
			nextVel.Z -= float32(vn * nz)
		}
	}
	bestPt.Y = a.mesh.heightAtRef(bestPoly, bestPt.X, bestPt.Z, bestPt.Y)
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
	a.vel = math3d.Vec3{}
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
		if a.mesh.validRef(toRef) && !a.mesh.containsRef3D(toRef, a.pos) {
			a.pos = ev.End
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

	// Default off-mesh link traversal: move linearly in 3D toward End at MaxSpeed.
	diff := ev.End.Sub(a.pos)
	d := float64(diff.Len())
	stepDist := float64(a.cfg.MaxSpeed) * dt.Seconds()
	if d <= stepDist || d <= 1e-6 {
		a.pos = ev.End
		a.vel = math3d.Vec3{}
		a.traversingLink = false
		if len(a.corridor) > 1 && a.corridor[1] == toRef {
			a.corridor = a.corridor[1:]
			a.portals = a.portals[1:]
		}
		return
	}
	inv := float32(1 / d)
	a.vel = diff.Scale(a.cfg.MaxSpeed * inv)
	a.pos = a.pos.Add(diff.Scale(float32(stepDist) * inv))
}

// syncStartPolygon resolves the polygon currently containing a.pos (respecting vertical separation)
// and repairs the corridor start locally without running a full A* replan.
func (a *NavAgent) syncStartPolygon(countRepair bool) bool {
	if a.mesh == nil || len(a.corridor) == 0 {
		return false
	}
	cur := a.corridor[0]
	if a.mesh.containsRef3D(cur, a.pos) {
		a.pos.Y = a.mesh.heightAtRef(cur, a.pos.X, a.pos.Z, a.pos.Y)
		return true
	}

	// Check connected shared-edge neighbors of corridor[0] first so multi-level surfaces stay locked to their floor.
	filter := a.navFilter()
	var foundPoly NavPolyRef
	found := false
	if a.mesh.validRef(cur) {
		a.repairScratch.neighbors = a.mesh.appendNeighborPortals(cur, a.repairScratch.neighbors[:0])
		for i := range a.repairScratch.neighbors {
			link := a.repairScratch.neighbors[i]
			if !link.offMesh && a.mesh.allowsRef(link.to, filter) && a.mesh.containsRef3D(link.to, a.pos) {
				foundPoly = link.to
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
		if a.mesh.containsRefXZ(foundPoly, a.pos.X, a.pos.Z) {
			a.pos.Y = a.mesh.heightAtRef(foundPoly, a.pos.X, a.pos.Z, a.pos.Y)
		}
		a.rewatchTiledCorridorIfNeeded()
		return true
	}
	return false
}

// repairCorridorStart updates a.corridor so it begins at curPoly without running a full A* replan.
func (a *NavAgent) repairCorridorStart(curPoly NavPolyRef, countRepair bool) bool {
	if len(a.corridor) == 0 || !a.mesh.validRef(curPoly) {
		return false
	}
	if a.corridor[0] == curPoly {
		return true
	}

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
			link := sc.neighbors[ni]
			if link.offMesh || !a.mesh.allowsRef(link.to, filter) {
				continue
			}
			nb := link.to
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
						portal:    link,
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
				portal:    link,
				depth:     node.depth + 1,
			})
		}
	}
	sc.queue = queue
	sc.visited = visited

	if !bestFound {
		return false
	}

	bridgePolys := sc.bridgePolys[:0]
	bridgeLinks := sc.bridgePortals[:0]
	for idx := bestNodeIdx; idx >= 0; idx = queue[idx].parentIdx {
		n := queue[idx]
		if n.parentIdx >= 0 {
			bridgeLinks = append(bridgeLinks, n.portal)
		}
		if idx != bestNodeIdx {
			bridgePolys = append(bridgePolys, n.poly)
		}
	}
	slices.Reverse(bridgePolys)
	slices.Reverse(bridgeLinks)
	sc.bridgePolys = bridgePolys
	sc.bridgePortals = bridgeLinks

	corridorBuf := append(sc.corridorBuf[:0], bridgePolys...)
	corridorBuf = append(corridorBuf, a.corridor[bestCorridorK:]...)
	sc.corridorBuf = corridorBuf

	portalsBuf := append(sc.portalsBuf[:0], bridgeLinks...)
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
			link := sc.neighbors[ni]
			if link.offMesh || !a.mesh.allowsRef(link.to, filter) {
				continue
			}
			nb := link.to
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
						portal:    link,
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
				portal:    link,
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
	bridgeLinks := sc.bridgePortals[:0]
	for idx := bestNodeIdx; idx > 0; idx = queue[idx].parentIdx {
		n := queue[idx]
		bridgeLinks = append(bridgeLinks, n.portal)
		if idx != bestNodeIdx {
			bridgeInterior = append(bridgeInterior, n.poly)
		}
	}
	slices.Reverse(bridgeInterior)
	slices.Reverse(bridgeLinks)
	sc.bridgePolys = bridgeInterior
	sc.bridgePortals = bridgeLinks

	tailRem := tail[bestTailK:]
	tailPortalsRem := a.portals[tailStart+bestTailK:]

	corridorBuf := append(sc.corridorBuf[:0], prefix...)
	corridorBuf = append(corridorBuf, bridgeInterior...)
	corridorBuf = append(corridorBuf, tailRem...)
	sc.corridorBuf = corridorBuf

	portalsBuf := append(sc.portalsBuf[:0], a.portals[:prefixLen-1]...)
	portalsBuf = append(portalsBuf, bridgeLinks...)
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

	for k := 0; k < n-1; k++ {
		if a.corridor[k] == goalPoly {
			a.corridor = a.corridor[:k+1]
			a.portals = a.portals[:k]
			a.localRepairs++
			a.tailExtensions = 0
			return true
		}
	}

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
			link := sc.neighbors[ni]
			if link.offMesh || !a.mesh.allowsRef(link.to, filter) {
				continue
			}
			nb := link.to
			if nb == goalPoly {
				foundIdx = len(queue)
				queue = append(queue, navRepairBFSNode{
					poly:      nb,
					parentIdx: head,
					portal:    link,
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
				portal:    link,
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
	extLinks := sc.bridgePortals[:0]
	for idx := foundIdx; idx > 0; idx = queue[idx].parentIdx {
		extPolys = append(extPolys, queue[idx].poly)
		extLinks = append(extLinks, queue[idx].portal)
	}
	slices.Reverse(extPolys)
	slices.Reverse(extLinks)
	sc.bridgePolys = extPolys
	sc.bridgePortals = extLinks

	for i, ep := range extPolys {
		loopIdx := slices.Index(a.corridor, ep)
		if loopIdx >= 0 {
			a.corridor = a.corridor[:loopIdx+1]
			a.portals = a.portals[:loopIdx]
			continue
		}
		a.corridor = append(a.corridor, ep)
		a.portals = append(a.portals, extLinks[i])
	}

	a.localRepairs++
	a.tailExtensions++
	if a.tailExtensions >= a.cfg.MaxRepairDepth {
		a.needsReplan = true
	}
	return true
}

// NavAgentGroupConfig configures budgeted and staggered replanning across a group of 3D NavAgents.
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

// NavAgentGroup coordinates multiple 3D NavAgents with throttled, round-robin budgeted, and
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

// NewNavAgentGroup constructs a 3D NavAgentGroup with the given replan budget and staggering settings.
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

// Add creates a new 3D NavAgent on mesh, registers it in the group, and returns it.
func (g *NavAgentGroup) Add(mesh *NavMesh, pos math3d.Vec3, cfg NavAgentConfig) *NavAgent {
	a := NewNavAgent(mesh, pos, cfg)
	g.AddAgent(a)
	return a
}

// AddTiled creates a new 3D NavAgent on a dynamic TiledNavMesh, registers it in the group, and returns it.
func (g *NavAgentGroup) AddTiled(mesh *TiledNavMesh, pos math3d.Vec3, cfg NavAgentConfig) *NavAgent {
	a := NewNavAgentTiled(mesh, pos, cfg)
	g.AddAgent(a)
	return a
}

// AddAgent attaches an existing 3D NavAgent to the group.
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

// StepWithVelocities advances the group by dt like Step, with the same replan budget and stagger, but steers agent i toward velocities[i] instead of its DesiredVelocity, as StepWithVelocity does for a standalone agent. A crowd solver computes the velocities from each agent's DesiredVelocity in Agents order before the call. Agents past the end of velocities steer toward their DesiredVelocity, and non-finite velocities are treated as zero.
func (g *NavAgentGroup) StepWithVelocities(velocities []math3d.Vec3, dt time.Duration) {
	g.step(dt, velocities)
}

// Len returns the number of agents in the group.
func (g *NavAgentGroup) Len() int { return len(g.agents) }

// Steps returns the number of times Step has advanced this group.
func (g *NavAgentGroup) Steps() uint64 { return g.steps }

// LastStepReplans returns how many full A* replans executed during the most recent Step.
func (g *NavAgentGroup) LastStepReplans() int { return g.lastStepReplans }

// TotalReplans returns the cumulative number of full A* replans executed by Step across all agents.
func (g *NavAgentGroup) TotalReplans() int { return g.totalReplans }

// Step advances every 3D agent in the group by dt while strictly bounding full A* replans to
// MaxReplansPerStep in deterministic round-robin order.
func (g *NavAgentGroup) Step(dt time.Duration) {
	g.step(dt, nil)
}

// PrepareStep runs the pre-step validation, local corridor repairs, and budgeted round-robin
// replans for dt without advancing agent positions yet. Pair with MoveWithVelocities when a
// crowd solver (such as NavCrowd) needs up-to-date corridors and DesiredVelocity values after
// budgeted replans before steering agents.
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

	for _, a := range g.agents {
		a.tickPreStep(dt)
	}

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
// steering agent i toward horizontal velocity velocities[i] (or toward DesiredVelocity when
// i >= len(velocities)). Non-finite velocities are treated as zero.
func (g *NavAgentGroup) MoveWithVelocities(velocities []math3d.Vec3, dt time.Duration) {
	if g == nil || dt <= 0 {
		return
	}
	for i, a := range g.agents {
		if i >= len(velocities) {
			a.stepMovement(dt)
			continue
		}
		v := velocities[i]
		vel := [2]float64{float64(v.X), float64(v.Z)}
		if !isFinite32(v.X) || !isFinite32(v.Z) {
			vel = [2]float64{}
		}
		a.stepMovementWith(dt, &vel)
	}
}

// step runs one group step, steering agent i toward velocities[i] when it is given and toward its DesiredVelocity otherwise.
func (g *NavAgentGroup) step(dt time.Duration, velocities []math3d.Vec3) {
	if g == nil || dt <= 0 {
		return
	}
	g.PrepareStep(dt)
	g.MoveWithVelocities(velocities, dt)
}

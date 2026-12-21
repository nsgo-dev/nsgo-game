package pathfind3d

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// AgentType describes the physical navigation profile of an agent managed by a NavMeshSet.
type AgentType struct {
	// Name uniquely identifies the profile in a NavMeshSet (for example "humanoid" or "mech").
	Name string
	// Radius is the agent's horizontal clearance radius in world units.
	Radius float32
	// Height is the agent's vertical clearance height in world units.
	Height float32
	// MaxSlope is the steepest walkable slope in degrees from horizontal.
	MaxSlope float32
	// MaxClimb is the maximum step height the agent can climb in world units.
	MaxClimb float32
}

func validAgentType(a AgentType) bool {
	if a.Name == "" {
		return false
	}
	for _, v := range [4]float32{a.Radius, a.Height, a.MaxSlope, a.MaxClimb} {
		if !isFinite32(v) || v < 0 {
			return false
		}
	}
	return a.MaxSlope < 90
}

type navMeshSetEntry struct {
	agent  AgentType
	static *NavMesh
	tiled  *TiledNavMesh
}

type navMeshSetObstacle struct {
	id       NavObstacleID
	obs      NavObstacle
	childIDs map[string]NavObstacleID
}

// NavMeshSet maps named AgentType profiles to static *NavMesh or dynamic *TiledNavMesh instances,
// routes agents to their tightest safe matching navmesh by profile name or physical dimensions
// (Radius, Height, MaxSlope, MaxClimb), and fans out dynamic obstacle, off-mesh link, and tile
// rebake updates across all managed meshes in sync.
//
// NavMeshSet is deterministic and is not safe for concurrent mutation.
type NavMeshSet struct {
	entries       []navMeshSetEntry
	byName        map[string]int
	nextObstacle  NavObstacleID
	obstacles     map[NavObstacleID]*navMeshSetObstacle
	obstacleOrder []NavObstacleID
	// filter is the default query filter SetFilter installed; nil means DefaultNavFilter.
	filter *NavFilter
}

// NewNavMeshSet creates an empty multi-agent NavMeshSet.
func NewNavMeshSet() *NavMeshSet {
	return &NavMeshSet{
		byName:    make(map[string]int),
		obstacles: make(map[NavObstacleID]*navMeshSetObstacle),
	}
}

// SetFilter makes a copy of filter the set's default: FindPath searches with it, and NewAgent gives it to an agent whose NavAgentConfig.Filter is nil. A navigation mesh file's area costs reach agents this way.
func (s *NavMeshSet) SetFilter(filter NavFilter) {
	if s == nil {
		return
	}
	f := filter.Clone()
	s.filter = &f
}

// Filter returns a copy of the set's default filter: the one SetFilter set, or DefaultNavFilter.
func (s *NavMeshSet) Filter() NavFilter {
	if s == nil || s.filter == nil {
		return DefaultNavFilter()
	}
	return s.filter.Clone()
}

func (s *NavMeshSet) ensureInit() {
	if s.byName == nil {
		s.byName = make(map[string]int)
	}
	if s.obstacles == nil {
		s.obstacles = make(map[NavObstacleID]*navMeshSetObstacle)
	}
}

func scaleObstacleForAgent(obs NavObstacle, agent AgentType) NavObstacle {
	out := obs
	if obs.Mode == NavObstacleCarve && agent.Radius > 0 {
		out.Margin += agent.Radius
	}
	return out
}

// AddStatic registers (or replaces) a static *NavMesh under agent.Name.
// Returns false if s or mesh is nil or agent has an empty name or invalid dimensions.
func (s *NavMeshSet) AddStatic(agent AgentType, mesh *NavMesh) bool {
	if s == nil || mesh == nil || !validAgentType(agent) {
		return false
	}
	s.ensureInit()
	if idx, exists := s.byName[agent.Name]; exists {
		s.detachObstaclesFromEntry(agent.Name, &s.entries[idx])
		s.entries[idx] = navMeshSetEntry{agent: agent, static: mesh}
		return true
	}
	s.byName[agent.Name] = len(s.entries)
	s.entries = append(s.entries, navMeshSetEntry{agent: agent, static: mesh})
	return true
}

// AddTiled registers (or replaces) a dynamic *TiledNavMesh under agent.Name, applying any active
// set-level dynamic obstacles so all managed tiled meshes remain synchronized.
// Returns false if s or mesh is nil or agent has an empty name or invalid dimensions.
func (s *NavMeshSet) AddTiled(agent AgentType, mesh *TiledNavMesh) bool {
	if s == nil || mesh == nil || !validAgentType(agent) {
		return false
	}
	s.ensureInit()
	if idx, exists := s.byName[agent.Name]; exists {
		s.detachObstaclesFromEntry(agent.Name, &s.entries[idx])
		s.entries[idx] = navMeshSetEntry{agent: agent, tiled: mesh}
	} else {
		s.byName[agent.Name] = len(s.entries)
		s.entries = append(s.entries, navMeshSetEntry{agent: agent, tiled: mesh})
	}
	if len(s.obstacleOrder) > 0 {
		mesh.Batch(func() {
			for _, oid := range s.obstacleOrder {
				rec := s.obstacles[oid]
				if rec == nil {
					continue
				}
				if cid, ok := mesh.AddObstacle(scaleObstacleForAgent(rec.obs, agent)); ok {
					rec.childIDs[agent.Name] = cid
				}
			}
		})
	}
	return true
}

func (s *NavMeshSet) detachObstaclesFromEntry(name string, entry *navMeshSetEntry) {
	if entry == nil || entry.tiled == nil || len(s.obstacles) == 0 {
		return
	}
	entry.tiled.Batch(func() {
		for _, oid := range s.obstacleOrder {
			rec := s.obstacles[oid]
			if rec == nil {
				continue
			}
			if cid, ok := rec.childIDs[name]; ok {
				entry.tiled.RemoveObstacle(cid)
				delete(rec.childIDs, name)
			}
		}
	})
}

// Remove deletes the profile named name from s and detaches any set-level obstacles from its mesh.
func (s *NavMeshSet) Remove(name string) bool {
	if s == nil || len(s.byName) == 0 {
		return false
	}
	idx, ok := s.byName[name]
	if !ok {
		return false
	}
	s.detachObstaclesFromEntry(name, &s.entries[idx])
	delete(s.byName, name)
	s.entries = append(s.entries[:idx], s.entries[idx+1:]...)
	for i := idx; i < len(s.entries); i++ {
		s.byName[s.entries[i].agent.Name] = i
	}
	return true
}

// Len returns the number of agent profiles registered in s.
func (s *NavMeshSet) Len() int {
	if s == nil {
		return 0
	}
	return len(s.entries)
}

// Names returns all registered profile names in registration order.
func (s *NavMeshSet) Names() []string {
	if s == nil || len(s.entries) == 0 {
		return nil
	}
	out := make([]string, len(s.entries))
	for i := range s.entries {
		out[i] = s.entries[i].agent.Name
	}
	return out
}

// Profiles returns a copy of all registered AgentType profiles in registration order.
func (s *NavMeshSet) Profiles() []AgentType {
	if s == nil || len(s.entries) == 0 {
		return nil
	}
	out := make([]AgentType, len(s.entries))
	for i := range s.entries {
		out[i] = s.entries[i].agent
	}
	return out
}

// Profile returns the AgentType registered under name.
func (s *NavMeshSet) Profile(name string) (AgentType, bool) {
	if s == nil {
		return AgentType{}, false
	}
	idx, ok := s.byName[name]
	if !ok {
		return AgentType{}, false
	}
	return s.entries[idx].agent, true
}

// Static returns the static *NavMesh registered under name, or (nil, false) if absent or tiled.
func (s *NavMeshSet) Static(name string) (*NavMesh, bool) {
	if s == nil {
		return nil, false
	}
	idx, ok := s.byName[name]
	if !ok || s.entries[idx].static == nil {
		return nil, false
	}
	return s.entries[idx].static, true
}

// Tiled returns the dynamic *TiledNavMesh registered under name, or (nil, false) if absent or static.
func (s *NavMeshSet) Tiled(name string) (*TiledNavMesh, bool) {
	if s == nil {
		return nil, false
	}
	idx, ok := s.byName[name]
	if !ok || s.entries[idx].tiled == nil {
		return nil, false
	}
	return s.entries[idx].tiled, true
}

type navMeshSetKind uint8

const (
	navMeshSetAny navMeshSetKind = iota
	navMeshSetStaticOnly
	navMeshSetTiledOnly
)

func (s *NavMeshSet) matchEntry(req AgentType, kind navMeshSetKind) (int, bool) {
	if s == nil || len(s.entries) == 0 {
		return -1, false
	}
	matchesKind := func(e *navMeshSetEntry) bool {
		switch kind {
		case navMeshSetStaticOnly:
			return e.static != nil
		case navMeshSetTiledOnly:
			return e.tiled != nil
		default:
			return e.static != nil || e.tiled != nil
		}
	}
	for _, v := range [4]float32{req.Radius, req.Height, req.MaxSlope, req.MaxClimb} {
		if !isFinite32(v) || v < 0 {
			return -1, false
		}
	}
	if req.Name != "" {
		if idx, ok := s.byName[req.Name]; ok && matchesKind(&s.entries[idx]) {
			return idx, true
		}
		if req.Radius == 0 && req.Height == 0 && req.MaxSlope == 0 && req.MaxClimb == 0 {
			return -1, false
		}
	}

	const eps = 1e-5
	bestIdx := -1
	bestScore := math.Inf(1)
	for i := range s.entries {
		e := &s.entries[i]
		if !matchesKind(e) {
			continue
		}
		p := e.agent
		var score float64
		if req.Radius > 0 {
			if p.Radius+eps < req.Radius {
				continue
			}
			score += float64(max(p.Radius-req.Radius, 0)) / float64(req.Radius)
		}
		if req.Height > 0 {
			if p.Height+eps < req.Height {
				continue
			}
			score += float64(max(p.Height-req.Height, 0)) / float64(req.Height)
		}
		if req.MaxSlope > 0 {
			if p.MaxSlope <= 0 || p.MaxSlope-eps > req.MaxSlope {
				continue
			}
			score += float64(max(req.MaxSlope-p.MaxSlope, 0)) / float64(req.MaxSlope)
		}
		if req.MaxClimb > 0 {
			// A profile that climbs nothing, such as a mesh baked without step-up, only holds steps every agent takes.
			if p.MaxClimb-eps > req.MaxClimb {
				continue
			}
			score += float64(max(req.MaxClimb-p.MaxClimb, 0)) / float64(req.MaxClimb)
		}
		if bestIdx < 0 || score < bestScore-1e-9 || (math.Abs(score-bestScore) <= 1e-9 && compareAgentProfile(p, s.entries[bestIdx].agent) < 0) {
			bestIdx = i
			bestScore = score
		}
	}
	return bestIdx, bestIdx >= 0
}

func compareAgentProfile(a, b AgentType) int {
	if a.Radius != b.Radius {
		if a.Radius < b.Radius {
			return -1
		}
		return 1
	}
	if a.Height != b.Height {
		if a.Height < b.Height {
			return -1
		}
		return 1
	}
	return 0
}

// Match returns the name of the best-fit registered profile matching req.
// An exact req.Name match wins immediately; otherwise Match selects the tightest safe profile
// satisfying p.Radius >= req.Radius, p.Height >= req.Height, p.MaxSlope <= req.MaxSlope, and
// p.MaxClimb <= req.MaxClimb for every positive field of req. Returns ("", false) when no
// profile safely accommodates req.
func (s *NavMeshSet) Match(req AgentType) (string, bool) {
	idx, ok := s.matchEntry(req, navMeshSetAny)
	if !ok {
		return "", false
	}
	return s.entries[idx].agent.Name, true
}

// MatchStatic returns the best-fit static *NavMesh profile matching req.
func (s *NavMeshSet) MatchStatic(req AgentType) (string, *NavMesh, bool) {
	idx, ok := s.matchEntry(req, navMeshSetStaticOnly)
	if !ok {
		return "", nil, false
	}
	e := &s.entries[idx]
	return e.agent.Name, e.static, true
}

// MatchTiled returns the best-fit dynamic *TiledNavMesh profile matching req.
func (s *NavMeshSet) MatchTiled(req AgentType) (string, *TiledNavMesh, bool) {
	idx, ok := s.matchEntry(req, navMeshSetTiledOnly)
	if !ok {
		return "", nil, false
	}
	e := &s.entries[idx]
	return e.agent.Name, e.tiled, true
}

// FindPath routes req to its best-fit navmesh (static or tiled) and computes a path from start to goal under the set's Filter.
func (s *NavMeshSet) FindPath(req AgentType, start, goal math3d.Vec3) ([]math3d.Vec3, bool) {
	if s == nil {
		return nil, false
	}
	if s.filter == nil {
		return s.FindPathWithFilter(req, start, goal, DefaultNavFilter())
	}
	return s.FindPathWithFilter(req, start, goal, *s.filter)
}

// FindPathWithFilter routes req to its best-fit navmesh (static or tiled) and computes a path
// from start to goal restricted to filter.
func (s *NavMeshSet) FindPathWithFilter(req AgentType, start, goal math3d.Vec3, filter NavFilter) ([]math3d.Vec3, bool) {
	idx, ok := s.matchEntry(req, navMeshSetAny)
	if !ok {
		return nil, false
	}
	e := &s.entries[idx]
	if e.tiled != nil {
		return e.tiled.FindPathWithFilter(start, goal, filter)
	}
	return e.static.FindPathWithFilter(start, goal, filter)
}

// NewAgent constructs a NavAgent attached to the best-fit static or tiled navmesh matching req. An agent whose cfg.Filter is nil gets its own copy of the set's Filter.
func (s *NavMeshSet) NewAgent(req AgentType, pos math3d.Vec3, cfg NavAgentConfig) (*NavAgent, bool) {
	idx, ok := s.matchEntry(req, navMeshSetAny)
	if !ok {
		return nil, false
	}
	if cfg.Filter == nil && s.filter != nil {
		f := s.filter.Clone()
		cfg.Filter = &f
	}
	e := &s.entries[idx]
	if e.tiled != nil {
		return NewNavAgentTiled(e.tiled, pos, cfg), true
	}
	return NewNavAgent(e.static, pos, cfg), true
}

// --- Fan-Out Dynamic Obstacles, Off-Mesh Links, and Tile Rebakes ---

// Batch groups mutations across every managed TiledNavMesh so each touched tile rebuilds at most once.
func (s *NavMeshSet) Batch(fn func()) {
	if s == nil || fn == nil {
		return
	}
	var run func(i int)
	run = func(i int) {
		for i < len(s.entries) && s.entries[i].tiled == nil {
			i++
		}
		if i >= len(s.entries) {
			fn()
			return
		}
		s.entries[i].tiled.Batch(func() {
			run(i + 1)
		})
	}
	run(0)
}

// AddObstacle registers a dynamic 3D obstacle across every managed TiledNavMesh in sync and
// returns a single set-level NavObstacleID. For NavObstacleCarve obstacles, each mesh's copy is
// horizontally inflated by its AgentType.Radius on top of obs.Margin so larger agents keep their
// full clearance around runtime obstacles.
func (s *NavMeshSet) AddObstacle(obs NavObstacle) (NavObstacleID, bool) {
	if s == nil {
		return 0, false
	}
	if _, _, _, _, _, _, _, _, ok := buildObstacleCutters3D(obs); !ok {
		return 0, false
	}
	s.ensureInit()
	s.nextObstacle++
	id := s.nextObstacle
	rec := &navMeshSetObstacle{
		id:       id,
		obs:      obs,
		childIDs: make(map[string]NavObstacleID, len(s.entries)),
	}
	hasTiled := false
	addedAny := false
	for i := range s.entries {
		e := &s.entries[i]
		if e.tiled == nil {
			continue
		}
		hasTiled = true
		if cid, ok := e.tiled.AddObstacle(scaleObstacleForAgent(obs, e.agent)); ok {
			rec.childIDs[e.agent.Name] = cid
			addedAny = true
		}
	}
	if hasTiled && !addedAny {
		return 0, false
	}
	s.obstacles[id] = rec
	s.obstacleOrder = append(s.obstacleOrder, id)
	return id, true
}

// UpdateObstacle replaces obstacle id across every managed TiledNavMesh in sync.
func (s *NavMeshSet) UpdateObstacle(id NavObstacleID, obs NavObstacle) bool {
	if s == nil || len(s.obstacles) == 0 {
		return false
	}
	rec, exists := s.obstacles[id]
	if !exists {
		return false
	}
	if _, _, _, _, _, _, _, _, ok := buildObstacleCutters3D(obs); !ok {
		return false
	}
	rec.obs = obs
	for i := range s.entries {
		e := &s.entries[i]
		if e.tiled == nil {
			continue
		}
		scaled := scaleObstacleForAgent(obs, e.agent)
		if cid, ok := rec.childIDs[e.agent.Name]; ok {
			e.tiled.UpdateObstacle(cid, scaled)
		} else if newCID, ok := e.tiled.AddObstacle(scaled); ok {
			rec.childIDs[e.agent.Name] = newCID
		}
	}
	return true
}

// RemoveObstacle removes obstacle id from every managed TiledNavMesh in sync.
func (s *NavMeshSet) RemoveObstacle(id NavObstacleID) bool {
	if s == nil || len(s.obstacles) == 0 {
		return false
	}
	rec, exists := s.obstacles[id]
	if !exists {
		return false
	}
	for i := range s.entries {
		e := &s.entries[i]
		if e.tiled == nil {
			continue
		}
		if cid, ok := rec.childIDs[e.agent.Name]; ok {
			e.tiled.RemoveObstacle(cid)
		}
	}
	delete(s.obstacles, id)
	if pos, found := slices.BinarySearch(s.obstacleOrder, id); found {
		s.obstacleOrder = slices.Delete(s.obstacleOrder, pos, pos+1)
	}
	return true
}

// ClearObstacles removes all set-level dynamic obstacles from every managed TiledNavMesh in sync.
func (s *NavMeshSet) ClearObstacles() {
	if s == nil || len(s.obstacles) == 0 {
		return
	}
	s.Batch(func() {
		for i := range s.entries {
			e := &s.entries[i]
			if e.tiled == nil {
				continue
			}
			for _, oid := range s.obstacleOrder {
				rec := s.obstacles[oid]
				if rec == nil {
					continue
				}
				if cid, ok := rec.childIDs[e.agent.Name]; ok {
					e.tiled.RemoveObstacle(cid)
				}
			}
		}
	})
	clear(s.obstacles)
	s.obstacleOrder = s.obstacleOrder[:0]
}

// ObstacleCount returns the number of active set-level dynamic obstacles.
func (s *NavMeshSet) ObstacleCount() int {
	if s == nil {
		return 0
	}
	return len(s.obstacles)
}

// AddOffMeshLink registers link on every managed navmesh (static and tiled) whose surface accepts it,
// returning how many meshes added the link.
func (s *NavMeshSet) AddOffMeshLink(link NavOffMeshLink) int {
	if s == nil {
		return 0
	}
	added := 0
	for i := range s.entries {
		e := &s.entries[i]
		if e.tiled != nil {
			if e.tiled.AddOffMeshLink(link) {
				added++
			}
		} else if e.static != nil {
			if e.static.AddOffMeshLink(link) {
				added++
			}
		}
	}
	return added
}

// RemoveOffMeshLink removes links with LinkID == id from every managed navmesh, returning how many
// meshes removed at least one link.
func (s *NavMeshSet) RemoveOffMeshLink(id int) int {
	if s == nil {
		return 0
	}
	removed := 0
	for i := range s.entries {
		e := &s.entries[i]
		if e.tiled != nil {
			if e.tiled.RemoveOffMeshLink(id) {
				removed++
			}
		} else if e.static != nil {
			if e.static.RemoveOffMeshLink(id) {
				removed++
			}
		}
	}
	return removed
}

// ClearOffMeshLinks removes all off-mesh links from every managed navmesh.
func (s *NavMeshSet) ClearOffMeshLinks() {
	if s == nil {
		return
	}
	for i := range s.entries {
		e := &s.entries[i]
		if e.tiled != nil {
			e.tiled.ClearOffMeshLinks()
		} else if e.static != nil {
			e.static.ClearOffMeshLinks()
		}
	}
}

// SetTile installs or replaces tile at coord on the named TiledNavMesh profile.
func (s *NavMeshSet) SetTile(name string, coord world3d.ChunkCoord, tile *NavTile) bool {
	tm, ok := s.Tiled(name)
	if !ok {
		return false
	}
	return tm.SetTile(coord, tile)
}

// RemoveTile unloads tile coord from every managed TiledNavMesh and returns how many meshes removed it.
func (s *NavMeshSet) RemoveTile(coord world3d.ChunkCoord) int {
	if s == nil {
		return 0
	}
	count := 0
	for i := range s.entries {
		if tm := s.entries[i].tiled; tm != nil && tm.RemoveTile(coord) {
			count++
		}
	}
	return count
}

// RebuildTile rebuilds tile coord across every managed TiledNavMesh and returns how many meshes rebuilt it.
func (s *NavMeshSet) RebuildTile(coord world3d.ChunkCoord) int {
	if s == nil {
		return 0
	}
	count := 0
	for i := range s.entries {
		if tm := s.entries[i].tiled; tm != nil && tm.RebuildTile(coord) {
			count++
		}
	}
	return count
}

// RebakeTile invokes bake for each managed TiledNavMesh profile at coord and installs the returned
// tile (or removes coord if bake returns a nil tile). Returns the first error encountered.
func (s *NavMeshSet) RebakeTile(coord world3d.ChunkCoord, bake func(agent AgentType, coord world3d.ChunkCoord, bounds math3d.AABB) (*NavTile, error)) error {
	if s == nil || bake == nil {
		return nil
	}
	for i := range s.entries {
		e := &s.entries[i]
		if e.tiled == nil {
			continue
		}
		tile, err := bake(e.agent, coord, e.tiled.TileBounds(coord))
		if err != nil {
			return err
		}
		if tile == nil {
			e.tiled.RemoveTile(coord)
		} else {
			e.tiled.SetTile(coord, tile)
		}
	}
	return nil
}

// RebakeTiles invokes bake across all coords for every managed TiledNavMesh inside a single Batch
// so cross-tile links and watchers flush once per affected tile.
func (s *NavMeshSet) RebakeTiles(coords []world3d.ChunkCoord, bake func(agent AgentType, coord world3d.ChunkCoord, bounds math3d.AABB) (*NavTile, error)) error {
	if s == nil || bake == nil || len(coords) == 0 {
		return nil
	}
	var firstErr error
	s.Batch(func() {
		for _, c := range coords {
			if err := s.RebakeTile(c, bake); err != nil {
				firstErr = err
				return
			}
		}
	})
	return firstErr
}

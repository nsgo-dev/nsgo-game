package navbake3d

import (
	"errors"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// NavTileRebakerConfig configures a NavTileRebaker that keeps a TiledNavMesh in step with a changing Geometry.
type NavTileRebakerConfig struct {
	// Mesh receives each rebaked tile. Required.
	Mesh *pathfind3d.TiledNavMesh
	// Geometry is the level geometry the tiles are baked from. MarkDirty snapshots the triangle stores each bake reads, so the game may keep adding geometry after marking; every tile that later change touches must be marked too.
	Geometry *Geometry
	// Settings and Agent are the bake inputs whose erosion border decides which tiles a change affects; zero fields take their defaults. TileSize and Origin place the tile grid in the world, as BakeTile's arguments do.
	Settings Settings
	Agent    AgentType
	TileSize float32
	Origin   math3d.Vec3
	// Workers is the number of background bake goroutines. 0 bakes the queue inside Update, which keeps a replay deterministic.
	Workers int
	// Budget is the wall time Update may spend installing tiles and, with Workers == 0, baking them. 0 spends no set time. A tile bake already running when the budget ends finishes before Update returns.
	Budget time.Duration
	// OnError runs on the Update goroutine when a tile bake fails; the tile is skipped and the queue continues.
	OnError func(coord world3d.ChunkCoord, err error)
}

// NavTileRebaker queues dirty navigation tiles, bakes them from a Geometry (on worker goroutines, or inside Update when Workers is 0), and installs the results into a TiledNavMesh on the Update goroutine. Tiles are installed in the order MarkDirty queued them whatever order the workers finish in, so a replay with the same dirty calls installs the same tiles in the same order.
//
// A rebaker is not safe for concurrent use: call MarkDirty, Update and Close from the game goroutine. Close stops the workers and drops the tiles that are not installed yet.
type NavTileRebaker struct {
	cfg  NavTileRebakerConfig
	mu   sync.Mutex
	cond *sync.Cond
	// queue holds every job from the next tile to install to the most recently marked one; next is the index of the first job no worker has taken.
	queue  []*rebakeJob
	next   int
	wg     sync.WaitGroup
	closed bool
}

// rebakeJob is one marked tile with the geometry snapshot its bake reads.
type rebakeJob struct {
	coord      world3d.ChunkCoord
	view       Geometry // shares the triangle stores' backing arrays; see MarkDirty
	bounds     math3d.AABB
	candidates []int
	empty      bool
	done       bool
	tile       *pathfind3d.NavTile
	err        error
}

// NewNavTileRebaker returns a rebaker for cfg and starts its workers.
func NewNavTileRebaker(cfg NavTileRebakerConfig) (*NavTileRebaker, error) {
	if cfg.Mesh == nil {
		return nil, errors.New("navbake3d: nav tile rebaker needs a tiled navmesh")
	}
	settings, agent, err := tileArgs(cfg.Settings, cfg.Agent, cfg.TileSize, cfg.Origin)
	if err != nil {
		return nil, err
	}
	cfg.Settings, cfg.Agent = settings, agent
	if cfg.Workers < 0 {
		cfg.Workers = 0
	}
	r := &NavTileRebaker{cfg: cfg}
	r.cond = sync.NewCond(&r.mu)
	r.wg.Add(cfg.Workers)
	for range cfg.Workers {
		go r.worker()
	}
	return r, nil
}

// MarkDirty queues a rebake of each tile in coords. Marking a tile that is still queued queues another bake after it, which installs later, so the newest geometry wins.
//
// MarkDirty snapshots the triangle slices the bake reads by their headers. Later Add calls append past those lengths and Remove and Replace build new slices, so the snapshot stays consistent while the workers read it: the game may keep adding geometry after marking, but the tiles it adds must be marked too.
func (r *NavTileRebaker) MarkDirty(coords ...world3d.ChunkCoord) {
	if r == nil || len(coords) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	for _, coord := range coords {
		job := &rebakeJob{coord: coord}
		if r.cfg.Geometry == nil || len(r.cfg.Geometry.layers) == 0 {
			job.empty = true
		} else {
			b, hits, err := r.cfg.Geometry.tileBounds(r.cfg.Settings, r.cfg.Agent, coord, r.cfg.TileSize, r.cfg.Origin)
			if err != nil {
				job.err, job.done = err, true
			} else if hits == 0 {
				job.empty = true
			} else {
				g := r.cfg.Geometry
				job.view = Geometry{verts: g.verts, layers: g.layers, solids: g.solids}
				job.bounds = b
				job.candidates = g.trianglesInBounds(b)
			}
		}
		r.queue = append(r.queue, job)
	}
	r.cond.Broadcast()
}

// Pending returns how many marked tiles have not been installed yet.
func (r *NavTileRebaker) Pending() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.queue)
}

// Update installs every baked tile whose turn has come, or bakes the next ones itself when Workers is 0, until the queue is empty or Budget runs out.
func (r *NavTileRebaker) Update() {
	if r == nil {
		return
	}
	start := time.Now()
	for {
		r.mu.Lock()
		if len(r.queue) == 0 {
			r.mu.Unlock()
			return
		}
		if r.cfg.Budget > 0 && time.Since(start) >= r.cfg.Budget {
			r.mu.Unlock()
			return
		}
		job := r.queue[0]
		if !job.done && r.cfg.Workers == 0 {
			r.mu.Unlock()
			r.bake(job)
			r.mu.Lock()
			job = r.queue[0]
		}
		if !job.done {
			// A worker still bakes the tile at the head of the queue; later tiles install after it, whatever order they finish in.
			r.mu.Unlock()
			return
		}
		r.queue = r.queue[1:]
		if r.next > 0 {
			r.next--
		}
		tile, err, coord := job.tile, job.err, job.coord
		r.mu.Unlock()
		if err != nil {
			if r.cfg.OnError != nil {
				r.cfg.OnError(coord, err)
			}
			continue
		}
		if tile != nil {
			if !r.cfg.Mesh.ReplaceTile(coord, tile) {
				r.cfg.Mesh.AddTile(coord, tile)
			}
		}
	}
}

// Close stops the workers after the bake each is in, and drops the tiles not installed yet.
func (r *NavTileRebaker) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	r.cond.Broadcast()
	r.mu.Unlock()
	r.wg.Wait()
}

func (r *NavTileRebaker) worker() {
	defer r.wg.Done()
	for {
		r.mu.Lock()
		for !r.closed && r.next >= len(r.queue) {
			r.cond.Wait()
		}
		if r.closed {
			r.mu.Unlock()
			return
		}
		job := r.queue[r.next]
		r.next++
		done := job.done
		r.mu.Unlock()
		if done {
			continue
		}
		r.bake(job)
	}
}

// bake fills job with the baked tile or its error.
func (r *NavTileRebaker) bake(job *rebakeJob) {
	var tile *pathfind3d.NavTile
	var err error
	if job.empty {
		tile = emptyTile(job.coord, r.cfg.TileSize, r.cfg.Origin)
	} else {
		view := job.view
		tile, err = bakeTileInBounds(&view, r.cfg.Settings, r.cfg.Agent, job.coord, r.cfg.TileSize, r.cfg.Origin, job.bounds, job.candidates)
	}
	r.mu.Lock()
	job.tile, job.err, job.done = tile, err, true
	r.mu.Unlock()
}

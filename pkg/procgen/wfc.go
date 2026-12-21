package procgen

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math/bits"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

// ErrNoSolution is returned when WFC exhausts its attempts without a level that satisfies the rules and, unless disabled, the connectivity constraint.
var ErrNoSolution = errors.New("procgen: wave function collapse found no solution")

// MaxWFCCells is the largest Width*Height WFC accepts, 64 by 64. Each collapse rescans the grid and, with the connectivity constraint, searches the walkable area again, so one attempt costs roughly the square of the cell count: a 32 by 24 level takes tens of milliseconds, 64 by 64 about a second, and 128 by 128 would take more than ten. Build a larger map from smaller WFC pieces, or use BSP or Cave for it.
const MaxWFCCells = 1 << 12

// WFCConfig configures WFC. Zero fields take the defaults given on each field.
type WFCConfig struct {
	// Width and Height are the level's size in cells, from 1 to MaxSide each, with Width*Height at most MaxWFCCells.
	Width, Height int
	// Rules is the tile set and its adjacency rules. It must be valid.
	Rules *Rules
	// Attempts is how many times WFC restarts after a contradiction before returning ErrNoSolution. The default is 20.
	Attempts int
	// AllowDisconnected turns off the connectivity constraint, so walkable tiles may form several regions or none. By default, whenever Rules has a walkable tile, every level WFC returns has at least one walkable cell and all of its walkable cells form one 4-connected region.
	AllowDisconnected bool
	// Fixed pins cells before solving: each key is a cell inside the level, and its value names the tiles of Rules that cell may take, so a single name places that tile there. The solve starts from these restrictions and propagates them to the rest of the level before the first collapse, so every level WFC returns has one of the listed tiles in each pinned cell and follows the rules around it. A pinned walkable tile is joined to the other walkable cells by the connectivity constraint. Pins that no level can satisfy make WFC return ErrNoSolution.
	Fixed map[Point][]string
	// Border names the tiles every cell on the level's edge may take, such as a wall or empty tile that closes the level. A border cell that is also in Fixed may take only the tiles both lists name. Empty means no border constraint.
	Border []string
}

// Directions in the order cells are visited around a cell.
const (
	dirUp = iota
	dirLeft
	dirRight
	dirDown
	dirCount
)

var dirOffset = [dirCount]Point{{0, -1}, {-1, 0}, {1, 0}, {0, 1}}

// wfcModel is a Rules set compiled into bitsets.
type wfcModel struct {
	tiles   int
	words   int
	weights []float64
	// compat[d][t] is the bitset of tiles allowed in direction d of tile t.
	compat  [dirCount][][]uint64
	compat1 [dirCount][]uint64 // flat fast-path table when words == 1
	full    []uint64
	// walk and solid split full into walkable and non-walkable tiles.
	walk, solid []uint64
	walk1       uint64
	solid1      uint64
}

func compileRules(r *Rules) *wfcModel {
	n := len(r.Tiles)
	words := (n + 63) / 64
	m := &wfcModel{tiles: n, words: words, weights: make([]float64, n)}
	m.full = make([]uint64, words)
	m.walk = make([]uint64, words)
	m.solid = make([]uint64, words)
	for t, tile := range r.Tiles {
		m.weights[t] = tile.Weight
		m.full[t/64] |= 1 << (t % 64)
		if tile.Walkable {
			m.walk[t/64] |= 1 << (t % 64)
		} else {
			m.solid[t/64] |= 1 << (t % 64)
		}
	}
	if words == 1 {
		m.walk1 = m.walk[0]
		m.solid1 = m.solid[0]
		slab := make([]uint64, dirCount*n)
		for d := range dirCount {
			m.compat1[d] = slab[d*n : (d+1)*n]
		}
		allow1 := func(d, from, to int) { m.compat1[d][from] |= 1 << uint(to) }
		for _, nb := range r.Neighbors {
			if nb.Left != "" {
				a, b := r.Index(nb.Left), r.Index(nb.Right)
				allow1(dirRight, a, b)
				allow1(dirLeft, b, a)
			} else {
				a, b := r.Index(nb.Up), r.Index(nb.Down)
				allow1(dirDown, a, b)
				allow1(dirUp, b, a)
			}
		}
		return m
	}
	slab := make([]uint64, dirCount*n*words)
	for d := range dirCount {
		m.compat[d] = make([][]uint64, n)
		for t := range n {
			off := (d*n + t) * words
			m.compat[d][t] = slab[off : off+words]
		}
	}
	allow := func(d, from, to int) { m.compat[d][from][to/64] |= 1 << (to % 64) }
	for _, nb := range r.Neighbors {
		if nb.Left != "" {
			a, b := r.Index(nb.Left), r.Index(nb.Right)
			allow(dirRight, a, b)
			allow(dirLeft, b, a)
		} else {
			a, b := r.Index(nb.Up), r.Index(nb.Down)
			allow(dirDown, a, b)
			allow(dirUp, b, a)
		}
	}
	return m
}

type tarjanNode struct {
	disc   int32
	low    int32
	parent int32
	defs   int32
}

// wfcState is the wave of one attempt, the set of tiles each cell may still take, with the scratch buffers of propagation and the connectivity constraint.
type wfcState struct {
	m       *wfcModel
	w, h    int
	connect bool
	// initial is the wave every attempt starts from when WFCConfig.Fixed or Border restricts some cells, and nil when every cell starts with every tile.
	initial []uint64
	wave    []uint64
	count   []int
	stack   []int
	queued  []bool
	allowed []uint64
	weights []float64

	// Bucketed bitsets for O(1) deterministic min-count cell selection:
	// bucketBits[k*bucketWords + wIdx] holds a bit for every cell c with count[c] == k (for k >= 2).
	bucketWords   int
	bucketBits    []uint64
	bucketSummary []uint64
	bucketPop     []int

	// walk caches each cell's walkFlags for the connectivity constraint, and dirty records that some cell's flags changed since the constraint last ran.
	walk          []uint8
	dirty         bool
	mustWalkCount int32
	mayWalkCount  int32
	firstMustWalk int
	pathValid     bool
	artTriggered  bool
	mayWalkLost   bool
	lostOverflow  bool
	lostBuf       [8]int
	lostCount     int
	epoch         int32
	artEpoch      uint32
	artMark       []uint32
	orderByDisc   []int32 // cells in DFS discovery order (index = disc - epoch - 1)
	artRanges     []discRange

	// Depth-first search state of the connectivity constraint.
	nodes []tarjanNode
	dfs   []dfsFrame
	cuts  []cutCandidate
}

var wfcStatePool = sync.Pool{
	New: func() any { return new(wfcState) },
}

func acquireWFCState(m *wfcModel, w, h int, connect bool) *wfcState {
	st := wfcStatePool.Get().(*wfcState)
	cells := w * h
	bw := (cells + 63) / 64

	st.m = m
	st.w = w
	st.h = h
	st.connect = connect
	st.bucketWords = bw

	waveLen := cells * m.words
	if cap(st.wave) < waveLen {
		st.wave = make([]uint64, waveLen)
	} else {
		st.wave = st.wave[:waveLen]
	}
	if cap(st.count) < cells {
		st.count = make([]int, cells)
	} else {
		st.count = st.count[:cells]
	}
	if cap(st.queued) < cells {
		st.queued = make([]bool, cells)
	} else {
		st.queued = st.queued[:cells]
	}
	if cap(st.stack) < cells {
		st.stack = make([]int, 0, cells)
	} else {
		st.stack = st.stack[:0]
	}
	if cap(st.allowed) < m.words {
		st.allowed = make([]uint64, m.words)
	} else {
		st.allowed = st.allowed[:m.words]
	}
	if cap(st.weights) < m.tiles {
		st.weights = make([]float64, m.tiles)
	} else {
		st.weights = st.weights[:m.tiles]
	}

	bLen := (m.tiles + 1) * bw
	if cap(st.bucketBits) < bLen {
		st.bucketBits = make([]uint64, bLen)
	} else {
		st.bucketBits = st.bucketBits[:bLen]
	}
	if cap(st.bucketSummary) < m.tiles+1 {
		st.bucketSummary = make([]uint64, m.tiles+1)
	} else {
		st.bucketSummary = st.bucketSummary[:m.tiles+1]
	}
	if cap(st.bucketPop) < m.tiles+1 {
		st.bucketPop = make([]int, m.tiles+1)
	} else {
		st.bucketPop = st.bucketPop[:m.tiles+1]
	}

	if connect {
		if cap(st.walk) < cells {
			st.walk = make([]uint8, cells)
		} else {
			st.walk = st.walk[:cells]
		}
		if cap(st.nodes) < cells {
			st.nodes = make([]tarjanNode, cells)
			st.epoch = 0
		} else {
			st.nodes = st.nodes[:cells]
		}
		if cap(st.artMark) < cells {
			st.artMark = make([]uint32, cells)
			st.artEpoch = 0
		} else {
			st.artMark = st.artMark[:cells]
		}
		if cap(st.orderByDisc) < cells {
			st.orderByDisc = make([]int32, cells)
		} else {
			st.orderByDisc = st.orderByDisc[:cells]
		}
		if cap(st.dfs) < cells {
			st.dfs = make([]dfsFrame, cells)
		} else {
			st.dfs = st.dfs[:cells]
		}
	}
	return st
}

func releaseWFCState(st *wfcState) {
	st.m = nil
	st.initial = nil
	wfcStatePool.Put(st)
}

func (st *wfcState) moveBucket(c, oldCount, newCount int) {
	bw := st.bucketWords
	wIdx := c >> 6
	bit := uint64(1) << uint(c&63)
	if oldCount >= 2 {
		off := oldCount*bw + wIdx
		w := st.bucketBits[off] &^ bit
		st.bucketBits[off] = w
		if w == 0 {
			st.bucketSummary[oldCount] &^= uint64(1) << uint(wIdx)
		}
		st.bucketPop[oldCount]--
	}
	if newCount >= 2 {
		off := newCount*bw + wIdx
		st.bucketBits[off] |= bit
		st.bucketSummary[newCount] |= uint64(1) << uint(wIdx)
		st.bucketPop[newCount]++
	}
}

type discRange struct {
	lo, hi int32 // inclusive discovery-time range [disc[v], finish[v]]
}

// Bits of wfcState.walk.
const (
	// mayWalkFlag marks a cell with at least one walkable tile left.
	mayWalkFlag uint8 = 1 << iota
	// mustWalkFlag marks a cell whose remaining tiles are all walkable.
	mustWalkFlag
)

// walkFlags returns the mayWalkFlag and mustWalkFlag bits of a cell holding the tiles in cw.
func (m *wfcModel) walkFlags(cw []uint64) uint8 {
	var f uint8
	must := true
	for i, w := range cw {
		if w&m.walk[i] != 0 {
			f |= mayWalkFlag
		}
		if w&m.solid[i] != 0 {
			must = false
		}
	}
	if must {
		f |= mustWalkFlag
	}
	return f
}

type dfsFrame struct {
	cell int32
	x, y int16
	dir  int8
}

type cutCandidate struct {
	cell int32
	defs int32
}

// WFC fills a Width by Height grid with the simple tiled model of wave function collapse: each step collapses a cell with the fewest remaining tiles, chosen at random among ties, to one tile picked by weight, then propagates the adjacency rules to its neighbours. A contradiction restarts the solve.
//
// Unless cfg.AllowDisconnected is set, a path constraint keeps the walkable tiles connected while the wave collapses: cells that can no longer reach the walkable cells lose their walkable tiles, and a cell whose removal would split the walkable cells loses its non-walkable tiles.
//
// Each Grid cell holds the index of its tile in cfg.Rules.Tiles. All randomness comes from s, so the same stream state and cfg produce the same Grid. It returns an error wrapping ErrInvalidConfig for an unusable cfg and ErrNoSolution when every attempt fails.
func WFC(s *random.Stream, cfg WFCConfig) (*Grid, error) {
	if cfg.Attempts == 0 {
		cfg.Attempts = 20
	}
	switch {
	case cfg.Width < 1 || cfg.Height < 1 || cfg.Width > MaxSide || cfg.Height > MaxSide:
		return nil, fmt.Errorf("%w: WFC size %dx%d is outside [1, MaxSide]", ErrInvalidConfig, cfg.Width, cfg.Height)
	case cfg.Width > MaxWFCCells/cfg.Height:
		return nil, fmt.Errorf("%w: WFC size %dx%d exceeds MaxWFCCells", ErrInvalidConfig, cfg.Width, cfg.Height)
	case cfg.Attempts < 0:
		return nil, fmt.Errorf("%w: WFC Attempts %d is negative", ErrInvalidConfig, cfg.Attempts)
	case cfg.Rules == nil:
		return nil, fmt.Errorf("%w: WFC Rules is nil", ErrInvalidConfig)
	}
	if err := cfg.Rules.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidConfig, err)
	}
	m := compileRules(cfg.Rules)
	initial, err := initialWave(cfg, m)
	if err != nil {
		return nil, err
	}
	connect := false
	if !cfg.AllowDisconnected {
		for _, w := range m.walk {
			connect = connect || w != 0
		}
	}
	st := acquireWFCState(m, cfg.Width, cfg.Height, connect)
	defer releaseWFCState(st)
	st.initial = initial
	for range cfg.Attempts {
		if g := st.solve(s); g != nil {
			return g, nil
		}
	}
	return nil, fmt.Errorf("%w after %d attempts", ErrNoSolution, cfg.Attempts)
}

// initialWave compiles cfg.Fixed and cfg.Border into the wave every attempt starts from, or returns nil when neither restricts a cell. It returns an error wrapping ErrInvalidConfig for a pin outside the level, a pin with no tile or an unknown tile name, and one wrapping ErrNoSolution when the two leave a cell with no tile, which no attempt could solve.
func initialWave(cfg WFCConfig, m *wfcModel) ([]uint64, error) {
	if len(cfg.Fixed) == 0 && len(cfg.Border) == 0 {
		return nil, nil
	}
	index := make(map[string]int, len(cfg.Rules.Tiles))
	for i, t := range cfg.Rules.Tiles {
		index[t.Name] = i
	}
	tileSet := func(field string, names []string) ([]uint64, error) {
		set := make([]uint64, m.words)
		for _, name := range names {
			t, ok := index[name]
			if !ok {
				return nil, fmt.Errorf("%w: WFC %s names unknown tile %q", ErrInvalidConfig, field, name)
			}
			set[t/64] |= 1 << (t % 64)
		}
		return set, nil
	}
	w, h, words := cfg.Width, cfg.Height, m.words
	wave := make([]uint64, w*h*words)
	for c := range w * h {
		copy(wave[c*words:(c+1)*words], m.full)
	}
	restrict := func(c int, keep []uint64) {
		for i, k := range keep {
			wave[c*words+i] &= k
		}
	}
	if len(cfg.Border) > 0 {
		border, err := tileSet("Border", cfg.Border)
		if err != nil {
			return nil, err
		}
		for c := range w * h {
			if x, y := c%w, c/w; x == 0 || y == 0 || x == w-1 || y == h-1 {
				restrict(c, border)
			}
		}
	}
	// Check pins in row-major order so the same config always reports the same error.
	pins := slices.SortedFunc(maps.Keys(cfg.Fixed), func(a, b Point) int {
		return cmp.Or(cmp.Compare(a.Y, b.Y), cmp.Compare(a.X, b.X))
	})
	for _, p := range pins {
		if p.X < 0 || p.Y < 0 || p.X >= w || p.Y >= h {
			return nil, fmt.Errorf("%w: WFC Fixed cell (%d, %d) is outside the %dx%d level", ErrInvalidConfig, p.X, p.Y, w, h)
		}
		names := cfg.Fixed[p]
		if len(names) == 0 {
			return nil, fmt.Errorf("%w: WFC Fixed cell (%d, %d) names no tile", ErrInvalidConfig, p.X, p.Y)
		}
		set, err := tileSet(fmt.Sprintf("Fixed cell (%d, %d)", p.X, p.Y), names)
		if err != nil {
			return nil, err
		}
		restrict(p.Y*w+p.X, set)
	}
	for c := range w * h {
		if !slices.ContainsFunc(wave[c*words:(c+1)*words], func(word uint64) bool { return word != 0 }) {
			return nil, fmt.Errorf("%w: Fixed and Border leave cell (%d, %d) no tile", ErrNoSolution, c%w, c/w)
		}
	}
	return wave, nil
}

func (st *wfcState) cell(c int) []uint64 {
	return st.wave[c*st.m.words : (c+1)*st.m.words]
}

// solve runs one attempt and returns the collapsed grid, or nil on a contradiction.
func (st *wfcState) solve(s *random.Stream) *Grid {
	m := st.m
	cells := st.w * st.h
	clear(st.bucketBits)
	clear(st.bucketSummary)
	clear(st.bucketPop)
	if st.initial != nil {
		st.resetFromInitial()
	} else {
		if m.words == 1 {
			full := m.full[0]
			for c := range cells {
				st.wave[c] = full
				st.count[c] = m.tiles
				st.queued[c] = true
			}
		} else {
			for c := range cells {
				copy(st.cell(c), m.full)
				st.count[c] = m.tiles
				st.queued[c] = true
			}
		}
		if m.tiles >= 2 {
			bw := st.bucketWords
			base := m.tiles * bw
			fullWords := cells / 64
			for i := range fullWords {
				st.bucketBits[base+i] = ^uint64(0)
			}
			if remBits := cells & 63; remBits != 0 {
				st.bucketBits[base+fullWords] = (uint64(1) << uint(remBits)) - 1
			}
			if bw == 64 {
				st.bucketSummary[m.tiles] = ^uint64(0)
			} else {
				st.bucketSummary[m.tiles] = (uint64(1) << uint(bw)) - 1
			}
			st.bucketPop[m.tiles] = cells
		}
		if st.connect {
			f := m.walkFlags(m.full)
			for c := range st.walk {
				st.walk[c] = f
			}
			if f&mayWalkFlag != 0 {
				st.mayWalkCount = int32(cells)
			} else {
				st.mayWalkCount = 0
			}
			if f&mustWalkFlag != 0 {
				st.mustWalkCount = int32(cells)
				st.firstMustWalk = 0
			} else {
				st.mustWalkCount = 0
				st.firstMustWalk = -1
			}
		}
	}
	if st.connect {
		st.dirty = true
		st.pathValid = false
		st.artTriggered = false
		st.mayWalkLost = false
		st.lostOverflow = false
		st.lostCount = 0
	}
	// Seed propagation from every cell so tiles that cannot have a neighbour on some side are removed before the first choice.
	st.stack = st.stack[:0]
	for c := cells - 1; c >= 0; c-- {
		st.stack = append(st.stack, c)
	}
	if !st.settle() {
		return nil
	}
	bw := st.bucketWords
	for {
		least := -1
		for k := 2; k <= m.tiles; k++ {
			if st.bucketPop[k] > 0 {
				least = k
				break
			}
		}
		if least < 0 {
			break
		}
		pick := s.Intn(st.bucketPop[least])
		sum := st.bucketSummary[least]
		base := least * bw
		c := -1
		for sum != 0 {
			wIdx := bits.TrailingZeros64(sum)
			sum &= sum - 1
			word := st.bucketBits[base+wIdx]
			cnt := bits.OnesCount64(word)
			if pick < cnt {
				for range pick {
					word &= word - 1
				}
				c = wIdx*64 + bits.TrailingZeros64(word)
				break
			}
			pick -= cnt
		}
		if m.words == 1 {
			word := st.wave[c]
			for t := range m.tiles {
				st.weights[t] = 0
				if word&(1<<uint(t)) != 0 {
					st.weights[t] = m.weights[t]
				}
			}
			t := s.WeightedIndex(st.weights)
			st.wave[c] = 1 << uint(t)
		} else {
			cw := st.cell(c)
			for t := range m.tiles {
				st.weights[t] = 0
				if cw[t/64]&(1<<(t%64)) != 0 {
					st.weights[t] = m.weights[t]
				}
			}
			t := s.WeightedIndex(st.weights)
			clear(cw)
			cw[t/64] = 1 << (t % 64)
		}
		oldCount := st.count[c]
		st.count[c] = 1
		st.moveBucket(c, oldCount, 1)
		if st.connect {
			st.setWalk(c)
		}
		st.queued[c] = true
		st.stack = append(st.stack[:0], c)
		if !st.settle() {
			return nil
		}
	}
	g := NewGrid(st.w, st.h)
	walkable := 0
	for c := range cells {
		for w, word := range st.cell(c) {
			if word != 0 {
				g.Cells[c] = uint32(w*64 + bits.TrailingZeros64(word))
				if m.walk[w]&word != 0 {
					walkable++
				}
				break
			}
		}
	}
	if st.connect && walkable == 0 {
		return nil
	}
	return g
}

// resetFromInitial starts an attempt from st.initial, the wave WFCConfig.Fixed and Border restrict, filling the tile counts, the min-count buckets and, with the connectivity constraint, the walk flags cell by cell. The caller has cleared the buckets.
func (st *wfcState) resetFromInitial() {
	m := st.m
	copy(st.wave, st.initial)
	if st.connect {
		st.mayWalkCount = 0
		st.mustWalkCount = 0
		st.firstMustWalk = -1
	}
	for c := range st.w * st.h {
		cw := st.cell(c)
		n := 0
		for _, word := range cw {
			n += bits.OnesCount64(word)
		}
		st.count[c] = n
		st.queued[c] = true
		st.moveBucket(c, 0, n)
		if !st.connect {
			continue
		}
		f := m.walkFlags(cw)
		st.walk[c] = f
		if f&mayWalkFlag != 0 {
			st.mayWalkCount++
		}
		if f&mustWalkFlag != 0 {
			st.mustWalkCount++
			if st.firstMustWalk < 0 {
				st.firstMustWalk = c
			}
		}
	}
}

// settle propagates the adjacency rules and, when enabled, the connectivity constraint until neither removes another tile, and reports false on a contradiction.
func (st *wfcState) settle() bool {
	for {
		if !st.propagate() {
			return false
		}
		// The constraint depends only on which cells may and must be walkable, so it has nothing new to remove until one of those changes.
		if !st.connect || !st.dirty {
			return true
		}
		st.dirty = false
		changed, ok := st.enforcePath()
		if !ok {
			return false
		}
		if !changed {
			return true
		}
	}
}

// propagate removes, cell by cell from the stack, every neighbour tile no remaining tile of the cell allows, and reports false on a cell left with no tile.
func (st *wfcState) propagate() bool {
	m := st.m
	w, h := st.w, st.h
	if m.words == 1 {
		wave := st.wave
		queued := st.queued
		for len(st.stack) > 0 {
			c := st.stack[len(st.stack)-1]
			st.stack = st.stack[:len(st.stack)-1]
			queued[c] = false
			cx, cy := c%w, c/w
			cw := wave[c]
			if cy > 0 {
				var allow uint64
				tbl := m.compat1[dirUp]
				for word := cw; word != 0; word &= word - 1 {
					allow |= tbl[bits.TrailingZeros64(word)]
				}
				if _, ok := st.restrict1(c-w, allow); !ok {
					return false
				}
			}
			if cx > 0 {
				var allow uint64
				tbl := m.compat1[dirLeft]
				for word := cw; word != 0; word &= word - 1 {
					allow |= tbl[bits.TrailingZeros64(word)]
				}
				if _, ok := st.restrict1(c-1, allow); !ok {
					return false
				}
			}
			if cx+1 < w {
				var allow uint64
				tbl := m.compat1[dirRight]
				for word := cw; word != 0; word &= word - 1 {
					allow |= tbl[bits.TrailingZeros64(word)]
				}
				if _, ok := st.restrict1(c+1, allow); !ok {
					return false
				}
			}
			if cy+1 < h {
				var allow uint64
				tbl := m.compat1[dirDown]
				for word := cw; word != 0; word &= word - 1 {
					allow |= tbl[bits.TrailingZeros64(word)]
				}
				if _, ok := st.restrict1(c+w, allow); !ok {
					return false
				}
			}
		}
		return true
	}
	for len(st.stack) > 0 {
		c := st.stack[len(st.stack)-1]
		st.stack = st.stack[:len(st.stack)-1]
		st.queued[c] = false
		cx, cy := c%w, c/w
		cw := st.cell(c)
		for d := range dirCount {
			nx, ny := cx+dirOffset[d].X, cy+dirOffset[d].Y
			if nx < 0 || ny < 0 || nx >= w || ny >= h {
				continue
			}
			clear(st.allowed)
			for wi, word := range cw {
				for word != 0 {
					t := wi*64 + bits.TrailingZeros64(word)
					word &= word - 1
					for i, a := range m.compat[d][t] {
						st.allowed[i] |= a
					}
				}
			}
			if _, ok := st.restrict(ny*w+nx, st.allowed); !ok {
				return false
			}
		}
	}
	return true
}

func (st *wfcState) restrict1(c int, keep uint64) (changed, ok bool) {
	old := st.wave[c]
	v := old & keep
	if v == old {
		return false, true
	}
	if v == 0 {
		return true, false
	}
	st.wave[c] = v
	oldCount := st.count[c]
	newCount := bits.OnesCount64(v)
	st.count[c] = newCount
	st.moveBucket(c, oldCount, newCount)
	if st.connect {
		st.setWalk1(c, v)
	}
	if !st.queued[c] {
		st.queued[c] = true
		st.stack = append(st.stack, c)
	}
	return true, true
}

// restrict keeps only the tiles of cell c that are in keep, queueing c for propagation when it loses a tile, and reports whether it changed and whether it still has a tile.
func (st *wfcState) restrict(c int, keep []uint64) (changed, ok bool) {
	if st.m.words == 1 {
		return st.restrict1(c, keep[0])
	}
	cw := st.cell(c)
	total := 0
	for i := range cw {
		v := cw[i] & keep[i]
		if v != cw[i] {
			cw[i] = v
			changed = true
		}
		total += bits.OnesCount64(v)
	}
	if !changed {
		return false, true
	}
	if total == 0 {
		return true, false
	}
	oldCount := st.count[c]
	st.count[c] = total
	st.moveBucket(c, oldCount, total)
	if st.connect {
		st.setWalk(c)
	}
	if !st.queued[c] {
		st.queued[c] = true
		st.stack = append(st.stack, c)
	}
	return true, true
}

func (st *wfcState) applyWalkFlags(c int, f uint8) {
	old := st.walk[c]
	if f == old {
		return
	}
	st.walk[c] = f
	st.dirty = true
	if old&mayWalkFlag != 0 && f&mayWalkFlag == 0 {
		st.mayWalkCount--
		st.mayWalkLost = true
		if st.lostCount < len(st.lostBuf) {
			st.lostBuf[st.lostCount] = c
			st.lostCount++
		} else {
			st.lostOverflow = true
		}
	}
	if old&mustWalkFlag == 0 && f&mustWalkFlag != 0 {
		st.mustWalkCount++
		if st.firstMustWalk < 0 || c < st.firstMustWalk {
			st.firstMustWalk = c
		}
		if st.pathValid && st.artMark[c] == st.artEpoch {
			st.artTriggered = true
		}
	}
}

func (st *wfcState) setWalk1(c int, word uint64) {
	var f uint8
	if word&st.m.walk1 != 0 {
		f |= mayWalkFlag
	}
	if word&st.m.solid1 == 0 {
		f |= mustWalkFlag
	}
	st.applyWalkFlags(c, f)
}

// setWalk recomputes the cached walk flags of cell c after its tiles changed, marking the constraint dirty when they differ.
func (st *wfcState) setWalk(c int) {
	if st.m.words == 1 {
		st.setWalk1(c, st.wave[c])
		return
	}
	st.applyWalkFlags(c, st.m.walkFlags(st.cell(c)))
}

// mayWalk reports whether cell c still has a walkable tile.
func (st *wfcState) mayWalk(c int) bool {
	return st.walk[c]&mayWalkFlag != 0
}

// mustWalk reports whether every remaining tile of cell c is walkable.
func (st *wfcState) mustWalk(c int) bool {
	return st.walk[c]&mustWalkFlag != 0
}

// localMayWalkTopology classifies cell c's 3x3 mayWalk neighborhood:
// deg4 is the number of remaining 4-neighbors with mayWalkFlag,
// ring8 is true iff all 8 neighbors in the 3x3 block have mayWalkFlag (forming
// a 2-connected 8-cycle around c so removing c cannot disconnect mayWalk or
// create any articulation point anywhere), and conn3x3 is true iff all mayWalk
// 4-neighbors of c are mutually reachable within the 3x3 ring.
func (st *wfcState) localMayWalkTopology(c int) (deg4 int, ring8, conn3x3 bool) {
	w, h := st.w, st.h
	cx, cy := c%w, c/w
	walk := st.walk
	// Build a 3x3 bitmask of mayWalk cells around (cx, cy), excluding center (bit 4).
	// Bits: 0=NW 1=N 2=NE / 3=W (4=C) 5=E / 6=SW 7=S 8=SE
	var mask uint16
	if cy > 0 {
		r := c - w
		if cx > 0 && walk[r-1]&mayWalkFlag != 0 {
			mask |= 1 << 0
		}
		if walk[r]&mayWalkFlag != 0 {
			mask |= 1 << 1
			deg4++
		}
		if cx+1 < w && walk[r+1]&mayWalkFlag != 0 {
			mask |= 1 << 2
		}
	}
	if cx > 0 && walk[c-1]&mayWalkFlag != 0 {
		mask |= 1 << 3
		deg4++
	}
	if cx+1 < w && walk[c+1]&mayWalkFlag != 0 {
		mask |= 1 << 5
		deg4++
	}
	if cy+1 < h {
		r := c + w
		if cx > 0 && walk[r-1]&mayWalkFlag != 0 {
			mask |= 1 << 6
		}
		if walk[r]&mayWalkFlag != 0 {
			mask |= 1 << 7
			deg4++
		}
		if cx+1 < w && walk[r+1]&mayWalkFlag != 0 {
			mask |= 1 << 8
		}
	}
	const fullRing8 uint16 = (1 << 0) | (1 << 1) | (1 << 2) | (1 << 3) | (1 << 5) | (1 << 6) | (1 << 7) | (1 << 8)
	if mask == fullRing8 {
		return 4, true, true
	}
	if deg4 <= 1 {
		return deg4, false, true
	}
	card := mask & ((1 << 1) | (1 << 3) | (1 << 5) | (1 << 7))
	vis := card & -card
	for {
		next := vis
		if vis&(1<<0) != 0 {
			next |= mask & ((1 << 1) | (1 << 3))
		}
		if vis&(1<<1) != 0 {
			next |= mask & ((1 << 0) | (1 << 2))
		}
		if vis&(1<<2) != 0 {
			next |= mask & ((1 << 1) | (1 << 5))
		}
		if vis&(1<<3) != 0 {
			next |= mask & ((1 << 0) | (1 << 6))
		}
		if vis&(1<<5) != 0 {
			next |= mask & ((1 << 2) | (1 << 8))
		}
		if vis&(1<<6) != 0 {
			next |= mask & ((1 << 3) | (1 << 7))
		}
		if vis&(1<<7) != 0 {
			next |= mask & ((1 << 6) | (1 << 8))
		}
		if vis&(1<<8) != 0 {
			next |= mask & ((1 << 5) | (1 << 7))
		}
		if next == vis {
			break
		}
		vis = next
	}
	return deg4, false, (vis & card) == card
}

// enforcePath applies the connectivity constraint once. Cells that must be walkable all have to lie in one component of the graph of cells that may be walkable; cells outside that component lose their walkable tiles, and articulation points of the component that separate cells that must be walkable lose their non-walkable tiles. It reports whether any tile was removed, and false for ok on a contradiction.
func (st *wfcState) enforcePath() (changed, ok bool) {
	required := st.mustWalkCount
	if required == 0 {
		return false, true
	}
	if st.pathValid && !st.artTriggered {
		if !st.mayWalkLost {
			// The mayWalk graph is unchanged and no newly-mustWalk cell landed
			// inside a detached subtree of a non-mustWalk articulation point.
			return false, true
		}
		if !st.lostOverflow {
			if st.lostCount == 1 {
				deg4, ring8, conn3 := st.localMayWalkTopology(st.lostBuf[0])
				if ring8 || deg4 <= 1 {
					// Removing either the center of an 8-cycle of mayWalk cells or
					// a degree-<=1 leaf cannot disconnect mayWalk, create any new
					// articulation point, or alter existing detached subtrees.
					st.mayWalkLost = false
					st.lostCount = 0
					return false, true
				}
				if required == 1 && conn3 {
					// With only 1 required cell, no cut can trigger (cut.defs < 1
					// is false), and local 3x3 connectivity preserves the component.
					st.pathValid = false
					st.mayWalkLost = false
					st.lostCount = 0
					return false, true
				}
			} else {
				allRing8 := true
				for i := range st.lostCount {
					if _, ring8, _ := st.localMayWalkTopology(st.lostBuf[i]); !ring8 {
						allRing8 = false
						break
					}
				}
				if allRing8 {
					st.mayWalkLost = false
					st.lostCount = 0
					return false, true
				}
			}
		}
	}

	st.mayWalkLost = false
	st.lostOverflow = false
	st.lostCount = 0
	st.artTriggered = false

	w, h := st.w, st.h
	cells := w * h
	root := st.firstMustWalk
	if root < 0 || !st.mustWalk(root) {
		root = -1
		for c := range cells {
			if st.mustWalk(c) {
				root = c
				break
			}
		}
		st.firstMustWalk = root
	}
	if root < 0 {
		return false, true
	}

	// Generation-stamped discovery clock avoids O(cells) clear(nodes) per pass.
	if st.epoch > (1<<30)-int32(cells)-2 {
		clear(st.nodes)
		st.epoch = 0
	}
	epoch := st.epoch
	clock := epoch + 1
	st.epoch = epoch + int32(cells) + 1

	nodes := st.nodes
	walk := st.walk
	orderByDisc := st.orderByDisc
	dfs := st.dfs
	st.cuts = st.cuts[:0]
	st.artRanges = st.artRanges[:0]
	nodes[root] = tarjanNode{disc: clock, low: clock, parent: -1, defs: 1}
	orderByDisc[0] = int32(root)
	dfs[0] = dfsFrame{cell: int32(root), x: int16(root % w), y: int16(root / w)}
	sp := 1
	visited := int32(1)
	w16 := int16(w - 1)
	h16 := int16(h - 1)

	for sp > 0 {
		top := &dfs[sp-1]
		v := int(top.cell)
		d := top.dir
		if d < dirCount {
			top.dir = d + 1
			var n int
			var nx, ny int16
			switch d {
			case dirUp:
				if top.y == 0 {
					continue
				}
				nx, ny, n = top.x, top.y-1, v-w
			case dirLeft:
				if top.x == 0 {
					continue
				}
				nx, ny, n = top.x-1, top.y, v-1
			case dirRight:
				if top.x >= w16 {
					continue
				}
				nx, ny, n = top.x+1, top.y, v+1
			default: // dirDown
				if top.y >= h16 {
					continue
				}
				nx, ny, n = top.x, top.y+1, v+w
			}
			wf := walk[n]
			if wf&mayWalkFlag == 0 {
				continue
			}
			nd := &nodes[n]
			if nd.disc <= epoch {
				clock++
				orderByDisc[visited] = int32(n)
				visited++
				var def int32
				if wf&mustWalkFlag != 0 {
					def = 1
				}
				*nd = tarjanNode{disc: clock, low: clock, parent: int32(v), defs: def}
				dfs[sp] = dfsFrame{cell: int32(n), x: nx, y: ny}
				sp++
			} else if int32(n) != nodes[v].parent {
				if nd.disc < nodes[v].low {
					nodes[v].low = nd.disc
				}
			}
			continue
		}
		sp--
		nv := nodes[v]
		p := nv.parent
		if p < 0 {
			continue
		}
		np := &nodes[p]
		if nv.low < np.low {
			np.low = nv.low
		}
		np.defs += nv.defs
		if nv.low >= np.disc {
			if nv.defs > 0 {
				st.cuts = append(st.cuts, cutCandidate{cell: p, defs: nv.defs})
			} else if walk[p]&mustWalkFlag == 0 {
				// Subtree of v has disc indices in [nv.disc-epoch-1, clock-epoch-1].
				st.artRanges = append(st.artRanges, discRange{lo: nv.disc - epoch - 1, hi: clock - epoch - 1})
			}
		}
	}
	if nodes[root].defs != required {
		// Some cell that must be walkable cannot reach the others.
		st.pathValid = false
		return false, false
	}
	if visited < st.mayWalkCount {
		for c := range cells {
			if nodes[c].disc <= epoch && walk[c]&mayWalkFlag != 0 {
				ch, ok := st.restrict(c, st.m.solid)
				if !ok {
					st.pathValid = false
					return true, false
				}
				changed = changed || ch
			}
		}
	}
	for _, cut := range st.cuts {
		// Removing the cell would split off cut.defs required cells from the rest, which always includes the root.
		if cut.defs < required && walk[cut.cell]&mustWalkFlag == 0 {
			ch, ok := st.restrict(int(cut.cell), st.m.walk)
			if !ok {
				st.pathValid = false
				return true, false
			}
			changed = changed || ch
		}
	}
	if changed {
		st.pathValid = false
	} else {
		st.artEpoch++
		if st.artEpoch == 0 {
			clear(st.artMark)
			st.artEpoch = 1
		}
		ae := st.artEpoch
		artMark := st.artMark
		for _, r := range st.artRanges {
			for idx := r.lo; idx <= r.hi; idx++ {
				artMark[orderByDisc[idx]] = ae
			}
		}
		st.pathValid = true
	}
	return changed, true
}

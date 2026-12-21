package rts

import (
	"math"
	"math/bits"
	"runtime"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
)

// FlowField holds, for every cell of a pathfind.Grid, the cost of the cheapest path to the nearest of its goal cells (the integration field) and the direction a unit standing in that cell moves to follow that path (the direction field).
//
// One field serves every unit heading for the same goals: building it costs one Dijkstra search over the grid, and each unit then reads its direction in constant time with Sample. Cells map to world space through Origin and CellSize: cell (col, row) covers [Origin.X+col*CellSize, Origin.X+(col+1)*CellSize) horizontally and the same along Y.
//
// A FlowField is not safe for concurrent use while it is being built.
type FlowField struct {
	// Origin is the world position of the top-left corner of cell (0, 0).
	Origin math2d.Vec2
	// CellSize is the width and height of a cell in world units; 0 or less, or a non-finite value, is treated as 1.
	CellSize float32
	// Diagonal allows 8-way movement, with diagonal steps costing sqrt(2) and never cutting the corner of a blocked cell; false restricts movement to the 4 cardinal directions. NewFlowField enables it.
	Diagonal bool

	cols, rows int
	goals      []pathfind.Cell
	request    []pathfind.Cell // the goals the last Build was given, valid or not, so the field can be built again from them
	cost       []float32
	// dir holds 0 for zero vector or 1..8 indexing fieldDirs[0..7] (1 byte/cell instead of 8 bytes/cell Vec2).
	dir []uint8
	// edgeMask holds an 8-bit outgoing passability mask per cell (bit i for fieldSteps[i]) when built over a pathfind.EdgeCostGrid; nil otherwise.
	edgeMask []uint8
}

// flowBuildScratch holds transient Dijkstra buffers pooled across FlowField.Build
// calls so cached FlowFields do not retain enter[] or radix-heap buckets.
type flowBuildScratch struct {
	enter []float32
	radix fieldRadixHeap
	bfsQ  []int32
}

var flowBuildPool = sync.Pool{
	New: func() any { return new(flowBuildScratch) },
}

func acquireFlowBuildScratch(n int) *flowBuildScratch {
	sc := flowBuildPool.Get().(*flowBuildScratch)
	if cap(sc.enter) < n {
		sc.enter = make([]float32, n)
	} else {
		sc.enter = sc.enter[:n]
	}
	return sc
}

func releaseFlowBuildScratch(sc *flowBuildScratch) {
	flowBuildPool.Put(sc)
}

type fieldNode struct {
	id  int32
	key uint32 // math.Float32bits(cost), order-preserving for non-negative float32
}

// fieldRadixHeap is a zero-allocation monotone priority queue for non-negative
// float32 Dijkstra keys (whose IEEE-754 bit patterns preserve order as uint32).
type fieldRadixHeap struct {
	lastKey  uint32
	size     int
	nonEmpty uint64
	buckets  [33][]fieldNode
}

func (h *fieldRadixHeap) reset() {
	h.lastKey = 0
	h.size = 0
	m := h.nonEmpty
	for m != 0 {
		b := bits.TrailingZeros64(m)
		h.buckets[b] = h.buckets[b][:0]
		m &= m - 1
	}
	h.nonEmpty = 0
}

func (h *fieldRadixHeap) push(id int32, cost float32) {
	key := math.Float32bits(cost)
	b := 32 - bits.LeadingZeros32(key^h.lastKey)
	h.buckets[b] = append(h.buckets[b], fieldNode{id: id, key: key})
	h.nonEmpty |= 1 << uint(b)
	h.size++
}

func (h *fieldRadixHeap) pop() (int32, float32) {
	if len(h.buckets[0]) == 0 {
		b := bits.TrailingZeros64(h.nonEmpty)
		src := h.buckets[b]
		minKey := src[0].key
		for i := 1; i < len(src); i++ {
			if k := src[i].key; k < minKey {
				minKey = k
			}
		}
		h.lastKey = minKey
		h.buckets[b] = src[:0]
		h.nonEmpty &^= 1 << uint(b)
		for _, item := range src {
			nb := 32 - bits.LeadingZeros32(item.key^minKey)
			h.buckets[nb] = append(h.buckets[nb], item)
			h.nonEmpty |= 1 << uint(nb)
		}
	}
	b0 := h.buckets[0]
	last := len(b0) - 1
	item := b0[last]
	h.buckets[0] = b0[:last]
	if last == 0 {
		h.nonEmpty &^= 1
	}
	h.size--
	return item.id, math.Float32frombits(item.key)
}

// Unreachable is the integration cost of a cell no goal can be reached from, and of every cell outside the grid.
var Unreachable = float32(math.Inf(1))

// NewFlowField returns an empty field with 8-way movement whose cells are cellSize world units wide, the top-left one starting at origin.
func NewFlowField(origin math2d.Vec2, cellSize float32) *FlowField {
	return &FlowField{Origin: origin, CellSize: cellSize, Diagonal: true}
}

// Build integrates g toward goals, replacing whatever the field held, and reports whether at least one goal is an in-bounds walkable cell. Goals that are out of bounds or blocked are ignored.
//
// Stepping into a cell costs the step's length (1, or sqrt(2) diagonally) times the transition's cost. When g implements pathfind.EdgeCostGrid (which takes precedence over pathfind.CostGrid, matching pathfind.AStar), EdgeCost(fromCol, fromRow, toCol, toRow) prices each transition: negative, NaN or infinite values forbid that edge, and positive values below 1 clamp to 1; Sample also skips stencil neighbors across forbidden edges. Otherwise, when g implements pathfind.CostGrid, MoveCost prices entering a cell (values of 0 or less, and non-finite ones, count as 1), and plain grids cost 1 per cell. Thus a cell's integration cost equals the cost pathfind.AStar finds from it to the nearest goal. Build reuses the field's buffers, so rebuilding a field of the same size allocates nothing.
func (f *FlowField) Build(g pathfind.Grid, goals ...pathfind.Cell) bool {
	f.goals = f.goals[:0]
	f.request = append(f.request[:0], goals...)
	if g == nil {
		f.resize(0, 0)
		return false
	}
	cols, rows := g.GridSize()
	if cols <= 0 || rows <= 0 {
		f.resize(0, 0)
		return false
	}
	f.resize(cols, rows)
	totalCells := cols * rows
	sc := acquireFlowBuildScratch(totalCells)
	defer releaseFlowBuildScratch(sc)

	cost := f.cost
	enter := sc.enter
	unreach := Unreachable
	clear(f.dir)

	// Read the grid once: enter holds each cell's step cost, or Unreachable when blocked, so the search below makes no interface calls.
	eg, hasEdge := g.(pathfind.EdgeCostGrid)
	cg, hasCost := g.(pathfind.CostGrid)
	if hasCost && !hasEdge {
		for r := range rows {
			rowOff := r * cols
			for c := range cols {
				id := rowOff + c
				cost[id] = unreach
				if !g.Walkable(c, r) {
					enter[id] = unreach
				} else {
					enter[id] = moveCost(cg, c, r)
				}
			}
		}
	} else {
		for r := range rows {
			rowOff := r * cols
			for c := range cols {
				id := rowOff + c
				cost[id] = unreach
				if !g.Walkable(c, r) {
					enter[id] = unreach
				} else {
					enter[id] = 1
				}
			}
		}
	}

	diag := f.Diagonal
	if !diag && !hasCost && !hasEdge {
		f.edgeMask = nil
		// 4-way uniform-cost BFS fast path: O(V) FIFO queue without priority queue overhead.
		q := sc.bfsQ[:0]
		for _, c := range goals {
			if !f.inBounds(c.Col, c.Row) {
				continue
			}
			id := int32(c.Row*cols + c.Col)
			if enter[id] == unreach || cost[id] == 0 {
				continue
			}
			cost[id] = 0
			f.goals = append(f.goals, c)
			q = append(q, id)
		}
		if len(f.goals) == 0 {
			sc.bfsQ = q[:0]
			return false
		}
		pow2 := cols > 0 && (cols&(cols-1)) == 0
		colMask := cols - 1
		colShift := uint(bits.TrailingZeros(uint(cols)))
		maxC := cols - 1
		maxR := rows - 1
		for head := 0; head < len(q); head++ {
			id := int(q[head])
			nextCost := cost[id] + 1
			var c, r int
			if pow2 {
				c = id & colMask
				r = id >> colShift
			} else {
				r = id / cols
				c = id - r*cols
			}
			if r > 0 {
				nid := id - cols
				if enter[nid] != unreach && cost[nid] == unreach {
					cost[nid] = nextCost
					q = append(q, int32(nid))
				}
			}
			if c < maxC {
				nid := id + 1
				if enter[nid] != unreach && cost[nid] == unreach {
					cost[nid] = nextCost
					q = append(q, int32(nid))
				}
			}
			if r < maxR {
				nid := id + cols
				if enter[nid] != unreach && cost[nid] == unreach {
					cost[nid] = nextCost
					q = append(q, int32(nid))
				}
			}
			if c > 0 {
				nid := id - 1
				if enter[nid] != unreach && cost[nid] == unreach {
					cost[nid] = nextCost
					q = append(q, int32(nid))
				}
			}
		}
		sc.bfsQ = q[:0]
		f.buildDirections(4, enter)
		return true
	}

	radix := &sc.radix
	radix.reset()
	for _, c := range goals {
		if !f.inBounds(c.Col, c.Row) {
			continue
		}
		id := int32(c.Row*cols + c.Col)
		if enter[id] == unreach || cost[id] == 0 {
			continue
		}
		cost[id] = 0
		f.goals = append(f.goals, c)
		radix.push(id, 0)
	}
	if len(f.goals) == 0 {
		f.edgeMask = nil
		return false
	}

	const sqrt2 = float32(math.Sqrt2)
	pow2 := cols > 0 && (cols&(cols-1)) == 0
	colMask := cols - 1
	colShift := uint(bits.TrailingZeros(uint(cols)))
	maxC := cols - 1
	maxR := rows - 1
	n := 4
	if diag {
		n = 8
	}

	for radix.size > 0 {
		curID, curCost := radix.pop()
		id := int(curID)
		if curCost > cost[id] {
			continue // stale entry
		}
		var c, r int
		if pow2 {
			c = id & colMask
			r = id >> colShift
		} else {
			r = id / cols
			c = id - r*cols
		}
		// A unit steps from the neighbor into this cell, so this cell's cost prices the step.
		if hasEdge {
			for i := range n {
				st := fieldSteps[i]
				if !f.canStepWithEnter(enter, c, r, st) {
					continue
				}
				nc, nr := c+st.dc, r+st.dr
				ec, ok := edgeCost(eg, nc, nr, c, r)
				if !ok {
					continue
				}
				nid := nr*cols + nc
				if next := curCost + float32(st.dist*ec); next < cost[nid] {
					cost[nid] = next
					radix.push(int32(nid), next)
				}
			}
			continue
		}
		step := enter[id]
		cardNext := curCost + step
		if c > 0 && c < maxC && r > 0 && r < maxR {
			// Fast interior path: zero bounds checks and single enter[] check per cardinal.
			uID := id - cols
			okU := enter[uID] != unreach
			if okU && cardNext < cost[uID] {
				cost[uID] = cardNext
				radix.push(int32(uID), cardNext)
			}
			rID := id + 1
			okR := enter[rID] != unreach
			if okR && cardNext < cost[rID] {
				cost[rID] = cardNext
				radix.push(int32(rID), cardNext)
			}
			dID := id + cols
			okD := enter[dID] != unreach
			if okD && cardNext < cost[dID] {
				cost[dID] = cardNext
				radix.push(int32(dID), cardNext)
			}
			lID := id - 1
			okL := enter[lID] != unreach
			if okL && cardNext < cost[lID] {
				cost[lID] = cardNext
				radix.push(int32(lID), cardNext)
			}
			if diag {
				diagNext := curCost + float32(sqrt2*step)
				if okU && okR {
					nid := uID + 1
					if enter[nid] != unreach && diagNext < cost[nid] {
						cost[nid] = diagNext
						radix.push(int32(nid), diagNext)
					}
				}
				if okD && okR {
					nid := dID + 1
					if enter[nid] != unreach && diagNext < cost[nid] {
						cost[nid] = diagNext
						radix.push(int32(nid), diagNext)
					}
				}
				if okD && okL {
					nid := dID - 1
					if enter[nid] != unreach && diagNext < cost[nid] {
						cost[nid] = diagNext
						radix.push(int32(nid), diagNext)
					}
				}
				if okU && okL {
					nid := uID - 1
					if enter[nid] != unreach && diagNext < cost[nid] {
						cost[nid] = diagNext
						radix.push(int32(nid), diagNext)
					}
				}
			}
			continue
		}
		for i := range n {
			st := fieldSteps[i]
			nc, nr := c+st.dc, r+st.dr
			if !f.canStepWithEnter(enter, c, r, st) {
				continue
			}
			nid := nr*cols + nc
			if next := curCost + float32(st.dist*step); next < cost[nid] {
				cost[nid] = next
				radix.push(int32(nid), next)
			}
		}
	}
	if hasEdge {
		f.buildDirectionsEdge(n, enter, eg)
		return true
	}
	f.edgeMask = nil
	f.buildDirections(n, enter)
	return true
}

func (f *FlowField) buildDirectionsEdge(n int, enter []float32, eg pathfind.EdgeCostGrid) {
	cols, rows := f.cols, f.rows
	total := cols * rows
	if cap(f.edgeMask) < total {
		f.edgeMask = make([]uint8, total)
	}
	f.edgeMask = f.edgeMask[:total]
	clear(f.edgeMask)

	cost := f.cost
	dir := f.dir
	edgeMask := f.edgeMask
	unreach := Unreachable
	for row := range rows {
		rowOff := row * cols
		for col := range cols {
			id := rowOff + col
			c := cost[id]
			if c == unreach {
				continue
			}
			var mask uint8
			best := unreach
			bestStep := -1
			for i := range 8 {
				st := fieldSteps[i]
				if !f.canStepWithEnter(enter, col, row, st) {
					continue
				}
				nc, nr := col+st.dc, row+st.dr
				ec, ok := edgeCost(eg, col, row, nc, nr)
				if !ok {
					continue
				}
				mask |= 1 << uint(i)
				if c == 0 || i >= n {
					continue
				}
				nid := nr*cols + nc
				v := cost[nid]
				if v == unreach || v >= c {
					continue
				}
				if tv := v + float32(st.dist*ec); tv < best {
					best = tv
					bestStep = i
				}
			}
			edgeMask[id] = mask
			if bestStep >= 0 {
				dir[id] = uint8(bestStep + 1)
			}
		}
	}
}

func stepBitForOffset(dc, dr int) uint8 {
	switch dc {
	case 0:
		if dr == -1 {
			return 1 << 0
		}
		if dr == 1 {
			return 1 << 2
		}
	case 1:
		switch dr {
		case 0:
			return 1 << 1
		case -1:
			return 1 << 4
		case 1:
			return 1 << 5
		}
	case -1:
		switch dr {
		case 0:
			return 1 << 3
		case 1:
			return 1 << 6
		case -1:
			return 1 << 7
		}
	}
	return 0
}

func edgeCost(eg pathfind.EdgeCostGrid, fromCol, fromRow, toCol, toRow int) (float32, bool) {
	c := eg.EdgeCost(fromCol, fromRow, toCol, toRow)
	if c < 0 || math.IsInf(c, 0) || math.IsNaN(c) {
		return 0, false
	}
	if c < 1 {
		return 1, true
	}
	return float32(c), true
}

// canStepWithEnter reports whether a unit can move between (c, r) and its neighbor in direction st: the neighbor is in the grid and walkable, and a diagonal move does not cut the corner of a blocked cell.
func (f *FlowField) canStepWithEnter(enter []float32, c, r int, st fieldStep) bool {
	nc, nr := c+st.dc, r+st.dr
	if !f.inBounds(nc, nr) || enter[nr*f.cols+nc] == Unreachable {
		return false
	}
	return !st.diag || enter[r*f.cols+nc] != Unreachable && enter[nr*f.cols+c] != Unreachable
}

// buildDirections points every reachable non-goal cell at the neighbor its cheapest path steps into, as a unit vector in world space.
func (f *FlowField) buildDirections(n int, enter []float32) {
	cols, rows := f.cols, f.rows
	workers := runtime.GOMAXPROCS(0)
	if workers > 1 && cols*rows >= 32768 && rows >= 8 {
		if workers > 8 {
			workers = 8
		}
		if workers > rows {
			workers = rows
		}
		var wg sync.WaitGroup
		wg.Add(workers - 1)
		rowsPer := rows / workers
		rem := rows % workers
		rStart := 0
		for w := range workers {
			cnt := rowsPer
			if w < rem {
				cnt++
			}
			y0, y1 := rStart, rStart+cnt
			rStart = y1
			if w == workers-1 {
				f.buildDirectionsRows(n, enter, y0, y1)
			} else {
				go func(a, b int) {
					defer wg.Done()
					f.buildDirectionsRows(n, enter, a, b)
				}(y0, y1)
			}
		}
		wg.Wait()
		return
	}
	f.buildDirectionsRows(n, enter, 0, rows)
}

func (f *FlowField) buildDirectionsRows(n int, enter []float32, rowStart, rowEnd int) {
	cols, rows := f.cols, f.rows
	cost := f.cost
	dir := f.dir
	unreach := Unreachable
	const sqrt2 = float32(math.Sqrt2)
	diag := n == 8
	for row := rowStart; row < rowEnd; row++ {
		rowOff := row * cols
		interiorRow := row > 0 && row+1 < rows
		for col := range cols {
			id := rowOff + col
			c := cost[id]
			if c == 0 || c == unreach {
				continue
			}
			best := unreach
			bestStep := -1
			if interiorRow && col > 0 && col+1 < cols {
				uID := id - cols
				uE := enter[uID]
				okU := uE != unreach
				if okU {
					if v := cost[uID]; v < c {
						if tv := v + uE; tv < best {
							best, bestStep = tv, 0
						}
					}
				}
				rID := id + 1
				rE := enter[rID]
				okR := rE != unreach
				if okR {
					if v := cost[rID]; v < c {
						if tv := v + rE; tv < best {
							best, bestStep = tv, 1
						}
					}
				}
				dID := id + cols
				dE := enter[dID]
				okD := dE != unreach
				if okD {
					if v := cost[dID]; v < c {
						if tv := v + dE; tv < best {
							best, bestStep = tv, 2
						}
					}
				}
				lID := id - 1
				lE := enter[lID]
				okL := lE != unreach
				if okL {
					if v := cost[lID]; v < c {
						if tv := v + lE; tv < best {
							best, bestStep = tv, 3
						}
					}
				}
				if diag {
					if okU && okR {
						nid := uID + 1
						if ne := enter[nid]; ne != unreach {
							if v := cost[nid]; v < c {
								if tv := v + float32(sqrt2*ne); tv < best {
									best, bestStep = tv, 4
								}
							}
						}
					}
					if okD && okR {
						nid := dID + 1
						if ne := enter[nid]; ne != unreach {
							if v := cost[nid]; v < c {
								if tv := v + float32(sqrt2*ne); tv < best {
									best, bestStep = tv, 5
								}
							}
						}
					}
					if okD && okL {
						nid := dID - 1
						if ne := enter[nid]; ne != unreach {
							if v := cost[nid]; v < c {
								if tv := v + float32(sqrt2*ne); tv < best {
									best, bestStep = tv, 6
								}
							}
						}
					}
					if okU && okL {
						nid := uID - 1
						if ne := enter[nid]; ne != unreach {
							if v := cost[nid]; v < c {
								if tv := v + float32(sqrt2*ne); tv < best {
									best, bestStep = tv, 7
								}
							}
						}
					}
				}
			} else {
				for i := range n {
					st := fieldSteps[i]
					if !f.canStepWithEnter(enter, col, row, st) {
						continue
					}
					nid := (row+st.dr)*cols + col + st.dc
					v := cost[nid]
					if v == unreach || v >= c {
						continue
					}
					if v += float32(st.dist * enter[nid]); v < best {
						best = v
						bestStep = i
					}
				}
			}
			if bestStep >= 0 {
				dir[id] = uint8(bestStep + 1)
			}
		}
	}
}

const invSqrt2 = float32(1 / math.Sqrt2)

var fieldDirs = [8]math2d.Vec2{
	{X: 0, Y: -1},
	{X: 1, Y: 0},
	{X: 0, Y: 1},
	{X: -1, Y: 0},
	{X: invSqrt2, Y: -invSqrt2},
	{X: invSqrt2, Y: invSqrt2},
	{X: -invSqrt2, Y: invSqrt2},
	{X: -invSqrt2, Y: -invSqrt2},
}

type fieldStep struct {
	dc, dr int
	dist   float32
	diag   bool
}

// fieldSteps is the fixed neighbor order that makes integration and tie-breaking deterministic: the cardinal directions first, then the diagonals.
var fieldSteps = [8]fieldStep{
	{0, -1, 1, false},
	{1, 0, 1, false},
	{0, 1, 1, false},
	{-1, 0, 1, false},
	{1, -1, math.Sqrt2, true},
	{1, 1, math.Sqrt2, true},
	{-1, 1, math.Sqrt2, true},
	{-1, -1, math.Sqrt2, true},
}

func moveCost(g pathfind.CostGrid, col, row int) float32 {
	c := g.MoveCost(col, row)
	if !(c > 0) || math.IsInf(c, 0) {
		return 1
	}
	return float32(c)
}

func (f *FlowField) resize(cols, rows int) {
	f.cols, f.rows = cols, rows
	n := cols * rows
	if cap(f.cost) < n {
		f.cost = make([]float32, n)
		f.dir = make([]uint8, n)
	}
	f.cost = f.cost[:n]
	f.dir = f.dir[:n]
}

func (f *FlowField) dirVecAt(id int) math2d.Vec2 {
	d := f.dir[id]
	if d == 0 {
		return math2d.Vec2{}
	}
	return fieldDirs[d-1]
}

func (f *FlowField) inBounds(col, row int) bool {
	return col >= 0 && col < f.cols && row >= 0 && row < f.rows
}

// Size returns the field's width in columns and height in rows, those of the grid it was last built on.
func (f *FlowField) Size() (cols, rows int) { return f.cols, f.rows }

// Goals returns the in-bounds walkable goal cells of the last Build, in the order given, without duplicates. The slice is the field's own and changes on the next Build.
func (f *FlowField) Goals() []pathfind.Cell { return f.goals }

// Cost returns the integration cost from (col, row) to the nearest goal, 0 on a goal and Unreachable for a cell outside the grid or with no path.
func (f *FlowField) Cost(col, row int) float32 {
	if !f.inBounds(col, row) {
		return Unreachable
	}
	return f.cost[row*f.cols+col]
}

// Reachable reports whether a goal can be reached from (col, row).
func (f *FlowField) Reachable(col, row int) bool { return f.Cost(col, row) != Unreachable }

// Direction returns the unit vector a unit in (col, row) moves along, or the zero vector on a goal, on an unreachable cell and outside the grid.
func (f *FlowField) Direction(col, row int) math2d.Vec2 {
	if !f.inBounds(col, row) {
		return math2d.Vec2{}
	}
	return f.dirVecAt(row*f.cols + col)
}

func (f *FlowField) cellSize() float32 {
	return validCellSize(f.CellSize)
}

func validCellSize(s float32) float32 {
	if !(s > 0) || math.IsInf(float64(s), 0) {
		return 1
	}
	return s
}

// CellAt returns the cell holding world position p and whether it is inside the grid.
func (f *FlowField) CellAt(p math2d.Vec2) (pathfind.Cell, bool) {
	return cellAt(p, f.Origin, f.cellSize(), f.cols, f.rows)
}

// CellCenter returns the world position of the center of cell c.
func (f *FlowField) CellCenter(c pathfind.Cell) math2d.Vec2 {
	return cellCenter(c, f.Origin, f.cellSize())
}

func cellAt(p, origin math2d.Vec2, size float32, cols, rows int) (pathfind.Cell, bool) {
	x := float64((p.X - origin.X) / size)
	y := float64((p.Y - origin.Y) / size)
	if math.IsNaN(x) || math.IsNaN(y) {
		return pathfind.Cell{}, false
	}
	fx, fy := math.Floor(x), math.Floor(y)
	if fx < 0 || fy < 0 || fx >= float64(cols) || fy >= float64(rows) {
		return pathfind.Cell{Col: int(max(min(fx, float64(cols)), -1)), Row: int(max(min(fy, float64(rows)), -1))}, false
	}
	return pathfind.Cell{Col: int(fx), Row: int(fy)}, true
}

func cellCenter(c pathfind.Cell, origin math2d.Vec2, size float32) math2d.Vec2 {
	return math2d.Vec2{X: origin.X + float32((float32(c.Col)+0.5)*size), Y: origin.Y + float32((float32(c.Row)+0.5)*size)}
}

// Sample returns the direction a unit at world position p moves along, blended bilinearly from the four cells around p so that units turn smoothly instead of in 45-degree steps. Only reachable cells take part in the blend, so a unit beside a wall is not pulled into it. ok is false when p is outside the grid or no reachable cell is near it; on a goal cell the direction is the zero vector and ok is true.
func (f *FlowField) Sample(p math2d.Vec2) (dir math2d.Vec2, ok bool) {
	c, in := f.CellAt(p)
	if !in || f.cost[c.Row*f.cols+c.Col] == Unreachable {
		return math2d.Vec2{}, false
	}
	if f.cost[c.Row*f.cols+c.Col] == 0 {
		return math2d.Vec2{}, true
	}
	size := f.cellSize()
	gx := (p.X-f.Origin.X)/size - 0.5
	gy := (p.Y-f.Origin.Y)/size - 0.5
	x0 := int(math.Floor(float64(gx)))
	y0 := int(math.Floor(float64(gy)))
	tx := gx - float32(x0)
	ty := gy - float32(y0)
	var mask uint8
	hasMask := len(f.edgeMask) == f.cols*f.rows
	if hasMask {
		mask = f.edgeMask[c.Row*f.cols+c.Col]
	}
	var sum math2d.Vec2
	var weight float32
	for _, s := range [4]struct {
		dc, dr int
		w      float32
	}{
		{0, 0, (1 - tx) * (1 - ty)},
		{1, 0, tx * (1 - ty)},
		{0, 1, (1 - tx) * ty},
		{1, 1, tx * ty},
	} {
		col, row := x0+s.dc, y0+s.dr
		if s.w <= 0 || !f.inBounds(col, row) {
			continue
		}
		if hasMask && (col != c.Col || row != c.Row) && mask&stepBitForOffset(col-c.Col, row-c.Row) == 0 {
			continue
		}
		id := row*f.cols + col
		if f.cost[id] == Unreachable || f.cost[id] == 0 {
			continue
		}
		sum = sum.Add(f.dirVecAt(id).Scale(s.w))
		weight += s.w
	}
	if weight <= 0 || sum.LenSq() < 1e-12 {
		return f.dirVecAt(c.Row*f.cols + c.Col), true
	}
	return sum.Normalize(), true
}

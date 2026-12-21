package spatial

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo-game/pkg/spatial/internal/spatialcore"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	defaultSpatialCellSize = 64
	initialCellTableSize   = 64
)

type cellSlot struct {
	key   uint64
	head  int32
	epoch uint32
}

type cellNode struct {
	entry int32
	next  int32
}

func packCellKey(cx, cy int32) uint64 {
	return uint64(uint32(cx)) | (uint64(uint32(cy)) << 32)
}

func hashCellKey(key uint64) uint64 {
	h := key ^ (key >> 30)
	h *= 0xbf58476d1ce4e5b9
	h ^= h >> 27
	h *= 0x94d049bb133111eb
	h ^= h >> 31
	return h
}

type spatialEntry[ID comparable] struct {
	id         ID
	bounds     core.Bounds
	minX, maxX int32
	minY, maxY int32
	queryVisit uint64
	pairVisit  uint64
	order      uint64
	empty      bool
	alive      bool
}

// Hash is a uniform 2D grid broad-phase index for fast area queries,
// point queries, and collision pair generation.
//
// Clear retains all internal tables and node buffers so per-frame rebuilds (Clear + Insert + Query) run with 0 allocations in steady state.
//
// Results are deterministic and never depend on Go map iteration. Query and QueryCircle visit the cells an area covers in row-major order (y, then x) and report each item once, at the first cell that lists it. Within a cell, items come in the order they entered it: Insert order, with an item that Update moves to other cells placed after the items already there. Remove keeps the order of the rest. QueryPoint reads a single cell in that order, and QueryPairs uses it for the second item of each pair.
type Hash[ID comparable] struct {
	cellSize   float32
	cellSize64 float64
	cellTable  []cellSlot
	// cellTail holds the last node of the list in the cellTable slot with the same index, so entries are appended and a cell lists them in the order they entered it. Only Insert, Update, Remove and rehashing touch it, which keeps it out of the query path.
	cellTail   []int32
	cellMask   uint64
	cellEpoch  uint32
	cellUsed   int
	cellActive int
	nodes      []cellNode
	freeNode   int32

	idToIndex   map[ID]int32
	entries     []spatialEntry[ID]
	freeEntries []int32
	count       int

	queryGen       uint64
	pairGen        uint64
	nextOrder      uint64
	nearestScratch []nearestCandidate
	rayScratch     []spatialcore.RayCandidate
	polyScratch    []spatialcore.PolyAxis

	occMinX, occMaxX int32
	occMinY, occMaxY int32
	hasOccupied      bool
	hasClamped       bool
}

// NewHash returns a Hash with uniform square cells of cellSize
// points. If cellSize <= 0 or non-finite, it defaults to 64.
func NewHash[ID comparable](cellSize float32) *Hash[ID] {
	cs := float64(cellSize)
	if !(cs > 0) || math.IsInf(cs, 0) {
		cellSize = defaultSpatialCellSize
		cs = defaultSpatialCellSize
	}
	return &Hash[ID]{
		cellSize:   cellSize,
		cellSize64: cs,
		cellEpoch:  1,
		freeNode:   -1,
		idToIndex:  make(map[ID]int32),
	}
}

// CellSize returns the grid cell width and height in points.
func (sh *Hash[ID]) CellSize() float32 { return sh.cellSize }

// Len returns the number of items currently stored in the spatial hash.
func (sh *Hash[ID]) Len() int { return sh.count }

// Clear removes all items from the spatial hash while keeping all internal
// table and node capacities for zero-allocation reuse on subsequent frames.
func (sh *Hash[ID]) Clear() {
	sh.cellEpoch++
	if sh.cellEpoch == 0 {
		for i := range sh.cellTable {
			sh.cellTable[i].epoch = 0
		}
		sh.cellEpoch = 1
	}
	sh.cellUsed = 0
	sh.cellActive = 0
	sh.nodes = sh.nodes[:0]
	sh.freeNode = -1
	clear(sh.idToIndex)
	clear(sh.entries)
	sh.entries = sh.entries[:0]
	sh.freeEntries = sh.freeEntries[:0]
	sh.count = 0
	sh.nextOrder = 0
	sh.occMinX, sh.occMaxX = 0, 0
	sh.occMinY, sh.occMaxY = 0, 0
	sh.hasOccupied = false
	sh.hasClamped = false
}

// Insert adds id with bounds to the spatial hash. If id is already present,
// its bounds are updated in place.
func (sh *Hash[ID]) Insert(id ID, bounds core.Bounds) {
	if _, exists := sh.idToIndex[id]; exists {
		sh.Update(id, bounds)
		return
	}

	var eIdx int32
	if n := len(sh.freeEntries); n > 0 {
		eIdx = sh.freeEntries[n-1]
		sh.freeEntries = sh.freeEntries[:n-1]
	} else {
		eIdx = int32(len(sh.entries))
		sh.entries = append(sh.entries, spatialEntry[ID]{})
	}

	minX, maxX, minY, maxY, ok := sh.boundsCells(bounds)
	sh.entries[eIdx] = spatialEntry[ID]{
		id:     id,
		bounds: bounds,
		minX:   minX,
		maxX:   maxX,
		minY:   minY,
		maxY:   maxY,
		order:  sh.nextOrder,
		empty:  !ok,
		alive:  true,
	}
	sh.idToIndex[id] = eIdx
	sh.count++
	sh.nextOrder++

	if ok {
		sh.addToCells(eIdx, minX, maxX, minY, maxY)
	}
}

// Remove deletes id from the spatial hash. Removing an absent id is a no-op.
func (sh *Hash[ID]) Remove(id ID) {
	eIdx, exists := sh.idToIndex[id]
	if !exists {
		return
	}
	e := &sh.entries[eIdx]
	if !e.empty {
		sh.removeFromCells(eIdx, e.minX, e.maxX, e.minY, e.maxY)
	}
	var zeroID ID
	*e = spatialEntry[ID]{id: zeroID}
	delete(sh.idToIndex, id)
	sh.freeEntries = append(sh.freeEntries, eIdx)
	sh.count--
}

// Update changes the bounds associated with id. If id is not yet in the
// spatial hash, Update inserts it. When the item stays within the same grid
// cells, Update completes in O(1) without touching any buckets.
func (sh *Hash[ID]) Update(id ID, bounds core.Bounds) {
	eIdx, exists := sh.idToIndex[id]
	if !exists {
		sh.Insert(id, bounds)
		return
	}
	e := &sh.entries[eIdx]
	minX, maxX, minY, maxY, ok := sh.boundsCells(bounds)

	if !e.empty && ok && minX == e.minX && maxX == e.maxX && minY == e.minY && maxY == e.maxY {
		e.bounds = bounds
		return
	}
	if !e.empty {
		sh.removeFromCells(eIdx, e.minX, e.maxX, e.minY, e.maxY)
	}
	e.bounds = bounds
	e.minX, e.maxX, e.minY, e.maxY = minX, maxX, minY, maxY
	e.empty = !ok
	if ok {
		sh.addToCells(eIdx, minX, maxX, minY, maxY)
	}
}

// Query appends all IDs whose bounds intersect area to out and returns the extended slice. IDs come in cell order and, within a cell, in the order items entered it (see Hash); an item spanning several cells is reported once. Pass out[:0] to reuse a buffer across frames with 0 allocations.
func (sh *Hash[ID]) Query(area core.Bounds, out []ID) []ID {
	if sh.count == 0 {
		return out
	}
	minX, maxX, minY, maxY, ok := sh.boundsCells(area)
	if !ok {
		return out
	}
	gen := sh.nextQueryVisit()
	for cy := int64(minY); cy <= int64(maxY); cy++ {
		for cx := int64(minX); cx <= int64(maxX); cx++ {
			for nIdx := sh.cellHead(int32(cx), int32(cy)); nIdx != -1; nIdx = sh.nodes[nIdx].next {
				e := &sh.entries[sh.nodes[nIdx].entry]
				if e.queryVisit == gen {
					continue
				}
				e.queryVisit = gen
				if Intersects(e.bounds, area) {
					out = append(out, e.id)
				}
			}
		}
	}
	return out
}

// QueryPoint appends all IDs whose bounds contain p to out and returns the extended slice, in the order the items entered p's cell (see Hash).
func (sh *Hash[ID]) QueryPoint(p core.Point, out []ID) []ID {
	if sh.count == 0 || !isFinitePoint(p) {
		return out
	}
	cx := clampInt32(math.Floor(float64(p.X) / sh.cellSize64))
	cy := clampInt32(math.Floor(float64(p.Y) / sh.cellSize64))
	for nIdx := sh.cellHead(cx, cy); nIdx != -1; nIdx = sh.nodes[nIdx].next {
		e := &sh.entries[sh.nodes[nIdx].entry]
		if e.bounds.Contains(p) {
			out = append(out, e.id)
		}
	}
	return out
}

// QueryCircle appends all IDs whose bounds intersect the circle centered at center with radius. Results follow the same cell and within-cell order as Query.
func (sh *Hash[ID]) QueryCircle(center core.Point, radius float32, out []ID) []ID {
	if sh.count == 0 || !isFinitePoint(center) || !isFiniteFloat(radius) || radius < 0 {
		return out
	}
	area := core.Bounds{Origin: core.Point{X: center.X - core.Points(radius), Y: center.Y - core.Points(radius)}, Size: core.Size{Width: core.Points(radius * 2), Height: core.Points(radius * 2)}}
	minX, maxX, minY, maxY, ok := sh.boundsCells(area)
	if !ok {
		return out
	}
	gen := sh.nextQueryVisit()
	r2 := float64(radius) * float64(radius)
	for cy := int64(minY); cy <= int64(maxY); cy++ {
		for cx := int64(minX); cx <= int64(maxX); cx++ {
			for nIdx := sh.cellHead(int32(cx), int32(cy)); nIdx != -1; nIdx = sh.nodes[nIdx].next {
				e := &sh.entries[sh.nodes[nIdx].entry]
				if e.queryVisit == gen {
					continue
				}
				e.queryVisit = gen
				if circleIntersectsBounds(center, r2, e.bounds) {
					out = append(out, e.id)
				}
			}
		}
	}
	return out
}

func circleIntersectsBounds(center core.Point, radiusSquared float64, b core.Bounds) bool {
	minX, minY := float64(b.Origin.X), float64(b.Origin.Y)
	maxX, maxY := minX+float64(b.Size.Width), minY+float64(b.Size.Height)
	x, y := float64(center.X), float64(center.Y)
	if x < minX {
		x = minX
	} else if x > maxX {
		x = maxX
	}
	if y < minY {
		y = minY
	} else if y > maxY {
		y = maxY
	}
	dx, dy := x-float64(center.X), y-float64(center.Y)
	return detmath.MulAdd64(dx, dx, float64(dy*dy)) <= radiusSquared
}

func isFiniteFloat(v float32) bool { return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0) }

// QueryPairs invokes fn once for every unordered pair (a, b) of distinct intersecting items in the spatial hash, without duplicates and with zero allocations. a runs over the items in storage order, which is Insert order until Remove frees a slot that a later Insert reuses; b, always stored after a, runs over a's cells in row-major order and, within a cell, in the order items entered it (see Hash). Callers must not mutate the spatial hash during fn.
func (sh *Hash[ID]) QueryPairs(fn func(a, b ID)) {
	if fn == nil || sh.count < 2 {
		return
	}
	n := int32(len(sh.entries))
	for i := int32(0); i < n; i++ {
		ea := &sh.entries[i]
		if !ea.alive || ea.empty {
			continue
		}
		gen := sh.nextPairVisit()
		for cy := int64(ea.minY); cy <= int64(ea.maxY); cy++ {
			for cx := int64(ea.minX); cx <= int64(ea.maxX); cx++ {
				for nIdx := sh.cellHead(int32(cx), int32(cy)); nIdx != -1; nIdx = sh.nodes[nIdx].next {
					j := sh.nodes[nIdx].entry
					if j <= i {
						continue
					}
					eb := &sh.entries[j]
					if eb.pairVisit == gen {
						continue
					}
					eb.pairVisit = gen
					if Intersects(ea.bounds, eb.bounds) {
						fn(ea.id, eb.id)
					}
				}
			}
		}
	}
}

func (sh *Hash[ID]) cellHead(cx, cy int32) int32 {
	if len(sh.cellTable) == 0 {
		return -1
	}
	key := packCellKey(cx, cy)
	mask := sh.cellMask
	epoch := sh.cellEpoch
	idx := hashCellKey(key) & mask
	for {
		s := &sh.cellTable[idx]
		if s.epoch != epoch {
			return -1
		}
		if s.key == key {
			return s.head
		}
		idx = (idx + 1) & mask
	}
}

func (sh *Hash[ID]) rehashCellTable(minSize int) {
	size := initialCellTableSize
	for size < minSize {
		size <<= 1
	}
	old := sh.cellTable
	oldEpoch := sh.cellEpoch
	table := make([]cellSlot, size)
	tails := make([]int32, size)
	mask := uint64(size - 1)
	used := 0
	for i := range old {
		if old[i].epoch == oldEpoch && old[i].head != -1 {
			idx := hashCellKey(old[i].key) & mask
			for table[idx].epoch == 1 {
				idx = (idx + 1) & mask
			}
			table[idx] = cellSlot{
				key:   old[i].key,
				head:  old[i].head,
				epoch: 1,
			}
			tails[idx] = sh.cellTail[i]
			used++
		}
	}
	sh.cellTable = table
	sh.cellTail = tails
	sh.cellMask = mask
	sh.cellEpoch = 1
	sh.cellUsed = used
	sh.cellActive = used
}

func (sh *Hash[ID]) allocNode(eIdx, next int32) int32 {
	if sh.freeNode != -1 {
		idx := sh.freeNode
		sh.freeNode = sh.nodes[idx].next
		sh.nodes[idx] = cellNode{entry: eIdx, next: next}
		return idx
	}
	idx := int32(len(sh.nodes))
	sh.nodes = append(sh.nodes, cellNode{entry: eIdx, next: next})
	return idx
}

func (sh *Hash[ID]) addToCells(eIdx int32, minX, maxX, minY, maxY int32) {
	if minX == math.MinInt32 || maxX == math.MaxInt32 || minY == math.MinInt32 || maxY == math.MaxInt32 {
		sh.hasClamped = true
	}
	if !sh.hasOccupied {
		sh.occMinX, sh.occMaxX = minX, maxX
		sh.occMinY, sh.occMaxY = minY, maxY
		sh.hasOccupied = true
	} else {
		sh.occMinX = min(sh.occMinX, minX)
		sh.occMaxX = max(sh.occMaxX, maxX)
		sh.occMinY = min(sh.occMinY, minY)
		sh.occMaxY = max(sh.occMaxY, maxY)
	}
	if len(sh.cellTable) == 0 {
		sh.rehashCellTable(initialCellTableSize)
	}
	for cy := int64(minY); cy <= int64(maxY); cy++ {
		for cx := int64(minX); cx <= int64(maxX); cx++ {
			if (sh.cellUsed+1)*2 > len(sh.cellTable) {
				targetSize := len(sh.cellTable)
				if (sh.cellActive+1)*4 >= targetSize {
					targetSize <<= 1
				}
				sh.rehashCellTable(targetSize)
			}
			key := packCellKey(int32(cx), int32(cy))
			mask := sh.cellMask
			epoch := sh.cellEpoch
			idx := hashCellKey(key) & mask
			for {
				s := &sh.cellTable[idx]
				if s.epoch != epoch {
					s.key = key
					s.epoch = epoch
					s.head = sh.allocNode(eIdx, -1)
					sh.cellTail[idx] = s.head
					sh.cellUsed++
					sh.cellActive++
					break
				}
				if s.key == key {
					n := sh.allocNode(eIdx, -1)
					if s.head == -1 {
						s.head = n
						sh.cellActive++
					} else {
						sh.nodes[sh.cellTail[idx]].next = n
					}
					sh.cellTail[idx] = n
					break
				}
				idx = (idx + 1) & mask
			}
		}
	}
}

func (sh *Hash[ID]) removeFromCells(eIdx int32, minX, maxX, minY, maxY int32) {
	if len(sh.cellTable) == 0 {
		return
	}
	mask := sh.cellMask
	epoch := sh.cellEpoch
	for cy := int64(minY); cy <= int64(maxY); cy++ {
		for cx := int64(minX); cx <= int64(maxX); cx++ {
			key := packCellKey(int32(cx), int32(cy))
			idx := hashCellKey(key) & mask
			for {
				s := &sh.cellTable[idx]
				if s.epoch != epoch {
					break
				}
				if s.key == key {
					prev := int32(-1)
					for cur := s.head; cur != -1; cur = sh.nodes[cur].next {
						if sh.nodes[cur].entry == eIdx {
							if prev == -1 {
								s.head = sh.nodes[cur].next
								if s.head == -1 {
									sh.cellActive--
								}
							} else {
								sh.nodes[prev].next = sh.nodes[cur].next
							}
							if sh.cellTail[idx] == cur {
								sh.cellTail[idx] = prev
							}
							sh.nodes[cur].next = sh.freeNode
							sh.freeNode = cur
							break
						}
						prev = cur
					}
					break
				}
				idx = (idx + 1) & mask
			}
		}
	}
}

func (sh *Hash[ID]) boundsCells(b core.Bounds) (minX, maxX, minY, maxY int32, ok bool) {
	if !validNonEmptyBounds(b) {
		return 0, 0, 0, 0, false
	}
	minX = clampInt32(math.Floor(float64(b.Origin.X) / sh.cellSize64))
	maxX = clampInt32(math.Floor(float64(b.Origin.X+b.Size.Width) / sh.cellSize64))
	minY = clampInt32(math.Floor(float64(b.Origin.Y) / sh.cellSize64))
	maxY = clampInt32(math.Floor(float64(b.Origin.Y+b.Size.Height) / sh.cellSize64))
	return minX, maxX, minY, maxY, true
}

func (sh *Hash[ID]) nextQueryVisit() uint64 {
	sh.queryGen++
	if sh.queryGen == 0 {
		for i := range sh.entries {
			sh.entries[i].queryVisit = 0
		}
		sh.queryGen = 1
	}
	return sh.queryGen
}

func (sh *Hash[ID]) nextPairVisit() uint64 {
	sh.pairGen++
	if sh.pairGen == 0 {
		for i := range sh.entries {
			sh.entries[i].pairVisit = 0
		}
		sh.pairGen = 1
	}
	return sh.pairGen
}

func validNonEmptyBounds(b core.Bounds) bool {
	if !(b.Size.Width > 0 && b.Size.Height > 0) {
		return false
	}
	x0 := float64(b.Origin.X)
	y0 := float64(b.Origin.Y)
	x1 := float64(b.Origin.X + b.Size.Width)
	y1 := float64(b.Origin.Y + b.Size.Height)
	return !math.IsNaN(x0) && !math.IsInf(x0, 0) &&
		!math.IsNaN(y0) && !math.IsInf(y0, 0) &&
		!math.IsNaN(x1) && !math.IsInf(x1, 0) &&
		!math.IsNaN(y1) && !math.IsInf(y1, 0)
}

func isFinitePoint(p core.Point) bool {
	x, y := float64(p.X), float64(p.Y)
	return !math.IsNaN(x) && !math.IsInf(x, 0) && !math.IsNaN(y) && !math.IsInf(y, 0)
}

func clampInt32(v float64) int32 {
	if v < math.MinInt32 {
		return math.MinInt32
	}
	if v > math.MaxInt32 {
		return math.MaxInt32
	}
	return int32(v)
}

func cellsExceed32(minX, maxX, minY, maxY int32, limit int) bool {
	if limit <= 0 {
		return true
	}
	dx := uint64(int64(maxX) - int64(minX))
	dy := uint64(int64(maxY) - int64(minY))
	uLimit := uint64(limit)
	if dx >= uLimit || dy >= uLimit {
		return true
	}
	return (dx + 1) > uLimit/(dy+1)
}

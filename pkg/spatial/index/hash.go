package index

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo-game/pkg/spatial/internal/spatialcore"
)

const (
	defaultSpatialCellSize = 64
	initialBucketCap       = 8
	minCellCoord           = math.MinInt64 + 1
	maxCellCoord           = math.MaxInt64 - 1
	minInt64Float          = -0x1p63 // exact float64 value of math.MinInt64
	maxInt64Float          = 0x1p63  // smallest float64 greater than math.MaxInt64
)

type cellKey struct {
	x, y int64
}

type spatialEntry[ID comparable] struct {
	id         ID
	bounds     Bounds
	minX, maxX int64
	minY, maxY int64
	queryVisit uint64
	pairVisit  uint64
	order      uint64
	empty      bool
	alive      bool
}

// Hash is a uniform 2D grid broad-phase index for fast area queries,
// point queries, and collision pair generation.
//
// Clear retains all bucket slices and map tables so per-frame rebuilds
// (Clear + Insert + Query) run with 0 allocations in steady state. Query and
// QueryPairs iterate cells in deterministic row-major order without iterating
// over Go maps, deduplicating multi-cell entries via generation counters.
type Hash[ID comparable] struct {
	cellSize     float64
	cellToBucket map[cellKey]int32
	buckets      [][]int32
	usedBuckets  int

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

	occMinX, occMaxX int64
	occMinY, occMaxY int64
	hasOccupied      bool
	hasClamped       bool
}

// NewHash returns a Hash with uniform square cells of cellSize
// units. If cellSize <= 0 or non-finite, it defaults to 64.
func NewHash[ID comparable](cellSize float64) *Hash[ID] {
	if !(cellSize > 0) || math.IsInf(cellSize, 0) {
		cellSize = defaultSpatialCellSize
	}
	return &Hash[ID]{
		cellSize:     cellSize,
		cellToBucket: make(map[cellKey]int32),
		idToIndex:    make(map[ID]int32),
	}
}

// CellSize returns the grid cell width and height in points.
func (sh *Hash[ID]) CellSize() float64 { return sh.cellSize }

// Len returns the number of items currently stored in the spatial hash.
func (sh *Hash[ID]) Len() int { return sh.count }

// Clear removes all items from the spatial hash while keeping all bucket slice
// capacities and internal map tables for zero-allocation reuse on subsequent
// frames.
func (sh *Hash[ID]) Clear() {
	for i := 0; i < sh.usedBuckets; i++ {
		sh.buckets[i] = sh.buckets[i][:0]
	}
	sh.usedBuckets = 0
	clear(sh.cellToBucket)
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
func (sh *Hash[ID]) Insert(id ID, bounds Bounds) {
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
func (sh *Hash[ID]) Update(id ID, bounds Bounds) {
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

// Query appends all IDs whose bounds intersect area to out and returns the
// extended slice. Multi-cell entries are reported once in deterministic order.
// Pass out[:0] to reuse a buffer across frames with 0 allocations.
func (sh *Hash[ID]) Query(area Bounds, out []ID) []ID {
	if sh.count == 0 {
		return out
	}
	minX, maxX, minY, maxY, ok := sh.boundsCells(area)
	if !ok {
		return out
	}
	if cellsExceed(minX, maxX, minY, maxY, len(sh.entries)) {
		for i := range sh.entries {
			e := &sh.entries[i]
			if e.alive && !e.empty && Intersects(e.bounds, area) {
				out = append(out, e.id)
			}
		}
		return out
	}
	gen := sh.nextQueryVisit()
	for cy := minY; cy <= maxY; cy++ {
		for cx := minX; cx <= maxX; cx++ {
			bIdx, exists := sh.cellToBucket[cellKey{cx, cy}]
			if !exists {
				continue
			}
			for _, eIdx := range sh.buckets[bIdx] {
				e := &sh.entries[eIdx]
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

// QueryPoint appends all IDs whose bounds contain p to out and returns the
// extended slice.
func (sh *Hash[ID]) QueryPoint(p Point, out []ID) []ID {
	if sh.count == 0 || !isFinitePoint(p) {
		return out
	}
	cx := clampInt64(math.Floor(p.X / sh.cellSize))
	cy := clampInt64(math.Floor(p.Y / sh.cellSize))
	bIdx, exists := sh.cellToBucket[cellKey{cx, cy}]
	if !exists {
		return out
	}
	for _, eIdx := range sh.buckets[bIdx] {
		e := &sh.entries[eIdx]
		if e.bounds.Contains(p) {
			out = append(out, e.id)
		}
	}
	return out
}

// QueryCircle appends all IDs whose bounds intersect the circle centered at
// center with radius. Results follow a deterministic order.
func (sh *Hash[ID]) QueryCircle(center Point, radius float64, out []ID) []ID {
	if sh.count == 0 || !isFinitePoint(center) || !isFiniteFloat(radius) || radius < 0 {
		return out
	}
	r2 := radius * radius
	minX := clampInt64(math.Floor((center.X - radius) / sh.cellSize))
	maxX := clampInt64(math.Floor((center.X + radius) / sh.cellSize))
	minY := clampInt64(math.Floor((center.Y - radius) / sh.cellSize))
	maxY := clampInt64(math.Floor((center.Y + radius) / sh.cellSize))
	if cellsExceed(minX, maxX, minY, maxY, len(sh.entries)) {
		for i := range sh.entries {
			e := &sh.entries[i]
			if e.alive && !e.empty && circleIntersectsBounds(center, r2, e.bounds) {
				out = append(out, e.id)
			}
		}
		return out
	}
	gen := sh.nextQueryVisit()
	for cy := minY; cy <= maxY; cy++ {
		for cx := minX; cx <= maxX; cx++ {
			bIdx, exists := sh.cellToBucket[cellKey{cx, cy}]
			if !exists {
				continue
			}
			for _, eIdx := range sh.buckets[bIdx] {
				e := &sh.entries[eIdx]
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

func circleIntersectsBounds(center Point, radiusSquared float64, b Bounds) bool {
	minX, minY := b.Origin.X, b.Origin.Y
	maxX, maxY := minX+b.Size.Width, minY+b.Size.Height
	x, y := center.X, center.Y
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
	dx, dy := x-center.X, y-center.Y
	return detmath.MulAdd64(dx, dx, float64(dy*dy)) <= radiusSquared
}

// QueryPairs invokes fn once for every unordered pair (a, b) of distinct
// intersecting items in the spatial hash, without duplicates and with zero
// allocations. Callers must not mutate the spatial hash during fn.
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
		for cy := ea.minY; cy <= ea.maxY; cy++ {
			for cx := ea.minX; cx <= ea.maxX; cx++ {
				bIdx, exists := sh.cellToBucket[cellKey{cx, cy}]
				if !exists {
					continue
				}
				for _, j := range sh.buckets[bIdx] {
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

func (sh *Hash[ID]) addToCells(eIdx int32, minX, maxX, minY, maxY int64) {
	if minX <= minRingCell || maxX >= maxRingCell || minY <= minRingCell || maxY >= maxRingCell {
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
	for cy := minY; cy <= maxY; cy++ {
		for cx := minX; cx <= maxX; cx++ {
			key := cellKey{cx, cy}
			bIdx, exists := sh.cellToBucket[key]
			if !exists {
				bIdx = int32(sh.usedBuckets)
				if sh.usedBuckets == len(sh.buckets) {
					sh.buckets = append(sh.buckets, make([]int32, 0, initialBucketCap))
				}
				sh.usedBuckets++
				sh.cellToBucket[key] = bIdx
			}
			sh.buckets[bIdx] = append(sh.buckets[bIdx], eIdx)
		}
	}
}

func (sh *Hash[ID]) removeFromCells(eIdx int32, minX, maxX, minY, maxY int64) {
	for cy := minY; cy <= maxY; cy++ {
		for cx := minX; cx <= maxX; cx++ {
			bIdx, exists := sh.cellToBucket[cellKey{cx, cy}]
			if !exists {
				continue
			}
			bucket := sh.buckets[bIdx]
			for i, v := range bucket {
				if v == eIdx {
					last := len(bucket) - 1
					bucket[i] = bucket[last]
					sh.buckets[bIdx] = bucket[:last]
					break
				}
			}
		}
	}
}

func (sh *Hash[ID]) boundsCells(b Bounds) (minX, maxX, minY, maxY int64, ok bool) {
	if !validNonEmptyBounds(b) {
		return 0, 0, 0, 0, false
	}
	minX = clampInt64(math.Floor(b.Origin.X / sh.cellSize))
	maxX = clampInt64(math.Floor((b.Origin.X + b.Size.Width) / sh.cellSize))
	minY = clampInt64(math.Floor(b.Origin.Y / sh.cellSize))
	maxY = clampInt64(math.Floor((b.Origin.Y + b.Size.Height) / sh.cellSize))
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

func cellsExceed(minX, maxX, minY, maxY int64, limit int) bool {
	if limit <= 0 {
		return true
	}
	dx := uint64(maxX) - uint64(minX)
	dy := uint64(maxY) - uint64(minY)
	uLimit := uint64(limit)
	if dx >= uLimit || dy >= uLimit {
		return true
	}
	return (dx + 1) > uLimit/(dy+1)
}

func clampInt64(v float64) int64 {
	if v <= minInt64Float {
		return minCellCoord
	}
	if v >= maxInt64Float {
		return maxCellCoord
	}
	return int64(v)
}

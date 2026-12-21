package rts

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
)

// SectorFlowField is a flow field integrated only across an active subset of square sectors (clusters),
// such as the cluster corridor produced by pathfind.HPA.FindClusters.
//
// On large maps, integrating only the corridor of traversed clusters avoids scanning the entire grid
// while providing the same constant-time Cost, Reachable, Direction, and smooth bilinear Sample queries
// as FlowField. Cells outside active sectors report Unreachable.
//
// A SectorFlowField reuses its internal buffers across Build calls and is not safe for concurrent use while building.
type SectorFlowField struct {
	// Origin is the world position of the top-left corner of cell (0, 0).
	Origin math2d.Vec2
	// CellSize is the width and height of a cell in world units; 0 or less, or a non-finite value, is treated as 1.
	CellSize float32
	// Diagonal allows 8-way movement, with diagonal steps costing sqrt(2) and never cutting the corner of a blocked cell;
	// false restricts movement to the 4 cardinal directions. NewSectorFlowField enables it.
	Diagonal bool

	cols, rows      int
	sectorSize      int
	sectorCols      int
	sectorRows      int
	sectorIndex     []int32 // sectorCols*sectorRows -> index in activeSectors, or -1 if inactive
	activeSectors   []pathfind.ClusterID
	goals           []pathfind.Cell
	cost            []float32
	enter           []float32
	vec             []math2d.Vec2
	edgeMask        []uint8
	radix           fieldRadixHeap
	clusterScratch  []pathfind.ClusterID
	expandedScratch []pathfind.ClusterID
}

// NewSectorFlowField returns an empty 8-way sector-limited flow field whose cells are cellSize world units wide, starting at origin.
func NewSectorFlowField(origin math2d.Vec2, cellSize float32) *SectorFlowField {
	return &SectorFlowField{Origin: origin, CellSize: cellSize, Diagonal: true}
}

// BuildAlongHPA queries hpa for the cluster corridor from start to goal, optionally expands it by padding rings of neighboring clusters
// (0 keeps the exact HPA* corridor), and integrates the flow field toward goal over those active sectors only.
//
// Because every step along the HPA* path stays inside the returned cluster corridor, start is guaranteed to be reachable from goal
// whenever hpa finds a path (provided f.Diagonal is compatible with hpa's movement rules).
func (f *SectorFlowField) BuildAlongHPA(hpa *pathfind.HPA, start, goal pathfind.Cell, padding int) bool {
	if hpa == nil || hpa.Grid() == nil {
		f.clearActive()
		return false
	}
	corridor, _, ok := hpa.FindClustersInto(f.clusterScratch[:0], start, goal)
	f.clusterScratch = corridor
	if !ok || len(corridor) == 0 {
		f.clearActive()
		return false
	}
	if padding <= 0 {
		return f.BuildSectors(hpa.Grid(), hpa.ClusterSize(), corridor, goal)
	}
	cc, cr := hpa.ClusterGridSize()
	exp := f.expandedScratch[:0]
	for _, cl := range corridor {
		minC := max(cl.Col-padding, 0)
		maxC := min(cl.Col+padding, cc-1)
		minR := max(cl.Row-padding, 0)
		maxR := min(cl.Row+padding, cr-1)
		for r := minR; r <= maxR; r++ {
			for c := minC; c <= maxC; c++ {
				exp = append(exp, pathfind.ClusterID{Col: c, Row: r})
			}
		}
	}
	f.expandedScratch = exp
	return f.BuildSectors(hpa.Grid(), hpa.ClusterSize(), exp, goal)
}

// BuildSectors integrates g toward goals restricting the search to cells inside the given sectorSize-by-sectorSize sectors.
//
// When g implements pathfind.EdgeCostGrid (taking precedence over pathfind.CostGrid, matching pathfind.AStar), EdgeCost prices each step and forbids transitions with negative, NaN, or infinite costs, and Sample skips stencil neighbors across forbidden edges. Duplicate and out-of-bounds sectors are ignored. Goals that are out of bounds, blocked, or outside active sectors are ignored. It reports whether at least one valid goal was seeded inside an active sector.
func (f *SectorFlowField) BuildSectors(g pathfind.Grid, sectorSize int, sectors []pathfind.ClusterID, goals ...pathfind.Cell) bool {
	f.clearActive()
	f.goals = f.goals[:0]
	if g == nil || sectorSize <= 0 {
		f.cols, f.rows = 0, 0
		return false
	}
	cols, rows := g.GridSize()
	if cols <= 0 || rows <= 0 {
		f.cols, f.rows = 0, 0
		return false
	}

	sCols := (cols + sectorSize - 1) / sectorSize
	sRows := (rows + sectorSize - 1) / sectorSize
	f.prepareGrid(cols, rows, sectorSize, sCols, sRows)

	// Deduplicate and sort active sectors in row-major order for deterministic layout.
	active := f.activeSectors[:0]
	for _, s := range sectors {
		if s.Col < 0 || s.Col >= sCols || s.Row < 0 || s.Row >= sRows {
			continue
		}
		idx := s.Row*sCols + s.Col
		if f.sectorIndex[idx] >= 0 {
			continue
		}
		f.sectorIndex[idx] = 0 // temporary visited mark
		active = append(active, s)
	}
	if len(active) == 0 {
		f.activeSectors = active
		return false
	}
	slices.SortFunc(active, func(a, b pathfind.ClusterID) int {
		if a.Row != b.Row {
			return a.Row - b.Row
		}
		return a.Col - b.Col
	})
	for i, s := range active {
		f.sectorIndex[s.Row*sCols+s.Col] = int32(i)
	}
	f.activeSectors = active

	area := sectorSize * sectorSize
	totalSlots := len(active) * area
	if cap(f.cost) < totalSlots {
		f.cost = make([]float32, totalSlots)
		f.enter = make([]float32, totalSlots)
		f.vec = make([]math2d.Vec2, totalSlots)
	}
	f.cost = f.cost[:totalSlots]
	f.enter = f.enter[:totalSlots]
	f.vec = f.vec[:totalSlots]

	// Read grid walkability and costs ONLY for cells inside active sectors.
	eg, hasEdge := g.(pathfind.EdgeCostGrid)
	cg, hasCost := g.(pathfind.CostGrid)
	for si, s := range active {
		base := si * area
		minC := s.Col * sectorSize
		maxC := min(minC+sectorSize, cols)
		minR := s.Row * sectorSize
		maxR := min(minR+sectorSize, rows)
		for r := minR; r < maxR; r++ {
			lr := r - minR
			rowOff := base + lr*sectorSize
			for c := minC; c < maxC; c++ {
				slot := rowOff + (c - minC)
				f.cost[slot] = Unreachable
				f.vec[slot] = math2d.Vec2{}
				switch {
				case !g.Walkable(c, r):
					f.enter[slot] = Unreachable
				case hasCost && !hasEdge:
					f.enter[slot] = moveCost(cg, c, r)
				default:
					f.enter[slot] = 1
				}
			}
		}
	}

	f.radix.reset()
	for _, c := range goals {
		slot, ok := f.cellSlot(c.Col, c.Row)
		if !ok || f.enter[slot] == Unreachable || f.cost[slot] == 0 {
			continue
		}
		f.cost[slot] = 0
		f.goals = append(f.goals, c)
		f.radix.push(int32(c.Row*cols+c.Col), 0)
	}
	if len(f.goals) == 0 {
		f.edgeMask = nil
		return false
	}

	const sqrt2 = float32(math.Sqrt2)
	diag := f.Diagonal
	cost := f.cost
	enter := f.enter
	unreach := Unreachable
	sSize := f.sectorSize
	sMax := sSize - 1
	n := 4
	if diag {
		n = 8
	}
	for f.radix.size > 0 {
		curID, curCost := f.radix.pop()
		id := int(curID)
		r := id / cols
		c := id - r*cols
		sc, sr := c/sSize, r/sSize
		lc, lr := c-sc*sSize, r-sr*sSize
		si := f.sectorIndex[sr*f.sectorCols+sc]
		curSlot := int(si)*area + lr*sSize + lc
		if curCost > cost[curSlot] {
			continue
		}
		if hasEdge {
			for i := range n {
				st := fieldSteps[i]
				nslot, ok := f.canStepSlot(c, r, st)
				if !ok {
					continue
				}
				nc, nr := c+st.dc, r+st.dr
				ec, ok := edgeCost(eg, nc, nr, c, r)
				if !ok {
					continue
				}
				if next := curCost + float32(st.dist*ec); next < cost[nslot] {
					cost[nslot] = next
					f.radix.push(int32(nr*cols+nc), next)
				}
			}
			continue
		}
		step := enter[curSlot]
		if lc > 0 && lc < sMax && lr > 0 && lr < sMax && c+1 < cols && r+1 < rows {
			// Fast path: all 8 neighbors lie inside the exact same active sector.
			cardNext := curCost + step
			uSlot := curSlot - sSize
			okU := enter[uSlot] != unreach
			if okU && cardNext < cost[uSlot] {
				cost[uSlot] = cardNext
				f.radix.push(int32(id-cols), cardNext)
			}
			rSlot := curSlot + 1
			okR := enter[rSlot] != unreach
			if okR && cardNext < cost[rSlot] {
				cost[rSlot] = cardNext
				f.radix.push(int32(id+1), cardNext)
			}
			dSlot := curSlot + sSize
			okD := enter[dSlot] != unreach
			if okD && cardNext < cost[dSlot] {
				cost[dSlot] = cardNext
				f.radix.push(int32(id+cols), cardNext)
			}
			lSlot := curSlot - 1
			okL := enter[lSlot] != unreach
			if okL && cardNext < cost[lSlot] {
				cost[lSlot] = cardNext
				f.radix.push(int32(id-1), cardNext)
			}
			if diag {
				diagNext := curCost + float32(sqrt2*step)
				if okU && okR {
					ns := uSlot + 1
					if enter[ns] != unreach && diagNext < cost[ns] {
						cost[ns] = diagNext
						f.radix.push(int32(id-cols+1), diagNext)
					}
				}
				if okD && okR {
					ns := dSlot + 1
					if enter[ns] != unreach && diagNext < cost[ns] {
						cost[ns] = diagNext
						f.radix.push(int32(id+cols+1), diagNext)
					}
				}
				if okD && okL {
					ns := dSlot - 1
					if enter[ns] != unreach && diagNext < cost[ns] {
						cost[ns] = diagNext
						f.radix.push(int32(id+cols-1), diagNext)
					}
				}
				if okU && okL {
					ns := uSlot - 1
					if enter[ns] != unreach && diagNext < cost[ns] {
						cost[ns] = diagNext
						f.radix.push(int32(id-cols-1), diagNext)
					}
				}
			}
			continue
		}
		for i := range n {
			st := fieldSteps[i]
			nslot, ok := f.canStepSlot(c, r, st)
			if !ok {
				continue
			}
			if next := curCost + float32(st.dist*step); next < cost[nslot] {
				cost[nslot] = next
				f.radix.push(int32((r+st.dr)*cols+(c+st.dc)), next)
			}
		}
	}

	if hasEdge {
		f.buildDirectionsEdge(n, eg)
		return true
	}
	f.edgeMask = nil
	f.buildDirections(n)
	return true
}

func (f *SectorFlowField) buildDirectionsEdge(n int, eg pathfind.EdgeCostGrid) {
	sSize := f.sectorSize
	area := sSize * sSize
	cost := f.cost
	vec := f.vec
	if cap(f.edgeMask) < len(cost) {
		f.edgeMask = make([]uint8, len(cost))
	}
	f.edgeMask = f.edgeMask[:len(cost)]
	clear(f.edgeMask)
	edgeMask := f.edgeMask
	unreach := Unreachable
	for si, s := range f.activeSectors {
		base := si * area
		minC := s.Col * sSize
		maxC := min(minC+sSize, f.cols)
		minR := s.Row * sSize
		maxR := min(minR+sSize, f.rows)
		for r := minR; r < maxR; r++ {
			lr := r - minR
			rowOff := base + lr*sSize
			for c := minC; c < maxC; c++ {
				slot := rowOff + (c - minC)
				curCost := cost[slot]
				if curCost == unreach {
					continue
				}
				var mask uint8
				best := unreach
				bestStep := -1
				for i := range 8 {
					st := fieldSteps[i]
					nslot, ok := f.canStepSlot(c, r, st)
					if !ok {
						continue
					}
					ec, ok := edgeCost(eg, c, r, c+st.dc, r+st.dr)
					if !ok {
						continue
					}
					mask |= 1 << uint(i)
					if curCost == 0 || i >= n {
						continue
					}
					v := cost[nslot]
					if v == unreach || v >= curCost {
						continue
					}
					if tv := v + float32(st.dist*ec); tv < best {
						best = tv
						bestStep = i
					}
				}
				edgeMask[slot] = mask
				if bestStep >= 0 {
					vec[slot] = fieldDirs[bestStep]
				}
			}
		}
	}
}

func (f *SectorFlowField) clearActive() {
	for _, s := range f.activeSectors {
		idx := s.Row*f.sectorCols + s.Col
		if idx >= 0 && idx < len(f.sectorIndex) {
			f.sectorIndex[idx] = -1
		}
	}
	f.activeSectors = f.activeSectors[:0]
}

func (f *SectorFlowField) prepareGrid(cols, rows, sectorSize, sCols, sRows int) {
	need := sCols * sRows
	resized := f.sectorCols != sCols || f.sectorRows != sRows || len(f.sectorIndex) < need
	f.cols, f.rows = cols, rows
	f.sectorSize = sectorSize
	f.sectorCols, f.sectorRows = sCols, sRows
	if resized {
		if cap(f.sectorIndex) < need {
			f.sectorIndex = make([]int32, need)
		} else {
			f.sectorIndex = f.sectorIndex[:need]
		}
		for i := range f.sectorIndex {
			f.sectorIndex[i] = -1
		}
	}
}

func (f *SectorFlowField) cellSlot(col, row int) (int, bool) {
	if col < 0 || col >= f.cols || row < 0 || row >= f.rows || f.sectorSize <= 0 {
		return -1, false
	}
	sc, sr := col/f.sectorSize, row/f.sectorSize
	si := f.sectorIndex[sr*f.sectorCols+sc]
	if si < 0 {
		return -1, false
	}
	lc, lr := col-sc*f.sectorSize, row-sr*f.sectorSize
	return int(si)*f.sectorSize*f.sectorSize + lr*f.sectorSize + lc, true
}

func (f *SectorFlowField) canStepSlot(c, r int, st fieldStep) (int, bool) {
	nc, nr := c+st.dc, r+st.dr
	nslot, ok := f.cellSlot(nc, nr)
	if !ok || f.enter[nslot] == Unreachable {
		return -1, false
	}
	if st.diag {
		s1, ok1 := f.cellSlot(nc, r)
		s2, ok2 := f.cellSlot(c, nr)
		if !ok1 || !ok2 || f.enter[s1] == Unreachable || f.enter[s2] == Unreachable {
			return -1, false
		}
	}
	return nslot, true
}

func (f *SectorFlowField) buildDirections(n int) {
	sSize := f.sectorSize
	sMax := sSize - 1
	area := sSize * sSize
	cost := f.cost
	enter := f.enter
	vec := f.vec
	unreach := Unreachable
	const sqrt2 = float32(math.Sqrt2)
	diag := n == 8
	for si, s := range f.activeSectors {
		base := si * area
		minC := s.Col * sSize
		maxC := min(minC+sSize, f.cols)
		minR := s.Row * sSize
		maxR := min(minR+sSize, f.rows)
		for r := minR; r < maxR; r++ {
			lr := r - minR
			rowOff := base + lr*sSize
			interiorRow := lr > 0 && lr < sMax && r+1 < maxR
			for c := minC; c < maxC; c++ {
				lc := c - minC
				slot := rowOff + lc
				curCost := cost[slot]
				if curCost == 0 || curCost == unreach {
					continue
				}
				best := unreach
				bestStep := -1
				if interiorRow && lc > 0 && lc < sMax && c+1 < maxC {
					uS := slot - sSize
					uE := enter[uS]
					okU := uE != unreach
					if okU {
						if v := cost[uS]; v < curCost {
							if tv := v + uE; tv < best {
								best, bestStep = tv, 0
							}
						}
					}
					rS := slot + 1
					rE := enter[rS]
					okR := rE != unreach
					if okR {
						if v := cost[rS]; v < curCost {
							if tv := v + rE; tv < best {
								best, bestStep = tv, 1
							}
						}
					}
					dS := slot + sSize
					dE := enter[dS]
					okD := dE != unreach
					if okD {
						if v := cost[dS]; v < curCost {
							if tv := v + dE; tv < best {
								best, bestStep = tv, 2
							}
						}
					}
					lS := slot - 1
					lE := enter[lS]
					okL := lE != unreach
					if okL {
						if v := cost[lS]; v < curCost {
							if tv := v + lE; tv < best {
								best, bestStep = tv, 3
							}
						}
					}
					if diag {
						if okU && okR {
							ns := uS + 1
							if ne := enter[ns]; ne != unreach {
								if v := cost[ns]; v < curCost {
									if tv := v + float32(sqrt2*ne); tv < best {
										best, bestStep = tv, 4
									}
								}
							}
						}
						if okD && okR {
							ns := dS + 1
							if ne := enter[ns]; ne != unreach {
								if v := cost[ns]; v < curCost {
									if tv := v + float32(sqrt2*ne); tv < best {
										best, bestStep = tv, 5
									}
								}
							}
						}
						if okD && okL {
							ns := dS - 1
							if ne := enter[ns]; ne != unreach {
								if v := cost[ns]; v < curCost {
									if tv := v + float32(sqrt2*ne); tv < best {
										best, bestStep = tv, 6
									}
								}
							}
						}
						if okU && okL {
							ns := uS - 1
							if ne := enter[ns]; ne != unreach {
								if v := cost[ns]; v < curCost {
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
						nslot, ok := f.canStepSlot(c, r, st)
						if !ok {
							continue
						}
						v := cost[nslot]
						if v == unreach || v >= curCost {
							continue
						}
						if v += float32(st.dist * enter[nslot]); v < best {
							best = v
							bestStep = i
						}
					}
				}
				if bestStep >= 0 {
					vec[slot] = fieldDirs[bestStep]
				}
			}
		}
	}
}

// Size returns the full grid width and height in cells that the field was built over.
func (f *SectorFlowField) Size() (cols, rows int) { return f.cols, f.rows }

// ActiveSectors returns the number of sectors currently integrated in the field.
func (f *SectorFlowField) ActiveSectors() int { return len(f.activeSectors) }

// SectorActive reports whether cell (col, row) belongs to an active sector.
func (f *SectorFlowField) SectorActive(col, row int) bool {
	_, ok := f.cellSlot(col, row)
	return ok
}

// Goals returns the in-bounds walkable goal cells inside active sectors from the last build.
func (f *SectorFlowField) Goals() []pathfind.Cell { return f.goals }

// Cost returns the integration cost from (col, row) to the nearest goal, 0 on a goal,
// and Unreachable for blocked cells, cells outside active sectors, or cells outside the grid.
func (f *SectorFlowField) Cost(col, row int) float32 {
	slot, ok := f.cellSlot(col, row)
	if !ok {
		return Unreachable
	}
	return f.cost[slot]
}

// Reachable reports whether a goal can be reached from (col, row) within the active sectors.
func (f *SectorFlowField) Reachable(col, row int) bool { return f.Cost(col, row) != Unreachable }

// Direction returns the unit vector a unit in (col, row) moves along, or the zero vector on a goal, unreachable cell, inactive sector, or outside the grid.
func (f *SectorFlowField) Direction(col, row int) math2d.Vec2 {
	slot, ok := f.cellSlot(col, row)
	if !ok {
		return math2d.Vec2{}
	}
	return f.vec[slot]
}

// CellAt returns the cell holding world position p and whether it is inside the grid.
func (f *SectorFlowField) CellAt(p math2d.Vec2) (pathfind.Cell, bool) {
	return cellAt(p, f.Origin, validCellSize(f.CellSize), f.cols, f.rows)
}

// CellCenter returns the world position of the center of cell c.
func (f *SectorFlowField) CellCenter(c pathfind.Cell) math2d.Vec2 {
	return cellCenter(c, f.Origin, validCellSize(f.CellSize))
}

// Sample returns the bilinearly blended movement direction at world position p,
// ignoring walls and inactive sectors just like FlowField.Sample.
func (f *SectorFlowField) Sample(p math2d.Vec2) (dir math2d.Vec2, ok bool) {
	c, in := f.CellAt(p)
	if !in {
		return math2d.Vec2{}, false
	}
	curSlot, active := f.cellSlot(c.Col, c.Row)
	if !active || f.cost[curSlot] == Unreachable {
		return math2d.Vec2{}, false
	}
	if f.cost[curSlot] == 0 {
		return math2d.Vec2{}, true
	}
	size := validCellSize(f.CellSize)
	gx := (p.X-f.Origin.X)/size - 0.5
	gy := (p.Y-f.Origin.Y)/size - 0.5
	x0 := int(math.Floor(float64(gx)))
	y0 := int(math.Floor(float64(gy)))
	tx := gx - float32(x0)
	ty := gy - float32(y0)
	var mask uint8
	hasMask := len(f.edgeMask) == len(f.cost)
	if hasMask {
		mask = f.edgeMask[curSlot]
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
		if s.w <= 0 {
			continue
		}
		nc, nr := x0+s.dc, y0+s.dr
		if hasMask && (nc != c.Col || nr != c.Row) && mask&stepBitForOffset(nc-c.Col, nr-c.Row) == 0 {
			continue
		}
		slot, ok := f.cellSlot(nc, nr)
		if !ok || f.cost[slot] == Unreachable || f.cost[slot] == 0 {
			continue
		}
		sum = sum.Add(f.vec[slot].Scale(s.w))
		weight += s.w
	}
	if weight <= 0 || sum.LenSq() < 1e-12 {
		return f.vec[curSlot], true
	}
	return sum.Normalize(), true
}

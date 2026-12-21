package rts

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
)

// MoveOrder sends a group of units to a target in formation.
type MoveOrder struct {
	// Target is the world position the formation is centered on.
	Target math2d.Vec2
	// Formation lays out the units around Target. A zero Formation packs them into a box whose spacing fits the largest unit with the crowd's Gap.
	Formation Formation
	// Facing is the direction the formation faces; the zero vector faces from the group's centroid toward Target.
	Facing math2d.Vec2
	// KeepPace caps every unit at the slowest unit's speed, so the group moves and arrives together.
	KeepPace bool
}

// Move orders the units in ids that exist to take up o's formation around o.Target and returns how many were ordered.
//
// The slots are placed around the target facing o.Facing, and any slot that falls on a blocked cell, or on a cell the group cannot reach, moves to the nearest free cell that can be reached. Units are matched to slots with Assign, and the whole group shares one flow field whose goals are the slots' cells, built once (or found in the crowd's FieldCache) however many units there are. Each unit follows that field until it can see its own slot within the crowd's DirectRange, then walks straight to it; a unit that reaches the formation's area with a wall between it and its slot follows its own pathfind.AStar path there for the rest of the order, planning it afresh whenever the crowd pushes it off it.
//
// When the units cannot reach o.Target, as when it lies on an island, the formation centers on the nearest cell they can reach instead. When o.Target is outside the grid, or the units stand nowhere they could walk from, Move orders nobody and returns 0.
func (c *Crowd) Move(ids []UnitID, o MoveOrder) int {
	if len(c.units) == 0 || len(ids) == 0 {
		return 0
	}
	if cap(c.moveSeenUnit) < len(c.units) {
		c.moveSeenUnit = make([]uint32, len(c.units))
		c.moveSeenGen = 0
	} else {
		c.moveSeenUnit = c.moveSeenUnit[:len(c.units)]
	}
	c.moveSeenGen++
	if c.moveSeenGen == 0 {
		clear(c.moveSeenUnit)
		c.moveSeenGen = 1
	}
	seenGen := c.moveSeenGen
	seenUnit := c.moveSeenUnit

	idx := c.moveIdx[:0]
	for _, id := range ids {
		if i, ok := c.index[id]; ok && seenUnit[i] != seenGen {
			seenUnit[i] = seenGen
			idx = append(idx, i)
		}
	}
	c.moveIdx = idx
	n := len(idx)
	if n == 0 {
		return 0
	}
	targetCell, in := c.cellAt(o.Target)
	if !in {
		return 0
	}
	// The field from the target cell tells which cells the group can reach, so slots can be moved off walls and islands.
	reach, ok := c.fields.Field(targetCell)
	if !ok {
		near, found := c.nearestWalkable(targetCell)
		if !found {
			return 0
		}
		targetCell = near
		reach, _ = c.fields.Field(targetCell)
	}
	center := o.Target
	if !c.anyReachable(reach, idx) {
		// No unit can get to the target, as when it is on an island or behind a closed wall: go to the nearest place they can reach instead.
		cell, found := c.nearestToUnits(idx, o.Target)
		if !found {
			return 0
		}
		targetCell = cell
		center = reach.CellCenter(cell)
		reach, _ = c.fields.Field(targetCell)
	}

	if cap(c.movePos) < n {
		c.movePos = make([]math2d.Vec2, n)
	} else {
		c.movePos = c.movePos[:n]
	}
	positions := c.movePos
	var centroid math2d.Vec2
	maxRadius := float32(0)
	slowest := float32(math.Inf(1))
	for k, i := range idx {
		u := &c.units[i]
		positions[k] = u.Pos
		centroid = centroid.Add(u.Pos)
		maxRadius = max(maxRadius, u.Radius)
		slowest = min(slowest, u.MaxSpeed)
	}
	centroid = centroid.Scale(1 / float32(n))

	f := o.Formation
	if f.Validate() != nil {
		if f.Shape == "" {
			f.Shape = ShapeBox
		}
		if !(f.Spacing > 0) || !finite(f.Spacing) {
			f.Spacing = float32(2*maxRadius) + c.opts.Gap + float32(0.1*c.opts.CellSize)
		}
	}
	facing := o.Facing
	if facing.LenSq() < 1e-12 || !finite(facing.X) || !finite(facing.Y) {
		facing = center.Sub(centroid)
	}
	slots := f.Layout(c.moveSlots[:0], n)
	c.moveSlots = slots
	targets := Place(c.moveTargets[:0], slots, center, facing)
	c.moveTargets = targets
	assigned := Assign(c.moveAssigned[:0], positions, slots, facing)
	c.moveAssigned = assigned

	// Move slots off blocked or unreachable cells, one slot per cell where the map allows.
	cols, rows := c.gridSize()
	totalCells := cols * rows
	if cap(c.moveTaken) < totalCells {
		c.moveTaken = make([]uint32, totalCells)
		c.moveTakenGen = 0
	} else {
		c.moveTaken = c.moveTaken[:totalCells]
	}
	c.moveTakenGen++
	if c.moveTakenGen == 0 {
		clear(c.moveTaken)
		c.moveTakenGen = 1
	}
	takenGen := c.moveTakenGen
	taken := c.moveTaken
	for _, t := range targets {
		if cell, in := c.cellAt(t); in && reach.Reachable(cell.Col, cell.Row) {
			taken[cell.Row*cols+cell.Col] = takenGen
		}
	}
	for k, t := range targets {
		cell, in := c.cellAt(t)
		if in && reach.Reachable(cell.Col, cell.Row) {
			continue
		}
		if free, found := c.nearestReachable(reach, t, taken, takenGen); found {
			taken[free.Row*cols+free.Col] = takenGen
			targets[k] = reach.CellCenter(free)
		} else {
			targets[k] = reach.CellCenter(targetCell)
		}
	}

	// Keep each slot a body's width clear of walls so the unit sent there can stand on it.
	for k, t := range targets {
		targets[k] = c.pushOut(t, maxRadius, nil)
	}

	goals := c.moveGoals[:0]
	for _, t := range targets {
		if cell, in := c.cellAt(t); in {
			goals = append(goals, cell)
		}
	}
	c.moveGoals = goals
	field, ok := c.fields.Field(goals...)
	if !ok {
		field = reach
	}
	for k, i := range idx {
		u := &c.units[i]
		u.Target = targets[assigned[k]]
		u.State = Moving
		u.field, u.direct, u.detour = field, false, false
		u.path, u.pathIdx = u.path[:0], 0
		u.speedCap = u.MaxSpeed
		if o.KeepPace {
			u.speedCap = slowest
		}
	}
	return n
}

// anyReachable reports whether f reaches the cell of any of the units at indices idx.
func (c *Crowd) anyReachable(f *FlowField, idx []int) bool {
	for _, i := range idx {
		if cell, in := c.cellAt(c.units[i].Pos); in && f.Reachable(cell.Col, cell.Row) {
			return true
		}
	}
	return false
}

// nearestToUnits returns the cell, among those the units at indices idx can reach, whose center is nearest p.
func (c *Crowd) nearestToUnits(idx []int, p math2d.Vec2) (pathfind.Cell, bool) {
	goals := make([]pathfind.Cell, 0, len(idx))
	for _, i := range idx {
		if cell, in := c.cellAt(c.units[i].Pos); in {
			goals = append(goals, cell)
		}
	}
	// FlowField integrates backward (neighbor -> goal). For symmetric grids that matches forward reachability from the units; for an asymmetric EdgeCostGrid we reverse EdgeCost so Build explores cells reachable forward from the units. The field is one-off and stays out of the cache.
	g := c.grid
	if eg, ok := g.(pathfind.EdgeCostGrid); ok {
		g = reversedEdgeGrid{eg: eg}
	}
	f := NewFlowField(c.opts.Origin, c.opts.CellSize)
	if !f.Build(g, goals...) {
		return pathfind.Cell{}, false
	}
	return c.nearestReachable(f, p, nil, 0)
}

type reversedEdgeGrid struct {
	eg pathfind.EdgeCostGrid
}

func (r reversedEdgeGrid) GridSize() (cols, rows int) { return r.eg.GridSize() }
func (r reversedEdgeGrid) Walkable(col, row int) bool { return r.eg.Walkable(col, row) }
func (r reversedEdgeGrid) EdgeCost(fromCol, fromRow, toCol, toRow int) float64 {
	return r.eg.EdgeCost(toCol, toRow, fromCol, fromRow)
}

// nearestWalkable returns the walkable cell nearest c, searching outward ring by ring.
func (c *Crowd) nearestWalkable(cell pathfind.Cell) (pathfind.Cell, bool) {
	cols, rows := c.gridSize()
	maxR := max(cols, rows)
	for r := 1; r < maxR; r++ {
		if row := cell.Row - r; row >= 0 && row < rows {
			x0, x1 := max(cell.Col-r, 0), min(cell.Col+r, cols-1)
			for col := x0; col <= x1; col++ {
				if c.walkable(col, row) {
					return pathfind.Cell{Col: col, Row: row}, true
				}
			}
		}
		if col := cell.Col + r; col >= 0 && col < cols {
			y0, y1 := max(cell.Row-r+1, 0), min(cell.Row+r, rows-1)
			for row := y0; row <= y1; row++ {
				if c.walkable(col, row) {
					return pathfind.Cell{Col: col, Row: row}, true
				}
			}
		}
		if row := cell.Row + r; row >= 0 && row < rows {
			x0, x1 := max(cell.Col-r, 0), min(cell.Col+r-1, cols-1)
			for col := x1; col >= x0; col-- {
				if c.walkable(col, row) {
					return pathfind.Cell{Col: col, Row: row}, true
				}
			}
		}
		if col := cell.Col - r; col >= 0 && col < cols {
			y0, y1 := max(cell.Row-r+1, 0), min(cell.Row+r-1, rows-1)
			for row := y1; row >= y0; row-- {
				if c.walkable(col, row) {
					return pathfind.Cell{Col: col, Row: row}, true
				}
			}
		}
	}
	return pathfind.Cell{}, false
}

// nearestReachable returns the cell reachable in f, not in taken, whose center is nearest p, searching outward ring by ring from p's cell; when every reachable cell is taken it returns the nearest reachable one.
func (c *Crowd) nearestReachable(f *FlowField, p math2d.Vec2, taken []uint32, takenGen uint32) (pathfind.Cell, bool) {
	cols, rows := c.gridSize()
	start, _ := c.cellAt(p)
	var fallback pathfind.Cell
	haveFallback := false
	inf := float32(math.Inf(1))
	maxR := max(cols, rows)

	visit := func(col, row int, best *pathfind.Cell, bestDist *float32) {
		if !f.Reachable(col, row) {
			return
		}
		cand := pathfind.Cell{Col: col, Row: row}
		d := f.CellCenter(cand).DistSq(p)
		if !haveFallback {
			fallback, haveFallback = cand, true
		}
		if taken != nil && taken[row*cols+col] == takenGen {
			return
		}
		if d < *bestDist {
			*best, *bestDist = cand, d
		}
	}

	for r := 0; r <= maxR; r++ {
		best := pathfind.Cell{}
		bestDist := inf
		if r == 0 {
			if start.Col >= 0 && start.Col < cols && start.Row >= 0 && start.Row < rows {
				visit(start.Col, start.Row, &best, &bestDist)
			}
		} else {
			if row := start.Row - r; row >= 0 && row < rows {
				x0, x1 := max(start.Col-r, 0), min(start.Col+r, cols-1)
				for col := x0; col <= x1; col++ {
					visit(col, row, &best, &bestDist)
				}
			}
			if col := start.Col + r; col >= 0 && col < cols {
				y0, y1 := max(start.Row-r+1, 0), min(start.Row+r, rows-1)
				for row := y0; row <= y1; row++ {
					visit(col, row, &best, &bestDist)
				}
			}
			if row := start.Row + r; row >= 0 && row < rows {
				x0, x1 := max(start.Col-r, 0), min(start.Col+r-1, cols-1)
				for col := x1; col >= x0; col-- {
					visit(col, row, &best, &bestDist)
				}
			}
			if col := start.Col - r; col >= 0 && col < cols {
				y0, y1 := max(start.Row-r+1, 0), min(start.Row+r-1, rows-1)
				for row := y1; row >= y0; row-- {
					visit(col, row, &best, &bestDist)
				}
			}
		}
		if bestDist != inf {
			return best, true
		}
	}
	return fallback, haveFallback
}

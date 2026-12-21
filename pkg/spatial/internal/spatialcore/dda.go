package spatialcore

import "math"

// DDA steps a 2D ray through uniform grid cells bounded by an occupied cell
// rectangle [occMinX, occMaxX] x [occMinY, occMaxY].
//
// It uses a stack-allocated state machine (zero allocations), recomputes grid
// line crossing parameters directly from the original ray origin to avoid
// cumulative floating-point drift, and visits both adjacent neighbor cells on
// near-tie grid corner crossings so 1-ULP rounding cannot skip a corner cell.
type DDA struct {
	CX, CY           int64
	stepX, stepY     int64
	occMinX, occMaxX int64
	occMinY, occMaxY int64
	ox, oy           float64
	ux, uy           float64
	cellSize         float64
	minStepT         float64
	tMaxX, tMaxY     float64
	tEnd             float64
	// Pending corner-adjacent cells queued when tMaxX and tMaxY nearly tie.
	extraX [2]int64
	extraY [2]int64
	extras int
	// Current cell entry parameter (lower bound on t for this and future cells).
	TCell float64
	// TNext is the entry parameter of the next primary cell after the current one.
	TNext float64
	done  bool
}

// DDAResult classifies the outcome of InitDDA.
type DDAResult uint8

const (
	// DDAMiss means the ray never enters the occupied cell bounding box within maxDist.
	DDAMiss DDAResult = iota
	// DDAReady means the DDA is initialized and ready to step cells.
	DDAReady
	// DDAFallback means the caller should fall back to scanning entries directly
	// (e.g., non-finite world box or extreme coordinate cancellation).
	DDAFallback
)

// InitDDA prepares a DDA over cells [occMinX, occMaxX] x [occMinY, occMaxY] for
// cellSize and ray r.
func InitDDA(r Ray, cellSize float64, occMinX, occMaxX, occMinY, occMaxY int64) (DDA, DDAResult) {
	// Pad the occupied world box by 2 ULPs outward so non-power-of-two cell sizes
	// (e.g. cellSize=0.1, x=1.7 where 17*0.1 > 1.7) never falsely reject boundary
	// rays in RayAABBInterval.
	worldMinX := math.Nextafter(math.Nextafter(float64(occMinX)*cellSize, math.Inf(-1)), math.Inf(-1))
	worldMaxX := math.Nextafter(math.Nextafter(float64(occMaxX+1)*cellSize, math.Inf(1)), math.Inf(1))
	worldMinY := math.Nextafter(math.Nextafter(float64(occMinY)*cellSize, math.Inf(-1)), math.Inf(-1))
	worldMaxY := math.Nextafter(math.Nextafter(float64(occMaxY+1)*cellSize, math.Inf(1)), math.Inf(1))
	if !IsFinite(worldMinX) || !IsFinite(worldMaxX) || !IsFinite(worldMinY) || !IsFinite(worldMaxY) {
		return DDA{}, DDAFallback
	}
	worldBox := AABB{MinX: worldMinX, MinY: worldMinY, MaxX: worldMaxX, MaxY: worldMaxY}
	// Pad maxLimit conservatively so 1-ULP rounding in normalized ray vs segment
	// endpoints never skips the final occupied cell; per-item exact tests filter.
	maxLimit := r.MaxDist
	if IsFinite(maxLimit) {
		maxLimit += 1e-12 * max(cellSize, math.Abs(maxLimit))
	}
	tStart, tEnd, ok := RayAABBInterval(r, worldBox, maxLimit)
	if !ok {
		return DDA{}, DDAMiss
	}
	if tEnd > maxLimit {
		tEnd = maxLimit
	}

	// Fall back when coordinate magnitudes relative to cellSize exceed reliable
	// grid-stepping precision.
	maxCoord := max(
		math.Abs(r.OX), math.Abs(r.OY),
		math.Abs(worldMinX), math.Abs(worldMaxX),
		math.Abs(worldMinY), math.Abs(worldMaxY),
		tStart,
	)
	if maxCoord > 1e9*cellSize {
		return DDA{}, DDAFallback
	}

	startX := r.OX + r.UX*tStart
	startY := r.OY + r.UY*tStart
	if !IsFinite(startX) || !IsFinite(startY) {
		return DDA{}, DDAFallback
	}

	fx := math.Floor(startX / cellSize)
	fy := math.Floor(startY / cellSize)
	if !IsFinite(fx) || !IsFinite(fy) || fx < float64(occMinX)-4 || fx > float64(occMaxX)+4 || fy < float64(occMinY)-4 || fy > float64(occMaxY)+4 {
		// Extreme cancellation when advancing from a distant origin; fall back.
		return DDA{}, DDAFallback
	}

	cx := clampCell(int64(fx), occMinX, occMaxX)
	cy := clampCell(int64(fy), occMinY, occMaxY)

	// Guard against 1-ULP overshoot when advancing startX/startY from a distant origin.
	if r.UX > 0 {
		for steps := 0; cx > occMinX && (float64(cx)*cellSize-r.OX)/r.UX > tStart; steps++ {
			if steps >= 4 {
				return DDA{}, DDAFallback
			}
			cx--
		}
	} else if r.UX < 0 {
		for steps := 0; cx < occMaxX && (float64(cx+1)*cellSize-r.OX)/r.UX > tStart; steps++ {
			if steps >= 4 {
				return DDA{}, DDAFallback
			}
			cx++
		}
	}
	if r.UY > 0 {
		for steps := 0; cy > occMinY && (float64(cy)*cellSize-r.OY)/r.UY > tStart; steps++ {
			if steps >= 4 {
				return DDA{}, DDAFallback
			}
			cy--
		}
	} else if r.UY < 0 {
		for steps := 0; cy < occMaxY && (float64(cy+1)*cellSize-r.OY)/r.UY > tStart; steps++ {
			if steps >= 4 {
				return DDA{}, DDAFallback
			}
			cy++
		}
	}

	var stepX, stepY int64
	var tMaxX, tMaxY float64
	if r.UX > 0 {
		stepX = 1
		tMaxX = (float64(cx+1)*cellSize - r.OX) / r.UX
	} else if r.UX < 0 {
		stepX = -1
		tMaxX = (float64(cx)*cellSize - r.OX) / r.UX
	} else {
		tMaxX = math.Inf(1)
	}
	if r.UY > 0 {
		stepY = 1
		tMaxY = (float64(cy+1)*cellSize - r.OY) / r.UY
	} else if r.UY < 0 {
		stepY = -1
		tMaxY = (float64(cy)*cellSize - r.OY) / r.UY
	} else {
		tMaxY = math.Inf(1)
	}

	tDeltaX := math.Inf(1)
	if r.UX != 0 {
		tDeltaX = math.Abs(cellSize / r.UX)
	}
	tDeltaY := math.Inf(1)
	if r.UY != 0 {
		tDeltaY = math.Abs(cellSize / r.UY)
	}
	minStepT := min(tDeltaX, tDeltaY)
	if !IsFinite(minStepT) || !(minStepT > 0) {
		minStepT = cellSize
	}

	d := DDA{
		CX:       cx,
		CY:       cy,
		stepX:    stepX,
		stepY:    stepY,
		occMinX:  occMinX,
		occMaxX:  occMaxX,
		occMinY:  occMinY,
		occMaxY:  occMaxY,
		ox:       r.OX,
		oy:       r.OY,
		ux:       r.UX,
		uy:       r.UY,
		cellSize: cellSize,
		minStepT: minStepT,
		tMaxX:    tMaxX,
		tMaxY:    tMaxY,
		tEnd:     tEnd,
		TCell:    tStart,
		TNext:    min(tMaxX, tMaxY),
	}
	return d, DDAReady
}

// Next returns the next cell to inspect along with a lower bound tMin on the
// ray parameter inside that cell. Returns ok = false when traversal completes.
func (d *DDA) Next() (cx, cy int64, tMin float64, ok bool) {
	if d.extras > 0 {
		d.extras--
		return d.extraX[d.extras], d.extraY[d.extras], d.TCell, true
	}
	if d.done {
		return 0, 0, 0, false
	}

	cx, cy = d.CX, d.CY
	tMin = d.TCell

	// Advance internal cursor to the next cell for the following call.
	tNext := min(d.tMaxX, d.tMaxY)
	if math.IsInf(tNext, 0) || math.IsNaN(tNext) {
		d.done = true
		return cx, cy, tMin, true
	}
	// Allow a small scale-aware tolerance past tEnd so boxes touching tEnd on a
	// grid boundary are always visited.
	endLimit := d.tEnd
	if IsFinite(endLimit) {
		endLimit += 1e-12 * max(d.cellSize, math.Abs(endLimit))
	}
	if tNext > endLimit {
		d.done = true
		return cx, cy, tMin, true
	}

	d.TCell = max(d.TCell, tNext)
	// Bound corner-tie tolerance strictly below a single cell step so non-45-deg
	// rays cannot drift diagonally at small cellSize or large t.
	tol := min(1e-12*max(d.cellSize, math.Abs(tNext)), 1e-6*d.minStepT)
	if d.stepX != 0 && d.stepY != 0 && math.Abs(d.tMaxX-d.tMaxY) <= tol {
		nx := d.CX + d.stepX
		ny := d.CY + d.stepY
		if nx >= d.occMinX && nx <= d.occMaxX && d.CY >= d.occMinY && d.CY <= d.occMaxY {
			d.extraX[d.extras] = nx
			d.extraY[d.extras] = d.CY
			d.extras++
		}
		if d.CX >= d.occMinX && d.CX <= d.occMaxX && ny >= d.occMinY && ny <= d.occMaxY {
			d.extraX[d.extras] = d.CX
			d.extraY[d.extras] = ny
			d.extras++
		}
		d.CX = nx
		d.CY = ny
		d.recomputeTMaxX()
		d.recomputeTMaxY()
	} else if d.tMaxX < d.tMaxY {
		d.CX += d.stepX
		d.recomputeTMaxX()
	} else {
		d.CY += d.stepY
		d.recomputeTMaxY()
	}
	if d.CX < d.occMinX || d.CX > d.occMaxX || d.CY < d.occMinY || d.CY > d.occMaxY {
		d.done = true
	}
	d.TNext = min(d.tMaxX, d.tMaxY)
	return cx, cy, tMin, true
}

func (d *DDA) recomputeTMaxX() {
	if d.stepX > 0 {
		d.tMaxX = (float64(d.CX+1)*d.cellSize - d.ox) / d.ux
	} else if d.stepX < 0 {
		d.tMaxX = (float64(d.CX)*d.cellSize - d.ox) / d.ux
	}
}

func (d *DDA) recomputeTMaxY() {
	if d.stepY > 0 {
		d.tMaxY = (float64(d.CY+1)*d.cellSize - d.oy) / d.uy
	} else if d.stepY < 0 {
		d.tMaxY = (float64(d.CY)*d.cellSize - d.oy) / d.uy
	}
}

func clampCell(v, lo, hi int64) int64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

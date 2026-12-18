package procgen

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

// PlacementCell describes one streamed world cell [MinX, MaxX) × [MinY, MaxY) in placement coordinates (cells or world XZ units), identified by its integer grid coordinates (X, Y).
type PlacementCell struct {
	// X and Y are the cell's integer coordinates in the streaming grid.
	X, Y int
	// MinX and MinY are the inclusive lower bounds of the cell.
	MinX, MinY float64
	// MaxX and MaxY are the exclusive upper bounds of the cell.
	MaxX, MaxY float64
}

func (c PlacementCell) validate() error {
	for _, v := range []float64{c.MinX, c.MinY, c.MaxX, c.MaxY} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("procgen: placement cell (%d, %d) bounds are not finite", c.X, c.Y)
		}
	}
	if c.MinX >= c.MaxX || c.MinY >= c.MaxY {
		return fmt.Errorf("procgen: placement cell (%d, %d) has empty bounds [%v, %v) × [%v, %v)", c.X, c.Y, c.MinX, c.MaxX, c.MinY, c.MaxY)
	}
	return nil
}

func (c PlacementCell) contains(x, y float64) bool {
	return x >= c.MinX && x < c.MaxX && y >= c.MinY && y < c.MaxY
}

// PointsForCell runs p deterministically for a single streamed world cell [cell.MinX, cell.MaxX) × [cell.MinY, cell.MaxY).
//
// Each cell depends only on p, cell and the input data inside cell, never on which other cells are loaded or the order they stream in. Adjacent cells share half-open boundaries [Min, Max) so border coordinates never duplicate across cells, and every point's ID includes the cell coordinates (such as "trees@2,-1-0") so IDs are unique across the whole world.
func (p *Placement) PointsForCell(in PlacementInput, cell PlacementCell) ([]PlacementPoint, error) {
	return p.run(in, &cell)
}

// sampleGridCell places points at integer multiples of spacing inside [cell.MinX, cell.MaxX) × [cell.MinY, cell.MaxY).
func sampleGridCell(stream *random.Stream, s *PlacementStep, cell PlacementCell) []placed {
	spacing := max(int(s.Spacing), 1)
	ceilDiv := func(v float64, d int) int {
		return int(math.Ceil(v / float64(d)))
	}
	kx0 := ceilDiv(cell.MinX, spacing)
	ky0 := ceilDiv(cell.MinY, spacing)
	var cells [][2]int
	for ky := ky0; ; ky++ {
		y := ky * spacing
		if float64(y) >= cell.MaxY {
			break
		}
		if float64(y) < cell.MinY {
			continue
		}
		for kx := kx0; ; kx++ {
			x := kx * spacing
			if float64(x) >= cell.MaxX {
				break
			}
			if float64(x) < cell.MinX {
				continue
			}
			cells = append(cells, [2]int{x, y})
		}
	}
	if s.Count > 0 && s.Count < len(cells) {
		random.Shuffle(stream, cells)
		cells = cells[:s.Count]
	}
	pts := make([]placed, len(cells))
	for i, c := range cells {
		pts[i] = newPlaced(float64(c[0]), float64(c[1]))
	}
	sortPlaced(pts)
	return pts
}

// samplePoissonOffset fills [minX, minX+w) × [minY, minY+h) with Bridson's algorithm without FMA.
func samplePoissonOffset(stream *random.Stream, d, minX, minY, w, h float64) []placed {
	pts := samplePoisson(stream, d, w, h)
	if minX == 0 && minY == 0 {
		return pts
	}
	for i := range pts {
		pts[i].x += minX
		pts[i].y += minY
	}
	return pts
}

// sampleShapesCell throws darts uniformly over the intersection of the shapes' bounding box with cell and keeps points inside both a shape and cell.
func sampleShapesCell(stream *random.Stream, s *PlacementStep, cell PlacementCell) []placed {
	minX, minY, maxX, maxY := shapesBounds(s.Shapes)
	minX = max(minX, cell.MinX)
	minY = max(minY, cell.MinY)
	maxX = min(maxX, cell.MaxX)
	maxY = min(maxY, cell.MaxY)
	if minX >= maxX || minY >= maxY {
		return nil
	}
	var grid *pointHash
	if s.MinDistance > 0 {
		grid = newPointHash(s.MinDistance)
	}
	var pts []placed
	w := maxX - minX
	h := maxY - minY
	for range s.Count * shapeAttempts {
		if len(pts) == s.Count {
			break
		}
		x := detmath.MulAdd64(stream.Float64(), w, minX)
		y := detmath.MulAdd64(stream.Float64(), h, minY)
		if !cell.contains(x, y) || !insideAny(s.Shapes, x, y) {
			continue
		}
		pt := newPlaced(x, y)
		if grid != nil {
			if grid.within(x, y, s.MinDistance, false) {
				continue
			}
			grid.add(pt)
		}
		pts = append(pts, pt)
	}
	sortPlaced(pts)
	return pts
}

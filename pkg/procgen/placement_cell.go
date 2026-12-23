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
// Each cell depends only on p, cell and the input data, never on which other cells are loaded or the order they stream in, and adjacent cells share half-open boundaries [Min, Max) so no point lands in two of them.
//
// A seamless step returns exactly the points of the unbounded world that fall inside the cell, with the IDs, transforms and spawns Points gives them, so cells that tile Points' area together return Points' points. A step is seamless when it reads only seamless steps and its sampler is grid, poisson, tiles, surface (without foliageSeed) or path without a count: such a sampler places each point at a world anchor (a lattice or tile cell, a world-aligned poisson tile or surface chunk, a sample index along a path) and every point draws its rotation, scale, jitter, tilt, height offset, density roll and spawn from a stream forked by that anchor. Poisson steps (and surface steps with minDistance) fill a world-anchored tiling, so minDistance holds across cell borders, and each step is evaluated beyond the cell as far as the distanceTo filters and jitter downstream reach, so a filter near the border sees the neighbouring cells' points.
//
// Shape steps, surface steps with foliageSeed and steps that keep count of their points are not seamless: they sample inside the cell alone, draw from a stream forked by the cell, and name their points with the cell's coordinates (such as "trees@2,-1-0"), as do the filters that read them.
func (p *Placement) PointsForCell(in PlacementInput, cell PlacementCell) ([]PlacementPoint, error) {
	return p.run(in, &cell)
}

// sampleGridRect places points at integer multiples of spacing inside r, keyed by their coordinates, then keeps Count of them chosen with the step's own stream.
func sampleGridRect(stream *random.Stream, s *PlacementStep, r rect) []placed {
	if r.empty() {
		return nil
	}
	spacing := max(int(s.Spacing), 1)
	kx0 := int(math.Ceil(r.minX / float64(spacing)))
	ky0 := int(math.Ceil(r.minY / float64(spacing)))
	var cells [][2]int
	for ky := ky0; ; ky++ {
		y := ky * spacing
		if float64(y) >= r.maxY {
			break
		}
		if float64(y) < r.minY {
			continue
		}
		for kx := kx0; ; kx++ {
			x := kx * spacing
			if float64(x) >= r.maxX {
				break
			}
			if float64(x) < r.minX {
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
		pts[i].key = fmt.Sprintf("%d,%d", c[0], c[1])
	}
	sortPlaced(pts)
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

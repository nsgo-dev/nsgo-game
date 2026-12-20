package spatial_test

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/spatial"
	"github.com/nsgo-dev/nsgo-game/pkg/spatial/index"
	"github.com/nsgo-dev/nsgo/core"
)

// quadtreePair drives spatial.Quadtree and its float64 twin index.Quadtree with the same operations.
type quadtreePair struct {
	qt *spatial.Quadtree[int]
	iq *index.Quadtree[int]
}

func newQuadtreePair(world core.Bounds, maxItems, maxDepth int) quadtreePair {
	return quadtreePair{
		qt: spatial.NewQuadtree[int](world, maxItems, maxDepth),
		iq: index.NewQuadtree[int](toIndexBounds(world), maxItems, maxDepth),
	}
}

func toIndexBounds(b core.Bounds) index.Bounds {
	return index.Bounds{Origin: toIndexPoint(b.Origin), Size: index.Size{Width: float64(b.Size.Width), Height: float64(b.Size.Height)}}
}

func toIndexPoint(p core.Point) index.Point {
	return index.Point{X: float64(p.X), Y: float64(p.Y)}
}

func (p quadtreePair) insert(id int, b core.Bounds) {
	p.qt.Insert(id, b)
	p.iq.Insert(id, toIndexBounds(b))
}

func (p quadtreePair) update(id int, b core.Bounds) {
	p.qt.Update(id, b)
	p.iq.Update(id, toIndexBounds(b))
}

func (p quadtreePair) remove(id int) {
	p.qt.Remove(id)
	p.iq.Remove(id)
}

// check runs every query on both trees and fails on any difference in results or order.
func (p quadtreePair) check(t *testing.T, step string, rects []core.Bounds, points []core.Point, radii []float32) {
	t.Helper()
	if a, b := p.qt.Len(), p.iq.Len(); a != b {
		t.Fatalf("%s: Len = %d, index %d", step, a, b)
	}
	for _, r := range rects {
		if a, b := p.qt.Query(r, nil), p.iq.Query(toIndexBounds(r), nil); !slices.Equal(a, b) {
			t.Fatalf("%s: Query(%v) = %v, index %v", step, r, a, b)
		}
	}
	odd := func(id int) bool { return id%2 == 1 }
	for _, pt := range points {
		ip := toIndexPoint(pt)
		if a, b := p.qt.QueryPoint(pt, nil), p.iq.QueryPoint(ip, nil); !slices.Equal(a, b) {
			t.Fatalf("%s: QueryPoint(%v) = %v, index %v", step, pt, a, b)
		}
		for _, r := range radii {
			r64 := float64(r)
			if a, b := p.qt.QueryCircle(pt, r, nil), p.iq.QueryCircle(ip, r64, nil); !slices.Equal(a, b) {
				t.Fatalf("%s: QueryCircle(%v, %v) = %v, index %v", step, pt, r, a, b)
			}
			for _, accept := range []func(int) bool{nil, odd} {
				aID, aDist, aOK := p.qt.Nearest(pt, r, accept)
				bID, bDist, bOK := p.iq.Nearest(ip, r64, accept)
				if aID != bID || aOK != bOK || aDist != float32(bDist) {
					t.Fatalf("%s: Nearest(%v, %v) = %v %v %v, index %v %v %v", step, pt, r, aID, aDist, aOK, bID, bDist, bOK)
				}
				for _, k := range []int{1, 3, 50} {
					if a, b := p.qt.KNearest(pt, k, r, accept, nil), p.iq.KNearest(ip, k, r64, accept, nil); !slices.Equal(a, b) {
						t.Fatalf("%s: KNearest(%v, %d, %v) = %v, index %v", step, pt, k, r, a, b)
					}
				}
			}
		}
	}
}

// TestQuadtreeMatchesIndexQuadtree keeps pkg/spatial/quadtree.go and pkg/spatial/index/quadtree.go in step (#4188): every coordinate is a multiple of 0.25 and every quadrant edge a power-of-two fraction of the world, so float32 and float64 arithmetic agree exactly and any difference is a logic difference between the copies.
func TestQuadtreeMatchesIndexQuadtree(t *testing.T) {
	rng := rand.New(rand.NewPCG(4188, 1))
	quarter := func(lo, hi int) core.Points { return core.Points(lo*4+rng.IntN((hi-lo)*4+1)) / 4 }
	randBounds := func(lo, hi, maxSize int) core.Bounds {
		b := nearestBounds(quarter(lo, hi), quarter(lo, hi), quarter(0, maxSize), quarter(0, maxSize))
		switch rng.IntN(8) {
		case 0:
			b.Size.Width = 0
		case 1:
			b.Size.Height = 0
		}
		return b
	}

	world := nearestBounds(-256, -256, 512, 512)
	rects := []core.Bounds{
		world,
		nearestBounds(-1000, -1000, 2000, 2000),
		nearestBounds(-256, -256, 256, 256),
		nearestBounds(-8, -8, 16, 16),
		nearestBounds(0, 0, 0, 0),
		nearestBounds(499, 499, 4, 4),
	}
	for range 60 {
		rects = append(rects, randBounds(-400, 400, 200))
	}
	points := []core.Point{{}, {X: -256, Y: -256}, {X: 256, Y: 256}, {X: 501, Y: 501}, {X: -390, Y: 120}}
	for range 40 {
		points = append(points, core.Point{X: quarter(-400, 400), Y: quarter(-400, 400)})
	}
	radii := []float32{0, 0.25, 5, 37.5, 160, float32(math.Inf(1))}

	for _, cfg := range []struct{ maxItems, maxDepth int }{{1, 8}, {4, 4}, {8, 8}} {
		p := newQuadtreePair(world, cfg.maxItems, cfg.maxDepth)
		p.check(t, "empty", rects, points, radii)
		const n = 300
		for id := range n {
			// Most items fall inside the world; the rest straddle its edge or lie wholly outside it.
			p.insert(id, randBounds(-400, 400, 24))
		}
		p.insert(n, nearestBounds(500, 500, 2, 2))
		p.check(t, "inserted", rects, points, radii)

		for range 80 {
			p.update(rng.IntN(n+1), randBounds(-400, 400, 24))
		}
		for range 60 {
			p.remove(rng.IntN(n + 1))
		}
		for id := n + 1; id < n+40; id++ {
			p.insert(id, randBounds(-400, 400, 24))
		}
		p.check(t, "updated", rects, points, radii)

		p.qt.Clear()
		p.iq.Clear()
		p.check(t, "cleared", rects, points, radii)
	}
}

// TestQuadtreeQueryCircleFindsOutOfWorldItems is the reproduction from #4188: an item outside the world stays in the root, and a circle that reaches it must find it as a rectangle query does.
func TestQuadtreeQueryCircleFindsOutOfWorldItems(t *testing.T) {
	qt := spatial.NewQuadtree[int](nearestBounds(0, 0, 100, 100), 4, 4)
	qt.Insert(1, nearestBounds(500, 500, 2, 2))
	for i := 2; i < 12; i++ {
		qt.Insert(i, nearestBounds(core.Points(i*8), core.Points(i*8), 2, 2))
	}
	if got := qt.Query(nearestBounds(499, 499, 4, 4), nil); !slices.Equal(got, []int{1}) {
		t.Fatalf("Query = %v, want [1]", got)
	}
	if got := qt.QueryCircle(core.Point{X: 501, Y: 501}, 5, nil); !slices.Equal(got, []int{1}) {
		t.Fatalf("QueryCircle = %v, want [1]", got)
	}
	if got := qt.QueryCircle(core.Point{X: 501, Y: 501}, 0, nil); !slices.Equal(got, []int{1}) {
		t.Fatalf("QueryCircle radius 0 = %v, want [1]", got)
	}
}

// TestQuadtreeNonFiniteWorldDoesNotSubdivide checks that a quadtree over a non-finite world keeps every item in its root, as index.NewQuadtree does. Splitting an infinite world gives a top-left quadrant that contains every item at non-negative coordinates, so those would be returned after the negative ones instead of in insertion order.
func TestQuadtreeNonFiniteWorldDoesNotSubdivide(t *testing.T) {
	inf := core.Points(math.Inf(1))
	nan := core.Points(math.NaN())
	for name, world := range map[string]core.Bounds{
		"infinite size":   nearestBounds(0, 0, inf, inf),
		"infinite origin": nearestBounds(-inf, -inf, 100, 100),
		"NaN size":        nearestBounds(0, 0, nan, nan),
	} {
		t.Run(name, func(t *testing.T) {
			p := newQuadtreePair(world, 1, 8)
			var want []int
			for id := range 6 {
				// Alternate sides of the origin: 5, -5, 15, -15, 25, -25.
				c := core.Points(id/2*10 + 5)
				if id%2 == 1 {
					c = -c
				}
				p.insert(id, nearestBounds(c, c, 2, 2))
				want = append(want, id)
			}
			area := nearestBounds(-30, -30, 60, 60)
			if got := p.qt.Query(area, nil); !slices.Equal(got, want) {
				t.Fatalf("Query = %v, want %v", got, want)
			}
			if got := p.qt.QueryCircle(core.Point{}, 50, nil); !slices.Equal(got, want) {
				t.Fatalf("QueryCircle = %v, want %v", got, want)
			}
			p.check(t, name, []core.Bounds{area}, []core.Point{{X: 6, Y: 6}, {X: -14, Y: -14}}, []float32{0, 10, 100})
		})
	}
}

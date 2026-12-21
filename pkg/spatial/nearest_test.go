package spatial_test

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/spatial"
	"github.com/nsgo-dev/nsgo/core"
)

type nearestIndex interface {
	Insert(int, core.Bounds)
	Update(int, core.Bounds)
	Remove(int)
	Clear()
	Nearest(core.Point, float32, func(int) bool) (int, float32, bool)
	KNearest(core.Point, int, float32, func(int) bool, []int) []int
}

var nearestIndices = map[string]func() nearestIndex{
	"hash":     func() nearestIndex { return spatial.NewHash[int](16) },
	"quadtree": func() nearestIndex { return spatial.NewQuadtree[int](nearestBounds(-200, -200, 400, 400), 8, 8) },
	"bvh":      func() nearestIndex { return spatial.NewDynamicBVH[int]() },
}

func nearestBounds(x, y, w, h core.Points) core.Bounds {
	return core.Bounds{Origin: core.Point{X: x, Y: y}, Size: core.Size{Width: w, Height: h}}
}

func TestNearestMatchesBruteForce(t *testing.T) {
	for name, makeIndex := range nearestIndices {
		t.Run(name, func(t *testing.T) {
			index := makeIndex()
			rng := rand.New(rand.NewPCG(4, 5))
			items := make([]core.Bounds, 250)
			for i := range items {
				x, y := core.Points(rng.IntN(600)-300), core.Points(rng.IntN(600)-300)
				w, h := core.Points(rng.IntN(12)+1), core.Points(rng.IntN(12)+1)
				if i%47 == 0 {
					w, h = 80, 140
				}
				items[i] = nearestBounds(x, y, w, h)
				index.Insert(i, items[i])
			}
			accept := func(id int) bool { return id%3 != 0 }
			for range 200 {
				p := core.Point{X: core.Points(rng.IntN(800) - 400), Y: core.Points(rng.IntN(800) - 400)}
				for _, radius := range []float32{0, 15, 120, float32(math.Inf(1))} {
					type hit struct {
						id       int
						distance float64
					}
					var hits []hit
					for id, b := range items {
						x := min(max(p.X, b.Origin.X), b.Origin.X+b.Size.Width)
						y := min(max(p.Y, b.Origin.Y), b.Origin.Y+b.Size.Height)
						d := math.Hypot(float64(x-p.X), float64(y-p.Y))
						if accept(id) && d <= float64(radius) {
							hits = append(hits, hit{id, d})
						}
					}
					slices.SortStableFunc(hits, func(a, b hit) int {
						if a.distance < b.distance {
							return -1
						}
						if a.distance > b.distance {
							return 1
						}
						return 0
					})
					id, d, ok := index.Nearest(p, radius, accept)
					if len(hits) == 0 {
						if ok || d != 0 {
							t.Fatalf("Nearest(%v, %v) = %d, %v, %v, want no hit", p, radius, id, d, ok)
						}
					} else if !ok || id != hits[0].id || d != float32(hits[0].distance) {
						t.Fatalf("Nearest(%v, %v) = %d, %v, %v, want %+v", p, radius, id, d, ok, hits[0])
					}
					want := []int{-1}
					for _, hit := range hits[:min(8, len(hits))] {
						want = append(want, hit.id)
					}
					if got := index.KNearest(p, 8, radius, accept, []int{-1}); !slices.Equal(got, want) {
						t.Fatalf("KNearest(%v, %v) = %v, want %v", p, radius, got, want)
					}
				}
			}
		})
	}
}

func TestNearestInsertionOrderAndInputLimits(t *testing.T) {
	for name, makeIndex := range nearestIndices {
		t.Run(name, func(t *testing.T) {
			index := makeIndex()
			p := core.Point{}
			unlimited := float32(math.Inf(1))
			if id, d, ok := index.Nearest(p, unlimited, nil); ok || id != 0 || d != 0 {
				t.Fatalf("empty Nearest = %d, %v, %v", id, d, ok)
			}
			index.Insert(2, nearestBounds(10, -1, 2, 2))
			index.Insert(1, nearestBounds(-12, -1, 2, 2))
			index.Remove(2)
			index.Insert(2, nearestBounds(10, -1, 2, 2))
			index.Update(1, nearestBounds(0, 10, 2, 2))
			index.Insert(1, nearestBounds(0, 10, 2, 2))
			index.Insert(3, nearestBounds(0, 0, 0, 0))
			if got := index.KNearest(p, 5, 10, nil, nil); !slices.Equal(got, []int{1, 2}) {
				t.Fatalf("distance ties after an update and reuse = %v, want [1 2]", got)
			}
			if got := index.KNearest(p, 1, 10, nil, []int{-1}); !slices.Equal(got, []int{-1, 1}) {
				t.Fatalf("KNearest with one requested ID = %v, want [-1 1]", got)
			}
			for _, dist := range []float32{-1, float32(math.NaN()), float32(math.Inf(-1)), 0} {
				if got := index.KNearest(p, 2, dist, nil, []int{-1}); !slices.Equal(got, []int{-1}) {
					t.Fatalf("KNearest with distance %v = %v, want unchanged output", dist, got)
				}
			}
			if _, _, ok := index.Nearest(core.Point{X: core.Points(math.Inf(1))}, unlimited, nil); ok {
				t.Fatal("found a nearest entry to a non-finite point")
			}
			if id, _, ok := index.Nearest(core.Point{X: 1 << 40}, unlimited, nil); !ok || id != 2 {
				t.Fatalf("faraway Nearest = %d, %v, want 2, true", id, ok)
			}
			index.Clear()
			if got := index.KNearest(p, 5, unlimited, nil, nil); len(got) != 0 {
				t.Fatalf("KNearest after Clear = %v, want empty", got)
			}
		})
	}
}

func TestNearestAllocations(t *testing.T) {
	for name, makeIndex := range nearestIndices {
		t.Run(name, func(t *testing.T) {
			index := makeIndex()
			for i := range 2000 {
				index.Insert(i, nearestBounds(core.Points(i%50*8-200), core.Points(i/50*8-160), 4, 4))
			}
			out := make([]int, 0, 8)
			if got := testing.AllocsPerRun(100, func() {
				index.Nearest(core.Point{}, 40, nil)
				out = index.KNearest(core.Point{}, 8, 40, nil, out[:0])
			}); got != 0 {
				t.Fatalf("allocations per query pair = %v, want 0", got)
			}
		})
	}
}

func BenchmarkNearest2000(b *testing.B) {
	for name, makeIndex := range nearestIndices {
		b.Run(name, func(b *testing.B) {
			index := makeIndex()
			for i := range 2000 {
				index.Insert(i, nearestBounds(core.Points(i%50*8-200), core.Points(i/50*8-160), 4, 4))
			}
			out := make([]int, 0, 8)
			b.ReportAllocs()
			for b.Loop() {
				for i := range 200 {
					p := core.Point{X: core.Points(i%20*20 - 190), Y: core.Points(i/20*32 - 140)}
					index.Nearest(p, 40, nil)
					out = index.KNearest(p, 8, 40, nil, out[:0])
				}
			}
		})
	}
}

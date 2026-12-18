package entities_test

import (
	"fmt"
	"math"
	"runtime"
	"slices"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
)

type parPos struct{ X, Y float64 }
type parVel struct{ DX, DY float64 }
type parMass struct{ Inv float64 }
type parTag struct{ ID int }
type parObstacle struct{ X, Y, R float64 }

func makeParWorld(n int) (*entities.World, []entities.Entity) {
	w := entities.NewWorld()
	all := make([]entities.Entity, n)
	for i := range all {
		e := w.Spawn()
		all[i] = e
		fi := float64(i + 1)
		entities.Set(w, e, parPos{X: fi * 0.37, Y: -fi * 0.19})
		if i%2 == 0 {
			entities.Set(w, e, parVel{DX: math.Sin(fi * 0.11), DY: math.Cos(fi * 0.17)})
		}
		if i%3 == 0 {
			entities.Set(w, e, parMass{Inv: 1.0 / (1.0 + float64(i%13))})
		}
		if i%5 == 0 {
			entities.Set(w, e, parTag{ID: i})
		}
	}
	return w, all
}

func stepPosVel(p *parPos, v *parVel) {
	const dt = 1.0 / 60.0
	for k := 0; k < 4; k++ {
		ax := -p.X*0.001 + v.DY*0.02
		ay := -p.Y*0.001 - v.DX*0.02
		v.DX = (v.DX + ax*dt) * 0.999
		v.DY = (v.DY + ay*dt) * 0.999
		p.X += v.DX * dt
		p.Y += v.DY * dt
	}
}

func snapshotPos(w *entities.World, all []entities.Entity) []parPos {
	out := make([]parPos, len(all))
	for i, e := range all {
		if p, ok := entities.Get[parPos](w, e); ok {
			out[i] = *p
		}
	}
	return out
}

func TestParEachDeterminismAcrossWorkers(t *testing.T) {
	const n = 750
	workerCounts := []int{0, 1, 2, 4, 8}
	chunkSizes := []int{0, 1, 7, 64, 2000}

	t.Run("ParEach1", func(t *testing.T) {
		refW, refAll := makeParWorld(n)
		entities.Each1(refW, func(_ entities.Entity, p *parPos) bool {
			p.X = p.X*1.03 - p.Y*0.07
			p.Y = p.Y*0.97 + p.X*0.05
			return true
		})
		want := snapshotPos(refW, refAll)

		for _, cs := range chunkSizes {
			for _, workers := range workerCounts {
				w, all := makeParWorld(n)
				entities.ParEach1(w, entities.ParOptions{Workers: workers, ChunkSize: cs}, func(_ entities.Entity, p *parPos) {
					p.X = p.X*1.03 - p.Y*0.07
					p.Y = p.Y*0.97 + p.X*0.05
				})
				got := snapshotPos(w, all)
				if !slices.Equal(got, want) {
					t.Fatalf("ParEach1(workers=%d, chunk=%d) diverged from Each1", workers, cs)
				}
			}
		}
	})

	t.Run("ParEach2", func(t *testing.T) {
		refW, refAll := makeParWorld(n)
		entities.Each2(refW, func(_ entities.Entity, p *parPos, v *parVel) bool {
			stepPosVel(p, v)
			return true
		})
		want := snapshotPos(refW, refAll)

		for _, cs := range chunkSizes {
			for _, workers := range workerCounts {
				// Both parameter orders exercise both driverA=false and driverA=true.
				w1, all1 := makeParWorld(n)
				entities.ParEach2(w1, entities.ParOptions{Workers: workers, ChunkSize: cs}, func(_ entities.Entity, p *parPos, v *parVel) {
					stepPosVel(p, v)
				})
				if !slices.Equal(snapshotPos(w1, all1), want) {
					t.Fatalf("ParEach2[Pos,Vel](workers=%d, chunk=%d) diverged", workers, cs)
				}

				w2, all2 := makeParWorld(n)
				entities.ParEach2(w2, entities.ParOptions{Workers: workers, ChunkSize: cs}, func(_ entities.Entity, v *parVel, p *parPos) {
					stepPosVel(p, v)
				})
				if !slices.Equal(snapshotPos(w2, all2), want) {
					t.Fatalf("ParEach2[Vel,Pos](workers=%d, chunk=%d) diverged", workers, cs)
				}
			}
		}
	})

	t.Run("ParEach3", func(t *testing.T) {
		refW, refAll := makeParWorld(n)
		entities.Each3(refW, func(_ entities.Entity, p *parPos, v *parVel, m *parMass) bool {
			p.X += v.DX * m.Inv
			p.Y += v.DY * m.Inv
			return true
		})
		want := snapshotPos(refW, refAll)

		for _, workers := range workerCounts {
			// Put smallest store (parMass) in each of the 3 positions.
			w0, a0 := makeParWorld(n)
			entities.ParEach3(w0, entities.ParOptions{Workers: workers, ChunkSize: 13}, func(_ entities.Entity, m *parMass, p *parPos, v *parVel) {
				p.X += v.DX * m.Inv
				p.Y += v.DY * m.Inv
			})
			if !slices.Equal(snapshotPos(w0, a0), want) {
				t.Fatalf("ParEach3[M,P,V](workers=%d) diverged", workers)
			}

			w1, a1 := makeParWorld(n)
			entities.ParEach3(w1, entities.ParOptions{Workers: workers, ChunkSize: 13}, func(_ entities.Entity, p *parPos, m *parMass, v *parVel) {
				p.X += v.DX * m.Inv
				p.Y += v.DY * m.Inv
			})
			if !slices.Equal(snapshotPos(w1, a1), want) {
				t.Fatalf("ParEach3[P,M,V](workers=%d) diverged", workers)
			}

			w2, a2 := makeParWorld(n)
			entities.ParEach3(w2, entities.ParOptions{Workers: workers, ChunkSize: 13}, func(_ entities.Entity, p *parPos, v *parVel, m *parMass) {
				p.X += v.DX * m.Inv
				p.Y += v.DY * m.Inv
			})
			if !slices.Equal(snapshotPos(w2, a2), want) {
				t.Fatalf("ParEach3[P,V,M](workers=%d) diverged", workers)
			}
		}
	})

	t.Run("ParEach4", func(t *testing.T) {
		refW, refAll := makeParWorld(n)
		entities.Each4(refW, func(_ entities.Entity, p *parPos, v *parVel, m *parMass, tag *parTag) bool {
			p.X += (v.DX + float64(tag.ID)*0.01) * m.Inv
			p.Y += (v.DY - float64(tag.ID)*0.01) * m.Inv
			return true
		})
		want := snapshotPos(refW, refAll)

		for _, workers := range workerCounts {
			// Smallest store (parTag) in each of the 4 positions.
			w0, a0 := makeParWorld(n)
			entities.ParEach4(w0, entities.ParOptions{Workers: workers, ChunkSize: 11}, func(_ entities.Entity, tag *parTag, p *parPos, v *parVel, m *parMass) {
				p.X += (v.DX + float64(tag.ID)*0.01) * m.Inv
				p.Y += (v.DY - float64(tag.ID)*0.01) * m.Inv
			})
			if !slices.Equal(snapshotPos(w0, a0), want) {
				t.Fatalf("ParEach4[T,P,V,M](workers=%d) diverged", workers)
			}

			w1, a1 := makeParWorld(n)
			entities.ParEach4(w1, entities.ParOptions{Workers: workers, ChunkSize: 11}, func(_ entities.Entity, p *parPos, tag *parTag, v *parVel, m *parMass) {
				p.X += (v.DX + float64(tag.ID)*0.01) * m.Inv
				p.Y += (v.DY - float64(tag.ID)*0.01) * m.Inv
			})
			if !slices.Equal(snapshotPos(w1, a1), want) {
				t.Fatalf("ParEach4[P,T,V,M](workers=%d) diverged", workers)
			}

			w2, a2 := makeParWorld(n)
			entities.ParEach4(w2, entities.ParOptions{Workers: workers, ChunkSize: 11}, func(_ entities.Entity, p *parPos, v *parVel, tag *parTag, m *parMass) {
				p.X += (v.DX + float64(tag.ID)*0.01) * m.Inv
				p.Y += (v.DY - float64(tag.ID)*0.01) * m.Inv
			})
			if !slices.Equal(snapshotPos(w2, a2), want) {
				t.Fatalf("ParEach4[P,V,T,M](workers=%d) diverged", workers)
			}

			w3, a3 := makeParWorld(n)
			entities.ParEach4(w3, entities.ParOptions{Workers: workers, ChunkSize: 11}, func(_ entities.Entity, p *parPos, v *parVel, m *parMass, tag *parTag) {
				p.X += (v.DX + float64(tag.ID)*0.01) * m.Inv
				p.Y += (v.DY - float64(tag.ID)*0.01) * m.Inv
			})
			if !slices.Equal(snapshotPos(w3, a3), want) {
				t.Fatalf("ParEach4[P,V,M,T](workers=%d) diverged", workers)
			}
		}
	})

	t.Run("SameTypeParEach2", func(t *testing.T) {
		w, all := makeParWorld(200)
		entities.ParEach2(w, entities.ParOptions{Workers: 4, ChunkSize: 16}, func(_ entities.Entity, a, b *parPos) {
			if a != b {
				t.Errorf("expected identical pointers for same component type")
			}
			a.X += 1.0
		})
		for i, e := range all {
			p, _ := entities.Get[parPos](w, e)
			wantX := float64(float64(i+1)*0.37) + 1.0
			if p.X != wantX {
				t.Fatalf("entity %d: got X=%v, want %v", i, p.X, wantX)
			}
		}
	})
}

type orderedAcc struct {
	sum   float64 // deliberately non-associative IEEE-754 float64
	hash  uint64  // deliberately non-commutative order-sensitive fold
	count int
}

func foldEntity(e entities.Entity, v float64, acc orderedAcc) orderedAcc {
	acc.sum = acc.sum*1.0000001 + v
	acc.hash = (acc.hash*1099511628211 ^ uint64(e)) + math.Float64bits(v)
	acc.count++
	return acc
}

func combineOrdered(a, b orderedAcc) orderedAcc {
	return orderedAcc{
		sum:   a.sum*1.000001 + b.sum,
		hash:  (a.hash*16777619 ^ b.hash) + uint64(b.count),
		count: a.count + b.count,
	}
}

func TestParReduceOrderedDeterminismAcrossWorkers(t *testing.T) {
	w, _ := makeParWorld(1000)
	workerCounts := []int{0, 1, 2, 4, 8}
	chunkSizes := []int{0, 1, 7, 32, 64, 5000}

	for _, cs := range chunkSizes {
		t.Run(fmt.Sprintf("ParReduce1/chunk=%d", cs), func(t *testing.T) {
			base := entities.ParReduce1(w, entities.ParOptions{Workers: 1, ChunkSize: cs},
				func(e entities.Entity, p *parPos, acc orderedAcc) orderedAcc {
					return foldEntity(e, p.X-p.Y, acc)
				}, combineOrdered)
			if base.count != 1000 {
				t.Fatalf("count = %d, want 1000", base.count)
			}
			for _, workers := range workerCounts {
				got := entities.ParReduce1(w, entities.ParOptions{Workers: workers, ChunkSize: cs},
					func(e entities.Entity, p *parPos, acc orderedAcc) orderedAcc {
						return foldEntity(e, p.X-p.Y, acc)
					}, combineOrdered)
				if got.count != base.count || got.hash != base.hash || math.Float64bits(got.sum) != math.Float64bits(base.sum) {
					t.Fatalf("ParReduce1(workers=%d, chunk=%d) = %+v (bits=%x), want %+v (bits=%x)",
						workers, cs, got, math.Float64bits(got.sum), base, math.Float64bits(base.sum))
				}
			}
		})

		t.Run(fmt.Sprintf("ParReduce2/chunk=%d", cs), func(t *testing.T) {
			baseAB := entities.ParReduce2(w, entities.ParOptions{Workers: 1, ChunkSize: cs},
				func(e entities.Entity, p *parPos, v *parVel, acc orderedAcc) orderedAcc {
					return foldEntity(e, p.X*v.DX+p.Y*v.DY, acc)
				}, combineOrdered)
			baseBA := entities.ParReduce2(w, entities.ParOptions{Workers: 1, ChunkSize: cs},
				func(e entities.Entity, v *parVel, p *parPos, acc orderedAcc) orderedAcc {
					return foldEntity(e, p.X*v.DX+p.Y*v.DY, acc)
				}, combineOrdered)
			if baseAB.count != 500 || baseBA != baseAB {
				t.Fatalf("base mismatch: AB=%+v BA=%+v", baseAB, baseBA)
			}
			for _, workers := range workerCounts {
				gotAB := entities.ParReduce2(w, entities.ParOptions{Workers: workers, ChunkSize: cs},
					func(e entities.Entity, p *parPos, v *parVel, acc orderedAcc) orderedAcc {
						return foldEntity(e, p.X*v.DX+p.Y*v.DY, acc)
					}, combineOrdered)
				gotBA := entities.ParReduce2(w, entities.ParOptions{Workers: workers, ChunkSize: cs},
					func(e entities.Entity, v *parVel, p *parPos, acc orderedAcc) orderedAcc {
						return foldEntity(e, p.X*v.DX+p.Y*v.DY, acc)
					}, combineOrdered)
				if gotAB.hash != baseAB.hash || math.Float64bits(gotAB.sum) != math.Float64bits(baseAB.sum) {
					t.Fatalf("ParReduce2[P,V](workers=%d, chunk=%d) diverged", workers, cs)
				}
				if gotBA.hash != baseBA.hash || math.Float64bits(gotBA.sum) != math.Float64bits(baseBA.sum) {
					t.Fatalf("ParReduce2[V,P](workers=%d, chunk=%d) diverged", workers, cs)
				}
			}
		})

		t.Run(fmt.Sprintf("ParReduce3/chunk=%d", cs), func(t *testing.T) {
			base := entities.ParReduce3(w, entities.ParOptions{Workers: 1, ChunkSize: cs},
				func(e entities.Entity, p *parPos, v *parVel, m *parMass, acc orderedAcc) orderedAcc {
					return foldEntity(e, (p.X+v.DX)*m.Inv, acc)
				}, combineOrdered)
			for _, workers := range workerCounts {
				got0 := entities.ParReduce3(w, entities.ParOptions{Workers: workers, ChunkSize: cs},
					func(e entities.Entity, m *parMass, p *parPos, v *parVel, acc orderedAcc) orderedAcc {
						return foldEntity(e, (p.X+v.DX)*m.Inv, acc)
					}, combineOrdered)
				got1 := entities.ParReduce3(w, entities.ParOptions{Workers: workers, ChunkSize: cs},
					func(e entities.Entity, p *parPos, m *parMass, v *parVel, acc orderedAcc) orderedAcc {
						return foldEntity(e, (p.X+v.DX)*m.Inv, acc)
					}, combineOrdered)
				got2 := entities.ParReduce3(w, entities.ParOptions{Workers: workers, ChunkSize: cs},
					func(e entities.Entity, p *parPos, v *parVel, m *parMass, acc orderedAcc) orderedAcc {
						return foldEntity(e, (p.X+v.DX)*m.Inv, acc)
					}, combineOrdered)
				for idx, got := range []orderedAcc{got0, got1, got2} {
					if got.hash != base.hash || math.Float64bits(got.sum) != math.Float64bits(base.sum) || got.count != base.count {
						t.Fatalf("ParReduce3 perm %d (workers=%d, chunk=%d) diverged", idx, workers, cs)
					}
				}
			}
		})

		t.Run(fmt.Sprintf("ParReduce4/chunk=%d", cs), func(t *testing.T) {
			base := entities.ParReduce4(w, entities.ParOptions{Workers: 1, ChunkSize: cs},
				func(e entities.Entity, p *parPos, v *parVel, m *parMass, tag *parTag, acc orderedAcc) orderedAcc {
					return foldEntity(e, (p.X+v.DX+float64(tag.ID))*m.Inv, acc)
				}, combineOrdered)
			for _, workers := range workerCounts {
				got0 := entities.ParReduce4(w, entities.ParOptions{Workers: workers, ChunkSize: cs},
					func(e entities.Entity, tag *parTag, p *parPos, v *parVel, m *parMass, acc orderedAcc) orderedAcc {
						return foldEntity(e, (p.X+v.DX+float64(tag.ID))*m.Inv, acc)
					}, combineOrdered)
				got1 := entities.ParReduce4(w, entities.ParOptions{Workers: workers, ChunkSize: cs},
					func(e entities.Entity, p *parPos, tag *parTag, v *parVel, m *parMass, acc orderedAcc) orderedAcc {
						return foldEntity(e, (p.X+v.DX+float64(tag.ID))*m.Inv, acc)
					}, combineOrdered)
				got2 := entities.ParReduce4(w, entities.ParOptions{Workers: workers, ChunkSize: cs},
					func(e entities.Entity, p *parPos, v *parVel, tag *parTag, m *parMass, acc orderedAcc) orderedAcc {
						return foldEntity(e, (p.X+v.DX+float64(tag.ID))*m.Inv, acc)
					}, combineOrdered)
				got3 := entities.ParReduce4(w, entities.ParOptions{Workers: workers, ChunkSize: cs},
					func(e entities.Entity, p *parPos, v *parVel, m *parMass, tag *parTag, acc orderedAcc) orderedAcc {
						return foldEntity(e, (p.X+v.DX+float64(tag.ID))*m.Inv, acc)
					}, combineOrdered)
				for idx, got := range []orderedAcc{got0, got1, got2, got3} {
					if got.hash != base.hash || math.Float64bits(got.sum) != math.Float64bits(base.sum) || got.count != base.count {
						t.Fatalf("ParReduce4 perm %d (workers=%d, chunk=%d) diverged", idx, workers, cs)
					}
				}
			}
		})
	}
}

func TestParReduceEmptyChunksSkippedDeterministically(t *testing.T) {
	// Construct a world where driver store parPos has 300 entries, but parVel is
	// present only in chunk 0 (indices 0..15) and chunk 4 (indices 64..79), leaving
	// chunks 1..3 and 5..18 completely empty.
	w := entities.NewWorld()
	for i := 0; i < 300; i++ {
		e := w.Spawn()
		entities.Set(w, e, parPos{X: float64(i + 1)})
		if i < 10 || (i >= 64 && i < 74) {
			entities.Set(w, e, parVel{DX: 1})
		}
	}
	// Also test disjoint stores (zero intersection) with non-zero driver chunks.
	wEmpty := entities.NewWorld()
	for i := 0; i < 128; i++ {
		e := wEmpty.Spawn()
		if i < 64 {
			entities.Set(wEmpty, e, parPos{X: float64(i)})
		} else {
			entities.Set(wEmpty, e, parVel{DX: float64(i)})
		}
	}

	minCombine := func(a, b float64) float64 {
		if a < b {
			return a
		}
		return b
	}
	partMin := func(_ entities.Entity, p *parPos, _ *parVel, acc float64) float64 {
		if acc == 0 || p.X < acc {
			return p.X
		}
		return acc
	}

	for _, workers := range []int{1, 2, 4, 8} {
		// With empty middle chunks skipped, minimum stays 1.0 instead of being clobbered by 0.0.
		got := entities.ParReduce2(w, entities.ParOptions{Workers: workers, ChunkSize: 16}, partMin, minCombine)
		if got != 1.0 {
			t.Fatalf("workers=%d: got min %v, want 1.0", workers, got)
		}
		// With disjoint stores, combine is never called and zero is returned.
		combines := 0
		gotEmpty := entities.ParReduce2(wEmpty, entities.ParOptions{Workers: workers, ChunkSize: 16}, partMin, func(a, b float64) float64 {
			combines++
			return minCombine(a, b)
		})
		if gotEmpty != 0 || combines != 0 {
			t.Fatalf("workers=%d: disjoint intersection got %v (combines=%d), want 0 (0)", workers, gotEmpty, combines)
		}
	}
}

func TestParQueryEdgeCasesAndWorkerBound(t *testing.T) {
	// Nil world, empty world, disposed world, missing store, nil callbacks.
	entities.ParEach1[parPos](nil, entities.ParOptions{}, func(entities.Entity, *parPos) { t.Fatal("called on nil world") })
	entities.ParEach2[parPos, parVel](nil, entities.ParOptions{}, func(entities.Entity, *parPos, *parVel) { t.Fatal("called on nil world") })
	entities.ParEach3[parPos, parVel, parMass](nil, entities.ParOptions{}, func(entities.Entity, *parPos, *parVel, *parMass) { t.Fatal("called on nil world") })
	entities.ParEach4[parPos, parVel, parMass, parTag](nil, entities.ParOptions{}, func(entities.Entity, *parPos, *parVel, *parMass, *parTag) { t.Fatal("called on nil world") })

	if r := entities.ParReduce1[parPos, int](nil, entities.ParOptions{}, func(entities.Entity, *parPos, int) int { return 1 }, func(a, b int) int { return a + b }); r != 0 {
		t.Fatalf("nil world ParReduce1 = %d, want 0", r)
	}
	if r := entities.ParReduce2[parPos, parVel, int](nil, entities.ParOptions{}, func(entities.Entity, *parPos, *parVel, int) int { return 1 }, func(a, b int) int { return a + b }); r != 0 {
		t.Fatalf("nil world ParReduce2 = %d, want 0", r)
	}

	w, _ := makeParWorld(256)
	entities.ParEach1[parPos](w, entities.ParOptions{Workers: 4}, nil)
	entities.ParEach2[parPos, parVel](w, entities.ParOptions{Workers: 4}, nil)
	if r := entities.ParReduce2[parPos, parVel, int](w, entities.ParOptions{Workers: 4}, nil, func(a, b int) int { return a + b }); r != 0 {
		t.Fatalf("nil part ParReduce2 = %d, want 0", r)
	}
	if r := entities.ParReduce2[parPos, parVel, int](w, entities.ParOptions{Workers: 4}, func(entities.Entity, *parPos, *parVel, int) int { return 1 }, nil); r != 0 {
		t.Fatalf("nil combine ParReduce2 = %d, want 0", r)
	}

	type unseen struct{}
	entities.ParEach2[parPos, unseen](w, entities.ParOptions{Workers: 4}, func(entities.Entity, *parPos, *unseen) { t.Fatal("called with missing store") })

	// Huge worker count must be clamped to max(64, GOMAXPROCS*2) without spawning thousands of goroutines.
	beforeG := runtime.NumGoroutine()
	sum := entities.ParReduce2(w, entities.ParOptions{Workers: 100000, ChunkSize: 2},
		func(_ entities.Entity, _ *parPos, _ *parVel, acc int) int { return acc + 1 },
		func(a, b int) int { return a + b })
	if sum != 128 {
		t.Fatalf("clamped worker reduce = %d, want 128", sum)
	}
	afterG := runtime.NumGoroutine()
	maxAllowed := max(64, runtime.GOMAXPROCS(0)*2) + 32
	if afterG-beforeG > maxAllowed {
		t.Fatalf("goroutines grew from %d to %d (delta %d > cap %d)", beforeG, afterG, afterG-beforeG, maxAllowed)
	}

	// Extreme chunk sizes (including math.MinInt and math.MaxInt) must never overflow or skip entities.
	for _, cs := range []int{math.MinInt, -5, 0, 1, math.MaxInt - 1, math.MaxInt} {
		for _, workers := range []int{1, 4} {
			opt := entities.ParOptions{Workers: workers, ChunkSize: cs}
			if got := entities.ParReduce1(w, opt, func(_ entities.Entity, _ *parPos, acc int) int { return acc + 1 }, func(a, b int) int { return a + b }); got != 256 {
				t.Fatalf("ParReduce1(workers=%d, chunk=%d) = %d, want 256", workers, cs, got)
			}
			if got := entities.ParReduce2(w, opt, func(_ entities.Entity, _ *parPos, _ *parVel, acc int) int { return acc + 1 }, func(a, b int) int { return a + b }); got != 128 {
				t.Fatalf("ParReduce2(workers=%d, chunk=%d) = %d, want 128", workers, cs, got)
			}
			if got := entities.ParReduce3(w, opt, func(_ entities.Entity, _ *parPos, _ *parVel, _ *parMass, acc int) int { return acc + 1 }, func(a, b int) int { return a + b }); got != 43 {
				t.Fatalf("ParReduce3(workers=%d, chunk=%d) = %d, want 43", workers, cs, got)
			}
			if got := entities.ParReduce4(w, opt, func(_ entities.Entity, _ *parPos, _ *parVel, _ *parMass, _ *parTag, acc int) int { return acc + 1 }, func(a, b int) int { return a + b }); got != 9 {
				t.Fatalf("ParReduce4(workers=%d, chunk=%d) = %d, want 9", workers, cs, got)
			}
			var eachCount int
			if workers == 1 || cs >= 256 {
				entities.ParEach1(w, opt, func(_ entities.Entity, _ *parPos) { eachCount++ })
				if eachCount != 256 {
					t.Fatalf("ParEach1(workers=%d, chunk=%d) visited %d, want 256", workers, cs, eachCount)
				}
			}
		}
	}

	// Single-entity world works across all arities and worker counts.
	singleW, _ := makeParWorld(1)
	for _, workers := range []int{1, 4} {
		opt := entities.ParOptions{Workers: workers, ChunkSize: 1}
		if got := entities.ParReduce4(singleW, opt, func(_ entities.Entity, _ *parPos, _ *parVel, _ *parMass, _ *parTag, acc int) int { return acc + 1 }, func(a, b int) int { return a + b }); got != 1 {
			t.Fatalf("single-entity ParReduce4(workers=%d) = %d, want 1", workers, got)
		}
	}

	// Duplicate type parameters in ParReduce2 and zero-sized tag components must be race-free and deterministic.
	type zeroTag struct{}
	wZero, _ := makeParWorld(256)
	entities.Each1(wZero, func(e entities.Entity, _ *parPos) bool {
		entities.Set(wZero, e, zeroTag{})
		return true
	})
	dup1 := entities.ParReduce2(wZero, entities.ParOptions{Workers: 1, ChunkSize: 16},
		func(_ entities.Entity, a, b *parPos, acc float64) float64 {
			if a != b {
				t.Errorf("expected identical pointers for ParReduce2[parPos, parPos]")
			}
			return acc + a.X
		},
		func(a, b float64) float64 { return a + b },
	)
	dup4 := entities.ParReduce2(wZero, entities.ParOptions{Workers: 4, ChunkSize: 16},
		func(_ entities.Entity, a, b *parPos, acc float64) float64 {
			if a != b {
				t.Errorf("expected identical pointers for ParReduce2[parPos, parPos]")
			}
			return acc + a.X
		},
		func(a, b float64) float64 { return a + b },
	)
	if math.Float64bits(dup1) != math.Float64bits(dup4) {
		t.Fatalf("ParReduce2[parPos, parPos] diverged: workers=1 %v vs workers=4 %v", dup1, dup4)
	}
	entities.ParEach2(wZero, entities.ParOptions{Workers: 4, ChunkSize: 16}, func(_ entities.Entity, p *parPos, tag *zeroTag) {
		*tag = zeroTag{}
		p.X += 0.5
	})

	// Huge chunk count (> maxRetainedParReduceChunks) works cleanly and does not break subsequent calls.
	wLarge, _ := makeParWorld(5000)
	largeSum := entities.ParReduce1(wLarge, entities.ParOptions{Workers: 4, ChunkSize: 1},
		func(_ entities.Entity, _ *parPos, acc int) int { return acc + 1 },
		func(a, b int) int { return a + b })
	if largeSum != 5000 {
		t.Fatalf("large chunk count ParReduce1 = %d, want 5000", largeSum)
	}

	w.Dispose()
	entities.ParEach1[parPos](w, entities.ParOptions{Workers: 4}, func(entities.Entity, *parPos) { t.Fatal("called on disposed world") })
}

func TestParQueryGoexitDoesNotDeadlockOrLeakLock(t *testing.T) {
	w, all := makeParWorld(256)
	target := all[128]
	done := make(chan struct{})
	go func() {
		defer close(done)
		entities.ParEach1(w, entities.ParOptions{Workers: 4, ChunkSize: 16}, func(e entities.Entity, _ *parPos) {
			if e == target {
				runtime.Goexit()
			}
		})
	}()
	<-done

	// World must be cleanly unlocked and pool must remain healthy after Goexit.
	e := w.Spawn()
	if e == entities.Zero {
		t.Fatal("world remained locked after callback runtime.Goexit")
	}
	entities.Set(w, e, parPos{X: 1})
	got := entities.ParReduce1(w, entities.ParOptions{Workers: 4, ChunkSize: 16},
		func(_ entities.Entity, _ *parPos, acc int) int { return acc + 1 },
		func(a, b int) int { return a + b })
	if got != 257 {
		t.Fatalf("post-Goexit ParReduce1 count = %d, want 257", got)
	}
}

func TestParQueryPanicPropagationAndCleanup(t *testing.T) {
	for _, workers := range []int{1, 4, 8} {
		t.Run(fmt.Sprintf("ParEach2/workers=%d", workers), func(t *testing.T) {
			w, all := makeParWorld(300)
			boom := all[100] // even index, has parPos and parVel
			var recovered any
			func() {
				defer func() { recovered = recover() }()
				entities.ParEach2(w, entities.ParOptions{Workers: workers, ChunkSize: 16}, func(e entities.Entity, p *parPos, _ *parVel) {
					if e == boom {
						panic("boom-each")
					}
					p.X += 1
				})
			}()
			if recovered != "boom-each" {
				t.Fatalf("recovered = %v, want boom-each", recovered)
			}
			// World must not be wedged: mutations and subsequent parallel queries must work.
			e := w.Spawn()
			if e == entities.Zero || !w.Alive(e) {
				t.Fatalf("Spawn failed after recovered panic")
			}
			entities.Set(w, e, parPos{X: 1})
			entities.Set(w, e, parVel{DX: 2})
			count := entities.ParReduce2(w, entities.ParOptions{Workers: workers, ChunkSize: 16},
				func(_ entities.Entity, _ *parPos, _ *parVel, acc int) int { return acc + 1 },
				func(a, b int) int { return a + b })
			if count != 151 {
				t.Fatalf("post-panic ParReduce2 count = %d, want 151", count)
			}
		})

		t.Run(fmt.Sprintf("ParReduce2CombinePanic/workers=%d", workers), func(t *testing.T) {
			w, _ := makeParWorld(300)
			var recovered any
			func() {
				defer func() { recovered = recover() }()
				entities.ParReduce2(w, entities.ParOptions{Workers: workers, ChunkSize: 16},
					func(_ entities.Entity, _ *parPos, _ *parVel, acc int) int { return acc + 1 },
					func(a, b int) int { panic("boom-combine") })
			}()
			if recovered != "boom-combine" {
				t.Fatalf("recovered = %v, want boom-combine", recovered)
			}
			// World must remain usable after combine panic.
			e := w.Spawn()
			if e == entities.Zero {
				t.Fatal("Spawn failed after combine panic")
			}
		})
	}

	// Multiple panicking chunks: must recover cleanly and never wedge the pool.
	t.Run("MultiChunkPanic", func(t *testing.T) {
		w, _ := makeParWorld(512)
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			entities.ParEach1(w, entities.ParOptions{Workers: 8, ChunkSize: 16}, func(e entities.Entity, _ *parPos) {
				if e.Index()%16 == 0 {
					panic(fmt.Sprintf("chunk-%d", e.Index()/16))
				}
			})
		}()
		if recovered == nil {
			t.Fatal("expected panic from multi-chunk failure")
		}
		// Subsequent call succeeds cleanly.
		got := entities.ParReduce1(w, entities.ParOptions{Workers: 8, ChunkSize: 16},
			func(_ entities.Entity, _ *parPos, acc int) int { return acc + 1 },
			func(a, b int) int { return a + b })
		if got != 512 {
			t.Fatalf("post multi-panic count = %d, want 512", got)
		}
	})
}

func TestParQueryReadOnlyAndNestedSafe(t *testing.T) {
	w, _ := makeParWorld(300)
	entities.SetResource(w, parObstacle{X: 3, Y: 4, R: 1.5})
	for i := 0; i < 16; i++ {
		o := w.Spawn()
		entities.Set(w, o, parObstacle{X: float64(i * 10), Y: float64(i * 5), R: 2.5})
		w.AddToGroup(o, "obstacles")
	}
	otherW, _ := makeParWorld(128)

	// Run read-only world queries, group lookups, nested serial Each1, and nested ParEach1
	// concurrently across workers and across two Worlds simultaneously.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		entities.ParEach2(w, entities.ParOptions{Workers: 4, ChunkSize: 16}, func(e entities.Entity, p *parPos, v *parVel) {
			if !w.Alive(e) || w.Count() == 0 {
				t.Errorf("unexpected alive/count inside ParEach2")
			}
			if first, ok := w.FirstInGroup("obstacles"); !ok || first == entities.Zero {
				t.Errorf("FirstInGroup(obstacles) failed inside ParEach2")
			}
			groupCount := 0
			w.InGroup("obstacles", func(_ entities.Entity) bool {
				groupCount++
				return true
			})
			if groupCount != 16 {
				t.Errorf("InGroup(obstacles) visited %d entities, want 16", groupCount)
			}
			if r, ok := entities.Resource[parObstacle](w); !ok || r.R != 1.5 {
				t.Errorf("Resource(parObstacle) inside ParEach2 = (%v, %v), want R=1.5", r, ok)
			}
			var pushX float64
			entities.Each1(w, func(_ entities.Entity, ob *parObstacle) bool {
				dx := p.X - ob.X
				if dx*dx < ob.R*ob.R {
					pushX += 0.1
				}
				return true
			})
			entities.Each1Opt[parObstacle, parPos](w, func(_ entities.Entity, ob *parObstacle, opt *parPos) bool {
				if opt != nil {
					pushX += 0.01 * ob.R
				}
				return true
			})
			// Nested parallel reduction over a read-only store must never deadlock or race.
			obsSum := entities.ParReduce1(w, entities.ParOptions{Workers: 2, ChunkSize: 4},
				func(_ entities.Entity, ob *parObstacle, acc float64) float64 { return acc + ob.R },
				func(a, b float64) float64 { return a + b })
			v.DX += pushX + obsSum*0.0001
		})
	}()
	go func() {
		defer wg.Done()
		entities.ParEach2(otherW, entities.ParOptions{Workers: 4, ChunkSize: 16}, func(_ entities.Entity, p *parPos, v *parVel) {
			p.X += v.DX
		})
	}()
	wg.Wait()
}

func TestParReduceDeferredCommandsWorkflow(t *testing.T) {
	run := func(workers int) entities.WorldSnapshot {
		w := entities.NewWorld()
		_ = entities.RegisterCodec[parPos](w, "pos")
		_ = entities.RegisterCodec[parVel](w, "vel")
		loot := entities.With(entities.NewPrefab("loot"), parPos{X: 99, Y: 99})

		for i := 0; i < 320; i++ {
			e := w.Spawn()
			entities.Set(w, e, parPos{X: float64(i), Y: float64(i % 7)})
			entities.Set(w, e, parVel{DX: float64((i % 5) - 2), DY: 1.5})
		}

		// 1. Update components in parallel.
		entities.ParEach2(w, entities.ParOptions{Workers: workers, ChunkSize: 32}, func(_ entities.Entity, p *parPos, v *parVel) {
			p.X += v.DX
			p.Y += v.DY
		})

		// 2. Collect entities needing structural changes in deterministic chunk order.
		toDestroy := entities.ParReduce2(w, entities.ParOptions{Workers: workers, ChunkSize: 32},
			func(e entities.Entity, p *parPos, _ *parVel, acc []entities.Entity) []entities.Entity {
				if int(p.X)%3 == 0 {
					return append(acc, e)
				}
				return acc
			},
			func(a, b []entities.Entity) []entities.Entity {
				return append(a, b...)
			},
		)

		// 3. Apply deferred structural mutations via World.Commands after the parallel query exits.
		cmds := w.Commands()
		for _, e := range toDestroy {
			cmds.Destroy(e)
			drop := cmds.Spawn(loot)
			entities.SetLater(cmds, drop, parVel{DX: 0, DY: -1})
		}
		w.ApplyCommands()

		snap, err := w.Snapshot()
		if err != nil {
			t.Fatalf("Snapshot: %v", err)
		}
		return snap
	}

	want := run(1)
	for _, workers := range []int{2, 4, 8} {
		got := run(workers)
		if len(got.Entities) != len(want.Entities) {
			t.Fatalf("workers=%d: entity count = %d, want %d", workers, len(got.Entities), len(want.Entities))
		}
		for i := range want.Entities {
			if got.Entities[i].Index != want.Entities[i].Index || got.Entities[i].Generation != want.Entities[i].Generation {
				t.Fatalf("workers=%d: entity[%d] = %+v, want %+v", workers, i, got.Entities[i], want.Entities[i])
			}
		}
	}
}

func TestParQueryZeroSteadyStateAllocs(t *testing.T) {
	w, _ := makeParWorld(512)
	for _, workers := range []int{1, 2, 4} {
		opt := entities.ParOptions{Workers: workers, ChunkSize: 32}

		// Warm up pool and typed runner free-lists once.
		entities.ParEach1(w, opt, func(_ entities.Entity, p *parPos) { p.X += 0.001 })
		entities.ParEach2(w, opt, func(_ entities.Entity, p *parPos, v *parVel) { p.X += v.DX * 0.001 })
		entities.ParEach3(w, opt, func(_ entities.Entity, p *parPos, v *parVel, m *parMass) { p.X += v.DX * m.Inv * 0.001 })
		entities.ParEach4(w, opt, func(_ entities.Entity, p *parPos, v *parVel, m *parMass, tag *parTag) {
			p.X += (v.DX + float64(tag.ID)) * m.Inv * 0.0001
		})

		var sink float64
		add := func(a, b float64) float64 { return a + b }
		sink += entities.ParReduce1(w, opt, func(_ entities.Entity, p *parPos, acc float64) float64 { return acc + p.X }, add)
		sink += entities.ParReduce2(w, opt, func(_ entities.Entity, p *parPos, v *parVel, acc float64) float64 { return acc + p.X + v.DX }, add)
		sink += entities.ParReduce3(w, opt, func(_ entities.Entity, p *parPos, v *parVel, m *parMass, acc float64) float64 {
			return acc + p.X*m.Inv + v.DX
		}, add)
		sink += entities.ParReduce4(w, opt, func(_ entities.Entity, p *parPos, v *parVel, m *parMass, tag *parTag, acc float64) float64 {
			return acc + p.X*m.Inv + v.DX + float64(tag.ID)
		}, add)

		checkZero := func(name string, fn func()) {
			t.Helper()
			if a := testing.AllocsPerRun(50, fn); a != 0 {
				t.Fatalf("%s(workers=%d) allocated %.2f times/run, want 0", name, workers, a)
			}
		}

		checkZero("ParEach1", func() {
			entities.ParEach1(w, opt, func(_ entities.Entity, p *parPos) { p.X += 0.001 })
		})
		checkZero("ParEach2", func() {
			entities.ParEach2(w, opt, func(_ entities.Entity, p *parPos, v *parVel) { p.X += v.DX * 0.001 })
		})
		checkZero("ParEach3", func() {
			entities.ParEach3(w, opt, func(_ entities.Entity, p *parPos, v *parVel, m *parMass) { p.X += v.DX * m.Inv * 0.001 })
		})
		checkZero("ParEach4", func() {
			entities.ParEach4(w, opt, func(_ entities.Entity, p *parPos, v *parVel, m *parMass, tag *parTag) {
				p.X += (v.DX + float64(tag.ID)) * m.Inv * 0.0001
			})
		})
		checkZero("ParReduce1", func() {
			sink += entities.ParReduce1(w, opt, func(_ entities.Entity, p *parPos, acc float64) float64 { return acc + p.X }, add)
		})
		checkZero("ParReduce2", func() {
			sink += entities.ParReduce2(w, opt, func(_ entities.Entity, p *parPos, v *parVel, acc float64) float64 { return acc + p.X + v.DX }, add)
		})
		checkZero("ParReduce3", func() {
			sink += entities.ParReduce3(w, opt, func(_ entities.Entity, p *parPos, v *parVel, m *parMass, acc float64) float64 {
				return acc + p.X*m.Inv + v.DX
			}, add)
		})
		checkZero("ParReduce4", func() {
			sink += entities.ParReduce4(w, opt, func(_ entities.Entity, p *parPos, v *parVel, m *parMass, tag *parTag, acc float64) float64 {
				return acc + p.X*m.Inv + v.DX + float64(tag.ID)
			}, add)
		})
		_ = sink
	}
}

type crowdPos struct{ X, Y float64 }
type crowdSteer struct{ VX, VY, GoalX, GoalY, MaxSpeed float64 }

func makeCrowdBenchWorld(n int) (*entities.World, [32]parObstacle) {
	w := entities.NewWorld()
	for i := 0; i < n; i++ {
		e := w.Spawn()
		entities.Set(w, e, crowdPos{X: float64(i%64) * 3.5, Y: float64(i/64) * 3.5})
		entities.Set(w, e, crowdSteer{
			VX:       1.0,
			VY:       0.5,
			GoalX:    250.0 + float64(i%16),
			GoalY:    250.0 + float64((i/16)%16),
			MaxSpeed: 6.0,
		})
	}
	var obs [32]parObstacle
	for i := range obs {
		obs[i] = parObstacle{X: 20 + float64(i%8)*28, Y: 20 + float64(i/8)*52, R: 14}
	}
	return w, obs
}

func stepCrowdUnit(p *crowdPos, s *crowdSteer, obs *[32]parObstacle) float64 {
	const dt = 1.0 / 60.0
	gx := s.GoalX - p.X
	gy := s.GoalY - p.Y
	gd := math.Sqrt(gx*gx + gy*gy + 1e-6)
	fx := (gx / gd) * s.MaxSpeed
	fy := (gy / gd) * s.MaxSpeed
	for i := range obs {
		dx := p.X - obs[i].X
		dy := p.Y - obs[i].Y
		d2 := dx*dx + dy*dy + 1e-6
		inv := 1.0 / math.Sqrt(d2)
		r := obs[i].R + 4.0
		if d2 < r*r {
			push := (r - d2*inv) * 2.5
			fx += dx * inv * push
			fy += dy * inv * push
		} else {
			// Gentle long-range crowd separation/flow influence keeps per-unit cost steady across benchmark iterations.
			fx += dx * inv * (0.05 / (1.0 + d2*0.001))
			fy += dy * inv * (0.05 / (1.0 + d2*0.001))
		}
	}
	s.VX += (fx - s.VX) * 6.0 * dt
	s.VY += (fy - s.VY) * 6.0 * dt
	sp2 := s.VX*s.VX + s.VY*s.VY
	if sp2 > s.MaxSpeed*s.MaxSpeed {
		scale := s.MaxSpeed / math.Sqrt(sp2)
		s.VX *= scale
		s.VY *= scale
	}
	p.X += s.VX * dt
	p.Y += s.VY * dt
	if p.X < 0 {
		p.X += 256
	} else if p.X >= 256 {
		p.X -= 256
	}
	if p.Y < 0 {
		p.Y += 256
	} else if p.Y >= 256 {
		p.Y -= 256
	}
	return sp2
}

func BenchmarkEach2Crowd(b *testing.B) {
	w, obs := makeCrowdBenchWorld(4096)
	step := func(_ entities.Entity, p *crowdPos, s *crowdSteer) bool {
		stepCrowdUnit(p, s, &obs)
		return true
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		entities.Each2(w, step)
	}
}

func BenchmarkParEach2Crowd(b *testing.B) {
	for _, tc := range []struct {
		name    string
		workers int
	}{
		{"workers=1", 1},
		{"workers=0", 0},
	} {
		b.Run(tc.name, func(b *testing.B) {
			w, obs := makeCrowdBenchWorld(4096)
			opt := entities.ParOptions{Workers: tc.workers, ChunkSize: 64}
			step := func(_ entities.Entity, p *crowdPos, s *crowdSteer) {
				stepCrowdUnit(p, s, &obs)
			}
			// Warm up the worker pool, OS threads, goroutine stacks, and runner free-list before measuring steady state.
			for i := 0; i < 32; i++ {
				entities.ParEach2(w, opt, step)
			}
			runtime.GC()
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				entities.ParEach2(w, opt, step)
			}
		})
	}
}

func BenchmarkParReduce2Crowd(b *testing.B) {
	add := func(a, b float64) float64 { return a + b }
	for _, tc := range []struct {
		name    string
		workers int
	}{
		{"workers=1", 1},
		{"workers=0", 0},
	} {
		b.Run(tc.name, func(b *testing.B) {
			w, obs := makeCrowdBenchWorld(4096)
			opt := entities.ParOptions{Workers: tc.workers, ChunkSize: 64}
			part := func(_ entities.Entity, p *crowdPos, s *crowdSteer, acc float64) float64 {
				return acc + stepCrowdUnit(p, s, &obs)
			}
			var sink float64
			for i := 0; i < 32; i++ {
				sink += entities.ParReduce2(w, opt, part, add)
			}
			runtime.GC()
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				sink += entities.ParReduce2(w, opt, part, add)
			}
			_ = sink
		})
	}
}

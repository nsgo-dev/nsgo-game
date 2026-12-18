package entities_test

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
)

type qA struct{ V int }
type qB struct{ V int }
type qC struct{ V int }
type qD struct{ V int }
type qE struct{ V int }
type qF struct{ V int }
type qX struct{}

// wideWorld spawns n entities; every entity has qA, every second one qB, every third one qC and every fifth one qD, so the intersection is the multiples of 30 and each store has a different size.
func wideWorld(n int) (*entities.World, []entities.Entity) {
	w := entities.NewWorld()
	all := make([]entities.Entity, n)
	for i := range all {
		e := w.Spawn()
		all[i] = e
		entities.Set(w, e, qA{i})
		if i%2 == 0 {
			entities.Set(w, e, qB{i})
		}
		if i%3 == 0 {
			entities.Set(w, e, qC{i})
		}
		if i%5 == 0 {
			entities.Set(w, e, qD{i})
		}
	}
	return w, all
}

// wideWorld6 spawns n entities with six differently sized stores:
// qA (every 1), qB (every 2), qC (every 3), qD (every 5), qE (every 7), qF (every 11),
// plus optional exclusion marker qX on every 4th entity.
func wideWorld6(n int) (*entities.World, []entities.Entity) {
	w := entities.NewWorld()
	all := make([]entities.Entity, n)
	for i := range all {
		e := w.Spawn()
		all[i] = e
		entities.Set(w, e, qA{i})
		if i%2 == 0 {
			entities.Set(w, e, qB{i})
		}
		if i%3 == 0 {
			entities.Set(w, e, qC{i})
		}
		if i%5 == 0 {
			entities.Set(w, e, qD{i})
		}
		if i%7 == 0 {
			entities.Set(w, e, qE{i})
		}
		if i%11 == 0 {
			entities.Set(w, e, qF{i})
		}
		if i%4 == 0 {
			entities.Set(w, e, qX{})
		}
	}
	return w, all
}

func TestEach4IntersectionOrder(t *testing.T) {
	w, all := wideWorld(120)
	want := []entities.Entity{all[0], all[30], all[60], all[90]}
	collect := func(name string, each func(fn func(entities.Entity, int) bool)) {
		t.Helper()
		var got []entities.Entity
		each(func(e entities.Entity, v int) bool {
			if all[v] != e {
				t.Fatalf("%s: entity %v handed components of %v", name, e, all[v])
			}
			got = append(got, e)
			return true
		})
		if !slices.Equal(got, want) {
			t.Fatalf("%s: got %v, want %v", name, got, want)
		}
	}
	// Each permutation puts the smallest store (qD) in a different position, so every driver branch runs.
	collect("Each4[A,B,C,D]", func(fn func(entities.Entity, int) bool) {
		entities.Each4[qA, qB, qC, qD](w, func(e entities.Entity, a *qA, b *qB, c *qC, d *qD) bool {
			if a.V != b.V || a.V != c.V || a.V != d.V {
				t.Fatalf("mismatched components %v %v %v %v", a, b, c, d)
			}
			return fn(e, a.V)
		})
	})
	collect("Each4[D,A,B,C]", func(fn func(entities.Entity, int) bool) {
		entities.Each4[qD, qA, qB, qC](w, func(e entities.Entity, d *qD, _ *qA, _ *qB, _ *qC) bool { return fn(e, d.V) })
	})
	collect("Each4[A,D,B,C]", func(fn func(entities.Entity, int) bool) {
		entities.Each4[qA, qD, qB, qC](w, func(e entities.Entity, _ *qA, d *qD, _ *qB, _ *qC) bool { return fn(e, d.V) })
	})
	collect("Each4[A,B,D,C]", func(fn func(entities.Entity, int) bool) {
		entities.Each4[qA, qB, qD, qC](w, func(e entities.Entity, _ *qA, _ *qB, d *qD, _ *qC) bool { return fn(e, d.V) })
	})

	stopped := 0
	entities.Each4[qA, qB, qC, qD](w, func(entities.Entity, *qA, *qB, *qC, *qD) bool {
		stopped++
		return false
	})
	if stopped != 1 {
		t.Fatalf("early stop visited %d entities, want 1", stopped)
	}

	type absent struct{}
	entities.Each4[qA, qB, qC, absent](w, func(entities.Entity, *qA, *qB, *qC, *absent) bool {
		t.Fatal("visited an entity without a component that has no store")
		return false
	})
}

func TestEach5AndEach6IntersectionOrder(t *testing.T) {
	// 2*3*5*7 = 210 for Each5; 2*3*5*7*11 = 2310 for Each6.
	w, all := wideWorld6(4620)
	want5 := []entities.Entity{
		all[0], all[210], all[420], all[630], all[840], all[1050],
		all[1260], all[1470], all[1680], all[1890], all[2100], all[2310],
		all[2520], all[2730], all[2940], all[3150], all[3360], all[3570],
		all[3780], all[3990], all[4200], all[4410],
	}
	want6 := []entities.Entity{all[0], all[2310]}

	// Rotate smallest store (qE) across all 5 positions of Each5.
	each5Cases := []struct {
		name string
		run  func(out *[]entities.Entity)
	}{
		{"Each5[A,B,C,D,E]", func(out *[]entities.Entity) {
			entities.Each5[qA, qB, qC, qD, qE](w, func(e entities.Entity, a *qA, b *qB, c *qC, d *qD, qe *qE) bool {
				if a.V != b.V || a.V != c.V || a.V != d.V || a.V != qe.V {
					t.Fatalf("mismatched Each5 values: %v %v %v %v %v", a, b, c, d, qe)
				}
				*out = append(*out, e)
				return true
			})
		}},
		{"Each5[E,A,B,C,D]", func(out *[]entities.Entity) {
			entities.Each5[qE, qA, qB, qC, qD](w, func(e entities.Entity, _ *qE, _ *qA, _ *qB, _ *qC, _ *qD) bool {
				*out = append(*out, e)
				return true
			})
		}},
		{"Each5[A,E,B,C,D]", func(out *[]entities.Entity) {
			entities.Each5[qA, qE, qB, qC, qD](w, func(e entities.Entity, _ *qA, _ *qE, _ *qB, _ *qC, _ *qD) bool {
				*out = append(*out, e)
				return true
			})
		}},
		{"Each5[A,B,E,C,D]", func(out *[]entities.Entity) {
			entities.Each5[qA, qB, qE, qC, qD](w, func(e entities.Entity, _ *qA, _ *qB, _ *qE, _ *qC, _ *qD) bool {
				*out = append(*out, e)
				return true
			})
		}},
		{"Each5[A,B,C,E,D]", func(out *[]entities.Entity) {
			entities.Each5[qA, qB, qC, qE, qD](w, func(e entities.Entity, _ *qA, _ *qB, _ *qC, _ *qE, _ *qD) bool {
				*out = append(*out, e)
				return true
			})
		}},
	}
	for _, tc := range each5Cases {
		var got []entities.Entity
		tc.run(&got)
		if !slices.Equal(got, want5) {
			t.Fatalf("%s: got %v, want %v", tc.name, got, want5)
		}
	}

	// Rotate smallest store (qF) across all 6 positions of Each6.
	each6Cases := []struct {
		name string
		run  func(out *[]entities.Entity)
	}{
		{"Each6[A,B,C,D,E,F]", func(out *[]entities.Entity) {
			entities.Each6[qA, qB, qC, qD, qE, qF](w, func(e entities.Entity, a *qA, b *qB, c *qC, d *qD, qe *qE, f *qF) bool {
				if a.V != b.V || a.V != c.V || a.V != d.V || a.V != qe.V || a.V != f.V {
					t.Fatalf("mismatched Each6 values: %v %v %v %v %v %v", a, b, c, d, qe, f)
				}
				*out = append(*out, e)
				return true
			})
		}},
		{"Each6[F,A,B,C,D,E]", func(out *[]entities.Entity) {
			entities.Each6[qF, qA, qB, qC, qD, qE](w, func(e entities.Entity, _ *qF, _ *qA, _ *qB, _ *qC, _ *qD, _ *qE) bool {
				*out = append(*out, e)
				return true
			})
		}},
		{"Each6[A,F,B,C,D,E]", func(out *[]entities.Entity) {
			entities.Each6[qA, qF, qB, qC, qD, qE](w, func(e entities.Entity, _ *qA, _ *qF, _ *qB, _ *qC, _ *qD, _ *qE) bool {
				*out = append(*out, e)
				return true
			})
		}},
		{"Each6[A,B,F,C,D,E]", func(out *[]entities.Entity) {
			entities.Each6[qA, qB, qF, qC, qD, qE](w, func(e entities.Entity, _ *qA, _ *qB, _ *qF, _ *qC, _ *qD, _ *qE) bool {
				*out = append(*out, e)
				return true
			})
		}},
		{"Each6[A,B,C,F,D,E]", func(out *[]entities.Entity) {
			entities.Each6[qA, qB, qC, qF, qD, qE](w, func(e entities.Entity, _ *qA, _ *qB, _ *qC, _ *qF, _ *qD, _ *qE) bool {
				*out = append(*out, e)
				return true
			})
		}},
		{"Each6[A,B,C,D,F,E]", func(out *[]entities.Entity) {
			entities.Each6[qA, qB, qC, qD, qF, qE](w, func(e entities.Entity, _ *qA, _ *qB, _ *qC, _ *qD, _ *qF, _ *qE) bool {
				*out = append(*out, e)
				return true
			})
		}},
	}
	for _, tc := range each6Cases {
		var got []entities.Entity
		tc.run(&got)
		if !slices.Equal(got, want6) {
			t.Fatalf("%s: got %v, want %v", tc.name, got, want6)
		}
	}

	// Early stop and missing store checks for Each5 and Each6.
	stopped5 := 0
	entities.Each5[qA, qB, qC, qD, qE](w, func(entities.Entity, *qA, *qB, *qC, *qD, *qE) bool {
		stopped5++
		return false
	})
	if stopped5 != 1 {
		t.Fatalf("Each5 early stop visited %d, want 1", stopped5)
	}
	stopped6 := 0
	entities.Each6[qA, qB, qC, qD, qE, qF](w, func(entities.Entity, *qA, *qB, *qC, *qD, *qE, *qF) bool {
		stopped6++
		return false
	})
	if stopped6 != 1 {
		t.Fatalf("Each6 early stop visited %d, want 1", stopped6)
	}

	type absent struct{}
	entities.Each5[qA, qB, qC, qD, absent](w, func(entities.Entity, *qA, *qB, *qC, *qD, *absent) bool {
		t.Fatal("Each5 visited entity with absent store")
		return false
	})
	entities.Each6[qA, qB, qC, qD, qE, absent](w, func(entities.Entity, *qA, *qB, *qC, *qD, *qE, *absent) bool {
		t.Fatal("Each6 visited entity with absent store")
		return false
	})
}

func TestWideQueriesWithoutExclusion(t *testing.T) {
	// 2310 % 4 == 2 (not excluded), 0 % 4 == 0 (excluded).
	// For multiples of 30 in [0, 120): 0 (excl), 30 (keep), 60 (excl), 90 (keep).
	// For multiples of 210 in [0, 840): 0 (excl), 210 (keep), 420 (excl), 630 (keep).
	w, all := wideWorld6(4620)

	var got4 []entities.Entity
	entities.Each4Without[qA, qB, qC, qD, qX](w, func(e entities.Entity, a *qA, _ *qB, _ *qC, _ *qD) bool {
		if a.V < 120 {
			got4 = append(got4, e)
		}
		return true
	})
	if want := []entities.Entity{all[30], all[90]}; !slices.Equal(got4, want) {
		t.Fatalf("Each4Without = %v, want %v", got4, want)
	}

	var got5 []entities.Entity
	entities.Each5Without[qA, qB, qC, qD, qE, qX](w, func(e entities.Entity, a *qA, _ *qB, _ *qC, _ *qD, _ *qE) bool {
		if a.V < 840 {
			got5 = append(got5, e)
		}
		return true
	})
	if want := []entities.Entity{all[210], all[630]}; !slices.Equal(got5, want) {
		t.Fatalf("Each5Without = %v, want %v", got5, want)
	}

	var got6 []entities.Entity
	entities.Each6Without[qA, qB, qC, qD, qE, qF, qX](w, func(e entities.Entity, _ *qA, _ *qB, _ *qC, _ *qD, _ *qE, _ *qF) bool {
		got6 = append(got6, e)
		return true
	})
	if want := []entities.Entity{all[2310]}; !slices.Equal(got6, want) {
		t.Fatalf("Each6Without = %v, want %v", got6, want)
	}

	// Absent exclusion store visits the full intersection.
	type neverSet struct{}
	var got6NoExcl []entities.Entity
	entities.Each6Without[qA, qB, qC, qD, qE, qF, neverSet](w, func(e entities.Entity, _ *qA, _ *qB, _ *qC, _ *qD, _ *qE, _ *qF) bool {
		got6NoExcl = append(got6NoExcl, e)
		return true
	})
	if want := []entities.Entity{all[0], all[2310]}; !slices.Equal(got6NoExcl, want) {
		t.Fatalf("Each6Without absent exclusion = %v, want %v", got6NoExcl, want)
	}

	// Excluding a required component visits nothing.
	entities.Each4Without[qA, qB, qC, qD, qA](w, func(entities.Entity, *qA, *qB, *qC, *qD) bool {
		t.Fatal("Each4Without excluding required type A should visit nothing")
		return false
	})
}

func TestWideQueriesDuplicateTypeArgsAndNilSafety(t *testing.T) {
	w, all := wideWorld6(420)

	var dup4 []entities.Entity
	entities.Each4[qA, qA, qC, qD](w, func(e entities.Entity, a1 *qA, a2 *qA, c *qC, d *qD) bool {
		if a1 != a2 || a1.V != c.V || a1.V != d.V {
			t.Fatalf("duplicate type args gave mismatched pointers: %p vs %p", a1, a2)
		}
		if a1.V < 60 {
			dup4 = append(dup4, e)
		}
		return true
	})
	if want := []entities.Entity{all[0], all[15], all[30], all[45]}; !slices.Equal(dup4, want) {
		t.Fatalf("Each4[A,A,C,D] = %v, want %v", dup4, want)
	}

	var dup5 []entities.Entity
	entities.Each5[qA, qB, qA, qC, qD](w, func(e entities.Entity, a1 *qA, _ *qB, a2 *qA, _ *qC, _ *qD) bool {
		if a1 != a2 {
			t.Fatalf("Each5 duplicate type args gave distinct pointers")
		}
		if a1.V < 90 {
			dup5 = append(dup5, e)
		}
		return true
	})
	if want := []entities.Entity{all[0], all[30], all[60]}; !slices.Equal(dup5, want) {
		t.Fatalf("Each5[A,B,A,C,D] = %v, want %v", dup5, want)
	}

	var dup6 []entities.Entity
	entities.Each6[qA, qB, qC, qD, qE, qE](w, func(e entities.Entity, _ *qA, _ *qB, _ *qC, _ *qD, e1 *qE, e2 *qE) bool {
		if e1 != e2 {
			t.Fatalf("Each6 duplicate type args gave distinct pointers")
		}
		dup6 = append(dup6, e)
		return true
	})
	if want := []entities.Entity{all[0], all[210]}; !slices.Equal(dup6, want) {
		t.Fatalf("Each6[A,B,C,D,E,E] = %v, want %v", dup6, want)
	}

	// Nil world, disposed world, and nil callback must be safe no-ops.
	entities.Each4[qA, qB, qC, qD](nil, func(entities.Entity, *qA, *qB, *qC, *qD) bool { t.Fatal("nil world"); return false })
	entities.Each5[qA, qB, qC, qD, qE](nil, func(entities.Entity, *qA, *qB, *qC, *qD, *qE) bool { t.Fatal("nil world"); return false })
	entities.Each6[qA, qB, qC, qD, qE, qF](nil, func(entities.Entity, *qA, *qB, *qC, *qD, *qE, *qF) bool { t.Fatal("nil world"); return false })
	entities.Each4[qA, qB, qC, qD](w, nil)
	entities.Each5[qA, qB, qC, qD, qE](w, nil)
	entities.Each6[qA, qB, qC, qD, qE, qF](w, nil)
	entities.Each4Without[qA, qB, qC, qD, qX](w, nil)
	entities.Each5Without[qA, qB, qC, qD, qE, qX](w, nil)
	entities.Each6Without[qA, qB, qC, qD, qE, qF, qX](w, nil)

	w.Dispose()
	entities.Each4[qA, qB, qC, qD](w, func(entities.Entity, *qA, *qB, *qC, *qD) bool { t.Fatal("disposed world"); return false })
	entities.Each5[qA, qB, qC, qD, qE](w, func(entities.Entity, *qA, *qB, *qC, *qD, *qE) bool { t.Fatal("disposed world"); return false })
	entities.Each6[qA, qB, qC, qD, qE, qF](w, func(entities.Entity, *qA, *qB, *qC, *qD, *qE, *qF) bool { t.Fatal("disposed world"); return false })
}

func TestEach4DestroyVisitedEntity(t *testing.T) {
	w, _ := wideWorld(120)
	visited := 0
	entities.Each4[qA, qB, qC, qD](w, func(e entities.Entity, _ *qA, _ *qB, _ *qC, _ *qD) bool {
		visited++
		w.Destroy(e)
		return true
	})
	if visited != 4 {
		t.Fatalf("visited %d entities while destroying them, want 4", visited)
	}
	entities.Each4[qA, qB, qC, qD](w, func(e entities.Entity, _ *qA, _ *qB, _ *qC, _ *qD) bool {
		t.Fatalf("entity %v survived destruction", e)
		return false
	})
}

func TestEach4StructuralMutationsDuringIteration(t *testing.T) {
	// Removing the driver component (qD) on the visited entity must not skip subsequent matches.
	w, _ := wideWorld(120)
	visited := 0
	entities.Each4[qA, qB, qC, qD](w, func(e entities.Entity, _ *qA, _ *qB, _ *qC, _ *qD) bool {
		visited++
		entities.Remove[qD](w, e)
		return true
	})
	if visited != 4 {
		t.Fatalf("visited %d entities while removing driver component, want 4", visited)
	}

	// Clear and Reset inside Each4 must exit cleanly and leave iterDepth/queryDepth at 0.
	for _, mode := range []string{"clear", "reset"} {
		w2, _ := wideWorld(120)
		hits := 0
		entities.Each4[qA, qB, qC, qD](w2, func(entities.Entity, *qA, *qB, *qC, *qD) bool {
			hits++
			if mode == "clear" {
				w2.Clear()
			} else {
				w2.Reset()
			}
			return true
		})
		if hits != 1 {
			t.Fatalf("%s inside Each4 visited %d, want 1", mode, hits)
		}
		fired := false
		entities.OnAdd[qA](w2, func(entities.Entity, *qA) { fired = true })
		e := w2.Spawn()
		entities.Set(w2, e, qA{1})
		if !fired {
			t.Fatalf("OnAdd did not fire synchronously after %s in Each4 (leaked iterDepth)", mode)
		}
	}
}

func TestEach5AndEach6DestroyVisitedEntityAndDeferHooks(t *testing.T) {
	t.Run("Each5", func(t *testing.T) {
		w, _ := wideWorld6(630) // matches 0, 210, 420
		inQuery := false
		hookRanInQuery := false
		removed := 0
		entities.OnRemove[qA](w, func(entities.Entity, *qA) {
			if inQuery {
				hookRanInQuery = true
			}
			removed++
		})
		visited := 0
		entities.Each5[qA, qB, qC, qD, qE](w, func(e entities.Entity, _ *qA, _ *qB, _ *qC, _ *qD, _ *qE) bool {
			inQuery = true
			visited++
			w.Destroy(e)
			inQuery = false
			return true
		})
		if visited != 3 || removed != 3 || hookRanInQuery {
			t.Fatalf("Each5 visited=%d removed=%d hookRanInQuery=%v, want 3/3/false", visited, removed, hookRanInQuery)
		}
	})

	t.Run("Each6Without", func(t *testing.T) {
		w, _ := wideWorld6(7000) // multiples of 2310: 0 (excl), 2310 (keep), 4620 (excl), 6930 (keep)
		inQuery := false
		hookRanInQuery := false
		removed := 0
		entities.OnRemove[qF](w, func(entities.Entity, *qF) {
			if inQuery {
				hookRanInQuery = true
			}
			removed++
		})
		visited := 0
		entities.Each6Without[qA, qB, qC, qD, qE, qF, qX](w, func(e entities.Entity, _ *qA, _ *qB, _ *qC, _ *qD, _ *qE, _ *qF) bool {
			inQuery = true
			visited++
			w.Destroy(e)
			inQuery = false
			return true
		})
		if visited != 2 || removed != 2 || hookRanInQuery {
			t.Fatalf("Each6Without visited=%d removed=%d hookRanInQuery=%v, want 2/2/false", visited, removed, hookRanInQuery)
		}
	})
}

func TestEach4ZeroAllocs(t *testing.T) {
	w, _ := wideWorld(120)
	var sum int
	if a := testing.AllocsPerRun(100, func() {
		entities.Each4[qA, qB, qC, qD](w, func(_ entities.Entity, a *qA, b *qB, c *qC, d *qD) bool {
			sum += a.V + b.V + c.V + d.V
			return true
		})
	}); a != 0 {
		t.Fatalf("Each4 allocated %.1f times/run, want 0", a)
	}
	_ = sum
}

func TestWideQueriesZeroAllocs(t *testing.T) {
	w, _ := wideWorld6(2320)
	var sum int
	checks := []struct {
		name string
		fn   func()
	}{
		{"Each4Without", func() {
			entities.Each4Without[qA, qB, qC, qD, qX](w, func(_ entities.Entity, a *qA, b *qB, c *qC, d *qD) bool {
				sum += a.V + b.V + c.V + d.V
				return true
			})
		}},
		{"Each5", func() {
			entities.Each5[qA, qB, qC, qD, qE](w, func(_ entities.Entity, a *qA, b *qB, c *qC, d *qD, e *qE) bool {
				sum += a.V + b.V + c.V + d.V + e.V
				return true
			})
		}},
		{"Each5Without", func() {
			entities.Each5Without[qA, qB, qC, qD, qE, qX](w, func(_ entities.Entity, a *qA, b *qB, c *qC, d *qD, e *qE) bool {
				sum += a.V + b.V + c.V + d.V + e.V
				return true
			})
		}},
		{"Each6", func() {
			entities.Each6[qA, qB, qC, qD, qE, qF](w, func(_ entities.Entity, a *qA, b *qB, c *qC, d *qD, e *qE, f *qF) bool {
				sum += a.V + b.V + c.V + d.V + e.V + f.V
				return true
			})
		}},
		{"Each6Without", func() {
			entities.Each6Without[qA, qB, qC, qD, qE, qF, qX](w, func(_ entities.Entity, a *qA, b *qB, c *qC, d *qD, e *qE, f *qF) bool {
				sum += a.V + b.V + c.V + d.V + e.V + f.V
				return true
			})
		}},
	}
	for _, tc := range checks {
		if a := testing.AllocsPerRun(100, tc.fn); a != 0 {
			t.Fatalf("%s allocated %.1f times/run, want 0", tc.name, a)
		}
	}
	_ = sum
}

func BenchmarkEach4(b *testing.B) {
	w, _ := wideWorld(10000)
	b.ReportAllocs()
	var sum int
	for b.Loop() {
		entities.Each4[qA, qB, qC, qD](w, func(_ entities.Entity, a *qA, b *qB, c *qC, d *qD) bool {
			sum += a.V + b.V + c.V + d.V
			return true
		})
	}
	_ = sum
}

// BenchmarkEach3PlusGet is the pattern Each4 replaces: a three-component query with a sparse Get for the fourth component.
func BenchmarkEach3PlusGet(b *testing.B) {
	w, _ := wideWorld(10000)
	b.ReportAllocs()
	var sum int
	for b.Loop() {
		entities.Each3[qA, qB, qC](w, func(e entities.Entity, a *qA, b *qB, c *qC) bool {
			if d, ok := entities.Get[qD](w, e); ok {
				sum += a.V + b.V + c.V + d.V
			}
			return true
		})
	}
	_ = sum
}

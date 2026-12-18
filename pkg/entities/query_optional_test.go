package entities_test

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
)

func TestEach2OptNilWhenOptionalMissing(t *testing.T) {
	w := entities.NewWorld()
	a := w.Spawn()
	b := w.Spawn()
	entities.Set(w, a, 1)
	entities.Set(w, a, "a")
	entities.Set(w, b, 2)
	entities.Set(w, b, "b")
	entities.Set(w, b, true)
	var nils, full int
	entities.Each2Opt[int, string, bool](w, func(_ entities.Entity, _ *int, _ *string, c *bool) bool {
		if c == nil {
			nils++
		} else {
			full++
		}
		return true
	})
	if nils != 1 || full != 1 {
		t.Fatalf("nil=%d full=%d", nils, full)
	}
}

func TestEach1OptAndEach3OptOptionalBehavior(t *testing.T) {
	type shield struct{ HP int }
	type dead struct{}

	w := entities.NewWorld()
	// Create entities so required stores have distinct sizes and optional store has fewer entries.
	// Only entities 0, 6, 12 have qA+qB+qC; entities 0 and 12 have shield; entity 12 is dead.
	all := make([]entities.Entity, 15)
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
		if i%4 == 0 {
			entities.Set(w, e, shield{HP: i + 10})
		}
		if i == 12 {
			entities.Set(w, e, dead{})
		}
	}

	// Each1Opt: visits every qA entity, passes live *shield iff present.
	var got1 []entities.Entity
	withShield := 0
	entities.Each1Opt[qA, shield](w, func(e entities.Entity, a *qA, sh *shield) bool {
		got1 = append(got1, e)
		wantShield := a.V%4 == 0
		if (sh != nil) != wantShield {
			t.Fatalf("Each1Opt entity %d: sh=%v, wantShield=%v", a.V, sh, wantShield)
		}
		if sh != nil {
			withShield++
			sh.HP += 1
		}
		return true
	})
	if !slices.Equal(got1, all) || withShield != 4 {
		t.Fatalf("Each1Opt visited=%d withShield=%d, want 15/4", len(got1), withShield)
	}
	// Mutation through optional pointer updated the live store.
	if sh, ok := entities.Get[shield](w, all[0]); !ok || sh.HP != 11 {
		t.Fatalf("shield after Each1Opt mutation = (%v, %v), want 11", sh, ok)
	}

	// Each3Opt: smallest required store (qC) rotated across all 3 required positions.
	want3 := []entities.Entity{all[0], all[6], all[12]}
	check3 := func(name string, run func(cb func(entities.Entity, int, *shield) bool)) {
		t.Helper()
		var got []entities.Entity
		run(func(e entities.Entity, v int, sh *shield) bool {
			got = append(got, e)
			wantPresent := v%4 == 0
			if (sh != nil) != wantPresent {
				t.Fatalf("%s entity %d: sh=%v, wantPresent=%v", name, v, sh, wantPresent)
			}
			return true
		})
		if !slices.Equal(got, want3) {
			t.Fatalf("%s: got %v, want %v", name, got, want3)
		}
	}
	check3("Each3Opt[A,B,C,shield]", func(cb func(entities.Entity, int, *shield) bool) {
		entities.Each3Opt[qA, qB, qC, shield](w, func(e entities.Entity, a *qA, _ *qB, _ *qC, sh *shield) bool {
			return cb(e, a.V, sh)
		})
	})
	check3("Each3Opt[C,A,B,shield]", func(cb func(entities.Entity, int, *shield) bool) {
		entities.Each3Opt[qC, qA, qB, shield](w, func(e entities.Entity, c *qC, _ *qA, _ *qB, sh *shield) bool {
			return cb(e, c.V, sh)
		})
	})
	check3("Each3Opt[A,C,B,shield]", func(cb func(entities.Entity, int, *shield) bool) {
		entities.Each3Opt[qA, qC, qB, shield](w, func(e entities.Entity, _ *qA, c *qC, _ *qB, sh *shield) bool {
			return cb(e, c.V, sh)
		})
	})

	// Optional store completely absent still visits all required matches with nil optional pointer.
	type absentOpt struct{}
	var absentGot []entities.Entity
	entities.Each3Opt[qA, qB, qC, absentOpt](w, func(e entities.Entity, _ *qA, _ *qB, _ *qC, o *absentOpt) bool {
		if o != nil {
			t.Fatalf("absent optional component returned non-nil pointer %v", o)
		}
		absentGot = append(absentGot, e)
		return true
	})
	if !slices.Equal(absentGot, want3) {
		t.Fatalf("Each3Opt with absent optional = %v, want %v", absentGot, want3)
	}

	// Missing required store visits nothing even when optional store is populated.
	type absentReq struct{}
	entities.Each3Opt[qA, qB, absentReq, shield](w, func(entities.Entity, *qA, *qB, *absentReq, *shield) bool {
		t.Fatal("Each3Opt visited entity when a required store is missing")
		return false
	})

	// Exclusion composition: Each1OptWithout, Each2OptWithout, Each3OptWithout.
	var got1NoDead []entities.Entity
	entities.Each1OptWithout[qA, shield, dead](w, func(e entities.Entity, a *qA, sh *shield) bool {
		if e == all[12] {
			t.Fatal("Each1OptWithout visited excluded entity")
		}
		if (sh != nil) != (a.V%4 == 0) {
			t.Fatalf("Each1OptWithout entity %d: unexpected shield pointer %v", a.V, sh)
		}
		got1NoDead = append(got1NoDead, e)
		return true
	})
	if len(got1NoDead) != 14 {
		t.Fatalf("Each1OptWithout visited %d, want 14", len(got1NoDead))
	}

	var got2NoDead []entities.Entity
	entities.Each2OptWithout[qA, qB, shield, dead](w, func(e entities.Entity, _ *qA, _ *qB, _ *shield) bool {
		got2NoDead = append(got2NoDead, e)
		return true
	})
	// Even indices in [0,15) excluding 12: 0, 2, 4, 6, 8, 10, 14.
	want2NoDead := []entities.Entity{all[0], all[2], all[4], all[6], all[8], all[10], all[14]}
	if !slices.Equal(got2NoDead, want2NoDead) {
		t.Fatalf("Each2OptWithout = %v, want %v", got2NoDead, want2NoDead)
	}

	var got3NoDead []entities.Entity
	entities.Each3OptWithout[qA, qB, qC, shield, dead](w, func(e entities.Entity, a *qA, _ *qB, _ *qC, sh *shield) bool {
		if (sh != nil) != (a.V == 0) {
			t.Fatalf("Each3OptWithout entity %d: sh=%v", a.V, sh)
		}
		got3NoDead = append(got3NoDead, e)
		return true
	})
	if want := []entities.Entity{all[0], all[6]}; !slices.Equal(got3NoDead, want) {
		t.Fatalf("Each3OptWithout = %v, want %v", got3NoDead, want)
	}
}

func TestOptionalQueriesDestroyAndHookDeferral(t *testing.T) {
	type shield struct{ HP int }
	w := entities.NewWorld()
	for i := range 6 {
		e := w.Spawn()
		entities.Set(w, e, qA{i})
		entities.Set(w, e, qB{i})
		entities.Set(w, e, qC{i})
		if i%2 == 0 {
			entities.Set(w, e, shield{HP: i})
		}
	}
	inQuery := false
	hookInQuery := false
	removedShield := 0
	entities.OnRemove[shield](w, func(entities.Entity, *shield) {
		if inQuery {
			hookInQuery = true
		}
		removedShield++
	})
	visited := 0
	entities.Each3Opt[qA, qB, qC, shield](w, func(e entities.Entity, _ *qA, _ *qB, _ *qC, _ *shield) bool {
		inQuery = true
		visited++
		w.Destroy(e)
		inQuery = false
		return true
	})
	if visited != 6 || removedShield != 3 || hookInQuery {
		t.Fatalf("visited=%d removedShield=%d hookInQuery=%v, want 6/3/false", visited, removedShield, hookInQuery)
	}
}

func TestOptionalQueriesDuplicateTypeArgsAndStructuralMutations(t *testing.T) {
	type shield struct{ HP int }
	w := entities.NewWorld()
	all := make([]entities.Entity, 6)
	for i := range all {
		e := w.Spawn()
		all[i] = e
		entities.Set(w, e, qA{i})
		if i%2 == 0 {
			entities.Set(w, e, qB{i})
		}
		if i%3 == 0 {
			entities.Set(w, e, shield{HP: i + 1})
		}
	}

	// Duplicate required/optional/excluded type parameters must keep iterDepth balanced and alias cleanly.
	count1 := 0
	entities.Each1Opt[qA, qA](w, func(_ entities.Entity, a *qA, opt *qA) bool {
		if opt != a {
			t.Fatalf("Each1Opt[A,A]: expected aliasing pointers, got %p vs %p", a, opt)
		}
		count1++
		return true
	})
	if count1 != len(all) {
		t.Fatalf("Each1Opt[A,A] visited %d, want %d", count1, len(all))
	}

	count2 := 0
	entities.Each2Opt[qA, qA, shield](w, func(_ entities.Entity, a1, a2 *qA, sh *shield) bool {
		if a1 != a2 {
			t.Fatalf("Each2Opt[A,A,shield]: expected aliasing pointers, got %p vs %p", a1, a2)
		}
		if (sh != nil) != (a1.V%3 == 0) {
			t.Fatalf("Each2Opt[A,A,shield] entity %d: unexpected shield %v", a1.V, sh)
		}
		count2++
		return true
	})
	if count2 != len(all) {
		t.Fatalf("Each2Opt[A,A,shield] visited %d, want %d", count2, len(all))
	}

	count2OptReq := 0
	entities.Each2Opt[qA, qB, qA](w, func(_ entities.Entity, a *qA, _ *qB, opt *qA) bool {
		if opt != a {
			t.Fatalf("Each2Opt[A,B,A]: expected opt == a, got %p vs %p", opt, a)
		}
		count2OptReq++
		return true
	})
	if count2OptReq != 3 {
		t.Fatalf("Each2Opt[A,B,A] visited %d, want 3", count2OptReq)
	}

	// Excluding the optional type yields only entities lacking it, always with nil *shield.
	var noShield []entities.Entity
	entities.Each1OptWithout[qA, shield, shield](w, func(e entities.Entity, _ *qA, sh *shield) bool {
		if sh != nil {
			t.Fatalf("Each1OptWithout[A,shield,shield]: got non-nil shield %v", sh)
		}
		noShield = append(noShield, e)
		return true
	})
	if want := []entities.Entity{all[1], all[2], all[4], all[5]}; !slices.Equal(noShield, want) {
		t.Fatalf("Each1OptWithout[A,shield,shield] = %v, want %v", noShield, want)
	}

	// Excluding a required type visits nothing.
	entities.Each1OptWithout[qA, shield, qA](w, func(entities.Entity, *qA, *shield) bool {
		t.Fatal("Each1OptWithout[A,shield,A] visited an entity")
		return false
	})

	// Removing optional component during Each1Opt defers OnRemove[shield] until query exit.
	inQuery := false
	hookInQuery := false
	removed := 0
	entities.OnRemove[shield](w, func(entities.Entity, *shield) {
		if inQuery {
			hookInQuery = true
		}
		removed++
	})
	entities.Each1Opt[qA, shield](w, func(e entities.Entity, _ *qA, sh *shield) bool {
		inQuery = true
		if sh != nil {
			entities.Remove[shield](w, e)
		}
		inQuery = false
		return true
	})
	if removed != 2 || hookInQuery {
		t.Fatalf("Remove[shield] in Each1Opt: removed=%d hookInQuery=%v, want 2/false", removed, hookInQuery)
	}

	// Calling Clear and Reset inside Each2Opt exits cleanly and restores iterDepth/queryDepth.
	t.Run("ClearAndResetDuringIteration", func(t *testing.T) {
		for _, mode := range []string{"clear", "reset"} {
			w2 := entities.NewWorld()
			for i := range 4 {
				e := w2.Spawn()
				entities.Set(w2, e, qA{i})
				entities.Set(w2, e, qB{i})
				entities.Set(w2, e, shield{HP: i})
			}
			visited := 0
			entities.Each2Opt[qA, qB, shield](w2, func(entities.Entity, *qA, *qB, *shield) bool {
				visited++
				if mode == "clear" {
					w2.Clear()
				} else {
					w2.Reset()
				}
				return true
			})
			if visited != 1 {
				t.Fatalf("%s inside Each2Opt visited %d, want 1", mode, visited)
			}
			// Verify iterDepth/queryDepth returned to 0 by checking OnAdd runs synchronously.
			fired := false
			entities.OnAdd[qA](w2, func(entities.Entity, *qA) { fired = true })
			e := w2.Spawn()
			entities.Set(w2, e, qA{99})
			if !fired {
				t.Fatalf("OnAdd did not fire synchronously after %s in Each2Opt (leaked iterDepth)", mode)
			}
		}
	})
}

func TestEach2OptDoesNotAllocate(t *testing.T) {
	w := entities.NewWorld()
	for i := range 8 {
		e := w.Spawn()
		entities.Set(w, e, i)
		entities.Set(w, e, "x")
		if i%2 == 0 {
			entities.Set(w, e, true)
		}
	}
	sum := 0
	if a := testing.AllocsPerRun(100, func() {
		entities.Each2Opt[int, string, bool](w, func(_ entities.Entity, v *int, _ *string, ok *bool) bool {
			if ok != nil {
				sum += *v
			}
			return true
		})
	}); a != 0 {
		t.Fatalf("Each2Opt allocated %.1f times/run, want 0", a)
	}
	_ = sum
}

func TestAllOptionalQueriesZeroAllocs(t *testing.T) {
	type shield struct{ HP int }
	w, _ := wideWorld6(60)
	var i int
	w.Each(func(e entities.Entity) bool {
		if i%4 == 0 {
			entities.Set(w, e, shield{HP: i})
		}
		i++
		return true
	})

	var sum int
	checks := []struct {
		name string
		fn   func()
	}{
		{"Each1Opt", func() {
			entities.Each1Opt[qA, shield](w, func(_ entities.Entity, a *qA, sh *shield) bool {
				sum += a.V
				if sh != nil {
					sum += sh.HP
				}
				return true
			})
		}},
		{"Each1OptWithout", func() {
			entities.Each1OptWithout[qA, shield, qX](w, func(_ entities.Entity, a *qA, sh *shield) bool {
				sum += a.V
				if sh != nil {
					sum += sh.HP
				}
				return true
			})
		}},
		{"Each2OptWithout", func() {
			entities.Each2OptWithout[qA, qB, shield, qX](w, func(_ entities.Entity, a *qA, b *qB, sh *shield) bool {
				sum += a.V + b.V
				if sh != nil {
					sum += sh.HP
				}
				return true
			})
		}},
		{"Each3Opt", func() {
			entities.Each3Opt[qA, qB, qC, shield](w, func(_ entities.Entity, a *qA, b *qB, c *qC, sh *shield) bool {
				sum += a.V + b.V + c.V
				if sh != nil {
					sum += sh.HP
				}
				return true
			})
		}},
		{"Each3OptWithout", func() {
			entities.Each3OptWithout[qA, qB, qC, shield, qX](w, func(_ entities.Entity, a *qA, b *qB, c *qC, sh *shield) bool {
				sum += a.V + b.V + c.V
				if sh != nil {
					sum += sh.HP
				}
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

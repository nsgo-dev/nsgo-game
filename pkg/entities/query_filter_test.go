package entities_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
)

func TestEach1WithoutSkipsExcludedComponents(t *testing.T) {
	w := entities.NewWorld()
	a := w.Spawn()
	b := w.Spawn()
	entities.Set(w, a, 1)
	entities.Set(w, b, 2)
	entities.Set(w, b, struct{ Dead bool }{true})
	var got []entities.Entity
	entities.Each1Without[int, struct{ Dead bool }](w, func(e entities.Entity, _ *int) bool { got = append(got, e); return true })
	if len(got) != 1 || got[0] != a {
		t.Fatalf("got %v, want [%v]", got, a)
	}
}

func TestEach2WithoutSkipsExcludedComponents(t *testing.T) {
	type dead struct{}
	w := entities.NewWorld()
	keepA, keepB, excludedA, excludedB := w.Spawn(), w.Spawn(), w.Spawn(), w.Spawn()
	for _, e := range []entities.Entity{keepA, keepB, excludedA, excludedB} {
		entities.Set(w, e, 1)
		entities.Set(w, e, 2.5)
	}
	entities.Set(w, excludedA, dead{})
	entities.Set(w, excludedB, dead{})
	var got []entities.Entity
	entities.Each2Without[int, float64, dead](w, func(e entities.Entity, _ *int, _ *float64) bool {
		got = append(got, e)
		return true
	})
	if len(got) != 2 || got[0] != keepA || got[1] != keepB {
		t.Fatalf("got %v, want [%v %v]", got, keepA, keepB)
	}
}

func TestEach3WithoutSkipsExcludedComponents(t *testing.T) {
	type dead struct{}
	w := entities.NewWorld()
	keep, excluded, missing := w.Spawn(), w.Spawn(), w.Spawn()
	for _, e := range []entities.Entity{keep, excluded} {
		entities.Set(w, e, 1)
		entities.Set(w, e, 2.5)
		entities.Set(w, e, "tag")
	}
	entities.Set(w, missing, 1)
	entities.Set(w, excluded, dead{})
	var got []entities.Entity
	entities.Each3Without[int, float64, string, dead](w, func(e entities.Entity, _ *int, _ *float64, _ *string) bool {
		got = append(got, e)
		return true
	})
	if len(got) != 1 || got[0] != keep {
		t.Fatalf("got %v, want [%v]", got, keep)
	}
}

func TestEach2AndEach3WithoutDoNotAllocate(t *testing.T) {
	type dead struct{}
	w := entities.NewWorld()
	for i := range 12 {
		e := w.Spawn()
		entities.Set(w, e, i)
		entities.Set(w, e, float64(i))
		entities.Set(w, e, "tag")
		if i%3 == 0 {
			entities.Set(w, e, dead{})
		}
	}
	sum := 0
	if a := testing.AllocsPerRun(100, func() {
		entities.Each2Without[int, float64, dead](w, func(_ entities.Entity, v *int, _ *float64) bool {
			sum += *v
			return true
		})
		entities.Each3Without[int, float64, string, dead](w, func(_ entities.Entity, v *int, _ *float64, _ *string) bool {
			sum += *v
			return true
		})
	}); a != 0 {
		t.Fatalf("Each2Without and Each3Without allocated %.1f times/run, want 0", a)
	}
	_ = sum
}

func TestEach1WithoutDoesNotAllocate(t *testing.T) {
	type dead struct{}
	w := entities.NewWorld()
	for i := range 8 {
		e := w.Spawn()
		entities.Set(w, e, i)
		if i%2 == 0 {
			entities.Set(w, e, dead{})
		}
	}
	sum := 0
	if a := testing.AllocsPerRun(100, func() {
		entities.Each1Without[int, dead](w, func(_ entities.Entity, v *int) bool {
			sum += *v
			return true
		})
	}); a != 0 {
		t.Fatalf("Each1Without allocated %.1f times/run, want 0", a)
	}
	_ = sum
}

package main

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
)

func TestRegenSystem(t *testing.T) {
	w := entities.NewWorld()

	hero := w.Spawn()
	entities.Set(w, hero, Health{Current: 40, Max: 100})
	entities.Set(w, hero, Regen{Rate: 20, Max: 80})

	fallen := w.Spawn()
	entities.Set(w, fallen, Health{Current: 0, Max: 100})
	entities.Set(w, fallen, Regen{Rate: 20, Max: 100})

	StepRegen(w, 0.5)
	h, ok := entities.Get[Health](w, hero)
	if !ok || math.Abs(h.Current-50) > 1e-6 {
		t.Fatalf("after 0.5s hero health = %+v, want current=50", h)
	}

	// Stepping past the Regen.Max cap clamps at 80 rather than Health.Max (100).
	StepRegen(w, 3.0)
	h, _ = entities.Get[Health](w, hero)
	if math.Abs(h.Current-80) > 1e-6 {
		t.Fatalf("after 3.5s hero health = %+v, want clamped at 80", h)
	}

	// Dead entities must not regenerate.
	fh, _ := entities.Get[Health](w, fallen)
	if fh.Current != 0 {
		t.Fatalf("fallen entity regenerated to %v, want 0", fh.Current)
	}
}

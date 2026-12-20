package interp_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/resource/interp"
)

func TestInterpsAreValidAndEndpointsPinned(t *testing.T) {
	modes := interp.Interps()
	if len(modes) != 25 {
		t.Fatalf("len(Interps()) = %d, want 25", len(modes))
	}
	for _, m := range modes {
		if !m.Valid() {
			t.Errorf("%q is listed but not Valid", m)
		}
		if m.Eases() == (m == interp.Bezier) {
			t.Errorf("%q: Eases() = %v", m, m.Eases())
		}
		if got := m.Eval(0); got != 0 {
			t.Errorf("%q: Eval(0) = %v, want 0", m, got)
		}
		if got := m.Eval(1); got != 1 {
			t.Errorf("%q: Eval(1) = %v, want 1", m, got)
		}
	}
	modes[0] = "changed"
	if interp.Interps()[0] != interp.Linear {
		t.Fatal("Interps must return a copy")
	}
	if interp.Interp("").Valid() || interp.Interp("unknown").Valid() {
		t.Fatal("empty and unknown modes must not be Valid")
	}
	if got := interp.Interp("unknown").Eval(0.3); got != 0.3 {
		t.Fatalf("unknown Eval(0.3) = %v, want linear 0.3", got)
	}
}

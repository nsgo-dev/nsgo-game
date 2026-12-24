package interp_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/resource/interp"
)

func TestInterpsAreValidAndEndpointsPinned(t *testing.T) {
	modes := interp.Interps()
	if len(modes) != 34 {
		t.Fatalf("len(Interps()) = %d, want 34", len(modes))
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

func TestQuartQuintCircMatchPenner(t *testing.T) {
	// Robert Penner's reference formulas, written out independently of the package's in/out mirroring.
	penner := map[interp.Interp]func(float64) float64{
		interp.QuartIn:  func(x float64) float64 { return x * x * x * x },
		interp.QuartOut: func(x float64) float64 { return 1 - math.Pow(1-x, 4) },
		interp.QuartInOut: func(x float64) float64 {
			if x < 0.5 {
				return 8 * x * x * x * x
			}
			return 1 - math.Pow(-2*x+2, 4)/2
		},
		interp.QuintIn:  func(x float64) float64 { return x * x * x * x * x },
		interp.QuintOut: func(x float64) float64 { return 1 - math.Pow(1-x, 5) },
		interp.QuintInOut: func(x float64) float64 {
			if x < 0.5 {
				return 16 * x * x * x * x * x
			}
			return 1 - math.Pow(-2*x+2, 5)/2
		},
		interp.CircIn:  func(x float64) float64 { return 1 - math.Sqrt(1-x*x) },
		interp.CircOut: func(x float64) float64 { return math.Sqrt(1 - (x-1)*(x-1)) },
		interp.CircInOut: func(x float64) float64 {
			if x < 0.5 {
				return (1 - math.Sqrt(1-4*x*x)) / 2
			}
			return (math.Sqrt(1-math.Pow(-2*x+2, 2)) + 1) / 2
		},
	}
	for mode, want := range penner {
		if !mode.Valid() || !mode.Eases() {
			t.Errorf("%q: Valid() = %v, Eases() = %v, want both true", mode, mode.Valid(), mode.Eases())
		}
		for i := 0; i <= 40; i++ {
			x := float64(i) / 40
			if got, w := mode.Eval(x), want(x); !(math.Abs(got-w) <= 1e-12) {
				t.Errorf("%q.Eval(%v) = %v, want %v", mode, x, got, w)
			}
		}
	}
}

package entities_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
)

func TestResolveLODBandsAndHysteresis(t *testing.T) {
	bands := []entities.LODBand{{MaxDistance: 10, Level: 0}, {MaxDistance: 20, Level: 1}, {MaxDistance: 40, Level: 2}}
	cases := []struct {
		name     string
		current  int
		distance float32
		h        float32
		want     int
	}{
		{"inside nearest band", 2, 5, 0, 0},
		{"on a boundary belongs to the nearer band", 0, 10, 0, 0},
		{"past a boundary without hysteresis", 0, 10.5, 0, 1},
		{"past a boundary within the margin stays", 0, 10.5, .1, 0},
		{"past the margin moves out", 0, 11.5, .1, 1},
		{"jumps several bands", 0, 22, .1, 2},
		{"beyond every band takes the farthest", 0, 1000, .1, 2},
		{"moving in within the margin stays", 1, 9.5, .1, 1},
		{"moving in past the margin", 1, 8.5, .1, 0},
		{"NaN keeps the level", 1, float32(math.NaN()), .1, 1},
	}
	for _, c := range cases {
		if got := entities.ResolveLOD(c.current, c.distance, bands, c.h); got != c.want {
			t.Errorf("%s: ResolveLOD(%d, %v, h=%v) = %d, want %d", c.name, c.current, c.distance, c.h, got, c.want)
		}
	}
	if got := entities.ResolveLOD(3, 5, nil, .1); got != 3 {
		t.Errorf("no bands: got %d, want 3", got)
	}
}

func TestResolveLODIgnoresBandOrder(t *testing.T) {
	sorted := []entities.LODBand{{MaxDistance: 10, Level: 0}, {MaxDistance: 20, Level: 1}, {MaxDistance: 40, Level: 2}}
	shuffled := []entities.LODBand{sorted[2], sorted[0], sorted[1]}
	for _, current := range []int{0, 1, 2} {
		for d := float32(0); d <= 50; d += 0.25 {
			if a, b := entities.ResolveLOD(current, d, sorted, .1), entities.ResolveLOD(current, d, shuffled, .1); a != b {
				t.Fatalf("current %d distance %v: sorted %d, shuffled %d", current, d, a, b)
			}
		}
	}
}

func TestResolveLODUsesLevelOuterBoundaryForHysteresis(t *testing.T) {
	// Level 0 spans two bands, so its boundary is 20, not 10.
	bands := []entities.LODBand{{MaxDistance: 10, Level: 0}, {MaxDistance: 20, Level: 0}, {MaxDistance: 40, Level: 1}}
	if got := entities.ResolveLOD(0, 21, bands, .1); got != 0 {
		t.Fatalf("got %d, want 0 within the margin of the level's outer boundary", got)
	}
}

func TestResolveLODDoesNotAllocate(t *testing.T) {
	bands := []entities.LODBand{{MaxDistance: 40, Level: 2}, {MaxDistance: 10, Level: 0}, {MaxDistance: 20, Level: 1}}
	if allocs := testing.AllocsPerRun(100, func() { _ = entities.ResolveLOD(0, 15, bands, .1) }); allocs != 0 {
		t.Fatalf("allocs = %v, want 0", allocs)
	}
}

func TestNearestViewerDistance(t *testing.T) {
	if d := entities.NearestViewerDistance(10, 0, []entities.Viewer{{X: 0}, {X: 9}}); d != 1 {
		t.Fatalf("got %v, want 1", d)
	}
	if d := entities.NearestViewerDistance(3, 4, []entities.Viewer{{}}); d != 5 {
		t.Fatalf("got %v, want 5", d)
	}
	if d := entities.NearestViewerDistance(0, 0, nil); d != math.MaxFloat32 {
		t.Fatalf("got %v, want MaxFloat32 with no viewers", d)
	}
}

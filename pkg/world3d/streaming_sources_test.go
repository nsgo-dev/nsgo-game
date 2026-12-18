package world3d_test

import (
	"context"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func TestChunkStreamerUpdateSourcesPriorityDistanceAndFilter(t *testing.T) {
	var loadOrder []world3d.ChunkCoord
	allowed := map[world3d.ChunkCoord]bool{
		{X: 0, Z: 0}: true,
		{X: 1, Z: 0}: true,
		{X: 5, Z: 0}: true,
		{X: 6, Z: 0}: true,
	}
	s := world3d.NewChunkStreamer(world3d.ChunkStreamerConfig[int]{
		ChunkSize:        100,
		LoadRadius:       1,
		UnloadRadius:     2,
		MaxLoadsPerFrame: 2,
		Workers:          0,
		Filter: func(c world3d.ChunkCoord) bool {
			return allowed[c]
		},
		Loader: func(_ context.Context, c world3d.ChunkCoord) (int, error) {
			loadOrder = append(loadOrder, c)
			return int(c.X), nil
		},
	})
	defer s.Close()

	// Teleport destination (priority 2) at (550, 50) -> chunk (5,0) should load ahead of
	// lower-priority source (priority 1) at (50, 50) -> chunk (0,0).
	sources := []world3d.ChunkSource{
		{Pos: world3d.WorldPos64{X: 50, Z: 50}, Priority: 1},
		{Pos: world3d.WorldPos64{X: 550, Z: 50}, Priority: 2},
	}

	s.UpdateSources(sources)
	wantFrame1 := []world3d.ChunkCoord{{X: 5, Z: 0}, {X: 6, Z: 0}}
	if !slices.Equal(loadOrder, wantFrame1) {
		t.Fatalf("frame 1 loadOrder = %v, want %v", loadOrder, wantFrame1)
	}

	s.UpdateSources(sources)
	wantFrame2 := []world3d.ChunkCoord{{X: 5, Z: 0}, {X: 6, Z: 0}, {X: 0, Z: 0}, {X: 1, Z: 0}}
	if !slices.Equal(loadOrder, wantFrame2) {
		t.Fatalf("frame 2 loadOrder = %v, want %v", loadOrder, wantFrame2)
	}

	// Hysteresis: moving source 1 across boundary to (101, 50) and back to (99, 50)
	// keeps all chunks loaded without unloading/reloading.
	s.UpdateSources([]world3d.ChunkSource{
		{Pos: world3d.WorldPos64{X: 101, Z: 50}, Priority: 1},
		{Pos: world3d.WorldPos64{X: 550, Z: 50}, Priority: 2},
	})
	s.UpdateSources([]world3d.ChunkSource{
		{Pos: world3d.WorldPos64{X: 99, Z: 50}, Priority: 1},
		{Pos: world3d.WorldPos64{X: 550, Z: 50}, Priority: 2},
	})
	if len(loadOrder) != 4 {
		t.Fatalf("boundary wobble caused thrash: loadOrder len = %d, want 4", len(loadOrder))
	}
}

func TestChunkStreamerUpdateSourcesEdgeCasesAndDeterministicClose(t *testing.T) {
	// NaN/Inf ChunkSize must fall back cleanly to 64 instead of producing garbage coords.
	if got := (world3d.WorldPos64{X: 100, Z: 100}).ChunkCoord(math.NaN()); got != (world3d.ChunkCoord{X: 1, Z: 1}) {
		t.Fatalf("ChunkCoord(NaN) = %+v, want {1,1}", got)
	}
	if got := (world3d.WorldPos64{X: 100, Z: 100}).ChunkCoord(math.Inf(1)); got != (world3d.ChunkCoord{X: 1, Z: 1}) {
		t.Fatalf("ChunkCoord(+Inf) = %+v, want {1,1}", got)
	}

	var unloadOrder []world3d.ChunkCoord
	s := world3d.NewChunkStreamer(world3d.ChunkStreamerConfig[int]{
		ChunkSize:    math.NaN(), // should default to 64
		LoadRadius:   1,
		UnloadRadius: 1,
		Workers:      0,
		Loader: func(_ context.Context, c world3d.ChunkCoord) (int, error) {
			return int(c.X*100 + c.Z), nil
		},
		OnUnload: func(c world3d.ChunkCoord, _ int) {
			unloadOrder = append(unloadOrder, c)
		},
	})

	// Non-finite source positions are skipped; NaN/Inf/negative RadiusScale defaults to 1.
	n := s.UpdateSourcesWithBudget([]world3d.ChunkSource{
		{Pos: world3d.WorldPos64{X: math.NaN(), Z: 0}},
		{Pos: world3d.WorldPos64{X: 0, Z: math.Inf(1)}},
		{Pos: world3d.WorldPos64{X: 32, Z: 32}, RadiusScale: math.NaN(), Priority: 1},
		{Pos: world3d.WorldPos64{X: 32, Z: 32}, RadiusScale: -2, Priority: 1}, // duplicate overlapping source
	}, 0)
	if n != 0 {
		t.Fatalf("budget 0 started %d loads, want 0", n)
	}
	if got := len(s.LoadedChunks()); got != 0 {
		t.Fatalf("budget 0 loaded %d chunks, want 0", got)
	}

	// Load with unlimited budget (< 0): 3x3 = 9 chunks around (0,0).
	n = s.UpdateSourcesWithBudget([]world3d.ChunkSource{
		{Pos: world3d.WorldPos64{X: 32, Z: 32}, RadiusScale: math.Inf(1), Priority: 5},
		{Pos: world3d.WorldPos64{X: 32, Z: 32}, RadiusScale: 0, Priority: 5},
	}, -1)
	if n != 9 || len(s.LoadedChunks()) != 9 {
		t.Fatalf("loaded %d (started=%d), want 9", len(s.LoadedChunks()), n)
	}

	// Close must call OnUnload in deterministic sorted order.
	s.Close()
	if len(unloadOrder) != 9 {
		t.Fatalf("OnUnload called %d times, want 9", len(unloadOrder))
	}
	for i := 1; i < len(unloadOrder); i++ {
		prev, cur := unloadOrder[i-1], unloadOrder[i]
		if prev.X > cur.X || (prev.X == cur.X && prev.Z >= cur.Z) {
			t.Fatalf("non-deterministic OnUnload order on Close: %v", unloadOrder)
		}
	}
}

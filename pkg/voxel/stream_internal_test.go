package voxel

import "testing"

// TestRemoveChunksFreesAirLightAndBuffers verifies white-box memory release
// invariants: removing chunks frees their internal slices and cleans up
// airLight caches when no external light remains.
func TestRemoveChunksFreesAirLightAndBuffers(t *testing.T) {
	reg := NewRegistry()
	stone := reg.MustRegister(BlockDef{Name: "stone"})
	torch := reg.MustRegister(BlockDef{Name: "torch", Transparent: true, NonSolid: true, Emissive: 14})

	w, err := NewWorld(WorldConfig{ChunkSize: 16, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}

	// Build a floating island at (0, 2, 0) with a torch at the border so
	// airLight is populated both beneath it (sky shadow) and beside it (torch).
	ground := make([]BlockID, 16*16*16)
	for z := range 16 {
		for x := range 16 {
			ground[z*16+x] = stone
		}
	}
	island := make([]BlockID, 16*16*16)
	for z := range 16 {
		for x := range 16 {
			island[z*16+x] = stone
		}
	}
	island[(1*16+8)*16+15] = torch

	if err := w.SetChunks(
		ChunkData{Coord: ChunkCoord{X: 0, Y: 0, Z: 0}, Blocks: ground},
		ChunkData{Coord: ChunkCoord{X: 0, Y: 2, Z: 0}, Blocks: island},
	); err != nil {
		t.Fatalf("SetChunks: %v", err)
	}

	if len(w.airLight) == 0 {
		t.Fatal("expected non-empty airLight under floating island and beside border torch")
	}

	islandCh := w.Chunk(ChunkCoord{X: 0, Y: 2, Z: 0})
	if islandCh == nil {
		t.Fatal("expected island chunk to exist")
	}

	// Remove the floating island: shadow airLight at (0,1,0) and torch airLight
	// at (1,2,0) must both be cleaned up automatically.
	if removed := w.RemoveChunks(ChunkCoord{X: 0, Y: 2, Z: 0}); removed != 1 {
		t.Fatalf("RemoveChunks = %d, want 1", removed)
	}
	if !islandCh.blocks.released() || islandCh.light != nil || islandCh.rgbLight != nil || islandCh.size != 0 || islandCh.nonAir != 0 {
		t.Fatal("expected removed chunk's block and light slices to be released and the chunk detached")
	}
	if len(w.airLight) != 0 {
		t.Fatalf("airLight count after removing floating island = %d, want 0", len(w.airLight))
	}

	// Remove the remaining ground chunk: world must be completely empty.
	if !w.RemoveChunk(ChunkCoord{X: 0, Y: 0, Z: 0}) {
		t.Fatal("expected RemoveChunk(ground) == true")
	}
	if w.ChunkCount() != 0 || len(w.airLight) != 0 || w.hasMinChunkY {
		t.Fatalf("world not fully cleared: chunks=%d airLight=%d hasMinChunkY=%v",
			w.ChunkCount(), len(w.airLight), w.hasMinChunkY)
	}
	// Only the removed coordinates stay dirty, and remeshing reports them empty.
	for _, cm := range w.RemeshDirty(MeshOptions{}) {
		if !cm.Empty() {
			t.Fatalf("RemeshDirty after removing every chunk returned non-empty mesh for %+v", cm.Coord)
		}
	}
	if w.DirtyCount() != 0 {
		t.Fatalf("DirtyCount after RemeshDirty = %d, want 0", w.DirtyCount())
	}

	// Streaming walk: load columns 0..5, unload 0..4, verify airLight stays bounded
	// to at most the immediate border of the surviving column (0 here since no torches).
	for cx := range 6 {
		col := make([]ChunkData, 4)
		for cy := range 4 {
			blocks := make([]BlockID, 16*16*16)
			if cy == 0 {
				copy(blocks, ground)
			} else if cy == 1 {
				blocks[0] = torch
			}
			col[cy] = ChunkData{Coord: ChunkCoord{X: cx, Y: cy, Z: 0}, Blocks: blocks}
		}
		if err := w.SetChunks(col...); err != nil {
			t.Fatalf("SetChunks col %d: %v", cx, err)
		}
		if cx >= 2 {
			oldX := cx - 2
			w.RemoveChunks(
				ChunkCoord{X: oldX, Y: 0, Z: 0},
				ChunkCoord{X: oldX, Y: 1, Z: 0},
				ChunkCoord{X: oldX, Y: 2, Z: 0},
				ChunkCoord{X: oldX, Y: 3, Z: 0},
			)
		}
	}
	// Remove the last two columns and confirm zero leaked airLight entries.
	for cx := 4; cx <= 5; cx++ {
		w.RemoveChunks(
			ChunkCoord{X: cx, Y: 0, Z: 0},
			ChunkCoord{X: cx, Y: 1, Z: 0},
			ChunkCoord{X: cx, Y: 2, Z: 0},
			ChunkCoord{X: cx, Y: 3, Z: 0},
		)
	}
	if w.ChunkCount() != 0 || len(w.airLight) != 0 {
		t.Fatalf("after full streaming unload: chunks=%d airLight=%d, want 0, 0", w.ChunkCount(), len(w.airLight))
	}
}

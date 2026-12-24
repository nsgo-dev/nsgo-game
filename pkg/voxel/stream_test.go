package voxel_test

import (
	"fmt"
	"math/rand"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/voxel"
)

// generateTerrainColumn builds a 16 x (numChunksY*16) x 16 column of realistic
// voxel terrain with hills, a cross-border cave tunnel, water pools, leaves,
// and cave torches so lighting exercises sky diffusion, water attenuation, and
// cross-border block light.
func generateTerrainColumn(cx, cz, numChunksY int, stone, glass, water, leaves, torch, glowstone voxel.BlockID) []voxel.ChunkData {
	const n = 16
	vol := n * n * n
	out := make([]voxel.ChunkData, numChunksY)
	for cy := range numChunksY {
		blocks := make([]voxel.BlockID, vol)
		baseX := cx * n
		baseY := cy * n
		baseZ := cz * n
		for ly := range n {
			wy := baseY + ly
			for lz := range n {
				wz := baseZ + lz
				for lx := range n {
					wx := baseX + lx
					// Smooth rolling hill surface around y = 60..76.
					surf := 64 + ((wx*7+wz*11)&15)/2 - ((wx*3 - wz*5) & 7)
					idx := (ly*n+lz)*n + lx
					if wy <= surf {
						// Carve a horizontal cave tunnel at y in [34..37], z in [6..9]
						// running across X chunk borders, plus a vertical shaft in (0,0).
						inCave := wy >= 34 && wy <= 37 && (wz&15) >= 6 && (wz&15) <= 9
						inShaft := cx == 0 && cz == 0 && lx >= 6 && lx <= 8 && lz >= 6 && lz <= 8 && wy >= 34
						if inCave || inShaft {
							blocks[idx] = voxel.Air
						} else if wy == surf && ((wx+wz)&7) == 0 {
							blocks[idx] = water
						} else {
							blocks[idx] = stone
						}
					} else if wy == surf+1 && ((wx*5+wz*9)&31) == 0 {
						blocks[idx] = leaves
					} else if wy == surf+1 && ((wx*13+wz*7)&63) == 1 {
						blocks[idx] = glass
					}
				}
			}
		}
		// Place a torch near the +X border of the cave tunnel so block light
		// crosses into the neighboring column.
		if baseY <= 35 && 35 < baseY+n {
			ly := 35 - baseY
			blocks[(ly*n+7)*n+14] = torch
			if (cx+cz)%2 == 0 {
				blocks[(ly*n+7)*n+1] = glowstone
			}
		}
		out[cy] = voxel.ChunkData{
			Coord:  voxel.ChunkCoord{X: cx, Y: cy, Z: cz},
			Blocks: blocks,
		}
	}
	return out
}

func assertChunkMeshesEqual(t *testing.T, context string, got, want voxel.ChunkMesh) {
	t.Helper()
	if got.Coord != want.Coord || got.QuadCount != want.QuadCount {
		t.Fatalf("%s: mesh header mismatch got=(%v, quads=%d) want=(%v, quads=%d)",
			context, got.Coord, got.QuadCount, want.Coord, want.QuadCount)
	}
	if !slices.Equal(got.Mesh.Positions, want.Mesh.Positions) {
		t.Fatalf("%s: mesh Positions mismatch (len %d vs %d)", context, len(got.Mesh.Positions), len(want.Mesh.Positions))
	}
	if !slices.Equal(got.Mesh.Normals, want.Mesh.Normals) {
		t.Fatalf("%s: mesh Normals mismatch", context)
	}
	if !slices.Equal(got.Mesh.Indices, want.Mesh.Indices) {
		t.Fatalf("%s: mesh Indices mismatch", context)
	}
	if !slices.Equal(got.AO, want.AO) {
		t.Fatalf("%s: mesh AO mismatch", context)
	}
	if !slices.Equal(got.SkyLight, want.SkyLight) {
		t.Fatalf("%s: mesh SkyLight mismatch", context)
	}
	if !slices.Equal(got.BlockLight, want.BlockLight) {
		t.Fatalf("%s: mesh BlockLight mismatch", context)
	}
	if !slices.Equal(got.Colors, want.Colors) {
		t.Fatalf("%s: mesh Colors mismatch", context)
	}
}

func TestStreamValidationErrors(t *testing.T) {
	reg := voxel.NewRegistry()
	w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 8, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}

	var nilWorld *voxel.World
	if err := nilWorld.SetChunk(voxel.ChunkCoord{}, nil); err == nil {
		t.Fatal("expected error inserting into nil world")
	}
	if err := nilWorld.InsertPreparedChunks(nil); err == nil {
		t.Fatal("expected error inserting prepared chunks into nil world")
	}
	if nilWorld.RemoveChunk(voxel.ChunkCoord{}) {
		t.Fatal("expected false removing from nil world")
	}
	if got := nilWorld.RemoveChunks(voxel.ChunkCoord{}); got != 0 {
		t.Fatalf("nil RemoveChunks = %d, want 0", got)
	}

	if _, err := voxel.PrepareChunks(10, reg); err == nil {
		t.Fatal("expected error for non-power-of-two chunkSize")
	}
	if err := w.SetChunk(voxel.ChunkCoord{}, make([]voxel.BlockID, 10)); err == nil {
		t.Fatal("expected error for wrong block slice length")
	}
	if err := w.SetChunks(
		voxel.ChunkData{Coord: voxel.ChunkCoord{X: 1}},
		voxel.ChunkData{Coord: voxel.ChunkCoord{X: 1}},
	); err == nil {
		t.Fatal("expected error for duplicate chunk coordinates")
	}
	if err := w.InsertPreparedChunks(nil); err == nil {
		t.Fatal("expected error for nil PreparedChunks")
	}

	wrongSize, err := voxel.PrepareChunks(16, reg)
	if err != nil {
		t.Fatal(err)
	}
	if wrongSize.ChunkSize() != 16 || wrongSize.Len() != 0 {
		t.Fatalf("PreparedChunks metadata = (%d, %d), want (16, 0)", wrongSize.ChunkSize(), wrongSize.Len())
	}
	if err := w.InsertPreparedChunks(wrongSize); err == nil {
		t.Fatal("expected error for mismatched PreparedChunks size")
	}

	p, err := voxel.PrepareChunks(8, reg, voxel.ChunkData{Coord: voxel.ChunkCoord{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.InsertPreparedChunks(p); err != nil {
		t.Fatalf("first InsertPreparedChunks failed: %v", err)
	}
	if err := w.InsertPreparedChunks(p); err == nil {
		t.Fatal("expected error inserting the same PreparedChunks twice")
	}

	// All-air insert into empty slot must be a no-op and keep ChunkCount == 0.
	if err := w.SetChunk(voxel.ChunkCoord{X: 3}, make([]voxel.BlockID, 8*8*8)); err != nil {
		t.Fatalf("all-air SetChunk: %v", err)
	}
	if w.ChunkCount() != 0 {
		t.Fatalf("ChunkCount after all-air insert = %d, want 0", w.ChunkCount())
	}
	if w.RemoveChunk(voxel.ChunkCoord{X: 99}) {
		t.Fatal("expected RemoveChunk on absent coord to return false")
	}
}

func TestStreamColumnsMatchFromDocAndParallelPrepare(t *testing.T) {
	reg, stone, glass, water, leaves, _, torch, _, glowstone := lightingTestRegistry(t)

	// Generate a 3x3 grid of 16x128x16 columns (72 chunks total).
	const numY = 8
	type colEntry struct {
		cx, cz int
		chunks []voxel.ChunkData
	}
	var cols []colEntry
	for cx := -1; cx <= 1; cx++ {
		for cz := -1; cz <= 1; cz++ {
			cols = append(cols, colEntry{
				cx:     cx,
				cz:     cz,
				chunks: generateTerrainColumn(cx, cz, numY, stone, glass, water, leaves, torch, glowstone),
			})
		}
	}

	// World 1: synchronous SetChunks one column at a time.
	wSync, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 16, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	for _, col := range cols {
		if err := wSync.SetChunks(col.chunks...); err != nil {
			t.Fatalf("SetChunks(%d,%d): %v", col.cx, col.cz, err)
		}
	}

	// World 2: prepare all columns concurrently on worker goroutines, then
	// stitch on the main goroutine via InsertPreparedChunks.
	prepared := make([]*voxel.PreparedChunks, len(cols))
	var wg sync.WaitGroup
	errs := make([]error, len(cols))
	for i, col := range cols {
		wg.Add(1)
		go func(idx int, chunks []voxel.ChunkData) {
			defer wg.Done()
			prepared[idx], errs[idx] = voxel.PrepareChunks(16, reg, chunks...)
		}(i, col.chunks)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("PrepareChunks[%d]: %v", i, err)
		}
	}

	wAsync, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 16, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	// Insert in reverse order to exercise stitching from different neighbor directions.
	for i := len(prepared) - 1; i >= 0; i-- {
		if err := wAsync.InsertPreparedChunks(prepared[i]); err != nil {
			t.Fatalf("InsertPreparedChunks[%d]: %v", i, err)
		}
	}

	// Reference world: load the exact same blocks all at once through FromDoc.
	ref := cloneAndRecompute(t, wSync)

	// Verify lighting matches FromDoc across the entire 3x3 column volume plus a
	// border margin (including cave sky light and cross-border torchlight).
	minP := voxel.BlockCoord{X: -18, Y: 0, Z: -18}
	maxP := voxel.BlockCoord{X: 33, Y: numY*16 - 1, Z: 33}
	assertLightsEqualBox(t, "SetChunks vs FromDoc", wSync, ref, minP, maxP)
	assertLightsEqualBox(t, "PrepareChunks+InsertPreparedChunks vs FromDoc", wAsync, ref, minP, maxP)

	// Verify incremental RemeshDirty produces identical meshes to FromDoc.
	opts := voxel.MeshOptions{
		AmbientOcclusion: true,
		Lighting:         true,
		SmoothLighting:   true,
	}
	mesher := voxel.NewMesher()
	asyncMeshes := make(map[voxel.ChunkCoord]voxel.ChunkMesh)
	for _, cm := range mesher.RemeshDirty(wAsync, opts) {
		asyncMeshes[cm.Coord] = cm
	}
	for _, cc := range ref.ChunkCoords() {
		want := mesher.MeshChunk(ref, cc, opts)
		got, ok := asyncMeshes[cc]
		if !ok {
			t.Fatalf("chunk %+v missing from RemeshDirty after InsertPreparedChunks", cc)
		}
		assertChunkMeshesEqual(t, "streamed column mesh", got, want)
	}

	// Now remove the center column (0, *, 0) and verify ChunkCount drops,
	// lighting matches FromDoc, and neighboring border faces remesh identically.
	beforeCount := wAsync.ChunkCount()
	removeCoords := make([]voxel.ChunkCoord, numY)
	for cy := range numY {
		removeCoords[cy] = voxel.ChunkCoord{X: 0, Y: cy, Z: 0}
	}
	existed := make(map[voxel.ChunkCoord]bool, numY)
	for _, cc := range removeCoords {
		existed[cc] = wAsync.Chunk(cc) != nil
	}
	removed := wAsync.RemoveChunks(removeCoords...)
	if removed == 0 || wAsync.ChunkCount() != beforeCount-removed {
		t.Fatalf("RemoveChunks removed=%d, ChunkCount %d -> %d", removed, beforeCount, wAsync.ChunkCount())
	}
	// None of the removed chunks should be present, and each one that existed
	// stays dirty so RemeshDirty reports it as an empty mesh.
	for _, cc := range removeCoords {
		if wAsync.Chunk(cc) != nil || wAsync.IsDirty(cc) != existed[cc] {
			t.Fatalf("removed chunk %+v still allocated or not dirty", cc)
		}
	}

	// Apply dirty remeshes on top of cached meshes and verify against fresh FromDoc.
	rebuilt := mesher.RemeshDirty(wAsync, opts)
	if len(rebuilt) <= removed {
		t.Fatal("expected neighboring chunks to be marked dirty after RemoveChunks")
	}
	for _, cm := range rebuilt {
		if cm.Empty() {
			delete(asyncMeshes, cm.Coord)
		} else {
			asyncMeshes[cm.Coord] = cm
		}
	}
	for _, cc := range removeCoords {
		if _, ok := asyncMeshes[cc]; ok {
			t.Fatalf("RemeshDirty did not report removed chunk %+v as empty", cc)
		}
	}

	refAfterRemove := cloneAndRecompute(t, wAsync)
	assertLightsEqualBox(t, "after RemoveChunks center column", wAsync, refAfterRemove, minP, maxP)
	for _, cc := range refAfterRemove.ChunkCoords() {
		want := mesher.MeshChunk(refAfterRemove, cc, opts)
		got := asyncMeshes[cc]
		assertChunkMeshesEqual(t, "post-remove neighbor mesh", got, want)
	}
}

func TestStreamCaveSealingAndOverheadOcclusion(t *testing.T) {
	reg, stone, _, water, _, _, torch, _, _ := lightingTestRegistry(t)
	w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 8, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	const n = 8
	vol := n * n * n

	// 1. Insert chunk (0,0,0) with a cave opening facing +X at x=7.
	c0 := make([]voxel.BlockID, vol)
	for y := range n {
		for z := range n {
			for x := range n {
				// Solid shell except a cave opening at y in [2..5], z in [2..5], x in [1..7].
				if y >= 2 && y <= 5 && z >= 2 && z <= 5 && x >= 1 {
					continue
				}
				c0[(y*n+z)*n+x] = stone
			}
		}
	}
	if err := w.SetChunk(voxel.ChunkCoord{X: 0, Y: 0, Z: 0}, c0); err != nil {
		t.Fatal(err)
	}
	// Before (1,0,0) loads, sky light enters the cave through the +X opening.
	if got := w.SkyLight(voxel.BlockCoord{X: 7, Y: 3, Z: 3}); got != 14 {
		t.Fatalf("open cave mouth SkyLight = %d, want 14", got)
	}
	assertLightsEqualBox(t, "open cave", w, cloneAndRecompute(t, w),
		voxel.BlockCoord{X: 0, Y: 0, Z: 0}, voxel.BlockCoord{X: 15, Y: 7, Z: 7})

	// 2. Insert solid wall chunk (1,0,0) sealing the cave: cave light must go dark!
	c1 := make([]voxel.BlockID, vol)
	for i := range c1 {
		c1[i] = stone
	}
	if err := w.SetChunk(voxel.ChunkCoord{X: 1, Y: 0, Z: 0}, c1); err != nil {
		t.Fatal(err)
	}
	if got := w.SkyLight(voxel.BlockCoord{X: 7, Y: 3, Z: 3}); got != 0 {
		t.Fatalf("sealed cave SkyLight = %d, want 0", got)
	}
	assertLightsEqualBox(t, "sealed cave", w, cloneAndRecompute(t, w),
		voxel.BlockCoord{X: 0, Y: 0, Z: 0}, voxel.BlockCoord{X: 15, Y: 7, Z: 7})

	// 3. Insert a floating roof at (0,2,0) with water/stone, then insert (0,1,0)
	// underneath it (testing overhead occlusion correction on pre-lit chunks).
	roof := make([]voxel.BlockID, vol)
	for z := range n {
		for x := range n {
			if x < 4 {
				roof[z*n+x] = stone
			} else {
				roof[z*n+x] = water
			}
		}
	}
	if err := w.SetChunk(voxel.ChunkCoord{X: 0, Y: 2, Z: 0}, roof); err != nil {
		t.Fatal(err)
	}
	assertLightsEqualBox(t, "after floating roof", w, cloneAndRecompute(t, w),
		voxel.BlockCoord{X: -4, Y: 0, Z: -4}, voxel.BlockCoord{X: 15, Y: 23, Z: 11})

	mid := make([]voxel.BlockID, vol)
	mid[(3*n+3)*n+3] = torch
	mid[(1*n+4)*n+4] = stone
	if err := w.SetChunk(voxel.ChunkCoord{X: 0, Y: 1, Z: 0}, mid); err != nil {
		t.Fatal(err)
	}
	assertLightsEqualBox(t, "after inserting under floating roof", w, cloneAndRecompute(t, w),
		voxel.BlockCoord{X: -4, Y: 0, Z: -4}, voxel.BlockCoord{X: 15, Y: 23, Z: 11})

	// 4. Remove (0,1,0) while (0,2,0) roof remains overhead.
	if !w.RemoveChunk(voxel.ChunkCoord{X: 0, Y: 1, Z: 0}) {
		t.Fatal("expected RemoveChunk(0,1,0) == true")
	}
	assertLightsEqualBox(t, "after removing chunk under roof", w, cloneAndRecompute(t, w),
		voxel.BlockCoord{X: -4, Y: 0, Z: -4}, voxel.BlockCoord{X: 15, Y: 23, Z: 11})
}

// TestStreamAllAirEntryMixedWithInsertionInColumn covers SetChunks batches that
// remove one chunk (all-Air entry) and insert another in the same column, so
// overhead occlusion has to flow through the removed slot in both directions.
func TestStreamAllAirEntryMixedWithInsertionInColumn(t *testing.T) {
	reg, stone, _, _, _, _, _, _, _ := lightingTestRegistry(t)
	const n = 8
	vol := n * n * n
	full := func() []voxel.BlockID {
		b := make([]voxel.BlockID, vol)
		for i := range b {
			b[i] = stone
		}
		return b
	}
	oneStone := func() []voxel.BlockID {
		b := make([]voxel.BlockID, vol)
		b[(1*n+6)*n+6] = stone
		return b
	}
	// A stone floor at world Y=-3 keeps minChunkY fixed at -1 so the batch
	// goes through incremental stitching rather than a full recompute.
	floor := make([]voxel.BlockID, vol)
	for z := range n {
		for x := range n {
			floor[(5*n+z)*n+x] = stone
		}
	}
	minP := voxel.BlockCoord{X: -n - 1, Y: -n, Z: -n - 1}
	maxP := voxel.BlockCoord{X: 2 * n, Y: 5*n - 1, Z: 2 * n}

	t.Run("insert under removed slot under existing roof", func(t *testing.T) {
		w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: n, Registry: reg})
		if err != nil {
			t.Fatal(err)
		}
		if err := w.SetChunks(
			voxel.ChunkData{Coord: voxel.ChunkCoord{Y: -1}, Blocks: floor},
			voxel.ChunkData{Coord: voxel.ChunkCoord{Y: 1}, Blocks: oneStone()},
			voxel.ChunkData{Coord: voxel.ChunkCoord{Y: 2}, Blocks: full()},
		); err != nil {
			t.Fatal(err)
		}
		if err := w.SetChunks(
			voxel.ChunkData{Coord: voxel.ChunkCoord{Y: 1}},
			voxel.ChunkData{Coord: voxel.ChunkCoord{Y: 0}, Blocks: oneStone()},
		); err != nil {
			t.Fatal(err)
		}
		ref := cloneAndRecompute(t, w)
		pos := voxel.BlockCoord{X: 3, Y: 3, Z: 3}
		if got, want := w.SkyLight(pos), ref.SkyLight(pos); got != want {
			t.Fatalf("SkyLight(%+v) under removed slot = %d, want %d", pos, got, want)
		}
		assertLightsEqualBox(t, "insert under removed slot", w, ref, minP, maxP)
	})

	t.Run("new roof above removed slot over existing chunk", func(t *testing.T) {
		w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: n, Registry: reg})
		if err != nil {
			t.Fatal(err)
		}
		if err := w.SetChunks(
			voxel.ChunkData{Coord: voxel.ChunkCoord{Y: -1}, Blocks: floor},
			voxel.ChunkData{Coord: voxel.ChunkCoord{Y: 1}, Blocks: oneStone()},
			voxel.ChunkData{Coord: voxel.ChunkCoord{Y: 2}, Blocks: oneStone()},
		); err != nil {
			t.Fatal(err)
		}
		if err := w.SetChunks(
			voxel.ChunkData{Coord: voxel.ChunkCoord{Y: 2}},
			voxel.ChunkData{Coord: voxel.ChunkCoord{Y: 3}, Blocks: full()},
		); err != nil {
			t.Fatal(err)
		}
		ref := cloneAndRecompute(t, w)
		pos := voxel.BlockCoord{X: 3, Y: 11, Z: 3}
		if got, want := w.SkyLight(pos), ref.SkyLight(pos); got != want {
			t.Fatalf("SkyLight(%+v) under new roof = %d, want %d", pos, got, want)
		}
		assertLightsEqualBox(t, "new roof above removed slot", w, ref, minP, maxP)
	})
}

// TestStreamRandomizedAllAirColumnBatches mixes all-Air entries with
// insertions and removals in a narrow 2x4 chunk area across many seeds, where
// batches often stack removed and inserted chunks in the same column.
func TestStreamRandomizedAllAirColumnBatches(t *testing.T) {
	reg, stone, glass, water, leaves, _, torch, _, _ := lightingTestRegistry(t)
	palette := []voxel.BlockID{voxel.Air, voxel.Air, voxel.Air, voxel.Air, stone, stone, glass, water, leaves, torch}
	const n = 4
	vol := n * n * n
	minP := voxel.BlockCoord{X: -n - 1, Y: -n - 1, Z: -n - 1}
	maxP := voxel.BlockCoord{X: 2*n + n, Y: 4*n + n, Z: n + n}

	for seed := range 40 {
		rng := rand.New(rand.NewSource(int64(seed)))
		w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: n, Registry: reg})
		if err != nil {
			t.Fatal(err)
		}
		randCoord := func() voxel.ChunkCoord {
			return voxel.ChunkCoord{X: rng.Intn(2), Y: rng.Intn(4) - 1}
		}
		randBlocks := func() []voxel.BlockID {
			if rng.Intn(3) == 0 {
				return nil
			}
			b := make([]voxel.BlockID, vol)
			if rng.Intn(3) == 0 {
				for i := range b {
					b[i] = stone
				}
				return b
			}
			for i := range b {
				b[i] = palette[rng.Intn(len(palette))]
			}
			return b
		}
		for step := range 12 {
			if rng.Intn(4) == 0 {
				w.RemoveChunks(randCoord(), randCoord())
			} else {
				count := 1 + rng.Intn(4)
				used := make(map[voxel.ChunkCoord]struct{}, count)
				var batch []voxel.ChunkData
				for len(batch) < count {
					cc := randCoord()
					if _, ok := used[cc]; ok {
						continue
					}
					used[cc] = struct{}{}
					batch = append(batch, voxel.ChunkData{Coord: cc, Blocks: randBlocks()})
				}
				if err := w.SetChunks(batch...); err != nil {
					t.Fatalf("seed %d step %d SetChunks: %v", seed, step, err)
				}
			}
			assertLightsEqualBox(t, fmt.Sprintf("all-Air column batches seed=%d step=%d", seed, step), w, cloneAndRecompute(t, w), minP, maxP)
		}
	}
}

// TestStreamDetachedChunkHandle checks that a *Chunk held across SetChunks or
// RemoveChunks reads as an empty detached chunk instead of panicking.
func TestStreamDetachedChunkHandle(t *testing.T) {
	reg, stone, _, _, _, _, _, _, _ := lightingTestRegistry(t)
	const n = 8
	w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: n, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	blocks := make([]voxel.BlockID, n*n*n)
	blocks[0] = stone
	a := voxel.ChunkCoord{X: 0}
	b := voxel.ChunkCoord{X: 1}
	if err := w.SetChunks(voxel.ChunkData{Coord: a, Blocks: blocks}, voxel.ChunkData{Coord: b, Blocks: blocks}); err != nil {
		t.Fatal(err)
	}
	checkDetached := func(name string, ch *voxel.Chunk) {
		t.Helper()
		if ch.Size() != 0 || !ch.Empty() || ch.NonAirCount() != 0 || ch.Dirty() {
			t.Fatalf("%s: size=%d empty=%v nonAir=%d dirty=%v, want detached", name, ch.Size(), ch.Empty(), ch.NonAirCount(), ch.Dirty())
		}
		if got := ch.Get(0, 0, 0); got != voxel.Air {
			t.Fatalf("%s: Get = %d, want Air", name, got)
		}
		if sky, blk := ch.Light(0, 0, 0); sky != 0 || blk != 0 || ch.SkyLight(1, 1, 1) != 0 || ch.BlockLight(1, 1, 1) != 0 {
			t.Fatalf("%s: light = (%d, %d), want zero", name, sky, blk)
		}
	}

	removed := w.Chunk(a)
	if !w.RemoveChunk(a) {
		t.Fatal("RemoveChunk = false, want true")
	}
	checkDetached("after RemoveChunk", removed)

	replaced := w.Chunk(b)
	if err := w.SetChunks(voxel.ChunkData{Coord: b, Blocks: blocks}); err != nil {
		t.Fatal(err)
	}
	checkDetached("after SetChunks replacement", replaced)
	if cur := w.Chunk(b); cur == replaced || cur.Get(0, 0, 0) != stone {
		t.Fatal("World.Chunk after replacement must return the new chunk")
	}
}

// TestStreamRemovedChunkRemeshesEmpty checks that a mesh cache built only from
// RemeshDirty output drops coordinates removed by an all-Air SetChunks entry
// or RemoveChunks, as it does when SetBlock empties a chunk.
func TestStreamRemovedChunkRemeshesEmpty(t *testing.T) {
	reg, stone, _, _, _, _, _, _, _ := lightingTestRegistry(t)
	const n = 8
	w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: n, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	blocks := make([]voxel.BlockID, n*n*n)
	for i := range n * n {
		blocks[i] = stone
	}
	a := voxel.ChunkCoord{X: 0}
	b := voxel.ChunkCoord{X: 3}
	if err := w.SetChunks(voxel.ChunkData{Coord: a, Blocks: blocks}, voxel.ChunkData{Coord: b, Blocks: blocks}); err != nil {
		t.Fatal(err)
	}
	mesher := voxel.NewMesher()
	cache := make(map[voxel.ChunkCoord]voxel.ChunkMesh)
	apply := func() {
		for _, cm := range mesher.RemeshDirty(w, voxel.MeshOptions{}) {
			if cm.Empty() {
				delete(cache, cm.Coord)
			} else {
				cache[cm.Coord] = cm
			}
		}
	}
	apply()
	if len(cache) != 2 {
		t.Fatalf("initial cached meshes = %d, want 2", len(cache))
	}

	if err := w.SetChunks(voxel.ChunkData{Coord: a}); err != nil {
		t.Fatal(err)
	}
	apply()
	if _, ok := cache[a]; ok {
		t.Fatal("mesh for chunk replaced by all-Air SetChunks entry was not reported empty")
	}

	w.RemoveChunks(b)
	apply()
	if _, ok := cache[b]; ok {
		t.Fatal("mesh for chunk removed by RemoveChunks was not reported empty")
	}
	if w.DirtyCount() != 0 {
		t.Fatalf("DirtyCount after RemeshDirty = %d, want 0", w.DirtyCount())
	}
}

func TestStreamMinChunkYShiftsAndDisjointVerticalBatch(t *testing.T) {
	reg, stone, _, water, _, _, torch, _, _ := lightingTestRegistry(t)
	w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 8, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	const n = 8
	vol := n * n * n

	slab := make([]voxel.BlockID, vol)
	for z := range n {
		for x := range n {
			slab[z*n+x] = stone
		}
	}
	slab[(1*n+2)*n+2] = torch

	// Start with a disjoint vertical batch (cy=0 and cy=2, skipping cy=1).
	upper := make([]voxel.BlockID, vol)
	for z := 1; z < 7; z++ {
		for x := 1; x < 7; x++ {
			upper[z*n+x] = water
		}
	}
	if err := w.SetChunks(
		voxel.ChunkData{Coord: voxel.ChunkCoord{X: 0, Y: 0, Z: 0}, Blocks: slab},
		voxel.ChunkData{Coord: voxel.ChunkCoord{X: 0, Y: 2, Z: 0}, Blocks: upper},
	); err != nil {
		t.Fatal(err)
	}
	assertLightsEqualBox(t, "disjoint vertical batch", w, cloneAndRecompute(t, w),
		voxel.BlockCoord{X: -4, Y: -8, Z: -4}, voxel.BlockCoord{X: 11, Y: 23, Z: 11})

	// Insert lower chunk at cy=-1 (lowers minChunkY).
	if err := w.SetChunk(voxel.ChunkCoord{X: 1, Y: -1, Z: 0}, slab); err != nil {
		t.Fatal(err)
	}
	assertLightsEqualBox(t, "after lowering minChunkY", w, cloneAndRecompute(t, w),
		voxel.BlockCoord{X: -4, Y: -8, Z: -4}, voxel.BlockCoord{X: 19, Y: 23, Z: 11})

	// Remove the lowest chunk (raises minChunkY back to 0).
	if !w.RemoveChunk(voxel.ChunkCoord{X: 1, Y: -1, Z: 0}) {
		t.Fatal("expected RemoveChunk(1,-1,0) == true")
	}
	assertLightsEqualBox(t, "after raising minChunkY", w, cloneAndRecompute(t, w),
		voxel.BlockCoord{X: -4, Y: -8, Z: -4}, voxel.BlockCoord{X: 19, Y: 23, Z: 11})
}

func TestStreamPhysicsColliderWakeOnRemoveChunk(t *testing.T) {
	reg := voxel.NewRegistry()
	stone := reg.MustRegister(voxel.BlockDef{Name: "stone"})
	w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 8, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}

	floor := make([]voxel.BlockID, 8*8*8)
	for z := range 8 {
		for x := range 8 {
			floor[z*8+x] = stone
		}
	}
	if err := w.SetChunk(voxel.ChunkCoord{X: 0, Y: 0, Z: 0}, floor); err != nil {
		t.Fatal(err)
	}

	phys := physics3d.NewWorld()
	phys.AddVoxelCollider(w.Collider())
	body := phys.AddBody(physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}}),
		physics3d.Vec3{X: 4.0, Y: 1.45, Z: 4.0},
		1.0,
	))
	dt := time.Second / 60
	for range 240 {
		phys.Step(dt)
	}
	restY := body.Pos.Y

	// Removing the supporting chunk must wake the resting body so it falls.
	w.RemoveChunk(voxel.ChunkCoord{X: 0, Y: 0, Z: 0})
	for range 60 {
		phys.Step(dt)
	}
	if !(body.Pos.Y < restY-1.0) {
		t.Fatalf("body did not fall after RemoveChunk: y=%v (was resting at %v)", body.Pos.Y, restY)
	}
}

func TestStreamRandomizedMatchesFromDocAndDirtyMeshes(t *testing.T) {
	reg, stone, glass, water, leaves, tinted, torch, candle, glowstone := lightingTestRegistry(t)
	palette := []voxel.BlockID{voxel.Air, voxel.Air, voxel.Air, stone, stone, glass, water, leaves, tinted, torch, candle, glowstone}

	const n = 4
	vol := n * n * n
	w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: n, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	mesher := voxel.NewMesher()
	opts := voxel.MeshOptions{
		AmbientOcclusion: true,
		Lighting:         true,
		SmoothLighting:   true,
	}
	cachedMeshes := make(map[voxel.ChunkCoord]voxel.ChunkMesh)

	rng := rand.New(rand.NewSource(3785))
	randCoord := func() voxel.ChunkCoord {
		return voxel.ChunkCoord{
			X: rng.Intn(3) - 1,
			Y: rng.Intn(3) - 1,
			Z: rng.Intn(3) - 1,
		}
	}
	randBlocks := func() []voxel.BlockID {
		if rng.Intn(6) == 0 {
			return nil // all-Air chunk
		}
		b := make([]voxel.BlockID, vol)
		for i := range b {
			b[i] = palette[rng.Intn(len(palette))]
		}
		return b
	}

	minP := voxel.BlockCoord{X: -n - 2, Y: -n - 2, Z: -n - 2}
	maxP := voxel.BlockCoord{X: 2*n + 1, Y: 2*n + 1, Z: 2*n + 1}

	for step := range 80 {
		opKind := rng.Intn(5)
		switch opKind {
		case 0: // Single SetChunk
			cc := randCoord()
			if err := w.SetChunk(cc, randBlocks()); err != nil {
				t.Fatalf("step %d SetChunk: %v", step, err)
			}
		case 1: // Batch SetChunks (2..5 unique coords, mixing inserts, replacements, clears)
			count := 2 + rng.Intn(4)
			used := make(map[voxel.ChunkCoord]struct{}, count)
			var batch []voxel.ChunkData
			for len(batch) < count {
				cc := randCoord()
				if _, ok := used[cc]; ok {
					continue
				}
				used[cc] = struct{}{}
				batch = append(batch, voxel.ChunkData{Coord: cc, Blocks: randBlocks()})
			}
			if err := w.SetChunks(batch...); err != nil {
				t.Fatalf("step %d SetChunks: %v", step, err)
			}
		case 2: // Off-world PrepareChunks + InsertPreparedChunks
			count := 1 + rng.Intn(4)
			used := make(map[voxel.ChunkCoord]struct{}, count)
			var batch []voxel.ChunkData
			for len(batch) < count {
				cc := randCoord()
				if _, ok := used[cc]; ok {
					continue
				}
				used[cc] = struct{}{}
				batch = append(batch, voxel.ChunkData{Coord: cc, Blocks: randBlocks()})
			}
			p, err := voxel.PrepareChunks(n, reg, batch...)
			if err != nil {
				t.Fatalf("step %d PrepareChunks: %v", step, err)
			}
			if err := w.InsertPreparedChunks(p); err != nil {
				t.Fatalf("step %d InsertPreparedChunks: %v", step, err)
			}
		case 3: // RemoveChunks (1..4 coords)
			count := 1 + rng.Intn(4)
			coords := make([]voxel.ChunkCoord, count)
			for i := range coords {
				coords[i] = randCoord()
			}
			w.RemoveChunks(coords...)
		case 4: // Interleaved single-block SetBlock
			pos := voxel.BlockCoord{
				X: rng.Intn(3*n) - n,
				Y: rng.Intn(3*n) - n,
				Z: rng.Intn(3*n) - n,
			}
			w.SetBlock(pos, palette[rng.Intn(len(palette))])
		}

		// Update cached meshes incrementally from RemeshDirty only: removed
		// coordinates must come back as Empty() meshes.
		for _, cm := range mesher.RemeshDirty(w, opts) {
			if cm.Empty() {
				delete(cachedMeshes, cm.Coord)
			} else {
				cachedMeshes[cm.Coord] = cm
			}
		}
		for cc := range cachedMeshes {
			if w.Chunk(cc) == nil {
				t.Fatalf("step %d: stale cached mesh for removed chunk %+v", step, cc)
			}
		}

		// Compare every voxel's light AND every chunk's incremental mesh against FromDoc.
		ref := cloneAndRecompute(t, w)
		assertLightsEqualBox(t, fmt.Sprintf("randomized stream step=%d op=%d", step, opKind), w, ref, minP, maxP)
		for _, cc := range ref.ChunkCoords() {
			want := mesher.MeshChunk(ref, cc, opts)
			if want.Empty() {
				if _, exists := cachedMeshes[cc]; exists {
					t.Fatalf("step %d: cached mesh exists for empty chunk %+v", step, cc)
				}
				continue
			}
			got, ok := cachedMeshes[cc]
			if !ok {
				t.Fatalf("step %d: missing incremental mesh for non-empty chunk %+v", step, cc)
			}
			assertChunkMeshesEqual(t, "randomized incremental mesh", got, want)
		}
	}
}

func setupStreamBenchWorld(b *testing.B) (*voxel.World, *voxel.Registry, []voxel.ChunkData, []voxel.ChunkCoord) {
	b.Helper()
	reg := voxel.NewRegistry()
	stone := reg.MustRegister(voxel.BlockDef{Name: "stone"})
	glass := reg.MustRegister(voxel.BlockDef{Name: "glass", Transparent: true})
	water := reg.MustRegister(voxel.BlockDef{Name: "water", Transparent: true, NonSolid: true, LightOpacity: 2})
	leaves := reg.MustRegister(voxel.BlockDef{Name: "leaves", Transparent: true, LightOpacity: 1})
	torch := reg.MustRegister(voxel.BlockDef{Name: "torch", Transparent: true, NonSolid: true, Emissive: 14})
	glowstone := reg.MustRegister(voxel.BlockDef{Name: "glowstone", Emissive: 15})

	w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 16, Registry: reg})
	if err != nil {
		b.Fatal(err)
	}
	const numY = 8
	// Pre-populate a 5x5 grid of 16x128x16 columns surrounding (0, 0).
	for cx := -2; cx <= 2; cx++ {
		for cz := -2; cz <= 2; cz++ {
			if cx == 0 && cz == 0 {
				continue
			}
			col := generateTerrainColumn(cx, cz, numY, stone, glass, water, leaves, torch, glowstone)
			if err := w.SetChunks(col...); err != nil {
				b.Fatal(err)
			}
		}
	}
	targetCol := generateTerrainColumn(0, 0, numY, stone, glass, water, leaves, torch, glowstone)
	targetCoords := make([]voxel.ChunkCoord, numY)
	for i, cd := range targetCol {
		targetCoords[i] = cd.Coord
	}
	return w, reg, targetCol, targetCoords
}

func BenchmarkSetChunksColumn16x128x16(b *testing.B) {
	w, _, targetCol, targetCoords := setupStreamBenchWorld(b)
	b.ResetTimer()
	for range b.N {
		if err := w.SetChunks(targetCol...); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		w.RemoveChunks(targetCoords...)
		b.StartTimer()
	}
}

func BenchmarkPrepareChunksColumn16x128x16(b *testing.B) {
	_, reg, targetCol, _ := setupStreamBenchWorld(b)
	b.ResetTimer()
	for range b.N {
		p, err := voxel.PrepareChunks(16, reg, targetCol...)
		if err != nil {
			b.Fatal(err)
		}
		_ = p
	}
}

func BenchmarkInsertPreparedChunksColumn16x128x16(b *testing.B) {
	w, reg, targetCol, targetCoords := setupStreamBenchWorld(b)
	b.ResetTimer()
	for range b.N {
		b.StopTimer()
		p, err := voxel.PrepareChunks(16, reg, targetCol...)
		if err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		if err := w.InsertPreparedChunks(p); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		w.RemoveChunks(targetCoords...)
		b.StartTimer()
	}
}

func BenchmarkRemoveChunksColumn16x128x16(b *testing.B) {
	w, _, targetCol, targetCoords := setupStreamBenchWorld(b)
	b.ResetTimer()
	for range b.N {
		b.StopTimer()
		if err := w.SetChunks(targetCol...); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		w.RemoveChunks(targetCoords...)
	}
}

func BenchmarkRemoveEdgeColumn16x128x16(b *testing.B) {
	w, _, _, _ := setupStreamBenchWorld(b)
	reg := w.Registry()
	stone, _ := reg.ByName("stone")
	glass, _ := reg.ByName("glass")
	water, _ := reg.ByName("water")
	leaves, _ := reg.ByName("leaves")
	torch, _ := reg.ByName("torch")
	glowstone, _ := reg.ByName("glowstone")
	edgeCol := generateTerrainColumn(3, 0, 8, stone.ID, glass.ID, water.ID, leaves.ID, torch.ID, glowstone.ID)
	edgeCoords := make([]voxel.ChunkCoord, 8)
	for i, cd := range edgeCol {
		edgeCoords[i] = cd.Coord
	}
	b.ResetTimer()
	for range b.N {
		b.StopTimer()
		if err := w.SetChunks(edgeCol...); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		w.RemoveChunks(edgeCoords...)
	}
}

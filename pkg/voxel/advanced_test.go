package voxel_test

import (
	"bytes"
	"errors"
	"math"
	"math/rand"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/voxel"
)

func TestPaletteBitPackedStorageRAMAndDynamicTransitions(t *testing.T) {
	reg := voxel.NewRegistry()
	stone := reg.MustRegister(voxel.BlockDef{Name: "stone"})
	dirt := reg.MustRegister(voxel.BlockDef{Name: "dirt"})
	grass := reg.MustRegister(voxel.BlockDef{Name: "grass"})

	// 1. 64^3 chunk RAM comparison vs dense []BlockID (512 KB = 524,288 bytes).
	const n64 = 64
	const denseBytes64 = n64 * n64 * n64 * 2 // 524,288 bytes

	w64, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: n64, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}

	// Uniform single-block 64^3 chunk via SetChunk -> 0-bit palette storage (>8000x less RAM).
	uniformBlocks := make([]voxel.BlockID, n64*n64*n64)
	for i := range uniformBlocks {
		uniformBlocks[i] = stone
	}
	if err := w64.SetChunk(voxel.ChunkCoord{}, uniformBlocks); err != nil {
		t.Fatal(err)
	}
	ch := w64.Chunk(voxel.ChunkCoord{})
	if ch.BitsPerBlock() != 0 || ch.PaletteLen() != 1 {
		t.Fatalf("uniform 64^3 chunk: bits=%d palLen=%d, want (0, 1)", ch.BitsPerBlock(), ch.PaletteLen())
	}
	if ch.MemoryBytes() >= denseBytes64/1000 {
		t.Fatalf("uniform 64^3 chunk RAM = %d bytes, expected < %d", ch.MemoryBytes(), denseBytes64/1000)
	}
	if ch.Get(0, 0, 0) != stone || ch.Get(63, 63, 63) != stone || ch.Get(-1, 0, 0) != voxel.Air || ch.Get(64, 0, 0) != voxel.Air {
		t.Fatal("uniform 64^3 chunk Get/OOB mismatch")
	}

	// Low-variety 2-block 64^3 chunk (stone + air): 1-bit storage = ~32 KB (>15x less RAM than 512 KB).
	w64.SetBlock(voxel.BlockCoord{X: 10, Y: 20, Z: 30}, voxel.Air)
	if ch.BitsPerBlock() != 1 || ch.PaletteLen() != 2 {
		t.Fatalf("2-block 64^3 chunk: bits=%d palLen=%d, want (1, 2)", ch.BitsPerBlock(), ch.PaletteLen())
	}
	if ch.MemoryBytes()*8 >= denseBytes64 {
		t.Fatalf("2-block 64^3 chunk RAM = %d bytes, expected >8x reduction vs %d", ch.MemoryBytes(), denseBytes64)
	}

	// Changing that single air voxel back to stone collapses automatically to 0-bit!
	w64.SetBlock(voxel.BlockCoord{X: 10, Y: 20, Z: 30}, stone)
	if ch.BitsPerBlock() != 0 || ch.PaletteLen() != 1 {
		t.Fatalf("collapsed uniform 64^3 chunk: bits=%d palLen=%d, want (0, 1)", ch.BitsPerBlock(), ch.PaletteLen())
	}

	// 4-block 64^3 chunk (air, stone, dirt, grass): 2-bit storage (~64 KB, ~8x less RAM than 512 KB).
	w64.SetBlock(voxel.BlockCoord{X: 1, Y: 1, Z: 1}, voxel.Air)
	w64.SetBlock(voxel.BlockCoord{X: 2, Y: 2, Z: 2}, dirt)
	w64.SetBlock(voxel.BlockCoord{X: 3, Y: 3, Z: 3}, grass)
	if ch.BitsPerBlock() != 2 || ch.PaletteLen() != 4 {
		t.Fatalf("4-block 64^3 chunk: bits=%d palLen=%d, want (2, 4)", ch.BitsPerBlock(), ch.PaletteLen())
	}
	if ch.MemoryBytes() > 66*1024 {
		t.Fatalf("4-block 64^3 chunk RAM = %d bytes, want <= 66 KiB", ch.MemoryBytes())
	}
	// Replacing the only grass voxel with another new ID reuses its slot in-place without growing to 4-bit!
	w64.SetBlock(voxel.BlockCoord{X: 3, Y: 3, Z: 3}, voxel.BlockID(42))
	if ch.BitsPerBlock() != 2 || ch.Get(3, 3, 3) != voxel.BlockID(42) {
		t.Fatalf("slot reuse grew bit width: bits=%d got=%d", ch.BitsPerBlock(), ch.Get(3, 3, 3))
	}

	// 2. Full growth path 0 -> 1 -> 2 -> 4 -> 8 -> 16 and compaction back 16 -> 8 -> 4 -> 2 -> 1 -> 0.
	w16, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 16})
	if err != nil {
		t.Fatal(err)
	}
	want := make([]voxel.BlockID, 16*16*16)
	setAndTrack := func(lx, ly, lz int, id voxel.BlockID) {
		w16.SetBlock(voxel.BlockCoord{X: lx, Y: ly, Z: lz}, id)
		want[(ly*16+lz)*16+lx] = id
	}
	verifyAll := func(label string) {
		t.Helper()
		c := w16.Chunk(voxel.ChunkCoord{})
		unpacked := c.Blocks()
		if len(unpacked) != len(want) {
			t.Fatalf("%s: Blocks() len = %d, want %d", label, len(unpacked), len(want))
		}
		for ly := range 16 {
			for lz := range 16 {
				for lx := range 16 {
					idx := (ly*16+lz)*16 + lx
					if got := c.Get(lx, ly, lz); got != want[idx] {
						t.Fatalf("%s: Get(%d,%d,%d)=%d, want %d", label, lx, ly, lz, got, want[idx])
					}
					if unpacked[idx] != want[idx] {
						t.Fatalf("%s: Blocks()[%d]=%d, want %d", label, idx, unpacked[idx], want[idx])
					}
				}
			}
		}
	}

	// Insert 300 distinct non-zero IDs to force 0->1->2->4->8->16 direct mode.
	for i := range 300 {
		lx := i & 15
		lz := (i >> 4) & 15
		ly := i >> 8
		setAndTrack(lx, ly, lz, voxel.BlockID(i+1))
	}
	c16 := w16.Chunk(voxel.ChunkCoord{})
	if c16.BitsPerBlock() != 16 {
		t.Fatalf("after 300 unique blocks: BitsPerBlock = %d, want 16", c16.BitsPerBlock())
	}
	verifyAll("300 unique blocks (16-bit)")

	// Clear down to 20 unique blocks -> Compact shrinks 16 -> 8.
	for i := 20; i < 300; i++ {
		setAndTrack(i&15, i>>8, (i>>4)&15, voxel.Air)
	}
	c16.Compact()
	if c16.BitsPerBlock() != 8 {
		t.Fatalf("after compact to 21 unique (20+air): BitsPerBlock = %d, want 8", c16.BitsPerBlock())
	}
	verifyAll("compacted 8-bit")

	// Clear down to 10 unique blocks -> Compact shrinks 8 -> 4.
	for i := 10; i < 20; i++ {
		setAndTrack(i&15, i>>8, (i>>4)&15, voxel.Air)
	}
	c16.Compact()
	if c16.BitsPerBlock() != 4 {
		t.Fatalf("after compact to 11 unique: BitsPerBlock = %d, want 4", c16.BitsPerBlock())
	}
	verifyAll("compacted 4-bit")

	// Clear down to 3 unique blocks -> Compact shrinks 4 -> 2.
	for i := 3; i < 10; i++ {
		setAndTrack(i&15, i>>8, (i>>4)&15, voxel.Air)
	}
	c16.Compact()
	if c16.BitsPerBlock() != 2 {
		t.Fatalf("after compact to 4 unique: BitsPerBlock = %d, want 2", c16.BitsPerBlock())
	}
	verifyAll("compacted 2-bit")

	// YAML round-trip preserves exact blocks and loads directly into minimal bit width.
	data, err := voxel.SaveYAML(w16, "PaletteWorld")
	if err != nil {
		t.Fatalf("SaveYAML: %v", err)
	}
	loaded, _, err := voxel.LoadYAML(data)
	if err != nil {
		t.Fatalf("LoadYAML: %v", err)
	}
	data2, err := voxel.SaveYAML(loaded, "PaletteWorld")
	if err != nil {
		t.Fatalf("SaveYAML round-trip: %v", err)
	}
	if !bytes.Equal(data, data2) {
		t.Fatal("YAML round-trip mismatch with palette storage")
	}
	lc := loaded.Chunk(voxel.ChunkCoord{})
	if lc.BitsPerBlock() != 2 {
		t.Fatalf("loaded chunk BitsPerBlock = %d, want 2", lc.BitsPerBlock())
	}
	for ly := range 16 {
		for lz := range 16 {
			for lx := range 16 {
				idx := (ly*16+lz)*16 + lx
				if got := lc.Get(lx, ly, lz); got != want[idx] {
					t.Fatalf("loaded Get(%d,%d,%d)=%d, want %d", lx, ly, lz, got, want[idx])
				}
			}
		}
	}
}

func TestMultiLODMeshingDownsamplingAndBoundarySkirts(t *testing.T) {
	if voxel.LODStep(0) != 1 || voxel.LODStep(1) != 2 || voxel.LODStep(2) != 4 || voxel.LODStep(3) != 8 || voxel.LODStep(9) != 8 {
		t.Fatalf("unexpected LODStep values: %d %d %d %d %d",
			voxel.LODStep(0), voxel.LODStep(1), voxel.LODStep(2), voxel.LODStep(3), voxel.LODStep(9))
	}

	reg := voxel.NewRegistry()
	stone := reg.MustRegister(voxel.BlockDef{Name: "stone", MaterialID: 0})
	grass := reg.MustRegister(voxel.BlockDef{Name: "grass", MaterialID: 1})
	glass := reg.MustRegister(voxel.BlockDef{Name: "glass", Transparent: true, MaterialID: 2})

	// 1. Build rolling hills across two adjacent 16^3 chunks: (0,0,0) and (1,0,0).
	w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 16, VoxelSize: 1, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	for z := range 16 {
		for x := range 32 {
			h := 3 + int(2.5*math.Sin(float64(x)*0.35)+1.5*math.Cos(float64(z)*0.4))
			for y := 0; y <= h; y++ {
				id := stone
				if y == h {
					id = grass
				}
				w.SetBlock(voxel.BlockCoord{X: x, Y: y, Z: z}, id)
			}
		}
	}

	mesher := voxel.NewMesher()
	cc0 := voxel.ChunkCoord{X: 0, Y: 0, Z: 0}
	var noSkirtQuads [4]int
	for lod := uint8(0); lod <= voxel.MaxLODLevel; lod++ {
		opts := voxel.MeshOptions{
			LODLevel:         lod,
			AmbientOcclusion: true,
			Lighting:         true,
			SmoothLighting:   true,
			WorldSpace:       true,
		}
		cm := mesher.MeshChunk(w, cc0, opts)
		if cm.Empty() {
			t.Fatalf("LOD %d produced empty mesh", lod)
		}
		if cm.LODLevel != lod {
			t.Fatalf("ChunkMesh.LODLevel = %d, want %d", cm.LODLevel, lod)
		}
		assertValidCCWMesh(t, cm)
		if len(cm.AO) != len(cm.Mesh.Positions) || len(cm.SkyLight) != len(cm.Mesh.Positions) ||
			len(cm.BlockLight) != len(cm.Mesh.Positions) || len(cm.BlockLightRGB) != len(cm.Mesh.Positions) ||
			len(cm.Colors) != len(cm.Mesh.Positions) {
			t.Fatalf("LOD %d attribute slice length mismatch", lod)
		}

		noSkirt := mesher.MeshChunk(w, cc0, voxel.MeshOptions{
			LODLevel:      lod,
			DisableSkirts: true,
		})
		assertValidCCWMesh(t, noSkirt)
		noSkirtQuads[lod] = noSkirt.QuadCount

		if lod > 0 && cm.QuadCount <= noSkirt.QuadCount {
			t.Fatalf("LOD %d with skirts QuadCount=%d must exceed DisableSkirts QuadCount=%d",
				lod, cm.QuadCount, noSkirt.QuadCount)
		}
	}
	// Coarser LODs progressively reduce triangle/quad complexity on detailed terrain.
	if !(noSkirtQuads[0] > noSkirtQuads[1] && noSkirtQuads[1] > noSkirtQuads[2] && noSkirtQuads[2] >= noSkirtQuads[3]) {
		t.Fatalf("expected decreasing quad counts across LOD 0..3, got %v", noSkirtQuads)
	}

	// 2. Verify zero cracks at the shared X=16 boundary between LOD 1 chunk (0,0,0) and LOD 0 chunk (1,0,0):
	//    Set up a sharp step where (15, 4, z) is stone (so LOD 1 macro-cell Y in [4,6) is solid up to y=6)
	//    while neighbor chunk (1,0,0) has terrain only up to y=3 (air at y=4,5).
	wStep, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 16, VoxelSize: 1, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	wStep.FillBox(voxel.BlockCoord{X: 0, Y: 0, Z: 0}, voxel.BlockCoord{X: 15, Y: 4, Z: 15}, stone)
	wStep.FillBox(voxel.BlockCoord{X: 16, Y: 0, Z: 0}, voxel.BlockCoord{X: 31, Y: 3, Z: 15}, stone)

	lod1 := mesher.MeshChunk(wStep, voxel.ChunkCoord{X: 0}, voxel.MeshOptions{LODLevel: 1, WorldSpace: true})
	lod0 := mesher.MeshChunk(wStep, voxel.ChunkCoord{X: 1}, voxel.MeshOptions{LODLevel: 0, WorldSpace: true})
	assertValidCCWMesh(t, lod1)
	assertValidCCWMesh(t, lod0)

	// On the shared X=16 boundary plane, LOD 1 must emit +X vertical geometry/skirts
	// covering the vertical step from y=4 up to y=6 so there is no gap against LOD 0!
	coversStep := false
	for i := 0; i < len(lod1.Mesh.Positions); i += 4 {
		if lod1.Mesh.Normals[i] != (math3d.Vec3{X: 1}) {
			continue
		}
		minY, maxY := float32(1e9), float32(-1e9)
		atBoundary := true
		for k := range 4 {
			p := lod1.Mesh.Positions[i+k]
			if math.Abs(float64(p.X-16)) > 1e-4 {
				atBoundary = false
			}
			if p.Y < minY {
				minY = p.Y
			}
			if p.Y > maxY {
				maxY = p.Y
			}
		}
		if atBoundary && minY <= 4.0+1e-4 && maxY >= 6.0-1e-4 {
			coversStep = true
			break
		}
	}
	if !coversStep {
		t.Fatal("LOD 1 boundary skirt/face did not seal vertical transition [4, 6] at X=16 against LOD 0 neighbor")
	}

	// 3. Deterministic majority + opaque-over-transparent + lowest-ID tie-breaking.
	wTie, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 4, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	// In a 2x2x2 cell: 4 glass (transparent), 2 grass (ID 2, opaque), 2 stone (ID 1, opaque).
	// Opaque beats transparent; tie between stone(1) and grass(2) must deterministically pick stone(1, MaterialID 0)!
	wTie.SetBlock(voxel.BlockCoord{X: 0, Y: 0, Z: 0}, glass)
	wTie.SetBlock(voxel.BlockCoord{X: 1, Y: 0, Z: 0}, glass)
	wTie.SetBlock(voxel.BlockCoord{X: 0, Y: 0, Z: 1}, glass)
	wTie.SetBlock(voxel.BlockCoord{X: 1, Y: 0, Z: 1}, glass)
	wTie.SetBlock(voxel.BlockCoord{X: 0, Y: 1, Z: 0}, grass)
	wTie.SetBlock(voxel.BlockCoord{X: 1, Y: 1, Z: 0}, grass)
	wTie.SetBlock(voxel.BlockCoord{X: 0, Y: 1, Z: 1}, stone)
	wTie.SetBlock(voxel.BlockCoord{X: 1, Y: 1, Z: 1}, stone)

	// Also verify clamping LODLevel=3 (step 8) on ChunkSize=4 clamps cleanly to LODLevel=2 (step 4).
	tieLOD := mesher.MeshChunk(wTie, voxel.ChunkCoord{}, voxel.MeshOptions{LODLevel: 3, DisableSkirts: true})
	assertValidCCWMesh(t, tieLOD)
	if tieLOD.LODLevel != 2 {
		t.Fatalf("ChunkSize=4 with LODLevel=3 clamped to %d, want 2", tieLOD.LODLevel)
	}
	if len(tieLOD.SubMeshes) != 1 || tieLOD.SubMeshes[0].MaterialID != 0 {
		t.Fatalf("tie-breaking picked wrong material: %+v, want MaterialID 0 (stone)", tieLOD.SubMeshes)
	}
}

func TestColoredRGBLightingPropagationBlendingAndBackwardsCompat(t *testing.T) {
	reg := voxel.NewRegistry()
	if _, err := reg.Register(voxel.BlockDef{Name: "bad_rgb", EmissiveRGB: [3]uint8{16, 0, 0}}); !errors.Is(err, voxel.ErrInvalidBlock) {
		t.Fatalf("EmissiveRGB=16 err = %v, want ErrInvalidBlock", err)
	}

	stone := reg.MustRegister(voxel.BlockDef{Name: "stone", MaterialID: 0})
	water := reg.MustRegister(voxel.BlockDef{Name: "water", Transparent: true, NonSolid: true, LightOpacity: 2, MaterialID: 1})
	redTorch := reg.MustRegister(voxel.BlockDef{Name: "red_torch", Transparent: true, NonSolid: true, EmissiveRGB: [3]uint8{14, 0, 0}, MaterialID: 2})
	blueCrystal := reg.MustRegister(voxel.BlockDef{Name: "blue_crystal", Transparent: true, NonSolid: true, EmissiveRGB: [3]uint8{0, 0, 14}, MaterialID: 3})
	greenLamp := reg.MustRegister(voxel.BlockDef{Name: "green_lamp", EmissiveRGB: [3]uint8{0, 12, 0}, MaterialID: 4})
	warmTorch := reg.MustRegister(voxel.BlockDef{Name: "warm_torch", Transparent: true, NonSolid: true, Emissive: 10, MaterialID: 5})

	if reg.Emissive(redTorch) != 14 || reg.EmissiveRGB(redTorch) != ([3]uint8{14, 0, 0}) {
		t.Fatalf("redTorch emissive mismatch: scalar=%d rgb=%v", reg.Emissive(redTorch), reg.EmissiveRGB(redTorch))
	}

	// Build a dark sealed 2-chunk tunnel along X: (0,0,0) and (1,0,0).
	w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 16, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	w.FillBox(voxel.BlockCoord{X: 0, Y: 0, Z: 0}, voxel.BlockCoord{X: 31, Y: 8, Z: 15}, stone)
	w.FillBox(voxel.BlockCoord{X: 1, Y: 1, Z: 1}, voxel.BlockCoord{X: 30, Y: 7, Z: 14}, voxel.Air)

	mesher := voxel.NewMesher()
	opts := voxel.MeshOptions{
		Lighting:         true,
		SmoothLighting:   true,
		AmbientOcclusion: true,
		WorldSpace:       true,
	}
	mesher.RemeshDirty(w, opts)

	// Place red torch in chunk 0 at (12, 1, 7) and blue crystal in chunk 1 at (18, 1, 7).
	// Distance between them is 6; midpoint is (15, 1, 7) (chunk 0 border) and (16, 1, 7) (chunk 1 border).
	w.SetBlock(voxel.BlockCoord{X: 12, Y: 1, Z: 7}, redTorch)
	w.SetBlock(voxel.BlockCoord{X: 18, Y: 1, Z: 7}, blueCrystal)

	// Verify exact per-channel RGB levels across the chunk boundary!
	if got := w.BlockLightRGB(voxel.BlockCoord{X: 15, Y: 1, Z: 7}); got != ([3]uint8{11, 0, 11}) {
		t.Fatalf("midpoint (15,1,7) BlockLightRGB = %v, want [11 0 11]", got)
	}
	if got := w.BlockLightRGB(voxel.BlockCoord{X: 16, Y: 1, Z: 7}); got != ([3]uint8{10, 0, 12}) {
		t.Fatalf("border (16,1,7) BlockLightRGB = %v, want [10 0 12]", got)
	}
	if got := w.BlockLight(voxel.BlockCoord{X: 16, Y: 1, Z: 7}); got != 12 {
		t.Fatalf("border (16,1,7) effective BlockLight = %d, want 12", got)
	}

	// Remesh both chunks and confirm smooth purple blending & zero seams at X=16!
	rebuilt := mesher.RemeshDirty(w, opts)
	if len(rebuilt) != 2 {
		t.Fatalf("expected 2 dirty chunks after cross-border RGB lights, got %d", len(rebuilt))
	}
	cm0, cm1 := rebuilt[0], rebuilt[1]
	assertValidCCWMesh(t, cm0)
	assertValidCCWMesh(t, cm1)

	type vKey struct{ x, y, z int }
	collectFloor := func(cm voxel.ChunkMesh) map[vKey]math3d.Vec4 {
		out := make(map[vKey]math3d.Vec4)
		for i, p := range cm.Mesh.Positions {
			if cm.Mesh.Normals[i] != (math3d.Vec3{Y: 1}) {
				continue
			}
			if math.Abs(float64(p.X-16)) < 1e-4 && math.Abs(float64(p.Y-1)) < 1e-4 {
				k := vKey{int(math.Round(float64(p.X))), int(math.Round(float64(p.Y))), int(math.Round(float64(p.Z)))}
				out[k] = cm.Colors[i]
			}
		}
		return out
	}
	b0, b1 := collectFloor(cm0), collectFloor(cm1)
	sawPurple := false
	matched := 0
	for k, c0 := range b0 {
		c1, ok := b1[k]
		if !ok {
			continue
		}
		matched++
		if c0 != c1 {
			t.Fatalf("RGB smooth lighting seam at %+v: chunk0=%+v chunk1=%+v", k, c0, c1)
		}
		if c0.X > 0.2 && c0.Z > 0.2 && c0.Y < 0.01 {
			sawPurple = true
		}
	}
	if matched == 0 || !sawPurple {
		t.Fatalf("expected seamless purple-blended boundary vertices (matched=%d sawPurple=%v)", matched, sawPurple)
	}

	// Remove red torch: red channel drops to 0 while blue channel remains intact!
	w.SetBlock(voxel.BlockCoord{X: 12, Y: 1, Z: 7}, voxel.Air)
	if got := w.BlockLightRGB(voxel.BlockCoord{X: 15, Y: 1, Z: 7}); got != ([3]uint8{0, 0, 11}) {
		t.Fatalf("after removing redTorch, (15,1,7) RGB = %v, want [0 0 11]", got)
	}

	// YAML round-trip preserves EmissiveRGB and matches lighting after reload.
	w.SetBlock(voxel.BlockCoord{X: 12, Y: 1, Z: 7}, redTorch)
	w.SetBlock(voxel.BlockCoord{X: 14, Y: 1, Z: 7}, greenLamp)
	w.SetBlock(voxel.BlockCoord{X: 10, Y: 1, Z: 7}, warmTorch)
	w.SetBlock(voxel.BlockCoord{X: 13, Y: 1, Z: 7}, water)

	data, err := voxel.SaveYAML(w, "RGBWorld")
	if err != nil {
		t.Fatalf("SaveYAML: %v", err)
	}
	loaded, _, err := voxel.LoadYAML(data)
	if err != nil {
		t.Fatalf("LoadYAML: %v", err)
	}
	data2, err := voxel.SaveYAML(loaded, "RGBWorld")
	if err != nil {
		t.Fatalf("SaveYAML round-trip: %v", err)
	}
	if !bytes.Equal(data, data2) {
		t.Fatalf("RGB YAML round-trip changed bytes:\n%s\n---\n%s", data, data2)
	}
	for x := 5; x <= 25; x++ {
		p := voxel.BlockCoord{X: x, Y: 1, Z: 7}
		if w.BlockLightRGB(p) != loaded.BlockLightRGB(p) || w.BlockLight(p) != loaded.BlockLight(p) {
			t.Fatalf("loaded RGB/scalar mismatch at %+v: got (%v,%d) want (%v,%d)",
				p, loaded.BlockLightRGB(p), loaded.BlockLight(p), w.BlockLightRGB(p), w.BlockLight(p))
		}
	}

	// Validation rejects bad emissiveRGB YAML.
	for _, tc := range []struct {
		name      string
		yaml      string
		wantField string
	}{
		{
			name:      "wrong length",
			yaml:      "version: 1\nchunkSize: 4\npalette:\n  - id: 1\n    name: bad\n    emissiveRGB: [15, 0]\n",
			wantField: "palette[0].emissiveRGB",
		},
		{
			name:      "channel over 15",
			yaml:      "version: 1\nchunkSize: 4\npalette:\n  - id: 1\n    name: bad\n    emissiveRGB: [0, 16, 0]\n",
			wantField: "palette[0].emissiveRGB[1]",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := voxel.ParseWith([]byte(tc.yaml), "rgb.voxel.yaml")
			le, ok := loaderr.As(err)
			if !ok || le.Field != tc.wantField {
				t.Fatalf("err = %v, want Field=%q", err, tc.wantField)
			}
		})
	}

	// Randomized differential test mixing RGB emitters, monochrome torches, water, stone,
	// SetBlock, SetChunks, and RemoveChunks against FromDoc/RecomputeLight!
	wRand, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 4, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	palette := []voxel.BlockID{voxel.Air, voxel.Air, voxel.Air, stone, water, redTorch, blueCrystal, greenLamp, warmTorch}
	rng := rand.New(rand.NewSource(4395))
	minP := voxel.BlockCoord{X: -6, Y: -6, Z: -6}
	maxP := voxel.BlockCoord{X: 10, Y: 10, Z: 10}

	assertRGBEqual := func(step int) {
		t.Helper()
		ref := cloneAndRecompute(t, wRand)
		for y := minP.Y; y <= maxP.Y; y++ {
			for z := minP.Z; z <= maxP.Z; z++ {
				for x := minP.X; x <= maxP.X; x++ {
					p := voxel.BlockCoord{X: x, Y: y, Z: z}
					gs, gb := wRand.Light(p)
					ws, wb := ref.Light(p)
					grgb := wRand.BlockLightRGB(p)
					wrgb := ref.BlockLightRGB(p)
					if gs != ws || gb != wb || grgb != wrgb {
						t.Fatalf("step %d light mismatch at %+v: got (sky=%d blk=%d rgb=%v), want (sky=%d blk=%d rgb=%v)",
							step, p, gs, gb, grgb, ws, wb, wrgb)
					}
				}
			}
		}
	}

	for step := range 80 {
		switch rng.Intn(4) {
		case 0, 1:
			p := voxel.BlockCoord{X: rng.Intn(9) - 2, Y: rng.Intn(9) - 2, Z: rng.Intn(9) - 2}
			wRand.SetBlock(p, palette[rng.Intn(len(palette))])
		case 2:
			cc := voxel.ChunkCoord{X: rng.Intn(3) - 1, Y: rng.Intn(3) - 1, Z: rng.Intn(3) - 1}
			blocks := make([]voxel.BlockID, 64)
			for i := range blocks {
				blocks[i] = palette[rng.Intn(len(palette))]
			}
			if err := wRand.SetChunk(cc, blocks); err != nil {
				t.Fatal(err)
			}
		case 3:
			cc := voxel.ChunkCoord{X: rng.Intn(3) - 1, Y: rng.Intn(3) - 1, Z: rng.Intn(3) - 1}
			wRand.RemoveChunk(cc)
		}
		if step%4 == 0 {
			assertRGBEqual(step)
		}
	}
	assertRGBEqual(80)
}

func TestNonCubeShapesStatesCullingAndYAMLPersistence(t *testing.T) {
	// 1. BlockState bit packing & helpers.
	st := voxel.MakeBlockState(voxel.FacingWest, voxel.HalfTop, 5)
	if st.Facing() != voxel.FacingWest || st.Half() != voxel.HalfTop || st.FluidLevel() != 5 {
		t.Fatalf("MakeBlockState mismatch: facing=%d half=%d fluid=%d", st.Facing(), st.Half(), st.FluidLevel())
	}
	if !math3d.ApproxEqual(st.FluidHeight(), 3.0/8.0, 1e-6) {
		t.Fatalf("FluidHeight(5) = %v, want 0.375", st.FluidHeight())
	}
	st2 := st.WithFacing(voxel.FacingEast).WithHalf(voxel.HalfBottom).WithFluidLevel(0)
	if st2.Facing() != voxel.FacingEast || st2.Half() != voxel.HalfBottom || st2.FluidLevel() != 0 || st2.FluidHeight() != 1.0 {
		t.Fatalf("With* mutators mismatch: %+v", st2)
	}

	// 2. Registry shape validation.
	reg := voxel.NewRegistry()
	if _, err := reg.Register(voxel.BlockDef{Name: "bad_shape", Shape: "pyramid"}); !errors.Is(err, voxel.ErrInvalidBlock) {
		t.Fatalf("invalid shape err = %v, want ErrInvalidBlock", err)
	}
	if _, err := reg.Register(voxel.BlockDef{Name: "empty_custom", Shape: voxel.ShapeCustom}); !errors.Is(err, voxel.ErrInvalidBlock) {
		t.Fatalf("empty custom shape err = %v, want ErrInvalidBlock", err)
	}
	if _, err := reg.Register(voxel.BlockDef{
		Name:       "bad_box",
		Shape:      voxel.ShapeCustom,
		ShapeBoxes: []voxel.ShapeBox{{Min: math3d.Vec3{X: 0.5}, Max: math3d.Vec3{X: 0.2, Y: 1, Z: 1}}},
	}); !errors.Is(err, voxel.ErrInvalidBlock) {
		t.Fatalf("inverted box err = %v, want ErrInvalidBlock", err)
	}
	if _, err := reg.Register(voxel.BlockDef{
		Name:       "box_on_cube",
		Shape:      voxel.ShapeCube,
		ShapeBoxes: []voxel.ShapeBox{{Min: math3d.Vec3{}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}}},
	}); !errors.Is(err, voxel.ErrInvalidBlock) {
		t.Fatalf("box on cube err = %v, want ErrInvalidBlock", err)
	}

	stone := reg.MustRegister(voxel.BlockDef{Name: "stone", MaterialID: 0})
	slab := reg.MustRegister(voxel.BlockDef{Name: "stone_slab", Shape: voxel.ShapeSlab, MaterialID: 1})
	stair := reg.MustRegister(voxel.BlockDef{Name: "oak_stair", Shape: voxel.ShapeStair, MaterialID: 2})
	flower := reg.MustRegister(voxel.BlockDef{Name: "flower", Shape: voxel.ShapeCross, Transparent: true, NonSolid: true, MaterialID: 3})
	fluid := reg.MustRegister(voxel.BlockDef{Name: "water_flow", Shape: voxel.ShapeFluid, Transparent: true, NonSolid: true, LightOpacity: 2, MaterialID: 4})
	post := reg.MustRegister(voxel.BlockDef{
		Name:       "fence_post",
		Shape:      voxel.ShapeCustom,
		MaterialID: 5,
		ShapeBoxes: []voxel.ShapeBox{
			{Min: math3d.Vec3{X: 0.375, Y: 0, Z: 0.375}, Max: math3d.Vec3{X: 0.625, Y: 1, Z: 0.625}},
			{Min: math3d.Vec3{X: 0.375, Y: 0.5, Z: 0}, Max: math3d.Vec3{X: 0.625, Y: 0.75, Z: 0.375}},
		},
		ShapeQuads: []voxel.ShapeQuad{
			{
				Corners: [4]math3d.Vec3{
					{X: 0.25, Y: 0.25, Z: 0.75},
					{X: 0.75, Y: 0.25, Z: 0.75},
					{X: 0.75, Y: 0.75, Z: 0.75},
					{X: 0.25, Y: 0.75, Z: 0.75},
				},
				DoubleSided: true,
			},
		},
	})

	// Non-cube blocks MUST NOT report IsOpaque or IsFullCube!
	for _, id := range []voxel.BlockID{slab, stair, flower, fluid, post} {
		if reg.IsOpaque(id) || reg.IsFullCube(id) {
			t.Fatalf("non-cube block %d must not be opaque or full cube", id)
		}
	}

	w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 8, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}

	// 3. Culling invariant: stone cube surrounded by non-cube blocks STILL emits all 6 faces!
	w.SetBlock(voxel.BlockCoord{X: 4, Y: 4, Z: 4}, stone)
	w.SetBlock(voxel.BlockCoord{X: 5, Y: 4, Z: 4}, slab)
	w.SetBlock(voxel.BlockCoord{X: 3, Y: 4, Z: 4}, stair)
	w.SetBlock(voxel.BlockCoord{X: 4, Y: 5, Z: 4}, flower)
	w.SetBlock(voxel.BlockCoord{X: 4, Y: 3, Z: 4}, fluid)
	w.SetBlock(voxel.BlockCoord{X: 4, Y: 4, Z: 5}, post)
	w.SetBlock(voxel.BlockCoord{X: 4, Y: 4, Z: 3}, slab)

	cm := w.MeshChunk(voxel.ChunkCoord{}, voxel.MeshOptions{Lighting: true, AmbientOcclusion: true})
	assertValidCCWMesh(t, cm)
	// Stone is MaterialID 0 -> must have all 6 faces (36 indices)!
	if len(cm.SubMeshes) == 0 || cm.SubMeshes[0].MaterialID != 0 || cm.SubMeshes[0].IndexCount != 36 {
		t.Fatalf("stone surrounded by non-cube blocks had SubMesh[0]=%+v, want MaterialID=0 IndexCount=36 (6 faces)", cm.SubMeshes[0])
	}

	// 4. Test slabs (bottom vs top half + same-half side culling + chunk-border SetState dirtying).
	w.Clear()
	w.SetBlockWithState(voxel.BlockCoord{X: 7, Y: 1, Z: 2}, slab, voxel.MakeBlockState(voxel.FacingNorth, voxel.HalfBottom, 0))
	w.SetBlockWithState(voxel.BlockCoord{X: 8, Y: 1, Z: 2}, slab, voxel.MakeBlockState(voxel.FacingNorth, voxel.HalfBottom, 0))
	w.RemeshDirty(voxel.MeshOptions{})
	cmSlab0 := w.MeshChunk(voxel.ChunkCoord{X: 0}, voxel.MeshOptions{})
	assertValidCCWMesh(t, cmSlab0)
	// Shared +X face between two identical bottom slabs is culled -> 5 quads; Y in [1, 1.5].
	if cmSlab0.QuadCount != 5 {
		t.Fatalf("bottom slab next to identical bottom slab QuadCount = %d, want 5", cmSlab0.QuadCount)
	}
	if !math3d.ApproxEqual(cmSlab0.Bounds.Min.Y, 1.0, 1e-5) || !math3d.ApproxEqual(cmSlab0.Bounds.Max.Y, 1.5, 1e-5) {
		t.Fatalf("bottom slab Y bounds = [%v, %v], want [1, 1.5]", cmSlab0.Bounds.Min.Y, cmSlab0.Bounds.Max.Y)
	}

	// Flip slab at (7,1,2) to HalfTop via SetState -> must dirty BOTH chunk (0,0,0) and chunk (1,0,0),
	// and expose the shared face (6 quads, Y in [1.5, 2.0])!
	if !w.SetState(voxel.BlockCoord{X: 7, Y: 1, Z: 2}, voxel.MakeBlockState(voxel.FacingNorth, voxel.HalfTop, 0)) {
		t.Fatal("SetState returned false")
	}
	if !w.IsDirty(voxel.ChunkCoord{X: 0}) || !w.IsDirty(voxel.ChunkCoord{X: 1}) {
		t.Fatalf("border SetState dirtied %v, want both (0,0,0) and (1,0,0)", w.DirtyChunks())
	}
	cmSlabTop := w.MeshChunk(voxel.ChunkCoord{X: 0}, voxel.MeshOptions{})
	assertValidCCWMesh(t, cmSlabTop)
	if cmSlabTop.QuadCount != 6 {
		t.Fatalf("top slab next to bottom slab QuadCount = %d, want 6", cmSlabTop.QuadCount)
	}
	if !math3d.ApproxEqual(cmSlabTop.Bounds.Min.Y, 1.5, 1e-5) || !math3d.ApproxEqual(cmSlabTop.Bounds.Max.Y, 2.0, 1e-5) {
		t.Fatalf("top slab Y bounds = [%v, %v], want [1.5, 2.0]", cmSlabTop.Bounds.Min.Y, cmSlabTop.Bounds.Max.Y)
	}

	// 5. Test stairs across all 4 facings x 2 halves -> valid CCW meshes & exact rotated riser/step positions.
	wantBackCenter := [4]math3d.Vec2{
		voxel.FacingNorth: {X: 2.5, Y: 2.25}, // back half z in [2.0, 2.5]
		voxel.FacingEast:  {X: 2.75, Y: 2.5}, // back half x in [2.5, 3.0]
		voxel.FacingSouth: {X: 2.5, Y: 2.75}, // back half z in [2.5, 3.0]
		voxel.FacingWest:  {X: 2.25, Y: 2.5}, // back half x in [2.0, 2.5]
	}
	for _, half := range []voxel.BlockHalf{voxel.HalfBottom, voxel.HalfTop} {
		for f := voxel.FacingNorth; f <= voxel.FacingWest; f++ {
			w.Clear()
			w.SetBlockWithState(voxel.BlockCoord{X: 2, Y: 2, Z: 2}, stair, voxel.MakeBlockState(f, half, 0))
			cmStair := w.MeshChunk(voxel.ChunkCoord{}, voxel.MeshOptions{Lighting: true, AmbientOcclusion: true})
			assertValidCCWMesh(t, cmStair)
			if cmStair.QuadCount == 0 {
				t.Fatalf("stair facing=%d half=%d emitted 0 quads", f, half)
			}
			// Check the exposed upper (for HalfBottom, Y=3) or lower (for HalfTop, Y=2) step face center in XZ.
			targetY := float32(3.0)
			targetNorm := math3d.Vec3{Y: 1}
			if half == voxel.HalfTop {
				targetY = 2.0
				targetNorm = math3d.Vec3{Y: -1}
			}
			var sx, sz float32
			cnt := 0
			for i, p := range cmStair.Mesh.Positions {
				if cmStair.Mesh.Normals[i] == targetNorm && math.Abs(float64(p.Y-targetY)) < 1e-4 {
					sx += p.X
					sz += p.Z
					cnt++
				}
			}
			if cnt != 4 {
				t.Fatalf("stair facing=%d half=%d target step face vertices = %d, want 4", f, half, cnt)
			}
			got := math3d.Vec2{X: sx / 4, Y: sz / 4}
			wantC := wantBackCenter[f]
			if !math3d.ApproxEqual(got.X, wantC.X, 1e-4) || !math3d.ApproxEqual(got.Y, wantC.Y, 1e-4) {
				t.Fatalf("stair facing=%d half=%d back step XZ center = %+v, want %+v", f, half, got, wantC)
			}
		}
	}

	// 6. Test cross-quad foliage (4 quads = 2 double-sided diagonals) and fractional fluid levels 0..7.
	w.Clear()
	w.SetBlock(voxel.BlockCoord{X: 1, Y: 1, Z: 1}, flower)
	cmCross := w.MeshChunk(voxel.ChunkCoord{}, voxel.MeshOptions{Lighting: true})
	assertValidCCWMesh(t, cmCross)
	if cmCross.QuadCount != 4 {
		t.Fatalf("cross-quad foliage QuadCount = %d, want 4", cmCross.QuadCount)
	}

	for lvl := uint8(0); lvl <= voxel.MaxFluidLevel; lvl++ {
		w.Clear()
		w.SetBlockWithState(voxel.BlockCoord{X: 2, Y: 1, Z: 2}, fluid, voxel.MakeBlockState(voxel.FacingNorth, voxel.HalfBottom, lvl))
		cmFluid := w.MeshChunk(voxel.ChunkCoord{}, voxel.MeshOptions{})
		assertValidCCWMesh(t, cmFluid)
		wantTop := 1.0 + float32(8-lvl)/8.0
		if !math3d.ApproxEqual(cmFluid.Bounds.Max.Y, wantTop, 1e-5) {
			t.Fatalf("fluid level %d top Y = %v, want %v", lvl, cmFluid.Bounds.Max.Y, wantTop)
		}
	}

	// 7. Test custom shape across all 4 facings + YAML WorldDoc round-trip with StateRuns + streaming ChunkData.States!
	w.Clear()
	w.SetBlockWithState(voxel.BlockCoord{X: 1, Y: 1, Z: 1}, post, voxel.MakeBlockState(voxel.FacingEast, voxel.HalfBottom, 0))
	w.SetBlockWithState(voxel.BlockCoord{X: 2, Y: 1, Z: 1}, stair, voxel.MakeBlockState(voxel.FacingSouth, voxel.HalfTop, 0))
	w.SetBlockWithState(voxel.BlockCoord{X: 3, Y: 1, Z: 1}, fluid, voxel.MakeBlockState(voxel.FacingNorth, voxel.HalfBottom, 4))
	cmCustom := w.MeshChunk(voxel.ChunkCoord{}, voxel.MeshOptions{Lighting: true, AmbientOcclusion: true})
	assertValidCCWMesh(t, cmCustom)

	data, err := voxel.SaveYAML(w, "ShapesWorld")
	if err != nil {
		t.Fatalf("SaveYAML shapes: %v", err)
	}
	if !strings.Contains(string(data), "stateRuns:") {
		t.Fatalf("expected stateRuns in YAML output:\n%s", data)
	}
	loaded, _, err := voxel.LoadYAML(data)
	if err != nil {
		t.Fatalf("LoadYAML shapes: %v", err)
	}
	if got := loaded.GetState(voxel.BlockCoord{X: 1, Y: 1, Z: 1}); got != voxel.MakeBlockState(voxel.FacingEast, voxel.HalfBottom, 0) {
		t.Fatalf("loaded post state = %v, want FacingEast", got)
	}
	if got := loaded.GetState(voxel.BlockCoord{X: 2, Y: 1, Z: 1}); got != voxel.MakeBlockState(voxel.FacingSouth, voxel.HalfTop, 0) {
		t.Fatalf("loaded stair state = %v, want FacingSouth+HalfTop", got)
	}
	if got := loaded.GetState(voxel.BlockCoord{X: 3, Y: 1, Z: 1}); got != voxel.MakeBlockState(voxel.FacingNorth, voxel.HalfBottom, 4) {
		t.Fatalf("loaded fluid state = %v, want FluidLevel=4", got)
	}
	data2, err := voxel.SaveYAML(loaded, "ShapesWorld")
	if err != nil {
		t.Fatalf("SaveYAML shapes round-trip: %v", err)
	}
	if !bytes.Equal(data, data2) {
		t.Fatalf("shapes YAML round-trip changed bytes:\n%s\n---\n%s", data, data2)
	}

	// Verify stateRuns is omitted when all states are 0.
	wPlain, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 4, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	wPlain.SetBlock(voxel.BlockCoord{X: 0, Y: 0, Z: 0}, stone)
	plainYAML, err := voxel.SaveYAML(wPlain, "Plain")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plainYAML), "stateRuns") {
		t.Fatalf("plain chunk YAML should omit stateRuns:\n%s", plainYAML)
	}

	// Verify streaming ChunkData.States preserves states.
	vol := 8 * 8 * 8
	blocks := make([]voxel.BlockID, vol)
	states := make([]voxel.BlockState, vol)
	blocks[0] = stair
	states[0] = voxel.MakeBlockState(voxel.FacingWest, voxel.HalfTop, 0)
	wStream, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 8, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	if err := wStream.SetChunks(voxel.ChunkData{Coord: voxel.ChunkCoord{}, Blocks: blocks, States: states}); err != nil {
		t.Fatalf("SetChunks with States: %v", err)
	}
	if got := wStream.GetState(voxel.BlockCoord{X: 0, Y: 0, Z: 0}); got != states[0] {
		t.Fatalf("streamed state = %v, want %v", got, states[0])
	}
}

func TestReviewRegressionFixes(t *testing.T) {
	t.Run("RGB at world bottom not washed out to white", func(t *testing.T) {
		reg := voxel.NewRegistry()
		stone := reg.MustRegister(voxel.BlockDef{Name: "stone"})
		redTorch := reg.MustRegister(voxel.BlockDef{Name: "red_torch", Transparent: true, NonSolid: true, EmissiveRGB: [3]uint8{14, 0, 0}})

		w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 8, Registry: reg})
		if err != nil {
			t.Fatal(err)
		}
		// Sealed roof above (y=4) so sky light is 0 at y=0 (minChunkY = 0),
		// stone at (4, 0, 4) and red torch right beside it at (3, 0, 4).
		w.FillBox(voxel.BlockCoord{X: 0, Y: 4, Z: 0}, voxel.BlockCoord{X: 7, Y: 4, Z: 7}, stone)
		w.FillBox(voxel.BlockCoord{X: 0, Y: 0, Z: 0}, voxel.BlockCoord{X: 7, Y: 3, Z: 0}, stone)
		w.FillBox(voxel.BlockCoord{X: 0, Y: 0, Z: 7}, voxel.BlockCoord{X: 7, Y: 3, Z: 7}, stone)
		w.FillBox(voxel.BlockCoord{X: 0, Y: 0, Z: 0}, voxel.BlockCoord{X: 0, Y: 3, Z: 7}, stone)
		w.FillBox(voxel.BlockCoord{X: 7, Y: 0, Z: 0}, voxel.BlockCoord{X: 7, Y: 3, Z: 7}, stone)
		w.SetBlock(voxel.BlockCoord{X: 4, Y: 0, Z: 4}, stone)
		w.SetBlock(voxel.BlockCoord{X: 3, Y: 0, Z: 4}, redTorch)

		// Check LOD 0 underside (y=0, normal -Y) with smooth lighting: must be pure red (G==0, B==0).
		cm := w.MeshChunk(voxel.ChunkCoord{}, voxel.MeshOptions{Lighting: true, SmoothLighting: true})
		assertValidCCWMesh(t, cm)
		sawUndersideRed := false
		for i, p := range cm.Mesh.Positions {
			if cm.Mesh.Normals[i] == (math3d.Vec3{Y: -1}) && math.Abs(float64(p.Y)) < 1e-4 &&
				p.X >= 4 && p.X <= 5 && p.Z >= 4 && p.Z <= 5 {
				c := cm.Colors[i]
				if c.Y > 1e-4 || c.Z > 1e-4 {
					t.Fatalf("bottom-of-world red RGB washed out to %+v at %+v", c, p)
				}
				if c.X > 0.1 {
					sawUndersideRed = true
				}
			}
		}
		if !sawUndersideRed {
			t.Fatal("expected red-lit underside vertex at y=0")
		}

		// Also verify LOD 1 at bottom preserves below-bottom RGB light instead of zeroing it.
		cmLOD := w.MeshChunk(voxel.ChunkCoord{}, voxel.MeshOptions{LODLevel: 1, Lighting: true, SmoothLighting: true})
		assertValidCCWMesh(t, cmLOD)
		sawLODRed := false
		for i, p := range cmLOD.Mesh.Positions {
			if cmLOD.Mesh.Normals[i] == (math3d.Vec3{Y: -1}) && math.Abs(float64(p.Y)) < 1e-4 {
				c := cmLOD.Colors[i]
				if c.X > 0.05 && c.Y < 1e-4 && c.Z < 1e-4 {
					sawLODRed = true
				}
			}
		}
		if !sawLODRed {
			t.Fatal("expected LOD 1 at minChunkY to preserve below-bottom RGB light")
		}
	})

	t.Run("NaN Inf negative SkirtDepth guarded", func(t *testing.T) {
		reg := voxel.NewRegistry()
		stone := reg.MustRegister(voxel.BlockDef{Name: "stone"})
		w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 8, Registry: reg})
		if err != nil {
			t.Fatal(err)
		}
		w.FillBox(voxel.BlockCoord{X: 0, Y: 0, Z: 0}, voxel.BlockCoord{X: 7, Y: 3, Z: 7}, stone)

		wantDefault := w.MeshChunk(voxel.ChunkCoord{}, voxel.MeshOptions{LODLevel: 1})
		for _, badDepth := range []float32{
			float32(math.NaN()),
			float32(math.Inf(1)),
			float32(math.Inf(-1)),
			-2.5,
		} {
			cm := w.MeshChunk(voxel.ChunkCoord{}, voxel.MeshOptions{LODLevel: 1, SkirtDepth: badDepth})
			assertValidCCWMesh(t, cm)
			if cm.QuadCount != wantDefault.QuadCount {
				t.Fatalf("SkirtDepth=%v QuadCount=%d, want default %d", badDepth, cm.QuadCount, wantDefault.QuadCount)
			}
		}
	})

	t.Run("LOD sealed cave has no sky=15 leak across chunk edges and corners", func(t *testing.T) {
		reg := voxel.NewRegistry()
		stone := reg.MustRegister(voxel.BlockDef{Name: "stone"})
		w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 8, Registry: reg})
		if err != nil {
			t.Fatal(err)
		}
		// Build a 16x16x16 solid cube across 2x2x2 chunks (0..1, 0..1, 0..1) and hollow an
		// interior sealed cave from (2,2,2) to (13,13,13) spanning all 8 chunks' shared edges/corner.
		w.FillBox(voxel.BlockCoord{X: 0, Y: 0, Z: 0}, voxel.BlockCoord{X: 15, Y: 15, Z: 15}, stone)
		w.FillBox(voxel.BlockCoord{X: 2, Y: 2, Z: 2}, voxel.BlockCoord{X: 13, Y: 13, Z: 13}, voxel.Air)

		opts := voxel.MeshOptions{
			LODLevel:         1,
			Lighting:         true,
			SmoothLighting:   true,
			AmbientOcclusion: true,
			DisableSkirts:    true,
			WorldSpace:       true,
		}
		cm := w.MeshChunk(voxel.ChunkCoord{X: 0, Y: 0, Z: 0}, opts)
		assertValidCCWMesh(t, cm)
		for i, p := range cm.Mesh.Positions {
			// Any vertex strictly inside the cave interior [2..14]^3 (e.g. floor at y=2 facing +Y) must have SkyLight == 0.
			if p.X >= 2 && p.X <= 8 && p.Y >= 2 && p.Y <= 8 && p.Z >= 2 && p.Z <= 8 {
				if cm.Mesh.Normals[i] == (math3d.Vec3{Y: 1}) && cm.SkyLight[i] != 0 {
					t.Fatalf("LOD 1 sealed cave leaked SkyLight=%d at %+v", cm.SkyLight[i], p)
				}
			}
		}
	})

	t.Run("degenerate or bow-tie ShapeQuad rejected and tiny VoxelSize normal accurate", func(t *testing.T) {
		reg := voxel.NewRegistry()
		// Second triangle (0, 2, 3) degenerate (corner 3 == corner 0).
		if _, err := reg.Register(voxel.BlockDef{
			Name:  "degen_tri2",
			Shape: voxel.ShapeCustom,
			ShapeQuads: []voxel.ShapeQuad{{
				Corners: [4]math3d.Vec3{
					{X: 0, Y: 0, Z: 0},
					{X: 1, Y: 0, Z: 0},
					{X: 1, Y: 1, Z: 0},
					{X: 0, Y: 0, Z: 0},
				},
			}},
		}); !errors.Is(err, voxel.ErrInvalidBlock) {
			t.Fatalf("degenerate tri2 err = %v, want ErrInvalidBlock", err)
		}
		// Bow-tie / self-intersecting quad where second triangle has opposite winding.
		if _, err := reg.Register(voxel.BlockDef{
			Name:  "bowtie_quad",
			Shape: voxel.ShapeCustom,
			ShapeQuads: []voxel.ShapeQuad{{
				Corners: [4]math3d.Vec3{
					{X: 0, Y: 0, Z: 0},
					{X: 1, Y: 0, Z: 0},
					{X: 0, Y: 1, Z: 0},
					{X: 1, Y: 1, Z: 0},
				},
			}},
		}); !errors.Is(err, voxel.ErrInvalidBlock) {
			t.Fatalf("bow-tie quad err = %v, want ErrInvalidBlock", err)
		}

		// Tiny VoxelSize (1e-4) custom quad normal remains exact unit length.
		qBlock := reg.MustRegister(voxel.BlockDef{
			Name:  "banner",
			Shape: voxel.ShapeCustom,
			ShapeQuads: []voxel.ShapeQuad{{
				Corners: [4]math3d.Vec3{
					{X: 0, Y: 0, Z: 0.5},
					{X: 1, Y: 0, Z: 0.5},
					{X: 1, Y: 1, Z: 0.5},
					{X: 0, Y: 1, Z: 0.5},
				},
			}},
		})
		wTiny, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 4, VoxelSize: 1e-4, Registry: reg})
		if err != nil {
			t.Fatal(err)
		}
		wTiny.SetBlock(voxel.BlockCoord{X: 1, Y: 1, Z: 1}, qBlock)
		cm := wTiny.MeshChunk(voxel.ChunkCoord{}, voxel.MeshOptions{})
		if err := cm.Mesh.Validate(); err != nil {
			t.Fatalf("tiny VoxelSize custom quad Validate failed: %v", err)
		}
		for i, n := range cm.Mesh.Normals {
			if !math3d.ApproxEqual(n.Len(), 1.0, 1e-5) {
				t.Fatalf("tiny VoxelSize normal[%d]=%+v len=%v, want 1", i, n, n.Len())
			}
		}
	})

	t.Run("combined Emissive and EmissiveRGB consistency", func(t *testing.T) {
		reg := voxel.NewRegistry()
		lamp := reg.MustRegister(voxel.BlockDef{
			Name:        "dim_green_lamp",
			Transparent: true,
			Emissive:    15,
			EmissiveRGB: [3]uint8{0, 6, 0},
		})
		if got := reg.Emissive(lamp); got != 6 {
			t.Fatalf("reg.Emissive(lamp) = %d, want 6 (max RGB channel)", got)
		}
		w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 4, Registry: reg})
		if err != nil {
			t.Fatal(err)
		}
		pos := voxel.BlockCoord{X: 2, Y: 2, Z: 2}
		w.SetBlock(pos, lamp)
		if got := w.BlockLight(pos); got != 6 {
			t.Fatalf("World.BlockLight(lamp) = %d, want 6", got)
		}
	})

	t.Run("SetChunks boundary state-only change dirties external neighbor", func(t *testing.T) {
		reg := voxel.NewRegistry()
		slab := reg.MustRegister(voxel.BlockDef{Name: "slab", Shape: voxel.ShapeSlab})
		w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 8, Registry: reg})
		if err != nil {
			t.Fatal(err)
		}
		w.SetBlockWithState(voxel.BlockCoord{X: 7, Y: 1, Z: 2}, slab, voxel.MakeBlockState(voxel.FacingNorth, voxel.HalfBottom, 0))
		w.SetBlockWithState(voxel.BlockCoord{X: 8, Y: 1, Z: 2}, slab, voxel.MakeBlockState(voxel.FacingNorth, voxel.HalfBottom, 0))
		w.RemeshDirty(voxel.MeshOptions{})
		if w.DirtyCount() != 0 {
			t.Fatalf("DirtyCount = %d, want 0", w.DirtyCount())
		}

		// Replace chunk (0,0,0) via SetChunks keeping the exact same BlockID (slab) at (7,1,2)
		// but flipping its BlockState to HalfTop. Neighbor chunk (1,0,0) must be marked dirty!
		vol := 8 * 8 * 8
		blocks := make([]voxel.BlockID, vol)
		states := make([]voxel.BlockState, vol)
		idx := (1*8+2)*8 + 7
		blocks[idx] = slab
		states[idx] = voxel.MakeBlockState(voxel.FacingNorth, voxel.HalfTop, 0)
		if err := w.SetChunks(voxel.ChunkData{Coord: voxel.ChunkCoord{X: 0}, Blocks: blocks, States: states}); err != nil {
			t.Fatal(err)
		}
		if !w.IsDirty(voxel.ChunkCoord{X: 1}) {
			t.Fatalf("neighbor chunk (1,0,0) not marked dirty after boundary state-only SetChunks; dirty=%v", w.DirtyChunks())
		}
	})

	t.Run("emitFluid at ly==n-1 culls identically without AO or SmoothLighting", func(t *testing.T) {
		reg := voxel.NewRegistry()
		fluid := reg.MustRegister(voxel.BlockDef{Name: "water", Shape: voxel.ShapeFluid, Transparent: true, NonSolid: true})
		w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 8, Registry: reg})
		if err != nil {
			t.Fatal(err)
		}
		// Fluid at top boundary of chunk (0,0,0): (7, 7, 2) full height (level 0).
		// Adjacent fluid in chunk (1,0,0): (8, 7, 2) at level 4, WITH same fluid directly above
		// in chunk (1,1,0): (8, 8, 2), making (8,7,2)'s effective height 1.0 so (7,7,2)'s +X face culls!
		w.SetBlockWithState(voxel.BlockCoord{X: 7, Y: 7, Z: 2}, fluid, voxel.MakeBlockState(voxel.FacingNorth, voxel.HalfBottom, 0))
		w.SetBlockWithState(voxel.BlockCoord{X: 8, Y: 7, Z: 2}, fluid, voxel.MakeBlockState(voxel.FacingNorth, voxel.HalfBottom, 4))
		w.SetBlockWithState(voxel.BlockCoord{X: 8, Y: 8, Z: 2}, fluid, voxel.MakeBlockState(voxel.FacingNorth, voxel.HalfBottom, 0))

		cmPlain := w.MeshChunk(voxel.ChunkCoord{X: 0}, voxel.MeshOptions{})
		cmAO := w.MeshChunk(voxel.ChunkCoord{X: 0}, voxel.MeshOptions{AmbientOcclusion: true})
		assertValidCCWMesh(t, cmPlain)
		assertValidCCWMesh(t, cmAO)
		if cmPlain.QuadCount != cmAO.QuadCount || cmPlain.QuadCount != 5 {
			t.Fatalf("fluid culling at ly==n-1 mismatch: plain=%d ao=%d, want both 5", cmPlain.QuadCount, cmAO.QuadCount)
		}
	})

	t.Run("skyMinChanged does not falsely dirty unaffected RGB-lit chunks", func(t *testing.T) {
		reg := voxel.NewRegistry()
		stone := reg.MustRegister(voxel.BlockDef{Name: "stone"})
		redTorch := reg.MustRegister(voxel.BlockDef{Name: "red_torch", Transparent: true, NonSolid: true, EmissiveRGB: [3]uint8{14, 0, 0}})
		w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 8, Registry: reg})
		if err != nil {
			t.Fatal(err)
		}
		// Place an RGB-lit chunk at (5, 0, 5) with a red torch under open sky (sky=15 everywhere).
		w.SetBlock(voxel.BlockCoord{X: 5*8 + 4, Y: 2, Z: 5*8 + 4}, redTorch)
		w.RemeshDirty(voxel.MeshOptions{Lighting: true})
		if w.DirtyCount() != 0 {
			t.Fatalf("DirtyCount = %d, want 0", w.DirtyCount())
		}

		// Trigger skyMinChanged far away at (0, -1, 0): sky light in (5, 0, 5) is unchanged,
		// so (5, 0, 5) must NOT be falsely dirtied!
		w.SetBlock(voxel.BlockCoord{X: 0, Y: -4, Z: 0}, stone)
		if w.IsDirty(voxel.ChunkCoord{X: 5, Y: 0, Z: 5}) {
			t.Fatalf("unaffected RGB chunk (5,0,5) was falsely dirtied on skyMinChanged; dirty=%v", w.DirtyChunks())
		}
	})

	t.Run("YAML rejects empty emissiveRGB and short shape coordinate arrays", func(t *testing.T) {
		cases := []struct {
			name      string
			yaml      string
			wantField string
		}{
			{
				name:      "empty emissiveRGB",
				yaml:      "version: 1\nchunkSize: 4\npalette:\n  - id: 1\n    name: bad\n    emissiveRGB: []\n",
				wantField: "palette[0].emissiveRGB",
			},
			{
				name:      "short shapeBox min",
				yaml:      "version: 1\nchunkSize: 4\npalette:\n  - id: 1\n    name: bad\n    shape: custom\n    shapeBoxes:\n      - min: [0.1, 0.2]\n        max: [1, 1, 1]\n",
				wantField: "palette[0].shapeBoxes[0].min",
			},
			{
				name:      "short shapeBox max",
				yaml:      "version: 1\nchunkSize: 4\npalette:\n  - id: 1\n    name: bad\n    shape: custom\n    shapeBoxes:\n      - min: [0, 0, 0]\n        max: [1, 1]\n",
				wantField: "palette[0].shapeBoxes[0].max",
			},
			{
				name:      "short shapeQuad corners count",
				yaml:      "version: 1\nchunkSize: 4\npalette:\n  - id: 1\n    name: bad\n    shape: custom\n    shapeQuads:\n      - corners: [[0,0,0],[1,0,0],[1,1,0]]\n",
				wantField: "palette[0].shapeQuads[0].corners",
			},
			{
				name:      "short shapeQuad corner coords",
				yaml:      "version: 1\nchunkSize: 4\npalette:\n  - id: 1\n    name: bad\n    shape: custom\n    shapeQuads:\n      - corners: [[0,0],[1,0,0],[1,1,0],[0,1,0]]\n",
				wantField: "palette[0].shapeQuads[0].corners[0]",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := voxel.ParseWith([]byte(tc.yaml), "bad.voxel.yaml")
				le, ok := loaderr.As(err)
				if !ok || le.Field != tc.wantField {
					t.Fatalf("err = %v, want *loaderr.Error with Field=%q", err, tc.wantField)
				}
			})
		}
	})

	t.Run("palette edge cases zero chunk high IDs state reset and VoxelCollider", func(t *testing.T) {
		// 1. Zero-value Chunk safety.
		var z voxel.Chunk
		if !z.Empty() || z.Get(0, 0, 0) != voxel.Air || z.GetState(0, 0, 0) != 0 ||
			z.SkyLight(0, 0, 0) != 0 || z.BlockLight(0, 0, 0) != 0 ||
			z.BlockLightRGB(0, 0, 0) != ([3]uint8{}) || z.Blocks() != nil ||
			z.MemoryBytes() != 0 || z.PaletteLen() != 0 || z.BitsPerBlock() != 0 {
			t.Fatal("zero-value Chunk accessor mismatch")
		}
		z.Compact()

		// 2. Repeated same-ID SetBlock count stability + collapse to 0-bit.
		reg := voxel.NewRegistry()
		stone := reg.MustRegister(voxel.BlockDef{Name: "stone"})
		slab := reg.MustRegister(voxel.BlockDef{Name: "slab", Shape: voxel.ShapeSlab})
		flower := reg.MustRegister(voxel.BlockDef{Name: "flower", Shape: voxel.ShapeCross, Transparent: true, NonSolid: true})
		w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 16, Registry: reg})
		if err != nil {
			t.Fatal(err)
		}
		p := voxel.BlockCoord{X: 1, Y: 1, Z: 1}
		w.SetBlock(p, stone)
		for range 10 {
			if w.SetBlock(p, stone) {
				t.Fatal("redundant same-ID SetBlock returned true")
			}
		}
		w.SetBlock(p, voxel.Air)
		if ch := w.Chunk(voxel.ChunkCoord{}); ch.BitsPerBlock() != 0 || ch.PaletteLen() != 1 {
			t.Fatalf("after same-ID edits + clear: bits=%d palLen=%d, want (0, 1)", ch.BitsPerBlock(), ch.PaletteLen())
		}

		// 3. High BlockIDs (> 512 up to 65535) through 16-bit direct mode and Compact().
		wHigh, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 16})
		if err != nil {
			t.Fatal(err)
		}
		for i := range 270 {
			id := voxel.BlockID(65535 - i)
			wHigh.SetBlock(voxel.BlockCoord{X: i & 15, Y: i >> 8, Z: (i >> 4) & 15}, id)
		}
		chHigh := wHigh.Chunk(voxel.ChunkCoord{})
		if chHigh.BitsPerBlock() != 16 {
			t.Fatalf("high IDs BitsPerBlock = %d, want 16", chHigh.BitsPerBlock())
		}
		if chHigh.Get(0, 0, 0) != 65535 || chHigh.Get(1, 0, 0) != 65534 {
			t.Fatalf("high IDs mismatch: (0,0,0)=%d (1,0,0)=%d", chHigh.Get(0, 0, 0), chHigh.Get(1, 0, 0))
		}
		for i := 2; i < 270; i++ {
			wHigh.SetBlock(voxel.BlockCoord{X: i & 15, Y: i >> 8, Z: (i >> 4) & 15}, voxel.Air)
		}
		chHigh.Compact()
		if chHigh.BitsPerBlock() != 2 || chHigh.PaletteLen() != 3 {
			t.Fatalf("compacted high IDs: bits=%d palLen=%d, want (2, 3)", chHigh.BitsPerBlock(), chHigh.PaletteLen())
		}
		if chHigh.Get(0, 0, 0) != 65535 || chHigh.Get(1, 0, 0) != 65534 || chHigh.Get(2, 0, 0) != voxel.Air {
			t.Fatal("compacted high IDs values corrupted")
		}

		// 4. SetBlock changing block ID clears BlockState; SetBlock to Air clears BlockState.
		w.SetBlockWithState(p, slab, voxel.MakeBlockState(voxel.FacingSouth, voxel.HalfTop, 0))
		if w.GetState(p) == 0 {
			t.Fatal("expected non-zero state on slab")
		}
		w.SetBlock(p, stone)
		if w.GetState(p) != 0 {
			t.Fatalf("SetBlock changing ID did not clear state: got %v", w.GetState(p))
		}
		w.SetBlockWithState(p, slab, voxel.MakeBlockState(voxel.FacingEast, voxel.HalfTop, 0))
		w.SetBlock(p, voxel.Air)
		if w.GetState(p) != 0 {
			t.Fatalf("SetBlock to Air did not clear state: got %v", w.GetState(p))
		}

		// 5. VoxelCollider with palette storage + solid non-cube slab + non-solid foliage.
		wCol, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 64, Registry: reg})
		if err != nil {
			t.Fatal(err)
		}
		wCol.SetBlockWithState(voxel.BlockCoord{X: 5, Y: 1, Z: 5}, slab, voxel.MakeBlockState(voxel.FacingNorth, voxel.HalfBottom, 0))
		wCol.SetBlock(voxel.BlockCoord{X: 3, Y: 1, Z: 5}, flower)
		vc := wCol.Collider()
		if !wCol.IsSolid(voxel.BlockCoord{X: 5, Y: 1, Z: 5}) || wCol.IsSolid(voxel.BlockCoord{X: 3, Y: 1, Z: 5}) {
			t.Fatal("IsSolid mismatch for solid slab vs non-solid flower")
		}
		rh, ok := vc.Raycast(physics3d.Ray{
			Origin:  physics3d.Vec3{X: 0.5, Y: 1.5, Z: 5.5},
			Dir:     physics3d.Vec3{X: 1},
			MaxDist: 20,
		})
		if !ok || math.Abs(float64(rh.Point.X-5.0)) > 1e-4 {
			t.Fatalf("VoxelCollider raycast through flower to slab failed: ok=%v hit=%+v", ok, rh)
		}
		probeFlower := physics3d.BoxShape(physics3d.Box{
			Center:      physics3d.Vec3{X: 3.5, Y: 1.5, Z: 5.5},
			HalfExtents: physics3d.Vec3{X: 0.3, Y: 0.3, Z: 0.3},
		})
		if c := vc.TestShape(probeFlower); c.Hit {
			t.Fatalf("VoxelCollider hit non-solid flower: %+v", c)
		}
	})
}

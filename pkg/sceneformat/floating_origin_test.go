package sceneformat_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func nearF32(a, b, tol float32) bool {
	return math.Abs(float64(a-b)) <= float64(tol)
}

func makePartitioned3DResult(t *testing.T) *sceneformat.PartitionResult {
	t.Helper()
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "OpenWorld3D",
		Partition: &sceneformat.Partition{
			CellSize:     64,
			LoadRadius:   1,
			UnloadRadius: 2,
			Plane:        sceneformat.PartitionPlaneXZ,
		},
		Layers: []sceneformat.LayerDoc{{
			Name:  "world",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				{
					ID:           "always_landmark",
					AlwaysLoaded: true,
					X:            100_005,
					Y:            12,
					PosZ:         -100_008,
					Children: []sceneformat.ObjectDoc{{
						ID:   "always_child",
						X:    2,
						Y:    3,
						PosZ: -4,
					}},
				},
				// Cell around (100_000, -100_000)
				{
					ID:   "cellA_root",
					X:    100_010,
					Y:    4,
					PosZ: -99_990,
					Children: []sceneformat.ObjectDoc{{
						ID:   "cellA_child",
						X:    1.5,
						Y:    2.5,
						PosZ: -3.5,
					}},
				},
				{
					ID:   "cellA_second",
					X:    100_020,
					Y:    1,
					PosZ: -99_985,
				},
				// Distant cell around (100_500, -100_000) (7+ cells away along X)
				{
					ID:   "cellB_root",
					X:    100_510,
					Y:    7,
					PosZ: -99_992,
					Children: []sceneformat.ObjectDoc{{
						ID:   "cellB_child",
						X:    -2,
						Y:    1,
						PosZ: 5,
					}},
				},
			},
		}},
	}
	res, err := sceneformat.PartitionScene(doc, sceneformat.PartitionOptions{Source: "open_world_3d.scene.yaml"})
	if err != nil {
		t.Fatalf("PartitionScene: %v", err)
	}
	return res
}

func TestStreamerFloatingOriginCommitShiftReloadAndPersistence(t *testing.T) {
	res := makePartitioned3DResult(t)
	fo := world3d.NewFloatingOrigin(512)

	st, err := sceneformat.NewStreamer(sceneformat.StreamerConfig{
		Result:         res,
		FloatingOrigin: fo,
	})
	if err != nil {
		t.Fatalf("NewStreamer: %v", err)
	}
	t.Cleanup(st.Close)

	if st.FloatingOrigin() != fo {
		t.Fatalf("FloatingOrigin() mismatch")
	}

	// 1. Stream cell A while origin is (0, 0, 0).
	st.Update([]sceneformat.StreamingSource{{X: 100_010, Z: -99_990, Wait: true}})
	cellA := st.Scene().Objects["cellA_root"]
	if cellA == nil || cellA.Doc == nil {
		t.Fatalf("expected cellA_root to be loaded")
	}
	if cellA.Doc.X != 100_010 || cellA.Doc.Y != 4 || cellA.Doc.PosZ != -99_990 {
		t.Fatalf("cellA_root pre-rebase = (%v, %v, %v), want (100010, 4, -99990)", cellA.Doc.X, cellA.Doc.Y, cellA.Doc.PosZ)
	}

	// 2. Rebase FloatingOrigin by (100_000, 0, -100_000) and call ShiftOrigin explicitly.
	rebased, shift := fo.Update(math3d.Vec3{X: 100_000, Y: 0, Z: -100_000})
	if !rebased {
		t.Fatalf("expected FloatingOrigin.Update to trigger rebase")
	}
	st.ShiftOrigin(shift)

	// Already-committed cell A and always-loaded roots must shift once; children keep local offsets.
	if !nearF32(cellA.Doc.X, 10, 1e-3) || !nearF32(cellA.Doc.Y, 4, 1e-3) || !nearF32(cellA.Doc.PosZ, 10, 1e-3) {
		t.Fatalf("cellA_root after ShiftOrigin = (%v, %v, %v), want (10, 4, 10)", cellA.Doc.X, cellA.Doc.Y, cellA.Doc.PosZ)
	}
	cellAChild := st.Scene().Objects["cellA_child"]
	if cellAChild.Doc.X != 1.5 || cellAChild.Doc.Y != 2.5 || cellAChild.Doc.PosZ != -3.5 {
		t.Fatalf("cellA_child local offset was unexpectedly shifted: (%v, %v, %v)", cellAChild.Doc.X, cellAChild.Doc.Y, cellAChild.Doc.PosZ)
	}
	always := st.Scene().Objects["always_landmark"]
	if !nearF32(always.Doc.X, 5, 1e-3) || !nearF32(always.Doc.Y, 12, 1e-3) || !nearF32(always.Doc.PosZ, -8, 1e-3) {
		t.Fatalf("always_landmark after ShiftOrigin = (%v, %v, %v), want (5, 12, -8)", always.Doc.X, always.Doc.Y, always.Doc.PosZ)
	}

	// Calling Update at the same origin must NOT double-shift cell A!
	st.Update([]sceneformat.StreamingSource{{X: 100_010, Z: -99_990, Wait: true}})
	if !nearF32(cellA.Doc.X, 10, 1e-3) || !nearF32(cellA.Doc.PosZ, 10, 1e-3) {
		t.Fatalf("cellA_root double-shifted on Update: (%v, %v, %v)", cellA.Doc.X, cellA.Doc.Y, cellA.Doc.PosZ)
	}

	// 3. Stream cell B while origin is (100_000, 0, -100_000); cell A stays loaded too via two sources.
	st.Update([]sceneformat.StreamingSource{
		{X: 100_010, Z: -99_990},
		{X: 100_510, Z: -99_992, Wait: true},
	})
	cellB := st.Scene().Objects["cellB_root"]
	if cellB == nil || cellB.Doc == nil {
		t.Fatalf("expected cellB_root to commit")
	}
	if !nearF32(cellB.Doc.X, 510, 1e-3) || !nearF32(cellB.Doc.Y, 7, 1e-3) || !nearF32(cellB.Doc.PosZ, 8, 1e-3) {
		t.Fatalf("newly committed cellB_root = (%v, %v, %v), want (510, 7, 8)", cellB.Doc.X, cellB.Doc.Y, cellB.Doc.PosZ)
	}
	cellBChild := st.Scene().Objects["cellB_child"]
	if cellBChild.Doc.X != -2 || cellBChild.Doc.Y != 1 || cellBChild.Doc.PosZ != 5 {
		t.Fatalf("cellB_child local offset was unexpectedly shifted: (%v, %v, %v)", cellBChild.Doc.X, cellBChild.Doc.Y, cellBChild.Doc.PosZ)
	}

	// 4. Unload cell B, move player back, and reload cell B without moving any object:
	// must reload at EXACT same rebased coordinates (no spurious persistence override or double-shift).
	st.Update([]sceneformat.StreamingSource{{X: 100_010, Z: -99_990}})
	if st.Scene().Objects["cellB_root"] != nil {
		t.Fatalf("expected cellB_root to unload")
	}
	if _, hasOverride := st.ObjectState("cellB_root"); hasOverride {
		t.Fatalf("unmoved rebased object recorded spurious persistence override on unload")
	}

	st.Update([]sceneformat.StreamingSource{{X: 100_510, Z: -99_992, Wait: true}})
	cellB = st.Scene().Objects["cellB_root"]
	if cellB == nil {
		t.Fatalf("expected cellB_root to reload")
	}
	if !nearF32(cellB.Doc.X, 510, 1e-3) || !nearF32(cellB.Doc.Y, 7, 1e-3) || !nearF32(cellB.Doc.PosZ, 8, 1e-3) {
		t.Fatalf("reloaded cellB_root = (%v, %v, %v), want (510, 7, 8)", cellB.Doc.X, cellB.Doc.Y, cellB.Doc.PosZ)
	}

	// 5. Move cellB_root in rebased space by (+3, +1, -2), unload it, rebase AGAIN
	// via FloatingOrigin (auto-synced on Update without calling ShiftOrigin), and reload it.
	cellB.Doc.X += 3
	cellB.Doc.Y += 1
	cellB.Doc.PosZ -= 2
	cellB.Sync()

	// Unload cellB_root by moving source back to cell A.
	st.Update([]sceneformat.StreamingSource{{X: 100_010, Z: -99_990}})

	// Second cumulative rebase: advance origin by (+500, 0, +100) -> (100_500, 0, -99_900).
	fo.Origin = fo.Origin.Add(world3d.WorldPos64{X: 500, Y: 0, Z: 100})
	// Update auto-syncs already-committed always_landmark and cellA_root, and reloads cellB_root!
	st.Update([]sceneformat.StreamingSource{{X: 100_510, Z: -99_992, Wait: true}})

	// always_landmark was at world (100_005, 12, -100_008) -> local (-495, 12, -108).
	if !nearF32(always.Doc.X, -495, 1e-3) || !nearF32(always.Doc.Y, 12, 1e-3) || !nearF32(always.Doc.PosZ, -108, 1e-3) {
		t.Fatalf("always_landmark after 2nd rebase = (%v, %v, %v), want (-495, 12, -108)", always.Doc.X, always.Doc.Y, always.Doc.PosZ)
	}
	// cellB_root moved in world space to (100_513, 8, -99_994) -> local (13, 8, -94).
	cellB = st.Scene().Objects["cellB_root"]
	if cellB == nil {
		t.Fatalf("expected cellB_root to reload after 2nd rebase")
	}
	if !nearF32(cellB.Doc.X, 13, 1e-3) || !nearF32(cellB.Doc.Y, 8, 1e-3) || !nearF32(cellB.Doc.PosZ, -94, 1e-3) {
		t.Fatalf("reloaded moved cellB_root = (%v, %v, %v), want (13, 8, -94)", cellB.Doc.X, cellB.Doc.Y, cellB.Doc.PosZ)
	}
}

func TestStreamerFloatingOriginMidStagingAndInitialOriginAnd2D(t *testing.T) {
	// 1. Mid-staging rebase: cell with 2 root objects staged across 2 frames while origin shifts mid-way.
	res := makePartitioned3DResult(t)
	fo := world3d.NewFloatingOrigin(512)
	fo.Origin = world3d.WorldPos64{X: 100_000, Y: 0, Z: -100_000}

	st, err := sceneformat.NewStreamer(sceneformat.StreamerConfig{
		Result:               res,
		FloatingOrigin:       fo,
		MaxInstancesPerFrame: 1,
	})
	if err != nil {
		t.Fatalf("NewStreamer: %v", err)
	}
	t.Cleanup(st.Close)

	// Initial non-zero FloatingOrigin must have rebased always_landmark on construction.
	always := st.Scene().Objects["always_landmark"]
	if !nearF32(always.Doc.X, 5, 1e-3) || !nearF32(always.Doc.PosZ, -8, 1e-3) {
		t.Fatalf("always_landmark initial rebase = (%v, %v, %v), want (5, 12, -8)", always.Doc.X, always.Doc.Y, always.Doc.PosZ)
	}

	// Frame 1: starts staging cellA (stages 1 of 2 root subtrees).
	st.Update([]sceneformat.StreamingSource{{X: 100_010, Z: -99_990, Wait: true}})
	if !st.Waiting() {
		t.Fatalf("expected cellA to still be staging after 1-instance budget frame")
	}

	// Rebase mid-staging by (+10, 0, +20) -> origin (100_010, 0, -99_980).
	fo.Origin = world3d.WorldPos64{X: 100_010, Y: 0, Z: -99_980}
	st.ShiftOrigin(math3d.Vec3{X: -10, Y: 0, Z: -20})

	// Frame 2: finishes staging and commits cellA atomically against the NEW origin.
	st.Update([]sceneformat.StreamingSource{{X: 100_010, Z: -99_990, Wait: true}})
	if st.Waiting() {
		t.Fatalf("expected cellA to finish committing on frame 2")
	}
	r1 := st.Scene().Objects["cellA_root"]
	r2 := st.Scene().Objects["cellA_second"]
	if r1 == nil || r2 == nil {
		t.Fatalf("expected both cellA roots to be committed")
	}
	// cellA_root world (100_010, 4, -99_990) - (100_010, 0, -99_980) = (0, 4, -10).
	if !nearF32(r1.Doc.X, 0, 1e-3) || !nearF32(r1.Doc.Y, 4, 1e-3) || !nearF32(r1.Doc.PosZ, -10, 1e-3) {
		t.Fatalf("mid-staging cellA_root = (%v, %v, %v), want (0, 4, -10)", r1.Doc.X, r1.Doc.Y, r1.Doc.PosZ)
	}
	// cellA_second world (100_020, 1, -99_985) - (100_010, 0, -99_980) = (10, 1, -5).
	if !nearF32(r2.Doc.X, 10, 1e-3) || !nearF32(r2.Doc.Y, 1, 1e-3) || !nearF32(r2.Doc.PosZ, -5, 1e-3) {
		t.Fatalf("mid-staging cellA_second = (%v, %v, %v), want (10, 1, -5)", r2.Doc.X, r2.Doc.Y, r2.Doc.PosZ)
	}

	// 2. 2D partitioned scene with ECS World Transform2D sync across SetFloatingOrigin & ShiftOrigin.
	doc2D := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "World2D",
		Partition: &sceneformat.Partition{
			CellSize:     64,
			LoadRadius:   1,
			UnloadRadius: 2,
			Plane:        sceneformat.PartitionPlaneXY,
		},
		Layers: []sceneformat.LayerDoc{{
			Name:  "main",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{{
				ID: "prop_2d",
				X:  10_005,
				Y:  20_008,
			}},
		}},
	}
	res2D, err := sceneformat.PartitionScene(doc2D, sceneformat.PartitionOptions{})
	if err != nil {
		t.Fatalf("PartitionScene 2D: %v", err)
	}
	ecsWorld := entities.NewWorld()
	st2D, err := sceneformat.NewStreamer(sceneformat.StreamerConfig{
		Result: res2D,
		World:  ecsWorld,
	})
	if err != nil {
		t.Fatalf("NewStreamer 2D: %v", err)
	}
	t.Cleanup(st2D.Close)

	st2D.Update([]sceneformat.StreamingSource{{X: 10_005, Y: 20_008, Wait: true}})
	fo2D := world3d.NewFloatingOrigin(512)
	fo2D.Origin = world3d.WorldPos64{X: 10_000, Y: 20_000, Z: 0}
	st2D.SetFloatingOrigin(fo2D)

	prop := st2D.Scene().Objects["prop_2d"]
	if prop == nil || !nearF32(prop.Doc.X, 5, 1e-3) || !nearF32(prop.Doc.Y, 8, 1e-3) {
		t.Fatalf("2D prop after SetFloatingOrigin = %+v, want (5, 8)", prop)
	}
	foundECS := 0
	entities.Each1(ecsWorld, func(_ entities.Entity, tr *entities.Transform2D) bool {
		foundECS++
		if !nearF32(tr.X, 5, 1e-3) || !nearF32(tr.Y, 8, 1e-3) {
			t.Fatalf("ECS Transform2D after SetFloatingOrigin = %+v, want (5, 8)", *tr)
		}
		return true
	})
	if foundECS != 1 {
		t.Fatalf("expected 1 ECS Transform2D entity for prop_2d, got %d", foundECS)
	}
}

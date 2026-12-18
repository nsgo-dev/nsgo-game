package sceneformat_test

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func makeStreamTestAtlas(names ...string) *sprite.Atlas {
	frames := make(map[string]sprite.Frame, len(names))
	for _, n := range names {
		frames[n] = sprite.Frame{
			Name:   n,
			Width:  16,
			Height: 16,
		}
	}
	return &sprite.Atlas{
		Image:  core.ImageSource{URI: "test.png"},
		Frames: frames,
	}
}

func TestPartitionAndDataLayersSchemaValidationAndRoundTrip(t *testing.T) {
	yamlSrc := `# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v4.json
version: 4
name: Overworld
partition:
  cellSize: 100
  loadRadius: 1
  unloadRadius: 2
  maxObjectsPerCell: 32
  grids:
    - name: far
      cellSize: 400
      loadRadius: 2
      unloadRadius: 3
      maxObjectsPerCell: 8
dataLayers:
  - name: quest_root
    state: active
  - name: night_props
    state: unloaded
    parent: quest_root
  - name: editor_notes
    state: active
    editorOnly: true
layers:
  - name: world
    objects:
      - id: player_spawn
        x: 50
        y: 50
        alwaysLoaded: true
      - id: lantern_1
        x: 20
        y: 20
        dataLayers:
          - night_props
      - id: tower_1
        x: 300
        y: 100
        grid: far
      - id: dev_marker
        x: 10
        y: 10
        dataLayers:
          - editor_notes
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Parse valid partitioned scene: %v", err)
	}
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	doc2, err := sceneformat.Parse(enc1)
	if err != nil {
		t.Fatalf("Parse round-trip: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("canonical round-trip mismatch:\n--- enc1 ---\n%s\n--- enc2 ---\n%s", enc1, enc2)
	}

	// Verify Clone preserves deep copies cleanly.
	cloned := doc.Clone()
	cloned.Partition.Grids[0].Name = "mutated"
	cloned.DataLayers[0].State = sceneformat.DataLayerUnloaded
	cloned.Layers[0].Objects[1].DataLayers[0] = "mutated"
	if doc.Partition.Grids[0].Name != "far" {
		t.Fatal("Clone shared Partition.Grids slice")
	}
	if doc.DataLayers[0].State != sceneformat.DataLayerActive {
		t.Fatal("Clone shared DataLayers slice")
	}
	if doc.Layers[0].Objects[1].DataLayers[0] != "night_props" {
		t.Fatal("Clone shared ObjectDoc.DataLayers slice")
	}

	// Verify Merge combines independent partition/dataLayer edits cleanly.
	base := doc.Clone()
	ours := doc.Clone()
	theirs := doc.Clone()
	ours.DataLayers = append(ours.DataLayers, sceneformat.DataLayerDoc{Name: "dlc_a", State: sceneformat.DataLayerUnloaded})
	theirs.DataLayers = append(theirs.DataLayers, sceneformat.DataLayerDoc{Name: "dlc_b", State: sceneformat.DataLayerLoaded})
	merged, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if merged.HasConflicts() {
		t.Fatalf("unexpected merge conflicts: %+v", merged.Conflicts)
	}
	if len(merged.Doc.DataLayers) != 5 {
		t.Fatalf("merged DataLayers = %d, want 5", len(merged.Doc.DataLayers))
	}

	// Invalid cases refused strictly.
	badCases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "unknown field in partition",
			yaml: "version: 4\npartition:\n  cellSize: 100\n  loadRadius: 1\n  unloadRadius: 2\n  bogus: true\n",
			want: "bogus",
		},
		{
			name: "zero loadRadius",
			yaml: "version: 4\npartition:\n  cellSize: 100\n  loadRadius: 0\n  unloadRadius: 2\n",
			want: "loadRadius",
		},
		{
			name: "unloadRadius smaller than loadRadius",
			yaml: "version: 4\npartition:\n  cellSize: 100\n  loadRadius: 3\n  unloadRadius: 2\n",
			want: "unloadRadius",
		},
		{
			name: "reserved default grid name",
			yaml: "version: 4\npartition:\n  cellSize: 100\n  loadRadius: 1\n  unloadRadius: 2\n  grids:\n    - name: default\n      cellSize: 400\n      loadRadius: 1\n      unloadRadius: 2\n",
			want: "reserved",
		},
		{
			name: "unknown grid on object",
			yaml: "version: 4\npartition:\n  cellSize: 100\n  loadRadius: 1\n  unloadRadius: 2\nlayers:\n  - name: w\n    objects:\n      - id: a\n        grid: nonexistent\n",
			want: "unknown partition grid",
		},
		{
			name: "alwaysLoaded and grid combined",
			yaml: "version: 4\npartition:\n  cellSize: 100\n  loadRadius: 1\n  unloadRadius: 2\n  grids:\n    - name: far\n      cellSize: 400\n      loadRadius: 1\n      unloadRadius: 2\nlayers:\n  - name: w\n    objects:\n      - id: a\n        alwaysLoaded: true\n        grid: far\n",
			want: "alwaysLoaded",
		},
		{
			name: "undeclared data layer on object",
			yaml: "version: 4\ndataLayers:\n  - name: night\nlayers:\n  - name: w\n    objects:\n      - id: a\n        dataLayers: [missing]\n",
			want: "undeclared data layer",
		},
		{
			name: "cyclic data layer parents",
			yaml: "version: 4\ndataLayers:\n  - name: a\n    parent: b\n  - name: b\n    parent: a\n",
			want: "cyclic",
		},
		{
			name: "unknown data layer parent",
			yaml: "version: 4\ndataLayers:\n  - name: a\n    parent: ghost\n",
			want: "unknown parent",
		},
		{
			name: "invalid data layer state",
			yaml: "version: 4\ndataLayers:\n  - name: a\n    state: paused\n",
			want: "invalid state",
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("Parse succeeded, want error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func TestPartitionSceneDeterministicPromotionChildrenAndEditorOnly(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Name:    "World",
		Partition: &sceneformat.Partition{
			CellSize:     100,
			LoadRadius:   1,
			UnloadRadius: 2,
			Grids: []sceneformat.PartitionGrid{
				{Name: "far", CellSize: 400, LoadRadius: 1, UnloadRadius: 2},
			},
		},
		DataLayers: []sceneformat.DataLayerDoc{
			{Name: "night", State: sceneformat.DataLayerUnloaded},
			{Name: "editor_helpers", State: sceneformat.DataLayerActive, EditorOnly: true},
			{Name: "editor_sub", State: sceneformat.DataLayerActive, Parent: "editor_helpers"},
		},
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{ID: "hud_root", X: 0, Y: 0, AlwaysLoaded: true},
					{
						// Parent at (50, 50) in cell (0,0), child offset +120 would cross into (1,0)
						// if split, and subtree bounds width=120 > 100? Let's keep child within 40 units
						// so parent+child stay in cell (0,0) and test child-with-parent explicitly!
						ID: "house_parent", X: 95, Y: 50,
						Children: []sceneformat.ObjectDoc{
							{ID: "house_roof", X: 20, Y: 0}, // world X=115 (in cell 1,0 if standalone), bounds [95, 115] center=105 -> wait: center 105 is cell (1,0), BOTH parent & child go to same cell!
						},
					},
					{
						// Long bridge: 260 units wide > default cellSize (100), fits in "far" (400).
						ID: "long_bridge", X: 150, Y: 50,
						Components: map[string]any{
							"collider2d": map[string]any{"shape": "box", "width": 260.0, "height": 20.0},
						},
					},
					{
						// Mega mountain: 600 units wide > every grid (400) -> promotes to alwaysLoaded!
						ID: "mega_mountain", X: 200, Y: 200,
						Properties: map[string]any{"width": 600.0, "height": 100.0},
					},
					{
						// Small prop with offset collider: origin at (95,50), collider offsetX=+30 -> bounds center (125,50) -> cell (1,0)!
						ID: "offset_crate", X: 95, Y: 50,
						Components: map[string]any{
							"collider2d": map[string]any{"shape": "box", "width": 20.0, "height": 20.0, "offsetX": 30.0},
						},
					},
					{ID: "editor_box", X: 50, Y: 50, DataLayers: []string{"editor_helpers"}},
					{ID: "editor_child_box", X: 50, Y: 50, DataLayers: []string{"editor_sub"}},
				},
			},
		},
	}

	res1, err := sceneformat.PartitionScene(doc, sceneformat.PartitionOptions{Source: "scenes/world.scene.yaml"})
	if err != nil {
		t.Fatalf("PartitionScene 1: %v", err)
	}
	res2, err := sceneformat.PartitionScene(doc, sceneformat.PartitionOptions{Source: "scenes/world.scene.yaml"})
	if err != nil {
		t.Fatalf("PartitionScene 2: %v", err)
	}

	// Verify deterministic disk output byte-for-byte.
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	files1, err := sceneformat.WritePartition(res1, dir1)
	if err != nil {
		t.Fatalf("WritePartition 1: %v", err)
	}
	files2, err := sceneformat.WritePartition(res2, dir2)
	if err != nil {
		t.Fatalf("WritePartition 2: %v", err)
	}
	if !slices.Equal(files1, files2) {
		t.Fatalf("written file list differs: %v vs %v", files1, files2)
	}
	for _, rel := range files1 {
		b1, err := os.ReadFile(filepath.Join(dir1, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		b2, err := os.ReadFile(filepath.Join(dir2, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(b1, b2) {
			t.Fatalf("non-deterministic output for %s", rel)
		}
	}

	// Rewriting an earlier output replaces its cells; a cells directory WritePartition did not write is never deleted.
	if _, err := sceneformat.WritePartition(res1, dir1); err != nil {
		t.Fatalf("WritePartition over its own output: %v", err)
	}
	authored := t.TempDir()
	keep := filepath.Join(authored, "cells", "mine.yaml")
	if err := os.MkdirAll(filepath.Dir(keep), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keep, []byte("authored\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := sceneformat.WritePartition(res1, authored); err == nil || !strings.Contains(err.Error(), "not written by WritePartition") {
		t.Fatalf("WritePartition into a directory with an authored cells directory: err = %v, want a refusal", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("authored cells file was removed: %v", err)
	}

	// Verify editorOnly objects and layers are stripped completely.
	if _, ok := res1.Assignments["editor_box"]; ok {
		t.Fatal("editor_box was not stripped")
	}
	if _, ok := res1.Assignments["editor_child_box"]; ok {
		t.Fatal("editor_child_box (child of editorOnly layer) was not stripped")
	}
	for _, dl := range res1.Manifest.DataLayers {
		if dl.EditorOnly || dl.Name == "editor_helpers" || dl.Name == "editor_sub" {
			t.Fatalf("editorOnly data layer %q leaked into manifest", dl.Name)
		}
	}

	// Verify long_bridge promoted to "far" grid.
	bridgeAssign := res1.Assignments["long_bridge"]
	if bridgeAssign.AlwaysLoaded || bridgeAssign.Grid != "far" || !bridgeAssign.Promoted {
		t.Fatalf("long_bridge assignment = %+v, want promoted to grid 'far'", bridgeAssign)
	}

	// Verify mega_mountain promoted to alwaysLoaded.
	mtnAssign := res1.Assignments["mega_mountain"]
	if !mtnAssign.AlwaysLoaded || !mtnAssign.Promoted {
		t.Fatalf("mega_mountain assignment = %+v, want promoted to alwaysLoaded", mtnAssign)
	}

	// Verify parent and child share the exact same cell.
	pAssign := res1.Assignments["house_parent"]
	cAssign := res1.Assignments["house_roof"]
	if pAssign != cAssign {
		t.Fatalf("child separated from parent: parent=%+v child=%+v", pAssign, cAssign)
	}

	// Verify bounds-based assignment (offset_crate center is x=125 -> cell (1,0), NOT origin x=95 cell (0,0)).
	crateAssign := res1.Assignments["offset_crate"]
	if crateAssign.Coord != (sceneformat.CellCoord{X: 1, Y: 0}) {
		t.Fatalf("offset_crate coord = %+v, want (1, 0)", crateAssign.Coord)
	}
}

func TestStreamerOrderHysteresisBudgetsWaitAndAtomicCell(t *testing.T) {
	// Build a world with cells along X=0,1,2,3,4,5. Cell (0,0) has 6 objects to test
	// multi-frame staging and atomic appearance under MaxInstancesPerFrame=2.
	var objs []sceneformat.ObjectDoc
	for i := range 6 {
		objs = append(objs, sceneformat.ObjectDoc{
			ID:     "c0_" + string(rune('a'+i)),
			X:      float32(20 + i*5),
			Y:      50,
			Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "tile"},
		})
	}
	for cx := 1; cx <= 5; cx++ {
		objs = append(objs, sceneformat.ObjectDoc{
			ID:     "cell_" + string(rune('0'+cx)),
			X:      float32(cx*100 + 50),
			Y:      50,
			Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "tile"},
		})
	}
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Partition: &sceneformat.Partition{
			CellSize:     100,
			LoadRadius:   1,
			UnloadRadius: 2,
		},
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: objs}},
	}
	res, err := sceneformat.PartitionScene(doc, sceneformat.PartitionOptions{Source: "scenes/strip.scene.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := sceneformat.WritePartition(res, dir); err != nil {
		t.Fatal(err)
	}

	var loadedCells []sceneformat.CellKey
	var unloadedCells []sceneformat.CellKey
	atlas := makeStreamTestAtlas("tile")

	st, err := sceneformat.NewStreamer(sceneformat.StreamerConfig{
		FS:                   os.DirFS(dir),
		Resolver:             sceneformat.AtlasMap{"main": atlas},
		Workers:              0, // deterministic synchronous reads
		MaxReadsPerFrame:     1, // 1 cell read per Update
		MaxInstancesPerFrame: 2, // 2 objects staged per Update (cell (0,0) has 6 objects -> 3 frames)
		OnCellLoaded: func(key sceneformat.CellKey, _ []string) {
			loadedCells = append(loadedCells, key)
		},
		OnCellUnloaded: func(key sceneformat.CellKey, _ []string) {
			unloadedCells = append(unloadedCells, key)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Player (priority 10, Wait: true) at cell (0,0), secondary source (priority 1) at cell (5,0).
	sources := []sceneformat.StreamingSource{
		{X: 550, Y: 50, Priority: 1},
		{X: 50, Y: 50, Priority: 10, Wait: true},
	}

	// Frame 1: reads cell (0,0) first (highest priority, own cell), stages 2/6 objects.
	// Cell (0,0) MUST NOT appear partially, and Waiting() MUST be true!
	st.Update(sources)
	if !st.Waiting() {
		t.Fatal("frame 1: expected Waiting() == true while Wait source cell (0,0) is staging")
	}
	if wait := st.PendingWaitCells(); len(wait) != 1 || wait[0].Coord != (sceneformat.CellCoord{X: 0, Y: 0}) {
		t.Fatalf("frame 1 PendingWaitCells = %v, want [(0,0)]", wait)
	}
	if len(st.Scene().Objects) != 0 {
		t.Fatalf("frame 1: large cell appeared partially (%d objects), want 0 until atomic commit", len(st.Scene().Objects))
	}

	// Frame 2: reads cell (1,0), stages 4/6 of cell (0,0). Still 0 objects of cell (0,0) committed!
	st.Update(sources)
	if !st.Waiting() {
		t.Fatal("frame 2: expected Waiting() == true while cell (0,0) is at 4/6 objects")
	}
	if st.Scene().Object("c0_a") != nil {
		t.Fatal("frame 2: c0_a appeared before cell (0,0) finished staging")
	}

	// Frame 3: stages 6/6 of cell (0,0) -> commits ALL 6 objects atomically! Waiting() clears!
	st.Update(sources)
	if st.Waiting() {
		t.Fatalf("frame 3: expected Waiting() == false after cell (0,0) committed, pending=%v", st.PendingWaitCells())
	}
	for i := range 6 {
		id := "c0_" + string(rune('a'+i))
		if st.Scene().Object(id) == nil {
			t.Fatalf("frame 3: expected %q committed atomically", id)
		}
	}
	if len(loadedCells) == 0 || loadedCells[0].Coord != (sceneformat.CellCoord{X: 0, Y: 0}) {
		t.Fatalf("first loaded cell = %v, want (0,0)", loadedCells)
	}

	// Pump until all needed cells around both sources load: (0,0), (1,0), (5,0), (4,0).
	for range 10 {
		st.Update(sources)
	}
	wantLoaded := []sceneformat.CellKey{
		{Coord: sceneformat.CellCoord{X: 0, Y: 0}},
		{Coord: sceneformat.CellCoord{X: 1, Y: 0}},
		{Coord: sceneformat.CellCoord{X: 4, Y: 0}},
		{Coord: sceneformat.CellCoord{X: 5, Y: 0}},
	}
	if got := st.LoadedCells(); !slices.Equal(got, wantLoaded) {
		t.Fatalf("loaded cells = %v, want %v", got, wantLoaded)
	}
	// Verify priority ordering: player cells (0,0),(1,0) loaded ahead of lower-priority (5,0),(4,0).
	idx0 := slices.IndexFunc(loadedCells, func(k sceneformat.CellKey) bool { return k.Coord.X == 0 })
	idx1 := slices.IndexFunc(loadedCells, func(k sceneformat.CellKey) bool { return k.Coord.X == 1 })
	idx5 := slices.IndexFunc(loadedCells, func(k sceneformat.CellKey) bool { return k.Coord.X == 5 })
	if !(idx0 < idx1 && idx1 < idx5) {
		t.Fatalf("load order did not respect priority/distance: %v", loadedCells)
	}

	// Hysteresis boundary check: drop source 2, wobble player back and forth across x=100 boundary
	// between cell (0,0) and (1,0). Cell (0,0) and (1,0) must NEVER thrash!
	// First settle with only player at x=99 (cell 0,0) so (4,0)/(5,0) unload.
	st.Update([]sceneformat.StreamingSource{{X: 99, Y: 50, Priority: 10, Wait: true}})
	unloadedBefore := len(unloadedCells)
	loadedBefore := len(loadedCells)
	for range 6 {
		st.Update([]sceneformat.StreamingSource{{X: 101, Y: 50, Priority: 10, Wait: true}})
		st.Update([]sceneformat.StreamingSource{{X: 99, Y: 50, Priority: 10, Wait: true}})
	}
	// (2,0) loads once when entering (1,0) and stays retained within UnloadRadius=2 when back at (0,0);
	// zero unloads must occur while oscillating across the boundary!
	if len(unloadedCells) != unloadedBefore {
		t.Fatalf("boundary wobble caused thrash unloads: %v", unloadedCells[unloadedBefore:])
	}
	if len(loadedCells) > loadedBefore+1 {
		t.Fatalf("boundary wobble caused repeated loads: %v", loadedCells[loadedBefore:])
	}
}

func TestStreamerAsyncWorkersRaceSafety(t *testing.T) {
	var objs []sceneformat.ObjectDoc
	for cx := 0; cx < 4; cx++ {
		for cy := 0; cy < 2; cy++ {
			objs = append(objs, sceneformat.ObjectDoc{
				ID: "obj_" + string(rune('0'+cx)) + "_" + string(rune('0'+cy)),
				X:  float32(cx*100 + 50),
				Y:  float32(cy*100 + 50),
			})
		}
	}
	doc := &sceneformat.SceneDoc{
		Version:   4,
		Partition: &sceneformat.Partition{CellSize: 100, LoadRadius: 1, UnloadRadius: 2},
		Layers:    []sceneformat.LayerDoc{{Name: "world", Objects: objs}},
	}
	res, err := sceneformat.PartitionScene(doc, sceneformat.PartitionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := sceneformat.WritePartition(res, dir); err != nil {
		t.Fatal(err)
	}

	st, err := sceneformat.NewStreamer(sceneformat.StreamerConfig{
		FS:                   os.DirFS(dir),
		Workers:              2,
		MaxReadsPerFrame:     2,
		MaxInstancesPerFrame: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st.Update([]sceneformat.StreamingSource{{X: 50, Y: 50, Wait: true}})
		if !st.Waiting() && len(st.LoadedCells()) == 4 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(st.LoadedCells()) != 4 {
		t.Fatalf("async loaded cells = %v, want 4 cells", st.LoadedCells())
	}
	// Teleport far away and verify clean async unload.
	st.Update([]sceneformat.StreamingSource{{X: 350, Y: 50, Wait: true}})
	if st.Scene().Object("obj_0_0") != nil {
		t.Fatal("obj_0_0 still loaded after moving > UnloadRadius away")
	}
}

func TestDataLayersTogglingParentHierarchyLoadedVsActiveAndPersistence(t *testing.T) {
	atlas := makeStreamTestAtlas("lamp", "chest")
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Partition: &sceneformat.Partition{
			CellSize:     100,
			LoadRadius:   1,
			UnloadRadius: 2,
		},
		DataLayers: []sceneformat.DataLayerDoc{
			{Name: "quest", State: sceneformat.DataLayerUnloaded},
			{Name: "night", State: sceneformat.DataLayerActive, Parent: "quest"},
		},
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID:     "chest_1",
						X:      50,
						Y:      50,
						Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "chest"},
						Components: map[string]any{
							"chest": map[string]any{"opened": false},
						},
					},
					{
						ID:         "night_lamp",
						X:          60,
						Y:          50,
						Sprite:     &sceneformat.SpriteRef{Atlas: "main", Frame: "lamp"},
						DataLayers: []string{"night"},
					},
				},
			},
		},
	}
	res, err := sceneformat.PartitionScene(doc, sceneformat.PartitionOptions{Source: "scenes/town.scene.yaml"})
	if err != nil {
		t.Fatal(err)
	}

	world := entities.NewWorld()
	st, err := sceneformat.NewStreamer(sceneformat.StreamerConfig{
		Result:   res,
		Resolver: sceneformat.AtlasMap{"main": atlas},
		World:    world,
		Workers:  0,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	player := []sceneformat.StreamingSource{{X: 50, Y: 50, Wait: true}}
	st.Update(player)

	// quest is unloaded -> night's effective state is min(active, unloaded) = unloaded!
	if st.Scene().Object("chest_1") == nil {
		t.Fatal("chest_1 should be loaded")
	}
	if st.Scene().Object("night_lamp") != nil {
		t.Fatal("night_lamp should NOT be loaded while parent layer 'quest' is unloaded")
	}

	// Set parent 'quest' to loaded -> night's effective state becomes loaded (instanced, NOT drawn/active).
	if err := st.Scene().SetDataLayer("quest", sceneformat.DataLayerLoaded); err != nil {
		t.Fatal(err)
	}
	lamp := st.Scene().Object("night_lamp")
	if lamp == nil {
		t.Fatal("night_lamp should be instanced when effective state is 'loaded'")
	}
	if lamp.Active() {
		t.Fatal("night_lamp.Active() should be false when effective state is 'loaded'")
	}
	// Verify inactive sprite is excluded from draw batches while active chest_1 IS in draw batches.
	layer := st.Scene().Layer("world")
	drawnSprites := 0
	for _, b := range layer.Batches {
		drawnSprites += len(b.Sprites)
	}
	if drawnSprites != 1 {
		t.Fatalf("drawn sprites in 'loaded' state = %d, want 1 (chest_1 only)", drawnSprites)
	}

	// Set parent 'quest' to active -> night_lamp becomes active and drawn!
	if err := st.Scene().SetDataLayer("quest", sceneformat.DataLayerActive); err != nil {
		t.Fatal(err)
	}
	if !st.Scene().Object("night_lamp").Active() {
		t.Fatal("night_lamp.Active() should be true when effective state is 'active'")
	}
	drawnSprites = 0
	for _, b := range layer.Batches {
		drawnSprites += len(b.Sprites)
	}
	if drawnSprites != 2 {
		t.Fatalf("drawn sprites in 'active' state = %d, want 2", drawnSprites)
	}

	// Open chest_1 and move it, then walk away to unload cell (0,0), then walk back!
	st.SetComponentField("chest_1", "chest", "opened", true)
	st.Scene().Object("chest_1").Doc.X = 72
	st.SetSwitch("chest_1", "looted", true)

	// Walk far away -> cell (0,0) unloads.
	st.Update([]sceneformat.StreamingSource{{X: 1000, Y: 50}})
	if st.Scene().Object("chest_1") != nil {
		t.Fatal("chest_1 should have unloaded")
	}

	// Walk back -> cell (0,0) reloads with opened=true and X=72 intact!
	st.Update(player)
	reloaded := st.Scene().Object("chest_1")
	if reloaded == nil {
		t.Fatal("chest_1 did not reload")
	}
	if reloaded.Doc.X != 72 {
		t.Fatalf("reloaded chest_1.X = %v, want 72", reloaded.Doc.X)
	}
	chestComp, _ := reloaded.Doc.Components["chest"].(map[string]any)
	if opened, _ := chestComp["opened"].(bool); !opened {
		t.Fatalf("reloaded chest_1 opened = %v, want true", chestComp["opened"])
	}
	if !st.Switch("chest_1", "looted") {
		t.Fatal("reloaded chest_1 lost self switch 'looted'")
	}

	// Save snapshot to YAML and JSON, restore into a brand new Streamer!
	snap := st.Snapshot()
	yamlBytes, err := sceneformat.EncodeStreamStateYAML(snap)
	if err != nil {
		t.Fatal(err)
	}
	parsedSnap, err := sceneformat.ParseStreamStateYAML(yamlBytes)
	if err != nil {
		t.Fatal(err)
	}
	jsonBytes, err := sceneformat.EncodeStreamStateJSON(snap)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sceneformat.ParseStreamStateJSON(jsonBytes); err != nil {
		t.Fatal(err)
	}

	st2, err := sceneformat.NewStreamer(sceneformat.StreamerConfig{
		Result:   res,
		Resolver: sceneformat.AtlasMap{"main": atlas},
		Workers:  0,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()

	if err := st2.Restore(parsedSnap); err != nil {
		t.Fatal(err)
	}
	st2.Update(player)
	if st2.Scene().Object("night_lamp") == nil || !st2.Scene().Object("night_lamp").Active() {
		t.Fatal("restored Streamer did not preserve data layer 'quest: active'")
	}
	restoredChest := st2.Scene().Object("chest_1")
	if restoredChest == nil || restoredChest.Doc.X != 72 {
		t.Fatalf("restored chest_1 = %v, want X=72", restoredChest)
	}
	rc, _ := restoredChest.Doc.Components["chest"].(map[string]any)
	if opened, _ := rc["opened"].(bool); !opened {
		t.Fatalf("restored chest_1 opened = %v, want true", rc["opened"])
	}
}

func TestStreamerCrossCellConnectionsWarnWhenUnloadedAndBindWhenLoaded(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	var mu sync.Mutex
	var fired []string
	if err := reg.Register(sceneformat.ComponentType{
		Name:   "switch",
		Events: []sceneformat.Event{{Name: "pulled"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(sceneformat.ComponentType{
		Name: "gate",
		Handlers: []sceneformat.Handler{{
			Name: "open",
			Func: func(c sceneformat.Call) {
				mu.Lock()
				fired = append(fired, c.Source.ID+"->"+c.Target.ID)
				mu.Unlock()
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	doc := &sceneformat.SceneDoc{
		Version:   4,
		Partition: &sceneformat.Partition{CellSize: 100, LoadRadius: 1, UnloadRadius: 2},
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{ID: "global_bell", X: 0, Y: 0, AlwaysLoaded: true, Components: map[string]any{"gate": map[string]any{}}},
					{ID: "lever_0", X: 50, Y: 50, Components: map[string]any{"switch": map[string]any{}}},
					{ID: "far_gate", X: 550, Y: 50, Components: map[string]any{"gate": map[string]any{}}},
				},
			},
		},
		Connections: []sceneformat.ConnectionDoc{
			{From: "lever_0", Event: "pulled", To: "global_bell", Handler: "open"},
			{From: "lever_0", Event: "pulled", To: "far_gate", Handler: "open"},
		},
	}
	res, err := sceneformat.PartitionScene(doc, sceneformat.PartitionOptions{})
	if err != nil {
		t.Fatal(err)
	}

	var warnings []string
	st, err := sceneformat.NewStreamer(sceneformat.StreamerConfig{
		Result:     res,
		Components: reg,
		Workers:    0,
		OnWarning: func(msg string) {
			warnings = append(warnings, msg)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Load only cell (0,0): lever_0 and alwaysLoaded global_bell are live; far_gate is unloaded.
	st.Update([]sceneformat.StreamingSource{{X: 50, Y: 50}})
	if err := st.Signals().Emit("lever_0", "pulled", nil); err != nil {
		t.Fatalf("Emit with unloaded cross-cell target failed: %v", err)
	}
	if !slices.Equal(fired, []string{"lever_0->global_bell"}) {
		t.Fatalf("fired = %v, want [lever_0->global_bell]", fired)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "far_gate") {
		t.Fatalf("warnings = %v, want 1 warning mentioning far_gate", warnings)
	}

	// Now add a second source at cell (5,0) so far_gate loads too!
	st.Update([]sceneformat.StreamingSource{{X: 50, Y: 50}, {X: 550, Y: 50}})
	fired = nil
	warnings = nil
	if err := st.Signals().Emit("lever_0", "pulled", nil); err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings once target loaded: %v", warnings)
	}
	if len(fired) != 2 {
		t.Fatalf("fired = %v, want both global_bell and far_gate", fired)
	}
}

func TestPartitionKeepsBuiltinGameTargetConnectionsWithTheirSource(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	if err := reg.Register(sceneformat.ComponentType{
		Name:   "switch",
		Events: []sceneformat.Event{{Name: "pulled"}},
	}); err != nil {
		t.Fatal(err)
	}
	doc := &sceneformat.SceneDoc{
		Version:   4,
		Partition: &sceneformat.Partition{CellSize: 100, LoadRadius: 1, UnloadRadius: 2},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "hud", AlwaysLoaded: true, Components: map[string]any{"switch": map[string]any{}}},
				{ID: "lever", X: 550, Y: 50, Components: map[string]any{"switch": map[string]any{}}},
			},
		}},
		Connections: []sceneformat.ConnectionDoc{
			{From: "hud", Event: "pulled", To: sceneformat.GameTargetID, Handler: "sound.play", Args: map[string]any{"path": "hud.wav"}},
			{From: "lever", Event: "pulled", To: sceneformat.GameTargetID, Handler: "sound.play", Args: map[string]any{"path": "lever.wav"}},
		},
	}
	res, err := sceneformat.PartitionScene(doc, sceneformat.PartitionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Manifest.ExternalConnections) != 0 {
		t.Fatalf("external connections = %v, want none", res.Manifest.ExternalConnections)
	}
	if got := res.AlwaysLoaded.Connections; len(got) != 1 || got[0].From != "hud" {
		t.Fatalf("always-loaded connections = %v, want the hud one", got)
	}
	report, err := sceneformat.CheckPartition(doc, sceneformat.PartitionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.CrossCellConnections) != 0 {
		t.Fatalf("cross-cell connections = %v, want none", report.CrossCellConnections)
	}

	var played []string
	st, err := sceneformat.NewStreamer(sceneformat.StreamerConfig{Result: res, Components: reg})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.Signals().SetGameActions(sceneformat.GameActions{PlaySound: func(path string) error {
		played = append(played, path)
		return nil
	}})
	st.Update([]sceneformat.StreamingSource{{X: 550, Y: 50}})
	if err := st.Signals().Emit("lever", "pulled", nil); err != nil {
		t.Fatal(err)
	}
	if err := st.Signals().Emit("hud", "pulled", nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(played, []string{"lever.wav", "hud.wav"}) {
		t.Fatalf("played = %v, want [lever.wav hud.wav]", played)
	}
}

func TestStreamerFailedCellDoesNotKeepWaitingAndRetriesAfterReload(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:   4,
		Partition: &sceneformat.Partition{CellSize: 100, LoadRadius: 1, UnloadRadius: 1},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "broken", X: 50, Y: 50, Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "missing"}},
			},
		}},
	}
	res, err := sceneformat.PartitionScene(doc, sceneformat.PartitionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var failures []sceneformat.CellKey
	st, err := sceneformat.NewStreamer(sceneformat.StreamerConfig{
		Result:   res,
		Resolver: sceneformat.AtlasMap{"main": makeStreamTestAtlas("tile")},
		OnError: func(key sceneformat.CellKey, err error) {
			failures = append(failures, key)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	here := []sceneformat.StreamingSource{{X: 50, Y: 50, Wait: true}}
	st.Update(here)
	if len(failures) != 1 {
		t.Fatalf("failures = %v, want one for cell (0,0)", failures)
	}
	if st.Waiting() {
		t.Fatalf("Waiting() = true on a cell that failed to instance; pending %v", st.PendingWaitCells())
	}
	st.Update(here)
	if len(failures) != 1 || st.Waiting() {
		t.Fatalf("failures = %v, waiting = %v; a failed cell must not retry while it stays loaded", failures, st.Waiting())
	}

	// Moving away unloads the cell; coming back reads and instances it again.
	st.Update([]sceneformat.StreamingSource{{X: 5050, Y: 50}})
	st.Update(here)
	if len(failures) != 2 {
		t.Fatalf("failures = %v, want a second attempt after the cell reloads", failures)
	}
}

func TestStreamer3DXZPlane(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Partition: &sceneformat.Partition{
			CellSize:     50,
			LoadRadius:   1,
			UnloadRadius: 2,
			Plane:        sceneformat.PartitionPlaneXZ,
		},
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world3d",
				Objects: []sceneformat.ObjectDoc{
					{ID: "pillar_north", X: 25, Y: 10, PosZ: 125}, // XZ cell (0, 2)
					{ID: "pillar_origin", X: 25, Y: 10, PosZ: 25}, // XZ cell (0, 0)
				},
			},
		},
	}
	res, err := sceneformat.PartitionScene(doc, sceneformat.PartitionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	st, err := sceneformat.NewStreamer(sceneformat.StreamerConfig{Result: res, Workers: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	st.Update([]sceneformat.StreamingSource{{X: 25, Z: 25, Wait: true}})
	if st.Scene().Object("pillar_origin") == nil {
		t.Fatal("pillar_origin should be loaded at XZ (25, 25)")
	}
	if st.Scene().Object("pillar_north") != nil {
		t.Fatal("pillar_north at Z=125 (cell 0,2) should not be loaded at loadRadius 1 from (0,0)")
	}
}

func TestPartitionSecurityPathTraversalAndExplicitGridRoundTrip(t *testing.T) {
	// Path-traversal grid names must be refused by both Parse and Partition.Validate.
	for _, badName := range []string{"../escape", "a/b", `a\b`, "..", ".", "bad name", "col:on"} {
		p := sceneformat.Partition{
			CellSize:     100,
			LoadRadius:   1,
			UnloadRadius: 2,
			Grids: []sceneformat.PartitionGrid{
				{Name: badName, CellSize: 400, LoadRadius: 1, UnloadRadius: 2},
			},
		}
		if err := p.Validate(); err == nil {
			t.Errorf("Partition.Validate accepted bad grid name %q", badName)
		}
		doc := &sceneformat.SceneDoc{Version: 4, Partition: &p}
		if err := sceneformat.Validate(doc); err == nil {
			t.Errorf("Validate accepted bad grid name %q", badName)
		}
	}

	// Path-traversal in PartitionManifest.AlwaysLoaded or Cells[].File must be refused.
	badAlways := "version: 1\nsceneVersion: 4\npartition:\n  cellSize: 100\n  loadRadius: 1\n  unloadRadius: 2\nalwaysLoaded: ../pwn.scene.yaml\n"
	if _, err := sceneformat.ParsePartitionManifest([]byte(badAlways)); err == nil {
		t.Fatal("ParsePartitionManifest accepted path-traversal alwaysLoaded")
	}
	badCell := "version: 1\nsceneVersion: 4\npartition:\n  cellSize: 100\n  loadRadius: 1\n  unloadRadius: 2\ncells:\n  - x: 0\n    y: 0\n    file: ../pwn.scene.yaml\n    objectCount: 1\n"
	if _, err := sceneformat.ParsePartitionManifest([]byte(badCell)); err == nil {
		t.Fatal("ParsePartitionManifest accepted path-traversal cell file")
	}

	// Explicit object `grid: far` + a finer extra grid `detail` must partition,
	// write cleanly to disk, and stream back from os.DirFS without validation error.
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Name:    "MultiGrid",
		Partition: &sceneformat.Partition{
			CellSize:     100,
			LoadRadius:   1,
			UnloadRadius: 2,
			Grids: []sceneformat.PartitionGrid{
				{Name: "detail", CellSize: 50, LoadRadius: 1, UnloadRadius: 2},
				{Name: "far", CellSize: 400, LoadRadius: 1, UnloadRadius: 2},
			},
		},
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{ID: "default_prop", X: 25, Y: 25},              // no Grid -> primary "" (100), NOT "detail" (50)
					{ID: "pinned_tower", X: 25, Y: 25, Grid: "far"}, // explicit Grid -> "far", fragment must encode/parse cleanly
					{ID: "tiny_detail", X: 25, Y: 25, Grid: "detail"},
				},
			},
		},
	}
	res, err := sceneformat.PartitionScene(doc, sceneformat.PartitionOptions{Source: "scenes/multi.scene.yaml"})
	if err != nil {
		t.Fatalf("PartitionScene: %v", err)
	}
	if a := res.Assignments["default_prop"]; a.Grid != "" {
		t.Fatalf("default_prop assigned to grid %q, want primary grid \"\"", a.Grid)
	}
	if a := res.Assignments["pinned_tower"]; a.Grid != "far" {
		t.Fatalf("pinned_tower assigned to grid %q, want \"far\"", a.Grid)
	}
	if a := res.Assignments["tiny_detail"]; a.Grid != "detail" {
		t.Fatalf("tiny_detail assigned to grid %q, want \"detail\"", a.Grid)
	}

	dir := t.TempDir()
	if _, err := sceneformat.WritePartition(res, dir); err != nil {
		t.Fatalf("WritePartition with explicit grid: far failed: %v", err)
	}
	st, err := sceneformat.NewStreamer(sceneformat.StreamerConfig{
		FS:      os.DirFS(dir),
		Workers: 0,
	})
	if err != nil {
		t.Fatalf("NewStreamer from disk: %v", err)
	}
	defer st.Close()
	st.Update([]sceneformat.StreamingSource{{X: 25, Y: 25}})
	for _, id := range []string{"default_prop", "pinned_tower", "tiny_detail"} {
		if st.Scene().Object(id) == nil {
			t.Fatalf("expected %q loaded from partitioned FS", id)
		}
	}
}

func TestPartition3DRotatedBoundsPromotion(t *testing.T) {
	// A 260x20 bridge rotated 90 degrees around Y has XZ footprint 20x260 (> cellSize 100),
	// so it must promote to the "far" grid.
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Partition: &sceneformat.Partition{
			CellSize:     100,
			LoadRadius:   1,
			UnloadRadius: 2,
			Plane:        sceneformat.PartitionPlaneXZ,
			Grids: []sceneformat.PartitionGrid{
				{Name: "far", CellSize: 400, LoadRadius: 1, UnloadRadius: 2},
			},
		},
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world3d",
				Objects: []sceneformat.ObjectDoc{
					{
						ID:   "rotated_bridge",
						X:    50,
						PosZ: 50,
						RotY: float32(math.Pi / 2),
						CSG:  &sceneformat.CSGDoc{Shape: "box", Size: [3]float32{260, 10, 20}},
					},
				},
			},
		},
	}
	res, err := sceneformat.PartitionScene(doc, sceneformat.PartitionOptions{})
	if err != nil {
		t.Fatalf("PartitionScene: %v", err)
	}
	if a := res.Assignments["rotated_bridge"]; a.Grid != "far" || !a.Promoted {
		t.Fatalf("rotated_bridge assignment = %+v, want promoted to far", a)
	}
}

func TestDataLayerChildToggleConnectionDedupAndMidStaging(t *testing.T) {
	// 1. Standalone BuiltScene: parent starts unloaded, child has its own data layer.
	standaloneDoc := &sceneformat.SceneDoc{
		Version: 4,
		DataLayers: []sceneformat.DataLayerDoc{
			{Name: "quest", State: sceneformat.DataLayerUnloaded},
			{Name: "night", State: sceneformat.DataLayerUnloaded},
		},
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID:         "camp",
						X:          10,
						Y:          10,
						DataLayers: []string{"quest"},
						Children: []sceneformat.ObjectDoc{
							{ID: "camp_fire", X: 5, Y: 5, DataLayers: []string{"night"}},
						},
					},
				},
			},
		},
	}
	built, err := sceneformat.Build(standaloneDoc, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := built.SetDataLayer("quest", sceneformat.DataLayerActive); err != nil {
		t.Fatal(err)
	}
	if built.Object("camp") == nil || built.Object("camp_fire") != nil {
		t.Fatalf("after quest=active: camp=%v camp_fire=%v", built.Object("camp"), built.Object("camp_fire"))
	}
	if err := built.SetDataLayer("night", sceneformat.DataLayerActive); err != nil {
		t.Fatal(err)
	}
	if built.Object("camp_fire") == nil || !built.Object("camp_fire").Active() {
		t.Fatal("child camp_fire failed to spawn when night turned active under newly-loaded parent")
	}
	if err := built.SetDataLayer("night", sceneformat.DataLayerUnloaded); err != nil {
		t.Fatal(err)
	}
	if built.Object("camp_fire") != nil {
		t.Fatal("child camp_fire failed to unload when night turned unloaded")
	}

	// 2. Streamer: nested child data layer inside committed cell + no duplicate intra-cell
	//    connections + alwaysLoaded child not falsely marked destroyed + mid-staging toggle.
	reg := sceneformat.NewComponentRegistry()
	fires := 0
	if err := reg.Register(sceneformat.ComponentType{
		Name:   "btn",
		Events: []sceneformat.Event{{Name: "pressed"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(sceneformat.ComponentType{
		Name: "door",
		Handlers: []sceneformat.Handler{{
			Name: "open",
			Func: func(sceneformat.Call) {
				fires++
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(sceneformat.ComponentType{
		Name: "lamp",
		Fields: []sceneformat.Field{
			{Name: "lit", Kind: sceneformat.FieldBool},
		},
	}); err != nil {
		t.Fatal(err)
	}

	streamDoc := &sceneformat.SceneDoc{
		Version: 4,
		Partition: &sceneformat.Partition{
			CellSize:     100,
			LoadRadius:   1,
			UnloadRadius: 2,
		},
		DataLayers: []sceneformat.DataLayerDoc{
			{Name: "night", State: sceneformat.DataLayerUnloaded},
			{Name: "banner_layer", State: sceneformat.DataLayerUnloaded},
		},
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID:           "always_banner",
						X:            0,
						Y:            0,
						AlwaysLoaded: true,
						DataLayers:   []string{"banner_layer"},
						Children: []sceneformat.ObjectDoc{
							{ID: "always_banner_glow", X: 2, Y: 2},
						},
					},
					{
						ID:         "btn_a",
						X:          20,
						Y:          20,
						Components: map[string]any{"btn": map[string]any{}},
					},
					{
						ID:         "door_a",
						X:          30,
						Y:          20,
						Components: map[string]any{"door": map[string]any{}},
					},
					{
						ID: "house",
						X:  40,
						Y:  20,
						Children: []sceneformat.ObjectDoc{
							{
								ID:         "house_lamp",
								X:          5,
								Y:          5,
								DataLayers: []string{"night"},
								Components: map[string]any{"lamp": map[string]any{"lit": false}},
							},
						},
					},
					// Second cell with 2 objects to test mid-staging data-layer toggle.
					{ID: "far_rock", X: 250, Y: 20},
					{ID: "far_lantern", X: 260, Y: 20, DataLayers: []string{"night"}},
				},
			},
		},
		Connections: []sceneformat.ConnectionDoc{
			{From: "btn_a", Event: "pressed", To: "door_a", Handler: "open"},
		},
	}
	res, err := sceneformat.PartitionScene(streamDoc, sceneformat.PartitionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	st, err := sceneformat.NewStreamer(sceneformat.StreamerConfig{
		Result:               res,
		Components:           reg,
		Workers:              0,
		MaxInstancesPerFrame: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Snapshot while always_banner's layer is unloaded must NOT mark always_banner_glow destroyed.
	snap := st.Snapshot()
	if snap.Objects["always_banner_glow"].Destroyed {
		t.Fatal("always_banner_glow was falsely marked destroyed while parent layer was unloaded")
	}

	// Step until cell (0,0) commits.
	for range 10 {
		st.Update([]sceneformat.StreamingSource{{X: 25, Y: 25}})
		if st.Scene().Object("house") != nil {
			break
		}
	}
	if st.Scene().Object("house_lamp") != nil {
		t.Fatal("house_lamp should start unloaded")
	}

	// Toggle night -> active: child house_lamp spawns under live house!
	if err := st.SetDataLayer("night", sceneformat.DataLayerActive); err != nil {
		t.Fatal(err)
	}
	if st.Scene().Object("house_lamp") == nil || !st.Scene().Object("house_lamp").Active() {
		t.Fatal("child house_lamp did not spawn when night became active")
	}

	// Intra-cell connection btn_a -> door_a must fire ONCE (not duplicated by toggling night!).
	fires = 0
	if err := st.Signals().Emit("btn_a", "pressed", nil); err != nil {
		t.Fatal(err)
	}
	if fires != 1 {
		t.Fatalf("btn_a -> door_a fired %d times after data layer toggle, want 1", fires)
	}

	// Modify house_lamp, then revert back to original value -> override clears cleanly.
	st.SetComponentField("house_lamp", "lamp", "lit", true)
	st.CaptureState()
	if got, ok := st.ObjectState("house_lamp"); !ok || got.Components["lamp"]["lit"] != true {
		t.Fatalf("expected lit=true persisted, got %+v (ok=%v)", got, ok)
	}
	st.SetComponentField("house_lamp", "lamp", "lit", false)
	st.CaptureState()
	if got, _ := st.ObjectState("house_lamp"); len(got.Components) != 0 {
		t.Fatalf("reverting lit back to false should clear override, got %+v", got.Components)
	}

	// Toggle night -> unloaded: child house_lamp unloads cleanly while house stays live.
	if err := st.SetDataLayer("night", sceneformat.DataLayerUnloaded); err != nil {
		t.Fatal(err)
	}
	if st.Scene().Object("house") == nil {
		t.Fatal("house should remain live")
	}
	if st.Scene().Object("house_lamp") != nil {
		t.Fatal("house_lamp should unload when night becomes unloaded")
	}

	// Mid-staging toggle: start staging cell (2,0) with night=active (2 objects, budget=1),
	// then toggle night=unloaded before frame 2 commits!
	if err := st.SetDataLayer("night", sceneformat.DataLayerActive); err != nil {
		t.Fatal(err)
	}
	st.Update([]sceneformat.StreamingSource{{X: 25, Y: 25}, {X: 250, Y: 25}})
	if len(st.StagingCells()) == 0 {
		t.Fatal("expected cell (2,0) to be mid-staging with MaxInstancesPerFrame=1")
	}
	if err := st.SetDataLayer("night", sceneformat.DataLayerUnloaded); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		st.Update([]sceneformat.StreamingSource{{X: 25, Y: 25}, {X: 250, Y: 25}})
		if st.Scene().Object("far_rock") != nil {
			break
		}
	}
	if st.Scene().Object("far_rock") == nil {
		t.Fatal("far_rock should have committed")
	}
	if st.Scene().Object("far_lantern") != nil {
		t.Fatal("far_lantern should NOT commit after night turned unloaded mid-staging")
	}

	// ParseStreamStateJSON rejects trailing tokens.
	if _, err := sceneformat.ParseStreamStateJSON([]byte(`{"version":1}{"extra":true}`)); err == nil {
		t.Fatal("ParseStreamStateJSON accepted trailing JSON token")
	}

	// Restore with unknown data layer fails atomically without wiping existing state.
	st.SetSwitch("btn_a", "pulled", true)
	err = st.Restore(sceneformat.StreamStateSnapshot{
		Version:    sceneformat.StreamStateVersion,
		DataLayers: map[string]sceneformat.DataLayerState{"no_such_layer": sceneformat.DataLayerActive},
	})
	if err == nil {
		t.Fatal("Restore accepted unknown data layer")
	}
	if !st.Switch("btn_a", "pulled") {
		t.Fatal("failed Restore wiped existing persisted switch state")
	}
}

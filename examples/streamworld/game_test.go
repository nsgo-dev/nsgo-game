package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestStreamWorldStaysUnderBudgetAndPersistsState(t *testing.T) {
	ws, err := NewWorldScene(0)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Streamer.Close()

	// The full authored scene is much larger than our active memory budget.
	if ws.TotalAuthored <= ActiveObjectBudget*2 {
		t.Fatalf("authored objects = %d, want > %d", ws.TotalAuthored, ActiveObjectBudget*2)
	}
	// Editor-only object must never appear in the partitioned build.
	if ws.Streamer.Scene().Object("editor_grid_note") != nil {
		t.Fatal("editor_grid_note should have been stripped during partitioning")
	}
	// Long bridge (>200 units wide) must have promoted to the coarse "far" grid.
	if assign := ws.PartitionRes.Assignments["west_bridge"]; assign.Grid != "far" || !assign.Promoted {
		t.Fatalf("west_bridge assignment = %+v, want promoted to 'far'", assign)
	}

	// Open the starting chest at (100, 100).
	openedID := ws.OpenNearestChest()
	if openedID != "chest_0_0" {
		t.Fatalf("OpenNearestChest() = %q, want chest_0_0", openedID)
	}

	// Toggle night_props data layer: unloaded -> loaded -> active.
	if err := ws.CycleNightLayer(); err != nil {
		t.Fatal(err)
	}
	lantern := ws.Streamer.Scene().Object("lantern_0_0")
	if lantern == nil || lantern.Active() {
		t.Fatalf("night_props=loaded: lantern_0_0 = %v (active=%v), want instanced & inactive", lantern, lantern != nil && lantern.Active())
	}
	if err := ws.CycleNightLayer(); err != nil {
		t.Fatal(err)
	}
	if !ws.Streamer.Scene().Object("lantern_0_0").Active() {
		t.Fatal("night_props=active: expected lantern_0_0 active")
	}

	// Walk diagonally across the entire 8x8 world and verify peak live objects
	// stays well below ActiveObjectBudget while cells load and unload cleanly.
	ws.MoveX, ws.MoveY = 1, 1
	dt := time.Second / StepHz
	for range 360 {
		ws.Step(dt)
	}
	if ws.PeakLiveObjects > ActiveObjectBudget {
		t.Fatalf("peak live objects = %d, exceeds budget %d (authored=%d)", ws.PeakLiveObjects, ActiveObjectBudget, ws.TotalAuthored)
	}
	if ws.Streamer.Scene().Object("chest_0_0") != nil {
		t.Fatal("chest_0_0 should have unloaded after walking across the world")
	}

	// Return to origin and verify opened chest state survived cell unload & reload!
	ws.MoveX, ws.MoveY = 0, 0
	ws.PlayerX, ws.PlayerY = 100, 100
	for range 12 {
		ws.Step(dt)
		if !ws.Streamer.Waiting() && ws.Streamer.Scene().Object("chest_0_0") != nil {
			break
		}
	}
	reloaded := ws.Streamer.Scene().Object("chest_0_0")
	if reloaded == nil {
		t.Fatal("chest_0_0 did not reload upon returning to origin")
	}
	comp, _ := reloaded.Doc.Components["chest"].(map[string]any)
	if opened, _ := comp["opened"].(bool); !opened {
		t.Fatalf("reloaded chest_0_0 opened = %v, want true", comp["opened"])
	}

	// Verify YAML save snapshot round-trips cleanly.
	snapBytes, err := sceneformat.EncodeStreamStateYAML(ws.Streamer.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := sceneformat.ParseStreamStateYAML(snapBytes)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.DataLayers["night_props"] != sceneformat.DataLayerActive {
		t.Fatalf("saved night_props state = %q, want active", parsed.DataLayers["night_props"])
	}
}

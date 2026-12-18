package main

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMapScenesAreCanonical checks that game.yaml autoloads the town as the main scene and that the map scenes and their tileset are in the form sceneformat.Encode and tilemap.EncodeTileset write, so the editor's load and save changes nothing.
func TestMapScenesAreCanonical(t *testing.T) {
	if a := Project.Autoload; a == nil || a.MainScene != "town" || len(a.Scenes) != 1 || a.Scenes[0].Name != "town" || a.Scenes[0].Path != "scenes/town.scene.yaml" {
		t.Fatalf("game.yaml autoload = %+v, want main scene town at scenes/town.scene.yaml", a)
	}
	for _, p := range []string{"scenes/town.scene.yaml", "scenes/field.scene.yaml"} {
		src, err := sceneFS.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := sceneformat.ParseWith(src, sceneformat.ParseOptions{File: p})
		if err != nil {
			t.Fatal(err)
		}
		out, err := sceneformat.Encode(doc)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(out, src) {
			t.Errorf("%s is not canonical; sceneformat.Encode writes:\n%s", p, out)
		}
	}
	const tilesetPath = "tilesets/overworld.tileset.yaml"
	src, err := sceneFS.ReadFile(tilesetPath)
	if err != nil {
		t.Fatal(err)
	}
	set, err := tilemap.ParseTileset(src)
	if err != nil {
		t.Fatal(err)
	}
	out, err := tilemap.EncodeTileset(set)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, src) {
		t.Errorf("%s is not canonical; tilemap.EncodeTileset writes:\n%s", tilesetPath, out)
	}
}

// TestShippedWorld pins what the map scenes hold, so an edit that moves a person, a foe, an item or an exit shows here as well as in the playthroughs.
func TestShippedWorld(t *testing.T) {
	c, err := loadContent()
	if err != nil {
		t.Fatal(err)
	}
	w := c.world
	if w.TileSize != 16 || w.Start != (Place{Map: "town", At: Cell{11, 9}}) {
		t.Fatalf("tile size %d, start %v, want 16 and town [11 9]", w.TileSize, w.Start)
	}
	town, field := w.Map("town"), w.Map("field")
	if town == nil || field == nil || town.Name != "Hollowbrook" || field.Name != "Whisper Meadow" {
		t.Fatalf("maps = %+v", w.Maps)
	}
	for _, m := range []struct {
		m             *MapDef
		width, height int
	}{{town, 34, 20}, {field, 44, 26}} {
		if width, height := m.m.Size(); width != m.width || height != m.height {
			t.Errorf("%s is %d by %d tiles, want %d by %d", m.m.ID, width, height, m.width, m.height)
		}
	}
	for _, tc := range []struct {
		m     *MapDef
		c     Cell
		solid bool
	}{
		{town, Cell{0, 0}, true}, {town, Cell{5, 4}, true}, {town, Cell{5, 5}, false}, {town, Cell{19, 8}, true}, {town, Cell{33, 6}, false},
		{field, Cell{0, 6}, false}, {field, Cell{28, 6}, false}, {field, Cell{28, 7}, true}, {field, Cell{40, 16}, false}, {field, Cell{39, 16}, true},
	} {
		if w.solidAt(tc.m, tc.c) != tc.solid {
			t.Errorf("%s %v solid = %v, want %v", tc.m.ID, tc.c, !tc.solid, tc.solid)
		}
	}
	check := func(what string, got, want any) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %+v, want %+v", what, got, want)
		}
	}
	check("town exits", town.Exits, []Exit{{ID: "exit-field", At: Cell{33, 6}, To: Place{Map: "field", At: Cell{1, 6}}}})
	check("field exits", field.Exits, []Exit{{ID: "exit-town", At: Cell{0, 6}, To: Place{Map: "town", At: Cell{32, 6}}}})
	check("town people", town.People, []Person{
		{ID: "mira", Art: "mira", At: Cell{5, 5}, Node: "Mira"},
		{ID: "bram", Art: "bram", At: Cell{18, 5}, Node: "Bram"},
		{ID: "pell", Art: "pell", At: Cell{31, 5}, Node: "Pell"},
	})
	check("town items", town.Items, []Item{{ID: "town-potion", Item: "potion", At: Cell{9, 17}}})
	check("town benches", town.Benches, []Bench{{ID: "pond-bench", X: 240, Y: 112}, {ID: "garden-bench", X: 224, Y: 240}})
	check("field foes", field.Foes, []Foe{
		{ID: "slime-road", Kind: "slime", At: Cell{16, 9}, Patrol: []Cell{{22, 9}}},
		{ID: "slime-river", Kind: "slime", At: Cell{34, 12}, Patrol: []Cell{{34, 7}}},
		{ID: "slime-south", Kind: "slime", At: Cell{12, 21}, Patrol: []Cell{{4, 21}}},
		{ID: "thornhide", Kind: "thornhide", At: Cell{31, 20}},
	})
	check("field items", field.Items, []Item{
		{ID: "glowcap-north", Item: "glowcap", At: Cell{20, 3}},
		{ID: "glowcap-river", Item: "glowcap", At: Cell{34, 9}},
		{ID: "glowcap-south", Item: "glowcap", At: Cell{8, 20}},
		{ID: "meadow-vest", Item: "leather-vest", At: Cell{41, 2}},
		{ID: "thicket-potion", Item: "potion", At: Cell{41, 24}},
	})
	if len(town.Foes) != 0 || len(field.People) != 0 || len(field.Benches) != 0 {
		t.Errorf("town foes %v, field people %v, field benches %v, want none", town.Foes, field.People, field.Benches)
	}
}

// TestProjectPassesAssetCheck checks the scenes, the tileset and its image as game check does, so the editor opens the maps with every tile and object in place. It reads the project directory, which a test run on a device does not have.
func TestProjectPassesAssetCheck(t *testing.T) {
	if _, err := os.Stat(project.FileName); err != nil {
		t.Skipf("the project directory is not readable here: %v", err)
	}
	report, err := assetcheck.Check(os.DirFS("."))
	if err != nil {
		t.Fatal(err)
	}
	if report.Scenes < 2 || report.Tilesets == 0 {
		t.Errorf("checked %d scenes and %d tilesets, want both maps and their tileset", report.Scenes, report.Tilesets)
	}
	for _, p := range report.Problems {
		t.Error(p)
	}
}

func TestTownBenchesSmartObjects(t *testing.T) {
	g := newTestGame(t)
	if g.smartObjects == nil {
		t.Fatal("town smartObjects registry was not initialized")
	}
	// Step one tick: both town bench agents find and claim distinct seats.
	g.update(16*time.Millisecond, intent{})
	claimsOf := func(agent string) []ai.SmartClaim {
		var out []ai.SmartClaim
		for _, o := range g.smartObjects.Snapshot().Objects {
			if !o.Enabled {
				continue
			}
			for _, sl := range o.Slots {
				if sl.Agent == agent {
					out = append(out, ai.SmartClaim{ObjectID: o.ID, SlotID: sl.ID, Agent: agent})
				}
			}
		}
		return out
	}
	c1 := claimsOf("townfolk-1")
	c2 := claimsOf("townfolk-2")
	if len(c1) != 1 || len(c2) != 1 {
		t.Fatalf("claims after tick: townfolk-1=%v townfolk-2=%v", c1, c2)
	}
	if c1[0].ObjectID == c2[0].ObjectID && c1[0].SlotID == c2[0].SlotID {
		t.Fatalf("two agents claimed the same seat: %v", c1[0])
	}

	// Disabling the claimed bench releases held claims via the callback.
	var released []ai.SmartClaim
	g.smartObjects.SetOnReleased(func(c ai.SmartClaim) { released = append(released, c) })
	claimedBench := c1[0].ObjectID
	g.smartObjects.Disable(claimedBench)
	if len(released) != 2 {
		t.Fatalf("Disable(%s) released %d claims, want 2", claimedBench, len(released))
	}
	g.smartObjects.Enable(claimedBench)

	// Injured hero facing the pond bench rests and recovers HP.
	g.hp = 10
	g.pos = Cell{15, 8}
	g.from = g.pos
	g.facing = dirUp
	g.interact()
	if g.hp != maxHP(&g.progress) {
		t.Fatalf("HP after resting on bench = %d, want %d", g.hp, maxHP(&g.progress))
	}
}

// TestFieldSwitchLoadsSceneWithLoadingScreen checks that starting a new game switches to the field via Manager.SwitchWhenLoaded, displays assets.LoadingScreen while the town scene loads, and finishes with the built scene cached in the field group.
func TestFieldSwitchLoadsSceneWithLoadingScreen(t *testing.T) {
	gate := make(chan struct{})
	var a *app
	testApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		if a, err = start(cx); err != nil {
			t.Fatal(err)
		}
		a.assets.ReadAsset = func(ctx context.Context, uri string) ([]byte, error) {
			select {
			case <-gate:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return fs.ReadFile(sceneFS, uri)
		}
		return a.node()
	})

	if testApp.Exists("id:first-launch-continue") {
		testApp.Press("id:first-launch-continue")
		testApp.Advance(time.Second / 30)
	}

	// Pick "New game" on the title menu to move into modeField.
	testApp.Press("id:menu-new")
	testApp.Advance(assets.DefaultLoadingShowDelay + 50*time.Millisecond)
	testApp.Settle()

	if !a.scenes.Loading() || a.scenes.LoadingGroup() != a.fieldGroup {
		t.Fatalf("expected SwitchWhenLoaded to be waiting on fieldGroup (Loading=%v)", a.scenes.Loading())
	}
	if !testApp.Exists("id:loading-screen") {
		t.Fatal("expected assets.LoadingScreen to appear while town scene is loading")
	}

	// Unblock scene read; SwitchWhenLoaded finishes and builds scenes/town.scene.yaml.
	close(gate)
	testApp.WaitUntil(2*time.Second, func() bool {
		return !a.scenes.Loading() && a.fieldGroup.Done()
	})
	testApp.Settle()

	if testApp.Exists("id:loading-screen") {
		t.Fatal("loading screen stayed visible after field scene loaded")
	}
	built, ok := a.fieldGroup.Scene("town")
	if !ok || built == nil {
		t.Fatal("fieldGroup.Scene(town) missing after SwitchWhenLoaded")
	}
	if built.Object("mira") == nil {
		t.Fatal("built town scene missing object mira")
	}
}

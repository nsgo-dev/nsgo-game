package editormcp_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/skeletal"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func TestNewAssetsCreateToolsViaMCP(t *testing.T) {
	f := openFixture(t)
	reg := components()
	if err := sceneformat.RegisterSkeletalComponent(reg); err != nil {
		t.Fatal(err)
	}
	if err := f.ed.SetComponentRegistry(reg); err != nil {
		t.Fatal(err)
	}
	s := editormcp.New(f.ed, editormcp.Options{OnPermissionAsk: allowAsk})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	// 1. rig_create writes canonical .skel.yaml, opens it, and optionally places it in the open scene.
	rigRes := call(t, cs, editormcp.ToolRigCreate, map[string]any{
		"file":  "rigs/hero.skel.yaml",
		"name":  "hero",
		"place": true,
		"x":     64,
		"y":     96,
	})
	mustOK(t, rigRes)
	var rr editormcp.RigCreateResult
	structured(t, rigRes, &rr)
	if rr.File != "rigs/hero.skel.yaml" || rr.Name != "hero" || rr.PlacedObjectID == "" {
		t.Fatalf("rig_create = %+v", rr)
	}
	rigDisk, err := os.ReadFile(filepath.Join(f.dir, "rigs", "hero.skel.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := skeletal.Load(rigDisk); err != nil {
		t.Fatalf("skeletal.Load: %v", err)
	}

	// Refuses overwriting existing rig.
	if dup := call(t, cs, editormcp.ToolRigCreate, map[string]any{"file": "rigs/hero.skel.yaml"}); !dup.IsError {
		t.Fatal("rig_create overwrote an existing rig")
	}

	// 2. gridmap_create writes canonical .gridmap.yaml, opens it, and optionally places it in the open scene.
	gmRes := call(t, cs, editormcp.ToolGridMapCreate, map[string]any{
		"file":     "levels/arena.gridmap.yaml",
		"cellSize": []float64{2, 2, 2},
		"place":    true,
		"x":        0,
		"y":        0,
		"z":        0,
	})
	mustOK(t, gmRes)
	var gr editormcp.GridMapCreateResult
	structured(t, gmRes, &gr)
	if gr.File != "levels/arena.gridmap.yaml" || gr.CellSize != [3]float32{2, 2, 2} || gr.PlacedObjectID == "" {
		t.Fatalf("gridmap_create = %+v", gr)
	}
	gmDisk, err := os.ReadFile(filepath.Join(f.dir, "levels", "arena.gridmap.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := world3d.ParseGridMap(gmDisk); err != nil {
		t.Fatalf("world3d.ParseGridMap: %v", err)
	}

	// 3. tileset_create writes canonical .tileset.yaml and opens it in the Tileset Editor.
	tsRes := call(t, cs, editormcp.ToolTilesetCreate, map[string]any{
		"file":       "tilesets/cave.tileset.yaml",
		"name":       "cave",
		"tileWidth":  16,
		"tileHeight": 16,
		"image":      "art/cave.png",
		"columns":    4,
		"tileCount":  8,
	})
	mustOK(t, tsRes)
	var tr editormcp.TilesetCreateResult
	structured(t, tsRes, &tr)
	if tr.File != "tilesets/cave.tileset.yaml" || tr.Name != "cave" || tr.TileCount != 8 || tr.Image != "art/cave.png" {
		t.Fatalf("tileset_create = %+v", tr)
	}
	tsDisk, err := os.ReadFile(filepath.Join(f.dir, "tilesets", "cave.tileset.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tilemap.ParseTileset(tsDisk); err != nil {
		t.Fatalf("tilemap.ParseTileset: %v", err)
	}

	// 4. tileset_create also supports creating an atlas-backed tileset.
	tsAtlasRes := call(t, cs, editormcp.ToolTilesetCreate, map[string]any{
		"file":  "tilesets/actors.tileset.yaml",
		"atlas": "actors",
	})
	mustOK(t, tsAtlasRes)
	var tar editormcp.TilesetCreateResult
	structured(t, tsAtlasRes, &tar)
	if tar.File != "tilesets/actors.tileset.yaml" || tar.Atlas != "actors" || tar.TileCount != 2 {
		t.Fatalf("tileset_create atlas = %+v", tar)
	}

	// Traversal is refused on all three tools.
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{editormcp.ToolRigCreate, map[string]any{"file": "../escape.skel.yaml"}},
		{editormcp.ToolGridMapCreate, map[string]any{"file": "../escape.gridmap.yaml"}},
		{editormcp.ToolTilesetCreate, map[string]any{"file": "../escape.tileset.yaml", "image": "art/cave.png"}},
	} {
		if res := call(t, cs, tc.tool, tc.args); !res.IsError {
			t.Fatalf("%s accepted path traversal", tc.tool)
		}
	}
}

func TestNewAssetsMCPPermissionsPrivacyAndPrevalidatePlace(t *testing.T) {
	f := openFixture(t)
	reg := components()
	if err := sceneformat.RegisterSkeletalComponent(reg); err != nil {
		t.Fatal(err)
	}
	if err := f.ed.SetComponentRegistry(reg); err != nil {
		t.Fatal(err)
	}

	// 1. Pre-validating placement preconditions prevents leaving orphaned files on disk when layer is invalid.
	s := editormcp.New(f.ed, editormcp.Options{OnPermissionAsk: allowAsk})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	if res := call(t, cs, editormcp.ToolRigCreate, map[string]any{
		"file":  "rigs/orphan.skel.yaml",
		"place": true,
		"layer": "no_such_layer",
	}); !res.IsError {
		t.Fatal("rig_create accepted unknown placement layer")
	}
	if _, err := os.Stat(filepath.Join(f.dir, "rigs", "orphan.skel.yaml")); !os.IsNotExist(err) {
		t.Fatalf("rig_create left orphaned file on disk after placement validation error: %v", err)
	}
	if res := call(t, cs, editormcp.ToolGridMapCreate, map[string]any{
		"file":  "levels/orphan.gridmap.yaml",
		"place": true,
		"layer": "no_such_layer",
	}); !res.IsError {
		t.Fatal("gridmap_create accepted unknown placement layer")
	}
	if _, err := os.Stat(filepath.Join(f.dir, "levels", "orphan.gridmap.yaml")); !os.IsNotExist(err) {
		t.Fatalf("gridmap_create left orphaned file on disk after placement validation error: %v", err)
	}

	// 2. PermissionActionCreate deny rule blocks file creation; PermissionActionEdit deny on scenes/** blocks place:true while allowing place:false.
	if err := f.ed.SetPermissions(editor.PermissionsFile{
		Version: editor.PermissionsVersion,
		Profile: editor.PermissionProfileBalanced,
		Rules: []editor.PermissionRule{
			{Action: editor.PermissionActionCreate, Patterns: []string{"blocked/**"}, Decision: editor.PermissionDeny},
			{Action: editor.PermissionActionEdit, Patterns: []string{"scenes/**"}, Decision: editor.PermissionDeny},
			{Action: editor.PermissionActionCreate, Patterns: []string{"**"}, Decision: editor.PermissionAllow},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if res := call(t, cs, editormcp.ToolTilesetCreate, map[string]any{
		"file":  "blocked/deny.tileset.yaml",
		"image": "art/cave.png",
	}); !res.IsError || !strings.Contains(strings.ToLower(text(res)), "denied") {
		t.Fatalf("tileset_create on denied path = (isErr=%v, %q)", res.IsError, text(res))
	}
	if res := call(t, cs, editormcp.ToolRigCreate, map[string]any{
		"file":  "rigs/no_place.skel.yaml",
		"place": true,
	}); !res.IsError || !strings.Contains(strings.ToLower(text(res)), "denied") {
		t.Fatalf("rig_create with place:true on denied scene = (isErr=%v, %q)", res.IsError, text(res))
	}
	if _, err := os.Stat(filepath.Join(f.dir, "rigs", "no_place.skel.yaml")); !os.IsNotExist(err) {
		t.Fatalf("denied rig_create(place:true) wrote file to disk: %v", err)
	}
	// Without place:true, creating the rig is allowed.
	mustOK(t, call(t, cs, editormcp.ToolRigCreate, map[string]any{
		"file": "rigs/no_place.skel.yaml",
	}))

	// 3. PrivacySceneAndData = false refuses all three asset creation tools.
	if err := f.ed.SetAgentPrivacy(editor.PrivacySceneAndData, false); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{editormcp.ToolRigCreate, map[string]any{"file": "rigs/priv.skel.yaml"}},
		{editormcp.ToolGridMapCreate, map[string]any{"file": "levels/priv.gridmap.yaml"}},
		{editormcp.ToolTilesetCreate, map[string]any{"file": "tilesets/priv.tileset.yaml", "image": "art/cave.png"}},
	} {
		res := call(t, cs, tc.tool, tc.args)
		if !res.IsError || !strings.Contains(text(res), "Scene and data") {
			t.Fatalf("%s with PrivacySceneAndData off = (isErr=%v, %q)", tc.tool, res.IsError, text(res))
		}
	}
}

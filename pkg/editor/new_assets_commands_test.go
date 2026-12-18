package editor_test

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/skeletal"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap/tileshape"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func writeTestPNG(t *testing.T, fullPath string, w, h int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 120, G: 180, B: 90, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func makeNewAssetProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	mustWrite := func(rel string, body []byte) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("game.yaml", []byte(`version: 2
name: AssetTest
id: dev.example.assettest
appVersion: 1.0.0
window:
  width: 320
  height: 180
autoload:
  mainScene: level
  scenes:
    - name: level
      path: scenes/level.scene.yaml
`))
	mustWrite("scenes/level.scene.yaml", []byte(`version: 2
name: level
virtualWidth: 64
virtualHeight: 48
layers:
  - name: ground
    space: world
`))
	mustWrite("models/kit.glb", makeTestLibraryGLB(t))
	writeTestPNG(t, filepath.Join(dir, "art", "tiles.png"), 64, 32) // 4x2 of 16x16 tiles = 8 tiles
	return dir
}

// #1504 Acceptance #1: A test creates a rig, a GridMap and a tileset through ExecuteCommand,
// edits each, saves, and loads them with skeletal.Load, world3d and tilemap.ParseTileset.
func TestNewRigGridMapTilesetViaCommandsEditSaveAndLoad(t *testing.T) {
	dir := makeNewAssetProject(t)

	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ed.Close() })
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}

	// Verify all three commands exist, appear in Command Palette and File > New desktop menu, and are localized in EN & ZH.
	for _, lang := range []editor.Language{editor.LanguageEnglish, editor.LanguageChinese} {
		if err := ed.SetLanguage(lang); err != nil {
			t.Fatalf("SetLanguage(%v): %v", lang, err)
		}
		palette := map[string]bool{}
		for _, it := range ed.PaletteItems() {
			palette[it.ID] = true
		}
		for _, id := range []string{editor.CmdNewRig, editor.CmdNewGridMap, editor.CmdNewTileset} {
			cmd, ok := ed.Command(id)
			if !ok {
				t.Fatalf("lang=%v: command %q missing", lang, id)
			}
			if cmd.Label == "" || strings.HasPrefix(cmd.Label, "cmd.") {
				t.Fatalf("lang=%v: command %q unlocalized label %q", lang, id, cmd.Label)
			}
			if !palette["cmd:"+id] {
				t.Fatalf("lang=%v: command %q missing from Command Palette", lang, id)
			}
		}
	}
	_ = ed.SetLanguage(editor.LanguageEnglish)

	menus := collectMenuItemsByPath(ed.ApplicationMenu())
	for _, want := range []string{
		"File > New > New Rig…",
		"File > New > New GridMap…",
		"File > New > New Tileset…",
	} {
		if _, ok := menus[want]; !ok {
			t.Fatalf("ApplicationMenu missing %q", want)
		}
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 820), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

	// 1. Create a skeletal rig through ExecuteCommand(CmdNewRig), confirm in UI, edit a bone, save, load with skeletal.Load, and place in scene via toast.
	runEditorCommand(t, app, ed, editor.CmdNewRig)
	if !ed.NewAssetDialogOpen() || ed.NewAssetDialogKind() != editor.NewAssetRig {
		t.Fatalf("New Rig dialog not open: open=%v kind=%q", ed.NewAssetDialogOpen(), ed.NewAssetDialogKind())
	}
	app.Clear("id:new-asset-path")
	app.Type("id:new-asset-path", "rigs/hero.skel.yaml")
	app.Clear("id:new-asset-rig-name")
	app.Type("id:new-asset-rig-name", "hero")
	app.Press("id:new-asset-create")
	if !ed.RigOpen() {
		t.Fatalf("rig did not open after create; status=%q", ed.Status)
	}
	if ed.NewAssetDialogOpen() {
		t.Fatal("New Rig dialog remained open after create")
	}
	// Right after saving a new rig, a toast offers "Place in scene".
	if toast, ok := ed.ActiveToast(); !ok || toast.ID != "place-new-rig:rigs/hero.skel.yaml" || !app.Exists("id:editor-toast-action") {
		t.Fatalf("expected Place in scene toast for new rig; active=%+v ok=%v", toast, ok)
	}
	app.Press("id:editor-toast-action")
	if len(ed.Doc.Layers[0].Objects) != 1 {
		t.Fatalf("expected placed rig object in scene, got %d objects", len(ed.Doc.Layers[0].Objects))
	}
	// Edit the rig (add a child bone), save it, and load with skeletal.Load.
	app.Post(func() {
		if err := ed.AddRigBone("torso", "root", 0, -12, 0, 16); err != nil {
			t.Errorf("AddRigBone: %v", err)
		}
		if err := ed.SaveRigFile(filepath.Join(dir, "rigs", "hero.skel.yaml")); err != nil {
			t.Errorf("SaveRigFile: %v", err)
		}
	})
	app.Settle()
	rigBytes, err := os.ReadFile(filepath.Join(dir, "rigs", "hero.skel.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	sd, err := skeletal.Load(rigBytes)
	if err != nil {
		t.Fatalf("skeletal.Load: %v", err)
	}
	if sd.Name != "hero" || len(sd.Bones) != 2 || sd.Bones[1].Name != "torso" {
		t.Fatalf("loaded rig = name:%q bones:%d, want hero with 2 bones", sd.Name, len(sd.Bones))
	}

	// 2. Create a 3D GridMap through ExecuteCommand(CmdNewGridMap), paint a cell, save, load with world3d.ParseGridMap, and place in scene.
	runEditorCommand(t, app, ed, editor.CmdNewGridMap)
	if !ed.NewAssetDialogOpen() || ed.NewAssetDialogKind() != editor.NewAssetGridMap {
		t.Fatalf("New GridMap dialog not open: open=%v kind=%q", ed.NewAssetDialogOpen(), ed.NewAssetDialogKind())
	}
	app.Clear("id:new-asset-path")
	app.Type("id:new-asset-path", "levels/floor.gridmap.yaml")
	app.Press("id:new-asset-create")
	if ed.GridMap() == nil {
		t.Fatalf("GridMap did not open after create; status=%q", ed.Status)
	}
	if ed.ViewMode != editor.ViewMode3D || ed.GridMapTool() != editor.GridMapToolPaint {
		t.Fatalf("after create GridMap: viewMode=%v tool=%v, want 3D Paint", ed.ViewMode, ed.GridMapTool())
	}
	// Place in scene via the GridMap toast action (and verify Undo removes it cleanly).
	if toast, ok := ed.ActiveToast(); !ok || toast.ID != "place-new-gridmap:levels/floor.gridmap.yaml" || !app.Exists("id:editor-toast-action") {
		t.Fatalf("expected Place in scene toast for new GridMap; active=%+v ok=%v", toast, ok)
	}
	app.Press("id:editor-toast-action")
	if len(ed.Doc.Layers[0].Objects) != 2 || ed.Doc.Layers[0].Objects[1].GridMap != "levels/floor.gridmap.yaml" {
		t.Fatalf("expected placed GridMap object, got %+v", ed.Doc.Layers[0].Objects)
	}
	// Paint a cell on the GridMap, save it, and load with world3d.ParseGridMap.
	app.Post(func() {
		if err := ed.PaintGridMapCell(world3d.GridCoord{X: 1, Y: 0, Z: 2}, 1, 0); err != nil {
			t.Errorf("PaintGridMapCell: %v", err)
		}
		if err := ed.SaveGridMap(); err != nil {
			t.Errorf("SaveGridMap: %v", err)
		}
	})
	app.Settle()
	gmBytes, err := os.ReadFile(filepath.Join(dir, "levels", "floor.gridmap.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	gmDoc, err := world3d.ParseGridMap(gmBytes)
	if err != nil {
		t.Fatalf("world3d.ParseGridMap: %v", err)
	}
	if gmDoc.MeshLibrary != "models/kit.glb" || len(gmDoc.Cells) != 1 {
		t.Fatalf("loaded GridMap = lib:%q cells:%d, want models/kit.glb with 1 cell", gmDoc.MeshLibrary, len(gmDoc.Cells))
	}

	// 3. Create a YAML tileset through ExecuteCommand(CmdNewTileset), edit tile 0 solid, save, and load with tilemap.ParseTileset.
	runEditorCommand(t, app, ed, editor.CmdNewTileset)
	if !ed.NewAssetDialogOpen() || ed.NewAssetDialogKind() != editor.NewAssetTileset {
		t.Fatalf("New Tileset dialog not open: open=%v kind=%q", ed.NewAssetDialogOpen(), ed.NewAssetDialogKind())
	}
	app.Clear("id:new-asset-path")
	app.Type("id:new-asset-path", "tilesets/dungeon.tileset.yaml")
	app.Clear("id:new-asset-tileset-name")
	app.Type("id:new-asset-tileset-name", "dungeon")
	app.Press("id:new-asset-create")
	if !ed.TilesetOpen() || ed.TilesetPath() != "tilesets/dungeon.tileset.yaml" {
		t.Fatalf("tileset did not open after create: open=%v path=%q status=%q", ed.TilesetOpen(), ed.TilesetPath(), ed.Status)
	}
	// Verify image dimensions were auto-inferred from art/tiles.png (64x32 at 16x16 => 4 columns, 8 tiles).
	if doc := ed.TilesetDoc(); doc == nil || doc.Columns != 4 || doc.TileCount != 8 {
		t.Fatalf("auto-inferred tileset doc = %+v, want columns=4 tileCount=8", doc)
	}
	// Edit tile 0 (mark solid) and save.
	app.Post(func() {
		if err := ed.SetTilesetTileCollision(0, "solid"); err != nil {
			t.Errorf("SetTilesetTileCollision: %v", err)
		}
		if err := ed.SaveTileset(); err != nil {
			t.Errorf("SaveTileset: %v", err)
		}
	})
	app.Settle()
	tsBytes, err := os.ReadFile(filepath.Join(dir, "tilesets", "dungeon.tileset.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	tsDoc, err := tilemap.ParseTileset(tsBytes)
	if err != nil {
		t.Fatalf("tilemap.ParseTileset: %v", err)
	}
	if tsDoc.Name != "dungeon" || tsDoc.Image != "art/tiles.png" || tsDoc.Columns != 4 || tsDoc.TileCount != 8 {
		t.Fatalf("loaded tileset = %+v", tsDoc)
	}
	if len(tsDoc.Tiles) != 1 || tsDoc.Tiles[0].ID != 0 || !tsDoc.Tiles[0].Solid {
		t.Fatalf("loaded tileset tiles = %+v, want tile 0 solid", tsDoc.Tiles)
	}
}

// #1504 Acceptance #2: A test points a layer at a new tileset file through the tilemap setup UI,
// marks a tile solid, and the game collides with it through physics.MoveAndSlide.
func TestTilemapSetupUIPointsLayerAtNewTilesetFileAndCollides(t *testing.T) {
	dir := makeNewAssetProject(t)

	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ed.Close() })
	// Creating the tileset adds a file the disk watcher reports on its next tick, and the edits arm autosave's wall-clock debounce; either one notifies the editor at a moment the test does not control, which has remounted controls mid-press before. Keep both timers out of the test, which is about tilemap setup, not about them.
	ed.DiskWatchInterval = time.Hour
	ed.AutoSaveDelay = time.Hour
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 900), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

	// 1. Create a brand new YAML tileset through ExecuteCommand(CmdNewTileset) and the dialog UI.
	runEditorCommand(t, app, ed, editor.CmdNewTileset)
	app.Clear("id:new-asset-path")
	app.Type("id:new-asset-path", "tilesets/solid.tileset.yaml")
	app.Press("id:new-asset-create")
	if !ed.TilesetOpen() {
		t.Fatalf("expected new tileset open; status=%q", ed.Status)
	}

	// 2. Mark tile 0 solid in the Tileset Editor UI and save.
	app.Press("id:tileset-tab-collision")
	app.Press("id:tileset-tile-0")
	// An unrelated notification, such as a background problem check finishing, must not remount the panel's controls, or a press landing as it arrives is dropped.
	solidID := app.Find("id:tileset-coll-solid").ID
	ed.CheckProblems()
	ed.WaitForProblems()
	app.Settle()
	if got := app.Find("id:tileset-coll-solid").ID; got != solidID {
		t.Fatalf("tileset-coll-solid remounted on a background CheckProblems: id %v -> %v", solidID, got)
	}
	app.Press("id:tileset-coll-solid")
	app.Press("id:tileset-editor-save")
	app.Press("id:tileset-editor-close")
	tsBytes, err := os.ReadFile(filepath.Join(dir, "tilesets", "solid.tileset.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	tsDoc, err := tilemap.ParseTileset(tsBytes)
	if err != nil {
		t.Fatalf("ParseTileset: %v", err)
	}
	if !slices.ContainsFunc(tsDoc.Tiles, func(td tilemap.TileDoc) bool { return td.ID == 0 && td.Solid }) {
		t.Fatalf("saved tileset does not mark tile 0 solid; status=%q\n%s", ed.Status, tsBytes)
	}

	// 3. Open tilemap setup UI for layer "ground", pick the new tileset file, configure 4x3 grid of 16x16 tiles, and add it.
	runEditorCommand(t, app, ed, editor.CmdToolPaintTile)
	app.Press("id:tile-palette-setup-layer")
	if !app.Exists("id:inspector-layer-tilemap-add-mode-file") {
		t.Fatal("expected Tileset File mode toggle in layer tilemap setup UI")
	}
	app.Press("id:inspector-layer-tilemap-add-mode-file")
	app.Clear("id:inspector-layer-tilemap-add-width")
	app.Type("id:inspector-layer-tilemap-add-width", "4")
	app.Submit("id:inspector-layer-tilemap-add-width")
	app.Clear("id:inspector-layer-tilemap-add-height")
	app.Type("id:inspector-layer-tilemap-add-height", "3")
	app.Submit("id:inspector-layer-tilemap-add-height")
	app.Press("id:inspector-layer-tilemap-add")

	tm := ed.Doc.Layers[0].Tilemap
	if tm == nil || !tm.IsLayered() || tm.TilesetFile != "tilesets/solid.tileset.yaml" || tm.Width != 4 || tm.Height != 3 {
		t.Fatalf("layer tilemap = %+v, want 4x3 layered grid using tilesets/solid.tileset.yaml", tm)
	}

	// 4. Paint a solid floor on row 2 (tile ID 1 -> local tile 0) and save the scene.
	app.Post(func() {
		for col := 0; col < 4; col++ {
			if err := ed.PaintTile("ground", col, 2, 1); err != nil {
				t.Errorf("PaintTile(%d,2): %v", col, err)
			}
		}
		if err := ed.Save(); err != nil {
			t.Errorf("Save: %v", err)
		}
	})
	app.Settle()

	// 5. Load the saved scene from disk and verify physics.MoveAndSlide collides with the solid row.
	sceneBytes, err := os.ReadFile(filepath.Join(dir, "scenes", "level.scene.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	parsedScene, err := sceneformat.Parse(sceneBytes)
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	built, err := sceneformat.Build(parsedScene, sceneformat.FSAssets{FS: os.DirFS(dir)})
	if err != nil {
		t.Fatalf("sceneformat.Build: %v", err)
	}
	m := built.Layer("ground").Map
	if m == nil {
		t.Fatal("built ground layer has nil Map")
	}
	for col := 0; col < 4; col++ {
		if m.TileFlagsAt(col, 2)&physics.TileSolid == 0 {
			t.Fatalf("built ground cell (%d,2) flags=%v tile=%d, want solid; scene:\n%s", col, m.TileFlagsAt(col, 2), m.TileAt(0, col, 2), sceneBytes)
		}
	}

	for name, grid := range map[string]physics.TileGrid{
		"tilemap":   m,
		"tileshape": tileshape.New(m, tileshape.Options{}),
	} {
		t.Run(name, func(t *testing.T) {
			body := &physics.Body{
				Shape: physics.BoxShape(physics.Box{X: 16, Y: 4, W: 12, H: 12}),
			}
			for range 30 {
				body.VY += 500 / 60.0
				physics.MoveAndSlide(body, grid, time.Second/60)
			}
			if !body.Grounded || body.Bounds().Bottom() != 32 {
				t.Fatalf("MoveAndSlide(%s): grounded=%v bottom=%v, want grounded at y=32", name, body.Grounded, body.Bounds().Bottom())
			}
		})
	}
}

// #1504: Converting an atlas-backed single grid to a layered YAML tileset keeps all painted tiles
// and reverts cleanly in one undo step (and re-applies on redo).
func TestConvertAtlasBackedGridToTilesetFileKeepsPaintedTilesAndUndoes(t *testing.T) {
	dir := makeNewAssetProject(t)

	ed, err := editor.New(nil, tilemapSetupResolver())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ed.Close() })
	ed.ProjectPath = filepath.Join(dir, "game.yaml")
	ed.Doc = &sceneformat.SceneDoc{
		Version:       1,
		Name:          "AtlasConvert",
		VirtualWidth:  64,
		VirtualHeight: 48,
		Layers: []sceneformat.LayerDoc{
			{
				Name:  "ground",
				Space: sceneformat.SpaceWorld,
				Tilemap: &sceneformat.TilemapDoc{
					TileWidth:  16,
					TileHeight: 16,
					Width:      4,
					Height:     2,
					Tileset:    "tiles",
					Data: []int{
						0, 1, 0, 2,
						3, 0, 1, 0,
					},
				},
			},
		},
	}
	ed.SetActiveLayer("ground")
	ed.Rebuild()

	// Create a YAML tileset file backed by image art/tiles.png (8 tiles).
	if err := ed.NewTilesetProjectFile("tilesets/ground.tileset.yaml", editor.NewTilesetOptions{
		Name:       "ground",
		TileWidth:  16,
		TileHeight: 16,
		Image:      "art/tiles.png",
	}); err != nil {
		t.Fatalf("NewTilesetProjectFile: %v", err)
	}
	// Make sure Resolver can also read project files (like a real opened project's resolver does).
	ed.Resolver = sceneformat.FSAssets{FS: os.DirFS(dir)}

	beforeYAML := mustSave(t, ed)

	// Convert atlas-backed grid to layered YAML tileset file in ONE undo step.
	if err := ed.SetLayerTilemapTilesetFile("ground", "tilesets/ground.tileset.yaml"); err != nil {
		t.Fatalf("SetLayerTilemapTilesetFile: %v", err)
	}
	tm := ed.Doc.Layers[0].Tilemap
	if !tm.IsLayered() || tm.Tileset != "" || len(tm.Data) != 0 || tm.TilesetFile != "tilesets/ground.tileset.yaml" {
		t.Fatalf("converted tilemap = %+v", tm)
	}
	if ed.Doc.Version < 2 {
		t.Fatalf("Doc.Version = %d, want >= 2 after converting to layered tileset", ed.Doc.Version)
	}
	wantRows := []string{
		". 0 . 1",
		"2 . 0 .",
	}
	if len(tm.TileLayers) != 1 || !slices.Equal(tm.TileLayers[0].Rows, wantRows) {
		t.Fatalf("converted rows = %+v, want %v", tm.TileLayers, wantRows)
	}

	// One Undo restores the exact original atlas-backed single grid and version 1 byte-for-byte.
	ed.Resolver = tilemapSetupResolver()
	ed.Undo()
	if got := mustSave(t, ed); !bytes.Equal(got, beforeYAML) {
		t.Fatalf("Undo did not restore original atlas-backed scene:\ngot:\n%s\nwant:\n%s", got, beforeYAML)
	}
	if ed.Doc.Version != 1 {
		t.Fatalf("Doc.Version after Undo = %d, want 1", ed.Doc.Version)
	}

	// Redo re-applies the layered conversion cleanly.
	ed.Resolver = sceneformat.FSAssets{FS: os.DirFS(dir)}
	ed.Redo()
	tm = ed.Doc.Layers[0].Tilemap
	if !tm.IsLayered() || tm.TilesetFile != "tilesets/ground.tileset.yaml" || !slices.Equal(tm.TileLayers[0].Rows, wantRows) {
		t.Fatalf("after Redo tilemap = %+v", tm)
	}
}

func TestNewTilesetProjectFileValidationAndSafety(t *testing.T) {
	dir := makeNewAssetProject(t)
	ed := &editor.Editor{
		History:     editor.NewHistory(),
		ProjectPath: filepath.Join(dir, "game.yaml"),
		Resolver:    tilemapSetupResolver(),
	}

	// Traversal is refused before opening anything.
	if err := ed.NewTilesetProjectFile("../escape.tileset.yaml", editor.NewTilesetOptions{Image: "art/tiles.png"}); err == nil {
		t.Fatal("tileset traversal was accepted")
	}
	if ed.TilesetOpen() {
		t.Fatal("refused tileset traversal opened an editor")
	}

	// Wrong extension is refused.
	if err := ed.NewTilesetProjectFile("tilesets/bad.yaml", editor.NewTilesetOptions{Image: "art/tiles.png"}); err == nil {
		t.Fatal("non-.tileset.yaml extension was accepted")
	}

	// Atlas-backed tileset infers frames in numeric order from Resolver.
	if err := ed.NewTilesetProjectFile("tilesets/from_atlas.tileset.yaml", editor.NewTilesetOptions{Atlas: "tiles"}); err != nil {
		t.Fatalf("atlas-backed NewTilesetProjectFile: %v", err)
	}
	if doc := ed.TilesetDoc(); doc == nil || doc.Atlas != "tiles" || !slices.Equal(doc.Frames, []string{"1", "2", "3"}) {
		t.Fatalf("atlas tileset = %+v, want atlas=tiles frames=[1 2 3]", doc)
	}

	// Refuses to overwrite existing file.
	if err := ed.NewTilesetProjectFile("tilesets/from_atlas.tileset.yaml", editor.NewTilesetOptions{Atlas: "tiles"}); err == nil {
		t.Fatal("overwriting existing tileset was accepted")
	}
}

func makeDimensionBombPNGHeader(w, h uint32) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], w)
	binary.BigEndian.PutUint32(ihdr[4:8], h)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 6 // RGBA
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(ihdr)))
	buf.Write(lenBuf[:])
	buf.WriteString("IHDR")
	buf.Write(ihdr)
	crc := crc32.ChecksumIEEE(append([]byte("IHDR"), ihdr...))
	binary.BigEndian.PutUint32(lenBuf[:], crc)
	buf.Write(lenBuf[:])
	return buf.Bytes()
}

func TestNewAssetsConfinementOverflowAndConversionEdgeCases(t *testing.T) {
	dir := makeNewAssetProject(t)
	outside := t.TempDir()
	outsideGLB := filepath.Join(outside, "escape.glb")
	if err := os.WriteFile(outsideGLB, makeTestLibraryGLB(t), 0o644); err != nil {
		t.Fatal(err)
	}
	outsideGM := filepath.Join(outside, "escape.gridmap.yaml")
	if err := os.WriteFile(outsideGM, []byte("version: 1\ncellSize: [1, 1, 1]\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ed := &editor.Editor{
		History:     editor.NewHistory(),
		ProjectPath: filepath.Join(dir, "game.yaml"),
		Resolver:    tilemapSetupResolver(),
		Doc: &sceneformat.SceneDoc{
			Version:       1,
			Name:          "EdgeCases",
			VirtualWidth:  64,
			VirtualHeight: 48,
			Layers: []sceneformat.LayerDoc{
				{
					Name:  "ground",
					Space: sceneformat.SpaceWorld,
					Tilemap: &sceneformat.TilemapDoc{
						TileWidth:  16,
						TileHeight: 16,
						Width:      3,
						Height:     1,
						Tileset:    "tiles",
						Data:       []int{1, 2, 3},
					},
				},
			},
		},
		ActiveLayer: "ground",
	}

	// 1. NUL bytes are rejected before touching the filesystem.
	if err := ed.NewRigProjectFile("rigs/bad\x00.skel.yaml", "", ""); err == nil {
		t.Fatal("NewRigProjectFile accepted NUL byte")
	}
	if err := ed.NewGridMapProjectFile("levels/bad\x00.gridmap.yaml", "", math3d.Vec3{X: 1, Y: 1, Z: 1}); err == nil {
		t.Fatal("NewGridMapProjectFile accepted NUL byte")
	}
	if err := ed.NewTilesetProjectFile("tilesets/bad\x00.tileset.yaml", editor.NewTilesetOptions{Image: "art/tiles.png"}); err == nil {
		t.Fatal("NewTilesetProjectFile accepted NUL byte")
	}
	if err := ed.OpenGridMapProjectFile("levels/bad\x00.gridmap.yaml"); err == nil {
		t.Fatal("OpenGridMapProjectFile accepted NUL byte")
	}

	// 2. Non-finite GridMap cellSize (NaN, +Inf) is refused.
	if err := ed.NewGridMapProjectFile("levels/nan.gridmap.yaml", "", math3d.Vec3{X: float32(math.NaN()), Y: 1, Z: 1}); err == nil {
		t.Fatal("NewGridMapProjectFile accepted NaN cellSize")
	}
	if err := ed.NewGridMapProjectFile("levels/inf.gridmap.yaml", "", math3d.Vec3{X: 1, Y: float32(math.Inf(1)), Z: 1}); err == nil {
		t.Fatal("NewGridMapProjectFile accepted +Inf cellSize")
	}

	// 3. Symlink escapes are refused for NewGridMapProjectFile meshLibrary and OpenGridMapProjectFile.
	if runtime.GOOS != "windows" {
		if err := os.Symlink(outsideGLB, filepath.Join(dir, "models", "escape.glb")); err != nil {
			t.Fatal(err)
		}
		if err := ed.NewGridMapProjectFile("levels/sym_lib.gridmap.yaml", "models/escape.glb", math3d.Vec3{X: 1, Y: 1, Z: 1}); err == nil {
			t.Fatal("NewGridMapProjectFile loaded symlinked meshLibrary outside project")
		}
		if err := os.MkdirAll(filepath.Join(dir, "levels"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outsideGM, filepath.Join(dir, "levels", "sym.gridmap.yaml")); err != nil {
			t.Fatal(err)
		}
		if err := ed.OpenGridMapProjectFile("levels/sym.gridmap.yaml"); err == nil {
			t.Fatal("OpenGridMapProjectFile opened symlinked gridmap outside project")
		}
	}

	// 4. OpenGridMapProjectFile works even when Project == nil (only ProjectPath is set), and PlaceOpenGridMap dismisses the place-new toast.
	if err := ed.NewGridMapProjectFile("levels/ok.gridmap.yaml", "models/kit.glb", math3d.Vec3{X: 1, Y: 1, Z: 1}); err != nil {
		t.Fatalf("NewGridMapProjectFile: %v", err)
	}
	if toast, ok := ed.ActiveToast(); !ok || toast.ID != "place-new-gridmap:levels/ok.gridmap.yaml" {
		t.Fatalf("expected place-new-gridmap toast, got %+v ok=%v", toast, ok)
	}
	if _, err := ed.PlaceOpenGridMap("ground", 0, 0, 0); err != nil {
		t.Fatalf("PlaceOpenGridMap: %v", err)
	}
	if toast, ok := ed.ActiveToast(); ok && toast.ID == "place-new-gridmap:levels/ok.gridmap.yaml" {
		t.Fatal("PlaceOpenGridMap did not dismiss the place-new-gridmap toast")
	}
	ed.CloseGridMap()
	if err := ed.OpenGridMapProjectFile("levels/ok.gridmap.yaml"); err != nil {
		t.Fatalf("OpenGridMapProjectFile with nil Project: %v", err)
	}

	// 5. PlaceOpenRig dismisses the place-new-rig toast too.
	if err := ed.NewRigProjectFile("rigs/toast.skel.yaml", "toast", ""); err != nil {
		t.Fatalf("NewRigProjectFile: %v", err)
	}
	if toast, ok := ed.ActiveToast(); !ok || toast.ID != "place-new-rig:rigs/toast.skel.yaml" {
		t.Fatalf("expected place-new-rig toast, got %+v ok=%v", toast, ok)
	}
	if _, err := ed.PlaceOpenRig("ground", 0, 0); err != nil {
		t.Fatalf("PlaceOpenRig: %v", err)
	}
	if toast, ok := ed.ActiveToast(); ok && toast.ID == "place-new-rig:rigs/toast.skel.yaml" {
		t.Fatal("PlaceOpenRig did not dismiss the place-new-rig toast")
	}

	// 6. Dimension-bomb PNG header (100000x100000 at 1x1 tiles > MaxTilesetTiles) does not overflow or create an invalid tileset.
	if err := os.WriteFile(filepath.Join(dir, "art", "bomb.png"), makeDimensionBombPNGHeader(100000, 100000), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ed.NewTilesetProjectFile("tilesets/bomb.tileset.yaml", editor.NewTilesetOptions{
		TileWidth:  1,
		TileHeight: 1,
		Image:      "art/bomb.png",
	}); err != nil {
		t.Fatalf("NewTilesetProjectFile(bomb.png): %v", err)
	}
	if doc := ed.TilesetDoc(); doc == nil || doc.TileCount <= 0 || doc.TileCount > tilemap.MaxTilesetTiles {
		t.Fatalf("dimension-bomb tileset doc = %+v", doc)
	}

	// 7. Converting an atlas-backed tilemap to a same-atlas YAML tileset refuses missing frames instead of silently remapping them,
	//    and accurately remaps reordered frames when all painted frames are present.
	if err := ed.NewTilesetProjectFile("tilesets/partial.tileset.yaml", editor.NewTilesetOptions{
		Atlas:  "tiles",
		Frames: []string{"1", "2", "99"}, // missing frame "3" even though Count()==3
	}); err != nil {
		t.Fatalf("NewTilesetProjectFile(partial): %v", err)
	}
	if err := ed.SetLayerTilemapTilesetFile("ground", "tilesets/partial.tileset.yaml"); err == nil {
		t.Fatal("SetLayerTilemapTilesetFile silently remapped missing atlas frame \"3\"")
	}
	if err := ed.NewTilesetProjectFile("tilesets/reordered.tileset.yaml", editor.NewTilesetOptions{
		Atlas:  "tiles",
		Frames: []string{"3", "1", "2"},
	}); err != nil {
		t.Fatalf("NewTilesetProjectFile(reordered): %v", err)
	}
	if err := ed.SetLayerTilemapTilesetFile("ground", "tilesets/reordered.tileset.yaml"); err != nil {
		t.Fatalf("SetLayerTilemapTilesetFile(reordered): %v", err)
	}
	// Original Data=[1, 2, 3] maps to indices in ["3", "1", "2"] => [1, 2, 0] (0-based row tokens).
	wantRows := []string{"1 2 0"}
	if tm := ed.Doc.Layers[0].Tilemap; tm == nil || len(tm.TileLayers) != 1 || !slices.Equal(tm.TileLayers[0].Rows, wantRows) {
		t.Fatalf("reordered rows = %+v, want %v", tm.TileLayers, wantRows)
	}
}

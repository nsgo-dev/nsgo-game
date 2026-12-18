package sceneformat_test

import (
	"bytes"
	"math"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func TestTileRowCellsAlternativeSuffixRoundTripAndErrors(t *testing.T) {
	cells, err := sceneformat.ParseTileRowCells(". 0 12a1 12a2vh 3hvd 4da3")
	if err != nil {
		t.Fatalf("ParseTileRowCells: %v", err)
	}
	want := []tilemap.TileCell{
		{},
		{GID: 1, Alt: 0},
		{GID: 13, Alt: 1},
		{GID: 13 | tilemap.FlipHorizontal | tilemap.FlipVertical, Alt: 2},
		{GID: 4 | tilemap.FlipMask, Alt: 0},
		{GID: 5 | tilemap.FlipDiagonal, Alt: 3},
	}
	if !reflect.DeepEqual(cells, want) {
		t.Fatalf("ParseTileRowCells = %+v, want %+v", cells, want)
	}
	if got := sceneformat.FormatTileRowCells(cells); got != ". 0 12a1 12hva2 3hvd 4da3" {
		t.Fatalf("FormatTileRowCells = %q, want %q", got, ". 0 12a1 12hva2 3hvd 4da3")
	}

	// SetCell preserves alternative suffixes on sibling cells in the same row.
	layer := &sceneformat.TileLayerDoc{Name: "props", Rows: []string{"12a1 . 3ha2"}}
	if err := layer.SetCell(1, 0, 5|tilemap.FlipVertical); err != nil {
		t.Fatalf("SetCell: %v", err)
	}
	if layer.Rows[0] != "12a1 4v 3ha2" {
		t.Fatalf("row after SetCell = %q, want %q", layer.Rows[0], "12a1 4v 3ha2")
	}
	if err := layer.SetTileCell(1, 0, tilemap.TileCell{GID: 5 | tilemap.FlipHorizontal, Alt: 4}); err != nil {
		t.Fatalf("SetTileCell: %v", err)
	}
	if layer.Rows[0] != "12a1 4ha4 3ha2" {
		t.Fatalf("row after SetTileCell = %q, want %q", layer.Rows[0], "12a1 4ha4 3ha2")
	}
	c, err := layer.TileCell(1, 0)
	if err != nil || c != (tilemap.TileCell{GID: 5 | tilemap.FlipHorizontal, Alt: 4}) {
		t.Fatalf("TileCell(1, 0) = %+v, %v", c, err)
	}

	// Canonical SceneDoc Encode/Parse round-trip preserves alternative suffixes.
	sceneYAML := `version: 2
layers:
  - name: ground
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 3
      height: 1
      tilesetFile: tilesets/cave.tileset.yaml
      tileLayers:
        - name: floor
          rows:
            - "12a1  12a2vh  ."
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Contains(enc1, []byte(`- 12a1 12hva2 .`)) {
		t.Fatalf("encoded scene missing canonical row:\n%s", enc1)
	}
	reparsed, err := sceneformat.Parse(enc1)
	if err != nil {
		t.Fatalf("re-Parse: %v", err)
	}
	enc2, err := sceneformat.Encode(reparsed)
	if err != nil {
		t.Fatalf("re-Encode: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip changed bytes:\n%s\n---\n%s", enc1, enc2)
	}

	// Invalid cell forms are rejected.
	for _, bad := range []string{"12a0", "12a", "12a1a2", "12hha1", "a1", "12x1"} {
		if _, err := sceneformat.ParseTileRowCells(bad); err == nil {
			t.Errorf("ParseTileRowCells(%q) succeeded, want error", bad)
		}
	}
}

func TestSceneTilesInstancedOnBuildAndUpdatedOnSetTile(t *testing.T) {
	torchAtlas := &sprite.Atlas{
		Image: core.ImageSource{URI: "atlas:torch.png"},
		Frames: map[string]sprite.Frame{
			"torch": {Name: "torch", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
			"chest": {Name: "chest", X: 16, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
		},
	}

	tilesetYAML := `version: 2
name: dungeon
tileWidth: 16
tileHeight: 16
image: tiles/dungeon.png
columns: 4
tileCount: 4
scenes:
  - id: 200
    scene: scenes/torch.scene.yaml
    displayFrame: torch
  - id: 201
    scene: scenes/chest.scene.yaml
    displayFrame: chest
`
	torchSceneYAML := `version: 4
name: torch
layers:
  - name: main
    objects:
      - id: trigger
        x: 8
        y: 8
        components:
          trigger: {}
      - id: flame
        x: 8
        y: 4
        sprite: {atlas: props, frame: torch}
        components:
          light2d:
            radius: 48
            color: "#ffaa44"
            intensity: 1.0
          lamp: {}
connections:
  - {from: trigger, event: ignited, to: flame, handler: lightUp}
`
	chestSceneYAML := `version: 4
name: chest
layers:
  - name: main
    objects:
      - id: box
        x: 0
        y: 0
        sprite: {atlas: props, frame: chest}
`
	levelSceneYAML := `version: 4
name: dungeon_room
virtualWidth: 64
virtualHeight: 32
layers:
  - name: world
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 4
      height: 2
      offsetX: 10
      offsetY: 20
      tilesetFile: tilesets/dungeon.tileset.yaml
      tileLayers:
        - name: props
          rows:
            - ". 200 . ."
            - ". . . ."
`

	fsys := fstest.MapFS{
		"tilesets/dungeon.tileset.yaml": {Data: []byte(tilesetYAML)},
		"scenes/torch.scene.yaml":       {Data: []byte(torchSceneYAML)},
		"scenes/chest.scene.yaml":       {Data: []byte(chestSceneYAML)},
		"scenes/level.scene.yaml":       {Data: []byte(levelSceneYAML)},
	}
	assets := sceneformat.FSAssets{
		FS:      fsys,
		Atlases: sceneformat.AtlasMap{"props": torchAtlas},
	}

	doc, err := sceneformat.Parse([]byte(levelSceneYAML))
	if err != nil {
		t.Fatalf("Parse level: %v", err)
	}

	// Verify Dependencies reports scene tiles as DependencyScene.
	deps, err := sceneformat.Dependencies(doc, assets)
	if err != nil {
		t.Fatalf("Dependencies: %v", err)
	}
	hasTorchDep := false
	for _, d := range deps {
		if d.Kind == sceneformat.DependencyScene && d.Path == "scenes/torch.scene.yaml" {
			hasTorchDep = true
		}
	}
	if !hasTorchDep {
		t.Fatalf("Dependencies missing scenes/torch.scene.yaml: %+v", deps)
	}

	// Build scene and confirm caller's input doc is not mutated.
	built, err := sceneformat.Build(doc, assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(doc.Layers[0].Objects) != 0 || len(doc.Connections) != 0 {
		t.Fatalf("Build mutated caller's input SceneDoc")
	}

	// Initial scene tile at col=1, row=0 must be instanced as "props/1_0" with children "props/1_0/trigger" and "props/1_0/flame".
	root := built.Object("props/1_0")
	if root == nil {
		t.Fatalf("expected scene tile object props/1_0; objects=%v", built.Objects)
	}
	if root.World.Tx != 26 || root.World.Ty != 20 {
		t.Fatalf("props/1_0 world pos = (%v, %v), want (26, 20) (offset 10,20 + tile 16,0)", root.World.Tx, root.World.Ty)
	}
	flame := built.Object("props/1_0/flame")
	if flame == nil || flame.Sprite == nil || flame.World.Tx != 34 || flame.World.Ty != 24 {
		t.Fatalf("props/1_0/flame = %+v", flame)
	}
	if built.Lights2D == nil || len(built.Lights2D.Lights) != 1 {
		t.Fatalf("Lights2D = %+v, want 1 torch light", built.Lights2D)
	}
	if built.Lights2D.Lights[0].X != 34 || built.Lights2D.Lights[0].Y != 24 {
		t.Fatalf("torch light pos = (%v, %v), want (34, 24)", built.Lights2D.Lights[0].X, built.Lights2D.Lights[0].Y)
	}

	// Wire ECS entities & Signals connections and verify initial torch connection fires.
	reg := sceneformat.Lights2DComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name:   "trigger",
		Events: []sceneformat.Event{{Name: "ignited"}},
	})
	var litIDs []string
	reg.MustRegister(sceneformat.ComponentType{
		Name: "lamp",
		Handlers: []sceneformat.Handler{{
			Name: "lightUp",
			Func: func(c sceneformat.Call) {
				litIDs = append(litIDs, c.Target.ID)
			},
		}},
	})
	world := entities.NewWorld()
	spawned, sig, err := sceneformat.SpawnConnected(built.Doc, world, reg, nil)
	if err != nil {
		t.Fatalf("SpawnConnected: %v", err)
	}
	built.Signals = sig
	if _, ok := spawned["props/1_0/flame"]; !ok {
		t.Fatalf("SpawnConnected did not spawn props/1_0/flame")
	}
	if err := sig.Emit("props/1_0/trigger", "ignited", nil); err != nil {
		t.Fatalf("Emit on initial scene tile: %v", err)
	}
	sig.Flush()
	if !reflect.DeepEqual(litIDs, []string{"props/1_0/flame"}) {
		t.Fatalf("litIDs = %v, want [props/1_0/flame]", litIDs)
	}

	// Runtime SetTile adds a new torch scene tile at (2, 1) -> GID = 1 + 200 = 201!
	m := built.Layer("world").Map
	m.SetTile(0, 2, 1, 201)
	if err := built.LastSceneTileError(); err != nil {
		t.Fatalf("LastSceneTileError after SetTile add: %v", err)
	}
	torch2 := built.Object("props/2_1")
	if torch2 == nil || torch2.World.Tx != 42 || torch2.World.Ty != 36 {
		t.Fatalf("props/2_1 after SetTile = %+v, want pos (42, 36)", torch2)
	}
	if len(built.Lights2D.Lights) != 2 {
		t.Fatalf("lights count after SetTile add = %d, want 2", len(built.Lights2D.Lights))
	}
	// Newly added scene tile's connection must be live in Signals immediately!
	if err := sig.Emit("props/2_1/trigger", "ignited", nil); err != nil {
		t.Fatalf("Emit on runtime-added scene tile: %v", err)
	}
	sig.Flush()
	if !reflect.DeepEqual(litIDs, []string{"props/1_0/flame", "props/2_1/flame"}) {
		t.Fatalf("litIDs after runtime add = %v", litIDs)
	}

	// Runtime SetTile replaces torch at (2, 1) with chest (local ID 201 -> GID 202).
	m.SetTile(0, 2, 1, 202)
	if err := built.LastSceneTileError(); err != nil {
		t.Fatalf("LastSceneTileError after SetTile replace: %v", err)
	}
	if built.Object("props/2_1/flame") != nil {
		t.Fatal("old torch child props/2_1/flame still exists after replace")
	}
	if built.Object("props/2_1/box") == nil {
		t.Fatal("new chest child props/2_1/box missing after replace")
	}
	if len(built.Lights2D.Lights) != 1 {
		t.Fatalf("lights count after replace with chest = %d, want 1", len(built.Lights2D.Lights))
	}

	// Runtime SetTile removes initial torch at (1, 0) by setting tile to 0 (empty).
	m.SetTile(0, 1, 0, 0)
	if built.Object("props/1_0") != nil || built.Object("props/1_0/flame") != nil {
		t.Fatal("props/1_0 was not removed on SetTile(..., 0)")
	}
	if built.Lights2D != nil && len(built.Lights2D.Lights) != 0 {
		t.Fatalf("lights count after removing last torch = %d, want 0", len(built.Lights2D.Lights))
	}
	if _, ok := sig.Entity("props/1_0/flame"); ok {
		t.Fatal("props/1_0/flame still registered in Signals after SetTile removal")
	}
}

func TestAlternativeTilesTintAndZInterleavingInBuiltScene(t *testing.T) {
	atlas := &sprite.Atlas{
		Image: core.ImageSource{URI: "atlas:chars.png"},
		Frames: map[string]sprite.Frame{
			"hero":  {Name: "hero", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
			"badge": {Name: "badge", X: 16, Y: 0, W: 8, H: 8, Width: 8, Height: 8},
		},
	}
	tilesetYAML := `version: 2
name: arch
tileWidth: 16
tileHeight: 16
image: tiles/arch.png
columns: 2
tileCount: 2
tiles:
  - id: 0
    alternatives:
      - alt: 1
        tint: "#80c0ff"
        z: 1
`
	sceneYAML := `version: 4
virtualWidth: 32
virtualHeight: 16
modulate: "#808080"
layers:
  - name: world
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 2
      height: 1
      tilesetFile: tilesets/arch.tileset.yaml
      tileLayers:
        - name: ground
          rows:
            - "0 0a1"
    objects:
      - id: hero
        x: 8
        y: 0
        z: 0
        sprite: {atlas: chars, frame: hero}
      - id: badge
        x: 8
        y: 0
        z: 2
        sprite: {atlas: chars, frame: badge}
`
	fsys := fstest.MapFS{
		"tilesets/arch.tileset.yaml": {Data: []byte(tilesetYAML)},
	}
	assets := sceneformat.FSAssets{
		FS:      fsys,
		Atlases: sceneformat.AtlasMap{"chars": atlas},
	}
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(doc, assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.DrawAllTiles = true

	var d core.Drawing
	built.Draw(&d)

	type imgOp struct {
		uri   string
		x     float32
		color core.Color
	}
	var ops []imgOp
	for i := range d.Ops {
		op := &d.Ops[i]
		if op.Kind == core.DrawImage {
			var uri string
			if img := d.Image(op); img != nil {
				uri = img.URI
			}
			ops = append(ops, imgOp{uri: uri, x: op.X, color: op.Color})
		}
	}
	if len(ops) != 4 {
		t.Fatalf("got %d draw ops, want 4 (tile z=0, hero z=0, alt tile z=1, badge z=2); ops=%+v", len(ops), ops)
	}
	// Order: base tile (z=0, x=0) -> hero (z=0, x=8) -> alt tile (z=1, x=16, tint=#406080ff) -> badge (z=2, x=8)
	if ops[0].uri != "tiles/arch.png" || ops[0].x != 0 {
		t.Fatalf("op[0] = %+v, want base tile at x=0", ops[0])
	}
	if ops[1].uri != "atlas:chars.png" || ops[1].x != 8 {
		t.Fatalf("op[1] = %+v, want hero sprite at x=8", ops[1])
	}
	// Modulate #808080 * alt tint #80c0ff = #406080ff
	if ops[2].uri != "tiles/arch.png" || ops[2].x != 16 || ops[2].color != core.Color(0x406080ff) {
		t.Fatalf("op[2] = %+v, want alt tile at x=16 with composed tint 0x406080ff", ops[2])
	}
	if ops[3].uri != "atlas:chars.png" || ops[3].x != 8 {
		t.Fatalf("op[3] = %+v, want badge sprite at x=8", ops[3])
	}
}

func TestLayeredTilemapInvalidAlternativeFailsBuild(t *testing.T) {
	tilesetYAML := `version: 2
tileWidth: 16
tileHeight: 16
image: tiles/arch.png
columns: 2
tileCount: 2
`
	sceneYAML := `version: 4
layers:
  - name: world
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 1
      height: 1
      tilesetFile: tilesets/arch.tileset.yaml
      tileLayers:
        - name: ground
          rows:
            - "0a9"
`
	fsys := fstest.MapFS{"tilesets/arch.tileset.yaml": {Data: []byte(tilesetYAML)}}
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, err := sceneformat.Build(doc, sceneformat.FSAssets{FS: fsys}); err == nil || !strings.Contains(err.Error(), "alternative 9") {
		t.Fatalf("Build error = %v, want missing alternative 9", err)
	}
}

func TestSceneTileFlipTransformsMatchD4(t *testing.T) {
	tilesetYAML := `version: 2
tileWidth: 16
tileHeight: 8
scenes:
  - {id: 0, scene: scenes/prop.scene.yaml}
`
	propSceneYAML := `version: 4
layers:
  - name: main
    objects:
      - id: marker
        x: 2
        y: 3
`
	// Non-square 16x8 tile cell at col=0..7, row=0 with all 8 D4 orientations.
	// Local point (2, 3) relative to cell top-left (tx, ty) maps under tilemap.flipMatrix(flags, tx, ty, 16, 8):
	//   none: (tx+2, ty+3)
	//   h:    (tx+14, ty+3)
	//   v:    (tx+2, ty+5)
	//   hv:   (tx+14, ty+5)
	//   d:    (tx+7, ty-2)   [e=4, f=-4, x'=y+4=7, y'=x-4=-2]
	//   hd:   (tx+9, ty-2)   [e=12, f=-4, x'=-y+12=9, y'=x-4=-2]
	//   vd:   (tx+7, ty+10)  [e=4, f=12, x'=y+4=7, y'=-x+12=10]
	//   hvd:  (tx+9, ty+10)  [e=12, f=12, x'=-y+12=9, y'=-x+12=10]
	levelYAML := `version: 4
layers:
  - name: world
    tilemap:
      tileWidth: 16
      tileHeight: 8
      width: 8
      height: 1
      tilesetFile: tilesets/props.tileset.yaml
      tileLayers:
        - name: props
          rows:
            - "0 0h 0v 0hv 0d 0hd 0vd 0hvd"
`
	fsys := fstest.MapFS{
		"tilesets/props.tileset.yaml": {Data: []byte(tilesetYAML)},
		"scenes/prop.scene.yaml":      {Data: []byte(propSceneYAML)},
	}
	doc, err := sceneformat.Parse([]byte(levelYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(doc, sceneformat.FSAssets{FS: fsys})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	want := []struct {
		col int
		x   float32
		y   float32
	}{
		{0, 0*16 + 2, 3},
		{1, 1*16 + 14, 3},
		{2, 2*16 + 2, 5},
		{3, 3*16 + 14, 5},
		{4, 4*16 + 7, -2},
		{5, 5*16 + 9, -2},
		{6, 6*16 + 7, 10},
		{7, 7*16 + 9, 10},
	}
	for _, w := range want {
		id := "props/" + string(rune('0'+w.col)) + "_0/marker"
		bo := built.Object(id)
		if bo == nil {
			t.Fatalf("missing %s", id)
		}
		if math.Abs(float64(bo.World.Tx-w.x)) > 1e-3 || math.Abs(float64(bo.World.Ty-w.y)) > 1e-3 {
			t.Errorf("%s world = (%v, %v), want (%v, %v)", id, bo.World.Tx, bo.World.Ty, w.x, w.y)
		}
	}
}

func TestSceneTileSetTileDeferredDuringStepDeduplicated(t *testing.T) {
	tilesetYAML := `version: 2
tileWidth: 16
tileHeight: 16
scenes:
  - {id: 0, scene: scenes/torch.scene.yaml}
  - {id: 1, scene: scenes/chest.scene.yaml}
`
	torchYAML := `version: 4
layers:
  - name: main
    objects:
      - id: flame
        x: 4
        y: 4
`
	chestYAML := `version: 4
layers:
  - name: main
    objects:
      - id: box
        x: 8
        y: 8
`
	levelYAML := `version: 4
virtualWidth: 64
virtualHeight: 64
layers:
  - name: world
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 2
      height: 1
      tilesetFile: tilesets/props.tileset.yaml
      tileLayers:
        - name: props
          rows:
            - "0 ."
    objects:
      - id: watcher
        x: 16
        y: 16
        components:
          on_screen: {width: 8, height: 8}
`
	fsys := fstest.MapFS{
		"tilesets/props.tileset.yaml": {Data: []byte(tilesetYAML)},
		"scenes/torch.scene.yaml":     {Data: []byte(torchYAML)},
		"scenes/chest.scene.yaml":     {Data: []byte(chestYAML)},
	}
	doc, err := sceneformat.Parse([]byte(levelYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(doc, sceneformat.FSAssets{FS: fsys})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	m := built.Layer("world").Map
	if len(built.Notifiers) != 1 {
		t.Fatalf("notifiers = %d, want 1", len(built.Notifiers))
	}
	built.Notifiers[0].OnEnter = func() {
		// Replace cell (0,0) with chest, clear it, place torch, then replace with chest again during one Update.
		m.SetTile(0, 0, 0, 2)
		m.SetTile(0, 0, 0, 0)
		m.SetTile(0, 0, 0, 1)
		m.SetTile(0, 0, 0, 2)
		// Place and re-place torch at cell (1,0) multiple times during the same Update.
		m.SetTile(0, 1, 0, 1)
		m.SetTile(0, 1, 0, 0)
		m.SetTile(0, 1, 0, 1)
	}
	built.Update(16 * time.Millisecond)

	if err := built.LastSceneTileError(); err != nil {
		t.Fatalf("LastSceneTileError after deferred SetTile sequence: %v", err)
	}
	if built.Object("props/0_0/flame") != nil || built.Object("props/0_0/box") == nil {
		t.Fatalf("props/0_0 should hold chest (box), got flame=%v box=%v", built.Object("props/0_0/flame"), built.Object("props/0_0/box"))
	}
	if built.Object("props/1_0/flame") == nil {
		t.Fatal("props/1_0/flame missing after deferred SetTile sequence")
	}
}

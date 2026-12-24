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
	"github.com/nsgo-dev/nsgo-game/pkg/save"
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
		if !(math.Abs(float64(bo.World.Tx-w.x)) <= 1e-3) || !(math.Abs(float64(bo.World.Ty-w.y)) <= 1e-3) {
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

func TestSceneTileAlignOffsetOverridesAndAlternatives(t *testing.T) {
	atlas := &sprite.Atlas{
		Image: core.ImageSource{URI: "atlas:props.png"},
		Frames: map[string]sprite.Frame{
			"torch": {Name: "torch", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
			"chest": {Name: "chest", X: 16, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
		},
	}
	tilesetYAML := `version: 2
name: dungeon
tileWidth: 16
tileHeight: 16
scenes:
  - id: 0
    scene: scenes/torch.scene.yaml
    align: center
    offsetX: 2
    offsetY: -3
    overrides:
      flame:
        name: blue_torch
        properties:
          intensityScale: 2.0
        components:
          light2d:
            radius: 96
  - id: 1
    scene: scenes/chest.scene.yaml
    align: bottomCenter
    offsetX: 1
    offsetY: -2
tiles:
  - id: 0
    alternatives:
      - alt: 1
        flipH: true
        tint: "#4080c0"
        z: 5
        textureOriginX: 4
        textureOriginY: 6
      - alt: 2
        tint: "#ff0000"
        z: -2
`
	torchSceneYAML := `version: 4
name: torch
layers:
  - name: main
    objects:
      - id: flame
        x: 2
        y: -4
        z: 1
        sprite: {atlas: props, frame: torch}
        components:
          light2d:
            radius: 48
            color: "#ffaa44"
            intensity: 1.0
`
	chestSceneYAML := `version: 4
name: chest
layers:
  - name: main
    objects:
      - id: box
        x: 2
        y: -6
        sprite: {atlas: props, frame: chest}
`
	levelYAML := `version: 4
virtualWidth: 64
virtualHeight: 32
layers:
  - name: world
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 4
      height: 1
      tilesetFile: tilesets/dungeon.tileset.yaml
      tileLayers:
        - name: props
          rows:
            - "0 0a1 1 1h"
`
	fsys := fstest.MapFS{
		"tilesets/dungeon.tileset.yaml": {Data: []byte(tilesetYAML)},
		"scenes/torch.scene.yaml":       {Data: []byte(torchSceneYAML)},
		"scenes/chest.scene.yaml":       {Data: []byte(chestSceneYAML)},
	}
	assets := sceneformat.FSAssets{
		FS:      fsys,
		Atlases: sceneformat.AtlasMap{"props": atlas},
	}
	doc, err := sceneformat.Parse([]byte(levelYAML))
	if err != nil {
		t.Fatalf("Parse level: %v", err)
	}
	built, err := sceneformat.Build(doc, assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Cell (0,0): center align (8,8) + offset (2,-3) => root at (10, 5), flame at (12, 1).
	root0 := built.Object("props/0_0")
	flame0 := built.Object("props/0_0/flame")
	if root0 == nil || flame0 == nil {
		t.Fatalf("missing props/0_0 or flame")
	}
	if root0.World.Tx != 10 || root0.World.Ty != 5 {
		t.Fatalf("props/0_0 pos = (%v, %v), want (10, 5)", root0.World.Tx, root0.World.Ty)
	}
	if flame0.Doc.Name != "blue_torch" {
		t.Fatalf("override name = %q, want blue_torch", flame0.Doc.Name)
	}
	if v, ok := flame0.Doc.Properties["intensityScale"].(float64); !ok || v != 2.0 {
		t.Fatalf("override properties.intensityScale = %#v, want float64(2)", flame0.Doc.Properties["intensityScale"])
	}
	// Component override merged: radius became 96 while color "#ffaa44" was preserved.
	if built.Lights2D == nil || len(built.Lights2D.Lights) < 1 {
		t.Fatalf("Lights2D missing overridden torch light")
	}
	if built.Lights2D.Lights[0].Radius != 96 {
		t.Fatalf("light radius = %v, want 96", built.Lights2D.Lights[0].Radius)
	}
	lcomp := flame0.Doc.Components["light2d"].(map[string]any)
	if lcomp["color"] != "#ffaa44" {
		t.Fatalf("light2d color = %v, want preserved #ffaa44", lcomp["color"])
	}

	// Cell (1,0): 0a1 => center align (16+8=24, 8) + offset (2,-3) + alt texOrigin (4,6) => root at (30, 11),
	// flipped horizontally about cell center (sx=-1) so flame local (2,-4) lands at (30-2, 11-4) = (28, 7),
	// modulate = #4080c0ff, Z = 1 + 5 = 6!
	root1 := built.Object("props/1_0")
	flame1 := built.Object("props/1_0/flame")
	if root1 == nil || flame1 == nil {
		t.Fatalf("missing props/1_0 or flame")
	}
	if !(math.Abs(float64(root1.World.Tx-30)) <= 1e-3) || !(math.Abs(float64(root1.World.Ty-11)) <= 1e-3) {
		t.Fatalf("props/1_0 pos = (%v, %v), want (30, 11)", root1.World.Tx, root1.World.Ty)
	}
	if !(math.Abs(float64(flame1.World.Tx-28)) <= 1e-3) || !(math.Abs(float64(flame1.World.Ty-7)) <= 1e-3) {
		t.Fatalf("props/1_0/flame flipped pos = (%v, %v), want (28, 7)", flame1.World.Tx, flame1.World.Ty)
	}
	// Lights2D for flipped alt=1 torch at (1,0) must also be built at the flipped world position (28, 7).
	if len(built.Lights2D.Lights) < 2 {
		t.Fatalf("Lights2D count = %d, want >= 2", len(built.Lights2D.Lights))
	}
	if !(math.Abs(float64(built.Lights2D.Lights[1].X-28)) <= 1e-3) || !(math.Abs(float64(built.Lights2D.Lights[1].Y-7)) <= 1e-3) {
		t.Fatalf("flipped torch Lights2D[1] pos = (%v, %v), want (28, 7)", built.Lights2D.Lights[1].X, built.Lights2D.Lights[1].Y)
	}
	if flame1.WorldModulate != core.Color(0x4080c0ff) || flame1.Sprite.Tint != core.Color(0x4080c0ff) {
		t.Fatalf("props/1_0/flame modulate/tint = (%#x, %#x), want 0x4080c0ff", flame1.WorldModulate, flame1.Sprite.Tint)
	}
	if flame1.Doc.Z != 6 || flame1.Sprite.Z != 6 {
		t.Fatalf("props/1_0/flame Z = (%d, %d), want 6", flame1.Doc.Z, flame1.Sprite.Z)
	}

	// Cell (2,0): bottomCenter align (32+8=40, 16) + offset (1,-2) => root at (41, 14), box at (43, 8).
	box2 := built.Object("props/2_0/box")
	if box2 == nil || !(math.Abs(float64(box2.World.Tx-43)) <= 1e-3) || !(math.Abs(float64(box2.World.Ty-8)) <= 1e-3) {
		t.Fatalf("props/2_0/box = %+v, want pos (43, 8)", box2)
	}

	// Cell (3,0): 1h => bottomCenter align flipped horizontally: root stays at (48+8+1=57, 16-2=14) with sx=-1,
	// so box local (2,-6) maps to (57-2, 14-6) = (55, 8).
	box3 := built.Object("props/3_0/box")
	if box3 == nil || !(math.Abs(float64(box3.World.Tx-55)) <= 1e-3) || !(math.Abs(float64(box3.World.Ty-8)) <= 1e-3) {
		t.Fatalf("props/3_0/box flipped = %+v, want pos (55, 8)", box3)
	}

	// Runtime SetTileAlt updates cell (0,0) from Alt=0 to Alt=2 (tint #ff0000, z=-2 => flame Z=-1).
	m := built.Layer("world").Map
	m.SetTileAlt(0, 0, 0, 1, 2)
	if err := built.LastSceneTileError(); err != nil {
		t.Fatalf("LastSceneTileError after SetTileAlt: %v", err)
	}
	flame0After := built.Object("props/0_0/flame")
	if flame0After == nil || flame0After.WorldModulate != core.Color(0xff0000ff) || flame0After.Sprite.Z != -1 {
		t.Fatalf("props/0_0/flame after SetTileAlt(alt=2) = %+v, want tint 0xff0000ff and Z=-1", flame0After)
	}

	// Invalid override targeting unknown object fails Build with clear error.
	badTileset := `version: 2
tileWidth: 16
tileHeight: 16
scenes:
  - id: 0
    scene: scenes/chest.scene.yaml
    overrides:
      nonexistent:
        name: bad
`
	badFS := fstest.MapFS{
		"tilesets/dungeon.tileset.yaml": {Data: []byte(badTileset)},
		"scenes/chest.scene.yaml":       {Data: []byte(chestSceneYAML)},
	}
	badLevel := `version: 4
layers:
  - name: world
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 1
      height: 1
      tilesetFile: tilesets/dungeon.tileset.yaml
      tileLayers:
        - name: props
          rows:
            - "0"
`
	badDoc, err := sceneformat.Parse([]byte(badLevel))
	if err != nil {
		t.Fatalf("Parse badLevel: %v", err)
	}
	if _, err := sceneformat.Build(badDoc, sceneformat.FSAssets{FS: badFS, Atlases: sceneformat.AtlasMap{"props": atlas}}); err == nil || !strings.Contains(err.Error(), `unknown object "nonexistent"`) {
		t.Fatalf("Build with unknown override target = %v, want unknown object error", err)
	}
}

func TestStreamedSceneTilePersistenceAcrossChunks(t *testing.T) {
	atlas := &sprite.Atlas{
		Image: core.ImageSource{URI: "atlas:world.png"},
		Frames: map[string]sprite.Frame{
			"chest": {Name: "chest", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
			"enemy": {Name: "enemy", X: 16, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
			"crate": {Name: "crate", X: 32, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
		},
	}
	tilesetYAML := `version: 2
name: world_props
tileWidth: 16
tileHeight: 16
scenes:
  - id: 0
    scene: scenes/chest.scene.yaml
    align: center
  - id: 1
    scene: scenes/enemy.scene.yaml
  - id: 2
    scene: scenes/crate.scene.yaml
tiles:
  - id: 0
    alternatives:
      - alt: 1
        tint: "#ffd700"
        z: 4
`
	chestYAML := `version: 4
name: chest
layers:
  - name: main
    objects:
      - id: box
        x: 0
        y: 0
        sprite: {atlas: world, frame: chest}
        components:
          chest:
            opened: false
            gold: 50
`
	enemyYAML := `version: 4
name: enemy
layers:
  - name: main
    objects:
      - id: goblin
        x: 4
        y: 4
        sprite: {atlas: world, frame: enemy}
`
	crateYAML := `version: 4
name: crate
layers:
  - name: main
    objects:
      - id: lid
        x: 0
        y: 0
        sprite: {atlas: world, frame: crate}
      - id: base
        x: 0
        y: 8
        sprite: {atlas: world, frame: crate}
`
	levelYAML := `version: 4
name: overworld
virtualWidth: 256
virtualHeight: 256
layers:
  - name: world
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 1
      height: 1
      tilesetFile: tilesets/world_props.tileset.yaml
      tileLayers:
        - name: props
          rows:
            - "."
`
	fsys := fstest.MapFS{
		"tilesets/world_props.tileset.yaml": {Data: []byte(tilesetYAML)},
		"scenes/chest.scene.yaml":           {Data: []byte(chestYAML)},
		"scenes/enemy.scene.yaml":           {Data: []byte(enemyYAML)},
		"scenes/crate.scene.yaml":           {Data: []byte(crateYAML)},
	}
	assets := sceneformat.FSAssets{
		FS:      fsys,
		Atlases: sceneformat.AtlasMap{"world": atlas},
	}
	doc, err := sceneformat.Parse([]byte(levelYAML))
	if err != nil {
		t.Fatalf("Parse level: %v", err)
	}

	persist := save.NewPersistence()
	built, err := sceneformat.BuildWithPersistence(doc, assets, persist, "scenes/overworld.scene.yaml")
	if err != nil {
		t.Fatalf("BuildWithPersistence: %v", err)
	}

	// Replace layer 0 with a sparse chunked layer (keeping the map and its OnTileChange hook intact).
	m := built.Layer("world").Map
	m.Infinite = true
	m.Layers[0] = tilemap.NewChunkedTileLayer("props", 4)

	// Wire ECS world + ComponentRegistry + Signals.
	reg := sceneformat.NewComponentRegistry()
	var spawnedOpened []bool
	reg.MustRegister(sceneformat.ComponentType{
		Name: "chest",
		Fields: []sceneformat.Field{
			{Name: "opened", Kind: sceneformat.FieldBool},
			{Name: "gold", Kind: sceneformat.FieldInt},
		},
		Spawn: func(_ *entities.World, _ entities.Entity, fields map[string]any) error {
			b, _ := fields["opened"].(bool)
			spawnedOpened = append(spawnedOpened, b)
			return nil
		},
	})
	world := entities.NewWorld()
	_, sig, err := sceneformat.SpawnConnected(built.Doc, world, reg, nil)
	if err != nil {
		t.Fatalf("SpawnConnected: %v", err)
	}
	built.Signals = sig

	// Stream in chunk (-1, -1) (cols -4..-1, rows -4..-1) with:
	//   (-4, -4): chest with Alt=1 (GID=1, Alt=1)
	//   (-3, -4): enemy (GID=2)
	//   (-2, -4): crate (GID=3)
	coord := tilemap.ChunkCoord{X: -1, Y: -1}
	ch := tilemap.NewChunk(coord, 4)
	ch.SetTileAlt(0, 0, 1, 1) // (-4, -4): golden chest alt=1
	ch.SetTile(1, 0, 2)       // (-3, -4): enemy
	ch.SetTile(2, 0, 3)       // (-2, -4): crate (lid + base)
	if err := m.PutChunk(0, ch); err != nil {
		t.Fatalf("PutChunk: %v", err)
	}
	if err := built.LastSceneTileError(); err != nil {
		t.Fatalf("LastSceneTileError on initial PutChunk: %v", err)
	}

	// Verify all three scene tiles spawned with expected initial state and alt=1 on chest.
	chestBox := built.Object("props/-4_-4/box")
	if chestBox == nil {
		t.Fatal("chest props/-4_-4/box did not spawn")
	}
	if chestBox.WorldModulate != core.Color(0xffd700ff) || chestBox.Sprite.Z != 4 {
		t.Fatalf("golden chest alt=1 modulate/Z = (%#x, %d), want (0xffd700ff, 4)", chestBox.WorldModulate, chestBox.Sprite.Z)
	}
	if len(spawnedOpened) != 1 || spawnedOpened[0] {
		t.Fatalf("initial chest Spawn opened = %v, want [false]", spawnedOpened)
	}
	if built.Object("props/-3_-4/goblin") == nil || built.Object("props/-2_-4/lid") == nil || built.Object("props/-2_-4/base") == nil {
		t.Fatal("enemy or crate children missing after initial PutChunk")
	}

	// Mutate runtime state:
	// 1. Open chest (component override) + set self switch.
	chestBox.Doc.Components["chest"].(map[string]any)["opened"] = true
	persist.SetSwitch("scenes/overworld.scene.yaml", "props/-4_-4/box", "looted", true)
	// 2. Defeat enemy (free root).
	built.Free("props/-3_-4")
	// 3. Break crate lid (free single child), move crate base.
	built.Free("props/-2_-4/lid")
	crateBase := built.Object("props/-2_-4/base")
	crateBase.Doc.X = 12
	crateBase.Doc.Y = 20
	crateBase.Sync()

	// Verify mid-session CaptureSceneTileState records live edits before unload.
	built.CaptureSceneTileState()
	if !persist.IsDestroyed("scenes/overworld.scene.yaml", "props/-3_-4") {
		t.Fatal("CaptureSceneTileState did not mark freed enemy root destroyed")
	}

	// Unload chunk via RemoveChunk, serialize + deserialize through EncodeChunk/DecodeChunk, then reload via PutChunk.
	removed := m.RemoveChunk(0, coord)
	if removed == nil {
		t.Fatal("RemoveChunk returned nil")
	}
	if built.Object("props/-4_-4") != nil || built.Object("props/-2_-4") != nil {
		t.Fatal("scene tile instances were not freed on RemoveChunk")
	}
	raw, err := tilemap.EncodeChunk(removed, tilemap.ChunkFormatYAML)
	if err != nil {
		t.Fatalf("EncodeChunk: %v", err)
	}
	reloaded, err := tilemap.DecodeChunk(raw, tilemap.ChunkFormatYAML)
	if err != nil {
		t.Fatalf("DecodeChunk: %v", err)
	}

	// Reload cycle 1 and cycle 2 to ensure persistence is idempotent across multiple stream cycles.
	for cycle := 1; cycle <= 2; cycle++ {
		if err := m.PutChunk(0, reloaded.Clone()); err != nil {
			t.Fatalf("cycle %d PutChunk: %v", cycle, err)
		}
		if err := built.LastSceneTileError(); err != nil {
			t.Fatalf("cycle %d LastSceneTileError: %v", cycle, err)
		}

		// Defeated enemy must stay destroyed!
		if built.Object("props/-3_-4") != nil || built.Object("props/-3_-4/goblin") != nil {
			t.Fatalf("cycle %d: destroyed enemy respawned", cycle)
		}
		// Broken crate lid must stay destroyed, while crate base respawns at moved position (12, 20)!
		if built.Object("props/-2_-4/lid") != nil {
			t.Fatalf("cycle %d: destroyed crate lid respawned", cycle)
		}
		base2 := built.Object("props/-2_-4/base")
		if base2 == nil || base2.Doc.X != 12 || base2.Doc.Y != 20 {
			t.Fatalf("cycle %d: crate base = %+v, want (12, 20)", cycle, base2)
		}
		// Opened chest must respawn with alt=1 (gold tint, Z=4), opened=true, gold=50, and switch "looted"=true!
		box2 := built.Object("props/-4_-4/box")
		if box2 == nil {
			t.Fatalf("cycle %d: chest box did not respawn", cycle)
		}
		if box2.WorldModulate != core.Color(0xffd700ff) || box2.Sprite.Z != 4 {
			t.Fatalf("cycle %d: reloaded chest alt=1 lost modulate/Z: (%#x, %d)", cycle, box2.WorldModulate, box2.Sprite.Z)
		}
		cm := box2.Doc.Components["chest"].(map[string]any)
		if cm["opened"] != true || cm["gold"] != 50 {
			t.Fatalf("cycle %d: chest components = %+v, want opened=true gold=50", cycle, cm)
		}
		if !persist.Switch("scenes/overworld.scene.yaml", "props/-4_-4/box", "looted") {
			t.Fatalf("cycle %d: chest self switch lost", cycle)
		}
		if len(spawnedOpened) != cycle+1 || !spawnedOpened[cycle] {
			t.Fatalf("cycle %d: ComponentType.Spawn opened history = %v, want true at index %d", cycle, spawnedOpened, cycle)
		}

		if cycle == 1 {
			m.RemoveChunk(0, coord)
		}
	}
}

func TestSceneTileReviewRegressions(t *testing.T) {
	atlas := &sprite.Atlas{
		Image: core.ImageSource{URI: "atlas:reg.png"},
		Frames: map[string]sprite.Frame{
			"prop": {Name: "prop", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
		},
	}

	// 1. Initial BuildWithPersistence -> SpawnConnected -> ECS Destroy/SetLocal -> CaptureSceneTileState & clearing position override on return to orig.
	t.Run("initial_scene_tile_ecs_destroy_move_and_clear_override", func(t *testing.T) {
		tilesetYAML := `version: 2
tileWidth: 16
tileHeight: 16
scenes:
  - {id: 0, scene: scenes/enemy.scene.yaml}
  - {id: 1, scene: scenes/guard.scene.yaml}
`
		enemyYAML := `version: 4
layers:
  - name: main
    objects:
      - id: goblin
        x: 4
        y: 4
        sprite: {atlas: reg, frame: prop}
`
		guardYAML := `version: 4
layers:
  - name: main
    objects:
      - id: knight
        x: 4
        y: 4
        sprite: {atlas: reg, frame: prop}
`
		levelYAML := `version: 4
name: arena
layers:
  - name: world
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 2
      height: 1
      tilesetFile: tilesets/reg.tileset.yaml
      tileLayers:
        - name: props
          rows:
            - "0 1"
`
		fsys := fstest.MapFS{
			"tilesets/reg.tileset.yaml": {Data: []byte(tilesetYAML)},
			"scenes/enemy.scene.yaml":   {Data: []byte(enemyYAML)},
			"scenes/guard.scene.yaml":   {Data: []byte(guardYAML)},
		}
		assets := sceneformat.FSAssets{FS: fsys, Atlases: sceneformat.AtlasMap{"reg": atlas}}
		doc, err := sceneformat.Parse([]byte(levelYAML))
		if err != nil {
			t.Fatal(err)
		}
		persist := save.NewPersistence()
		built, err := sceneformat.BuildWithPersistence(doc, assets, persist, "scenes/arena.scene.yaml")
		if err != nil {
			t.Fatal(err)
		}
		world := entities.NewWorld()
		reg := sceneformat.NewComponentRegistry()
		_, sig, err := sceneformat.SpawnConnected(built.Doc, world, reg, nil)
		if err != nil {
			t.Fatal(err)
		}
		built.Signals = sig

		// Destroy initial enemy root in ECS world and move initial guard child in ECS world.
		enemyEnt, ok := sig.Entity("props/0_0")
		if !ok {
			t.Fatal("missing ECS entity for initial scene tile props/0_0")
		}
		guardEnt, ok := sig.Entity("props/1_0/knight")
		if !ok {
			t.Fatal("missing ECS entity for initial scene tile props/1_0/knight")
		}
		world.Destroy(enemyEnt)
		world.Hierarchy2D().SetLocal(guardEnt, entities.Transform2D{X: 40, Y: 55, ScaleX: 1, ScaleY: 1})

		built.CaptureSceneTileState()
		if !persist.IsDestroyed("scenes/arena.scene.yaml", "props/0_0") {
			t.Fatal("CaptureSceneTileState missed ECS world.Destroy on initial scene tile root")
		}
		gx, gy, ok := persist.Position("scenes/arena.scene.yaml", "props/1_0/knight")
		if !ok || gx != 40 || gy != 55 {
			t.Fatalf("CaptureSceneTileState guard pos = (%v, %v, %v), want (40, 55, true)", gx, gy, ok)
		}

		// Verify a fresh BuildWithPersistence honors both the destroyed enemy and moved guard.
		built2, err := sceneformat.BuildWithPersistence(doc, assets, persist, "scenes/arena.scene.yaml")
		if err != nil {
			t.Fatal(err)
		}
		if built2.Object("props/0_0") != nil {
			t.Fatal("BuildWithPersistence respawned ECS-destroyed initial enemy")
		}
		knight2 := built2.Object("props/1_0/knight")
		if knight2 == nil || knight2.Doc.X != 40 || knight2.Doc.Y != 55 {
			t.Fatalf("BuildWithPersistence guard = %+v, want (40, 55)", knight2)
		}

		// Unload dense tiles cleanly while guard is still alive (preserving (40,55)), then switch to chunked layer and PutChunk.
		m := built.Layer("world").Map
		m.SetTile(0, 0, 0, 0)
		m.SetTile(0, 1, 0, 0)
		m.Infinite = true
		m.Layers[0] = tilemap.NewChunkedTileLayer("props", 4)
		ch := tilemap.NewChunk(tilemap.ChunkCoord{X: 0, Y: 0}, 4)
		ch.SetTile(0, 0, 1) // enemy
		ch.SetTile(1, 0, 2) // guard
		if err := m.PutChunk(0, ch); err != nil {
			t.Fatal(err)
		}
		if built.Object("props/0_0") != nil {
			t.Fatal("destroyed initial enemy respawned on PutChunk")
		}
		knightBO := built.Object("props/1_0/knight")
		if knightBO == nil || knightBO.Doc.X != 40 || knightBO.Doc.Y != 55 {
			t.Fatalf("reloaded guard = %+v, want (40, 55)", knightBO)
		}
		// Move guard BACK to original position (4, 4) in ECS world; RemoveChunk must clear the persisted position override!
		knightEnt, ok := sig.Entity("props/1_0/knight")
		if !ok {
			t.Fatal("reloaded guard missing from Signals")
		}
		world.Hierarchy2D().SetLocal(knightEnt, entities.Transform2D{X: 4, Y: 4, ScaleX: 1, ScaleY: 1})
		m.RemoveChunk(0, tilemap.ChunkCoord{X: 0, Y: 0})
		if _, _, stillHas := persist.Position("scenes/arena.scene.yaml", "props/1_0/knight"); stillHas {
			t.Fatal("moving ECS entity back to orig did not clear persisted position override")
		}
	})

	// 2. Disambiguate object & persistence IDs across duplicate tile layer names and multiple tilemap BuiltLayers.
	t.Run("disambiguate_ids_across_duplicate_and_multi_map_layers", func(t *testing.T) {
		tilesetYAML := `version: 2
tileWidth: 16
tileHeight: 16
scenes:
  - {id: 0, scene: scenes/prop.scene.yaml}
`
		propYAML := `version: 4
layers:
  - name: main
    objects:
      - id: item
        x: 0
        y: 0
        sprite: {atlas: reg, frame: prop}
`
		multiMapYAML := `version: 4
name: multi
layers:
  - name: floorA
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 1
      height: 1
      tilesetFile: tilesets/reg.tileset.yaml
      tileLayers:
        - name: props
          rows: ["0"]
  - name: floorB
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 1
      height: 1
      tilesetFile: tilesets/reg.tileset.yaml
      tileLayers:
        - name: props
          rows: ["0"]
`
		fsys := fstest.MapFS{
			"tilesets/reg.tileset.yaml": {Data: []byte(tilesetYAML)},
			"scenes/prop.scene.yaml":    {Data: []byte(propYAML)},
		}
		assets := sceneformat.FSAssets{FS: fsys, Atlases: sceneformat.AtlasMap{"reg": atlas}}
		doc, err := sceneformat.Parse([]byte(multiMapYAML))
		if err != nil {
			t.Fatal(err)
		}
		built, err := sceneformat.Build(doc, assets)
		if err != nil {
			t.Fatalf("Build multi-map scene with same tileLayer name: %v", err)
		}
		if built.Object("floorA/props/0_0/item") == nil || built.Object("floorB/props/0_0/item") == nil {
			t.Fatalf("expected floorA/props/0_0/item and floorB/props/0_0/item; objects=%v", built.Objects)
		}

		// Two tile layers with duplicate names inside one tilemap (via runtime chunked layer) must not collide.
		m := built.Layer("floorA").Map
		m.Infinite = true
		m.Layers = []tilemap.TileLayer{
			tilemap.NewChunkedTileLayer("dup", 4),
			tilemap.NewChunkedTileLayer("dup", 4),
		}
		m.SetTile(0, 1, 0, 1)
		m.SetTile(1, 1, 0, 1)
		if err := built.LastSceneTileError(); err != nil {
			t.Fatalf("duplicate tile layer names caused scene tile error: %v", err)
		}
		if built.Object("floorA/dup#0/1_0/item") == nil || built.Object("floorA/dup#1/1_0/item") == nil {
			t.Fatalf("expected floorA/dup#0/1_0/item and floorA/dup#1/1_0/item")
		}
	})

	// 3. Flipped & hidden scene tile ECS Transform2D preserves ScaleX, ScaleY, and Hidden;
	//    internal FieldObject refs produce zero spurious persistence diffs;
	//    in-place distinct tile replacement does not inherit stale persistence.
	t.Run("ecs_scale_hidden_prefixed_baseline_and_replace_clears_persistence", func(t *testing.T) {
		tilesetYAML := `version: 2
tileWidth: 16
tileHeight: 16
scenes:
  - {id: 0, scene: scenes/linked.scene.yaml, align: center}
  - {id: 1, scene: scenes/other.scene.yaml}
`
		linkedYAML := `version: 4
layers:
  - name: main
    objects:
      - id: anchor
        x: 0
        y: 0
        sprite: {atlas: reg, frame: prop}
      - id: follower
        x: 2
        y: 0
        sprite: {atlas: reg, frame: prop}
        components:
          link:
            target: anchor
`
		otherYAML := `version: 4
layers:
  - name: main
    objects:
      - id: badge
        x: 0
        y: 0
        sprite: {atlas: reg, frame: prop}
`
		levelYAML := `version: 4
name: regtest
layers:
  - name: world
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 1
      height: 1
      tilesetFile: tilesets/reg.tileset.yaml
      tileLayers:
        - name: props
          rows: ["."]
`
		fsys := fstest.MapFS{
			"tilesets/reg.tileset.yaml": {Data: []byte(tilesetYAML)},
			"scenes/linked.scene.yaml":  {Data: []byte(linkedYAML)},
			"scenes/other.scene.yaml":   {Data: []byte(otherYAML)},
		}
		assets := sceneformat.FSAssets{FS: fsys, Atlases: sceneformat.AtlasMap{"reg": atlas}}
		doc, err := sceneformat.Parse([]byte(levelYAML))
		if err != nil {
			t.Fatal(err)
		}
		persist := save.NewPersistence()
		built, err := sceneformat.BuildWithPersistence(doc, assets, persist, "scenes/regtest.scene.yaml")
		if err != nil {
			t.Fatal(err)
		}
		reg := sceneformat.NewComponentRegistry()
		reg.MustRegister(sceneformat.ComponentType{
			Name:   "link",
			Fields: []sceneformat.Field{{Name: "target", Kind: sceneformat.FieldObject}},
		})
		world := entities.NewWorld()
		_, sig, err := sceneformat.SpawnConnected(built.Doc, world, reg, nil)
		if err != nil {
			t.Fatal(err)
		}
		built.Signals = sig

		m := built.Layer("world").Map
		m.Infinite = true
		hiddenLayer := tilemap.NewChunkedTileLayer("props", 4)
		hiddenLayer.Visible = false
		m.Layers[0] = hiddenLayer

		// Place flipped scene tile on hidden tile layer.
		m.SetTile(0, 0, 0, tilemap.FlipHorizontal|1)
		if err := built.LastSceneTileError(); err != nil {
			t.Fatalf("SetTile flipped on hidden layer: %v", err)
		}
		rootEnt, ok := sig.Entity("props/0_0")
		if !ok {
			t.Fatal("missing ECS entity for props/0_0")
		}
		tr, ok := entities.Get[entities.Transform2D](world, rootEnt)
		if !ok || tr == nil {
			t.Fatal("missing Transform2D on props/0_0")
		}
		if tr.ScaleX != -1 || tr.ScaleY != 1 || !tr.Hidden {
			t.Fatalf("ECS Transform2D for flipped+hidden scene tile = %+v, want ScaleX=-1 ScaleY=1 Hidden=true", *tr)
		}

		// Untouched scene tile with internal FieldObject ref ("anchor" -> "props/0_0/anchor") must produce ZERO persistence diff!
		built.CaptureSceneTileState()
		if got := persist.Scene("scenes/regtest.scene.yaml"); len(got) != 0 {
			t.Fatalf("untouched scene tile with internal FieldObject ref recorded spurious persistence: %+v", got)
		}
		m.RemoveChunk(0, tilemap.ChunkCoord{X: 0, Y: 0})
		if got := persist.Scene("scenes/regtest.scene.yaml"); len(got) != 0 {
			t.Fatalf("RemoveChunk on untouched scene tile recorded spurious persistence: %+v", got)
		}

		// Re-add tile A (GID 1), destroy it, unload so Destroyed=true is recorded, reload, then replace in-place with distinct tile B (GID 2).
		m.Layers[0].Visible = true
		m.SetTile(0, 0, 0, 1)
		built.Free("props/0_0")
		m.RemoveChunk(0, tilemap.ChunkCoord{X: 0, Y: 0})
		if !persist.IsDestroyed("scenes/regtest.scene.yaml", "props/0_0") {
			t.Fatal("expected props/0_0 marked destroyed after Free + RemoveChunk")
		}
		ch := tilemap.NewChunk(tilemap.ChunkCoord{X: 0, Y: 0}, 4)
		ch.SetTile(0, 0, 1)
		_ = m.PutChunk(0, ch)
		if built.Object("props/0_0") != nil {
			t.Fatal("destroyed tile A should stay absent on reload")
		}
		// Now replace cell (0,0) in-place with distinct tile B (GID 2): must clear A's stale persistence and spawn B!
		m.SetTile(0, 0, 0, 2)
		if err := built.LastSceneTileError(); err != nil {
			t.Fatalf("in-place replace error: %v", err)
		}
		if built.Object("props/0_0/badge") == nil {
			t.Fatal("in-place replacement with distinct tile B inherited A's destroyed persistence")
		}
		if persist.IsDestroyed("scenes/regtest.scene.yaml", "props/0_0") {
			t.Fatal("in-place replacement did not clear tile A's stale Destroyed state")
		}
	})
}

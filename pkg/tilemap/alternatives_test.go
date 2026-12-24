package tilemap_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func TestTilesetV2CustomDataScenesAndAlternativesRoundTrip(t *testing.T) {
	doc := loadTilesetDoc(t, "v2_scene_alt_customdata.tileset.yaml")
	if doc.Version != tilemap.TilesetCurrentVersion {
		t.Fatalf("version = %d, want %d", doc.Version, tilemap.TilesetCurrentVersion)
	}
	if !doc.HasTile(0) || !doc.HasTile(15) || doc.HasTile(16) || !doc.HasTile(200) || doc.HasTile(201) {
		t.Fatalf("HasTile mismatch for tileset with count 16 and scene 200")
	}
	if !doc.HasAlternative(12, 0) || !doc.HasAlternative(12, 1) || doc.HasAlternative(12, 2) || doc.HasAlternative(0, 1) {
		t.Fatalf("HasAlternative mismatch")
	}
	if st := doc.SceneTile(200); st == nil || st.Scene != "scenes/torch.scene.yaml" || st.DisplayFrame != "torch_icon" {
		t.Fatalf("SceneTile(200) = %+v", st)
	}

	enc1, err := tilemap.EncodeTileset(doc)
	if err != nil {
		t.Fatalf("EncodeTileset: %v", err)
	}
	// Verify zero defaults (0, 1.0, false) are preserved losslessly.
	for _, want := range []string{"default: 0\n", "default: 1.0\n", "default: false\n", "default: stone\n"} {
		if !bytes.Contains(enc1, []byte(want)) {
			t.Fatalf("encoded YAML missing %q:\n%s", want, enc1)
		}
	}
	reparsed, err := tilemap.ParseTileset(enc1)
	if err != nil {
		t.Fatalf("re-ParseTileset: %v", err)
	}
	enc2, err := tilemap.EncodeTileset(reparsed)
	if err != nil {
		t.Fatalf("re-EncodeTileset: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip changed bytes:\n--- first ---\n%s\n--- second ---\n%s", enc1, enc2)
	}

	// Clone isolation.
	cp := doc.Clone()
	*cp.CustomData[0].Default = 99
	cp.Tiles[0].Data["damage"] = 99
	cp.Tiles[0].Alternatives[0].Data["damage"] = 99
	if (*doc.CustomData[0].Default).(int) != 0 || doc.Tiles[0].Data["damage"].(int) != 2 || doc.Tiles[0].Alternatives[0].Data["damage"].(int) != 5 {
		t.Fatal("Clone mutated original TilesetDoc")
	}

	// Scene-only v2 tileset (no image or atlas).
	sceneOnlyYAML := []byte("version: 2\ntileWidth: 16\ntileHeight: 16\nscenes:\n  - id: 0\n    scene: scenes/torch.scene.yaml\n")
	sceneOnly, err := tilemap.ParseTileset(sceneOnlyYAML)
	if err != nil {
		t.Fatalf("ParseTileset scene-only: %v", err)
	}
	m := tilemap.New(2, 2, 16, 16)
	if _, err := m.AddTilesetDoc(sceneOnly, 1, tilemap.TilesetAssets{}); err != nil {
		t.Fatalf("AddTilesetDoc scene-only: %v", err)
	}
	if !m.HasSceneTiles() {
		t.Fatal("HasSceneTiles() = false for scene-only tileset")
	}
	if st, ok := m.SceneTile(1); !ok || st.Scene != "scenes/torch.scene.yaml" {
		t.Fatalf("SceneTile(1) = %+v, %v", st, ok)
	}
}

func TestTilesetV2CustomDataAndAlternativesValidationErrors(t *testing.T) {
	cases := []struct {
		name      string
		yaml      string
		wantField string
		wantSub   string
	}{
		{
			name:      "v1 refuses customData",
			yaml:      "version: 1\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ncustomData:\n  - {name: dmg, type: int}\n",
			wantField: "customData",
			wantSub:   "version 2",
		},
		{
			name:      "v1 refuses scenes",
			yaml:      "version: 1\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\nscenes:\n  - {id: 1, scene: scenes/a.scene.yaml}\n",
			wantField: "scenes",
			wantSub:   "version 2",
		},
		{
			name:      "v1 refuses tile data",
			yaml:      "version: 1\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ntiles:\n  - {id: 0, data: {}}\n",
			wantField: "tiles[0].data",
			wantSub:   "version 2",
		},
		{
			name:      "v1 refuses tile ySortOriginY",
			yaml:      "version: 1\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ntiles:\n  - {id: 0, ySortOriginY: 4}\n",
			wantField: "tiles[0].ySortOriginY",
			wantSub:   "version 2",
		},
		{
			name:      "v1 refuses tile alternatives",
			yaml:      "version: 1\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ntiles:\n  - {id: 0, alternatives: []}\n",
			wantField: "tiles[0].alternatives",
			wantSub:   "version 2",
		},
		{
			name:      "customData duplicate name",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ncustomData:\n  - {name: dmg, type: int}\n  - {name: dmg, type: int}\n",
			wantField: "customData[1].name",
			wantSub:   "duplicate customData",
		},
		{
			name:      "customData unknown type",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ncustomData:\n  - {name: dmg, type: color}\n",
			wantField: "customData[0].type",
			wantSub:   "unknown type",
		},
		{
			name:      "customData enum on int",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ncustomData:\n  - {name: dmg, type: int, enum: [a]}\n",
			wantField: "customData[0].enum",
			wantSub:   "only valid for string",
		},
		{
			name:      "customData default type mismatch",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ncustomData:\n  - {name: dmg, type: int, default: \"two\"}\n",
			wantField: "customData[0].default",
			wantSub:   "expects int",
		},
		{
			name:      "customData default outside enum",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ncustomData:\n  - {name: footstep, type: string, enum: [grass, stone], default: lava}\n",
			wantField: "customData[0].default",
			wantSub:   "not in enum",
		},
		{
			name:      "tile data unknown key",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ncustomData:\n  - {name: damage, type: int}\ntiles:\n  - id: 0\n    data: {damge: 1}\n",
			wantField: "tiles[0].data.damge",
			wantSub:   "unknown customData layer",
		},
		{
			name:      "tile data int receives string",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ncustomData:\n  - {name: damage, type: int}\ntiles:\n  - id: 0\n    data: {damage: \"high\"}\n",
			wantField: "tiles[0].data.damage",
			wantSub:   "expects int",
		},
		{
			name:      "tile data int receives float",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ncustomData:\n  - {name: damage, type: int}\ntiles:\n  - id: 0\n    data: {damage: 1.5}\n",
			wantField: "tiles[0].data.damage",
			wantSub:   "expects int",
		},
		{
			name:      "tile data float receives bool",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ncustomData:\n  - {name: speed, type: float}\ntiles:\n  - id: 0\n    data: {speed: true}\n",
			wantField: "tiles[0].data.speed",
			wantSub:   "expects float",
		},
		{
			name:      "tile data bool receives int",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ncustomData:\n  - {name: ice, type: bool}\ntiles:\n  - id: 0\n    data: {ice: 1}\n",
			wantField: "tiles[0].data.ice",
			wantSub:   "expects bool",
		},
		{
			name:      "tile data enum violation",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ncustomData:\n  - {name: footstep, type: string, enum: [grass, stone]}\ntiles:\n  - id: 0\n    data: {footstep: mud}\n",
			wantField: "tiles[0].data.footstep",
			wantSub:   "not in enum",
		},
		{
			name:      "scene tile collides with image tiles",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 2\ntileCount: 4\nscenes:\n  - {id: 3, scene: scenes/torch.scene.yaml}\n",
			wantField: "scenes[0].id",
			wantSub:   "collides",
		},
		{
			name:      "scene tile non-ascending IDs",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\nscenes:\n  - {id: 10, scene: scenes/a.scene.yaml}\n  - {id: 10, scene: scenes/b.scene.yaml}\n",
			wantField: "scenes[1].id",
			wantSub:   "comes after",
		},
		{
			name:      "scene tile bad path",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\nscenes:\n  - {id: 10, scene: ../outside.scene.yaml}\n",
			wantField: "scenes[0].scene",
			wantSub:   "relative to the project root",
		},
		{
			name:      "alternative non-positive alt",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ntiles:\n  - id: 0\n    alternatives:\n      - {alt: 0, z: 1}\n",
			wantField: "tiles[0].alternatives[0].alt",
			wantSub:   "non-positive alt",
		},
		{
			name:      "alternative non-ascending alt",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ntiles:\n  - id: 0\n    alternatives:\n      - {alt: 2}\n      - {alt: 1}\n",
			wantField: "tiles[0].alternatives[1].alt",
			wantSub:   "comes after alt",
		},
		{
			name:      "alternative invalid tint",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ntiles:\n  - id: 0\n    alternatives:\n      - {alt: 1, tint: \"#xyz\"}\n",
			wantField: "tiles[0].alternatives[0].tint",
			wantSub:   "#rrggbb",
		},
		{
			name:      "alternative data type mismatch",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\ncustomData:\n  - {name: damage, type: int}\ntiles:\n  - id: 0\n    alternatives:\n      - {alt: 1, data: {damage: \"bad\"}}\n",
			wantField: "tiles[0].alternatives[0].data.damage",
			wantSub:   "expects int",
		},
		{
			name:      "scene tile invalid align",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\nscenes:\n  - {id: 10, scene: scenes/a.scene.yaml, align: middleLeft}\n",
			wantField: "scenes[0].align",
			wantSub:   "unknown align",
		},
		{
			name:      "scene tile override empty object id",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\nscenes:\n  - id: 10\n    scene: scenes/a.scene.yaml\n    overrides:\n      \"\": {x: 1}\n",
			wantField: "scenes[0].overrides",
			wantSub:   "empty object ID",
		},
		{
			name:      "scene tile override nil mapping",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\nscenes:\n  - id: 10\n    scene: scenes/a.scene.yaml\n    overrides:\n      box: null\n",
			wantField: "scenes[0].overrides.box",
			wantSub:   "must be a mapping",
		},
		{
			name:      "scene tile alternative invalid tint",
			yaml:      "version: 2\ntileWidth: 16\ntileHeight: 16\nimage: a.png\ncolumns: 1\ntileCount: 1\nscenes:\n  - {id: 10, scene: scenes/a.scene.yaml}\ntiles:\n  - id: 10\n    alternatives:\n      - {alt: 1, tint: \"#bad\"}\n",
			wantField: "tiles[0].alternatives[0].tint",
			wantSub:   "#rrggbb",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tilemap.ParseTileset([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantSub)
			}
			var le *loaderr.Error
			if !errors.As(err, &le) {
				t.Fatalf("error %T is not *loaderr.Error: %v", err, err)
			}
			if le.Field != tc.wantField {
				t.Errorf("Field = %q, want %q (err: %v)", le.Field, tc.wantField, err)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.wantSub)
			}
			if le.Line <= 0 {
				t.Errorf("expected located Line > 0, got %d (err: %v)", le.Line, err)
			}
		})
	}
}

func TestCustomDataTypedGettersAndAlternativeOverrides(t *testing.T) {
	doc := loadTilesetDoc(t, "v2_scene_alt_customdata.tileset.yaml")
	m := tilemap.New(3, 1, 16, 16)
	if _, err := m.AddTilesetDoc(doc, 1, tilemap.TilesetAssets{}); err != nil {
		t.Fatalf("AddTilesetDoc: %v", err)
	}
	m.Layers = append(m.Layers, tilemap.NewTileLayer("ground", 3, 1, nil))
	m.SetTile(0, 0, 0, 1)        // tile 0 (uses defaults)
	m.SetTile(0, 1, 0, 13)       // tile 12 (damage=2, footstep=stone)
	m.SetTileAlt(0, 2, 0, 13, 1) // tile 12 alt 1 (damage=5, inherits footstep=stone)

	if dmg, ok := m.TileDataInt(1, "damage"); !ok || dmg != 0 {
		t.Fatalf("default damage = %d, %v; want 0, true", dmg, ok)
	}
	if spd, ok := m.TileDataFloat(1, "speedScale"); !ok || spd != 1.0 {
		t.Fatalf("default speedScale = %v, %v; want 1.0, true", spd, ok)
	}
	if slip, ok := m.TileDataBool(1, "slippery"); !ok || slip != false {
		t.Fatalf("default slippery = %v, %v; want false, true", slip, ok)
	}
	if step, ok := m.TileDataString(1, "footstep"); !ok || step != "stone" {
		t.Fatalf("default footstep = %q, %v; want stone, true", step, ok)
	}
	if dmg, ok := m.TileDataInt(13, "damage"); !ok || dmg != 2 {
		t.Fatalf("tile 12 damage = %d, %v; want 2, true", dmg, ok)
	}
	if v, ok := m.TileDataAt(0, 2, 0, "damage"); !ok || v != 5 {
		t.Fatalf("tile 12 alt 1 damage = %v, %v; want 5, true", v, ok)
	}
	if v, ok := m.TileDataAt(0, 2, 0, "footstep"); !ok || v != "stone" {
		t.Fatalf("tile 12 alt 1 inherited footstep = %v, %v; want stone, true", v, ok)
	}
	if layers := m.CustomDataLayers(); len(layers) != 4 || layers[0].Name != "damage" || layers[3].Name != "footstep" {
		t.Fatalf("CustomDataLayers = %+v", layers)
	}
	if cd, ok := m.CustomDataLayer("footstep"); !ok || len(cd.Enum) != 3 {
		t.Fatalf("CustomDataLayer(footstep) = %+v, %v", cd, ok)
	}
}

func TestAlternativesDrawFlipTintZAndYSortOrigin(t *testing.T) {
	yamlData := `version: 2
tileWidth: 16
tileHeight: 16
image: tiles/sheet.png
columns: 2
tileCount: 2
tiles:
  - id: 0
    ySortOriginY: -4
    alternatives:
      - alt: 1
        flipH: true
        tint: "#80c0ff"
        z: 1
        ySortOriginY: 20
        textureOriginX: 2
        textureOriginY: -3
      - alt: 2
        z: -1
        tint: "#ff0000"
      - alt: 3
        tint: "#00000000"
`
	doc, err := tilemap.ParseTileset([]byte(yamlData))
	if err != nil {
		t.Fatalf("ParseTileset: %v", err)
	}
	m := tilemap.New(4, 1, 16, 16)
	if _, err := m.AddTilesetDoc(doc, 1, tilemap.TilesetAssets{}); err != nil {
		t.Fatalf("AddTilesetDoc: %v", err)
	}
	l := tilemap.NewTileLayer("ground", 4, 1, nil)
	l.TintColor = core.Color(0x808080ff)
	l.Tinted = true
	m.Layers = append(m.Layers, l)

	// Cell (0,0): alt 1 (z=+1, flipH, tint #80c0ff, texOffset +2,-3)
	// Cell (1,0): base tile (z=0)
	// Cell (2,0): alt 2 (z=-1, tint #ff0000)
	// Cell (3,0): alt 3 (transparent tint #00000000 -> skipped)
	m.SetTileAlt(0, 0, 0, 1, 1)
	m.SetTile(0, 1, 0, 1)
	m.SetTileAlt(0, 2, 0, 1, 2)
	m.SetTileAlt(0, 3, 0, 1, 3)

	if !m.HasAltZ() {
		t.Fatal("HasAltZ() = false, want true")
	}
	zs := m.DistinctZs()
	if len(zs) != 3 || zs[0] != -1 || zs[1] != 0 || zs[2] != 1 {
		t.Fatalf("DistinctZs() = %v, want [-1 0 1]", zs)
	}

	var d core.Drawing
	m.Draw(&d, nil)

	type drawn struct {
		x, y  float32
		color core.Color
		xform bool
	}
	var ops []drawn
	inTransform := false
	for _, op := range d.Ops {
		switch op.Kind {
		case core.DrawTransform:
			inTransform = true
		case core.DrawRestore:
			inTransform = false
		case core.DrawImage:
			ops = append(ops, drawn{x: op.X, y: op.Y, color: op.Color, xform: inTransform})
		}
	}
	if len(ops) != 3 {
		t.Fatalf("drew %d tiles, want 3 (alt 3 transparent skipped); ops=%+v", len(ops), ops)
	}
	// First drawn must be z=-1 at col 2 (x=32) with multiplied tint #808080ff * #ff0000ff = #800000ff.
	if ops[0].x != 32 || ops[0].color != core.Color(0x800000ff) || ops[0].xform {
		t.Fatalf("op[0] (z=-1) = %+v, want x=32 tint=0x800000ff unflipped", ops[0])
	}
	// Second drawn must be z=0 at col 1 (x=16) with layer tint #808080ff.
	if ops[1].x != 16 || ops[1].color != core.Color(0x808080ff) || ops[1].xform {
		t.Fatalf("op[1] (z=0) = %+v, want x=16 tint=0x808080ff unflipped", ops[1])
	}
	// Third drawn must be z=+1 at col 0 under flipH transform, with tint #808080ff * #80c0ffff.
	// r = (128*128+127)/255 = 64 (0x40), g = (128*192+127)/255 = 96 (0x60), b = (128*255+127)/255 = 128 (0x80)
	wantTint := core.Color(0x406080ff)
	if !ops[2].xform || ops[2].color != wantTint {
		t.Fatalf("op[2] (z=+1) = %+v, want flipH transform and tint %#08x", ops[2], uint32(wantTint))
	}

	// Verify flipH on alt 1 cancels flipH on the cell (D4 composition: flipH * flipH == identity).
	m.SetTileAlt(0, 0, 0, 1|tilemap.FlipHorizontal, 1)
	var dCancel core.Drawing
	m.DrawZ(&dCancel, nil, 1)
	sawTransform := false
	var drawX, drawY float32
	for _, op := range dCancel.Ops {
		if op.Kind == core.DrawTransform {
			sawTransform = true
		}
		if op.Kind == core.DrawImage {
			drawX, drawY = op.X, op.Y
		}
	}
	if sawTransform {
		t.Fatal("flipH on alt + flipH on cell should cancel to unflipped draw")
	}
	if drawX != 2 || drawY != -3 {
		t.Fatalf("texture origin offset draw pos = (%v, %v), want (2, -3)", drawX, drawY)
	}

	// Verify Y-sort origin ordering:
	// Place base tile 0 (ySortOriginY=-4 -> SortY = row1 bottom 32 - 4 = 28) at row 1,
	// and alt 1 (ySortOriginY=+20 -> SortY = row0 bottom 16 + 20 = 36) at row 0 (same Z=0 override test).
	mY := tilemap.New(1, 2, 16, 16)
	yamlYSort := `version: 2
tileWidth: 16
tileHeight: 16
image: tiles/sheet.png
columns: 1
tileCount: 1
tiles:
  - id: 0
    ySortOriginY: -4
    alternatives:
      - alt: 1
        ySortOriginY: 20
`
	docY, err := tilemap.ParseTileset([]byte(yamlYSort))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mY.AddTilesetDoc(docY, 1, tilemap.TilesetAssets{}); err != nil {
		t.Fatal(err)
	}
	yl := tilemap.NewTileLayer("ysort", 1, 2, nil)
	yl.YSort = true
	mY.Layers = append(mY.Layers, yl)
	mY.SetTileAlt(0, 0, 0, 1, 1) // row 0, bottom=16, +20 => SortY=36
	mY.SetTile(0, 0, 1, 1)       // row 1, bottom=32, -4  => SortY=28

	if got := mY.TileSortOriginY(1); got != -4 {
		t.Fatalf("TileSortOriginY(1) = %v, want -4", got)
	}
	if got := mY.TileCellSortOriginY(tilemap.TileCell{GID: 1, Alt: 1}); got != 20 {
		t.Fatalf("TileCellSortOriginY(alt 1) = %v, want 20", got)
	}
	tiles := mY.AppendYSortTiles(nil, &mY.Layers[0], nil)
	tilemap.SortYSortTiles(tiles)
	if len(tiles) != 2 || tiles[0].Row != 1 || tiles[0].SortY != 28 || tiles[1].Row != 0 || tiles[1].SortY != 36 {
		t.Fatalf("sorted YSortTiles = %+v, want row 1 (SortY=28) before row 0 (SortY=36)", tiles)
	}
}

func TestCacheStaticLayerBakesAlternativeTintFlipAndZ(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	doc, err := tilemap.ParseTileset([]byte(`version: 2
tileWidth: 16
tileHeight: 16
image: white.png
columns: 1
tileCount: 1
tiles:
  - id: 0
    alternatives:
      - alt: 1
        tint: "#4080c0"
`))
	if err != nil {
		t.Fatal(err)
	}
	m := tilemap.New(1, 1, 16, 16)
	if _, err := m.AddTilesetDoc(doc, 1, tilemap.TilesetAssets{
		Image: func(string) (core.ImageSource, error) {
			return core.ImageSource{Pixels: img, Size: core.Size{Width: 16, Height: 16}}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	m.Layers = append(m.Layers, tilemap.NewTileLayer("g", 1, 1, nil))
	m.SetTileAlt(0, 0, 0, 1, 1)
	rgba, _, err := m.CacheStaticLayer(0, nil)
	if err != nil {
		t.Fatalf("CacheStaticLayer: %v", err)
	}
	got := rgba.RGBAAt(8, 8)
	if !(math.Abs(float64(got.R)-0x40) <= 1) || !(math.Abs(float64(got.G)-0x80) <= 1) || !(math.Abs(float64(got.B)-0xc0) <= 1) || got.A != 255 {
		t.Fatalf("cached pixel = %+v, want ~{64 128 192 255}", got)
	}
}

func TestTileChangeHookOnSetTileAltAndFillRect(t *testing.T) {
	m := tilemap.New(3, 2, 16, 16)
	m.Layers = append(m.Layers, tilemap.NewTileLayer("g", 3, 2, nil))
	type ev struct {
		layer, col, row  int
		oldCell, newCell tilemap.TileCell
	}
	var got []ev
	m.OnTileChange(func(layerIndex, col, row int, oldCell, newCell tilemap.TileCell) {
		got = append(got, ev{layerIndex, col, row, oldCell, newCell})
	})

	m.SetTileAlt(0, 1, 0, 5, 2)
	m.SetTile(0, 1, 0, 5) // clears alt 2 -> 0
	m.SetTile(0, 1, 0, 0) // clears tile
	m.FillRect(0, 0, 1, 2, 1, 7)

	if len(got) != 5 {
		t.Fatalf("got %d events, want 5: %+v", len(got), got)
	}
	if got[0].newCell != (tilemap.TileCell{GID: 5, Alt: 2}) {
		t.Fatalf("ev[0] = %+v", got[0])
	}
	if got[1].oldCell != (tilemap.TileCell{GID: 5, Alt: 2}) || got[1].newCell != (tilemap.TileCell{GID: 5, Alt: 0}) {
		t.Fatalf("ev[1] = %+v", got[1])
	}
	if got[2].newCell != (tilemap.TileCell{}) {
		t.Fatalf("ev[2] = %+v", got[2])
	}
}

func TestDrawZUsesLayerFastPathWhenLayerHasNoAltZ(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	doc, err := tilemap.ParseTileset([]byte(`version: 2
tileWidth: 16
tileHeight: 16
image: tiles/sheet.png
columns: 1
tileCount: 1
tiles:
  - id: 0
    alternatives:
      - alt: 1
        z: 1
`))
	if err != nil {
		t.Fatal(err)
	}
	m := tilemap.New(1, 1, 16, 16)
	if _, err := m.AddTilesetDoc(doc, 1, tilemap.TilesetAssets{
		Image: func(string) (core.ImageSource, error) {
			return core.ImageSource{Pixels: img, Size: core.Size{Width: 16, Height: 16}}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	m.Layers = append(m.Layers,
		tilemap.NewTileLayer("base", 1, 1, []uint32{1}),
		tilemap.NewTileLayer("overlay", 1, 1, nil),
	)
	m.SetTileAlt(1, 0, 0, 1, 1)
	if _, _, err := m.CacheStaticLayer(0, nil); err != nil {
		t.Fatalf("CacheStaticLayer: %v", err)
	}
	var d0 core.Drawing
	m.DrawZ(&d0, nil, 0)
	if len(d0.Ops) != 1 || d0.Ops[0].Kind != core.DrawImage {
		t.Fatalf("DrawZ(0) ops = %+v, want single cached DrawImage", d0.Ops)
	}
	var d1 core.Drawing
	m.DrawZ(&d1, nil, 1)
	if len(d1.Ops) != 1 || d1.Ops[0].Kind != core.DrawImage {
		t.Fatalf("DrawZ(1) ops = %+v, want single alt DrawImage", d1.Ops)
	}
}

func TestSceneTileDocAlignOffsetOverridesAndAlternativesRoundTrip(t *testing.T) {
	raw := []byte(`version: 2
name: dungeon_props
tileWidth: 16
tileHeight: 16
scenes:
  - id: 0
    scene: scenes/chest.scene.yaml
    displayFrame: chest_icon
    align: bottomCenter
    offsetX: 2.5
    offsetY: -3
    overrides:
      box:
        name: gilded_chest
        properties:
          weight: 4.0
          loot: ruby
        components:
          chest:
            locked: true
            tier: 2
  - id: 1
    scene: scenes/torch.scene.yaml
    align: center
tiles:
  - id: 0
    alternatives:
      - alt: 1
        flipH: true
        tint: "#ff8844"
        z: 3
        textureOriginX: 2
        textureOriginY: -1
`)
	doc, err := tilemap.ParseTileset(raw)
	if err != nil {
		t.Fatalf("ParseTileset: %v", err)
	}
	if !doc.HasAlternative(0, 0) || !doc.HasAlternative(0, 1) || doc.HasAlternative(0, 2) {
		t.Fatalf("HasAlternative on scene tile 0 mismatch")
	}
	st0 := doc.SceneTile(0)
	if st0 == nil || st0.Align != tilemap.SceneTileAlignBottomCenter || st0.OffsetX != 2.5 || st0.OffsetY != -3 {
		t.Fatalf("SceneTile(0) = %+v", st0)
	}
	props, ok := st0.Overrides["box"]["properties"].(map[string]any)
	if !ok {
		t.Fatalf("overrides.box.properties missing: %+v", st0.Overrides)
	}
	if w, ok := props["weight"].(float64); !ok || w != 4.0 {
		t.Fatalf("overrides.box.properties.weight = %#v, want float64(4)", props["weight"])
	}

	enc1, err := tilemap.EncodeTileset(doc)
	if err != nil {
		t.Fatalf("EncodeTileset: %v", err)
	}
	if !bytes.Contains(enc1, []byte("weight: 4.0\n")) {
		t.Fatalf("encoded YAML lost float kind on whole-number override:\n%s", enc1)
	}
	reparsed, err := tilemap.ParseTileset(enc1)
	if err != nil {
		t.Fatalf("re-ParseTileset: %v", err)
	}
	enc2, err := tilemap.EncodeTileset(reparsed)
	if err != nil {
		t.Fatalf("re-EncodeTileset: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip changed bytes:\n--- first ---\n%s\n--- second ---\n%s", enc1, enc2)
	}

	// Clone isolation on Overrides.
	cp := doc.Clone()
	cp.Scenes[0].Overrides["box"]["name"] = "mutated"
	cp.Scenes[0].Overrides["box"]["properties"].(map[string]any)["loot"] = "coal"
	if doc.Scenes[0].Overrides["box"]["name"] != "gilded_chest" ||
		doc.Scenes[0].Overrides["box"]["properties"].(map[string]any)["loot"] != "ruby" {
		t.Fatal("Clone mutated original SceneTileDoc.Overrides")
	}

	// AddTilesetDoc copies SceneTile alignment, offsets, overrides, and alternatives onto runtime Tileset.
	m := tilemap.New(2, 2, 16, 16)
	if _, err := m.AddTilesetDoc(doc, 1, tilemap.TilesetAssets{}); err != nil {
		t.Fatalf("AddTilesetDoc: %v", err)
	}
	rt, ok := m.SceneTile(1)
	if !ok || rt.Align != tilemap.SceneTileAlignBottomCenter || rt.OffsetX != 2.5 || rt.OffsetY != -3 || rt.Overrides["box"]["name"] != "gilded_chest" {
		t.Fatalf("runtime SceneTile(1) = %+v, %v", rt, ok)
	}
	alt, ok := m.TileAlternative(1, 1)
	if !ok || alt.FlipFlags != tilemap.FlipHorizontal || !alt.Tinted || alt.Tint != core.Color(0xff8844ff) || alt.Z != 3 || alt.TextureOriginX != 2 || alt.TextureOriginY != -1 {
		t.Fatalf("runtime TileAlternative(1, 1) = %+v, %v", alt, ok)
	}

	// Programmatic TilesetDoc with integer scalar variants (int32/int64/uint/uint32/uint64) in Overrides validates cleanly.
	progDoc := &tilemap.TilesetDoc{
		Version:    tilemap.TilesetCurrentVersion,
		TileWidth:  16,
		TileHeight: 16,
		Scenes: []tilemap.SceneTileDoc{{
			ID:    0,
			Scene: "scenes/chest.scene.yaml",
			Overrides: map[string]map[string]any{
				"box": {
					"properties": map[string]any{
						"i32": int32(1),
						"i64": int64(2),
						"u":   uint(3),
						"u32": uint32(4),
						"u64": uint64(5),
					},
				},
			},
		}},
	}
	if err := tilemap.ValidateTileset(progDoc); err != nil {
		t.Fatalf("ValidateTileset refused Go integer scalar variants in Overrides: %v", err)
	}
}

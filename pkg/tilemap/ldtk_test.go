package tilemap_test

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"maps"
	"math"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const sampleLDtkJSON = `{
	"defaultGridSize": 16,
	"defs": {
		"tilesets": [
			{
				"uid": 10,
				"identifier": "Dungeon",
				"relPath": "tiles/dungeon.png",
				"pxWid": 64,
				"pxHei": 32,
				"tileGridSize": 16,
				"spacing": 0,
				"padding": 0,
				"__cWid": 4,
				"__cHei": 2
			}
		],
		"layers": [
			{
				"uid": 20,
				"identifier": "Collisions",
				"type": "IntGrid",
				"gridSize": 16,
				"intGridValues": [
					{"value": 1, "identifier": "solid", "color": "#FFFFFF"},
					{"value": 2, "identifier": "oneWay", "color": "#00FF00"},
					{"value": 3, "identifier": "spikes", "color": "#FF0000"}
				]
			}
		]
	},
	"levels": [
		{
			"identifier": "Level_0",
			"uid": 0,
			"worldX": 0,
			"worldY": 0,
			"pxWid": 64,
			"pxHei": 48,
			"fieldInstances": [
				{"__identifier": "theme", "__type": "String", "__value": "crypt"}
			],
			"layerInstances": [
				{
					"__identifier": "Entities",
					"__type": "Entities",
					"__cWid": 4,
					"__cHei": 3,
					"__gridSize": 16,
					"__opacity": 1.0,
					"__pxTotalOffsetX": 0,
					"__pxTotalOffsetY": 0,
					"visible": true,
					"entityInstances": [
						{
							"__identifier": "Hero",
							"px": [16, 32],
							"width": 16,
							"height": 24,
							"iid": "hero-1",
							"fieldInstances": [
								{"__identifier": "hp", "__type": "Int", "__value": 100},
								{"__identifier": "speed", "__type": "Float", "__value": 4.25},
								{"__identifier": "invincible", "__type": "Bool", "__value": false},
								{"__identifier": "title", "__type": "String", "__value": "Knight"},
								{"__identifier": "aura", "__type": "Color", "__value": "#00CCFF"}
							]
						},
						{
							"__identifier": "Waypoint",
							"px": [48, 16],
							"width": 0,
							"height": 0,
							"iid": "wp-1",
							"fieldInstances": []
						}
					]
				},
				{
					"__identifier": "Decor",
					"__type": "Tiles",
					"__cWid": 4,
					"__cHei": 3,
					"__gridSize": 16,
					"__opacity": 0.5,
					"__pxTotalOffsetX": 2,
					"__pxTotalOffsetY": -1,
					"__tilesetDefUid": 10,
					"visible": true,
					"gridTiles": [
						{"px": [16, 0], "src": [16, 0], "f": 3, "t": 1}
					]
				},
				{
					"__identifier": "AutoWall",
					"__type": "AutoLayer",
					"__cWid": 4,
					"__cHei": 3,
					"__gridSize": 16,
					"__opacity": 1.0,
					"__pxTotalOffsetX": 0,
					"__pxTotalOffsetY": 0,
					"__tilesetDefUid": 10,
					"visible": true,
					"autoLayerTiles": [
						{"px": [0, 0], "src": [0, 0], "f": 1, "t": 0},
						{"px": [32, 16], "src": [32, 0], "f": 2, "t": 2}
					]
				},
				{
					"__identifier": "Collisions",
					"__type": "IntGrid",
					"__cWid": 4,
					"__cHei": 3,
					"__gridSize": 16,
					"__opacity": 1.0,
					"layerDefUid": 20,
					"visible": true,
					"intGridCsv": [
						1, 0, 0, 0,
						0, 2, 0, 3,
						1, 1, 1, 1
					]
				}
			]
		},
		{
			"identifier": "Level_1",
			"uid": 1,
			"worldX": 64,
			"worldY": 0,
			"pxWid": 32,
			"pxHei": 32,
			"layerInstances": [
				{
					"__identifier": "Floor",
					"__type": "Tiles",
					"__cWid": 2,
					"__cHei": 2,
					"__gridSize": 16,
					"__opacity": 1.0,
					"__tilesetDefUid": 10,
					"visible": true,
					"gridTiles": [
						{"px": [0, 0], "src": [0, 0], "f": 0, "t": 0}
					]
				}
			]
		}
	]
}`

func TestLoadLDtkTilesAutoLayerIntGridAndEntities(t *testing.T) {
	var resolved []string
	resolve := func(relPath string) core.ImageSource {
		resolved = append(resolved, relPath)
		return core.ImageSource{URI: "asset:" + relPath}
	}

	m, err := tilemap.LoadLDtk([]byte(sampleLDtkJSON), "Level_0", resolve)
	if err != nil {
		t.Fatalf("LoadLDtk(Level_0): %v", err)
	}
	if m.Width != 4 || m.Height != 3 || m.TileWidth != 16 || m.TileHeight != 16 {
		t.Fatalf("map size = %dx%d (%gx%g), want 4x3 (16x16)", m.Width, m.Height, m.TileWidth, m.TileHeight)
	}
	if len(resolved) != 1 || resolved[0] != "tiles/dungeon.png" {
		t.Fatalf("resolved images = %v, want [tiles/dungeon.png]", resolved)
	}
	if theme, ok := m.Properties.String("theme"); !ok || theme != "crypt" {
		t.Fatalf("level theme = (%q, %v), want (crypt, true)", theme, ok)
	}

	// Bottom-to-top layer order: AutoWall (index 0) before Decor (index 1).
	if len(m.Layers) != 2 || m.Layers[0].Name != "AutoWall" || m.Layers[1].Name != "Decor" {
		t.Fatalf("layers = %+v, want [AutoWall, Decor]", m.Layers)
	}

	// Verify flip bits mapped from LDtk f (bit 0 = FlipHorizontal, bit 1 = FlipVertical).
	if got := m.TileAt(0, 0, 0); got != (tilemap.FlipHorizontal | 1) {
		t.Fatalf("AutoWall(0,0) = %#x, want FlipHorizontal|1", got)
	}
	if got := m.TileAt(0, 2, 1); got != (tilemap.FlipVertical | 3) {
		t.Fatalf("AutoWall(2,1) = %#x, want FlipVertical|3", got)
	}
	if got := m.TileAt(1, 1, 0); got != (tilemap.FlipHorizontal | tilemap.FlipVertical | 2) {
		t.Fatalf("Decor(1,0) = %#x, want FlipHorizontal|FlipVertical|2", got)
	}

	// IntGrid collision flags + Raycast.
	if f := m.FlagsAt(0, 0); f != tilemap.TileSolid {
		t.Fatalf("FlagsAt(0,0) = %v, want TileSolid", f)
	}
	if f := m.FlagsAt(1, 1); f != tilemap.TileOneWay {
		t.Fatalf("FlagsAt(1,1) = %v, want TileOneWay", f)
	}
	if f := m.FlagsAt(3, 1); f != tilemap.TileFlags(1<<2) {
		t.Fatalf("FlagsAt(3,1) = %v, want custom flag 4 (1<<2)", f)
	}
	hit, ok := m.Raycast(core.Point{X: 24, Y: 8}, core.Point{X: 24, Y: 44}, tilemap.TileSolid)
	if !ok || hit.Col != 1 || hit.Row != 2 {
		t.Fatalf("LDtk IntGrid raycast = (%+v, %v), want solid floor hit at (1,2)", hit, ok)
	}

	// Entity layer and custom fields.
	entities := m.ObjectLayer("Entities")
	if entities == nil || len(entities.Objects) != 2 {
		t.Fatalf("Entities layer = %+v", entities)
	}
	hero := entities.Objects[0]
	if hero.Name != "Hero" || hero.Shape != tilemap.ObjectRect || hero.X != 16 || hero.Y != 32 || hero.Width != 16 || hero.Height != 24 {
		t.Fatalf("Hero object = %+v", hero)
	}
	if hp, ok := hero.Properties.Int("hp"); !ok || hp != 100 {
		t.Fatalf("hero.hp = (%d, %v), want (100, true)", hp, ok)
	}
	if spd, ok := hero.Properties.Float("speed"); !ok || spd != 4.25 {
		t.Fatalf("hero.speed = (%g, %v), want (4.25, true)", spd, ok)
	}
	if inv, ok := hero.Properties.Bool("invincible"); !ok || inv {
		t.Fatalf("hero.invincible = (%v, %v), want (false, true)", inv, ok)
	}
	if title, ok := hero.Properties.String("title"); !ok || title != "Knight" {
		t.Fatalf("hero.title = (%q, %v), want (Knight, true)", title, ok)
	}
	if aura, ok := hero.Properties.Color("aura"); !ok || aura != core.RGB(0x00ccff) {
		t.Fatalf("hero.aura = (%#08x, %v), want %#08x", uint32(aura), ok, uint32(core.RGB(0x00ccff)))
	}
	wp := entities.Objects[1]
	if wp.Name != "Waypoint" || wp.Shape != tilemap.ObjectPoint || wp.X != 48 || wp.Y != 16 {
		t.Fatalf("Waypoint object = %+v", wp)
	}

	// Verify exact drawing ops (AutoWall flipped tiles, then Decor with opacity=0.5 & offset (2,-1)).
	img := core.ImageSource{URI: "asset:tiles/dungeon.png"}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{TestID: "ldtk", Style: core.Style{Width: core.Pt(64), Height: core.Pt(48)}, Draw: func(d *core.Drawing, _ core.Size) {
				m.Draw(d, nil)
			}},
			core.Canvas{TestID: "want", Style: core.Style{Width: core.Pt(64), Height: core.Pt(48)}, Draw: func(d *core.Drawing, _ core.Size) {
				// AutoWall (0,0) local 0, FlipH: dst=(0,0), a=-1, d=1, e=16, f=0
				d.Save().Transform(-1, 0, 0, 1, 16, 0).DrawImageFrom(img, 0, 0, 16, 16, 0, 0, 16, 16).Restore()
				// AutoWall (2,1) local 2, FlipV: dst=(32,16), a=1, d=-1, e=32, f=32
				d.Save().Transform(1, 0, 0, -1, 32, 32).DrawImageFrom(img, 32, 0, 16, 16, 0, 0, 16, 16).Restore()
				// Decor (1,0) local 1, FlipH|FlipV, offset=(2,-1), opacity=0.5 -> dst=(18,-1), a=-1, d=-1, e=34, f=15
				d.Save().SetAlpha(0.5).Save().Transform(-1, 0, 0, -1, 34, 15).DrawImageFrom(img, 16, 0, 16, 16, 0, 0, 16, 16).Restore().Restore()
			}},
		}}
	})
	sameOps(t, app.Find("ldtk").Drawing, app.Find("want").Drawing)

	// LoadLDtkAll loads every level keyed by identifier.
	all, err := tilemap.LoadLDtkAll([]byte(sampleLDtkJSON), resolve)
	if err != nil {
		t.Fatalf("LoadLDtkAll: %v", err)
	}
	if len(all) != 2 || all["Level_0"] == nil || all["Level_1"] == nil {
		t.Fatalf("LoadLDtkAll returned keys %v, want Level_0 and Level_1", all)
	}
	if all["Level_1"].TileAt(0, 0, 0) != 1 {
		t.Fatalf("Level_1 tile(0,0) = %d, want 1", all["Level_1"].TileAt(0, 0, 0))
	}

	// Empty identifier loads the first level.
	first, err := tilemap.LoadLDtk([]byte(sampleLDtkJSON), "", nil)
	if err != nil || first.Width != 4 {
		t.Fatalf("LoadLDtk default level = (%+v, %v)", first, err)
	}

	// Error cases.
	if _, err := tilemap.LoadLDtk([]byte(sampleLDtkJSON), "Missing", nil); err == nil {
		t.Fatal("expected error for missing LDtk level")
	}
	if _, err := tilemap.LoadLDtk([]byte(`{"levels":[]}`), "", nil); err == nil {
		t.Fatal("expected error for empty LDtk levels")
	}
}

const groupedLDtkJSON = `{
	"defaultGridSize": 16,
	"defs": {
		"layers": [
			{
				"uid": 10,
				"identifier": "Terrain",
				"type": "IntGrid",
				"gridSize": 16,
				"intGridValuesGroups": [
					{"uid": 100, "identifier": "Solid", "color": "#FFFFFF"},
					{"uid": 200, "identifier": "Hazards", "color": "#FF0000"}
				],
				"intGridValues": [
					{"value": 1, "identifier": "Stone", "color": "#888888", "groupUid": 100},
					{"value": 2, "identifier": "Bridge", "color": "#AA8844", "groupUid": 0},
					{"value": 3, "identifier": "Lava", "color": "#FF3300", "groupUid": 200},
					{"value": 4, "identifier": "Decor", "color": "#00AA00", "groupUid": 0}
				]
			}
		]
	},
	"levels": [
		{
			"identifier": "L0",
			"uid": 0,
			"pxWid": 64,
			"pxHei": 16,
			"layerInstances": [
				{
					"__identifier": "Terrain",
					"__type": "IntGrid",
					"__cWid": 4,
					"__cHei": 1,
					"__gridSize": 16,
					"layerDefUid": 10,
					"intGridCsv": [1, 2, 3, 4]
				}
			]
		}
	]
}`

func TestLoadLDtkWithCustomIntGridMappingAndGroups(t *testing.T) {
	// Default heuristic honors intGridValuesGroups ("Stone" in group "Solid" -> TileSolid).
	defMap, err := tilemap.LoadLDtk([]byte(groupedLDtkJSON), "L0", nil)
	if err != nil {
		t.Fatalf("LoadLDtk: %v", err)
	}
	if got := defMap.FlagsAt(0, 0); got != tilemap.TileSolid {
		t.Fatalf("default Stone (group Solid) = %v, want TileSolid", got)
	}

	// LoadLDtkWith applies project-configured identifier, group, and numeric value rules (including explicit 0).
	const flagHazard tilemap.TileFlags = 1 << 4
	const flagBridgeExtra tilemap.TileFlags = 1 << 5
	opts := tilemap.LDtkOptions{
		IntGridFlags: map[string]tilemap.TileFlags{
			"bridge":  tilemap.TileOneWay | flagBridgeExtra,
			"hazards": flagHazard,
			"decor":   0, // explicitly non-colliding
		},
		IntGridValueFlags: map[int]tilemap.TileFlags{
			1: tilemap.TileSolid | tilemap.TileFlags(1<<3), // numeric rule overrides group
		},
	}
	m, err := tilemap.LoadLDtkWith([]byte(groupedLDtkJSON), "L0", opts)
	if err != nil {
		t.Fatalf("LoadLDtkWith: %v", err)
	}
	if got := m.FlagsAt(0, 0); got != (tilemap.TileSolid | tilemap.TileFlags(1<<3)) {
		t.Fatalf("value 1 (Stone) = %v, want Solid|(1<<3)", got)
	}
	if got := m.FlagsAt(1, 0); got != (tilemap.TileOneWay | flagBridgeExtra) {
		t.Fatalf("Bridge = %v, want OneWay|flagBridgeExtra", got)
	}
	if got := m.FlagsAt(2, 0); got != flagHazard {
		t.Fatalf("Lava (group Hazards) = %v, want flagHazard", got)
	}
	if got := m.FlagsAt(3, 0); got != 0 {
		t.Fatalf("Decor = %v, want 0 (explicitly cleared)", got)
	}

	// LoadLDtkAllWith and LoadLDtkWorldWith apply the same options.
	all, err := tilemap.LoadLDtkAllWith([]byte(groupedLDtkJSON), opts)
	if err != nil || all["L0"].FlagsAt(2, 0) != flagHazard || all["L0"].FlagsAt(3, 0) != 0 {
		t.Fatalf("LoadLDtkAllWith = (%v, %v)", all, err)
	}
	w, err := tilemap.LoadLDtkWorldWith([]byte(groupedLDtkJSON), "", opts)
	if err != nil {
		t.Fatalf("LoadLDtkWorldWith: %v", err)
	}
	lm, err := w.Levels[0].Load()
	if err != nil || lm.FlagsAt(1, 0) != (tilemap.TileOneWay|flagBridgeExtra) || lm.FlagsAt(3, 0) != 0 {
		t.Fatalf("LoadLDtkWorldWith level = (%v, %v)", lm, err)
	}
}

// intGridValuesLDtkJSON has an 8 px IntGrid layer of height bands 1..3 (2 and 3 in group "Bands") on a 16 px project, plus a "Raw" IntGrid layer without a definition, in two levels.
const intGridValuesLDtkJSON = `{
	"defaultGridSize": 16,
	"defs": {
		"layers": [
			{
				"uid": 7,
				"identifier": "Height",
				"type": "IntGrid",
				"gridSize": 8,
				"intGridValuesGroups": [
					{"uid": 50, "identifier": "Bands", "color": "#123456"}
				],
				"intGridValues": [
					{"value": 1, "identifier": "Low", "color": "#FF0000", "groupUid": 0},
					{"value": 2, "identifier": "Mid", "color": "#00FF00", "groupUid": 50},
					{"value": 3, "identifier": "High", "color": "#0000FF", "groupUid": 50}
				]
			}
		]
	},
	"levels": [
		{
			"identifier": "A",
			"pxWid": 32,
			"pxHei": 16,
			"layerInstances": [
				{
					"__identifier": "Height",
					"__type": "IntGrid",
					"__cWid": 4,
					"__cHei": 2,
					"__gridSize": 8,
					"__pxTotalOffsetX": 4,
					"__pxTotalOffsetY": -2,
					"layerDefUid": 7,
					"intGridCsv": [1, 2, 3, 0, 3]
				},
				{
					"__identifier": "Raw",
					"__type": "IntGrid",
					"__cWid": 2,
					"__cHei": 1,
					"__gridSize": 16,
					"layerDefUid": 99,
					"intGridCsv": [0, 9]
				}
			]
		},
		{
			"identifier": "B",
			"pxWid": 32,
			"pxHei": 16,
			"layerInstances": [
				{
					"__identifier": "Height",
					"__type": "IntGrid",
					"__cWid": 4,
					"__cHei": 2,
					"__gridSize": 8,
					"layerDefUid": 7,
					"intGridCsv": [3, 3, 3, 3, 2, 2, 2, 2]
				}
			]
		}
	]
}`

func TestLoadLDtkKeepsIntGridValuesAndDefinitions(t *testing.T) {
	// Values 2 and 3 (group "Bands") and Raw's 9 map to no flag; value 1 keeps the built-in TileSolid mapping.
	opts := tilemap.LDtkOptions{IntGridFlags: map[string]tilemap.TileFlags{"bands": 0}, IntGridValueFlags: map[int]tilemap.TileFlags{9: 0}}
	m, err := tilemap.LoadLDtkWith([]byte(intGridValuesLDtkJSON), "A", opts)
	if err != nil {
		t.Fatalf("LoadLDtkWith: %v", err)
	}
	if len(m.IntGrids) != 2 {
		t.Fatalf("len(IntGrids) = %d, want 2", len(m.IntGrids))
	}

	h := m.IntGrid("Height")
	if h == nil {
		t.Fatal(`IntGrid("Height") = nil`)
	}
	if h.Width != 4 || h.Height != 2 || h.GridSize != 8 || h.OffsetX != 4 || h.OffsetY != -2 {
		t.Fatalf("Height layer = %dx%d grid %d offset (%v, %v), want 4x2 grid 8 offset (4, -2)", h.Width, h.Height, h.GridSize, h.OffsetX, h.OffsetY)
	}
	wantValues := []int32{1, 2, 3, 0, 3, 0, 0, 0}
	if !slices.Equal(h.Values, wantValues) {
		t.Fatalf("Height values = %v, want %v (short intGridCsv padded with 0)", h.Values, wantValues)
	}
	for _, c := range []struct {
		col, row int
		want     int32
	}{{0, 0, 1}, {1, 0, 2}, {2, 0, 3}, {3, 0, 0}, {0, 1, 3}, {3, 1, 0}, {-1, 0, 0}, {4, 0, 0}, {0, 2, 0}} {
		if got := m.IntGridAt("Height", c.col, c.row); got != c.want {
			t.Errorf("IntGridAt(Height, %d, %d) = %d, want %d", c.col, c.row, got, c.want)
		}
	}

	wantDefs := map[int32]tilemap.IntGridValueDef{
		1: {Identifier: "Low", Color: core.RGB(0xFF0000)},
		2: {Identifier: "Mid", Group: "Bands", Color: core.RGB(0x00FF00)},
		3: {Identifier: "High", Group: "Bands", Color: core.RGB(0x0000FF)},
	}
	if !maps.Equal(h.Defs, wantDefs) {
		t.Fatalf("Height defs = %+v, want %+v", h.Defs, wantDefs)
	}
	if got := h.Defs[h.At(1, 0)].Identifier; got != "Mid" {
		t.Errorf("identifier at (1, 0) = %q, want Mid", got)
	}
	for id, want := range map[string]int32{"Low": 1, "Mid": 2, "High": 3} {
		if v, ok := h.Value(id); !ok || v != want {
			t.Errorf("Value(%q) = (%d, %v), want (%d, true)", id, v, ok, want)
		}
	}
	if v, ok := h.Value("mid"); ok {
		t.Errorf(`Value("mid") = (%d, true), want case-sensitive miss`, v)
	}

	// The flag mapping is unchanged: only value 1 sets a flag, and 2 and 3 leave none. The map grid is Height's 8 px, and its (4, -2) px offset rounds to one map cell right, so Height cell (col, row) sets map cell (col+1, row).
	if got := m.FlagsAt(1, 0); got != tilemap.TileSolid {
		t.Errorf("FlagsAt(1, 0) = %v, want TileSolid", got)
	}
	for _, c := range [][2]int{{2, 0}, {3, 0}, {1, 1}} {
		if got := m.FlagsAt(c[0], c[1]); got != 0 {
			t.Errorf("FlagsAt(%d, %d) = %v, want 0 for a value mapped to no flag", c[0], c[1], got)
		}
	}

	// A layer without a definition keeps its values and has no Defs.
	raw := m.IntGrid("Raw")
	if raw == nil || raw.GridSize != 16 || !slices.Equal(raw.Values, []int32{0, 9}) || raw.Defs != nil {
		t.Fatalf("Raw layer = %+v, want values [0 9], grid 16, nil Defs", raw)
	}
	if v, ok := raw.Value("Low"); ok {
		t.Errorf(`Raw.Value("Low") = (%d, true), want false`, v)
	}

	// Missing layers read as empty.
	if m.IntGrid("Missing") != nil || m.IntGridAt("Missing", 0, 0) != 0 {
		t.Error("missing IntGrid layer is not empty")
	}
	var none *tilemap.IntGridLayer
	if _, ok := none.Value("Low"); ok || none.At(0, 0) != 0 {
		t.Error("nil IntGridLayer is not empty")
	}

	// LoadLDtkAllWith and LoadLDtkWorldWith keep the same data, and each level owns its Defs.
	all, err := tilemap.LoadLDtkAllWith([]byte(intGridValuesLDtkJSON), opts)
	if err != nil {
		t.Fatalf("LoadLDtkAllWith: %v", err)
	}
	if got := all["B"].IntGridAt("Height", 0, 1); got != 2 {
		t.Fatalf("level B IntGridAt(Height, 0, 1) = %d, want 2", got)
	}
	all["A"].IntGrid("Height").Defs[1] = tilemap.IntGridValueDef{Identifier: "Changed"}
	if got := all["B"].IntGrid("Height").Defs[1].Identifier; got != "Low" {
		t.Fatalf("level B def 1 = %q after editing level A, want Low", got)
	}
	w, err := tilemap.LoadLDtkWorldWith([]byte(intGridValuesLDtkJSON), "", opts)
	if err != nil {
		t.Fatalf("LoadLDtkWorldWith: %v", err)
	}
	lb, err := w.Levels[1].Load()
	if err != nil || !slices.Equal(lb.IntGrid("Height").Values, []int32{3, 3, 3, 3, 2, 2, 2, 2}) {
		t.Fatalf("world level B = (%+v, %v)", lb, err)
	}
}

func TestLoadLDtkMalformedLayerBoundsAndOverflow(t *testing.T) {
	cases := []struct {
		name      string
		json      string
		wantField string
		wantSub   string
	}{
		{
			name:      "intgrid zero width divide by zero (#1551)",
			json:      `{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":0,"pxHei":0,"layerInstances":[{"__identifier":"G","__type":"IntGrid","__cWid":0,"__cHei":0,"__gridSize":16,"intGridCsv":[1]}]}]}`,
			wantField: "levels[0].layerInstances[0].__cWid",
			wantSub:   "positive",
		},
		{
			name:      "intgrid mixed-case missing width (#1551 fuzz)",
			json:      `{"defAultGridSiZe":1,"levels":[{"lAYerInstAnCes":[{"__tYpe":"IntGrid","intGridCsv":[1]}]}]}`,
			wantField: "levels[0].layerInstances[0].__cWid",
			wantSub:   "positive",
		},
		{
			name:      "tiles zero height after fallback",
			json:      `{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":64,"pxHei":8,"layerInstances":[{"__identifier":"T","__type":"Tiles","__cWid":0,"__cHei":0,"__gridSize":16}]}]}`,
			wantField: "levels[0].layerInstances[0].__cHei",
			wantSub:   "positive",
		},
		{
			name:      "autolayer zero width after fallback",
			json:      `{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":0,"pxHei":64,"layerInstances":[{"__identifier":"A","__type":"AutoLayer","__cWid":0,"__cHei":0,"__gridSize":16}]}]}`,
			wantField: "levels[0].layerInstances[0].__cWid",
			wantSub:   "positive",
		},
		{
			name:      "negative layer width",
			json:      `{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":64,"pxHei":48,"layerInstances":[{"__identifier":"T","__type":"Tiles","__cWid":-1,"__cHei":3,"__gridSize":16}]}]}`,
			wantField: "levels[0].layerInstances[0].__cWid",
			wantSub:   "non-negative",
		},
		{
			name:      "negative layer height",
			json:      `{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":64,"pxHei":48,"layerInstances":[{"__identifier":"A","__type":"AutoLayer","__cWid":4,"__cHei":-2,"__gridSize":16}]}]}`,
			wantField: "levels[0].layerInstances[0].__cHei",
			wantSub:   "non-negative",
		},
		{
			name:      "unbounded allocation 20000x20000 (#1551)",
			json:      `{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":64,"pxHei":64,"layerInstances":[{"__identifier":"T","__type":"Tiles","__cWid":20000,"__cHei":20000,"__gridSize":16}]}]}`,
			wantField: "levels[0].layerInstances[0].__cWid",
			wantSub:   "exceeds maximum",
		},
		{
			name:      "autolayer exceeds cell limit via level fallback",
			json:      `{"defaultGridSize":1,"levels":[{"identifier":"L","pxWid":5000,"pxHei":5000,"layerInstances":[{"__identifier":"A","__type":"AutoLayer","__gridSize":1}]}]}`,
			wantField: "levels[0].layerInstances[0].__cWid",
			wantSub:   "exceeds maximum",
		},
		{
			name:      "int64 overflow 4294967296x4294967297 (#1551)",
			json:      `{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":64,"pxHei":64,"layerInstances":[{"__identifier":"T","__type":"Tiles","__cWid":4294967296,"__cHei":4294967297,"__gridSize":16}]}]}`,
			wantField: "levels[0].layerInstances[0].__cWid",
			wantSub:   "overflow",
		},
		{
			name:      "32-bit overflow 65536x65537",
			json:      `{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":64,"pxHei":64,"layerInstances":[{"__identifier":"T","__type":"Tiles","__cWid":65536,"__cHei":65537,"__gridSize":16}]}]}`,
			wantField: "levels[0].layerInstances[0].__cWid",
			wantSub:   "exceeds maximum",
		},
		{
			name:      "intGridCsv longer than layer dimensions",
			json:      `{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":32,"pxHei":16,"layerInstances":[{"__identifier":"G","__type":"IntGrid","__cWid":2,"__cHei":1,"__gridSize":16,"intGridCsv":[1,0,1]}]}]}`,
			wantField: "levels[0].layerInstances[0].intGridCsv",
			wantSub:   "intGridCsv",
		},
		{
			name:      "cumulative multi-layer tile budget exceeded",
			json:      `{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":64,"pxHei":64,"layerInstances":[{"__identifier":"L0","__type":"Tiles","__cWid":4096,"__cHei":4096},{"__identifier":"L1","__type":"Tiles","__cWid":4096,"__cHei":4096},{"__identifier":"L2","__type":"Tiles","__cWid":4096,"__cHei":4096},{"__identifier":"L3","__type":"Tiles","__cWid":4096,"__cHei":4096},{"__identifier":"L4","__type":"Tiles","__cWid":4096,"__cHei":4096}]}]}`,
			wantField: "levels[0].layerInstances[4].__cWid",
			wantSub:   "total tile allocation",
		},
		{
			name:      "cumulative IntGrid value budget exceeded (#4126)",
			json:      `{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":64,"pxHei":64,"layerInstances":[{"__identifier":"G0","__type":"IntGrid","__cWid":4096,"__cHei":4096},{"__identifier":"G1","__type":"IntGrid","__cWid":4096,"__cHei":4096},{"__identifier":"G2","__type":"IntGrid","__cWid":4096,"__cHei":4096},{"__identifier":"G3","__type":"IntGrid","__cWid":4096,"__cHei":4096},{"__identifier":"G4","__type":"IntGrid","__cWid":4096,"__cHei":4096}]}]}`,
			wantField: "levels[0].layerInstances[4].__cWid",
			wantSub:   "total tile allocation",
		},
		{
			name:      "IntGrid value outside int32",
			json:      `{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":32,"pxHei":16,"layerInstances":[{"__identifier":"G","__type":"IntGrid","__cWid":2,"__cHei":1,"__gridSize":16,"intGridCsv":[1,4294967296]}]}]}`,
			wantField: "levels[0].layerInstances[0].intGridCsv[1]",
			wantSub:   "int32",
		},
		{
			name:      "IntGrid value definition color not hex",
			json:      `{"defaultGridSize":16,"defs":{"layers":[{"uid":1,"identifier":"G","type":"IntGrid","intGridValues":[{"value":1,"identifier":"Wall","color":"red"}]}]},"levels":[{"identifier":"L","pxWid":16,"pxHei":16,"layerInstances":[]}]}`,
			wantField: "defs.layers[0].intGridValues[0].color",
			wantSub:   "hex color",
		},
		{
			name:      "negative level pxWid",
			json:      `{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":-16,"pxHei":32,"layerInstances":[]}]}`,
			wantField: "levels[0].pxWid",
			wantSub:   "non-negative",
		},
		{
			name:      "negative level pxHei",
			json:      `{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":32,"pxHei":-16,"layerInstances":[]}]}`,
			wantField: "levels[0].pxHei",
			wantSub:   "non-negative",
		},
		{
			name:      "tileset grid exceeds tile ID range",
			json:      `{"defaultGridSize":16,"defs":{"tilesets":[{"uid":1,"identifier":"Huge","__cWid":100000,"__cHei":100000}]},"levels":[{"identifier":"L","pxWid":16,"pxHei":16,"layerInstances":[]}]}`,
			wantField: "defs.tilesets[0].__cWid",
			wantSub:   "tile ID range",
		},
		{
			name:      "intgrid grid size that does not divide the map grid (#4119)",
			json:      `{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":48,"pxHei":48,"layerInstances":[{"__identifier":"Collisions","__type":"IntGrid","__cWid":4,"__cHei":4,"__gridSize":12,"intGridCsv":[1]},{"__identifier":"T","__type":"Tiles","__cWid":3,"__cHei":3,"__gridSize":16}]}]}`,
			wantField: "levels[0].layerInstances[0].__gridSize",
			wantSub:   "does not divide evenly",
		},
		{
			name:      "tile layer grid size that is not a multiple of the map grid (#4119)",
			json:      `{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":48,"pxHei":48,"layerInstances":[{"__identifier":"Big","__type":"Tiles","__cWid":2,"__cHei":2,"__gridSize":24},{"__identifier":"T","__type":"Tiles","__cWid":3,"__cHei":3,"__gridSize":16}]}]}`,
			wantField: "levels[0].layerInstances[0].__gridSize",
			wantSub:   "does not divide evenly",
		},
		{
			name:      "coarse layer covering too many map cells (#4119)",
			json:      `{"defaultGridSize":1,"levels":[{"identifier":"L","pxWid":1,"pxHei":1,"layerInstances":[{"__identifier":"Coarse","__type":"IntGrid","__cWid":1,"__cHei":1,"__gridSize":8192,"intGridCsv":[1]},{"__identifier":"T","__type":"Tiles","__cWid":1,"__cHei":1,"__gridSize":1}]}]}`,
			wantField: "levels[0].layerInstances[0].__cWid",
			wantSub:   "maximum allowed layer size",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(tc.json)

			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, errAll := tilemap.LoadLDtkAllWith(raw, tilemap.LDtkOptions{})
			runtime.ReadMemStats(&after)
			if errAll == nil {
				t.Fatalf("LoadLDtkAllWith(%s) succeeded, want error on %s", tc.name, tc.wantField)
			}
			// Guard against accidental giant allocations before failing.
			if after.TotalAlloc-before.TotalAlloc > 4<<20 {
				t.Fatalf("LoadLDtkAllWith(%s) allocated %d bytes before failing", tc.name, after.TotalAlloc-before.TotalAlloc)
			}
			le, ok := loaderr.As(errAll)
			if !ok {
				t.Fatalf("LoadLDtkAllWith error = %T (%v), want *loaderr.Error", errAll, errAll)
			}
			if le.Field != tc.wantField {
				t.Errorf("LoadLDtkAllWith Field = %q, want %q (err: %v)", le.Field, tc.wantField, errAll)
			}
			if le.Fix == "" {
				t.Errorf("LoadLDtkAllWith Fix is empty (err: %v)", errAll)
			}
			if tc.wantSub != "" && !strings.Contains(strings.ToLower(errAll.Error()), strings.ToLower(tc.wantSub)) {
				t.Errorf("LoadLDtkAllWith error %q does not mention %q", errAll.Error(), tc.wantSub)
			}

			_, errOne := tilemap.LoadLDtkWith(raw, "", tilemap.LDtkOptions{})
			if errOne == nil {
				t.Fatalf("LoadLDtkWith(%s) succeeded, want error on %s", tc.name, tc.wantField)
			}
			if leOne, ok := loaderr.As(errOne); !ok || leOne.Field != tc.wantField {
				t.Errorf("LoadLDtkWith error = %v (field %v), want field %q", errOne, leOne, tc.wantField)
			}

			w, errWorld := tilemap.LoadLDtkWorldWith(raw, "", tilemap.LDtkOptions{})
			if errWorld == nil {
				if len(w.Levels) == 0 {
					t.Fatalf("LoadLDtkWorldWith(%s) returned 0 levels", tc.name)
				}
				_, errLazy := w.Levels[0].Load()
				if errLazy == nil {
					t.Fatalf("LoadLDtkWorldWith(%s).Levels[0].Load() succeeded, want error on %s", tc.name, tc.wantField)
				}
				if leLazy, ok := loaderr.As(errLazy); !ok || leLazy.Field != tc.wantField {
					t.Errorf("LoadLDtkWorldWith lazy Load error = %v, want field %q", errLazy, tc.wantField)
				}
			} else if leW, ok := loaderr.As(errWorld); !ok || leW.Field != tc.wantField {
				t.Errorf("LoadLDtkWorldWith error = %v, want field %q", errWorld, tc.wantField)
			}
		})
	}

	// Valid fallback: layer with __cWid=0, __cHei=0 inherits positive level dimensions and sparse IntGrid loads cleanly.
	t.Run("valid level dimension fallback and entities-only zero-size level", func(t *testing.T) {
		fallback := []byte(`{"defaultGridSize":16,"levels":[{"identifier":"L","pxWid":32,"pxHei":16,"layerInstances":[{"__identifier":"G","__type":"IntGrid","__cWid":0,"__cHei":0,"intGridCsv":[1]},{"__identifier":"T","__type":"Tiles","__cWid":0,"__cHei":0}]}]}`)
		m, err := tilemap.LoadLDtk(fallback, "L", nil)
		if err != nil {
			t.Fatalf("LoadLDtk(fallback): %v", err)
		}
		if m.Width != 2 || m.Height != 1 || m.FlagsAt(0, 0) != tilemap.TileSolid || len(m.Layers) != 1 || len(m.Layers[0].Data) != 2 {
			t.Fatalf("fallback map = %+v", m)
		}

		entitiesOnly := []byte(`{"defaultGridSize":16,"levels":[{"identifier":"E","pxWid":0,"pxHei":0,"layerInstances":[{"__identifier":"Objects","__type":"Entities","entityInstances":[{"__identifier":"Spawn","px":[8,8],"width":0,"height":0}]}]}]}`)
		me, err := tilemap.LoadLDtk(entitiesOnly, "E", nil)
		if err != nil {
			t.Fatalf("LoadLDtk(entitiesOnly): %v", err)
		}
		if obj := me.ObjectLayer("Objects"); obj == nil || len(obj.Objects) != 1 {
			t.Fatalf("entitiesOnly Objects = %+v", obj)
		}
	})

	// Multi-level LoadLDtkAll cumulative budget refuses loading 5 levels of 4096x4096 layers without allocating > 256 MiB.
	t.Run("LoadLDtkAll multi-level cumulative budget", func(t *testing.T) {
		var levels []string
		for i := range 5 {
			levels = append(levels, fmt.Sprintf(`{"identifier":"L%d","pxWid":64,"pxHei":64,"layerInstances":[{"__identifier":"T","__type":"Tiles","__cWid":4096,"__cHei":4096}]}`, i))
		}
		raw := []byte(`{"defaultGridSize":16,"levels":[` + strings.Join(levels, ",") + `]}`)
		_, err := tilemap.LoadLDtkAll(raw, nil)
		if err == nil {
			t.Fatal("LoadLDtkAll succeeded for 5x 4096x4096 levels, want budget error")
		}
		if le, ok := loaderr.As(err); !ok || le.Field != "levels[4].layerInstances[0].__cWid" {
			t.Fatalf("LoadLDtkAll budget error = %v, want field levels[4].layerInstances[0].__cWid", err)
		}
	})
}

const stackedLDtkJSON = `{
	"defaultGridSize": 16,
	"defs": {
		"tilesets": [
			{
				"uid": 10,
				"identifier": "Dungeon",
				"relPath": "tiles/dungeon.png",
				"pxWid": 64,
				"pxHei": 32,
				"tileGridSize": 16,
				"spacing": 0,
				"padding": 0,
				"__cWid": 4,
				"__cHei": 2
			}
		],
		"layers": [
			{
				"uid": 30,
				"identifier": "Terrain",
				"type": "IntGrid",
				"gridSize": 16,
				"intGridValues": [
					{"value": 1, "identifier": "solid", "color": "#FFFFFF"}
				]
			}
		]
	},
	"levels": [
		{
			"identifier": "Stacked",
			"uid": 0,
			"pxWid": 32,
			"pxHei": 16,
			"layerInstances": [
				{
					"__identifier": "Decor",
					"__type": "Tiles",
					"__cWid": 2,
					"__cHei": 1,
					"__gridSize": 16,
					"__opacity": 0.5,
					"__pxTotalOffsetX": 2,
					"__pxTotalOffsetY": -1,
					"__tilesetDefUid": 10,
					"visible": true,
					"gridTiles": [
						{"px": [0, 0], "src": [0, 0], "f": 0, "t": 0},
						{"px": [0, 0], "src": [16, 0], "f": 1, "t": 1},
						{"px": [16, 0], "src": [32, 0], "f": 0, "t": 2},
						{"px": [16, 0], "src": [48, 0], "f": 0, "t": 3},
						{"px": [16, 0], "src": [0, 16], "f": 2, "t": 4}
					]
				},
				{
					"__identifier": "AutoGround",
					"__type": "AutoLayer",
					"__cWid": 2,
					"__cHei": 1,
					"__gridSize": 16,
					"__opacity": 1.0,
					"__tilesetDefUid": 10,
					"visible": true,
					"autoLayerTiles": [
						{"px": [0, 0], "src": [0, 0], "f": 0, "t": 0},
						{"px": [0, 0], "src": [16, 16], "f": 0, "t": 5},
						{"px": [0, 0], "src": [32, 16], "f": 1, "t": 6},
						{"px": [16, 0], "src": [16, 0], "f": 0, "t": 1},
						{"px": [16, 0], "src": [48, 16], "f": 0, "t": 7}
					]
				},
				{
					"__identifier": "Terrain",
					"__type": "IntGrid",
					"__cWid": 2,
					"__cHei": 1,
					"__gridSize": 16,
					"__opacity": 1.0,
					"__tilesetDefUid": 10,
					"layerDefUid": 30,
					"visible": true,
					"intGridCsv": [1, 0],
					"autoLayerTiles": [
						{"px": [0, 0], "src": [0, 0], "f": 0, "t": 0},
						{"px": [0, 0], "src": [48, 0], "f": 0, "t": 3}
					]
				}
			]
		}
	]
}`

func TestLoadLDtkStackedTiles(t *testing.T) {
	resolve := func(relPath string) core.ImageSource {
		return core.ImageSource{URI: "asset:" + relPath}
	}
	m, err := tilemap.LoadLDtk([]byte(stackedLDtkJSON), "Stacked", resolve)
	if err != nil {
		t.Fatalf("LoadLDtk(Stacked): %v", err)
	}

	// Bottom-to-top LDtk layers, each expanded into stack-depth TileLayers in LDtk draw order:
	// Terrain (depth 2) -> AutoGround (depth 3) -> Decor (depth 3).
	wantNames := []string{
		"Terrain", "Terrain#2",
		"AutoGround", "AutoGround#2", "AutoGround#3",
		"Decor", "Decor#2", "Decor#3",
	}
	if len(m.Layers) != len(wantNames) {
		t.Fatalf("len(Layers) = %d, want %d (%v)", len(m.Layers), len(wantNames), wantNames)
	}
	for i, want := range wantNames {
		if m.Layers[i].Name != want {
			t.Fatalf("Layers[%d].Name = %q, want %q", i, m.Layers[i].Name, want)
		}
	}

	// IntGrid collision flags still apply alongside stacked autoLayerTiles.
	if got := m.FlagsAt(0, 0); got != tilemap.TileSolid {
		t.Fatalf("FlagsAt(0,0) = %v, want TileSolid", got)
	}
	if got := m.FlagsAt(1, 0); got != 0 {
		t.Fatalf("FlagsAt(1,0) = %v, want 0", got)
	}

	// Verify GIDs in each stack slot (FirstGID == 1).
	checkTile := func(layerIdx, col, row int, want uint32) {
		t.Helper()
		if got := m.TileAt(layerIdx, col, row); got != want {
			t.Fatalf("Layer %q (%d, %d) = %#x, want %#x", m.Layers[layerIdx].Name, col, row, got, want)
		}
	}
	// Terrain (IntGrid autoLayerTiles): cell (0,0) stacks t=0 then t=3.
	checkTile(0, 0, 0, 1)
	checkTile(1, 0, 0, 4)
	checkTile(0, 1, 0, 0)
	checkTile(1, 1, 0, 0)

	// AutoGround (AutoLayer): (0,0) stacks t=0, t=5, FlipH|t=6; (1,0) stacks t=1, t=7.
	checkTile(2, 0, 0, 1)
	checkTile(3, 0, 0, 6)
	checkTile(4, 0, 0, tilemap.FlipHorizontal|7)
	checkTile(2, 1, 0, 2)
	checkTile(3, 1, 0, 8)
	checkTile(4, 1, 0, 0)

	// Decor (Tiles): (0,0) stacks t=0, FlipH|t=1; (1,0) stacks t=2, t=3, FlipV|t=4.
	checkTile(5, 0, 0, 1)
	checkTile(6, 0, 0, tilemap.FlipHorizontal|2)
	checkTile(7, 0, 0, 0)
	checkTile(5, 1, 0, 3)
	checkTile(6, 1, 0, 4)
	checkTile(7, 1, 0, tilemap.FlipVertical|5)

	// Overflow stack layers inherit opacity and pixel offset from their LDtk layer.
	for _, idx := range []int{5, 6, 7} {
		l := m.Layers[idx]
		if l.Opacity != 0.5 || l.OffsetX != 2 || l.OffsetY != -1 || !l.Visible {
			t.Fatalf("Decor stack layer %q metadata = (opacity:%v offset:%v,%v visible:%v)", l.Name, l.Opacity, l.OffsetX, l.OffsetY, l.Visible)
		}
	}

	// Verify exact Draw op order: all stacked tiles draw in LDtk's order.
	img := core.ImageSource{URI: "asset:tiles/dungeon.png"}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{TestID: "ldtk", Style: core.Style{Width: core.Pt(32), Height: core.Pt(16)}, Draw: func(d *core.Drawing, _ core.Size) {
				m.Draw(d, nil)
			}},
			core.Canvas{TestID: "want", Style: core.Style{Width: core.Pt(32), Height: core.Pt(16)}, Draw: func(d *core.Drawing, _ core.Size) {
				// Terrain (0,0): t=0 then t=3
				d.DrawImageFrom(img, 0, 0, 16, 16, 0, 0, 16, 16)
				d.DrawImageFrom(img, 48, 0, 16, 16, 0, 0, 16, 16)
				// AutoGround depth 0: (0,0) t=0, (1,0) t=1
				d.DrawImageFrom(img, 0, 0, 16, 16, 0, 0, 16, 16)
				d.DrawImageFrom(img, 16, 0, 16, 16, 16, 0, 16, 16)
				// AutoGround#2 depth 1: (0,0) t=5, (1,0) t=7
				d.DrawImageFrom(img, 16, 16, 16, 16, 0, 0, 16, 16)
				d.DrawImageFrom(img, 48, 16, 16, 16, 16, 0, 16, 16)
				// AutoGround#3 depth 2: (0,0) FlipH|t=6
				d.Save().Transform(-1, 0, 0, 1, 16, 0).DrawImageFrom(img, 32, 16, 16, 16, 0, 0, 16, 16).Restore()
				// Decor depth 0 (opacity 0.5, offset 2,-1): (0,0) t=0, (1,0) t=2
				d.Save().SetAlpha(0.5)
				d.DrawImageFrom(img, 0, 0, 16, 16, 2, -1, 16, 16)
				d.DrawImageFrom(img, 32, 0, 16, 16, 18, -1, 16, 16)
				d.Restore()
				// Decor#2 depth 1 (opacity 0.5, offset 2,-1): (0,0) FlipH|t=1, (1,0) t=3
				d.Save().SetAlpha(0.5)
				d.Save().Transform(-1, 0, 0, 1, 18, -1).DrawImageFrom(img, 16, 0, 16, 16, 0, 0, 16, 16).Restore()
				d.DrawImageFrom(img, 48, 0, 16, 16, 18, -1, 16, 16)
				d.Restore()
				// Decor#3 depth 2 (opacity 0.5, offset 2,-1): (1,0) FlipV|t=4
				d.Save().SetAlpha(0.5)
				d.Save().Transform(1, 0, 0, -1, 18, 15).DrawImageFrom(img, 0, 16, 16, 16, 0, 0, 16, 16).Restore()
				d.Restore()
			}},
		}}
	})
	sameOps(t, app.Find("ldtk").Drawing, app.Find("want").Drawing)

	// Stacked tiles count toward the per-load 64 Mi cell budget before allocating dense buffers.
	t.Run("stacked tile depth respects total tile allocation budget", func(t *testing.T) {
		raw := []byte(`{
			"defaultGridSize": 16,
			"defs": {"tilesets": [{"uid": 1, "identifier": "T", "tileGridSize": 16, "__cWid": 4, "__cHei": 4}]},
			"levels": [{
				"identifier": "HugeStack",
				"pxWid": 64,
				"pxHei": 64,
				"layerInstances": [{
					"__identifier": "Auto",
					"__type": "AutoLayer",
					"__cWid": 4096,
					"__cHei": 4096,
					"__gridSize": 16,
					"__tilesetDefUid": 1,
					"autoLayerTiles": [
						{"px": [0, 0], "t": 0},
						{"px": [0, 0], "t": 1},
						{"px": [0, 0], "t": 2},
						{"px": [0, 0], "t": 3},
						{"px": [0, 0], "t": 4}
					]
				}]
			}]
		}`)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := tilemap.LoadLDtk(raw, "HugeStack", nil)
		runtime.ReadMemStats(&after)
		if err == nil {
			t.Fatal("LoadLDtk(HugeStack) succeeded, want budget error")
		}
		if after.TotalAlloc-before.TotalAlloc > 4<<20 {
			t.Fatalf("LoadLDtk(HugeStack) allocated %d bytes before failing", after.TotalAlloc-before.TotalAlloc)
		}
		le, ok := loaderr.As(err)
		if !ok || le.Field != "levels[0].layerInstances[0].__cWid" {
			t.Fatalf("LoadLDtk(HugeStack) error = %v, want *loaderr.Error on levels[0].layerInstances[0].__cWid", err)
		}
		if !strings.Contains(err.Error(), "stack depth 5") {
			t.Fatalf("LoadLDtk(HugeStack) error %q should mention stack depth 5", err.Error())
		}
	})
}

const pivotEntitiesLDtkJSON = `{
	"defaultGridSize": 16,
	"defs": {
		"entities": [
			{"uid": 42, "identifier": "DefFallback", "pivotX": 0.5, "pivotY": 1.0}
		]
	},
	"levels": [
		{
			"identifier": "Pivots",
			"uid": 0,
			"pxWid": 256,
			"pxHei": 256,
			"layerInstances": [
				{
					"__identifier": "Entities",
					"__type": "Entities",
					"__cWid": 16,
					"__cHei": 16,
					"__gridSize": 16,
					"__opacity": 1.0,
					"__pxTotalOffsetX": 4,
					"__pxTotalOffsetY": -2,
					"visible": true,
					"entityInstances": [
						{
							"__identifier": "TopLeft",
							"__pivot": [0, 0],
							"px": [100, 200],
							"width": 16,
							"height": 32,
							"fieldInstances": []
						},
						{
							"__identifier": "BottomCenter",
							"__pivot": [0.5, 1],
							"px": [100, 200],
							"width": 16,
							"height": 32,
							"fieldInstances": []
						},
						{
							"__identifier": "BottomRight",
							"__pivot": [1, 1],
							"px": [100, 200],
							"width": 16,
							"height": 32,
							"fieldInstances": []
						},
						{
							"__identifier": "Center",
							"__pivot": [0.5, 0.5],
							"px": [100, 200],
							"width": 16,
							"height": 32,
							"fieldInstances": []
						},
						{
							"__identifier": "Custom",
							"__pivot": [0.25, 0.75],
							"px": [100, 200],
							"width": 16,
							"height": 32,
							"fieldInstances": []
						},
						{
							"__identifier": "DefFallback",
							"defUid": 42,
							"px": [100, 200],
							"width": 16,
							"height": 32,
							"fieldInstances": []
						},
						{
							"__identifier": "OmittedPivot",
							"px": [100, 200],
							"width": 16,
							"height": 32,
							"fieldInstances": []
						},
						{
							"__identifier": "Point",
							"__pivot": [0.5, 1],
							"px": [48, 16],
							"width": 0,
							"height": 0,
							"fieldInstances": []
						}
					]
				}
			]
		}
	]
}`

func TestLoadLDtkEntityPivot(t *testing.T) {
	m, err := tilemap.LoadLDtk([]byte(pivotEntitiesLDtkJSON), "Pivots", nil)
	if err != nil {
		t.Fatalf("LoadLDtk(Pivots): %v", err)
	}
	layer := m.ObjectLayer("Entities")
	if layer == nil {
		t.Fatal("missing Entities layer")
	}

	want := []struct {
		name           string
		shape          tilemap.ObjectShape
		x, y, w, h     float32
		pivotX, pivotY float32
		anchorX        float32
		anchorY        float32
		hasBox         bool
		box            physics.Box
	}{
		{"TopLeft", tilemap.ObjectRect, 100, 200, 16, 32, 0, 0, 100, 200, true, physics.Box{X: 100, Y: 200, W: 16, H: 32}},
		{"BottomCenter", tilemap.ObjectRect, 92, 168, 16, 32, 0.5, 1, 100, 200, true, physics.Box{X: 92, Y: 168, W: 16, H: 32}},
		{"BottomRight", tilemap.ObjectRect, 84, 168, 16, 32, 1, 1, 100, 200, true, physics.Box{X: 84, Y: 168, W: 16, H: 32}},
		{"Center", tilemap.ObjectRect, 92, 184, 16, 32, 0.5, 0.5, 100, 200, true, physics.Box{X: 92, Y: 184, W: 16, H: 32}},
		{"Custom", tilemap.ObjectRect, 96, 176, 16, 32, 0.25, 0.75, 100, 200, true, physics.Box{X: 96, Y: 176, W: 16, H: 32}},
		{"DefFallback", tilemap.ObjectRect, 92, 168, 16, 32, 0.5, 1, 100, 200, true, physics.Box{X: 92, Y: 168, W: 16, H: 32}},
		{"OmittedPivot", tilemap.ObjectRect, 100, 200, 16, 32, 0, 0, 100, 200, true, physics.Box{X: 100, Y: 200, W: 16, H: 32}},
		{"Point", tilemap.ObjectPoint, 48, 16, 0, 0, 0.5, 1, 48, 16, false, physics.Box{}},
	}

	if len(layer.Objects) != len(want) {
		t.Fatalf("len(Entities.Objects) = %d, want %d", len(layer.Objects), len(want))
	}
	for i, tc := range want {
		o := layer.Objects[i]
		if o.Name != tc.name || o.Shape != tc.shape || o.X != tc.x || o.Y != tc.y || o.Width != tc.w || o.Height != tc.h || o.PivotX != tc.pivotX || o.PivotY != tc.pivotY {
			t.Fatalf("object[%d] (%s) = %+v, want pos=(%g,%g) size=(%g,%g) pivot=(%g,%g)",
				i, tc.name, o, tc.x, tc.y, tc.w, tc.h, tc.pivotX, tc.pivotY)
		}
		if ax, ay := o.X+o.PivotX*o.Width, o.Y+o.PivotY*o.Height; ax != tc.anchorX || ay != tc.anchorY {
			t.Fatalf("object[%d] (%s) reconstructed anchor = (%g,%g), want (%g,%g)", i, tc.name, ax, ay, tc.anchorX, tc.anchorY)
		}
		shape, ok := o.PhysicsShape()
		if ok != tc.hasBox {
			t.Fatalf("object[%d] (%s) PhysicsShape ok = %v, want %v", i, tc.name, ok, tc.hasBox)
		}
		if tc.hasBox {
			if shape.Kind != physics.ShapeBox || shape.Box != tc.box {
				t.Fatalf("object[%d] (%s) PhysicsShape = (%v, %+v), want (ShapeBox, %+v)", i, tc.name, shape.Kind, shape.Box, tc.box)
			}
		}
	}

	// ObjectLayer.PhysicsBodies applies the layer's pixel offset (4, -2) on top of each pivot-adjusted box.
	bodies := layer.PhysicsBodies()
	if len(bodies) != 7 {
		t.Fatalf("len(PhysicsBodies) = %d, want 7 (Point has no shape)", len(bodies))
	}
	wantBottomCenterBody := physics.Box{X: 96, Y: 166, W: 16, H: 32}
	if bodies[1].Tag != "BottomCenter" || bodies[1].Shape.Box != wantBottomCenterBody {
		t.Fatalf("BottomCenter PhysicsBody = (tag:%q box:%+v), want (BottomCenter, %+v)", bodies[1].Tag, bodies[1].Shape.Box, wantBottomCenterBody)
	}
}

func TestLoadLDtkExternalLevels(t *testing.T) {
	projectJSON := []byte(`{
		"defaultGridSize": 16,
		"externalLevels": true,
		"defs": {
			"tilesets": [
				{"uid": 10, "identifier": "Tiles", "relPath": "tiles.png", "pxWid": 32, "pxHei": 16, "tileGridSize": 16, "__cWid": 2, "__cHei": 1}
			],
			"layers": [
				{"uid": 20, "identifier": "Walls", "type": "IntGrid", "gridSize": 16, "intGridValues": [{"value": 1, "identifier": "solid", "color": "#FFFFFF"}]}
			]
		},
		"levels": [
			{
				"identifier": "Level_0",
				"iid": "lvl-0",
				"uid": 0,
				"worldX": 0,
				"worldY": 0,
				"pxWid": 32,
				"pxHei": 16,
				"externalRelPath": "world/Level_0.ldtkl",
				"layerInstances": null
			},
			{
				"identifier": "Level_1",
				"iid": "lvl-1",
				"uid": 1,
				"worldX": 32,
				"worldY": 0,
				"pxWid": 32,
				"pxHei": 16,
				"externalRelPath": "world/Level_1.ldtkl",
				"layerInstances": null
			}
		]
	}`)

	levelFiles := map[string][]byte{
		"world/Level_0.ldtkl": []byte(`{
			"identifier": "Level_0",
			"iid": "lvl-0",
			"uid": 0,
			"pxWid": 32,
			"pxHei": 16,
			"fieldInstances": [
				{"__identifier": "zone", "__type": "String", "__value": "entrance"}
			],
			"layerInstances": [
				{
					"__identifier": "Entities",
					"__type": "Entities",
					"__cWid": 2,
					"__cHei": 1,
					"__gridSize": 16,
					"__opacity": 1,
					"visible": true,
					"entityInstances": [
						{"__identifier": "Spawn", "iid": "spawn-0", "px": [8, 8], "width": 0, "height": 0}
					]
				},
				{
					"__identifier": "Ground",
					"__type": "Tiles",
					"__cWid": 2,
					"__cHei": 1,
					"__gridSize": 16,
					"__opacity": 1,
					"__tilesetDefUid": 10,
					"visible": true,
					"gridTiles": [{"px": [0, 0], "src": [0, 0], "f": 0, "t": 0}]
				},
				{
					"__identifier": "Walls",
					"__type": "IntGrid",
					"__cWid": 2,
					"__cHei": 1,
					"__gridSize": 16,
					"__opacity": 1,
					"layerDefUid": 20,
					"visible": true,
					"intGridCsv": [1, 0]
				}
			]
		}`),
		"world/Level_1.ldtkl": []byte(`{
			"identifier": "Level_1",
			"iid": "lvl-1",
			"uid": 1,
			"pxWid": 32,
			"pxHei": 16,
			"layerInstances": [
				{
					"__identifier": "Walls",
					"__type": "IntGrid",
					"__cWid": 2,
					"__cHei": 1,
					"__gridSize": 16,
					"__opacity": 1,
					"layerDefUid": 20,
					"visible": true,
					"intGridCsv": [0, 1]
				}
			]
		}`),
	}

	var reads []string
	opts := tilemap.LDtkOptions{
		ResolveImage: func(relPath string) core.ImageSource { return core.ImageSource{URI: "asset:" + relPath} },
		LoadExternalLevel: func(relPath string) ([]byte, error) {
			reads = append(reads, relPath)
			b, ok := levelFiles[relPath]
			if !ok {
				return nil, errors.New("not found")
			}
			return b, nil
		},
	}

	// LoadLDtkWith reads only the requested external level.
	m0, err := tilemap.LoadLDtkWith(projectJSON, "Level_0", opts)
	if err != nil {
		t.Fatalf("LoadLDtkWith: %v", err)
	}
	if len(reads) != 1 || reads[0] != "world/Level_0.ldtkl" {
		t.Fatalf("LoadLDtkWith reads = %v, want [world/Level_0.ldtkl]", reads)
	}
	if m0.TileAt(0, 0, 0) != 1 || m0.FlagsAt(0, 0) != tilemap.TileSolid || m0.FlagsAt(1, 0) != 0 {
		t.Fatalf("Level_0 tile=%d flags=(%v,%v)", m0.TileAt(0, 0, 0), m0.FlagsAt(0, 0), m0.FlagsAt(1, 0))
	}
	if z, ok := m0.Properties.String("zone"); !ok || z != "entrance" {
		t.Fatalf("Level_0 zone = (%q, %v), want (entrance, true)", z, ok)
	}
	if sp := m0.ObjectByIID("spawn-0"); sp == nil || sp.Name != "Spawn" {
		t.Fatalf("Level_0 ObjectByIID(spawn-0) = %+v", sp)
	}

	// LoadLDtkAllWith loads every external level.
	reads = nil
	all, err := tilemap.LoadLDtkAllWith(projectJSON, opts)
	if err != nil {
		t.Fatalf("LoadLDtkAllWith: %v", err)
	}
	if len(all) != 2 || all["Level_0"].FlagsAt(0, 0) != tilemap.TileSolid || all["Level_1"].FlagsAt(1, 0) != tilemap.TileSolid {
		t.Fatalf("LoadLDtkAllWith levels = %+v", all)
	}

	// LoadLDtkWorldWith defers .ldtkl reads until WorldLevel.Load is called.
	reads = nil
	w, err := tilemap.LoadLDtkWorldWith(projectJSON, "", opts)
	if err != nil {
		t.Fatalf("LoadLDtkWorldWith: %v", err)
	}
	if len(reads) != 0 {
		t.Fatalf("LoadLDtkWorldWith eagerly read external levels: %v", reads)
	}
	m1, err := w.LoadLevel("Level_1")
	if err != nil {
		t.Fatalf("LoadLevel(Level_1): %v", err)
	}
	if len(reads) != 1 || reads[0] != "world/Level_1.ldtkl" || m1.FlagsAt(1, 0) != tilemap.TileSolid {
		t.Fatalf("LoadLevel(Level_1) reads=%v flags=%v", reads, m1.FlagsAt(1, 0))
	}

	// Missing LoadExternalLevel callback returns an actionable *loaderr.Error pointing at externalRelPath.
	_, err = tilemap.LoadLDtkWith(projectJSON, "Level_0", tilemap.LDtkOptions{})
	if err == nil {
		t.Fatal("expected error when LoadExternalLevel is nil")
	}
	le, ok := loaderr.As(err)
	if !ok || le.Field != "levels[0].externalRelPath" || le.Line == 0 || le.Fix == "" {
		t.Fatalf("missing callback error = %v (loaderr=%+v), want loaderr on levels[0].externalRelPath", err, le)
	}

	// Read error wraps underlying error at externalRelPath.
	sentinel := errors.New("disk offline")
	_, err = tilemap.LoadLDtkWith(projectJSON, "Level_0", tilemap.LDtkOptions{
		LoadExternalLevel: func(string) ([]byte, error) { return nil, sentinel },
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("read error = %v, want errors.Is(sentinel)", err)
	}
	if le, ok := loaderr.As(err); !ok || le.Field != "levels[0].externalRelPath" {
		t.Fatalf("read error loaderr = %+v, want field levels[0].externalRelPath", le)
	}

	// Malformed JSON and invalid layer inside .ldtkl point at the .ldtkl file.
	_, err = tilemap.LoadLDtkWith(projectJSON, "Level_0", tilemap.LDtkOptions{
		LoadExternalLevel: func(string) ([]byte, error) { return []byte(`{"layerInstances": [`), nil },
	})
	if le, ok := loaderr.As(err); !ok || le.File != "world/Level_0.ldtkl" || le.Line == 0 {
		t.Fatalf("malformed .ldtkl error = %v (loaderr=%+v), want File=world/Level_0.ldtkl", err, le)
	}
	_, err = tilemap.LoadLDtkWith(projectJSON, "Level_0", tilemap.LDtkOptions{
		LoadExternalLevel: func(string) ([]byte, error) {
			return []byte(`{"identifier":"Level_0","pxWid":32,"pxHei":16,"layerInstances":[{"__identifier":"Bad","__type":"Tiles","__cWid":-4,"__cHei":1}]}`), nil
		},
	})
	if le, ok := loaderr.As(err); !ok || le.File != "world/Level_0.ldtkl" || le.Field != "layerInstances[0].__cWid" {
		t.Fatalf("invalid .ldtkl layer error = %v (loaderr=%+v), want File=world/Level_0.ldtkl Field=layerInstances[0].__cWid", err, le)
	}

	// externalLevels: true with null layerInstances and missing externalRelPath reports actionable error.
	missingRel := []byte(`{"defaultGridSize":16,"externalLevels":true,"levels":[{"identifier":"L0","pxWid":16,"pxHei":16,"layerInstances":null}]}`)
	_, err = tilemap.LoadLDtkWith(missingRel, "L0", opts)
	if le, ok := loaderr.As(err); !ok || le.Field != "levels[0].externalRelPath" || le.Fix == "" {
		t.Fatalf("missing externalRelPath error = %v (loaderr=%+v), want field levels[0].externalRelPath", err, le)
	}
}

func TestLoadLDtkBackgroundAndLayerParallax(t *testing.T) {
	raw := []byte(`{
		"defaultGridSize": 16,
		"defaultLevelBgColor": "#102030",
		"defs": {
			"tilesets": [
				{"uid": 1, "identifier": "Tiles", "relPath": "tiles.png", "pxWid": 32, "pxHei": 16, "tileGridSize": 16, "__cWid": 2, "__cHei": 1}
			],
			"layers": [
				{"uid": 10, "identifier": "SkyTiles", "type": "Tiles", "gridSize": 16, "parallaxFactorX": 0.5, "parallaxFactorY": 0.25, "parallaxScaling": true},
				{"uid": 11, "identifier": "FixedLayer", "type": "Tiles", "gridSize": 16, "parallaxFactorX": 1.0, "parallaxFactorY": 0.0, "parallaxScaling": false},
				{"uid": 12, "identifier": "ForegroundEntities", "type": "Entities", "gridSize": 16, "parallaxFactorX": -0.5, "parallaxFactorY": 0.5}
			]
		},
		"levels": [
			{
				"identifier": "BgLevel",
				"uid": 0,
				"pxWid": 64,
				"pxHei": 48,
				"bgRelPath": "bg/sky.png",
				"bgColor": "#112233",
				"__bgColor": "#112233",
				"bgPivotX": 0.5,
				"bgPivotY": 0.25,
				"__bgPos": {
					"topLeftPx": [10, 20],
					"scale": [2, 1.5],
					"cropRect": [4, 8, 32, 24]
				},
				"layerInstances": [
					{
						"__identifier": "ForegroundEntities",
						"__type": "Entities",
						"__cWid": 4,
						"__cHei": 3,
						"__gridSize": 16,
						"__opacity": 1,
						"layerDefUid": 12,
						"visible": true,
						"entityInstances": [
							{"__identifier": "Marker", "iid": "m-1", "px": [0, 0], "width": 0, "height": 0}
						]
					},
					{
						"__identifier": "FixedLayer",
						"__type": "Tiles",
						"__cWid": 4,
						"__cHei": 3,
						"__gridSize": 16,
						"__opacity": 1,
						"__tilesetDefUid": 1,
						"layerDefUid": 11,
						"visible": true,
						"gridTiles": [{"px": [0, 0], "src": [16, 0], "f": 0, "t": 1}]
					},
					{
						"__identifier": "SkyTiles",
						"__type": "Tiles",
						"__cWid": 4,
						"__cHei": 3,
						"__gridSize": 16,
						"__opacity": 1,
						"__tilesetDefUid": 1,
						"layerDefUid": 10,
						"visible": true,
						"gridTiles": [{"px": [0, 0], "src": [0, 0], "f": 0, "t": 0}]
					}
				]
			}
		]
	}`)

	resolve := func(rel string) core.ImageSource { return core.ImageSource{URI: "asset:" + rel} }
	m, err := tilemap.LoadLDtk(raw, "BgLevel", resolve)
	if err != nil {
		t.Fatalf("LoadLDtk: %v", err)
	}

	if m.BackgroundColor != core.RGB(0x112233) {
		t.Fatalf("BackgroundColor = %#08x, want %#08x", uint32(m.BackgroundColor), uint32(core.RGB(0x112233)))
	}
	if len(m.ImageLayers) != 1 {
		t.Fatalf("len(ImageLayers) = %d, want 1", len(m.ImageLayers))
	}
	bg := m.ImageLayers[0]
	if bg.Image.URI != "asset:bg/sky.png" ||
		bg.OffsetX != 10 || bg.OffsetY != 20 ||
		bg.SourceX != 4 || bg.SourceY != 8 || bg.SourceWidth != 32 || bg.SourceHeight != 24 ||
		bg.Width != 64 || bg.Height != 36 || !bg.Visible || bg.Opacity != 1 {
		t.Fatalf("bg ImageLayer = %+v", bg)
	}
	if c, ok := bg.Properties.Color("bgColor"); !ok || c != core.RGB(0x112233) {
		t.Fatalf("bg.Properties.Color(bgColor) = (%#08x, %v)", uint32(c), ok)
	}
	if px, ok := bg.Properties.Float("bgPivotX"); !ok || px != 0.5 {
		t.Fatalf("bgPivotX = (%v, %v), want (0.5, true)", px, ok)
	}
	if py, ok := bg.Properties.Float("bgPivotY"); !ok || py != 0.25 {
		t.Fatalf("bgPivotY = (%v, %v), want (0.25, true)", py, ok)
	}

	// Verify layer parallax mapping (LDtk factor f -> tilemap parallax 1 - f).
	sky := m.Layer("SkyTiles")
	if sky == nil || sky.ParallaxX != 0.5 || sky.ParallaxY != 0.75 || !sky.HasParallax {
		t.Fatalf("SkyTiles parallax = %+v, want (0.5, 0.75, true)", sky)
	}
	if ps, ok := sky.Properties.Bool("parallaxScaling"); !ok || !ps {
		t.Fatalf("SkyTiles parallaxScaling = (%v, %v), want (true, true)", ps, ok)
	}
	fixed := m.Layer("FixedLayer")
	if fixed == nil || fixed.ParallaxX != 0 || fixed.ParallaxY != 1 || !fixed.HasParallax {
		t.Fatalf("FixedLayer parallax = %+v, want (0, 1, true)", fixed)
	}
	if ps, ok := fixed.Properties.Bool("parallaxScaling"); !ok || ps {
		t.Fatalf("FixedLayer parallaxScaling = (%v, %v), want (false, true)", ps, ok)
	}
	fgEnt := m.ObjectLayer("ForegroundEntities")
	if fgEnt == nil || fgEnt.ParallaxX != 1.5 || fgEnt.ParallaxY != 0.5 || !fgEnt.HasParallax {
		t.Fatalf("ForegroundEntities parallax = %+v, want (1.5, 0.5, true)", fgEnt)
	}

	// Verify exact draw ops: background ImageLayer draws first with cropped source rect, then SkyTiles and FixedLayer shift by (cam - level center) * ldtkParallaxFactor, with the 64x48 level centered at (32, 24).
	bgImg := core.ImageSource{URI: "asset:bg/sky.png"}
	tilesImg := core.ImageSource{URI: "asset:tiles.png"}
	cam := &tilemap.Camera{X: 100, Y: 40, Width: 400, Height: 400}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{TestID: "ldtk", Style: core.Style{Width: core.Pt(400), Height: core.Pt(400)}, Draw: func(d *core.Drawing, _ core.Size) {
				m.Draw(d, cam)
			}},
			core.Canvas{TestID: "want", Style: core.Style{Width: core.Pt(400), Height: core.Pt(400)}, Draw: func(d *core.Drawing, _ core.Size) {
				// Bottom background image layer with cropRect=(4,8,32,24) scaled by (2,1.5) -> (64,36) at (10,20).
				d.DrawImageFrom(bgImg, 4, 8, 32, 24, 10, 20, 64, 36)
				// SkyTiles: parallax (0.5, 0.75) -> offset += ((100-32)*0.5, (40-24)*0.25) = (34, 4).
				d.DrawImageFrom(tilesImg, 0, 0, 16, 16, 34, 4, 16, 16)
				// FixedLayer: parallax (0, 1) -> offset += ((100-32)*1, (40-24)*0) = (68, 0).
				d.DrawImageFrom(tilesImg, 16, 0, 16, 16, 68, 0, 16, 16)
			}},
		}}
	})
	sameOps(t, app.Find("ldtk").Drawing, app.Find("want").Drawing)
}

// A parallax layer in a level far from world (0, 0) sits unshifted when the camera centers on that level, as in LDtk, rather than being displaced by the level's distance from the world origin.
func TestLoadLDtkParallaxIsMeasuredFromLevelCenter(t *testing.T) {
	raw := []byte(`{
		"defaultGridSize": 16,
		"worldLayout": "Free",
		"defs": {
			"tilesets": [{"uid": 1, "identifier": "Tiles", "relPath": "tiles.png", "pxWid": 32, "pxHei": 16, "tileGridSize": 16, "__cWid": 2, "__cHei": 1}],
			"layers": [{"uid": 10, "identifier": "Far", "type": "Tiles", "gridSize": 16, "parallaxFactorX": 0.5, "parallaxFactorY": 0.5, "parallaxScaling": false}]
		},
		"levels": [
			{"identifier": "Start", "uid": 0, "worldX": 0, "worldY": 0, "pxWid": 64, "pxHei": 48, "layerInstances": []},
			{
				"identifier": "Far_Level", "uid": 1, "worldX": 4096, "worldY": 512, "pxWid": 64, "pxHei": 48,
				"layerInstances": [
					{"__identifier": "Far", "__type": "Tiles", "__cWid": 4, "__cHei": 3, "__gridSize": 16, "__opacity": 1, "__tilesetDefUid": 1, "layerDefUid": 10, "visible": true,
						"gridTiles": [{"px": [0, 0], "src": [0, 0], "f": 0, "t": 0}]}
				]
			}
		]
	}`)
	resolve := func(rel string) core.ImageSource { return core.ImageSource{URI: "asset:" + rel} }
	m, err := tilemap.LoadLDtk(raw, "Far_Level", resolve)
	if err != nil {
		t.Fatalf("LoadLDtk: %v", err)
	}
	if m.ParallaxOrigin == nil || *m.ParallaxOrigin != (core.Point{X: 32, Y: 24}) {
		t.Fatalf("ParallaxOrigin = %v, want (32, 24)", m.ParallaxOrigin)
	}
	tilesImg := core.ImageSource{URI: "asset:tiles.png"}
	centered := &tilemap.Camera{X: 4096 + 32, Y: 512 + 24, Width: 400, Height: 400}
	right := &tilemap.Camera{X: 4096 + 32 + 20, Y: 512 + 24, Width: 400, Height: 400}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{TestID: "centered", Style: core.Style{Width: core.Pt(200), Height: core.Pt(200)}, Draw: func(d *core.Drawing, _ core.Size) {
				m.Draw(d, centered)
			}},
			core.Canvas{TestID: "right", Style: core.Style{Width: core.Pt(200), Height: core.Pt(200)}, Draw: func(d *core.Drawing, _ core.Size) {
				m.Draw(d, right)
			}},
			core.Canvas{TestID: "wantCentered", Style: core.Style{Width: core.Pt(200), Height: core.Pt(200)}, Draw: func(d *core.Drawing, _ core.Size) {
				d.DrawImageFrom(tilesImg, 0, 0, 16, 16, 4096, 512, 16, 16)
			}},
			core.Canvas{TestID: "wantRight", Style: core.Style{Width: core.Pt(200), Height: core.Pt(200)}, Draw: func(d *core.Drawing, _ core.Size) {
				// Moving the camera 20 px right moves a factor-0.5 layer 10 px right.
				d.DrawImageFrom(tilesImg, 0, 0, 16, 16, 4096+10, 512, 16, 16)
			}},
		}}
	})
	sameOps(t, app.Find("centered").Drawing, app.Find("wantCentered").Drawing)
	sameOps(t, app.Find("right").Drawing, app.Find("wantRight").Drawing)
}

// LoadLDtk and LoadLDtkAll keep linear-layout levels at Origin (0, 0), as before LoadLDtkWorld learned to place them contiguously.
func TestLoadLDtkLinearLevelsKeepZeroOrigin(t *testing.T) {
	for _, layout := range []string{"LinearHorizontal", "LinearVertical"} {
		t.Run(layout, func(t *testing.T) {
			raw := []byte(`{
				"defaultGridSize": 16,
				"worldLayout": "` + layout + `",
				"levels": [
					{"identifier": "Stage_1", "uid": 1, "worldX": -1, "worldY": -1, "pxWid": 640, "pxHei": 480, "layerInstances": []},
					{"identifier": "Stage_2", "uid": 2, "worldX": -1, "worldY": -1, "pxWid": 640, "pxHei": 480, "layerInstances": []},
					{"identifier": "Stage_3", "uid": 3, "worldX": -1, "worldY": -1, "pxWid": 320, "pxHei": 240, "layerInstances": []}
				]
			}`)
			m, err := tilemap.LoadLDtk(raw, "Stage_3", nil)
			if err != nil {
				t.Fatalf("LoadLDtk: %v", err)
			}
			if m.Origin != (core.Point{}) {
				t.Fatalf("LoadLDtk(Stage_3).Origin = %+v, want (0, 0)", m.Origin)
			}
			all, err := tilemap.LoadLDtkAll(raw, nil)
			if err != nil {
				t.Fatalf("LoadLDtkAll: %v", err)
			}
			for id, lm := range all {
				if lm.Origin != (core.Point{}) {
					t.Fatalf("LoadLDtkAll[%s].Origin = %+v, want (0, 0)", id, lm.Origin)
				}
			}
		})
	}
}

func TestLoadLDtkEntityIIDAndEntityRef(t *testing.T) {
	raw := []byte(`{
		"defaultGridSize": 16,
		"worldLayout": "Free",
		"levels": [
			{
				"identifier": "RoomA",
				"iid": "lvl-a",
				"uid": 1,
				"worldX": 0,
				"worldY": 0,
				"pxWid": 64,
				"pxHei": 64,
				"layerInstances": [
					{
						"__identifier": "Entities",
						"__type": "Entities",
						"__cWid": 4,
						"__cHei": 4,
						"__gridSize": 16,
						"__opacity": 1,
						"visible": true,
						"entityInstances": [
							{
								"__identifier": "Switch",
								"iid": "sw-1",
								"px": [16, 16],
								"width": 16,
								"height": 16,
								"fieldInstances": [
									{
										"__identifier": "target",
										"__type": "EntityRef",
										"__value": {"entityIid": "door-1", "layerIid": "lay-b", "levelIid": "lvl-b", "worldIid": "wld-1"}
									},
									{
										"__identifier": "patrol",
										"__type": "Array<EntityRef>",
										"__value": [
											{"entityIid": "wp-1", "layerIid": "lay-a", "levelIid": "lvl-a", "worldIid": "wld-1"},
											{"entityIid": "door-1", "layerIid": "lay-b", "levelIid": "lvl-b", "worldIid": "wld-1"}
										]
									},
									{
										"__identifier": "optionalRef",
										"__type": "EntityRef",
										"__value": null
									}
								]
							},
							{
								"__identifier": "Waypoint",
								"iid": "wp-1",
								"px": [48, 16],
								"width": 0,
								"height": 0,
								"fieldInstances": []
							}
						]
					}
				]
			},
			{
				"identifier": "RoomB",
				"iid": "lvl-b",
				"uid": 2,
				"worldX": 64,
				"worldY": 0,
				"pxWid": 64,
				"pxHei": 64,
				"layerInstances": [
					{
						"__identifier": "Entities",
						"__type": "Entities",
						"__cWid": 4,
						"__cHei": 4,
						"__gridSize": 16,
						"__opacity": 1,
						"visible": true,
						"entityInstances": [
							{
								"__identifier": "Door",
								"iid": "door-1",
								"px": [0, 32],
								"width": 16,
								"height": 32,
								"fieldInstances": []
							}
						]
					}
				]
			}
		]
	}`)

	world, err := tilemap.LoadLDtkWorld(raw, "", nil)
	if err != nil {
		t.Fatalf("LoadLDtkWorld: %v", err)
	}
	if lvl := world.LevelByIID("lvl-b"); lvl == nil || lvl.ID != "RoomB" {
		t.Fatalf("LevelByIID(lvl-b) = %+v, want RoomB", lvl)
	}
	if world.LevelByIID("") != nil || world.LevelByIID("missing") != nil {
		t.Fatal("LevelByIID should return nil for empty/missing IID")
	}

	stream := tilemap.NewWorldStream(tilemap.WorldStreamConfig{World: world})
	stream.Update(core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 128, Height: 64}})

	roomA := stream.Map("RoomA")
	sw := roomA.ObjectByIID("sw-1")
	if sw == nil || sw.IID != "sw-1" || sw.Name != "Switch" {
		t.Fatalf("roomA.ObjectByIID(sw-1) = %+v", sw)
	}
	if roomA.ObjectByIID("") != nil || roomA.ObjectByIID("door-1") != nil {
		t.Fatal("roomA.ObjectByIID returned unexpected object")
	}

	ref, ok := sw.Properties.EntityRef("target")
	wantRef := tilemap.EntityRef{EntityIID: "door-1", LayerIID: "lay-b", LevelIID: "lvl-b", WorldIID: "wld-1"}
	if !ok || ref != wantRef {
		t.Fatalf("target EntityRef = (%+v, %v), want (%+v, true)", ref, ok, wantRef)
	}
	if _, ok := sw.Properties.EntityRef("optionalRef"); ok {
		t.Fatal("null optionalRef should not return ok=true from EntityRef")
	}

	patrol, ok := sw.Properties.EntityRefs("patrol")
	if !ok || len(patrol) != 2 || patrol[0].EntityIID != "wp-1" || patrol[1].EntityIID != "door-1" {
		t.Fatalf("patrol EntityRefs = (%+v, %v)", patrol, ok)
	}

	// Resolve cross-level EntityRef via WorldStream.ObjectByIID.
	door, doorLvl, doorMap := stream.ObjectByIID(ref.EntityIID)
	if door == nil || door.Name != "Door" || door.IID != "door-1" || doorLvl == nil || doorLvl.ID != "RoomB" || doorMap == nil || doorMap.Origin != (core.Point{X: 64, Y: 0}) {
		t.Fatalf("stream.ObjectByIID(door-1) = (%+v, %+v, %+v)", door, doorLvl, doorMap)
	}
	if o, l, m := stream.ObjectByIID("missing"); o != nil || l != nil || m != nil {
		t.Fatalf("stream.ObjectByIID(missing) = (%v, %v, %v), want nil", o, l, m)
	}
}

func TestLoadLDtkTileAlpha(t *testing.T) {
	raw := []byte(`{
		"defaultGridSize": 16,
		"defs": {
			"tilesets": [
				{"uid": 1, "identifier": "Tiles", "relPath": "tiles.png", "pxWid": 32, "pxHei": 16, "tileGridSize": 16, "__cWid": 2, "__cHei": 1}
			]
		},
		"levels": [
			{
				"identifier": "AlphaLevel",
				"uid": 0,
				"pxWid": 64,
				"pxHei": 16,
				"layerInstances": [
					{
						"__identifier": "Mist",
						"__type": "AutoLayer",
						"__cWid": 4,
						"__cHei": 1,
						"__gridSize": 16,
						"__opacity": 0.5,
						"__tilesetDefUid": 1,
						"visible": true,
						"autoLayerTiles": [
							{"px": [0, 0], "src": [0, 0], "f": 0, "t": 0, "a": 1.0},
							{"px": [16, 0], "src": [16, 0], "f": 0, "t": 1, "a": 0.5},
							{"px": [32, 0], "src": [0, 0], "f": 0, "t": 0, "a": 0.0},
							{"px": [48, 0], "src": [16, 0], "f": 0, "t": 1},
							{"px": [0, 0], "src": [16, 0], "f": 0, "t": 1, "a": 0.4}
						]
					}
				]
			}
		]
	}`)

	px := image.NewRGBA(image.Rect(0, 0, 32, 16))
	for y := range 16 {
		for x := range 32 {
			px.SetRGBA(x, y, color.RGBA{R: 200, G: 100, B: 40, A: 255})
		}
	}
	img := core.ImageSource{URI: "asset:tiles.png", Pixels: px}
	m, err := tilemap.LoadLDtk(raw, "AlphaLevel", func(string) core.ImageSource { return img })
	if err != nil {
		t.Fatalf("LoadLDtk: %v", err)
	}
	if len(m.Layers) != 2 || m.Layers[0].Name != "Mist" || m.Layers[1].Name != "Mist#2" {
		t.Fatalf("Layers = %+v, want [Mist, Mist#2]", m.Layers)
	}
	if got := m.Layers[0].TileAlphaAt(0, 0); got != 1 {
		t.Fatalf("Mist(0,0) alpha = %v, want 1", got)
	}
	if got := m.Layers[0].TileAlphaAt(1, 0); got != 0.5 {
		t.Fatalf("Mist(1,0) alpha = %v, want 0.5", got)
	}
	if got := m.Layers[0].TileAlphaAt(2, 0); got != 0 {
		t.Fatalf("Mist(2,0) alpha = %v, want 0", got)
	}
	if got := m.Layers[0].TileAlphaAt(3, 0); got != 1 {
		t.Fatalf("Mist(3,0) alpha = %v, want 1 (default)", got)
	}
	if got := m.Layers[1].TileAlphaAt(0, 0); got != 0.4 {
		t.Fatalf("Mist#2(0,0) alpha = %v, want 0.4", got)
	}

	// Verify exact live draw ops: layer Opacity=0.5 combines multiplicatively with tile alpha (0.5*0.5=0.25, 0.5*0.4=0.2), and alpha=0 is skipped.
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{TestID: "ldtk", Style: core.Style{Width: core.Pt(64), Height: core.Pt(16)}, Draw: func(d *core.Drawing, _ core.Size) {
				m.Draw(d, nil)
			}},
			core.Canvas{TestID: "want", Style: core.Style{Width: core.Pt(64), Height: core.Pt(16)}, Draw: func(d *core.Drawing, _ core.Size) {
				// Mist (opacity 0.5):
				// (0,0) a=1 -> layer alpha 0.5
				d.Save().SetAlpha(0.5)
				d.DrawImageFrom(img, 0, 0, 16, 16, 0, 0, 16, 16)
				// (1,0) a=0.5 -> combined alpha 0.25
				d.Save().SetAlpha(0.25)
				d.DrawImageFrom(img, 16, 0, 16, 16, 16, 0, 16, 16)
				d.Restore()
				// (2,0) a=0 -> skipped
				// (3,0) a=1 -> restored layer alpha 0.5
				d.DrawImageFrom(img, 16, 0, 16, 16, 48, 0, 16, 16)
				d.Restore()
				// Mist#2 (opacity 0.5): (0,0) a=0.4 -> combined alpha 0.2
				d.Save().SetAlpha(0.2)
				d.DrawImageFrom(img, 16, 0, 16, 16, 0, 0, 16, 16)
				d.Restore()
			}},
		}}
	})
	sameOps(t, app.Find("ldtk").Drawing, app.Find("want").Drawing)

	// Verify CacheStaticLayer bakes per-tile alpha into RGBA pixels.
	rgba, _, err := m.CacheStaticLayer(0, nil)
	if err != nil {
		t.Fatalf("CacheStaticLayer: %v", err)
	}
	if a := rgba.RGBAAt(2, 2).A; a != 255 {
		t.Fatalf("cached (0,0) alpha = %d, want 255", a)
	}
	if a := rgba.RGBAAt(18, 2).A; a < 126 || a > 129 {
		t.Fatalf("cached (1,0) alpha = %d, want ~128", a)
	}
	if a := rgba.RGBAAt(34, 2).A; a != 0 {
		t.Fatalf("cached (2,0) alpha = %d, want 0 (transparent)", a)
	}

	// Verify SetAtlasBatching(true) and YSort also honor per-tile alpha.
	m.ClearLayerCache(0)
	m.SetAtlasBatching(true)
	var dBatched core.Drawing
	m.DrawLayer(&dBatched, &m.Layers[0], nil)
	hasAlphaQuarter := false
	for _, op := range dBatched.Ops {
		if op.Kind == core.DrawAlpha && op.A() == 0.25 {
			hasAlphaQuarter = true
			break
		}
	}
	if !hasAlphaQuarter {
		t.Fatalf("atlas-batched draw with TileAlphas did not emit SetAlpha(0.25): %+v", dBatched.Ops)
	}

	m.SetAtlasBatching(false)
	m.Layers[0].YSort = true
	var dYSort core.Drawing
	m.DrawLayer(&dYSort, &m.Layers[0], nil)
	hasAlphaQuarter = false
	for _, op := range dYSort.Ops {
		if op.Kind == core.DrawAlpha && op.A() == 0.25 {
			hasAlphaQuarter = true
			break
		}
	}
	if !hasAlphaQuarter {
		t.Fatalf("YSort draw with TileAlphas did not emit SetAlpha(0.25): %+v", dYSort.Ops)
	}
}

func TestLoadLDtkExternalRelPathValidation(t *testing.T) {
	badPaths := []struct {
		name string
		rel  string
	}{
		{name: "parent_traversal", rel: `../escape.ldtkl`},
		{name: "nested_parent_traversal", rel: `sub/../../escape.ldtkl`},
		{name: "absolute_unix", rel: `/etc/passwd`},
		{name: "windows_drive_backslash", rel: `C:\\levels\\L0.ldtkl`},
		{name: "windows_drive_slash", rel: `C:/levels/L0.ldtkl`},
		{name: "backslash_separator", rel: `sub\\L0.ldtkl`},
		{name: "nul_byte", rel: `world/L0\u0000.ldtkl`},
		{name: "dot", rel: `.`},
		{name: "dotdot", rel: `..`},
	}
	for _, tc := range badPaths {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(`{"defaultGridSize":16,"externalLevels":true,"levels":[{"identifier":"L0","pxWid":16,"pxHei":16,"externalRelPath":"` + tc.rel + `","layerInstances":null}]}`)
			called := false
			_, err := tilemap.LoadLDtkWith(raw, "L0", tilemap.LDtkOptions{
				LoadExternalLevel: func(string) ([]byte, error) {
					called = true
					return []byte(`{"identifier":"L0","pxWid":16,"pxHei":16,"layerInstances":[]}`), nil
				},
			})
			if err == nil {
				t.Fatalf("LoadLDtkWith(%q) succeeded, want error", tc.rel)
			}
			if called {
				t.Fatalf("LoadExternalLevel callback was invoked for invalid path %q", tc.rel)
			}
			le, ok := loaderr.As(err)
			if !ok || le.Field != "levels[0].externalRelPath" || le.Fix == "" {
				t.Fatalf("error = %v (loaderr=%+v), want loaderr on levels[0].externalRelPath", err, le)
			}
		})
	}
}

func TestLoadLDtkOmittedLayerDefUIDFallsBackToName(t *testing.T) {
	raw := []byte(`{
		"defaultGridSize": 16,
		"defs": {
			"tilesets": [{"uid": 1, "identifier": "T", "relPath": "t.png", "pxWid": 16, "pxHei": 16, "tileGridSize": 16, "__cWid": 1, "__cHei": 1}],
			"layers": [
				{"uid": 0, "identifier": "WrongZeroUID", "type": "Tiles", "gridSize": 16, "parallaxFactorX": 0.9, "parallaxFactorY": 0.9},
				{"uid": 5, "identifier": "Target", "type": "Tiles", "gridSize": 16, "parallaxFactorX": 0.25, "parallaxFactorY": 0.5}
			]
		},
		"levels": [
			{
				"identifier": "L0",
				"pxWid": 16,
				"pxHei": 16,
				"layerInstances": [
					{
						"__identifier": "Target",
						"__type": "Tiles",
						"__cWid": 1,
						"__cHei": 1,
						"__gridSize": 16,
						"__tilesetDefUid": 1,
						"visible": true,
						"gridTiles": [{"px": [0, 0], "src": [0, 0], "f": 0, "t": 0}]
					}
				]
			}
		]
	}`)
	m, err := tilemap.LoadLDtk(raw, "L0", nil)
	if err != nil {
		t.Fatalf("LoadLDtk: %v", err)
	}
	l := m.Layer("Target")
	if l == nil || l.ParallaxX != 0.75 || l.ParallaxY != 0.5 {
		t.Fatalf("Target parallax = %+v, want (0.75, 0.5) from name fallback rather than uid 0", l)
	}
}

func TestTileAlphasResetOnOverwriteAndBoundsAndClamping(t *testing.T) {
	ts := tilemap.NewGridTileset(1, core.ImageSource{URI: "asset:t.png"}, 16, 16, 2, 2)
	m := tilemap.New(3, 2, 16, 16, ts)
	l := tilemap.NewTileLayer("g", 3, 2, []uint32{1, 1, 1, 1, 1, 1})
	l.TileAlphas = []float32{0.5, 0.25, 0.4, float32(math.NaN()), -0.5, 1.5, 0.1} // extra element to test row>=Height guard
	m.Layers = []tilemap.TileLayer{l}

	// Clamping and bounds/overflow guards on TileAlphaAt.
	if got := m.Layers[0].TileAlphaAt(0, 1); got != 1 {
		t.Fatalf("TileAlphaAt(NaN) = %v, want 1", got)
	}
	if got := m.Layers[0].TileAlphaAt(1, 1); got != 0 {
		t.Fatalf("TileAlphaAt(-0.5) = %v, want 0", got)
	}
	if got := m.Layers[0].TileAlphaAt(2, 1); got != 1 {
		t.Fatalf("TileAlphaAt(1.5) = %v, want 1", got)
	}
	if got := m.Layers[0].TileAlphaAt(0, 2); got != 1 {
		t.Fatalf("TileAlphaAt(row>=Height) = %v, want 1", got)
	}
	if got := m.Layers[0].TileAlphaAt(0, math.MaxInt); got != 1 {
		t.Fatalf("TileAlphaAt(MaxInt) = %v, want 1", got)
	}

	// SetTile with SAME GID must still reset TileAlphas[0] to 1 and bump TileRevision.
	rev0 := m.TileRevision()
	m.SetTile(0, 0, 0, 1)
	if m.Layers[0].TileAlphaAt(0, 0) != 1 || m.TileRevision() <= rev0 {
		t.Fatalf("SetTile same GID: alpha=%v rev=%d (prev %d)", m.Layers[0].TileAlphaAt(0, 0), m.TileRevision(), rev0)
	}

	// SetTileAlt and SetTileCell with SAME GID/Alt must reset TileAlphas[1] to 1 and bump TileRevision.
	rev1 := m.TileRevision()
	m.SetTileAlt(0, 1, 0, 1, 0)
	if m.Layers[0].TileAlphaAt(1, 0) != 1 || m.TileRevision() <= rev1 {
		t.Fatalf("SetTileAlt same GID: alpha=%v rev=%d (prev %d)", m.Layers[0].TileAlphaAt(1, 0), m.TileRevision(), rev1)
	}
	m.Layers[0].TileAlphas[1] = 0.3
	rev1b := m.TileRevision()
	m.SetTileCell(0, 1, 0, tilemap.TileCell{GID: 1, Alt: 0})
	if m.Layers[0].TileAlphaAt(1, 0) != 1 || m.TileRevision() <= rev1b {
		t.Fatalf("SetTileCell same GID: alpha=%v rev=%d (prev %d)", m.Layers[0].TileAlphaAt(1, 0), m.TileRevision(), rev1b)
	}

	// FillRect with SAME GID must reset TileAlphas[2] to 1 and bump TileRevision.
	rev2 := m.TileRevision()
	m.FillRect(0, 2, 0, 1, 1, 1)
	if m.Layers[0].TileAlphaAt(2, 0) != 1 || m.TileRevision() <= rev2 {
		t.Fatalf("FillRect same GID: alpha=%v rev=%d (prev %d)", m.Layers[0].TileAlphaAt(2, 0), m.TileRevision(), rev2)
	}
}

func TestTileAlphasProjectedAndZAlternativeLayers(t *testing.T) {
	img := core.ImageSource{URI: "asset:t.png"}
	ts := tilemap.NewGridTileset(1, img, 16, 16, 2, 2)
	ts.TileAlternatives = map[uint32]map[int]tilemap.TileAlternative{
		0: {1: {Alt: 1, Z: 2}},
	}

	// 1. Isometric projected layer with TileAlphas (live and atlasBatching).
	iso := tilemap.New(2, 1, 16, 16, ts)
	iso.Orientation = tilemap.OrientationIsometric
	isoLayer := tilemap.NewTileLayer("iso", 2, 1, []uint32{1, 2})
	isoLayer.Opacity = 0.5
	isoLayer.TileAlphas = []float32{0.5, 0}
	iso.Layers = []tilemap.TileLayer{isoLayer}

	for _, batched := range []bool{false, true} {
		iso.SetAtlasBatching(batched)
		var d core.Drawing
		iso.Draw(&d, nil)
		gotAlpha, draws := float32(0), 0
		for _, op := range d.Ops {
			if op.Kind == core.DrawAlpha {
				gotAlpha = op.A()
			}
			if op.Kind == core.DrawImage {
				draws++
			}
		}
		if gotAlpha != 0.25 || draws != 1 {
			t.Fatalf("iso batched=%v: gotAlpha=%v draws=%d (ops=%+v), want alpha=0.25 draws=1", batched, gotAlpha, draws, d.Ops)
		}
	}

	// 2. Z-alternative layer (drawLayerFilterZ) with TileAlphas (live and atlasBatching).
	zm := tilemap.New(2, 1, 16, 16, ts)
	zLayer := tilemap.NewTileLayer("z", 2, 1, []uint32{1, 2})
	zLayer.Opacity = 0.5
	zm.Layers = []tilemap.TileLayer{zLayer}
	zm.SetTileAlt(0, 0, 0, 1, 1) // Z=2 triggers drawLayerFilterZ
	zm.Layers[0].TileAlphas = []float32{0.5, 0}

	for _, batched := range []bool{false, true} {
		zm.SetAtlasBatching(batched)
		var d core.Drawing
		zm.Draw(&d, nil)
		gotAlpha, draws := float32(0), 0
		for _, op := range d.Ops {
			if op.Kind == core.DrawAlpha {
				gotAlpha = op.A()
			}
			if op.Kind == core.DrawImage {
				draws++
			}
		}
		if gotAlpha != 0.25 || draws != 1 {
			t.Fatalf("altZ batched=%v: gotAlpha=%v draws=%d (ops=%+v), want alpha=0.25 draws=1", batched, gotAlpha, draws, d.Ops)
		}
	}
}

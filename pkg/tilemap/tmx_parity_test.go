package tilemap_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func TestTMXAndTSXWangSetsAndProbabilitiesEquivalenceAndRoundTrip(t *testing.T) {
	extTSJ := `{
		"name": "roads",
		"image": "roads.png",
		"imagewidth": 64,
		"tilewidth": 16,
		"tileheight": 16,
		"columns": 4,
		"tilecount": 16,
		"tiles": [
			{"id": 0, "probability": 0.75},
			{"id": 1, "probability": 0.25},
			{"id": 2, "probability": 0}
		],
		"wangsets": [
			{
				"name": "RoadEdges",
				"type": "edge",
				"class": "road-set",
				"tile": 0,
				"properties": [{"name": "layer", "type": "string", "value": "ground"}],
				"colors": [
					{"name": "Grass", "color": "#00ff00", "tile": 0, "probability": 1.0, "class": "biomes", "properties": [{"name": "walkable", "type": "bool", "value": true}]},
					{"name": "Road", "color": "#80ff8800", "tile": 1, "probability": 0.5, "class": "path"},
					{"name": "Blocked", "color": "#ff0000", "probability": 0}
				],
				"wangtiles": [
					{"tileid": 0, "wangid": [1, 0, 1, 0, 1, 0, 1, 0]},
					{"tileid": 1, "wangid": [2, 0, 2, 0, 2, 0, 2, 0]},
					{"tileid": 2, "wangid": [1, 0, 2, 0, 1, 0, 2, 0]}
				]
			}
		]
	}`

	extTSX := `<?xml version="1.0" encoding="UTF-8"?>
<tileset version="1.10" name="roads" tilewidth="16" tileheight="16" tilecount="16" columns="4">
 <image source="roads.png" width="64" height="64"/>
 <tile id="0" probability="0.75"/>
 <tile id="1" probability="0.25"/>
 <tile id="2" probability="0"/>
 <wangsets>
  <wangset name="RoadEdges" type="edge" class="road-set" tile="0">
   <properties>
    <property name="layer" value="ground"/>
   </properties>
   <wangcolor name="Grass" color="#00ff00" tile="0" probability="1" class="biomes">
    <properties>
     <property name="walkable" type="bool" value="true"/>
    </properties>
   </wangcolor>
   <wangcolor name="Road" color="#80ff8800" tile="1" probability="0.5" class="path"/>
   <wangcolor name="Blocked" color="#ff0000" probability="0"/>
   <wangtile tileid="0" wangid="1,0,1,0,1,0,1,0"/>
   <wangtile tileid="1" wangid="2, 0, 2, 0, 2, 0, 2, 0"/>
   <wangtile tileid="2" wangid="1,0,2,0,1,0,2,0"/>
  </wangset>
 </wangsets>
</tileset>`

	tmj := `{
		"width": 2, "height": 2, "tilewidth": 16, "tileheight": 16,
		"orientation": "orthogonal",
		"tilesets": [
			{
				"firstgid": 1,
				"name": "ground",
				"image": "ground.png",
				"tilewidth": 16,
				"tileheight": 16,
				"columns": 4,
				"tilecount": 16,
				"tiles": [
					{"id": 0, "probability": 2.5}
				],
				"wangsets": [
					{
						"name": "GroundCorners",
						"type": "corner",
						"class": "terrain-corners",
						"tile": -1,
						"colors": [
							{"name": "Grass", "color": "#22aa22", "tile": 0, "class": "flora"},
							{"name": "Dirt", "color": "#996633"}
						],
						"wangtiles": [
							{"tileid": 0, "wangid": [0, 1, 0, 1, 0, 1, 0, 1]},
							{"tileid": 1, "wangid": [0, 2, 0, 2, 0, 2, 0, 2]}
						]
					},
					{
						"name": "GroundMixed",
						"type": "mixed",
						"colors": [
							{"name": "Grass", "color": "#22aa22"},
							{"name": "Dirt", "color": "#996633"}
						],
						"wangtiles": [
							{"tileid": 0, "wangid": [1, 1, 1, 1, 1, 1, 1, 1]}
						]
					}
				]
			},
			{"firstgid": 17, "source": "sets/roads.tsj"}
		],
		"layers": [
			{"name": "ground", "type": "tilelayer", "width": 2, "height": 2, "data": [1, 2, 17, 18]}
		]
	}`

	tmx := `<?xml version="1.0" encoding="UTF-8"?>
<map version="1.10" orientation="orthogonal" width="2" height="2" tilewidth="16" tileheight="16">
 <tileset firstgid="1" name="ground" tilewidth="16" tileheight="16" tilecount="16" columns="4">
  <image source="ground.png" width="64" height="64"/>
  <tile id="0" probability="2.5"/>
  <wangsets>
   <wangset name="GroundCorners" type="corner" class="terrain-corners" tile="-1">
    <wangcolor name="Grass" color="#22aa22" tile="0" class="flora"/>
    <wangcolor name="Dirt" color="#996633"/>
    <wangtile tileid="0" wangid="0,1,0,1,0,1,0,1"/>
    <wangtile tileid="1" wangid="0,2,0,2,0,2,0,2"/>
   </wangset>
   <wangset name="GroundMixed" type="mixed">
    <wangcolor name="Grass" color="#22aa22"/>
    <wangcolor name="Dirt" color="#996633"/>
    <wangtile tileid="0" wangid="1,1,1,1,1,1,1,1"/>
   </wangset>
  </wangsets>
 </tileset>
 <tileset firstgid="17" source="sets/roads.tsx"/>
 <layer name="ground" width="2" height="2">
  <data encoding="csv">1,2,17,18</data>
 </layer>
</map>`

	loader := tilemap.TilesetLoader{
		LoadTileset: func(source string) ([]byte, error) {
			switch source {
			case "sets/roads.tsj":
				return []byte(extTSJ), nil
			case "sets/roads.tsx":
				return []byte(extTSX), nil
			default:
				return nil, fmt.Errorf("unexpected tileset %q", source)
			}
		},
	}

	mTMJ, err := tilemap.LoadTiled([]byte(tmj), loader)
	if err != nil {
		t.Fatalf("LoadTiled TMJ: %v", err)
	}
	mTMX, err := tilemap.LoadTiled([]byte(tmx), loader)
	if err != nil {
		t.Fatalf("LoadTiled TMX: %v", err)
	}
	assertEqualTilemaps(t, mTMX, mTMJ)

	// Cross-format: TMX -> TSJ and TMJ -> TSX also decode identically.
	tmxWithTSJ := strings.Replace(tmx, "sets/roads.tsx", "sets/roads.tsj", 1)
	tmjWithTSX := strings.Replace(tmj, "sets/roads.tsj", "sets/roads.tsx", 1)
	mCross1, err := tilemap.LoadTiled([]byte(tmxWithTSJ), loader)
	if err != nil {
		t.Fatalf("LoadTiled TMX->TSJ: %v", err)
	}
	mCross2, err := tilemap.LoadTiled([]byte(tmjWithTSX), loader)
	if err != nil {
		t.Fatalf("LoadTiled TMJ->TSX: %v", err)
	}
	assertEqualTilemaps(t, mCross1, mTMJ)
	assertEqualTilemaps(t, mCross2, mTMJ)

	// EncodeTiled round-trip preserves WangSet.Class, WangColor.Class, probabilities (including 0), and is idempotent.
	enc1, err := tilemap.EncodeTiled(mTMX)
	if err != nil {
		t.Fatalf("EncodeTiled #1: %v", err)
	}
	mBack, err := tilemap.LoadTiled(enc1, tilemap.TilesetLoader{})
	if err != nil {
		t.Fatalf("LoadTiled encoded: %v", err)
	}
	assertEqualTilemaps(t, mBack, mTMJ)

	enc2, err := tilemap.EncodeTiled(mBack)
	if err != nil {
		t.Fatalf("EncodeTiled #2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("EncodeTiled not idempotent:\n#1:\n%s\n#2:\n%s", enc1, enc2)
	}

	// Verify programmatic WangTile.Probability (without TileProbabilities populated) survives EncodeTiled -> LoadTiled.
	ts := tilemap.NewGridTileset(1, core.Src("tiles.png"), 16, 16, 2, 4)
	ts.WangSets = []tilemap.WangSet{{
		Name:     "Prog",
		Type:     tilemap.WangCorner,
		Class:    "prog-set",
		Tile:     0,
		FirstGID: 1,
		Colors: []tilemap.WangColor{
			{Name: "Grass", Color: core.RGB(0x00ff00), Tile: 0, Class: "biome-grass"},
		},
		WangTiles: []tilemap.WangTile{
			{TileID: 0, WangID: tilemap.WangID{0, 1, 0, 1, 0, 1, 0, 1}, Probability: 3.5},
			{TileID: 1, WangID: tilemap.WangID{0, 1, 0, 1, 0, 1, 0, 1}, Probability: 1},
		},
	}}
	prog := tilemap.New(1, 1, 16, 16, ts)
	prog.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("g", 1, 1, []uint32{1})}
	progEnc, err := tilemap.EncodeTiled(prog)
	if err != nil {
		t.Fatalf("EncodeTiled prog: %v", err)
	}
	progBack, err := tilemap.LoadTiled(progEnc, tilemap.TilesetLoader{})
	if err != nil {
		t.Fatalf("LoadTiled prog: %v", err)
	}
	wsBack := progBack.WangSet("Prog")
	if wsBack == nil || wsBack.Class != "prog-set" || wsBack.Colors[0].Class != "biome-grass" || wsBack.Colors[0].Probability != 1 {
		t.Fatalf("prog round-tripped WangSet = %+v", wsBack)
	}
	if wsBack.WangTiles[0].Probability != 3.5 || wsBack.WangTiles[1].Probability != 1 {
		t.Fatalf("prog round-tripped WangTile probs = (%v, %v), want (3.5, 1)", wsBack.WangTiles[0].Probability, wsBack.WangTiles[1].Probability)
	}
}

func TestTMXAndTSXWangSetAndProbabilityErrors(t *testing.T) {
	wrap := func(inner string) []byte {
		return []byte(`<?xml version="1.0" encoding="UTF-8"?>
<map width="2" height="2" tilewidth="16" tileheight="16">
 <tileset firstgid="1" name="t" tilewidth="16" tileheight="16" tilecount="4" columns="2">
` + inner + `
 </tileset>
</map>`)
	}

	var manyColors strings.Builder
	for i := range 256 {
		fmt.Fprintf(&manyColors, `    <wangcolor name="c%d" color="#ffffff"/>`+"\n", i)
	}
	hugeCommas := strings.Repeat("1,", 10000) + "1"

	cases := []struct {
		name      string
		xml       []byte
		wantField string
	}{
		{
			name:      "negative tile probability",
			xml:       wrap(`  <tile id="0" probability="-1"/>`),
			wantField: "tilesets[0].tiles[0].probability",
		},
		{
			name:      "NaN tile probability",
			xml:       wrap(`  <tile id="0" probability="NaN"/>`),
			wantField: "tilesets[0].tiles[0].probability",
		},
		{
			name:      "Inf tile probability",
			xml:       wrap(`  <tile id="0" probability="+Inf"/>`),
			wantField: "tilesets[0].tiles[0].probability",
		},
		{
			name:      "non-numeric tile probability",
			xml:       wrap(`  <tile id="0" probability="abc"/>`),
			wantField: "tilesets[0].tiles[0].probability",
		},
		{
			name:      "invalid wangset type",
			xml:       wrap(`  <wangsets><wangset name="w" type="hex"/></wangsets>`),
			wantField: "tilesets[0].wangsets[0].type",
		},
		{
			name:      "missing wangset type",
			xml:       wrap(`  <wangsets><wangset name="w"/></wangsets>`),
			wantField: "tilesets[0].wangsets[0].type",
		},
		{
			name:      "invalid wangcolor hex",
			xml:       wrap(`  <wangsets><wangset name="w" type="corner"><wangcolor name="g" color="not-hex"/></wangset></wangsets>`),
			wantField: "tilesets[0].wangsets[0].colors[0].color",
		},
		{
			name:      "negative wangcolor probability",
			xml:       wrap(`  <wangsets><wangset name="w" type="corner"><wangcolor name="g" probability="-0.5"/></wangset></wangsets>`),
			wantField: "tilesets[0].wangsets[0].colors[0].probability",
		},
		{
			name:      "NaN wangcolor probability",
			xml:       wrap(`  <wangsets><wangset name="w" type="corner"><wangcolor name="g" probability="NaN"/></wangset></wangsets>`),
			wantField: "tilesets[0].wangsets[0].colors[0].probability",
		},
		{
			name:      "too many wangcolors",
			xml:       wrap("  <wangsets>\n   <wangset name=\"w\" type=\"corner\">\n" + manyColors.String() + "   </wangset>\n  </wangsets>"),
			wantField: "tilesets[0].wangsets[0].colors",
		},
		{
			name:      "wrong wangid count short",
			xml:       wrap(`  <wangsets><wangset name="w" type="corner"><wangcolor name="g"/><wangtile tileid="0" wangid="0,1,0,1"/></wangset></wangsets>`),
			wantField: "tilesets[0].wangsets[0].wangtiles[0].wangid",
		},
		{
			name:      "wrong wangid count long",
			xml:       wrap(`  <wangsets><wangset name="w" type="corner"><wangcolor name="g"/><wangtile tileid="0" wangid="` + hugeCommas + `"/></wangset></wangsets>`),
			wantField: "tilesets[0].wangsets[0].wangtiles[0].wangid",
		},
		{
			name:      "missing wangid attribute",
			xml:       wrap(`  <wangsets><wangset name="w" type="corner"><wangcolor name="g"/><wangtile tileid="0"/></wangset></wangsets>`),
			wantField: "tilesets[0].wangsets[0].wangtiles[0].wangid",
		},
		{
			name:      "non-numeric wangid entry",
			xml:       wrap(`  <wangsets><wangset name="w" type="corner"><wangcolor name="g"/><wangtile tileid="0" wangid="0,x,0,1,0,1,0,1"/></wangset></wangsets>`),
			wantField: "tilesets[0].wangsets[0].wangtiles[0].wangid",
		},
		{
			name:      "negative wangid entry",
			xml:       wrap(`  <wangsets><wangset name="w" type="edge"><wangtile tileid="0" wangid="-1,0,1,0,1,0,1,0"/></wangset></wangsets>`),
			wantField: "tilesets[0].wangsets[0].wangtiles[0].wangid",
		},
		{
			name:      "wangid exceeds 255",
			xml:       wrap(`  <wangsets><wangset name="w" type="edge"><wangtile tileid="0" wangid="256,0,1,0,1,0,1,0"/></wangset></wangsets>`),
			wantField: "tilesets[0].wangsets[0].wangtiles[0].wangid",
		},
		{
			name:      "wangid exceeds color count",
			xml:       wrap(`  <wangsets><wangset name="w" type="corner"><wangcolor name="g"/><wangtile tileid="0" wangid="0,2,0,1,0,1,0,1"/></wangset></wangsets>`),
			wantField: "tilesets[0].wangsets[0].wangtiles[0].wangid",
		},
		{
			name:      "negative wangtile tileid",
			xml:       wrap(`  <wangsets><wangset name="w" type="corner"><wangcolor name="g"/><wangtile tileid="-1" wangid="0,1,0,1,0,1,0,1"/></wangset></wangsets>`),
			wantField: "tilesets[0].wangsets[0].wangtiles[0].tileid",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tilemap.LoadTiled(tc.xml, tilemap.TilesetLoader{})
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			le, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("error %T is not *loaderr.Error: %v", err, err)
			}
			if le.Line == 0 || le.Fix == "" {
				t.Fatalf("loaderr missing line or fix: %+v", le)
			}
			if le.Field != tc.wantField {
				t.Fatalf("loaderr.Field = %q, want %q (err=%v)", le.Field, tc.wantField, err)
			}
		})
	}

	t.Run("external tsx error names tsx file and line", func(t *testing.T) {
		tsx := []byte("<?xml version=\"1.0\"?>\n<tileset name=\"t\" tilewidth=\"16\" tileheight=\"16\">\n <wangsets>\n  <wangset name=\"w\" type=\"corner\">\n   <wangcolor name=\"g\"/>\n   <wangtile tileid=\"0\" wangid=\"0,9,0,1,0,1,0,1\"/>\n  </wangset>\n </wangsets>\n</tileset>\n")
		tmx := []byte(`<?xml version="1.0"?><map width="2" height="2" tilewidth="16" tileheight="16"><tileset firstgid="1" source="sets/terrain.tsx"/></map>`)
		_, err := tilemap.LoadTiled(tmx, tilemap.TilesetLoader{
			LoadTileset: func(string) ([]byte, error) { return tsx, nil },
		})
		le, ok := loaderr.As(err)
		if !ok {
			t.Fatalf("expected *loaderr.Error, got %T: %v", err, err)
		}
		if le.File != "sets/terrain.tsx" || le.Line != 6 || le.Field != "wangsets[0].wangtiles[0].wangid" {
			t.Fatalf("got file=%q line=%d field=%q, want file=sets/terrain.tsx line=6 field=wangsets[0].wangtiles[0].wangid", le.File, le.Line, le.Field)
		}
	})
}

func TestLoadTiledWorldTMXHeaderPeekPatternsAndErrors(t *testing.T) {
	worldJSON := []byte(`{
		"maps": [
			{"fileName": "hub.tmx", "x": 0, "y": 0, "width": 64, "height": 48},
			{"fileName": "shrine.tmx", "x": -32, "y": 48},
			{"fileName": "iso_room.tmx", "x": 100, "y": 200}
		],
		"patterns": [
			{
				"regexp": "zone_(-?\\d+)_(-?\\d+)\\.tmx",
				"multiplierX": 64,
				"multiplierY": 48,
				"offsetX": 64,
				"offsetY": 0,
				"mapWidth": 64,
				"mapHeight": 48
			}
		],
		"type": "world"
	}`)

	// Include UTF-8 BOM, XML declaration, comments, and whitespace before <map> to test header peeking thoroughly.
	shrineTMX := append([]byte{0xEF, 0xBB, 0xBF}, []byte("\n  <?xml version=\"1.0\" encoding=\"UTF-8\"?>\n  <!-- leading comment -->\n  <map version=\"1.10\" orientation=\"orthogonal\" width=\"3\" height=\"2\" tilewidth=\"16\" tileheight=\"16\">\n   <tileset firstgid=\"1\" name=\"t\" tilewidth=\"16\" tileheight=\"16\" tilecount=\"2\" columns=\"2\"><image source=\"t.png\" width=\"32\" height=\"16\"/></tileset>\n   <layer name=\"g\" width=\"3\" height=\"2\"><data encoding=\"csv\">1,0,0,0,1,0</data></layer>\n  </map>")...)
	hubTMX := []byte(`<?xml version="1.0"?><map orientation="orthogonal" width="4" height="3" tilewidth="16" tileheight="16"><layer name="g" width="4" height="3"><data encoding="csv">0,0,0,0,0,0,0,0,0,0,0,0</data></layer></map>`)
	isoTMX := []byte(`<?xml version="1.0"?><map orientation="isometric" width="4" height="4" tilewidth="32" tileheight="16"><layer name="g" width="4" height="4"><data encoding="csv">0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0</data></layer></map>`)
	zoneTMX := []byte(`<?xml version="1.0"?><map orientation="orthogonal" width="4" height="3" tilewidth="16" tileheight="16"><layer name="g" width="4" height="3"><data encoding="csv">0,0,0,0,0,0,0,0,0,0,0,0</data></layer></map>`)

	files := map[string][]byte{
		"hub.tmx":      hubTMX,
		"shrine.tmx":   shrineTMX,
		"iso_room.tmx": isoTMX,
		"zone_1_0.tmx": zoneTMX,
	}
	reads := make(map[string]int)
	world, err := tilemap.LoadTiledWorld(worldJSON, tilemap.TiledWorldLoader{
		LoadMap: func(fileName string) ([]byte, error) {
			reads[fileName]++
			b, ok := files[fileName]
			if !ok {
				return nil, errors.New("not found")
			}
			return b, nil
		},
		ListFiles: func() ([]string, error) {
			return []string{"zone_1_0.tmx", "ignored.txt"}, nil
		},
	})
	if err != nil {
		t.Fatalf("LoadTiledWorld: %v", err)
	}

	// Only maps with omitted width/height were peeked; hub.tmx and zone_1_0.tmx stayed lazy.
	if reads["shrine.tmx"] != 1 || reads["iso_room.tmx"] != 1 || reads["hub.tmx"] != 0 || reads["zone_1_0.tmx"] != 0 {
		t.Fatalf("unexpected read counts: %+v", reads)
	}
	shrine := world.Level("shrine.tmx")
	wantShrine := core.Bounds{Origin: core.Point{X: -32, Y: 48}, Size: core.Size{Width: 48, Height: 32}}
	if shrine == nil || shrine.Bounds != wantShrine {
		t.Fatalf("shrine.tmx bounds = %+v, want %+v", shrine, wantShrine)
	}
	// Isometric 4x4 of 32x16: width = (4+4)*16 = 128, height = (4+4)*8 = 64, origin shifted by iso minX (-48) + world X (100).
	isoRef := tilemap.New(4, 4, 32, 16)
	isoRef.Orientation = tilemap.OrientationIsometric
	isoRef.Origin = core.Point{X: 100, Y: 200}
	isoLvl := world.Level("iso_room.tmx")
	if isoLvl == nil || isoLvl.Bounds != isoRef.WorldBounds() {
		t.Fatalf("iso_room.tmx bounds = %+v, want %+v", isoLvl, isoRef.WorldBounds())
	}

	// Lazy load of shrine.tmx and pattern-matched zone_1_0.tmx sets exact Origin.
	mShrine, err := world.LoadLevel("shrine.tmx")
	if err != nil {
		t.Fatalf("LoadLevel(shrine.tmx): %v", err)
	}
	if mShrine.Origin != (core.Point{X: -32, Y: 48}) || mShrine.TileAt(0, 0, 0) != 1 {
		t.Fatalf("loaded shrine.tmx origin=%v tile(0,0)=%d", mShrine.Origin, mShrine.TileAt(0, 0, 0))
	}
	mZone, err := world.LoadLevel("zone_1_0.tmx")
	if err != nil {
		t.Fatalf("LoadLevel(zone_1_0.tmx): %v", err)
	}
	if mZone.Origin != (core.Point{X: 128, Y: 0}) {
		t.Fatalf("loaded zone_1_0.tmx origin=%v, want (128, 0)", mZone.Origin)
	}

	// Malformed .tmx files return located *loaderr.Error naming the .tmx file.
	badCases := []struct {
		name      string
		content   string
		wantField string
	}{
		{name: "truncated xml", content: `<?xml version="1.0"?><map width="4"`, wantField: ""},
		{name: "wrong root element", content: `<?xml version="1.0"?><tileset name="t"/>`, wantField: ""},
		{name: "non-int width", content: `<?xml version="1.0"?><map width="abc" height="2" tilewidth="16" tileheight="16"/>`, wantField: "width"},
		{name: "negative width", content: `<?xml version="1.0"?><map width="-2" height="2" tilewidth="16" tileheight="16"/>`, wantField: "width"},
		{name: "zero tilewidth", content: `<?xml version="1.0"?><map width="2" height="2" tilewidth="0" tileheight="16"/>`, wantField: "tilewidth"},
		{name: "bad orientation", content: `<?xml version="1.0"?><map orientation="diagonal" width="2" height="2" tilewidth="16" tileheight="16"/>`, wantField: "orientation"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			wBytes := []byte(`{"maps": [{"fileName": "bad.tmx", "x": 0, "y": 0}], "type": "world"}`)
			_, err := tilemap.LoadTiledWorld(wBytes, tilemap.TiledWorldLoader{
				LoadMap: func(string) ([]byte, error) { return []byte(tc.content), nil },
			})
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			le, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("expected *loaderr.Error, got %T: %v", err, err)
			}
			if le.File != "bad.tmx" || le.Line == 0 || le.Fix == "" {
				t.Fatalf("loaderr = %+v, want file=bad.tmx, line>0, non-empty fix", le)
			}
			if tc.wantField != "" && le.Field != tc.wantField {
				t.Fatalf("loaderr.Field = %q, want %q", le.Field, tc.wantField)
			}
		})
	}
}

func TestDrawObjectLayerTopDownAndIndexDrawOrder(t *testing.T) {
	// 3x1 tileset: tile 0 = RED, tile 1 = BLUE, tile 2 = GREEN (each 16x16).
	sheet := image.NewRGBA(image.Rect(0, 0, 48, 16))
	red := color.RGBA{R: 220, G: 30, B: 30, A: 255}
	blue := color.RGBA{R: 30, G: 80, B: 230, A: 255}
	green := color.RGBA{R: 30, G: 200, B: 60, A: 255}
	for y := range 16 {
		for x := range 16 {
			sheet.SetRGBA(x, y, red)
			sheet.SetRGBA(16+x, y, blue)
			sheet.SetRGBA(32+x, y, green)
		}
	}
	images := map[string]image.Image{"tiles.png": sheet}

	tmj := []byte(`{
		"width": 4, "height": 4, "tilewidth": 16, "tileheight": 16,
		"tilesets": [{"firstgid": 1, "name": "t", "image": "tiles.png", "tilewidth": 16, "tileheight": 16, "columns": 3, "tilecount": 3}],
		"layers": [
			{
				"name": "default_topdown", "type": "objectgroup", "opacity": 1, "visible": true,
				"objects": [
					{"id": 1, "name": "front_red", "gid": 1, "x": 8, "y": 32, "width": 16, "height": 16, "visible": true},
					{"id": 2, "name": "back_blue", "gid": 2, "x": 8, "y": 24, "width": 16, "height": 16, "visible": true},
					{"id": 3, "name": "tie_green", "gid": 3, "x": 16, "y": 24, "width": 16, "height": 16, "visible": true}
				]
			},
			{
				"name": "manual_index", "type": "objectgroup", "draworder": "index", "opacity": 1, "visible": true,
				"objects": [
					{"id": 4, "name": "first_red", "gid": 1, "x": 8, "y": 32, "width": 16, "height": 16, "visible": true},
					{"id": 5, "name": "second_blue", "gid": 2, "x": 8, "y": 24, "width": 16, "height": 16, "visible": true}
				]
			}
		]
	}`)

	tmx := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<map version="1.10" orientation="orthogonal" width="4" height="4" tilewidth="16" tileheight="16">
 <tileset firstgid="1" name="t" tilewidth="16" tileheight="16" tilecount="3" columns="3">
  <image source="tiles.png" width="48" height="16"/>
 </tileset>
 <objectgroup name="default_topdown" opacity="1" visible="1">
  <object id="1" name="front_red" gid="1" x="8" y="32" width="16" height="16" visible="1"/>
  <object id="2" name="back_blue" gid="2" x="8" y="24" width="16" height="16" visible="1"/>
  <object id="3" name="tie_green" gid="3" x="16" y="24" width="16" height="16" visible="1"/>
 </objectgroup>
 <objectgroup name="manual_index" draworder="index" opacity="1" visible="1">
  <object id="4" name="first_red" gid="1" x="8" y="32" width="16" height="16" visible="1"/>
  <object id="5" name="second_blue" gid="2" x="8" y="24" width="16" height="16" visible="1"/>
 </objectgroup>
</map>`)

	mTMJ, err := tilemap.LoadTiled(tmj, tilemap.TilesetLoader{})
	if err != nil {
		t.Fatalf("LoadTiled TMJ: %v", err)
	}
	mTMX, err := tilemap.LoadTiled(tmx, tilemap.TilesetLoader{})
	if err != nil {
		t.Fatalf("LoadTiled TMX: %v", err)
	}
	assertEqualTilemaps(t, mTMX, mTMJ)

	td := mTMJ.ObjectLayer("default_topdown")
	idx := mTMJ.ObjectLayer("manual_index")
	if td.DrawOrder != "topdown" || idx.DrawOrder != "index" {
		t.Fatalf("DrawOrder = (%q, %q), want (topdown, index)", td.DrawOrder, idx.DrawOrder)
	}

	// Topdown draws Y=24 (blue, then green preserving tie order) before Y=32 (red), without mutating td.Objects.
	origIDs := []int{td.Objects[0].ID, td.Objects[1].ID, td.Objects[2].ID}
	var dTop, wantTop core.Drawing
	imgSrc := mTMJ.Tilesets[0].Image
	wantTop.DrawImageFrom(imgSrc, 16, 0, 16, 16, 8, 8, 16, 16)
	wantTop.DrawImageFrom(imgSrc, 32, 0, 16, 16, 16, 8, 16, 16)
	wantTop.DrawImageFrom(imgSrc, 0, 0, 16, 16, 8, 16, 16, 16)
	mTMJ.DrawObjectLayer(&dTop, td, nil)
	sameOps(t, dTop.Ops, wantTop.Ops)
	// Caller's Objects slice must not be mutated.
	afterIDs := []int{td.Objects[0].ID, td.Objects[1].ID, td.Objects[2].ID}
	if !reflect.DeepEqual(afterIDs, origIDs) {
		t.Fatalf("DrawObjectLayer mutated Objects slice: got %v, want %v", afterIDs, origIDs)
	}

	// Render pixel check: overlap between blue [8..24, 8..24) and red [8..24, 16..32) at (12, 20) must be RED in topdown.
	imgTop := gametest.RenderOps(48, 48, &dTop, gametest.RenderOptions{Images: images})
	if px := imgTop.RGBAAt(12, 20); px != red {
		t.Fatalf("topdown overlap pixel (12,20) = %+v, want red %+v", px, red)
	}
	// Overlap between blue [8..24, 8..24) and green [16..32, 8..24) at (20, 12) must be GREEN (stable tie order).
	if px := imgTop.RGBAAt(20, 12); px != green {
		t.Fatalf("topdown tie overlap pixel (20,12) = %+v, want green %+v", px, green)
	}

	// Empty DrawOrder on a hand-built ObjectLayer also defaults to topdown.
	tdEmpty := *td
	tdEmpty.DrawOrder = ""
	var dEmpty core.Drawing
	mTMJ.DrawObjectLayer(&dEmpty, &tdEmpty, nil)
	sameOps(t, dEmpty.Ops, wantTop.Ops)

	// Index draworder preserves slice order: red (index 0) before blue (index 1), so BLUE wins at (12, 20).
	var dIdx, wantIdx core.Drawing
	wantIdx.DrawImageFrom(imgSrc, 0, 0, 16, 16, 8, 16, 16, 16)
	wantIdx.DrawImageFrom(imgSrc, 16, 0, 16, 16, 8, 8, 16, 16)
	mTMJ.DrawObjectLayer(&dIdx, idx, nil)
	sameOps(t, dIdx.Ops, wantIdx.Ops)
	imgIdx := gametest.RenderOps(48, 48, &dIdx, gametest.RenderOptions{Images: images})
	if px := imgIdx.RGBAAt(12, 20); px != blue {
		t.Fatalf("index overlap pixel (12,20) = %+v, want blue %+v", px, blue)
	}

	// EncodeTiled round-trips both draworders losslessly.
	enc, err := tilemap.EncodeTiled(mTMJ)
	if err != nil {
		t.Fatalf("EncodeTiled: %v", err)
	}
	back, err := tilemap.LoadTiled(enc, tilemap.TilesetLoader{})
	if err != nil {
		t.Fatalf("LoadTiled encoded: %v", err)
	}
	assertEqualTilemaps(t, back, mTMJ)

	// Invalid draworder is rejected in both TMJ and TMX.
	for name, bad := range map[string][]byte{
		"tmj": []byte(`{"width":1,"height":1,"tilewidth":16,"tileheight":16,"layers":[{"name":"o","type":"objectgroup","draworder":"bottomup"}]}`),
		"tmx": []byte(`<?xml version="1.0"?><map width="1" height="1" tilewidth="16" tileheight="16"><objectgroup name="o" draworder="bottomup"/></map>`),
	} {
		_, err := tilemap.LoadTiled(bad, tilemap.TilesetLoader{})
		le, ok := loaderr.As(err)
		if !ok || le.Field != "layers[0].draworder" || le.Line == 0 {
			t.Fatalf("%s invalid draworder err = %+v (loaderr=%v)", name, err, ok)
		}
	}
}

func TestTiledParallaxOriginDrawOffsetMatchesTiled(t *testing.T) {
	tmj := []byte(`{
		"width": 2, "height": 2, "tilewidth": 16, "tileheight": 16,
		"parallaxoriginx": 100, "parallaxoriginy": 50,
		"tilesets": [
			{"firstgid": 1, "name": "t", "image": "tiles.png", "tilewidth": 16, "tileheight": 16, "columns": 1, "tilecount": 1, "objectalignment": "topleft"}
		],
		"layers": [
			{"name": "bg_tiles", "type": "tilelayer", "width": 2, "height": 2, "data": [1, 0, 0, 0], "parallaxx": 0.5, "parallaxy": 0.25},
			{"name": "bg_img", "type": "imagelayer", "image": "sky.png", "imagewidth": 64, "imageheight": 32, "parallaxx": 0.5, "parallaxy": 0.25},
			{"name": "bg_objs", "type": "objectgroup", "parallaxx": 0.5, "parallaxy": 0.25, "objects": [
				{"id": 1, "gid": 1, "x": 10, "y": 5, "width": 16, "height": 16, "visible": true}
			]}
		]
	}`)
	tmx := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<map version="1.10" orientation="orthogonal" width="2" height="2" tilewidth="16" tileheight="16" parallaxoriginx="100" parallaxoriginy="50">
 <tileset firstgid="1" name="t" tilewidth="16" tileheight="16" tilecount="1" columns="1" objectalignment="topleft">
  <image source="tiles.png" width="16" height="16"/>
 </tileset>
 <layer name="bg_tiles" width="2" height="2" parallaxx="0.5" parallaxy="0.25">
  <data encoding="csv">1,0,0,0</data>
 </layer>
 <imagelayer name="bg_img" parallaxx="0.5" parallaxy="0.25">
  <image source="sky.png" width="64" height="32"/>
 </imagelayer>
 <objectgroup name="bg_objs" parallaxx="0.5" parallaxy="0.25">
  <object id="1" gid="1" x="10" y="5" width="16" height="16" visible="1"/>
 </objectgroup>
</map>`)

	mTMJ, err := tilemap.LoadTiled(tmj, tilemap.TilesetLoader{})
	if err != nil {
		t.Fatalf("LoadTiled TMJ: %v", err)
	}
	mTMX, err := tilemap.LoadTiled(tmx, tilemap.TilesetLoader{})
	if err != nil {
		t.Fatalf("LoadTiled TMX: %v", err)
	}
	assertEqualTilemaps(t, mTMX, mTMJ)

	// Shift map world Origin to (20, 10); world parallax pivot is (20+100, 10+50) = (120, 60).
	mTMJ.Origin = core.Point{X: 20, Y: 10}

	// 1. Camera centered right on the parallax pivot: zero parallax shift across all three layer kinds.
	camAtPivot := &tilemap.Camera{X: 120, Y: 60, Zoom: 1, Width: 400, Height: 300}
	var d core.Drawing
	mTMJ.DrawLayer(&d, mTMJ.Layer("bg_tiles"), camAtPivot)
	if len(d.Ops) != 1 || d.Ops[0].X != 20 || d.Ops[0].Y != 10 {
		t.Fatalf("at pivot, tile layer drew at %+v, want (20, 10)", d.Ops)
	}
	d.Ops = d.Ops[:0]
	mTMJ.DrawImageLayer(&d, mTMJ.ImageLayer("bg_img"), camAtPivot)
	if len(d.Ops) != 1 || d.Ops[0].X != 20 || d.Ops[0].Y != 10 {
		t.Fatalf("at pivot, image layer drew at %+v, want (20, 10)", d.Ops)
	}
	d.Ops = d.Ops[:0]
	mTMJ.DrawObjectLayer(&d, mTMJ.ObjectLayer("bg_objs"), camAtPivot)
	if len(d.Ops) != 1 || d.Ops[0].X != 30 || d.Ops[0].Y != 15 {
		t.Fatalf("at pivot, object layer drew at %+v, want (30, 15)", d.Ops)
	}

	// 2. Camera moves (+40, -20) away from pivot to (160, 40):
	// shift = (40 * (1-0.5), -20 * (1-0.25)) = (+20, -15).
	camShifted := &tilemap.Camera{X: 160, Y: 40, Zoom: 1, Width: 400, Height: 300}
	d.Ops = d.Ops[:0]
	mTMJ.DrawLayer(&d, mTMJ.Layer("bg_tiles"), camShifted)
	if len(d.Ops) != 1 || d.Ops[0].X != 40 || d.Ops[0].Y != -5 {
		t.Fatalf("shifted tile layer drew at %+v, want (40, -5)", d.Ops)
	}
	d.Ops = d.Ops[:0]
	mTMJ.DrawImageLayer(&d, mTMJ.ImageLayer("bg_img"), camShifted)
	if len(d.Ops) != 1 || d.Ops[0].X != 40 || d.Ops[0].Y != -5 {
		t.Fatalf("shifted image layer drew at %+v, want (40, -5)", d.Ops)
	}
	d.Ops = d.Ops[:0]
	mTMJ.DrawObjectLayer(&d, mTMJ.ObjectLayer("bg_objs"), camShifted)
	if len(d.Ops) != 1 || d.Ops[0].X != 50 || d.Ops[0].Y != 0 {
		t.Fatalf("shifted object layer drew at %+v, want (50, 0)", d.Ops)
	}
}

func TestTiledBackgroundColorAndRenderOrderRoundTrip(t *testing.T) {
	colorCases := []struct {
		name      string
		rawColor  string
		wantColor core.Color
		wantJSON  string
	}{
		{name: "rrggbb", rawColor: "#112233", wantColor: core.RGB(0x112233), wantJSON: "#112233"},
		{name: "opaque black", rawColor: "#000000", wantColor: core.RGB(0x000000), wantJSON: "#000000"},
		{name: "aarrggbb translucent", rawColor: "#80112233", wantColor: core.Color(0x11223380), wantJSON: "#80112233"},
		{name: "aarrggbb opaque", rawColor: "#ff445566", wantColor: core.RGB(0x445566), wantJSON: "#445566"},
		{name: "aarrggbb transparent", rawColor: "#00000000", wantColor: core.Transparent, wantJSON: "#00000000"},
	}
	for _, tc := range colorCases {
		t.Run("bg_"+tc.name, func(t *testing.T) {
			tmj := []byte(fmt.Sprintf(`{"width":1,"height":1,"tilewidth":16,"tileheight":16,"backgroundcolor":%q,"tilesets":[],"layers":[]}`, tc.rawColor))
			tmx := []byte(fmt.Sprintf(`<?xml version="1.0"?><map width="1" height="1" tilewidth="16" tileheight="16" backgroundcolor=%q/>`, tc.rawColor))

			mTMJ, err := tilemap.LoadTiled(tmj, tilemap.TilesetLoader{})
			if err != nil {
				t.Fatalf("LoadTiled TMJ: %v", err)
			}
			mTMX, err := tilemap.LoadTiled(tmx, tilemap.TilesetLoader{})
			if err != nil {
				t.Fatalf("LoadTiled TMX: %v", err)
			}
			assertEqualTilemaps(t, mTMX, mTMJ)
			if mTMJ.BackgroundColor != tc.wantColor {
				t.Fatalf("BackgroundColor = %#08x, want %#08x", uint32(mTMJ.BackgroundColor), uint32(tc.wantColor))
			}

			enc, err := tilemap.EncodeTiled(mTMJ)
			if err != nil {
				t.Fatalf("EncodeTiled: %v", err)
			}
			var doc struct {
				BackgroundColor string `json:"backgroundcolor"`
			}
			if err := json.Unmarshal(enc, &doc); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if doc.BackgroundColor != tc.wantJSON {
				t.Fatalf("encoded backgroundcolor = %q, want %q\n%s", doc.BackgroundColor, tc.wantJSON, enc)
			}
			back, err := tilemap.LoadTiled(enc, tilemap.TilesetLoader{})
			if err != nil {
				t.Fatalf("LoadTiled encoded: %v", err)
			}
			assertEqualTilemaps(t, back, mTMJ)
		})
	}

	for _, order := range []string{"right-down", "right-up", "left-down", "left-up"} {
		t.Run("renderorder_"+order, func(t *testing.T) {
			tmj := []byte(fmt.Sprintf(`{"width":1,"height":1,"tilewidth":16,"tileheight":16,"renderorder":%q,"tilesets":[],"layers":[]}`, order))
			tmx := []byte(fmt.Sprintf(`<?xml version="1.0"?><map width="1" height="1" tilewidth="16" tileheight="16" renderorder=%q/>`, order))

			mTMJ, err := tilemap.LoadTiled(tmj, tilemap.TilesetLoader{})
			if err != nil {
				t.Fatalf("LoadTiled TMJ: %v", err)
			}
			mTMX, err := tilemap.LoadTiled(tmx, tilemap.TilesetLoader{})
			if err != nil {
				t.Fatalf("LoadTiled TMX: %v", err)
			}
			assertEqualTilemaps(t, mTMX, mTMJ)
			if mTMJ.RenderOrder != order {
				t.Fatalf("RenderOrder = %q, want %q", mTMJ.RenderOrder, order)
			}
			enc, err := tilemap.EncodeTiled(mTMJ)
			if err != nil {
				t.Fatalf("EncodeTiled: %v", err)
			}
			back, err := tilemap.LoadTiled(enc, tilemap.TilesetLoader{})
			if err != nil {
				t.Fatalf("LoadTiled encoded: %v", err)
			}
			assertEqualTilemaps(t, back, mTMJ)
		})
	}

	// Invalid backgroundcolor and renderorder return located *loaderr.Error in both TMJ and TMX.
	invalidCases := []struct {
		name      string
		data      []byte
		wantField string
	}{
		{name: "tmj bad bg", data: []byte(`{"width":1,"height":1,"tilewidth":16,"tileheight":16,"backgroundcolor":"not-hex"}`), wantField: "backgroundcolor"},
		{name: "tmx bad bg", data: []byte(`<?xml version="1.0"?><map width="1" height="1" tilewidth="16" tileheight="16" backgroundcolor="not-hex"/>`), wantField: "backgroundcolor"},
		{name: "tmj bad renderorder", data: []byte(`{"width":1,"height":1,"tilewidth":16,"tileheight":16,"renderorder":"up-down"}`), wantField: "renderorder"},
		{name: "tmx bad renderorder", data: []byte(`<?xml version="1.0"?><map width="1" height="1" tilewidth="16" tileheight="16" renderorder="up-down"/>`), wantField: "renderorder"},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tilemap.LoadTiled(tc.data, tilemap.TilesetLoader{})
			le, ok := loaderr.As(err)
			if !ok || le.Field != tc.wantField || le.Line == 0 || le.Fix == "" {
				t.Fatalf("got err=%v (loaderr=%+v), want field=%q with line and fix", err, le, tc.wantField)
			}
		})
	}

	// EncodeTiled rejects invalid RenderOrder and ObjectLayer.DrawOrder.
	badOrder := tilemap.New(1, 1, 16, 16)
	badOrder.RenderOrder = "up-down"
	if _, err := tilemap.EncodeTiled(badOrder); err == nil {
		t.Fatal("EncodeTiled accepted invalid RenderOrder")
	}
	badDraw := tilemap.New(1, 1, 16, 16)
	badDraw.Objects = []tilemap.ObjectLayer{{Name: "o", DrawOrder: "bottomup", Visible: true, Opacity: 1}}
	if _, err := tilemap.EncodeTiled(badDraw); err == nil {
		t.Fatal("EncodeTiled accepted invalid ObjectLayer.DrawOrder")
	}
}

func TestOrthogonalRenderOrderDrawChunkedAndCached(t *testing.T) {
	// 4x1 oversized tileset (24x24 tiles on a 16x16 grid): adjacent cells overlap by 8px horizontally and vertically.
	red := color.RGBA{R: 220, G: 30, B: 30, A: 255}
	green := color.RGBA{R: 30, G: 200, B: 60, A: 255}
	blue := color.RGBA{R: 30, G: 80, B: 230, A: 255}
	yellow := color.RGBA{R: 240, G: 210, B: 30, A: 255}
	palette := []color.RGBA{red, green, blue, yellow}

	sheet := image.NewRGBA(image.Rect(0, 0, 96, 24))
	for i, c := range palette {
		for y := range 24 {
			for x := range 24 {
				sheet.SetRGBA(i*24+x, y, c)
			}
		}
	}
	imgSrc := core.ImageSource{URI: "oversized.png"}
	images := map[string]image.Image{"oversized.png": sheet}

	// Cell (0,0)=RED, (1,0)=GREEN, (0,1)=BLUE, (1,1)=YELLOW.
	// With Origin=(0, 8), all four 24x24 tiles overlap at pixel (20, 20):
	//   (0,0): [0,24) x [0,24)
	//   (1,0): [16,40) x [0,24)
	//   (0,1): [0,24) x [16,40)
	//   (1,1): [16,40) x [16,40)
	cases := []struct {
		order   string
		wantTop color.RGBA
	}{
		{"right-down", yellow}, // last cell: (1,1)
		{"right-up", green},    // last cell: (1,0)
		{"left-down", blue},    // last cell: (0,1)
		{"left-up", red},       // last cell: (0,0)
	}

	for _, tc := range cases {
		t.Run(tc.order, func(t *testing.T) {
			for _, batching := range []bool{false, true} {
				ts := tilemap.NewGridTileset(1, imgSrc, 24, 24, 4, 4)
				m := tilemap.New(2, 2, 16, 16, ts)
				m.RenderOrder = tc.order
				m.Origin = core.Point{X: 0, Y: 8}
				m.SetAtlasBatching(batching)
				m.Layers = []tilemap.TileLayer{
					tilemap.NewTileLayer("g", 2, 2, []uint32{1, 2, 3, 4}),
				}
				var d core.Drawing
				m.Draw(&d, nil)
				img := gametest.RenderOps(48, 48, &d, gametest.RenderOptions{Images: images})
				if px := img.RGBAAt(20, 20); px != tc.wantTop {
					t.Fatalf("dense batching=%v renderorder=%s pixel(20,20)=%+v, want %+v", batching, tc.order, px, tc.wantTop)
				}
				if !batching {
					if _, _, err := m.CacheStaticLayer(0, images); err != nil {
						t.Fatalf("CacheStaticLayer: %v", err)
					}
					var dc core.Drawing
					m.Draw(&dc, nil)
					imgC := gametest.RenderOps(48, 48, &dc, gametest.RenderOptions{Images: images})
					if px := imgC.RGBAAt(20, 20); px != tc.wantTop {
						t.Fatalf("cached dense renderorder=%s pixel(20,20)=%+v, want %+v", tc.order, px, tc.wantTop)
					}
				}
			}

			// Sparse chunked layer: test both inside a single chunk (0,0) and across 4 chunks around (7,7)..(8,8).
			ts := tilemap.NewGridTileset(1, imgSrc, 24, 24, 4, 4)
			cm := tilemap.NewInfinite(16, 16, ts)
			cm.RenderOrder = tc.order
			cm.Origin = core.Point{X: 0, Y: 8}
			cm.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("c", tilemap.MinChunkSize)}
			// Within chunk (0,0): (0,0)=1, (1,0)=2, (0,1)=3, (1,1)=4 -> overlap at (20, 20).
			cm.SetTile(0, 0, 0, 1)
			cm.SetTile(0, 1, 0, 2)
			cm.SetTile(0, 0, 1, 3)
			cm.SetTile(0, 1, 1, 4)
			// Across chunk boundary (MinChunkSize=8): (7,7)=1, (8,7)=2, (7,8)=3, (8,8)=4 -> overlap at (7*16+20, 7*16+20) = (132, 132).
			cm.SetTile(0, 7, 7, 1)
			cm.SetTile(0, 8, 7, 2)
			cm.SetTile(0, 7, 8, 3)
			cm.SetTile(0, 8, 8, 4)

			checkChunked := func(label string, cam *tilemap.Camera) {
				t.Helper()
				var d core.Drawing
				cm.Draw(&d, cam)
				img := gametest.RenderOps(176, 176, &d, gametest.RenderOptions{Images: images})
				if px := img.RGBAAt(20, 20); px != tc.wantTop {
					t.Fatalf("%s in-chunk pixel(20,20)=%+v, want %+v", label, px, tc.wantTop)
				}
				if px := img.RGBAAt(132, 132); px != tc.wantTop {
					t.Fatalf("%s cross-chunk pixel(132,132)=%+v, want %+v", label, px, tc.wantTop)
				}
			}

			cam := &tilemap.Camera{X: 88, Y: 88, Zoom: 1, Width: 176, Height: 176}
			checkChunked("chunked-live-nocam", nil)
			checkChunked("chunked-live-cam", cam)

			if _, err := cm.CacheDirtyChunks(0, images); err != nil {
				t.Fatalf("CacheDirtyChunks: %v", err)
			}
			checkChunked("chunked-cached-nocam", nil)
			checkChunked("chunked-cached-cam", cam)
		})
	}
}

func TestTMXTileProbabilityCombinedAndWangColorEmptyTransparentRoundTrip(t *testing.T) {
	// <tile id="0" probability="0.4"> combined with <image>, <properties>, <animation>, and <objectgroup>,
	// plus WangColor with omitted color and #00000000 (core.Transparent).
	tmj := []byte(`{
		"width": 1, "height": 1, "tilewidth": 16, "tileheight": 16,
		"tilesets": [{
			"firstgid": 1, "name": "combo", "tilewidth": 16, "tileheight": 16, "tilecount": 2, "columns": 0,
			"tiles": [
				{
					"id": 0,
					"probability": 0.4,
					"image": "tile0.png",
					"imagewidth": 16,
					"imageheight": 16,
					"properties": [{"name": "kind", "type": "string", "value": "water"}],
					"animation": [{"tileid": 0, "duration": 120}, {"tileid": 1, "duration": 180}],
					"objectgroup": {
						"type": "objectgroup", "draworder": "index", "opacity": 1, "visible": true,
						"objects": [{"id": 1, "name": "box", "x": 1, "y": 2, "width": 14, "height": 12, "visible": true}]
					}
				},
				{"id": 1, "image": "tile1.png", "imagewidth": 16, "imageheight": 16}
			],
			"wangsets": [{
				"name": "Colors",
				"type": "corner",
				"colors": [
					{"name": "NoColor"},
					{"name": "Clear", "color": "#00000000"}
				],
				"wangtiles": [
					{"tileid": 0, "wangid": [0, 1, 0, 1, 0, 2, 0, 2]}
				]
			}]
		}],
		"layers": [{"name": "g", "type": "tilelayer", "width": 1, "height": 1, "data": [1]}]
	}`)

	tmx := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<map version="1.10" orientation="orthogonal" width="1" height="1" tilewidth="16" tileheight="16">
 <tileset firstgid="1" name="combo" tilewidth="16" tileheight="16" tilecount="2" columns="0">
  <tile id="0" probability="0.4">
   <properties>
    <property name="kind" value="water"/>
   </properties>
   <image source="tile0.png" width="16" height="16"/>
   <objectgroup draworder="index">
    <object id="1" name="box" x="1" y="2" width="14" height="12"/>
   </objectgroup>
   <animation>
    <frame tileid="0" duration="120"/>
    <frame tileid="1" duration="180"/>
   </animation>
  </tile>
  <tile id="1">
   <image source="tile1.png" width="16" height="16"/>
  </tile>
  <wangsets>
   <wangset name="Colors" type="corner">
    <wangcolor name="NoColor"/>
    <wangcolor name="Clear" color="#00000000"/>
    <wangtile tileid="0" wangid="0,1,0,1,0,2,0,2"/>
   </wangset>
  </wangsets>
 </tileset>
 <layer name="g" width="1" height="1">
  <data encoding="csv">1</data>
 </layer>
</map>`)

	mTMJ, err := tilemap.LoadTiled(tmj, tilemap.TilesetLoader{})
	if err != nil {
		t.Fatalf("LoadTiled TMJ: %v", err)
	}
	mTMX, err := tilemap.LoadTiled(tmx, tilemap.TilesetLoader{})
	if err != nil {
		t.Fatalf("LoadTiled TMX: %v", err)
	}
	assertEqualTilemaps(t, mTMX, mTMJ)

	ws := mTMX.WangSet("Colors")
	if ws == nil || ws.Colors[0].Color != 0 || ws.Colors[1].Color != core.Transparent {
		t.Fatalf("WangColors = %+v, want [0, Transparent]", ws)
	}
	if mTMX.Tilesets[0].TileProbability(0) != 0.4 || ws.WangTiles[0].Probability != 0.4 {
		t.Fatalf("combined tile probability = (%v, %v), want 0.4", mTMX.Tilesets[0].TileProbability(0), ws.WangTiles[0].Probability)
	}

	enc1, err := tilemap.EncodeTiled(mTMX)
	if err != nil {
		t.Fatalf("EncodeTiled #1: %v", err)
	}
	back, err := tilemap.LoadTiled(enc1, tilemap.TilesetLoader{})
	if err != nil {
		t.Fatalf("LoadTiled encoded: %v", err)
	}
	assertEqualTilemaps(t, back, mTMJ)
	enc2, err := tilemap.EncodeTiled(back)
	if err != nil {
		t.Fatalf("EncodeTiled #2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("EncodeTiled not idempotent:\n#1:\n%s\n#2:\n%s", enc1, enc2)
	}
}

func TestLoadTiledWorldTMXProjectionsDoctypePatternPeekAndOverflow(t *testing.T) {
	worldJSON := []byte(`{
		"maps": [
			{"fileName": "stag.tmx", "x": 10, "y": 20},
			{"fileName": "hex.tmx", "x": 100, "y": 50}
		],
		"patterns": [
			{
				"regexp": "room_(-?\\d+)_(-?\\d+)\\.tmx",
				"multiplierX": 64,
				"multiplierY": 0,
				"offsetX": 0,
				"offsetY": 0
			}
		],
		"type": "world"
	}`)

	stagTMX := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE map SYSTEM "http://mapeditor.org/dtd/1.0/map.dtd">
<map orientation="staggered" staggeraxis="y" staggerindex="odd" width="4" height="6" tilewidth="32" tileheight="16"/>`)
	hexTMX := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE map>
<map orientation="hexagonal" staggeraxis="x" staggerindex="even" hexsidelength="12" width="5" height="4" tilewidth="24" tileheight="20"/>`)
	roomTMX := []byte(`<?xml version="1.0"?><map orientation="orthogonal" width="4" height="3" tilewidth="16" tileheight="16"/>`)

	files := map[string][]byte{
		"stag.tmx":     stagTMX,
		"hex.tmx":      hexTMX,
		"room_2_0.tmx": roomTMX,
	}
	world, err := tilemap.LoadTiledWorld(worldJSON, tilemap.TiledWorldLoader{
		LoadMap:   func(fn string) ([]byte, error) { return files[fn], nil },
		ListFiles: func() ([]string, error) { return []string{"room_2_0.tmx"}, nil },
	})
	if err != nil {
		t.Fatalf("LoadTiledWorld: %v", err)
	}

	stagRef := tilemap.New(4, 6, 32, 16)
	stagRef.Orientation = tilemap.OrientationStaggered
	stagRef.StaggerAxis = tilemap.StaggerY
	stagRef.StaggerIndex = tilemap.StaggerOdd
	stagRef.Origin = core.Point{X: 10, Y: 20}
	if got := world.Level("stag.tmx").Bounds; got != stagRef.WorldBounds() {
		t.Fatalf("stag.tmx bounds = %+v, want %+v", got, stagRef.WorldBounds())
	}

	hexRef := tilemap.New(5, 4, 24, 20)
	hexRef.Orientation = tilemap.OrientationHexagonal
	hexRef.StaggerAxis = tilemap.StaggerX
	hexRef.StaggerIndex = tilemap.StaggerEven
	hexRef.HexSideLength = 12
	hexRef.Origin = core.Point{X: 100, Y: 50}
	if got := world.Level("hex.tmx").Bounds; got != hexRef.WorldBounds() {
		t.Fatalf("hex.tmx bounds = %+v, want %+v", got, hexRef.WorldBounds())
	}

	// Pattern had mapHeight=0, so room_2_0.tmx was peeked and got exact 64x48 bounds at (128, 0).
	wantRoom := core.Bounds{Origin: core.Point{X: 128, Y: 0}, Size: core.Size{Width: 64, Height: 48}}
	if got := world.Level("room_2_0.tmx").Bounds; got != wantRoom {
		t.Fatalf("room_2_0.tmx bounds = %+v, want %+v", got, wantRoom)
	}

	// Overflow and +Inf bounds are rejected cleanly with located *loaderr.Error.
	overflowCases := []struct {
		name string
		data []byte
	}{
		{name: "tmx dim overflow", data: []byte(fmt.Sprintf(`<?xml version="1.0"?><map width="%d" height="2" tilewidth="16" tileheight="16"/>`, math.MaxInt))},
		{name: "tmj dim overflow", data: []byte(fmt.Sprintf(`{"width":%d,"height":2,"tilewidth":16,"tileheight":16}`, math.MaxInt))},
		{name: "tmx iso sum overflow", data: []byte(fmt.Sprintf(`<?xml version="1.0"?><map orientation="isometric" width="%d" height="%d" tilewidth="16" tileheight="16"/>`, math.MaxInt/2+1, math.MaxInt/2+1))},
		{name: "tmx inf bounds", data: []byte(`<?xml version="1.0"?><map width="1000000" height="1000000" tilewidth="1e35" tileheight="1e35"/>`)},
		{name: "tmj inf bounds", data: []byte(`{"width":1000000,"height":1000000,"tilewidth":1e35,"tileheight":1e35}`)},
	}
	for _, tc := range overflowCases {
		t.Run(tc.name, func(t *testing.T) {
			wBytes := []byte(`{"maps":[{"fileName":"huge.tmx","x":0,"y":0}],"type":"world"}`)
			_, err := tilemap.LoadTiledWorld(wBytes, tilemap.TiledWorldLoader{
				LoadMap: func(string) ([]byte, error) { return tc.data, nil },
			})
			le, ok := loaderr.As(err)
			if !ok || le.File != "huge.tmx" || le.Field != "width" || le.Fix == "" {
				t.Fatalf("got err=%v (loaderr=%+v), want located width overflow error on huge.tmx", err, le)
			}
		})
	}
}

func TestDrawObjectLayerHeapSpillNonFiniteAndNestedGroupDrawOrder(t *testing.T) {
	ts := tilemap.NewGridTileset(1, core.Src("t.png"), 16, 16, 1, 1)
	ts.ObjectAlignment = tilemap.ObjectAlignmentTopLeft
	m := tilemap.New(10, 10, 16, 16, ts)

	// > 64 tile objects (80 finite in descending Y + 3 non-finite Y interspersed) exercise stack-buffer spill and NaN/Inf filtering.
	objs := make([]tilemap.Object, 0, 83)
	objs = append(objs, tilemap.Object{ID: 901, Shape: tilemap.ObjectTile, X: 0, Y: float32(math.NaN()), Width: 16, Height: 16, GID: 1, Visible: true})
	for i := 80; i >= 1; i-- {
		objs = append(objs, tilemap.Object{ID: i, Shape: tilemap.ObjectTile, X: float32(i), Y: float32(i * 2), Width: 16, Height: 16, GID: 1, Visible: true})
		if i == 40 {
			objs = append(objs, tilemap.Object{ID: 902, Shape: tilemap.ObjectTile, X: 0, Y: float32(math.Inf(1)), Width: 16, Height: 16, GID: 1, Visible: true})
			objs = append(objs, tilemap.Object{ID: 903, Shape: tilemap.ObjectTile, X: 0, Y: float32(math.Inf(-1)), Width: 16, Height: 16, GID: 1, Visible: true})
		}
	}
	layer := tilemap.NewObjectLayer("crowd", objs...)
	origFirstID, origLastID := layer.Objects[0].ID, layer.Objects[len(layer.Objects)-1].ID

	var d core.Drawing
	m.DrawObjectLayer(&d, &layer, nil)
	if len(d.Ops) != 80 {
		t.Fatalf("drawn ops = %d, want 80 finite tile objects", len(d.Ops))
	}
	for i, op := range d.Ops {
		wantY := float32((i + 1) * 2)
		if op.Y != wantY {
			t.Fatalf("op[%d].Y = %g, want %g", i, op.Y, wantY)
		}
	}
	if layer.Objects[0].ID != origFirstID || layer.Objects[len(layer.Objects)-1].ID != origLastID {
		t.Fatal("DrawObjectLayer mutated layer.Objects")
	}

	// Nested <group> containing <objectgroup draworder="index"> matches TMJ identically.
	tmj := []byte(`{
		"width": 2, "height": 2, "tilewidth": 16, "tileheight": 16,
		"layers": [{
			"name": "grp", "type": "group",
			"layers": [{"name": "nested_idx", "type": "objectgroup", "draworder": "index", "objects": []}]
		}]
	}`)
	tmx := []byte(`<?xml version="1.0"?>
<map width="2" height="2" tilewidth="16" tileheight="16">
 <group name="grp">
  <objectgroup name="nested_idx" draworder="index"/>
 </group>
</map>`)
	mTMJ, err := tilemap.LoadTiled(tmj, tilemap.TilesetLoader{})
	if err != nil {
		t.Fatalf("LoadTiled TMJ: %v", err)
	}
	mTMX, err := tilemap.LoadTiled(tmx, tilemap.TilesetLoader{})
	if err != nil {
		t.Fatalf("LoadTiled TMX: %v", err)
	}
	assertEqualTilemaps(t, mTMX, mTMJ)
	if ol := mTMX.ObjectLayer("nested_idx"); ol == nil || ol.DrawOrder != "index" {
		t.Fatalf("nested objectgroup = %+v, want DrawOrder=index", ol)
	}
}

func TestEncodeTiledRejectsInvalidTileAndWangTileProbabilities(t *testing.T) {
	badVals := []struct {
		name string
		val  float64
	}{
		{"negative", -0.5},
		{"NaN", math.NaN()},
		{"posInf", math.Inf(1)},
		{"negInf", math.Inf(-1)},
	}
	for _, bv := range badVals {
		t.Run("TileProbabilities_"+bv.name, func(t *testing.T) {
			ts := tilemap.NewGridTileset(1, core.Src("t.png"), 16, 16, 1, 1)
			ts.TileProbabilities = map[uint32]float64{0: bv.val}
			m := tilemap.New(1, 1, 16, 16, ts)
			if _, err := tilemap.EncodeTiled(m); err == nil {
				t.Fatalf("EncodeTiled accepted invalid TileProbabilities[%s]=%v", bv.name, bv.val)
			}
		})
		t.Run("WangTileProbability_"+bv.name, func(t *testing.T) {
			ts := tilemap.NewGridTileset(1, core.Src("t.png"), 16, 16, 1, 1)
			ts.WangSets = []tilemap.WangSet{{
				Name:   "w",
				Type:   tilemap.WangCorner,
				Colors: []tilemap.WangColor{{Name: "g", Probability: 1}},
				WangTiles: []tilemap.WangTile{
					{TileID: 0, WangID: tilemap.WangID{0, 1, 0, 1, 0, 1, 0, 1}, Probability: bv.val},
				},
			}}
			m := tilemap.New(1, 1, 16, 16, ts)
			if _, err := tilemap.EncodeTiled(m); err == nil {
				t.Fatalf("EncodeTiled accepted invalid WangTile.Probability[%s]=%v", bv.name, bv.val)
			}
		})
	}
}

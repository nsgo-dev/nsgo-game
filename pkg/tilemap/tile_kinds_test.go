package tilemap_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

// tileKindsTMJ gives tile 3 a Tiled 1.9 class, tile 4 a type as Tiled 1.10 and pre-1.9 files write it, and tile 5 both, where the class must win.
const tileKindsTMJ = `{
	"type": "map", "version": "1.10", "orientation": "orthogonal", "renderorder": "right-down",
	"width": 2, "height": 1, "tilewidth": 16, "tileheight": 16, "infinite": false,
	"layers": [
		{"type": "tilelayer", "name": "ground", "width": 2, "height": 1, "data": [4, 5], "opacity": 1, "visible": true, "x": 0, "y": 0}
	],
	"tilesets": [
		{"firstgid": 1, "name": "blank", "tilewidth": 16, "tileheight": 16, "tilecount": 2, "columns": 2, "image": "blank.png", "imagewidth": 32, "imageheight": 16},
		{
			"firstgid": 3, "name": "kinds", "tilewidth": 16, "tileheight": 16, "tilecount": 8, "columns": 4,
			"image": "kinds.png", "imagewidth": 64, "imageheight": 32,
			"tiles": [
				{"id": 3, "class": "wall"},
				{"id": 4, "type": "water"},
				{"id": 5, "class": "ladder", "type": "stale"},
				{"id": 6, "properties": [{"name": "solid", "type": "bool", "value": true}]}
			]
		}
	]
}`

const tileKindsTMX = `<?xml version="1.0" encoding="UTF-8"?>
<map version="1.10" orientation="orthogonal" renderorder="right-down" width="2" height="1" tilewidth="16" tileheight="16" infinite="0">
 <tileset firstgid="1" name="blank" tilewidth="16" tileheight="16" tilecount="2" columns="2">
  <image source="blank.png" width="32" height="16"/>
 </tileset>
 <tileset firstgid="3" name="kinds" tilewidth="16" tileheight="16" tilecount="8" columns="4">
  <image source="kinds.png" width="64" height="32"/>
  <tile id="3" class="wall"/>
  <tile id="4" type="water"/>
  <tile id="5" class="ladder" type="stale"/>
  <tile id="6">
   <properties>
    <property name="solid" type="bool" value="true"/>
   </properties>
  </tile>
 </tileset>
 <layer id="1" name="ground" width="2" height="1">
  <data encoding="csv">4,5</data>
 </layer>
</map>`

func checkTiledTileClasses(t *testing.T, name string, m *tilemap.Tilemap) {
	t.Helper()
	const firstGID = 3
	cases := []struct {
		local uint32
		want  string
	}{
		{0, ""},
		{3, "wall"},
		{4, "water"},
		{5, "ladder"},
		{6, ""},
	}
	for _, tc := range cases {
		if got := m.TileClass(firstGID + tc.local); got != tc.want {
			t.Errorf("%s: TileClass(firstgid+%d) = %q, want %q", name, tc.local, got, tc.want)
		}
		var wantTags []string
		if tc.want != "" {
			wantTags = []string{tc.want}
		}
		if got := m.TileTags(firstGID + tc.local); !slices.Equal(got, wantTags) {
			t.Errorf("%s: TileTags(firstgid+%d) = %q, want %q", name, tc.local, got, wantTags)
		}
	}
	if got := m.TileClass(firstGID + 3 | tilemap.FlipHorizontal); got != "wall" {
		t.Errorf("%s: TileClass(flipped firstgid+3) = %q, want wall", name, got)
	}
	if got := m.TileClass(0); got != "" {
		t.Errorf("%s: TileClass(0) = %q, want empty", name, got)
	}
	if got := len(m.Tilesets[1].TileClasses); got != 3 {
		t.Errorf("%s: len(TileClasses) = %d, want 3", name, got)
	}
}

func TestLoadTiledTileClasses(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
	}{
		{"tmj", tileKindsTMJ},
		{"tmx", tileKindsTMX},
	} {
		m, err := tilemap.LoadTiled([]byte(tc.data), tilemap.TilesetLoader{})
		if err != nil {
			t.Fatalf("%s: LoadTiled: %v", tc.name, err)
		}
		checkTiledTileClasses(t, tc.name, m)
	}
}

func TestEncodeTiledTileClassesRoundTrip(t *testing.T) {
	m, err := tilemap.LoadTiled([]byte(tileKindsTMX), tilemap.TilesetLoader{})
	if err != nil {
		t.Fatalf("LoadTiled: %v", err)
	}
	out, err := tilemap.EncodeTiled(m)
	if err != nil {
		t.Fatalf("EncodeTiled: %v", err)
	}
	for _, want := range []string{`"type": "wall"`, `"type": "water"`, `"type": "ladder"`} {
		if !strings.Contains(string(out), want) {
			t.Errorf("EncodeTiled output lacks %s:\n%s", want, out)
		}
	}
	if strings.Contains(string(out), "stale") {
		t.Errorf("EncodeTiled output keeps the overridden type:\n%s", out)
	}
	back, err := tilemap.LoadTiled(out, tilemap.TilesetLoader{})
	if err != nil {
		t.Fatalf("LoadTiled(EncodeTiled): %v", err)
	}
	checkTiledTileClasses(t, "round trip", back)
	again, err := tilemap.EncodeTiled(back)
	if err != nil {
		t.Fatalf("EncodeTiled(round trip): %v", err)
	}
	if string(again) != string(out) {
		t.Errorf("second EncodeTiled differs:\n%s\nwant:\n%s", again, out)
	}
}

func TestEncodeTiledWritesClassOnlyTile(t *testing.T) {
	m := tilemap.New(1, 1, 16, 16, &tilemap.Tileset{
		Name: "kinds", FirstGID: 1, TileWidth: 16, TileHeight: 16, TileCount: 4, Columns: 4,
		Image:       core.ImageSource{URI: "kinds.png"},
		TileClasses: map[uint32]string{2: "spike", 3: ""},
	})
	out, err := tilemap.EncodeTiled(m)
	if err != nil {
		t.Fatalf("EncodeTiled: %v", err)
	}
	if !strings.Contains(string(out), `"type": "spike"`) {
		t.Fatalf("EncodeTiled output lacks the class-only tile:\n%s", out)
	}
	if strings.Contains(string(out), `"id": 3`) {
		t.Fatalf("EncodeTiled output lists a tile with an empty class:\n%s", out)
	}
	back, err := tilemap.LoadTiled(out, tilemap.TilesetLoader{})
	if err != nil {
		t.Fatalf("LoadTiled(EncodeTiled): %v", err)
	}
	if got := back.TileClass(back.Tilesets[0].FirstGID + 2); got != "spike" {
		t.Fatalf("TileClass after round trip = %q, want spike", got)
	}
}

// ldtkTileKindsProject builds an LDtk project whose tileset carries the given enumTags and customData JSON arrays.
func ldtkTileKindsProject(enumTags, customData string) string {
	return `{
	"defaultGridSize": 16,
	"defs": {
		"tilesets": [
			{"uid": 1, "identifier": "Blank", "relPath": "blank.png", "pxWid": 32, "pxHei": 16, "tileGridSize": 16, "__cWid": 2, "__cHei": 1},
			{
				"uid": 2, "identifier": "Kinds", "relPath": "kinds.png", "pxWid": 64, "pxHei": 32, "tileGridSize": 16, "__cWid": 4, "__cHei": 2,
				"tagsSourceEnumUid": 7,
				"enumTags": ` + enumTags + `,
				"customData": ` + customData + `
			}
		],
		"enums": [{"uid": 7, "identifier": "TileKind", "values": [{"id": "Wall"}, {"id": "Damage"}, {"id": "Unused"}]}]
	},
	"levels": [
		{
			"identifier": "Level_0", "uid": 0, "worldX": 0, "worldY": 0, "pxWid": 32, "pxHei": 16,
			"layerInstances": [
				{
					"__identifier": "Floor", "__type": "Tiles", "__cWid": 2, "__cHei": 1, "__gridSize": 16, "__opacity": 1.0,
					"__tilesetDefUid": 2, "visible": true,
					"gridTiles": [{"px": [0, 0], "src": [48, 0], "f": 0, "t": 3}]
				}
			]
		}
	]
}`
}

func TestLoadLDtkTileEnumTagsAndCustomData(t *testing.T) {
	data := ldtkTileKindsProject(
		`[
			{"enumValueId": "Wall", "tileIds": [0, 3, 3]},
			{"enumValueId": "Damage", "tileIds": [3, 5]},
			{"enumValueId": "Unused", "tileIds": []}
		]`,
		`[
			{"tileId": 3, "data": "{\"hp\": 2}"},
			{"tileId": 6, "data": "door\nlocked"}
		]`,
	)
	m, err := tilemap.LoadLDtk([]byte(data), "", nil)
	if err != nil {
		t.Fatalf("LoadLDtk: %v", err)
	}
	ts := m.Tilesets[1]
	if ts.Name != "Kinds" {
		t.Fatalf("Tilesets[1].Name = %q, want Kinds", ts.Name)
	}
	first := ts.FirstGID
	tagCases := []struct {
		local uint32
		want  []string
	}{
		{0, []string{"Wall"}},
		{1, nil},
		{3, []string{"Damage", "Wall"}},
		{5, []string{"Damage"}},
	}
	for _, tc := range tagCases {
		if got := m.TileTags(first + tc.local); !slices.Equal(got, tc.want) {
			t.Errorf("TileTags(firstgid+%d) = %q, want %q", tc.local, got, tc.want)
		}
	}
	if got := m.TileTags(m.TileAt(0, 0, 0)); !slices.Equal(got, []string{"Damage", "Wall"}) {
		t.Errorf("TileTags of the placed tile = %q, want [Damage Wall]", got)
	}
	if got := m.TileClass(first + 3); got != "" {
		t.Errorf("TileClass(firstgid+3) = %q, want empty for LDtk", got)
	}
	if got := len(ts.TileTags); got != 3 {
		t.Errorf("len(TileTags) = %d, want 3", got)
	}

	tags := m.TileTags(first + 3)
	tags[0] = "Mutated"
	if got := ts.TileTags[3]; !slices.Equal(got, []string{"Damage", "Wall"}) {
		t.Errorf("mutating TileTags' result changed the tileset: %q", got)
	}

	if got := m.TileRawData(first + 3); got != `{"hp": 2}` {
		t.Errorf("TileRawData(firstgid+3) = %q, want {\"hp\": 2}", got)
	}
	if got := m.TileRawData(first + 6); got != "door\nlocked" {
		t.Errorf("TileRawData(firstgid+6) = %q, want door\\nlocked", got)
	}
	if got := m.TileRawData(first + 0); got != "" {
		t.Errorf("TileRawData(firstgid+0) = %q, want empty", got)
	}
	if got := m.TileRawData(1); got != "" {
		t.Errorf("TileRawData(1) in the untagged tileset = %q, want empty", got)
	}
	if blank := m.Tilesets[0]; blank.TileTags != nil || blank.TileRawData != nil {
		t.Errorf("untagged tileset got TileTags %v and TileRawData %v, want nil", blank.TileTags, blank.TileRawData)
	}

	all, err := tilemap.LoadLDtkAll([]byte(data), nil)
	if err != nil {
		t.Fatalf("LoadLDtkAll: %v", err)
	}
	if got := all["Level_0"].TileTags(first + 3); !slices.Equal(got, []string{"Damage", "Wall"}) {
		t.Errorf("LoadLDtkAll TileTags(firstgid+3) = %q, want [Damage Wall]", got)
	}
}

func TestLoadLDtkTileMetadataErrors(t *testing.T) {
	cases := []struct {
		name       string
		enumTags   string
		customData string
		field      string
	}{
		{"negative tag tile", `[{"enumValueId": "Wall", "tileIds": [1, -1]}]`, `[]`, "defs.tilesets[1].enumTags[0].tileIds[1]"},
		{"empty enum value", `[{"enumValueId": "", "tileIds": [1]}]`, `[]`, "defs.tilesets[1].enumTags[0].enumValueId"},
		{"oversized tag tile", `[{"enumValueId": "Wall", "tileIds": [1073741824]}]`, `[]`, "defs.tilesets[1].enumTags[0].tileIds[0]"},
		{"negative data tile", `[]`, `[{"tileId": -2, "data": "x"}]`, "defs.tilesets[1].customData[0].tileId"},
		{"oversized data tile", `[]`, `[{"tileId": 1073741824, "data": "x"}]`, "defs.tilesets[1].customData[0].tileId"},
		{"duplicate data tile", `[]`, `[{"tileId": 2, "data": "x"}, {"tileId": 2, "data": "y"}]`, "defs.tilesets[1].customData[1].tileId"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tilemap.LoadLDtk([]byte(ldtkTileKindsProject(tc.enumTags, tc.customData)), "", nil)
			var le *loaderr.Error
			if !errors.As(err, &le) {
				t.Fatalf("LoadLDtk error = %T (%v), want *loaderr.Error", err, err)
			}
			if le.Field != tc.field {
				t.Fatalf("error field = %q, want %q (%v)", le.Field, tc.field, err)
			}
			if le.Fix == "" {
				t.Fatalf("error has no fix: %v", err)
			}
		})
	}
}

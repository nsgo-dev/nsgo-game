package tilemap_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
)

// stackNames lists m's layers bottom first as "kind:name".
func stackNames(t *testing.T, m *tilemap.Tilemap) []string {
	t.Helper()
	var out []string
	for _, ref := range m.LayerStack() {
		switch ref.Kind {
		case tilemap.LayerTile:
			out = append(out, "tile:"+m.Layers[ref.Index].Name)
		case tilemap.LayerImage:
			out = append(out, "image:"+m.ImageLayers[ref.Index].Name)
		case tilemap.LayerObject:
			out = append(out, "object:"+m.Objects[ref.Index].Name)
		case tilemap.LayerIntGrid:
			out = append(out, "intgrid:"+m.IntGrids[ref.Index].Name)
		default:
			t.Fatalf("unknown layer kind %d", ref.Kind)
		}
	}
	return out
}

func stackTiles(name string) string {
	return fmt.Sprintf(`{"__identifier": %q, "__type": "Tiles", "__gridSize": 16, "__cWid": 2, "__cHei": 1, "__tilesetDefUid": 1, "gridTiles": [{"px": [0, 0], "src": [0, 0], "f": 0, "t": 0}]}`, name)
}

func stackIntGrid(name, autoTiles string) string {
	return fmt.Sprintf(`{"__identifier": %q, "__type": "IntGrid", "__gridSize": 16, "__cWid": 2, "__cHei": 1, "__tilesetDefUid": 1, "intGridCsv": [1, 0], "autoLayerTiles": [%s]}`, name, autoTiles)
}

// TestLayerStackKeepsIntGridOrder checks that LayerStack gives LDtk IntGrid layers their place among the other layers (#5130).
func TestLayerStackKeepsIntGridOrder(t *testing.T) {
	const autoTile = `{"px": [0, 0], "src": [16, 0], "f": 0, "t": 1}`
	const entities = `{"__identifier": "Spawns", "__type": "Entities", "__gridSize": 16, "__cWid": 2, "__cHei": 1, "entityInstances": []}`
	for _, tc := range []struct {
		name   string
		layers []string // top first, as LDtk lists them
		want   []string // bottom first
	}{
		{"tiles over IntGrid", []string{stackTiles("T"), stackIntGrid("G", "")}, []string{"intgrid:G", "tile:T"}},
		{"IntGrid over tiles", []string{stackIntGrid("G", ""), stackTiles("T")}, []string{"tile:T", "intgrid:G"}},
		{
			"mixed stack",
			[]string{stackTiles("Decor"), entities, stackIntGrid("Hedges", ""), stackIntGrid("Walls", autoTile), stackTiles("Ground"), stackIntGrid("Height", "")},
			[]string{"intgrid:Height", "tile:Ground", "intgrid:Walls", "tile:Walls", "intgrid:Hedges", "object:Spawns", "tile:Decor"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := tilemap.LoadLDtk(ldtkGridLevel(32, 16, tc.layers...), "L", nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := stackNames(t, m); !slices.Equal(got, tc.want) {
				t.Fatalf("LayerStack = %v, want %v", got, tc.want)
			}
			// The IntGrid entries must not reach the callbacks that draw layers.
			tiles := 0
			m.VisitLayers(func(tl *tilemap.TileLayer, il *tilemap.ImageLayer) {
				if tl == nil && il == nil {
					t.Error("VisitLayers called without a layer")
				}
				tiles++
			})
			if tiles != len(m.Layers) {
				t.Errorf("VisitLayers visited %d layers, want the %d tile layers", tiles, len(m.Layers))
			}
		})
	}
}

// TestLayerStackListsAddedLayers checks that LayerStack also lists layers appended by hand, and nothing for a nil map.
func TestLayerStackListsAddedLayers(t *testing.T) {
	m, err := tilemap.LoadLDtk(ldtkGridLevel(32, 16, stackTiles("T"), stackIntGrid("G", "")), "L", nil)
	if err != nil {
		t.Fatal(err)
	}
	m.IntGrids = append(m.IntGrids, tilemap.IntGridLayer{Name: "G2"})
	m.Layers = append(m.Layers, tilemap.NewTileLayer("T2", 2, 1, nil))
	m.ImageLayers = append(m.ImageLayers, tilemap.ImageLayer{Name: "I"})
	if got, want := stackNames(t, m), []string{"intgrid:G", "tile:T", "image:I", "tile:T2", "intgrid:G2"}; !slices.Equal(got, want) {
		t.Errorf("LayerStack = %v, want %v", got, want)
	}
	m.Layers = m.Layers[:0]
	if got, want := stackNames(t, m), []string{"intgrid:G", "image:I", "intgrid:G2"}; !slices.Equal(got, want) {
		t.Errorf("LayerStack after removing the tile layers = %v, want %v", got, want)
	}
	if got := (*tilemap.Tilemap)(nil).LayerStack(); got != nil {
		t.Errorf("nil map: LayerStack = %v, want nil", got)
	}
}

// TestLayerStackTiledGroupsRoundTrip checks that LayerStack follows Tiled document order through nested groups, and that EncodeTiled keeps that order on reload.
func TestLayerStackTiledGroupsRoundTrip(t *testing.T) {
	raw := []byte(`{
		"type": "map", "version": "1.10", "orientation": "orthogonal", "renderorder": "right-down",
		"width": 2, "height": 1, "tilewidth": 16, "tileheight": 16, "infinite": false,
		"tilesets": [],
		"layers": [
			{"name": "sky", "type": "imagelayer", "image": "", "opacity": 1, "visible": true},
			{"name": "spawns", "type": "objectgroup", "objects": [], "opacity": 1, "visible": true},
			{"name": "outer", "type": "group", "opacity": 1, "visible": true, "layers": [
				{"name": "ground", "type": "tilelayer", "width": 2, "height": 1, "data": [0, 0], "opacity": 1, "visible": true},
				{"name": "inner", "type": "group", "opacity": 1, "visible": true, "layers": [
					{"name": "props", "type": "objectgroup", "objects": [], "opacity": 1, "visible": true},
					{"name": "haze", "type": "imagelayer", "image": "", "opacity": 1, "visible": true}
				]}
			]},
			{"name": "roof", "type": "tilelayer", "width": 2, "height": 1, "data": [0, 0], "opacity": 1, "visible": true}
		]
	}`)
	want := []string{"image:sky", "object:spawns", "tile:ground", "object:props", "image:haze", "tile:roof"}
	m, err := tilemap.LoadTiled(raw, tilemap.TilesetLoader{})
	if err != nil {
		t.Fatal(err)
	}
	if got := stackNames(t, m); !slices.Equal(got, want) {
		t.Fatalf("LayerStack = %v, want %v", got, want)
	}
	out, err := tilemap.EncodeTiled(m)
	if err != nil {
		t.Fatal(err)
	}
	back, err := tilemap.LoadTiled(out, tilemap.TilesetLoader{})
	if err != nil {
		t.Fatal(err)
	}
	if got := stackNames(t, back); !slices.Equal(got, want) {
		t.Errorf("LayerStack after EncodeTiled and LoadTiled = %v, want %v", got, want)
	}
}

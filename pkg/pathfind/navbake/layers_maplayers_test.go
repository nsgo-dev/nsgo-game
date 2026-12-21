package navbake_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind/navbake"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

// floorWallsTileset is a version 2 tileset whose floor (tile 0), wall (tile 1) and two-walkway bridge (tile 2) tiles all carry navigation polygons on the ground layer.
const floorWallsTileset = `version: 2
name: floor_walls
tileWidth: 16
tileHeight: 16
image: tiles/floor.png
columns: 4
tileCount: 4
navigationLayers:
  - name: ground
    flags: 1
tiles:
  - id: 0
    navigation:
      ground:
        polygon: [[0, 0], [16, 0], [16, 16], [0, 16]]
        area: 1
  - id: 1
    navigation:
      ground:
        polygon: [[0, 12], [16, 12], [16, 16], [0, 16]]
        area: 2
  - id: 2
    navigation:
      ground:
        polygons: [[[0, 0], [16, 0], [16, 4], [0, 4]], [[0, 12], [16, 12], [16, 16], [0, 16]]]
        area: 3
`

func floorWallsMap(t *testing.T, w, h int) *tilemap.Tilemap {
	t.Helper()
	doc, err := tilemap.ParseTileset([]byte(floorWallsTileset))
	if err != nil {
		t.Fatalf("ParseTileset: %v", err)
	}
	m := tilemap.New(w, h, 16, 16)
	if _, err := m.AddTilesetDoc(doc, 1, tilemap.TilesetAssets{}); err != nil {
		t.Fatalf("AddTilesetDoc: %v", err)
	}
	return m
}

func regionAreas(src navbake.Source) []pathfind.NavArea {
	var out []pathfind.NavArea
	for _, r := range src.Regions {
		out = append(out, r.Area)
	}
	return out
}

func TestFromTilemapLayersOptionsMapLayers(t *testing.T) {
	m := floorWallsMap(t, 3, 1)
	m.Layers = append(m.Layers,
		tilemap.NewTileLayer("floor", 3, 1, []uint32{1, 1, 1}),
		tilemap.NewTileLayer("walls", 3, 1, []uint32{0, 2, 0}),
	)

	// Every tile layer: the wall on top of the middle floor tile replaces its polygon.
	all, err := navbake.FromTilemapLayers(m)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := regionAreas(all), []pathfind.NavArea{1, 2, 1}; !reflect.DeepEqual(got, want) {
		t.Fatalf("all layers: region areas = %v, want %v", got, want)
	}

	// Only the floor layer: the walls layer's tiles are ignored.
	floor, err := navbake.FromTilemapLayersOptions(m, navbake.TilemapLayersOptions{MapLayers: []string{"floor"}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := regionAreas(floor), []pathfind.NavArea{1, 1, 1}; !reflect.DeepEqual(got, want) {
		t.Fatalf("floor layer: region areas = %v, want %v", got, want)
	}
	mesh, err := navbake.Bake(floor, navbake.Agent{Name: "a"}, navbake.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := mesh.NavMesh().FindPath(m.TileToWorld(0, 0), m.TileToWorld(2, 0)); !ok {
		t.Fatal("floor layer: no path across the floor")
	}

	// Naming both navigation and map layers.
	walls, err := navbake.FromTilemapLayersOptions(m, navbake.TilemapLayersOptions{NavigationLayers: []string{"ground"}, MapLayers: []string{"walls"}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := regionAreas(walls), []pathfind.NavArea{2}; !reflect.DeepEqual(got, want) {
		t.Fatalf("walls layer: region areas = %v, want %v", got, want)
	}

	for _, tc := range []struct {
		name   string
		layers []string
		want   string
	}{
		{"unknown", []string{"roof"}, `no tile layer "roof"`},
		{"empty", []string{""}, "empty map layer name"},
	} {
		if _, err := navbake.FromTilemapLayersOptions(m, navbake.TilemapLayersOptions{MapLayers: tc.layers}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s map layer: error %v, want one mentioning %q", tc.name, err, tc.want)
		}
	}
}

func TestFromTilemapLayersBakesEveryPolygonOfATile(t *testing.T) {
	m := floorWallsMap(t, 1, 1)
	m.Layers = append(m.Layers, tilemap.NewTileLayer("bridge", 1, 1, []uint32{3}))
	src, err := navbake.FromTilemapLayers(m)
	if err != nil {
		t.Fatal(err)
	}
	pt := func(x, y float64) core.Point { return core.Point{X: core.Points(x), Y: core.Points(y)} }
	want := []navbake.AreaPolygon{
		{Polygon: []core.Point{pt(0, 0), pt(16, 0), pt(16, 4), pt(0, 4)}, Area: 3, Flags: 1},
		{Polygon: []core.Point{pt(0, 12), pt(16, 12), pt(16, 16), pt(0, 16)}, Area: 3, Flags: 1},
	}
	if !reflect.DeepEqual(src.Regions, want) {
		t.Fatalf("Regions = %+v, want %+v", src.Regions, want)
	}
	mesh, err := navbake.Bake(src, navbake.Agent{Name: "a"}, navbake.Options{})
	if err != nil {
		t.Fatal(err)
	}
	nav := mesh.NavMesh()
	if _, ok := nav.FindPath(pt(2, 2), pt(14, 2)); !ok {
		t.Fatal("baked mesh does not cover the top walkway")
	}
	if _, ok := nav.FindPath(pt(2, 14), pt(14, 14)); !ok {
		t.Fatal("baked mesh does not cover the bottom walkway")
	}
	if _, ok := nav.FindPath(pt(8, 2), pt(8, 14)); ok {
		t.Fatal("the two walkways of the bridge tile are joined")
	}
}

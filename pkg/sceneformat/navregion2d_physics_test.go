package sceneformat_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

// TestNavRegion2DPhysicsLayer checks that tiles whose collision is only on a named physics layer carve what the same tiles with default collision do.
func TestNavRegion2DPhysicsLayer(t *testing.T) {
	const head = `name: world
tileWidth: 16
tileHeight: 16
image: tiles.png
columns: 4
tileCount: 4
`
	defaults := "version: 1\n" + head + `tiles:
  - id: 0
    solid: true
  - id: 1
    shapes:
      - kind: polygon
        points: [[0, 0], [16, 0], [16, 16]]
  - id: 2
    shapes:
      - kind: rect
        width: 16
        height: 8
  - id: 3
    oneWay: true
`
	layered := "version: 2\n" + head + `physicsLayers:
  - name: collision
  - name: water
tiles:
  - id: 0
    physics:
      collision: {}
  - id: 1
    physics:
      collision:
        shapes:
          - kind: polygon
            points: [[0, 0], [16, 0], [16, 16]]
  - id: 2
    physics:
      collision:
        shapes:
          - kind: rect
            width: 16
            height: 8
  - id: 3
    physics:
      collision:
        oneWay: true
`
	bake := func(t *testing.T, tileset, orientation, fields string) *sceneformat.BuiltScene {
		t.Helper()
		doc, err := sceneformat.ParseWith([]byte(`version: 4
name: Physics Nav
virtualWidth: 128
virtualHeight: 80
layers:
  - name: world
    space: world
    tilemap:
      tilesetFile: tiles/world.tileset.yaml
      width: 8
      height: 5
      tileWidth: 16
      tileHeight: 16
`+orientation+`      tileLayers:
        - name: walls
          rows:
            - ". . . . . . . ."
            - ". 1 . . 0 . . ."
            - ". . . . 0 . . ."
            - ". . 2 . . . 3 ."
            - ". . . . . . . ."
    objects:
      - id: arena
        components:
          navregion2d:
            version: 1
            points: [[-128, -80], [256, -80], [256, 160], [-128, 160]]
            subtractTileCollision: true
`+fields), sceneformat.ParseOptions{Components: sceneformat.NavRegion2DComponentRegistry()})
		if err != nil {
			t.Fatal(err)
		}
		built, err := sceneformat.Build(doc, navTileAssets{files: map[string][]byte{"tiles/world.tileset.yaml": []byte(tileset)}})
		if err != nil {
			t.Fatal(err)
		}
		return built
	}
	const collision = "            physicsLayer: collision\n"
	for _, orientation := range []string{"", "      orientation: isometric\n"} {
		name := "orthogonal"
		if orientation != "" {
			name = strings.TrimSpace(orientation)
		}
		t.Run(name, func(t *testing.T) {
			want := bake(t, defaults, orientation, "").NavBake2D
			got := bake(t, layered, orientation, collision).NavBake2D
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("physicsLayer mesh = %+v\nwant the default collision's %+v", got, want)
			}
			for _, fields := range []string{"", "            physicsLayer: water\n"} {
				if open := bake(t, layered, orientation, fields).NavBake2D; reflect.DeepEqual(open, want) {
					t.Fatalf("fields %q carved the collision layer's shapes", fields)
				}
			}
		})
	}
	nav := bake(t, layered, "", collision).NavMesh2D
	for _, c := range []struct {
		name string
		p    core.Point
		walk bool
	}{
		{"whole cell", core.Point{X: 72, Y: 24}, false},
		{"triangle", core.Point{X: 28, Y: 20}, false},
		{"open half of the triangle's cell", core.Point{X: 20, Y: 28}, true},
		{"half-height rect", core.Point{X: 40, Y: 52}, false},
		{"below the rect", core.Point{X: 40, Y: 60}, true},
		{"one-way tile", core.Point{X: 104, Y: 56}, true},
	} {
		if got := nav.Contains(c.p); got != c.walk {
			t.Errorf("%s: Contains(%v) = %v, want %v", c.name, c.p, got, c.walk)
		}
	}
}

// TestNavRegion2DPhysicsLayerFlippedTiles checks that a tile whose shape is only on a named physics layer carves it as the cell flips and rotates it, for a polygon and for a rectangle, which are read separately.
func TestNavRegion2DPhysicsLayerFlippedTiles(t *testing.T) {
	const tileset = `version: 2
name: world
tileWidth: 16
tileHeight: 16
image: tiles.png
columns: 2
tileCount: 2
physicsLayers:
  - name: collision
tiles:
  - id: 0
    physics:
      collision:
        shapes:
          - kind: polygon
            points: [[0, 0], [16, 0], [16, 16]]
  - id: 1
    physics:
      collision:
        shapes:
          - kind: rect
            width: 16
            height: 8
`
	// The diagonal flip, which swaps x and y, comes before the others. The point opposite a solid one through the tile's centre is open.
	cells := []struct {
		flips           string
		triangle, upper core.Point // solid points of tiles 0 and 1
	}{
		{"", core.Point{X: 12, Y: 4}, core.Point{X: 8, Y: 4}},
		{"h", core.Point{X: 4, Y: 4}, core.Point{X: 8, Y: 4}},
		{"v", core.Point{X: 12, Y: 12}, core.Point{X: 8, Y: 12}},
		{"hv", core.Point{X: 4, Y: 12}, core.Point{X: 8, Y: 12}},
		{"d", core.Point{X: 4, Y: 12}, core.Point{X: 4, Y: 8}},
		{"hd", core.Point{X: 12, Y: 12}, core.Point{X: 12, Y: 8}},
		{"vd", core.Point{X: 4, Y: 4}, core.Point{X: 4, Y: 8}},
		{"hvd", core.Point{X: 12, Y: 4}, core.Point{X: 12, Y: 8}},
	}
	var rows [2]string
	for i, c := range cells {
		if i > 0 {
			rows[0], rows[1] = rows[0]+" . ", rows[1]+" . "
		}
		rows[0] += "0" + c.flips
		rows[1] += "1" + c.flips
	}
	doc, err := sceneformat.ParseWith([]byte(`version: 4
layers:
  - name: world
    tilemap:
      tilesetFile: tiles/world.tileset.yaml
      width: 15
      height: 3
      tileWidth: 16
      tileHeight: 16
      tileLayers:
        - name: walls
          rows:
            - `+rows[0]+`
            - `+strings.TrimSpace(strings.Repeat(". ", 15))+`
            - `+rows[1]+`
    objects:
      - id: arena
        components:
          navregion2d:
            points: [[-16, -16], [256, -16], [256, 64], [-16, 64]]
            subtractTileCollision: true
            physicsLayer: collision
`), sceneformat.ParseOptions{Components: sceneformat.NavRegion2DComponentRegistry()})
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(doc, navTileAssets{files: map[string][]byte{"tiles/world.tileset.yaml": []byte(tileset)}})
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range cells {
		for row, solid := range []core.Point{c.triangle, c.upper} {
			x, y := core.Points(i*32), core.Points(row*32)
			if p := (core.Point{X: x + solid.X, Y: y + solid.Y}); built.NavMesh2D.Contains(p) {
				t.Errorf("tile %d%s: solid point %v is walkable", row, c.flips, p)
			}
			if p := (core.Point{X: x + 16 - solid.X, Y: y + 16 - solid.Y}); !built.NavMesh2D.Contains(p) {
				t.Errorf("tile %d%s: open point %v is not walkable", row, c.flips, p)
			}
		}
	}
}

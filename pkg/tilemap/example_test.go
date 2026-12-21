package tilemap_test

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

// level is a small Tiled JSON map (.tmj) with an embedded tileset whose tile 1 is marked solid by a custom property.
const level = `{
	"type": "map", "orientation": "orthogonal", "renderorder": "right-down",
	"width": 4, "height": 3, "tilewidth": 16, "tileheight": 16, "infinite": false,
	"layers": [{
		"type": "tilelayer", "name": "ground", "width": 4, "height": 3, "x": 0, "y": 0,
		"opacity": 1, "visible": true,
		"data": [0, 0, 0, 0,
		         0, 0, 0, 2,
		         2, 2, 2, 2]
	}],
	"tilesets": [{
		"firstgid": 1, "name": "terrain", "image": "terrain.png", "imagewidth": 32, "imageheight": 16,
		"tilewidth": 16, "tileheight": 16, "columns": 2, "tilecount": 2,
		"tiles": [{"id": 1, "properties": [{"name": "kind", "type": "string", "value": "stone"}]}]
	}]
}`

// LoadTiled reads a map exported from Tiled, with its layers, tilesets and properties.
func ExampleLoadTiled() {
	m, err := tilemap.LoadTiled([]byte(level), tilemap.TilesetLoader{
		LoadImage: func(path string) (core.ImageSource, error) { return core.ImageSource{URI: "asset:" + path}, nil },
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(m.Width, m.Height, m.Layers[0].Name, m.TileAt(0, 3, 1))
	fmt.Println(m.TileProperties(2)["kind"].Value)
	fmt.Println(m.WorldToTile(core.Point{X: 40, Y: 20}))
	// Output:
	// 4 3 ground 2
	// stone
	// 2 1
}

// SetFlags marks tile kinds as solid, and Raycast finds the first solid tile along a line, as a line-of-sight or ground check does.
func ExampleTilemap_Raycast() {
	m := tilemap.New(8, 4, 16, 16, tilemap.NewGridTileset(1, core.ImageSource{URI: "asset:terrain.png"}, 16, 16, 2, 2))
	m.Layers = append(m.Layers, tilemap.NewTileLayer("ground", 8, 4, make([]uint32, 8*4)))
	m.FillRect(0, 5, 0, 1, 4, 2) // a wall at column 5
	m.SetFlags(2, tilemap.TileSolid)

	hit, ok := m.Raycast(core.Point{X: 8, Y: 24}, core.Point{X: 120, Y: 24}, tilemap.TileSolid)
	fmt.Println(ok, hit.Col, hit.Row, hit.Point, hit.Normal)
	// Output:
	// true 5 1 {80 24} {-1 0}
}

// A Camera follows a target smoothly, stays inside its bounds and converts between world and view points.
func ExampleCamera() {
	cam := &tilemap.Camera{Width: 320, Height: 180, Zoom: 1, Bounds: &core.Bounds{Size: core.Size{Width: 640, Height: 360}}}
	cam.Follow(core.Point{X: 600, Y: 100}, 0, time.Second/60)
	cam.Clamp()
	fmt.Println(cam.X, cam.Y, cam.VisibleBounds())
	fmt.Println(cam.WorldToView(core.Point{X: 600, Y: 100}))
	// Output:
	// 480 100 {{320 10} {320 180}}
	// {280 90}
}

// slopes is a Tiled map whose "collision" object layer holds a polyline drawn as the level's ground: flat, down a slope, and flat again.
const slopes = `{
	"type": "map", "orientation": "orthogonal", "renderorder": "right-down",
	"width": 20, "height": 10, "tilewidth": 16, "tileheight": 16, "infinite": false,
	"layers": [{
		"type": "objectgroup", "name": "collision", "x": 0, "y": 0, "opacity": 1, "visible": false,
		"objects": [{
			"id": 1, "name": "", "type": "ground", "x": 0, "y": 80, "width": 0, "height": 0, "rotation": 0, "visible": true,
			"polyline": [{"x": 0, "y": 0}, {"x": 96, "y": 0}, {"x": 224, "y": 64}, {"x": 320, "y": 64}]
		}]
	}],
	"tilesets": []
}`

// PhysicsBodies turns a Tiled polyline into static terrain: a ball dropped on the map's ground line lands on it and rolls down its slope onto the lower floor.
func ExampleObjectLayer_PhysicsBodies() {
	m, err := tilemap.LoadTiled([]byte(slopes), tilemap.TilesetLoader{})
	if err != nil {
		fmt.Println(err)
		return
	}
	terrain := m.Objects[0].PhysicsBodies()
	fmt.Println(len(terrain), terrain[0].Tag, terrain[0].Shape.Kind == physics.ShapeChain)

	w := &physics.RigidWorld{GravityY: 600}
	for _, b := range terrain {
		w.AddBody(physics.NewStaticRigidBody(b.Shape))
	}
	ball := physics.NewRigidCircle(40, 40, 8, 1)
	w.AddBody(ball)
	for range 200 {
		ball.VX = min(ball.VX+2, 80) // a gentle push to the right
		w.Step(time.Second / 60)
	}
	fmt.Printf("%.0f %v\n", ball.Y, ball.X > 224)
	// Output:
	// 1 ground true
	// 136 true
}

// caveTileset is a YAML tileset (*.tileset.yaml): a grid image whose tile 0 is solid and whose tile 2 is a slope.
const caveTileset = `version: 1
name: cave
tileWidth: 16
tileHeight: 16
image: tiles/cave.png
columns: 4
tileCount: 4
tiles:
  - id: 0
    solid: true
    properties:
      kind: stone
  - id: 2
    shapes:
      - kind: polygon
        points: [[0, 16], [16, 0], [16, 16]]
`

// ParseTileset reads a YAML tileset, and AddTilesetDoc builds it into a map's tileset with its flags, properties and collision shapes.
func ExampleTilemap_AddTilesetDoc() {
	doc, err := tilemap.ParseTileset([]byte(caveTileset))
	if err != nil {
		fmt.Println(err)
		return
	}
	m := tilemap.New(3, 1, 16, 16)
	if _, err := m.AddTilesetDoc(doc, 1, tilemap.TilesetAssets{}); err != nil {
		fmt.Println(err)
		return
	}
	m.Layers = append(m.Layers, tilemap.NewTileLayer("ground", 3, 1, []uint32{1, 0, 3}))
	fmt.Println(m.FlagsAt(0, 0) == tilemap.TileSolid, m.TileProperties(1)["kind"].Value)
	fmt.Println(m.TileShapes(3)[0].Points)
	// Output:
	// true stone
	// [{0 16} {16 0} {16 16}]
}

// TileRectChangesSince replays single-cell edits and chunk loads/unloads as tile rectangles, and ForEachCellFlags lists per-cell overrides deterministically.
func ExampleTilemap_TileRectChangesSince() {
	m := tilemap.NewInfinite(16, 16)
	m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", 16)}
	rev := m.TileRevision()

	ch := tilemap.NewChunk(tilemap.ChunkCoord{X: -1, Y: 0}, 16)
	ch.SetTile(0, 0, 1)
	_ = m.PutChunk(0, ch)
	m.SetCellFlags(-1, 0, tilemap.TileSolid)

	_, ok := m.TileRectChangesSince(rev, func(col, row, w, h int) {
		fmt.Printf("rect %d %d %dx%d\n", col, row, w, h)
	})
	m.ForEachCellFlags(func(col, row int, flags tilemap.TileFlags) {
		fmt.Printf("override %d %d %v\n", col, row, flags == tilemap.TileSolid)
	})
	fmt.Println("incremental", ok)
	// Output:
	// rect -16 0 16x16
	// rect -1 0 1x1
	// override -1 0 true
	// incremental true
}

// TileCellPhysics and TileCellNavigation apply a TileAlternative's composed flips and shape overrides to physics and navigation definitions.
func ExampleTilemap_TileCellPhysics() {
	ts := tilemap.NewGridTileset(1, core.ImageSource{}, 16, 16, 1, 1)
	ts.PhysicsLayers = []tilemap.TilesetPhysicsLayer{{Name: "world"}}
	ts.TilePhysics = map[uint32]map[string]tilemap.TilePhysics{
		0: {"world": {VelocityX: 40}},
	}
	ts.NavigationLayers = []tilemap.TilesetNavigationLayer{{Name: "ground"}}
	ts.TileNavigation = map[uint32]map[string]tilemap.TileNavigation{
		0: {"ground": {Polygon: []core.Point{{X: 8, Y: 0}, {X: 16, Y: 0}, {X: 16, Y: 16}, {X: 8, Y: 16}}}},
	}
	ts.TileAlternatives = map[uint32]map[int]tilemap.TileAlternative{
		0: {1: {Alt: 1, FlipFlags: tilemap.FlipHorizontal}},
	}
	m := tilemap.New(1, 1, 16, 16, ts)
	tp, _ := m.TileCellPhysics(tilemap.TileCell{GID: 1, Alt: 1}, "world")
	tn, _ := m.TileCellNavigation(tilemap.TileCell{GID: 1, Alt: 1}, "ground")
	fmt.Println(tp.VelocityX, tn.Polygon[1])
	// Output:
	// -40 {0 0}
}

// LoadLDtkWith reads an LDtk project with external .ldtkl levels, level backgrounds, layer parallax, entity IIDs/EntityRef links, and per-tile alpha.
func ExampleLoadLDtkWith() {
	const project = `{
		"defaultGridSize": 16,
		"externalLevels": true,
		"worldLayout": "LinearHorizontal",
		"defs": {
			"tilesets": [{"uid": 1, "identifier": "T", "relPath": "tiles.png", "pxWid": 32, "pxHei": 16, "tileGridSize": 16, "__cWid": 2, "__cHei": 1}],
			"layers": [{"uid": 10, "identifier": "Mist", "type": "Tiles", "gridSize": 16, "parallaxFactorX": 0.5, "parallaxFactorY": 0}]
		},
		"levels": [
			{"identifier": "Stage_0", "iid": "lvl-0", "uid": 0, "pxWid": 32, "pxHei": 16, "externalRelPath": "Stage_0.ldtkl", "layerInstances": null},
			{"identifier": "Stage_1", "iid": "lvl-1", "uid": 1, "pxWid": 48, "pxHei": 16, "externalRelPath": "Stage_1.ldtkl", "layerInstances": null}
		]
	}`
	const stage0 = `{
		"identifier": "Stage_0", "iid": "lvl-0", "uid": 0, "pxWid": 32, "pxHei": 16,
		"bgRelPath": "sky.png", "bgColor": "#102030",
		"__bgPos": {"topLeftPx": [0, 0], "scale": [1, 1], "cropRect": [0, 0, 32, 16]},
		"layerInstances": [
			{"__identifier": "Entities", "__type": "Entities", "__cWid": 2, "__cHei": 1, "__gridSize": 16, "visible": true, "entityInstances": [
				{"__identifier": "Switch", "iid": "sw-1", "px": [0, 0], "width": 16, "height": 16, "fieldInstances": [
					{"__identifier": "target", "__type": "EntityRef", "__value": {"entityIid": "door-1", "layerIid": "l1", "levelIid": "lvl-1", "worldIid": "w0"}}
				]}
			]},
			{"__identifier": "Mist", "__type": "Tiles", "__cWid": 2, "__cHei": 1, "__gridSize": 16, "__tilesetDefUid": 1, "layerDefUid": 10, "visible": true, "gridTiles": [
				{"px": [0, 0], "src": [0, 0], "f": 0, "t": 0, "a": 0.5}
			]}
		]
	}`
	opts := tilemap.LDtkOptions{
		LoadExternalLevel: func(relPath string) ([]byte, error) {
			if relPath == "Stage_0.ldtkl" {
				return []byte(stage0), nil
			}
			return []byte(`{"identifier":"Stage_1","pxWid":48,"pxHei":16,"layerInstances":[]}`), nil
		},
	}
	w, err := tilemap.LoadLDtkWorldWith([]byte(project), "", opts)
	if err != nil {
		fmt.Println(err)
		return
	}
	m, err := w.LoadLevel("Stage_0")
	if err != nil {
		fmt.Println(err)
		return
	}
	ref, _ := m.ObjectByIID("sw-1").Properties.EntityRef("target")
	fmt.Println(w.Levels[1].Origin, len(m.ImageLayers), m.Layers[0].ParallaxX, m.Layers[0].TileAlphaAt(0, 0), ref.EntityIID)
	// Output:
	// {32 0} 1 0.5 0.5 door-1
}

// LoadLDtk keeps each IntGrid layer's cell values and their definitions, so a level can paint data such as water depth that is not collision.
func ExampleTilemap_IntGridAt() {
	const project = `{
		"defaultGridSize": 16,
		"defs": {"layers": [{"uid": 1, "identifier": "Water", "type": "IntGrid", "intGridValues": [
			{"value": 1, "identifier": "Shallow", "color": "#88CCFF"},
			{"value": 2, "identifier": "Deep", "color": "#0044AA"}
		]}]},
		"levels": [{"identifier": "Lake", "pxWid": 48, "pxHei": 16, "layerInstances": [
			{"__identifier": "Water", "__type": "IntGrid", "__cWid": 3, "__cHei": 1, "__gridSize": 16, "layerDefUid": 1, "intGridCsv": [1, 2, 0]}
		]}]
	}`
	// Water is not collision, so map both values to no flags.
	m, err := tilemap.LoadLDtkWith([]byte(project), "Lake", tilemap.LDtkOptions{IntGridFlags: map[string]tilemap.TileFlags{"shallow": 0, "deep": 0}})
	if err != nil {
		fmt.Println(err)
		return
	}
	water := m.IntGrid("Water")
	deep, _ := water.Value("Deep")
	for col := range water.Width {
		v := m.IntGridAt("Water", col, 0)
		fmt.Println(col, v, water.Defs[v].Identifier, v == deep, m.FlagsAt(col, 0))
	}
	// Output:
	// 0 1 Shallow false 0
	// 1 2 Deep true 0
	// 2 0  false 0
}

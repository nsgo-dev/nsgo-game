package sceneformat_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/procgen"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func TestApplyPlacement2DScenePathAndIdempotentRerun(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "village",
		VirtualWidth:  64,
		VirtualHeight: 48,
		Layers: []sceneformat.LayerDoc{
			{
				Name:  "world",
				Space: sceneformat.SpaceWorld,
				Tilemap: &sceneformat.TilemapDoc{
					Tileset:    "ground",
					TileWidth:  16,
					TileHeight: 16,
					Width:      4,
					Height:     3,
					Data:       []int{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1},
				},
				Objects: []sceneformat.ObjectDoc{
					{
						ID:   "hero",
						Name: "Hero",
						X:    8,
						Y:    8,
					},
					{
						ID:   "road",
						Name: "Road",
						X:    4,
						Y:    10,
						Components: map[string]any{
							sceneformat.Path2DComponentName: map[string]any{
								"version": 1,
								"closed":  false,
								"points": []sceneformat.PathPoint2D{
									{X: 0, Y: 0},
									{X: 40, Y: 0},
								},
							},
						},
					},
				},
			},
		},
	}

	p, err := procgen.ParsePlacement([]byte(`version: 1
seed: 7
steps:
  - id: lamps
    sampler: path
    path: road
    spacing: 10
    offset: 4
    prefab: lamp
  - id: flowers
    sampler: grid
    spacing: 2
    count: 2
    tile: 3
`))
	if err != nil {
		t.Fatal(err)
	}

	opts := sceneformat.PlacementSceneOptions{
		Source: "placements/village.placement.yaml",
	}
	res1, err := sceneformat.ApplyPlacement(doc, p, opts)
	if err != nil {
		t.Fatal(err)
	}
	if res1.GroupID != "placement_village" {
		t.Fatalf("GroupID = %q, want placement_village", res1.GroupID)
	}
	if res1.ObjectsPlaced != 5 {
		t.Fatalf("ObjectsPlaced = %d, want 5", res1.ObjectsPlaced)
	}
	if res1.TilesPainted != 2 {
		t.Fatalf("TilesPainted = %d, want 2", res1.TilesPainted)
	}
	// Hand-placed hero and road must still be present alongside the single generated group.
	objs := doc.Layers[0].Objects
	if len(objs) != 3 {
		t.Fatalf("expected 3 top-level objects (hero, road, placement_village), got %d", len(objs))
	}
	gen := &objs[2]
	if !sceneformat.IsGeneratedPlacementGroup(gen) {
		t.Fatalf("expected generated group marker on %+v", gen)
	}
	// First lamp along world-shifted path (4, 10) -> (44, 10) with offset +4 sits at (4, 14).
	if gen.Children[0].X != 4 || gen.Children[0].Y != 14 {
		t.Errorf("first lamp = (%v, %v), want (4, 14)", gen.Children[0].X, gen.Children[0].Y)
	}

	// Scene must validate and encode cleanly.
	encoded1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode failed: %v", err)
	}

	// Rerunning ApplyPlacement must replace the generated group idempotently without duplicating it.
	res2, err := sceneformat.ApplyPlacement(doc, p, opts)
	if err != nil {
		t.Fatal(err)
	}
	if res2.ObjectsPlaced != res1.ObjectsPlaced || len(doc.Layers[0].Objects) != 3 {
		t.Fatalf("rerun changed object counts: objects=%d topLevel=%d", res2.ObjectsPlaced, len(doc.Layers[0].Objects))
	}
	encoded2, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded1) != string(encoded2) {
		t.Fatal("rerun did not produce byte-identical scene YAML")
	}

	// Refuses to overwrite a hand-placed object sharing GroupID.
	if _, err := sceneformat.ApplyPlacement(doc, p, sceneformat.PlacementSceneOptions{GroupID: "hero"}); err == nil {
		t.Fatal("expected error when GroupID collides with hand-placed object")
	}

	// Rerunning with a placement that yields 0 objects removes the stale generated group instead of leaving an empty container.
	emptyP, err := procgen.ParsePlacement([]byte(`version: 1
seed: 7
steps:
  - id: all
    sampler: grid
    spacing: 2
  - id: none
    filter: subtract
    input: all
    shapes:
      - circle: {x: 2, y: 2, radius: 100}
    prefab: lamp
`))
	if err != nil {
		t.Fatal(err)
	}
	resEmpty, err := sceneformat.ApplyPlacement(doc, emptyP, opts)
	if err != nil {
		t.Fatal(err)
	}
	if resEmpty.ObjectsPlaced != 0 {
		t.Fatalf("ObjectsPlaced = %d, want 0", resEmpty.ObjectsPlaced)
	}
	if len(doc.Layers[0].Objects) != 2 {
		t.Fatalf("expected stale generated group to be removed leaving 2 hand-placed objects, got %d", len(doc.Layers[0].Objects))
	}
}

func TestApplyPlacement3DTerrainScene(t *testing.T) {
	hm := world3d.NewHeightmap(9, 9, 2, 6)
	for r := range hm.Rows {
		for c := range hm.Cols {
			hm.Heights[r*hm.Cols+c] = float32(c) / 8.0
		}
	}
	hmPNG, err := world3d.EncodeHeightmapPNG(hm)
	if err != nil {
		t.Fatal(err)
	}
	terrainYAML, err := world3d.EncodeTerrain(&world3d.TerrainDoc{
		Version:     world3d.TerrainFormatVersion,
		Name:        "hill",
		Heightmap:   "worlds/hill_height.png",
		CellSize:    2,
		HeightScale: 6,
		Layers: []world3d.TerrainLayerDoc{
			{Name: "grass"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"worlds/hill.terrain.yaml": {Data: terrainYAML},
		"worlds/hill_height.png":   {Data: hmPNG},
	}

	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "hill3d",
		Layers: []sceneformat.LayerDoc{
			{
				Name:  "world",
				Space: sceneformat.SpaceWorld,
				Objects: []sceneformat.ObjectDoc{
					{ID: "ground", Terrain: "worlds/hill.terrain.yaml"},
				},
			},
		},
	}

	p, err := procgen.ParsePlacement([]byte(`version: 1
seed: 9
steps:
  - id: scatter
    sampler: surface
    density: 0.15
  - id: trees
    filter: height
    input: scatter
    minHeight: 1
    maxHeight: 5
    rotation: [0, 360]
    scale: [0.8, 1.2]
    alignToNormal: 0.8
    spawn:
      - mesh: box
      - mesh: models/pine.glb
`))
	if err != nil {
		t.Fatal(err)
	}

	res, err := sceneformat.ApplyPlacement(doc, p, sceneformat.PlacementSceneOptions{
		FS:     fsys,
		Source: "placements/hill.placement.yaml",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ObjectsPlaced == 0 {
		t.Fatal("expected 3D objects placed on terrain")
	}
	gen := &doc.Layers[0].Objects[1]
	if !sceneformat.IsGeneratedPlacementGroup(gen) {
		t.Fatal("expected generated group on 3D scene")
	}
	for _, ch := range gen.Children {
		if !(ch.Y >= 1) || !(ch.Y <= 5) {
			t.Errorf("child %s world Y=%v outside [1, 5]", ch.ID, ch.Y)
		}
		if ch.Mesh != "box" && ch.Model != "models/pine.glb" {
			t.Errorf("child %s has mesh=%q model=%q, want box or models/pine.glb", ch.ID, ch.Mesh, ch.Model)
		}
		if !slices.Contains(ch.Groups, sceneformat.PlacementGeneratedGroup) {
			t.Errorf("child %s missing %q group", ch.ID, sceneformat.PlacementGeneratedGroup)
		}
	}
	if _, err := sceneformat.Encode(doc); err != nil {
		t.Fatalf("Encode 3D scene failed: %v", err)
	}
}

func TestRunPlacementForCellStreamedPartition(t *testing.T) {
	hm := world3d.NewHeightmap(17, 17, 2, 4)
	part := &sceneformat.Partition{
		CellSize:     16,
		LoadRadius:   1,
		UnloadRadius: 2,
		Plane:        sceneformat.PartitionPlaneXZ,
	}
	p, err := procgen.ParsePlacement([]byte(`version: 1
seed: 5
steps:
  - id: props
    sampler: surface
    density: 0.1
    mesh: box
`))
	if err != nil {
		t.Fatal(err)
	}
	in := procgen.PlacementInput{Heightmap: hm}

	pts00, objs00, err := sceneformat.RunPlacementForCell(p, in, part, sceneformat.CellKey{Coord: sceneformat.CellCoord{X: 0, Y: 0}}, sceneformat.PlacementSceneOptions{Source: "world.placement.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	pts10, objs10, err := sceneformat.RunPlacementForCell(p, in, part, sceneformat.CellKey{Coord: sceneformat.CellCoord{X: 1, Y: 0}}, sceneformat.PlacementSceneOptions{Source: "world.placement.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	if len(pts00) == 0 || len(pts10) == 0 {
		t.Fatalf("expected objects in both streamed cells, got %d and %d", len(pts00), len(pts10))
	}
	if len(objs00) != len(pts00) || len(objs10) != len(pts10) {
		t.Fatal("object count mismatch with points")
	}
	seen := make(map[string]bool)
	for _, o := range objs00 {
		if !(o.X >= 0) || !(o.X < 16) || !(o.PosZ >= 0) || !(o.PosZ < 16) {
			t.Errorf("cell (0,0) object %s at (%v, %v) out of bounds", o.ID, o.X, o.PosZ)
		}
		seen[o.ID] = true
	}
	for _, o := range objs10 {
		if !(o.X >= 16) || !(o.X < 32) || !(o.PosZ >= 0) || !(o.PosZ < 16) {
			t.Errorf("cell (1,0) object %s at (%v, %v) out of bounds", o.ID, o.X, o.PosZ)
		}
		if seen[o.ID] {
			t.Errorf("duplicate ID %q across cells", o.ID)
		}
	}
}

// halfDensityPNG encodes an 8×8 grayscale density map whose five western columns are white and three eastern columns black.
func halfDensityPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 5 {
			img.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// objectUpAngle returns the angle in degrees between world up and o's local +Y axis under its fixed-axis Rz * Ry * Rx rotation.
func objectUpAngle(o sceneformat.ObjectDoc) float64 {
	x, y, z := float64(o.RotX), float64(o.RotY), float64(o.RotZ)
	upY := math.Sin(x)*math.Sin(y)*math.Sin(z) + math.Cos(x)*math.Cos(z)
	return math.Acos(max(-1, min(1, upY))) * 180 / math.Pi
}

func TestRunPlacementForCellLoadsDensityMapsBesideThePlacement(t *testing.T) {
	hm := world3d.NewHeightmap(17, 17, 2, 1)
	for i := range hm.Heights {
		hm.Heights[i] = 2
	}
	part := &sceneformat.Partition{CellSize: 16, LoadRadius: 1, UnloadRadius: 2, Plane: sceneformat.PartitionPlaneXZ}
	p, err := procgen.ParsePlacement([]byte(`version: 1
seed: 3
steps:
  - id: ground
    sampler: grid
    spacing: 2
  - id: rocks
    filter: density
    input: ground
    density: 1
    densityMap: trees.density.png
    rotation: [0, 360]
    tilt: [0, 20]
    heightOffset: [-0.3, -0.1]
    mesh: box
`))
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{"worlds/trees.density.png": {Data: halfDensityPNG(t)}}
	opts := sceneformat.PlacementSceneOptions{FS: fsys, Source: "worlds/forest.placement.yaml"}
	in := procgen.PlacementInput{Heightmap: hm}

	west, objs, err := sceneformat.RunPlacementForCell(p, in, part, sceneformat.CellKey{Coord: sceneformat.CellCoord{X: 0, Y: 0}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(west) != 64 || len(objs) != 64 {
		t.Fatalf("west cell placed %d points and %d objects, want all 64 grid points under the white columns", len(west), len(objs))
	}
	for _, o := range objs {
		if !(o.Y >= 2-0.3-1e-6) || !(o.Y <= 2-0.1+1e-6) {
			t.Errorf("%s stands at %v, want 0.1 to 0.3 below the terrain at 2", o.ID, o.Y)
		}
		if a := objectUpAngle(o); !(a <= 20+1e-3) {
			t.Errorf("%s leans %v° from world up, want at most 20°", o.ID, a)
		}
	}
	east, _, err := sceneformat.RunPlacementForCell(p, in, part, sceneformat.CellKey{Coord: sceneformat.CellCoord{X: 1, Y: 0}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, pt := range east {
		if !(pt.X <= 23) {
			t.Errorf("east cell kept %s at x %v under the black columns", pt.ID, pt.X)
		}
	}

	// A map the game passes in overrides the file, which then need not exist.
	blank := world3d.NewDensityMap(2, 2)
	in.DensityMaps = map[string]*world3d.DensityMap{"trees.density.png": blank}
	pts, _, err := sceneformat.RunPlacementForCell(p, in, part, sceneformat.CellKey{}, sceneformat.PlacementSceneOptions{FS: fstest.MapFS{}, Source: opts.Source})
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 0 {
		t.Errorf("a blank density map the game passed kept %d points, want 0", len(pts))
	}

	// A missing file is an error naming the step and the map.
	in.DensityMaps = nil
	_, _, err = sceneformat.RunPlacementForCell(p, in, part, sceneformat.CellKey{}, sceneformat.PlacementSceneOptions{FS: fstest.MapFS{}, Source: opts.Source})
	if err == nil || !strings.Contains(err.Error(), `"rocks"`) || !strings.Contains(err.Error(), "trees.density.png") {
		t.Errorf("missing density map file: err = %v, want one naming step rocks and trees.density.png", err)
	}

	// ApplyPlacement resolves the same file.
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Name: "forest", Layers: []sceneformat.LayerDoc{{Name: "world", Space: sceneformat.SpaceWorld}}}
	res, err := sceneformat.ApplyPlacement(doc, p, sceneformat.PlacementSceneOptions{FS: fsys, Source: opts.Source, Heightmap: hm, Width: 32, Height: 32})
	if err != nil {
		t.Fatal(err)
	}
	// Columns x 0 to 18 lie fully under white and x 20 and 22 under the blend into black, 16 rows each.
	if res.ObjectsPlaced < 160 || res.ObjectsPlaced > 192 {
		t.Errorf("ApplyPlacement placed %d objects, want 160 to 192", res.ObjectsPlaced)
	}
}

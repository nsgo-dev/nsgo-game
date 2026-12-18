package sceneformat_test

import (
	"slices"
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
		if ch.Y < 1 || ch.Y > 5 {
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
		if o.X < 0 || o.X >= 16 || o.PosZ < 0 || o.PosZ >= 16 {
			t.Errorf("cell (0,0) object %s at (%v, %v) out of bounds", o.ID, o.X, o.PosZ)
		}
		seen[o.ID] = true
	}
	for _, o := range objs10 {
		if o.X < 16 || o.X >= 32 || o.PosZ < 0 || o.PosZ >= 16 {
			t.Errorf("cell (1,0) object %s at (%v, %v) out of bounds", o.ID, o.X, o.PosZ)
		}
		if seen[o.ID] {
			t.Errorf("duplicate ID %q across cells", o.ID)
		}
	}
}

package sceneformat_test

import (
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// countingModels is a sceneformat.ModelResolver over fsys that counts its loads per path.
type countingModels struct {
	fsys  fstest.MapFS
	loads map[string]int
}

func (c *countingModels) Model(p string) (*gltf.Document, error) {
	if c.loads == nil {
		c.loads = make(map[string]int)
	}
	c.loads[p]++
	return gltf.LoadFS(c.fsys, p)
}

// partitionModelScene returns an "xz" scene with 32-unit cells, a 128-unit "far" grid when far is set, and objs on one layer.
func partitionModelScene(far bool, objs ...sceneformat.ObjectDoc) *sceneformat.SceneDoc {
	part := &sceneformat.Partition{CellSize: 32, LoadRadius: 1, UnloadRadius: 2, Plane: sceneformat.PartitionPlaneXZ}
	if far {
		part.Grids = []sceneformat.PartitionGrid{{Name: "far", CellSize: 128, LoadRadius: 1, UnloadRadius: 2}}
	}
	return &sceneformat.SceneDoc{
		Version:   4,
		Partition: part,
		Layers:    []sceneformat.LayerDoc{{Name: "world", Objects: objs}},
	}
}

func partitionModelFS() fstest.MapFS {
	// A crate 24 units wide under a root node that scales it 4x on X and Z, so the whole model is 96 wide and its CrateNode or CrateMesh alone is 24.
	scaled := strings.Replace(string(makeTestGLTFBox(math3d.Vec3{X: -12, Z: -12}, math3d.Vec3{X: 12, Y: 1, Z: 12})),
		`"nodes": [{"name": "CrateNode", "mesh": 0}]`,
		`"nodes": [{"name": "Root", "children": [1], "scale": [4, 1, 4]}, {"name": "CrateNode", "mesh": 0}]`, 1)
	return fstest.MapFS{
		// 96 units wide, three 32-unit cells.
		"models/castle.gltf": {Data: makeTestGLTFBox(math3d.Vec3{X: -48, Z: -48}, math3d.Vec3{X: 48, Y: 20, Z: 48})},
		// 60 by 4, with its pivot at its -X end.
		"models/wall.gltf": {Data: makeTestGLTFBox(math3d.Vec3{}, math3d.Vec3{X: 60, Y: 5, Z: 4})},
		// 4 by 4 and 200 tall.
		"models/tower.gltf":  {Data: makeTestGLTFBox(math3d.Vec3{X: -2, Z: -2}, math3d.Vec3{X: 2, Y: 200, Z: 2})},
		"models/scaled.gltf": {Data: []byte(scaled)},
	}
}

func partitionAssignment(t *testing.T, doc *sceneformat.SceneDoc, opts sceneformat.PartitionOptions, id string) sceneformat.CellAssignment {
	t.Helper()
	res, err := sceneformat.PartitionScene(doc, opts)
	if err != nil {
		t.Fatalf("PartitionScene: %v", err)
	}
	a, ok := res.Assignments[id]
	if !ok {
		t.Fatalf("no assignment for %q", id)
	}
	return a
}

func TestPartitionSceneSizesModelObjectsByTheirGeometry(t *testing.T) {
	assets := sceneformat.FSAssets{FS: partitionModelFS()}
	castle := sceneformat.ObjectDoc{ID: "castle", X: 16, PosZ: 16, Model: "models/castle.gltf"}
	far := sceneformat.CellAssignment{Grid: "far", Coord: sceneformat.CellCoord{}, Promoted: true}

	t.Run("without a resolver a model is placed by its pivot", func(t *testing.T) {
		got := partitionAssignment(t, partitionModelScene(true, castle), sceneformat.PartitionOptions{}, "castle")
		if want := (sceneformat.CellAssignment{}); got != want {
			t.Fatalf("assignment = %+v, want %+v", got, want)
		}
	})

	t.Run("a model three cells wide promotes to the coarser grid", func(t *testing.T) {
		got := partitionAssignment(t, partitionModelScene(true, castle), sceneformat.PartitionOptions{Resolver: assets}, "castle")
		if got != far {
			t.Fatalf("assignment = %+v, want %+v", got, far)
		}
	})

	t.Run("a model wider than every grid is always loaded", func(t *testing.T) {
		got := partitionAssignment(t, partitionModelScene(false, castle), sceneformat.PartitionOptions{Resolver: assets}, "castle")
		if want := (sceneformat.CellAssignment{AlwaysLoaded: true, Promoted: true}); got != want {
			t.Fatalf("assignment = %+v, want %+v", got, want)
		}
	})

	t.Run("an off-center model is placed by the center of its geometry", func(t *testing.T) {
		wall := sceneformat.ObjectDoc{ID: "wall", X: 100, PosZ: 10, Model: "models/wall.gltf"}
		got := partitionAssignment(t, partitionModelScene(true, wall), sceneformat.PartitionOptions{Resolver: assets}, "wall")
		// It spans X 100 to 160, centered at 130, in far cell 1, not its pivot's cell 0.
		if want := (sceneformat.CellAssignment{Grid: "far", Coord: sceneformat.CellCoord{X: 1}, Promoted: true}); got != want {
			t.Fatalf("assignment = %+v, want %+v", got, want)
		}
	})

	t.Run("a model's height counts once rotX lays it down", func(t *testing.T) {
		tower := sceneformat.ObjectDoc{ID: "tower", X: 16, PosZ: 16, Model: "models/tower.gltf"}
		got := partitionAssignment(t, partitionModelScene(true, tower), sceneformat.PartitionOptions{Resolver: assets}, "tower")
		if want := (sceneformat.CellAssignment{}); got != want {
			t.Fatalf("upright assignment = %+v, want %+v", got, want)
		}
		tower.RotX = math.Pi / 2
		got = partitionAssignment(t, partitionModelScene(true, tower), sceneformat.PartitionOptions{Resolver: assets}, "tower")
		if want := (sceneformat.CellAssignment{AlwaysLoaded: true, Promoted: true}); got != want {
			t.Fatalf("laid-down assignment = %+v, want %+v", got, want)
		}
	})

	t.Run("the object's scale and its parent's transform apply", func(t *testing.T) {
		scale := float32(4)
		small := sceneformat.ObjectDoc{ID: "small", X: 16, PosZ: 16, Model: "models/wall.gltf", ScaleX: &scale}
		got := partitionAssignment(t, partitionModelScene(true, small), sceneformat.PartitionOptions{Resolver: assets}, "small")
		if want := (sceneformat.CellAssignment{AlwaysLoaded: true, Promoted: true}); got != want {
			t.Fatalf("scaled assignment = %+v, want %+v", got, want)
		}
		parent := sceneformat.ObjectDoc{ID: "parent", X: 16, PosZ: 16, Children: []sceneformat.ObjectDoc{castle}}
		parent.Children[0].X, parent.Children[0].PosZ = 0, 0
		got = partitionAssignment(t, partitionModelScene(true, parent), sceneformat.PartitionOptions{Resolver: assets}, "parent")
		if got != far {
			t.Fatalf("parent assignment = %+v, want %+v", got, far)
		}
	})

	t.Run("modelNode and modelMesh measure only what the object draws", func(t *testing.T) {
		whole := sceneformat.ObjectDoc{ID: "whole", X: 16, PosZ: 16, Model: "models/scaled.gltf"}
		node := sceneformat.ObjectDoc{ID: "node", X: 16, PosZ: 16, Model: "models/scaled.gltf", ModelNode: "CrateNode"}
		mesh := sceneformat.ObjectDoc{ID: "mesh", X: 16, PosZ: 16, Model: "models/scaled.gltf", ModelMesh: "CrateMesh"}
		res, err := sceneformat.PartitionScene(partitionModelScene(true, whole, node, mesh), sceneformat.PartitionOptions{Resolver: assets})
		if err != nil {
			t.Fatal(err)
		}
		if got := res.Assignments["whole"]; got != far {
			t.Fatalf("whole model assignment = %+v, want %+v", got, far)
		}
		for _, id := range []string{"node", "mesh"} {
			if got, want := res.Assignments[id], (sceneformat.CellAssignment{}); got != want {
				t.Fatalf("%s assignment = %+v, want %+v", id, got, want)
			}
		}
	})

	t.Run("ObjectBounds takes precedence", func(t *testing.T) {
		opts := sceneformat.PartitionOptions{Resolver: assets, ObjectBounds: func(o *sceneformat.ObjectDoc) (float64, float64, bool) {
			return 8, 8, o.ID == "castle"
		}}
		got := partitionAssignment(t, partitionModelScene(true, castle), opts, "castle")
		if want := (sceneformat.CellAssignment{}); got != want {
			t.Fatalf("assignment = %+v, want %+v", got, want)
		}
	})

	t.Run("each model loads once and only on an xz partition", func(t *testing.T) {
		models := &countingModels{fsys: partitionModelFS()}
		other := castle
		other.ID = "castle_2"
		other.X = 200
		res, err := sceneformat.PartitionScene(partitionModelScene(true, castle, other), sceneformat.PartitionOptions{Resolver: models})
		if err != nil {
			t.Fatal(err)
		}
		if got := res.Assignments["castle_2"]; got.Grid != "far" {
			t.Fatalf("castle_2 assignment = %+v, want grid far", got)
		}
		if got := models.loads["models/castle.gltf"]; got != 1 {
			t.Fatalf("castle loads = %d, want 1", got)
		}
		xy := partitionModelScene(true, castle)
		xy.Partition.Plane = ""
		models.loads = nil
		if _, err := sceneformat.PartitionScene(xy, sceneformat.PartitionOptions{Resolver: models}); err != nil {
			t.Fatal(err)
		}
		if len(models.loads) != 0 {
			t.Fatalf("an xy partition loaded models %v", models.loads)
		}
	})

	t.Run("a model that does not load fails naming its object", func(t *testing.T) {
		_, err := sceneformat.PartitionScene(partitionModelScene(true, castle), sceneformat.PartitionOptions{Resolver: sceneformat.FSAssets{FS: fstest.MapFS{}}})
		if err == nil || !strings.Contains(err.Error(), `object "castle"`) || !strings.Contains(err.Error(), "models/castle.gltf") {
			t.Fatalf("err = %v, want one naming object castle and its model", err)
		}
	})
}

package scenemodel_test

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func TestBuildGridMapInstancesMatchesBuildInstances(t *testing.T) {
	glb := crateGLB(t)
	gridYAML := `version: 1
name: Warehouse
cellSize: [2, 2, 2]
meshLibrary: models/crate.glb
boxes:
  - min: [0, 0, 0]
    max: [1, 0, 1]
    tile: Crate
cells:
  - at: [0, 1, 0]
    tile: Crate
    orientation: 5
  - at: [1, 1, 1]
    tile: Crate
    orientation: 43
`
	sceneYAML := `version: 2
name: Warehouse Level
layers:
  - name: level
    objects:
      - id: grid
        x: 10
        "y": 2
        posZ: -4
        gridMap: levels/warehouse.gridmap.yaml
`
	fsys := fstest.MapFS{
		"models/crate.glb":              {Data: glb},
		"levels/warehouse.gridmap.yaml": {Data: []byte(gridYAML)},
	}
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	scene := scene3d.NewScene()
	assets := scenemodel.NewAssets(fsys)
	built, err := scenemodel.Build(doc, scene.Root(), assets)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}

	gm := built.GridMaps["grid"]
	if gm == nil {
		t.Fatal("Built.GridMaps[\"grid\"] is nil")
	}
	if gm.Count() != 6 {
		t.Fatalf("gm.Count() = %d, want 6", gm.Count())
	}
	// The Crate tile is the crate node and its Lid child, so its 6 cells draw 12 parts sharing 2 meshes and 2 materials.
	if len(built.Drawables) != 12 {
		t.Fatalf("len(Drawables) = %d, want 12", len(built.Drawables))
	}
	if built.Meshes != 2 || built.Materials != 2 {
		t.Fatalf("Meshes=%d Materials=%d, want (2, 2)", built.Meshes, built.Materials)
	}

	// Verify every world transform in AppendDrawItems equals parentObject.WorldMatrix() * BuildInstances transform.
	objWorld := built.Objects["grid"].WorldMatrix()
	batches := gm.BuildInstances(nil, nil)
	var wantMats []math3d.Mat4
	for _, b := range batches {
		for _, m := range b.Transforms {
			wantMats = append(wantMats, objWorld.Mul(m))
		}
	}
	items := built.AppendDrawItems(nil)
	if len(items) != len(wantMats) {
		t.Fatalf("AppendDrawItems len = %d, want %d", len(items), len(wantMats))
	}
	matched := make([]bool, len(wantMats))
	for _, it := range items {
		found := false
		for j, wm := range wantMats {
			if !matched[j] && it.Transform.ApproxEqual(wm, 1e-4) {
				matched[j] = true
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("draw item transform %v did not match any BuildInstances transform", it.Transform)
		}
	}
}

func TestBuildGridMapAll48OrientationsExact(t *testing.T) {
	glb := crateGLB(t)
	var b strings.Builder
	b.WriteString("version: 1\ncellSize: [2, 2, 2]\nmeshLibrary: models/crate.glb\ncells:\n")
	for o := range world3d.GridOrientationCountWithMirrors {
		fmt.Fprintf(&b, "  - at: [%d, 0, 0]\n    tile: Crate\n    orientation: %d\n", o, o)
	}
	fsys := fstest.MapFS{
		"models/crate.glb":          {Data: glb},
		"levels/all48.gridmap.yaml": {Data: []byte(b.String())},
	}
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name:    "level",
			Objects: []sceneformat.ObjectDoc{{ID: "g", GridMap: "levels/all48.gridmap.yaml"}},
		}},
	}
	scene := scene3d.NewScene()
	built, err := scenemodel.Build(doc, scene.Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	gm := built.GridMaps["g"]
	crate, _ := gm.Library.ByName("Crate")
	if len(crate.Parts) != 2 {
		t.Fatalf("Crate tile parts = %d, want 2 (the crate and its Lid child)", len(crate.Parts))
	}
	// Two parts per cell: the crate and its lid.
	if len(built.Drawables) != 2*world3d.GridOrientationCountWithMirrors {
		t.Fatalf("len(Drawables) = %d, want %d", len(built.Drawables), 2*world3d.GridOrientationCountWithMirrors)
	}
	mirrored := 0
	for _, d := range built.Drawables {
		if d.PartMirrored(0) {
			mirrored++
		}
	}
	if mirrored != 2*(world3d.GridOrientationCountWithMirrors-world3d.GridOrientationMirrored) {
		t.Fatalf("%d drawables draw mirrored, want %d: every part of a mirrored cell, and nothing else", mirrored, 2*(world3d.GridOrientationCountWithMirrors-world3d.GridOrientationMirrored))
	}
	items := built.AppendDrawItems(nil)
	for o := range world3d.GridOrientationCountWithMirrors {
		cell := gm.CellTransform(world3d.GridCoord{X: o, Y: 0, Z: 0}, uint8(o))
		for pi, part := range crate.Parts {
			want := cell.Mul(part.Transform)
			found := false
			for _, it := range items {
				if it.Transform.ApproxEqual(want, 1e-4) {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("orientation %d part %d transform %v missing from draw items", o, pi, want)
			}
		}
	}
}

func TestBuildGridMapPlacesTilePartsWhereTheirNodesPutThem(t *testing.T) {
	fsys := fstest.MapFS{
		"models/crate.glb":        {Data: crateGLB(t)},
		"levels/one.gridmap.yaml": {Data: []byte("version: 1\nmeshLibrary: models/crate.glb\ncells:\n  - at: [2, 0, 0]\n    tile: Crate\n")},
	}
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Layers:  []sceneformat.LayerDoc{{Name: "level", Objects: []sceneformat.ObjectDoc{{ID: "g", GridMap: "levels/one.gridmap.yaml"}}}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	if len(built.Drawables) != 2 {
		t.Fatalf("len(Drawables) = %d, want the crate and its lid", len(built.Drawables))
	}
	// crate.glb's Lid node sits 0.6 above the Crate node, turned a quarter about +Y; the cell's center is (2.5, 0.5, 0.5).
	lid := math3d.TRS(math3d.Vec3{X: 2.5, Y: 1.1, Z: 0.5}, math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/2), math3d.Vec3One())
	crate := math3d.TRS(math3d.Vec3{X: 2.5, Y: 0.5, Z: 0.5}, math3d.QuatIdentity(), math3d.Vec3One())
	for _, want := range []math3d.Mat4{crate, lid} {
		found := false
		for _, it := range built.AppendDrawItems(nil) {
			if it.Transform.ApproxEqual(want, 1e-4) {
				found = true
			}
		}
		if !found {
			t.Fatalf("no draw item at %v", want)
		}
	}
}

func TestBuildPhysicsGridMapColliders(t *testing.T) {
	gridYAML := "version: 1\nmeshLibrary: models/crate.glb\nboxes:\n  - {min: [0, 0, 0], max: [3, 0, 0], tile: Crate}\n"
	sceneYAML := `version: 4
name: Yard
layers:
  - name: level
    objects:
      - {id: row, x: 1, gridMap: levels/row.gridmap.yaml, gridMapColliders: boxes}
      - {id: solid, posZ: 6, gridMap: levels/row.gridmap.yaml, gridMapColliders: mesh}
`
	assets := scenemodel.NewAssets(fstest.MapFS{
		"models/crate.glb":        {Data: crateGLB(t)},
		"levels/row.gridmap.yaml": {Data: []byte(gridYAML)},
	})
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	phys, err := scenemodel.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("scenemodel.BuildPhysics: %v", err)
	}
	want := built.GridMaps["row"].BuildStaticBodies(world3d.GridColliderOptions{Tag: "row"})
	got := phys.GridMapBodies["row"]
	if len(want) == 0 || len(got) != len(want) {
		t.Fatalf("row has %d grid map bodies, want the %d of world3d.GridMap.BuildStaticBodies", len(got), len(want))
	}
	for i, w := range want {
		g := got[i]
		moved := w.Pos.Add(physics3d.Vec3{X: 1})
		if g.Tag != "row" || !(g.Pos.Sub(moved).Len() <= 1e-5) || !(g.Shape.Box.HalfExtents.Sub(w.Shape.Box.HalfExtents).Len() <= 1e-6) {
			t.Fatalf("row body %d = (tag %q, pos %v, half %v), want (row, %v moved 1 along X, %v)", i, g.Tag, g.Pos, g.Shape.Box.HalfExtents, w.Pos, w.Shape.Box.HalfExtents)
		}
	}
	if tm := phys.TriMeshes["solid"]; tm == nil || len(tm.Triangles) == 0 {
		t.Fatalf("solid has no grid map triangle mesh: %+v", tm)
	}
}

func TestBuildGridMapErrorsLeaveParentUnchanged(t *testing.T) {
	glb := crateGLB(t)
	cases := []struct {
		name string
		fsys fstest.MapFS
		want string
	}{
		{
			name: "missing gridmap file",
			fsys: fstest.MapFS{"models/crate.glb": {Data: glb}},
			want: "levels/missing.gridmap.yaml",
		},
		{
			name: "missing tile in library",
			fsys: fstest.MapFS{
				"models/crate.glb":            {Data: glb},
				"levels/missing.gridmap.yaml": {Data: []byte("version: 1\nmeshLibrary: models/crate.glb\ncells:\n  - at: [0, 0, 0]\n    tile: Ghost\n")},
			},
			want: "Ghost",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{
				Version: 2,
				Layers: []sceneformat.LayerDoc{{
					Name:    "level",
					Objects: []sceneformat.ObjectDoc{{ID: "g", GridMap: "levels/missing.gridmap.yaml"}},
				}},
			}
			scene := scene3d.NewScene()
			_, err := scenemodel.Build(doc, scene.Root(), scenemodel.NewAssets(tc.fsys))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want substring %q", err, tc.want)
			}
			if len(scene.Root().Children()) != 0 {
				t.Fatalf("parent modified on error: %d children", len(scene.Root().Children()))
			}
		})
	}
}

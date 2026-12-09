package scenemodel_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/physics3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

// csgBoxDoc is one 1 m CSG box with collision: true, under a parent object, and nothing else.
func csgBoxDoc() *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{
			ID: "parent",
			Children: []sceneformat.ObjectDoc{{
				ID:  "box",
				CSG: &sceneformat.CSGDoc{Shape: "box", Size: [3]float32{1, 1, 1}, Collision: true},
			}},
		}}}},
	}
}

func approxBox(t *testing.T, what string, got physics3d.Box, min, max math3d.Vec3) {
	t.Helper()
	gmin, gmax := got.Min(), got.Max()
	near := func(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-4 }
	if !near(gmin.X, min.X) || !near(gmin.Y, min.Y) || !near(gmin.Z, min.Z) || !near(gmax.X, max.X) || !near(gmax.Y, max.Y) || !near(gmax.Z, max.Z) {
		t.Fatalf("%s bounds = %v..%v, want %v..%v", what, gmin, gmax, min, max)
	}
}

// TestRefreshCSGCollidersFollowsNodes checks that RefreshCSGColliders rebakes a CSG collider after its node is translated or rotated or its parent moves, and leaves an unmoved one alone (#3674).
func TestRefreshCSGCollidersFollowsNodes(t *testing.T) {
	built, err := scenemodel.Build(csgBoxDoc(), scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	h := math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}
	orig := built.CSGColliders["box"]
	approxBox(t, "built", orig.Bounds, h.Scale(-1), h)
	if n := built.RefreshCSGColliders(); n != 0 || built.CSGColliders["box"] != orig {
		t.Fatalf("RefreshCSGColliders on an unmoved scene rebaked %d colliders", n)
	}

	box := built.Objects["box"]
	box.SetPosition(math3d.Vec3{X: 10})
	if n := built.RefreshCSGColliders(); n != 1 {
		t.Fatalf("RefreshCSGColliders after a move rebaked %d colliders, want 1", n)
	}
	moved := built.CSGColliders["box"]
	approxBox(t, "translated", moved.Bounds, math3d.Vec3{X: 9.5, Y: -0.5, Z: -0.5}, math3d.Vec3{X: 10.5, Y: 0.5, Z: 0.5})
	approxBox(t, "old collider", orig.Bounds, h.Scale(-1), h)
	if moved.Tag != "box" || moved.Layer != orig.Layer || moved.Mask != orig.Mask {
		t.Fatalf("rebaked collider tag/layer/mask = %q %v %v, want %q %v %v", moved.Tag, moved.Layer, moved.Mask, "box", orig.Layer, orig.Mask)
	}

	// A quarter turn about Z keeps a cube's bounds but moves its triangles; a scaled box shows it.
	box.SetScale(math3d.Vec3{X: 2, Y: 1, Z: 1})
	box.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, math.Pi/2))
	built.RefreshCSGColliders()
	approxBox(t, "rotated", built.CSGColliders["box"].Bounds, math3d.Vec3{X: 9.5, Y: -1, Z: -0.5}, math3d.Vec3{X: 10.5, Y: 1, Z: 0.5})

	built.Objects["parent"].SetPosition(math3d.Vec3{Y: 3})
	if n := built.RefreshCSGColliders(); n != 1 {
		t.Fatalf("RefreshCSGColliders after moving the parent rebaked %d colliders, want 1", n)
	}
	approxBox(t, "moved parent", built.CSGColliders["box"].Bounds, math3d.Vec3{X: 9.5, Y: 2, Z: -0.5}, math3d.Vec3{X: 10.5, Y: 4, Z: 0.5})

	// BuildPhysics registers the collider at the current pose.
	built.Objects["parent"].SetPosition(math3d.Vec3{Y: -3})
	phys, err := scenemodel.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	approxBox(t, "BuildPhysics", phys.TriMeshes["box"].Bounds, math3d.Vec3{X: 9.5, Y: -4, Z: -0.5}, math3d.Vec3{X: 10.5, Y: -2, Z: 0.5})
}

// TestClothDrapesOnMovedCSGCollider checks that a cloth simulated after its CSG table moved drapes on the table at its new height.
func TestClothDrapesOnMovedCSGCollider(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{
			{ID: "table", Y: -3, CSG: &sceneformat.CSGDoc{Shape: "box", Size: [3]float32{1, 0.2, 1}, Collision: true}},
			{ID: "sheet", Y: 1, Components: map[string]any{sceneformat.Cloth3DComponentName: map[string]any{"width": 1.2, "height": 1.2, "cols": 8, "rows": 8}}},
		}}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	// Move the table up under the sheet, as a timeline track would, before simulating.
	built.Objects["table"].SetPosition(math3d.Vec3{Y: 0.5})
	built.SimulateTo(time.Second)
	cloth := built.Cloths["sheet"]
	center := cloth.SoftWorld.Particles[cloth.Grid.Index(4, 4)].Pos
	if center.Y < 0.55 || center.Y > 0.75 {
		t.Fatalf("cloth center Y = %v, want it draped on the moved table's top at 0.6", center.Y)
	}
	if n := len(cloth.SoftWorld.World.TriMeshes()); n != 1 {
		t.Fatalf("cloth world has %d triangle meshes, want 1", n)
	}
}

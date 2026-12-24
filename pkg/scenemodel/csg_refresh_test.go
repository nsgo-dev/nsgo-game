package scenemodel_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

const csgRefreshSceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: base
        children:
          - id: slab
            csg:
              shape: box
              size: [4, 1, 2]
              collision: true
              collisionLayer: 2
              collisionMask: 5
`

func buildCSGRefreshScene(t *testing.T, yaml string) *scenemodel.Built {
	t.Helper()
	scenemodel.ClearCSGCache()
	doc, err := sceneformat.Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

func assertTriMeshBounds(t *testing.T, label string, tm *physics3d.TriMeshCollider, wantMin, wantMax physics3d.Vec3) {
	t.Helper()
	gotMin, gotMax := tm.Bounds.Min(), tm.Bounds.Max()
	near := func(a, b float32) bool { return math.Abs(float64(a-b)) <= 1e-4 }
	if !near(gotMin.X, wantMin.X) || !near(gotMin.Y, wantMin.Y) || !near(gotMin.Z, wantMin.Z) ||
		!near(gotMax.X, wantMax.X) || !near(gotMax.Y, wantMax.Y) || !near(gotMax.Z, wantMax.Z) {
		t.Fatalf("%s: bounds = [%v, %v], want [%v, %v]", label, gotMin, gotMax, wantMin, wantMax)
	}
}

func TestRefreshCSGCollidersFollowsTranslationRotationAndParent(t *testing.T) {
	built := buildCSGRefreshScene(t, csgRefreshSceneYAML)
	built0 := built.CSGColliders["slab"]
	if built0 == nil {
		t.Fatal("missing slab CSG collider")
	}
	assertTriMeshBounds(t, "build pose", built0, physics3d.Vec3{X: -2, Y: -0.5, Z: -1}, physics3d.Vec3{X: 2, Y: 0.5, Z: 1})

	if got := built.RefreshCSGColliders(); got != nil {
		t.Fatalf("RefreshCSGColliders with nothing moved = %v, want nil", got)
	}
	if built.CSGColliders["slab"] != built0 {
		t.Fatal("RefreshCSGColliders replaced an unmoved collider")
	}

	slab := built.Objects["slab"]
	slab.SetPosition(math3d.Vec3{X: 10})
	if got := built.RefreshCSGColliders(); len(got) != 1 || got[0] != "slab" {
		t.Fatalf("RefreshCSGColliders after translation = %v, want [slab]", got)
	}
	moved := built.CSGColliders["slab"]
	assertTriMeshBounds(t, "translated", moved, physics3d.Vec3{X: 8, Y: -0.5, Z: -1}, physics3d.Vec3{X: 12, Y: 0.5, Z: 1})
	assertTriMeshBounds(t, "replaced collider", built0, physics3d.Vec3{X: -2, Y: -0.5, Z: -1}, physics3d.Vec3{X: 2, Y: 0.5, Z: 1})
	if moved.Tag != "slab" || moved.Layer != 2 || moved.Mask != 5 || moved.Friction != built0.Friction || moved.Restitution != built0.Restitution {
		t.Fatalf("rebaked collider metadata = (tag=%q, layer=%d, mask=%d, friction=%v, restitution=%v), want (slab, 2, 5, %v, %v)",
			moved.Tag, moved.Layer, moved.Mask, moved.Friction, moved.Restitution, built0.Friction, built0.Restitution)
	}

	// A quarter turn about Y swaps the slab's X and Z extents.
	slab.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/2))
	built.RefreshCSGColliders()
	assertTriMeshBounds(t, "rotated", built.CSGColliders["slab"], physics3d.Vec3{X: 9, Y: -0.5, Z: -2}, physics3d.Vec3{X: 11, Y: 0.5, Z: 2})

	// Moving only the parent moves the child's collider.
	built.Objects["base"].SetPosition(math3d.Vec3{Y: 3, Z: -5})
	if got := built.RefreshCSGColliders(); len(got) != 1 || got[0] != "slab" {
		t.Fatalf("RefreshCSGColliders after moving the parent = %v, want [slab]", got)
	}
	assertTriMeshBounds(t, "moved parent", built.CSGColliders["slab"], physics3d.Vec3{X: 9, Y: 2.5, Z: -7}, physics3d.Vec3{X: 11, Y: 3.5, Z: -3})

	// A removed entry stays removed.
	delete(built.CSGColliders, "slab")
	slab.SetPosition(math3d.Vec3{})
	if got := built.RefreshCSGColliders(); got != nil {
		t.Fatalf("RefreshCSGColliders after deleting the entry = %v, want nil", got)
	}
	if _, ok := built.CSGColliders["slab"]; ok {
		t.Fatal("RefreshCSGColliders brought back a deleted entry")
	}
}

func TestBuildPhysicsAndAddCSGCollidersToWorldUseCurrentCSGPose(t *testing.T) {
	built := buildCSGRefreshScene(t, csgRefreshSceneYAML)
	built.Objects["slab"].SetPosition(math3d.Vec3{X: 10})

	down := func(w *physics3d.World, x float32) bool {
		_, ok := w.RaycastFirst(physics3d.Vec3{X: x, Y: 5}, physics3d.Vec3{X: x, Y: -5})
		return ok
	}

	phys, err := scenemodel.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	if down(phys.World, 0) || !down(phys.World, 10) {
		t.Fatalf("BuildPhysics world: hit at x=0 %v, at x=10 %v; want only x=10", down(phys.World, 0), down(phys.World, 10))
	}

	built.Objects["slab"].SetPosition(math3d.Vec3{X: -10})
	w := physics3d.NewWorld()
	built.AddCSGCollidersToWorld(w)
	if down(w, 10) || !down(w, -10) {
		t.Fatalf("AddCSGCollidersToWorld world: hit at x=10 %v, at x=-10 %v; want only x=-10", down(w, 10), down(w, -10))
	}
	// The world BuildPhysics made keeps its own copy at the pose it was built with.
	if !down(phys.World, 10) || down(phys.World, -10) {
		t.Fatal("moving the CSG node changed the collider in an existing physics world")
	}
}

func TestClothBuiltAfterMovingCSGColliderDrapesAtNewPosition(t *testing.T) {
	built := buildCSGRefreshScene(t, `version: 4
layers:
  - name: world
    objects:
      - id: table
        x: 20
        y: 0.5
        csg:
          shape: box
          size: [1, 0.2, 1]
          collision: true
`)
	built.Objects["table"].SetPosition(math3d.Vec3{Y: 0.5})

	w := physics3d.NewWorld()
	built.AddCSGCollidersToWorld(w)
	sw := physics3d.NewSoftWorld()
	sw.World = w
	grid := sw.AddCloth(physics3d.ClothConfig{
		Origin: physics3d.Vec3{X: -0.6, Y: 1, Z: -0.6},
		Width:  1.2,
		Height: 1.2,
		Cols:   8,
		Rows:   8,
	})
	for range 60 {
		sw.Step(time.Second / 60)
	}
	center := sw.Particles[grid.Index(4, 4)].Pos
	if !(center.Y >= 0.55) || !(center.Y <= 0.75) {
		t.Fatalf("cloth centre y = %v, want resting on the moved table top (0.6)", center.Y)
	}
}

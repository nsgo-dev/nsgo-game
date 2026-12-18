package scenemodel_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

const pickSpheres = "version: 2\nlayers:\n  - name: level\n    objects:\n      - id: ball\n        mesh: sphere\n      - id: other\n        mesh: sphere\n        x: 10\n"

func buildPickScene(t *testing.T, opts scenemodel.BuildOptions) (*scene3d.Scene, *scenemodel.Built) {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(pickSpheres))
	if err != nil {
		t.Fatal(err)
	}
	sc := scene3d.NewScene()
	built, err := scenemodel.BuildWith(doc, sc.Root(), nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	sc.UpdateTransforms()
	return sc, built
}

// cornerRay passes 0.636 from the unit sphere's center, outside it but through its bounding box.
var cornerRay = math3d.Ray{Origin: math3d.Vec3{X: 0.45, Y: 0.45, Z: 5}, Dir: math3d.Vec3{Z: -1}}

func TestBuildWithoutPickCollidersHitsBounds(t *testing.T) {
	sc, built := buildPickScene(t, scenemodel.BuildOptions{})
	for _, d := range built.Drawables {
		if d.Node.Collider != nil {
			t.Fatalf("drawable %q has a collider without PickColliders", d.Object)
		}
	}
	hit, ok := sc.RaycastFirst(cornerRay, scene3d.LayerAll)
	if !ok || hit.TriangleIndex != -1 || hit.Point.Z != 0.5 {
		t.Fatalf("default build: hit %v ok %v, want the LocalBounds face at z = 0.5 with TriangleIndex -1", hit, ok)
	}
}

func TestBuildWithPickCollidersHitsTriangles(t *testing.T) {
	sc, built := buildPickScene(t, scenemodel.BuildOptions{PickColliders: true})
	if hit, ok := sc.RaycastFirst(cornerRay, scene3d.LayerAll); ok {
		t.Fatalf("ray outside the sphere hit %v", hit)
	}
	center := math3d.Ray{Origin: math3d.Vec3{X: 0.1, Y: 0.2, Z: 5}, Dir: math3d.Vec3{Z: -1}}
	hit, ok := sc.RaycastFirst(center, scene3d.LayerAll)
	if !ok {
		t.Fatal("ray through the sphere missed")
	}
	if hit.TriangleIndex < 0 {
		t.Fatalf("TriangleIndex = %d, want a triangle", hit.TriangleIndex)
	}
	if r := hit.Point.Len(); math.Abs(float64(r)-0.5) > 0.02 {
		t.Fatalf("hit point %v is %v from the center, want on the sphere's surface (0.5)", hit.Point, r)
	}
	if hit.Normal.X == 0 && hit.Normal.Y == 0 {
		t.Fatalf("normal %v is axis-aligned, want the sphere's surface normal", hit.Normal)
	}
	a, b := built.Drawables[0], built.Drawables[1]
	if a.Parts[0].MeshID != b.Parts[0].MeshID {
		t.Fatalf("spheres have MeshIDs %d and %d, want one shared", a.Parts[0].MeshID, b.Parts[0].MeshID)
	}
	ca, okA := a.Node.Collider.(*scene3d.MeshCollider)
	cb, okB := b.Node.Collider.(*scene3d.MeshCollider)
	if !okA || !okB || len(ca.Triangles) == 0 || &ca.Triangles[0] != &cb.Triangles[0] {
		t.Fatal("drawables sharing a MeshID do not share one triangle slice")
	}
}

func TestAttachMeshCollidersAfterBuild(t *testing.T) {
	sc, built := buildPickScene(t, scenemodel.BuildOptions{})
	built.AttachMeshColliders()
	sc.UpdateTransforms()
	if hit, ok := sc.RaycastFirst(cornerRay, scene3d.LayerAll); ok {
		t.Fatalf("ray outside the sphere hit %v after AttachMeshColliders", hit)
	}
}

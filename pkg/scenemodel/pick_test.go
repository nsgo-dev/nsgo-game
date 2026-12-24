package scenemodel_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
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
	if r := hit.Point.Len(); !(math.Abs(float64(r)-0.5) <= 0.02) {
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
	// Verify attached MeshCollider also carries UV0 and barycentric coordinates.
	center := math3d.Ray{Origin: math3d.Vec3{X: 0.1, Y: 0.2, Z: 5}, Dir: math3d.Vec3{Z: -1}}
	hit, ok := sc.RaycastFirst(center, scene3d.LayerAll)
	if !ok || !hit.HasBarycentric || !hit.HasUV || hit.InstanceID != -1 {
		t.Fatalf("center sphere hit = %+v ok=%v, want HasBarycentric=true HasUV=true InstanceID=-1", hit, ok)
	}
}

func TestUnskinnedMorphColliderAndBoundsSyncOnSetMorphWeights(t *testing.T) {
	doc, err := sceneformat.Parse([]byte("version: 2\nlayers:\n  - name: l\n    objects:\n      - id: morphed\n        mesh: box\n"))
	if err != nil {
		t.Fatal(err)
	}
	sc := scene3d.NewScene()
	built, err := scenemodel.BuildWith(doc, sc.Root(), nil, scenemodel.BuildOptions{})
	if err != nil {
		t.Fatal(err)
	}
	d := built.Drawables[0]
	deltas := make([]math3d.Vec3, len(d.Parts[0].Mesh.Positions))
	for i := range deltas {
		deltas[i] = math3d.Vec3{X: 3.0}
	}
	if err := d.SetMorphTargets(0, []scenemodel.MorphTarget{{Name: "shift_x", Positions: deltas}}); err != nil {
		t.Fatal(err)
	}
	built.AttachMeshColliders()
	sc.UpdateTransforms()

	restRay := math3d.Ray{Origin: math3d.Vec3{X: 0, Y: 0, Z: 5}, Dir: math3d.Vec3{Z: -1}}
	shiftedRay := math3d.Ray{Origin: math3d.Vec3{X: 3.0, Y: 0, Z: 5}, Dir: math3d.Vec3{Z: -1}}

	// Before morphing: hits rest pose, misses shifted position.
	if hit, ok := sc.RaycastFirst(restRay, scene3d.LayerAll); !ok || !hit.HasUV || !hit.HasBarycentric {
		t.Fatalf("rest pose hit = %+v ok=%v, want hit with UV and barycentrics", hit, ok)
	}
	if hit, ok := sc.RaycastFirst(shiftedRay, scene3d.LayerAll); ok {
		t.Fatalf("unexpected hit at shifted position before morph: %+v", hit)
	}

	// Morph to weight 1.0 -> LocalBounds and MeshCollider follow deformed shape!
	if err := d.SetMorphWeights([]float32{1.0}); err != nil {
		t.Fatal(err)
	}
	sc.UpdateTransforms()
	if hit, ok := sc.RaycastFirst(restRay, scene3d.LayerAll); ok {
		t.Fatalf("expected rest pose to miss after morph weight=1, got %+v", hit)
	}
	hit, ok := sc.RaycastFirst(shiftedRay, scene3d.LayerAll)
	if !ok || !hit.HasUV || !hit.HasBarycentric || !(math.Abs(float64(hit.Point.X-3.0)) <= 1e-4) {
		t.Fatalf("morphed hit = %+v ok=%v, want hit at X=3 with UV", hit, ok)
	}
	if b := d.Node.LocalBounds; !(b.Min.X >= 2.4) || !(b.Max.X <= 3.6) {
		t.Fatalf("morphed LocalBounds = %+v, want centered near X=3", b)
	}

	// Return to rest pose via SetMorphTargets(0, nil) (clearing morph targets restores bounds & collider!).
	if err := d.SetMorphWeights([]float32{1.0}); err != nil {
		t.Fatal(err)
	}
	if err := d.SetMorphTargets(0, nil); err != nil {
		t.Fatal(err)
	}
	sc.UpdateTransforms()
	if _, ok := sc.RaycastFirst(restRay, scene3d.LayerAll); !ok {
		t.Fatal("expected rest pose to hit again after clearing morph targets via SetMorphTargets(0, nil)")
	}
	if hit, ok := sc.RaycastFirst(shiftedRay, scene3d.LayerAll); ok {
		t.Fatalf("expected shifted pose to miss after clearing morph targets, got %+v", hit)
	}
}

func TestNewMeshColliderFromMeshSkipsOutOfRangeIndices(t *testing.T) {
	malformed := render3d.Mesh{
		Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
		UVs:       []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 1}},
		Indices:   []uint32{0, 1, 2, 0, 99, 2}, // second triangle out of range
	}
	mc := scenemodel.NewMeshColliderFromMesh(malformed)
	if len(mc.Triangles) != 3 || len(mc.UVs) != 3 {
		t.Fatalf("Triangles=%d UVs=%d, want 3 valid vertices", len(mc.Triangles), len(mc.UVs))
	}
}

func TestNewMultiMeshColliderRespectsVisibleInstanceCount(t *testing.T) {
	quad := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.5, Y: -0.5, Z: 0}, {X: 0.5, Y: -0.5, Z: 0}, {X: 0.5, Y: 0.5, Z: 0},
			{X: -0.5, Y: -0.5, Z: 0}, {X: 0.5, Y: 0.5, Z: 0}, {X: -0.5, Y: 0.5, Z: 0},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1},
			{X: 0, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1},
		},
	}
	base := scenemodel.NewMeshColliderFromMesh(quad)
	mm := render3d.MultiMesh{
		Transforms: []math3d.Mat4{
			math3d.Translate(math3d.Vec3{X: 0}),
			math3d.Translate(math3d.Vec3{X: 3}),
			math3d.Translate(math3d.Vec3{X: 6}),
		},
		VisibleInstanceCount: 2,
	}
	ic := scenemodel.NewMultiMeshCollider(base, mm)
	sc := scene3d.NewScene()
	n := scene3d.NewNode("multi")
	n.SetCollider(ic)
	_ = sc.Add(n)
	sc.UpdateTransforms()

	h1, ok := sc.RaycastFirst(math3d.Ray{Origin: math3d.Vec3{X: 3, Z: 5}, Dir: math3d.Vec3{Z: -1}}, scene3d.LayerAll)
	if !ok || h1.InstanceID != 1 || !h1.HasUV {
		t.Fatalf("instance 1 hit = %+v ok=%v, want InstanceID=1 HasUV=true", h1, ok)
	}
	if h2, ok := sc.RaycastFirst(math3d.Ray{Origin: math3d.Vec3{X: 6, Z: 5}, Dir: math3d.Vec3{Z: -1}}, scene3d.LayerAll); ok {
		t.Fatalf("instance 2 past VisibleInstanceCount unexpectedly hit: %+v", h2)
	}
}

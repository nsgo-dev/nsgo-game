package csg_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
)

func TestPass3CSGBooleansAndTJunctionParity(t *testing.T) {
	sphereA, err := csg.Sphere(1.0, 16, 10)
	if err != nil {
		t.Fatal(err)
	}
	sphereB := sphereA.Transform(math3d.Translate(math3d.Vec3{X: 0.7, Y: 0.2, Z: 0.1})).WithMaterial(2)
	box, err := csg.Box(math3d.Vec3{X: 2.0, Y: 2.0, Z: 2.0})
	if err != nil {
		t.Fatal(err)
	}
	cyl, err := csg.Cylinder(0.6, 3.0, 24)
	if err != nil {
		t.Fatal(err)
	}

	// Union, Subtract, and Intersect must stay watertight, deterministic, and match analytical volume identities:
	// Vol(A ∪ B) + Vol(A ∩ B) == Vol(A) + Vol(B)
	// Vol(A \ B) + Vol(A ∩ B) == Vol(A)
	union1, err := sphereA.Union(sphereB)
	if err != nil {
		t.Fatalf("Union 1: %v", err)
	}
	union2, err := sphereA.Union(sphereB)
	if err != nil {
		t.Fatalf("Union 2: %v", err)
	}
	inter, err := sphereA.Intersect(sphereB)
	if err != nil {
		t.Fatalf("Intersect: %v", err)
	}
	sub, err := sphereA.Subtract(sphereB)
	if err != nil {
		t.Fatalf("Subtract: %v", err)
	}

	resU1 := union1.ToMesh()
	resU2 := union2.ToMesh()
	if len(resU1.Mesh.Positions) != len(resU2.Mesh.Positions) || len(resU1.Mesh.Indices) != len(resU2.Mesh.Indices) {
		t.Fatalf("Union ToMesh not deterministic: (%d,%d) vs (%d,%d)",
			len(resU1.Mesh.Positions), len(resU1.Mesh.Indices),
			len(resU2.Mesh.Positions), len(resU2.Mesh.Indices))
	}
	for i := range resU1.Mesh.Positions {
		if resU1.Mesh.Positions[i] != resU2.Mesh.Positions[i] || resU1.Mesh.Normals[i] != resU2.Mesh.Normals[i] {
			t.Fatalf("Union vertex %d differs between identical runs", i)
		}
	}

	for name, sol := range map[string]*csg.Solid{
		"union":     union1,
		"intersect": inter,
		"subtract":  sub,
	} {
		res := sol.ToMesh()
		assertValidMesh(t, res)
		if len(res.Mesh.Indices) == 0 {
			t.Fatalf("%s mesh is empty", name)
		}
	}

	volA := sphereA.Volume()
	volB := sphereB.Volume()
	volU := union1.Volume()
	volI := inter.Volume()
	volS := sub.Volume()
	if !(math.Abs((volU+volI)-(volA+volB)) <= 1e-3) {
		t.Fatalf("inclusion-exclusion failed: volU+volI=%v vs volA+volB=%v", volU+volI, volA+volB)
	}
	if !(math.Abs((volS+volI)-volA) <= 1e-3) {
		t.Fatalf("subtract identity failed: volS+volI=%v vs volA=%v", volS+volI, volA)
	}

	// Box union box: watertight genus 0 (Euler characteristic 2) with exact volume 12.
	boxOffset := box.Transform(math3d.Translate(math3d.Vec3{X: 1, Y: 0, Z: 0})).WithMaterial(1)
	boxUnion, err := box.Union(boxOffset)
	if err != nil {
		t.Fatalf("box.Union: %v", err)
	}
	boxUnionRes := boxUnion.ToMesh()
	assertValidMesh(t, boxUnionRes)
	if _, _, _, euler, boundary, nonManifold := meshTopology(boxUnionRes.Mesh); boundary != 0 || nonManifold != 0 || euler != 2 {
		t.Fatalf("box union topology: euler=%d boundary=%d nonManifold=%d, want 2/0/0", euler, boundary, nonManifold)
	}

	// Box minus cylinder: genus 1 (Euler characteristic 0), watertight.
	holed, err := box.Subtract(cyl)
	if err != nil {
		t.Fatalf("box.Subtract(cyl): %v", err)
	}
	holedRes := holed.ToMesh()
	assertValidMesh(t, holedRes)
	_, _, _, euler, boundary, nonManifold := meshTopology(holedRes.Mesh)
	if boundary != 0 || nonManifold != 0 || euler != 0 {
		t.Fatalf("box-cyl topology: euler=%d boundary=%d nonManifold=%d, want 0/0/0", euler, boundary, nonManifold)
	}
}

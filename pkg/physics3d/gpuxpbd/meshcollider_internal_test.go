package gpuxpbd

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

// TestMeshGridListsEveryTouchingTriangle checks the grid's one guarantee: a sphere no wider than the grid's pad, centred anywhere, touches only triangles listed in the cell holding its centre.
func TestMeshGridListsEveryTouchingTriangle(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	rv := func(scale float32) physics3d.Vec3 {
		return physics3d.Vec3{X: (rng.Float32()*2 - 1) * scale, Y: (rng.Float32()*2 - 1) * scale, Z: (rng.Float32()*2 - 1) * scale}
	}
	var tris []meshTriangle
	for range 200 {
		c := rv(1)
		tris = append(tris, meshTriangle{a: c.Add(rv(0.2)), b: c.Add(rv(0.2)), c: c.Add(rv(0.2))})
	}
	// One large triangle spans most cells.
	tris = append(tris, meshTriangle{a: physics3d.Vec3{X: -1.2, Y: -1.2, Z: -1.2}, b: physics3d.Vec3{X: 1.2, Y: -1.2, Z: 1.2}, c: physics3d.Vec3{X: 0, Y: 1.2, Z: 0}})
	const radius = 0.05
	g := buildMeshGrid(tris, radius*meshGridPad)
	if cells := g.dims[0] * g.dims[1] * g.dims[2]; cells < 8 || cells > maxMeshGridCells {
		t.Fatalf("grid has %d cells (%v)", cells, g.dims)
	}
	checked := 0
	for range 20000 {
		p := rv(1.4)
		c := g.cellOf(p)
		f := [3]float32{(p.X - g.origin.X) * g.invCell.X, (p.Y - g.origin.Y) * g.invCell.Y, (p.Z - g.origin.Z) * g.invCell.Z}
		inside := true
		for a := range 3 {
			if f[a] < 0 || f[a] >= float32(g.dims[a]) {
				inside = false
			}
		}
		cell := (c[2]*g.dims[1]+c[1])*g.dims[0] + c[0]
		listed := g.cellTris[g.cellOff[cell]:g.cellOff[cell+1]]
		for ti, tri := range tris {
			if !physics3d.TestSphereTriangle(physics3d.Sphere{Center: p, Radius: radius}, physics3d.Triangle{A: tri.a, B: tri.b, C: tri.c}).Hit {
				continue
			}
			checked++
			if !inside {
				t.Fatalf("point %+v touches triangle %d but lies outside the grid", p, ti)
			}
			if !slices.Contains(listed, uint32(ti)) {
				t.Fatalf("point %+v touches triangle %d, which cell %v does not list", p, ti, c)
			}
		}
	}
	if checked < 1000 {
		t.Fatalf("only %d contacts checked; the fixture is too sparse", checked)
	}
}

func TestMeshGridCapsCells(t *testing.T) {
	// Tiny triangles spread over a large space would ask for far more cells than the cap.
	var tris []meshTriangle
	for i := range 1000 {
		o := physics3d.Vec3{X: float32(i%10) * 10, Y: float32(i/10%10) * 10, Z: float32(i/100) * 10}
		tris = append(tris, meshTriangle{a: o, b: o.Add(physics3d.Vec3{X: 0.001}), c: o.Add(physics3d.Vec3{Z: 0.001})})
	}
	g := buildMeshGrid(tris, 1e-4)
	if cells := g.dims[0] * g.dims[1] * g.dims[2]; cells > maxMeshGridCells {
		t.Fatalf("grid has %d cells, over the cap %d", cells, maxMeshGridCells)
	}
	if int(g.cellOff[len(g.cellOff)-1]) != len(g.cellTris) {
		t.Fatal("cell offsets do not end at the triangle list length")
	}
}

func TestSnapshotMeshesResolvesTriangleFriction(t *testing.T) {
	verts := []physics3d.Vec3{{}, {X: 1}, {Z: 1}, {X: 1, Z: 1}, {X: 2}}
	tm := physics3d.NewTriMeshColliderWithMaterials(verts, []uint32{0, 2, 1, 1, 2, 3, 1, 3, 4, 0, 0, 1}, []*physics3d.PhysicsMaterial{{Friction: 0.9}, nil}, []uint16{0, 1})
	tm.Friction = 0.3
	snaps := snapshotMeshes([]*physics3d.TriMeshCollider{tm, nil})
	if len(snaps) != 1 || len(snaps[0].triangles) != 3 {
		t.Fatalf("snapshot = %+v, want one mesh of 3 triangles (the degenerate one dropped)", snaps)
	}
	tris := flattenMeshTriangles(snaps)
	want := []float32{0.9, 0.3, 0.3}
	for i, tri := range tris {
		if tri.friction != want[i] {
			t.Fatalf("triangle %d friction = %v, want %v", i, tri.friction, want[i])
		}
	}
	// The snapshot keeps the mesh as it was.
	tm.Triangles[0].A.Y = 5
	if snaps[0].triangles[0].A.Y != 0 {
		t.Fatal("snapshot shares the mesh's triangles")
	}
}

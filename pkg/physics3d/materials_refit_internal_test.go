package physics3d

import (
	"math"
	"slices"
	"testing"
	"time"
)

func TestTriMeshRefitPreservesTopologyAndZeroAllocs(t *testing.T) {
	// 8x8 grid = 128 triangles -> deep multi-level BVH.
	const nx, nz = 8, 8
	verts := make([]Vec3, 0, (nx+1)*(nz+1))
	for iz := 0; iz <= nz; iz++ {
		for ix := 0; ix <= nx; ix++ {
			verts = append(verts, Vec3{X: float32(ix - nx/2), Y: 0, Z: float32(iz - nz/2)})
		}
	}
	indices := make([]uint32, 0, nx*nz*6)
	stride := nx + 1
	for iz := 0; iz < nz; iz++ {
		for ix := 0; ix < nx; ix++ {
			v00 := uint32(iz*stride + ix)
			v10 := v00 + 1
			v01 := v00 + uint32(stride)
			v11 := v01 + 1
			indices = append(indices, v00, v01, v11, v00, v11, v10)
		}
	}

	tm := NewTriMeshCollider(verts, indices)
	if len(tm.nodes) <= 1 {
		t.Fatalf("expected multi-node BVH, got %d nodes", len(tm.nodes))
	}

	// Snapshot topology before refit.
	origLen := len(tm.nodes)
	origCap := cap(tm.nodes)
	origBacking := &tm.nodes[0]
	type topo struct {
		left, right, firstTri, triCount int
	}
	origTopo := make([]topo, origLen)
	for i, n := range tm.nodes {
		origTopo[i] = topo{n.left, n.right, n.firstTri, n.triCount}
	}
	origOrder := slices.Clone(tm.triOrder)

	// Attach to a World with a sleeping body resting on the mesh so Refit exercises
	// broadphase update + WakeInBox on the allocation-free path as well.
	w := NewWorld()
	w.AddTriMesh(tm)
	b := w.AddBody(NewDynamicBody(
		BoxShape(Box{HalfExtents: Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
		Vec3{X: 0, Y: 0.55, Z: 0},
		1.0,
	))
	for range 240 {
		w.Step(time.Second / 60)
		if b.Sleeping {
			break
		}
	}
	if !b.Sleeping {
		t.Fatal("expected body to sleep on TriMesh floor")
	}

	// Deform vertices and verify topology is 100% preserved.
	deformed := make([]Vec3, len(verts))
	for i, v := range verts {
		deformed[i] = Vec3{
			X: v.X*1.5 + 2.0,
			Y: float32(math.Sin(float64(v.X)*0.6) - 1.5),
			Z: v.Z * 1.2,
		}
	}
	if err := tm.UpdateVertices(deformed); err != nil {
		t.Fatalf("UpdateVertices: %v", err)
	}
	if b.Sleeping {
		t.Fatal("expected UpdateVertices to wake resting body")
	}
	if len(tm.nodes) != origLen || cap(tm.nodes) != origCap || &tm.nodes[0] != origBacking {
		t.Fatalf("BVH nodes slice changed: len %d->%d cap %d->%d backing %p->%p",
			origLen, len(tm.nodes), origCap, cap(tm.nodes), origBacking, &tm.nodes[0])
	}
	for i, n := range tm.nodes {
		got := topo{n.left, n.right, n.firstTri, n.triCount}
		if got != origTopo[i] {
			t.Fatalf("node[%d] topology mutated: got %+v, want %+v", i, got, origTopo[i])
		}
	}
	if !slices.Equal(tm.triOrder, origOrder) {
		t.Fatal("triOrder mutated during Refit")
	}

	// Verify every triangle fits inside its leaf bounds and every parent encloses its children.
	for i, n := range tm.nodes {
		nMin, nMax := n.bounds.Min(), n.bounds.Max()
		if n.triCount > 0 {
			for k := 0; k < n.triCount; k++ {
				tb := tm.Triangles[tm.triOrder[n.firstTri+k]].Bounds()
				tMin, tMax := tb.Min(), tb.Max()
				if tMin.X < nMin.X-1e-5 || tMin.Y < nMin.Y-1e-5 || tMin.Z < nMin.Z-1e-5 ||
					tMax.X > nMax.X+1e-5 || tMax.Y > nMax.Y+1e-5 || tMax.Z > nMax.Z+1e-5 {
					t.Fatalf("leaf[%d] bounds [%v,%v] do not contain tri bounds [%v,%v]", i, nMin, nMax, tMin, tMax)
				}
			}
		} else {
			for _, childIdx := range []int{n.left, n.right} {
				cb := tm.nodes[childIdx].bounds
				cMin, cMax := cb.Min(), cb.Max()
				if cMin.X < nMin.X-1e-5 || cMin.Y < nMin.Y-1e-5 || cMin.Z < nMin.Z-1e-5 ||
					cMax.X > nMax.X+1e-5 || cMax.Y > nMax.Y+1e-5 || cMax.Z > nMax.Z+1e-5 {
					t.Fatalf("node[%d] bounds [%v,%v] do not contain child[%d] [%v,%v]", i, nMin, nMax, childIdx, cMin, cMax)
				}
			}
		}
	}

	// Verify 0 heap allocations during Refit and UpdateVertices (even while attached to World).
	if allocs := testing.AllocsPerRun(50, func() {
		tm.Refit()
	}); allocs != 0 {
		t.Fatalf("TriMeshCollider.Refit allocated %.1f times/op, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		if err := tm.UpdateVertices(deformed); err != nil {
			t.Fatal(err)
		}
	}); allocs != 0 {
		t.Fatalf("TriMeshCollider.UpdateVertices allocated %.1f times/op, want 0", allocs)
	}

	// Verify RemoveTriMesh detaches world cleanly with no leaked references.
	if len(tm.worlds) != 1 || tm.worlds[0] != w {
		t.Fatalf("tm.worlds = %v, want [w]", tm.worlds)
	}
	if !w.RemoveTriMesh(tm.ID) {
		t.Fatal("RemoveTriMesh returned false")
	}
	if len(tm.worlds) != 0 {
		t.Fatalf("tm.worlds after RemoveTriMesh = %v, want empty", tm.worlds)
	}
}

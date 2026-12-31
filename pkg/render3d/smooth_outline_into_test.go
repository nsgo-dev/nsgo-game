package render3d

import (
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
)

func TestSmoothOutlineNormalsIntoParityAndReuse(t *testing.T) {
	box, err := mesh3d.BoxMesh(2, 2, 2, 1, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := SmoothOutlineNormals(box)
	if err != nil {
		t.Fatalf("SmoothOutlineNormals: %v", err)
	}

	got, err := SmoothOutlineNormalsInto(nil, box)
	if err != nil {
		t.Fatalf("SmoothOutlineNormalsInto(nil): %v", err)
	}
	if len(got) != len(ref.Normals) {
		t.Fatalf("len = %d, want %d", len(got), len(ref.Normals))
	}
	for i := range ref.Normals {
		if got[i] != ref.Normals[i] {
			t.Fatalf("vertex %d: got %v, want %v", i, got[i], ref.Normals[i])
		}
	}

	// Verify dst reuse and zero allocations on warm pool.
	dst := make([]math3d.Vec3, 0, len(box.Positions))
	reused, err := SmoothOutlineNormalsInto(dst, box)
	if err != nil {
		t.Fatalf("SmoothOutlineNormalsInto(dst): %v", err)
	}
	if &reused[0] != &dst[:1][0] {
		t.Fatalf("SmoothOutlineNormalsInto did not reuse dst backing array")
	}
	for i := range ref.Normals {
		if reused[i] != ref.Normals[i] {
			t.Fatalf("reused vertex %d: got %v, want %v", i, reused[i], ref.Normals[i])
		}
	}

	// Verify near-duplicate coordinates within quantization tolerance (1e-5) weld identically.
	nearMesh := Mesh{
		Positions: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0},
			{X: 1e-6, Y: -1e-6, Z: 1e-6}, {X: 0, Y: 1, Z: 0}, {X: 0, Y: 0, Z: 1},
		},
		Normals: []math3d.Vec3{
			{Z: 1}, {Z: 1}, {Z: 1},
			{X: -1}, {X: -1}, {X: -1},
		},
	}
	nearGot, err := SmoothOutlineNormalsInto(nil, nearMesh)
	if err != nil {
		t.Fatalf("SmoothOutlineNormalsInto(near): %v", err)
	}
	wantDir := math3d.Vec3{X: -1, Z: 1}.Norm()
	if !(nearGot[0].Sub(wantDir).Len() <= 1e-4) || !(nearGot[3].Sub(wantDir).Len() <= 1e-4) {
		t.Fatalf("near-duplicate vertices did not weld: [0]=%v [3]=%v want %v", nearGot[0], nearGot[3], wantDir)
	}

	// Empty mesh fails Mesh.Validate with ErrInvalidMesh, matching SmoothOutlineNormals.
	if _, err := SmoothOutlineNormalsInto(nil, Mesh{}); !errors.Is(err, ErrInvalidMesh) {
		t.Fatalf("empty mesh error = %v, want ErrInvalidMesh", err)
	}

	// Invalid coordinate range still returns ErrInvalidMesh.
	bad := Mesh{
		Positions: []math3d.Vec3{{X: float32(math.Pow10(13))}, {X: 1}, {Y: 1}},
	}
	if _, err := SmoothOutlineNormalsInto(nil, bad); !errors.Is(err, ErrInvalidMesh) {
		t.Fatalf("out-of-range error = %v, want ErrInvalidMesh", err)
	}
}

func BenchmarkSmoothOutlineNormalsInto_Alloc(b *testing.B) {
	m := makeBenchGridColoredMesh5244(64, 64).Mesh()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := SmoothOutlineNormalsInto(nil, m); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSmoothOutlineNormalsInto_Reuse(b *testing.B) {
	m := makeBenchGridColoredMesh5244(64, 64).Mesh()
	dst := make([]math3d.Vec3, len(m.Positions))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		var err error
		dst, err = SmoothOutlineNormalsInto(dst, m)
		if err != nil {
			b.Fatal(err)
		}
	}
}

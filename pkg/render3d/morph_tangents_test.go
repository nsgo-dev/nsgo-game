package render3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func nearVec4(a, b math3d.Vec4, eps float64) bool {
	return math.Abs(float64(a.X-b.X)) <= eps && math.Abs(float64(a.Y-b.Y)) <= eps && math.Abs(float64(a.Z-b.Z)) <= eps && a.W == b.W
}

// TestMorphTangents checks that tangent deltas move the tangent xyz, keep its W handedness, and are made orthogonal to the morphed normal, and that weights without tangent or normal deltas leave the base tangents as they are (#4079).
func TestMorphTangents(t *testing.T) {
	s, c := float32(math.Sin(math.Pi/6)), float32(math.Cos(math.Pi/6))
	base := []math3d.Vec4{{X: 1, W: 1}, {X: 1, W: -1}}
	up := []math3d.Vec3{{Z: 1}, {Z: 1}}
	// twist turns the tangent 30 degrees about the unchanged normal; bend tilts the surface 30 degrees about Y, so the normal and tangent turn together.
	twist := render3d.MorphTarget{Tangents: []math3d.Vec3{{X: c - 1, Y: s}, {X: c - 1, Y: s}}}
	bend := render3d.MorphTarget{
		Normals:  []math3d.Vec3{{X: s, Z: c - 1}, {X: s, Z: c - 1}},
		Tangents: []math3d.Vec3{{X: c - 1, Z: -s}, {X: c - 1, Z: -s}},
	}
	positionsOnly := render3d.MorphTarget{Positions: []math3d.Vec3{{X: 1}, {X: 1}}}
	bentNormal := []math3d.Vec3{{X: s, Z: c}, {X: s, Z: c}}

	cases := []struct {
		name    string
		normals []math3d.Vec3
		targets []render3d.MorphTarget
		weights []float32
		want    []math3d.Vec4
	}{
		{"fully weighted twist", up, []render3d.MorphTarget{twist}, []float32{1}, []math3d.Vec4{{X: c, Y: s, W: 1}, {X: c, Y: s, W: -1}}},
		{"fully weighted bend", bentNormal, []render3d.MorphTarget{bend}, []float32{1}, []math3d.Vec4{{X: c, Z: -s, W: 1}, {X: c, Z: -s, W: -1}}},
		{"zero weight", up, []render3d.MorphTarget{twist}, []float32{0}, base},
		{"no tangent or normal deltas", up, []render3d.MorphTarget{positionsOnly}, []float32{1}, base},
		{"weights past the targets", up, nil, []float32{1}, base},
		// The delta alone would tilt the tangent out of the surface; it is projected back onto the plane of the normal.
		{"orthogonal to the normal", up, []render3d.MorphTarget{{Tangents: []math3d.Vec3{{Z: 1}, {Z: 1}}}}, []float32{1}, base},
		// A delta that cancels the tangent falls back to the base direction.
		{"collapsed tangent", up, []render3d.MorphTarget{{Tangents: []math3d.Vec3{{X: -1}, {X: -1}}}}, []float32{1}, base},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := render3d.MorphTangents(nil, base, tc.normals, tc.targets, tc.weights)
			if len(got) != len(tc.want) {
				t.Fatalf("got %d tangents, want %d", len(got), len(tc.want))
			}
			for i := range got {
				if !nearVec4(got[i], tc.want[i], 1e-5) {
					t.Fatalf("tangent %d = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}

	dst := make([]math3d.Vec4, 0, 2)
	if allocs := testing.AllocsPerRun(10, func() {
		dst = render3d.MorphTangents(dst, base, up, []render3d.MorphTarget{twist}, []float32{0.5})
	}); allocs != 0 {
		t.Fatalf("MorphTangents into a sized dst allocates %v times", allocs)
	}
	if got := render3d.MorphTangents(dst, nil, up, []render3d.MorphTarget{twist}, []float32{1}); len(got) != 0 {
		t.Fatalf("MorphTangents without base tangents = %v, want empty", got)
	}
}

// TestGPUMorphMeshTangents checks that GPUMorphMesh.Tangents follows its weights through the blended normals, and returns nothing for a base mesh without tangents (#4079).
func TestGPUMorphMeshTangents(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	s, c := float32(math.Sin(math.Pi/6)), float32(math.Cos(math.Pi/6))
	base := quadMesh()
	base.Tangents = []math3d.Vec4{{X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: -1}, {X: 1, W: -1}}
	nd := math3d.Vec3{X: s, Z: c - 1}
	td := math3d.Vec3{X: c - 1, Z: -s}
	bend := render3d.MorphTarget{Normals: []math3d.Vec3{nd, nd, nd, nd}, Tangents: []math3d.Vec3{td, td, td, td}}
	gm, err := render3d.UploadMorphMesh(nil, dev, render3d.MorphMesh{Base: base, Targets: []render3d.MorphTarget{bend}}, render3d.MeshUpload{Label: "morph-tangents"})
	if err != nil {
		t.Fatalf("UploadMorphMesh: %v", err)
	}
	defer gm.Close()

	// The mesh keeps its own copy of the base tangents.
	base.Tangents[0].X = 99
	got := gm.Tangents(nil)
	for i, tan := range got {
		if want := (math3d.Vec4{X: 1, W: tan.W}); !nearVec4(tan, want, 0) {
			t.Fatalf("rest tangent %d = %+v, want %+v", i, tan, want)
		}
	}
	if err := gm.SetWeights([]float32{1}); err != nil {
		t.Fatal(err)
	}
	got = gm.Tangents(got)
	wantW := []float32{1, 1, -1, -1}
	for i, tan := range got {
		if want := (math3d.Vec4{X: c, Z: -s, W: wantW[i]}); !nearVec4(tan, want, 1e-5) {
			t.Fatalf("bent tangent %d = %+v, want %+v", i, tan, want)
		}
	}

	plain, err := render3d.UploadMorphMesh(nil, dev, render3d.MorphMesh{Base: quadMesh(), Targets: []render3d.MorphTarget{bend}}, render3d.MeshUpload{Label: "morph-no-tangents"})
	if err != nil {
		t.Fatalf("UploadMorphMesh: %v", err)
	}
	defer plain.Close()
	if got := plain.Tangents(nil); len(got) != 0 {
		t.Fatalf("Tangents without base tangents = %v, want empty", got)
	}
	var nilMesh *render3d.GPUMorphMesh
	if got := nilMesh.Tangents(nil); len(got) != 0 {
		t.Fatalf("nil mesh Tangents = %v, want empty", got)
	}
}

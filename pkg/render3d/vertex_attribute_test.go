package render3d_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// TestMeshValidateCustomAttributes checks that Mesh.Validate accepts well-formed custom attributes and refuses a name without a leading underscore, a component count outside 1 to 4, a length that does not match the vertex count, an unknown format, a non-finite value and a normalized value outside [0, 1] (#4030).
func TestMeshValidateCustomAttributes(t *testing.T) {
	tri := func(name string, a render3d.VertexAttribute) render3d.Mesh {
		return render3d.Mesh{Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}}, Custom: map[string]render3d.VertexAttribute{name: a}}
	}
	nan := float32(0)
	nan /= nan
	if err := tri("_MASK", render3d.VertexAttribute{Components: 1, Data: []float32{-3, 0, 7}}).Validate(); err != nil {
		t.Fatalf("valid float attribute: %v", err)
	}
	if err := tri("_TINT", render3d.VertexAttribute{Format: render3d.VertexAttributeUnorm8, Components: 2, Data: []float32{0, 1, 0.5, 0.25, 1, 0}}).Validate(); err != nil {
		t.Fatalf("valid unorm8 attribute: %v", err)
	}
	for _, tc := range []struct {
		name string
		mesh render3d.Mesh
		want string
	}{
		{"unprefixed", tri("MASK", render3d.VertexAttribute{Components: 1, Data: []float32{0, 0, 0}}), "underscore"},
		{"components", tri("_M", render3d.VertexAttribute{Components: 5, Data: make([]float32, 15)}), "components"},
		{"length", tri("_M", render3d.VertexAttribute{Components: 2, Data: make([]float32, 5)}), "values for 3 vertices"},
		{"format", tri("_M", render3d.VertexAttribute{Format: 9, Components: 1, Data: make([]float32, 3)}), "unknown format"},
		{"finite", tri("_M", render3d.VertexAttribute{Components: 1, Data: []float32{0, nan, 0}}), "not finite"},
		{"range", tri("_M", render3d.VertexAttribute{Format: render3d.VertexAttributeUnorm16, Components: 1, Data: []float32{0, 1.5, 0}}), "outside [0, 1]"},
	} {
		err := tc.mesh.Validate()
		if !errors.Is(err, render3d.ErrInvalidMesh) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: Validate() = %v, want ErrInvalidMesh mentioning %q", tc.name, err, tc.want)
		}
	}
}

// TestGenerateNormalsKeepsCustomAttributes checks that flat shading gives each triangle corner its source vertex's custom values and that smooth shading keeps apart vertices at one position that differ only in a custom attribute (#4030).
func TestGenerateNormalsKeepsCustomAttributes(t *testing.T) {
	quad := func() render3d.Mesh {
		return render3d.Mesh{
			Positions: []math3d.Vec3{{}, {X: 1}, {X: 1, Z: -1}, {Z: -1}, {}, {X: 1, Z: -1}},
			Indices:   []uint32{0, 1, 2, 3, 4, 5},
			Custom:    map[string]render3d.VertexAttribute{"_MASK": {Components: 1, Data: []float32{0, 1, 2, 3, 4, 5}}},
		}
	}

	flat := quad()
	flat.Indices = []uint32{2, 1, 0}
	if err := flat.GenerateNormals(false, 0); err != nil {
		t.Fatal(err)
	}
	if got := flat.Custom["_MASK"].Data; !slices.Equal(got, []float32{2, 1, 0}) {
		t.Fatalf("flat _MASK = %v, want [2 1 0]", got)
	}

	smooth := quad()
	if err := smooth.GenerateNormals(true, 0); err != nil {
		t.Fatal(err)
	}
	if len(smooth.Positions) != 6 {
		t.Fatalf("smooth welded to %d vertices, want 6 kept apart by _MASK", len(smooth.Positions))
	}
	mask := smooth.Custom["_MASK"]
	for i, v := range smooth.Indices {
		if mask.Data[v] != float32(i) {
			t.Fatalf("corner %d reads _MASK %v, want %d", i, mask.Data[v], i)
		}
	}

	same := quad()
	same.Custom["_MASK"] = render3d.VertexAttribute{Components: 1, Data: []float32{0, 1, 2, 3, 0, 2}}
	if err := same.GenerateNormals(true, 0); err != nil {
		t.Fatal(err)
	}
	if len(same.Positions) != 4 || len(same.Custom["_MASK"].Data) != 4 {
		t.Fatalf("smooth kept %d vertices and %d _MASK values, want shared corners welded to 4", len(same.Positions), len(same.Custom["_MASK"].Data))
	}
}

// TestSplitMeshSpatialXZKeepsCustomAttributes checks that each chunk carries its own vertices' custom values (#4030).
func TestSplitMeshSpatialXZKeepsCustomAttributes(t *testing.T) {
	m := render3d.Mesh{
		Positions: []math3d.Vec3{{}, {X: 1}, {Z: -1}, {X: 10}, {X: 11}, {X: 10, Z: -1}},
		Custom:    map[string]render3d.VertexAttribute{"_W": {Components: 2, Data: []float32{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}}},
	}
	chunks := render3d.SplitMeshSpatialXZ(m, math3d.Vec3{Z: -1}, math3d.Vec3{X: 11}, 2, 1)
	if len(chunks) != 2 {
		t.Fatalf("got %d chunks, want 2", len(chunks))
	}
	var got []float32
	for _, c := range chunks {
		if err := c.Mesh.Validate(); err != nil {
			t.Fatal(err)
		}
		got = append(got, c.Mesh.Custom["_W"].Data...)
	}
	if !slices.Equal(got, m.Custom["_W"].Data) {
		t.Fatalf("chunks hold _W %v, want %v", got, m.Custom["_W"].Data)
	}
}

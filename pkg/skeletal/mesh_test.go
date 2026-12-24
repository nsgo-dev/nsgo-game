package skeletal

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func TestDeformMesh(t *testing.T) {
	m := MeshAttachment{Vertices: []float32{0, 0, 1, 0}, UVs: []float32{0, 0, 1, 0}, Triangles: []uint16{0, 1, 1}, Weights: [][]MeshWeight{{{Bone: "root", Weight: 1}}, {{Bone: "root", Weight: 1}}}}
	if err := m.Validate(map[string]bool{"root": true}); err != nil {
		t.Fatal(err)
	}
	v := DeformMesh(m, map[string]BoneTransform{"root": {X: 2, ScaleX: 1, ScaleY: 1}}, nil)
	if v[0] != 2 {
		t.Fatal(v)
	}
}

func TestDeformMeshCheckedRotatesAndBlends(t *testing.T) {
	m := MeshAttachment{
		Vertices: []float32{1, 0},
		UVs:      []float32{0, 0},
		Weights:  [][]MeshWeight{{{Bone: "a", Weight: .25}, {Bone: "b", Weight: .75}}},
	}
	v, err := DeformMeshChecked(m, map[string]BoneTransform{
		"a": {ScaleX: 1, ScaleY: 1},
		"b": {Rotation: math.Pi / 2, ScaleX: 1, ScaleY: 1},
	}, []float32{1, 2})
	if err != nil {
		t.Fatal(err)
	}
	if !(math.Abs(float64(v[0]+1)) <= 1e-5) || !(math.Abs(float64(v[1]-2)) <= 1e-5) {
		t.Fatalf("blended rotation = %v", v)
	}
}

func TestDeformMeshCheckedRejectsInvalidInputs(t *testing.T) {
	m := MeshAttachment{Vertices: []float32{0, 0}, UVs: []float32{0, 0}, Weights: [][]MeshWeight{{{Bone: "root", Weight: 1}}}}
	for name, offsets := range map[string][]float32{
		"odd":      {1},
		"oversize": {0, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := DeformMeshChecked(m, map[string]BoneTransform{"root": {ScaleX: 1, ScaleY: 1}}, offsets); err == nil {
				t.Fatal("accepted invalid offsets")
			}
		})
	}
	if got := DeformMesh(m, nil, nil); got != nil {
		t.Fatalf("missing bone returned %v", got)
	}
}

func TestMeshAttachmentValidateRejectsNonFiniteVertices(t *testing.T) {
	nan := float32(math.NaN())
	for name, m := range map[string]MeshAttachment{
		"vertex": {Vertices: []float32{nan, 0}, UVs: []float32{0, 0}, Weights: [][]MeshWeight{{{Bone: "root", Weight: 1}}}},
		"uv":     {Vertices: []float32{0, 0}, UVs: []float32{0, float32(math.Inf(1))}, Weights: [][]MeshWeight{{{Bone: "root", Weight: 1}}}},
	} {
		if err := m.Validate(map[string]bool{"root": true}); err == nil {
			t.Errorf("%s: accepted a non-finite value", name)
		}
	}
}

func TestMeshUVsOfARotatedFrameSampleTheSamePicturePixels(t *testing.T) {
	// A 6 by 4 picture trimmed at 1, 1 of its 8 by 6 box, stored upright at 2, 3 and turned a quarter turn clockwise at 5, 2.
	upright := sprite.Frame{X: 2, Y: 3, W: 6, H: 4, OffsetX: 1, OffsetY: 1, Width: 8, Height: 6}
	rotated := upright
	rotated.X, rotated.Y, rotated.Rotated = 5, 2, true
	mesh := &MeshAttachment{UVs: []float32{0.25, 0.5, 0.75, 1.0 / 6, 1, 1}}
	s := &Skeleton{slotUVs: make([]slotUVCache, 1)}
	want := append([]core.Point(nil), s.remappedMeshUVs(0, mesh, upright)...)
	got := s.remappedMeshUVs(0, mesh, rotated)
	for i, w := range want {
		// Upright x, y of the picture is at 2+x', 3+y'; rotated, at 5+4-y', 2+x'.
		lx, ly := w.X-2, w.Y-3
		if g := got[i]; g.X != 5+4-ly || g.Y != 2+lx {
			t.Fatalf("UV %d of the rotated frame is %v, want the upright UV %v turned into the rotated part", i, g, w)
		}
	}
}

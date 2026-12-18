package scenemodel

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestScatterFurStrandsHandlesDegenerateAndMalformedMeshes(t *testing.T) {
	root := scene3d.NewNode("root")
	validDoc := &sceneformat.FurDoc{Count: 16, Seed: 7, Length: 0.1, Segments: 2}

	// All-degenerate (collinear / zero-area) mesh yields empty StrandSet without panicking.
	degen := []*Drawable{{
		Node: root,
		Parts: []Part{{
			Mesh: render3d.Mesh{
				Positions: []math3d.Vec3{{}, {X: 1}, {X: 2}},
			},
		}},
	}}
	if s, b := scatterFurStrands(degen, root, validDoc); s.Count() != 0 || !b.Empty() {
		t.Fatalf("degenerate mesh gave count=%d bounds=%v, want empty", s.Count(), b)
	}

	// Non-finite positions, out-of-range indices, and unindexed remainder are skipped cleanly; valid triangles still produce finite strands.
	mixed := []*Drawable{{
		Node: root,
		Parts: []Part{
			{
				Mesh: render3d.Mesh{
					Positions: []math3d.Vec3{
						{X: float32(math.NaN())}, {X: 1}, {Y: 1},
						{}, {X: 1}, {Z: 1},
						{X: 99}, // trailing unindexed vertex
					},
					Normals: []math3d.Vec3{
						{Y: 1}, {Y: 1}, {Y: 1},
						{Y: float32(math.NaN())}, {Y: 1}, {Y: 1},
						{Y: 1},
					},
				},
			},
			{
				Mesh: render3d.Mesh{
					Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}},
					Indices:   []uint32{0, 1, 99}, // out-of-range index
				},
			},
		},
	}}
	s, b := scatterFurStrands(mixed, root, validDoc)
	if s.Count() != 16 || b.Empty() {
		t.Fatalf("mixed mesh gave count=%d empty=%v, want 16 non-empty", s.Count(), b.Empty())
	}
	for i, p := range s.Points {
		if !p.IsFinite() {
			t.Fatalf("point %d non-finite: %v", i, p)
		}
	}
	for i, n := range s.Normals {
		if !n.IsFinite() || math.Abs(float64(n.Len()-1)) > 1e-4 {
			t.Fatalf("normal %d invalid: %v", i, n)
		}
	}

	// Unvalidated / non-finite / out-of-cap FurDoc returns empty safely.
	for _, bad := range []*sceneformat.FurDoc{
		nil,
		{Count: 0, Length: 0.1},
		{Count: sceneformat.MaxFurCount + 1, Length: 0.1},
		{Count: 4, Length: float32(math.NaN())},
		{Count: 4, Length: float32(math.Inf(1))},
		{Count: 4, Length: 0.1, Droop: float32(math.Inf(-1))},
		{Count: 4, Length: 0.1, NormalJitter: float32(math.NaN())},
		{Count: 4, Length: 0.1, Segments: sceneformat.MaxFurSegments + 1},
	} {
		if s, _ := scatterFurStrands(mixed, root, bad); s.Count() != 0 {
			t.Fatalf("scatterFurStrands accepted invalid doc %+v", bad)
		}
	}
}

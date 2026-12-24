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
	if s, b, err := scatterFurStrands(degen, root, validDoc, nil); err != nil || s.Count() != 0 || !b.Empty() {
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
	s, b, err := scatterFurStrands(mixed, root, validDoc, nil)
	if err != nil || s.Count() != 16 || b.Empty() {
		t.Fatalf("mixed mesh gave count=%d empty=%v, want 16 non-empty", s.Count(), b.Empty())
	}
	for i, p := range s.Points {
		if !p.IsFinite() {
			t.Fatalf("point %d non-finite: %v", i, p)
		}
	}
	for i, n := range s.Normals {
		if !n.IsFinite() || !(math.Abs(float64(n.Len()-1)) <= 1e-4) {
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
		if s, _, err := scatterFurStrands(mixed, root, bad, nil); err != nil || s.Count() != 0 {
			t.Fatalf("scatterFurStrands accepted invalid doc %+v", bad)
		}
	}
}

func TestScatterFurStrandsReadsVertexColorMasks(t *testing.T) {
	root := scene3d.NewNode("root")
	up := math3d.Vec3{Y: 1}
	// Three triangles over a unit square: the one at X < 0.5 has density 0 in vertex red, the two at X >= 0.5 density 1 and length 0.25 in vertex alpha.
	mesh := render3d.Mesh{
		Positions:    []math3d.Vec3{{}, {Z: 1}, {X: 0.5, Z: 1}, {X: 0.5}, {X: 0.5, Z: 1}, {X: 1, Z: 1}, {X: 0.5}, {X: 1, Z: 1}, {X: 1}},
		Normals:      []math3d.Vec3{up, up, up, up, up, up, up, up, up},
		LinearColors: make([]math3d.Vec4, 9),
	}
	for i := range 3 {
		mesh.LinearColors[i] = math3d.Vec4{W: 1}
	}
	for i := 3; i < 9; i++ {
		mesh.LinearColors[i] = math3d.Vec4{X: 1, W: 0.25}
	}
	drawables := []*Drawable{{Node: root, Parts: []Part{{Mesh: mesh}}}}
	doc := &sceneformat.FurDoc{
		Count: 600, Seed: 3, Length: 0.2, Segments: 1,
		DensityMap: sceneformat.FurMaskDoc{Channel: "vertex.r"},
		LengthMap:  sceneformat.FurMaskDoc{Channel: "vertex.a"},
	}
	groom := &furGroom{
		density: furMask{set: true, vertex: true, channel: 0},
		length:  furMask{set: true, vertex: true, channel: 3},
	}
	s, _, err := scatterFurStrands(drawables, root, doc, groom)
	if err != nil {
		t.Fatalf("scatterFurStrands: %v", err)
	}
	if s.Count() == 0 {
		t.Fatal("no strands grew on the dense half")
	}
	for i := range s.Count() {
		r, tip := s.Points[i*2], s.Points[i*2+1]
		if !(r.X >= 0.4999) {
			t.Fatalf("strand %d grows at %v where vertex red is 0", i, r)
		}
		if l := tip.Sub(r).Len(); !(math.Abs(float64(l-0.05)) <= 1e-5) {
			t.Fatalf("strand %d at %v has length %v, want 0.2 x 0.25", i, r, l)
		}
	}

	// A vertex mask on a mesh without vertex colors, and an image mask or tangent comb on one without UVs, are errors naming the field.
	bare := []*Drawable{{Node: root, Parts: []Part{{Mesh: render3d.Mesh{Positions: mesh.Positions, Normals: mesh.Normals}}}}}
	if _, _, err := scatterFurStrands(bare, root, doc, groom); err == nil {
		t.Fatal("vertex mask on a mesh without vertex colors gave no error")
	}
	imageDoc := &sceneformat.FurDoc{Count: 10, Length: 0.1, LengthMap: sceneformat.FurMaskDoc{Image: "m.png"}}
	imageGroom := &furGroom{length: furMask{set: true, w: 1, h: 1, values: []uint16{65535}}}
	if _, _, err := scatterFurStrands(bare, root, imageDoc, imageGroom); err == nil {
		t.Fatal("image mask on a mesh without UVs gave no error")
	}
	tangentDoc := &sceneformat.FurDoc{Count: 10, Length: 0.1, Comb: sceneformat.FurComb{1, 0, 0}, CombSpace: sceneformat.FurCombSpaceTangent}
	if _, _, err := scatterFurStrands(bare, root, tangentDoc, nil); err == nil {
		t.Fatal("tangent comb on a mesh without UVs gave no error")
	}
}

func TestFurSceneDownUndoesRotationAndScale(t *testing.T) {
	parent := scene3d.NewNode("parent")
	parent.Local.Rot = math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, math.Pi/2)
	child := scene3d.NewNode("child")
	child.Local.Scale = math3d.Vec3{X: 2, Y: 1, Z: 1}
	if err := parent.AddChild(child); err != nil {
		t.Fatal(err)
	}
	down, ok := furSceneDown(child)
	if !ok {
		t.Fatal("furSceneDown failed")
	}
	if world := child.WorldMatrix().TransformDir(down).Norm(); !(world.Sub(math3d.Vec3{Y: -1}).Len() <= 1e-5) {
		t.Fatalf("local down %v maps to %v in the scene, want (0, -1, 0)", down, world)
	}
	child.Local.Scale.Y = 0
	if _, ok := furSceneDown(child); ok {
		t.Fatal("furSceneDown accepted a zero scale")
	}
}

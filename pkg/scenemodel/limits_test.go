package scenemodel_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func TestBuildClampsObjectTransformLimits(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Limits",
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:     "crate",
					X:      5,
					Y:      -3,
					PosZ:   10,
					RotY:   3,
					ScaleX: sceneformat.Float32(0.1),
					Mesh:   sceneformat.MeshBox,
					Limits: map[string]sceneformat.TransformLimit{
						"x":      {Min: sceneformat.Float32(-2), Max: sceneformat.Float32(2)},
						"y":      {Min: sceneformat.Float32(0.5)},
						"posZ":   {Max: sceneformat.Float32(4)},
						"rotY":   {Max: sceneformat.Float32(0.8)},
						"scaleX": {Min: sceneformat.Float32(0.5)},
					},
				},
			},
		}},
	}

	scene := scene3d.NewScene()
	built, err := scenemodel.Build(doc, scene.Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	n := built.Objects["crate"]
	if n == nil {
		t.Fatal("missing crate node")
	}
	if !math3d.ApproxEqual(n.Local.Pos.X, 2, 1e-5) || !math3d.ApproxEqual(n.Local.Pos.Y, 0.5, 1e-5) || !math3d.ApproxEqual(n.Local.Pos.Z, 4, 1e-5) {
		t.Fatalf("crate Pos = %v, want (2, 0.5, 4)", n.Local.Pos)
	}
	wantRot := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.8)
	if !(math.Abs(float64(n.Local.Rot.Dot(wantRot))) >= 0.9999) {
		t.Fatalf("crate Rot = %v, want %v", n.Local.Rot, wantRot)
	}
	if !math3d.ApproxEqual(n.Local.Scale.X, 0.5, 1e-5) || !math3d.ApproxEqual(n.Local.Scale.Y, 1, 1e-5) || !math3d.ApproxEqual(n.Local.Scale.Z, 1, 1e-5) {
		t.Fatalf("crate Scale = %v, want (0.5, 1, 1)", n.Local.Scale)
	}
	// Build must not mutate the caller's SceneDoc.
	if doc.Layers[0].Objects[0].X != 5 || doc.Layers[0].Objects[0].RotY != 3 {
		t.Fatalf("Build mutated doc: X=%v RotY=%v", doc.Layers[0].Objects[0].X, doc.Layers[0].Objects[0].RotY)
	}

	// BuildObject also clamps authored transforms.
	objRoot := scene3d.NewNode("obj")
	objBuilt, err := scenemodel.BuildObject(&doc.Layers[0].Objects[0], objRoot, nil)
	if err != nil {
		t.Fatalf("BuildObject: %v", err)
	}
	if got := objBuilt.Objects["crate"].Local.Pos; !math3d.ApproxEqual(got.X, 2, 1e-5) || !math3d.ApproxEqual(got.Y, 0.5, 1e-5) || !math3d.ApproxEqual(got.Z, 4, 1e-5) {
		t.Fatalf("BuildObject Pos = %v, want (2, 0.5, 4)", got)
	}
}

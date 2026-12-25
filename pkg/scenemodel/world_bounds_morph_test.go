package scenemodel_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestWorldBoundsHoldsMorphedVertices moves the upper half of a sphere by a morph target and requires WorldBounds to be the box of the vertices PosedMesh returns, for a plain, an instanced and a skinned drawable, and for an unskinned part of a skinned one.
func TestWorldBoundsHoldsMorphedVertices(t *testing.T) {
	joint := func(d *scenemodel.Drawable) {
		d.Skin = &scenemodel.Skin{Joints: []*scene3d.Node{d.Node}, InverseBind: []math3d.Mat4{math3d.Mat4Identity()}}
	}
	for _, tc := range []struct {
		name  string
		setup func(*scenemodel.Drawable)
	}{
		{"plain", func(*scenemodel.Drawable) {}},
		{"instanced", func(d *scenemodel.Drawable) {
			d.Instances = &scenemodel.Instances{Transforms: []math3d.Transform{
				{Pos: math3d.Vec3{Z: -5}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
				{Pos: math3d.Vec3{Y: 4}, Rot: math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/2), Scale: math3d.Vec3{X: 2, Y: 2, Z: 2}},
			}}
		}},
		{"skinned", func(d *scenemodel.Drawable) {
			joint(d)
			n := len(d.Parts[0].Mesh.Positions)
			d.Parts[0].Skin = &scenemodel.PartSkin{Joints: make([][4]uint16, n), Weights: make([]math3d.Vec4, n)}
			for i := range n {
				d.Parts[0].Skin.Weights[i] = math3d.Vec4{X: 1}
			}
		}},
		{"unskinned part of a skinned drawable", joint},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{
				{ID: "ball", X: 1, Y: 2, RotZ: 0.3, Mesh: sceneformat.MeshSphere},
			}}}}
			built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
			if err != nil {
				t.Fatal(err)
			}
			d := built.Drawables[0]
			tc.setup(d)
			check := func(when string) math3d.AABB {
				t.Helper()
				mesh, world := d.PosedMesh(0)
				places := []math3d.Mat4{world}
				if d.Instances != nil {
					places = places[:0]
					for i := range d.Instances.Transforms {
						places = append(places, world.Mul(d.Instances.Matrix(i)))
					}
				}
				got, ok := built.WorldBounds()
				if !ok {
					t.Fatalf("%s: WorldBounds is empty", when)
				}
				for _, m := range places {
					for _, v := range mesh.Positions {
						p := m.TransformPoint(v)
						if grown := got.ExpandPoint(p); !(grown.Min.Dist(got.Min) <= 1e-4) || !(grown.Max.Dist(got.Max) <= 1e-4) {
							t.Fatalf("%s: WorldBounds %v leaves out the drawn vertex %v", when, got, p)
						}
					}
				}
				return got
			}
			rest := check("rest")
			move := make([]math3d.Vec3, len(d.Parts[0].Mesh.Positions))
			for i, p := range d.Parts[0].Mesh.Positions {
				if p.Y > 0 {
					move[i].X = 2
				}
			}
			if err := d.SetMorphTargets(0, []scenemodel.MorphTarget{{Name: "lean", Positions: move}}); err != nil {
				t.Fatal(err)
			}
			if got := check("zero weight"); got != rest {
				t.Errorf("bounds at weight 0 = %v, want the rest bounds %v", got, rest)
			}
			if err := d.SetMorphWeights([]float32{1}); err != nil {
				t.Fatal(err)
			}
			if got := check("full weight"); !(got.Max.Sub(got.Min).Len() >= rest.Max.Sub(rest.Min).Len()+0.5) {
				t.Errorf("bounds at weight 1 = %v, hardly larger than at rest %v", got, rest)
			}
			if err := d.SetMorphWeights(nil); err != nil {
				t.Fatal(err)
			}
			if got := check("weight reset"); got != rest {
				t.Errorf("bounds after the reset = %v, want %v", got, rest)
			}
		})
	}
}

// TestWorldBoundsHoldsInstancedBuiltShape moves every vertex of an instanced drawable away by a morph target and requires WorldBounds to hold both the shape its Mesh has, which Renderer draws at every instance whatever the weights, and the morphed one PosedMesh returns.
func TestWorldBoundsHoldsInstancedBuiltShape(t *testing.T) {
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{
		{ID: "ball", Mesh: sceneformat.MeshSphere},
	}}}}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	d := built.Drawables[0]
	d.Instances = &scenemodel.Instances{Transforms: []math3d.Transform{
		{Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
		{Pos: math3d.Vec3{Z: -5}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
	}}
	rest, ok := built.WorldBounds()
	if !ok {
		t.Fatal("WorldBounds is empty at rest")
	}
	move := make([]math3d.Vec3, len(d.Parts[0].Mesh.Positions))
	for i := range move {
		move[i].X = 10
	}
	if err := d.SetMorphTargets(0, []scenemodel.MorphTarget{{Name: "away", Positions: move}}); err != nil {
		t.Fatal(err)
	}
	for _, w := range []float32{1, -1, 2} {
		if err := d.SetMorphWeights([]float32{w}); err != nil {
			t.Fatal(err)
		}
		by := math3d.Vec3{X: 10 * w}
		want := rest.Union(math3d.AABB{Min: rest.Min.Add(by), Max: rest.Max.Add(by)})
		got, ok := built.WorldBounds()
		if !ok || got.Min.Dist(want.Min) > 1e-4 || got.Max.Dist(want.Max) > 1e-4 {
			t.Errorf("weight %v: WorldBounds = %v, %v, want %v", w, got, ok, want)
		}
	}
}

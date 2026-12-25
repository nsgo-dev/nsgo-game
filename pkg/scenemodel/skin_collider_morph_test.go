package scenemodel_test

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// buildMorphLeg builds a capsule at the origin, envelope-skinned to one joint there, whose target slides it by 20 along X, with a mesh collider.
func buildMorphLeg(t *testing.T) (*scene3d.Scene, *scenemodel.Built, *scenemodel.Drawable) {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: main
    objects:
      - id: hip
      - id: leg
        mesh: capsule
        skin:
          joints: [hip]
`))
	if err != nil {
		t.Fatal(err)
	}
	sc := scene3d.NewScene()
	built, err := scenemodel.BuildWith(doc, sc.Root(), nil, scenemodel.BuildOptions{PickColliders: true})
	if err != nil {
		t.Fatal(err)
	}
	d := built.Drawables[0]
	if _, ok := d.Node.Collider.(*scene3d.MeshCollider); !ok || d.Skin == nil || !d.Skin.WorldSpace {
		t.Fatalf("the leg has collider %T and skin %v, want a mesh collider and an envelope skin", d.Node.Collider, d.Skin)
	}
	if err := d.SetMorphTargets(0, slideTarget(len(d.Parts[0].Mesh.Positions), 20)); err != nil {
		t.Fatal(err)
	}
	return sc, built, d
}

// checkPicked requires a ray along -Z to hit a triangle of d's node at at and nothing at the other places the tests move shapes to, and the node's bounds to hold every vertex PosedMesh returns.
func checkPicked(t *testing.T, when string, sc *scene3d.Scene, d *scenemodel.Drawable, at math3d.Vec3) {
	t.Helper()
	sc.UpdateTransforms()
	places := []math3d.Vec3{{}, {X: 20}, {X: -20}, {X: 40}, {Y: 20}, {X: 20, Y: 3}}
	if !slices.Contains(places, at) {
		places = append(places, at)
	}
	for _, p := range places {
		ray := math3d.Ray{Origin: math3d.Vec3{X: p.X + 0.05, Y: p.Y + 0.05, Z: 5}, Dir: math3d.Vec3{Z: -1}}
		hit, ok := sc.RaycastFirst(ray, scene3d.LayerAll)
		if want := p == at; ok != want {
			t.Errorf("%s: a ray at %v hits: %v, want %v", when, p, ok, want)
		} else if ok && (hit.Node != d.Node || hit.TriangleIndex < 0) {
			t.Errorf("%s: a ray at %v hits triangle %d, want a triangle of the drawable", when, p, hit.TriangleIndex)
		}
	}
	box := d.Node.WorldBounds()
	for pi := range d.Parts {
		m, world := d.PosedMesh(pi)
		for _, v := range m.Positions {
			w := world.TransformPoint(v)
			in := math3d.Vec3{X: min(max(w.X, box.Min.X), box.Max.X), Y: min(max(w.Y, box.Min.Y), box.Max.Y), Z: min(max(w.Z, box.Min.Z), box.Max.Z)}
			if !(w.Dist(in) <= 1e-4) {
				t.Errorf("%s: node bounds %v leave out the vertex of part %d drawn at %v", when, box, pi, w)
				break
			}
		}
	}
}

// TestEnvelopeSkinColliderFollowsMorph moves an envelope-skinned capsule by a morph target and by its joint, and requires its mesh collider and node bounds to be where both put it: with the joint at rest, moved, and turned, which carries the morphed offset with it (#5168).
func TestEnvelopeSkinColliderFollowsMorph(t *testing.T) {
	sc, built, d := buildMorphLeg(t)
	turned := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, math.Pi/2)
	joint := d.Skin.Joints[0]
	rest := joint.Local
	for _, step := range []struct {
		name   string
		weight float32
		x      float32
		rot    math3d.Quat
		at     math3d.Vec3
	}{
		{"at rest", 0, 0, rest.Rot, math3d.Vec3{}},
		{"morphed", 1, 0, rest.Rot, math3d.Vec3{X: 20}},
		{"morphed and moved", 1, 20, rest.Rot, math3d.Vec3{X: 40}},
		{"morphed the other way", -1, 0, rest.Rot, math3d.Vec3{X: -20}},
		{"morphed and turned", 1, 0, turned, math3d.Vec3{Y: 20}},
		{"moved", 0, 20, rest.Rot, math3d.Vec3{X: 20}},
		{"at rest again", 0, 0, rest.Rot, math3d.Vec3{}},
	} {
		if err := d.SetMorphWeights([]float32{step.weight}); err != nil {
			t.Fatal(err)
		}
		local := rest
		local.Pos.X += step.x
		local.Rot = step.rot
		joint.SetLocal(local)
		built.UpdateSkinBounds()
		checkPicked(t, step.name, sc, d, step.at)
	}
}

// TestEnvelopeSkinColliderMorphFollowsEdits checks that the collider follows weights AppendDrawItems has measured first, a mesh edited while its weight is not zero once GeometryChanged is called, and targets that are replaced or removed (#5168).
func TestEnvelopeSkinColliderMorphFollowsEdits(t *testing.T) {
	sc, built, d := buildMorphLeg(t)
	p := &d.Parts[0]
	n := len(p.Mesh.Positions)
	check := func(when string, at math3d.Vec3) {
		t.Helper()
		built.AppendDrawItems(nil)
		built.UpdateSkinBounds()
		checkPicked(t, when, sc, d, at)
	}
	morph := func(w float32) {
		t.Helper()
		if err := d.SetMorphWeights([]float32{w}); err != nil {
			t.Fatal(err)
		}
	}
	morph(1)
	check("morphed", math3d.Vec3{X: 20})
	morph(2)
	check("morphed twice as far", math3d.Vec3{X: 40})
	morph(1)
	p.Mesh.Positions = slices.Clone(p.Mesh.Positions)
	for i := range p.Mesh.Positions {
		p.Mesh.Positions[i].Y += 3
	}
	built.GeometryChanged(d)
	check("after the mesh edit", math3d.Vec3{X: 20, Y: 3})
	if err := d.SetMorphTargets(0, slideTarget(n, -30)); err != nil {
		t.Fatal(err)
	}
	morph(1)
	check("after new targets", math3d.Vec3{X: -30, Y: 3})
	if err := d.SetMorphTargets(0, nil); err != nil {
		t.Fatal(err)
	}
	check("after the targets are removed", math3d.Vec3{Y: 3})
}

// TestGLTFSkinColliderFollowsMorph slides a drawable with a glTF skin by a morph target and requires its mesh collider and node bounds to follow, for a part the joints move and one without joint influences (#5168).
func TestGLTFSkinColliderFollowsMorph(t *testing.T) {
	for _, skinned := range []bool{true, false} {
		name := "skinned part"
		if !skinned {
			name = "part without a PartSkin"
		}
		t.Run(name, func(t *testing.T) {
			sc := scene3d.NewScene()
			doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{
				{ID: "ball", Mesh: sceneformat.MeshSphere},
			}}}}
			built, err := scenemodel.Build(doc, sc.Root(), nil)
			if err != nil {
				t.Fatal(err)
			}
			d := built.Drawables[0]
			n := len(d.Parts[0].Mesh.Positions)
			d.Skin = &scenemodel.Skin{Joints: []*scene3d.Node{d.Node}, InverseBind: []math3d.Mat4{math3d.Mat4Identity()}}
			if skinned {
				d.Parts[0].Skin = &scenemodel.PartSkin{Joints: make([][4]uint16, n), Weights: slices.Repeat([]math3d.Vec4{{X: 1}}, n)}
			}
			if err := d.SetMorphTargets(0, slideTarget(n, 20)); err != nil {
				t.Fatal(err)
			}
			built.AttachMeshColliders()
			checkPicked(t, "at rest", sc, d, math3d.Vec3{})
			for _, w := range []float32{1, -1, 0} {
				if err := d.SetMorphWeights([]float32{w}); err != nil {
					t.Fatal(err)
				}
				built.UpdateSkinBounds()
				checkPicked(t, "morphed", sc, d, math3d.Vec3{X: 20 * w})
			}
		})
	}
}

// TestEnvelopeSkinColliderAllocatesNothing checks that refreshing the collider of an envelope skin whose pose and weights did not change allocates nothing, with and without a morph target at work (#5168).
func TestEnvelopeSkinColliderAllocatesNothing(t *testing.T) {
	for _, weight := range []float32{0, 1} {
		_, built, d := buildMorphLeg(t)
		if err := d.SetMorphWeights([]float32{weight}); err != nil {
			t.Fatal(err)
		}
		built.UpdateSkinBounds()
		if n := testing.AllocsPerRun(20, built.UpdateSkinBounds); n != 0 {
			t.Errorf("weight %v: %v allocations a call, want none", weight, n)
		}
	}
}

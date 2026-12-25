package scenemodel_test

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// slideTarget returns one target that moves each of n vertices by dx along X.
func slideTarget(n int, dx float32) []scenemodel.MorphTarget {
	move := make([]math3d.Vec3, n)
	for i := range move {
		move[i].X = dx
	}
	return []scenemodel.MorphTarget{{Name: "slide", Positions: move}}
}

// buildMorphBall builds a scene of one sphere at the origin.
func buildMorphBall(t *testing.T) (*scenemodel.Built, *scenemodel.Drawable) {
	t.Helper()
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{
		{ID: "ball", Mesh: sceneformat.MeshSphere},
	}}}}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return built, built.Drawables[0]
}

// queuedFrom returns how many items of built a render3d.Queue keeps for a camera 10 units in front of (x, 0, 0), which sees about 4 units to either side.
func queuedFrom(built *scenemodel.Built, x float32) int {
	eye := math3d.Vec3{X: x, Z: 10}
	cam := scene3d.NewPerspectiveCamera(eye, math3d.DegToRad(45), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{X: x}, math3d.Vec3Up())
	var q render3d.Queue
	plan := q.Build(cam.ViewProj(), eye, built.AppendDrawItems(nil))
	return len(plan.Opaque) + len(plan.Transparent)
}

// sameBox reports whether a and b agree within rounding; a NaN corner agrees with nothing.
func sameBox(a, b math3d.AABB) bool {
	return a.Min.Dist(b.Min) <= 1e-4 && a.Max.Dist(b.Max) <= 1e-4
}

// TestAppendDrawItemsCullsMorphedShape slides a sphere fully out of its rest bounds by a morph target and requires a render3d.Queue to keep its item where the morphed shape is and cull it where only the rest shape was, for a part of a rigid drawable and an unskinned and a skinned part of a skinned one (#5151).
func TestAppendDrawItemsCullsMorphedShape(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*scenemodel.Drawable)
	}{
		{"rigid drawable", func(*scenemodel.Drawable) {}},
		{"unskinned part of a skinned drawable", func(d *scenemodel.Drawable) {
			d.Skin = &scenemodel.Skin{Joints: []*scene3d.Node{d.Node}, InverseBind: []math3d.Mat4{math3d.Mat4Identity()}}
		}},
		{"skinned part", func(d *scenemodel.Drawable) {
			d.Skin = &scenemodel.Skin{Joints: []*scene3d.Node{d.Node}, InverseBind: []math3d.Mat4{math3d.Mat4Identity()}}
			n := len(d.Parts[0].Mesh.Positions)
			d.Parts[0].Skin = &scenemodel.PartSkin{Joints: make([][4]uint16, n), Weights: slices.Repeat([]math3d.Vec4{{X: 1}}, n)}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built, d := buildMorphBall(t)
			tc.setup(d)
			if err := d.SetMorphTargets(0, slideTarget(len(d.Parts[0].Mesh.Positions), 20)); err != nil {
				t.Fatal(err)
			}
			for _, step := range []struct{ weight, at float32 }{{0, 0}, {1, 20}, {-1, -20}, {2, 40}, {0, 0}} {
				if err := d.SetMorphWeights([]float32{step.weight}); err != nil {
					t.Fatal(err)
				}
				for _, x := range []float32{-20, 0, 20, 40} {
					want := 0
					if x == step.at {
						want = 1
					}
					if got := queuedFrom(built, x); got != want {
						t.Errorf("weight %v: the queue keeps %d items around x = %v, want %d", step.weight, got, x, want)
					}
				}
			}
		})
	}
}

// TestAppendDrawItemsMorphedEnvelopeSkin slides an envelope-skinned capsule by a morph target and by its joint, and requires a render3d.Queue to keep its item where both put it, and Skin.WorldBounds to agree (#5151).
func TestAppendDrawItemsMorphedEnvelopeSkin(t *testing.T) {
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
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	d, s := built.Drawables[0], built.Skins[0]
	rest := built.AppendDrawItems(nil)[0].WorldBounds
	if err := d.SetMorphTargets(0, slideTarget(len(d.Parts[0].Mesh.Positions), 20)); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct{ weight, joint, at float32 }{{0, 0, 0}, {1, 0, 20}, {1, 20, 40}, {-1, 0, -20}, {0, 20, 20}, {0, 0, 0}} {
		if err := d.SetMorphWeights([]float32{step.weight}); err != nil {
			t.Fatal(err)
		}
		local := s.Joints[0].Local
		local.Pos.X = step.joint
		s.Joints[0].SetLocal(local)
		by := math3d.Vec3{X: step.at}
		want := math3d.AABB{Min: rest.Min.Add(by), Max: rest.Max.Add(by)}
		if got := s.WorldBounds(nil); !sameBox(got, want) {
			t.Errorf("weight %v, joint at %v: Skin.WorldBounds is %v, want %v", step.weight, step.joint, got, want)
		}
		for _, x := range []float32{-20, 0, 20, 40} {
			wantItems := 0
			if x == step.at {
				wantItems = 1
			}
			if got := queuedFrom(built, x); got != wantItems {
				t.Errorf("weight %v, joint at %v: the queue keeps %d items around x = %v, want %d", step.weight, step.joint, got, x, wantItems)
			}
		}
	}
}

// TestAppendDrawItemsMorphBoundsFollowEdits checks that an item's bounds follow a mesh edited while its weight is not zero once GeometryChanged is called, and targets replaced on the part (#5151).
func TestAppendDrawItemsMorphBoundsFollowEdits(t *testing.T) {
	built, d := buildMorphBall(t)
	p := &d.Parts[0]
	n := len(p.Mesh.Positions)
	rest := built.AppendDrawItems(nil)[0].WorldBounds
	check := func(when string, by math3d.Vec3) {
		t.Helper()
		want := math3d.AABB{Min: rest.Min.Add(by), Max: rest.Max.Add(by)}
		if got := built.AppendDrawItems(nil)[0].WorldBounds; !sameBox(got, want) {
			t.Errorf("%s: bounds %v, want %v", when, got, want)
		}
	}
	morph := func(dx float32) {
		t.Helper()
		if err := d.SetMorphTargets(0, slideTarget(n, dx)); err != nil {
			t.Fatal(err)
		}
		if err := d.SetMorphWeights([]float32{1}); err != nil {
			t.Fatal(err)
		}
	}
	morph(20)
	check("morphed", math3d.Vec3{X: 20})
	p.Mesh.Positions = slices.Clone(p.Mesh.Positions)
	for i := range p.Mesh.Positions {
		p.Mesh.Positions[i].Y += 3
	}
	built.GeometryChanged(d)
	check("after the mesh edit", math3d.Vec3{X: 20, Y: 3})
	morph(-5)
	check("after new targets", math3d.Vec3{X: -5, Y: 3})
	// The targets' base is the part's own slice now, so an edit in place leaves the targets as they are.
	for i := range p.Mesh.Positions {
		p.Mesh.Positions[i].Y -= 1
	}
	built.GeometryChanged(d)
	check("after the edit in place", math3d.Vec3{X: -5, Y: 2})
	if err := d.SetMorphTargets(0, nil); err != nil {
		t.Fatal(err)
	}
	check("after the targets are removed", math3d.Vec3{Y: 2})
}

// TestAppendDrawItemsSyncedBoundsHoldMorphedLevel gives LOD 1 of a model, which draws as an item of its own, a target that slides it away from level 0 and requires the box both items share to hold level 0 and the slid level (#5151).
func TestAppendDrawItemsSyncedBoundsHoldMorphedLevel(t *testing.T) {
	doc, _, _ := twoLODModelDoc(t, "Tree")
	doc.Materials = []gltf.Material{
		unlitGLTFMaterial("Stone", math3d.Vec4{X: 1, W: 1}),
		unlitGLTFMaterial("Baked", math3d.Vec4{Z: 1, W: 1}),
	}
	doc.Meshes[0].Primitives[0].Material = 0
	doc.Meshes[1].Primitives[0].Material = 1
	built := buildTreeModel(t, doc)
	d := built.Drawables[0]
	p := &d.Parts[0]
	if err := d.SetMorphTargets(0, slideTarget(len(p.Mesh.Positions), 0)); err != nil {
		t.Fatal(err)
	}
	if err := d.SetLODMorphTargets(0, 1, slideTarget(len(p.LODs[1].Mesh.Positions), 20)); err != nil {
		t.Fatal(err)
	}
	if err := d.SetMorphWeights([]float32{1}); err != nil {
		t.Fatal(err)
	}
	level := p.LODs[1].Mesh.Bounds()
	by := math3d.Vec3{X: 20}
	want := p.Mesh.Bounds().Union(math3d.AABB{Min: level.Min.Add(by), Max: level.Max.Add(by)})
	items := built.AppendDrawItems(nil)
	if len(items) != 2 {
		t.Fatalf("AppendDrawItems gave %d items, want the part's and one for LOD 1", len(items))
	}
	for i, it := range items {
		if !sameBox(it.WorldBounds, want) {
			t.Errorf("item %d: bounds %v, want %v", i, it.WorldBounds, want)
		}
	}
}

// TestMorphBoundsOfMergedPartsWithOwnTargetCounts envelope-skins a model of two meshes, one with the target "slide" and one with "slide" and "lift", which become parts of one drawable with one weight list, and requires each part's draw item and Skin.WorldBounds to hold the shape PosedMesh returns, whichever mesh comes first.
func TestMorphBoundsOfMergedPartsWithOwnTargetCounts(t *testing.T) {
	sphere, err := scenemodel.PrimitiveMesh(sceneformat.MeshSphere)
	if err != nil {
		t.Fatal(err)
	}
	move := func(by math3d.Vec3) gltf.MorphTarget {
		return gltf.MorphTarget{Positions: slices.Repeat([]math3d.Vec3{by}, len(sphere.Positions))}
	}
	one, two := gltfMeshFromRender3D("One", sphere), gltfMeshFromRender3D("Two", sphere)
	one.Primitives[0].Targets = []gltf.MorphTarget{move(math3d.Vec3{X: 20})}
	two.Primitives[0].Targets = []gltf.MorphTarget{move(math3d.Vec3{X: 20}), move(math3d.Vec3{Y: 1})}
	// Built lifted, the second mesh draws unlifted when the drawable has a single weight.
	two.Weights = []float32{0, 1}
	scene, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: main
    objects:
      - id: hip
      - id: body
        model: models/body.glb
        skin:
          joints: [hip]
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		meshes []gltf.Mesh
	}{{"one target first", []gltf.Mesh{one, two}}, {"two targets first", []gltf.Mesh{two, one}}} {
		t.Run(tc.name, func(t *testing.T) {
			node := func(mi int) gltf.Node {
				return gltf.Node{Name: tc.meshes[mi].Name, Mesh: mi, Parent: -1, Skin: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}
			}
			model := &gltf.Document{Scenes: []gltf.Scene{{Roots: []int{0, 1}}}, Nodes: []gltf.Node{node(0), node(1)}, Meshes: tc.meshes}
			built, err := scenemodel.Build(scene, scene3d.NewScene().Root(), docMapResolver{"models/body.glb": model})
			if err != nil {
				t.Fatal(err)
			}
			if len(built.Drawables) != 1 || len(built.Drawables[0].Parts) != 2 {
				t.Fatalf("Build gave %d drawables, want one with both meshes as parts", len(built.Drawables))
			}
			d := built.Drawables[0]
			check := func(when string, at float32) {
				t.Helper()
				union := math3d.AABBEmpty()
				for pi, it := range built.AppendDrawItems(nil) {
					posed, world := d.PosedMesh(pi)
					want := posed.Bounds().Transform(world)
					union = union.Union(want)
					if !sameBox(it.WorldBounds, want) {
						t.Errorf("%s: part %d has bounds %v, want %v", when, pi, it.WorldBounds, want)
					}
				}
				if got := d.Skin.WorldBounds(nil); !sameBox(got, union) {
					t.Errorf("%s: Skin.WorldBounds is %v, want %v", when, got, union)
				}
				for _, x := range []float32{0, 20} {
					want := 0
					if x == at {
						want = 2
					}
					if got := queuedFrom(built, x); got != want {
						t.Errorf("%s: the queue keeps %d items around x = %v, want %d", when, got, x, want)
					}
				}
			}
			check("as built", 0)
			if err := d.SetMorphWeights([]float32{1}); err != nil {
				t.Fatal(err)
			}
			check("slid", 20)
		})
	}
}

// TestAppendDrawItemsLevelWithOwnTargetCount gives LOD 1 of a model, which draws as an item of its own, more targets than the model's mesh has, so the drawable's weights do not drive it, and requires the box both items share to hold the slid level 0 and LOD 1 where it was built.
func TestAppendDrawItemsLevelWithOwnTargetCount(t *testing.T) {
	doc, _, _ := twoLODModelDoc(t, "Tree")
	doc.Materials = []gltf.Material{
		unlitGLTFMaterial("Stone", math3d.Vec4{X: 1, W: 1}),
		unlitGLTFMaterial("Baked", math3d.Vec4{Z: 1, W: 1}),
	}
	for mi := range doc.Meshes {
		prim := &doc.Meshes[mi].Primitives[0]
		prim.Material = mi
		slide := gltf.MorphTarget{Positions: slices.Repeat([]math3d.Vec3{{X: 20}}, len(prim.Positions))}
		prim.Targets = slices.Repeat([]gltf.MorphTarget{slide}, mi+1)
	}
	built := buildTreeModel(t, doc)
	d := built.Drawables[0]
	if err := d.SetMorphWeights([]float32{1}); err != nil {
		t.Fatal(err)
	}
	p := &d.Parts[0]
	rest, by := p.Mesh.Bounds(), math3d.Vec3{X: 20}
	want := p.LODs[1].Mesh.Bounds().Union(math3d.AABB{Min: rest.Min.Add(by), Max: rest.Max.Add(by)})
	items := built.AppendDrawItems(nil)
	if len(items) != 2 {
		t.Fatalf("AppendDrawItems gave %d items, want the part's and one for LOD 1", len(items))
	}
	for i, it := range items {
		if !sameBox(it.WorldBounds, want) {
			t.Errorf("item %d: bounds %v, want %v", i, it.WorldBounds, want)
		}
	}
}

// TestAppendDrawItemsAllocatesNothing checks that appending the items of a static drawable, and of a morphed one whose weights did not change, allocates nothing, so the vertices are not blended again (#5151).
func TestAppendDrawItemsAllocatesNothing(t *testing.T) {
	for _, morphed := range []bool{false, true} {
		built, d := buildMorphBall(t)
		if morphed {
			if err := d.SetMorphTargets(0, slideTarget(len(d.Parts[0].Mesh.Positions), 20)); err != nil {
				t.Fatal(err)
			}
			if err := d.SetMorphWeights([]float32{1}); err != nil {
				t.Fatal(err)
			}
		}
		items := built.AppendDrawItems(nil)
		if n := testing.AllocsPerRun(20, func() { items = built.AppendDrawItems(items[:0]) }); n != 0 {
			t.Errorf("morphed %v: %v allocations a call, want none", morphed, n)
		}
	}
}

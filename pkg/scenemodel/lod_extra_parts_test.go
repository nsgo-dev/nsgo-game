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

// splitLODModelDoc builds a glTF model whose MSFT_lod chain draws one red card at level 0 and three cards side by side at level 1: a red, a green and a blue one.
func splitLODModelDoc() *gltf.Document {
	card := render3d.Mesh{
		Positions: []math3d.Vec3{{X: -0.5, Y: -1}, {X: 0.5, Y: -1}, {X: 0.5, Y: 1}, {X: -0.5, Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
	near, far := lodMaterialNode("Card", 0), lodMaterialNode("CardFar", 1)
	near.LODs = []int{1}
	return &gltf.Document{
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Materials: []gltf.Material{
			unlitGLTFMaterial("Red", math3d.Vec4{X: 1, Y: 0.05, Z: 0.05, W: 1}),
			unlitGLTFMaterial("Green", math3d.Vec4{X: 0.05, Y: 1, Z: 0.05, W: 1}),
			unlitGLTFMaterial("Blue", math3d.Vec4{X: 0.05, Y: 0.05, Z: 1, W: 1}),
		},
		Nodes: []gltf.Node{near, far},
		Meshes: []gltf.Mesh{
			{Name: "Card", Primitives: []gltf.Primitive{lodMaterialPrim(card, math3d.Vec3{X: 3, Y: 1, Z: 1}, math3d.Vec3{}, 0)}},
			{Name: "CardFar", Primitives: []gltf.Primitive{
				lodMaterialPrim(card, math3d.Vec3One(), math3d.Vec3{X: -1}, 0),
				lodMaterialPrim(card, math3d.Vec3One(), math3d.Vec3{}, 1),
				lodMaterialPrim(card, math3d.Vec3One(), math3d.Vec3{X: 1}, 2),
			}},
		},
	}
}

// TestCoarserLODLevelKeepsPartsBeyondTheBase loads a level with three primitives under a one-primitive level 0 and checks that all three are kept, drawn only at that level, animated and exported back (#5097).
func TestCoarserLODLevelKeepsPartsBeyondTheBase(t *testing.T) {
	built := buildTreeModel(t, splitLODModelDoc())
	check := func(t *testing.T, built *scenemodel.Built) {
		if len(built.Drawables) != 1 || len(built.Drawables[0].Parts) != 1 {
			t.Fatalf("built %d drawables, want one with one part", len(built.Drawables))
		}
		p := &built.Drawables[0].Parts[0]
		if len(p.LODs) != 2 || p.LODs[1].Material != nil || len(p.LODs[1].Extra) != 2 {
			t.Fatalf("levels = %+v, want level 1 in the part's material with two extra parts", p.LODs)
		}
		items := built.AppendDrawItems(nil)
		if len(items) != 3 {
			t.Fatalf("AppendDrawItems gave %d items, want the part and the two extra parts", len(items))
		}
		for _, it := range items[1:] {
			if it.WorldBounds != items[0].WorldBounds {
				t.Fatalf("item bounds %v and %v differ, want the drawable's shared box", it.WorldBounds, items[0].WorldBounds)
			}
		}
		for level, want := range []int{1, 3} {
			z := lodCameraForLevel(t, items, level)
			var q render3d.Queue
			plan := q.Build(lodCamera(z).ViewProj(), math3d.Vec3{Z: z}, items)
			if n := len(plan.Opaque) + len(plan.Transparent); n != want {
				t.Fatalf("level %d: %d draws, want %d", level, n, want)
			}
			red, green, blue, n := lodColorCounts(t, built, z)
			if n != want || red == 0 || (green > 0) != (level == 1) || (blue > 0) != (level == 1) {
				t.Errorf("Renderer at level %d: %d draws, %d red, %d green and %d blue pixels", level, n, red, green, blue)
			}
		}
	}
	check(t, built)

	out, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{LODs: true}), nil)
	if err != nil {
		t.Fatal(err)
	}
	ni := scenemodel.FindNode(out, "Card_LOD1")
	if ni < 0 || out.Nodes[ni].Mesh < 0 {
		t.Fatal("exported GLB has no drawn node Card_LOD1")
	}
	var names []string
	for _, prim := range out.Meshes[out.Nodes[ni].Mesh].Primitives {
		names = append(names, out.Materials[prim.Material].Name)
	}
	if want := []string{"Red", "Green", "Blue"}; !slices.Equal(names, want) {
		t.Fatalf("exported level 1 materials = %v, want %v", names, want)
	}
	check(t, buildTreeModel(t, out))

	// An extra part's material is live, as a level's own is, and GeometryChanged takes edits to its mesh.
	p := &built.Drawables[0].Parts[0]
	farZ := lodCameraForLevel(t, built.AppendDrawItems(nil), 1)
	if mats := p.OwnLODMaterials(); len(mats) != 2 || mats[0] != p.LODs[1].Extra[0].Material || mats[1] != p.LODs[1].Extra[1].Material {
		t.Fatalf("OwnLODMaterials = %v, want the extra parts' two", mats)
	}
	sr, r := newLODColorRenderer(t, built)
	if _, green, _, _ := lodFrameColorCounts(t, sr, r, farZ); green == 0 {
		t.Fatal("no green pixels before the edit")
	}
	p.LODs[1].Extra[0].Material.BaseColor = math3d.Vec4{X: 0.05, Y: 0.05, Z: 1, W: 1}
	if _, green, _, _ := lodFrameColorCounts(t, sr, r, farZ); green != 0 {
		t.Errorf("%d green pixels after making the green extra part blue, want none", green)
	}
	ex := &p.LODs[1].Extra[1]
	id := ex.MeshID
	ex.Mesh.Indices = ex.Mesh.Indices[:3]
	built.GeometryChanged(built.Drawables[0])
	if ex.MeshID == id || ex.Triangles != 1 {
		t.Errorf("after GeometryChanged the extra part has mesh ID %d (was %d) and %d triangles, want a fresh ID and 1", ex.MeshID, id, ex.Triangles)
	}
}

// TestModelOccluderUsesExtraParts checks that a "model" occluder covers everything the coarsest level draws, its extra parts included, except the alpha blended ones (#5097).
func TestModelOccluderUsesExtraParts(t *testing.T) {
	for _, tc := range []struct {
		name  string
		blend bool
		want  int
		maxX  float32
	}{
		{"opaque", false, 3, 1.5},
		{"blended extra part", true, 2, 0.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := splitLODModelDoc()
			if tc.blend {
				model.Materials[2].AlphaMode = gltf.AlphaBlend
			}
			scene := &sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
					{ID: "card", Model: "models/card.glb", Occluder: &sceneformat.OccluderDoc{Mode: sceneformat.OccluderModel}},
				}}},
			}
			built, err := scenemodel.Build(scene, scene3d.NewScene().Root(), &mapModelResolver{models: map[string]*gltf.Document{"models/card.glb": model}})
			if err != nil {
				t.Fatal(err)
			}
			if len(built.Occluders) != tc.want {
				t.Fatalf("%d occluders, want %d", len(built.Occluders), tc.want)
			}
			bounds := math3d.AABBEmpty()
			for _, o := range built.Occluders {
				if n := len(o.RenderOccluder().Indices) / 3; n != 2 {
					t.Fatalf("occluder has %d triangles, want a card's 2", n)
				}
				bounds = bounds.Union(o.LocalBounds)
			}
			if bounds.Min.X != -1.5 || bounds.Max.X != tc.maxX {
				t.Fatalf("occluders span x %v to %v, want -1.5 to %v", bounds.Min.X, bounds.Max.X, tc.maxX)
			}
		})
	}
}

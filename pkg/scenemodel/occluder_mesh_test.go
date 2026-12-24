package scenemodel_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// occluderTestNode returns a glTF node named name drawing mesh (or nothing when mesh is -1) at pos with scale.
func occluderTestNode(name string, mesh int, pos, scale math3d.Vec3, children ...int) gltf.Node {
	return gltf.Node{Name: name, Mesh: mesh, Skin: -1, Camera: -1, Light: -1, Parent: -1, Translation: pos, Rotation: math3d.QuatIdentity(), Scale: scale, Children: children}
}

// occluderTestMeshes returns a glTF sphere mesh (the detailed visible geometry) and box mesh (the occluder proxy).
func occluderTestMeshes(t *testing.T) (sphere, box gltf.Mesh, boxTris int) {
	t.Helper()
	s, err := scenemodel.PrimitiveMesh(sceneformat.MeshSphere)
	if err != nil {
		t.Fatal(err)
	}
	b, err := scenemodel.PrimitiveMesh(sceneformat.MeshBox)
	if err != nil {
		t.Fatal(err)
	}
	return gltfMeshFromRender3D("Detail", s), gltfMeshFromRender3D("Proxy", b), len(b.Indices) / 3
}

// occluderTestScene returns a scene of objects followed by two objects a wall at z = -4 hides from occluderTestCamera and one in front of it.
func occluderTestScene(objects ...sceneformat.ObjectDoc) *sceneformat.SceneDoc {
	objects = append(objects,
		sceneformat.ObjectDoc{ID: "hidden_a", PosZ: -10, Mesh: sceneformat.MeshBox},
		sceneformat.ObjectDoc{ID: "hidden_b", X: 1.5, PosZ: -12, Mesh: sceneformat.MeshSphere},
		sceneformat.ObjectDoc{ID: "front", PosZ: -1, Mesh: sceneformat.MeshBox},
	)
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: objects}},
	}
}

func occluderTestCamera() *scene3d.Camera {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(60), 160.0/120.0, 0.1, 100)
	cam.LookAt(math3d.Vec3{Z: -10}, math3d.Vec3Up())
	return cam
}

// queueOccluded rasterizes built's occluders and returns how many draw items a render3d.Queue culls behind them.
func queueOccluded(t *testing.T, built *scenemodel.Built, cam *scene3d.Camera) int {
	t.Helper()
	occ := render3d.NewOcclusionBuffer(0, 0)
	built.RasterizeOccluders(occ, cam.ViewProj())
	var q render3d.Queue
	return q.BuildWithOcclusion(cam.ViewProj(), cam.Pos, built.AppendDrawItems(nil), occ).Stats.Occluded
}

func objectDrawables(built *scenemodel.Built, id string) []*scenemodel.Drawable {
	var out []*scenemodel.Drawable
	for _, d := range built.Drawables {
		if d.Object == id {
			out = append(out, d)
		}
	}
	return out
}

// TestMeshOccluderFromOwnModelNodeOccludesWithoutDrawing builds a model whose detailed visible mesh sits off to the side in front of the wall and whose "Occluder" node is a wall-sized quad proxy: the proxy occludes the objects behind it, is never drawn, and the visible mesh adds no occluder geometry. A mirrored proxy keeps its outward winding.
func TestMeshOccluderFromOwnModelNodeOccludesWithoutDrawing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		scale math3d.Vec3
	}{
		{"proxy", math3d.Vec3{X: 12, Y: 8, Z: 1}},
		{"mirrored_proxy", math3d.Vec3{X: -12, Y: 8, Z: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sphere, _, _ := occluderTestMeshes(t)
			// A single-sided quad facing +Z, toward the camera, so a proxy whose winding a mirror flipped would occlude nothing.
			quad := gltf.Mesh{Name: "Proxy", Primitives: []gltf.Primitive{{
				Mode:      gltf.ModeTriangles,
				Positions: []math3d.Vec3{{X: -0.5, Y: -0.5}, {X: 0.5, Y: -0.5}, {X: 0.5, Y: 0.5}, {X: -0.5, Y: 0.5}},
				Indices:   []uint32{0, 1, 2, 0, 2, 3},
				Material:  -1,
			}}}
			const quadTris = 2
			model := &gltf.Document{
				Scenes: []gltf.Scene{{Roots: []int{0, 1}}},
				Nodes: []gltf.Node{
					occluderTestNode("Building", 0, math3d.Vec3{X: 5, Y: 3, Z: 2}, math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}),
					occluderTestNode("Occluder", 1, math3d.Vec3{}, tc.scale),
				},
				Meshes: []gltf.Mesh{sphere, quad},
			}
			res := &mapModelResolver{models: map[string]*gltf.Document{"models/building.glb": model}}
			doc := occluderTestScene(sceneformat.ObjectDoc{
				ID:       "building",
				PosZ:     -4,
				Model:    "models/building.glb",
				Occluder: &sceneformat.OccluderDoc{Mode: sceneformat.OccluderMesh, Node: "Occluder"},
			})
			if err := sceneformat.Validate(doc); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			sc := scene3d.NewScene()
			built, err := scenemodel.Build(doc, sc.Root(), res)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}

			if len(built.Occluders) != 1 {
				t.Fatalf("len(built.Occluders) = %d, want 1", len(built.Occluders))
			}
			oc := built.Occluders[0]
			if oc.Mode != sceneformat.OccluderMesh || oc.Node != built.Objects["building"] {
				t.Fatalf("occluder mode %q node %v, want mesh on the object's node", oc.Mode, oc.Node)
			}
			if got := len(oc.RenderOccluder().Indices) / 3; got != quadTris {
				t.Fatalf("occluder triangles = %d, want the proxy's %d and none of the visible mesh", got, quadTris)
			}

			drawn := objectDrawables(built, "building")
			if len(drawn) != 1 || len(drawn[0].Parts) != 1 || len(drawn[0].Parts[0].Mesh.Indices) != len(sphere.Primitives[0].Indices) {
				t.Fatalf("building draws %d drawables, want only the visible mesh", len(drawn))
			}
			m := built.Models["building"]
			if m == nil || m.Nodes[0] == nil || m.Nodes[1] != nil {
				t.Fatalf("model nodes = %v, want Building built and Occluder not", m)
			}
			if n := built.Node("building/Occluder"); n != nil {
				t.Fatalf("Built.Node(building/Occluder) = %v, want no node for the occluder", n)
			}

			cam := occluderTestCamera()
			if got := queueOccluded(t, built, cam); got != 2 {
				t.Fatalf("Queue Occluded = %d, want 2", got)
			}

			sr := gpu.NewSoftwareRenderer(160, 120, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: tc.name})
			if err != nil {
				t.Fatalf("NewRenderer: %v", err)
			}
			t.Cleanup(func() { _ = r.Close() })
			stats, err := r.Prepare(cam, levelLights)
			if err != nil {
				t.Fatalf("Prepare: %v", err)
			}
			// Only the front box and the visible building mesh are drawn: the proxy has no draw item.
			if stats.Occluded != 2 || stats.VisibleItems != 2 {
				t.Fatalf("Renderer Occluded = %d VisibleItems = %d, want 2 and 2 (stats=%s)", stats.Occluded, stats.VisibleItems, stats.Summary())
			}

			// Hiding the visible mesh's node does not turn the proxy off; hiding the object does.
			m.Nodes[0].SetVisible(false)
			if got := queueOccluded(t, built, cam); got != 2 {
				t.Fatalf("Queue Occluded with the visible mesh hidden = %d, want 2", got)
			}
			built.Objects["building"].SetVisible(false)
			if got := queueOccluded(t, built, cam); got != 0 {
				t.Fatalf("Queue Occluded with the object hidden = %d, want 0", got)
			}
		})
	}
}

// TestMeshOccluderFromSeparateModel takes the occluder from a model file of its own: it follows every array copy of a model object, and occludes for an object that draws nothing, while the occluder file is never drawn.
func TestMeshOccluderFromSeparateModel(t *testing.T) {
	sphere, box, boxTris := occluderTestMeshes(t)
	pillar := &gltf.Document{
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Nodes:  []gltf.Node{occluderTestNode("Pillar", 0, math3d.Vec3{Z: 2}, math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2})},
		Meshes: []gltf.Mesh{sphere},
	}
	wall := &gltf.Document{
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Nodes: []gltf.Node{
			occluderTestNode("Root", -1, math3d.Vec3{Y: 1}, math3d.Vec3One(), 1),
			occluderTestNode("Wall", 0, math3d.Vec3{Y: -1}, math3d.Vec3{X: 12, Y: 8, Z: 1}),
		},
		Meshes: []gltf.Mesh{box},
	}
	res := &mapModelResolver{models: map[string]*gltf.Document{"models/pillar.glb": pillar, "models/wall_occluder.glb": wall}}

	t.Run("array_copies", func(t *testing.T) {
		doc := occluderTestScene(sceneformat.ObjectDoc{
			ID:       "pillars",
			PosZ:     -4,
			Model:    "models/pillar.glb",
			Array:    &sceneformat.ArrayDoc{Count: 3, Offset: [3]float32{30, 0, 0}},
			Occluder: &sceneformat.OccluderDoc{Mode: sceneformat.OccluderMesh, Model: "models/wall_occluder.glb"},
		})
		if err := sceneformat.Validate(doc); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), res)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if len(built.Occluders) != 3 {
			t.Fatalf("len(built.Occluders) = %d, want one per array copy", len(built.Occluders))
		}
		for i, oc := range built.Occluders {
			if want := "pillars_array_" + string(rune('0'+i)); oc.Node == nil || oc.Node.Name != want {
				t.Fatalf("occluder %d follows %v, want node %q", i, oc.Node, want)
			}
			if got := len(oc.RenderOccluder().Indices) / 3; got != boxTris {
				t.Fatalf("occluder %d triangles = %d, want %d", i, got, boxTris)
			}
		}
		// The root's +1 and the wall's -1 in Y cancel, so the 12 x 8 x 1 wall is centered on each copy.
		if b := built.Occluders[0].LocalBounds; b.Min != (math3d.Vec3{X: -6, Y: -4, Z: -0.5}) || b.Max != (math3d.Vec3{X: 6, Y: 4, Z: 0.5}) {
			t.Fatalf("occluder LocalBounds = %+v, want [-6 -4 -0.5]..[6 4 0.5]", b)
		}
		for _, d := range objectDrawables(built, "pillars") {
			for _, p := range d.Parts {
				if len(p.Mesh.Indices) != len(sphere.Primitives[0].Indices) {
					t.Fatalf("pillars draws a part of %d indices, want only the pillar sphere", len(p.Mesh.Indices))
				}
			}
		}
		// The first copy's wall hides the objects behind it; the other copies are off screen.
		if got := queueOccluded(t, built, occluderTestCamera()); got != 2 {
			t.Fatalf("Queue Occluded = %d, want 2", got)
		}
	})

	t.Run("occluder_only_object", func(t *testing.T) {
		doc := occluderTestScene(sceneformat.ObjectDoc{
			ID:       "blocker",
			PosZ:     -4,
			Occluder: &sceneformat.OccluderDoc{Mode: sceneformat.OccluderMesh, Model: "models/wall_occluder.glb", Node: "Wall"},
		})
		if err := sceneformat.Validate(doc); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), res)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if len(built.Occluders) != 1 || len(objectDrawables(built, "blocker")) != 0 {
			t.Fatalf("blocker has %d occluders and %d drawables, want 1 and 0", len(built.Occluders), len(objectDrawables(built, "blocker")))
		}
		if got := queueOccluded(t, built, occluderTestCamera()); got != 2 {
			t.Fatalf("Queue Occluded = %d, want 2", got)
		}
	})
}

// TestMeshOccluderPlacement places an occluder node of the object's own model as the model places it when the object draws the whole model, and relative to the node the object draws with modelNode.
func TestMeshOccluderPlacement(t *testing.T) {
	sphere, box, _ := occluderTestMeshes(t)
	model := &gltf.Document{
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Nodes: []gltf.Node{
			occluderTestNode("Root", -1, math3d.Vec3{}, math3d.Vec3One(), 1, 2),
			occluderTestNode("Building", 0, math3d.Vec3{X: 10}, math3d.Vec3One()),
			occluderTestNode("Occluder", 1, math3d.Vec3{X: 10, Z: -1}, math3d.Vec3One()),
		},
		Meshes: []gltf.Mesh{sphere, box},
	}
	res := &mapModelResolver{models: map[string]*gltf.Document{"models/building.glb": model}}
	for _, tc := range []struct {
		name, modelNode string
		center          math3d.Vec3
	}{
		{"whole_model", "", math3d.Vec3{X: 10, Z: -1}},
		{"model_node", "Building", math3d.Vec3{Z: -1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := occluderTestScene(sceneformat.ObjectDoc{
				ID:        "building",
				Model:     "models/building.glb",
				ModelNode: tc.modelNode,
				Occluder:  &sceneformat.OccluderDoc{Mode: sceneformat.OccluderMesh, Node: "Occluder"},
			})
			built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), res)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			if len(built.Occluders) != 1 {
				t.Fatalf("len(built.Occluders) = %d, want 1", len(built.Occluders))
			}
			if got := built.Occluders[0].LocalBounds.Center(); !(got.Sub(tc.center).Len() <= 1e-5) {
				t.Fatalf("occluder center = %v, want %v", got, tc.center)
			}
			if len(objectDrawables(built, "building")) != 1 {
				t.Fatalf("building draws %d drawables, want only Building", len(objectDrawables(built, "building")))
			}
		})
	}
}

func TestMeshOccluderBuildErrors(t *testing.T) {
	sphere, box, _ := occluderTestMeshes(t)
	model := &gltf.Document{
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Nodes: []gltf.Node{
			occluderTestNode("Root", -1, math3d.Vec3{}, math3d.Vec3One(), 1, 2, 3, 4),
			occluderTestNode("Building", 0, math3d.Vec3{}, math3d.Vec3One()),
			occluderTestNode("Occluder", 1, math3d.Vec3{}, math3d.Vec3One()),
			occluderTestNode("Empty", -1, math3d.Vec3{}, math3d.Vec3One()),
			occluderTestNode("Building_LOD1", 1, math3d.Vec3{}, math3d.Vec3One()),
		},
		Meshes: []gltf.Mesh{sphere, box},
	}
	res := &mapModelResolver{models: map[string]*gltf.Document{"models/building.glb": model, "models/other.glb": model}}
	for _, tc := range []struct {
		name, modelNode string
		occ             sceneformat.OccluderDoc
		msg             string
		path            []string
	}{
		{"unknown_node", "", sceneformat.OccluderDoc{Mode: sceneformat.OccluderMesh, Node: "Missing"}, `occluder: model "models/building.glb" has no node "Missing"`, []string{"occluder", "node"}},
		{"unknown_node_of_other_model", "", sceneformat.OccluderDoc{Mode: sceneformat.OccluderMesh, Model: "models/other.glb", Node: "Missing"}, `occluder: model "models/other.glb" has no node "Missing"`, []string{"occluder", "node"}},
		{"missing_model", "", sceneformat.OccluderDoc{Mode: sceneformat.OccluderMesh, Model: "models/missing.glb"}, `occluder: model "models/missing.glb"`, []string{"occluder", "model"}},
		{"contains_model_node", "Building", sceneformat.OccluderDoc{Mode: sceneformat.OccluderMesh, Node: "Root"}, `contains modelNode "Building"`, []string{"occluder", "node"}},
		{"is_model_node", "Building", sceneformat.OccluderDoc{Mode: sceneformat.OccluderMesh, Node: "Building"}, `contains modelNode "Building"`, []string{"occluder", "node"}},
		{"lod_level", "", sceneformat.OccluderDoc{Mode: sceneformat.OccluderMesh, Node: "Building_LOD1"}, `is a level of detail the object draws`, []string{"occluder", "node"}},
		{"no_triangles", "", sceneformat.OccluderDoc{Mode: sceneformat.OccluderMesh, Node: "Empty"}, `has no triangles`, []string{"occluder", "node"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			occ := tc.occ
			doc := occluderTestScene(sceneformat.ObjectDoc{ID: "building", Model: "models/building.glb", ModelNode: tc.modelNode, Occluder: &occ})
			_, err := scenemodel.Build(doc, scene3d.NewScene().Root(), res)
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) || !strings.Contains(err.Error(), tc.msg) || !slices.Equal(fe.Path[len(fe.Path)-2:], tc.path) {
				t.Fatalf("Build error = %v, want %q at a path ending in %v", err, tc.msg, tc.path)
			}
		})
	}
}

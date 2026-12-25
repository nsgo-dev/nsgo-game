package lightbake_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// oneModel resolves every model path to one document.
type oneModel struct{ doc *gltf.Document }

func (m oneModel) Model(string) (*gltf.Document, error) { return m.doc, nil }

// TestRenderCameraLeavesOutCoarserLODDrawables path-traces a model whose node has an MSFT_lod alternate with a child of its own and checks that the finest level alone is traced, as a rasterized close-up shows it (#5160).
func TestRenderCameraLeavesOutCoarserLODDrawables(t *testing.T) {
	quad := func(x float32, material int) gltf.Mesh {
		return gltf.Mesh{Primitives: []gltf.Primitive{{
			Mode:      gltf.ModeTriangles,
			Material:  material,
			Positions: []math3d.Vec3{{X: x - 0.5, Y: -0.5}, {X: x + 0.5, Y: -0.5}, {X: x + 0.5, Y: 0.5}, {X: x - 0.5, Y: 0.5}},
			Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
			Indices:   []uint32{0, 1, 2, 0, 2, 3},
		}}}
	}
	node := func(name string, mesh, parent int) gltf.Node {
		return gltf.Node{Name: name, Mesh: mesh, Skin: -1, Camera: -1, Light: -1, Parent: parent, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}
	}
	doc := &gltf.Document{
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Nodes:  []gltf.Node{node("Body", 0, -1), node("Body_LOD1", 0, -1), node("Decals_LOD1", 1, 1)},
		Meshes: []gltf.Mesh{quad(-1, 0), quad(1, 1)},
		Materials: []gltf.Material{
			{Name: "Red", BaseColorFactor: math3d.Vec4{X: 1, W: 1}, RoughnessFactor: 1, Unlit: true, DoubleSided: true},
			{Name: "Blue", BaseColorFactor: math3d.Vec4{Z: 1, W: 1}, RoughnessFactor: 1, Unlit: true, DoubleSided: true},
		},
	}
	doc.Nodes[0].LODs, doc.Nodes[1].Children = []int{1}, []int{2}
	built, err := scenemodel.Build(&sceneformat.SceneDoc{
		Version:     sceneformat.CurrentVersion,
		Environment: &sceneformat.EnvironmentDoc{Sky: &sceneformat.SkyDoc{Kind: "color", Color: "#000000"}, Tonemapping: "none"},
		Layers:      []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "body", Model: "models/body.glb"}}}},
	}, scene3d.NewScene().Root(), oneModel{doc})
	if err != nil {
		t.Fatal(err)
	}
	if len(built.Drawables) != 2 {
		t.Fatalf("%d drawables, want Body and Decals_LOD1", len(built.Drawables))
	}
	const w, h = 64, 32
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 4, 2, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 1, DirectOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		at, want math3d.Vec3
	}{
		{"body", math3d.Vec3{X: -1}, math3d.Vec3{X: 1}},
		{"decals of the coarser level", math3d.Vec3{X: 1}, math3d.Vec3{}},
	} {
		if got := blockMean(t, cam, w, h, 2, tc.at, img.At); !(got.Sub(tc.want).Len() <= 0.02) {
			t.Errorf("%s: radiance %v, want %v", tc.name, got, tc.want)
		}
	}
}

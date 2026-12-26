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

// buildUVSetQuad builds a quad with two UV sets that differ, drawn with mat, and with a one-joint skin when skinned is set, and returns its part and the quad's UV sets.
func buildUVSetQuad(t *testing.T, mat gltf.Material, skinned bool) (part *scenemodel.Part, first, second []math3d.Vec2) {
	t.Helper()
	first = []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}}
	second = []math3d.Vec2{{X: 0, Y: 0}, {X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}}
	n := math3d.Vec3{Z: 1}
	prim := gltf.Primitive{
		Mode:       gltf.ModeTriangles,
		Positions:  []math3d.Vec3{{X: -1, Y: -1}, {X: 1, Y: -1}, {X: 1, Y: 1}, {X: -1, Y: 1}},
		Normals:    []math3d.Vec3{n, n, n, n},
		TexCoords0: first,
		TexCoords1: second,
		Indices:    []uint32{0, 1, 2, 0, 2, 3},
	}
	node := gltf.Node{Name: "quad", Parent: -1, Skin: -1, Camera: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity(), LocalMatrix: math3d.Mat4Identity(), WorldMatrix: math3d.Mat4Identity()}
	mat.BaseColorFactor, mat.RoughnessFactor = math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, 1
	doc := &gltf.Document{
		Materials: []gltf.Material{mat},
		Textures:  []gltf.Texture{{Source: 0, Sampler: -1, BasisSource: -1, WebPSource: -1}},
		Images:    []gltf.Image{{Name: "map", MimeType: "image/png", URI: encodePNGDataURI(t, makeQuadrantImg(8)), BufferView: -1}},
		Scenes:    []gltf.Scene{{Roots: []int{0}}},
	}
	if skinned {
		joints, weights := make([][4]uint16, 4), make([]math3d.Vec4, 4)
		for i := range weights {
			weights[i].X = 1
		}
		prim.Joints0, prim.Weights0 = joints, weights
		prim.Joints, prim.Weights = [][][4]uint16{joints}, [][]math3d.Vec4{weights}
		joint := node
		joint.Name, joint.Mesh = "joint", -1
		doc.Skins = []gltf.Skin{{Name: "skin", Joints: []int{1}, Skeleton: -1, InverseBindMatrices: []math3d.Mat4{math3d.Mat4Identity()}}}
		doc.Scenes[0].Roots = []int{0, 1}
		node.Skin = 0
		doc.Nodes = []gltf.Node{node, joint}
	} else {
		doc.Nodes = []gltf.Node{node}
	}
	doc.Meshes = []gltf.Mesh{{Name: "quad", Primitives: []gltf.Primitive{prim}}}
	sdoc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: main\n    objects:\n      - id: q\n        model: q.glb\n"))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(sdoc, scene3d.NewNode("root"), staticModelResolver{doc: doc})
	if err != nil {
		t.Fatal(err)
	}
	return &built.Drawables[0].Parts[0], first, second
}

// TestNormalMapTangentsFollowItsUVSet generates tangents for the UV set the normal map reads, as glTF specifies, and leaves the part's UV sets where they are.
func TestNormalMapTangentsFollowItsUVSet(t *testing.T) {
	for set := range 2 {
		part, first, second := buildUVSetQuad(t, gltf.Material{NormalTexture: &gltf.TextureRef{TexCoord: set, Scale: 1}}, false)
		if !slices.Equal(part.Mesh.UVs, first) || !slices.Equal(part.Mesh.UV2s, second) {
			t.Fatalf("set %d: the part's UV sets are %v and %v", set, part.Mesh.UVs, part.Mesh.UV2s)
		}
		want := part.Mesh
		want.UVs = [][]math3d.Vec2{first, second}[set]
		if err := want.GenerateMikkTSpaceTangents(); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(part.Mesh.Tangents, want.Tangents) {
			t.Errorf("set %d: tangents %v, want %v", set, part.Mesh.Tangents, want.Tangents)
		}
	}
}

// TestSkinnedPartDropsBakedSlotUVs checks that the maps of a skinned part that share one transform, which its UVs already went through, do not name it again, and that a part with a map of another set keeps its UVs and every map its own.
func TestSkinnedPartDropsBakedSlotUVs(t *testing.T) {
	shared := &gltf.TextureTransform{Offset: [2]float32{0.25, 0.5}, Scale: [2]float32{2, 3}}
	other := &gltf.TextureTransform{Scale: [2]float32{4, 4}}
	gm := gltf.Material{
		BaseColorTexture:         &gltf.TextureRef{Transform: shared},
		MetallicRoughnessTexture: &gltf.TextureRef{Transform: shared},
	}
	part, first, _ := buildUVSetQuad(t, gm, true)
	for i, uv := range first {
		if want := (math3d.Vec2{X: uv.X*2 + 0.25, Y: uv.Y*3 + 0.5}); part.Mesh.UVs[i] != want {
			t.Fatalf("UV %d is %v, want %v", i, part.Mesh.UVs[i], want)
		}
	}
	m := &part.Material
	if m.SlotUVs != (render3d.MaterialSlotUVs{}) || m.UVTransform != (render3d.UVTransform{}) {
		t.Errorf("the baked transform is still on the material: %+v, %+v", m.UVTransform, m.SlotUVs)
	}

	gm.EmissiveTexture = &gltf.TextureRef{TexCoord: 1, Transform: other}
	part, first, second := buildUVSetQuad(t, gm, true)
	if !slices.Equal(part.Mesh.UVs, first) || !slices.Equal(part.Mesh.UV2s, second) {
		t.Fatalf("with maps on both sets the part's UV sets are %v and %v", part.Mesh.UVs, part.Mesh.UV2s)
	}
	m = &part.Material
	if b, mr := m.SlotUVs.BaseColor, m.SlotUVs.MetallicRoughness; b.UVSet != 0 || b.Transform.Scale != shared.Scale || mr != b {
		t.Errorf("the base color and metallic-roughness maps read %+v and %+v, want set 0 at the scale they share", b, mr)
	}
	if e := m.SlotUVs.Emissive; e.UVSet != 1 || e.Transform.Scale != other.Scale {
		t.Errorf("the emissive map reads %+v, want set 1 at its own scale", e)
	}
}

package scenemodel_test

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// meshNameDoc is a model of two nodes that draw a one-triangle mesh each, the meshes named meshA and meshB.
func meshNameDoc(meshA, meshB string) *gltf.Document {
	tri := render3d.Mesh{
		Positions: []math3d.Vec3{{X: -0.5}, {X: 0.5}, {Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		Indices:   []uint32{0, 1, 2},
	}
	prim := func() []gltf.Primitive {
		return []gltf.Primitive{lodMaterialPrim(tri, math3d.Vec3One(), math3d.Vec3{}, 0)}
	}
	return &gltf.Document{
		Scenes:    []gltf.Scene{{Roots: []int{0, 1}}},
		Materials: []gltf.Material{unlitGLTFMaterial("Red", math3d.Vec4{X: 1, W: 1})},
		Nodes:     []gltf.Node{lodMaterialNode("Body_Object", 0), lodMaterialNode("Head_Object", 1)},
		Meshes:    []gltf.Mesh{{Name: meshA, Primitives: prim()}, {Name: meshB, Primitives: prim()}},
	}
}

// nodeMeshNames exports built and lists "node/mesh" for every node of the result that draws a mesh.
func nodeMeshNames(t *testing.T, built *scenemodel.Built, opts scenemodel.ExportOptions) []string {
	t.Helper()
	out, err := gltf.Load(exportBytes(t, built, opts), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, n := range out.Nodes {
		if n.Mesh >= 0 {
			names = append(names, n.Name+"/"+out.Meshes[n.Mesh].Name)
		}
	}
	return names
}

// TestExportGLBKeepsMeshNames checks that a mesh keeps its own name beside its node's through Build and ExportGLB (#5118).
func TestExportGLBKeepsMeshNames(t *testing.T) {
	built := buildTreeModel(t, meshNameDoc("Body", ""))
	if len(built.Drawables) != 2 {
		t.Fatalf("%d drawables, want 2", len(built.Drawables))
	}
	if got := built.Drawables[0].MeshName; got != "Body" {
		t.Fatalf("Drawable.MeshName = %q, want Body", got)
	}
	// An unnamed mesh is still named after its node.
	want := []string{"Body_Object/Body", "Head_Object/Head_Object"}
	if got := nodeMeshNames(t, built, scenemodel.ExportOptions{}); !slices.Equal(got, want) {
		t.Errorf("exported names = %v, want %v", got, want)
	}

	built.Drawables[0].MeshName, built.Drawables[1].MeshName = "", "Skull"
	want = []string{"Body_Object/Body_Object", "Head_Object/Skull"}
	if got := nodeMeshNames(t, built, scenemodel.ExportOptions{}); !slices.Equal(got, want) {
		t.Errorf("names set in code: exported %v, want %v", got, want)
	}
}

// TestExportGLBSharesMeshesByName checks that drawables of the same parts share a mesh when they agree on its name and get one each when they don't.
func TestExportGLBSharesMeshesByName(t *testing.T) {
	doc := meshNameDoc("Body", "Unused")
	doc.Nodes[1].Mesh = 0
	built := buildTreeModel(t, doc)
	count := func() int {
		out, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{}), nil)
		if err != nil {
			t.Fatal(err)
		}
		return len(out.Meshes)
	}
	if n := count(); n != 1 {
		t.Errorf("same name: %d meshes, want 1", n)
	}
	built.Drawables[1].MeshName = "Skull"
	if n := count(); n != 2 {
		t.Errorf("different names: %d meshes, want 2", n)
	}
	want := []string{"Body_Object/Body", "Head_Object/Skull"}
	if got := nodeMeshNames(t, built, scenemodel.ExportOptions{}); !slices.Equal(got, want) {
		t.Errorf("exported names = %v, want %v", got, want)
	}
}

// TestExportGLBNamesLODMeshesAfterMeshName checks that a coarser level's mesh without a name of its own, which it would keep (#5230), takes the drawable's mesh name with the level's suffix.
func TestExportGLBNamesLODMeshesAfterMeshName(t *testing.T) {
	doc := splitLODModelDoc()
	doc.Meshes[0].Name, doc.Meshes[1].Name = "CardData", ""
	want := []string{"Card/CardData", "Card_LOD1/CardData_LOD1"}
	got := nodeMeshNames(t, buildTreeModel(t, doc), scenemodel.ExportOptions{LODs: true})
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("exported names = %v, want %v", got, want)
	}
}

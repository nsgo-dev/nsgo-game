package scenemodel_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestExportGLBWritesRigidLODSiblings exports rigid parts with a coarser level, once drawn on a root node (an object drawing one mesh, whose level comes from its sidecar) and once on a child node (a whole model whose Crate has a Crate_LOD1 sibling), with and without Flatten, and checks that ExportOptions.LODs writes each level as a <name>_LOD1 node beside its base node with the same transform, and that building the exported file reads the same levels back.
func TestExportGLBWritesRigidLODSiblings(t *testing.T) {
	cases := []struct {
		name string
		obj  sceneformat.ObjectDoc
		lods []importsettings.ModelLOD
	}{
		{name: "root", obj: sceneformat.ObjectDoc{ID: "prop", Model: "models/crate.glb", ModelMesh: "Crate"}, lods: []importsettings.ModelLOD{{MinScreenRatio: 0.3}, {Node: "Crate_LOD1"}}},
		{name: "child", obj: sceneformat.ObjectDoc{ID: "prop", Model: "models/crate.glb"}},
	}
	for _, tc := range cases {
		for _, flatten := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{false: "", true: "-flatten"}[flatten], func(t *testing.T) {
				doc, _, _ := twoLODModelDoc(t, "Crate")
				for i := range doc.Nodes {
					doc.Nodes[i].Translation = math3d.Vec3{X: 3, Y: 1}
				}
				resolver := &mapModelResolver{models: map[string]*gltf.Document{"models/crate.glb": doc}}
				if tc.lods != nil {
					resolver.sidecars = map[string]*importsettings.File{"models/crate.glb": {Version: importsettings.CurrentVersion, Model: &importsettings.Model{LODs: tc.lods}}}
				}
				obj := tc.obj
				obj.PosZ = 2
				scene := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{obj}}}}
				built, err := scenemodel.Build(scene, scene3d.NewScene().Root(), resolver)
				if err != nil {
					t.Fatal(err)
				}
				wantLODs := 0
				for _, d := range built.Drawables {
					for _, p := range d.Parts {
						wantLODs += len(p.LODs)
					}
				}
				if wantLODs != 2 {
					t.Fatalf("built %d LOD levels, want 2", wantLODs)
				}

				out, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{LODs: true, Flatten: flatten}), nil)
				if err != nil {
					t.Fatal(err)
				}
				lod := slices.IndexFunc(out.Nodes, func(n gltf.Node) bool { return strings.HasSuffix(n.Name, "_LOD1") })
				if lod < 0 {
					t.Fatal("exported GLB has no _LOD1 node")
				}
				base := scenemodel.FindNode(out, strings.TrimSuffix(out.Nodes[lod].Name, "_LOD1"))
				if base < 0 || out.Nodes[base].Mesh < 0 {
					t.Fatalf("exported GLB has no drawn base node for %q", out.Nodes[lod].Name)
				}
				if out.Nodes[lod].Parent != out.Nodes[base].Parent {
					t.Fatalf("%q parent %d, %q parent %d, want siblings", out.Nodes[lod].Name, out.Nodes[lod].Parent, out.Nodes[base].Name, out.Nodes[base].Parent)
				}
				if out.Nodes[lod].Parent < 0 && !slices.Contains(out.Scenes[out.Scene].Roots, lod) {
					t.Fatalf("%q is in no scene and has no parent", out.Nodes[lod].Name)
				}
				if out.Nodes[lod].LocalMatrix != out.Nodes[base].LocalMatrix {
					t.Fatalf("%q transform %v, want %v as its base node", out.Nodes[lod].Name, out.Nodes[lod].LocalMatrix, out.Nodes[base].LocalMatrix)
				}

				scene = &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "again", Model: "models/out.glb"}}}}}
				again, err := scenemodel.Build(scene, scene3d.NewScene().Root(), docMapResolver{"models/out.glb": out})
				if err != nil {
					t.Fatal(err)
				}
				gotLODs := 0
				for _, d := range again.Drawables {
					for _, p := range d.Parts {
						gotLODs += len(p.LODs)
					}
				}
				if gotLODs != wantLODs {
					t.Fatalf("re-imported %d LOD levels, want %d", gotLODs, wantLODs)
				}
			})
		}
	}
}

// suffixedLODMorphDoc builds a glTF document whose levels are the sibling nodes X_LOD0 (a sphere), X_LOD1 (a capsule) and X_LOD2 (a box), each with one "smile" morph target raising every vertex, except the levels in bare, which have none.
func suffixedLODMorphDoc(t *testing.T, bare ...int) *gltf.Document {
	t.Helper()
	doc := &gltf.Document{Scenes: []gltf.Scene{{}}}
	for k, kind := range []string{sceneformat.MeshSphere, sceneformat.MeshCapsule, sceneformat.MeshBox} {
		m, err := scenemodel.PrimitiveMesh(kind)
		if err != nil {
			t.Fatal(err)
		}
		name := fmt.Sprintf("X_LOD%d", k)
		gm := gltfMeshFromRender3D(name, m)
		if !slices.Contains(bare, k) {
			up := make([]math3d.Vec3, len(m.Positions))
			for i := range up {
				up[i] = math3d.Vec3{Y: 0.5}
			}
			gm.Primitives[0].Targets = []gltf.MorphTarget{{Positions: up}}
			gm.Weights = []float32{0}
			gm.Extras = json.RawMessage(`{"targetNames":["smile"]}`)
		}
		doc.Meshes = append(doc.Meshes, gm)
		doc.Nodes = append(doc.Nodes, gltf.Node{Name: name, Mesh: k, Parent: -1, Skin: -1, Camera: -1, Light: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()})
		doc.Scenes[0].Roots = append(doc.Scenes[0].Roots, k)
	}
	return doc
}

// buildLODModel builds doc as the whole model of one scene object and returns the result.
func buildLODModel(t *testing.T, doc *gltf.Document) *scenemodel.Built {
	t.Helper()
	scene := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "x", Model: "models/x.glb"}}}}}
	built, err := scenemodel.Build(scene, scene3d.NewScene().Root(), docMapResolver{"models/x.glb": doc})
	if err != nil {
		t.Fatal(err)
	}
	return built
}

// TestExportGLBRoundTripsSuffixedLODChainWithMorphs builds a model whose levels are named X_LOD0, X_LOD1 and X_LOD2 and each carry a morph target, and checks that ExportOptions.LODs writes them back under the same three names with the target on every level, that the export reloads as one drawable with three levels, and that a level without targets is exported at its built shape and reported as "lod_morph_targets" (#4044).
func TestExportGLBRoundTripsSuffixedLODChainWithMorphs(t *testing.T) {
	built := buildLODModel(t, suffixedLODMorphDoc(t))
	if len(built.Drawables) != 1 || len(built.Drawables[0].Parts[0].LODs) != 3 {
		t.Fatalf("built %d drawables, want one with three LOD levels", len(built.Drawables))
	}
	var report scenemodel.ExportReport
	out, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{LODs: true, Report: &report}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Skipped) != 0 {
		t.Fatalf("Skipped = %+v, want none", report.Skipped)
	}
	var names []string
	for _, n := range out.Nodes {
		if n.Mesh < 0 {
			continue
		}
		names = append(names, n.Name)
		m := &out.Meshes[n.Mesh]
		if len(m.Primitives[0].Targets) != 1 || !slices.Equal(m.TargetNames(), []string{"smile"}) {
			t.Fatalf("node %q mesh %q has %d targets named %q, want one named smile", n.Name, m.Name, len(m.Primitives[0].Targets), m.TargetNames())
		}
		if m.Name != n.Name {
			t.Fatalf("node %q draws mesh %q, want the same name", n.Name, m.Name)
		}
	}
	slices.Sort(names)
	if want := []string{"X_LOD0", "X_LOD1", "X_LOD2"}; !slices.Equal(names, want) {
		t.Fatalf("exported mesh nodes %q, want %q", names, want)
	}

	again := buildLODModel(t, out)
	if len(again.Drawables) != 1 {
		t.Fatalf("re-imported %d drawables, want 1", len(again.Drawables))
	}
	if n := len(again.Drawables[0].Parts[0].LODs); n != 3 {
		t.Fatalf("re-imported drawable has %d LOD levels, want 3", n)
	}
	if got := again.Drawables[0].MorphTargetNames(); !slices.Equal(got, []string{"smile"}) {
		t.Fatalf("re-imported morph targets %q, want [smile]", got)
	}

	report = scenemodel.ExportReport{}
	out, err = gltf.Load(exportBytes(t, buildLODModel(t, suffixedLODMorphDoc(t, 2)), scenemodel.ExportOptions{LODs: true, Report: &report}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Skipped) != 1 || report.Skipped[0].Kind != "lod_morph_targets" || !strings.HasPrefix(report.Skipped[0].Detail, "LOD 2:") {
		t.Fatalf("Skipped = %+v, want one lod_morph_targets entry for LOD 2", report.Skipped)
	}
	for k, want := range []int{1, 1, 0} {
		ni := scenemodel.FindNode(out, fmt.Sprintf("X_LOD%d", k))
		if ni < 0 {
			t.Fatalf("exported GLB lacks X_LOD%d", k)
		}
		if got := len(out.Meshes[out.Nodes[ni].Mesh].Primitives[0].Targets); got != want {
			t.Fatalf("X_LOD%d has %d targets, want %d", k, got, want)
		}
	}
}

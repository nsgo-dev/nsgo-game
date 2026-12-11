package scenemodel_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/importsettings"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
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

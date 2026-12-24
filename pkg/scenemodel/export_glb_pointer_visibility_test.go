package scenemodel_test

import (
	"bytes"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestExportGLBVisibilityPointerHidesSkinnedMesh checks that a KHR_node_visibility pointer track naming a skinned node reaches every node that draws it: a glTF-skinned node it alone animates stays a transform-less mesh root instead of being split, and a node split for a transform channel, or drawing coarser LOD levels on nodes of their own (as a rigid node's LOD siblings are too), gets the track on the node keeping its transform and on each node carrying its mesh, so hiding it hides the mesh as KHR_node_visibility hides a node's subtree. The written pointers fed back as strings export the same bytes.
func TestExportGLBVisibilityPointerHidesSkinnedMesh(t *testing.T) {
	skinned := pointerSkinnedCases(t)
	lodBuilt := buildSkinSetsModel(t, skinnedLODGLTF(t))
	body := skinnedLODBody(t, lodBuilt).Node
	crateDoc, _, _ := twoLODModelDoc(t, "Crate")
	crateScene := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "prop", Model: "models/crate.glb"}}}}}
	crateBuilt, err := scenemodel.Build(crateScene, scene3d.NewScene().Root(), &mapModelResolver{models: map[string]*gltf.Document{"models/crate.glb": crateDoc}})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	crate := crateBuilt.Objects["prop"].FindByName("Crate")
	if crate == nil {
		t.Fatal("no Crate node")
	}
	cases := []struct {
		name    string
		built   *scenemodel.Built
		node    *scene3d.Node
		split   bool
		lods    bool
		targets []string
	}{
		{name: "gltf skin", built: skinned["gltf skin"].built, node: skinned["gltf skin"].node, targets: []string{"Cylinder"}},
		{name: "gltf skin split", built: skinned["gltf skin"].built, node: skinned["gltf skin"].node, split: true, targets: []string{"Cylinder_transform", "Cylinder"}},
		{name: "envelope skin", built: skinned["envelope skin"].built, node: skinned["envelope skin"].node, targets: []string{"leg"}},
		{name: "envelope skin split", built: skinned["envelope skin"].built, node: skinned["envelope skin"].node, split: true, targets: []string{"leg", "leg_mesh"}},
		{name: "skinned lods", built: lodBuilt, node: body, lods: true, targets: []string{"Body", "Body_LOD1"}},
		{name: "rigid lods", built: crateBuilt, node: crate, lods: true, targets: []string{"Crate", "Crate_LOD1"}},
		{name: "skinned lods split", built: lodBuilt, node: body, lods: true, split: true, targets: []string{"Body_transform", "Body", "Body_LOD1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			values := []float32{1, 0}
			anim := scenemodel.GLBAnimation{Name: "blink", Times: []float32{0, 1}, Pointers: []scenemodel.GLBPointerChannel{{
				Target:        &scenemodel.GLBPointerTarget{Node: tc.node, Path: "extensions/KHR_node_visibility/visible"},
				Values:        values,
				Interpolation: gltf.InterpolationStep,
			}}}
			if tc.split {
				pos := tc.node.Local.Pos
				anim.Channels = []scenemodel.GLBChannel{{Node: tc.node, Path: scenemodel.GLBPathTranslation, Translations: []math3d.Vec3{pos, pos}}}
			}
			var report scenemodel.ExportReport
			opts := scenemodel.ExportOptions{LODs: tc.lods, Report: &report, Animations: []scenemodel.GLBAnimation{anim}}
			data := exportBytes(t, tc.built, opts)
			validateGLBSpec(t, data)
			loaded, err := gltf.Load(data, nil)
			if err != nil {
				t.Fatalf("gltf.Load: %v", err)
			}
			if len(loaded.Animations) != 1 {
				t.Fatalf("animations = %d, want 1 (skipped %+v)", len(loaded.Animations), report.Skipped)
			}
			ptrs := loaded.Animations[0].Pointers
			var got []string
			drawsMesh := false
			for _, p := range ptrs {
				n := loaded.Nodes[pointerNodeIndex(t, p.Pointer)]
				got = append(got, n.Name)
				drawsMesh = drawsMesh || n.Skin >= 0 && n.Mesh >= 0
				if !slices.Equal(p.Values, values) || p.Interpolation != gltf.InterpolationStep {
					t.Errorf("pointer %q = %v %s, want %v STEP", p.Pointer, p.Values, p.Interpolation, values)
				}
			}
			if !slices.Equal(got, tc.targets) {
				t.Fatalf("visibility pointers target %q, want %q", got, tc.targets)
			}
			if !drawsMesh && tc.built != crateBuilt {
				t.Fatalf("no visibility pointer targets a node carrying the skinned mesh")
			}
			if !tc.split {
				assertNoSplitNodes(t, loaded)
			}

			strs := anim
			strs.Pointers = nil
			for _, p := range ptrs {
				strs.Pointers = append(strs.Pointers, scenemodel.GLBPointerChannel{Pointer: p.Pointer, Values: values, Interpolation: gltf.InterpolationStep})
			}
			opts.Animations = []scenemodel.GLBAnimation{strs}
			if !bytes.Equal(exportBytes(t, tc.built, opts), data) {
				t.Errorf("export with the written pointer strings differs from the export with the target")
			}
		})
	}
}

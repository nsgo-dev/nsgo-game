package scenemodel_test

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// visibilityAncestorEnvelopeYAML puts the envelope-skinned leg of #3722 two objects below body, so its mesh goes on a leg_mesh scene root.
const visibilityAncestorEnvelopeYAML = `      - id: body
        x: 1
        children:
          - id: grp
            x: 2
            rotY: 0.5
            children:
              - id: leg
                "y": 0.62
                scaleX: 0.08
                scaleY: 0.4
                scaleZ: 0.08
                mesh: capsule
                skin: {joints: [hip, knee]}
`

func buildVisibilityAncestorEnvelope(t *testing.T) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.Parse(fmt.Appendf(nil, skinRootLegYAML, visibilityAncestorEnvelopeYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

func buildVisibilityAncestorCrate(t *testing.T) *scenemodel.Built {
	t.Helper()
	crateDoc, _, _ := twoLODModelDoc(t, "Crate")
	scene := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "prop", Model: "models/crate.glb"}}}}}
	built, err := scenemodel.Build(scene, scene3d.NewScene().Root(), &mapModelResolver{models: map[string]*gltf.Document{"models/crate.glb": crateDoc}})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// findNode returns the node named name at or under root.
func findNode(t *testing.T, root *scene3d.Node, name string) *scene3d.Node {
	t.Helper()
	if root.Name == name {
		return root
	}
	n := root.FindByName(name)
	if n == nil {
		t.Fatalf("no node %q under %q", name, root.Name)
	}
	return n
}

// gltfSubtree returns node i of doc and every node under it.
func gltfSubtree(doc *gltf.Document, i int) map[int]bool {
	out := map[int]bool{i: true}
	for _, c := range doc.Nodes[i].Children {
		for k := range gltfSubtree(doc, c) {
			out[k] = true
		}
	}
	return out
}

// TestExportGLBVisibilityPointerOnAncestorHidesMovedGeometry checks that a KHR_node_visibility Target track on an ancestor of a node whose geometry ExportGLB writes outside the hierarchy (a glTF-skinned mesh moved to or split off onto a scene root, an envelope skin's _mesh root, a skinned mesh's LOD roots) is also written on each of those nodes, so hiding a character through its root hides its mesh, as static NodeVisibility does. LOD siblings under the target need no copy, and a node NodeVisibility already writes hidden, other than by the target itself, gets none, since the track would show it.
func TestExportGLBVisibilityPointerOnAncestorHidesMovedGeometry(t *testing.T) {
	cases := []struct {
		name  string
		build func(t *testing.T) *scenemodel.Built
		// root is the object holding the nodes; target, split and hide name nodes at or under it.
		root, target, split, hide string
		lods, nodeVisibility      bool
		want                      []string
	}{
		{name: "gltf skin moved to root", build: buildSkinned, root: "man", target: "man", want: []string{"man", "Cylinder"}},
		{name: "gltf skin split", build: buildSkinned, root: "man", target: "man", split: "Cylinder", want: []string{"man", "Cylinder"}},
		{name: "gltf skin two levels up", build: buildSkinned, root: "man", target: "Z_UP", split: "Cylinder", want: []string{"Z_UP", "Cylinder"}},
		{name: "envelope skin split", build: buildVisibilityAncestorEnvelope, root: "body", target: "grp", want: []string{"grp", "leg_mesh"}},
		{name: "envelope skin two levels up", build: buildVisibilityAncestorEnvelope, root: "body", target: "body", want: []string{"body", "leg_mesh"}},
		{name: "skinned lods", build: func(t *testing.T) *scenemodel.Built { return buildSkinSetsModel(t, skinnedLODGLTF(t)) }, root: "rig", target: "rig", lods: true, want: []string{"rig", "Body", "Body_LOD1"}},
		{name: "skinned lods split", build: func(t *testing.T) *scenemodel.Built { return buildSkinSetsModel(t, skinnedLODGLTF(t)) }, root: "rig", target: "rig", split: "Body", lods: true, want: []string{"rig", "Body", "Body_LOD1"}},
		{name: "rigid lods under target", build: buildVisibilityAncestorCrate, root: "prop", target: "prop", lods: true, want: []string{"prop"}},
		{name: "hidden descendant", build: buildSkinned, root: "man", target: "man", hide: "Cylinder", nodeVisibility: true, want: []string{"man"}},
		{name: "target under hidden ancestor", build: buildSkinned, root: "man", target: "Cylinder", split: "Cylinder", hide: "man", nodeVisibility: true, want: []string{"Cylinder_transform"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			built := tc.build(t)
			root := built.Objects[tc.root]
			if root == nil {
				t.Fatalf("no object %q", tc.root)
			}
			target := findNode(t, root, tc.target)
			values := []float32{1, 0}
			anim := scenemodel.GLBAnimation{Name: "hide", Times: []float32{0, 1}, Pointers: []scenemodel.GLBPointerChannel{{
				Target:        &scenemodel.GLBPointerTarget{Node: target, Path: "extensions/KHR_node_visibility/visible"},
				Values:        values,
				Interpolation: gltf.InterpolationStep,
			}}}
			if tc.split != "" {
				n := findNode(t, root, tc.split)
				pos := n.Local.Pos
				anim.Channels = []scenemodel.GLBChannel{{Node: n, Path: scenemodel.GLBPathTranslation, Translations: []math3d.Vec3{pos, pos}}}
			}
			if tc.hide != "" {
				findNode(t, root, tc.hide).SetVisible(false)
			}
			var report scenemodel.ExportReport
			opts := scenemodel.ExportOptions{LODs: tc.lods, NodeVisibility: tc.nodeVisibility, Report: &report, Animations: []scenemodel.GLBAnimation{anim}}
			data := exportBytes(t, built, opts)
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
			for _, p := range ptrs {
				got = append(got, loaded.Nodes[pointerNodeIndex(t, p.Pointer)].Name)
				if !slices.Equal(p.Values, values) || p.Interpolation != gltf.InterpolationStep {
					t.Errorf("pointer %q = %v %s, want %v STEP", p.Pointer, p.Values, p.Interpolation, values)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("visibility pointers target %q, want %q", got, tc.want)
			}

			// Every exported node drawing the geometry of a node at or under the target is the target's glTF node, under it, or carries a copy of the track.
			covered := gltfSubtree(loaded, pointerNodeIndex(t, ptrs[0].Pointer))
			for _, p := range ptrs[1:] {
				mi := pointerNodeIndex(t, p.Pointer)
				if covered[mi] {
					t.Errorf("pointer %q copies the track onto a node the target's glTF node already holds", p.Pointer)
				}
				if loaded.Nodes[mi].Mesh < 0 {
					t.Errorf("pointer %q copies the track onto node %q, which draws nothing", p.Pointer, loaded.Nodes[mi].Name)
				}
				covered[mi] = true
			}
			var sources []string
			var walk func(n *scene3d.Node)
			walk = func(n *scene3d.Node) {
				if n.Visible || n == target {
					sources = append(sources, n.Name)
					for _, c := range n.Children() {
						walk(c)
					}
				}
			}
			walk(target)
			for i, n := range loaded.Nodes {
				if n.Mesh < 0 || covered[i] || n.Hidden {
					continue
				}
				for _, s := range sources {
					if n.Name == s || n.Name == s+"_mesh" || strings.HasPrefix(n.Name, s+"_LOD") {
						t.Errorf("node %q draws the geometry of %q under the target but is neither under it nor animated", n.Name, s)
					}
				}
			}
			if tc.hide != "" {
				// The hidden node's geometry stays hidden whatever the track says.
				for _, n := range loaded.Nodes {
					if n.Mesh >= 0 && n.Skin >= 0 && !n.Hidden {
						t.Errorf("skinned mesh node %q is not hidden", n.Name)
					}
				}
			}

			strs := anim
			strs.Pointers = nil
			for _, p := range ptrs {
				strs.Pointers = append(strs.Pointers, scenemodel.GLBPointerChannel{Pointer: p.Pointer, Values: values, Interpolation: gltf.InterpolationStep})
			}
			opts.Animations = []scenemodel.GLBAnimation{strs}
			if !bytes.Equal(exportBytes(t, built, opts), data) {
				t.Errorf("export with the written pointer strings differs from the export with the target")
			}

			// A string pointer to the target alone stays literal.
			strs.Pointers = strs.Pointers[:1]
			opts.Animations = []scenemodel.GLBAnimation{strs}
			lit, err := gltf.Load(exportBytes(t, built, opts), nil)
			if err != nil {
				t.Fatalf("gltf.Load: %v", err)
			}
			if n := len(lit.Animations[0].Pointers); n != 1 {
				t.Errorf("a lone string visibility pointer exported as %d pointers, want 1", n)
			}
		})
	}
}

// TestExportGLBVisibilityPointersOnNodeAndAncestorsCombine checks that when a node's geometry is reached by its own visibility track and by its ancestors', ExportGLB writes one STEP track on it, keyed at every key time of those tracks, that is visible only while all of them are, whatever order the tracks come in, and refuses to combine a track that is not STEP.
func TestExportGLBVisibilityPointersOnNodeAndAncestorsCombine(t *testing.T) {
	built := buildSkinned(t)
	man := built.Objects["man"]
	zup, cyl := findNode(t, man, "Z_UP"), findNode(t, man, "Cylinder")
	vis := func(n *scene3d.Node, times, values []float32) scenemodel.GLBPointerChannel {
		return scenemodel.GLBPointerChannel{Target: &scenemodel.GLBPointerTarget{Node: n, Path: "extensions/KHR_node_visibility/visible"}, Times: times, Values: values, Interpolation: gltf.InterpolationStep}
	}
	tracks := []scenemodel.GLBPointerChannel{
		vis(man, nil, []float32{1, 0, 1}),
		vis(zup, []float32{0, 1.5}, []float32{1, 0}),
		vis(cyl, []float32{0, 0.5}, []float32{0, 1}),
	}
	wantTimes := []float32{0, 0.5, 1, 1.5, 2}
	wantValues := []float32{0, 1, 0, 0, 0}
	for _, order := range [][]int{{0, 1, 2}, {2, 1, 0}, {1, 2, 0}} {
		t.Run(fmt.Sprint(order), func(t *testing.T) {
			anim := scenemodel.GLBAnimation{Name: "hide", Times: []float32{0, 1, 2}}
			for _, i := range order {
				anim.Pointers = append(anim.Pointers, tracks[i])
			}
			data := exportBytes(t, built, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{anim}})
			validateGLBSpec(t, data)
			loaded, err := gltf.Load(data, nil)
			if err != nil {
				t.Fatalf("gltf.Load: %v", err)
			}
			byName := map[string]gltf.PointerChannel{}
			for _, p := range loaded.Animations[0].Pointers {
				name := loaded.Nodes[pointerNodeIndex(t, p.Pointer)].Name
				if _, dup := byName[name]; dup {
					t.Fatalf("two visibility pointers on node %q", name)
				}
				byName[name] = p
			}
			if len(byName) != 3 {
				t.Fatalf("visibility pointers on %d nodes, want man, Z_UP and Cylinder", len(byName))
			}
			p, ok := byName["Cylinder"]
			if !ok {
				t.Fatal("no visibility pointer on Cylinder")
			}
			if loaded.Nodes[pointerNodeIndex(t, p.Pointer)].Skin < 0 {
				t.Fatal("the Cylinder visibility pointer does not target the skinned mesh node")
			}
			if !slices.Equal(p.Times, wantTimes) || !slices.Equal(p.Values, wantValues) || p.Interpolation != gltf.InterpolationStep {
				t.Errorf("Cylinder visibility = times %v values %v %s, want %v %v STEP", p.Times, p.Values, p.Interpolation, wantTimes, wantValues)
			}
			for name, want := range map[string]scenemodel.GLBPointerChannel{"man": tracks[0], "Z_UP": tracks[1]} {
				if got := byName[name]; !slices.Equal(got.Values, want.Values) {
					t.Errorf("%s visibility values %v, want its own %v", name, got.Values, want.Values)
				}
			}
		})
	}

	linear := tracks[0]
	linear.Interpolation = gltf.InterpolationLinear
	anim := scenemodel.GLBAnimation{Name: "hide", Times: []float32{0, 1, 2}, Pointers: []scenemodel.GLBPointerChannel{linear, tracks[2]}}
	err := scenemodel.ExportGLB(built, &bytes.Buffer{}, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{anim}})
	if err == nil || !strings.Contains(err.Error(), "STEP") {
		t.Fatalf("ExportGLB with a LINEAR ancestor track and the node's own track = %v, want an error asking for STEP", err)
	}
}

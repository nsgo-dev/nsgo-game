package scenemodel_test

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// pointerSkinnedCase is a skinned node whose drawable has one morph target, so a weights pointer can animate it beside a translation pointer.
type pointerSkinnedCase struct {
	built     *scenemodel.Built
	node      *scene3d.Node
	transform string // name of the split node keeping the transform
}

// addBulgeTarget gives every part of d one morph target moving its vertices along X.
func addBulgeTarget(t *testing.T, d *scenemodel.Drawable) {
	t.Helper()
	for pi := range d.Parts {
		deltas := make([]math3d.Vec3, len(d.Parts[pi].Mesh.Positions))
		for i := range deltas {
			deltas[i] = math3d.Vec3{X: 0.1}
		}
		if err := d.SetMorphTargets(pi, []scenemodel.MorphTarget{{Name: "bulge", Positions: deltas}}); err != nil {
			t.Fatal(err)
		}
	}
}

// pointerSkinnedCases returns RiggedSimple's glTF-skinned Cylinder and the envelope-skinned leg of #3722 written as a scene root without children, each with a morph target.
func pointerSkinnedCases(t *testing.T) map[string]pointerSkinnedCase {
	t.Helper()
	gltfBuilt := buildSkinned(t)
	cyl := skinnedDrawable(t, gltfBuilt, "man", "Cylinder")
	addBulgeTarget(t, cyl)

	doc, err := sceneformat.Parse(fmt.Appendf(nil, skinRootLegYAML, `      - id: leg
        x: 0.7
        "y": 0.62
        scaleX: 0.08
        scaleY: 0.4
        scaleZ: 0.08
        mesh: capsule
        skin: {joints: [hip, knee]}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	envBuilt, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	leg, ok := scene3d.AttachmentAs[*scenemodel.Drawable](envBuilt.Objects["leg"], scenemodel.AttachmentKey)
	if !ok || leg.Skin == nil || !leg.Skin.WorldSpace {
		t.Fatalf("leg drawable %+v, want a WorldSpace envelope skin", leg)
	}
	addBulgeTarget(t, leg)
	return map[string]pointerSkinnedCase{
		"gltf skin":     {built: gltfBuilt, node: cyl.Node, transform: "Cylinder_transform"},
		"envelope skin": {built: envBuilt, node: leg.Node, transform: "leg"},
	}
}

// pointerNodeIndex returns the node index of a "/nodes/N/..." pointer.
func pointerNodeIndex(t *testing.T, pointer string) int {
	t.Helper()
	rest, ok := strings.CutPrefix(pointer, "/nodes/")
	if !ok {
		t.Fatalf("pointer %q does not target a node", pointer)
	}
	idx, _, _ := strings.Cut(rest, "/")
	n, err := strconv.Atoi(idx)
	if err != nil {
		t.Fatalf("pointer %q: %v", pointer, err)
	}
	return n
}

// TestExportGLBPointerTransformOnSkinnedNodeSplits checks that a translation pointer track naming a skinned node splits it as a GLBChannel translation does, so the track lands on the node keeping the transform rather than on the skinned mesh node, whose transform glTF ignores, while a weights pointer on the same node still animates the mesh node, and alone leaves the node unsplit (#5062).
func TestExportGLBPointerTransformOnSkinnedNodeSplits(t *testing.T) {
	for name, tc := range pointerSkinnedCases(t) {
		t.Run(name, func(t *testing.T) {
			rest := tc.node.Local.Pos
			moved := rest.Add(math3d.Vec3{Y: 0.5})
			translation := []float32{rest.X, rest.Y, rest.Z, moved.X, moved.Y, moved.Z}
			weights := []float32{0, 1}
			anim := scenemodel.GLBAnimation{Name: "bob", Times: []float32{0, 1}, Pointers: []scenemodel.GLBPointerChannel{
				{Target: &scenemodel.GLBPointerTarget{Node: tc.node, Path: "translation"}, Values: translation},
				{Target: &scenemodel.GLBPointerTarget{Node: tc.node, Path: "weights"}, Values: weights},
			}}
			var report scenemodel.ExportReport
			opts := scenemodel.ExportOptions{Report: &report, Animations: []scenemodel.GLBAnimation{anim}}
			data := exportBytes(t, tc.built, opts)
			validateGLBSpec(t, data)
			loaded, err := gltf.Load(data, nil)
			if err != nil {
				t.Fatalf("gltf.Load: %v", err)
			}
			if len(loaded.Animations) != 1 || len(loaded.Animations[0].Pointers) != 2 {
				t.Fatalf("animations = %+v, want one clip with two pointers (skipped %+v)", loaded.Animations, report.Skipped)
			}
			ptrs := loaded.Animations[0].Pointers

			tn := pointerNodeIndex(t, ptrs[0].Pointer)
			if got := loaded.Nodes[tn]; got.Skin >= 0 || got.Mesh >= 0 || got.Name != tc.transform {
				t.Fatalf("translation pointer %q targets node %q (skin %d, mesh %d), want %q without skin or mesh", ptrs[0].Pointer, got.Name, got.Skin, got.Mesh, tc.transform)
			}
			if idx := report.NodeIndex[tc.node]; idx != tn {
				t.Errorf("NodeIndex = %d, want the transform node %d", idx, tn)
			}
			if !slices.Equal(ptrs[0].Values, translation) {
				t.Errorf("translation values = %v, want %v", ptrs[0].Values, translation)
			}
			wn := pointerNodeIndex(t, ptrs[1].Pointer)
			if got := loaded.Nodes[wn]; got.Skin < 0 || got.Mesh < 0 || wn == tn {
				t.Fatalf("weights pointer %q targets node %q (skin %d, mesh %d), want the skinned mesh node", ptrs[1].Pointer, got.Name, got.Skin, got.Mesh)
			}
			loaded.Animations[0].Apply(loaded, 1)
			if got := loaded.Nodes[tn].Translation; !got.ApproxEqual(moved, 1e-6) {
				t.Errorf("transform node translation at 1s = %v, want %v", got, moved)
			}
			if got := loaded.Nodes[wn].Weights; !slices.Equal(got, []float32{1}) {
				t.Errorf("mesh node weights at 1s = %v, want [1]", got)
			}

			// A weights track alone leaves the node unsplit, as a weights channel does.
			anim.Pointers = anim.Pointers[1:]
			onlyWeights, err := gltf.Load(exportBytes(t, tc.built, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{anim}}), nil)
			if err != nil {
				t.Fatalf("gltf.Load: %v", err)
			}
			assertNoSplitNodes(t, onlyWeights)
		})
	}
}

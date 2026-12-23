package scenemodel_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// gltfParentNames maps each named node of doc to its parent's name, "" for a scene root.
func gltfParentNames(t *testing.T, doc *gltf.Document) map[string]string {
	t.Helper()
	parents := make(map[string]string, len(doc.Nodes))
	for _, n := range doc.Nodes {
		if n.Name == "" {
			continue
		}
		if _, dup := parents[n.Name]; dup {
			t.Fatalf("two nodes are named %q", n.Name)
		}
		parent := ""
		if n.Parent >= 0 {
			parent = doc.Nodes[n.Parent].Name
		}
		parents[n.Name] = parent
	}
	return parents
}

// gltfNodeIndex returns the index of the node named name in doc, failing the test when there is none.
func gltfNodeIndex(t *testing.T, doc *gltf.Document, name string) int {
	t.Helper()
	for i, n := range doc.Nodes {
		if n.Name == name {
			return i
		}
	}
	t.Fatalf("no node named %q", name)
	return -1
}

// assertNoSplitNodes fails when an exported node carries a "_mesh" or "_transform" split suffix.
func assertNoSplitNodes(t *testing.T, doc *gltf.Document) {
	t.Helper()
	for _, n := range doc.Nodes {
		if strings.HasSuffix(n.Name, "_mesh") || strings.HasSuffix(n.Name, "_transform") {
			t.Fatalf("node %q was split off", n.Name)
		}
	}
}

// assertSpecSkinEvaluation checks that the skin of node meshNode evaluates to want per glTF 2.0, which ignores the skinned node's own transform.
func assertSpecSkinEvaluation(t *testing.T, label string, doc *gltf.Document, pose *anim3d.Pose, meshNode int, want []math3d.Mat4) {
	t.Helper()
	gs := doc.Skins[doc.Nodes[meshNode].Skin]
	if len(gs.Joints) != len(want) {
		t.Fatalf("%s: skin has %d joints, want %d", label, len(gs.Joints), len(want))
	}
	for i, jn := range gs.Joints {
		assertMat4Near(t, fmt.Sprintf("%s joint %d", label, i), gltfGlobal(doc, pose, jn).Mul(gs.InverseBindMatrices[i]), want[i], 1e-4)
	}
}

// TestExportGLBKeepSkinnedInPlace exports RiggedSimple, whose skinned Cylinder sits under its Armature node, with ExportOptions.KeepSkinnedInPlace as a leaf, animated, and with a child, and checks that every source node keeps its name and parent, the Cylinder node keeps its transform, mesh, skin, children and channels, and the skin evaluates as at run time (#4971).
func TestExportGLBKeepSkinnedInPlace(t *testing.T) {
	src, err := gltf.LoadFS(os.DirFS(riggedSimpleDir), "RiggedSimple.gltf")
	if err != nil {
		t.Fatal(err)
	}
	wantParents := gltfParentNames(t, src)
	// The model's scene root goes under the object node that places it.
	wantParents["Z_UP"] = "man"

	for _, tc := range []string{"leaf", "animated mesh node", "mesh node with child"} {
		t.Run(tc, func(t *testing.T) {
			built := buildSkinned(t)
			bendElbow(t, built)
			d := skinnedDrawable(t, built, "man", "Cylinder")
			cyl, elbow := d.Node, joint(t, built, "man", "Bone.001")
			runtime := func() []math3d.Mat4 {
				mats := d.Skin.JointMatrices(nil, cyl)
				for i := range mats {
					mats[i] = cyl.WorldMatrix().Mul(mats[i])
				}
				return mats
			}
			wantRest := runtime()
			cylRest, elbowRest := cyl.Local, elbow.Local

			opts := scenemodel.ExportOptions{KeepSkinnedInPlace: true}
			var wantPosed []math3d.Mat4
			var wantChildren []string
			switch tc {
			case "animated mesh node":
				cylPosed, elbowPosed := cylRest, elbowRest
				cylPosed.Pos = cylPosed.Pos.Add(math3d.Vec3{X: 0.4, Y: -0.2})
				cylPosed.Rot = math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.5)
				elbowPosed.Rot = elbowPosed.Rot.Mul(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, -0.6))
				opts.Animations = []scenemodel.GLBAnimation{{
					Name:  "wiggle",
					Times: []float32{0, 1, 2},
					Channels: []scenemodel.GLBChannel{
						{NodeName: "Cylinder", Path: scenemodel.GLBPathTranslation, Translations: []math3d.Vec3{cylRest.Pos, cylPosed.Pos, cylRest.Pos}},
						{Node: cyl, Path: scenemodel.GLBPathRotation, Rotations: []math3d.Quat{cylRest.Rot, cylPosed.Rot, cylRest.Rot}},
						{Node: elbow, Path: scenemodel.GLBPathRotation, Rotations: []math3d.Quat{elbowRest.Rot, elbowPosed.Rot, elbowRest.Rot}},
					},
				}}
				cyl.SetLocal(cylPosed)
				elbow.SetLocal(elbowPosed)
				wantPosed = runtime()
				cyl.SetLocal(cylRest)
				elbow.SetLocal(elbowRest)
			case "mesh node with child":
				tag := scene3d.NewNode("tag")
				tag.SetPosition(math3d.Vec3{Y: 1})
				if err := cyl.AddChild(tag); err != nil {
					t.Fatal(err)
				}
				floor := built.Drawables[slices.IndexFunc(built.Drawables, func(d *scenemodel.Drawable) bool { return d.Object == "floor" })]
				built.Drawables = append(built.Drawables, &scenemodel.Drawable{Node: tag, Object: "tag", Parts: floor.Parts})
				wantChildren = []string{"tag"}
				wantParents["tag"] = "Cylinder"
				defer delete(wantParents, "tag")
			}

			data := exportBytes(t, built, opts)
			if !bytes.Equal(data, exportBytes(t, built, opts)) {
				t.Fatal("ExportGLB with KeepSkinnedInPlace is not deterministic")
			}
			validateGLBSpec(t, data)
			loaded, err := gltf.Load(data, nil)
			if err != nil {
				t.Fatalf("gltf.Load: %v", err)
			}
			assertNoSplitNodes(t, loaded)
			gotParents := gltfParentNames(t, loaded)
			for name, want := range wantParents {
				if got, ok := gotParents[name]; !ok || got != want {
					t.Errorf("node %q parent = %q (exported %v), want %q", name, got, ok, want)
				}
			}

			meshNode := gltfNodeIndex(t, loaded, "Cylinder")
			mn := loaded.Nodes[meshNode]
			if mn.Mesh < 0 || mn.Skin < 0 {
				t.Fatalf("Cylinder = %+v, want it to carry the mesh and skin", mn)
			}
			for i, n := range loaded.Nodes {
				if n.Skin >= 0 && i != meshNode {
					t.Fatalf("node %q also carries a skin", n.Name)
				}
			}
			assertExportTransformNear(t, "Cylinder", math3d.Transform{Pos: mn.Translation, Rot: mn.Rotation, Scale: mn.Scale}, cylRest, 1e-6)
			var childNames []string
			for _, c := range mn.Children {
				childNames = append(childNames, loaded.Nodes[c].Name)
			}
			if !slices.Equal(childNames, wantChildren) {
				t.Fatalf("Cylinder children = %v, want %v", childNames, wantChildren)
			}

			assertSpecSkinEvaluation(t, "rest", loaded, nil, meshNode, wantRest)
			if wantPosed == nil {
				return
			}
			targets := 0
			for _, ch := range loaded.Animations[0].Channels {
				if ch.TargetNode == meshNode {
					targets++
				}
			}
			if targets != 2 {
				t.Fatalf("Cylinder has %d animation channels, want 2", targets)
			}
			player, err := anim3d.NewPlayer(loaded)
			if err != nil {
				t.Fatalf("anim3d.NewPlayer: %v", err)
			}
			if err := player.PlayByName("wiggle"); err != nil {
				t.Fatalf("PlayByName: %v", err)
			}
			for _, at := range []struct {
				time time.Duration
				want []math3d.Mat4
			}{{0, wantRest}, {time.Second, wantPosed}} {
				player.Seek(at.time)
				pose := player.Pose()
				assertSpecSkinEvaluation(t, fmt.Sprintf("clip at %v", at.time), loaded, &pose, meshNode, at.want)
			}
		})
	}
}

// TestExportGLBKeepSkinnedInPlaceEnvelopeSkin checks that ExportOptions.KeepSkinnedInPlace keeps an envelope-skinned object under its transformed parent with its own name, transform and children, carrying its mesh and skin, instead of splitting a "_mesh" root off (#4971).
func TestExportGLBKeepSkinnedInPlaceEnvelopeSkin(t *testing.T) {
	doc, err := sceneformat.Parse(fmt.Appendf(nil, skinRootLegYAML, `      - id: grp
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
            children:
              - id: toe
                "y": -1.2
                mesh: box
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	knee := built.Objects["knee"]
	kneeRest := knee.Local
	kneeRest.Rot = math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, 0.7)
	knee.SetLocal(kneeRest)
	var skin *scenemodel.Skin
	for _, s := range built.Skins {
		if s.Object == "leg" {
			skin = s
		}
	}
	if skin == nil || !skin.WorldSpace {
		t.Fatalf("leg skin = %+v, want a WorldSpace envelope skin", skin)
	}

	data := exportBytes(t, built, scenemodel.ExportOptions{KeepSkinnedInPlace: true})
	validateGLBSpec(t, data)
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	assertNoSplitNodes(t, loaded)
	parents := gltfParentNames(t, loaded)
	if parents["leg"] != "grp" || parents["toe"] != "leg" {
		t.Fatalf("parents = %v, want leg under grp and toe under leg", parents)
	}
	legNode := gltfNodeIndex(t, loaded, "leg")
	ln := loaded.Nodes[legNode]
	if ln.Mesh < 0 || ln.Skin < 0 {
		t.Fatalf("leg = %+v, want it to carry the mesh and skin", ln)
	}
	assertExportTransformNear(t, "leg", math3d.Transform{Pos: ln.Translation, Rot: ln.Rotation, Scale: ln.Scale}, built.Objects["leg"].Local, 1e-6)
	assertSpecSkinEvaluation(t, "rest", loaded, nil, legNode, skin.JointMatrices(nil, nil))
}

// TestExportGLBKeepSkinnedInPlaceErrorsWithFlatten checks that ExportOptions.KeepSkinnedInPlace, which keeps a place in the hierarchy, is refused with Flatten, which writes none.
func TestExportGLBKeepSkinnedInPlaceErrorsWithFlatten(t *testing.T) {
	err := scenemodel.ExportGLB(buildSkinned(t), io.Discard, scenemodel.ExportOptions{KeepSkinnedInPlace: true, Flatten: true})
	if err == nil || !strings.Contains(err.Error(), "KeepSkinnedInPlace") {
		t.Fatalf("ExportGLB(KeepSkinnedInPlace, Flatten) error = %v, want one naming KeepSkinnedInPlace", err)
	}
	if errors.Is(err, scene3d.ErrNotDecomposable) {
		t.Fatalf("error %v wraps ErrNotDecomposable", err)
	}
}

// TestExportGLBKeepSkinnedInPlaceWithoutSkins checks that ExportOptions.KeepSkinnedInPlace leaves a scene without skinned meshes byte-identical.
func TestExportGLBKeepSkinnedInPlaceWithoutSkins(t *testing.T) {
	built, err := scenemodel.Build(skinnedDoc(false), scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	opts := scenemodel.ExportOptions{Cameras: true, Lights: true}
	want := exportBytes(t, built, opts)
	opts.KeepSkinnedInPlace = true
	if !bytes.Equal(exportBytes(t, built, opts), want) {
		t.Fatal("KeepSkinnedInPlace changed an export without skinned meshes")
	}
}

// TestExportGLBWeightsOnlySkinnedNodeNotSplit gives RiggedSimple's skinned Cylinder a morph target and animates only its weights, by node and by name, and checks that no "Cylinder_transform" node is written, with or without ExportOptions.KeepSkinnedInPlace: the weights channel animates the mesh on the Cylinder node, which is a transform-less root by default and stays under Armature with the option (#4971).
func TestExportGLBWeightsOnlySkinnedNodeNotSplit(t *testing.T) {
	for _, inPlace := range []bool{false, true} {
		for _, byName := range []bool{false, true} {
			t.Run(fmt.Sprintf("inPlace=%v byName=%v", inPlace, byName), func(t *testing.T) {
				built := buildSkinned(t)
				d := skinnedDrawable(t, built, "man", "Cylinder")
				cyl, elbow := d.Node, joint(t, built, "man", "Bone.001")
				for pi := range d.Parts {
					deltas := make([]math3d.Vec3, len(d.Parts[pi].Mesh.Positions))
					for i := range deltas {
						deltas[i] = math3d.Vec3{X: 0.1}
					}
					if err := d.SetMorphTargets(pi, []scenemodel.MorphTarget{{Name: "bulge", Positions: deltas}}); err != nil {
						t.Fatal(err)
					}
				}
				weights := scenemodel.GLBChannel{Node: cyl, Path: scenemodel.GLBPathWeights, Weights: [][]float32{{0}, {1}, {0}}}
				if byName {
					weights.Node, weights.NodeName = nil, "Cylinder"
				}
				elbowRest := elbow.Local
				elbowPosed := elbowRest
				elbowPosed.Rot = elbowPosed.Rot.Mul(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, -0.6))
				anim := scenemodel.GLBAnimation{Name: "puff", Times: []float32{0, 1, 2}, Channels: []scenemodel.GLBChannel{
					weights,
					{Node: elbow, Path: scenemodel.GLBPathRotation, Rotations: []math3d.Quat{elbowRest.Rot, elbowPosed.Rot, elbowRest.Rot}},
				}}

				var report scenemodel.ExportReport
				data := exportBytes(t, built, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{anim}, KeepSkinnedInPlace: inPlace, Report: &report})
				validateGLBSpec(t, data)
				for _, s := range report.Skipped {
					if s.Kind == "animation_channel" || s.Kind == "morph_targets" {
						t.Fatalf("unexpected skip %+v", s)
					}
				}
				loaded, err := gltf.Load(data, nil)
				if err != nil {
					t.Fatalf("gltf.Load: %v", err)
				}
				assertNoSplitNodes(t, loaded)
				meshNode := gltfNodeIndex(t, loaded, "Cylinder")
				mn := loaded.Nodes[meshNode]
				if mn.Mesh < 0 || mn.Skin < 0 || len(loaded.Meshes[mn.Mesh].Primitives[0].Targets) != 1 {
					t.Fatalf("Cylinder = %+v, want it to carry the skinned mesh with one morph target", mn)
				}
				parent := ""
				if mn.Parent >= 0 {
					parent = loaded.Nodes[mn.Parent].Name
				}
				if wantParent := map[bool]string{false: "", true: "Armature"}[inPlace]; parent != wantParent {
					t.Fatalf("Cylinder parent = %q, want %q", parent, wantParent)
				}
				var got *gltf.AnimationChannel
				for i, ch := range loaded.Animations[0].Channels {
					if ch.Path == gltf.PathWeights {
						got = &loaded.Animations[0].Channels[i]
					}
				}
				if got == nil || got.TargetNode != meshNode {
					t.Fatalf("weights channel = %+v, want one on Cylinder (node %d)", got, meshNode)
				}
				if w := got.Sample(1).Weights; !slices.Equal(w, []float32{1}) {
					t.Fatalf("weights at 1s = %v, want [1]", w)
				}
			})
		}
	}
}

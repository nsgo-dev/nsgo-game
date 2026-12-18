package scenemodel_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// skinRootLegYAML is the two-joint capsule leg of #3722 with the skinned object's placement left to each case.
const skinRootLegYAML = `version: 4
layers:
  - name: main
    objects:
      - id: hip
        "y": 1
        children: [{id: knee, "y": -0.38}]
%s`

// gltfGlobal returns node ni's world matrix in doc, using pose's local transforms when pose is non-nil and the loaded node transforms otherwise.
func gltfGlobal(doc *gltf.Document, pose *anim3d.Pose, ni int) math3d.Mat4 {
	m := math3d.Mat4Identity()
	for cur := ni; cur >= 0; cur = doc.Nodes[cur].Parent {
		local := doc.Nodes[cur].LocalMatrix
		if pose != nil {
			local = pose.Joints[cur].ToMat4()
		}
		m = local.Mul(m)
	}
	return m
}

// assertSkinnedNodeEvaluations checks that the skin of node meshNode evaluates to want both per glTF 2.0, which ignores the skinned node's own transform, and with that transform applied on top, as some viewers do.
func assertSkinnedNodeEvaluations(t *testing.T, label string, doc *gltf.Document, pose *anim3d.Pose, meshNode int, want []math3d.Mat4) {
	t.Helper()
	gs := doc.Skins[doc.Nodes[meshNode].Skin]
	if len(gs.Joints) != len(want) {
		t.Fatalf("%s: skin has %d joints, want %d", label, len(gs.Joints), len(want))
	}
	nodeWorld := gltfGlobal(doc, pose, meshNode)
	for i, jn := range gs.Joints {
		spec := gltfGlobal(doc, pose, jn).Mul(gs.InverseBindMatrices[i])
		assertMat4Near(t, fmt.Sprintf("%s spec-compliant joint %d", label, i), spec, want[i], 1e-4)
		assertMat4Near(t, fmt.Sprintf("%s node-transform-applying joint %d", label, i), nodeWorld.Mul(spec), want[i], 1e-4)
	}
}

// TestExportGLBEnvelopeSkinMeshOnIdentityRoot exports an envelope-skinned leg under a transformed parent, with a child object, and with an animation channel on the leg itself, and checks that the skinned mesh sits on an identity scene root that no channel targets, while the leg's own node keeps its transform, children and channels (#3722).
func TestExportGLBEnvelopeSkinMeshOnIdentityRoot(t *testing.T) {
	cases := []struct {
		name     string
		objects  string
		parent   string
		children []string
		animate  bool
	}{
		{
			name: "transformed parent",
			objects: `      - id: grp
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
`,
			parent: "grp",
		},
		{
			name: "child object",
			objects: `      - id: leg
        x: 0.3
        "y": 0.62
        rotY: 0.4
        scaleX: 0.08
        scaleY: 0.4
        scaleZ: 0.08
        mesh: capsule
        skin: {joints: [hip, knee]}
        children:
          - id: toe
            "y": -1.2
            mesh: box
`,
			children: []string{"toe"},
		},
		{
			name: "animated object",
			objects: `      - id: leg
        x: 0.7
        "y": 0.62
        scaleX: 0.08
        scaleY: 0.4
        scaleZ: 0.08
        mesh: capsule
        skin: {joints: [hip, knee]}
`,
			animate: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := sceneformat.Parse(fmt.Appendf(nil, skinRootLegYAML, tc.objects))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			leg, knee := built.Objects["leg"], built.Objects["knee"]
			kneeRest := knee.Local
			kneeRest.Rot = math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, 0.7)
			knee.SetLocal(kneeRest)
			legRest := leg.Local
			var skin *scenemodel.Skin
			for _, s := range built.Skins {
				if s.Object == "leg" {
					skin = s
				}
			}
			if skin == nil || !skin.WorldSpace {
				t.Fatalf("leg skin = %+v, want a WorldSpace envelope skin", skin)
			}
			wantRest := skin.JointMatrices(nil, nil)

			// The clip moves and turns the leg itself and bends the knee further; its keys at 0 and 2 s are the rest pose.
			legPosed, kneePosed := legRest, kneeRest
			legPosed.Pos = legPosed.Pos.Add(math3d.Vec3{X: 0.5, Z: -0.3})
			legPosed.Rot = math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.6)
			kneePosed.Rot = math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, 1.2)
			var opts scenemodel.ExportOptions
			var wantPosed []math3d.Mat4
			if tc.animate {
				opts.Animations = []scenemodel.GLBAnimation{{
					Name:  "step",
					Times: []float32{0, 1, 2},
					Channels: []scenemodel.GLBChannel{
						{Node: leg, Path: scenemodel.GLBPathTranslation, Translations: []math3d.Vec3{legRest.Pos, legPosed.Pos, legRest.Pos}},
						{Node: leg, Path: scenemodel.GLBPathRotation, Rotations: []math3d.Quat{legRest.Rot, legPosed.Rot, legRest.Rot}},
						{NodeName: "knee", Path: scenemodel.GLBPathRotation, Rotations: []math3d.Quat{kneeRest.Rot, kneePosed.Rot, kneeRest.Rot}},
					},
				}}
				leg.SetLocal(legPosed)
				knee.SetLocal(kneePosed)
				wantPosed = skin.JointMatrices(nil, nil)
				leg.SetLocal(legRest)
				knee.SetLocal(kneeRest)
			}

			data := exportBytes(t, built, opts)
			loaded, err := gltf.Load(data, nil)
			if err != nil {
				t.Fatalf("gltf.Load: %v", err)
			}
			roots := loaded.Scenes[loaded.Scene].Roots
			rawNodes := parseExportedGLBJSON(t, data)["nodes"].([]any)

			meshNode, legNode := -1, -1
			for i, n := range loaded.Nodes {
				switch {
				case n.Skin >= 0:
					if meshNode >= 0 {
						t.Fatalf("nodes %d and %d both carry a skin", meshNode, i)
					}
					meshNode = i
				case n.Name == "leg":
					legNode = i
				}
			}
			if meshNode < 0 || legNode < 0 {
				t.Fatalf("skinned node %d, leg node %d, want both", meshNode, legNode)
			}
			mn := loaded.Nodes[meshNode]
			if mn.Name != "leg_mesh" || mn.Mesh < 0 || mn.Parent != -1 || len(mn.Children) != 0 || !slices.Contains(roots, meshNode) {
				t.Fatalf("skinned node %+v (roots %v), want leg_mesh carrying the mesh as a childless scene root", mn, roots)
			}
			for _, key := range []string{"translation", "rotation", "scale", "matrix"} {
				if _, ok := rawNodes[meshNode].(map[string]any)[key]; ok {
					t.Fatalf("skinned node writes %s: %+v", key, rawNodes[meshNode])
				}
			}
			for _, a := range loaded.Animations {
				for _, ch := range a.Channels {
					if ch.TargetNode == meshNode {
						t.Fatalf("animation %q targets the skinned node", a.Name)
					}
				}
			}

			// The leg keeps its own node, transform, parent and children, without the mesh.
			ln := loaded.Nodes[legNode]
			if ln.Mesh >= 0 || ln.Skin >= 0 {
				t.Fatalf("leg node keeps mesh %d skin %d, want neither", ln.Mesh, ln.Skin)
			}
			assertExportTransformNear(t, "leg node", math3d.Transform{Pos: ln.Translation, Rot: ln.Rotation, Scale: ln.Scale}, legRest, 1e-6)
			if tc.parent != "" && (ln.Parent < 0 || loaded.Nodes[ln.Parent].Name != tc.parent) {
				t.Fatalf("leg node parent = %d, want %s", ln.Parent, tc.parent)
			}
			var childNames []string
			for _, c := range ln.Children {
				childNames = append(childNames, loaded.Nodes[c].Name)
			}
			if !slices.Equal(childNames, tc.children) {
				t.Fatalf("leg node children = %v, want %v", childNames, tc.children)
			}

			assertSkinnedNodeEvaluations(t, "rest", loaded, nil, meshNode, wantRest)
			if !tc.animate {
				return
			}
			legTargets := 0
			for _, ch := range loaded.Animations[0].Channels {
				if ch.TargetNode == legNode {
					legTargets++
				}
			}
			if legTargets != 2 {
				t.Fatalf("leg node has %d animation channels, want 2", legTargets)
			}
			player, err := anim3d.NewPlayer(loaded)
			if err != nil {
				t.Fatalf("anim3d.NewPlayer: %v", err)
			}
			if err := player.PlayByName("step"); err != nil {
				t.Fatalf("PlayByName: %v", err)
			}
			for _, at := range []struct {
				time time.Duration
				want []math3d.Mat4
			}{{0, wantRest}, {time.Second, wantPosed}} {
				player.Seek(at.time)
				pose := player.Pose()
				assertSkinnedNodeEvaluations(t, fmt.Sprintf("clip at %v", at.time), loaded, &pose, meshNode, at.want)
			}
		})
	}
}

// TestExportGLBGLTFSkinMeshOnIdentityRoot exports RiggedSimple placed by a transformed scene object, with its skinned Cylinder node as a leaf, animated, and with a child, and checks that the mesh sits on an identity scene root named Cylinder that no channel targets, while a Cylinder node with children or channels keeps them on Cylinder_transform (#3733).
func TestExportGLBGLTFSkinMeshOnIdentityRoot(t *testing.T) {
	for _, tc := range []string{"placed model", "animated mesh node", "mesh node with child"} {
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

			var opts scenemodel.ExportOptions
			var wantPosed []math3d.Mat4
			wantTransformNode := tc != "placed model"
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
			}

			data := exportBytes(t, built, opts)
			loaded, err := gltf.Load(data, nil)
			if err != nil {
				t.Fatalf("gltf.Load: %v", err)
			}
			roots := loaded.Scenes[loaded.Scene].Roots
			rawNodes := parseExportedGLBJSON(t, data)["nodes"].([]any)
			meshNode, transformNode := -1, -1
			for i, n := range loaded.Nodes {
				switch n.Name {
				case "Cylinder":
					if meshNode >= 0 {
						t.Fatalf("nodes %d and %d are both named Cylinder", meshNode, i)
					}
					meshNode = i
				case "Cylinder_transform":
					transformNode = i
				}
			}
			if meshNode < 0 {
				t.Fatal("no node named Cylinder")
			}
			mn := loaded.Nodes[meshNode]
			if mn.Skin < 0 || mn.Mesh < 0 || mn.Parent != -1 || len(mn.Children) != 0 || !slices.Contains(roots, meshNode) {
				t.Fatalf("Cylinder node %+v (roots %v), want the skinned mesh as a childless scene root", mn, roots)
			}
			for _, key := range []string{"translation", "rotation", "scale", "matrix"} {
				if _, ok := rawNodes[meshNode].(map[string]any)[key]; ok {
					t.Fatalf("skinned node writes %s: %+v", key, rawNodes[meshNode])
				}
			}
			for i, n := range loaded.Nodes {
				if n.Skin >= 0 && i != meshNode {
					t.Fatalf("node %q also carries a skin", n.Name)
				}
			}
			for _, a := range loaded.Animations {
				for _, ch := range a.Channels {
					if ch.TargetNode == meshNode {
						t.Fatalf("animation %q targets the skinned node", a.Name)
					}
				}
			}
			if (transformNode >= 0) != wantTransformNode {
				t.Fatalf("Cylinder_transform node = %d, want one: %v", transformNode, wantTransformNode)
			}
			if wantTransformNode {
				tn := loaded.Nodes[transformNode]
				if tn.Mesh >= 0 || tn.Skin >= 0 || tn.Parent < 0 || loaded.Nodes[tn.Parent].Name != "Armature" {
					t.Fatalf("Cylinder_transform = %+v, want a meshless node under Armature", tn)
				}
				assertExportTransformNear(t, "Cylinder_transform", math3d.Transform{Pos: tn.Translation, Rot: tn.Rotation, Scale: tn.Scale}, cylRest, 1e-6)
				var childNames []string
				for _, c := range tn.Children {
					childNames = append(childNames, loaded.Nodes[c].Name)
				}
				if !slices.Equal(childNames, wantChildren) {
					t.Fatalf("Cylinder_transform children = %v, want %v", childNames, wantChildren)
				}
			}

			assertSkinnedNodeEvaluations(t, "rest", loaded, nil, meshNode, wantRest)
			if wantPosed == nil {
				return
			}
			targets := 0
			for _, ch := range loaded.Animations[0].Channels {
				if ch.TargetNode == transformNode {
					targets++
				}
			}
			if targets != 2 {
				t.Fatalf("Cylinder_transform has %d animation channels, want 2", targets)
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
				assertSkinnedNodeEvaluations(t, fmt.Sprintf("clip at %v", at.time), loaded, &pose, meshNode, at.want)
			}
		})
	}
}

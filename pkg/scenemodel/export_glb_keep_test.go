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

// buildKeepScene parses and builds sceneYAML on a fresh scene.
func buildKeepScene(t *testing.T, sceneYAML string) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// exportAndLoad exports b with opts and loads the GLB back.
func exportAndLoad(t *testing.T, b *scenemodel.Built, opts scenemodel.ExportOptions) (*gltf.Document, []byte) {
	t.Helper()
	data := exportBytes(t, b, opts)
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	return doc, data
}

// gltfNodeByName returns the index of the node named name, or -1.
func gltfNodeByName(doc *gltf.Document, name string) int {
	return slices.IndexFunc(doc.Nodes, func(n gltf.Node) bool { return n.Name == name })
}

// gltfNodeNames returns the names of doc's nodes in index order.
func gltfNodeNames(doc *gltf.Document) []string {
	names := make([]string, len(doc.Nodes))
	for i, n := range doc.Nodes {
		names[i] = n.Name
	}
	return names
}

// assertKeptNode checks that doc holds a node named name, without a mesh, under the node named parent (a scene root when parent is empty), at translation want.
func assertKeptNode(t *testing.T, label string, doc *gltf.Document, name, parent string, want math3d.Vec3) {
	t.Helper()
	i := gltfNodeByName(doc, name)
	if i < 0 {
		t.Fatalf("%s: no node %q in %v", label, name, gltfNodeNames(doc))
	}
	n := doc.Nodes[i]
	if n.Mesh >= 0 {
		t.Fatalf("%s: node %q has mesh %d, want none", label, name, n.Mesh)
	}
	gotParent := ""
	if n.Parent >= 0 {
		gotParent = doc.Nodes[n.Parent].Name
	}
	if gotParent != parent {
		t.Fatalf("%s: node %q parent = %q, want %q", label, name, gotParent, parent)
	}
	assertExportVec3Near(t, label+" "+name+" translation", n.Translation, want, 1e-5)
}

const keepSocketSceneYAML = `version: 4
layers:
  - name: main
    objects:
      - id: body
        mesh: box
        children:
          - id: weapon_socket
            x: 0.5
            "y": 1.25
      - id: rig
        x: 3
        children:
          - id: vfx_anchor
            posZ: -2
      - id: unused_empty
        x: 7
      - id: hidden_socket
        visible: false
        "y": 4
`

// TestExportGLBKeepNodes exports empty socket nodes, which ExportGLB prunes by default, through ExportOptions.KeepNodes, with their names, parents and transforms, and checks that a KeepNodes that keeps nothing leaves the output byte-identical (#4082).
func TestExportGLBKeepNodes(t *testing.T) {
	built := buildKeepScene(t, keepSocketSceneYAML)

	plain, plainBytes := exportAndLoad(t, built, scenemodel.ExportOptions{})
	if got := gltfNodeNames(plain); !slices.Equal(got, []string{"body"}) {
		t.Fatalf("default nodes = %v, want [body]", got)
	}

	sockets := func(n *scene3d.Node) bool {
		return n.Name == "weapon_socket" || n.Name == "vfx_anchor" || n.Name == "hidden_socket"
	}
	var report scenemodel.ExportReport
	kept, keptBytes := exportAndLoad(t, built, scenemodel.ExportOptions{KeepNodes: sockets, Report: &report})
	if got, want := gltfNodeNames(kept), []string{"body", "weapon_socket", "rig", "vfx_anchor"}; !slices.Equal(got, want) {
		t.Fatalf("KeepNodes nodes = %v, want %v", got, want)
	}
	if report.Nodes != 4 {
		t.Fatalf("report.Nodes = %d, want 4", report.Nodes)
	}
	assertKeptNode(t, "KeepNodes", kept, "weapon_socket", "body", math3d.Vec3{X: 0.5, Y: 1.25})
	assertKeptNode(t, "KeepNodes", kept, "rig", "", math3d.Vec3{X: 3})
	assertKeptNode(t, "KeepNodes", kept, "vfx_anchor", "rig", math3d.Vec3{Z: -2})
	if body := kept.Nodes[gltfNodeByName(kept, "body")]; body.Mesh < 0 {
		t.Fatal("body lost its mesh")
	}
	if !slices.Equal(kept.Scenes[0].Roots, []int{gltfNodeByName(kept, "body"), gltfNodeByName(kept, "rig")}) {
		t.Fatalf("scene roots = %v, want [body rig]", kept.Scenes[0].Roots)
	}
	if again := exportBytes(t, built, scenemodel.ExportOptions{KeepNodes: sockets}); !bytes.Equal(again, keptBytes) {
		t.Fatal("KeepNodes export is not deterministic")
	}

	hidden, _ := exportAndLoad(t, built, scenemodel.ExportOptions{KeepNodes: sockets, IncludeHidden: true})
	assertKeptNode(t, "KeepNodes with IncludeHidden", hidden, "hidden_socket", "", math3d.Vec3{Y: 4})

	flat, _ := exportAndLoad(t, built, scenemodel.ExportOptions{KeepNodes: sockets, Flatten: true})
	if got, want := gltfNodeNames(flat), []string{"body", "weapon_socket", "vfx_anchor"}; !slices.Equal(got, want) {
		t.Fatalf("flattened KeepNodes nodes = %v, want %v", got, want)
	}
	assertKeptNode(t, "flattened KeepNodes", flat, "vfx_anchor", "", math3d.Vec3{X: 3, Z: -2})

	calls := map[string]int{}
	none := exportBytes(t, built, scenemodel.ExportOptions{KeepNodes: func(n *scene3d.Node) bool {
		calls[n.Name]++
		return false
	}})
	if !bytes.Equal(none, plainBytes) {
		t.Fatal("a KeepNodes that keeps nothing changed the output")
	}
	wantCalls := map[string]int{"body": 1, "weapon_socket": 1, "rig": 1, "vfx_anchor": 1, "unused_empty": 1}
	if len(calls) != len(wantCalls) {
		t.Fatalf("KeepNodes calls = %v, want %v", calls, wantCalls)
	}
	for name, n := range wantCalls {
		if calls[name] != n {
			t.Fatalf("KeepNodes calls = %v, want %v", calls, wantCalls)
		}
	}

	if all := exportBytes(t, built, scenemodel.ExportOptions{KeepNodes: func(n *scene3d.Node) bool { return n.Name == "body" }}); !bytes.Equal(all, plainBytes) {
		t.Fatal("keeping a node that draws changed the output")
	}
}

// keepSkeletonSceneYAML is a five-node leg skeleton (hip > knee > ankle > toe, and a heel socket on the ankle) whose envelope skin uses only the hip and knee, as a skeleton LOD that dropped the foot would.
const keepSkeletonSceneYAML = `version: 4
layers:
  - name: main
    objects:
      - id: hip
        "y": 1
        children:
          - id: knee
            "y": -0.4
            children:
              - id: ankle
                "y": -0.4
                children:
                  - id: toe
                    posZ: 0.15
                  - id: heel_socket
                    posZ: -0.05
      - id: leg
        "y": 0.6
        scaleX: 0.08
        scaleY: 0.4
        scaleZ: 0.08
        mesh: capsule
        skin: {joints: [hip, knee]}
      - id: prop_empty
        x: 2
`

// TestExportGLBKeepSkeleton exports a skin whose joints are a subset of its skeleton with ExportOptions.KeepSkeleton, and checks that the whole skeleton hierarchy is written while the skin lists only the subset (#4082).
func TestExportGLBKeepSkeleton(t *testing.T) {
	built := buildKeepScene(t, keepSkeletonSceneYAML)

	plain, plainBytes := exportAndLoad(t, built, scenemodel.ExportOptions{})
	for _, pruned := range []string{"ankle", "toe", "heel_socket", "prop_empty"} {
		if gltfNodeByName(plain, pruned) >= 0 {
			t.Fatalf("default export kept %q: %v", pruned, gltfNodeNames(plain))
		}
	}

	kept, _ := exportAndLoad(t, built, scenemodel.ExportOptions{KeepSkeleton: true})
	assertKeptNode(t, "KeepSkeleton", kept, "hip", "", math3d.Vec3{Y: 1})
	assertKeptNode(t, "KeepSkeleton", kept, "knee", "hip", math3d.Vec3{Y: -0.4})
	assertKeptNode(t, "KeepSkeleton", kept, "ankle", "knee", math3d.Vec3{Y: -0.4})
	assertKeptNode(t, "KeepSkeleton", kept, "toe", "ankle", math3d.Vec3{Z: 0.15})
	assertKeptNode(t, "KeepSkeleton", kept, "heel_socket", "ankle", math3d.Vec3{Z: -0.05})
	if gltfNodeByName(kept, "prop_empty") >= 0 {
		t.Fatalf("KeepSkeleton kept a node outside the skeleton: %v", gltfNodeNames(kept))
	}
	if len(kept.Skins) != 1 {
		t.Fatalf("len(Skins) = %d, want 1", len(kept.Skins))
	}
	var joints []string
	for _, j := range kept.Skins[0].Joints {
		joints = append(joints, kept.Nodes[j].Name)
	}
	if !slices.Equal(joints, []string{"hip", "knee"}) {
		t.Fatalf("skin joints = %v, want [hip knee]", joints)
	}
	if kept.Skins[0].Skeleton != gltfNodeByName(kept, "hip") {
		t.Fatalf("skin skeleton = %d, want hip", kept.Skins[0].Skeleton)
	}
	plainMesh := plain.Nodes[gltfNodeByName(plain, "leg")]
	keptMesh := kept.Nodes[gltfNodeByName(kept, "leg")]
	if plainMesh.Mesh < 0 || keptMesh.Mesh < 0 || keptMesh.Skin < 0 || keptMesh.Parent != plainMesh.Parent {
		t.Fatalf("skinned leg moved: default %+v, KeepSkeleton %+v", plainMesh, keptMesh)
	}

	// Hiding the foot drops it from the skeleton unless IncludeHidden is set, while the joints stay.
	built.Objects["ankle"].SetVisible(false)
	hidden, _ := exportAndLoad(t, built, scenemodel.ExportOptions{KeepSkeleton: true})
	if gltfNodeByName(hidden, "ankle") >= 0 || gltfNodeByName(hidden, "knee") < 0 {
		t.Fatalf("KeepSkeleton with a hidden ankle = %v, want hip and knee without the foot", gltfNodeNames(hidden))
	}
	withHidden, _ := exportAndLoad(t, built, scenemodel.ExportOptions{KeepSkeleton: true, IncludeHidden: true})
	assertKeptNode(t, "KeepSkeleton with IncludeHidden", withHidden, "toe", "ankle", math3d.Vec3{Z: 0.15})
	built.Objects["ankle"].SetVisible(true)

	if again := exportBytes(t, built, scenemodel.ExportOptions{}); !bytes.Equal(again, plainBytes) {
		t.Fatal("default export changed after KeepSkeleton exports")
	}
}

// TestExportGLBKeepSkeletonWithoutCommonJoint keeps a skin's skeleton when its joints are sibling objects of one layer: the layer is no skeleton, so each joint's subtree is kept and other objects of the layer are not (#4082).
func TestExportGLBKeepSkeletonWithoutCommonJoint(t *testing.T) {
	built := buildKeepScene(t, `version: 4
layers:
  - name: main
    objects:
      - id: arm_l
        x: -1
        children: [{id: hand_l, "y": -0.5}]
      - id: arm_r
        x: 1
        children: [{id: hand_r, "y": -0.5}]
      - id: torso
        "y": 0.5
        mesh: box
        skin: {joints: [arm_l, arm_r]}
      - id: prop_empty
        x: 4
`)
	kept, _ := exportAndLoad(t, built, scenemodel.ExportOptions{KeepSkeleton: true})
	assertKeptNode(t, "KeepSkeleton", kept, "hand_l", "arm_l", math3d.Vec3{Y: -0.5})
	assertKeptNode(t, "KeepSkeleton", kept, "hand_r", "arm_r", math3d.Vec3{Y: -0.5})
	if gltfNodeByName(kept, "prop_empty") >= 0 || gltfNodeByName(kept, "main") >= 0 {
		t.Fatalf("KeepSkeleton kept the layer or a node outside the skeleton: %v", gltfNodeNames(kept))
	}

	skeletonFree := buildKeepScene(t, `version: 4
layers:
  - name: main
    objects:
      - id: box
        mesh: box
`)
	if !bytes.Equal(exportBytes(t, skeletonFree, scenemodel.ExportOptions{KeepSkeleton: true}), exportBytes(t, skeletonFree, scenemodel.ExportOptions{})) {
		t.Fatal("KeepSkeleton changed a scene without skins")
	}
}

// TestExportGLBKeepSkeletonGLTFModel keeps a non-joint bone below RiggedSimple's two-joint skin, as a glTF skeleton LOD that dropped the bone would leave it, and checks that the skinned Cylinder still leaves the hierarchy as an identity root (#4082).
func TestExportGLBKeepSkeletonGLTFModel(t *testing.T) {
	built := buildSkinned(t)
	tip := scene3d.NewNode("Bone.002")
	tip.SetPosition(math3d.Vec3{Y: 0.5})
	if err := joint(t, built, "man", "Bone.001").AddChild(tip); err != nil {
		t.Fatal(err)
	}

	plain, _ := exportAndLoad(t, built, scenemodel.ExportOptions{})
	if gltfNodeByName(plain, "Bone.002") >= 0 {
		t.Fatalf("default export kept Bone.002: %v", gltfNodeNames(plain))
	}
	kept, _ := exportAndLoad(t, built, scenemodel.ExportOptions{KeepSkeleton: true})
	assertKeptNode(t, "KeepSkeleton", kept, "Bone.002", "Bone.001", math3d.Vec3{Y: 0.5})
	if gltfNodeByName(kept, "Cylinder_transform") >= 0 {
		t.Fatalf("KeepSkeleton split the skinned Cylinder: %v", gltfNodeNames(kept))
	}
	cyl := kept.Nodes[gltfNodeByName(kept, "Cylinder")]
	if cyl.Mesh < 0 || cyl.Skin < 0 || cyl.Parent != -1 {
		t.Fatalf("Cylinder = %+v, want the skinned mesh as a scene root", cyl)
	}
	var joints []string
	for _, j := range kept.Skins[0].Joints {
		joints = append(joints, kept.Nodes[j].Name)
	}
	if !slices.Equal(joints, []string{"Bone", "Bone.001"}) {
		t.Fatalf("skin joints = %v, want [Bone Bone.001]", joints)
	}
	if got, want := len(kept.Nodes), len(plain.Nodes)+1; got != want {
		t.Fatalf("KeepSkeleton wrote %d nodes %v, want %d (the default ones and Bone.002)", got, gltfNodeNames(kept), want)
	}
}

// TestExportGLBKeepSkeletonStaysInsideBuilt exports a Built holding only a skinned drawable whose joints share the scene's layer node as their nearest common ancestor: that node lies above the export root, so only the joints' subtrees are kept and the layer's other nodes are not (#4082).
func TestExportGLBKeepSkeletonStaysInsideBuilt(t *testing.T) {
	full := buildKeepScene(t, `version: 4
layers:
  - name: main
    objects:
      - id: arm_l
        x: -1
        children: [{id: hand_l, "y": -0.5}]
      - id: arm_r
        x: 1
      - id: torso
        mesh: box
        skin: {joints: [arm_l, arm_r]}
      - id: prop_empty
        x: 4
`)
	i := slices.IndexFunc(full.Drawables, func(d *scenemodel.Drawable) bool { return d.Object == "torso" })
	if i < 0 {
		t.Fatal("no torso drawable")
	}
	built := &scenemodel.Built{Drawables: []*scenemodel.Drawable{full.Drawables[i]}}
	kept, _ := exportAndLoad(t, built, scenemodel.ExportOptions{KeepSkeleton: true})
	assertKeptNode(t, "KeepSkeleton", kept, "hand_l", "arm_l", math3d.Vec3{Y: -0.5})
	if gltfNodeByName(kept, "prop_empty") >= 0 || gltfNodeByName(kept, "main") >= 0 {
		t.Fatalf("KeepSkeleton kept a node outside the skin's joints: %v", gltfNodeNames(kept))
	}
}

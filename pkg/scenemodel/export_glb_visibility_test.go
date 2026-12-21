package scenemodel_test

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// visibilitySceneYAML holds a visible piece, a hidden cap whose children are one hidden and one visible box, a disabled object, and a hidden layer.
const visibilitySceneYAML = `version: 2
layers:
  - name: level
    objects:
      - id: body
        mesh: box
      - id: cap
        visible: false
        mesh: sphere
        children:
          - id: cap_inner
            "y": 1
            visible: false
            mesh: box
          - id: cap_rim
            "y": 2
            mesh: box
      - id: off
        x: 2
        mesh: cylinder
  - name: spare
    visible: false
    objects:
      - id: spare_arm
        x: 4
        mesh: plane
`

// buildVisibilityScene builds visibilitySceneYAML with "off" disabled and, when extras is set, extras attached to body and cap_inner.
func buildVisibilityScene(t *testing.T, extras bool) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(visibilitySceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	built.Objects["off"].SetEnabled(false)
	if extras {
		built.Objects["body"].SetAttachment(scenemodel.ExtrasAttachmentKey, json.RawMessage(`{"role":"piece"}`))
		built.Objects["cap_inner"].SetAttachment(scenemodel.ExtrasAttachmentKey, json.RawMessage(`{"role":"cap","cut":"elbow"}`))
	}
	return built
}

// nodeStates returns name -> Hidden and name -> extras of every node in doc.
func nodeStates(doc *gltf.Document) (map[string]bool, map[string]string) {
	hidden := make(map[string]bool, len(doc.Nodes))
	extras := make(map[string]string, len(doc.Nodes))
	for _, n := range doc.Nodes {
		hidden[n.Name] = n.Hidden
		if len(n.Extras) > 0 {
			extras[n.Name] = string(n.Extras)
		}
	}
	return hidden, extras
}

func assertNodeStates(t *testing.T, label string, doc *gltf.Document, wantHidden map[string]bool, wantExtras map[string]string) {
	t.Helper()
	hidden, extras := nodeStates(doc)
	for name, want := range wantHidden {
		got, ok := hidden[name]
		if !ok {
			t.Errorf("%s: no node %q (nodes %v)", label, name, hidden)
			continue
		}
		if got != want {
			t.Errorf("%s: node %q Hidden = %v, want %v", label, name, got, want)
		}
	}
	for name := range hidden {
		if _, ok := wantHidden[name]; !ok {
			t.Errorf("%s: unexpected node %q", label, name)
		}
	}
	for name, want := range wantExtras {
		if extras[name] != want {
			t.Errorf("%s: node %q extras = %q, want %q", label, name, extras[name], want)
		}
	}
	for name, got := range extras {
		if _, ok := wantExtras[name]; !ok {
			t.Errorf("%s: node %q has unexpected extras %s", label, name, got)
		}
	}
}

// TestExportGLBNodeVisibilityAndExtrasRoundTrip verifies that NodeVisibility writes hidden nodes with KHR_node_visibility, NodeExtras writes the extras attachment, and that loading and building the file restores both, with a hidden node shown again at run time drawing (#4146).
func TestExportGLBNodeVisibilityAndExtrasRoundTrip(t *testing.T) {
	built := buildVisibilityScene(t, true)
	opts := scenemodel.ExportOptions{NodeVisibility: true, NodeExtras: true}
	data := exportBytes(t, built, opts)
	if !bytes.Equal(data, exportBytes(t, built, opts)) {
		t.Fatal("ExportGLB with NodeVisibility and NodeExtras is not deterministic")
	}
	used, _ := parseExportedGLBJSON(t, data)["extensionsUsed"].([]any)
	if !slices.Contains(used, any(gltf.ExtNodeVisibility)) {
		t.Fatalf("extensionsUsed = %v, want %s", used, gltf.ExtNodeVisibility)
	}

	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	wantExtras := map[string]string{"body": `{"role":"piece"}`, "cap_inner": `{"role":"cap","cut":"elbow"}`}
	// cap_rim is visible under its hidden parent, and spare_arm becomes a root when its identity layer collapses, so it carries the layer's hidden state.
	assertNodeStates(t, "hierarchical", loaded, map[string]bool{"body": false, "cap": true, "cap_inner": true, "cap_rim": false, "spare_arm": true}, wantExtras)

	rtDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
			{ID: "m", Model: "exported.glb"},
			{ID: "inner", X: 8, Model: "exported.glb", ModelNode: "cap_inner"},
		}}},
	}
	rt, err := scenemodel.Build(rtDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"exported.glb": {Data: data}}))
	if err != nil {
		t.Fatalf("Build exported GLB: %v", err)
	}
	for name, want := range map[string]bool{"body": true, "cap": false, "cap_inner": false, "cap_rim": true, "spare_arm": false} {
		if got := joint(t, rt, "m", name).Visible; got != want {
			t.Errorf("rebuilt node %q Visible = %v, want %v", name, got, want)
		}
	}
	for name, want := range wantExtras {
		got, ok := scene3d.AttachmentAs[json.RawMessage](joint(t, rt, "m", name), scenemodel.ExtrasAttachmentKey)
		if !ok || string(got) != want {
			t.Errorf("rebuilt node %q extras = %q (%v), want %q", name, got, ok, want)
		}
	}
	if _, ok := joint(t, rt, "m", "cap").Attachment(scenemodel.ExtrasAttachmentKey); ok {
		t.Error("rebuilt node cap has an extras attachment, want none")
	}
	// A modelNode selection is drawn on the object's own node, which keeps the object's visibility and takes the node's extras.
	if inner := rt.Objects["inner"]; !inner.Visible {
		t.Error("modelNode object inner is hidden, want the object's own visibility")
	} else if got, _ := scene3d.AttachmentAs[json.RawMessage](inner, scenemodel.ExtrasAttachmentKey); string(got) != wantExtras["cap_inner"] {
		t.Errorf("modelNode object inner extras = %q, want %q", got, wantExtras["cap_inner"])
	}

	// m draws body and inner draws cap_inner; showing cap draws it and cap_rim, while cap_inner keeps its own hidden state.
	if got := len(rt.AppendDrawItems(nil)); got != 2 {
		t.Fatalf("draw items before showing cap = %d, want 2", got)
	}
	joint(t, rt, "m", "cap").SetVisible(true)
	if got := len(rt.AppendDrawItems(nil)); got != 4 {
		t.Fatalf("draw items after showing cap = %d, want 4", got)
	}
	joint(t, rt, "m", "cap").SetVisible(false)

	// Exporting the rebuilt scene again writes the same states under the model's object node.
	again, err := gltf.Load(exportBytes(t, rt, opts), nil)
	if err != nil {
		t.Fatalf("gltf.Load re-export: %v", err)
	}
	assertNodeStates(t, "re-export", again, map[string]bool{"m": false, "body": false, "cap": true, "cap_inner": true, "cap_rim": false, "spare_arm": true, "inner": false}, map[string]string{
		"body": wantExtras["body"], "cap_inner": wantExtras["cap_inner"], "inner": wantExtras["cap_inner"],
	})
}

// TestExportGLBNodeVisibilityModes verifies the hidden markers with Flatten and IncludeHidden, and that exports without the new options do not change when nodes carry extras.
func TestExportGLBNodeVisibilityModes(t *testing.T) {
	built := buildVisibilityScene(t, true)

	flat, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{NodeVisibility: true, Flatten: true}), nil)
	if err != nil {
		t.Fatalf("gltf.Load flattened: %v", err)
	}
	// Every flattened node is a root, so each is marked when it or any ancestor is hidden.
	assertNodeStates(t, "flatten", flat, map[string]bool{"body": false, "cap": true, "cap_inner": true, "cap_rim": true, "spare_arm": true}, nil)

	all, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{NodeVisibility: true, IncludeHidden: true}), nil)
	if err != nil {
		t.Fatalf("gltf.Load IncludeHidden: %v", err)
	}
	assertNodeStates(t, "include hidden", all, map[string]bool{"body": false, "cap": true, "cap_inner": true, "cap_rim": false, "off": true, "spare_arm": true}, nil)

	plain := buildVisibilityScene(t, false)
	for _, opts := range []scenemodel.ExportOptions{{}, {IncludeHidden: true}, {Flatten: true}} {
		got := exportBytes(t, built, opts)
		if !bytes.Equal(got, exportBytes(t, plain, opts)) {
			t.Errorf("export with %+v changes when nodes carry extras", opts)
		}
		if bytes.Contains(got, []byte(gltf.ExtNodeVisibility)) || bytes.Contains(got, []byte(`"extras"`)) {
			t.Errorf("export with %+v writes node visibility or extras", opts)
		}
	}
}

func TestExportGLBNodeExtrasErrors(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value any
		want  string
	}{
		{"wrong type", map[string]any{"role": "cap"}, "not json.RawMessage"},
		{"invalid JSON", json.RawMessage(`{"role":`), "not valid JSON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built := buildVisibilityScene(t, false)
			built.Objects["body"].SetAttachment(scenemodel.ExtrasAttachmentKey, tc.value)
			var buf bytes.Buffer
			if err := scenemodel.ExportGLB(built, &buf, scenemodel.ExportOptions{}); err != nil {
				t.Fatalf("ExportGLB without NodeExtras: %v", err)
			}
			err := scenemodel.ExportGLB(built, &buf, scenemodel.ExportOptions{NodeExtras: true})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ExportGLB error = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestExportGLBNodeVisibilitySkinnedSplit verifies that a glTF-sourced skinned node split into a mesh root and a "_transform" node marks both hidden and keeps its extras on the mesh root, which carries the source name.
func TestExportGLBNodeVisibilitySkinnedSplit(t *testing.T) {
	built := buildSkinned(t)
	cyl := joint(t, built, "man", "Cylinder")
	cyl.SetVisible(false)
	cyl.SetAttachment(scenemodel.ExtrasAttachmentKey, json.RawMessage(`{"role":"limb"}`))
	pos := cyl.Local.Pos
	opts := scenemodel.ExportOptions{
		NodeVisibility: true,
		NodeExtras:     true,
		Animations: []scenemodel.GLBAnimation{{
			Name:     "hold",
			Times:    []float32{0, 1},
			Channels: []scenemodel.GLBChannel{{Node: cyl, Path: scenemodel.GLBPathTranslation, Translations: []math3d.Vec3{pos, pos}}},
		}},
	}
	loaded, err := gltf.Load(exportBytes(t, built, opts), nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	hidden, extras := nodeStates(loaded)
	if !hidden["Cylinder"] || !hidden["Cylinder_transform"] {
		t.Fatalf("Cylinder hidden = %v, Cylinder_transform hidden = %v, want both hidden (nodes %v)", hidden["Cylinder"], hidden["Cylinder_transform"], hidden)
	}
	if extras["Cylinder"] != `{"role":"limb"}` || extras["Cylinder_transform"] != "" {
		t.Fatalf("extras = %v, want {\"role\":\"limb\"} on Cylinder only", extras)
	}
	for _, name := range []string{"Bone", "Bone.001"} {
		if hidden[name] {
			t.Errorf("joint %q is hidden, want visible", name)
		}
	}
}

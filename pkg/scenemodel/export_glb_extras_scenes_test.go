package scenemodel_test

import (
	"bytes"
	"encoding/json"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// resourceExtrasSceneYAML holds an envelope-skinned body, a crate, a directional light and a camera.
const resourceExtrasSceneYAML = `version: 4
layers:
  - name: main
    objects:
      - id: hip
        "y": 1
        children: [{id: knee, "y": -0.38}]
      - id: body
        mesh: capsule
        skin: {joints: [hip, knee]}
      - id: crate
        x: 3
        mesh: box
      - id: sun
        "y": 5
        light: {kind: directional, intensity: 2}
      - id: cam
        z: 6
        camera: {projection: perspective, fov: 50}
`

// buildResourceExtrasScene builds resourceExtrasSceneYAML with the crate drawing its own material at depth layer 1 and, when extras is set, extras on the crate's material and mesh, the body's mesh, the camera, the light and the skin.
func buildResourceExtrasScene(t *testing.T, extras bool) *scenemodel.Built {
	t.Helper()
	built := buildKeepScene(t, resourceExtrasSceneYAML)
	var crate, body *scenemodel.Drawable
	for _, d := range built.Drawables {
		switch d.Object {
		case "crate":
			crate = d
		case "body":
			body = d
		}
	}
	if crate == nil || body == nil || len(built.Cameras) != 1 || len(built.Lights) != 1 || len(built.Skins) != 1 {
		t.Fatalf("scene: crate %v body %v, %d cameras, %d lights, %d skins", crate, body, len(built.Cameras), len(built.Lights), len(built.Skins))
	}
	for i := range crate.Parts {
		crate.Parts[i].MaterialID = 1000
		crate.Parts[i].Material.DepthLayer = 1
	}
	if extras {
		for i := range crate.Parts {
			crate.Parts[i].Material.Extras = `{"surface": "wood", "depthLayer": 7}`
		}
		crate.MeshExtras = json.RawMessage(`{"collision":"box"}`)
		body.MeshExtras = json.RawMessage(`["cloth"]`)
		built.Cameras[0].Extras = `{"shot":"wide"}`
		built.Lights[0].Extras = `{"bake":true}`
		built.Skins[0].Extras = json.RawMessage(`{"rig":"biped"}`)
	}
	return built
}

// resourceExtrasClip moves the crate for a second with a footstep event and, when extras is set, extras whose stale nsgo_events the events replace.
func resourceExtrasClip(built *scenemodel.Built, extras bool) scenemodel.GLBAnimation {
	a := scenemodel.GLBAnimation{
		Name:  "bob",
		Times: []float32{0, 1},
		Channels: []scenemodel.GLBChannel{{
			Node:         built.Objects["crate"],
			Path:         scenemodel.GLBPathTranslation,
			Translations: []math3d.Vec3{{X: 3}, {X: 3, Y: 1}},
		}},
		Events: []anim3d.ClipEvent{{Time: 0.5, Name: "step"}},
	}
	if extras {
		a.Extras = json.RawMessage(`{"loop":true,"nsgo_events":"stale"}`)
	}
	return a
}

// compactJSON returns raw compacted, so extras compare without whitespace.
func compactJSON(t *testing.T, raw []byte) string {
	t.Helper()
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		t.Fatalf("compact %q: %v", raw, err)
	}
	return buf.String()
}

// TestExportGLBResourceExtrasRoundTrip verifies that ResourceExtras writes the extras of materials (with depthLayer set over them), meshes, cameras, lights and skins, that GLBAnimation.Extras is written with nsgo_events set over it, that gltf.Load reads every one back, and that without the option and animation extras the bytes equal those of the same scene carrying no extras (#4982).
func TestExportGLBResourceExtrasRoundTrip(t *testing.T) {
	built := buildResourceExtrasScene(t, true)
	opts := scenemodel.ExportOptions{Cameras: true, Lights: true, ResourceExtras: true, Animations: []scenemodel.GLBAnimation{resourceExtrasClip(built, true)}}
	doc, data := exportAndLoad(t, built, opts)
	if !bytes.Equal(data, exportBytes(t, built, opts)) {
		t.Fatal("ExportGLB with ResourceExtras is not deterministic")
	}

	crate := gltfNodeByName(doc, "crate")
	if crate < 0 || doc.Nodes[crate].Mesh < 0 {
		t.Fatalf("no crate mesh node in %v", gltfNodeNames(doc))
	}
	crateMesh := doc.Meshes[doc.Nodes[crate].Mesh]
	if got, want := compactJSON(t, crateMesh.Extras), `{"collision":"box"}`; got != want {
		t.Errorf("crate mesh extras = %s, want %s", got, want)
	}
	mat := doc.Materials[crateMesh.Primitives[0].Material]
	if got, want := compactJSON(t, mat.Extras), `{"depthLayer":1,"surface":"wood"}`; got != want {
		t.Errorf("crate material extras = %s, want %s", got, want)
	}
	if layer, err := mat.DepthLayer(); err != nil || layer != 1 {
		t.Errorf("crate material DepthLayer() = %v, %v, want 1", layer, err)
	}
	for i, m := range doc.Materials {
		if i != crateMesh.Primitives[0].Material && len(m.Extras) > 0 {
			t.Errorf("material %d (%q) has extras %s, want none", i, m.Name, m.Extras)
		}
	}

	var skinned *gltf.Node
	for i := range doc.Nodes {
		if doc.Nodes[i].Skin >= 0 {
			skinned = &doc.Nodes[i]
		}
	}
	if skinned == nil || skinned.Mesh < 0 {
		t.Fatalf("no skinned mesh node in %v", gltfNodeNames(doc))
	}
	if got, want := compactJSON(t, doc.Meshes[skinned.Mesh].Extras), `["cloth"]`; got != want {
		t.Errorf("body mesh extras = %s, want %s", got, want)
	}
	if got, want := compactJSON(t, doc.Skins[skinned.Skin].Extras), `{"rig":"biped"}`; got != want {
		t.Errorf("skin extras = %s, want %s", got, want)
	}
	if len(doc.Cameras) != 1 || compactJSON(t, doc.Cameras[0].Extras) != `{"shot":"wide"}` {
		t.Errorf("cameras = %+v, want one with extras {\"shot\":\"wide\"}", doc.Cameras)
	}
	if len(doc.Lights) != 1 || compactJSON(t, doc.Lights[0].Extras) != `{"bake":true}` {
		t.Errorf("lights = %+v, want one with extras {\"bake\":true}", doc.Lights)
	}
	if len(doc.Animations) != 1 {
		t.Fatalf("%d animations, want 1", len(doc.Animations))
	}
	if got, want := compactJSON(t, doc.Animations[0].Extras), `{"loop":true,"nsgo_events":[{"time":0.5,"name":"step"}]}`; got != want {
		t.Errorf("animation extras = %s, want %s", got, want)
	}
	clip, err := anim3d.ClipFromGLTF(doc, 0)
	if err != nil || len(clip.Events) != 1 || clip.Events[0].Name != "step" {
		t.Errorf("ClipFromGLTF = %+v, %v, want the step event", clip, err)
	}

	// Without the option and animation extras, the extras the Built carries change nothing.
	plain := buildResourceExtrasScene(t, false)
	plainOpts := scenemodel.ExportOptions{Cameras: true, Lights: true, Animations: []scenemodel.GLBAnimation{resourceExtrasClip(plain, false)}}
	unset := opts
	unset.ResourceExtras = false
	unset.Animations = []scenemodel.GLBAnimation{resourceExtrasClip(built, false)}
	if !bytes.Equal(exportBytes(t, built, unset), exportBytes(t, plain, plainOpts)) {
		t.Fatal("ExportGLB without ResourceExtras writes the Built's extras")
	}
}

// TestExportGLBMeshExtrasKeepTargetNamesAndSplitSharing verifies that a morph mesh's extras keep targetNames, which gltf.Mesh.TargetNames reads, and that drawables sharing a mesh write one mesh until their MeshExtras differ (#4982).
func TestExportGLBMeshExtrasKeepTargetNamesAndSplitSharing(t *testing.T) {
	built, d, _ := buildCodeMorphScene(t)
	d.MeshExtras = json.RawMessage(`{"blendshapes":"face"}`)
	doc, _ := exportAndLoad(t, built, scenemodel.ExportOptions{ResourceExtras: true})
	var mesh *gltf.Mesh
	for i := range doc.Meshes {
		var obj map[string]json.RawMessage
		if json.Unmarshal(doc.Meshes[i].Extras, &obj) == nil && string(obj["blendshapes"]) == `"face"` {
			mesh = &doc.Meshes[i]
		}
	}
	if mesh == nil {
		t.Fatal("no mesh with the head's extras")
	}
	if names := mesh.TargetNames(); !slices.Equal(names, d.MorphTargetNames()) {
		t.Fatalf("TargetNames() = %v, want %v", names, d.MorphTargetNames())
	}

	twins := buildKeepScene(t, `version: 2
layers:
  - name: main
    objects:
      - id: a
        mesh: box
      - id: b
        x: 2
        mesh: box
`)
	meshCount := func(opts scenemodel.ExportOptions) int {
		doc, _ := exportAndLoad(t, twins, opts)
		return len(doc.Meshes)
	}
	if n := meshCount(scenemodel.ExportOptions{}); n != 1 {
		t.Fatalf("two boxes export %d meshes, want 1", n)
	}
	for _, d := range twins.Drawables {
		d.MeshExtras = json.RawMessage(`{"tag":"` + d.Object + `"}`)
	}
	if n := meshCount(scenemodel.ExportOptions{}); n != 1 {
		t.Fatalf("two boxes with MeshExtras but no ResourceExtras export %d meshes, want 1", n)
	}
	if n := meshCount(scenemodel.ExportOptions{ResourceExtras: true}); n != 2 {
		t.Fatalf("two boxes with different MeshExtras export %d meshes, want 2", n)
	}
}

// TestExportGLBResourceExtrasErrors verifies that extras that are not valid JSON, or not an object where ExportGLB adds keys, are errors.
func TestExportGLBResourceExtrasErrors(t *testing.T) {
	cases := []struct {
		name string
		set  func(b *scenemodel.Built, a *scenemodel.GLBAnimation)
		want string
	}{
		{"material not JSON", func(b *scenemodel.Built, _ *scenemodel.GLBAnimation) {
			for _, d := range b.Drawables {
				for i := range d.Parts {
					d.Parts[i].Material.Extras = `{"surface":`
				}
			}
		}, "not valid JSON"},
		{"material with depth layer not an object", func(b *scenemodel.Built, _ *scenemodel.GLBAnimation) {
			for _, d := range b.Drawables {
				if d.Object == "crate" {
					d.Parts[0].Material.Extras = `[1]`
				}
			}
		}, "must be a JSON object"},
		{"mesh not JSON", func(b *scenemodel.Built, _ *scenemodel.GLBAnimation) {
			b.Drawables[0].MeshExtras = json.RawMessage(`nope`)
		}, "not valid JSON"},
		{"camera not JSON", func(b *scenemodel.Built, _ *scenemodel.GLBAnimation) {
			b.Cameras[0].Extras = `{`
		}, "not valid JSON"},
		{"light not JSON", func(b *scenemodel.Built, _ *scenemodel.GLBAnimation) {
			b.Lights[0].Extras = `{`
		}, "not valid JSON"},
		{"skin not JSON", func(b *scenemodel.Built, _ *scenemodel.GLBAnimation) {
			b.Skins[0].Extras = json.RawMessage(`{`)
		}, "not valid JSON"},
		{"animation with events not an object", func(_ *scenemodel.Built, a *scenemodel.GLBAnimation) {
			a.Extras = json.RawMessage(`"loop"`)
		}, "must be a JSON object"},
		{"animation not JSON", func(_ *scenemodel.Built, a *scenemodel.GLBAnimation) {
			a.Events = nil
			a.Extras = json.RawMessage(`{`)
		}, "not valid JSON"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			built := buildResourceExtrasScene(t, false)
			anim := resourceExtrasClip(built, false)
			tc.set(built, &anim)
			err := scenemodel.ExportGLB(built, io.Discard, scenemodel.ExportOptions{Cameras: true, Lights: true, ResourceExtras: true, Animations: []scenemodel.GLBAnimation{anim}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ExportGLB error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// twoScenesYAML holds two levels drawing the same box and a sky both levels show.
const twoScenesYAML = `version: 4
layers:
  - name: main
    objects:
      - id: level_a
        children:
          - id: crate_a
            mesh: box
      - id: level_b
        x: 10
        children:
          - id: crate_b
            mesh: box
          - id: ball_b
            "y": 2
            mesh: sphere
      - id: sky
        "y": 20
        mesh: plane
      - id: cam
        z: 8
        camera: {projection: perspective, fov: 60}
`

func twoScenes(built *scenemodel.Built) []scenemodel.GLBScene {
	return []scenemodel.GLBScene{
		{Name: "level_a", Nodes: []*scene3d.Node{built.Objects["level_a"], built.Objects["sky"]}, Extras: json.RawMessage(`{"music":"calm"}`)},
		{Name: "level_b", Nodes: []*scene3d.Node{built.Objects["level_b"], built.Objects["sky"]}},
	}
}

// sceneRootNames returns the names of each scene's root nodes.
func sceneRootNames(doc *gltf.Document) [][]string {
	out := make([][]string, len(doc.Scenes))
	for si, s := range doc.Scenes {
		for _, r := range s.Roots {
			out[si] = append(out[si], doc.Nodes[r].Name)
		}
	}
	return out
}

// TestExportGLBTwoScenes verifies that Scenes writes two glTF scenes with their names, extras and default index, sharing the box mesh and the sky node, that the file loads with both scenes and validates with the Khronos glTF-Validator, and that nodes the export needs outside every scene's nodes are roots of both (#4982).
func TestExportGLBTwoScenes(t *testing.T) {
	built := buildKeepScene(t, twoScenesYAML)
	opts := scenemodel.ExportOptions{Scenes: twoScenes(built), DefaultScene: 1}
	doc, data := exportAndLoad(t, built, opts)
	if doc.Scene != 1 || len(doc.Scenes) != 2 {
		t.Fatalf("scene %d of %d, want 1 of 2", doc.Scene, len(doc.Scenes))
	}
	if doc.Scenes[0].Name != "level_a" || doc.Scenes[1].Name != "level_b" {
		t.Fatalf("scene names %q, %q", doc.Scenes[0].Name, doc.Scenes[1].Name)
	}
	if got := compactJSON(t, doc.Scenes[0].Extras); got != `{"music":"calm"}` {
		t.Fatalf("scene 0 extras = %s", got)
	}
	if len(doc.Scenes[1].Extras) != 0 {
		t.Fatalf("scene 1 extras = %s, want none", doc.Scenes[1].Extras)
	}
	if got, want := sceneRootNames(doc), [][]string{{"level_a", "sky"}, {"level_b", "sky"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("scene roots = %v, want %v", got, want)
	}
	if doc.Scenes[0].Roots[1] != doc.Scenes[1].Roots[1] {
		t.Fatal("the sky is written twice")
	}
	a, b := gltfNodeByName(doc, "crate_a"), gltfNodeByName(doc, "crate_b")
	if a < 0 || b < 0 || doc.Nodes[a].Mesh < 0 || doc.Nodes[a].Mesh != doc.Nodes[b].Mesh {
		t.Fatalf("crate_a and crate_b do not share a mesh (nodes %v)", gltfNodeNames(doc))
	}
	if len(doc.Meshes) != 3 {
		t.Fatalf("%d meshes, want box, sphere and plane", len(doc.Meshes))
	}
	single, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(single.Accessors) != len(doc.Accessors) || len(single.Buffers[0].Data) != len(doc.Buffers[0].Data) {
		t.Fatalf("two scenes write %d accessors and %d bytes, one scene %d and %d", len(doc.Accessors), len(doc.Buffers[0].Data), len(single.Accessors), len(single.Buffers[0].Data))
	}
	if err := doc.ComputeWorldMatrices(); err != nil {
		t.Fatal(err)
	}
	if p := doc.Nodes[gltfNodeByName(doc, "ball_b")].WorldMatrix.TransformPoint(math3d.Vec3{}); p != (math3d.Vec3{X: 10, Y: 2}) {
		t.Fatalf("ball_b world position %v, want (10, 2, 0)", p)
	}
	checkAnimGolden(t, "two_scenes.glb", data)

	withCam := opts
	withCam.Cameras = true
	camDoc, _ := exportAndLoad(t, built, withCam)
	if got, want := sceneRootNames(camDoc), [][]string{{"level_a", "sky", "cam"}, {"level_b", "sky", "cam"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("with Cameras, scene roots = %v, want %v", got, want)
	}

	flat := opts
	flat.Flatten = true
	flatDoc, _ := exportAndLoad(t, built, flat)
	if got, want := sceneRootNames(flatDoc), [][]string{{"crate_a", "sky"}, {"crate_b", "ball_b", "sky"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("flattened scene roots = %v, want %v", got, want)
	}
}

// TestExportGLBScenesErrors verifies that a DefaultScene out of range or without Scenes, a nil or repeated scene node, a node under another scene node and scene extras that are not valid JSON are errors.
func TestExportGLBScenesErrors(t *testing.T) {
	built := buildKeepScene(t, twoScenesYAML)
	a, crate := built.Objects["level_a"], built.Objects["crate_a"]
	cases := []struct {
		name string
		opts scenemodel.ExportOptions
		want string
	}{
		{"default without scenes", scenemodel.ExportOptions{DefaultScene: 1}, "needs ExportOptions.Scenes"},
		{"default out of range", scenemodel.ExportOptions{Scenes: twoScenes(built), DefaultScene: 2}, "out of range"},
		{"negative default", scenemodel.ExportOptions{Scenes: twoScenes(built), DefaultScene: -1}, "out of range"},
		{"nil node", scenemodel.ExportOptions{Scenes: []scenemodel.GLBScene{{Nodes: []*scene3d.Node{nil}}}}, "is nil"},
		{"repeated node", scenemodel.ExportOptions{Scenes: []scenemodel.GLBScene{{Nodes: []*scene3d.Node{a, a}}}}, "twice"},
		{"nested nodes", scenemodel.ExportOptions{Scenes: []scenemodel.GLBScene{{Nodes: []*scene3d.Node{a}}, {Nodes: []*scene3d.Node{crate}}}}, "under another scene node"},
		{"extras not JSON", scenemodel.ExportOptions{Scenes: []scenemodel.GLBScene{{Nodes: []*scene3d.Node{a}, Extras: json.RawMessage(`{`)}}}, "not valid JSON"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := scenemodel.ExportGLB(built, io.Discard, tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ExportGLB error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestExportGLBNullExtrasWriteNone verifies that extras given as JSON null write no extras on nodes, materials, meshes, cameras, lights, skins, animations and scenes, so the bytes equal those of the same export without them, and that null animation extras beside Events write just nsgo_events.
func TestExportGLBNullExtrasWriteNone(t *testing.T) {
	export := func(null bool) []byte {
		built := buildResourceExtrasScene(t, false)
		withEvents := resourceExtrasClip(built, false)
		plain := resourceExtrasClip(built, false)
		plain.Name, plain.Events = "still", nil
		if null {
			for _, d := range built.Drawables {
				for i := range d.Parts {
					d.Parts[i].Material.Extras = " null "
				}
				d.MeshExtras = json.RawMessage(`null`)
			}
			built.Cameras[0].Extras = `null`
			built.Lights[0].Extras = `null`
			built.Skins[0].Extras = json.RawMessage(`null`)
			built.Objects["crate"].SetAttachment(scenemodel.ExtrasAttachmentKey, json.RawMessage(`null`))
			withEvents.Extras = json.RawMessage(`null`)
			plain.Extras = json.RawMessage(`null`)
		}
		var nodes []*scene3d.Node
		for _, id := range []string{"hip", "body", "crate", "sun", "cam"} {
			nodes = append(nodes, built.Objects[id])
		}
		scene := scenemodel.GLBScene{Name: "all", Nodes: nodes}
		if null {
			scene.Extras = json.RawMessage(`null`)
		}
		return exportBytes(t, built, scenemodel.ExportOptions{
			Cameras: true, Lights: true, NodeExtras: true, ResourceExtras: true,
			Animations: []scenemodel.GLBAnimation{withEvents, plain},
			Scenes:     []scenemodel.GLBScene{scene},
		})
	}
	withNull := export(true)
	if bytes.Contains(withNull, []byte(`"extras":null`)) {
		t.Fatal(`export writes "extras":null`)
	}
	if !bytes.Equal(withNull, export(false)) {
		t.Fatal("null extras change the exported bytes")
	}
	doc, err := gltf.Load(withNull, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Animations) != 2 || !bytes.Contains(doc.Animations[0].Extras, []byte(`"nsgo_events"`)) || len(doc.Animations[1].Extras) != 0 {
		t.Fatalf("animation extras %q and %q, want nsgo_events only and none", doc.Animations[0].Extras, doc.Animations[1].Extras)
	}
}

// skinScenesYAML holds a skinned body under level_a whose joints sit under level_b. The body is a box whose envelope radius reaches both joints, so every product behind the vertices, normals, distances and weights Build bakes is exact and the golden is the same on every architecture, where arm64 fuses multiply-adds: a capsule's normalized normals differ there in the last bit, and so do its inverse-square fallback distances to two joints that tie, which swaps their JOINTS_0 order.
const skinScenesYAML = `version: 4
layers:
  - name: main
    objects:
      - id: level_a
        children:
          - id: body
            mesh: box
            skin: {joints: [hip, knee], radius: 20}
      - id: level_b
        x: 10
        children:
          - id: hip
            "y": 1
            children: [{id: knee, "y": -0.38}]
          - id: crate_b
            mesh: box
`

// sceneHolds returns the nodes scene si of doc holds: its roots and their descendants.
func sceneHolds(doc *gltf.Document, si int) map[int]bool {
	in := make(map[int]bool)
	var mark func(i int)
	mark = func(i int) {
		in[i] = true
		for _, c := range doc.Nodes[i].Children {
			mark(c)
		}
	}
	for _, r := range doc.Scenes[si].Roots {
		mark(r)
	}
	return in
}

// TestExportGLBScenesSkinJoints verifies that a scene holding a skinned node whose joints sit under a node only another scene lists is an error, as glTF 2.0 requires the joints in the scene (the Khronos glTF-Validator's NODE_SKIN_NO_SCENE), and that listing the joints' node in both scenes, or leaving it in no scene, writes every skinned node's joints in its scene.
func TestExportGLBScenesSkinJoints(t *testing.T) {
	built := buildKeepScene(t, skinScenesYAML)
	a, b, crate := built.Objects["level_a"], built.Objects["level_b"], built.Objects["crate_b"]
	err := scenemodel.ExportGLB(built, io.Discard, scenemodel.ExportOptions{Scenes: []scenemodel.GLBScene{
		{Name: "a", Nodes: []*scene3d.Node{a}},
		{Name: "b", Nodes: []*scene3d.Node{b}},
	}})
	if err == nil || !strings.Contains(err.Error(), `scene 0 ("a")`) || !strings.Contains(err.Error(), `joint "hip"`) {
		t.Fatalf("ExportGLB error = %v, want one naming scene 0 and joint hip", err)
	}

	cases := []struct {
		name   string
		scenes []scenemodel.GLBScene
		golden string
	}{
		{"joints node in both scenes", []scenemodel.GLBScene{{Name: "a", Nodes: []*scene3d.Node{a, b}}, {Name: "b", Nodes: []*scene3d.Node{b}}}, "scenes_skin_joints.glb"},
		{"joints in no scene", []scenemodel.GLBScene{{Name: "a", Nodes: []*scene3d.Node{a}}, {Name: "b", Nodes: []*scene3d.Node{crate}}}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, data := exportAndLoad(t, built, scenemodel.ExportOptions{Scenes: tc.scenes})
			skinned := 0
			for si := range doc.Scenes {
				in := sceneHolds(doc, si)
				for ni, n := range doc.Nodes {
					if !in[ni] || n.Skin < 0 {
						continue
					}
					skinned++
					for _, j := range doc.Skins[n.Skin].Joints {
						if !in[j] {
							t.Fatalf("scene %d holds skinned node %q without joint %q (roots %v)", si, n.Name, doc.Nodes[j].Name, sceneRootNames(doc))
						}
					}
				}
			}
			if skinned != 1 {
				t.Fatalf("%d scenes hold a skinned node, want 1 (roots %v)", skinned, sceneRootNames(doc))
			}
			if tc.golden != "" {
				checkAnimGolden(t, tc.golden, data)
			}
		})
	}
}

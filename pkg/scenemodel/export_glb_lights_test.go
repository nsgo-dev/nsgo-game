package scenemodel_test

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

const exportLightsScene = `version: 4
layers:
  - name: world
    objects:
      - id: box
        mesh: box
      - id: sun
        rotX: -0.8
        rotY: 0.4
        light: {kind: directional, color: "#fff4e0", intensity: 2.5}
      - id: rig
        x: 3
        rotY: 0.5
        children:
          - id: bulb
            "y": 2
            light: {kind: point, color: "#ff8040", intensity: 40, range: 12}
      - id: lamp
        x: -2
        "y": 4
        rotX: -1.2
        light: {kind: spot, color: "#80c0ff", intensity: 60, range: 20, innerCone: 15, outerCone: 35}
      - id: panel
        "y": 5
        light: {kind: area, size: [2, 1]}
      - id: off
        visible: false
        light: {kind: point}
`

// TestExportGLBLights checks that ExportOptions.Lights writes directional, point and spot lights as KHR_lights_punctual on nodes with the scene's world transforms, in hierarchical and flattened exports, that ModelLights reads them back unchanged, and that they stay skipped without it.
func TestExportGLBLights(t *testing.T) {
	built := buildYAML(t, exportLightsScene, nil)

	var report scenemodel.ExportReport
	plain := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
	if loaded, err := gltf.Load(plain, nil); err != nil || len(loaded.Lights) != 0 {
		t.Fatalf("without Lights: lights %v, err %v", loaded, err)
	}
	if n := countSkipped(report, "light"); n != 4 {
		t.Fatalf("without Lights: %d skipped lights, want 4", n)
	}

	for _, flatten := range []bool{false, true} {
		opts := scenemodel.ExportOptions{Lights: true, Flatten: flatten, Report: &report}
		data := exportBytes(t, built, opts)
		if again := exportBytes(t, built, opts); !bytes.Equal(data, again) {
			t.Fatalf("flatten=%v: export is not deterministic", flatten)
		}
		if report.Lights != 3 || countSkipped(report, "light") != 1 {
			t.Fatalf("flatten=%v: report %+v, want 3 lights and the area light skipped", flatten, report)
		}
		if s := report.Skipped[len(report.Skipped)-1]; s.Target != "panel" || s.Detail != "area lights have no KHR_lights_punctual equivalent" {
			t.Fatalf("flatten=%v: skipped %+v, want the area light panel", flatten, s)
		}
		loaded, err := gltf.Load(data, nil)
		if err != nil {
			t.Fatalf("gltf.Load: %v", err)
		}
		if used := loaded.ExtensionsUsed; len(used) != 1 || used[0] != "KHR_lights_punctual" {
			t.Fatalf("flatten=%v: extensionsUsed = %v", flatten, used)
		}
		if err := loaded.ComputeWorldMatrices(); err != nil {
			t.Fatal(err)
		}
		lit := map[string]*gltf.Node{}
		for i := range loaded.Nodes {
			if loaded.Nodes[i].Light >= 0 {
				lit[loaded.Nodes[i].Name] = &loaded.Nodes[i]
			}
		}
		if len(lit) != 3 {
			t.Fatalf("flatten=%v: light nodes %v, want sun, bulb and lamp", flatten, lit)
		}
		for _, id := range []string{"sun", "bulb", "lamp"} {
			n := lit[id]
			if n == nil {
				t.Fatalf("flatten=%v: no light node %q", flatten, id)
			}
			if want := built.Objects[id].WorldMatrix(); !n.WorldMatrix.ApproxEqual(want, 1e-5) {
				t.Fatalf("flatten=%v: %s world = %v, want %v", flatten, id, n.WorldMatrix, want)
			}
			if l := loaded.Lights[n.Light]; string(l.Type) != string(lightDocOf(t, built, id).Kind) || l.Name != id {
				t.Fatalf("flatten=%v: %s light = %+v", flatten, id, l)
			}
		}
	}

	// Re-importing with ModelLights reproduces each light's kind, color, intensity, range and cone angles.
	data := exportBytes(t, built, scenemodel.ExportOptions{Lights: true})
	rt := buildYAML(t, `version: 4
layers:
  - name: world
    objects:
      - id: exported
        model: exported.glb
        modelLights: true
`, fstest.MapFS{"exported.glb": {Data: data}})
	if len(rt.Lights) != 3 {
		t.Fatalf("re-imported %d lights, want 3", len(rt.Lights))
	}
	for _, l := range rt.Lights {
		want := lightDocOf(t, built, l.ModelNode)
		got := l.Doc
		if got.Kind != want.Kind || got.Color != want.Color || !near32(got.EffectiveIntensity(), want.EffectiveIntensity()) || !near32(got.Range, want.Range) || !near32(got.InnerCone, want.InnerCone) {
			t.Fatalf("%s: re-imported %+v, want %+v", l.ModelNode, got, want)
		}
		if want.Kind == "spot" && !near32(got.EffectiveOuterCone(), want.EffectiveOuterCone()) {
			t.Fatalf("%s: outer cone %v, want %v", l.ModelNode, got.EffectiveOuterCone(), want.EffectiveOuterCone())
		}
		if w := built.Objects[l.ModelNode].WorldMatrix(); !l.Node.WorldMatrix().ApproxEqual(w, 1e-5) {
			t.Fatalf("%s: re-imported world = %v, want %v", l.ModelNode, l.Node.WorldMatrix(), w)
		}
	}
}

// TestExportGLBLightPointers checks that with ExportOptions.Lights a KHR_animation_pointer track targeting a written KHR_lights_punctual light is kept, and one past the written lights is still recorded as "animation_channel".
func TestExportGLBLightPointers(t *testing.T) {
	built := buildYAML(t, exportLightsScene, nil)
	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Lights: true, Report: &report, Animations: []scenemodel.GLBAnimation{{
		Name:  "flicker",
		Times: []float32{0, 1},
		Pointers: []scenemodel.GLBPointerChannel{
			{Pointer: "/extensions/KHR_lights_punctual/lights/0/intensity", Values: []float32{1, 2}},
			{Pointer: "/extensions/KHR_lights_punctual/lights/9/intensity", Values: []float32{1, 2}},
		},
	}}})
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(doc.Animations) != 1 || len(doc.Animations[0].Pointers) != 1 || doc.Animations[0].Pointers[0].Pointer != "/extensions/KHR_lights_punctual/lights/0/intensity" {
		t.Fatalf("animations = %+v, want one light intensity pointer", doc.Animations)
	}
	if n := countSkipped(report, "animation_channel"); n != 1 {
		t.Fatalf("%d skipped animation channels, want 1", n)
	}
}

// TestExportGLBLightsLeaveUnlitScenesUnchanged checks that ExportOptions.Lights changes nothing for a scene without lights.
func TestExportGLBLightsLeaveUnlitScenesUnchanged(t *testing.T) {
	built := buildYAML(t, "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: box\n        mesh: box\n", nil)
	if a, b := exportBytes(t, built, scenemodel.ExportOptions{}), exportBytes(t, built, scenemodel.ExportOptions{Lights: true}); !bytes.Equal(a, b) {
		t.Fatal("Lights changed the export of a scene without lights")
	}
}

func lightDocOf(t *testing.T, b *scenemodel.Built, object string) sceneformat.LightDoc {
	t.Helper()
	for _, l := range b.Lights {
		if l.Object == object {
			return l.Doc
		}
	}
	t.Fatalf("no light on %q", object)
	return sceneformat.LightDoc{}
}

func near32(a, b float32) bool {
	return math.Abs(float64(a-b)) <= 1e-4*max(1, math.Abs(float64(b)))
}

// TestExportGLBLightIntensityScale checks that ExportOptions.LightIntensityScale multiplies the written intensities, that modelLightIntensity with its inverse reads them back, and that an invalid factor is an error.
func TestExportGLBLightIntensityScale(t *testing.T) {
	built := buildYAML(t, exportLightsScene, nil)
	const scale = 683
	data := exportBytes(t, built, scenemodel.ExportOptions{Lights: true, LightIntensityScale: scale})
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	for _, l := range loaded.Lights {
		doc := lightDocOf(t, built, l.Name)
		if want := doc.EffectiveIntensity() * scale; !near32(l.Intensity, want) {
			t.Fatalf("%s: intensity %v, want %v", l.Name, l.Intensity, want)
		}
	}
	rt := buildYAML(t, fmt.Sprintf(`version: 4
layers:
  - name: world
    objects:
      - id: exported
        model: exported.glb
        modelLights: true
        modelLightIntensity: %v
`, 1.0/scale), fstest.MapFS{"exported.glb": {Data: data}})
	if len(rt.Lights) != 3 {
		t.Fatalf("re-imported %d lights, want 3", len(rt.Lights))
	}
	for _, l := range rt.Lights {
		doc := lightDocOf(t, built, l.ModelNode)
		if got, want := l.Doc.EffectiveIntensity(), doc.EffectiveIntensity(); !near32(got, want) {
			t.Fatalf("%s: re-imported intensity %v, want %v", l.ModelNode, got, want)
		}
	}
	for _, bad := range []float32{-1, float32(math.Inf(1)), float32(math.NaN())} {
		if err := scenemodel.ExportGLB(built, io.Discard, scenemodel.ExportOptions{Lights: true, LightIntensityScale: bad}); err == nil {
			t.Fatalf("LightIntensityScale %v: no error", bad)
		}
	}
}

// TestExportGLBLightOnSkinnedObject checks that a light on an envelope-skinned object keeps the object's world transform in hierarchical and flattened exports, while the skinned mesh goes on its own identity node.
func TestExportGLBLightOnSkinnedObject(t *testing.T) {
	built := buildYAML(t, `version: 4
layers:
  - name: main
    objects:
      - id: hip
        "y": 1
        children: [{id: knee, "y": -0.38}]
      - id: lantern
        x: 5
        "y": 3
        rotY: 0.4
        scaleX: 0.08
        scaleY: 0.4
        scaleZ: 0.08
        mesh: capsule
        skin: {joints: [hip, knee]}
        light: {kind: point, intensity: 4, range: 6}
`, nil)
	for _, flatten := range []bool{false, true} {
		data := exportBytes(t, built, scenemodel.ExportOptions{Lights: true, Flatten: flatten})
		loaded, err := gltf.Load(data, nil)
		if err != nil {
			t.Fatalf("gltf.Load: %v", err)
		}
		if err := loaded.ComputeWorldMatrices(); err != nil {
			t.Fatal(err)
		}
		var lightNode, meshNode *gltf.Node
		for i := range loaded.Nodes {
			n := &loaded.Nodes[i]
			if n.Light >= 0 {
				lightNode = n
			}
			if n.Skin >= 0 {
				meshNode = n
			}
		}
		if lightNode == nil || meshNode == nil || lightNode == meshNode {
			t.Fatalf("flatten=%v: light node %+v, skinned node %+v, want two nodes", flatten, lightNode, meshNode)
		}
		if want := built.Objects["lantern"].WorldMatrix(); lightNode.Name != "lantern" || !lightNode.WorldMatrix.ApproxEqual(want, 1e-5) {
			t.Fatalf("flatten=%v: light node %q world = %v, want lantern at %v", flatten, lightNode.Name, lightNode.WorldMatrix, want)
		}
		if meshNode.Name != "lantern_mesh" || meshNode.Parent != -1 || !meshNode.WorldMatrix.ApproxEqual(math3d.Mat4Identity(), 1e-6) {
			t.Fatalf("flatten=%v: skinned node %q (parent %d) world = %v, want lantern_mesh at the identity", flatten, meshNode.Name, meshNode.Parent, meshNode.WorldMatrix)
		}
	}
}

package scenemodel_test

import (
	"bytes"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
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

package scenemodel_test

import (
	"strconv"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestNodeVisibilityPointerRoundTrip exports a scene whose clip hides one object between 1 s and 2 s with a KHR_node_visibility Target track, loads the GLB back, and checks that ApplyPointers on a scene built from it, and gltf Animation.Apply on the loaded document, hide and show that node at times before, during and after the toggle (#5123).
func TestNodeVisibilityPointerRoundTrip(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: main
    objects:
      - id: lamp
        x: 1
        mesh: box
      - id: post
        x: -1
        mesh: box
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	anim := scenemodel.GLBAnimation{Name: "blink", Times: []float32{0, 1, 2}, Pointers: []scenemodel.GLBPointerChannel{{
		Target:        &scenemodel.GLBPointerTarget{Node: built.Objects["lamp"], Path: "extensions/KHR_node_visibility/visible"},
		Values:        []float32{1, 0, 1},
		Interpolation: gltf.InterpolationStep,
	}}}
	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Report: &report, Animations: []scenemodel.GLBAnimation{anim}})
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	idx, ok := report.NodeIndex[built.Objects["lamp"]]
	if !ok || len(loaded.Animations) != 1 || len(loaded.Animations[0].Pointers) != 1 {
		t.Fatalf("lamp exported %v, animations %+v", ok, loaded.Animations)
	}
	clip := &loaded.Animations[0]
	if want := "/nodes/" + strconv.Itoa(idx) + "/extensions/KHR_node_visibility/visible"; clip.Pointers[0].Pointer != want {
		t.Fatalf("pointer = %q, want %q", clip.Pointers[0].Pointer, want)
	}
	other, ok := report.NodeIndex[built.Objects["post"]]
	if !ok {
		t.Fatal("post not exported")
	}

	again, err := scenemodel.Build(&sceneformat.SceneDoc{
		Version: 4,
		Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "hero", Model: "hero.glb"}}}},
	}, scene3d.NewScene().Root(), pointerDocResolver{"hero.glb": loaded})
	if err != nil {
		t.Fatalf("Build of the export: %v", err)
	}
	m := again.Models["hero"]
	if m == nil || len(m.Nodes) != len(loaded.Nodes) || m.Nodes[idx] == nil || m.Nodes[other] == nil {
		t.Fatalf("model %+v does not hold the exported nodes", m)
	}
	for _, at := range []struct {
		t       float32
		visible bool
	}{{0.5, true}, {1.5, false}, {2.5, true}, {1, false}, {0, true}} {
		if n := again.ApplyPointers("hero", clip.SamplePointers(at.t)); n != 1 {
			t.Fatalf("ApplyPointers at %v s applied %d, want 1", at.t, n)
		}
		if got := m.Nodes[idx].Visible; got != at.visible {
			t.Errorf("lamp visible at %v s = %v, want %v", at.t, got, at.visible)
		}
		if !m.Nodes[other].Visible {
			t.Errorf("post hidden at %v s", at.t)
		}
	}

	for _, at := range []struct {
		t      float32
		hidden bool
	}{{0.5, false}, {1.5, true}, {2.5, false}} {
		clip.Apply(loaded, at.t)
		if got := loaded.Nodes[idx].Hidden; got != at.hidden {
			t.Errorf("loaded lamp Hidden at %v s = %v, want %v", at.t, got, at.hidden)
		}
	}
}

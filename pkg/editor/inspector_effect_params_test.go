package editor_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestInspectorEffectPickerAndParamsFor2DAnd3D(t *testing.T) {
	dir := t.TempDir()
	fxDir := filepath.Join(dir, "fx")
	if err := os.MkdirAll(fxDir, 0o755); err != nil {
		t.Fatal(err)
	}
	effYAML := `version: 1
emitters:
  - config:
      rate: {param: rate}
      maxParticles: {param: count}
      colorCurve:
        - t: 0
          color: {param: tint}
      shape:
        kind: circle
        radius: 4
        offset: {param: shift}
emitters3d:
  - config:
      rate: {param: rate}
      maxParticles: {param: count}
      color: {param: tint}
params:
  rate:
    type: float
    float: 25
  count:
    type: int
    int: 32
  tint:
    type: color
    color: "#ff8000"
  shift:
    type: vec2
    vec2: [1, 2]
`
	if err := os.WriteFile(filepath.Join(fxDir, "boom.effect.yaml"), []byte(effYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	puffYAML := `version: 1
emitters:
  - config:
      rate: {param: puffRate}
params:
  puffRate:
    type: float
    float: 5
`
	if err := os.WriteFile(filepath.Join(fxDir, "puff.effect.yaml"), []byte(puffYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2D object with effect + params.
	ed, err := editor.New(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "main"}},
	}, nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	ed.ProjectPath = dir
	id2D, err := ed.PlaceObject(ed.ActiveLayer, sceneformat.ObjectDoc{
		Name: "fx2d",
		Particles: &sceneformat.ParticlesRef{
			Effect: "fx/boom.effect.yaml",
		},
	})
	if err != nil {
		t.Fatalf("PlaceObject(2D): %v", err)
	}
	ed.SelectObject(id2D)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900), nsgotest.Environment(core.Environment{
		OS:     core.OSMacOS,
		Idiom:  core.IdiomDesktop,
		Dark:   true,
		Locale: "en-US",
	}))

	// Verify effect picker and typed param controls are mounted for 2D.
	for _, tid := range []string{
		"id:inspector-particles-effect",
		"id:inspector-particles-param-rate",
		"id:inspector-particles-param-count",
		"id:inspector-particles-param-tint",
		"id:inspector-particles-param-shift-x",
		"id:inspector-particles-param-shift-y",
		"id:inspector-particles-param-reset-tint",
	} {
		if app.Find(tid) == nil {
			t.Fatalf("2D inspector missing control %s", tid)
		}
	}

	// Switching the effect rebuilds the parameter rows for the new effect, and Undo brings the old ones back.
	app.Post(func() {
		if err := ed.SetObjectParticles(id2D, &sceneformat.ParticlesRef{Effect: "fx/puff.effect.yaml"}); err != nil {
			t.Errorf("SetObjectParticles(puff): %v", err)
		}
	})
	app.Settle()
	if app.Find("id:inspector-particles-param-puffRate") == nil || app.Exists("id:inspector-particles-param-rate") {
		t.Fatal("2D inspector did not rebuild the parameter rows after the effect changed")
	}
	app.Post(func() { ed.Undo() })
	app.Settle()
	if app.Find("id:inspector-particles-param-rate") == nil || app.Exists("id:inspector-particles-param-puffRate") {
		t.Fatal("2D inspector did not rebuild the parameter rows after undoing the effect change")
	}

	// Edit color param via SetObjectParticles (same path as inspector OnSubmit), verify scene YAML, undo, and atlas preservation.
	if err := ed.SetObjectParticles(id2D, &sceneformat.ParticlesRef{
		Effect: "fx/boom.effect.yaml",
		Params: map[string]any{"tint": "#00ff00"},
	}); err != nil {
		t.Fatalf("SetObjectParticles(tint): %v", err)
	}
	encoded, err := sceneformat.Encode(ed.Doc)
	if err != nil {
		t.Fatalf("sceneformat.Encode: %v", err)
	}
	if !strings.Contains(string(encoded), "effect: fx/boom.effect.yaml") || !strings.Contains(string(encoded), `tint: '#00ff00'`) && !strings.Contains(string(encoded), `tint: "#00ff00"`) {
		t.Fatalf("encoded YAML missing effect or tint param:\n%s", string(encoded))
	}

	// Changing atlas must preserve effect and params.
	obj2D, _, _ := ed.FindObject(id2D)
	if err := ed.SetObjectParticles(id2D, &sceneformat.ParticlesRef{
		Effect: obj2D.Particles.Effect,
		Atlas:  "fx_atlas",
		Params: obj2D.Particles.Params,
	}); err != nil {
		t.Fatalf("SetObjectParticles(atlas): %v", err)
	}
	obj2D, _, _ = ed.FindObject(id2D)
	if obj2D.Particles.Atlas != "fx_atlas" || obj2D.Particles.Effect != "fx/boom.effect.yaml" || obj2D.Particles.Params["tint"] != "#00ff00" {
		t.Fatalf("after atlas change Particles = %+v, want atlas=fx_atlas and preserved params", obj2D.Particles)
	}

	// Undo restores previous state (no atlas), second undo restores empty params.
	ed.Undo()
	obj2D, _, _ = ed.FindObject(id2D)
	if obj2D.Particles.Atlas != "" || obj2D.Particles.Params["tint"] != "#00ff00" {
		t.Fatalf("after first undo Particles = %+v", obj2D.Particles)
	}
	ed.Undo()
	obj2D, _, _ = ed.FindObject(id2D)
	if len(obj2D.Particles.Params) != 0 {
		t.Fatalf("after second undo Particles.Params = %+v, want empty", obj2D.Particles.Params)
	}

	// 3D object with effect + params.
	id3D, err := ed.PlaceObject(ed.ActiveLayer, sceneformat.ObjectDoc{
		Name: "fx3d",
		Particles3D: &sceneformat.Particles3DRef{
			Effect:    "fx/boom.effect.yaml",
			Autostart: true,
		},
	})
	if err != nil {
		t.Fatalf("PlaceObject(3D): %v", err)
	}
	ed.SelectObject(id3D)
	app3D := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900), nsgotest.Environment(core.Environment{
		OS:     core.OSMacOS,
		Idiom:  core.IdiomDesktop,
		Dark:   true,
		Locale: "en-US",
	}))

	for _, tid := range []string{
		"id:inspector-particles3d-effect",
		"id:inspector-particles3d-param-rate",
		"id:inspector-particles3d-param-count",
		"id:inspector-particles3d-param-tint",
		"id:inspector-particles3d-param-reset-tint",
	} {
		if app3D.Find(tid) == nil {
			t.Fatalf("3D inspector missing control %s", tid)
		}
	}

	// Edit a 3D param via EditObjectDoc (same path as inspector), verify YAML + Undo.
	if err := ed.EditObjectDoc(id3D, "Set particles3d param tint", func(o *sceneformat.ObjectDoc) {
		if o.Particles3D.Params == nil {
			o.Particles3D.Params = make(map[string]any)
		}
		o.Particles3D.Params["tint"] = "#00ff00"
	}); err != nil {
		t.Fatalf("EditObjectDoc(3D tint): %v", err)
	}
	obj3D, _, _ := ed.FindObject(id3D)
	if obj3D.Particles3D.Params["tint"] != "#00ff00" {
		t.Fatalf("3D Particles3D.Params = %+v, want tint=#00ff00", obj3D.Particles3D.Params)
	}
	ed.Undo()
	obj3D, _, _ = ed.FindObject(id3D)
	if len(obj3D.Particles3D.Params) != 0 {
		t.Fatalf("after undo 3D Particles3D.Params = %+v, want empty", obj3D.Particles3D.Params)
	}

	// Clearing 3D effect when file is empty must set Particles3D to nil so the scene stays valid.
	if err := ed.EditObjectDoc(id3D, "Clear particles3d effect", func(o *sceneformat.ObjectDoc) {
		if o.Particles3D != nil {
			o.Particles3D.Effect = ""
			o.Particles3D.Params = nil
			if o.Particles3D.File == "" {
				o.Particles3D = nil
			}
		}
	}); err != nil {
		t.Fatalf("clear particles3d: %v", err)
	}
	if err := sceneformat.Validate(ed.Doc); err != nil {
		t.Fatalf("sceneformat.Validate after clearing particles3d effect: %v", err)
	}

	// PlaceObject must refuse invalid Particles3DRef (both empty, both set, params with file).
	for _, bad := range []*sceneformat.Particles3DRef{
		{},
		{File: "vfx/a.particles3d.yaml", Effect: "fx/boom.effect.yaml"},
		{File: "vfx/a.particles3d.yaml", Params: map[string]any{"rate": 10}},
	} {
		if _, err := ed.PlaceObject(ed.ActiveLayer, sceneformat.ObjectDoc{Name: "bad", Particles3D: bad}); err == nil {
			t.Fatalf("expected PlaceObject to refuse invalid Particles3DRef %+v", bad)
		}
	}
}

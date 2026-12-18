package sceneformat_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func csgShellScene(body string) []byte {
	return []byte("version: 4\nlayers: [{name: world, objects: [{id: o, lightmap: {static: true}, csg: {op: union}, children: [{id: c, " + body + "}]}]}]\n")
}

func TestCSGShellRoundTripAndSchema(t *testing.T) {
	for name, body := range map[string]string{
		"box":                    "csg: {shape: box, size: [1, 1, 1], shell: {thickness: 0.08}}",
		"box open top":           "csg: {shape: box, size: [1, 0.2, 1], shell: {thickness: 0.15, open: [top]}}",
		"box open both":          "csg: {shape: box, size: [1, 0.2, 1], shell: {thickness: 0.4, open: [top, bottom]}}",
		"sphere":                 "csg: {shape: sphere, radius: 0.5, shell: {thickness: 0.05}}",
		"cylinder cup":           "csg: {shape: cylinder, radius: 0.5, height: 1, segments: 48, shell: {thickness: 0.05, open: [top]}}",
		"frustum open top":       "csg: {shape: cone, radius: 1, topRadius: 0.5, height: 2, shell: {thickness: 0.1, open: [top]}}",
		"cone open bottom":       "csg: {shape: cone, radius: 1, height: 2, shell: {thickness: 0.1, open: [bottom]}}",
		"inverted cone open top": "csg: {shape: cone, radius: 0, topRadius: 1, height: 2, shell: {thickness: 0.1, open: [top]}}",
		"capsule":                "csg: {shape: capsule, radius: 0.5, height: 2, shell: {thickness: 0.1}}",
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := sceneformat.Parse(csgShellScene(body))
			if err != nil {
				t.Fatalf("Parse refused %s: %v", body, err)
			}
			encoded, err := sceneformat.Encode(doc)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			again, err := sceneformat.Parse(encoded)
			if err != nil {
				t.Fatalf("re-Parse: %v", err)
			}
			got, want := again.Layers[0].Objects[0].Children[0].CSG.Shell, doc.Layers[0].Objects[0].Children[0].CSG.Shell
			if got == nil || got.Thickness != want.Thickness || strings.Join(got.Open, ",") != strings.Join(want.Open, ",") {
				t.Fatalf("shell after round trip = %+v, want %+v", got, want)
			}
			reencoded, err := sceneformat.Encode(again)
			if err != nil {
				t.Fatalf("re-Encode: %v", err)
			}
			if string(reencoded) != string(encoded) {
				t.Fatalf("second save changed the file:\n%s\nwant\n%s", reencoded, encoded)
			}
			schema, err := sceneformat.SceneSchema(nil)
			if err != nil {
				t.Fatalf("SceneSchema: %v", err)
			}
			if err := schema.ValidateYAML(encoded); err != nil {
				t.Fatalf("SceneSchema rejected %s: %v", encoded, err)
			}
		})
	}
}

func TestCSGShellValidationReportsFieldPath(t *testing.T) {
	const base = "layers.0.objects.0.children.0.csg.shell"
	for name, tc := range map[string]struct{ body, path string }{
		"plane":                  {"csg: {shape: plane, size: [1, 0.1, 1], shell: {thickness: 0.01}}", base},
		"torus":                  {"csg: {shape: torus, radius: 1, tubeRadius: 0.3, shell: {thickness: 0.05}}", base},
		"polygon":                {"csg: {shape: polygon, points: [[0, 0], [1, 0], [0, 1]], depth: 1, shell: {thickness: 0.05}}", base},
		"mesh":                   {"csg: {shape: mesh, mesh: models/a.glb, shell: {thickness: 0.05}}", base},
		"zero thickness":         {"csg: {shape: box, size: [1, 1, 1], shell: {thickness: 0}}", base + ".thickness"},
		"missing thickness":      {"csg: {shape: box, size: [1, 1, 1], shell: {open: [top]}}", base + ".thickness"},
		"negative thickness":     {"csg: {shape: box, size: [1, 1, 1], shell: {thickness: -0.1}}", base + ".thickness"},
		"NaN thickness":          {"csg: {shape: box, size: [1, 1, 1], shell: {thickness: .nan}}", base + ".thickness"},
		"infinite thickness":     {"csg: {shape: box, size: [1, 1, 1], shell: {thickness: .inf}}", base + ".thickness"},
		"box too thick":          {"csg: {shape: box, size: [1, 2, 0.4], shell: {thickness: 0.2}}", base + ".thickness"},
		"box height too thin":    {"csg: {shape: box, size: [1, 0.2, 1], shell: {thickness: 0.1}}", base + ".thickness"},
		"box open top too thick": {"csg: {shape: box, size: [1, 0.2, 1], shell: {thickness: 0.2, open: [top]}}", base + ".thickness"},
		"sphere too thick":       {"csg: {shape: sphere, radius: 0.5, shell: {thickness: 5, open: []}}", base + ".thickness"},
		"capsule too thick":      {"csg: {shape: capsule, radius: 0.5, height: 2, shell: {thickness: 0.5}}", base + ".thickness"},
		"cylinder too thick":     {"csg: {shape: cylinder, radius: 0.5, height: 4, shell: {thickness: 0.5}}", base + ".thickness"},
		"cylinder too short":     {"csg: {shape: cylinder, radius: 1, height: 0.2, shell: {thickness: 0.1}}", base + ".thickness"},
		"unknown open":           {"csg: {shape: box, size: [1, 1, 1], shell: {thickness: 0.1, open: [side]}}", base + ".open.0"},
		"duplicate open":         {"csg: {shape: box, size: [1, 1, 1], shell: {thickness: 0.1, open: [top, top]}}", base + ".open.1"},
		"sphere open":            {"csg: {shape: sphere, radius: 0.5, shell: {thickness: 0.1, open: [top]}}", base + ".open.0"},
		"capsule open":           {"csg: {shape: capsule, radius: 0.5, height: 2, shell: {thickness: 0.1, open: [bottom]}}", base + ".open.0"},
		"pointed cone open top":  {"csg: {shape: cone, radius: 1, height: 2, shell: {thickness: 0.1, open: [top]}}", base + ".open.0"},
		"inverted cone bottom":   {"csg: {shape: cone, radius: 0, topRadius: 1, height: 2, shell: {thickness: 0.1, open: [bottom]}}", base + ".open.0"},
		"unknown shell field":    {"csg: {shape: box, size: [1, 1, 1], shell: {thickness: 0.1, inset: 1}}", ""},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := sceneformat.Parse(csgShellScene(tc.body))
			if err == nil {
				t.Fatalf("Parse accepted %s", tc.body)
			}
			if tc.path == "" {
				return
			}
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Parse(%s) error = %v, want a FieldError", tc.body, err)
			}
			if got := strings.Join(fe.Path, "."); got != tc.path {
				t.Fatalf("FieldError path = %s, want %s (%v)", got, tc.path, err)
			}
		})
	}
}

// TestCSGShellLightmapHash makes a baked lightmap stale when a static primitive gains or changes its shell, while scenes without a shell keep their hash.
func TestCSGShellLightmapHash(t *testing.T) {
	hash := func(body string) string {
		doc, err := sceneformat.Parse(csgShellScene(body))
		if err != nil {
			t.Fatalf("Parse(%s): %v", body, err)
		}
		return sceneformat.LightmapSceneHash(doc)
	}
	solid := hash("csg: {shape: box, size: [1, 1, 1]}")
	shelled := hash("csg: {shape: box, size: [1, 1, 1], shell: {thickness: 0.1}}")
	thicker := hash("csg: {shape: box, size: [1, 1, 1], shell: {thickness: 0.2}}")
	open := hash("csg: {shape: box, size: [1, 1, 1], shell: {thickness: 0.1, open: [top]}}")
	if solid == shelled || shelled == thicker || shelled == open {
		t.Fatalf("LightmapSceneHash did not change with the shell: solid %s shelled %s thicker %s open %s", solid, shelled, thicker, open)
	}
}

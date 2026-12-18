package sceneformat_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestSubdivideParsesAndRoundTrips(t *testing.T) {
	for _, src := range []string{
		objectScene("4", "mesh: box", "subdivide: {levels: 2}"),
		"version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        subdivide: {levels: 3}\n        csg: {op: union}\n        children:\n          - {id: c, csg: {shape: box, size: [1, 1, 1]}}\n",
	} {
		doc, err := sceneformat.Parse([]byte(src))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		sd := doc.Layers[0].Objects[0].Subdivide
		if sd == nil || sd.Levels < 2 {
			t.Fatalf("Subdivide = %+v, want the levels written", sd)
		}
		out, err := sceneformat.Encode(doc)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(out), "subdivide:\n") || !strings.Contains(string(out), "levels: ") {
			t.Fatalf("Encode dropped subdivide:\n%s", out)
		}
		again, err := sceneformat.Parse(out)
		if err != nil {
			t.Fatalf("Parse(Encode): %v", err)
		}
		out2, err := sceneformat.Encode(again)
		if err != nil || string(out2) != string(out) {
			t.Fatalf("second Encode differs (%v):\n%s\nwant:\n%s", err, out2, out)
		}
	}
}

func TestSubdivideIsValidated(t *testing.T) {
	obj := []string{"layers", "0", "objects", "0"}
	combiner := func(child string) string {
		return "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        csg: {op: union}\n        children:\n          - {id: c, csg: {shape: box, size: [1, 1, 1]}" + child + "}\n"
	}
	cases := []struct {
		name, yaml string
		path       []string
		msg        string
	}{
		{"levels_zero", objectScene("4", "mesh: box", "subdivide: {levels: 0}"), append(slices.Clip(obj), "subdivide", "levels"), "levels 0 must be in [1, 3]"},
		{"levels_four", objectScene("4", "mesh: box", "subdivide: {levels: 4}"), append(slices.Clip(obj), "subdivide", "levels"), "levels 4 must be in [1, 3]"},
		{"with_model", objectScene("4", "model: m.glb", "subdivide: {levels: 1}"), append(slices.Clip(obj), "subdivide"), `names both subdivide and model "m.glb"`},
		{"no_geometry", objectScene("4", "subdivide: {levels: 1}"), append(slices.Clip(obj), "subdivide"), "subdivide requires mesh or csg"},
		{"csg_child", combiner(", subdivide: {levels: 1}"), append(slices.Clip(obj), "children", "0", "subdivide"), `CSG child "c" cannot set subdivide`},
		{"version_three", objectScene("3", "mesh: box", "subdivide: {levels: 1}"), append(slices.Clip(obj), "subdivide"), "subdivide needs version 4"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.msg) {
				t.Fatalf("Parse error = %v, want %q", err, tc.msg)
			}
			fe, ok := errors.AsType[*sceneformat.FieldError](err)
			if !ok || !slices.Equal(fe.Path, tc.path) {
				t.Fatalf("Parse error %v, want a *FieldError at %q", err, tc.path)
			}
		})
	}
}

func TestSubdivideInSceneSchema(t *testing.T) {
	s, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateYAML([]byte(objectScene("4", "mesh: box", "subdivide: {levels: 2}"))); err != nil {
		t.Fatalf("schema refused a valid subdivide: %v", err)
	}
	for _, bad := range []string{"subdivide: {levels: 4}", "subdivide: {}", "subdivide: {levels: 1, smooth: true}"} {
		if err := s.ValidateYAML([]byte(objectScene("4", "mesh: box", bad))); err == nil {
			t.Errorf("schema accepted %s", bad)
		}
	}
}

func TestSubdivideOverrideReplacesAndRemoves(t *testing.T) {
	scenes := newMemScenes(map[string]string{
		"yard.scene.yaml": objectScene("4", "mesh: box", "subdivide: {levels: 1}"),
	})
	resolve := func(override string) (*sceneformat.SceneDoc, error) {
		t.Helper()
		doc, err := sceneformat.Parse([]byte("version: 4\ninherits: yard.scene.yaml\noverrides:\n  o:\n" + override))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		return sceneformat.Resolve(doc, scenes)
	}
	got, err := resolve("    subdivide: {levels: 3}\n")
	if err != nil {
		t.Fatal(err)
	}
	if sd := got.Layers[0].Objects[0].Subdivide; sd == nil || sd.Levels != 3 {
		t.Fatalf("Subdivide = %+v, want levels 3", sd)
	}
	got, err = resolve("    mesh: \"\"\n    model: models/crate.glb\n    subdivide: {levels: 0}\n")
	if err != nil {
		t.Fatal(err)
	}
	if o := got.Layers[0].Objects[0]; o.Subdivide != nil || o.Model != "models/crate.glb" {
		t.Fatalf("object subdivide %+v model %q, want the model without subdivide", o.Subdivide, o.Model)
	}
	if _, err := resolve("    mesh: \"\"\n    model: models/crate.glb\n"); err == nil || !strings.Contains(err.Error(), "names both subdivide and model") {
		t.Fatalf("Resolve of an override that keeps subdivide on a model = %v, want it refused", err)
	}
}

func TestSubdivideMergeConflictsAndJoins(t *testing.T) {
	parse := func(fields ...string) *sceneformat.SceneDoc {
		t.Helper()
		doc, err := sceneformat.Parse([]byte(objectScene("4", fields...)))
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	base := parse("mesh: box", "subdivide: {levels: 1}")
	res, err := sceneformat.Merge(base, parse("mesh: box", "subdivide: {levels: 2}"), parse("mesh: box", "subdivide: {levels: 3}"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Conflicts) != 1 || res.Conflicts[0].Field != "subdivide" {
		t.Fatalf("conflicts = %+v, want one on subdivide", res.Conflicts)
	}
	res, err = sceneformat.Merge(base, parse("mesh: box", "subdivide: {levels: 1}", "x: 4"), parse("mesh: box", "subdivide: {levels: 3}"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Conflicts) != 0 {
		t.Fatalf("conflicts = %+v, want a clean merge", res.Conflicts)
	}
	if o := res.Doc.Layers[0].Objects[0]; o.Subdivide == nil || o.Subdivide.Levels != 3 || o.X != 4 {
		t.Fatalf("merged subdivide %+v x %v, want levels 3 from theirs and x 4 from ours", o.Subdivide, o.X)
	}
}

func TestSubdivideOverrideNeedsVersion4(t *testing.T) {
	// Levels 0 leaves the probe object without subdivide, so the override itself must be refused below version 4.
	for _, levels := range []string{"0", "2"} {
		_, err := sceneformat.Parse([]byte("version: 3\ninherits: yard.scene.yaml\noverrides:\n  o:\n    subdivide: {levels: " + levels + "}\n"))
		if err == nil || !strings.Contains(err.Error(), "subdivide needs version 4, not 3") {
			t.Fatalf("levels %s: Parse error = %v, want subdivide refused below version 4", levels, err)
		}
		fe, ok := errors.AsType[*sceneformat.FieldError](err)
		if !ok || len(fe.Path) == 0 || fe.Path[len(fe.Path)-1] != "subdivide" {
			t.Fatalf("levels %s: Parse error %v, want a *FieldError at the override's subdivide", levels, err)
		}
	}
}

package sceneformat_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func objectSnippetRegistry(t *testing.T) *sceneformat.ComponentRegistry {
	t.Helper()
	reg := sceneformat.PhysicsComponentRegistry()
	if err := reg.Register(sceneformat.ComponentType{
		Name:   "health",
		Fields: []sceneformat.Field{{Name: "max", Kind: sceneformat.FieldInt, Default: 3}, {Name: "target", Kind: sceneformat.FieldObject}},
	}); err != nil {
		t.Fatalf("register health: %v", err)
	}
	return reg
}

func TestParseObjectYAMLAcceptsMappingAndOneItemSequence(t *testing.T) {
	opts := sceneformat.ParseOptions{Components: objectSnippetRegistry(t), PhysicsLayers: testPhysicsLayers(t)}
	for name, src := range map[string]string{
		"mapping":  "id: door\nx: 580\ncomponents:\n  health:\n    max: 5\n    target: player\n",
		"sequence": "- id: door\n  x: 580\n  components:\n    health:\n      max: 5\n      target: player\n",
	} {
		t.Run(name, func(t *testing.T) {
			obj, err := sceneformat.ParseObjectYAML([]byte(src), opts)
			if err != nil {
				t.Fatalf("ParseObjectYAML: %v", err)
			}
			if obj.ID != "door" || obj.X != 580 {
				t.Fatalf("got id %q x %v, want door 580", obj.ID, obj.X)
			}
		})
	}
}

func TestParseObjectYAMLLeavesAMissingIDEmpty(t *testing.T) {
	obj, err := sceneformat.ParseObjectYAML([]byte("name: Hero\nchildren:\n  - id: object\n"), sceneformat.ParseOptions{})
	if err != nil {
		t.Fatalf("ParseObjectYAML: %v", err)
	}
	if obj.ID != "" || obj.Name != "Hero" || len(obj.Children) != 1 {
		t.Fatalf("got %+v, want an id-less Hero with one child", obj)
	}
}

func TestParseObjectYAMLRefusalsCarrySnippetLines(t *testing.T) {
	opts := sceneformat.ParseOptions{File: "paste", Components: objectSnippetRegistry(t), PhysicsLayers: testPhysicsLayers(t)}
	cases := []struct {
		name, src, want string
		line            int
	}{
		{"two items", "- id: a\n- id: b\n", "expected one object, got 2", 2},
		{"second document", "id: a\n---\nid: b\n", "trailing YAML document", 2},
		{"scalar", "door\n", "expected a mapping", 1},
		{"unknown field", "id: a\nx: 1\nbogus: 2\n", `unknown field "bogus"`, 3},
		{"duplicate key", "id: a\nx: 1\nx: 2\n", "already defined", 3},
		{"schema", "id: a\nalpha: 2\n", "alpha", 2},
		{"physics layer", "- id: wall\n  components:\n    collider2d:\n      version: 1\n      shape: box\n      width: 16\n      height: 16\n      layer: wallz\n", `unknown physics layer "wallz"`, 8},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.ParseObjectYAML([]byte(tc.src), opts)
			var le *loaderr.Error
			if !errors.As(err, &le) {
				t.Fatalf("got %T %v, want *loaderr.Error", err, err)
			}
			if le.File != "paste" || le.Line != tc.line || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %s:%d %v, want paste:%d containing %q", le.File, le.Line, err, tc.line, tc.want)
			}
		})
	}
}

func TestParseObjectYAMLChecksComponentFieldsAgainstTheRegistry(t *testing.T) {
	reg := objectSnippetRegistry(t)
	src := []byte("id: a\ncomponents:\n  health:\n    maxx: 5\n")
	if _, err := sceneformat.ParseObjectYAML(src, sceneformat.ParseOptions{}); err != nil {
		t.Fatalf("without a registry: %v", err)
	}
	_, err := sceneformat.ParseObjectYAML(src, sceneformat.ParseOptions{File: "paste", Components: reg})
	var ce *sceneformat.ComponentError
	if !errors.As(err, &ce) {
		t.Fatalf("got %T %v, want *ComponentError", err, err)
	}
	if ce.File != "paste" || ce.Line != 4 || ce.Component != "health" || ce.Field != "maxx" {
		t.Fatalf("got %+v, want paste:4 health.maxx", ce)
	}
}

func TestParseObjectYAMLFieldsAreRelativeToTheSnippet(t *testing.T) {
	vis, err := sceneformat.NewVisibilityLayerTable([]sceneformat.VisibilityLayerDef{{Name: "p1", Bit: 0}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = sceneformat.ParseObjectYAML([]byte("id: a\nvisibilityLayers: [p2]\n"), sceneformat.ParseOptions{VisibilityLayers: vis})
	var le *loaderr.Error
	if !errors.As(err, &le) || le.Line != 2 || le.Field != "visibilityLayers[0]" {
		t.Fatalf("got %v, want line 2 field visibilityLayers[0]", err)
	}
	_, err = sceneformat.ParseObjectYAML([]byte("- id: a\n  visibilityLayers: [p2]\n"), sceneformat.ParseOptions{VisibilityLayers: vis})
	if !errors.As(err, &le) || le.Line != 2 || le.Field != "[0].visibilityLayers[0]" {
		t.Fatalf("got %v, want line 2 field [0].visibilityLayers[0]", err)
	}
}

func TestParseObjectYAMLWithChildrenKeepsLeftOutChildren(t *testing.T) {
	src := []byte("id: c\ncsg: {op: union}\n")
	if _, err := sceneformat.ParseObjectYAML(src, sceneformat.ParseOptions{}); err == nil || !strings.Contains(err.Error(), "require at least one child") {
		t.Fatalf("ParseObjectYAML(combiner without children) = %v, want the at-least-one-child refusal", err)
	}

	kept := []sceneformat.ObjectDoc{{ID: "a", CSG: &sceneformat.CSGDoc{Shape: "box", Size: [3]float32{1, 1, 1}}}}
	obj, err := sceneformat.ParseObjectYAMLWithChildren(src, kept, sceneformat.ParseOptions{})
	if err != nil {
		t.Fatalf("ParseObjectYAMLWithChildren(combiner, kept children): %v", err)
	}
	if len(obj.Children) != 1 || obj.Children[0].ID != "a" {
		t.Fatalf("children = %+v, want the kept child a", obj.Children)
	}
	obj.Children[0].ID = "changed"
	if kept[0].ID != "a" {
		t.Fatal("the returned children share memory with the kept children")
	}

	obj, err = sceneformat.ParseObjectYAMLWithChildren([]byte("id: c\ncsg: {op: union}\nchildren:\n  - id: b\n    csg: {shape: sphere, radius: 1}\n"), kept, sceneformat.ParseOptions{})
	if err != nil {
		t.Fatalf("ParseObjectYAMLWithChildren(combiner, own children): %v", err)
	}
	if len(obj.Children) != 1 || obj.Children[0].ID != "b" {
		t.Fatalf("children = %+v, want the snippet's own child b", obj.Children)
	}

	if _, err := sceneformat.ParseObjectYAMLWithChildren([]byte("id: c\ncsg: {shape: sphere, radius: 1}\n"), kept, sceneformat.ParseOptions{}); err == nil || !strings.Contains(err.Error(), "cannot have children") {
		t.Fatalf("ParseObjectYAMLWithChildren(primitive, kept children) = %v, want the primitive-with-children refusal", err)
	}
}

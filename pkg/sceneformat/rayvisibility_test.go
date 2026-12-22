package sceneformat_test

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

const rayVisibilityYAML = `version: 4
name: rays
layers:
  - name: world
    objects:
      - id: card
        mesh: plane
        rayVisibility:
          camera: false
          glossy: true
          shadow: false
      - id: ground
        mesh: plane
        shadowCatcher: true
      - id: hole
        mesh: box
        holdout: true
      - id: plain
        mesh: box
`

func TestRayVisibilityRoundTrip(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(rayVisibilityYAML))
	if err != nil {
		t.Fatal(err)
	}
	objs := doc.Layers[0].Objects
	want := &sceneformat.RayVisibilityDoc{Camera: sceneformat.Bool(false), Glossy: sceneformat.Bool(true), Shadow: sceneformat.Bool(false)}
	if !reflect.DeepEqual(objs[0].RayVisibility, want) || !objs[1].ShadowCatcher || !objs[2].Holdout {
		t.Errorf("parsed %+v, %v and %v", objs[0].RayVisibility, objs[1].ShadowCatcher, objs[2].Holdout)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	again, err := sceneformat.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(doc, again) {
		t.Errorf("round trip changed the document:\n%s", out)
	}
	for key, n := range map[string]int{"rayVisibility": 1, "holdout": 1, "shadowCatcher": 1, "diffuse": 0} {
		if got := bytes.Count(out, []byte(key)); got != n {
			t.Errorf("%q is written %d times, want %d:\n%s", key, got, n, out)
		}
	}
	// A clone shares nothing with its source.
	clone := doc.Clone()
	*clone.Layers[0].Objects[0].RayVisibility.Camera = true
	if *objs[0].RayVisibility.Camera {
		t.Error("Clone shares rayVisibility")
	}
}

func TestRayVisibilityErrors(t *testing.T) {
	scene := func(version, fields string) string {
		return "version: " + version + "\nlayers:\n  - name: w\n    objects:\n      - id: a\n        " + fields + "\n"
	}
	for _, tc := range []struct{ doc, want string }{
		{scene("3", "rayVisibility: {camera: false}"), "rayVisibility needs version 4"},
		{scene("3", "holdout: true"), "holdout needs version 4"},
		{scene("3", "shadowCatcher: true"), "shadowCatcher needs version 4"},
		{scene("4", "holdout: true\n        shadowCatcher: true"), "cannot be combined"},
		{scene("4", "rayVisibility: {volumeScatter: false}"), "volumeScatter"},
		{scene("4", "rayVisibility: {camera: maybe}"), "camera"},
		{"version: 3\ninherits: b.yaml\noverrides:\n  a: {holdout: true}\n", "holdout needs version 4"},
		{"version: 3\ninherits: b.yaml\noverrides:\n  a: {shadowCatcher: true}\n", "shadowCatcher needs version 4"},
		{"version: 3\ninherits: b.yaml\noverrides:\n  a: {rayVisibility: {camera: false}}\n", "rayVisibility needs version 4"},
	} {
		if _, err := sceneformat.Parse([]byte(tc.doc)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("error %v, want %q for\n%s", err, tc.want, tc.doc)
		}
	}
}

func TestRayVisibilityOverrides(t *testing.T) {
	scenes := newMemScenes(map[string]string{"base.yaml": rayVisibilityYAML})
	resolve := func(overrides string) ([]sceneformat.ObjectDoc, error) {
		doc, err := sceneformat.Parse([]byte("version: 4\ninherits: base.yaml\noverrides:\n" + overrides))
		if err != nil {
			return nil, err
		}
		if doc, err = sceneformat.Resolve(doc, scenes); err != nil {
			return nil, err
		}
		return doc.Layers[0].Objects, nil
	}
	objs, err := resolve("  card: {rayVisibility: {}}\n  ground: {shadowCatcher: false, holdout: true}\n  plain: {rayVisibility: {diffuse: false}}\n")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(objs[0].RayVisibility, &sceneformat.RayVisibilityDoc{}) || objs[1].ShadowCatcher || !objs[1].Holdout || objs[3].RayVisibility == nil || *objs[3].RayVisibility.Diffuse {
		t.Errorf("resolved %+v, %+v and %+v", objs[0].RayVisibility, objs[1], objs[3].RayVisibility)
	}
	if _, err := resolve("  hole: {shadowCatcher: true}\n"); err == nil || !strings.Contains(err.Error(), "cannot be combined") {
		t.Errorf("a holdout overridden to be a shadow catcher too gives error %v", err)
	}
}

func TestRayVisibilityMerge(t *testing.T) {
	parse := func(card string) *sceneformat.SceneDoc {
		doc, err := sceneformat.Parse([]byte("version: 4\nname: m\nlayers:\n  - name: w\n    objects:\n      - id: card\n        mesh: plane\n        " + card + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	res, err := sceneformat.Merge(parse("rayVisibility: {camera: false}"), parse("rayVisibility: {camera: false, glossy: false}"), parse("rayVisibility: {camera: false, shadow: false}\n        holdout: true"))
	if err != nil {
		t.Fatal(err)
	}
	got := res.Doc.Layers[0].Objects[0]
	want := &sceneformat.RayVisibilityDoc{Camera: sceneformat.Bool(false), Glossy: sceneformat.Bool(false), Shadow: sceneformat.Bool(false)}
	if len(res.Conflicts) != 0 || !got.Holdout || !reflect.DeepEqual(got.RayVisibility, want) {
		t.Errorf("merged %+v, holdout %v, conflicts %v", got.RayVisibility, got.Holdout, res.Conflicts)
	}
	res, err = sceneformat.Merge(parse("rayVisibility: {camera: false}"), parse(""), parse("rayVisibility: {camera: true}"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Conflicts) != 1 || res.Conflicts[0].Field != "rayVisibility" {
		t.Errorf("removing on one side and editing on the other gives conflicts %v", res.Conflicts)
	}
}

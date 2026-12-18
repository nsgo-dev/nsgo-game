package sceneformat_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

type arrayScenes map[string]*sceneformat.SceneDoc

func (s arrayScenes) Scene(path string) (*sceneformat.SceneDoc, error) { return s[path], nil }

// arrayScene returns a scene of the given version whose one object, "a", has the extra fields obj (indented YAML lines).
func arrayScene(version, obj string) string {
	return "version: " + version + "\nname: A\nlayers:\n  - name: main\n    objects:\n      - id: a\n" + obj
}

func TestParseRefusesInvalidArrays(t *testing.T) {
	const at = "layers/0/objects/0/"
	for _, tc := range []struct {
		name, version, obj, path, want string
	}{
		{"version 3", "3", "        mesh: box\n        array: {count: 2}\n", at + "array", "array needs version 4, not 3"},
		{"version 1", "1", "        array: {count: 2}\n", at + "array", "array needs version 4, not 1"},
		{"count zero", "4", "        mesh: box\n        array: {count: 0}\n", at + "array/count", "array count 0 must be between 1 and 4096"},
		{"count missing", "4", "        mesh: box\n        array: {offset: [1, 0, 0]}\n", at + "array/count", "array count 0 must be between 1 and 4096"},
		{"count above the maximum", "4", "        mesh: box\n        array: {count: 4097}\n", at + "array/count", "array count 4097 must be between 1 and 4096"},
		{"NaN offset", "4", "        mesh: box\n        array: {count: 2, offset: [0, .nan, 0]}\n", at + "array/offset/1", "array offset must be finite"},
		{"infinite rotate", "4", "        mesh: box\n        array: {count: 2, rotate: [-.inf, 0, 0]}\n", at + "array/rotate/0", "array rotate must be finite"},
		{"infinite pivot", "4", "        mesh: box\n        array: {count: 2, pivot: [0, 0, .inf]}\n", at + "array/pivot/2", "array pivot must be finite"},
		{"first non-finite vector", "4", "        mesh: box\n        array: {count: 2, offset: [.nan, 0, 0], rotate: [.nan, 0, 0], pivot: [.nan, 0, 0]}\n", at + "array/offset/0", "array offset must be finite"},
		{"no geometry", "4", "        array: {count: 2}\n", at + "array", "array requires mesh or model"},
		{"gridMap", "4", "        gridMap: levels/a.gridmap.yaml\n        array: {count: 2}\n", at + "array", "array cannot be combined with gridMap, terrain or csg"},
		{"terrain", "4", "        terrain: levels/a.terrain.yaml\n        array: {count: 2}\n", at + "array", "array cannot be combined with gridMap, terrain or csg"},
		{"csg", "4", "        csg: {shape: box, size: [1, 1, 1]}\n        array: {count: 2}\n", at + "array", "array cannot be combined with gridMap, terrain or csg"},
		{"unknown field", "4", "        mesh: box\n        array: {count: 2, scale: [1, 1, 1]}\n", "", `unknown field "scale"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(arrayScene(tc.version, tc.obj)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse = %v, want an error containing %q", err, tc.want)
			}
			if tc.path == "" {
				return
			}
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) || strings.Join(fe.Path, "/") != tc.path {
				t.Fatalf("Parse = %v, want a FieldError at %s", err, tc.path)
			}
		})
	}
}

func TestParseRefusesInvalidArrayOverrides(t *testing.T) {
	const at = "layers/0/objects/0/overrides/mesh/"
	for _, tc := range []struct {
		name, version, override, path, want string
	}{
		{"version 3", "3", "array: {count: 2}", at + "array", "array needs version 4, not 3"},
		{"count zero", "4", "array: {count: 0}", at + "array/count", "array count 0 must be between 1 and 4096"},
		{"NaN pivot", "4", "array: {count: 2, pivot: [.nan, 0, 0]}", at + "array/pivot/0", "array pivot must be finite"},
		{"with terrain", "4", "{terrain: levels/a.terrain.yaml, array: {count: 2}}", at + "array", "array cannot be combined with gridMap, terrain or csg"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ov := tc.override
			if !strings.HasPrefix(ov, "{") {
				ov = "{" + ov + "}"
			}
			_, err := sceneformat.Parse([]byte(arrayScene(tc.version, "        scene: child.scene.yaml\n        overrides:\n          mesh: "+ov+"\n")))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse = %v, want an error containing %q", err, tc.want)
			}
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) || strings.Join(fe.Path, "/") != tc.path {
				t.Fatalf("Parse = %v, want a FieldError at %s", err, tc.path)
			}
		})
	}
}

func TestArrayRoundTripsUnchanged(t *testing.T) {
	src := arrayScene("4", `        mesh: box
        array:
          count: 12
          offset: [1, 0, 0.5]
          rotate: [0, 0.5235988, 0]
          pivot: [0, 0, -4]
      - id: b
        scene: child.scene.yaml
        overrides:
          mesh:
            array:
              count: 3
`)
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := sceneformat.ArrayDoc{Count: 12, Offset: [3]float32{1, 0, 0.5}, Rotate: [3]float32{0, 0.5235988, 0}, Pivot: [3]float32{0, 0, -4}}
	if got := doc.Layers[0].Objects[0].Array; got == nil || *got != want {
		t.Fatalf("parsed array = %+v, want %+v", got, want)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	again, err := sceneformat.Parse(out)
	if err != nil {
		t.Fatalf("Parse(Encode): %v", err)
	}
	out2, err := sceneformat.Encode(again)
	if err != nil {
		t.Fatalf("Encode again: %v", err)
	}
	if string(out) != string(out2) {
		t.Fatalf("round trip changed the encoding:\n%s\nthen:\n%s", out, out2)
	}
	if got := again.Layers[0].Objects[0].Array; got == nil || *got != want {
		t.Fatalf("round-tripped array = %+v, want %+v", got, want)
	}
	if got := again.Layers[0].Objects[1].Overrides["mesh"].Array; got == nil || *got != (sceneformat.ArrayDoc{Count: 3}) {
		t.Fatalf("round-tripped override array = %+v, want count 3", got)
	}
}

func TestResolveArrayCopiesAndOverrides(t *testing.T) {
	child := &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "mesh", Mesh: "box", Array: &sceneformat.ArrayDoc{Count: 2, Offset: [3]float32{1, 0, 0}}}}}}}
	parent := &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "inst", Scene: "child.scene.yaml", Overrides: map[string]sceneformat.ObjectOverride{"mesh": {Array: &sceneformat.ArrayDoc{Count: 3, Offset: [3]float32{0, 2, 0}}}}}}}}}
	got, err := sceneformat.Resolve(parent, arrayScenes{"child.scene.yaml": child})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	obj := got.Layers[0].Objects[0].Children[0]
	if obj.Mesh != "box" || obj.Array == nil || obj.Array.Count != 3 || obj.Array.Offset != [3]float32{0, 2, 0} {
		t.Fatalf("resolved mesh %q array %+v, want box with the override's array", obj.Mesh, obj.Array)
	}
	if err := sceneformat.Validate(got); err != nil {
		t.Fatalf("Validate(resolved): %v", err)
	}
	obj.Array.Count = 9
	if child.Layers[0].Objects[0].Array.Count != 2 {
		t.Fatal("Resolve mutated the instanced scene")
	}
	if parent.Layers[0].Objects[0].Overrides["mesh"].Array.Count != 3 {
		t.Fatal("Resolve shares the override's array with its result")
	}
}

func TestResolveRefusesArrayOverrideWithoutGeometry(t *testing.T) {
	child := &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "empty"}}}}}
	parent := &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "inst", Scene: "child.scene.yaml", Overrides: map[string]sceneformat.ObjectOverride{"empty": {Array: &sceneformat.ArrayDoc{Count: 3}}}}}}}}
	if err := sceneformat.Validate(parent); err != nil {
		t.Fatalf("Validate(parent): %v", err)
	}
	_, err := sceneformat.Resolve(parent, arrayScenes{"child.scene.yaml": child})
	if err == nil || !strings.Contains(err.Error(), "array requires mesh or model") {
		t.Fatalf("Resolve = %v, want the resolved object refused for an array without mesh or model", err)
	}
}

func TestMergeArray(t *testing.T) {
	scene := func(obj, ov *sceneformat.ArrayDoc) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{
			{ID: "m", Mesh: "box", Array: obj},
			{ID: "inst", Scene: "child.scene.yaml", Overrides: map[string]sceneformat.ObjectOverride{"mesh": {Array: ov, X: sceneformat.Float32(1)}}},
		}}}}
	}
	two, three, four := &sceneformat.ArrayDoc{Count: 2}, &sceneformat.ArrayDoc{Count: 3}, &sceneformat.ArrayDoc{Count: 4}

	t.Run("one side changes", func(t *testing.T) {
		res, err := sceneformat.Merge(scene(two, two), scene(three, two), scene(two, four))
		if err != nil {
			t.Fatalf("Merge: %v", err)
		}
		if res.HasConflicts() {
			t.Fatalf("conflicts: %+v", res.Conflicts)
		}
		objs := res.Doc.Layers[0].Objects
		if got := objs[0].Array; got == nil || got.Count != 3 {
			t.Errorf("merged object array = %+v, want ours (count 3)", got)
		}
		if got := objs[1].Overrides["mesh"].Array; got == nil || got.Count != 4 {
			t.Errorf("merged override array = %+v, want theirs (count 4)", got)
		}
		want := map[sceneformat.MergedItem]bool{
			{Scope: "object", Target: "m", Side: "ours", Action: "changed"}:      false,
			{Scope: "object", Target: "inst", Side: "theirs", Action: "changed"}: false,
		}
		for _, item := range res.Merged {
			if _, ok := want[item]; ok {
				want[item] = true
			}
		}
		for item, seen := range want {
			if !seen {
				t.Errorf("Merged = %+v, want it to list %+v", res.Merged, item)
			}
		}
	})

	t.Run("both sides change", func(t *testing.T) {
		res, err := sceneformat.Merge(scene(two, two), scene(three, three), scene(four, four))
		if err != nil {
			t.Fatalf("Merge: %v", err)
		}
		var fields []string
		for _, c := range res.Conflicts {
			fields = append(fields, c.Object+":"+c.Field)
		}
		if len(res.Conflicts) != 2 {
			t.Fatalf("conflicts = %v, want one on the object's array and one on the override's", fields)
		}
		for _, c := range res.Conflicts {
			if !strings.HasSuffix(c.Field, "array") {
				t.Errorf("conflict field %q, want array", c.Field)
			}
		}
		if got := res.Doc.Layers[0].Objects[0].Array; got == nil || got.Count != 3 {
			t.Errorf("conflicted object array = %+v, want ours (count 3)", got)
		}
	})
}

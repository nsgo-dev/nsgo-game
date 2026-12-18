package sceneformat_test

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestMorphWeightsAreValidated(t *testing.T) {
	obj := []string{"layers", "0", "objects", "0", "morphWeights"}
	cases := []struct {
		name, yaml string
		// path is what the error's path adds after the object's morphWeights.
		path []string
		msg  string
	}{
		{"before_version_4", objectScene("3", "model: m.glb", "morphWeights: {thin: 1}"), nil, "morphWeights needs version 4, not 3"},
		{"without_model", objectScene("4", "morphWeights: {thin: 1}"), nil, "morphWeights requires model"},
		{"not_finite", objectScene("4", "model: m.glb", "morphWeights: {thin: .nan}"), []string{"thin"}, `morphWeights "thin" weight NaN must be finite`},
		{"infinite", objectScene("4", "model: m.glb", "morphWeights: {\"0\": .inf}"), []string{"0"}, `morphWeights "0" weight +Inf must be finite`},
		{"empty_name", objectScene("4", "model: m.glb", "morphWeights: {\" \": 1}"), nil, "morphWeights contains an empty target name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.msg) {
				t.Fatalf("Parse error = %v, want %q", err, tc.msg)
			}
			want := append(slices.Clip(obj), tc.path...)
			if fe, ok := errors.AsType[*sceneformat.FieldError](err); !ok || !slices.Equal(fe.Path, want) {
				t.Fatalf("Parse error %v, want a *FieldError at %q", err, want)
			}
		})
	}
}

func TestMorphWeightsRoundTrip(t *testing.T) {
	src := objectScene("4", "model: models/AnimatedMorphCube.glb", "morphWeights:", "  \"1\": 0.25", "  angle: 1", "  thin: 0")
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got, want := doc.Layers[0].Objects[0].MorphWeights, map[string]float32{"thin": 0, "angle": 1, "1": 0.25}; !maps.Equal(got, want) {
		t.Fatalf("MorphWeights = %v, want %v", got, want)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !strings.HasSuffix(string(out), "\n"+src) {
		t.Fatalf("Encode =\n%s\nwant the document as written:\n%s", out, src)
	}
}

func TestMorphWeightsOverrideReplacesAndClears(t *testing.T) {
	scenes := newMemScenes(map[string]string{
		"face.scene.yaml": objectScene("4", "model: models/face.glb", "morphWeights: {smile: 1, blink: 0.5}"),
	})
	for _, tc := range []struct {
		name, override string
		want           map[string]float32
	}{
		{"replace", "{blink: 1}", map[string]float32{"blink": 1}},
		{"clear", "{}", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "version: 4\ninherits: face.scene.yaml\noverrides:\n  o:\n    morphWeights: " + tc.override + "\n"
			doc, err := sceneformat.Parse([]byte(src))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			resolved, err := sceneformat.Resolve(doc, scenes)
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			if got := resolved.Layers[0].Objects[0].MorphWeights; !maps.Equal(got, tc.want) || (tc.want == nil) != (got == nil) {
				t.Fatalf("resolved MorphWeights = %#v, want %#v", got, tc.want)
			}
			// An empty override survives a save, so the clear is not lost.
			out, err := sceneformat.Encode(doc)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			reparsed, err := sceneformat.Parse(out)
			if err != nil {
				t.Fatalf("Parse of encoded override: %v", err)
			}
			if got := reparsed.Overrides["o"].MorphWeights; got == nil || !maps.Equal(*got, *doc.Overrides["o"].MorphWeights) {
				t.Fatalf("re-parsed override MorphWeights = %v, want %v", got, *doc.Overrides["o"].MorphWeights)
			}
		})
	}

	// An override that gives morph weights to an object of another file without a model is refused on the merged object.
	bare := newMemScenes(map[string]string{"box.scene.yaml": objectScene("4", "mesh: box")})
	doc, err := sceneformat.Parse([]byte("version: 4\ninherits: box.scene.yaml\noverrides:\n  o:\n    morphWeights: {smile: 1}\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, err := sceneformat.Resolve(doc, bare); err == nil || !strings.Contains(err.Error(), "morphWeights requires model") {
		t.Fatalf("Resolve of morphWeights on an object without a model = %v, want it refused", err)
	}
}

func TestMorphWeightsMerge(t *testing.T) {
	base, err := sceneformat.Parse([]byte(objectScene("4", "model: models/face.glb", "morphWeights: {smile: 0}")))
	if err != nil {
		t.Fatalf("Parse base: %v", err)
	}
	ours := base.Clone()
	ours.Layers[0].Objects[0].MorphWeights["smile"] = 1
	theirs := base.Clone()
	theirs.Layers[0].Objects[0].X = 20
	if base.Layers[0].Objects[0].MorphWeights["smile"] != 0 {
		t.Fatal("Clone shares the MorphWeights map with the original")
	}

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("Merge conflicts = %+v, want a clean merge", res.Conflicts)
	}
	got := res.Doc.Layers[0].Objects[0]
	if !maps.Equal(got.MorphWeights, map[string]float32{"smile": 1}) || got.X != 20 {
		t.Fatalf("merged MorphWeights %v x %v, want ours' weights and theirs' x", got.MorphWeights, got.X)
	}
	got.MorphWeights["smile"] = 2
	if ours.Layers[0].Objects[0].MorphWeights["smile"] != 1 {
		t.Fatal("merged MorphWeights shares its map with ours")
	}

	conflicting := base.Clone()
	conflicting.Layers[0].Objects[0].MorphWeights["smile"] = 0.5
	res, err = sceneformat.Merge(base, ours, conflicting)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(res.Conflicts) != 1 || res.Conflicts[0].Field != "morphWeights" {
		t.Fatalf("Merge conflicts = %+v, want one on morphWeights", res.Conflicts)
	}
}

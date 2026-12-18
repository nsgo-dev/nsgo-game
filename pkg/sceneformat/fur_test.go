package sceneformat_test

import (
	"bytes"
	"errors"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

const furScene = `version: 2
name: FurBall
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 6
        scaleZ: 6
        mesh: plane
      - id: ball
        "y": 0.6
        mesh: sphere
        fur:
          count: 20000
          seed: 7
          length: 0.12
          lengthVariation: 0.3
          rootWidth: 0.004
          tipWidth: 0
          rootColor: "#3b2a1a"
          tipColor: "#c8a070"
          segments: 4
          droop: 0.3
`

func TestFurParsesAndRoundTrips(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(furScene))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := sceneformat.FurDoc{Count: 20000, Seed: 7, Length: 0.12, LengthVariation: 0.3, RootWidth: 0.004, RootColor: "#3b2a1a", TipColor: "#c8a070", Segments: 4, Droop: 0.3}
	got := doc.Layers[0].Objects[1].Fur
	if got == nil || !reflect.DeepEqual(*got, want) {
		t.Fatalf("fur = %+v, want %+v", got, want)
	}
	first, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	again, err := sceneformat.Parse(first)
	if err != nil {
		t.Fatalf("Parse(Encode): %v\n%s", err, first)
	}
	if !reflect.DeepEqual(again, doc) {
		t.Fatalf("round trip changed the document:\n%s", first)
	}
	second, err := sceneformat.Encode(again)
	if err != nil {
		t.Fatalf("Encode again: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("re-encode is not byte-identical:\n%s\n---\n%s", first, second)
	}
}

func TestFurRefusesInvalidValues(t *testing.T) {
	for name, tc := range map[string]struct {
		version int
		object  string
		path    []string
	}{
		"unknown field":        {2, "mesh: sphere, fur: {count: 1, length: 1, curl: 1}", nil},
		"version 1":            {1, "mesh: sphere, fur: {count: 1, length: 1}", []string{"fur"}},
		"no mesh or model":     {2, "fur: {count: 1, length: 1}", []string{"fur"}},
		"count zero":           {2, "mesh: sphere, fur: {count: 0, length: 1}", []string{"fur", "count"}},
		"count too large":      {2, "mesh: sphere, fur: {count: 200001, length: 1}", []string{"fur", "count"}},
		"length zero":          {2, "mesh: sphere, fur: {count: 1, length: 0}", []string{"fur", "length"}},
		"length negative":      {2, "mesh: sphere, fur: {count: 1, length: -1}", []string{"fur", "length"}},
		"length NaN":           {2, "mesh: sphere, fur: {count: 1, length: .nan}", []string{"fur", "length"}},
		"lengthVariation high": {2, "mesh: sphere, fur: {count: 1, length: 1, lengthVariation: 1.5}", []string{"fur", "lengthVariation"}},
		"droop negative":       {2, "mesh: sphere, fur: {count: 1, length: 1, droop: -0.1}", []string{"fur", "droop"}},
		"normalJitter high":    {2, "mesh: sphere, fur: {count: 1, length: 1, normalJitter: 2}", []string{"fur", "normalJitter"}},
		"rootWidth negative":   {2, "mesh: sphere, fur: {count: 1, length: 1, rootWidth: -0.1}", []string{"fur", "rootWidth"}},
		"tipWidth infinite":    {2, "mesh: sphere, fur: {count: 1, length: 1, tipWidth: .inf}", []string{"fur", "tipWidth"}},
		"rootColor malformed":  {2, `mesh: sphere, fur: {count: 1, length: 1, rootColor: "#12345"}`, []string{"fur", "rootColor"}},
		"tipColor malformed":   {2, "mesh: sphere, fur: {count: 1, length: 1, tipColor: brown}", []string{"fur", "tipColor"}},
		"segments too many":    {2, "mesh: sphere, fur: {count: 1, length: 1, segments: 17}", []string{"fur", "segments"}},
		"segments negative":    {2, "mesh: sphere, fur: {count: 1, length: 1, segments: -1}", []string{"fur", "segments"}},
		"count missing":        {2, "mesh: sphere, fur: {length: 1}", []string{"fur", "count"}},
	} {
		t.Run(name, func(t *testing.T) {
			data := "version: " + strconv.Itoa(tc.version) + "\nlayers: [{name: world, objects: [{id: o, " + tc.object + "}]}]\n"
			_, err := sceneformat.Parse([]byte(data))
			if err == nil {
				t.Fatalf("Parse accepted %s", tc.object)
			}
			if tc.path == nil {
				return
			}
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("error %v is not a FieldError", err)
			}
			want := append([]string{"layers", "0", "objects", "0"}, tc.path...)
			if !slices.Equal(fe.Path, want) {
				t.Fatalf("error path = %v, want %v (%v)", fe.Path, want, err)
			}
		})
	}
}

func TestFurAcceptsModel(t *testing.T) {
	data := "version: 2\nlayers: [{name: world, objects: [{id: o, model: models/fox.glb, fur: {count: 1, length: 1}}]}]\n"
	if _, err := sceneformat.Parse([]byte(data)); err != nil {
		t.Fatalf("Parse refused fur on a model: %v", err)
	}
}

func TestFurOverrideReplacesInstanceFur(t *testing.T) {
	scenes := newMemScenes(map[string]string{
		"pet.yaml": "version: 2\nlayers:\n  - name: a\n    objects:\n      - id: body\n        mesh: sphere\n        fur: {count: 10, length: 0.1}\n",
	})
	doc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: pets
    objects:
      - id: cat
        scene: pet.yaml
        overrides:
          body:
            fur: {count: 50, length: 0.2, tipColor: "#ffffff"}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got, err := sceneformat.Resolve(doc, scenes)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	var fur *sceneformat.FurDoc
	for _, o := range got.Layers[0].Objects {
		for _, c := range o.Children {
			if strings.HasSuffix(c.ID, "body") {
				fur = c.Fur
			}
		}
	}
	want := sceneformat.FurDoc{Count: 50, Length: 0.2, TipColor: "#ffffff"}
	if fur == nil || *fur != want {
		t.Fatalf("resolved fur = %+v, want %+v", fur, want)
	}
}

func TestFurMergeKeepsOneSidesChange(t *testing.T) {
	parse := func(fur string) *sceneformat.SceneDoc {
		t.Helper()
		doc, err := sceneformat.Parse([]byte("version: 2\nlayers: [{name: world, objects: [{id: ball, mesh: sphere" + fur + "}]}]\n"))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		return doc
	}
	base := parse(", fur: {count: 10, length: 0.1}")
	ours := parse(", fur: {count: 10, length: 0.1}")
	theirs := parse(", fur: {count: 10, length: 0.1, droop: 0.5}")
	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	want := sceneformat.FurDoc{Count: 10, Length: 0.1, Droop: 0.5}
	if got := res.Doc.Layers[0].Objects[0].Fur; got == nil || *got != want {
		t.Fatalf("merged fur = %+v, want %+v", got, want)
	}

	res, err = sceneformat.Merge(base, ours, parse(", fur: {count: 20, length: 0.1}"))
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if got := res.Doc.Layers[0].Objects[0].Fur; got == nil || got.Count != 20 {
		t.Fatalf("merged fur = %+v, want count 20", got)
	}

	res, err = sceneformat.Merge(base, parse(", fur: {count: 30, length: 0.1}"), parse(", fur: {count: 40, length: 0.1}"))
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if !res.HasConflicts() {
		t.Fatal("Merge did not report both sides changing fur as a conflict")
	}
}

func TestFurDefaults(t *testing.T) {
	var zero *sceneformat.FurDoc
	if zero.EffectiveSegments() != sceneformat.DefaultFurSegments {
		t.Fatalf("nil EffectiveSegments = %d, want %d", zero.EffectiveSegments(), sceneformat.DefaultFurSegments)
	}
	if zero.EffectiveRootWidth() != sceneformat.DefaultFurRootWidth {
		t.Fatalf("nil EffectiveRootWidth = %v, want %v", zero.EffectiveRootWidth(), sceneformat.DefaultFurRootWidth)
	}
	if zero.EffectiveRootColor() != sceneformat.DefaultFurRootColor {
		t.Fatalf("nil EffectiveRootColor = %q, want %q", zero.EffectiveRootColor(), sceneformat.DefaultFurRootColor)
	}
	if zero.EffectiveTipColor() != sceneformat.DefaultFurRootColor {
		t.Fatalf("nil EffectiveTipColor = %q, want %q", zero.EffectiveTipColor(), sceneformat.DefaultFurRootColor)
	}

	f := &sceneformat.FurDoc{Count: 10, Length: 0.1, RootColor: "#223344"}
	if f.EffectiveTipColor() != "#223344" {
		t.Fatalf("EffectiveTipColor fallback = %q, want #223344", f.EffectiveTipColor())
	}
}

func TestFurNonFiniteSettingsRejected(t *testing.T) {
	nonFinite := []struct {
		name string
		val  float32
		yaml string
	}{
		{"NaN", float32(math.NaN()), ".nan"},
		{"+Inf", float32(math.Inf(1)), ".inf"},
		{"-Inf", float32(math.Inf(-1)), "-.inf"},
	}
	fields := []struct {
		name   string
		mutate func(*sceneformat.FurDoc, float32)
	}{
		{"length", func(f *sceneformat.FurDoc, v float32) { f.Length = v }},
		{"lengthVariation", func(f *sceneformat.FurDoc, v float32) { f.LengthVariation = v }},
		{"rootWidth", func(f *sceneformat.FurDoc, v float32) { f.RootWidth = v }},
		{"tipWidth", func(f *sceneformat.FurDoc, v float32) { f.TipWidth = v }},
		{"droop", func(f *sceneformat.FurDoc, v float32) { f.Droop = v }},
		{"normalJitter", func(f *sceneformat.FurDoc, v float32) { f.NormalJitter = v }},
	}

	for _, nf := range nonFinite {
		for _, field := range fields {
			t.Run(field.name+"_"+nf.name, func(t *testing.T) {
				f := &sceneformat.FurDoc{
					Count:     16,
					Length:    0.1,
					RootWidth: 0.004,
					Segments:  4,
				}
				field.mutate(f, nf.val)
				doc := &sceneformat.SceneDoc{
					Version: 2,
					Name:    "FurNonFinite",
					Layers: []sceneformat.LayerDoc{{
						Name:    "level",
						Objects: []sceneformat.ObjectDoc{{ID: "ball", Mesh: sceneformat.MeshSphere, Fur: f}},
					}},
				}
				err := sceneformat.Validate(doc)
				if err == nil {
					t.Fatalf("Validate accepted %s=%s", field.name, nf.name)
				}
				var fe *sceneformat.FieldError
				if !errors.As(err, &fe) {
					t.Fatalf("error %T (%v) is not *FieldError", err, err)
				}
				wantPath := "layers/0/objects/0/fur/" + field.name
				if got := strings.Join(fe.Path, "/"); got != wantPath {
					t.Fatalf("FieldError.Path = %q, want %q", got, wantPath)
				}
			})

			t.Run("yaml_"+field.name+"_"+nf.name, func(t *testing.T) {
				extra := "length: 0.1, " + field.name + ": " + nf.yaml
				if field.name == "length" {
					extra = "length: " + nf.yaml
				}
				src := "version: 2\nlayers: [{name: level, objects: [{id: ball, mesh: sphere, fur: {count: 16, " + extra + "}}]}]\n"
				if _, err := sceneformat.Parse([]byte(src)); err == nil {
					t.Fatalf("Parse accepted YAML %s=%s", field.name, nf.yaml)
				}
			})
		}
	}
}

func TestLightmapSceneHashCoversFur(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID:       "ball",
				Mesh:     sceneformat.MeshSphere,
				Lightmap: &sceneformat.LightmapDoc{Static: true},
			}},
		}},
	}
	withFur := base.Clone()
	withFur.Layers[0].Objects[0].Fur = &sceneformat.FurDoc{Count: 100, Seed: 7, Length: 0.12}
	changedSeed := withFur.Clone()
	changedSeed.Layers[0].Objects[0].Fur.Seed = 8

	hBase := sceneformat.LightmapSceneHash(base)
	hFur := sceneformat.LightmapSceneHash(withFur)
	hSeed := sceneformat.LightmapSceneHash(changedSeed)
	if hBase == hFur {
		t.Fatal("adding fur to static object did not change LightmapSceneHash")
	}
	if hFur == hSeed {
		t.Fatal("changing fur seed on static object did not change LightmapSceneHash")
	}
}

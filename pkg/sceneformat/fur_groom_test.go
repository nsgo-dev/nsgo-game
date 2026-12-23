package sceneformat_test

import (
	"bytes"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

const groomedFurScene = `version: 4
name: Groomed
layers:
  - name: level
    objects:
      - id: ball
        mesh: sphere
        visibilityRange:
          end: 80
        fur:
          count: 5000
          length: 0.1
          comb: [1, 0, 0.5]
          combSpace: tangent
          gravity: 0.4
          densityMap:
            image: textures/fur_density.png
            channel: g
          lengthMap:
            channel: vertex.a
          clump:
            count: 120
            strength: 0.6
          visibilityRange:
            end: 25
            endMargin: 2
            fade: self
`

func TestGroomedFurParsesAndRoundTrips(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(groomedFurScene))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := sceneformat.FurDoc{
		Count:           5000,
		Length:          0.1,
		Comb:            sceneformat.FurComb{1, 0, 0.5},
		CombSpace:       sceneformat.FurCombSpaceTangent,
		Gravity:         0.4,
		DensityMap:      sceneformat.FurMaskDoc{Image: "textures/fur_density.png", Channel: "g"},
		LengthMap:       sceneformat.FurMaskDoc{Channel: "vertex.a"},
		Clump:           sceneformat.FurClumpDoc{Count: 120, Strength: 0.6},
		VisibilityRange: sceneformat.VisibilityRangeDoc{End: 25, EndMargin: 2, Fade: sceneformat.VisibilityFadeSelf},
	}
	got := doc.Layers[0].Objects[0].Fur
	if got == nil || !reflect.DeepEqual(*got, want) {
		t.Fatalf("fur = %+v, want %+v", got, want)
	}
	first, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Contains(first, []byte("comb: [1, 0, 0.5]")) {
		t.Fatalf("Encode did not write comb as a flow sequence:\n%s", first)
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

func TestUngroomedFurEncodesNoGroomingKeys(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(furScene))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	for _, key := range []string{"comb", "combSpace", "gravity", "densityMap", "lengthMap", "clump", "visibilityRange"} {
		if bytes.Contains(out, []byte(key+":")) {
			t.Fatalf("Encode wrote %s for a fur that does not set it:\n%s", key, out)
		}
	}
}

func TestGroomedFurRefusesInvalidValues(t *testing.T) {
	for name, tc := range map[string]struct {
		version int
		fur     string
		path    []string
	}{
		"comb NaN":                    {2, "comb: [.nan, 0, 0]", []string{"fur", "comb", "0"}},
		"comb short":                  {2, "comb: [1, 0]", nil},
		"combSpace unknown":           {2, "combSpace: world", []string{"fur", "combSpace"}},
		"gravity high":                {2, "gravity: 1.5", []string{"fur", "gravity"}},
		"gravity negative":            {2, "gravity: -0.1", []string{"fur", "gravity"}},
		"densityMap channel unknown":  {2, "densityMap: {image: a.png, channel: x}", []string{"fur", "densityMap", "channel"}},
		"densityMap no image":         {2, "densityMap: {channel: r}", []string{"fur", "densityMap", "image"}},
		"densityMap vertex and image": {2, "densityMap: {image: a.png, channel: vertex.r}", []string{"fur", "densityMap", "channel"}},
		"lengthMap absolute image":    {2, "lengthMap: {image: /a.png}", []string{"fur", "lengthMap", "image"}},
		"lengthMap unknown field":     {2, "lengthMap: {image: a.png, scale: 2}", nil},
		"clump without strength":      {2, "clump: {count: 4}", []string{"fur", "clump", "strength"}},
		"clump without count":         {2, "clump: {strength: 0.5}", []string{"fur", "clump", "count"}},
		"clump strength high":         {2, "clump: {count: 4, strength: 1.1}", []string{"fur", "clump", "strength"}},
		"clump count too large":       {2, "clump: {count: 200001, strength: 1}", []string{"fur", "clump", "count"}},
		"visibilityRange version 3":   {3, "visibilityRange: {end: 10}", []string{"fur", "visibilityRange"}},
		"visibilityRange end < begin": {4, "visibilityRange: {begin: 10, end: 5}", []string{"fur", "visibilityRange", "end"}},
		"visibilityRange fade":        {4, "visibilityRange: {end: 5, fade: blink}", []string{"fur", "visibilityRange", "fade"}},
		"visibilityRange negative":    {4, "visibilityRange: {endMargin: -1}", []string{"fur", "visibilityRange", "endMargin"}},
		"visibilityRange parent":      {4, "visibilityRange: {fade: dependencies, parent: proxy}", []string{"fur", "visibilityRange", "parent"}},
	} {
		t.Run(name, func(t *testing.T) {
			data := "version: " + strconv.Itoa(tc.version) + "\nlayers: [{name: world, objects: [{id: o, mesh: sphere, fur: {count: 1, length: 1, " + tc.fur + "}}]}]\n"
			_, err := sceneformat.Parse([]byte(data))
			if err == nil {
				t.Fatalf("Parse accepted %s", tc.fur)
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

func TestGroomedFurAcceptsEveryMaskChannel(t *testing.T) {
	for _, mask := range []string{
		"{image: a.png}",
		"{image: a.png, channel: r}",
		"{image: a.png, channel: g}",
		"{image: a.png, channel: b}",
		"{image: a.png, channel: a}",
		"{channel: vertex.r}",
		"{channel: vertex.g}",
		"{channel: vertex.b}",
		"{channel: vertex.a}",
	} {
		data := "version: 2\nlayers: [{name: world, objects: [{id: o, mesh: sphere, fur: {count: 1, length: 1, densityMap: " + mask + ", lengthMap: " + mask + "}}]}]\n"
		if _, err := sceneformat.Parse([]byte(data)); err != nil {
			t.Fatalf("Parse refused mask %s: %v", mask, err)
		}
	}
}

func TestGroomedFurOverrideVisibilityRangeNeedsVersion4(t *testing.T) {
	_, err := sceneformat.Parse([]byte(`version: 3
layers:
  - name: pets
    objects:
      - id: cat
        scene: pet.yaml
        overrides:
          body:
            fur: {count: 10, length: 0.1, visibilityRange: {end: 5}}
`))
	if err == nil || !strings.Contains(err.Error(), "visibilityRange needs version 4") {
		t.Fatalf("Parse of a version 3 override setting fur visibilityRange = %v, want a version error", err)
	}
}

func TestGroomedFurVisibilityRangeRefusedOnHLODLinkedObject(t *testing.T) {
	_, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: proxy
        mesh: box
        visibilityRange: {begin: 20, fade: dependencies}
      - id: o
        mesh: sphere
        visibilityRange: {fade: dependencies, parent: proxy}
        fur: {count: 1, length: 1, visibilityRange: {end: 5}}
`))
	var fe *sceneformat.FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("Parse = %v, want a FieldError", err)
	}
	want := []string{"layers", "0", "objects", "1", "fur", "visibilityRange"}
	if !slices.Equal(fe.Path, want) {
		t.Fatalf("error path = %v, want %v (%v)", fe.Path, want, err)
	}
}

func TestLightmapSceneHashCoversFurGrooming(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID:       "ball",
				Mesh:     sceneformat.MeshSphere,
				Lightmap: &sceneformat.LightmapDoc{Static: true},
				Fur:      &sceneformat.FurDoc{Count: 100, Seed: 7, Length: 0.12},
			}},
		}},
	}
	hBase := sceneformat.LightmapSceneHash(base)
	for name, mutate := range map[string]func(*sceneformat.FurDoc){
		"comb":       func(f *sceneformat.FurDoc) { f.Comb = sceneformat.FurComb{1, 0, 0} },
		"gravity":    func(f *sceneformat.FurDoc) { f.Gravity = 0.5 },
		"densityMap": func(f *sceneformat.FurDoc) { f.DensityMap = sceneformat.FurMaskDoc{Image: "d.png"} },
		"lengthMap":  func(f *sceneformat.FurDoc) { f.LengthMap = sceneformat.FurMaskDoc{Channel: "vertex.r"} },
		"clump":      func(f *sceneformat.FurDoc) { f.Clump = sceneformat.FurClumpDoc{Count: 3, Strength: 1} },
	} {
		changed := base.Clone()
		mutate(changed.Layers[0].Objects[0].Fur)
		if sceneformat.LightmapSceneHash(changed) == hBase {
			t.Errorf("changing fur %s did not change LightmapSceneHash", name)
		}
	}
	ranged := base.Clone()
	ranged.Layers[0].Objects[0].Fur.VisibilityRange = sceneformat.VisibilityRangeDoc{End: 10}
	if sceneformat.LightmapSceneHash(ranged) != hBase {
		t.Error("the fur's visibility range, which the bake ignores, changed LightmapSceneHash")
	}
}

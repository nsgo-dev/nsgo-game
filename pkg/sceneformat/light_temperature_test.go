package sceneformat_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func temperatureScene(value string) []byte {
	return []byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: lamp\n        light:\n          kind: point\n          color: \"#ffeedd\"\n          temperature: " + value + "\n")
}

func TestLightTemperatureRoundTrips(t *testing.T) {
	data := temperatureScene("2700")
	doc, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	l := doc.Layers[0].Objects[0].Light
	if l.Temperature == nil || *l.Temperature != 2700 {
		t.Fatalf("temperature = %v, want 2700", l.Temperature)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("temperature: 2700")) {
		t.Fatalf("encoded scene lost the temperature:\n%s", out)
	}
	again, err := sceneformat.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	out2, err := sceneformat.Encode(again)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, out2) {
		t.Fatalf("second round trip changed the output:\n%s\nvs\n%s", out, out2)
	}
	plain, err := sceneformat.Encode(&sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "lamp", Light: &sceneformat.LightDoc{Kind: sceneformat.LightPoint}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(plain, []byte("temperature")) {
		t.Fatalf("a light without temperature wrote one:\n%s", plain)
	}
}

func TestLightTemperatureValidation(t *testing.T) {
	for _, v := range []string{"999", "40001", ".nan", ".inf", "-.inf"} {
		_, err := sceneformat.Parse(temperatureScene(v))
		var fe *sceneformat.FieldError
		if !errors.As(err, &fe) {
			t.Fatalf("temperature %s: Parse error = %v, want a FieldError", v, err)
		}
		if got := strings.Join(fe.Path, "."); got != "layers.0.objects.0.light.temperature" {
			t.Fatalf("temperature %s: FieldError path = %s (%v)", v, got, err)
		}
	}
	for _, v := range []string{"1000", "40000", "6500.5"} {
		if _, err := sceneformat.Parse(temperatureScene(v)); err != nil {
			t.Fatalf("temperature %s refused: %v", v, err)
		}
	}
	override := []byte("version: 4\ninherits: scenes/base.scene.yaml\nlayers: [{name: world}]\noverrides:\n  lamp:\n    light: {kind: point, temperature: 50000}\n")
	_, err := sceneformat.Parse(override)
	var fe *sceneformat.FieldError
	if !errors.As(err, &fe) || !strings.HasSuffix(strings.Join(fe.Path, "."), "light.temperature") {
		t.Fatalf("override temperature 50000: Parse error = %v, want a FieldError at light.temperature", err)
	}
}

func TestLightTemperatureCloneIsDeep(t *testing.T) {
	k := float32(2700)
	l := &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Temperature: &k}
	c := l.Clone()
	*c.Temperature = 9000
	if *l.Temperature != 2700 {
		t.Fatalf("Clone shares Temperature with the original: %v", *l.Temperature)
	}
}

func TestLightTemperatureChangesLightmapHash(t *testing.T) {
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: lamp\n        light: {kind: point, bake: static}\n"))
	if err != nil {
		t.Fatal(err)
	}
	h0 := sceneformat.LightmapSceneHash(doc)
	warm := doc.Clone()
	warm.Layers[0].Objects[0].Light.Temperature = sceneformat.Float32(2700)
	h1 := sceneformat.LightmapSceneHash(warm)
	if h1 == h0 {
		t.Fatal("setting a static light's temperature did not change the lightmap hash")
	}
	warmer := warm.Clone()
	warmer.Layers[0].Objects[0].Light.Temperature = sceneformat.Float32(2200)
	if h2 := sceneformat.LightmapSceneHash(warmer); h2 == h1 || h2 == h0 {
		t.Fatal("changing a static light's temperature did not change the lightmap hash")
	}
}

func TestMergeKeepsLightTemperature(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "lamp", Light: &sceneformat.LightDoc{Kind: sceneformat.LightPoint}}},
		}},
	}
	ours := cloneDoc(t, base)
	theirs := cloneDoc(t, base)
	ours.Layers[0].Objects[0].Light.Temperature = sceneformat.Float32(2700)
	theirs.Layers[0].Objects[0].Light.Color = "#ffeedd"
	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatal(err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	l := res.Doc.Layers[0].Objects[0].Light
	if l.Temperature == nil || *l.Temperature != 2700 || l.Color != "#ffeedd" {
		t.Fatalf("merged light = %+v", l)
	}

	theirs.Layers[0].Objects[0].Light.Temperature = sceneformat.Float32(5600)
	res, err = sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatal(err)
	}
	if !res.HasConflicts() {
		t.Fatal("conflicting temperatures merged without a conflict")
	}
}

package sceneformat_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func angleScene(kind, value string) []byte {
	return []byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: sun\n        light:\n          kind: " + kind + "\n          angle: " + value + "\n")
}

func TestLightAngleRoundTrips(t *testing.T) {
	doc, err := sceneformat.Parse(angleScene("directional", "0.526"))
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.Layers[0].Objects[0].Light.Angle; got != 0.526 {
		t.Fatalf("angle = %v, want 0.526", got)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("angle: 0.526")) {
		t.Fatalf("encoded scene lost the angle:\n%s", out)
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
	plain, err := sceneformat.Encode(&sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "sun", Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(plain, []byte("angle")) {
		t.Fatalf("a light without angle wrote one:\n%s", plain)
	}
}

func TestLightAngleValidation(t *testing.T) {
	for _, c := range []struct{ kind, value, want string }{
		{"directional", "-1", "must be finite and in [0, 180]"},
		{"directional", "180.5", "must be finite and in [0, 180]"},
		{"directional", ".nan", "must be finite and in [0, 180]"},
		{"point", "1", "point light cannot set angle"},
		{"spot", "1", "spot light cannot set angle"},
	} {
		_, err := sceneformat.Parse(angleScene(c.kind, c.value))
		var fe *sceneformat.FieldError
		if !errors.As(err, &fe) || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s angle %s: Parse error = %v, want a FieldError containing %q", c.kind, c.value, err, c.want)
		}
		if got := strings.Join(fe.Path, "."); got != "layers.0.objects.0.light.angle" {
			t.Fatalf("%s angle %s: FieldError path = %s", c.kind, c.value, got)
		}
	}
	for _, v := range []string{"0", "0.526", "180"} {
		if _, err := sceneformat.Parse(angleScene("directional", v)); err != nil {
			t.Fatalf("angle %s refused: %v", v, err)
		}
	}
	if _, err := sceneformat.Parse(angleScene("point", "0")); err != nil {
		t.Fatalf("angle 0 on a point light refused: %v", err)
	}
}

// TestLightAngleLightmapHash checks that an angle changes the lightmap hash and that angle 0 keeps the hash of a light without one, so existing bakes stay current.
func TestLightAngleLightmapHash(t *testing.T) {
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: sun\n        light: {kind: directional, bake: static}\n"))
	if err != nil {
		t.Fatal(err)
	}
	h0 := sceneformat.LightmapSceneHash(doc)
	zero, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: sun\n        light: {kind: directional, bake: static, angle: 0}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if sceneformat.LightmapSceneHash(zero) != h0 {
		t.Fatal("angle 0 changed the lightmap hash")
	}
	soft := doc.Clone()
	soft.Layers[0].Objects[0].Light.Angle = 0.526
	h1 := sceneformat.LightmapSceneHash(soft)
	if h1 == h0 {
		t.Fatal("setting a static light's angle did not change the lightmap hash")
	}
	softer := soft.Clone()
	softer.Layers[0].Objects[0].Light.Angle = 2
	if h2 := sceneformat.LightmapSceneHash(softer); h2 == h1 || h2 == h0 {
		t.Fatal("changing a static light's angle did not change the lightmap hash")
	}
}

func TestMergeKeepsLightAngle(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "sun", Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional}}},
		}},
	}
	ours := cloneDoc(t, base)
	theirs := cloneDoc(t, base)
	ours.Layers[0].Objects[0].Light.Angle = 0.526
	theirs.Layers[0].Objects[0].Light.Color = "#ffeedd"
	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatal(err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	if l := res.Doc.Layers[0].Objects[0].Light; l.Angle != 0.526 || l.Color != "#ffeedd" {
		t.Fatalf("merged light = %+v", l)
	}
	theirs.Layers[0].Objects[0].Light.Angle = 2
	res, err = sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatal(err)
	}
	if !res.HasConflicts() {
		t.Fatal("conflicting angles merged without a conflict")
	}
}

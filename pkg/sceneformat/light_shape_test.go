package sceneformat_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// shapeLightScene returns a scene with one static light holding field, a YAML flow entry such as "radius: 0.1", or none when it is empty.
func shapeLightScene(kind, field string) []byte {
	if kind == "area" {
		kind += ", size: [2, 1]"
	}
	if field != "" {
		field = ", " + field
	}
	return []byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: lamp\n        light: {kind: " + kind + ", bake: static" + field + "}\n")
}

func parseShapeLight(t *testing.T, kind, field string) *sceneformat.SceneDoc {
	t.Helper()
	doc, err := sceneformat.Parse(shapeLightScene(kind, field))
	if err != nil {
		t.Fatalf("%s light with %q: %v", kind, field, err)
	}
	return doc
}

func TestLightRadiusAndSpreadRoundTrip(t *testing.T) {
	for _, c := range []struct{ kind, field string }{{"point", "radius: 0.15"}, {"spot", "radius: 0.15"}, {"area", "spread: 62.5"}, {"area", "spread: 180"}} {
		doc := parseShapeLight(t, c.kind, c.field)
		out, err := sceneformat.Encode(doc)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(out, []byte(c.field+"\n")) {
			t.Fatalf("encoded %s light lost %q:\n%s", c.kind, c.field, out)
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
	}
	for _, kind := range []string{"point", "area"} {
		out, err := sceneformat.Encode(parseShapeLight(t, kind, ""))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(out, []byte("radius")) || bytes.Contains(out, []byte("spread")) {
			t.Fatalf("a %s light without radius or spread wrote one:\n%s", kind, out)
		}
	}
	area := parseShapeLight(t, "area", "spread: 60")
	clone := area.Clone()
	*clone.Layers[0].Objects[0].Light.Spread = 30
	if got := area.Layers[0].Objects[0].Light.EffectiveSpread(); got != 60 {
		t.Fatalf("editing a clone's spread changed the original to %v", got)
	}
	if got := parseShapeLight(t, "area", "").Layers[0].Objects[0].Light.EffectiveSpread(); got != 180 {
		t.Fatalf("unset spread is %v, want 180", got)
	}
}

func TestLightRadiusAndSpreadValidation(t *testing.T) {
	for _, c := range []struct{ kind, field, want string }{
		{"point", "radius: -1", "must be finite and non-negative"},
		{"spot", "radius: .nan", "must be finite and non-negative"},
		{"point", "radius: .inf", "must be finite and non-negative"},
		{"directional", "radius: 1", "directional light cannot set radius"},
		{"area", "radius: 1", "area light cannot set radius"},
		{"area", "spread: 0", "must be finite and in (0, 180]"},
		{"area", "spread: -5", "must be finite and in (0, 180]"},
		{"area", "spread: 181", "must be finite and in (0, 180]"},
		{"area", "spread: .nan", "must be finite and in (0, 180]"},
		{"point", "spread: 90", "point light cannot set spread"},
		{"directional", "spread: 180", "directional light cannot set spread"},
	} {
		_, err := sceneformat.Parse(shapeLightScene(c.kind, c.field))
		var fe *sceneformat.FieldError
		if !errors.As(err, &fe) || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s light with %q: Parse error = %v, want a FieldError containing %q", c.kind, c.field, err, c.want)
		}
		name, _, _ := strings.Cut(c.field, ":")
		if got := strings.Join(fe.Path, "."); got != "layers.0.objects.0.light."+name {
			t.Fatalf("%s light with %q: FieldError path = %s", c.kind, c.field, got)
		}
	}
	parseShapeLight(t, "directional", "radius: 0")
}

// TestLightRadiusAndSpreadLightmapHash checks that both fields change the lightmap hash and that their defaults keep the hash of a light without them, so existing bakes stay current.
func TestLightRadiusAndSpreadLightmapHash(t *testing.T) {
	hash := func(kind, field string) string {
		return sceneformat.LightmapSceneHash(parseShapeLight(t, kind, field))
	}
	for _, c := range []struct{ kind, same, a, b string }{
		{"point", "radius: 0", "radius: 0.1", "radius: 0.2"},
		{"spot", "radius: 0", "radius: 0.1", "radius: 0.2"},
		{"area", "spread: 180", "spread: 60", "spread: 90"},
	} {
		plain, a, b := hash(c.kind, ""), hash(c.kind, c.a), hash(c.kind, c.b)
		if hash(c.kind, c.same) != plain {
			t.Errorf("%s light: %s changed the lightmap hash", c.kind, c.same)
		}
		if a == plain || b == plain || a == b {
			t.Errorf("%s light: unset, %s and %s do not all hash differently", c.kind, c.a, c.b)
		}
	}
}

func TestMergeKeepsLightRadiusAndSpread(t *testing.T) {
	for _, c := range []struct{ kind, ours, theirs string }{{"point", "radius: 0.1", "radius: 0.2"}, {"area", "spread: 60", "spread: 90"}} {
		base, ours := parseShapeLight(t, c.kind, ""), parseShapeLight(t, c.kind, c.ours)
		theirs := parseShapeLight(t, c.kind, "color: '#ffeedd'")
		res, err := sceneformat.Merge(base, ours, theirs)
		if err != nil {
			t.Fatal(err)
		}
		if res.HasConflicts() {
			t.Fatalf("%s: unexpected conflicts: %+v", c.kind, res.Conflicts)
		}
		got, want := res.Doc.Layers[0].Objects[0].Light, ours.Layers[0].Objects[0].Light
		if got.Radius != want.Radius || got.EffectiveSpread() != want.EffectiveSpread() || got.Color != "#ffeedd" {
			t.Fatalf("%s: merged light = %+v", c.kind, got)
		}
		res, err = sceneformat.Merge(base, ours, parseShapeLight(t, c.kind, c.theirs))
		if err != nil {
			t.Fatal(err)
		}
		if !res.HasConflicts() {
			t.Fatalf("%s: %s and %s merged without a conflict", c.kind, c.ours, c.theirs)
		}
	}
}

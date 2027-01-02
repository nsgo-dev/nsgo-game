package sceneformat_test

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestLightSpecular(t *testing.T) {
	for _, kind := range []string{"directional", "point", "spot", "area"} {
		if l := parseShapeLight(t, kind, "specular: 0").Layers[0].Objects[0].Light; l.Specular == nil || *l.Specular != 0 || l.SpecularCut() != 1 {
			t.Errorf("%s: specular %v", kind, l.Specular)
		}
		if l := parseShapeLight(t, kind, "").Layers[0].Objects[0].Light; l.Specular != nil || l.SpecularCut() != 0 {
			t.Errorf("%s without the field: specular %v", kind, l.Specular)
		}
	}
	area := parseShapeLight(t, "area", "specular: 0.25")
	clone := area.Clone()
	*clone.Layers[0].Objects[0].Light.Specular = 1
	if got := area.Layers[0].Objects[0].Light.SpecularCut(); got != 0.75 {
		t.Errorf("editing a clone changed the original to %v", got)
	}
	if out, err := sceneformat.Encode(area); err != nil || !strings.Contains(string(out), "specular: 0.25\n") {
		t.Errorf("encoded without its specular: %v\n%s", err, out)
	}
	for _, c := range []struct{ kind, field, want string }{
		{"point", "specular: -0.1", "must be in [0, 1]"},
		{"area", "specular: 1.5", "must be in [0, 1]"},
		{"spot", "specular: .nan", "must be in [0, 1]"},
		{"hemisphere", "specular: 0.5", "hemisphere light cannot set specular"},
	} {
		if _, err := sceneformat.Parse(shapeLightScene(c.kind, c.field)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s with %s: %v, want %q", c.kind, c.field, err, c.want)
		}
	}
}

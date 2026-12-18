package resource_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo/core"
)

func TestMaterialSheenAndSubsurfaceRoundTripAndDefaults(t *testing.T) {
	raw := []byte(resource.SchemaComment + "\n" + `type: material
version: 1
name: Feathers
baseColor: '#f4f1ea'
sheen:
  color: '#fff6e8'
  strength: 0.3
  roughness: 0.4
subsurface:
  amount: 0.2
  color: '#ff9a8a'
  radius: 0.01
`)
	m, err := resource.ParseAs[*resource.Material](raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if m.Sheen == nil || m.Sheen.ParsedColor() != core.RGB(0xfff6e8) || m.Sheen.EffectiveStrength() != 0.3 || m.Sheen.EffectiveRoughness() != 0.4 {
		t.Fatalf("Sheen = %#v", m.Sheen)
	}
	if m.Subsurface == nil || m.Subsurface.Amount != 0.2 || m.Subsurface.ParsedColor() != core.RGB(0xff9a8a) || m.Subsurface.Radius != 0.01 {
		t.Fatalf("Subsurface = %#v", m.Subsurface)
	}
	encoded, err := resource.Encode(m)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(encoded, raw) {
		t.Fatalf("Encode round-trip differed:\n--- want\n%s\n--- got\n%s", raw, encoded)
	}
	clone := resource.Clone(m)
	*clone.Sheen.Strength = 1
	clone.Subsurface.Amount = 1
	if m.Sheen.EffectiveStrength() != 0.3 || m.Subsurface.Amount != 0.2 {
		t.Fatal("Clone shares the sheen or subsurface block with its source")
	}

	defaults, err := resource.ParseAs[*resource.Material]([]byte("type: material\nversion: 1\nsheen: {}\nsubsurface:\n  amount: 0.5\n"))
	if err != nil {
		t.Fatalf("Parse defaults: %v", err)
	}
	if c := defaults.Sheen.ParsedColor(); c != core.RGB(0xffffff) || defaults.Sheen.EffectiveStrength() != 1 || defaults.Sheen.EffectiveRoughness() != resource.DefaultSheenRoughness {
		t.Fatalf("default sheen = color %#x strength %v roughness %v", uint32(c), defaults.Sheen.EffectiveStrength(), defaults.Sheen.EffectiveRoughness())
	}
	if defaults.Subsurface.ParsedColor() != core.RGB(0xffffff) || defaults.Subsurface.Radius != 0 {
		t.Fatalf("default subsurface = %#v", defaults.Subsurface)
	}
	var nilSheen *resource.SheenSettings
	if nilSheen.EffectiveStrength() != 1 || nilSheen.EffectiveRoughness() != resource.DefaultSheenRoughness || nilSheen.ParsedColor() != core.RGB(0xffffff) {
		t.Fatal("nil SheenSettings defaults differ")
	}
}

func TestMaterialSheenAndSubsurfaceValidation(t *testing.T) {
	for _, tc := range []struct{ name, body, field string }{
		{"sheen color", "sheen:\n  color: nope\n", "sheen.color"},
		{"sheen strength", "sheen:\n  strength: 1.5\n", "sheen.strength"},
		{"sheen roughness", "sheen:\n  roughness: -0.1\n", "sheen.roughness"},
		{"subsurface amount", "subsurface:\n  amount: 2\n", "subsurface.amount"},
		{"subsurface color", "subsurface:\n  amount: 0.5\n  color: nope\n", "subsurface.color"},
		{"subsurface radius", "subsurface:\n  amount: 0.5\n  radius: -1\n", "subsurface.radius"},
		{"shader sheen", "shader: shaders/a.wgsl\nsheen: {}\n", "sheen"},
		{"shader subsurface", "shader: shaders/a.wgsl\nsubsurface:\n  amount: 0.5\n", "subsurface"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resource.Parse([]byte("type: material\nversion: 1\n" + tc.body))
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("Parse error = %v, want *loaderr.Error with field %q", err, tc.field)
			}
		})
	}
}

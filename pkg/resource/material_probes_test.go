package resource_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo/core"
)

func TestMaterialBevelAndAmbientOcclusionRoundTripAndDefaults(t *testing.T) {
	raw := []byte(resource.SchemaComment + "\n" + `type: material
version: 1
name: Crate
bevel:
  radius: 0.05
  samples: 8
ambientOcclusion:
  radius: 0.5
  strength: 0.75
  color: '#203010'
  samples: 16
`)
	m, err := resource.ParseAs[*resource.Material](raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if m.Bevel == nil || *m.Bevel != (resource.BevelSettings{Radius: 0.05, Samples: 8}) {
		t.Fatalf("Bevel = %#v", m.Bevel)
	}
	if a := m.AmbientOcclusion; a == nil || a.Radius != 0.5 || a.EffectiveStrength() != 0.75 || a.ParsedColor() != core.RGB(0x203010) || a.Samples != 16 {
		t.Fatalf("AmbientOcclusion = %#v", a)
	}
	encoded, err := resource.Encode(m)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(encoded, raw) {
		t.Fatalf("Encode round-trip differed:\n--- want\n%s\n--- got\n%s", raw, encoded)
	}
	clone := resource.Clone(m)
	clone.Bevel.Radius = 1
	*clone.AmbientOcclusion.Strength = 0
	if m.Bevel.Radius != 0.05 || m.AmbientOcclusion.EffectiveStrength() != 0.75 {
		t.Fatal("Clone shares the bevel or ambient occlusion block with its source")
	}

	defaults, err := resource.ParseAs[*resource.Material]([]byte("type: material\nversion: 1\nbevel: {}\nambientOcclusion: {}\n"))
	if err != nil {
		t.Fatalf("Parse defaults: %v", err)
	}
	if a := defaults.AmbientOcclusion; a.EffectiveStrength() != 1 || a.ParsedColor() != core.RGB(0) || a.Radius != 0 || a.Samples != 0 || *defaults.Bevel != (resource.BevelSettings{}) {
		t.Fatalf("defaults = %#v, %#v", defaults.Bevel, a)
	}
}

func TestMaterialBevelAndAmbientOcclusionValidation(t *testing.T) {
	for _, tc := range []struct{ name, body, field string }{
		{"bevel radius", "bevel:\n  radius: -0.1\n", "bevel.radius"},
		{"infinite bevel radius", "bevel:\n  radius: .inf\n", "bevel.radius"},
		{"bevel samples", "bevel:\n  samples: 129\n", "bevel.samples"},
		{"AO radius", "ambientOcclusion:\n  radius: -1\n", "ambientOcclusion.radius"},
		{"AO strength", "ambientOcclusion:\n  strength: 1.5\n", "ambientOcclusion.strength"},
		{"AO color", "ambientOcclusion:\n  color: nope\n", "ambientOcclusion.color"},
		{"AO samples", "ambientOcclusion:\n  samples: -1\n", "ambientOcclusion.samples"},
		{"shader bevel", "shader: shaders/a.wgsl\nbevel: {}\n", "bevel"},
		{"shader AO", "shader: shaders/a.wgsl\nambientOcclusion: {}\n", "ambientOcclusion"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resource.Parse([]byte("type: material\nversion: 1\n" + tc.body))
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("Parse error = %v, want *loaderr.Error with field %q", err, tc.field)
			}
		})
	}
	for _, body := range []string{"bevel:\n  width: 1\n", "ambientOcclusion:\n  distance: 1\n"} {
		if _, err := resource.Parse([]byte("type: material\nversion: 1\n" + body)); err == nil {
			t.Errorf("Parse accepted the unknown field in %q", body)
		}
	}
}

package resource_test

import (
	"bytes"
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo/core"
)

func TestMaterialFeaturesRoundTripAndDefaults(t *testing.T) {
	raw := []byte(resource.SchemaComment + "\n" + `type: material
version: 1
name: Velvet leaf metal
baseColor: '#7a1f3d'
metallic: 0.5
roughness: 0.4
doubleSided: true
rim:
  amount: 0.6
  tint: 0.5
backlight:
  color: '#ff9966'
  strength: 1.25
anisotropy:
  strength: -0.8
  rotation: 0.75
`)
	m, err := resource.ParseAs[*resource.Material](raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if m.Rim == nil || m.Rim.Amount != 0.6 || m.Rim.Tint != 0.5 {
		t.Fatalf("Rim = %#v, want {Amount:0.6 Tint:0.5}", m.Rim)
	}
	if m.Backlight == nil || m.Backlight.Color != "#ff9966" || m.Backlight.EffectiveStrength() != 1.25 {
		t.Fatalf("Backlight = %#v, want color #ff9966 strength 1.25", m.Backlight)
	}
	if c, ok := m.Backlight.ParsedColor(); !ok || c != core.RGB(0xff9966) {
		t.Fatalf("Backlight.ParsedColor() = (%#x, %v), want (#ff9966, true)", uint32(c), ok)
	}
	if m.Anisotropy == nil || m.Anisotropy.Strength != -0.8 || m.Anisotropy.Rotation != 0.75 {
		t.Fatalf("Anisotropy = %#v, want {Strength:-0.8 Rotation:0.75}", m.Anisotropy)
	}

	encoded, err := resource.Encode(m)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(encoded, raw) {
		t.Fatalf("Encode round-trip differed:\n--- want\n%s\n--- got\n%s", raw, encoded)
	}

	// Default backlight strength (nil -> 1) and boundary values.
	boundary := []byte(`type: material
version: 1
rim:
  amount: 1
  tint: 0
backlight:
  color: '#b8ff66'
anisotropy:
  strength: 1
  rotation: -1.5707964
`)
	m2, err := resource.ParseAs[*resource.Material](boundary)
	if err != nil {
		t.Fatalf("Parse boundary: %v", err)
	}
	if m2.Backlight == nil || m2.Backlight.Strength != nil || m2.Backlight.EffectiveStrength() != 1 {
		t.Fatalf("Backlight default strength = %v (ptr %v), want 1 (nil)", m2.Backlight.EffectiveStrength(), m2.Backlight.Strength)
	}
	var nilBacklight *resource.BacklightSettings
	if nilBacklight.EffectiveStrength() != 1 {
		t.Fatalf("nil BacklightSettings.EffectiveStrength() = %v, want 1", nilBacklight.EffectiveStrength())
	}
	if _, ok := nilBacklight.ParsedColor(); ok {
		t.Fatal("nil BacklightSettings.ParsedColor() reported ok")
	}
}

func TestMaterialFeaturesValidationAndShaderRefusal(t *testing.T) {
	cases := []struct {
		name  string
		extra string
		field string
	}{
		{"rim amount negative", "rim:\n  amount: -0.1\n", "rim.amount"},
		{"rim amount above 1", "rim:\n  amount: 1.1\n", "rim.amount"},
		{"rim amount NaN", "rim:\n  amount: .nan\n", "rim.amount"},
		{"rim amount Inf", "rim:\n  amount: .inf\n", "rim.amount"},
		{"rim tint negative", "rim:\n  tint: -0.2\n", "rim.tint"},
		{"rim tint above 1", "rim:\n  tint: 1.5\n", "rim.tint"},
		{"rim tint NaN", "rim:\n  tint: .nan\n", "rim.tint"},
		{"backlight bad color", "backlight:\n  color: notacolor\n", "backlight.color"},
		{"backlight negative strength", "backlight:\n  color: '#ffffff'\n  strength: -0.5\n", "backlight.strength"},
		{"backlight NaN strength", "backlight:\n  color: '#ffffff'\n  strength: .nan\n", "backlight.strength"},
		{"backlight Inf strength", "backlight:\n  color: '#ffffff'\n  strength: .inf\n", "backlight.strength"},
		{"anisotropy below -1", "anisotropy:\n  strength: -1.1\n", "anisotropy.strength"},
		{"anisotropy above 1", "anisotropy:\n  strength: 1.1\n", "anisotropy.strength"},
		{"anisotropy strength NaN", "anisotropy:\n  strength: .nan\n", "anisotropy.strength"},
		{"anisotropy strength Inf", "anisotropy:\n  strength: .inf\n", "anisotropy.strength"},
		{"anisotropy rotation NaN", "anisotropy:\n  rotation: .nan\n", "anisotropy.rotation"},
		{"anisotropy rotation Inf", "anisotropy:\n  rotation: -.inf\n", "anisotropy.rotation"},
		{"shader with rim", "shader: shaders/custom.wgsl\nrim:\n  amount: 0.5\n", "rim"},
		{"shader with backlight", "shader: shaders/custom.wgsl\nbacklight:\n  color: '#ff9966'\n", "backlight"},
		{"shader with anisotropy", "shader: shaders/custom.wgsl\nanisotropy:\n  strength: 0.5\n", "anisotropy"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resource.Parse([]byte("type: material\nversion: 1\n" + tc.extra))
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("Parse error = %v, want *loaderr.Error with field %q", err, tc.field)
			}
		})
	}

	// Direct Validate checks with non-finite floats constructed in Go.
	nan := float32(math.NaN())
	m := &resource.Material{
		Header:    resource.NewHeader(resource.KindMaterial),
		Backlight: &resource.BacklightSettings{Color: "#ffffff", Strength: &nan},
	}
	var le *loaderr.Error
	if err := m.Validate(); !errors.As(err, &le) || le.Field != "backlight.strength" {
		t.Fatalf("Validate(NaN backlight.strength) = %v, want field backlight.strength", err)
	}
}

func TestCloneMaterialDeepCopiesFeatures(t *testing.T) {
	str := float32(1.5)
	orig := &resource.Material{
		Header:     resource.NewHeader(resource.KindMaterial),
		Rim:        &resource.RimSettings{Amount: 0.6, Tint: 0.4},
		Backlight:  &resource.BacklightSettings{Color: "#ff9966", Strength: &str},
		Anisotropy: &resource.AnisotropySettings{Strength: 0.8, Rotation: 0.25},
	}
	cp := resource.Clone(orig)
	if cp.Rim == orig.Rim || cp.Backlight == orig.Backlight || cp.Backlight.Strength == orig.Backlight.Strength || cp.Anisotropy == orig.Anisotropy {
		t.Fatal("Clone shared feature pointers with original material")
	}
	cp.Rim.Amount = 0.1
	*cp.Backlight.Strength = 0.2
	cp.Anisotropy.Strength = -0.5
	if orig.Rim.Amount != 0.6 || *orig.Backlight.Strength != 1.5 || orig.Anisotropy.Strength != 0.8 {
		t.Fatalf("mutating clone mutated original: %#v", orig)
	}
}

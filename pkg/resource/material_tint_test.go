package resource_test

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo/core"
)

func TestMaterialTintMaskParseAndRoundTrip(t *testing.T) {
	src := []byte("type: material\nversion: 1\ntintMask:\n  texture: textures/knight_mask.png\n  colors: ['#c03030', white]\n")
	m, err := resource.ParseAs[*resource.Material](src)
	if err != nil {
		t.Fatal(err)
	}
	if m.TintMask == nil || m.TintMask.Texture != "textures/knight_mask.png" {
		t.Fatalf("TintMask = %+v, want the knight mask", m.TintMask)
	}
	want := [resource.MaxTintColors]core.Color{core.RGB(0xc03030), core.RGB(0xffffff), core.RGB(0xffffff), core.RGB(0xffffff)}
	if got := m.TintMask.ParsedColors(); got != want {
		t.Errorf("ParsedColors() = %v, want %v with the unset regions white", got, want)
	}
	if got := (*resource.TintMask)(nil).ParsedColors(); got != [resource.MaxTintColors]core.Color{core.RGB(0xffffff), core.RGB(0xffffff), core.RGB(0xffffff), core.RGB(0xffffff)} {
		t.Errorf("nil ParsedColors() = %v, want white", got)
	}
	enc, err := resource.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	back, err := resource.ParseAs[*resource.Material](enc)
	if err != nil {
		t.Fatalf("parse encoded material: %v\n%s", err, enc)
	}
	enc2, err := resource.Encode(back)
	if err != nil {
		t.Fatal(err)
	}
	if string(enc) != string(enc2) {
		t.Errorf("round trip changed the material:\n%s\nvs\n%s", enc, enc2)
	}
}

func TestMaterialTintMaskValidation(t *testing.T) {
	cases := []struct{ name, extra, field string }{
		{"no texture", "tintMask:\n  colors: ['#ff0000']\n", "tintMask.texture"},
		{"absolute texture", "tintMask:\n  texture: /abs/mask.png\n", "tintMask.texture"},
		{"too many colors", "tintMask:\n  texture: m.png\n  colors: [red, green, blue, white, black]\n", "tintMask.colors"},
		{"bad color", "tintMask:\n  texture: m.png\n  colors: [red, notacolor]\n", "tintMask.colors[1]"},
		{"shader with tintMask", "shader: shaders/custom.wgsl\ntintMask:\n  texture: m.png\n", "tintMask"},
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
}

func TestCloneMaterialDeepCopiesTintMask(t *testing.T) {
	orig := &resource.Material{
		Header:   resource.NewHeader(resource.KindMaterial),
		TintMask: &resource.TintMask{Texture: "m.png", Colors: []string{"#ff0000", "#00ff00"}},
	}
	cp := resource.Clone(orig)
	if cp.TintMask == orig.TintMask {
		t.Fatal("Clone shares the tint mask with the original")
	}
	cp.TintMask.Colors[0] = "#0000ff"
	cp.TintMask.Texture = "other.png"
	if orig.TintMask.Colors[0] != "#ff0000" || orig.TintMask.Texture != "m.png" {
		t.Fatalf("editing the clone changed the original: %+v", orig.TintMask)
	}
}

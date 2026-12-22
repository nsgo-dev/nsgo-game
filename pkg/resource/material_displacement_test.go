package resource_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

func TestDisplacementMapRoundTrip(t *testing.T) {
	r, err := resource.Parse([]byte("type: material\nversion: 1\ndisplacement:\n  texture: textures/relief.png\n  scale: 0\n  midlevel: 0\n  vector: true\n"))
	if err != nil {
		t.Fatal(err)
	}
	m := r.(*resource.Material)
	if d := m.Displacement; d == nil || d.Texture != "textures/relief.png" || d.Scale == nil || d.EffectiveScale() != 0 || d.Midlevel == nil || d.EffectiveMidlevel() != 0 || !d.Vector {
		t.Fatalf("Displacement = %+v, want the explicit zeros kept", d)
	}
	data, err := resource.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	again, err := resource.Parse(data)
	if err != nil {
		t.Fatalf("parse of %s: %v", data, err)
	}
	if !reflect.DeepEqual(m, again) {
		t.Fatalf("round trip changed the material:\n%+v\n%+v", m, again)
	}
	r, err = resource.Parse([]byte("type: material\nversion: 1\ndisplacement:\n  texture: textures/relief.png\n"))
	if err != nil {
		t.Fatal(err)
	}
	if d := r.(*resource.Material).Displacement; d.EffectiveScale() != resource.DefaultDisplacementScale || d.EffectiveMidlevel() != resource.DefaultDisplacementMidlevel || d.Vector {
		t.Fatalf("Displacement = %+v, want the defaults", d)
	}
}

func TestDisplacementMapValidation(t *testing.T) {
	for _, tc := range []struct{ name, extra, field string }{
		{"no texture", "displacement:\n  scale: 1\n", "displacement.texture"},
		{"absolute texture", "displacement:\n  texture: /relief.png\n", "displacement.texture"},
		{"infinite scale", "displacement:\n  texture: a.png\n  scale: .inf\n", "displacement.scale"},
		{"NaN midlevel", "displacement:\n  texture: a.png\n  midlevel: .nan\n", "displacement.midlevel"},
		{"triplanar vector", "displacement:\n  texture: a.png\n  vector: true\nuv:\n  triplanar: true\n", "displacement.vector"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resource.Parse([]byte("type: material\nversion: 1\n" + tc.extra))
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("Parse error = %v, want *loaderr.Error with field %q", err, tc.field)
			}
		})
	}
	for name, extra := range map[string]string{
		"unknown field": "displacement:\n  texture: a.png\n  strength: 1\n",
		"custom shader": "shader: shaders/a.wgsl\ndisplacement:\n  texture: a.png\n",
	} {
		if _, err := resource.Parse([]byte("type: material\nversion: 1\n" + extra)); err == nil {
			t.Errorf("%s: Parse succeeded, want an error", name)
		}
	}
}

func TestCloneMaterialDeepCopiesDisplacementMap(t *testing.T) {
	scale, mid := float32(0.04), float32(0.25)
	orig := &resource.Material{
		Header:       resource.NewHeader(resource.KindMaterial),
		Displacement: &resource.DisplacementMap{Texture: "h.png", Scale: &scale, Midlevel: &mid},
	}
	cp := resource.Clone(orig)
	if !reflect.DeepEqual(orig, cp) {
		t.Fatalf("Clone = %+v, want %+v", cp.Displacement, orig.Displacement)
	}
	if cp.Displacement == orig.Displacement || cp.Displacement.Scale == orig.Displacement.Scale || cp.Displacement.Midlevel == orig.Displacement.Midlevel {
		t.Fatal("Clone shares the displacement map with the original")
	}
}

package resource_test

import (
	"bytes"
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

func TestProceduralMaterialRoundTrip(t *testing.T) {
	data := []byte(`type: material
version: 1
name: Marble
roughness: 0.4
procedural:
    kind: noise
    size: 128
    scale: 4
    colors:
        - '#f2efe9'
        - '#9a9590'
        - '#4a4744'
    seed: 42
    octaves: 6
`)
	m, err := resource.ParseAs[*resource.Material](data)
	if err != nil {
		t.Fatal(err)
	}
	if p := m.Procedural; p == nil || p.Kind != "noise" || p.Size != 128 || p.Seed != 42 || p.Octaves != 6 || len(p.Colors) != 3 {
		t.Fatalf("procedural = %+v", m.Procedural)
	}
	out, err := resource.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	again, err := resource.ParseAs[*resource.Material](out)
	if err != nil {
		t.Fatal(err)
	}
	out2, err := resource.Encode(again)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, out2) {
		t.Fatalf("second save differs:\n%s\nfirst:\n%s", out2, out)
	}
}

func TestProceduralMaterialValidation(t *testing.T) {
	for _, tc := range []struct{ name, yaml, field string }{
		{"unknown kind", "procedural:\n  kind: voronoi\n  colors: ['#fff', '#000']\n", "procedural.kind"},
		{"size not a power of two", "procedural:\n  kind: checker\n  size: 100\n  colors: ['#fff', '#000']\n", "procedural.size"},
		{"size negative", "procedural:\n  kind: checker\n  size: -16\n  colors: ['#fff', '#000']\n", "procedural.size"},
		{"size too small", "procedural:\n  kind: checker\n  size: 8\n  scale: 2\n  colors: ['#fff', '#000']\n", "procedural.size"},
		{"size too large", "procedural:\n  kind: gradient\n  size: 4096\n  colors: ['#fff', '#000']\n", "procedural.size"},
		{"checker scale does not divide size", "procedural:\n  kind: checker\n  size: 64\n  scale: 3\n  colors: ['#fff', '#000']\n", "procedural.scale"},
		{"checker scale not whole", "procedural:\n  kind: checker\n  size: 64\n  scale: 2.5\n  colors: ['#fff', '#000']\n", "procedural.scale"},
		{"checker scale negative", "procedural:\n  kind: checker\n  size: 64\n  scale: -2\n  colors: ['#fff', '#000']\n", "procedural.scale"},
		{"checker scale nan", "procedural:\n  kind: checker\n  size: 64\n  scale: .nan\n  colors: ['#fff', '#000']\n", "procedural.scale"},
		{"noise scale not finite", "procedural:\n  kind: noise\n  scale: .inf\n  colors: ['#fff', '#000']\n", "procedural.scale"},
		{"noise scale nan", "procedural:\n  kind: noise\n  scale: .nan\n  colors: ['#fff', '#000']\n", "procedural.scale"},
		{"noise scale negative", "procedural:\n  kind: noise\n  scale: -1\n  colors: ['#fff', '#000']\n", "procedural.scale"},
		{"scale on gradient", "procedural:\n  kind: gradient\n  scale: 4\n  colors: ['#fff', '#000']\n", "procedural.scale"},
		{"nan scale on gradient", "procedural:\n  kind: gradient\n  scale: .nan\n  colors: ['#fff', '#000']\n", "procedural.scale"},
		{"checker with three colors", "procedural:\n  kind: checker\n  colors: ['#fff', '#000', '#f00']\n", "procedural.colors"},
		{"gradient with one color", "procedural:\n  kind: gradient\n  colors: ['#fff']\n", "procedural.colors"},
		{"noise with nine colors", "procedural:\n  kind: noise\n  colors: ['#000', '#111', '#222', '#333', '#444', '#555', '#666', '#777', '#888']\n", "procedural.colors"},
		{"bad color", "procedural:\n  kind: gradient\n  colors: ['#fff', 'notacolor']\n", "procedural.colors[1]"},
		{"seed on checker", "procedural:\n  kind: checker\n  seed: 3\n  colors: ['#fff', '#000']\n", "procedural.seed"},
		{"octaves on gradient", "procedural:\n  kind: gradient\n  octaves: 2\n  colors: ['#fff', '#000']\n", "procedural.octaves"},
		{"octaves negative", "procedural:\n  kind: noise\n  octaves: -1\n  colors: ['#fff', '#000']\n", "procedural.octaves"},
		{"octaves out of range", "procedural:\n  kind: noise\n  octaves: 9\n  colors: ['#fff', '#000']\n", "procedural.octaves"},
		{"direction on noise", "procedural:\n  kind: noise\n  direction: vertical\n  colors: ['#fff', '#000']\n", "procedural.direction"},
		{"unknown direction", "procedural:\n  kind: gradient\n  direction: diagonal\n  colors: ['#fff', '#000']\n", "procedural.direction"},
		{"unknown field", "procedural:\n  kind: gradient\n  colours: ['#fff', '#000']\n", ""},
		{"with texture", "texture: textures/floor.png\nprocedural:\n  kind: checker\n  colors: ['#fff', '#000']\n", "procedural"},
		{"with shader", "shader: shaders/water.wgsl\nprocedural:\n  kind: checker\n  colors: ['#fff', '#000']\n", "procedural"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resource.Parse([]byte("type: material\nversion: 1\n" + tc.yaml))
			if err == nil {
				t.Fatal("Parse accepted the material")
			}
			if tc.field == "" {
				return
			}
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("Parse error = %v, want a *loaderr.Error for field %s", err, tc.field)
			}
		})
	}
	for _, ok := range []string{
		"procedural:\n  kind: checker\n  colors: ['#fff', '#000']\n",
		"procedural:\n  kind: checker\n  size: 16\n  scale: 16\n  colors: ['#fff', '#000']\n",
		"procedural:\n  kind: gradient\n  direction: radial\n  colors: ['#fff', '#888', '#000']\n",
		"procedural:\n  kind: noise\n  scale: 2.5\n  seed: 9\n  octaves: 8\n  colors: ['#000', '#111', '#222', '#333', '#444', '#555', '#666', '#777']\n",
	} {
		if _, err := resource.Parse([]byte("type: material\nversion: 1\n" + ok)); err != nil {
			t.Errorf("Parse(%q) = %v, want nil", ok, err)
		}
	}

	var nilSpec *resource.ProceduralTexture
	var le *loaderr.Error
	if err := nilSpec.Validate(); !errors.As(err, &le) || le.Field != "procedural" {
		t.Errorf("(*ProceduralTexture)(nil).Validate() = %v, want a *loaderr.Error for procedural", err)
	}
	negZero := resource.ProceduralTexture{Kind: "gradient", Scale: math.Copysign(0, -1), Colors: []string{"#fff", "#000"}}
	if r := negZero.Resolved(); math.Signbit(r.Scale) {
		t.Errorf("gradient Resolved().Scale kept negative zero: %v", r.Scale)
	}
}

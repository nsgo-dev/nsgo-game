package resource_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

func TestMaterialRenderFlagsYAMLRoundTrip(t *testing.T) {
	const src = `type: material
version: 1
name: UnlitHUD
baseColor: "#ff0000"
unlit: true
noFog: true
noToneMap: true
flatShading: true
dithering: true
`
	m, err := resource.ParseAs[*resource.Material]([]byte(src))
	if err != nil {
		t.Fatalf("ParseAs: %v", err)
	}
	if !m.NoFog || !m.NoToneMap || !m.FlatShading || !m.Dithering {
		t.Fatalf("decoded flags = (NoFog=%v NoToneMap=%v FlatShading=%v Dithering=%v), want all true",
			m.NoFog, m.NoToneMap, m.FlatShading, m.Dithering)
	}
	cp := resource.Clone(m)
	if !cp.NoFog || !cp.NoToneMap || !cp.FlatShading || !cp.Dithering {
		t.Fatalf("cloned flags = (NoFog=%v NoToneMap=%v FlatShading=%v Dithering=%v), want all true",
			cp.NoFog, cp.NoToneMap, cp.FlatShading, cp.Dithering)
	}
	enc, err := resource.Encode(m)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	m2, err := resource.ParseAs[*resource.Material](enc)
	if err != nil {
		t.Fatalf("ParseAs round-trip: %v", err)
	}
	if !m2.NoFog || !m2.NoToneMap || !m2.FlatShading || !m2.Dithering {
		t.Fatalf("round-tripped flags = (NoFog=%v NoToneMap=%v FlatShading=%v Dithering=%v), want all true",
			m2.NoFog, m2.NoToneMap, m2.FlatShading, m2.Dithering)
	}
}

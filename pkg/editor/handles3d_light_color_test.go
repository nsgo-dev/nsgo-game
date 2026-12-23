package editor

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

func TestLightIconColorLinear(t *testing.T) {
	pal := theme.Dark()

	hdr := [3]float32{2.0, 0.0, 0.0}
	if got := lightIconColor(pal, &sceneformat.LightDoc{Kind: sceneformat.LightPoint, ColorLinear: &hdr}); got != core.RGBA(0xff0000, 1) {
		t.Fatalf("lightIconColor HDR red = %#08x, want %#08x", uint32(got), uint32(core.RGBA(0xff0000, 1)))
	}

	if got := lightIconColor(pal, &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Color: "color(srgb-linear 0 1 0)"}); got != core.RGBA(0x00ff00, 1) {
		t.Fatalf("lightIconColor color(srgb-linear) green = %#08x, want %#08x", uint32(got), uint32(core.RGBA(0x00ff00, 1)))
	}
}

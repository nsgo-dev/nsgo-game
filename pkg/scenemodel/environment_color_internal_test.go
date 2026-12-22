package scenemodel

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// A currentColor expression parses as a deferred NSGo color without RGBA channels; reading its components panics, so environment colors fall back to white like any other unreadable color.
func TestParseCSSLinearRGBDeferredColorFallsBackToWhite(t *testing.T) {
	white := math3d.Vec3{X: 1, Y: 1, Z: 1}
	for _, css := range []string{"currentColor", "color-mix(in srgb, currentColor 50%, red)"} {
		if got := parseCSSLinearRGB(css); got != white {
			t.Fatalf("parseCSSLinearRGB(%q) = %v, want %v", css, got, white)
		}
	}
}

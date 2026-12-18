package scenemodel

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestQuantizeSkinWeights(t *testing.T) {
	third := float32(1.0 / 3)
	for _, tc := range []struct {
		name  string
		w     math3d.Vec4
		total uint32
		want  [4]uint32
	}{
		{"single", math3d.Vec4{Y: 1}, 255, [4]uint32{0, 255, 0, 0}},
		{"halves", math3d.Vec4{X: 0.5, Y: 0.5}, 255, [4]uint32{128, 127, 0, 0}},
		{"thirds u8", math3d.Vec4{X: third, Y: third, Z: third}, 255, [4]uint32{85, 85, 85, 0}},
		{"thirds u16", math3d.Vec4{X: third, Y: third, Z: third}, 65535, [4]uint32{21845, 21845, 21845, 0}},
		{"quarters", math3d.Vec4{X: 0.25, Y: 0.25, Z: 0.25, W: 0.25}, 255, [4]uint32{64, 64, 64, 63}},
		{"largest remainder", math3d.Vec4{X: 0.55, Y: 0.3, Z: 0.15}, 255, [4]uint32{140, 77, 38, 0}},
		{"unnormalized", math3d.Vec4{X: 2, Y: 2}, 255, [4]uint32{128, 127, 0, 0}},
		{"negative clamped", math3d.Vec4{X: -0.2, Y: 0.6, Z: 0.6}, 255, [4]uint32{0, 128, 127, 0}},
		{"zero", math3d.Vec4{}, 65535, [4]uint32{65535, 0, 0, 0}},
		{"nan", math3d.Vec4{X: float32(math.NaN()), Y: 1}, 255, [4]uint32{0, 255, 0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := quantizeSkinWeights(tc.w, tc.total)
			if got != tc.want {
				t.Fatalf("quantizeSkinWeights(%v, %d) = %v, want %v", tc.w, tc.total, got, tc.want)
			}
			if s := got[0] + got[1] + got[2] + got[3]; s != tc.total {
				t.Fatalf("sum = %d, want %d", s, tc.total)
			}
		})
	}
}

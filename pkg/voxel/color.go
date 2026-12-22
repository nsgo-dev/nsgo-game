package voxel

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
)

// white is the linear RGB color of a block without a color of its own.
var white = math3d.Vec3{X: 1, Y: 1, Z: 1}

// parseBlockColor converts s, an opaque CSS color in sRGB as core.ParseColor reads it, into linear RGB. An empty s is white.
func parseBlockColor(s string) (math3d.Vec3, error) {
	if s == "" {
		return white, nil
	}
	c, err := core.ParseColor(s)
	if err != nil {
		return math3d.Vec3{}, err
	}
	r, g, b, a := c.Components()
	if a < 1 {
		return math3d.Vec3{}, fmt.Errorf("%q is not opaque", s)
	}
	return math3d.Vec3{X: srgbToLinear(r), Y: srgbToLinear(g), Z: srgbToLinear(b)}, nil
}

// srgbToLinear converts one sRGB channel in [0, 1] to linear light.
func srgbToLinear(c float64) float32 {
	if c <= 0.04045 {
		return float32(c / 12.92)
	}
	return float32(math.Pow((c+0.055)/1.055, 2.4))
}

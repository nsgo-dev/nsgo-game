package softraster

import (
	"fmt"
	"image"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	// MaxSide is the largest width or height RenderRGBA accepts, in pixels.
	MaxSide = 8192
	// MaxPixels is the largest width times height RenderRGBA accepts.
	MaxPixels = 4096 * 4096
)

// RenderRGBA plays a recorded core.Drawing into a width by height RGBA image over background with [Rasterize]. A zero or transparent background leaves the image transparent. It refuses a size that is not positive, exceeds MaxSide pixels on a side, or MaxPixels in all.
func RenderRGBA(d *core.Drawing, width, height int, background core.Color) (*image.RGBA, error) {
	if err := checkSize(width, height); err != nil {
		return nil, err
	}
	img, _ := Rasterize(d, width, height, background)
	return img, nil
}

// checkSize reports an error when width by height is not a size RenderRGBA accepts: either side not positive or above MaxSide, or more than MaxPixels in all.
func checkSize(width, height int) error {
	if width > MaxSide || height > MaxSide || int64(width)*int64(height) > MaxPixels {
		return fmt.Errorf("softraster: render size %dx%d exceeds maximum (%dx%d, %d pixels)", width, height, MaxSide, MaxSide, MaxPixels)
	}
	if width <= 0 || height <= 0 {
		return fmt.Errorf("softraster: render size %dx%d must be positive", width, height)
	}
	return nil
}

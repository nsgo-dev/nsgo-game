package softraster_test

import (
	"fmt"
	"image/color"

	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo/core"
)

// RenderRGBA rasterizes a recorded drawing over a background without a window or GPU, as MCP screenshots and store captures do.
func ExampleRenderRGBA() {
	d := (&core.Drawing{}).SetFillColor(core.RGB(0xff0000)).FillRect(2, 2, 4, 4)
	img, err := softraster.RenderRGBA(d, 8, 8, core.RGB(0x000000))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(img.RGBAAt(3, 3), img.RGBAAt(0, 0))
	// Output:
	// {255 0 0 255} {0 0 0 255}
}

// Rasterize also reports the operations it could not draw, so a caller can tell the image is partial.
func ExampleRasterize() {
	d := (&core.Drawing{}).SetFillColor(core.RGB(0xffffff)).FillText("hi", 0, 8, core.Font{Size: 8})
	_, skipped := softraster.Rasterize(d, 16, 16, 0)
	fmt.Println(skipped.Ops)
	// Output:
	// map[DrawFillText:1]
}

// RenderOps is the rasterizer behind gametest goldens: it also draws bitmap text, ellipses, vertices and additive blending.
func ExampleRenderOps() {
	d := (&core.Drawing{}).SetFillColor(core.RGB(0x00ff00)).FillRect(0, 0, 4, 4)
	img := softraster.RenderOps(4, 4, d, softraster.Options{Background: color.RGBA{A: 255}})
	fmt.Println(img.RGBAAt(1, 1))
	// Output:
	// {0 255 0 255}
}

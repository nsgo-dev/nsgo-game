package softraster_test

import (
	"fmt"
	"image"
	"image/color"

	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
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

// RenderOpsReport also counts the ops shaded by programs it cannot draw on the CPU. A sprite color matrix has a CPU version, so the white sprite comes out inverted with or without -tags nsgo_noshader, and nothing is counted.
func ExampleRenderOpsReport() {
	px := image.NewRGBA(image.Rect(0, 0, 1, 1))
	copy(px.Pix, []uint8{255, 255, 255, 255})
	s := sprite.NewSprite(sprite.Frame{Name: "white", W: 1, H: 1, Width: 1, Height: 1})
	m := sprite.Invert()
	d := core.NewDrawing(nil)
	(&sprite.Batch{Atlas: &sprite.Atlas{Image: core.ImageSource{Pixels: px}}, Sprites: []*sprite.Sprite{&s}, ColorMatrix: &m}).Draw(d)
	img, rep := softraster.RenderOpsReport(1, 1, d, softraster.Options{})
	fmt.Println(img.RGBAAt(0, 0), len(rep.Unshaded))
	// Output:
	// {0 0 0 255} 0
}

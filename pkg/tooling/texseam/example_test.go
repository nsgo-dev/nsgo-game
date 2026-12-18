package texseam_test

import (
	"fmt"
	"image"
	"image/color"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/texseam"
)

// Check compares a texture's opposite edges with its interior and reports whether the tile repeats without a visible seam.
func ExampleCheck() {
	tile := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			v := uint8(((x%7)*31 + (y%7)*17) % 256)
			tile.SetRGBA(x, y, color.RGBA{R: v, G: v, B: v, A: 255})
		}
	}
	report := texseam.Check(tile)
	fmt.Println(report.Pass)
	// Output: true
}

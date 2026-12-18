package spriteframes_test

import (
	"fmt"
	"image"
	"image/color"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/spriteframes"
)

// ChromaKey copies frames with the key colour made transparent; each pixel is keyed on its own, so holes enclosed by the subject are cleared too.
func ExampleChromaKey() {
	green := color.NRGBA{G: 255, A: 255}
	frame := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			frame.SetNRGBA(x, y, green)
		}
	}
	out, err := spriteframes.ChromaKey([]*image.NRGBA{frame}, spriteframes.KeyOptions{Color: green, Tolerance: 40})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(len(out), out[0].NRGBAAt(0, 0).A)
	// Output: 1 0
}

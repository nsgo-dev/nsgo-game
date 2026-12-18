package proctex_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/proctex"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

// A checker with 8 cells per side on a 64 pixel texture has 8 pixel cells, starting with the first color in the top-left corner.
func ExampleGenerate() {
	img, err := proctex.Generate(resource.ProceduralTexture{Kind: "checker", Size: 64, Scale: 8, Colors: []string{"#d8d8d8", "#3a3a3a"}})
	if err != nil {
		panic(err)
	}
	fmt.Println(img.Bounds().Dx(), img.NRGBAAt(0, 0), img.NRGBAAt(8, 0))
	// Output: 64 {216 216 216 255} {58 58 58 255}
}

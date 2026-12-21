package flash_test

import (
	"fmt"
	"image"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y/flash"
)

// A cutscene renderer checks its frames as it renders them, then prints every failing window.
func ExampleAnalyzer() {
	a, err := flash.New(flash.Options{FrameRate: 30, Viewing: flash.ViewingDesktop})
	if err != nil {
		panic(err)
	}
	for i := range 60 {
		frame := image.NewNRGBA(image.Rect(0, 0, 64, 36))
		if i/3%2 == 1 { // 5 Hz between black and red
			for p := 0; p < len(frame.Pix); p += 4 {
				frame.Pix[p], frame.Pix[p+3] = 255, 255
			}
		} else {
			for p := 3; p < len(frame.Pix); p += 4 {
				frame.Pix[p] = 255
			}
		}
		if err := a.Add(frame); err != nil {
			panic(err)
		}
	}
	for _, w := range a.Report().Windows {
		fmt.Println(w)
	}
	// Output:
	// flash (frames 0-59): 5 flashes in one second across 100% of a 10-degree field
	// red_flash (frames 0-59): 5 saturated-red flashes in one second across 100% of a 10-degree field
}

package qualityview_test

import (
	"fmt"

	"github.com/nsgo-dev/game/pkg/quality"
	"github.com/nsgo-dev/game/pkg/quality/qualityview"
	"github.com/nsgo-dev/nsgo/core"
)

func Example() {
	low := quality.DefaultPreset(quality.Low)
	scaled := qualityview.ScaleSize(low, core.Size{Width: 640, Height: 360})
	fmt.Printf("%.0fx%.0f\n", scaled.Width, scaled.Height)
	// Output: 320x180
}

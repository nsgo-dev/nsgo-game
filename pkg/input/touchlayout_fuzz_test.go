package input_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
)

func FuzzParseTouchLayout(f *testing.F) {
	fuzztest.SeedGlob(f, "testdata/twinstick.touch.yaml")
	f.Add([]byte(""))
	f.Add([]byte("version: 1\n"))
	f.Add([]byte("version: 1\nbuttons:\n  - name: jump\n    action: jump\n    anchor: bottom-right\n    x: -0.0\n    y: 0\n    radius: 32\n"))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzztest.RoundTripYAML(
			t,
			"ParseTouchLayout",
			data,
			fuzztest.DefaultAllocMult,
			fuzztest.DefaultAllocFloor,
			input.ParseTouchLayout,
			input.EncodeTouchLayout,
		)
	})
}

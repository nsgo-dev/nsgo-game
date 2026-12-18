package gamewidget_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
)

func FuzzParseScreen(f *testing.F) {
	fuzztest.SeedGlob(f, "testdata/*.screen.yaml")
	f.Add([]byte(""))
	f.Add([]byte("version: 1\nname: minimal\n"))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzztest.RoundTripYAML(
			t,
			"ParseScreen",
			data,
			fuzztest.DefaultAllocMult,
			fuzztest.DefaultAllocFloor,
			gamewidget.ParseScreen,
			gamewidget.EncodeScreen,
		)
	})
}

package cues_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/cues"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*cues.Set]{
		Decode: cues.Parse,
		Encode: cues.Encode,
		Files:  []string{"testdata/*.yaml"},
		Doc:    "cues",
	})
}

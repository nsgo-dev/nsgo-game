package ability_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/ability"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*ability.Set]{
		Decode:     ability.Parse,
		Encode:     ability.Encode,
		Files:      []string{"testdata/*.yaml"},
		MaxVersion: ability.CurrentVersion,
		Doc:        "ability",
	})
}

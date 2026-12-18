package animclip_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*animclip.StateMachineDoc]{
		Decode: animclip.ParseStateMachine,
		Encode: animclip.EncodeStateMachine,
		Files:  []string{"testdata/*.states.yaml"},
		Doc:    "animclip",
	})
}

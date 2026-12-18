package input_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/gamepad"
)

func TestActionsReportsControllerDisconnectAndRestore(t *testing.T) {
	var lost, restored []int
	a := &input.Actions{OnControllerLost: func(id int) { lost = append(lost, id) }, OnControllerRestored: func(id int) { restored = append(restored, id) }}
	a.OnGamepads([]gamepad.Pad{{ID: 4}})
	a.OnGamepads(nil)
	a.OnGamepads([]gamepad.Pad{{ID: 4}})
	if len(lost) != 1 || lost[0] != 4 || len(restored) != 1 || restored[0] != 4 {
		t.Fatalf("lost=%v restored=%v", lost, restored)
	}
}

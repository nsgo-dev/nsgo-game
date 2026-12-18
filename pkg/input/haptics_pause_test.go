package input_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
)

func TestHapticsSetPausedStopsAndSuppressesRumble(t *testing.T) {
	h := input.NewHaptics(nil)
	var motors []float32
	h.GamepadRumble = func(low, _ float32, _ time.Duration) { motors = append(motors, low) }
	var haptics int
	h.OnHaptic = func(core.Haptic) { haptics++ }

	h.Rumble(1, 1, time.Second)
	if len(motors) != 1 || motors[0] != 1 || haptics != 1 {
		t.Fatalf("before pause: motors %v, haptics %d", motors, haptics)
	}

	h.SetPaused(true)
	if h.Rumbling() || len(motors) != 2 || motors[1] != 0 {
		t.Fatalf("pause did not stop the rumble: rumbling %v, motors %v", h.Rumbling(), motors)
	}
	h.Medium()
	h.Rumble(1, 1, time.Second)
	h.Update(100 * time.Millisecond)
	if h.Rumbling() || len(motors) != 2 || haptics != 1 {
		t.Fatalf("paused haptics emitted: rumbling %v, motors %v, haptics %d", h.Rumbling(), motors, haptics)
	}

	h.SetPaused(false)
	h.Medium()
	if haptics != 2 {
		t.Fatalf("unpaused Medium emitted %d haptics in total, want 2", haptics)
	}
}

package sceneformat_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestStepEightDirectionQuantizesAndAccelerates(t *testing.T) {
	state := sceneformat.EightDirectionState{}
	cfg := sceneformat.EightDirectionConfig{MaxSpeed: 120, Acceleration: 600, Deceleration: 300, Directions: 8}
	step, err := sceneformat.StepEightDirection(&state, 1, 1, 100*time.Millisecond, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !(step.DirectionX > 0.7) || !(step.DirectionY > 0.7) || !(math.Abs(float64(step.VelocityX-step.VelocityY)) <= 0.001) {
		t.Fatalf("diagonal step = %+v, want equal positive axes", step)
	}
	stop, err := sceneformat.StepEightDirection(&state, 0, 0, 100*time.Millisecond, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !stop.Moving || !(stop.VelocityX > 0) || !(stop.VelocityX < step.VelocityX) {
		t.Fatalf("deceleration = %+v, want a slower non-zero velocity", stop)
	}
}

func TestStepEightDirectionFourWayAndValidation(t *testing.T) {
	state := sceneformat.EightDirectionState{}
	step, err := sceneformat.StepEightDirection(&state, 0.8, 0.9, time.Second, sceneformat.EightDirectionConfig{MaxSpeed: 10, Acceleration: 100, Directions: 4})
	if err != nil {
		t.Fatal(err)
	}
	if step.DirectionX != 0 || step.DirectionY != 1 || step.Angle != 90 {
		t.Fatalf("four-way quantization = %+v, want up", step)
	}
	if _, err := sceneformat.StepEightDirection(&state, 0, 0, time.Second, sceneformat.EightDirectionConfig{Directions: 6}); err == nil {
		t.Fatal("accepted unsupported direction count")
	}
	if _, err := sceneformat.StepEightDirection(&state, float32(math.NaN()), 0, time.Second, sceneformat.EightDirectionConfig{Directions: 8}); err == nil {
		t.Fatal("accepted non-finite input")
	}
}

func speed(r sceneformat.EightDirectionResult) float64 {
	return math.Hypot(float64(r.VelocityX), float64(r.VelocityY))
}

func TestStepEightDirectionUsesLinearRatesAlongTheDiagonal(t *testing.T) {
	cfg := sceneformat.EightDirectionConfig{MaxSpeed: 120, Acceleration: 600, Deceleration: 1000, Directions: 8}
	state := sceneformat.EightDirectionState{}
	step, err := sceneformat.StepEightDirection(&state, 1, 1, 100*time.Millisecond, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := speed(step); !(math.Abs(got-60) <= 0.01) {
		t.Fatalf("diagonal speed after 100ms = %v, want 60 (acceleration 600 along the direction, not per axis)", got)
	}
	// Two half steps reach the same velocity as one full step while the speed is below MaxSpeed.
	halves := sceneformat.EightDirectionState{}
	for range 2 {
		if _, err = sceneformat.StepEightDirection(&halves, 1, 1, 50*time.Millisecond, cfg); err != nil {
			t.Fatal(err)
		}
	}
	if !(math.Abs(float64(halves.VelocityX-state.VelocityX)) <= 0.001) || !(math.Abs(float64(halves.VelocityY-state.VelocityY)) <= 0.001) {
		t.Fatalf("two 50ms steps = %+v, one 100ms step = %+v", halves, state)
	}
	full := sceneformat.EightDirectionState{VelocityX: 120}
	stop, err := sceneformat.StepEightDirection(&full, 0, 0, 100*time.Millisecond, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !(math.Abs(float64(stop.VelocityX)-20) <= 0.01) || stop.VelocityY != 0 {
		t.Fatalf("deceleration from 120 over 100ms = %+v, want 20", stop)
	}
	stop, err = sceneformat.StepEightDirection(&full, 0, 0, 100*time.Millisecond, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if stop.Moving || stop.VelocityX != 0 || stop.VelocityY != 0 {
		t.Fatalf("deceleration 1000 left %+v after 200ms, want a stop", stop)
	}
}

func TestStepEightDirectionRefusesNonFiniteSettings(t *testing.T) {
	state := sceneformat.EightDirectionState{}
	if _, err := sceneformat.StepEightDirection(&state, 1, 0, time.Second, sceneformat.EightDirectionConfig{MaxSpeed: float32(math.Inf(1)), Directions: 8}); err == nil {
		t.Fatal("accepted an infinite maxSpeed")
	}
	if _, err := sceneformat.StepEightDirection(&state, float32(math.NaN()), 0, 0, sceneformat.EightDirectionConfig{Directions: 8}); err == nil {
		t.Fatal("accepted non-finite input with a zero step")
	}
}

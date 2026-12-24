package input

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
)

// TestSetVectorAddsToBoundVectorsUntilCleared checks that an injected vector reaches both binding kinds on the next Step, is clamped, normalized and modified like the vector's other sources, ignores NaN, and stops with ClearVector or Reset.
func TestSetVectorAddsToBoundVectorsUntilCleared(t *testing.T) {
	a := NewActions()
	a.BindVectorSpec("move", VectorSpec{Stick: GamepadStickLeft, Modifiers: []Modifier{{Kind: ModifierNegate}}})
	a.BindAxis("look_x", "look_left", "look_right")
	a.BindVector("look", VectorBinding{X: "look_x"})

	a.SetVector("move", 0.5, -0.25)
	a.SetVector("look", 3, 0)
	if got := a.Vector("move"); got != (math2d.Vec2{}) {
		t.Fatalf("move before Step = %v, want zero", got)
	}
	a.Step()
	if got := a.Vector("move"); got != (math2d.Vec2{X: -0.5, Y: 0.25}) {
		t.Fatalf("move = %v, want the negated injection", got)
	}
	if got := a.Vector("look"); got != (math2d.Vec2{X: 1}) {
		t.Fatalf("look = %v, want x clamped to 1", got)
	}

	a.SetVector("move", 1, 1)
	a.SetVector("move", math.NaN(), 0)
	a.Step()
	if got := a.Vector("move"); !(math.Abs(float64(got.X)+math.Sqrt2/2) <= 1e-6) || !(math.Abs(float64(got.Y)+math.Sqrt2/2) <= 1e-6) {
		t.Fatalf("move = %v, want (1, 1) normalized and negated, the NaN ignored", got)
	}

	a.ClearVector("move")
	a.Step()
	if got := a.Vector("move"); got != (math2d.Vec2{}) {
		t.Fatalf("move after ClearVector = %v, want zero", got)
	}
	a.Reset()
	a.Step()
	if got := a.Vector("look"); got != (math2d.Vec2{}) {
		t.Fatalf("look after Reset = %v, want zero", got)
	}
}

package lagcomp

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo/core"
)

func ExampleLagCompensator() {
	history := NewLagCompensator(LagCompensationConfig{})
	fmt.Println(history.MaxTicks())
	// Output:
	// 32
}

func ExampleLagCompensator_Rewind() {
	history := NewLagCompensator(LagCompensationConfig{
		MaxWindow: 250 * time.Millisecond,
		TickRate:  60,
	})
	history.Record(10, []HitVolume2D{
		{Entity: 1, Shape: physics.CircleShape(physics.Circle{X: 0, Y: 0, R: 1})},
		{Entity: 2, Shape: physics.CircleShape(physics.Circle{X: 10, Y: 0, R: 1})},
	}, nil)
	history.Record(11, []HitVolume2D{
		{Entity: 1, Shape: physics.CircleShape(physics.Circle{X: 0, Y: 0, R: 1})},
		{Entity: 2, Shape: physics.CircleShape(physics.Circle{X: 12, Y: 0, R: 1})},
	}, nil)

	view := history.Rewind(7, 10, 0.5)
	hits := view.Raycast2D(1, core.Point{X: 0, Y: 0}, core.Point{X: 20, Y: 0})
	fmt.Println(view.Rewind().Clamped, len(hits), hits[0].Entity)
	// Output:
	// false 1 2
}

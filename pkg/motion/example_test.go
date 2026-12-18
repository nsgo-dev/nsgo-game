package motion_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/motion"
)

// Wrap carries an object that leaves one side of the play area onto the opposite side, preserving the overshoot so wrapped motion stays rate-independent.
func ExampleWrap() {
	bounds := motion.Bounds{MinX: 0, MinY: 0, MaxX: 100, MaxY: 50}
	wrap := motion.NewWrap(0)
	x, y, wrapped := wrap.Apply(130, -10, bounds)
	fmt.Println(x, y, wrapped)
	// Output: 30 40 true
}

package interp_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/resource/interp"
)

func ExampleInterp_Eval() {
	ease := interp.Interp("cubic_in")
	if !ease.Eases() {
		panic("cubic_in should be a named ease")
	}
	fmt.Println(ease.Eval(0.5), interp.Smooth.Eval(0.5), interp.Step.Eval(0.5))
	// Output: 0.125 0.5 0
}

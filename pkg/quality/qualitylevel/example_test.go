package qualitylevel_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/quality/qualitylevel"
)

func ExampleParseLevel() {
	level, err := qualitylevel.ParseLevel("high")
	if err != nil {
		panic(err)
	}
	fmt.Println(level)
	// Output: high
}

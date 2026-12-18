package savepart_test

import (
	"encoding/json"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/save/savepart"
)

func Example() {
	hp := 100
	part := savepart.StagedFuncPart(
		func() (int, error) { return hp, nil },
		func(v int) (func(), error) { return func() { hp = v }, nil },
		func() { hp = 50 },
	)
	_ = part.LoadState(json.RawMessage(`75`))
	fmt.Println(hp)
	// Output: 75
}

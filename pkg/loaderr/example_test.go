package loaderr_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

func Example() {
	fmt.Println(loaderr.Path("items", 2, "id"))
	// Output: items[2].id
}

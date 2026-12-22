// Package csscolor parses CSS colors in game data into concrete NSGo colors.
package csscolor

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
)

// Parse reads a CSS color like core.ParseColor but refuses currentColor and color-mix() expressions over it. core.ParseColor returns those as deferred colors that only a widget scope can resolve; game data is drawn, baked, animated and serialized outside any scope, where reading a deferred color's channels panics or yields an unrelated color.
func Parse(s string) (core.Color, error) {
	c, err := core.ParseColor(s)
	if err != nil {
		return 0, err
	}
	if c.IsDeferred() {
		return 0, fmt.Errorf("%q is not a concrete color: currentColor has no value in game data", s)
	}
	return c, nil
}

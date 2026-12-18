//go:build !release

package categories_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/stats"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug/categories"
)

func ExampleStats() {
	sheet, _ := stats.NewSheet(stats.Def{Name: "hp", Base: 100})
	cat := categories.Stats(func(entity string) *stats.Sheet {
		if entity == "hero" {
			return sheet
		}
		return nil
	})
	for _, f := range cat.Snapshot("hero") {
		fmt.Printf("%s=%s\n", f.Name, f.Value)
	}
	// Output:
	// hp=100
}

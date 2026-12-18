package inventory_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*inventory.Catalog]{
		Decode:     inventory.Parse,
		Encode:     (*inventory.Catalog).Encode,
		Files:      []string{"testdata/*.yaml"},
		MaxVersion: inventory.CurrentVersion,
		Doc:        "inventory",
	})
}

func TestRecipeFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*inventory.Book]{
		Decode:     inventory.ParseRecipes,
		Encode:     (*inventory.Book).Encode,
		Files:      []string{"testdata/recipes/*.yaml"},
		MaxVersion: inventory.RecipeFormatVersion,
		Doc:        "inventory#recipes",
	})
}

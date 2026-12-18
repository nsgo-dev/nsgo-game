package datatable_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
)

type weaponBonus struct {
	Stat  string `table:"stat"`
	Value int    `table:"value"`
}

type weaponCraft struct {
	Tier int    `table:"tier"`
	Kind string `table:"kind"`
}

type conformanceWeapon struct {
	ID       string         `table:"id"`
	Damage   int            `table:"damage"`
	Cooldown time.Duration  `table:"cooldown"`
	Tags     []string       `table:"tags"`
	Craft    weaponCraft    `table:"craft"`
	Bonuses  []weaponBonus  `table:"bonuses"`
	Stats    map[string]int `table:"stats"`
}

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[[]conformanceWeapon]{
		Decode: func(data []byte) ([]conformanceWeapon, error) {
			return datatable.LoadYAML[conformanceWeapon]("weapons.yaml", data)
		},
		Encode: datatable.MarshalYAML[conformanceWeapon],
		Files:  []string{"testdata/weapons.yaml"},
		Doc:    "datatable",
	})
}

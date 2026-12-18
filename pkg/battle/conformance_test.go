package battle_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/battle"
)

func TestRulesFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*battle.Rules]{
		Decode: battle.ParseRules,
		Encode: battle.EncodeRules,
		Files:  []string{"testdata/rules/*.yaml"},
		Doc:    "battle#rules",
	})
}

func TestStatesFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*battle.StatesFile]{
		Decode: battle.ParseStates,
		Encode: battle.EncodeStates,
		Files:  []string{"testdata/states/*.yaml"},
		Doc:    "battle#states",
	})
}

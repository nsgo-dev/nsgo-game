package rts_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/rts"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*rts.Formations]{
		Decode: rts.ParseFormations,
		Encode: (*rts.Formations).Encode,
		Files:  []string{"testdata/formations.yaml"},
		Doc:    "rts",
	})
}

func TestMapFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*rts.Map]{
		Decode: rts.ParseMap,
		Encode: (*rts.Map).Encode,
		Files:  []string{"testdata/map.yaml"},
		Doc:    "rts#map",
	})
}

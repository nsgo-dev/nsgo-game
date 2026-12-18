package mergegame_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/mergegame"
)

func TestFormatConformance(t *testing.T) {
	t.Run("chains", func(t *testing.T) {
		formattest.Run(t, formattest.Format[mergegame.Document]{Decode: mergegame.Parse, Encode: mergegame.Encode, Files: []string{"testdata/chains/*.yaml"}, Doc: "mergegame"})
	})
	t.Run("generators", func(t *testing.T) {
		formattest.Run(t, formattest.Format[mergegame.Generators]{Decode: mergegame.ParseGenerators, Encode: mergegame.EncodeGenerators, Files: []string{"testdata/generators/*.yaml"}, Doc: "mergegame#generators"})
	})
	t.Run("orders", func(t *testing.T) {
		formattest.Run(t, formattest.Format[mergegame.Orders]{Decode: mergegame.ParseOrders, Encode: mergegame.EncodeOrders, Files: []string{"testdata/orders/*.yaml"}, Doc: "mergegame#orders"})
	})
	t.Run("board", func(t *testing.T) {
		formattest.Run(t, formattest.Format[mergegame.BoardState]{Decode: mergegame.ParseBoard, Encode: mergegame.EncodeBoard, Files: []string{"testdata/board/*.yaml"}, Doc: "mergegame#board"})
	})
}

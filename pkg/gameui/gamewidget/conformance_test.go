package gamewidget_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*gamewidget.ScreenDoc]{
		Decode:     gamewidget.ParseScreen,
		Encode:     gamewidget.EncodeScreen,
		Files:      []string{"testdata/*.screen.yaml"},
		Doc:        "gameui/gamewidget",
		MaxVersion: gamewidget.ScreenFormatVersion,
	})
}

func TestCreditsFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[gamewidget.CreditsFile]{
		Decode:     gamewidget.ParseCreditsFile,
		Encode:     gamewidget.MarshalCreditsFile,
		Files:      []string{"testdata/*.credits.yaml"},
		Doc:        "gameui/gamewidget#credits",
		MaxVersion: gamewidget.CreditsFileVersion,
	})
}

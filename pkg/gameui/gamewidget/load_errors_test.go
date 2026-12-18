package gamewidget_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
)

func TestParseScreenLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nextra: true\n")
		_, err := gamewidget.ParseScreen(data)
		loaderrtest.Expect(t, err, "", 2)
	})

	t.Run("unsupported version", func(t *testing.T) {
		data := []byte("version: 3\n")
		_, err := gamewidget.ParseScreen(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})
}

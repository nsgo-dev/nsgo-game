package economy_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
)

func TestParseConfigLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\ncurrencies:\n  - id: coins\nextra: 1\n")
		_, err := economy.ParseConfig(data)
		loaderrtest.Expect(t, err, "", 4)
	})

	t.Run("invalid currency cap", func(t *testing.T) {
		data := []byte("version: 1\ncurrencies:\n  - id: coins\n    cap: -5\n")
		_, err := economy.ParseConfig(data)
		loaderrtest.ExpectField(t, err, "", data, "currencies[0].cap")
	})

	t.Run("same player and server audience", func(t *testing.T) {
		data := []byte("version: 1\naudience: economy\nserverAudience: economy\ncurrencies:\n  - id: coins\n")
		_, err := economy.ParseConfig(data)
		loaderrtest.ExpectField(t, err, "", data, "serverAudience")
	})
}

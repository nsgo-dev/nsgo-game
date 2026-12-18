package spawn_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/spawn"
)

func TestParseLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nmaxLive: 10\nextraField: true\n")
		_, err := spawn.Parse(data)
		loaderrtest.Expect(t, err, "", 3)
	})

	t.Run("unsupported version", func(t *testing.T) {
		data := []byte("version: 2\nmaxLive: 10\n")
		_, err := spawn.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})

	t.Run("unknown spawn point", func(t *testing.T) {
		data := []byte("version: 1\nmaxLive: 10\nwaves:\n  - groups:\n      - enemy: bat\n        count: 2\n        spawnAt:\n          kind: point\n          name: missing\n")
		_, err := spawn.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "waves[0].groups[0].spawnAt.name")
	})

	t.Run("non-increasing curve keyframes", func(t *testing.T) {
		data := []byte("version: 1\nmaxLive: 10\ncurves:\n  - keyframes:\n      - at: 10\n        rate: 1\n        mix:\n          bat: 1\n      - at: 10\n        rate: 2\n        mix:\n          bat: 1\n")
		_, err := spawn.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "curves[0].keyframes[1].at")
	})
}

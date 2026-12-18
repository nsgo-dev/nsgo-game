package match3_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/match3"
)

func TestParseLevelLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nwidth: 3\nheight: 3\ncolors: [ruby, sapphire, emerald]\nmoves: 10\ngoals:\n  - kind: score\n    target: 100\nextra: true\n")
		_, err := match3.ParseLevel(data)
		loaderrtest.Expect(t, err, "", 9)
	})

	t.Run("unsupported version", func(t *testing.T) {
		data := []byte("version: 2\nwidth: 3\nheight: 3\ncolors: [ruby, sapphire, emerald]\nmoves: 10\ngoals:\n  - kind: score\n    target: 100\n")
		_, err := match3.ParseLevel(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})

	t.Run("duplicate color", func(t *testing.T) {
		data := []byte("version: 1\nwidth: 3\nheight: 3\ncolors:\n  - ruby\n  - sapphire\n  - ruby\nmoves: 10\ngoals:\n  - kind: score\n    target: 100\n")
		_, err := match3.ParseLevel(data)
		loaderrtest.ExpectField(t, err, "", data, "colors[2]")
	})

	t.Run("unknown collect color", func(t *testing.T) {
		data := []byte("version: 1\nwidth: 3\nheight: 3\ncolors: [ruby, sapphire, emerald]\nmoves: 10\ngoals:\n  - kind: collect\n    target: 5\n    color: diamond\n")
		_, err := match3.ParseLevel(data)
		loaderrtest.ExpectField(t, err, "", data, "goals[0].color")
	})

	t.Run("invalid blocker kind", func(t *testing.T) {
		data := []byte("version: 1\nwidth: 3\nheight: 3\ncolors: [ruby, sapphire, emerald]\nmoves: 10\nblockers:\n  - x: 1\n    \"y\": 1\n    kind: lava\n    hp: 1\ngoals:\n  - kind: score\n    target: 100\n")
		_, err := match3.ParseLevel(data)
		loaderrtest.ExpectField(t, err, "", data, "blockers[0].kind")
	})
}

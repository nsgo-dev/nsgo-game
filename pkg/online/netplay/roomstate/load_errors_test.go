package roomstate_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/roomstate"
)

func TestParseLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\npackage: cardtable\nroot: Table\nextra: 1\nstructs:\n  - name: Table\n    fields:\n      - name: round\n        type: u32\n")
		_, err := roomstate.Parse(data)
		loaderrtest.Expect(t, err, "", 4)
	})

	t.Run("unsupported version", func(t *testing.T) {
		data := []byte("version: 2\npackage: cardtable\nroot: Table\nstructs:\n  - name: Table\n    fields:\n      - name: round\n        type: u32\n")
		_, err := roomstate.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})

	t.Run("invalid view", func(t *testing.T) {
		data := []byte("version: 1\npackage: cardtable\nroot: Table\nstructs:\n  - name: Table\n    fields:\n      - name: round\n        type: u32\n        view: bogus\n")
		_, err := roomstate.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "structs[0].fields[0].view")
	})
}

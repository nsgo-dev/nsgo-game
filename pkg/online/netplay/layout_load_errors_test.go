package netplay_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestParseLayoutYAMLLoadErrors(t *testing.T) {
	const head = "version: 1\nlayouts:\n  - kind: 1\n    name: soldier\n    fields:\n"
	t.Run("unknown field", func(t *testing.T) {
		_, err := netplay.ParseLayoutYAML([]byte(head + "      - name: health\n        type: u8\n        color: red\n"))
		loaderrtest.Expect(t, err, "", 8)
	})
	t.Run("quantization bits", func(t *testing.T) {
		data := []byte(head + "      - name: position\n        type: vec2\n        quant:\n          bits: 33\n")
		_, err := netplay.ParseLayoutYAML(data)
		e := loaderrtest.Expect(t, err, "", 9)
		if e.Field != "layouts[0].fields[0].quant.bits" {
			t.Errorf("Field = %q, want layouts[0].fields[0].quant.bits", e.Field)
		}
	})
	t.Run("unknown sync mode", func(t *testing.T) {
		_, err := netplay.ParseLayoutYAML([]byte(head + "      - name: health\n        type: u8\n        sync: sometimes\n"))
		loaderrtest.Expect(t, err, "", 8)
	})
	t.Run("duplicate kind", func(t *testing.T) {
		_, err := netplay.ParseLayoutYAML([]byte(head + "      - name: health\n        type: u8\n  - kind: 1\n    name: medic\n    fields:\n      - name: health\n        type: u8\n"))
		loaderrtest.Expect(t, err, "", 8)
	})
	t.Run("unsupported version", func(t *testing.T) {
		data := []byte("layouts: []\nversion: 2\n")
		_, err := netplay.ParseLayoutYAML(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})
}

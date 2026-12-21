package rts_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/rts"
)

func TestParseFormationsLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nformations:\n  - name: line\n    shape: line\n    spacing: 24\n    angle: 45\n")
		_, err := rts.ParseFormations(data)
		loaderrtest.Expect(t, err, "", 6)
	})

	t.Run("duplicate formation name", func(t *testing.T) {
		data := []byte("version: 1\nformations:\n  - name: line\n    shape: line\n    spacing: 24\n  - name: line\n    shape: box\n    spacing: 24\n")
		_, err := rts.ParseFormations(data)
		loaderrtest.ExpectField(t, err, "", data, "formations[1].name")
	})

	t.Run("unknown shape", func(t *testing.T) {
		data := []byte("version: 1\nformations:\n  - name: ring\n    shape: circle\n    spacing: 24\n")
		_, err := rts.ParseFormations(data)
		loaderrtest.ExpectField(t, err, "", data, "formations[0].shape")
	})
}

func TestParseMapLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nwidth: 2\nheight: 2\ncellSize: 16\nflagRuns:\n  - wb*4\nextraField: true\n")
		_, err := rts.ParseMap(data)
		loaderrtest.Expect(t, err, "", 7)
	})

	t.Run("unsupported version", func(t *testing.T) {
		data := []byte("version: 2\nwidth: 2\nheight: 2\ncellSize: 16\nflagRuns:\n  - wb*4\n")
		_, err := rts.ParseMap(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})

	t.Run("non-positive width", func(t *testing.T) {
		data := []byte("version: 1\nwidth: 0\nheight: 2\ncellSize: 16\nflagRuns:\n  - wb*4\n")
		_, err := rts.ParseMap(data)
		loaderrtest.ExpectField(t, err, "", data, "width")
	})

	t.Run("non-positive cellSize", func(t *testing.T) {
		data := []byte("version: 1\nwidth: 2\nheight: 2\ncellSize: -4\nflagRuns:\n  - wb*4\n")
		_, err := rts.ParseMap(data)
		loaderrtest.ExpectField(t, err, "", data, "cellSize")
	})

	t.Run("bad origin length", func(t *testing.T) {
		data := []byte("version: 1\nwidth: 2\nheight: 2\ncellSize: 16\norigin: [1, 2, 3]\nflagRuns:\n  - wb*4\n")
		_, err := rts.ParseMap(data)
		loaderrtest.ExpectField(t, err, "", data, "origin")
	})

	t.Run("unknown flag character", func(t *testing.T) {
		data := []byte("version: 1\nwidth: 2\nheight: 2\ncellSize: 16\nflagRuns:\n  - wb*2\n  - wz*2\n")
		_, err := rts.ParseMap(data)
		loaderrtest.ExpectField(t, err, "", data, "flagRuns[1]")
	})

	t.Run("flagRuns count mismatch", func(t *testing.T) {
		data := []byte("version: 1\nwidth: 2\nheight: 2\ncellSize: 16\nflagRuns:\n  - wb*3\n")
		_, err := rts.ParseMap(data)
		loaderrtest.ExpectField(t, err, "", data, "flagRuns")
	})

	t.Run("cliffRuns out of range", func(t *testing.T) {
		data := []byte("version: 1\nwidth: 2\nheight: 2\ncellSize: 16\nflagRuns:\n  - wb*4\ncliffRuns:\n  - 0*3\n  - 200\n")
		_, err := rts.ParseMap(data)
		loaderrtest.ExpectField(t, err, "", data, "cliffRuns[1]")
	})

	t.Run("duplicate start location name", func(t *testing.T) {
		data := []byte("version: 1\nwidth: 4\nheight: 4\ncellSize: 16\nflagRuns:\n  - wb*16\nstartLocations:\n  - name: base\n    x: 8\n    y: 8\n  - name: base\n    x: 24\n    y: 24\n")
		_, err := rts.ParseMap(data)
		loaderrtest.ExpectField(t, err, "", data, "startLocations[1].name")
	})

	t.Run("start location out of bounds", func(t *testing.T) {
		data := []byte("version: 1\nwidth: 4\nheight: 4\ncellSize: 16\nflagRuns:\n  - wb*16\nstartLocations:\n  - name: base\n    x: 64\n    y: 8\n")
		_, err := rts.ParseMap(data)
		loaderrtest.ExpectField(t, err, "", data, "startLocations[0].x")
	})

	t.Run("negative resource amount", func(t *testing.T) {
		data := []byte("version: 1\nwidth: 4\nheight: 4\ncellSize: 16\nflagRuns:\n  - wb*16\nresources:\n  - name: gold_1\n    kind: gold\n    amount: -10\n    x: 8\n    y: 8\n")
		_, err := rts.ParseMap(data)
		loaderrtest.ExpectField(t, err, "", data, "resources[0].amount")
	})

	t.Run("missing resource kind", func(t *testing.T) {
		data := []byte("version: 1\nwidth: 4\nheight: 4\ncellSize: 16\nflagRuns:\n  - wb*16\nresources:\n  - name: gold_1\n    kind: \"\"\n    amount: 100\n    x: 8\n    y: 8\n")
		_, err := rts.ParseMap(data)
		loaderrtest.ExpectField(t, err, "", data, "resources[0].kind")
	})

	t.Run("empty document", func(t *testing.T) {
		for _, raw := range []string{"", "   \n\t\n"} {
			_, err := rts.ParseMap([]byte(raw))
			loaderrtest.Expect(t, err, "", 0)
		}
	})

	t.Run("trailing YAML document", func(t *testing.T) {
		data := []byte("version: 1\nwidth: 2\nheight: 2\ncellSize: 16\nflagRuns:\n  - wb*4\n---\nversion: 1\n")
		_, err := rts.ParseMap(data)
		loaderrtest.Expect(t, err, "", 7)
	})

	t.Run("explicit empty origin", func(t *testing.T) {
		data := []byte("version: 1\nwidth: 2\nheight: 2\ncellSize: 16\norigin: []\nflagRuns:\n  - wb*4\n")
		_, err := rts.ParseMap(data)
		loaderrtest.ExpectField(t, err, "", data, "origin")
	})

	t.Run("width times height exceeds MaxMapCells", func(t *testing.T) {
		data := []byte("version: 1\nwidth: 100000\nheight: 100000\ncellSize: 16\nflagRuns:\n  - wb*1\n")
		_, err := rts.ParseMap(data)
		loaderrtest.ExpectField(t, err, "", data, "height")
	})

	t.Run("world extent float32 overflow", func(t *testing.T) {
		data := []byte("version: 1\nwidth: 1000\nheight: 2\ncellSize: 1e37\nflagRuns:\n  - wb*2000\n")
		_, err := rts.ParseMap(data)
		loaderrtest.ExpectField(t, err, "", data, "cellSize")
	})

	t.Run("bad flag tokens and run counts", func(t *testing.T) {
		badTokens := []string{
			"ww*4",
			".w",
			"..",
			"*4",
			"wb*0",
			"wb*-1",
			"wb*01",
			"wb*99999999999999999999999",
			"wb*2*2",
		}
		for _, tok := range badTokens {
			data := []byte("version: 1\nwidth: 2\nheight: 2\ncellSize: 16\nflagRuns:\n  - \"" + tok + "\"\n")
			_, err := rts.ParseMap(data)
			loaderrtest.ExpectField(t, err, "", data, "flagRuns[0]")
		}
	})

	t.Run("accumulated flag run count overflow", func(t *testing.T) {
		data := []byte("version: 1\nwidth: 2\nheight: 2\ncellSize: 16\nflagRuns:\n  - wb*2\n  - wb*9223372036854775807\n")
		_, err := rts.ParseMap(data)
		loaderrtest.ExpectField(t, err, "", data, "flagRuns[1]")
	})

	t.Run("bad cliff run tokens", func(t *testing.T) {
		for _, tok := range []string{"+1*4", "-129*4", "128*4"} {
			data := []byte("version: 1\nwidth: 2\nheight: 2\ncellSize: 16\nflagRuns:\n  - wb*4\ncliffRuns:\n  - \"" + tok + "\"\n")
			_, err := rts.ParseMap(data)
			loaderrtest.ExpectField(t, err, "", data, "cliffRuns[0]")
		}
	})

	t.Run("non-finite floats in cellSize origin and sites", func(t *testing.T) {
		cases := []struct {
			name  string
			doc   string
			field string
		}{
			{
				name:  "NaN cellSize",
				doc:   "version: 1\nwidth: 2\nheight: 2\ncellSize: .nan\nflagRuns:\n  - wb*4\n",
				field: "cellSize",
			},
			{
				name:  "Inf origin",
				doc:   "version: 1\nwidth: 2\nheight: 2\ncellSize: 16\norigin: [.inf, 0]\nflagRuns:\n  - wb*4\n",
				field: "origin[0]",
			},
			{
				name:  "NaN startLocation x",
				doc:   "version: 1\nwidth: 2\nheight: 2\ncellSize: 16\nflagRuns:\n  - wb*4\nstartLocations:\n  - name: a\n    x: .nan\n    \"y\": 8\n",
				field: "startLocations[0].x",
			},
			{
				name:  "Inf resource y",
				doc:   "version: 1\nwidth: 2\nheight: 2\ncellSize: 16\nflagRuns:\n  - wb*4\nresources:\n  - name: g\n    kind: gold\n    amount: 10\n    x: 8\n    \"y\": -.inf\n",
				field: "resources[0].y",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				data := []byte(tc.doc)
				_, err := rts.ParseMap(data)
				loaderrtest.ExpectField(t, err, "", data, tc.field)
			})
		}
	})
}

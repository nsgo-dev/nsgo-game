package l10n

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
)

func FuzzParseYAML(f *testing.F) {
	f.Add([]byte("version: 1\nlocale: en\nstrings:\n  hello: Hello\n"))
	f.Add([]byte(""))
	fuzztest.SeedGlob(f, "testdata/en.yaml")
	f.Fuzz(func(t *testing.T, b []byte) {
		fuzztest.RoundTripYAML(
			t,
			"ParseYAML",
			b,
			fuzztest.DefaultAllocMult,
			fuzztest.DefaultAllocFloor,
			ParseYAML,
			EncodeYAML,
		)
	})
}

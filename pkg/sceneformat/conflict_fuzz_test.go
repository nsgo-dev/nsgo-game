package sceneformat_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func FuzzParseConflict(f *testing.F) {
	fuzztest.SeedGlob(f, "testdata/canonical/merge.conflict.yaml")
	f.Add([]byte(""))
	f.Add([]byte("version: 1\n"))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzztest.RoundTripYAML(
			t,
			"ParseConflict",
			data,
			fuzztest.DefaultAllocMult,
			fuzztest.DefaultAllocFloor,
			sceneformat.ParseConflict,
			sceneformat.EncodeConflict,
		)
	})
}

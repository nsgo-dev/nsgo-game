package animclip_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
)

func FuzzParseStateMachine(f *testing.F) {
	fuzztest.SeedGlob(f, "testdata/knight.states.yaml")
	f.Add([]byte(""))
	f.Add([]byte("version: 1\ninitial: idle\nstates:\n  - name: idle\n    clip: idle\n"))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzztest.RoundTripYAML(
			t,
			"ParseStateMachine",
			data,
			fuzztest.DefaultAllocMult,
			fuzztest.DefaultAllocFloor,
			animclip.ParseStateMachine,
			animclip.EncodeStateMachine,
		)
	})
}

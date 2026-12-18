package ai_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
	"github.com/nsgo-dev/nsgo-game/pkg/ai"
)

func FuzzParseBehaviorTree(f *testing.F) {
	fuzztest.SeedGlob(f, "testdata/bt/*.bt.yaml")
	f.Add([]byte(""))
	f.Add([]byte("version: 1\nroot:\n  kind: action\n  action: idle\n"))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzztest.RoundTripYAML(
			t,
			"ParseBehaviorTree",
			data,
			fuzztest.DefaultAllocMult,
			fuzztest.DefaultAllocFloor,
			ai.ParseBehaviorTree,
			ai.EncodeBehaviorTree,
		)
	})
}

func FuzzParseGOAP(f *testing.F) {
	fuzztest.SeedGlob(f, "testdata/goap/*.yaml")
	f.Add([]byte(""))
	f.Add([]byte("version: 1\nactions: []\ngoals: []\n"))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzztest.RoundTripYAML(
			t,
			"ParseGOAP",
			data,
			fuzztest.DefaultAllocMult,
			fuzztest.DefaultAllocFloor,
			ai.ParseGOAP,
			ai.EncodeGOAP,
		)
	})
}

func FuzzParseUtility(f *testing.F) {
	fuzztest.SeedGlob(f, "testdata/utility.yaml")
	f.Add([]byte(""))
	f.Add([]byte("version: 1\nactions: []\n"))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzztest.RoundTripYAML(
			t,
			"ParseUtility",
			data,
			fuzztest.DefaultAllocMult,
			fuzztest.DefaultAllocFloor,
			ai.ParseUtility,
			ai.EncodeUtility,
		)
	})
}

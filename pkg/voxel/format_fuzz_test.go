package voxel_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
	"github.com/nsgo-dev/nsgo-game/pkg/voxel"
)

func FuzzParse(f *testing.F) {
	fuzztest.SeedGlob(f, "testdata/hill.voxel.yaml")
	f.Add([]byte(""))
	f.Add([]byte("version: 1\nname: empty\n"))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzztest.RoundTripYAML(
			t,
			"voxel.Parse",
			data,
			fuzztest.DefaultAllocMult,
			fuzztest.DefaultAllocFloor,
			voxel.Parse,
			voxel.Encode,
		)
	})
}

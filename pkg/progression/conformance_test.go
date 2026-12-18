package progression_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/progression"
)

func TestManifestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[progression.Manifest]{
		Decode:     progression.ParseManifest,
		Encode:     progression.EncodeManifest,
		Files:      []string{"testdata/manifest.yaml"},
		MaxVersion: progression.ManifestVersion,
		Doc:        "progression",
	})
}

func TestPackFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[progression.Pack]{
		Decode:     progression.Parse,
		Encode:     progression.Encode,
		Files:      []string{"testdata/pack.yaml"},
		MaxVersion: progression.FormatVersion,
		Doc:        "progression#pack",
	})
}

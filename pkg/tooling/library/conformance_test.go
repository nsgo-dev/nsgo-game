package library_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/library"
)

func TestFormatConformance(t *testing.T) {
	t.Run("manifest", func(t *testing.T) {
		formattest.Run(t, formattest.Format[*library.Manifest]{
			Decode: library.ParseManifest,
			Encode: library.EncodeManifest,
			Files:  []string{"testdata/pack.yaml"},
			Doc:    "tooling/library",
		})
	})
	t.Run("index", func(t *testing.T) {
		formattest.Run(t, formattest.Format[*library.Index]{
			Decode:     library.ParseIndex,
			Encode:     library.EncodeIndex,
			Files:      []string{"testdata/index.yaml", "testdata/index.v2.yaml", "testdata/index.v2-signed.yaml"},
			MaxVersion: library.IndexVersion,
			Doc:        "tooling/library#index",
		})
	})
	t.Run("trust", func(t *testing.T) {
		formattest.Run(t, formattest.Format[*library.TrustState]{
			Decode: library.ParseTrustState,
			Encode: library.EncodeTrustState,
			Files:  []string{"testdata/trust.yaml"},
			Doc:    "tooling/library#trust",
		})
	})
}

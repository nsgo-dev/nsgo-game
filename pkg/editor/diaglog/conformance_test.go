package diaglog_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/diaglog"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[diaglog.Manifest]{
		Decode: diaglog.ParseManifest,
		Encode: diaglog.EncodeManifest,
		Files:  []string{"testdata/manifest.yaml"},
		Doc:    "editor/diaglog",
	})
}

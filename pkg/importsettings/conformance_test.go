package importsettings_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*importsettings.File]{
		Decode:     importsettings.Parse,
		Encode:     importsettings.Encode,
		Files:      []string{"testdata/*.import.yaml"},
		Doc:        "importsettings",
		MaxVersion: importsettings.CurrentVersion,
	})
}

func TestAssetSourceFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*importsettings.AssetSource]{
		Decode:     importsettings.ParseAssetSource,
		Encode:     importsettings.EncodeAssetSource,
		Files:      []string{"testdata/*.source.yaml"},
		MaxVersion: importsettings.AssetSourceCurrentVersion,
		Doc:        "importsettings#source",
	})
}

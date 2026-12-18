package analytics_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/analytics"
)

func TestCatalogFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*analytics.Catalog]{
		Decode: analytics.ParseCatalog,
		Encode: analytics.EncodeCatalog,
		Files:  []string{"testdata/catalog.yaml"},
		Doc:    "online/liveops/analytics",
	})
}

func TestConfigFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[analytics.Config]{
		Decode: analytics.ParseConfig,
		Encode: analytics.EncodeConfig,
		Files:  []string{"testdata/config.yaml"},
		Doc:    "online/liveops/analytics#config",
	})
}

package launcher

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
)

func TestInstalledLibraryManifestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[installedLibraryManifest]{
		Decode: parseInstalledLibraryManifest,
		Encode: marshalInstalledLibraryManifest,
		Files:  []string{"testdata/library-install.yaml"},
		Doc:    "launcher#library-install",
	})
}

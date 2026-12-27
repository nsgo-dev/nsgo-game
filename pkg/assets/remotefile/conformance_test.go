package remotefile

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
)

func TestManifestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*Manifest]{
		Decode: ParseManifest,
		Encode: EncodeManifest,
		Files:  []string{"testdata/remote.yaml", "testdata/remote-signed.yaml"},
		Doc:    "assets/remotefile#manifest",
	})
}

func TestCacheIndexFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*remoteCacheIndex]{
		Decode: parseCacheIndex,
		Encode: encodeCacheIndex,
		Files:  []string{"testdata/remote-cache-index.yaml"},
		Doc:    "assets/remotefile#cache",
	})
}

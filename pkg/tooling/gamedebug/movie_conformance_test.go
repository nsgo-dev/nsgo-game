//go:build !release

package gamedebug_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
)

func TestMovieManifestConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[gamedebug.MovieManifest]{
		Decode: gamedebug.ParseMovieManifest,
		Encode: gamedebug.EncodeMovieManifest,
		Files:  []string{"testdata/canonical/movie.yaml"},
		Doc:    "tooling/gamedebug#movie",
	})
}

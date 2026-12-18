package tags_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/tags"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*tags.Registry]{
		Decode: tags.Parse,
		Encode: tags.Encode,
		Files:  []string{"testdata/*.yaml"},
		Doc:    "tags",
	})
}

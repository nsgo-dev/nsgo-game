package agentdir_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/agentdir"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[agentdir.Cache]{
		Decode: agentdir.DecodeCache,
		Encode: agentdir.EncodeCache,
		Files:  []string{"testdata/*.yaml"},
		Doc:    "editor/agentdir",
	})
}

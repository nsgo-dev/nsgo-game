package editor_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
)

func TestUsageFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*editor.UsageFile]{
		Doc:    "editor#usage",
		Decode: editor.ParseUsageFile,
		Encode: editor.EncodeUsageFile,
		Files:  []string{"testdata/usage.yaml"},
	})
}

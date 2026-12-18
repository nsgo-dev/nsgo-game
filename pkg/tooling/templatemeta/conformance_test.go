package templatemeta_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/templatemeta"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[templatemeta.Manifest]{
		Decode: templatemeta.Parse,
		Encode: templatemeta.Encode,
		Files:  []string{"testdata/*.template.yaml"},
		Doc:    "tooling/templatemeta",
	})
}

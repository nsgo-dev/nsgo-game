package social_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/social"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[social.Config]{
		Decode: social.ParseConfig,
		Encode: social.Config.Marshal,
		Files:  []string{"testdata/social.yaml"},
		Doc:    "online/social",
	})
}

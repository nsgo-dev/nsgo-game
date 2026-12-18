package leaderboard_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*leaderboard.Catalog]{
		Decode:     leaderboard.Parse,
		Encode:     (*leaderboard.Catalog).Encode,
		Files:      []string{"testdata/leaderboards.yaml", "testdata/leaderboards_v2.yaml", "testdata/leaderboards_v3.yaml", "testdata/leaderboards_v4.yaml"},
		MaxVersion: leaderboard.CurrentVersion,
		Doc:        "online/leaderboard",
	})
}

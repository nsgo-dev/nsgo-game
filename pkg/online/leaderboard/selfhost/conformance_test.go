package selfhost_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[selfhost.Config]{
		Decode: selfhost.ParseConfig,
		Encode: selfhost.Config.Marshal,
		Files:  []string{"testdata/selfhost.yaml"},
		Doc:    "online/leaderboard/selfhost",
	})
	formattest.Run(t, formattest.Format[selfhost.AdminState]{
		Decode: selfhost.ParseAdminState,
		Encode: selfhost.AdminState.Marshal,
		Files:  []string{"testdata/admin.yaml"},
		Doc:    "online/leaderboard/selfhost#admin",
	})
}

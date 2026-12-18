package accounts_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[accounts.Config]{
		Decode: accounts.ParseConfig,
		Encode: accounts.Config.Marshal,
		Files:  []string{"testdata/accounts.yaml"},
		Doc:    "online/accounts",
	})
}

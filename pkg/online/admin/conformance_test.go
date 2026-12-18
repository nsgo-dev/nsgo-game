package admin_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*admin.Operators]{
		Decode: admin.ParseOperators,
		Encode: (*admin.Operators).Marshal,
		Files:  []string{"testdata/operators.yaml"},
		Doc:    "online/admin",
	})
	formattest.Run(t, formattest.Format[*admin.TOTPSecrets]{
		Decode: admin.ParseTOTPSecrets,
		Encode: (*admin.TOTPSecrets).Marshal,
		Files:  []string{"testdata/operators.totp.yaml"},
		Doc:    "online/admin#totp",
	})
}

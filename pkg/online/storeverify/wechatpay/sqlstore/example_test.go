package sqlstore_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay/sqlstore"
)

func Example() {
	fmt.Println(sqlstore.SchemaVersion)
	// Output: 1
}

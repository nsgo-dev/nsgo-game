//go:build !js && !wasip1

package sqlitestore_test

import (
	"context"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy/sqlitestore"
)

func ExampleOpen() {
	st, err := sqlitestore.Open(context.Background(), ":memory:")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() { _ = st.Close() }()
	svc, _ := economy.New(economy.DefaultConfig(), economy.Options{Store: st})
	_, _ = svc.Grant(context.Background(), "p1", "coins", 50, "welcome", "")
	bal, _ := svc.Balance(context.Background(), "p1", "coins")
	fmt.Println(bal)
	// Output: 50
}

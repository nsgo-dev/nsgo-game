//go:build !js && !wasip1

package sqlitestore_test

import (
	"context"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay/sqlitestore"
)

// Open creates the SQLite schema and returns the store a Handler records deliveries in; a second Put of an order keeps the first record.
func ExampleOpen() {
	ctx := context.Background()
	store, err := sqlitestore.Open(ctx, ":memory:")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer store.Close()

	_ = store.Put(ctx, "order-20261128-0001", []byte(`{"OutTradeNo":"order-20261128-0001"}`))
	_ = store.Put(ctx, "order-20261128-0001", []byte(`{"retry":true}`))
	payload, ok, err := store.Get(ctx, "order-20261128-0001")
	fmt.Println(string(payload), ok, err)
	// Output: {"OutTradeNo":"order-20261128-0001"} true <nil>
}

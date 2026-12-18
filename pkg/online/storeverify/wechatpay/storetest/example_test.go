package storetest_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay/storetest"
)

// A store's tests call Run with a function that opens an empty store; a store several processes share also calls RunShared with two handles on one database.
func Example() {
	_ = func(t *testing.T) {
		storetest.Run(t, func(*testing.T) wechatpay.DeliveryStore { return wechatpay.NewMemoryStore() })
	}
}

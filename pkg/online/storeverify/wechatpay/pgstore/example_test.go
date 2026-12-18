package pgstore_test

import (
	"context"
	"fmt"
	"os"

	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay/pgstore"
)

// Open connects to a running Postgres database and returns the store a Handler records deliveries in; every server process opens the same database. The example is compiled but not run; keep the DSN, which may hold a password, out of logs and command lines.
func ExampleOpen() {
	store, err := pgstore.Open(context.Background(), os.Getenv("WECHATPAY_DATABASE_URL"))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer store.Close()
	_ = &wechatpay.Handler{
		AppKey: os.Getenv("WECHATPAY_APP_KEY"),
		Env:    wechatpay.EnvProduction,
		Store:  store,
		Deliver: func(ctx context.Context, d wechatpay.Delivery) error {
			// Grant d.GoodsInfo to d.OpenID in the game's database.
			return nil
		},
	}
}

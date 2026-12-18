package economy_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
)

// A Wallet applies each change once per idempotency key, so a retried request returns the first result instead of paying twice, and refuses changes that would break a balance's bounds.
func ExampleWallet() {
	w, err := economy.NewWallet(economy.Config{Version: 1, Currencies: []economy.Currency{{ID: "coins", Cap: 1000}, {ID: "gems"}}})
	if err != nil {
		fmt.Println(err)
		return
	}
	r, _ := w.Grant("coins", 500, "quest-1")
	fmt.Println(r.Currency, r.Amount, r.Balance)
	r, _ = w.Grant("coins", 500, "quest-1")
	fmt.Println(r.Currency, r.Amount, r.Balance)
	r, _ = w.Spend("coins", 120, "shop-1")
	fmt.Println(r.Currency, r.Amount, r.Balance)
	spent, got, _ := w.Exchange("coins", "gems", 300, 3, "exchange-1")
	fmt.Println(spent.Currency, spent.Amount, spent.Balance, got.Currency, got.Amount, got.Balance)

	_, err = w.Spend("coins", 100, "shop-2")
	fmt.Println(err)
	_, err = w.Grant("coins", 10, "shop-1")
	fmt.Println(err)
	_, err = w.Grant("coins", 1000, "quest-2")
	fmt.Println(err)
	coins, _ := w.Balance("coins")
	fmt.Println("coins", coins)
	// Output:
	// coins 500 500
	// coins 500 500
	// coins -120 380
	// coins -300 80 gems 3 3
	// economy: insufficient balance
	// economy: idempotency key already used
	// economy: balance cap exceeded
	// coins 80
}

// Validate refuses a Config with an unsupported version or a repeated currency.
func ExampleConfig_Validate() {
	fmt.Println(economy.Config{Version: 1, Currencies: []economy.Currency{{ID: "coins"}}}.Validate())
	fmt.Println(economy.Config{Version: 2}.Validate() != nil)
	fmt.Println(economy.Config{Version: 1, Currencies: []economy.Currency{{ID: "coins"}, {ID: "coins"}}}.Validate() != nil)
	// Output:
	// <nil>
	// true
	// true
}

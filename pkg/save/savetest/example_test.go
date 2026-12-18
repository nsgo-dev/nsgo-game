package savetest_test

import (
	"fmt"
	"os"

	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/save/savetest"
)

type wallet struct {
	Coins int `json:"coins"`
}

// CheckRoundTrip saves every registered part to a temporary store, loads it back and compares the state, so a save adapter that loses state fails the test that calls it.
func ExampleCheckRoundTrip() {
	coins := 42
	g := save.NewGame()
	g.Register("wallet", 1, save.FuncPart(
		func() (wallet, error) { return wallet{Coins: coins}, nil },
		func(w wallet) error { coins = w.Coins; return nil },
	))

	dir, err := os.MkdirTemp("", "savetest")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(dir)
	fmt.Println(savetest.CheckRoundTrip(dir, g))
	// Output: <nil>
}

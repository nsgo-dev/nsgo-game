package steam_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/online/steam"
	"github.com/nsgo-dev/nsgo/core"
)

// New wraps a Steamworks driver for the app's scope, posting each completion callback back to the engine goroutine. The example is compiled but not run: a real driver needs the Steamworks runtime and a running app.
func ExampleNew() {
	var (
		cx     *core.Scope
		driver steam.Driver
	)
	platform, err := steam.New(cx, driver)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer platform.Close()
	platform.Init(func(player steam.Player, err error) {
		if err == nil {
			fmt.Println("signed in as", player.PersonaName)
		}
	})
}

package eos_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/online/eos"
	"github.com/nsgo-dev/nsgo/core"
)

// New connects the app to Epic Online Services through a driver, which dispatches its results from Tick on the engine goroutine. The example is compiled but not run: a real driver needs the EOS SDK and a running app.
func ExampleNew() {
	var (
		cx     *core.Scope
		driver eos.Driver
	)
	platform, err := eos.New(cx, eos.Config{
		ProductID:    "product",
		SandboxID:    "sandbox",
		DeploymentID: "deployment",
	}, driver)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer platform.Close()
	platform.Login(func(player eos.Player, err error) {
		if err == nil {
			fmt.Println("signed in as", player.DisplayName)
		}
	})
}

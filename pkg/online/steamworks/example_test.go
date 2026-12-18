package steamworks_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/online/steamworks"
	"github.com/nsgo-dev/nsgo/core"
)

// Open loads and initializes the Steamworks runtime once for the process on the app's root scope, and pumps its callbacks each display frame. The example is compiled but not run: it needs the Steamworks runtime and a running app.
func ExampleOpen() {
	var cx *core.Scope
	client, err := steamworks.Open(cx, steamworks.Options{AppID: 480})
	if err != nil {
		fmt.Println(err)
		return
	}
	client.Pump()
	fmt.Println(client.SteamID(), client.PersonaName())
}

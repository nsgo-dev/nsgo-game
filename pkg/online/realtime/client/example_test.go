package client_test

import (
	"context"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime/client"
)

// New configures a reconnecting client whose events are drained on the game loop.
func ExampleNew() {
	cli, err := client.New(client.Options{
		URL:    "https://api.example.com",
		Token:  "account-jwt",
		Device: "desktop-1",
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() { _ = cli.Close() }()

	// Inside game startup, call cli.Start(ctx); inside Update, call cli.Drain:
	_ = context.Background()
	fmt.Println(cli.State() == client.StateDisconnected, cli.Buffered())
	// Output:
	// true 0
}

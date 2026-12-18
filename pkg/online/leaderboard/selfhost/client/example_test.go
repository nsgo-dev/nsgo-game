package client_test

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/client"
)

func ExampleNew() {
	// In a real game, pass acct.Token from a liveops.Account configured with Audience: client.DefaultAudience.
	c, err := client.New(client.Options{
		URL:   "https://scores.example.com",
		Token: client.StaticToken("example-bearer-token"),
	})
	if err != nil {
		panic(err)
	}
	_ = c
}

func ExampleClient_Submit() {
	c, err := client.New(client.Options{
		URL:   "https://scores.example.com",
		Token: client.StaticToken("example-bearer-token"),
	})
	if err != nil {
		panic(err)
	}

	res, err := c.Submit(context.Background(), "high-score", client.Submission{
		Score:    4200,
		Subscore: 12,
		Metadata: json.RawMessage(`{"character":"knight"}`),
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(res.Entry.Rank, res.Improved)
}

func ExampleClient_Top() {
	c, err := client.New(client.Options{
		URL:   "https://scores.example.com",
		Token: client.StaticToken("example-bearer-token"),
	})
	if err != nil {
		panic(err)
	}

	page, err := c.Top(context.Background(), "high-score", client.TopOptions{
		Period: "current",
		Limit:  10,
	})
	if err != nil {
		panic(err)
	}
	for _, entry := range page.Entries {
		fmt.Println(entry.Rank, entry.Account, entry.Score)
	}
}

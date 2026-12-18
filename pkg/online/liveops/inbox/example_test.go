package inbox_test

import (
	"context"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/inbox"
)

func ExampleService_Claim() {
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	econ, _ := economy.New(economy.DefaultConfig(), economy.Options{
		Store: economy.NewMemoryStore(),
		Now:   func() time.Time { return now },
	})
	svc, _ := inbox.New(inbox.Options{
		Economy: econ,
		Now:     func() time.Time { return now },
	})

	msg, _ := svc.SendMessage(ctx, inbox.SendMessageRequest{
		ID:      "comp-1",
		Account: "player-1",
		Title:   "Maintenance Gift",
		Body:    "Thank you for waiting.",
		Attachment: &inbox.Attachment{
			Currencies: []economy.Amount{{ID: "coins", Amount: 200}},
		},
	})
	first, _ := svc.Claim(ctx, "player-1", msg.ID)
	retry, _ := svc.Claim(ctx, "player-1", msg.ID)
	bal, _ := econ.Balance(ctx, "player-1", "coins")
	fmt.Printf("first.already=%v retry.already=%v coins=%d\n", first.Already, retry.Already, bal)
	// Output:
	// first.already=false retry.already=true coins=200
}

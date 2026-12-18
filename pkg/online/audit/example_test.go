package audit_test

import (
	"fmt"
	"os"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
)

// Open writes an append-only JSON Lines log, one file per UTC day; Read returns the records matching a query.
func ExampleOpen() {
	dir, err := os.MkdirTemp("", "audit")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(dir)
	w, err := audit.Open(audit.Options{Dir: dir})
	if err != nil {
		fmt.Println(err)
		return
	}
	w.Log(audit.Record{
		Time:    time.Date(2026, 11, 28, 9, 15, 2, 500_000_000, time.UTC),
		Actor:   "admin:ada",
		Action:  "peer.kick",
		Subject: "peer:42",
		Data:    map[string]any{"reason": "cheating"},
	})
	if err := w.Close(); err != nil {
		fmt.Println(err)
		return
	}

	page, err := audit.Read(dir, audit.Query{Action: "peer.kick"})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(len(page.Records), page.Records[0].Actor, page.Records[0].Subject)
	// Output: 1 admin:ada peer:42
}

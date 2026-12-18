package analytics_test

import (
	"context"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/analytics"
)

func ExampleService() {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	cat, err := analytics.ParseCatalog([]byte("version: 1\nunknownEvents: refuse\nevents:\n  - name: match_result\n    properties:\n      - name: won\n        type: bool\n        required: true\n"))
	if err != nil {
		fmt.Println(err)
		return
	}
	sink := analytics.NewMemorySink()
	svc, err := analytics.NewService(analytics.ServiceOptions{
		Sink:    sink,
		Catalog: cat,
		Now:     func() time.Time { return now },
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	ctx := context.Background()
	if err := svc.Emit(ctx, "acct-1", analytics.Event{
		Name:       "match_result",
		Properties: map[string]any{"won": true},
	}); err != nil {
		fmt.Println(err)
		return
	}
	prof, err := svc.UpdateProperties(ctx, "acct-1", map[string]any{"tier": "gold"})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(len(sink.Records()), prof.Account, prof.Properties["tier"])
	// Output:
	// 1 acct-1 gold
}

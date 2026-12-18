//go:build !js && !wasip1

package pgstore_test

import (
	"context"
	"fmt"
	"os"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/analytics/pgstore"
)

// Open connects to a running PostgreSQL database, migrates analytics_events
// (with JSONB properties) and analytics_profiles, and returns an analytics.Sink.
// The example is compiled but not run; keep the DSN out of logs and flags.
func ExampleOpen() {
	sink, err := pgstore.Open(context.Background(), os.Getenv("ANALYTICS_POSTGRES_DSN"))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() { _ = sink.Close() }()
}

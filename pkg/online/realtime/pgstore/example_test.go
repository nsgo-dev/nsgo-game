package pgstore_test

import (
	"context"
	"os"

	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime/pgstore"
)

// Open connects to Postgres for persistent notification storage and OpenBus
// shares live events across replicas via LISTEN/NOTIFY.
func ExampleOpen() {
	dsn := os.Getenv("REALTIME_POSTGRES_DSN")
	if dsn == "" {
		return
	}
	ctx := context.Background()
	store, err := pgstore.Open(ctx, dsn)
	if err != nil {
		return
	}
	defer func() { _ = store.Close() }()

	bus, err := pgstore.OpenBus(ctx, dsn, "")
	if err != nil {
		return
	}
	defer func() { _ = bus.Close() }()
}

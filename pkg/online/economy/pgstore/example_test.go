package pgstore_test

import (
	"context"
	"os"

	"github.com/nsgo-dev/nsgo-game/pkg/online/economy/pgstore"
)

func ExampleOpen() {
	st, err := pgstore.Open(context.Background(), os.Getenv("ECONOMY_POSTGRES_DSN"))
	if err != nil {
		return
	}
	_ = st.Close()
}

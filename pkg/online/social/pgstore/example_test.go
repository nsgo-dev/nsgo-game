//go:build !js && !wasip1

package pgstore_test

import (
	"context"
	"fmt"
	"os"

	"github.com/nsgo-dev/nsgo-game/pkg/online/social/pgstore"
)

// Open connects to a running Postgres database, migrates the social schema and returns a social.Store.
// The example is compiled but not run; keep the DSN out of logs and command lines.
func ExampleOpen() {
	store, err := pgstore.Open(context.Background(), os.Getenv("SOCIAL_POSTGRES_DSN"))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer store.Close()
}

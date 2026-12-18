package pgstore_test

import (
	"context"
	"fmt"
	"os"

	"github.com/nsgo-dev/nsgo-game/pkg/online/cloudsave/pgstore"
)

// Open connects to a running Postgres database and returns a cloudsave.Store with the schema created. The example is compiled but not run; keep the DSN, which may hold a password, out of logs and command lines.
func ExampleOpen() {
	store, err := pgstore.Open(context.Background(), os.Getenv("CLOUDSAVE_DATABASE_URL"))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer store.Close()
}

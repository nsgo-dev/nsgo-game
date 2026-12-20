package accountwire_test

import (
	"errors"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/accountwire"
)

// A Secret prints and marshals as "[redacted]"; Reveal returns the value for the one place that sends it.
func ExampleSecret() {
	s := accountwire.NewSecret("session-secret")
	fmt.Println(s, s.Reveal())
	// Output: [redacted] session-secret
}

// A client turns the service's "suspended" error code into a *SuspendedError, which errors.Is matches against ErrSuspended.
func ExampleSuspendedError() {
	var err error = &accountwire.SuspendedError{Until: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), Reason: "chargeback"}
	var sus *accountwire.SuspendedError
	fmt.Println(errors.Is(err, accountwire.ErrSuspended), errors.As(err, &sus) && sus.Reason == "chargeback")
	fmt.Println(err)
	// Output:
	// true true
	// accounts: account suspended until 2027-01-01T00:00:00Z
}

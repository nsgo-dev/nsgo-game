package economy_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
)

// TestAccountIDsFollowTheTokenSubjectRule checks that the service takes the account IDs authtoken.ValidSubject takes, as every online service does, apart from SystemOwner.
func TestAccountIDsFollowTheTokenSubjectRule(t *testing.T) {
	f := newHTTPFixture(t)
	ctx := context.Background()
	longest := strings.Repeat("a", authtoken.MaxSubjectBytes)
	if _, err := f.svc.Balance(ctx, longest, "coins"); err != nil {
		t.Fatalf("Balance for a %d-byte account = %v", len(longest), err)
	}
	for _, bad := range []string{longest + "a", "\xff", "a\x01b", "a\u0085b", economy.SystemOwner} {
		if _, err := f.svc.Balance(ctx, bad, "coins"); !errors.Is(err, economy.ErrInvalidAccount) {
			t.Errorf("Balance for account %q = %v, want ErrInvalidAccount", bad, err)
		}
	}
}

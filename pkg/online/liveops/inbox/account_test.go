package inbox_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/inbox"
)

// TestAccountIDsFollowTheTokenSubjectRule checks that the service takes the account IDs authtoken.ValidSubject takes, as every online service does, apart from the system owners.
func TestAccountIDsFollowTheTokenSubjectRule(t *testing.T) {
	econ, err := economy.New(economy.DefaultConfig(), economy.Options{Store: economy.NewMemoryStore()})
	if err != nil {
		t.Fatal(err)
	}
	svc, err := inbox.New(inbox.Options{Economy: econ})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	longest := strings.Repeat("a", authtoken.MaxSubjectBytes)
	if _, err := svc.ListInbox(ctx, longest); err != nil {
		t.Fatalf("ListInbox for a %d-byte account = %v", len(longest), err)
	}
	for _, bad := range []string{longest + "a", "\xff", "a\x01b", "a\u0085b", economy.SystemOwner, inbox.SystemOwner} {
		if _, err := svc.ListInbox(ctx, bad); !errors.Is(err, inbox.ErrInvalidAccount) {
			t.Errorf("ListInbox for account %q = %v, want ErrInvalidAccount", bad, err)
		}
	}
}

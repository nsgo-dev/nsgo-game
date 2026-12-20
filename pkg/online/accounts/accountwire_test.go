package accounts_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/accountwire"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
)

// TestAccountWireAliases checks that the values game clients import from accountwire are the service's own: one audience, errors.Is across packages, and the account JSON the HTTP API sends.
func TestAccountWireAliases(t *testing.T) {
	if accountwire.ServiceAudience != authtoken.AccountServiceAudience {
		t.Errorf("accountwire.ServiceAudience = %q, authtoken.AccountServiceAudience = %q", accountwire.ServiceAudience, authtoken.AccountServiceAudience)
	}
	for _, e := range []struct{ svc, wire error }{
		{accounts.ErrNotFound, accountwire.ErrNotFound},
		{accounts.ErrTaken, accountwire.ErrTaken},
		{accounts.ErrAlreadyLinked, accountwire.ErrAlreadyLinked},
		{accounts.ErrInvalidEmail, accountwire.ErrInvalidEmail},
		{accounts.ErrWeakPassword, accountwire.ErrWeakPassword},
		{accounts.ErrUnknownProvider, accountwire.ErrUnknownProvider},
		{accounts.ErrUnknownAudience, accountwire.ErrUnknownAudience},
		{accounts.ErrGuestsDisabled, accountwire.ErrGuestsDisabled},
		{accounts.ErrLastCredential, accountwire.ErrLastCredential},
		{accounts.ErrSuspended, accountwire.ErrSuspended},
		{accounts.ErrSpendCapExceeded, accountwire.ErrSpendCapExceeded},
	} {
		if !errors.Is(e.wire, e.svc) {
			t.Errorf("errors.Is(%v, accounts sentinel) = false", e.wire)
		}
	}
	var err error = &accountwire.SuspendedError{Reason: "cheating"}
	var sus *accounts.SuspendedError
	if !errors.As(err, &sus) || !errors.Is(err, accounts.ErrSuspended) {
		t.Errorf("a *accountwire.SuspendedError is not an accounts.SuspendedError matching ErrSuspended")
	}

	p := accounts.Profile{
		Account:    accounts.Account{ID: "a1", Email: "ada@example.com", Created: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), RealName: &accounts.RealName{Status: accounts.RealNameVerified, BirthYear: 1990, PI: "pi"}},
		Identities: []accounts.Identity{{Provider: "steam", Subject: "s1"}},
	}
	got, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"id":"a1","email":"ada@example.com","created":"2026-01-02T03:04:05Z","realName":{"status":"verified","birthYear":1990,"verifiedAt":"0001-01-01T00:00:00Z"},"Identities":[{"provider":"steam","subject":"s1"}]}`
	if string(got) != want {
		t.Errorf("profile JSON = %s, want %s", got, want)
	}
}

package accounts

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/accountwire"
)

// MaxSuspensionReasonBytes bounds a suspension's public reason.
const MaxSuspensionReasonBytes = 500

// SuspendedError is the error a sign-in or refresh of a suspended account returns. errors.Is(err, ErrSuspended) reports it.
type SuspendedError = accountwire.SuspendedError

// suspendedError is the error for a suspension in force; sp may be nil when the suspension was lifted after the store refused a session.
func suspendedError(sp *Suspension) error {
	if sp == nil {
		return &SuspendedError{}
	}
	return &SuspendedError{Until: sp.Until, Reason: sp.Reason}
}

// checkSuspension returns a *SuspendedError when a's suspension is in force now.
func (s *Service) checkSuspension(ctx context.Context, a Account, method string) error {
	if !a.Suspension.ActiveAt(s.now()) {
		return nil
	}
	s.log.InfoContext(ctx, "accounts: suspended account refused", "account", a.ID, "method", method)
	return suspendedError(a.Suspension)
}

// refuseSuspended returns a *SuspendedError when the account's suspension is in force, and ErrNotFound for no such account.
func (s *Service) refuseSuspended(ctx context.Context, accountID string) error {
	a, err := s.store.Account(ctx, accountID)
	if err != nil {
		return s.storeError("account", err)
	}
	return s.checkSuspension(ctx, a, "change")
}

// errInvalidSuspension reports a suspension whose end is not in the future or whose reason is too long or not UTF-8.
var errInvalidSuspension = errors.New("accounts: a suspension must end in the future and have a reason of at most 500 bytes of UTF-8")

// SearchAccounts returns a page of up to limit accounts matching q after cursor, in ascending order of ID; see Store.SearchAccounts.
func (s *Service) SearchAccounts(ctx context.Context, q AccountQuery, cursor string, limit int) (AccountPage, error) {
	if limit < 1 || limit > MaxSearchLimit {
		return AccountPage{}, ErrInvalidSearchLimit
	}
	page, err := s.store.SearchAccounts(ctx, q, cursor, limit)
	if err != nil {
		return AccountPage{}, s.storeError("search accounts", err)
	}
	return page, nil
}

// Suspend suspends an account until until (zero for until it is lifted) with a reason shown to the player, recording actor, such as "op:ada", as who set it. It replaces a suspension the account has. The account's sign-ins and refreshes, and the changes its player makes over HTTP, are refused with a *SuspendedError while it is in force; its sessions are kept, and tokens already issued still read the account until they expire. It returns ErrNotFound for no such account.
func (s *Service) Suspend(ctx context.Context, accountID string, until time.Time, reason, actor string) (Suspension, error) {
	now := s.timestamp()
	if (!until.IsZero() && !until.After(now)) || len(reason) > MaxSuspensionReasonBytes || !utf8.ValidString(reason) {
		return Suspension{}, errInvalidSuspension
	}
	sp := Suspension{Since: now, Reason: reason, Actor: actor}
	if !until.IsZero() {
		sp.Until = until.UTC().Truncate(time.Millisecond)
	}
	if err := s.store.SetSuspension(ctx, accountID, &sp); err != nil {
		return Suspension{}, s.storeError("set suspension", err)
	}
	s.log.InfoContext(ctx, "accounts: account suspended", "account", accountID, "actor", actor)
	return sp, nil
}

// Unsuspend lifts an account's suspension, if it has one, so it signs in and refreshes again. It returns ErrNotFound for no such account.
func (s *Service) Unsuspend(ctx context.Context, accountID, actor string) error {
	if err := s.store.SetSuspension(ctx, accountID, nil); err != nil {
		return s.storeError("set suspension", err)
	}
	s.log.InfoContext(ctx, "accounts: account unsuspended", "account", accountID, "actor", actor)
	return nil
}

// Sessions returns the open sessions of an account, oldest first.
func (s *Service) Sessions(ctx context.Context, accountID string) ([]Session, error) {
	out, err := s.store.Sessions(ctx, accountID)
	if err != nil {
		return nil, s.storeError("sessions", err)
	}
	return out, nil
}

// RevokeSessions ends every session of an account, so no device of it can refresh, and returns how many there were. Tokens already issued stay valid until they expire. It returns ErrNotFound for no such account.
func (s *Service) RevokeSessions(ctx context.Context, accountID string) (int, error) {
	n, err := s.store.DeleteSessions(ctx, accountID)
	if err != nil {
		return 0, s.storeError("delete sessions", err)
	}
	s.log.InfoContext(ctx, "accounts: sessions revoked", "account", accountID, "sessions", n)
	return n, nil
}

// RemoveIdentity removes the account's identity of provider even when it is the account's last way to sign in, which leaves the account reachable only through its open sessions. UnlinkIdentity is the checked form. It returns ErrNotFound when the account has no identity of the provider.
func (s *Service) RemoveIdentity(ctx context.Context, accountID, provider string) error {
	if err := s.store.RemoveIdentity(ctx, accountID, provider); err != nil {
		return s.storeError("remove identity", err)
	}
	s.log.InfoContext(ctx, "accounts: identity removed", "account", accountID, "provider", provider)
	return nil
}

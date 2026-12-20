package accountwire

import (
	"errors"
	"fmt"
	"time"
)

// The errors the account service returns, which the game-side client maps the service's error codes back to. Their text is the service's.
var (
	// ErrNotFound reports an account, session or identity that does not exist.
	ErrNotFound = errors.New("accounts: not found")
	// ErrTaken reports an email address or identity that belongs to another account.
	ErrTaken = errors.New("accounts: already belongs to another account")
	// ErrAlreadyLinked reports an account that already has an email address, or already has an identity of the provider.
	ErrAlreadyLinked = errors.New("accounts: account already linked")
	// ErrInvalidEmail reports an email address that is not a plain address.
	ErrInvalidEmail = errors.New("accounts: invalid email address")
	// ErrWeakPassword reports a password shorter than the service's minimum or longer than its maximum.
	ErrWeakPassword = errors.New("accounts: password too short or too long")
	// ErrUnknownProvider reports an identity provider the service has no verifier for.
	ErrUnknownProvider = errors.New("accounts: unknown identity provider")
	// ErrUnknownAudience reports a token request for an audience that is neither the game's, ServiceAudience nor one the service is configured for.
	ErrUnknownAudience = errors.New("accounts: unknown token audience")
	// ErrGuestsDisabled reports a guest sign-up on a service that does not allow guests.
	ErrGuestsDisabled = errors.New("accounts: guest accounts are disabled")
	// ErrLastCredential reports an attempt to remove the account's last way to sign in.
	ErrLastCredential = errors.New("accounts: cannot remove the last sign-in method")
	// ErrSuspended reports a sign-in or refresh of a suspended account. The service returns it as a *SuspendedError, which carries the suspension's end and public reason.
	ErrSuspended = errors.New("accounts: account suspended")
	// ErrSpendCapExceeded reports a purchase that exceeds the player's statutory per-payment or monthly spending cap.
	ErrSpendCapExceeded = errors.New("accounts: spending cap exceeded")
)

// SuspendedError is the error a sign-in or refresh of a suspended account returns. errors.Is(err, ErrSuspended) reports it.
type SuspendedError struct {
	// Until is when the suspension ends; zero means it lasts until an operator lifts it.
	Until time.Time
	// Reason is the reason shown to the player, empty for none.
	Reason string
}

// Error implements error.
func (e *SuspendedError) Error() string {
	if e.Until.IsZero() {
		return ErrSuspended.Error()
	}
	return fmt.Sprintf("%v until %s", ErrSuspended, e.Until.Format(time.RFC3339))
}

// Is reports whether target is ErrSuspended.
func (e *SuspendedError) Is(target error) bool { return target == ErrSuspended }

package accounts

import (
	"context"
	"errors"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/accountwire"
)

var (
	// ErrNotFound reports an account, session or identity that does not exist.
	ErrNotFound = accountwire.ErrNotFound
	// ErrTaken reports an email address or identity that belongs to another account.
	ErrTaken = accountwire.ErrTaken
	// ErrAlreadyLinked reports an account that already has an email address, or already has an identity of the provider.
	ErrAlreadyLinked = accountwire.ErrAlreadyLinked
	// ErrInvalidCredentials reports a wrong email address or password, an unknown or revoked session, or an identity credential its verifier refused. It never says which.
	ErrInvalidCredentials = errors.New("accounts: invalid credentials")
	// ErrInvalidEmail reports an email address that is not a plain address.
	ErrInvalidEmail = accountwire.ErrInvalidEmail
	// ErrWeakPassword reports a password shorter than the configured minimum or longer than MaxPasswordBytes.
	ErrWeakPassword = accountwire.ErrWeakPassword
	// ErrUnknownProvider reports an identity provider the service has no verifier for.
	ErrUnknownProvider = accountwire.ErrUnknownProvider
	// ErrUnknownAudience reports a token request for an audience that is neither the game's, ServiceAudience nor one of Config.Audiences.
	ErrUnknownAudience = accountwire.ErrUnknownAudience
	// ErrGuestsDisabled reports CreateGuest on a service configured with DisableGuests.
	ErrGuestsDisabled = accountwire.ErrGuestsDisabled
	// ErrLastCredential reports an attempt to remove the account's last way to sign in.
	ErrLastCredential = accountwire.ErrLastCredential
	// ErrSuspended reports a sign-in or refresh of a suspended account. The service returns it as a *SuspendedError, which carries the suspension's end and public reason.
	ErrSuspended = accountwire.ErrSuspended
	// ErrInvalidSearchLimit reports a SearchAccounts limit outside 1 to MaxSearchLimit.
	ErrInvalidSearchLimit = errors.New("accounts: search limit must be from 1 to 1000")
	// ErrInvalidCode reports an unknown, expired, already-used or malformed verification or password-reset code. It never says which.
	ErrInvalidCode = errors.New("accounts: invalid or expired code")
	// ErrEmailUnverified reports SignInEmail on an account whose email address has not been verified when Config.RequireVerifiedEmail is set.
	ErrEmailUnverified = errors.New("accounts: email address not verified")
	// ErrRateLimited reports too many verification or password-reset requests for an address within the configured window.
	ErrRateLimited = errors.New("accounts: too many requests")
	// ErrMailDisabled reports a verification or password-reset request on a service configured without a Mailer.
	ErrMailDisabled = errors.New("accounts: email delivery is not configured")
)

// MaxSearchLimit is the largest page SearchAccounts returns, so one call cannot read a whole table into memory.
const MaxSearchLimit = 1000

// Account is one player's account.
type Account = accountwire.Account

// Suspension keeps an account from signing in and refreshing its sessions until it ends. Its sessions are kept, so they refresh again once it is lifted or over; tokens issued before it began stay valid until they expire.
type Suspension = accountwire.Suspension

// AccountQuery selects the accounts SearchAccounts returns. Every field set must match; a zero query matches every account.
type AccountQuery struct {
	// IDPrefix matches accounts whose ID starts with it.
	IDPrefix string
	// EmailPrefix matches accounts whose normalized email address starts with it.
	EmailPrefix string
	// Provider matches accounts with an identity of the provider.
	Provider string
	// Subject matches accounts with an identity whose subject is exactly it, of Provider when that is set.
	Subject string
	// CreatedFrom, when set, matches accounts created at or after it.
	CreatedFrom time.Time
	// CreatedBefore, when set, matches accounts created before it.
	CreatedBefore time.Time
}

// AccountPage is one page of SearchAccounts.
type AccountPage struct {
	// Accounts are the matching accounts, in ascending order of ID.
	Accounts []Account
	// Next is the cursor of the next page, empty when this is the last one.
	Next string
}

// Identity is an account's identity at a provider, such as a Game Center player or a Steam user.
type Identity = accountwire.Identity

// Session is one signed-in device. The store keeps only a hash of the session's secret.
type Session struct {
	// ID is the session's random ID, the part of the device's credential before the dot.
	ID string
	// AccountID is the account the session signs in to.
	AccountID string
	// SecretHash is the SHA-256 of the session's secret, in hex.
	SecretHash string
	// Created is when the session was opened, to the millisecond.
	Created time.Time
	// PasswordHash, set for a session opened with the account's password, is the password hash the password was checked against. CreateSession then stores the session only while that is still the account's password hash, so a sign-in that checked the old password just before ChangePasswordHash replaced it cannot open a session that outlives the change. The store does not keep it, and Session returns it empty.
	PasswordHash string
}

// Code kinds for single-use email verification and password reset codes.
const (
	// CodeVerifyEmail marks an account's email address as verified.
	CodeVerifyEmail = "verify_email"
	// CodePasswordReset replaces an account's password and revokes every session.
	CodePasswordReset = "password_reset"
)

// Code is a single-use, expiring verification or password-reset code. The store keeps only a hash of the code's secret.
type Code struct {
	// ID is the code's random ID, the part before the dot.
	ID string
	// AccountID is the account the code belongs to.
	AccountID string
	// Kind is CodeVerifyEmail or CodePasswordReset.
	Kind string
	// Email is the normalized email address the code was issued for.
	Email string
	// SecretHash is the SHA-256 of the code's secret, in hex.
	SecretHash string
	// Created is when the code was created, to the millisecond.
	Created time.Time
	// Expires is when the code stops working, to the millisecond.
	Expires time.Time
}

// Store keeps the service's accounts, identities and sessions. Implementations must be safe for concurrent use and enforce the uniqueness the methods state atomically, so that two devices racing to claim one email address or identity cannot both succeed. Package storetest checks a Store against this contract.
type Store interface {
	// CreateAccount stores a new account with the password hash (empty for none; only with an Email) and links the identities to it, all or nothing. It returns ErrTaken when the ID, email address or an identity already exists, or when two identities share a provider.
	CreateAccount(ctx context.Context, a Account, passwordHash string, identities ...Identity) error
	// Account returns the account with id, or ErrNotFound.
	Account(ctx context.Context, id string) (Account, error)
	// AccountByEmail returns the account with the normalized email address and its password hash, or ErrNotFound.
	AccountByEmail(ctx context.Context, email string) (Account, string, error)
	// SetEmail gives an account without an email address one and its password hash. It returns ErrNotFound for no such account, ErrAlreadyLinked when the account has an email address, ErrInvalidEmail for an empty address, and ErrTaken when another account has this one.
	SetEmail(ctx context.Context, id, email, passwordHash string) error
	// SetPasswordHash replaces the password hash of an account with an email address while it is still oldHash, as rehashing a password at a new cost does, so a rehash cannot undo a password change that happened since the password was checked. It returns ErrNotFound for no such account, an account without an email address, or a hash other than oldHash, and leaves the account's sessions alone.
	SetPasswordHash(ctx context.Context, id, oldHash, newHash string) error
	// ChangePasswordHash replaces the password hash of an account with an email address and deletes every session of the account except keepSession (none when empty or not the account's), all or nothing. It is atomic with CreateSession: a session of the account is either created before the change and deleted by it, or created after it. It returns ErrNotFound for no such account or an account without an email address.
	ChangePasswordHash(ctx context.Context, id, passwordHash, keepSession string) error
	// LinkIdentity links an identity to an account. It returns nil when the identity is already linked to this account, ErrNotFound for no such account, ErrTaken when another account has the identity, and ErrAlreadyLinked when the account has another identity of the provider.
	LinkIdentity(ctx context.Context, id string, identity Identity, at time.Time) error
	// UnlinkIdentity removes the account's identity for provider unless it is the account's last way to sign in. It returns ErrNotFound for no such account or no identity of the provider, and ErrLastCredential when the account has no email address and no other identity. The check and the removal are atomic, so two devices unlinking an account's two identities at once cannot both succeed.
	UnlinkIdentity(ctx context.Context, id, provider string) error
	// AccountByIdentity returns the account an identity is linked to, or ErrNotFound.
	AccountByIdentity(ctx context.Context, identity Identity) (Account, error)
	// Identities returns the identities linked to an account, sorted by provider; none for an unknown account.
	Identities(ctx context.Context, id string) ([]Identity, error)
	// CreateSession stores a new session of an existing account. It returns ErrNotFound for no such account, ErrTaken when the session ID exists, ErrInvalidCredentials when s.PasswordHash is set and is no longer the account's password hash, and ErrSuspended when the account's suspension is in force at s.Created.
	CreateSession(ctx context.Context, s Session) error
	// Session returns the session with id, or ErrNotFound.
	Session(ctx context.Context, id string) (Session, error)
	// DeleteSession deletes the session with id, or returns ErrNotFound.
	DeleteSession(ctx context.Context, id string) error
	// DeleteAccount removes an account and all linked identities and sessions.
	DeleteAccount(ctx context.Context, id string) error
	// SearchAccounts returns up to limit (1 to MaxSearchLimit, else ErrInvalidSearchLimit) accounts matching q with IDs after cursor ("" for the first page), in ascending order of ID, and the cursor of the next page. Paging by ID keeps the pages stable while accounts are created: an account that existed when the search began appears exactly once, wherever new ones land.
	SearchAccounts(ctx context.Context, q AccountQuery, cursor string, limit int) (AccountPage, error)
	// SetSuspension sets the suspension of an account, replacing any it has, or lifts it when s is nil. It returns ErrNotFound for no such account. It is atomic with CreateSession: a session of the account is created either before the suspension or after it, and CreateSession refuses one while it is in force.
	SetSuspension(ctx context.Context, id string, s *Suspension) error
	// RemoveIdentity removes the account's identity for provider even when it is the account's last way to sign in, for an operator who means to. It returns ErrNotFound for no such account or no identity of the provider.
	RemoveIdentity(ctx context.Context, id, provider string) error
	// Sessions returns the sessions of an account, in order of creation and then of ID; none for an unknown account.
	Sessions(ctx context.Context, id string) ([]Session, error)
	// DeleteSessions deletes every session of an account and returns how many there were. It returns ErrNotFound for no such account.
	DeleteSessions(ctx context.Context, id string) (int, error)
	// CreateCode stores a single-use code for an existing account whose Email matches c.Email, cleaning up any expired codes of that account. It returns ErrNotFound for no such account or a mismatched email, and ErrTaken when c.ID already exists.
	CreateCode(ctx context.Context, c Code) error
	// Code returns the code with id, or ErrNotFound.
	Code(ctx context.Context, id string) (Code, error)
	// DeleteCode deletes the code with id, or returns ErrNotFound.
	DeleteCode(ctx context.Context, id string) error
	// VerifyEmailCode atomically validates a CodeVerifyEmail code (constant-time SecretHash match, at before Expires, account exists with matching email, and not suspended at at), marks the account's email verified, deletes all CodeVerifyEmail codes of the account, and returns the account ID. It returns ErrInvalidCode for an unknown, mismatched, wrong-kind or expired code, and (accountID, ErrSuspended) without consuming the code when the account is suspended at at.
	VerifyEmailCode(ctx context.Context, id, secretHash string, at time.Time) (string, error)
	// ResetPasswordCode atomically validates a CodePasswordReset code (constant-time SecretHash match, at before Expires, account exists with matching email, and not suspended at at), replaces the account's password hash, deletes every session and every CodePasswordReset code of the account, and returns the account ID. It is atomic with CreateSession: a session of the account is either created before the reset and deleted by it, or created after it. It returns ErrInvalidCode for an unknown, mismatched, wrong-kind or expired code, and (accountID, ErrSuspended) without consuming the code when the account is suspended at at.
	ResetPasswordCode(ctx context.Context, id, secretHash, passwordHash string, at time.Time) (string, error)
}

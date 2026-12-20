package accountwire

import "time"

// ServiceAudience is the audience of tokens for the account service itself: GET /v1/me and the link endpoints accept only these, so a game server that holds a player's game token cannot read or change the account. It equals authtoken.AccountServiceAudience.
const ServiceAudience = "accounts"

// Account is one player's account.
type Account struct {
	// ID is the account's permanent random ID, the key of everything the game keeps for the player.
	ID string `json:"id"`
	// Email is the account's normalized email address, empty for none.
	Email string `json:"email,omitempty"`
	// EmailVerified reports whether the account's email address has been verified.
	EmailVerified bool `json:"emailVerified,omitempty"`
	// Created is when the account was created, to the millisecond.
	Created time.Time `json:"created"`
	// Suspension is the account's suspension, nil for none. It is left out of the account's JSON, and so out of the player's data export.
	Suspension *Suspension `json:"-"`
	// RealName is the account's real-name verification metadata (status, birth year/month, verification time), nil when unverified. It never holds a plaintext legal name or Resident ID number.
	RealName *RealName `json:"realName,omitempty"`
}

// Suspension keeps an account from signing in and refreshing its sessions until it ends. Its sessions are kept, so they refresh again once it is lifted or over; tokens issued before it began stay valid until they expire.
type Suspension struct {
	// Since is when the suspension was set, to the millisecond.
	Since time.Time
	// Until is when the suspension ends, to the millisecond; zero means it lasts until an operator lifts it.
	Until time.Time
	// Reason is the reason shown to the player, empty for none.
	Reason string
	// Actor names who set the suspension, such as "op:ada".
	Actor string
}

// ActiveAt reports whether the suspension is in force at t: it has no end or ends after t. A nil suspension is never active.
func (s *Suspension) ActiveAt(t time.Time) bool {
	return s != nil && (s.Until.IsZero() || s.Until.After(t))
}

// Identity is an account's identity at a provider, such as a Game Center player or a Steam user.
type Identity struct {
	// Provider names the provider, such as "gamecenter", "playgames", "steam" or "google".
	Provider string `json:"provider"`
	// Subject is the provider's stable ID for the player.
	Subject string `json:"subject"`
}

// Profile is an account with its linked identities.
type Profile struct {
	Account
	// Identities are the account's linked identities, sorted by provider.
	Identities []Identity
}

// Guest reports whether the account has neither an email address nor an identity, so only its sessions can sign in to it.
func (p Profile) Guest() bool { return p.Email == "" && len(p.Identities) == 0 }

// RealNameStatus is the state of an account's mainland China real-name verification.
type RealNameStatus string

const (
	// RealNameUnverified indicates the account has not completed real-name verification.
	RealNameUnverified RealNameStatus = ""
	// RealNamePending indicates verification was submitted and is awaiting authority confirmation.
	RealNamePending RealNameStatus = "pending"
	// RealNameVerified indicates the account's real-name verification succeeded.
	RealNameVerified RealNameStatus = "verified"
	// RealNameFailed indicates the account's real-name verification failed.
	RealNameFailed RealNameStatus = "failed"
)

// RealName holds an account's real-name verification metadata. It never stores the player's plaintext legal name or Resident ID number—only verification status, birth year and month (for age-band calculation), the pseudonymized authority identifier PI (excluded from player-facing JSON), and the verification timestamp.
type RealName struct {
	// Status is RealNamePending, RealNameVerified, or RealNameFailed.
	Status RealNameStatus `json:"status"`
	// BirthYear is the player's 4-digit birth year, 0 when unknown.
	BirthYear int `json:"birthYear,omitempty"`
	// BirthMonth is the player's birth month (1-12), 0 when unknown.
	BirthMonth int `json:"birthMonth,omitempty"`
	// PI is the pseudonymized identifier issued by the verification authority (such as NPPA's pi). Excluded from player-facing JSON and data exports.
	PI string `json:"-"`
	// VerifiedAt is when the verification status was recorded, to the millisecond.
	VerifiedAt time.Time `json:"verifiedAt,omitempty"`
}

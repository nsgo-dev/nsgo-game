package social

import (
	"context"
	"errors"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
)

// Query and identifier limits.
const (
	// MaxAccountLength is the longest account ID, in bytes, accepted by the social store and service: the longest token subject.
	MaxAccountLength = authtoken.MaxSubjectBytes
	// MaxFriendsPageLimit is the largest page size Friends returns in one call.
	MaxFriendsPageLimit = 200
	// DefaultFriendsPageLimit is the page size Friends uses when limit is omitted or zero on HTTP.
	DefaultFriendsPageLimit = 50
	// MaxImportSubjects is the most external provider subjects one ImportFriends call processes.
	MaxImportSubjects = 200
)

// Errors returned by Store and Service in addition to ErrBlocked and ErrLimit.
var (
	// ErrInvalidAccount is returned when an account ID is empty, too long, not UTF-8, holds a control character, or matches the other account.
	ErrInvalidAccount = errors.New("social: invalid account")
	// ErrRateLimited is returned when an account exceeds Config.InviteRateLimit for outgoing invitations.
	ErrRateLimited = errors.New("social: invite rate limit exceeded")
	// ErrNotFound is returned when a friend code has no owning account or an account has no friend code yet.
	ErrNotFound = errors.New("social: not found")
	// ErrInvalidQuery is returned for an unknown EdgeState filter, out-of-range limit, or invalid import request.
	ErrInvalidQuery = errors.New("social: invalid query")
	// ErrInvalidCode is returned for a malformed friend code.
	ErrInvalidCode = errors.New("social: invalid friend code")
	// ErrTaken is returned by Store.SetFriendCode when the candidate friend code already belongs to another account.
	ErrTaken = errors.New("social: friend code already taken")
	// ErrFriendCodesDisabled is returned when friend codes are disabled by configuration.
	ErrFriendCodesDisabled = errors.New("social: friend codes disabled")
	// ErrImportDisabled is returned by ImportFriends when no IdentityLookup is configured on the service.
	ErrImportDisabled = errors.New("social: friend import not configured")
)

// AddResult reports how AddFriend changed the relation between two accounts.
type AddResult string

const (
	// AddUnchanged means the accounts were already friends or account had already invited other.
	AddUnchanged AddResult = "unchanged"
	// AddInvited means a new pending invitation from account to other was created.
	AddInvited AddResult = "invited"
	// AddAccepted means other had already invited account, so both edges became StateFriend.
	AddAccepted AddResult = "accepted"
)

// AddLimits carries the caps AddFriend checks atomically inside a store transaction. A zero field disables that cap.
type AddLimits struct {
	// MaxFriends caps mutual StateFriend edges per account.
	MaxFriends int
	// MaxPendingInvites caps outgoing StateInviteSent edges per account.
	MaxPendingInvites int
}

// EdgePage is one cursor-paginated page of edges returned by Friends.
type EdgePage struct {
	// Edges are the matching edges, ordered by Other ascending.
	Edges []Edge `json:"edges"`
	// Next is the cursor for the next page, empty when this is the last page.
	Next string `json:"next,omitempty"`
}

// Store persists friend, invitation and block edges and optional friend codes between accounts.
// Implementations must be safe for concurrent use and update both sides of an edge pair atomically
// in a single transaction so concurrent mutual adds, removals and blocks never leave half-updated pairs
// or overshoot limits. Package storetest checks a Store against this contract.
type Store interface {
	// AddFriend atomically invites other on account's behalf or promotes a pending invitation from
	// other into mutual StateFriend. Both rows (account->other and other->account) are read and
	// updated in one transaction:
	//   - If either side holds StateBlocked, returns ("", ErrBlocked) without modifying anything.
	//   - If account->other is already StateFriend or StateInviteSent, returns (AddUnchanged, nil).
	//   - If account->other is StateInviteReceived, checks limits.MaxFriends for both account and
	//     other (when positive) and promotes both rows to StateFriend with Updated=now, returning (AddAccepted, nil).
	//   - Otherwise checks limits.MaxPendingInvites for account's StateInviteSent and limits.MaxFriends
	//     for account's StateFriend (when positive) and writes account->other=StateInviteSent and
	//     other->account=StateInviteReceived with Updated=now, returning (AddInvited, nil).
	AddFriend(ctx context.Context, account, other string, limits AddLimits, now time.Time) (AddResult, error)

	// RemoveFriend atomically deletes a friendship or invitation (StateFriend, StateInviteSent or
	// StateInviteReceived) on both sides in one transaction and reports whether one existed.
	// It never removes a StateBlocked edge in either direction.
	RemoveFriend(ctx context.Context, account, other string) (bool, error)

	// Block atomically sets account->other to StateBlocked with Updated=now and deletes any
	// non-block edge other->account in one transaction. A StateBlocked edge other->account
	// already holds stays in place.
	Block(ctx context.Context, account, other string, now time.Time) error

	// Unblock removes account->other when it is StateBlocked and reports whether it existed.
	// It never alters other->account.
	Unblock(ctx context.Context, account, other string) (bool, error)

	// Edge returns account's edge toward other, and whether one exists.
	Edge(ctx context.Context, account, other string) (Edge, bool, error)

	// Friends returns up to limit (1 to MaxFriendsPageLimit, else ErrInvalidQuery) edges of
	// account matching state (or all states when state is empty) with Other strictly after
	// cursor ("" for the first page), ordered by Other ascending in byte order.
	Friends(ctx context.Context, account string, state EdgeState, cursor string, limit int) (EdgePage, error)

	// Blocked reports whether a blocks b or b blocks a.
	Blocked(ctx context.Context, a, b string) (bool, error)

	// FriendCode returns account's assigned friend code, or ErrNotFound when it has none.
	FriendCode(ctx context.Context, account string) (string, error)

	// SetFriendCode atomically assigns code to account if account does not already have one,
	// returning account's code (existing or newly stored). It returns ErrTaken when code
	// already belongs to a different account.
	SetFriendCode(ctx context.Context, account, code string, now time.Time) (string, error)

	// AccountByFriendCode returns the account owning code, or ErrNotFound.
	AccountByFriendCode(ctx context.Context, code string) (string, error)
}

// validAccount reports whether id passes the token subject rule every online service shares, authtoken.ValidSubject: 1 to MaxAccountLength bytes of valid UTF-8 with no control characters.
func validAccount(id string) bool {
	return authtoken.ValidSubject(id) == nil
}

func validatePair(account, other string) error {
	if !validAccount(account) || !validAccount(other) || account == other {
		return ErrInvalidAccount
	}
	return nil
}

func normalizeTime(now time.Time) time.Time {
	if now.IsZero() {
		now = time.Now()
	}
	return now.UTC().Truncate(time.Millisecond)
}

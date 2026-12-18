package social

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
)

// EventKind names the friend lifecycle event delivered to a Notifier.
type EventKind string

const (
	// EventInviteReceived is sent to the recipient when an account sends a new friend invitation.
	EventInviteReceived EventKind = "friend_invite_received"
	// EventInviteAccepted is sent to the original inviter when the recipient accepts their invitation.
	EventInviteAccepted EventKind = "friend_invite_accepted"
)

// Event describes a friend or group event delivered to an account via Options.Notifier.
type Event struct {
	// Kind is one of the Event kinds, such as EventInviteReceived or EventGroupJoinRequested.
	Kind EventKind `json:"kind"`
	// To is the account receiving the notification.
	To string `json:"to"`
	// From is the account whose action produced the event, empty for server code.
	From string `json:"from"`
	// Group is the group a group event is about.
	Group string `json:"group,omitempty"`
	// Role is the recipient's role after a group event, empty when it left the group.
	Role Role `json:"role,omitempty"`
	// At is when the event occurred, in UTC.
	At time.Time `json:"at"`
}

// Notifier receives friend and group events.
// Implementations may forward events to pkg/online/realtime.Store or another push layer.
type Notifier interface {
	// NotifySocialEvent handles one social event.
	NotifySocialEvent(ctx context.Context, ev Event)
}

// NotifierFunc adapts a function to the Notifier interface.
type NotifierFunc func(ctx context.Context, ev Event)

// NotifySocialEvent calls fn(ctx, ev).
func (fn NotifierFunc) NotifySocialEvent(ctx context.Context, ev Event) {
	fn(ctx, ev)
}

// IdentityLookup resolves an external provider identity (such as Steam or Game Center) to an account.
// accounts.Store satisfies this interface directly via AccountByIdentity.
type IdentityLookup interface {
	// AccountByIdentity returns the account linked to identity, or accounts.ErrNotFound.
	AccountByIdentity(ctx context.Context, identity accounts.Identity) (accounts.Account, error)
}

// ImportResult summarizes an ImportFriends call.
type ImportResult struct {
	// Added lists account IDs that were invited or became mutual friends.
	Added []string `json:"added"`
	// AlreadyConnected lists account IDs that were already friends or had a pending sent invite.
	AlreadyConnected []string `json:"alreadyConnected,omitempty"`
	// Blocked lists account IDs skipped because either side blocked the other.
	Blocked []string `json:"blocked,omitempty"`
	// LimitReached reports whether importing stopped early due to MaxFriends, MaxPendingInvites or InviteRateLimit.
	LimitReached bool `json:"limitReached,omitempty"`
	// Unmatched counts external subjects with no linked account (or matching the caller itself).
	Unmatched int `json:"unmatched,omitempty"`
}

// Options are the dependencies of a Service besides its Config.
type Options struct {
	// Store persists edges and friend codes; nil uses a new MemoryStore.
	Store Store
	// Tokens verifies account tokens for Handler; nil is allowed when only calling Service from Go.
	// Build it for Config.TokenAudience with authtoken.NewVerifierFor.
	Tokens *authtoken.Verifier
	// Identities resolves external provider identities for ImportFriends (for example an accounts.Store).
	// Nil disables ImportFriends.
	Identities IdentityLookup
	// Notifier receives friend invitation and group membership events; nil disables notifications.
	Notifier Notifier
	// FriendCodeKey is an optional secret key mixed into deterministic friend-code derivation.
	FriendCodeKey []byte
	// Groups persists groups and their members; nil uses Store when it is also a GroupStore (as sqlstore.Store is), else a new MemoryGroupStore.
	Groups GroupStore
	// GroupNameFilter, when set, may refuse a group name with an error, such as a word filter; it receives the trimmed name. accounts.PublicDirectory.NameFilter has the same type, so one filter can serve usernames and group names.
	GroupNameFilter func(name string) error
	// Chat, when set, gets a group channel (ChannelID(GroupChannel, id, "")) per group whose members are the group's owners, admins and members, kept in step as membership changes through the Service.
	Chat *Chat
	// Now is the service's clock; nil uses time.Now.
	Now func() time.Time
}

// Service manages friends, blocks, friend codes, invite rate limits, identity imports and HTTP routes
// backed by a persistent or in-memory Store. It is safe for concurrent use.
type Service struct {
	cfg           Config
	store         Store
	tokens        *authtoken.Verifier
	identities    IdentityLookup
	notifier      Notifier
	friendCodeKey []byte
	now           func() time.Time
	limiter       *inviteLimiter
	groups        GroupStore
	nameFilter    func(string) error
	chat          *Chat
	// chatMu serializes syncGroupChat, so the group channels follow the store's last committed roles.
	chatMu sync.Mutex
}

// New constructs a Service from cfg and opts, validating cfg and the token verifier audience.
func New(cfg Config, opts Options) (*Service, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if opts.Tokens != nil {
		if got, want := opts.Tokens.Audience(), cfg.TokenAudience(); got != want {
			return nil, fmt.Errorf("social: token verifier accepts audience %q, want %q: build it with authtoken.NewVerifierFor(keySet, %q)", got, want, want)
		}
		if opts.Tokens.AcceptsGameServerTokens() {
			return nil, fmt.Errorf("social: audience %q is the game servers' audience of the key set: set Config.Audience to a dedicated service audience such as %q", cfg.TokenAudience(), DefaultAudience)
		}
	}
	store := opts.Store
	if store == nil {
		store = NewMemoryStore()
	}
	groups := opts.Groups
	if groups == nil {
		if gs, ok := store.(GroupStore); ok {
			groups = gs
		} else {
			groups = NewMemoryGroupStore()
		}
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	cfg.AllowedOrigins = slices.Clone(cfg.AllowedOrigins)
	var lim *inviteLimiter
	if cfg.InviteRateLimit.Limit > 0 {
		lim = newInviteLimiter(cfg.InviteRateLimit.Limit, time.Duration(cfg.InviteRateLimit.Window))
	}
	return &Service{
		cfg:           cfg,
		store:         store,
		tokens:        opts.Tokens,
		identities:    opts.Identities,
		notifier:      opts.Notifier,
		friendCodeKey: slices.Clone(opts.FriendCodeKey),
		now:           nowFn,
		limiter:       lim,
		groups:        groups,
		nameFilter:    opts.GroupNameFilter,
		chat:          opts.Chat,
	}, nil
}

// Config returns a copy of the service's configuration.
func (s *Service) Config() Config {
	c := s.cfg
	c.AllowedOrigins = slices.Clone(s.cfg.AllowedOrigins)
	return c
}

func (s *Service) limits() AddLimits {
	return AddLimits{
		MaxFriends:        s.cfg.EffectiveMaxFriends(),
		MaxPendingInvites: s.cfg.EffectiveMaxPendingInvites(),
	}
}

// AddFriend sends a friend invitation from account to other, or accepts an existing invitation from
// other into a mutual friendship. It enforces blocks, MaxFriends, MaxPendingInvites and
// Config.InviteRateLimit (charging the rate limit only for new outgoing invitations), and delivers
// EventInviteReceived or EventInviteAccepted to Options.Notifier when state changes.
func (s *Service) AddFriend(ctx context.Context, account, other string) (AddResult, error) {
	if err := validatePair(account, other); err != nil {
		return "", err
	}
	now := normalizeTime(s.now())

	var reserved uint64
	if s.limiter != nil {
		id, ok := s.limiter.reserve(account, now)
		if ok {
			reserved = id
		} else {
			// Rate-limit bucket is full. Accepting an existing incoming invite, re-adding
			// an existing friend/sent invite, or hitting a block must still behave accurately
			// without creating a new outgoing invite.
			blocked, err := s.store.Blocked(ctx, account, other)
			if err != nil {
				return "", err
			}
			if blocked {
				return "", ErrBlocked
			}
			edge, exists, err := s.store.Edge(ctx, account, other)
			if err != nil {
				return "", err
			}
			if !exists {
				return "", ErrRateLimited
			}
			switch edge.State {
			case StateFriend, StateInviteSent:
				return AddUnchanged, nil
			case StateInviteReceived:
				// Proceed to accept without charging the outgoing invite rate limit.
			default:
				return "", ErrRateLimited
			}
		}
	}

	res, err := s.store.AddFriend(ctx, account, other, s.limits(), now)
	if reserved != 0 && (err != nil || res != AddInvited) {
		s.limiter.refund(account, reserved)
	}
	if err != nil {
		return "", err
	}
	if s.notifier != nil {
		switch res {
		case AddInvited:
			s.notifier.NotifySocialEvent(ctx, Event{
				Kind: EventInviteReceived,
				To:   other,
				From: account,
				At:   now,
			})
		case AddAccepted:
			s.notifier.NotifySocialEvent(ctx, Event{
				Kind: EventInviteAccepted,
				To:   other,
				From: account,
				At:   now,
			})
		}
	}
	return res, nil
}

// RemoveFriend cancels account's pending invite to other, declines other's pending invite to account,
// or ends their mutual friendship on both sides. It never lifts a block.
func (s *Service) RemoveFriend(ctx context.Context, account, other string) (bool, error) {
	if err := validatePair(account, other); err != nil {
		return false, err
	}
	return s.store.RemoveFriend(ctx, account, other)
}

// Block records that account blocks other, atomically overriding any friendship or pending invite
// between them while preserving any block other already holds on account.
func (s *Service) Block(ctx context.Context, account, other string) error {
	if err := validatePair(account, other); err != nil {
		return err
	}
	return s.store.Block(ctx, account, other, normalizeTime(s.now()))
}

// Unblock removes account's block on other. It never lifts a block other holds on account.
func (s *Service) Unblock(ctx context.Context, account, other string) (bool, error) {
	if err := validatePair(account, other); err != nil {
		return false, err
	}
	return s.store.Unblock(ctx, account, other)
}

// Friends returns a cursor-paginated page of account's edges in state (or all states when empty),
// ordered by Other ascending. A zero limit uses DefaultFriendsPageLimit; limits outside
// 1..MaxFriendsPageLimit return ErrInvalidQuery.
func (s *Service) Friends(ctx context.Context, account string, state EdgeState, cursor string, limit int) (EdgePage, error) {
	if !validAccount(account) {
		return EdgePage{}, ErrInvalidAccount
	}
	if state != "" && !state.Valid() {
		return EdgePage{}, ErrInvalidQuery
	}
	if !utf8.ValidString(cursor) {
		return EdgePage{}, ErrInvalidQuery
	}
	if limit == 0 {
		limit = DefaultFriendsPageLimit
	}
	if limit < 1 || limit > MaxFriendsPageLimit {
		return EdgePage{}, ErrInvalidQuery
	}
	return s.store.Friends(ctx, account, state, cursor, limit)
}

// Blocked reports whether a blocks b or b blocks a.
func (s *Service) Blocked(ctx context.Context, a, b string) (bool, error) {
	if !validAccount(a) || !validAccount(b) {
		return false, ErrInvalidAccount
	}
	if a == b {
		return false, nil
	}
	return s.store.Blocked(ctx, a, b)
}

// AreFriends reports whether a and b are mutual friends (StateFriend).
func (s *Service) AreFriends(ctx context.Context, a, b string) (bool, error) {
	if !validAccount(a) || !validAccount(b) {
		return false, ErrInvalidAccount
	}
	if a == b {
		return false, nil
	}
	edge, ok, err := s.store.Edge(ctx, a, b)
	if err != nil {
		return false, err
	}
	return ok && edge.State == StateFriend, nil
}

// FriendIDs returns up to limit of account's mutual friend IDs (all of them when limit <= 0),
// ordered ascending. It satisfies the selfhost leaderboard FriendGraph interface directly.
func (s *Service) FriendIDs(ctx context.Context, account string, limit int) ([]string, error) {
	if !validAccount(account) {
		return nil, ErrInvalidAccount
	}
	var out []string
	cursor := ""
	for {
		chunk := MaxFriendsPageLimit
		if limit > 0 {
			rem := limit - len(out)
			if rem <= 0 {
				break
			}
			if rem < chunk {
				chunk = rem
			}
		}
		page, err := s.store.Friends(ctx, account, StateFriend, cursor, chunk)
		if err != nil {
			return nil, err
		}
		for _, e := range page.Edges {
			out = append(out, e.Other)
		}
		if page.Next == "" || (limit > 0 && len(out) >= limit) {
			break
		}
		cursor = page.Next
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

// friendCodeChars is a 32-character unambiguous uppercase ASCII alphabet (omitting 0, 1, I and O).
const (
	friendCodeChars       = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	friendCodeLength      = 8
	maxFriendCodeAttempts = 32
)

// NormalizeFriendCode validates and canonicalizes a friend code by trimming whitespace, removing
// hyphens and spaces, uppercasing, checking the 8-character alphabet, and formatting as "XXXX-XXXX".
func NormalizeFriendCode(raw string) (string, error) {
	var clean [friendCodeLength]byte
	n := 0
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '-' || c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			continue
		}
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if !strings.ContainsRune(friendCodeChars, rune(c)) {
			return "", ErrInvalidCode
		}
		if n >= friendCodeLength {
			return "", ErrInvalidCode
		}
		clean[n] = c
		n++
	}
	if n != friendCodeLength {
		return "", ErrInvalidCode
	}
	return string(clean[:4]) + "-" + string(clean[4:]), nil
}

func deriveFriendCode(key []byte, account string, attempt int) string {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("nsgo-social-friend-code-v1:"))
	_, _ = mac.Write([]byte(account))
	_, _ = mac.Write([]byte{':'})
	_, _ = mac.Write([]byte(strconv.Itoa(attempt)))
	sum := mac.Sum(nil)
	v := binary.BigEndian.Uint64(sum[:8])
	var raw [friendCodeLength]byte
	for i := 0; i < friendCodeLength; i++ {
		raw[i] = friendCodeChars[v&31]
		v >>= 5
	}
	return string(raw[:4]) + "-" + string(raw[4:])
}

// FriendCode returns account's friend code, deterministically generating and storing one on first
// use (retrying on collision until a unique code is persisted). It returns ErrFriendCodesDisabled
// when Config.DisableFriendCodes is true.
func (s *Service) FriendCode(ctx context.Context, account string) (string, error) {
	if s.cfg.DisableFriendCodes {
		return "", ErrFriendCodesDisabled
	}
	if !validAccount(account) {
		return "", ErrInvalidAccount
	}
	if code, err := s.store.FriendCode(ctx, account); err == nil {
		return code, nil
	} else if !errors.Is(err, ErrNotFound) {
		return "", err
	}
	now := normalizeTime(s.now())
	key := s.friendCodeKey
	if len(key) == 0 {
		key = []byte("nsgo-social-default-friend-code-key")
	}
	for attempt := 0; attempt < maxFriendCodeAttempts; attempt++ {
		candidate := deriveFriendCode(key, account, attempt)
		code, err := s.store.SetFriendCode(ctx, account, candidate, now)
		if err == nil {
			return code, nil
		}
		if errors.Is(err, ErrTaken) {
			continue
		}
		return "", err
	}
	return "", fmt.Errorf("social: exhausted friend code attempts for %q", account)
}

// AccountByFriendCode resolves a friend code (accepting flexible casing and hyphenation) to its owning
// account ID. It returns ErrFriendCodesDisabled when disabled, ErrInvalidCode for a malformed code,
// and ErrNotFound when no account owns the code.
func (s *Service) AccountByFriendCode(ctx context.Context, code string) (string, error) {
	if s.cfg.DisableFriendCodes {
		return "", ErrFriendCodesDisabled
	}
	norm, err := NormalizeFriendCode(code)
	if err != nil {
		return "", err
	}
	return s.store.AccountByFriendCode(ctx, norm)
}

// AddFriendByCode resolves code to its target account and calls AddFriend, applying the same
// invitation, mutual acceptance, block, limit, rate-limit and notification rules.
func (s *Service) AddFriendByCode(ctx context.Context, account, code string) (string, AddResult, error) {
	if !validAccount(account) {
		return "", "", ErrInvalidAccount
	}
	target, err := s.AccountByFriendCode(ctx, code)
	if err != nil {
		return "", "", err
	}
	res, err := s.AddFriend(ctx, account, target)
	if err != nil {
		return "", "", err
	}
	return target, res, nil
}

// ImportFriends resolves external provider subjects (such as Steam or Game Center friend IDs) via
// Options.Identities (accounts.Store.AccountByIdentity) and invites or accepts each matched account
// through AddFriend, respecting blocks, limits and invite rate limits.
func (s *Service) ImportFriends(ctx context.Context, account, provider string, subjects []string) (ImportResult, error) {
	if s.identities == nil {
		return ImportResult{}, ErrImportDisabled
	}
	if !validAccount(account) {
		return ImportResult{}, ErrInvalidAccount
	}
	if !validProvider(provider) || len(subjects) > MaxImportSubjects {
		return ImportResult{}, ErrInvalidQuery
	}

	res := ImportResult{Added: []string{}}
	seen := make(map[string]struct{}, len(subjects))
	for _, rawSubj := range subjects {
		if !utf8.ValidString(rawSubj) {
			return ImportResult{}, ErrInvalidQuery
		}
		subj := strings.TrimSpace(rawSubj)
		if subj == "" {
			continue
		}
		if _, dup := seen[subj]; dup {
			continue
		}
		seen[subj] = struct{}{}

		acct, err := s.identities.AccountByIdentity(ctx, accounts.Identity{Provider: provider, Subject: subj})
		if err != nil {
			if errors.Is(err, accounts.ErrNotFound) {
				res.Unmatched++
				continue
			}
			return ImportResult{}, err
		}
		if acct.ID == account || !validAccount(acct.ID) {
			res.Unmatched++
			continue
		}
		addRes, err := s.AddFriend(ctx, account, acct.ID)
		if err != nil {
			switch {
			case errors.Is(err, ErrBlocked):
				res.Blocked = append(res.Blocked, acct.ID)
				continue
			case errors.Is(err, ErrLimit), errors.Is(err, ErrRateLimited):
				res.LimitReached = true
				return res, nil
			default:
				return ImportResult{}, err
			}
		}
		switch addRes {
		case AddInvited, AddAccepted:
			res.Added = append(res.Added, acct.ID)
		case AddUnchanged:
			res.AlreadyConnected = append(res.AlreadyConnected, acct.ID)
		}
	}
	return res, nil
}

func validProvider(p string) bool {
	if p == "" || len(p) > 64 {
		return false
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '_', c == '-', c == '.':
		default:
			return false
		}
	}
	return true
}

const maxInviteLimiterBuckets = 10_000

type inviteSlot struct {
	id uint64
	at time.Time
}

type inviteLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	nextID  uint64
	buckets map[string][]inviteSlot
}

func newInviteLimiter(limit int, window time.Duration) *inviteLimiter {
	return &inviteLimiter{
		limit:   limit,
		window:  window,
		buckets: make(map[string][]inviteSlot),
	}
}

func (l *inviteLimiter) reserve(account string, now time.Time) (uint64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	cutoff := now.Add(-l.window)
	slots := pruneSlots(l.buckets[account], cutoff)
	if len(slots) >= l.limit {
		if len(slots) == 0 {
			delete(l.buckets, account)
		} else {
			l.buckets[account] = slots
		}
		return 0, false
	}
	if _, exists := l.buckets[account]; !exists && len(l.buckets) >= maxInviteLimiterBuckets {
		// Evict expired buckets before adding a new one to keep memory bounded.
		for k, v := range l.buckets {
			if p := pruneSlots(v, cutoff); len(p) == 0 {
				delete(l.buckets, k)
			} else {
				l.buckets[k] = p
			}
		}
		if len(l.buckets) >= maxInviteLimiterBuckets {
			for k := range l.buckets {
				delete(l.buckets, k)
				break
			}
		}
	}
	l.nextID++
	id := l.nextID
	l.buckets[account] = append(slots, inviteSlot{id: id, at: now})
	return id, true
}

func (l *inviteLimiter) refund(account string, id uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()

	slots := l.buckets[account]
	for i := len(slots) - 1; i >= 0; i-- {
		if slots[i].id == id {
			slots = append(slots[:i], slots[i+1:]...)
			break
		}
	}
	if len(slots) == 0 {
		delete(l.buckets, account)
	} else {
		l.buckets[account] = slots
	}
}

func pruneSlots(slots []inviteSlot, cutoff time.Time) []inviteSlot {
	n := 0
	for _, s := range slots {
		if s.at.After(cutoff) {
			slots[n] = s
			n++
		}
	}
	return slots[:n]
}

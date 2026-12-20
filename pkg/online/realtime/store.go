package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
)

// Sentinel errors returned by realtime stores, services, and buses.
var (
	// ErrNotFound reports a persistent notification that does not exist or belongs to another account.
	ErrNotFound = errors.New("realtime: notification not found")
	// ErrInvalidNotification reports a notification that fails validation.
	ErrInvalidNotification = errors.New("realtime: invalid notification")
	// ErrInvalidAccount reports an empty, oversized, or malformed account ID.
	ErrInvalidAccount = errors.New("realtime: invalid account")
	// ErrInvalidDevice reports an oversized or malformed device ID.
	ErrInvalidDevice = errors.New("realtime: invalid device")
	// ErrInvalidStatus reports a status string over MaxStatusBytes or containing invalid UTF-8 or control bytes.
	ErrInvalidStatus = errors.New("realtime: invalid status")
	// ErrInvalidCursor reports a malformed pagination cursor.
	ErrInvalidCursor = errors.New("realtime: invalid cursor")
	// ErrFollowLimit reports a Follow request that would exceed MaxFollow.
	ErrFollowLimit = errors.New("realtime: follow limit exceeded")
	// ErrDuplicateSession reports a rejected duplicate socket for an already-connected (account, device).
	ErrDuplicateSession = errors.New("realtime: duplicate session")
	// ErrPayloadTooLarge reports an event or message that exceeds the transport or bus size limit.
	ErrPayloadTooLarge = errors.New("realtime: payload too large")
	// ErrClosed reports an operation attempted after Close.
	ErrClosed = errors.New("realtime: closed")
)

// Notification is one message to an account. Persistent notifications are
// stored in a Store for HTTP cursor pagination (GET /v1/notifications) and
// deletion by the recipient; non-persistent notifications are delivered only
// while the recipient is connected and dropped when offline.
//
// Codes below 0 are reserved for built-in events (such as CodeFriendRequest,
// CodeGroupJoinRequest, and CodeTournamentRoundEnd); game-defined events use
// codes >= 0.
type Notification struct {
	ID         uint64          `json:"id"`
	To         string          `json:"to"`
	Code       int             `json:"code"`
	Subject    string          `json:"subject,omitempty"`
	Sender     string          `json:"sender,omitempty"`
	Content    json.RawMessage `json:"content,omitempty"`
	Persistent bool            `json:"persistent,omitempty"`
	Created    time.Time       `json:"created"`
}

// Page is one cursor-paginated page of persistent notifications, ordered newest first.
type Page struct {
	Notifications []Notification `json:"notifications"`
	NextCursor    string         `json:"nextCursor,omitempty"`
}

// Store persists notifications marked Persistent per recipient account.
// Implementations must be safe for concurrent use.
type Store interface {
	// Save persists n, assigning a monotonically increasing positive ID and a
	// UTC Created timestamp when zero, and returns the stored copy.
	Save(ctx context.Context, n Notification) (Notification, error)
	// Get returns account's stored notification id, or ErrNotFound.
	Get(ctx context.Context, account string, id uint64) (Notification, error)
	// List returns account's persistent notifications newest first. When cursor
	// is non-empty it continues strictly after the previous page; limit <= 0
	// uses DefaultListLimit and values above MaxListLimit are clamped.
	List(ctx context.Context, account string, cursor string, limit int) (Page, error)
	// Delete removes account's persistent notification id, or returns ErrNotFound.
	Delete(ctx context.Context, account string, id uint64) error
}

// ValidateAccount checks that account passes the token subject rule every
// online service shares, authtoken.ValidSubject: 1 to MaxAccountBytes bytes of
// UTF-8 without control characters.
func ValidateAccount(account string) error {
	if authtoken.ValidSubject(account) != nil {
		return fmt.Errorf("%w: %q", ErrInvalidAccount, account)
	}
	return nil
}

// ValidateDevice checks that device is valid UTF-8 of at most MaxDeviceBytes
// bytes without ASCII control characters. Empty device is valid.
func ValidateDevice(device string) error {
	if len(device) > MaxDeviceBytes || !utf8.ValidString(device) {
		return fmt.Errorf("%w: %q", ErrInvalidDevice, device)
	}
	for _, r := range device {
		if r < 0x20 || (r >= 0x7f && r < 0xa0) {
			return fmt.Errorf("%w: %q", ErrInvalidDevice, device)
		}
	}
	return nil
}

// ValidateStatus checks that status is valid UTF-8 of at most MaxStatusBytes
// (128) bytes without ASCII control characters. Empty status clears the text.
func ValidateStatus(status string) error {
	if len(status) > MaxStatusBytes || !utf8.ValidString(status) {
		return ErrInvalidStatus
	}
	for _, r := range status {
		if r < 0x20 || (r >= 0x7f && r < 0xa0) {
			return ErrInvalidStatus
		}
	}
	return nil
}

// ValidateNotification checks every field of n before storage or delivery.
func ValidateNotification(n Notification) error {
	if err := ValidateAccount(n.To); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidNotification, err)
	}
	if len(n.Subject) > MaxSubjectBytes || !utf8.ValidString(n.Subject) {
		return fmt.Errorf("%w: invalid subject", ErrInvalidNotification)
	}
	if n.Sender != "" {
		if err := ValidateAccount(n.Sender); err != nil {
			return fmt.Errorf("%w: invalid sender", ErrInvalidNotification)
		}
	}
	if len(n.Content) > MaxContentBytes {
		return fmt.Errorf("%w: content exceeds %d bytes", ErrInvalidNotification, MaxContentBytes)
	}
	if len(n.Content) > 0 && !json.Valid(n.Content) {
		return fmt.Errorf("%w: content is not valid JSON", ErrInvalidNotification)
	}
	return nil
}

// ParseCursor parses a pagination cursor into the exclusive upper-bound ID.
// An empty cursor returns (0, nil).
func ParseCursor(cursor string) (uint64, error) {
	if cursor == "" {
		return 0, nil
	}
	id, err := strconv.ParseUint(cursor, 10, 64)
	if err != nil || id == 0 {
		return 0, fmt.Errorf("%w: %q", ErrInvalidCursor, cursor)
	}
	return id, nil
}

// NormalizeLimit clamps limit to [1, MaxListLimit], using DefaultListLimit when
// limit <= 0.
func NormalizeLimit(limit int) int {
	if limit <= 0 {
		return DefaultListLimit
	}
	if limit > MaxListLimit {
		return MaxListLimit
	}
	return limit
}

// CloneNotification returns a deep copy of n so callers cannot mutate stored
// or queued Content slices.
func CloneNotification(n Notification) Notification {
	if len(n.Content) > 0 {
		n.Content = append(json.RawMessage(nil), n.Content...)
	} else {
		n.Content = nil
	}
	return n
}

// MemoryStore is an in-memory Store for persistent notifications. It is safe
// for concurrent use.
type MemoryStore struct {
	mu   sync.Mutex
	next uint64
	rows map[string][]Notification
	now  func() time.Time
}

var _ Store = (*MemoryStore)(nil)

// NewMemoryStore returns an empty in-memory Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		rows: make(map[string][]Notification),
		now:  time.Now,
	}
}

// Save persists n in memory, assigning the next monotonic ID and UTC creation
// time (truncated to milliseconds to match SQL stores) when Created is zero.
func (m *MemoryStore) Save(ctx context.Context, n Notification) (Notification, error) {
	if err := ctx.Err(); err != nil {
		return Notification{}, err
	}
	if err := ValidateNotification(n); err != nil {
		return Notification{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.next++
	stored := CloneNotification(n)
	stored.ID = m.next
	stored.Persistent = true
	if stored.Created.IsZero() {
		now := m.now
		if now == nil {
			now = time.Now
		}
		stored.Created = now().UTC().Truncate(time.Millisecond)
	} else {
		stored.Created = stored.Created.UTC().Truncate(time.Millisecond)
	}
	m.rows[stored.To] = append(m.rows[stored.To], stored)
	return CloneNotification(stored), nil
}

// Get returns account's stored notification id, or ErrNotFound.
func (m *MemoryStore) Get(ctx context.Context, account string, id uint64) (Notification, error) {
	if err := ctx.Err(); err != nil {
		return Notification{}, err
	}
	if err := ValidateAccount(account); err != nil {
		return Notification{}, err
	}
	if id == 0 {
		return Notification{}, ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, n := range m.rows[account] {
		if n.ID == id {
			return CloneNotification(n), nil
		}
	}
	return Notification{}, ErrNotFound
}

// List returns account's persistent notifications newest first with cursor
// pagination.
func (m *MemoryStore) List(ctx context.Context, account string, cursor string, limit int) (Page, error) {
	if err := ctx.Err(); err != nil {
		return Page{}, err
	}
	if err := ValidateAccount(account); err != nil {
		return Page{}, err
	}
	before, err := ParseCursor(cursor)
	if err != nil {
		return Page{}, err
	}
	limit = NormalizeLimit(limit)

	m.mu.Lock()
	rows := append([]Notification(nil), m.rows[account]...)
	m.mu.Unlock()

	sort.Slice(rows, func(i, j int) bool { return rows[i].ID > rows[j].ID })
	out := make([]Notification, 0, min(limit, len(rows)))
	var hasMore bool
	for _, n := range rows {
		if before > 0 && n.ID >= before {
			continue
		}
		if len(out) >= limit {
			hasMore = true
			break
		}
		out = append(out, CloneNotification(n))
	}
	page := Page{Notifications: out}
	if hasMore && len(out) > 0 {
		page.NextCursor = strconv.FormatUint(out[len(out)-1].ID, 10)
	}
	return page, nil
}

// Delete removes account's persistent notification id, or returns ErrNotFound.
func (m *MemoryStore) Delete(ctx context.Context, account string, id uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ValidateAccount(account); err != nil {
		return err
	}
	if id == 0 {
		return ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := m.rows[account]
	for i, n := range rows {
		if n.ID == id {
			m.rows[account] = append(rows[:i], rows[i+1:]...)
			if len(m.rows[account]) == 0 {
				delete(m.rows, account)
			}
			return nil
		}
	}
	return ErrNotFound
}

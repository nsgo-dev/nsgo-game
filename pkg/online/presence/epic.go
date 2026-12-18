package presence

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/online/eos"
)

// Epic Online Services presence field limits from EOS SDK's eos_presence_types.h.
const (
	// EOSMaxRichTextLength is the maximum UTF-8 byte length of EOS rich presence text.
	EOSMaxRichTextLength = 255
	// EOSMaxJoinInfoLength is the maximum UTF-8 byte length of the EOS presence join info string.
	EOSMaxJoinInfoLength = 255
	// EOSMaxDataEntries is the maximum number of custom key-value data records EOS presence accepts.
	EOSMaxDataEntries = 32
	// EOSMaxDataKeyLength is the maximum UTF-8 byte length of an EOS presence data key.
	EOSMaxDataKeyLength = 64
	// EOSMaxDataValueLength is the maximum UTF-8 byte length of an EOS presence data value.
	EOSMaxDataValueLength = 255
)

var (
	// ErrEOSKeyInvalid reports an EOS presence data key that is empty, contains
	// a NUL byte, or exceeds EOSMaxDataKeyLength bytes.
	ErrEOSKeyInvalid = errors.New("presence: invalid eos presence data key")

	// ErrEOSTooManyKeys reports an Activity that maps to more than
	// EOSMaxDataEntries EOS presence data keys.
	ErrEOSTooManyKeys = errors.New("presence: too many eos presence data keys")
)

// EpicConfig configures an [Epic] rich presence provider backed by Epic Online Services.
type EpicConfig struct {
	// Platform is the EOS platform created by [eos.Open] or [eos.New]. When nil,
	// Epic looks up [eos.Current] lazily on each Set or Clear call and returns
	// [ErrUnavailable] when no EOS platform is open.
	Platform *eos.Platform

	// OnError, if non-nil, is called on the engine goroutine when an
	// asynchronous EOS SetRichPresence or ClearPresence callback returns an
	// error.
	OnError func(error)
}

// Epic publishes rich presence updates (rich text, join info and custom data)
// through an [eos.Platform].
//
// Epic maps an [Activity] into an [eos.PresenceUpdate]:
//   - RichText: Details + " - " + Status when both are set, otherwise Activity.Summary()
//   - JoinInfo: Activity.Custom["join_info"] when present, otherwise Activity.JoinSecret
//   - Data: "level", "mode", "party_id", "party_size", "party_max", plus any Activity.Custom entries (other than "join_info"); setting a key to "" omits it.
//
// Set and Clear dispatch asynchronously to the EOS platform without blocking
// the engine goroutine (where eos.Platform.Tick runs). When the EOS platform is
// absent, closed, or not yet signed in, Set and Clear return [ErrUnavailable]
// so [Manager] degrades gracefully alongside other providers. Close detaches
// Epic without closing the shared [eos.Platform].
//
// All methods on Epic are safe for concurrent use.
type Epic struct {
	mu     sync.Mutex
	cfg    EpicConfig
	closed bool
}

// NewEpic constructs an Epic Online Services rich presence provider.
func NewEpic(cfg EpicConfig) *Epic {
	return &Epic{cfg: cfg}
}

// Name returns "epic".
func (e *Epic) Name() string { return "epic" }

func (e *Epic) platformLocked() *eos.Platform {
	if e.cfg.Platform != nil {
		return e.cfg.Platform
	}
	return eos.Current()
}

func (e *Epic) isClosed() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.closed
}

// Set publishes activity to Epic Online Services rich presence.
func (e *Epic) Set(ctx context.Context, activity Activity) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	update, err := buildEOSPresence(activity)
	if err != nil {
		return err
	}

	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return ErrClosed
	}
	p := e.platformLocked()
	onError := e.cfg.OnError
	e.mu.Unlock()

	if p == nil || p.Closed() {
		return ErrUnavailable
	}
	if !p.SignedIn() {
		return fmt.Errorf("%w: %w", ErrUnavailable, eos.ErrUnauthenticated)
	}
	p.SetRichPresence(update, func(cbErr error) {
		if cbErr != nil && onError != nil && !e.isClosed() {
			onError(cbErr)
		}
	})
	return nil
}

// Clear clears active EOS rich presence and join info for the local player.
func (e *Epic) Clear(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return ErrClosed
	}
	p := e.platformLocked()
	onError := e.cfg.OnError
	e.mu.Unlock()

	if p == nil || p.Closed() {
		return ErrUnavailable
	}
	if !p.SignedIn() {
		return fmt.Errorf("%w: %w", ErrUnavailable, eos.ErrUnauthenticated)
	}
	p.ClearPresence(func(cbErr error) {
		if cbErr != nil && onError != nil && !e.isClosed() {
			onError(cbErr)
		}
	})
	return nil
}

// Close marks the provider closed without closing the underlying shared eos.Platform.
func (e *Epic) Close() error {
	e.mu.Lock()
	e.closed = true
	e.mu.Unlock()
	return nil
}

func buildEOSPresence(a Activity) (eos.PresenceUpdate, error) {
	richText := a.Summary()
	if a.Details != "" && a.Status != "" {
		richText = a.Details + " - " + a.Status
	}
	richText = truncateUTF8(stripNUL(richText), EOSMaxRichTextLength)

	joinInfo := a.JoinSecret
	if customJoin, ok := a.Custom["join_info"]; ok {
		joinInfo = customJoin
	}
	joinInfo = truncateUTF8(stripNUL(joinInfo), EOSMaxJoinInfoLength)

	data := make(map[string]string)
	set := func(k, v string) {
		v = stripNUL(v)
		if v == "" {
			return
		}
		data[k] = truncateUTF8(v, EOSMaxDataValueLength)
	}
	if a.Level != "" {
		set("level", a.Level)
	}
	if a.Mode != "" {
		set("mode", a.Mode)
	}
	if a.PartyID != "" {
		set("party_id", a.PartyID)
	}
	if a.PartySize > 0 {
		set("party_size", strconv.Itoa(a.PartySize))
	}
	if a.PartyMax > 0 {
		set("party_max", strconv.Itoa(a.PartyMax))
	}

	if len(a.Custom) > 0 {
		customKeys := make([]string, 0, len(a.Custom))
		for k := range a.Custom {
			if k == "join_info" {
				continue
			}
			customKeys = append(customKeys, k)
		}
		slices.Sort(customKeys)
		for _, k := range customKeys {
			if err := validateEOSKey(k); err != nil {
				return eos.PresenceUpdate{}, err
			}
			v := stripNUL(a.Custom[k])
			if v == "" {
				delete(data, k)
				continue
			}
			data[k] = truncateUTF8(v, EOSMaxDataValueLength)
		}
	}

	if len(data) > EOSMaxDataEntries {
		return eos.PresenceUpdate{}, fmt.Errorf("%w: %d exceeds limit %d", ErrEOSTooManyKeys, len(data), EOSMaxDataEntries)
	}
	if len(data) == 0 {
		data = nil
	}
	return eos.PresenceUpdate{
		RichText: richText,
		JoinInfo: joinInfo,
		Data:     data,
	}, nil
}

func validateEOSKey(k string) error {
	if k == "" || strings.ContainsRune(k, 0) {
		return fmt.Errorf("%w: %q", ErrEOSKeyInvalid, k)
	}
	if len(k) > EOSMaxDataKeyLength {
		return fmt.Errorf("%w: %q length %d exceeds %d bytes", ErrEOSKeyInvalid, k, len(k), EOSMaxDataKeyLength)
	}
	return nil
}

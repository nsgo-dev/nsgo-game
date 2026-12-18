package liveops

import (
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/analytics"
	"github.com/nsgo-dev/nsgo/core"
)

// DefaultConsentKey is the core.Storage key used by NewAnalytics when key is empty.
const DefaultConsentKey = "liveops.analytics.consent"

// ErrInvalidConsent is returned by Analytics.SetConsent when given an unknown ConsentState value.
var ErrInvalidConsent = errors.New("liveops: invalid consent state")

// ConsentState represents the player's analytics consent choice.
type ConsentState int

const (
	// ConsentUnknown is the default before the player chooses. No events are sent or buffered.
	ConsentUnknown ConsentState = iota
	// ConsentDenied records that the player declined or revoked analytics. No events are sent or buffered.
	ConsentDenied
	// ConsentGranted records explicit opt-in consent. Only in this state may events be dispatched to the provider.
	ConsentGranted
)

// String returns "unknown", "denied" or "granted".
func (s ConsentState) String() string {
	switch s {
	case ConsentDenied:
		return "denied"
	case ConsentGranted:
		return "granted"
	default:
		return "unknown"
	}
}

func parseConsent(raw string) ConsentState {
	switch raw {
	case "granted":
		return ConsentGranted
	case "denied":
		return ConsentDenied
	default:
		// Any unrecognized or missing value fails closed so tracking never starts without explicit opt-in.
		return ConsentUnknown
	}
}

func validConsent(s ConsentState) bool {
	return s == ConsentUnknown || s == ConsentDenied || s == ConsentGranted
}

// Event is one analytics event delivered to an AnalyticsProvider after explicit consent.
// It is an alias for analytics.Event so game clients and headless servers share one wire schema.
type Event = analytics.Event

// AnalyticsProvider receives analytics events after explicit opt-in consent.
// Provider implementations live outside the core game module so no third-party analytics SDK is linked unless chosen by the app.
type AnalyticsProvider interface {
	Send(Event) error
	Flush() error
}

// ConsentRevoker is optionally implemented by providers that buffer events. Purge is called when consent is revoked so already queued events cannot be sent later.
type ConsentRevoker interface {
	Purge() error
}

type analyticsConsentListener struct {
	id uint64
	fn func(ConsentState)
}

// Analytics gates event tracking on explicit player consent and optionally persists the consent choice in core.Storage
// or delegates consent checks to a shared Consent manager for a chosen Purpose.
//
// Events tracked while consent is not allowed are dropped immediately — they are never sent and never buffered for later replay.
type Analytics struct {
	mu              sync.RWMutex
	store           core.Storage
	hasStore        bool
	key             string
	consent         ConsentState
	manager         *Consent
	nilManager      bool
	purpose         Purpose
	wasAllowed      bool // last manager.Allowed(purpose) observed; read from the manager and written under mu so a stale read cannot re-arm it after a revocation purged
	setConsentDepth int
	unsub           func()
	nextSubID       uint64
	listeners       []analyticsConsentListener
	provider        AnalyticsProvider
	now             func() time.Time
}

// NewAnalytics returns an Analytics gate backed by store under key (DefaultConsentKey when empty) and dispatching consented events to provider.
// It maps to AnalyticsPurpose and loads any previously persisted consent choice from store immediately, failing closed to ConsentUnknown when absent or unrecognized.
func NewAnalytics(store core.Storage, key string, provider AnalyticsProvider) *Analytics {
	if key == "" {
		key = DefaultConsentKey
	}
	initial := ConsentUnknown
	if raw, ok := store.GetItem(key); ok {
		initial = parseConsent(raw)
	}
	return &Analytics{
		store:    store,
		hasStore: true,
		key:      key,
		purpose:  AnalyticsPurpose,
		consent:  initial,
		provider: provider,
	}
}

// NewAnalyticsWithConsent returns an Analytics gate backed by a shared Consent manager for purpose
// (AnalyticsPurpose when empty). Track and Flush proceed only while consent.Allowed(purpose) is true.
// Revoking consent through SetConsent or directly on consent purges any provider implementing ConsentRevoker.
// A nil consent manager fails closed.
func NewAnalyticsWithConsent(consent *Consent, purpose Purpose, provider AnalyticsProvider) *Analytics {
	if purpose == "" {
		purpose = AnalyticsPurpose
	}
	if consent == nil {
		return &Analytics{
			nilManager: true,
			purpose:    purpose,
			provider:   provider,
		}
	}
	a := &Analytics{
		manager:    consent,
		purpose:    purpose,
		wasAllowed: consent.Allowed(purpose),
		provider:   provider,
	}
	a.unsub = consent.OnChange(func(p Purpose, choice ConsentChoice) {
		if p != a.purpose {
			return
		}
		a.mu.Lock()
		if a.setConsentDepth > 0 {
			a.mu.Unlock()
			return
		}
		nowAllowed := consent.Allowed(a.purpose)
		prev := a.wasAllowed
		a.wasAllowed = nowAllowed
		prov := a.provider
		a.mu.Unlock()
		if prev && !nowAllowed {
			if revoker, ok := prov.(ConsentRevoker); ok && revoker != nil {
				_ = revoker.Purge()
			}
		}
		a.notifyConsent(consentChoiceToState(choice))
	})
	return a
}

// NewMemoryAnalytics returns an Analytics gate that keeps its consent state in memory only, starting in ConsentUnknown.
func NewMemoryAnalytics(provider AnalyticsProvider) *Analytics {
	return &Analytics{
		purpose:  AnalyticsPurpose,
		consent:  ConsentUnknown,
		provider: provider,
	}
}

// Close releases any listener registered on a shared Consent manager.
func (a *Analytics) Close() {
	if a == nil {
		return
	}
	a.mu.Lock()
	unsub := a.unsub
	a.unsub = nil
	a.mu.Unlock()
	if unsub != nil {
		unsub()
	}
}

// Purpose returns the consent purpose gated by this Analytics instance (AnalyticsPurpose by default).
func (a *Analytics) Purpose() Purpose {
	if a == nil || a.purpose == "" {
		return AnalyticsPurpose
	}
	return a.purpose
}

// SetClock sets the clock function used for Event.Time; time.Now is used when nil.
func (a *Analytics) SetClock(now func() time.Time) {
	a.mu.Lock()
	a.now = now
	a.mu.Unlock()
}

// SetProvider replaces the AnalyticsProvider that receives consented events.
func (a *Analytics) SetProvider(provider AnalyticsProvider) {
	a.mu.Lock()
	a.provider = provider
	a.mu.Unlock()
}

// Consent returns the current ConsentState.
// When backed by core.Storage or a storage-backed Consent manager, reading Consent inside a reactive computation subscribes it to storage changes.
func (a *Analytics) Consent() ConsentState { return a.consentState() }

func consentChoiceToState(c ConsentChoice) ConsentState {
	switch c {
	case GrantedChoice:
		return ConsentGranted
	case DeniedChoice:
		return ConsentDenied
	default:
		return ConsentUnknown
	}
}

func consentStateToChoice(s ConsentState) ConsentChoice {
	switch s {
	case ConsentGranted:
		return GrantedChoice
	case ConsentDenied:
		return DeniedChoice
	default:
		return UnknownChoice
	}
}

// consentState resolves consent from storage or a shared Consent manager when one backs the instance,
// so Track and Flush see a revocation or grant made through another instance or by clearing storage,
// not a stale in-memory cache.
func (a *Analytics) consentState() ConsentState {
	a.mu.RLock()
	nilManager := a.nilManager
	manager := a.manager
	purpose := a.purpose
	hasStore := a.hasStore
	store := a.store
	key := a.key
	cached := a.consent
	a.mu.RUnlock()
	if nilManager {
		return ConsentUnknown
	}
	if manager != nil {
		return consentChoiceToState(manager.Choice(purpose))
	}
	if !hasStore {
		return cached
	}
	if raw, ok := store.GetItem(key); ok {
		return parseConsent(raw)
	}
	return ConsentUnknown
}

func (a *Analytics) allowed() bool {
	a.mu.RLock()
	nilManager := a.nilManager
	manager := a.manager
	purpose := a.purpose
	a.mu.RUnlock()
	if nilManager {
		return false
	}
	if manager != nil {
		a.mu.Lock()
		ok := manager.Allowed(purpose)
		if ok {
			a.wasAllowed = true
		}
		a.mu.Unlock()
		return ok
	}
	return a.consentState() == ConsentGranted
}

// SetConsent updates the consent choice and persists it when backed by core.Storage or a Consent manager.
// Revoking consent (ConsentDenied or ConsentUnknown) immediately stops all subsequent Track calls.
func (a *Analytics) SetConsent(state ConsentState) error {
	if !validConsent(state) {
		return ErrInvalidConsent
	}
	a.mu.RLock()
	nilManager := a.nilManager
	manager := a.manager
	purpose := a.purpose
	a.mu.RUnlock()
	if nilManager {
		return ErrInvalidConsentRecord
	}
	if manager != nil {
		a.mu.Lock()
		if manager.Allowed(purpose) {
			a.wasAllowed = true
		}
		a.setConsentDepth++
		a.mu.Unlock()

		setErr := manager.Set(purpose, consentStateToChoice(state), ConsentSourceSettings)

		a.mu.Lock()
		nowAllowed := manager.Allowed(purpose)
		a.setConsentDepth--
		shouldPurge := a.wasAllowed && !nowAllowed
		a.wasAllowed = nowAllowed
		provider := a.provider
		a.mu.Unlock()

		var purgeErr error
		if shouldPurge {
			if revoker, ok := provider.(ConsentRevoker); ok && revoker != nil {
				purgeErr = revoker.Purge()
			}
		}
		if setErr == nil || state != ConsentGranted {
			a.notifyConsent(state)
		}
		return errors.Join(setErr, purgeErr)
	}
	a.mu.Lock()
	previous := a.consentStateLocked()
	if a.hasStore {
		if state == ConsentUnknown {
			a.store.RemoveItem(a.key)
		} else if err := a.store.SetItem(a.key, state.String()); err != nil {
			// If persisting a revocation fails (for example storage is full), clear any stored grant so tracking stops immediately.
			if state == ConsentDenied {
				a.store.RemoveItem(a.key)
				a.consent = ConsentDenied
			}
			provider := a.provider
			a.mu.Unlock()
			// The grant is gone from storage even though the denial was not saved, so events queued under it must not be sent later either.
			var purgeErr error
			if state == ConsentDenied && previous == ConsentGranted {
				if revoker, ok := provider.(ConsentRevoker); ok && revoker != nil {
					purgeErr = revoker.Purge()
				}
			}
			if state == ConsentDenied {
				a.notifyConsent(ConsentDenied)
			}
			return errors.Join(err, purgeErr)
		}
	}
	a.consent = state
	provider := a.provider
	a.mu.Unlock()
	var purgeErr error
	if state != ConsentGranted && previous == ConsentGranted {
		if revoker, ok := provider.(ConsentRevoker); ok && revoker != nil {
			purgeErr = revoker.Purge()
		}
	}
	a.notifyConsent(state)
	return purgeErr
}

func (a *Analytics) onConsentChange(fn func(ConsentState)) func() {
	if a == nil || fn == nil {
		return func() {}
	}
	a.mu.Lock()
	a.nextSubID++
	id := a.nextSubID
	a.listeners = append(a.listeners, analyticsConsentListener{id: id, fn: fn})
	a.mu.Unlock()
	return func() {
		a.mu.Lock()
		for i, l := range a.listeners {
			if l.id == id {
				a.listeners = append(a.listeners[:i], a.listeners[i+1:]...)
				break
			}
		}
		a.mu.Unlock()
	}
}

func (a *Analytics) notifyConsent(state ConsentState) {
	a.mu.RLock()
	if len(a.listeners) == 0 {
		a.mu.RUnlock()
		return
	}
	listeners := slices.Clone(a.listeners)
	a.mu.RUnlock()
	for _, l := range listeners {
		l.fn(state)
	}
}

func (a *Analytics) consentStateLocked() ConsentState {
	if a.hasStore {
		if raw, ok := a.store.GetItem(a.key); ok {
			return parseConsent(raw)
		}
		return ConsentUnknown
	}
	return a.consent
}

// Track dispatches an event to the configured provider only when consent allows collection.
// When consent is not allowed, or when no provider is configured, Track drops the event immediately without buffering and returns false.
// When consent is allowed, props is defensively copied before dispatch and Track returns whether provider.Send succeeded.
func (a *Analytics) Track(name string, props map[string]any) bool {
	if !a.allowed() {
		return false
	}
	a.mu.RLock()
	provider := a.provider
	nowFn := a.now
	a.mu.RUnlock()

	if provider == nil {
		return false
	}

	var ts time.Time
	if nowFn != nil {
		ts = nowFn()
	} else {
		ts = time.Now()
	}

	ev := Event{
		Name:       name,
		Properties: cloneMap(props),
		Time:       ts,
	}
	return provider.Send(ev) == nil
}

// Flush flushes the configured provider when consent allows collection.
// When consent is not allowed or no provider is set, Flush is a no-op returning nil.
func (a *Analytics) Flush() error {
	if !a.allowed() {
		return nil
	}
	a.mu.RLock()
	provider := a.provider
	a.mu.RUnlock()

	if provider == nil {
		return nil
	}
	return provider.Flush()
}

func cloneMap(src map[string]any) map[string]any {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = cloneValue(v)
	}
	return dst
}

func cloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneMap(x)
	case []any:
		if len(x) == 0 {
			return nil
		}
		out := make([]any, len(x))
		for i, elem := range x {
			out[i] = cloneValue(elem)
		}
		return out
	default:
		return v
	}
}

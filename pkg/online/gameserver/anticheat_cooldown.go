package gameserver

import (
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// CooldownRule configures the cadence and jitter tolerance for one weapon or
// ability action enforced by CooldownValidator.
type CooldownRule struct {
	// Interval is the minimum sustained duration between consecutive uses of
	// the action. Non-positive disables cooldown enforcement.
	Interval time.Duration
	// JitterTolerance absorbs network arrival jitter using GCRA virtual
	// scheduling so a single early packet passes without permitting sustained
	// fire-rate increases.
	JitterTolerance time.Duration
	// MaxCharges allows a burst of up to MaxCharges uses before Interval gates
	// further activations; 0 or 1 means a single charge.
	MaxCharges int
}

// CooldownResult is the outcome of checking one action activation against
// CooldownValidator.
type CooldownResult struct {
	// Allowed reports whether the activation is permitted.
	Allowed bool
	// RetryAfter is how long the peer must wait before the next activation is
	// permitted (zero when Allowed is true).
	RetryAfter time.Duration
	// EarlyBy is how far ahead of the earliest permitted schedule time the
	// activation arrived (zero when Allowed is true).
	EarlyBy time.Duration
}

type cooldownKey struct {
	peer   netplay.PeerID
	action string
}

// CooldownValidator enforces per-peer weapon fire-rate and ability cooldowns
// using GCRA virtual scheduling so legitimate network jitter does not cause
// false positives while sustained fire-rate hacks are caught. Safe for
// concurrent use.
type CooldownValidator struct {
	nowFn func() time.Time

	mu      sync.Mutex
	rules   map[string]CooldownRule
	entries map[cooldownKey]time.Time // virtual TAT (next scheduled time)
}

// NewCooldownValidator returns a CooldownValidator using now as its clock
// (time.Now when nil).
func NewCooldownValidator(now func() time.Time) *CooldownValidator {
	return &CooldownValidator{
		nowFn:   now,
		rules:   make(map[string]CooldownRule),
		entries: make(map[cooldownKey]time.Time),
	}
}

func (v *CooldownValidator) now() time.Time {
	if v != nil && v.nowFn != nil {
		return v.nowFn()
	}
	return time.Now()
}

// Register binds a named action (such as "primary_fire" or "dash") to rule.
func (v *CooldownValidator) Register(action string, rule CooldownRule) {
	if v == nil {
		return
	}
	v.mu.Lock()
	v.rules[action] = rule
	v.mu.Unlock()
}

// Allow checks whether peer may activate the registered action at the
// validator's current clock time. Unregistered actions are allowed.
func (v *CooldownValidator) Allow(peer netplay.PeerID, action string) CooldownResult {
	return v.AllowAt(peer, action, v.now())
}

// AllowAt checks whether peer may activate the registered action at timestamp
// now. Unregistered actions are allowed.
func (v *CooldownValidator) AllowAt(peer netplay.PeerID, action string, now time.Time) CooldownResult {
	if v == nil {
		return CooldownResult{Allowed: true}
	}
	v.mu.Lock()
	rule, ok := v.rules[action]
	if !ok {
		v.mu.Unlock()
		return CooldownResult{Allowed: true}
	}
	res := v.checkLocked(peer, action, rule, now)
	v.mu.Unlock()
	return res
}

// AllowWithRule checks whether peer may activate action under an explicit
// CooldownRule at timestamp now without requiring prior registration.
func (v *CooldownValidator) AllowWithRule(peer netplay.PeerID, action string, rule CooldownRule, now time.Time) CooldownResult {
	if v == nil {
		return CooldownResult{Allowed: true}
	}
	v.mu.Lock()
	res := v.checkLocked(peer, action, rule, now)
	v.mu.Unlock()
	return res
}

func (v *CooldownValidator) checkLocked(peer netplay.PeerID, action string, rule CooldownRule, now time.Time) CooldownResult {
	if rule.Interval <= 0 {
		return CooldownResult{Allowed: true}
	}
	jitter := max(time.Duration(0), rule.JitterTolerance)
	charges := rule.MaxCharges
	if charges < 1 {
		charges = 1
	}
	burstOffset := time.Duration(charges-1)*rule.Interval + jitter

	key := cooldownKey{peer: peer, action: action}
	tat, exists := v.entries[key]
	if !exists {
		v.entries[key] = now.Add(rule.Interval)
		return CooldownResult{Allowed: true}
	}

	earliest := tat.Add(-burstOffset)
	if now.Before(earliest) {
		wait := earliest.Sub(now)
		return CooldownResult{
			Allowed:    false,
			RetryAfter: wait,
			EarlyBy:    wait,
		}
	}

	if now.After(tat) {
		v.entries[key] = now.Add(rule.Interval)
	} else {
		v.entries[key] = tat.Add(rule.Interval)
	}
	return CooldownResult{Allowed: true}
}

// ResetPeer forgets all cooldown schedules tracked for peer (for example on disconnect).
func (v *CooldownValidator) ResetPeer(peer netplay.PeerID) {
	if v == nil {
		return
	}
	v.mu.Lock()
	for k := range v.entries {
		if k.peer == peer {
			delete(v.entries, k)
		}
	}
	v.mu.Unlock()
}

// ResetAction forgets the cooldown schedule for one (peer, action) pair.
func (v *CooldownValidator) ResetAction(peer netplay.PeerID, action string) {
	if v == nil {
		return
	}
	v.mu.Lock()
	delete(v.entries, cooldownKey{peer: peer, action: action})
	v.mu.Unlock()
}

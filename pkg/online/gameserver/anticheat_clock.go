package gameserver

import (
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

const (
	defaultClockSkewTickRate   = 60.0
	defaultClockSkewMaxRatio   = 0.05
	defaultClockSkewAllowance  = 200 * time.Millisecond
	clockSkewRatioWindowMin    = 250 * time.Millisecond
	clockSkewRatioWindowTarget = 2 * time.Second
)

// ClockSkewConfig configures a ClockSkewMonitor that detects client speedhacks
// and tick-injection bursts while tolerating normal network arrival jitter.
type ClockSkewConfig struct {
	// TickRate is the expected client tick rate in Hz; defaults to 60 when
	// non-positive or non-finite.
	TickRate float64
	// MaxSkewRatio is the maximum sustained positive speedup above 1.0 before
	// excess client time accumulates toward JitterAllowance (for example 0.05
	// allows +5% drift); defaults to 0.05 when non-positive or non-finite.
	MaxSkewRatio float64
	// JitterAllowance is the burst/jitter lead buffer before flagging a peer;
	// defaults to 200ms when non-positive. Set this above expected peak-to-peak
	// arrival jitter so packet clumping does not trigger false positives.
	JitterAllowance time.Duration
	// Now is the server clock used by Observe; nil uses time.Now.
	Now func() time.Time
}

// ClockSkewResult is the outcome of one ClockSkewMonitor.Observe call.
type ClockSkewResult struct {
	// Flagged is true when the peer's accumulated client time lead exceeded
	// JitterAllowance.
	Flagged bool
	// Lead is the accumulated excess client time ahead of server time at this
	// observation.
	Lead time.Duration
	// SkewRatio is the measured ratio of client tick time to server wall time
	// over the recent measurement window (1.0 is nominal).
	SkewRatio float64
	// Reason describes why the observation was flagged, or empty when clean.
	Reason string
}

type peerClockState struct {
	initialized     bool
	lastTick        uint32
	lastTime        time.Time
	lead            time.Duration
	windowStartTick uint32
	windowStartTime time.Time
	skewRatio       float64
}

// ClockSkewMonitor tracks each peer's client tick progression against server
// wall-clock time to detect speedhacks and tick injection without false
// positives under network jitter. Safe for concurrent use.
type ClockSkewMonitor struct {
	tickRate        float64
	maxSkewRatio    float64
	jitterAllowance time.Duration
	nowFn           func() time.Time

	mu    sync.Mutex
	peers map[netplay.PeerID]*peerClockState
}

// NewClockSkewMonitor returns a ClockSkewMonitor configured by cfg.
func NewClockSkewMonitor(cfg ClockSkewConfig) *ClockSkewMonitor {
	rate := cfg.TickRate
	if rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
		rate = defaultClockSkewTickRate
	}
	maxSkew := cfg.MaxSkewRatio
	if maxSkew <= 0 || math.IsNaN(maxSkew) || math.IsInf(maxSkew, 0) {
		maxSkew = defaultClockSkewMaxRatio
	}
	allowance := cfg.JitterAllowance
	if allowance <= 0 {
		allowance = defaultClockSkewAllowance
	}
	return &ClockSkewMonitor{
		tickRate:        rate,
		maxSkewRatio:    maxSkew,
		jitterAllowance: allowance,
		nowFn:           cfg.Now,
		peers:           make(map[netplay.PeerID]*peerClockState),
	}
}

func (m *ClockSkewMonitor) now() time.Time {
	if m != nil && m.nowFn != nil {
		return m.nowFn()
	}
	return time.Now()
}

// Observe records clientTick for peer at the monitor's current clock time.
func (m *ClockSkewMonitor) Observe(peer netplay.PeerID, clientTick uint32) ClockSkewResult {
	return m.ObserveAt(peer, clientTick, m.now())
}

// ObserveAt records clientTick for peer arriving at server timestamp now.
// Duplicate or out-of-order ticks (wraparound-safe signed delta <= 0) are
// ignored so network reordering under jitter does not trigger false positives.
func (m *ClockSkewMonitor) ObserveAt(peer netplay.PeerID, clientTick uint32, now time.Time) ClockSkewResult {
	if m == nil {
		return ClockSkewResult{SkewRatio: 1.0}
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	ps := m.peers[peer]
	if ps == nil {
		ps = &peerClockState{
			initialized:     true,
			lastTick:        clientTick,
			lastTime:        now,
			windowStartTick: clientTick,
			windowStartTime: now,
			skewRatio:       1.0,
		}
		m.peers[peer] = ps
		return ClockSkewResult{SkewRatio: 1.0}
	}

	dtTicks := int32(clientTick - ps.lastTick)
	if dtTicks <= 0 {
		return ClockSkewResult{
			Flagged:   false,
			Lead:      ps.lead,
			SkewRatio: ps.skewRatio,
		}
	}

	ps.lastTick = clientTick
	clientNs := float64(dtTicks) / m.tickRate * float64(time.Second)
	serverDelta := now.Sub(ps.lastTime)
	if serverDelta > 0 {
		ps.lastTime = now
	} else {
		serverDelta = 0
	}

	allowedNs := float64(serverDelta) * (1.0 + m.maxSkewRatio)
	leadNs := float64(ps.lead) + (clientNs - allowedNs)
	// Clamp negative lead to 0 so idle pauses cannot bank credit for a future
	// speedhack, and saturate large positive jumps before converting to
	// time.Duration so int64 overflow cannot wrap negative and evade detection.
	ps.lead = saturatingDuration(leadNs)

	winServer := now.Sub(ps.windowStartTime)
	if winServer >= clockSkewRatioWindowMin {
		winTicks := int32(clientTick - ps.windowStartTick)
		if winTicks > 0 {
			winClient := float64(winTicks) / m.tickRate
			ps.skewRatio = winClient / winServer.Seconds()
		}
		if winServer >= clockSkewRatioWindowTarget {
			ps.windowStartTick = clientTick
			ps.windowStartTime = now
		}
	}

	if ps.lead > m.jitterAllowance {
		reportedLead := ps.lead
		ratio := ps.skewRatio
		ps.lead = 0
		return ClockSkewResult{
			Flagged:   true,
			Lead:      reportedLead,
			SkewRatio: ratio,
			Reason:    fmt.Sprintf("clock skew lead %v exceeded allowance %v", reportedLead, m.jitterAllowance),
		}
	}

	return ClockSkewResult{
		Flagged:   false,
		Lead:      ps.lead,
		SkewRatio: ps.skewRatio,
	}
}

// Reset forgets peer's tracked clock state, for example on disconnect or match reset.
func (m *ClockSkewMonitor) Reset(peer netplay.PeerID) {
	if m == nil {
		return
	}
	m.mu.Lock()
	delete(m.peers, peer)
	m.mu.Unlock()
}

// maxDurationFloat stays strictly below 2^63 so float64-to-int64 conversion
// never overflows into negative time.Duration.
const maxDurationFloat = float64(math.MaxInt64 - 1024)

func saturatingDuration(ns float64) time.Duration {
	if math.IsNaN(ns) || ns <= 0 {
		return 0
	}
	if ns >= maxDurationFloat {
		return math.MaxInt64
	}
	return time.Duration(math.Round(ns))
}

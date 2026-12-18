package gameserver

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth"
)

// Metrics is the server state exposed to health and metrics endpoints.
type Metrics struct {
	Peers     int
	Rooms     int
	TickNanos int64
	BytesIn   uint64
	BytesOut  uint64
}

// Health serves a game server's deployment endpoints:
//
//	GET /healthz  200 while the process is alive
//	GET /readyz   200 when Ready reports true, else 503
//	GET /metrics  Prometheus text metrics from Metrics
//
// Ready and Metrics are optional; a nil Ready is always ready and a nil
// Metrics reports zeros. Alongside the Metrics series, /metrics exports a
// per-match tick histogram and overrun counters (ObserveMatchTick, OnOverrun
// and Runner.Health), whatever AddCollector appends (such as GuardCollector
// and InboxCollector), and any structured game metrics registered through
// WithExtraMetrics or AddExtraMetrics.
type Health struct {
	Ready   func() bool
	Metrics func() Metrics
	// Now is the clock used for readiness hysteresis; nil uses time.Now.
	Now func() time.Time

	draining  atomic.Bool
	tickNanos atomic.Int64

	mu           sync.Mutex
	matches      map[string]*matchMetrics
	collectors   []func(io.Writer)
	extraMetrics []func() []Metric
	hosts        []registeredHost
	nextHostIdx  int
	hostChecks   []hostReadyCheck
	busyGen      uint64
	busyFn       func() bool
	busyHold     time.Duration
	busyShedding bool
	busyClearAt  time.Time
}

type registeredHost struct {
	name string
	host *Host
}

type hostReadyCheck struct {
	host   *Host
	maxAge time.Duration
}

// HealthOption configures optional Health behavior when passed to NewHealthWith.
type HealthOption func(*Health)

// WithBusyReadiness ANDs !busy() into /readyz with hysteresis so a host
// shedding load stops receiving new traffic from load balancers without
// flapping. Once busy reports true, /readyz returns 503 immediately while
// /healthz stays 200; /readyz returns to 200 only after busy has reported
// false continuously for hold (DefaultReadyHold, 5s, when hold == 0; negative
// disables extra hold beyond busy itself). A nil busy disables busy shedding.
func WithBusyReadiness(busy func() bool, hold time.Duration) HealthOption {
	return func(h *Health) {
		h.SetBusyReadiness(busy, hold)
	}
}

// WithLoadReadiness wires a Runner.Load callback into both /readyz (with hold
// hysteresis, like WithBusyReadiness) and /metrics (via LoadCollector).
func WithLoadReadiness(load func() Load, hold time.Duration) HealthOption {
	return func(h *Health) {
		if load == nil {
			h.SetBusyReadiness(nil, hold)
			return
		}
		h.SetBusyReadiness(func() bool { return load().Busy }, hold)
		h.AddCollector(LoadCollector(load))
	}
}

// WithExtraMetrics registers a callback whose returned metrics are validated
// and rendered on /metrics after the built-in series and collectors. Multiple
// WithExtraMetrics options may be passed; their samples are grouped by metric
// name and rendered in deterministic name and label order. A nil fn is ignored.
func WithExtraMetrics(fn func() []Metric) HealthOption {
	return func(h *Health) {
		h.AddExtraMetrics(fn)
	}
}

// WithHostReadiness wires host.Alive(maxAge) into /readyz and registers host's
// liveness and queue metrics on /metrics. While host is not running or has not
// completed a drain within maxAge (DefaultHostLivenessTimeout or 3*Step when
// maxAge <= 0), /readyz returns 503 while /healthz stays 200. Pass multiple
// WithHostReadiness options when a server runs more than one Host.
func WithHostReadiness(host *Host, maxAge time.Duration) HealthOption {
	return func(h *Health) {
		h.AddHostReadiness(host, maxAge)
	}
}

// NewHealth returns deployment endpoints.
func NewHealth(ready func() bool, metrics func() Metrics) *Health {
	return &Health{Ready: ready, Metrics: metrics}
}

// NewHealthWith returns deployment endpoints configured with opts.
func NewHealthWith(ready func() bool, metrics func() Metrics, opts ...HealthOption) *Health {
	h := NewHealth(ready, metrics)
	for _, opt := range opts {
		if opt != nil {
			opt(h)
		}
	}
	return h
}

// SetBusyReadiness ANDs !busy() into /readyz with hysteresis (see
// WithBusyReadiness). Safe to call while Health is serving.
func (h *Health) SetBusyReadiness(busy func() bool, hold time.Duration) {
	if h == nil {
		return
	}
	switch {
	case hold == 0:
		hold = DefaultReadyHold
	case hold < 0:
		hold = 0
	}
	h.mu.Lock()
	h.busyGen++
	h.busyFn = busy
	h.busyHold = hold
	if busy == nil {
		h.busyShedding = false
		h.busyClearAt = time.Time{}
	}
	h.mu.Unlock()
}

func (h *Health) now() time.Time {
	if h != nil && h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

// readyForLoad evaluates the configured busy callback outside h.mu and applies
// hold hysteresis so /readyz does not flap on a borderline host.
func (h *Health) readyForLoad() bool {
	if h == nil {
		return true
	}
	h.mu.Lock()
	fn := h.busyFn
	gen := h.busyGen
	h.mu.Unlock()
	if fn == nil {
		return true
	}
	busy := fn()
	now := h.now()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.busyFn == nil {
		return true
	}
	if h.busyGen != gen {
		return !h.busyShedding
	}
	if busy {
		h.busyShedding = true
		h.busyClearAt = time.Time{}
		return false
	}
	if !h.busyShedding {
		return true
	}
	if h.busyHold <= 0 {
		h.busyShedding = false
		h.busyClearAt = time.Time{}
		return true
	}
	if h.busyClearAt.IsZero() {
		h.busyClearAt = now
		return false
	}
	if now.Before(h.busyClearAt) {
		h.busyClearAt = now
		return false
	}
	if now.Sub(h.busyClearAt) >= h.busyHold {
		h.busyShedding = false
		h.busyClearAt = time.Time{}
		return true
	}
	return false
}

// SetDraining overrides the /readyz probe: while draining is true, /readyz
// returns 503 even when Ready is nil or returns true, while /healthz continues
// to return 200 so the process is not restarted mid-drain.
func (h *Health) SetDraining(draining bool) {
	if h == nil {
		return
	}
	h.draining.Store(draining)
}

// ObserveTick records the duration of the last server tick for metrics.
func (h *Health) ObserveTick(d time.Duration) {
	if h == nil {
		return
	}
	h.tickNanos.Store(int64(d))
}

// AddHostReadiness wires host.Alive(maxAge) into /readyz and registers host's
// liveness and queue metrics on /metrics (see WithHostReadiness). Safe to call
// while Health is serving; adding the same host again updates its maxAge
// without duplicating checks or metric series.
func (h *Health) AddHostReadiness(host *Host, maxAge time.Duration) {
	if h == nil || host == nil {
		return
	}
	h.mu.Lock()
	h.registerHostLocked(host)
	updated := false
	for i := range h.hostChecks {
		if h.hostChecks[i].host == host {
			h.hostChecks[i].maxAge = maxAge
			updated = true
			break
		}
	}
	if !updated {
		h.hostChecks = append(h.hostChecks, hostReadyCheck{host: host, maxAge: maxAge})
	}
	h.mu.Unlock()
}

func (h *Health) registerHost(host *Host) {
	if h == nil || host == nil {
		return
	}
	h.mu.Lock()
	h.registerHostLocked(host)
	h.mu.Unlock()
}

func (h *Health) registerHostLocked(host *Host) {
	for _, existing := range h.hosts {
		if existing.host == host {
			return
		}
	}
	base := host.Name
	if base == "" {
		h.nextHostIdx++
		base = fmt.Sprintf("host_%d", h.nextHostIdx)
	}
	name := base
	for suffix := 2; h.hasHostNameLocked(name); suffix++ {
		name = fmt.Sprintf("%s_%d", base, suffix)
	}
	h.hosts = append(h.hosts, registeredHost{name: name, host: host})
}

func (h *Health) hasHostNameLocked(name string) bool {
	for _, existing := range h.hosts {
		if existing.name == name {
			return true
		}
	}
	return false
}

// readyForHosts checks every registered Host's liveness outside h.mu.
func (h *Health) readyForHosts() bool {
	if h == nil {
		return true
	}
	h.mu.Lock()
	if len(h.hostChecks) == 0 {
		h.mu.Unlock()
		return true
	}
	checks := make([]hostReadyCheck, len(h.hostChecks))
	copy(checks, h.hostChecks)
	h.mu.Unlock()
	for _, c := range checks {
		if !c.host.Alive(c.maxAge) {
			return false
		}
	}
	return true
}

// ServeHTTP handles GET and HEAD requests for /healthz, /readyz, and /metrics, rejecting other methods and paths, the way servicehealth.Serve answers every service's probes.
func (h *Health) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	servicehealth.Serve(w, r, func(context.Context) bool {
		if h == nil {
			return true
		}
		if h.draining.Load() {
			return false
		}
		loadOK := h.readyForLoad()
		if !h.readyForHosts() {
			return false
		}
		if h.Ready != nil && !h.Ready() {
			return false
		}
		return loadOK
	}, func(_ context.Context, w io.Writer) {
		h.writeMetrics(w)
	})
}

// writeMetrics writes the /metrics body: the Metrics series, the per-match series, any registered hosts' series, the collectors' series, and any extra metrics.
func (h *Health) writeMetrics(w io.Writer) {
	var m Metrics
	if h != nil && h.Metrics != nil {
		m = h.Metrics()
	}
	tick := int64(0)
	if h != nil {
		tick = h.tickNanos.Load()
	}
	fmt.Fprintf(w, "# HELP nsgo_server_peers Peers connected to this server.\n")
	fmt.Fprintf(w, "# TYPE nsgo_server_peers gauge\nnsgo_server_peers %d\n", m.Peers)
	fmt.Fprintf(w, "# HELP nsgo_server_rooms Open rooms.\n")
	fmt.Fprintf(w, "# TYPE nsgo_server_rooms gauge\nnsgo_server_rooms %d\n", m.Rooms)
	fmt.Fprintf(w, "# HELP nsgo_server_tick_duration_seconds Last fixed-step duration.\n")
	fmt.Fprintf(w, "# TYPE nsgo_server_tick_duration_seconds gauge\nnsgo_server_tick_duration_seconds %g\n", float64(tick)/1e9)
	fmt.Fprintf(w, "# HELP nsgo_server_bytes_in_total Bytes received.\n")
	fmt.Fprintf(w, "# TYPE nsgo_server_bytes_in_total counter\nnsgo_server_bytes_in_total %d\n", m.BytesIn)
	fmt.Fprintf(w, "# HELP nsgo_server_bytes_out_total Bytes sent.\n")
	fmt.Fprintf(w, "# TYPE nsgo_server_bytes_out_total counter\nnsgo_server_bytes_out_total %d\n", m.BytesOut)
	h.writeMatchMetrics(w)
	h.writeHostMetrics(w)
	h.writeCollectors(w)
	h.writeExtraMetrics(w)
}

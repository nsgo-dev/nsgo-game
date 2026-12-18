package gameserver

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth"
)

// Prometheus metric types accepted by Metric.Type.
const (
	MetricCounter = "counter"
	MetricGauge   = "gauge"
	MetricUntyped = "untyped"
)

// Metric is one custom Prometheus sample exported on /metrics through
// WithExtraMetrics or Health.AddExtraMetrics.
type Metric struct {
	// Name is the Prometheus metric name ([a-zA-Z_:][a-zA-Z0-9_:]*). Samples
	// with an invalid Name, or a Name that collides with a built-in Health
	// series, are skipped.
	Name string
	// Help is the optional # HELP description emitted once per metric family.
	Help string
	// Type is the Prometheus metric type: MetricCounter ("counter"),
	// MetricGauge ("gauge"), or MetricUntyped ("untyped"). Empty or
	// unrecognized values default to MetricGauge.
	Type string
	// Value is the sample value.
	Value float64
	// Labels holds optional label key/value pairs. Label names must match
	// [a-zA-Z_][a-zA-Z0-9_]* and must not start with "__"; a sample with any
	// invalid label name is skipped. Label values are escaped automatically
	// and labels are emitted in sorted key order.
	Labels map[string]string
}

// tickBuckets bounds the nsgo_server_match_tick_seconds histogram, in seconds,
// from half a millisecond to a tick that took 100 ms.
var tickBuckets = [...]float64{0.0005, 0.001, 0.002, 0.005, 0.01, 0.02, 0.05, 0.1}

// matchMetrics accumulates one match's tick histogram and overrun counters.
type matchMetrics struct {
	buckets  [len(tickBuckets)]uint64
	count    uint64
	sum      float64 // seconds
	overruns uint64
	missed   uint64
}

// ObserveMatchTick records one tick of the named match in the
// nsgo_server_match_tick_seconds histogram. A Runner records every tick
// itself when its Health field is set; a game with its own loop may call
// ObserveMatchTick directly.
func (h *Health) ObserveMatchTick(match string, d time.Duration) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	mm := h.match(match)
	sec := d.Seconds()
	for i, le := range tickBuckets {
		if sec <= le {
			mm.buckets[i]++
			break
		}
	}
	mm.count++
	mm.sum += sec
}

// OnOverrun returns a Runner.OnOverrun that counts each overrun and its missed
// ticks per match in nsgo_server_match_overruns_total and
// nsgo_server_match_missed_ticks_total, then calls next when next is set.
func (h *Health) OnOverrun(next func(*Match, time.Duration, int)) func(*Match, time.Duration, int) {
	return func(m *Match, lag time.Duration, missed int) {
		if h != nil {
			name := ""
			if m != nil {
				name = m.Name
			}
			h.mu.Lock()
			mm := h.match(name)
			mm.overruns++
			if missed > 0 {
				mm.missed += uint64(missed)
			}
			h.mu.Unlock()
		}
		if next != nil {
			next(m, lag, missed)
		}
	}
}

// AddCollector appends c to /metrics: every scrape calls c after the built-in
// series. c writes complete series in the Prometheus text format and must be
// safe to call from the HTTP handler while the server runs; GuardCollector
// and InboxCollector are ready-made collectors, and a game may append its own
// series the same way.
func (h *Health) AddCollector(c func(w io.Writer)) {
	if h == nil || c == nil {
		return
	}
	h.mu.Lock()
	h.collectors = append(h.collectors, c)
	h.mu.Unlock()
}

// AddExtraMetrics registers a callback whose returned metrics are validated
// and rendered on /metrics after the built-in series and collectors, just as
// WithExtraMetrics does. Safe to call while Health is serving; fn runs outside
// Health's lock on every scrape. A nil h or fn is ignored.
func (h *Health) AddExtraMetrics(fn func() []Metric) {
	if h == nil || fn == nil {
		return
	}
	h.mu.Lock()
	h.extraMetrics = append(h.extraMetrics, fn)
	h.mu.Unlock()
}

// GuardCollector returns a collector for Health.AddCollector that exports the
// guard's totals as nsgo_server_guard_packets_total,
// nsgo_server_guard_bytes_total, nsgo_server_guard_dropped_total and
// nsgo_server_guard_violations_total.
func GuardCollector(g *Guard) func(io.Writer) {
	return func(w io.Writer) {
		t := g.Totals()
		fmt.Fprintf(w, "# HELP nsgo_server_guard_packets_total Packets the guard admitted.\n")
		fmt.Fprintf(w, "# TYPE nsgo_server_guard_packets_total counter\nnsgo_server_guard_packets_total %d\n", t.Packets)
		fmt.Fprintf(w, "# HELP nsgo_server_guard_bytes_total Payload bytes the guard admitted.\n")
		fmt.Fprintf(w, "# TYPE nsgo_server_guard_bytes_total counter\nnsgo_server_guard_bytes_total %d\n", t.Bytes)
		fmt.Fprintf(w, "# HELP nsgo_server_guard_dropped_total Packets the guard dropped or refused.\n")
		fmt.Fprintf(w, "# TYPE nsgo_server_guard_dropped_total counter\nnsgo_server_guard_dropped_total %d\n", t.Dropped)
		fmt.Fprintf(w, "# HELP nsgo_server_guard_violations_total Packets that broke a limit or failed validation.\n")
		fmt.Fprintf(w, "# TYPE nsgo_server_guard_violations_total counter\nnsgo_server_guard_violations_total %d\n", t.Violations)
	}
}

// InboxCollector returns a collector for Health.AddCollector that exports the
// transport's inbox counters as nsgo_net_inbox_unreliable_dropped_total,
// nsgo_net_inbox_reliable_refused_total and
// nsgo_net_inbox_reliable_warnings_total, each labeled transport="name".
func InboxCollector(name string, r netplay.InboxReporter) func(io.Writer) {
	return func(w io.Writer) {
		if r == nil {
			return
		}
		s := r.InboxStats()
		label := servicehealth.Label("transport", name)
		fmt.Fprintf(w, "# HELP nsgo_net_inbox_unreliable_dropped_total Unreliable packets dropped over the inbox cap.\n")
		fmt.Fprintf(w, "# TYPE nsgo_net_inbox_unreliable_dropped_total counter\nnsgo_net_inbox_unreliable_dropped_total{%s} %d\n", label, s.UnreliableDropped)
		fmt.Fprintf(w, "# HELP nsgo_net_inbox_reliable_refused_total Reliable packets refused over the inbox cap.\n")
		fmt.Fprintf(w, "# TYPE nsgo_net_inbox_reliable_refused_total counter\nnsgo_net_inbox_reliable_refused_total{%s} %d\n", label, s.ReliableRefused)
		fmt.Fprintf(w, "# HELP nsgo_net_inbox_reliable_warnings_total Times the reliable backlog passed its warning threshold.\n")
		fmt.Fprintf(w, "# TYPE nsgo_net_inbox_reliable_warnings_total counter\nnsgo_net_inbox_reliable_warnings_total{%s} %d\n", label, s.ReliableWarnings)
	}
}

// LinkCollector returns a collector for Health.AddCollector that exports
// per-peer link quality metrics from tx when tx implements netplay.LinkReporter:
// nsgo_net_link_rtt_seconds, nsgo_net_link_rttvar_seconds,
// nsgo_net_link_loss_ratio, nsgo_net_link_bytes_sent_total,
// nsgo_net_link_bytes_recv_total, nsgo_net_link_packets_sent_total,
// nsgo_net_link_packets_recv_total, nsgo_net_link_send_rate_bytes_per_second,
// nsgo_net_link_queued_bytes and nsgo_net_link_drain_seconds, each labeled
// transport="name",peer="<id>".
func LinkCollector(name string, tx netplay.Transport) func(io.Writer) {
	return func(w io.Writer) {
		if tx == nil {
			return
		}
		lr, ok := tx.(netplay.LinkReporter)
		if !ok {
			return
		}
		peers := tx.Peers()
		slices.Sort(peers)
		peers = slices.Compact(peers)
		tLabel := servicehealth.Label("transport", name)
		type peerSample struct {
			labels string
			stats  netplay.LinkStats
		}
		rows := make([]peerSample, 0, len(peers))
		for _, peer := range peers {
			st, ok := lr.LinkStats(peer)
			if !ok {
				continue
			}
			rows = append(rows, peerSample{
				labels: fmt.Sprintf("%s,%s", tLabel, servicehealth.Label("peer", fmt.Sprintf("%d", peer))),
				stats:  st,
			})
		}

		fmt.Fprintf(w, "# HELP nsgo_net_link_rtt_seconds Smoothed round-trip time to a peer.\n")
		fmt.Fprintf(w, "# TYPE nsgo_net_link_rtt_seconds gauge\n")
		for _, row := range rows {
			fmt.Fprintf(w, "nsgo_net_link_rtt_seconds{%s} %s\n", row.labels, servicehealth.FormatFloat(row.stats.RTT.Seconds()))
		}
		fmt.Fprintf(w, "# HELP nsgo_net_link_rttvar_seconds Round-trip time variance to a peer.\n")
		fmt.Fprintf(w, "# TYPE nsgo_net_link_rttvar_seconds gauge\n")
		for _, row := range rows {
			fmt.Fprintf(w, "nsgo_net_link_rttvar_seconds{%s} %s\n", row.labels, servicehealth.FormatFloat(row.stats.RTTVar.Seconds()))
		}
		fmt.Fprintf(w, "# HELP nsgo_net_link_loss_ratio Recent packet loss fraction in [0, 1] for a peer.\n")
		fmt.Fprintf(w, "# TYPE nsgo_net_link_loss_ratio gauge\n")
		for _, row := range rows {
			fmt.Fprintf(w, "nsgo_net_link_loss_ratio{%s} %s\n", row.labels, servicehealth.FormatFloat(row.stats.Loss))
		}
		fmt.Fprintf(w, "# HELP nsgo_net_link_bytes_sent_total Cumulative bytes sent to a peer.\n")
		fmt.Fprintf(w, "# TYPE nsgo_net_link_bytes_sent_total counter\n")
		for _, row := range rows {
			fmt.Fprintf(w, "nsgo_net_link_bytes_sent_total{%s} %d\n", row.labels, row.stats.BytesSent)
		}
		fmt.Fprintf(w, "# HELP nsgo_net_link_bytes_recv_total Cumulative bytes received from a peer.\n")
		fmt.Fprintf(w, "# TYPE nsgo_net_link_bytes_recv_total counter\n")
		for _, row := range rows {
			fmt.Fprintf(w, "nsgo_net_link_bytes_recv_total{%s} %d\n", row.labels, row.stats.BytesRecv)
		}
		fmt.Fprintf(w, "# HELP nsgo_net_link_packets_sent_total Cumulative packets sent to a peer.\n")
		fmt.Fprintf(w, "# TYPE nsgo_net_link_packets_sent_total counter\n")
		for _, row := range rows {
			fmt.Fprintf(w, "nsgo_net_link_packets_sent_total{%s} %d\n", row.labels, row.stats.PacketsSent)
		}
		fmt.Fprintf(w, "# HELP nsgo_net_link_packets_recv_total Cumulative packets received from a peer.\n")
		fmt.Fprintf(w, "# TYPE nsgo_net_link_packets_recv_total counter\n")
		for _, row := range rows {
			fmt.Fprintf(w, "nsgo_net_link_packets_recv_total{%s} %d\n", row.labels, row.stats.PacketsRecv)
		}
		fmt.Fprintf(w, "# HELP nsgo_net_link_send_rate_bytes_per_second Current paced send rate in bytes per second for a peer.\n")
		fmt.Fprintf(w, "# TYPE nsgo_net_link_send_rate_bytes_per_second gauge\n")
		for _, row := range rows {
			fmt.Fprintf(w, "nsgo_net_link_send_rate_bytes_per_second{%s} %d\n", row.labels, row.stats.SendRate)
		}
		fmt.Fprintf(w, "# HELP nsgo_net_link_queued_bytes Outbound bytes queued in the peer's pacer.\n")
		fmt.Fprintf(w, "# TYPE nsgo_net_link_queued_bytes gauge\n")
		for _, row := range rows {
			fmt.Fprintf(w, "nsgo_net_link_queued_bytes{%s} %d\n", row.labels, row.stats.QueuedBytes)
		}
		fmt.Fprintf(w, "# HELP nsgo_net_link_drain_seconds Estimated time to drain queued outbound bytes at the current send rate.\n")
		fmt.Fprintf(w, "# TYPE nsgo_net_link_drain_seconds gauge\n")
		for _, row := range rows {
			fmt.Fprintf(w, "nsgo_net_link_drain_seconds{%s} %s\n", row.labels, servicehealth.FormatFloat(row.stats.DrainTime.Seconds()))
		}
	}
}

// match returns the accumulator for name, creating it on first use. The
// caller holds h.mu.
func (h *Health) match(name string) *matchMetrics {
	if h.matches == nil {
		h.matches = make(map[string]*matchMetrics)
	}
	mm := h.matches[name]
	if mm == nil {
		mm = &matchMetrics{}
		h.matches[name] = mm
	}
	return mm
}

// writeMatchMetrics writes the per-match histogram and overrun series, one
// match at a time in name order.
func (h *Health) writeMatchMetrics(w io.Writer) {
	fmt.Fprintf(w, "# HELP nsgo_server_match_tick_seconds Fixed-step duration of one match tick.\n")
	fmt.Fprintf(w, "# TYPE nsgo_server_match_tick_seconds histogram\n")
	fmt.Fprintf(w, "# HELP nsgo_server_match_overruns_total Ticks that finished past the next tick's deadline.\n")
	fmt.Fprintf(w, "# TYPE nsgo_server_match_overruns_total counter\n")
	fmt.Fprintf(w, "# HELP nsgo_server_match_missed_ticks_total Whole tick intervals an overrun covered.\n")
	fmt.Fprintf(w, "# TYPE nsgo_server_match_missed_ticks_total counter\n")
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, name := range slices.Sorted(maps.Keys(h.matches)) {
		mm := h.matches[name]
		label := servicehealth.Label("match", name)
		var cumulative uint64
		for i, le := range tickBuckets {
			cumulative += mm.buckets[i]
			fmt.Fprintf(w, "nsgo_server_match_tick_seconds_bucket{%s,%s} %d\n", servicehealth.Label("le", servicehealth.FormatFloat(le)), label, cumulative)
		}
		fmt.Fprintf(w, "nsgo_server_match_tick_seconds_bucket{le=\"+Inf\",%s} %d\n", label, mm.count)
		fmt.Fprintf(w, "nsgo_server_match_tick_seconds_sum{%s} %s\n", label, servicehealth.FormatFloat(mm.sum))
		fmt.Fprintf(w, "nsgo_server_match_tick_seconds_count{%s} %d\n", label, mm.count)
		fmt.Fprintf(w, "nsgo_server_match_overruns_total{%s} %d\n", label, mm.overruns)
		fmt.Fprintf(w, "nsgo_server_match_missed_ticks_total{%s} %d\n", label, mm.missed)
	}
}

// HostCollector returns a collector for Health.AddCollector that exports one
// Host's liveness and work-queue metrics labeled host="name":
// nsgo_server_host_running, nsgo_server_host_drains_total,
// nsgo_server_host_last_drain_timestamp_seconds and nsgo_server_host_queue_len.
// When Runner.Health is set or WithHostReadiness is used, Host registers these
// series on that Health automatically without adding HostCollector separately.
func HostCollector(name string, host *Host) func(io.Writer) {
	return func(w io.Writer) {
		if host == nil {
			return
		}
		labelName := name
		if labelName == "" {
			labelName = host.Name
		}
		if labelName == "" {
			labelName = "host"
		}
		writeHostSeries(w, []registeredHost{{name: labelName, host: host}})
	}
}

// writeHostMetrics writes the Host liveness and work-queue series for every
// host registered via Runner.Health or WithHostReadiness/AddHostReadiness.
func (h *Health) writeHostMetrics(w io.Writer) {
	if h == nil {
		return
	}
	h.mu.Lock()
	if len(h.hosts) == 0 {
		h.mu.Unlock()
		return
	}
	hosts := slices.Clone(h.hosts)
	h.mu.Unlock()
	slices.SortFunc(hosts, func(a, b registeredHost) int {
		return cmp.Compare(a.name, b.name)
	})
	writeHostSeries(w, hosts)
}

func writeHostSeries(w io.Writer, hosts []registeredHost) {
	type hostRow struct {
		label     string
		running   int
		drains    uint64
		lastDrain float64
		queueLen  int
	}
	rows := make([]hostRow, 0, len(hosts))
	for _, entry := range hosts {
		if entry.host == nil {
			continue
		}
		running := 0
		if entry.host.isRunning() {
			running = 1
		}
		var lastSec float64
		if last := entry.host.LastDrain(); !last.IsZero() {
			lastSec = float64(last.Unix()) + float64(last.Nanosecond())/1e9
		}
		rows = append(rows, hostRow{
			label:     servicehealth.Label("host", entry.name),
			running:   running,
			drains:    entry.host.drainCount(),
			lastDrain: lastSec,
			queueLen:  entry.host.QueueLen(),
		})
	}
	if len(rows) == 0 {
		return
	}
	fmt.Fprintf(w, "# HELP nsgo_server_host_running Whether Host.Run is currently running (1 = running, 0 = stopped).\n")
	fmt.Fprintf(w, "# TYPE nsgo_server_host_running gauge\n")
	for _, row := range rows {
		fmt.Fprintf(w, "nsgo_server_host_running{%s} %d\n", row.label, row.running)
	}
	fmt.Fprintf(w, "# HELP nsgo_server_host_drains_total Completed Host drain cycles.\n")
	fmt.Fprintf(w, "# TYPE nsgo_server_host_drains_total counter\n")
	for _, row := range rows {
		fmt.Fprintf(w, "nsgo_server_host_drains_total{%s} %d\n", row.label, row.drains)
	}
	fmt.Fprintf(w, "# HELP nsgo_server_host_last_drain_timestamp_seconds Unix timestamp in seconds of the last completed Host drain.\n")
	fmt.Fprintf(w, "# TYPE nsgo_server_host_last_drain_timestamp_seconds gauge\n")
	for _, row := range rows {
		fmt.Fprintf(w, "nsgo_server_host_last_drain_timestamp_seconds{%s} %s\n", row.label, servicehealth.FormatFloat(row.lastDrain))
	}
	fmt.Fprintf(w, "# HELP nsgo_server_host_queue_len Callbacks currently queued on the Host via Do or Call.\n")
	fmt.Fprintf(w, "# TYPE nsgo_server_host_queue_len gauge\n")
	for _, row := range rows {
		fmt.Fprintf(w, "nsgo_server_host_queue_len{%s} %d\n", row.label, row.queueLen)
	}
}

// writeCollectors runs the collectors added with AddCollector.
func (h *Health) writeCollectors(w io.Writer) {
	if h == nil {
		return
	}
	h.mu.Lock()
	collectors := slices.Clone(h.collectors)
	h.mu.Unlock()
	for _, c := range collectors {
		c(w)
	}
}

type extraSample struct {
	labels string
	value  float64
}

type extraFamily struct {
	name    string
	help    string
	typ     string
	samples []extraSample
}

var helpEscaper = strings.NewReplacer(`\`, `\\`, "\r\n", `\n`, "\n", `\n`, "\r", `\n`)

// writeExtraMetrics invokes every callback registered with WithExtraMetrics or
// AddExtraMetrics outside h.mu, validates names and labels, groups samples by
// metric family, and writes them in deterministic name and label order.
func (h *Health) writeExtraMetrics(w io.Writer) {
	if h == nil {
		return
	}
	h.mu.Lock()
	if len(h.extraMetrics) == 0 {
		h.mu.Unlock()
		return
	}
	fns := slices.Clone(h.extraMetrics)
	h.mu.Unlock()

	families := make(map[string]*extraFamily)
	for _, fn := range fns {
		for _, m := range fn() {
			if !validMetricName(m.Name) || isBuiltInMetricName(m.Name) {
				continue
			}
			labels, ok := formatMetricLabels(m.Labels)
			if !ok {
				continue
			}
			fam := families[m.Name]
			if fam == nil {
				fam = &extraFamily{name: m.Name}
				families[m.Name] = fam
			}
			if fam.help == "" {
				if help := sanitizeMetricHelp(m.Help); help != "" {
					fam.help = help
				}
			}
			if fam.typ == "" {
				if typ := normalizeMetricType(m.Type); typ != "" {
					fam.typ = typ
				}
			}
			fam.samples = append(fam.samples, extraSample{
				labels: labels,
				value:  m.Value,
			})
		}
	}
	if len(families) == 0 {
		return
	}

	for _, name := range slices.Sorted(maps.Keys(families)) {
		fam := families[name]
		typ := fam.typ
		if typ == "" {
			typ = MetricGauge
		}
		if fam.help != "" {
			fmt.Fprintf(w, "# HELP %s %s\n", fam.name, fam.help)
		}
		fmt.Fprintf(w, "# TYPE %s %s\n", fam.name, typ)
		slices.SortStableFunc(fam.samples, func(a, b extraSample) int {
			return strings.Compare(a.labels, b.labels)
		})
		prevLabels := ""
		hasPrev := false
		for _, s := range fam.samples {
			if hasPrev && s.labels == prevLabels {
				continue
			}
			prevLabels = s.labels
			hasPrev = true
			if s.labels == "" {
				fmt.Fprintf(w, "%s %s\n", fam.name, servicehealth.FormatFloat(s.value))
			} else {
				fmt.Fprintf(w, "%s{%s} %s\n", fam.name, s.labels, servicehealth.FormatFloat(s.value))
			}
		}
	}
}

func validMetricName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if i == 0 {
			if !isLetter && c != '_' && c != ':' {
				return false
			}
		} else if !isLetter && !isDigit && c != '_' && c != ':' {
			return false
		}
	}
	return true
}

func validLabelName(s string) bool {
	if s == "" || strings.HasPrefix(s, "__") {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if i == 0 {
			if !isLetter && c != '_' {
				return false
			}
		} else if !isLetter && !isDigit && c != '_' {
			return false
		}
	}
	return true
}

func isBuiltInMetricName(name string) bool {
	switch name {
	case "nsgo_server_peers",
		"nsgo_server_rooms",
		"nsgo_server_tick_duration_seconds",
		"nsgo_server_bytes_in_total",
		"nsgo_server_bytes_out_total",
		"nsgo_server_match_tick_seconds",
		"nsgo_server_match_tick_seconds_bucket",
		"nsgo_server_match_tick_seconds_sum",
		"nsgo_server_match_tick_seconds_count",
		"nsgo_server_match_overruns_total",
		"nsgo_server_match_missed_ticks_total",
		"nsgo_server_host_running",
		"nsgo_server_host_drains_total",
		"nsgo_server_host_last_drain_timestamp_seconds",
		"nsgo_server_host_queue_len":
		return true
	default:
		return false
	}
}

func formatMetricLabels(labels map[string]string) (string, bool) {
	if len(labels) == 0 {
		return "", true
	}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		if !validLabelName(k) {
			return "", false
		}
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(servicehealth.Label(k, labels[k]))
	}
	return b.String(), true
}

func sanitizeMetricHelp(help string) string {
	help = strings.TrimSpace(help)
	if help == "" {
		return ""
	}
	return helpEscaper.Replace(help)
}

func normalizeMetricType(typ string) string {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case MetricCounter:
		return MetricCounter
	case MetricGauge:
		return MetricGauge
	case MetricUntyped:
		return MetricUntyped
	default:
		return ""
	}
}

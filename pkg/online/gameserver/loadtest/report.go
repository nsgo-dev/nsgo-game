package loadtest

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

const (
	// ReportVersion is the loadtest report YAML schema version this package reads and writes.
	ReportVersion = 1

	// ReportFileName is the default file name for written YAML loadtest reports.
	ReportFileName = "loadtest.report.yaml"
)

const fixReport = "fix loadtest report YAML: version 1, non-empty target and script, and non-negative counts and durations"

// Report is the deterministic YAML result of a load-test run. It contains no
// wall-clock timestamps or random IDs so recorded reports diff cleanly in review.
type Report struct {
	Version       int                  `yaml:"version"`
	Target        string               `yaml:"target"`
	Script        string               `yaml:"script"`
	Clients       ClientCounts         `yaml:"clients"`
	RampUp        time.Duration        `yaml:"rampUp,omitempty"`
	Duration      time.Duration        `yaml:"duration"`
	Handshake     LatencySummary       `yaml:"handshake"`
	RTT           LatencySummary       `yaml:"rtt"`
	Channels      []ChannelStats       `yaml:"channels,omitempty"`
	Rejects       []RejectCount        `yaml:"rejects,omitempty"`
	ServerMetrics *ServerMetricsReport `yaml:"serverMetrics,omitempty"`
}

// ClientCounts summarizes bot session outcomes for a load-test run. Unless the caller cancels the run, every configured bot ends up in exactly one of Connected, Rejected or DialErrors; a dial still pending when the scenario window ends counts as a dial error. Disconnects counts connected bots that dropped early.
type ClientCounts struct {
	Configured  int `yaml:"configured"`
	Connected   int `yaml:"connected"`
	Rejected    int `yaml:"rejected"`
	DialErrors  int `yaml:"dialErrors"`
	Disconnects int `yaml:"disconnects"`
}

// LatencySummary reports sample count, extrema, and nearest-rank percentiles
// for a set of durations.
type LatencySummary struct {
	Count int           `yaml:"count"`
	Min   time.Duration `yaml:"min,omitempty"`
	P50   time.Duration `yaml:"p50,omitempty"`
	P95   time.Duration `yaml:"p95,omitempty"`
	P99   time.Duration `yaml:"p99,omitempty"`
	Max   time.Duration `yaml:"max,omitempty"`
}

// ChannelStats aggregates packet and byte counters for one netplay.Channel.
type ChannelStats struct {
	Channel       string `yaml:"channel"`
	Sent          uint64 `yaml:"sent"`
	Received      uint64 `yaml:"received"`
	Lost          uint64 `yaml:"lost"`
	BytesSent     uint64 `yaml:"bytesSent"`
	BytesReceived uint64 `yaml:"bytesReceived"`
}

// RejectCount records how many bots were refused during handshake with a given
// server rejection reason.
type RejectCount struct {
	Reason string `yaml:"reason"`
	Count  int    `yaml:"count"`
}

// ServerMetricsReport holds periodic Prometheus scrapes collected from
// Config.MetricsURL during a run.
type ServerMetricsReport struct {
	URL          string                `yaml:"url"`
	ScrapeErrors int                   `yaml:"scrapeErrors"`
	Samples      []ServerMetricsSample `yaml:"samples,omitempty"`
}

// ServerMetricsSample is one scrape of a gameserver.Health /metrics endpoint
// at a relative offset from the start of the load-test run.
type ServerMetricsSample struct {
	Elapsed                time.Duration        `yaml:"elapsed"`
	Peers                  int                  `yaml:"peers"`
	Rooms                  int                  `yaml:"rooms"`
	TickDuration           time.Duration        `yaml:"tickDuration,omitempty"`
	BytesIn                uint64               `yaml:"bytesIn"`
	BytesOut               uint64               `yaml:"bytesOut"`
	GuardPackets           uint64               `yaml:"guardPackets,omitempty"`
	GuardBytes             uint64               `yaml:"guardBytes,omitempty"`
	GuardDropped           uint64               `yaml:"guardDropped,omitempty"`
	GuardViolations        uint64               `yaml:"guardViolations,omitempty"`
	InboxUnreliableDropped uint64               `yaml:"inboxUnreliableDropped,omitempty"`
	InboxReliableRefused   uint64               `yaml:"inboxReliableRefused,omitempty"`
	InboxReliableWarnings  uint64               `yaml:"inboxReliableWarnings,omitempty"`
	Matches                []MatchMetricsSample `yaml:"matches,omitempty"`
}

// MatchMetricsSample summarizes one match's tick histogram and overrun counters
// exported by gameserver.Health (/metrics).
type MatchMetricsSample struct {
	Match       string        `yaml:"match"`
	TickCount   uint64        `yaml:"tickCount"`
	TickMean    time.Duration `yaml:"tickMean,omitempty"`
	TickP95     time.Duration `yaml:"tickP95,omitempty"`
	TickP99     time.Duration `yaml:"tickP99,omitempty"`
	Overruns    uint64        `yaml:"overruns"`
	MissedTicks uint64        `yaml:"missedTicks"`
}

// ComputeLatencySummary computes Count, Min, P50, P95, P99, and Max using
// nearest-rank percentiles over a sorted copy of samples. Samples is never
// mutated.
func ComputeLatencySummary(samples []time.Duration) LatencySummary {
	n := len(samples)
	if n == 0 {
		return LatencySummary{}
	}
	sorted := slices.Clone(samples)
	slices.Sort(sorted)
	return LatencySummary{
		Count: n,
		Min:   sorted[0],
		P50:   nearestRank(sorted, 50),
		P95:   nearestRank(sorted, 95),
		P99:   nearestRank(sorted, 99),
		Max:   sorted[n-1],
	}
}

func nearestRank(sorted []time.Duration, percentile float64) time.Duration {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	rank := int(math.Ceil((percentile/100.0)*float64(n))) - 1
	if rank < 0 {
		rank = 0
	}
	if rank >= n {
		rank = n - 1
	}
	return sorted[rank]
}

// ParseReport decodes and validates a loadtest report YAML document. Unknown
// fields, trailing documents, and unsupported versions are refused with a
// *loaderr.Error.
func ParseReport(data []byte) (Report, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var rep Report
	if err := dec.Decode(&rep); err != nil {
		if errors.Is(err, io.EOF) {
			return Report{}, loaderr.Locate(loaderr.Errorf("version", "set version: 1", "missing version (empty document)"), "", data, fixReport)
		}
		return Report{}, loaderr.Locate(err, "", data, fixReport)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("loadtest: trailing YAML document")
		}
		return Report{}, loaderr.Locate(err, "", data, fixReport)
	}
	if err := rep.Validate(); err != nil {
		return Report{}, loaderr.Locate(err, "", data, fixReport)
	}
	return rep, nil
}

// LoadReportFile reads, decodes, and validates a loadtest report YAML file.
func LoadReportFile(path string) (Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Report{}, err
	}
	rep, err := ParseReport(data)
	if err != nil {
		return Report{}, loaderr.WithFile(err, path)
	}
	return rep, nil
}

// Validate checks every field of r and returns a *loaderr.Error naming the
// first invalid field.
func (r Report) Validate() error {
	if r.Version != ReportVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d", ReportVersion), "unsupported loadtest report version %d", r.Version)
	}
	if strings.TrimSpace(r.Target) == "" {
		return loaderr.Errorf("target", "set target to the server URL tested", "target is required")
	}
	if strings.TrimSpace(r.Script) == "" {
		return loaderr.Errorf("script", "set script to the bot script name", "script is required")
	}
	if r.Clients.Configured < 0 {
		return loaderr.Errorf("clients.configured", "use a non-negative client count", "clients.configured must be non-negative, got %d", r.Clients.Configured)
	}
	if r.Clients.Connected < 0 {
		return loaderr.Errorf("clients.connected", "use a non-negative count", "clients.connected must be non-negative, got %d", r.Clients.Connected)
	}
	if r.Clients.Rejected < 0 {
		return loaderr.Errorf("clients.rejected", "use a non-negative count", "clients.rejected must be non-negative, got %d", r.Clients.Rejected)
	}
	if r.Clients.DialErrors < 0 {
		return loaderr.Errorf("clients.dialErrors", "use a non-negative count", "clients.dialErrors must be non-negative, got %d", r.Clients.DialErrors)
	}
	if r.Clients.Disconnects < 0 {
		return loaderr.Errorf("clients.disconnects", "use a non-negative count", "clients.disconnects must be non-negative, got %d", r.Clients.Disconnects)
	}
	if r.RampUp < 0 {
		return loaderr.Errorf("rampUp", "use a non-negative duration", "rampUp must be non-negative, got %s", r.RampUp)
	}
	if r.Duration < 0 {
		return loaderr.Errorf("duration", "use a non-negative duration", "duration must be non-negative, got %s", r.Duration)
	}
	if err := validateLatency("handshake", r.Handshake); err != nil {
		return err
	}
	if err := validateLatency("rtt", r.RTT); err != nil {
		return err
	}
	for i, ch := range r.Channels {
		if strings.TrimSpace(ch.Channel) == "" {
			return loaderr.Errorf(fmt.Sprintf("channels[%d].channel", i), "set channel to a netplay channel name", "channel name is required")
		}
	}
	for i, rej := range r.Rejects {
		if strings.TrimSpace(rej.Reason) == "" {
			return loaderr.Errorf(fmt.Sprintf("rejects[%d].reason", i), "set reason to a non-empty rejection reason", "reject reason is required")
		}
		if rej.Count <= 0 {
			return loaderr.Errorf(fmt.Sprintf("rejects[%d].count", i), "use a positive count for each reject entry", "reject count must be positive, got %d", rej.Count)
		}
	}
	if r.ServerMetrics != nil {
		if strings.TrimSpace(r.ServerMetrics.URL) == "" {
			return loaderr.Errorf("serverMetrics.url", "set serverMetrics.url to the scraped /metrics URL", "serverMetrics.url is required")
		}
		if r.ServerMetrics.ScrapeErrors < 0 {
			return loaderr.Errorf("serverMetrics.scrapeErrors", "use a non-negative scrape error count", "scrapeErrors must be non-negative, got %d", r.ServerMetrics.ScrapeErrors)
		}
		for i, s := range r.ServerMetrics.Samples {
			if s.Elapsed < 0 {
				return loaderr.Errorf(fmt.Sprintf("serverMetrics.samples[%d].elapsed", i), "use a non-negative elapsed duration", "sample elapsed must be non-negative, got %s", s.Elapsed)
			}
			if s.Peers < 0 {
				return loaderr.Errorf(fmt.Sprintf("serverMetrics.samples[%d].peers", i), "use a non-negative peer count", "sample peers must be non-negative, got %d", s.Peers)
			}
			if s.Rooms < 0 {
				return loaderr.Errorf(fmt.Sprintf("serverMetrics.samples[%d].rooms", i), "use a non-negative room count", "sample rooms must be non-negative, got %d", s.Rooms)
			}
			if s.TickDuration < 0 {
				return loaderr.Errorf(fmt.Sprintf("serverMetrics.samples[%d].tickDuration", i), "use a non-negative tickDuration", "sample tickDuration must be non-negative, got %s", s.TickDuration)
			}
			for j, m := range s.Matches {
				if strings.TrimSpace(m.Match) == "" {
					return loaderr.Errorf(fmt.Sprintf("serverMetrics.samples[%d].matches[%d].match", i, j), "set match to a non-empty match name", "match name is required")
				}
				if m.TickMean < 0 || m.TickP95 < 0 || m.TickP99 < 0 {
					return loaderr.Errorf(fmt.Sprintf("serverMetrics.samples[%d].matches[%d]", i, j), "use non-negative match tick durations", "match tick durations must be non-negative")
				}
			}
		}
	}
	return nil
}

func validateLatency(prefix string, l LatencySummary) error {
	if l.Count < 0 {
		return loaderr.Errorf(prefix+".count", "use a non-negative sample count", "%s.count must be non-negative, got %d", prefix, l.Count)
	}
	if l.Min < 0 || l.P50 < 0 || l.P95 < 0 || l.P99 < 0 || l.Max < 0 {
		return loaderr.Errorf(prefix, "use non-negative latency durations", "%s durations must be non-negative", prefix)
	}
	return nil
}

// normalized returns a deep copy of r with all slice collections sorted into
// canonical order so YAML encoding is deterministic.
func (r Report) normalized() Report {
	cp := r
	if len(r.Channels) > 0 {
		cp.Channels = slices.Clone(r.Channels)
		slices.SortFunc(cp.Channels, func(a, b ChannelStats) int {
			return cmp.Compare(a.Channel, b.Channel)
		})
	}
	if len(r.Rejects) > 0 {
		cp.Rejects = slices.Clone(r.Rejects)
		slices.SortFunc(cp.Rejects, func(a, b RejectCount) int {
			return cmp.Compare(a.Reason, b.Reason)
		})
	}
	if r.ServerMetrics != nil {
		sm := *r.ServerMetrics
		if len(r.ServerMetrics.Samples) > 0 {
			sm.Samples = make([]ServerMetricsSample, len(r.ServerMetrics.Samples))
			for i, s := range r.ServerMetrics.Samples {
				if len(s.Matches) > 0 {
					s.Matches = slices.Clone(s.Matches)
					slices.SortFunc(s.Matches, func(a, b MatchMetricsSample) int {
						return cmp.Compare(a.Match, b.Match)
					})
				}
				sm.Samples[i] = s
			}
		}
		cp.ServerMetrics = &sm
	}
	return cp
}

// Marshal validates r, normalizes collection ordering, and encodes it as
// deterministic YAML with 2-space indentation.
func (r Report) Marshal() ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	return encodeYAML(r.normalized())
}

// SaveReportFile writes r to path in canonical YAML form, creating parent
// directories as needed.
func SaveReportFile(path string, r Report) error {
	data, err := r.Marshal()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// Summary returns a concise, human-readable text summary of r for CLI output.
func (r Report) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "loadtest %s (%s): %d/%d connected, %d rejected, %d dial errors, %d disconnects\n",
		r.Script, r.Target, r.Clients.Connected, r.Clients.Configured, r.Clients.Rejected, r.Clients.DialErrors, r.Clients.Disconnects)
	if r.Handshake.Count > 0 {
		fmt.Fprintf(&b, "  handshake (n=%d): p50=%s p95=%s p99=%s max=%s\n",
			r.Handshake.Count, r.Handshake.P50, r.Handshake.P95, r.Handshake.P99, r.Handshake.Max)
	}
	if r.RTT.Count > 0 {
		fmt.Fprintf(&b, "  rtt (n=%d): p50=%s p95=%s p99=%s max=%s\n",
			r.RTT.Count, r.RTT.P50, r.RTT.P95, r.RTT.P99, r.RTT.Max)
	}
	var totalSent, totalRecv, totalLost uint64
	for _, ch := range r.Channels {
		totalSent += ch.Sent
		totalRecv += ch.Received
		totalLost += ch.Lost
	}
	if totalSent > 0 || totalRecv > 0 || totalLost > 0 {
		fmt.Fprintf(&b, "  packets: sent=%d received=%d lost=%d\n", totalSent, totalRecv, totalLost)
	}
	if r.ServerMetrics != nil && len(r.ServerMetrics.Samples) > 0 {
		last := r.ServerMetrics.Samples[len(r.ServerMetrics.Samples)-1]
		var overruns uint64
		for _, m := range last.Matches {
			overruns += m.Overruns
		}
		fmt.Fprintf(&b, "  server metrics (%d samples): peers=%d rooms=%d matches=%d overruns=%d\n",
			len(r.ServerMetrics.Samples), last.Peers, last.Rooms, len(last.Matches), overruns)
	}
	return b.String()
}

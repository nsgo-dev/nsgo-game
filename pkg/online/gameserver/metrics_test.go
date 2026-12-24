package gameserver_test

import (
	"context"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

type fakeInbox struct{ stats netplay.InboxStats }

func (f fakeInbox) SetInboxLimits(netplay.InboxLimits) {}
func (f fakeInbox) InboxStats() netplay.InboxStats     { return f.stats }

func scrapeMetrics(t *testing.T, h *gameserver.Health) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("/metrics = %d, want 200", rec.Code)
	}
	return rec.Body.String()
}

func bucketValue(t *testing.T, samples map[string][]sample, match, le string) float64 {
	t.Helper()
	for _, s := range samples["nsgo_server_match_tick_seconds_bucket"] {
		if s.labels["match"] == match && s.labels["le"] == le {
			return s.value
		}
	}
	t.Fatalf("no bucket for match=%q le=%q", match, le)
	return 0
}

func labeledValue(t *testing.T, samples map[string][]sample, name string, labels map[string]string) float64 {
	t.Helper()
	for _, s := range samples[name] {
		if maps.Equal(s.labels, labels) {
			return s.value
		}
	}
	t.Fatalf("no sample %s%v", name, labels)
	return 0
}

func TestMatchTickHistogram(t *testing.T) {
	h := gameserver.NewHealth(nil, nil)
	h.ObserveMatchTick("beta", 300*time.Microsecond)
	h.ObserveMatchTick("beta", 2*time.Millisecond)
	h.ObserveMatchTick("beta", 500*time.Millisecond) // past the last bucket
	h.ObserveMatchTick("alpha", time.Millisecond)

	body := scrapeMetrics(t, h)
	samples := parseExposition(t, body)

	for le, want := range map[string]float64{
		"0.0005": 1,
		"0.001":  1,
		"0.002":  2,
		"0.005":  2,
		"0.1":    2,
		"+Inf":   3,
	} {
		if got := bucketValue(t, samples, "beta", le); got != want {
			t.Fatalf("beta bucket le=%s = %v, want %v", le, got, want)
		}
	}
	if got := bucketValue(t, samples, "alpha", "+Inf"); got != 1 {
		t.Fatalf("alpha +Inf bucket = %v, want 1", got)
	}
	sum := labeledValue(t, samples, "nsgo_server_match_tick_seconds_sum", map[string]string{"match": "beta"})
	if want := (502300 * time.Microsecond).Seconds(); !(math.Abs(sum-want) <= 1e-9) {
		t.Fatalf("beta _sum = %v, want %v", sum, want)
	}
	if got := labeledValue(t, samples, "nsgo_server_match_tick_seconds_count", map[string]string{"match": "beta"}); got != 3 {
		t.Fatalf("beta _count = %v, want 3", got)
	}
	if strings.Index(body, `match="alpha"`) > strings.Index(body, `match="beta"`) {
		t.Fatal("matches are not exported in name order")
	}
}

func TestRunnerRecordsMatchTicksAndOverruns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		health := gameserver.NewHealth(nil, nil)
		var ticks, nextCalls int
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		r := &gameserver.Runner{
			Health:    health,
			OnOverrun: health.OnOverrun(func(*gameserver.Match, time.Duration, int) { nextCalls++ }),
			Matches: []*gameserver.Match{{
				Rate: 20, // 50ms step; each update takes 80ms, an overrun missing 1 tick
				Update: func(time.Duration) {
					ticks++
					time.Sleep(80 * time.Millisecond)
					if ticks == 2 {
						cancel()
					}
				},
			}},
		}
		if err := r.Run(ctx); err != nil {
			t.Fatal(err)
		}

		body := scrapeMetrics(t, health)
		samples := parseExposition(t, body)
		labels := map[string]string{"match": "match_0"} // an unnamed match is match_<index>
		if got := labeledValue(t, samples, "nsgo_server_match_overruns_total", labels); got != 2 {
			t.Fatalf("overruns = %v, want 2", got)
		}
		if got := labeledValue(t, samples, "nsgo_server_match_missed_ticks_total", labels); got != 2 {
			t.Fatalf("missed ticks = %v, want 2", got)
		}
		if got := labeledValue(t, samples, "nsgo_server_match_tick_seconds_count", labels); got != 2 {
			t.Fatalf("tick count = %v, want 2", got)
		}
		if got := bucketValue(t, samples, "match_0", "0.1"); got != 2 {
			t.Fatalf("le=0.1 bucket = %v, want 2", got)
		}
		if nextCalls != 2 {
			t.Fatalf("wrapped OnOverrun calls = %d, want 2", nextCalls)
		}
	})
}

func TestGuardTotalsAcrossPeersLeaving(t *testing.T) {
	g := gameserver.NewGuard(gameserver.Limits{PacketsPerSecond: 100, BurstPackets: 100, MaxMessageSize: 64}, gameserver.LimitThrottle)
	packet := netplay.Packet{Payload: make([]byte, 10)}
	for i := 0; i < 3; i++ {
		g.Check(1, packet)
	}
	g.Check(2, packet)
	g.Check(2, netplay.Packet{Payload: make([]byte, 100)}) // oversized: dropped and a violation
	if err := g.ReserveReliable(1, 5); err != nil {
		t.Fatal(err)
	}
	want := gameserver.PeerStats{Packets: 4, Bytes: 40, Dropped: 1, Violations: 1, PendingBytes: 5}
	if got := g.Totals(); got != want {
		t.Fatalf("totals = %+v, want %+v", got, want)
	}

	g.Reset(1)
	want.PendingBytes = 0 // a forgotten peer keeps its counters but not its pending bytes
	if got := g.Totals(); got != want {
		t.Fatalf("totals after Reset = %+v, want %+v", got, want)
	}
	if got := g.Stats(1); got != (gameserver.PeerStats{}) {
		t.Fatalf("reset peer stats = %+v, want zero", got)
	}
	g.Reset(2)
	if got := g.Totals(); got != want {
		t.Fatalf("totals after both left = %+v, want %+v", got, want)
	}
}

func TestHealthCollectors(t *testing.T) {
	health := gameserver.NewHealth(nil, nil)
	g := gameserver.NewGuard(gameserver.Limits{}, gameserver.LimitThrottle)
	g.Check(1, netplay.Packet{Payload: []byte("hello")})
	health.AddCollector(gameserver.GuardCollector(g))
	health.AddCollector(gameserver.InboxCollector("loop", fakeInbox{netplay.InboxStats{
		UnreliableDropped: 2, ReliableRefused: 3, ReliableWarnings: 1,
	}}))
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{
		Latency:   25 * time.Millisecond,
		Jitter:    6 * time.Millisecond,
		LossRate:  0.1,
		Bandwidth: 250000,
	})
	srvTx := hub.AddPeer(1)
	cliTx := hub.AddPeer(2)
	cliTx3 := hub.AddPeer(3)
	_ = srvTx.Send(2, netplay.ChannelReliableOrdered, []byte("ping"))
	_ = cliTx.Send(1, netplay.ChannelReliableOrdered, []byte("pong"))
	_ = srvTx.Send(3, netplay.ChannelReliableOrdered, []byte("hi"))
	_ = cliTx3.Send(1, netplay.ChannelReliableOrdered, []byte("yo"))
	hub.Advance(50 * time.Millisecond)
	health.AddCollector(gameserver.LinkCollector("loop", srvTx))
	health.AddCollector(gameserver.LinkCollector("nil", nil))
	health.AddCollector(func(w io.Writer) {
		fmt.Fprintf(w, "# HELP game_things Things the game counts.\n# TYPE game_things gauge\ngame_things 7\n")
	})

	body := scrapeMetrics(t, health)
	samples := parseExposition(t, body)
	if got := labeledValue(t, samples, "nsgo_server_guard_packets_total", nil); got != 1 {
		t.Fatalf("guard packets = %v, want 1", got)
	}
	if got := labeledValue(t, samples, "nsgo_server_guard_bytes_total", nil); got != 5 {
		t.Fatalf("guard bytes = %v, want 5", got)
	}
	loop := map[string]string{"transport": "loop"}
	if got := labeledValue(t, samples, "nsgo_net_inbox_unreliable_dropped_total", loop); got != 2 {
		t.Fatalf("inbox unreliable dropped = %v, want 2", got)
	}
	if got := labeledValue(t, samples, "nsgo_net_inbox_reliable_refused_total", loop); got != 3 {
		t.Fatalf("inbox reliable refused = %v, want 3", got)
	}
	if got := labeledValue(t, samples, "nsgo_net_inbox_reliable_warnings_total", loop); got != 1 {
		t.Fatalf("inbox reliable warnings = %v, want 1", got)
	}
	peerLabels := map[string]string{"transport": "loop", "peer": "2"}
	if got := labeledValue(t, samples, "nsgo_net_link_rtt_seconds", peerLabels); !(math.Abs(got-0.05) <= 1e-9) {
		t.Fatalf("link rtt = %v, want 0.05", got)
	}
	if got := labeledValue(t, samples, "nsgo_net_link_packets_sent_total", peerLabels); got != 1 {
		t.Fatalf("link packets sent = %v, want 1", got)
	}
	if got := labeledValue(t, samples, "nsgo_net_link_packets_recv_total", peerLabels); got != 1 {
		t.Fatalf("link packets recv = %v, want 1", got)
	}
	if got := labeledValue(t, samples, "nsgo_net_link_send_rate_bytes_per_second", peerLabels); got != 250000 {
		t.Fatalf("link send rate = %v, want 250000", got)
	}
	peer3Labels := map[string]string{"transport": "loop", "peer": "3"}
	if got := labeledValue(t, samples, "nsgo_net_link_rtt_seconds", peer3Labels); !(math.Abs(got-0.05) <= 1e-9) {
		t.Fatalf("peer 3 link rtt = %v, want 0.05", got)
	}
	// Verify each link metric family groups all peer samples contiguously without interleaving.
	idxRTT2 := strings.Index(body, `nsgo_net_link_rtt_seconds{transport="loop",peer="2"}`)
	idxRTT3 := strings.Index(body, `nsgo_net_link_rtt_seconds{transport="loop",peer="3"}`)
	idxVarHeader := strings.Index(body, "# HELP nsgo_net_link_rttvar_seconds")
	if idxRTT2 < 0 || idxRTT3 < 0 || idxVarHeader < 0 || !(idxRTT2 < idxRTT3 && idxRTT3 < idxVarHeader) {
		t.Fatalf("link metric families are interleaved instead of grouped contiguously:\n%s", body)
	}
	// Closed transport yields no peer series without panicking.
	_ = srvTx.Close()
	closedSamples := parseExposition(t, scrapeMetrics(t, health))
	if len(closedSamples["nsgo_net_link_rtt_seconds"]) != 0 {
		t.Fatalf("closed transport still emitted link series: %+v", closedSamples["nsgo_net_link_rtt_seconds"])
	}
	if got := labeledValue(t, samples, "game_things", nil); got != 7 {
		t.Fatalf("game_things = %v, want 7", got)
	}
	if strings.Index(body, "game_things") < strings.Index(body, "nsgo_server_match_tick_seconds") {
		t.Fatal("collector output is not appended after the built-in series")
	}
}

func TestMetricsLabelEscaping(t *testing.T) {
	h := gameserver.NewHealth(nil, nil)
	name := "a\"b\\c\nd"
	h.ObserveMatchTick(name, time.Millisecond)
	body := scrapeMetrics(t, h)
	if !strings.Contains(body, `match="a\"b\\c\nd"`) {
		t.Fatalf("match name is not escaped in:\n%s", body)
	}
	samples := parseExposition(t, body) // the strict parser round-trips the escapes
	if got := labeledValue(t, samples, "nsgo_server_match_tick_seconds_count", map[string]string{"match": name}); got != 1 {
		t.Fatalf("escaped match count = %v, want 1", got)
	}
}

func TestExtraMetricsRendering(t *testing.T) {
	base := gameserver.NewHealth(nil, func() gameserver.Metrics {
		return gameserver.Metrics{Peers: 4, Rooms: 2, BytesIn: 100, BytesOut: 200}
	})
	base.ObserveTick(2 * time.Millisecond)
	baseBody := scrapeMetrics(t, base)

	// No extra metrics (or nil/empty callbacks) leaves output byte-for-byte unchanged.
	noExtra := gameserver.NewHealthWith(nil, func() gameserver.Metrics {
		return gameserver.Metrics{Peers: 4, Rooms: 2, BytesIn: 100, BytesOut: 200}
	}, nil, gameserver.WithExtraMetrics(nil), gameserver.WithExtraMetrics(func() []gameserver.Metric { return nil }))
	noExtra.ObserveTick(2 * time.Millisecond)
	if got := scrapeMetrics(t, noExtra); got != baseBody {
		t.Fatalf("output with empty extra metrics changed:\ngot:\n%s\nwant:\n%s", got, baseBody)
	}

	h := gameserver.NewHealthWith(nil, func() gameserver.Metrics {
		return gameserver.Metrics{Peers: 4, Rooms: 2, BytesIn: 100, BytesOut: 200}
	}, gameserver.WithExtraMetrics(func() []gameserver.Metric {
		return []gameserver.Metric{
			{
				Name:   "game_zone_players",
				Help:   "Players currently in a zone.",
				Type:   gameserver.MetricGauge,
				Value:  5,
				Labels: map[string]string{"zone": "town", "region": "eu"},
			},
			{
				Name:  "game_persistence_write_errors_total",
				Help:  "Failed persistence writes.",
				Type:  gameserver.MetricCounter,
				Value: 3,
			},
			{
				// Omits Type -> defaults to gauge; omits Help -> no # HELP line.
				Name:  "game_pending_save_retries",
				Value: 7,
			},
			{
				// Uppercase type normalized; colon allowed in metric names.
				Name:  "game:anticheat:events_total",
				Help:  "Anti-cheat events.",
				Type:  "COUNTER",
				Value: 11,
			},
			{
				Name:  "game_untyped_signal",
				Type:  gameserver.MetricUntyped,
				Value: 1.5,
			},
			{
				// Unrecognized type defaults to gauge (never injected raw).
				Name:  "game_unknown_type_fallback",
				Type:  "histogram\n# TYPE fake counter",
				Value: 2,
			},
		}
	}))
	// Second callback adds another sample to an existing family and a new family.
	h.AddExtraMetrics(func() []gameserver.Metric {
		return []gameserver.Metric{
			{
				Name:   "game_zone_players",
				Value:  12,
				Labels: map[string]string{"region": "us", "zone": "dungeon"},
			},
			{
				Name:  "game_rejected_joins_total",
				Help:  "Rejected join attempts.",
				Type:  "counter",
				Value: 9,
				Labels: map[string]string{
					"reason": "full",
				},
			},
		}
	})
	h.ObserveTick(2 * time.Millisecond)

	body := scrapeMetrics(t, h)
	if !strings.HasPrefix(body, baseBody) {
		t.Fatalf("extra metrics did not preserve built-in prefix:\n%s", body)
	}
	samples := parseExposition(t, body)

	if got := labeledValue(t, samples, "game_persistence_write_errors_total", nil); got != 3 {
		t.Fatalf("write errors = %v, want 3", got)
	}
	if got := labeledValue(t, samples, "game_pending_save_retries", nil); got != 7 {
		t.Fatalf("pending retries = %v, want 7", got)
	}
	if got := labeledValue(t, samples, "game:anticheat:events_total", nil); got != 11 {
		t.Fatalf("anticheat events = %v, want 11", got)
	}
	if got := labeledValue(t, samples, "game_untyped_signal", nil); got != 1.5 {
		t.Fatalf("untyped signal = %v, want 1.5", got)
	}
	if got := labeledValue(t, samples, "game_unknown_type_fallback", nil); got != 2 {
		t.Fatalf("unknown type fallback = %v, want 2", got)
	}
	if got := labeledValue(t, samples, "game_rejected_joins_total", map[string]string{"reason": "full"}); got != 9 {
		t.Fatalf("rejected joins = %v, want 9", got)
	}
	if got := labeledValue(t, samples, "game_zone_players", map[string]string{"region": "eu", "zone": "town"}); got != 5 {
		t.Fatalf("zone eu/town = %v, want 5", got)
	}
	if got := labeledValue(t, samples, "game_zone_players", map[string]string{"region": "us", "zone": "dungeon"}); got != 12 {
		t.Fatalf("zone us/dungeon = %v, want 12", got)
	}

	// Verify single # HELP and # TYPE for grouped family across callbacks and sorted labels.
	if n := strings.Count(body, "# TYPE game_zone_players gauge\n"); n != 1 {
		t.Fatalf("expected exactly 1 TYPE line for game_zone_players, got %d:\n%s", n, body)
	}
	if n := strings.Count(body, "# HELP game_zone_players "); n != 1 {
		t.Fatalf("expected exactly 1 HELP line for game_zone_players, got %d:\n%s", n, body)
	}
	if strings.Contains(body, "# HELP game_pending_save_retries") {
		t.Fatalf("empty Help should omit # HELP line:\n%s", body)
	}
	if !strings.Contains(body, "# TYPE game_pending_save_retries gauge\n") {
		t.Fatalf("missing default gauge type:\n%s", body)
	}
	if !strings.Contains(body, "# TYPE game_unknown_type_fallback gauge\n") {
		t.Fatalf("unknown type should fall back to gauge:\n%s", body)
	}
	if !strings.Contains(body, "# TYPE game:anticheat:events_total counter\n") {
		t.Fatalf("uppercase COUNTER should normalize to counter:\n%s", body)
	}
	if !strings.Contains(body, "# TYPE game_untyped_signal untyped\n") {
		t.Fatalf("untyped should stay untyped:\n%s", body)
	}

	// Verify deterministic lexicographical family ordering and label ordering.
	extra := strings.TrimPrefix(body, baseBody)
	wantExtra := "" +
		"# HELP game:anticheat:events_total Anti-cheat events.\n" +
		"# TYPE game:anticheat:events_total counter\n" +
		"game:anticheat:events_total 11\n" +
		"# TYPE game_pending_save_retries gauge\n" +
		"game_pending_save_retries 7\n" +
		"# HELP game_persistence_write_errors_total Failed persistence writes.\n" +
		"# TYPE game_persistence_write_errors_total counter\n" +
		"game_persistence_write_errors_total 3\n" +
		"# HELP game_rejected_joins_total Rejected join attempts.\n" +
		"# TYPE game_rejected_joins_total counter\n" +
		"game_rejected_joins_total{reason=\"full\"} 9\n" +
		"# TYPE game_unknown_type_fallback gauge\n" +
		"game_unknown_type_fallback 2\n" +
		"# TYPE game_untyped_signal untyped\n" +
		"game_untyped_signal 1.5\n" +
		"# HELP game_zone_players Players currently in a zone.\n" +
		"# TYPE game_zone_players gauge\n" +
		"game_zone_players{region=\"eu\",zone=\"town\"} 5\n" +
		"game_zone_players{region=\"us\",zone=\"dungeon\"} 12\n"
	if extra != wantExtra {
		t.Fatalf("extra metrics mismatch:\ngot:\n%s\nwant:\n%s", extra, wantExtra)
	}
}

func TestExtraMetricsValidationEscapingAndEdgeCases(t *testing.T) {
	h := gameserver.NewHealthWith(nil, nil, gameserver.WithExtraMetrics(func() []gameserver.Metric {
		return []gameserver.Metric{
			// Invalid metric names: all rejected.
			{Name: "", Value: 1},
			{Name: "123_starts_with_digit", Value: 1},
			{Name: "has-hyphen", Value: 1},
			{Name: "has space", Value: 1},
			{Name: "has\nnewline", Value: 1},
			{Name: "has{brace}", Value: 1},
			{Name: "non_ascii_ü", Value: 1},
			// Built-in metric collisions: all rejected so TYPE headers never duplicate.
			{Name: "nsgo_server_peers", Help: "fake", Type: "counter", Value: 999},
			{Name: "nsgo_server_rooms", Value: 999},
			{Name: "nsgo_server_tick_duration_seconds", Value: 999},
			{Name: "nsgo_server_bytes_in_total", Value: 999},
			{Name: "nsgo_server_bytes_out_total", Value: 999},
			{Name: "nsgo_server_match_tick_seconds", Value: 999},
			{Name: "nsgo_server_match_tick_seconds_bucket", Value: 999},
			{Name: "nsgo_server_match_tick_seconds_sum", Value: 999},
			{Name: "nsgo_server_match_tick_seconds_count", Value: 999},
			{Name: "nsgo_server_match_overruns_total", Value: 999},
			{Name: "nsgo_server_match_missed_ticks_total", Value: 999},
			// Invalid label names: sample rejected, no orphaned family header.
			{Name: "game_dropped_family", Help: "Should not appear.", Labels: map[string]string{"": "x"}, Value: 1},
			{Name: "game_dropped_family", Labels: map[string]string{"1bad": "x"}, Value: 1},
			{Name: "game_dropped_family", Labels: map[string]string{"bad-label": "x"}, Value: 1},
			{Name: "game_dropped_family", Labels: map[string]string{"bad:label": "x"}, Value: 1},
			{Name: "game_dropped_family", Labels: map[string]string{"__reserved": "x"}, Value: 1},
			{Name: "game_dropped_family", Labels: map[string]string{"bad label": "x"}, Value: 1},
			// Escaping in Help and label values, plus special float values.
			{
				Name:   "game_escaped_total",
				Help:   "Line 1\r\nLine 2\\path\rLine 3",
				Type:   gameserver.MetricCounter,
				Value:  42,
				Labels: map[string]string{"k": "a\"b\\c\nd", "empty": ""},
			},
			// Duplicate (name, labels): first sample wins deterministically.
			{
				Name:   "game_dedup",
				Help:   "   \t\n  ",
				Value:  10,
				Labels: map[string]string{"id": "1"},
			},
			{
				Name:   "game_dedup",
				Help:   "Second sample supplies help and type.",
				Type:   gameserver.MetricCounter,
				Value:  20,
				Labels: map[string]string{"id": "1"},
			},
			// Special float values: NaN, +Inf, -Inf.
			{Name: "game_floats", Value: math.NaN(), Labels: map[string]string{"kind": "nan"}},
			{Name: "game_floats", Value: math.Inf(1), Labels: map[string]string{"kind": "pinf"}},
			{Name: "game_floats", Value: math.Inf(-1), Labels: map[string]string{"kind": "ninf"}},
		}
	}))

	// Nil receiver safety.
	var nilHealth *gameserver.Health
	nilHealth.AddExtraMetrics(func() []gameserver.Metric {
		return []gameserver.Metric{{Name: "should_not_panic", Value: 1}}
	})

	body := scrapeMetrics(t, h)
	samples := parseExposition(t, body)

	for _, forbidden := range []string{
		"123_starts_with_digit",
		"has-hyphen",
		"has space",
		"non_ascii",
		"game_dropped_family",
		"999",
	} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("unexpected token %q in output:\n%s", forbidden, body)
		}
	}
	if n := strings.Count(body, "# TYPE nsgo_server_peers "); n != 1 {
		t.Fatalf("built-in nsgo_server_peers TYPE duplicated (%d):\n%s", n, body)
	}
	if !strings.Contains(body, "# HELP game_escaped_total Line 1\\nLine 2\\\\path\\nLine 3\n") {
		t.Fatalf("HELP text not escaped properly:\n%s", body)
	}
	if got := labeledValue(t, samples, "game_escaped_total", map[string]string{"empty": "", "k": "a\"b\\c\nd"}); got != 42 {
		t.Fatalf("escaped metric = %v, want 42", got)
	}
	if len(samples["game_dedup"]) != 1 || samples["game_dedup"][0].value != 10 {
		t.Fatalf("dedup samples = %+v, want single sample with value 10", samples["game_dedup"])
	}
	if !strings.Contains(body, "# HELP game_dedup Second sample supplies help and type.\n# TYPE game_dedup counter\n") {
		t.Fatalf("dedup family did not inherit Help/Type:\n%s", body)
	}
	if got := labeledValue(t, samples, "game_floats", map[string]string{"kind": "nan"}); !math.IsNaN(got) {
		t.Fatalf("nan = %v, want NaN", got)
	}
	if got := labeledValue(t, samples, "game_floats", map[string]string{"kind": "pinf"}); !math.IsInf(got, 1) {
		t.Fatalf("pinf = %v, want +Inf", got)
	}
	if got := labeledValue(t, samples, "game_floats", map[string]string{"kind": "ninf"}); !math.IsInf(got, -1) {
		t.Fatalf("ninf = %v, want -Inf", got)
	}
}

func TestExtraMetricsDeterministicAndConcurrent(t *testing.T) {
	var counter atomic.Int64
	h := gameserver.NewHealthWith(nil, nil, gameserver.WithExtraMetrics(func() []gameserver.Metric {
		v := counter.Add(1)
		return []gameserver.Metric{
			{Name: "game_z", Value: float64(v), Labels: map[string]string{"b": "2", "a": "1"}},
			{Name: "game_a", Value: 1, Labels: map[string]string{"k": "z"}},
			{Name: "game_a", Value: 2, Labels: map[string]string{"k": "a"}},
		}
	}))
	// Callback that re-enters Health under h.mu (ObserveMatchTick) to verify no lock-order deadlock.
	h.AddExtraMetrics(func() []gameserver.Metric {
		h.ObserveMatchTick("reentrant", time.Millisecond)
		return []gameserver.Metric{{Name: "game_reentrant_total", Type: gameserver.MetricCounter, Value: 1}}
	})

	// Repeated scrapes with fixed values are byte-identical regardless of map iteration order.
	fixed := gameserver.NewHealthWith(nil, nil, gameserver.WithExtraMetrics(func() []gameserver.Metric {
		return []gameserver.Metric{
			{Name: "game_zones", Value: 3, Labels: map[string]string{"z": "1", "m": "2", "a": "3"}},
			{Name: "game_zones", Value: 1, Labels: map[string]string{"z": "0", "m": "0", "a": "0"}},
			{Name: "game_alpha", Value: 5},
		}
	}))
	first := scrapeMetrics(t, fixed)
	parseExposition(t, first)
	for range 20 {
		if got := scrapeMetrics(t, fixed); got != first {
			t.Fatalf("non-deterministic output across scrapes:\nfirst:\n%s\ngot:\n%s", first, got)
		}
	}

	// Concurrent scrapes, registrations and match observations under -race.
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := range 25 {
				if j == 5 {
					name := fmt.Sprintf("game_worker_%d_total", id)
					h.AddExtraMetrics(func() []gameserver.Metric {
						return []gameserver.Metric{{Name: name, Type: gameserver.MetricCounter, Value: 1}}
					})
				}
				h.ObserveMatchTick("arena", time.Millisecond)
				body := scrapeMetrics(t, h)
				parseExposition(t, body)
			}
		}(i)
	}
	wg.Wait()
}

// sample is one parsed exposition line.
type sample struct {
	name   string
	labels map[string]string
	value  float64
}

// parseExposition parses body as the Prometheus text exposition format,
// strictly: every line is a HELP or TYPE comment naming a valid metric or a
// sample with a parseable value and well-formed, escaped labels; every sample
// belongs to a TYPE'd family; histogram buckets are cumulative per label set
// and their +Inf bucket equals the family's count.
func parseExposition(t *testing.T, body string) map[string][]sample {
	t.Helper()
	if !strings.HasSuffix(body, "\n") {
		t.Fatal("output does not end with a newline")
	}
	types := map[string]string{}
	samples := map[string][]sample{}
	for _, line := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
		if line == "" {
			t.Fatal("empty line in output")
		}
		if strings.HasPrefix(line, "# ") {
			fields := strings.SplitN(line, " ", 4)
			if len(fields) < 4 || (fields[1] != "HELP" && fields[1] != "TYPE") {
				t.Fatalf("malformed comment line %q", line)
			}
			if !validMetricName(fields[2]) {
				t.Fatalf("invalid metric name in %q", line)
			}
			if fields[1] == "TYPE" {
				switch fields[3] {
				case "counter", "gauge", "histogram", "summary", "untyped":
				default:
					t.Fatalf("unknown metric type in %q", line)
				}
				types[fields[2]] = fields[3]
			}
			continue
		}
		s := parseSample(t, line)
		base := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(s.name, "_bucket"), "_sum"), "_count")
		if _, ok := types[s.name]; !ok {
			if _, ok := types[base]; !ok {
				t.Fatalf("sample %q has no TYPE", s.name)
			}
		}
		samples[s.name] = append(samples[s.name], s)
	}
	for name, typ := range types {
		if typ == "histogram" {
			checkHistogram(t, samples, name)
		}
	}
	return samples
}

// checkHistogram verifies one histogram family's buckets, sum and count.
func checkHistogram(t *testing.T, samples map[string][]sample, name string) {
	t.Helper()
	groups := map[string][]sample{}
	for _, s := range samples[name+"_bucket"] {
		if _, ok := s.labels["le"]; !ok {
			t.Fatalf("%s bucket without le: %v", name, s.labels)
		}
		key := labelSetKey(s.labels, "le")
		groups[key] = append(groups[key], s)
	}
	for _, bs := range groups {
		slices.SortFunc(bs, func(a, b sample) int {
			return compareLE(a.labels["le"], b.labels["le"])
		})
		var prev float64
		for _, s := range bs {
			if !(s.value >= prev) {
				t.Fatalf("%s buckets are not cumulative", name)
			}
			prev = s.value
		}
		last := bs[len(bs)-1]
		if last.labels["le"] != "+Inf" {
			t.Fatalf("%s has no +Inf bucket", name)
		}
		labels := maps.Clone(last.labels)
		delete(labels, "le")
		if got := labeledValue(t, samples, name+"_count", labels); got != last.value {
			t.Fatalf("%s_count = %v, +Inf bucket = %v", name, got, last.value)
		}
		labeledValue(t, samples, name+"_sum", labels)
	}
}

// labelSetKey renders a label set, minus drop, for grouping.
func labelSetKey(labels map[string]string, drop string) string {
	pairs := make([]string, 0, len(labels))
	for k, v := range labels {
		if k != drop {
			pairs = append(pairs, k+"="+v)
		}
	}
	slices.Sort(pairs)
	return strings.Join(pairs, ",")
}

// compareLE orders bucket bounds numerically, +Inf last.
func compareLE(a, b string) int {
	fa, fb := leValue(a), leValue(b)
	switch {
	case fa < fb:
		return -1
	case fa > fb:
		return 1
	}
	return 0
}

func leValue(le string) float64 {
	if le == "+Inf" {
		return math.Inf(1)
	}
	v, err := strconv.ParseFloat(le, 64)
	if err != nil {
		return math.NaN()
	}
	return v
}

// parseSample parses one sample line: a metric name, optional labels and a
// value.
func parseSample(t *testing.T, line string) sample {
	t.Helper()
	var s sample
	i := strings.IndexAny(line, "{ ")
	if i < 0 {
		t.Fatalf("malformed sample %q", line)
	}
	s.name = line[:i]
	rest := line[i:]
	if !validMetricName(s.name) {
		t.Fatalf("invalid metric name in %q", line)
	}
	if strings.HasPrefix(rest, "{") {
		end := closingBrace(t, rest)
		s.labels = parseLabels(t, rest[1:end])
		rest = rest[end+1:]
	}
	if !strings.HasPrefix(rest, " ") || strings.TrimSpace(rest) == "" {
		t.Fatalf("sample %q has no value", line)
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(rest), 64)
	if err != nil {
		t.Fatalf("bad value in %q: %v", line, err)
	}
	s.value = v
	return s
}

// closingBrace finds the } that ends the label set at the start of s,
// skipping quoted, escaped characters.
func closingBrace(t *testing.T, s string) int {
	t.Helper()
	quoted, escaped := false, false
	for i := 1; i < len(s); i++ {
		switch c := s[i]; {
		case escaped:
			escaped = false
		case quoted && c == '\\':
			escaped = true
		case c == '"':
			quoted = !quoted
		case c == '}' && !quoted:
			return i
		}
	}
	t.Fatalf("unterminated label set in %q", s)
	return -1
}

// parseLabels parses k="v" pairs, allowing any character inside quotes and
// accepting only the \\, \" and \n escapes.
func parseLabels(t *testing.T, s string) map[string]string {
	t.Helper()
	labels := map[string]string{}
	for s != "" {
		i := strings.IndexByte(s, '=')
		if i < 1 || !validLabelName(s[:i]) || i+1 >= len(s) || s[i+1] != '"' {
			t.Fatalf("malformed label in %q", s)
		}
		name, rest := s[:i], s[i+2:]
		var value strings.Builder
		for {
			j := strings.IndexAny(rest, `"\`)
			if j < 0 {
				t.Fatalf("unterminated label value in %q", s)
			}
			value.WriteString(rest[:j])
			if rest[j] == '"' {
				rest = rest[j+1:]
				break
			}
			if j+1 >= len(rest) {
				t.Fatalf("unterminated escape in %q", s)
			}
			switch rest[j+1] {
			case '\\':
				value.WriteByte('\\')
			case '"':
				value.WriteByte('"')
			case 'n':
				value.WriteByte('\n')
			default:
				t.Fatalf("invalid escape \\%c in %q", rest[j+1], s)
			}
			rest = rest[j+2:]
		}
		labels[name] = value.String()
		if rest == "" {
			break
		}
		if !strings.HasPrefix(rest, ",") {
			t.Fatalf("missing comma after label in %q", s)
		}
		s = rest[1:]
	}
	return labels
}

func validMetricName(s string) bool {
	if s == "" || !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ_:", rune(s[0])) {
		return false
	}
	return strings.IndexFunc(s[1:], func(r rune) bool {
		return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_:", r)
	}) < 0
}

func validLabelName(s string) bool {
	if s == "" || !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ_", rune(s[0])) {
		return false
	}
	return strings.IndexFunc(s[1:], func(r rune) bool {
		return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_", r)
	}) < 0
}

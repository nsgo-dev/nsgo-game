package loadtest_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver/loadtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestRampUpSchedule(t *testing.T) {
	if got := loadtest.RampUpSchedule(0, 5*time.Second); got != nil {
		t.Fatalf("0 clients = %v, want nil", got)
	}
	if got := loadtest.RampUpSchedule(-2, 5*time.Second); got != nil {
		t.Fatalf("-2 clients = %v, want nil", got)
	}
	if got := loadtest.RampUpSchedule(1, 5*time.Second); !slices.Equal(got, []time.Duration{0}) {
		t.Fatalf("1 client = %v, want [0s]", got)
	}
	if got := loadtest.RampUpSchedule(4, 0); !slices.Equal(got, []time.Duration{0, 0, 0, 0}) {
		t.Fatalf("0 rampUp = %v, want all zeros", got)
	}
	want := []time.Duration{0, time.Second, 2 * time.Second, 3 * time.Second}
	if got := loadtest.RampUpSchedule(4, 3*time.Second); !slices.Equal(got, want) {
		t.Fatalf("4 clients over 3s = %v, want %v", got, want)
	}

	// Non-divisible rampUp stays monotonically non-decreasing from 0 to rampUp.
	sched := loadtest.RampUpSchedule(16, 10*time.Second)
	if len(sched) != 16 {
		t.Fatalf("len = %d, want 16", len(sched))
	}
	if sched[0] != 0 || sched[15] != 10*time.Second {
		t.Fatalf("endpoints = (%s, %s), want (0s, 10s)", sched[0], sched[15])
	}
	for i := 1; i < len(sched); i++ {
		if sched[i] < sched[i-1] {
			t.Fatalf("schedule not monotonic at %d: %s < %s", i, sched[i], sched[i-1])
		}
	}
}

func TestComputeLatencySummary(t *testing.T) {
	if got := loadtest.ComputeLatencySummary(nil); got != (loadtest.LatencySummary{}) {
		t.Fatalf("empty summary = %+v, want zero", got)
	}

	single := loadtest.ComputeLatencySummary([]time.Duration{7 * time.Millisecond})
	if single.Count != 1 || single.Min != 7*time.Millisecond || single.P50 != 7*time.Millisecond || single.P95 != 7*time.Millisecond || single.P99 != 7*time.Millisecond || single.Max != 7*time.Millisecond {
		t.Fatalf("single summary = %+v", single)
	}

	// 1..100 ms in reverse order so sorting and non-mutation are both verified.
	samples := make([]time.Duration, 100)
	for i := range samples {
		samples[i] = time.Duration(100-i) * time.Millisecond
	}
	orig := slices.Clone(samples)
	got := loadtest.ComputeLatencySummary(samples)
	if !slices.Equal(samples, orig) {
		t.Fatal("ComputeLatencySummary mutated its input slice")
	}
	if got.Count != 100 ||
		got.Min != 1*time.Millisecond ||
		got.P50 != 50*time.Millisecond ||
		got.P95 != 95*time.Millisecond ||
		got.P99 != 99*time.Millisecond ||
		got.Max != 100*time.Millisecond {
		t.Fatalf("1..100ms summary = %+v", got)
	}
	if !(got.Min <= got.P50 && got.P50 <= got.P95 && got.P95 <= got.P99 && got.P99 <= got.Max) {
		t.Fatalf("percentiles not ordered: %+v", got)
	}
}

func TestReportStabilityAndDeterminism(t *testing.T) {
	repA := loadtest.Report{
		Version:  loadtest.ReportVersion,
		Target:   "ws://127.0.0.1:8443/game",
		Script:   "arena",
		Clients:  loadtest.ClientCounts{Configured: 16, Connected: 14, Rejected: 2},
		RampUp:   500 * time.Millisecond,
		Duration: 2 * time.Second,
		Handshake: loadtest.LatencySummary{
			Count: 14, Min: time.Millisecond, P50: 2 * time.Millisecond, P95: 4 * time.Millisecond, P99: 5 * time.Millisecond, Max: 5 * time.Millisecond,
		},
		RTT: loadtest.LatencySummary{
			Count: 100, Min: 500 * time.Microsecond, P50: time.Millisecond, P95: 3 * time.Millisecond, P99: 4 * time.Millisecond, Max: 4 * time.Millisecond,
		},
		Channels: []loadtest.ChannelStats{
			{Channel: "unreliable", Sent: 200, Received: 198, Lost: 2, BytesSent: 1400, BytesReceived: 1386},
			{Channel: "reliable-ordered", Sent: 14, Received: 14, BytesSent: 112, BytesReceived: 182},
		},
		Rejects: []loadtest.RejectCount{
			{Reason: "server full", Count: 1},
			{Reason: "invalid token: bad secret", Count: 1},
		},
		ServerMetrics: &loadtest.ServerMetricsReport{
			URL: "http://127.0.0.1:8081/metrics",
			Samples: []loadtest.ServerMetricsSample{
				{
					Elapsed: 2 * time.Second,
					Peers:   14,
					Rooms:   4,
					Matches: []loadtest.MatchMetricsSample{
						{Match: "room-2", TickCount: 120, Overruns: 1, MissedTicks: 1},
						{Match: "room-1", TickCount: 120, Overruns: 0, MissedTicks: 0},
					},
				},
			},
		},
	}

	// Same report with every slice in reverse order must marshal to identical bytes.
	repB := repA
	repB.Channels = []loadtest.ChannelStats{repA.Channels[1], repA.Channels[0]}
	repB.Rejects = []loadtest.RejectCount{repA.Rejects[1], repA.Rejects[0]}
	sm := *repA.ServerMetrics
	sm.Samples = []loadtest.ServerMetricsSample{repA.ServerMetrics.Samples[0]}
	sm.Samples[0].Matches = []loadtest.MatchMetricsSample{
		repA.ServerMetrics.Samples[0].Matches[1],
		repA.ServerMetrics.Samples[0].Matches[0],
	}
	repB.ServerMetrics = &sm

	dataA, err := repA.Marshal()
	if err != nil {
		t.Fatalf("repA.Marshal: %v", err)
	}
	dataB, err := repB.Marshal()
	if err != nil {
		t.Fatalf("repB.Marshal: %v", err)
	}
	if !bytes.Equal(dataA, dataB) {
		t.Fatalf("reports with shuffled slices marshaled differently:\nA:\n%s\nB:\n%s", dataA, dataB)
	}

	parsed, err := loadtest.ParseReport(dataA)
	if err != nil {
		t.Fatalf("ParseReport: %v", err)
	}
	again, err := parsed.Marshal()
	if err != nil {
		t.Fatalf("parsed.Marshal: %v", err)
	}
	if !bytes.Equal(dataA, again) {
		t.Fatalf("round-trip changed bytes:\nbefore:\n%s\nafter:\n%s", dataA, again)
	}
	if summary := parsed.Summary(); !strings.Contains(summary, "14/16 connected") {
		t.Fatalf("unexpected Summary(): %s", summary)
	}
}

func TestConfigValidationRefusesBadInputs(t *testing.T) {
	cases := map[string]string{
		"empty":             "",
		"missing version":   "target: ws://127.0.0.1:8443/game\nclients: 1\nduration: 1s\nscript: a\n",
		"future version":    "version: 2\ntarget: ws://127.0.0.1:8443/game\nclients: 1\nduration: 1s\nscript: a\n",
		"bad scheme":        "version: 1\ntarget: http://127.0.0.1:8443\nclients: 1\nduration: 1s\nscript: a\n",
		"udp no port":       "version: 1\ntarget: udp://127.0.0.1\nclients: 1\nduration: 1s\nscript: a\n",
		"udp bad port":      "version: 1\ntarget: udp://127.0.0.1:99999\nclients: 1\nduration: 1s\nscript: a\n",
		"ws with udp key":   "version: 1\ntarget: ws://127.0.0.1:8443\nudpPublicKey: " + strings.Repeat("aa", 32) + "\nclients: 1\nduration: 1s\nscript: a\n",
		"bad udp key":       "version: 1\ntarget: udp://127.0.0.1:8444\nudpPublicKey: nothex\nclients: 1\nduration: 1s\nscript: a\n",
		"zero clients":      "version: 1\ntarget: ws://127.0.0.1:8443\nclients: 0\nduration: 1s\nscript: a\n",
		"negative rampUp":   "version: 1\ntarget: ws://127.0.0.1:8443\nclients: 1\nrampUp: -1s\nduration: 1s\nscript: a\n",
		"zero duration":     "version: 1\ntarget: ws://127.0.0.1:8443\nclients: 1\nduration: 0s\nscript: a\n",
		"negative step":     "version: 1\ntarget: ws://127.0.0.1:8443\nclients: 1\nduration: 1s\nstepInterval: -1ms\nscript: a\n",
		"empty script":      "version: 1\ntarget: ws://127.0.0.1:8443\nclients: 1\nduration: 1s\nscript: \"\"\n",
		"bad metricsURL":    "version: 1\ntarget: ws://127.0.0.1:8443\nclients: 1\nduration: 1s\nscript: a\nmetricsURL: ws://127.0.0.1:8081/metrics\n",
		"negative metrics":  "version: 1\ntarget: ws://127.0.0.1:8443\nclients: 1\nduration: 1s\nscript: a\nmetricsInterval: -1s\n",
		"unknown field":     "version: 1\ntarget: ws://127.0.0.1:8443\nclients: 1\nduration: 1s\nscript: a\nbogus: 1\n",
		"trailing document": "version: 1\ntarget: ws://127.0.0.1:8443\nclients: 1\nduration: 1s\nscript: a\n---\nversion: 1\n",
	}
	for name, src := range cases {
		if _, err := loadtest.Load([]byte(src)); err == nil {
			t.Errorf("%s: Load unexpectedly succeeded", name)
		}
	}
}

func TestParseMetrics(t *testing.T) {
	health := gameserver.NewHealth(func() bool { return true }, func() gameserver.Metrics {
		return gameserver.Metrics{
			Peers:    16,
			Rooms:    4,
			BytesIn:  4096,
			BytesOut: 8192,
		}
	})
	health.ObserveTick(750 * time.Microsecond)
	for range 95 {
		health.ObserveMatchTick("room-1", 400*time.Microsecond)
	}
	for range 5 {
		health.ObserveMatchTick("room-1", 3*time.Millisecond)
	}
	health.OnOverrun(nil)(&gameserver.Match{Name: "room-1"}, 2*time.Millisecond, 2)

	guard := &gameserver.Guard{
		Limits: gameserver.Limits{PacketsPerSecond: 100, MaxMessageSize: 100},
	}
	guard.Check(1, netplay.Packet{From: 1, Channel: netplay.ChannelUnreliable, Payload: make([]byte, 32)})
	health.AddCollector(gameserver.GuardCollector(guard))

	rec := httptest.NewRecorder()
	health.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	liveSample, err := loadtest.ParseMetrics(rec.Body)
	if err != nil {
		t.Fatalf("ParseMetrics(live Health): %v", err)
	}
	if liveSample.Peers != 16 || liveSample.Rooms != 4 || liveSample.GuardPackets != 1 || liveSample.GuardBytes != 32 {
		t.Fatalf("liveSample = %+v", liveSample)
	}
	if len(liveSample.Matches) != 1 || liveSample.Matches[0].TickCount != 100 || liveSample.Matches[0].Overruns != 1 || liveSample.Matches[0].MissedTicks != 2 {
		t.Fatalf("liveSample.Matches = %+v", liveSample.Matches)
	}

	sample, err := loadtest.ParseMetrics(strings.NewReader(`# HELP nsgo_server_peers Peers connected to this server.
# TYPE nsgo_server_peers gauge
nsgo_server_peers 16
nsgo_server_rooms 4
nsgo_server_tick_duration_seconds 0.00075
nsgo_server_bytes_in_total 4096
nsgo_server_bytes_out_total 8192
nsgo_server_match_tick_seconds_bucket{le="0.0005",match="room-1"} 95
nsgo_server_match_tick_seconds_bucket{le="0.001",match="room-1"} 95
nsgo_server_match_tick_seconds_bucket{le="0.002",match="room-1"} 95
nsgo_server_match_tick_seconds_bucket{le="0.005",match="room-1"} 100
nsgo_server_match_tick_seconds_bucket{le="+Inf",match="room-1"} 100
nsgo_server_match_tick_seconds_sum{match="room-1"} 0.053
nsgo_server_match_tick_seconds_count{match="room-1"} 100
nsgo_server_match_overruns_total{match="room-1"} 1
nsgo_server_match_missed_ticks_total{match="room-1"} 2
nsgo_server_guard_packets_total 656
nsgo_server_guard_bytes_total 4096
nsgo_server_guard_dropped_total 3
nsgo_server_guard_violations_total 1
nsgo_net_inbox_unreliable_dropped_total{transport="ws"} 2
nsgo_net_inbox_unreliable_dropped_total{transport="udp"} 5
nsgo_net_inbox_reliable_refused_total{transport="ws"} 1
nsgo_net_inbox_reliable_warnings_total{transport="ws"} 4
`))
	if err != nil {
		t.Fatalf("ParseMetrics: %v", err)
	}
	if sample.Peers != 16 || sample.Rooms != 4 || sample.TickDuration != 750*time.Microsecond {
		t.Fatalf("basic fields = %+v", sample)
	}
	if sample.BytesIn != 4096 || sample.BytesOut != 8192 {
		t.Fatalf("bytes = (%d, %d)", sample.BytesIn, sample.BytesOut)
	}
	if sample.GuardPackets != 656 || sample.GuardDropped != 3 || sample.GuardViolations != 1 {
		t.Fatalf("guard = %+v", sample)
	}
	if sample.InboxUnreliableDropped != 7 || sample.InboxReliableRefused != 1 || sample.InboxReliableWarnings != 4 {
		t.Fatalf("inbox = %+v", sample)
	}
	if len(sample.Matches) != 1 || sample.Matches[0].Match != "room-1" {
		t.Fatalf("matches = %+v", sample.Matches)
	}
	m := sample.Matches[0]
	if m.TickCount != 100 || m.Overruns != 1 || m.MissedTicks != 2 {
		t.Fatalf("match counters = %+v", m)
	}
	if m.TickMean != 530*time.Microsecond {
		t.Fatalf("TickMean = %s, want 530µs", m.TickMean)
	}
	if m.TickP95 != 500*time.Microsecond {
		t.Fatalf("TickP95 = %s, want 500µs", m.TickP95)
	}
	if m.TickP99 <= 2*time.Millisecond || m.TickP99 > 5*time.Millisecond {
		t.Fatalf("TickP99 = %s, want in (2ms, 5ms]", m.TickP99)
	}
}

func TestRunWithCustomDialRejectsAndLoss(t *testing.T) {
	cfg := loadtest.Config{
		Version:      loadtest.ConfigVersion,
		Target:       "ws://127.0.0.1:8443/game",
		Clients:      4,
		RampUp:       20 * time.Millisecond,
		Duration:     60 * time.Millisecond,
		StepInterval: 15 * time.Millisecond,
		Script:       "ping",
	}
	scripts := map[string]func(int) loadtest.Client{
		"ping": func(i int) loadtest.Client {
			return loadtest.ClientFunc(func(_ context.Context, tx netplay.Transport, _ time.Time) error {
				if err := tx.Send(1, netplay.ChannelUnreliable, []byte("ping")); err != nil {
					return err
				}
				loadtest.RecordRTT(tx, time.Duration(i+1)*time.Millisecond)
				loadtest.RecordLoss(tx, netplay.ChannelUnreliable, 1)
				return nil
			})
		},
	}

	rep, err := loadtest.RunWith(context.Background(), cfg, scripts, loadtest.Options{
		Token: func(i int) []byte {
			if i == 0 {
				return []byte("bad")
			}
			return []byte("good")
		},
		Dial: func(_ context.Context, botIndex int, _ string, opts netplay.DialOptions) (netplay.Transport, error) {
			if string(opts.Token) == "bad" {
				return nil, &netplay.RejectError{Code: netplay.RejectInvalidToken, Reason: "bad token"}
			}
			if botIndex == 1 {
				return nil, errors.New("connection refused")
			}
			hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
			_ = hub.AddPeer(1)
			return hub.AddPeer(netplay.PeerID(botIndex + 2)), nil
		},
	})
	if err != nil {
		t.Fatalf("RunWith: %v", err)
	}
	if rep.Clients.Configured != 4 || rep.Clients.Connected != 2 || rep.Clients.Rejected != 1 || rep.Clients.DialErrors != 1 || rep.Clients.Disconnects != 0 {
		t.Fatalf("clients = %+v", rep.Clients)
	}
	if len(rep.Rejects) != 1 || rep.Rejects[0].Reason != "invalid token: bad token" || rep.Rejects[0].Count != 1 {
		t.Fatalf("rejects = %+v", rep.Rejects)
	}
	if rep.RTT.Count == 0 || rep.RTT.Min != 3*time.Millisecond || rep.RTT.Max != 4*time.Millisecond {
		t.Fatalf("rtt = %+v, want samples in [3ms, 4ms]", rep.RTT)
	}
	if len(rep.Channels) != 1 || rep.Channels[0].Channel != "unreliable" || rep.Channels[0].Sent == 0 || rep.Channels[0].Lost == 0 {
		t.Fatalf("channels = %+v", rep.Channels)
	}
}

// TestRunWithAccountsForEveryConfiguredClient checks that a run the caller did not cancel classifies every configured bot as connected, rejected or a dial error, even when the scenario window would end right as a bot leaves ramp-up or while its dial is pending.
func TestRunWithAccountsForEveryConfiguredClient(t *testing.T) {
	scripts := map[string]func(int) loadtest.Client{
		"noop": func(int) loadtest.Client {
			return loadtest.ClientFunc(func(context.Context, netplay.Transport, time.Time) error { return nil })
		},
	}
	loopback := func(botIndex int) netplay.Transport {
		hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
		_ = hub.AddPeer(1)
		return hub.AddPeer(netplay.PeerID(botIndex + 2))
	}

	t.Run("last bot starts at the end of ramp-up", func(t *testing.T) {
		// The last bot's start offset equals RampUp, and Duration is a single nanosecond, so a window fixed at RampUp+Duration from the run's start would expire at the same moment the bot's ramp-up timer fires.
		cfg := loadtest.Config{
			Version:      loadtest.ConfigVersion,
			Target:       "ws://127.0.0.1:8443/game",
			Clients:      3,
			RampUp:       10 * time.Millisecond,
			Duration:     time.Nanosecond,
			StepInterval: time.Millisecond,
			Script:       "noop",
		}
		rep, err := loadtest.RunWith(context.Background(), cfg, scripts, loadtest.Options{
			Dial: func(_ context.Context, botIndex int, _ string, _ netplay.DialOptions) (netplay.Transport, error) {
				return loopback(botIndex), nil
			},
		})
		if err != nil {
			t.Fatalf("RunWith: %v", err)
		}
		if want := (loadtest.ClientCounts{Configured: 3, Connected: 3}); rep.Clients != want {
			t.Fatalf("clients = %+v, want %+v", rep.Clients, want)
		}
	})

	t.Run("dial still pending when the window ends", func(t *testing.T) {
		cfg := loadtest.Config{
			Version:      loadtest.ConfigVersion,
			Target:       "ws://127.0.0.1:8443/game",
			Clients:      2,
			Duration:     20 * time.Millisecond,
			StepInterval: 5 * time.Millisecond,
			Script:       "noop",
		}
		rep, err := loadtest.RunWith(context.Background(), cfg, scripts, loadtest.Options{
			Dial: func(ctx context.Context, botIndex int, _ string, _ netplay.DialOptions) (netplay.Transport, error) {
				if botIndex == 1 {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return loopback(botIndex), nil
			},
		})
		if err != nil {
			t.Fatalf("RunWith: %v", err)
		}
		if want := (loadtest.ClientCounts{Configured: 2, Connected: 1, DialErrors: 1}); rep.Clients != want {
			t.Fatalf("clients = %+v, want %+v", rep.Clients, want)
		}
	})
}

func TestParseMetricsEdgeCasesAndReportValidation(t *testing.T) {
	// Malformed Prometheus inputs: negative gauges, NaN/-Inf bucket bounds, non-monotonic counts.
	sample, err := loadtest.ParseMetrics(strings.NewReader(`
nsgo_server_peers -3
nsgo_server_rooms -1
nsgo_server_match_tick_seconds_bucket{le = "NaN", match = "room-1"} 10
nsgo_server_match_tick_seconds_bucket{le="-Inf",match="room-1"} 5
nsgo_server_match_tick_seconds_bucket{le="0.001",match="room-1"} 80
nsgo_server_match_tick_seconds_bucket{le="0.002",match="room-1"} 50
nsgo_server_match_tick_seconds_bucket{le="0.005",match="room-1"} 100
nsgo_server_match_tick_seconds_bucket{le="+Inf",match="room-1"} 100
nsgo_server_match_tick_seconds_sum{match="room-1"} 0.1
nsgo_server_match_tick_seconds_count{match="room-1"} 100
`))
	if err != nil {
		t.Fatalf("ParseMetrics: %v", err)
	}
	if sample.Peers != 0 || sample.Rooms != 0 {
		t.Fatalf("negative gauges not clamped: peers=%d rooms=%d", sample.Peers, sample.Rooms)
	}
	rep := loadtest.Report{
		Version:  loadtest.ReportVersion,
		Target:   "ws://127.0.0.1:8443/game",
		Script:   "ping",
		Duration: time.Second,
		ServerMetrics: &loadtest.ServerMetricsReport{
			URL:     "http://127.0.0.1:8081/metrics",
			Samples: []loadtest.ServerMetricsSample{sample},
		},
	}
	if err := rep.Validate(); err != nil {
		t.Fatalf("Report.Validate on clamped sample: %v", err)
	}

	// Negative match tick durations must be rejected by Report.Validate.
	bad := rep
	badSM := *rep.ServerMetrics
	badSM.Samples = []loadtest.ServerMetricsSample{{
		Matches: []loadtest.MatchMetricsSample{{Match: "room-1", TickP95: -time.Millisecond}},
	}}
	bad.ServerMetrics = &badSM
	if err := bad.Validate(); err == nil {
		t.Fatal("expected Validate to reject negative match TickP95")
	}
}

func TestRunWithCancelsPromptlyDuringBlockedMetricsScrape(t *testing.T) {
	scrapeStarted := make(chan struct{}, 1)
	metricsSrv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case scrapeStarted <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer metricsSrv.Close()

	cfg := loadtest.Config{
		Version:         loadtest.ConfigVersion,
		Target:          "ws://127.0.0.1:8443/game",
		Clients:         1,
		Duration:        5 * time.Second,
		StepInterval:    20 * time.Millisecond,
		Script:          "noop",
		MetricsURL:      metricsSrv.URL + "/metrics",
		MetricsInterval: 10 * time.Millisecond,
	}
	scripts := map[string]func(int) loadtest.Client{
		"noop": func(int) loadtest.Client {
			return loadtest.ClientFunc(func(context.Context, netplay.Transport, time.Time) error { return nil })
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-scrapeStarted
		cancel()
	}()

	start := time.Now()
	_, err := loadtest.RunWith(ctx, cfg, scripts, loadtest.Options{
		Dial: func(_ context.Context, _ int, _ string, _ netplay.DialOptions) (netplay.Transport, error) {
			hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
			return hub.AddPeer(2), nil
		},
	})
	if err != nil {
		t.Fatalf("RunWith: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("RunWith took %s after cancel during blocked scrape, want < 2s", elapsed)
	}
}

func TestRunCLIRejectsNegativeFlags(t *testing.T) {
	var stdout, stderr bytes.Buffer
	for _, args := range [][]string{
		{"-clients", "-1", "testdata/sample.loadtest.yaml"},
		{"-duration", "-1s", "testdata/sample.loadtest.yaml"},
	} {
		err := loadtest.RunCLI(context.Background(), args, map[string]func(int) loadtest.Client{}, loadtest.Options{}, &stdout, &stderr)
		if err == nil {
			t.Errorf("RunCLI(%v) unexpectedly succeeded", args)
		}
	}
}

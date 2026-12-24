package gameserver_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

type stubHostTransport struct {
	mu      sync.Mutex
	events  []netplay.PeerEvent
	packets []netplay.Packet
}

func (s *stubHostTransport) Send(netplay.PeerID, netplay.Channel, []byte) error { return nil }
func (s *stubHostTransport) Recv() (netplay.Packet, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.packets) == 0 {
		return netplay.Packet{}, false
	}
	p := s.packets[0]
	s.packets = s.packets[1:]
	return p, true
}
func (s *stubHostTransport) LocalID() netplay.PeerID { return 0 }
func (s *stubHostTransport) Peers() []netplay.PeerID { return nil }
func (s *stubHostTransport) Close() error            { return nil }
func (s *stubHostTransport) NextEvent() (netplay.PeerEvent, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.events) == 0 {
		return netplay.PeerEvent{}, false
	}
	ev := s.events[0]
	s.events = s.events[1:]
	return ev, true
}
func (s *stubHostTransport) Kick(netplay.PeerID, string) error { return nil }

func TestHostHealthReadinessAndAutoMetrics(t *testing.T) {
	var clockMu sync.Mutex
	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	runner := &gameserver.Runner{}
	host := &gameserver.Host{
		Name:      "ws",
		Transport: &stubHostTransport{},
		Rooms:     gameserver.NewRooms(),
		Runner:    runner,
		Step:      time.Millisecond,
		Now:       getNow,
	}

	// Wire both WithHostReadiness AND Runner.Health to confirm deduplication:
	// /metrics must emit one sample per series for host="ws".
	health := gameserver.NewHealthWith(nil, nil, gameserver.WithHostReadiness(host, time.Second))
	runner.Health = health

	// Before Host.Run starts: /readyz is 503, /healthz is 200, running gauge is 0.
	if got := probeStatus(health, "/readyz"); got != http.StatusServiceUnavailable {
		t.Fatalf("/readyz before Run = %d, want 503", got)
	}
	if got := probeStatus(health, "/healthz"); got != http.StatusOK {
		t.Fatalf("/healthz before Run = %d, want 200", got)
	}
	samples := parseExposition(t, scrapeMetrics(t, health))
	if got := labeledValue(t, samples, "nsgo_server_host_running", map[string]string{"host": "ws"}); got != 0 {
		t.Fatalf("nsgo_server_host_running before Run = %v, want 0", got)
	}
	if got := labeledValue(t, samples, "nsgo_server_host_last_drain_timestamp_seconds", map[string]string{"host": "ws"}); got != 0 {
		t.Fatalf("last_drain before Run = %v, want 0", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- host.Run(ctx) }()

	waitUntil(t, func() bool { return host.Alive(time.Second) }, "host never became alive")
	if got := probeStatus(health, "/readyz"); got != http.StatusOK {
		t.Fatalf("/readyz while healthy = %d, want 200", got)
	}
	samples = parseExposition(t, scrapeMetrics(t, health))
	if len(samples["nsgo_server_host_running"]) != 1 {
		t.Fatalf("expected 1 host_running sample (deduplicated), got %d", len(samples["nsgo_server_host_running"]))
	}
	if got := labeledValue(t, samples, "nsgo_server_host_running", map[string]string{"host": "ws"}); got != 1 {
		t.Fatalf("nsgo_server_host_running while running = %v, want 1", got)
	}
	if got := labeledValue(t, samples, "nsgo_server_host_drains_total", map[string]string{"host": "ws"}); !(got >= 1) {
		t.Fatalf("nsgo_server_host_drains_total = %v, want >= 1", got)
	}
	if got := labeledValue(t, samples, "nsgo_server_host_last_drain_timestamp_seconds", map[string]string{"host": "ws"}); got != float64(now.Unix()) {
		t.Fatalf("last_drain_timestamp = %v, want %v", got, float64(now.Unix()))
	}

	// Stall the Host loop and advance clock past maxAge: /readyz must flip to 503
	// without blocking, while /healthz stays 200 and /metrics remains scrapeable.
	stalled := make(chan struct{})
	release := make(chan struct{})
	if err := host.Do(func() {
		close(stalled)
		<-release
	}); err != nil {
		t.Fatal(err)
	}
	<-stalled
	// Queue one callback behind the stall so queue_len reports 1.
	if err := host.Do(func() {}); err != nil {
		t.Fatal(err)
	}

	advance(2 * time.Second)
	if got := probeStatus(health, "/readyz"); got != http.StatusServiceUnavailable {
		t.Fatalf("/readyz while stalled = %d, want 503", got)
	}
	if got := probeStatus(health, "/healthz"); got != http.StatusOK {
		t.Fatalf("/healthz while stalled = %d, want 200", got)
	}
	samples = parseExposition(t, scrapeMetrics(t, health))
	if got := labeledValue(t, samples, "nsgo_server_host_queue_len", map[string]string{"host": "ws"}); got != 1 {
		t.Fatalf("nsgo_server_host_queue_len while stalled = %v, want 1", got)
	}

	// Clear the stall and verify /readyz recovers to 200.
	close(release)
	waitUntil(t, func() bool { return probeStatus(health, "/readyz") == http.StatusOK }, "/readyz never recovered after stall cleared")

	// Stop Host.Run and verify /readyz drops to 503 and running gauge returns to 0.
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
	if got := probeStatus(health, "/readyz"); got != http.StatusServiceUnavailable {
		t.Fatalf("/readyz after stop = %d, want 503", got)
	}
	samples = parseExposition(t, scrapeMetrics(t, health))
	if got := labeledValue(t, samples, "nsgo_server_host_running", map[string]string{"host": "ws"}); got != 0 {
		t.Fatalf("nsgo_server_host_running after stop = %v, want 0", got)
	}
}

func TestHostHealthAutoRegistersMultipleHostsOnRunnerHealth(t *testing.T) {
	health := gameserver.NewHealth(nil, nil)
	wsHost := &gameserver.Host{
		Name:      "ws",
		Transport: &stubHostTransport{},
		Rooms:     gameserver.NewRooms(),
		Runner:    &gameserver.Runner{Health: health},
		Step:      time.Millisecond,
	}
	unnamedA := &gameserver.Host{
		Transport: &stubHostTransport{},
		Rooms:     gameserver.NewRooms(),
		Runner:    &gameserver.Runner{Health: health},
		Step:      time.Millisecond,
	}
	unnamedB := &gameserver.Host{
		Transport: &stubHostTransport{},
		Rooms:     gameserver.NewRooms(),
		Runner:    &gameserver.Runner{Health: health},
		Step:      time.Millisecond,
	}

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for _, h := range []*gameserver.Host{wsHost, unnamedA, unnamedB} {
		wg.Go(func() {
			if err := h.Run(ctx); err != nil {
				t.Errorf("Host.Run(%q): %v", h.Name, err)
			}
		})
	}

	waitUntil(t, func() bool {
		return wsHost.Alive(time.Second) && unnamedA.Alive(time.Second) && unnamedB.Alive(time.Second)
	}, "all three hosts never became alive")

	body := scrapeMetrics(t, health)
	samples := parseExposition(t, body)
	for _, name := range []string{"host_1", "host_2", "ws"} {
		if got := labeledValue(t, samples, "nsgo_server_host_running", map[string]string{"host": name}); got != 1 {
			t.Fatalf("host %q running = %v, want 1", name, got)
		}
	}
	if strings.Count(body, "# TYPE nsgo_server_host_running gauge") != 1 {
		t.Fatalf("duplicate TYPE header in /metrics:\n%s", body)
	}
	if strings.Index(body, `host="host_1"`) > strings.Index(body, `host="ws"`) {
		t.Fatal("host metrics are not sorted by label name")
	}

	cancel()
	wg.Wait()
}

func TestHostCollectorStandalone(t *testing.T) {
	health := gameserver.NewHealth(nil, nil)
	host := &gameserver.Host{
		Transport: &stubHostTransport{},
		Rooms:     gameserver.NewRooms(),
		Runner:    &gameserver.Runner{},
		Step:      time.Millisecond,
	}
	health.AddCollector(gameserver.HostCollector("udp", host))
	health.AddCollector(gameserver.HostCollector("nil", nil))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- host.Run(ctx) }()
	waitUntil(t, func() bool { return host.Alive(time.Second) }, "host never became alive")

	samples := parseExposition(t, scrapeMetrics(t, health))
	if got := labeledValue(t, samples, "nsgo_server_host_running", map[string]string{"host": "udp"}); got != 1 {
		t.Fatalf("udp host_running = %v, want 1", got)
	}
	if got := labeledValue(t, samples, "nsgo_server_host_drains_total", map[string]string{"host": "udp"}); !(got >= 1) {
		t.Fatalf("udp host_drains_total = %v, want >= 1", got)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Host.Run: %v", err)
	}
}

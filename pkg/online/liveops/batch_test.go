package liveops

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/analytics"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestBatchProviderDurableFlushAndPurge(t *testing.T) {
	p := filepath.Join(t.TempDir(), "events.jsonl")
	var got []byte
	b, _ := NewBatchProvider(p, 1<<20, func(data []byte) error { got = append([]byte(nil), data...); return nil })
	if err := b.Send(Event{Name: "start", Time: time.Unix(1, 0)}); err != nil {
		t.Fatal(err)
	}
	if b.Pending() != 1 {
		t.Fatal("pending")
	}
	if err := b.Flush(); err != nil || len(got) == 0 {
		t.Fatalf("flush %v", err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
	if err := b.Purge(); err != nil {
		t.Fatal(err)
	}
}

func TestBatchProviderKeepsNewestWholeEventsWithinLimit(t *testing.T) {
	p := filepath.Join(t.TempDir(), "events.jsonl")
	line, err := json.Marshal(Event{Name: "a", Time: time.Unix(1, 0).UTC()})
	if err != nil {
		t.Fatal(err)
	}
	// Room for exactly two events: the third must drop only the oldest one.
	b, err := NewBatchProvider(p, 2*(len(line)+1), func([]byte) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b", "c"} {
		if err := b.Send(Event{Name: name, Time: time.Unix(1, 0).UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"name":"b"`) || !strings.Contains(lines[1], `"name":"c"`) {
		t.Fatalf("queue after overflow = %q, want events b and c", data)
	}
}

func TestBatchProviderSurvivesRestartWithContextAndMonotonicSeq(t *testing.T) {
	dir := t.TempDir()
	queuePath := filepath.Join(dir, "analytics.jsonl")
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	failSink := func([]byte) error { return errors.New("offline") }
	b1, err := NewBatchProviderWithOptions(BatchOptions{
		Path:          queuePath,
		Sink:          failSink,
		FlushInterval: -1,
		AppVersion:    "2.1.0",
		Platform:      "ios",
		Locale:        "ja-JP",
		Now:           func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewBatchProviderWithOptions: %v", err)
	}
	origInstall := b1.InstallID()
	if origInstall == "" {
		t.Fatal("empty InstallID")
	}

	if err := b1.Send(Event{Name: "app_open", Properties: map[string]any{"cold": true}}); err != nil {
		t.Fatal(err)
	}
	if err := b1.Send(Event{Name: "level_start", Properties: map[string]any{"level": 1}}); err != nil {
		t.Fatal(err)
	}
	if err := b1.Flush(); err == nil {
		t.Fatal("expected offline Flush error")
	}
	if err := b1.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen after app restart with a working sink.
	var delivered []Event
	okSink := func(batch []byte) error {
		for _, line := range strings.Split(strings.TrimSpace(string(batch)), "\n") {
			if line == "" {
				continue
			}
			var ev Event
			if err := json.Unmarshal([]byte(line), &ev); err != nil {
				return err
			}
			delivered = append(delivered, ev)
		}
		return nil
	}
	b2, err := NewBatchProviderWithOptions(BatchOptions{
		Path:          queuePath,
		Sink:          okSink,
		FlushInterval: -1,
		AppVersion:    "2.1.0",
		Platform:      "ios",
		Locale:        "ja-JP",
		Now:           func() time.Time { return now.Add(time.Minute) },
	})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = b2.Close() }()

	if b2.InstallID() != origInstall {
		t.Fatalf("InstallID changed across restart: got %q, want %q", b2.InstallID(), origInstall)
	}
	if err := b2.Send(Event{Name: "level_complete", Properties: map[string]any{"level": 1}}); err != nil {
		t.Fatal(err)
	}
	if err := b2.Flush(); err != nil {
		t.Fatalf("Flush after restart: %v", err)
	}
	if len(delivered) != 3 {
		t.Fatalf("delivered = %d, want 3", len(delivered))
	}
	for i, ev := range delivered {
		if ev.Install != origInstall {
			t.Errorf("event[%d].Install = %q, want %q", i, ev.Install, origInstall)
		}
		if ev.Seq != uint64(i+1) {
			t.Errorf("event[%d].Seq = %d, want %d", i, ev.Seq, i+1)
		}
		if ev.Session == "" || ev.AppVersion != "2.1.0" || ev.Platform != "ios" || ev.Locale != "ja-JP" {
			t.Errorf("event[%d] missing context: %+v", i, ev)
		}
	}
}

func TestBatchProviderFailedUploadRetriesWithoutDuplicates(t *testing.T) {
	dir := t.TempDir()
	memSink := analytics.NewMemorySink()
	svc, err := analytics.NewService(analytics.ServiceOptions{Sink: memSink})
	if err != nil {
		t.Fatal(err)
	}

	// Simulate an ambiguous network failure where the collector already accepted
	// the first attempt before the response dropped, then succeeds on retry.
	var attempts atomic.Int32
	collectorHandler := svc.Handler()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n == 1 {
			// Process on collector side, then answer 503 so the client retries.
			rec := httptest.NewRecorder()
			collectorHandler.ServeHTTP(rec, r)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		collectorHandler.ServeHTTP(w, r)
	}))
	defer ts.Close()

	b, err := NewBatchProviderWithOptions(BatchOptions{
		Path:           filepath.Join(dir, "queue.jsonl"),
		Endpoint:       ts.URL + "/v1/events",
		HTTPClient:     ts.Client(),
		FlushInterval:  -1,
		InitialBackoff: 15 * time.Millisecond,
		MaxBackoff:     50 * time.Millisecond,
		JitterFraction: 0.2,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()

	if err := b.Send(Event{Name: "level_complete", Properties: map[string]any{"level": 1}}); err != nil {
		t.Fatal(err)
	}
	if err := b.Send(Event{Name: "level_complete", Properties: map[string]any{"level": 2}}); err != nil {
		t.Fatal(err)
	}
	// First flush gets 503 and schedules backoff retry.
	if err := b.Flush(); err == nil {
		t.Fatal("expected first Flush to return 503 error")
	}

	// Wait for background backoff retry to succeed and drain the queue.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if b.Pending() == 0 && attempts.Load() >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if b.Pending() != 0 {
		t.Fatalf("pending = %d after retry, want 0", b.Pending())
	}
	if attempts.Load() < 2 {
		t.Fatalf("attempts = %d, want >= 2", attempts.Load())
	}
	// Collector deduplicated by (install, seq) so exactly 2 unique events exist.
	recs := memSink.Records()
	if len(recs) != 2 {
		t.Fatalf("collector records = %d, want 2 (no duplicates)", len(recs))
	}
}

func TestBatchProviderRevocationPurgesQueueAndRotatesInstallID(t *testing.T) {
	dir := t.TempDir()
	queuePath := filepath.Join(dir, "queue.jsonl")
	statePath := filepath.Join(dir, "state.json")

	var sentCount atomic.Int32
	var mu sync.Mutex
	var regranted []Event
	recordAfterRegrant := false
	b, err := NewBatchProviderWithOptions(BatchOptions{
		Path:      queuePath,
		StatePath: statePath,
		Sink: func(data []byte) error {
			sentCount.Add(1)
			mu.Lock()
			defer mu.Unlock()
			if recordAfterRegrant {
				var ev Event
				if err := json.Unmarshal(bytesTrimLine(data), &ev); err != nil {
					return err
				}
				regranted = append(regranted, ev)
			}
			return nil
		},
		FlushInterval: -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()

	an := NewMemoryAnalytics(b)
	if err := an.SetConsent(ConsentGranted); err != nil {
		t.Fatal(err)
	}
	installBefore := b.InstallID()
	if !an.Track("level_start", map[string]any{"level": 1}) {
		t.Fatal("Track returned false")
	}
	if b.Pending() != 1 {
		t.Fatalf("pending before revoke = %d, want 1", b.Pending())
	}

	// Revoking consent must purge queue, delete files and rotate install ID.
	if err := an.SetConsent(ConsentDenied); err != nil {
		t.Fatalf("SetConsent(Denied): %v", err)
	}
	if b.Pending() != 0 {
		t.Fatalf("pending after revoke = %d, want 0", b.Pending())
	}
	if _, err := os.Stat(queuePath); !os.IsNotExist(err) {
		t.Fatalf("queue file still exists after revoke: %v", err)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("state file still exists after revoke: %v", err)
	}
	installAfter := b.InstallID()
	if installAfter == "" || installAfter == installBefore {
		t.Fatalf("install ID did not rotate on revoke: before=%q after=%q", installBefore, installAfter)
	}
	if sentCount.Load() != 0 {
		t.Fatalf("purged events were sent %d times, want 0", sentCount.Load())
	}

	// Re-granting starts seq back at 1 with the rotated install ID.
	mu.Lock()
	recordAfterRegrant = true
	mu.Unlock()
	if err := an.SetConsent(ConsentGranted); err != nil {
		t.Fatal(err)
	}
	if !an.Track("fresh_event", nil) {
		t.Fatal("Track after re-grant returned false")
	}
	if err := an.Flush(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	gotRegranted := append([]Event(nil), regranted...)
	mu.Unlock()
	if len(gotRegranted) != 1 || gotRegranted[0].Install != installAfter || gotRegranted[0].Seq != 1 {
		t.Fatalf("regranted = %+v, want install=%q seq=1", gotRegranted, installAfter)
	}
}

func bytesTrimLine(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

func TestBatchProviderSessionRotationAndBackgroundFlush(t *testing.T) {
	dir := t.TempDir()
	var mu sync.Mutex
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	flushed := make(chan []Event, 4)
	b, err := NewBatchProviderWithOptions(BatchOptions{
		Path:           filepath.Join(dir, "queue.jsonl"),
		FlushInterval:  -1,
		SessionTimeout: 10 * time.Minute,
		Now:            getNow,
		Sink: func(data []byte) error {
			var evs []Event
			for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				if line == "" {
					continue
				}
				var ev Event
				if err := json.Unmarshal([]byte(line), &ev); err != nil {
					return err
				}
				evs = append(evs, ev)
			}
			flushed <- evs
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()

	if err := b.Send(Event{Name: "first"}); err != nil {
		t.Fatal(err)
	}
	s1 := b.SessionID()

	// Going to background flushes queued events asynchronously.
	b.OnBackground()
	select {
	case evs := <-flushed:
		if len(evs) != 1 || evs[0].Session != s1 {
			t.Fatalf("background flush got %+v, want 1 event in session %q", evs, s1)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for background flush")
	}

	// Short background pause keeps the same session ID.
	advance(5 * time.Minute)
	b.OnForeground()
	if err := b.Send(Event{Name: "still_same_session"}); err != nil {
		t.Fatal(err)
	}
	if b.SessionID() != s1 {
		t.Fatalf("session rotated too early: got %q, want %q", b.SessionID(), s1)
	}

	// Background pause >= SessionTimeout starts a fresh session ID.
	b.OnBackground()
	<-flushed
	advance(15 * time.Minute)
	b.OnForeground()
	if err := b.Send(Event{Name: "new_session_event"}); err != nil {
		t.Fatal(err)
	}
	s2 := b.SessionID()
	if s2 == "" || s2 == s1 {
		t.Fatalf("session did not rotate after background timeout: s1=%q s2=%q", s1, s2)
	}
}

func TestBatchProviderAgeCapDropsExpiredEvents(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	var curMu sync.Mutex
	cur := t0
	nowFn := func() time.Time {
		curMu.Lock()
		defer curMu.Unlock()
		return cur
	}

	var got []Event
	b, err := NewBatchProviderWithOptions(BatchOptions{
		Path:          filepath.Join(dir, "queue.jsonl"),
		MaxAge:        1 * time.Hour,
		FlushInterval: -1,
		Now:           nowFn,
		Sink: func(data []byte) error {
			for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				if line == "" {
					continue
				}
				var ev Event
				if err := json.Unmarshal([]byte(line), &ev); err != nil {
					return err
				}
				got = append(got, ev)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()

	if err := b.Send(Event{Name: "stale", Time: t0}); err != nil {
		t.Fatal(err)
	}
	curMu.Lock()
	cur = t0.Add(2 * time.Hour)
	curMu.Unlock()
	if err := b.Send(Event{Name: "fresh", Time: t0.Add(2 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := b.Flush(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "fresh" {
		t.Fatalf("delivered after age cap = %+v, want only fresh", got)
	}
}

func TestBatchProviderTrackNeverBlocksOnIO(t *testing.T) {
	dir := t.TempDir()
	unblock := make(chan struct{})
	inUpload := make(chan struct{}, 1)
	b, err := NewBatchProviderWithOptions(BatchOptions{
		Path:          filepath.Join(dir, "queue.jsonl"),
		FlushInterval: -1,
		QueueBuffer:   128,
		Sink: func([]byte) error {
			select {
			case inUpload <- struct{}{}:
			default:
			}
			<-unblock
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		close(unblock)
		_ = b.Close()
	}()

	an := NewMemoryAnalytics(b)
	_ = an.SetConsent(ConsentGranted)

	// Start an upload that deliberately stalls on the network.
	if !an.Track("seed", nil) {
		t.Fatal("seed Track failed")
	}
	b.OnBackground()
	<-inUpload

	// Track must never block while upload is stalled: the sink stays blocked until the deferred close(unblock), so every call has to return while the upload is still in flight.
	tracked := make(chan int, 1)
	go func() {
		for i := 0; i < 64; i++ {
			if !an.Track("frame_event", nil) {
				tracked <- i
				return
			}
		}
		tracked <- -1
	}()
	select {
	case i := <-tracked:
		if i >= 0 {
			t.Fatalf("Track[%d] returned false while upload stalled", i)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Track blocked while upload stalled")
	}
}

// TestBatchProviderSendLowAllocs checks that Send has no allocation-heavy path per event. testing.AllocsPerRun counts the whole process's allocations, so it runs in a test of its own: measured beside a live provider, that provider's worker encoding and persisting its queued events counted against Send whenever the scheduler ran it during the measurement (12 allocations per event on a CI runner).
func TestBatchProviderSendLowAllocs(t *testing.T) {
	// A running worker that encodes and persists the events as they arrive would count against Send in the same way. This provider has no worker: its inbox holds every event sent here, and Send's own allocations are all that is counted.
	b2 := &BatchProvider{
		async:          true,
		sessionTimeout: DefaultSessionTimeout,
		now:            time.Now,
		rand:           strings.NewReader(strings.Repeat("0123456789abcdef", 4)),
		inbox:          make(chan queuedEvent, 64),
		done:           make(chan struct{}),
	}
	// Warm up install and session IDs once.
	ev := Event{Name: "tick_ev", Time: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	if err := b2.Send(ev); err != nil {
		t.Fatal(err)
	}
	allocs := testing.AllocsPerRun(50, func() {
		_ = b2.Send(ev)
	})
	if !(allocs <= 1) {
		t.Fatalf("BatchProvider.Send allocated %.2f times per event, want <= 1", allocs)
	}
	// The warm-up and AllocsPerRun's 51 calls were all queued, not dropped as a full queue.
	if n := len(b2.inbox); n != 52 {
		t.Fatalf("inbox holds %d events, want 52", n)
	}
}

func TestBatchProviderRejectsInvalidAndPIIProperties(t *testing.T) {
	b, err := NewBatchProviderWithOptions(BatchOptions{
		Path:          filepath.Join(t.TempDir(), "queue.jsonl"),
		FlushInterval: -1,
		Sink:          func([]byte) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()

	if err := b.Send(Event{Name: "signup", Properties: map[string]any{"email": "player@example.com"}}); !errors.Is(err, analytics.ErrForbiddenPropertyKey) {
		t.Fatalf("email property error = %v, want ErrForbiddenPropertyKey", err)
	}
	if err := b.Send(Event{Name: "chat", Properties: map[string]any{"nested": map[string]any{"a": 1}}}); !errors.Is(err, analytics.ErrInvalidPropertyValue) {
		t.Fatalf("nested property error = %v, want ErrInvalidPropertyValue", err)
	}
}

func TestBatchProviderAttachLifecycle(t *testing.T) {
	dir := t.TempDir()
	flushed := make(chan int, 2)
	b, err := NewBatchProviderWithOptions(BatchOptions{
		Path:          filepath.Join(dir, "lifecycle.jsonl"),
		FlushInterval: -1,
		Sink: func(data []byte) error {
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			flushed <- len(lines)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		b.AttachLifecycle(cx)
		return core.View{}
	}, nsgotest.Environment(core.Environment{Lifecycle: core.LifecycleActive}))

	if err := b.Send(Event{Name: "play"}); err != nil {
		t.Fatal(err)
	}
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	select {
	case n := <-flushed:
		if n != 1 {
			t.Fatalf("lifecycle background flush got %d events, want 1", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for lifecycle background flush")
	}
}

func TestBatchProviderPurgeDuringInFlightUploadThenFlush(t *testing.T) {
	dir := t.TempDir()
	inFirstUpload := make(chan struct{}, 1)
	releaseFirst := make(chan struct{})
	var mu sync.Mutex
	var delivered []Event
	var calls int

	b, err := NewBatchProviderWithOptions(BatchOptions{
		Path:          filepath.Join(dir, "queue.jsonl"),
		FlushInterval: -1,
		Sink: func(data []byte) error {
			mu.Lock()
			calls++
			c := calls
			mu.Unlock()
			if c == 1 {
				inFirstUpload <- struct{}{}
				<-releaseFirst
				return nil
			}
			for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				if line == "" {
					continue
				}
				var ev Event
				if err := json.Unmarshal([]byte(line), &ev); err != nil {
					return err
				}
				mu.Lock()
				delivered = append(delivered, ev)
				mu.Unlock()
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()

	if err := b.Send(Event{Name: "pre_purge"}); err != nil {
		t.Fatal(err)
	}
	b.OnBackground()
	<-inFirstUpload

	// Purge while first upload is still blocked in flight.
	if err := b.Purge(); err != nil {
		t.Fatalf("Purge: %v", err)
	}
	rotatedInstall := b.InstallID()

	// Re-grant and queue a new event, then call Flush BEFORE the cancelled upload returns.
	if err := b.Send(Event{Name: "post_purge"}); err != nil {
		t.Fatalf("Send post_purge: %v", err)
	}
	flushErr := make(chan error, 1)
	go func() {
		flushErr <- b.Flush()
	}()
	// Give cmdFlush a moment to register while b.uploading is still true, then release first upload.
	time.Sleep(20 * time.Millisecond)
	close(releaseFirst)

	select {
	case err := <-flushErr:
		if err != nil {
			t.Fatalf("post-purge Flush failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("post-purge Flush deadlocked waiting for cancelled upload")
	}

	mu.Lock()
	got := append([]Event(nil), delivered...)
	mu.Unlock()
	if len(got) != 1 || got[0].Name != "post_purge" || got[0].Install != rotatedInstall || got[0].Seq != 1 {
		t.Fatalf("post-purge delivered = %+v, want single post_purge event with install %q seq 1", got, rotatedInstall)
	}
}

func TestBatchProviderCompactionDuringInFlightUploadPreservesNewerEvents(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	// Measure one stamped event line so MaxBytes holds exactly 2 events.
	sample, err := json.Marshal(Event{
		Name:       "ev1",
		Time:       now,
		Install:    strings.Repeat("a", 32),
		Session:    strings.Repeat("b", 32),
		Seq:        1,
		AppVersion: "1.0.0",
		Platform:   "linux",
		Locale:     "en-US",
	})
	if err != nil {
		t.Fatal(err)
	}
	maxBytes := 2*(len(sample)+1) + 8

	inFirstUpload := make(chan struct{}, 1)
	releaseFirst := make(chan struct{})
	var mu sync.Mutex
	var delivered []string
	var calls int

	b, err := NewBatchProviderWithOptions(BatchOptions{
		Path:           filepath.Join(dir, "queue.jsonl"),
		MaxBytes:       maxBytes,
		MaxBatchEvents: 1,
		FlushInterval:  -1,
		AppVersion:     "1.0.0",
		Platform:       "linux",
		Locale:         "en-US",
		Now:            func() time.Time { return now },
		Sink: func(data []byte) error {
			mu.Lock()
			calls++
			c := calls
			mu.Unlock()
			if c == 1 {
				inFirstUpload <- struct{}{}
				<-releaseFirst
			}
			for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				if line == "" {
					continue
				}
				var ev Event
				if err := json.Unmarshal([]byte(line), &ev); err != nil {
					return err
				}
				mu.Lock()
				delivered = append(delivered, ev.Name)
				mu.Unlock()
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()

	if err := b.Send(Event{Name: "ev1"}); err != nil {
		t.Fatal(err)
	}
	<-inFirstUpload

	// While ev1 is uploading, queue ev2 and ev3 so MaxBytes compaction drops ev1 from disk.
	if err := b.Send(Event{Name: "ev2"}); err != nil {
		t.Fatal(err)
	}
	if err := b.Send(Event{Name: "ev3"}); err != nil {
		t.Fatal(err)
	}
	if got := b.Pending(); got != 2 {
		t.Fatalf("pending after compaction = %d, want 2 (ev2, ev3)", got)
	}

	close(releaseFirst)
	if err := b.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	mu.Lock()
	got := append([]string(nil), delivered...)
	mu.Unlock()
	if len(got) != 3 || got[0] != "ev1" || got[1] != "ev2" || got[2] != "ev3" {
		t.Fatalf("delivered = %v, want [ev1 ev2 ev3]", got)
	}
}

func TestBatchProviderSendClonesPropertiesMap(t *testing.T) {
	dir := t.TempDir()
	b, err := NewBatchProviderWithOptions(BatchOptions{
		Path:          filepath.Join(dir, "queue.jsonl"),
		FlushInterval: -1,
		Sink:          func([]byte) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()

	props := map[string]any{"level": 1, "mode": "arcade"}
	for i := 0; i < 64; i++ {
		props["level"] = i
		if err := b.Send(Event{Name: "step", Properties: props}); err != nil {
			t.Fatalf("Send[%d]: %v", i, err)
		}
		// Immediately mutate caller map while worker marshals previously queued events.
		props["extra"] = i
	}
	if err := b.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
}

func TestBatchProviderBackgroundDuringUploadFlushesLaterEvents(t *testing.T) {
	started := make(chan string, 4)
	release := make(chan struct{})
	b, err := NewBatchProviderWithOptions(BatchOptions{
		Path:          filepath.Join(t.TempDir(), "queue.jsonl"),
		FlushInterval: -1,
		Sink: func(data []byte) error {
			var names []string
			for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				var ev Event
				if err := json.Unmarshal([]byte(line), &ev); err != nil {
					return err
				}
				names = append(names, ev.Name)
			}
			started <- strings.Join(names, ",")
			<-release
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()

	if err := b.Send(Event{Name: "first"}); err != nil {
		t.Fatal(err)
	}
	b.OnBackground()
	if got := <-started; got != "first" {
		t.Fatalf("first upload = %q, want first", got)
	}
	// A second background flush arrives while the first upload is still in flight; its event must be uploaded once that upload completes.
	if err := b.Send(Event{Name: "second"}); err != nil {
		t.Fatal(err)
	}
	b.OnBackground()
	close(release)
	select {
	case got := <-started:
		if got != "second" {
			t.Fatalf("second upload = %q, want second", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the background flush requested during an upload was dropped")
	}
}

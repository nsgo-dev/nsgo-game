package liveops_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/crashreport"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
)

type syntheticActionSource struct {
	next     map[string]bool
	curr     map[string]bool
	prev     map[string]bool
	nextAxis map[string]float64
	currAxis map[string]float64
}

func newSyntheticActionSource() *syntheticActionSource {
	return &syntheticActionSource{
		next:     map[string]bool{},
		curr:     map[string]bool{},
		prev:     map[string]bool{},
		nextAxis: map[string]float64{},
		currAxis: map[string]float64{},
	}
}

func (s *syntheticActionSource) Step() {
	clear(s.prev)
	for k, v := range s.curr {
		s.prev[k] = v
	}
	clear(s.curr)
	for k, v := range s.next {
		s.curr[k] = v
	}
	clear(s.currAxis)
	for k, v := range s.nextAxis {
		s.currAxis[k] = v
	}
}

func (s *syntheticActionSource) Pressed(name string) bool      { return s.curr[name] }
func (s *syntheticActionSource) JustPressed(name string) bool  { return s.curr[name] && !s.prev[name] }
func (s *syntheticActionSource) JustReleased(name string) bool { return !s.curr[name] && s.prev[name] }
func (s *syntheticActionSource) Axis(name string) float64      { return s.currAxis[name] }

func TestCrashReporterCapturesLogsEnvironmentGPUAndReplayTail(t *testing.T) {
	src := newSyntheticActionSource()
	actions := []string{"fire", "jump"}
	axes := []string{"move_x"}
	tailRec := liveops.NewReplayTailRecorder(src, 99, 60, 10, actions, axes)
	fullRec := replay.NewRecorder(tailRec, 99, 60, actions, axes)

	// Drive 25 ticks; "fire" is held from tick 3 through tick 22 (crossing the 10-tick window start at tick 15).
	for tick := range 25 {
		switch tick {
		case 3:
			src.next["fire"] = true
			src.nextAxis["move_x"] = 0.5
		case 18:
			src.next["jump"] = true
		case 20:
			src.next["jump"] = false
			src.nextAxis["move_x"] = -0.25
		case 22:
			src.next["fire"] = false
		}
		fullRec.Step()
	}

	logRing := liveops.NewLogRing(4)
	fixedTime := time.Date(2026, 9, 1, 8, 0, 0, 0, time.UTC)
	logRing.SetClock(func() time.Time { return fixedTime })

	queueDir := t.TempDir()
	var captured liveops.CrashReport
	cr := liveops.NewCrashReporter(liveops.CrashOptions{
		QueueDir:          queueDir,
		Logs:              logRing,
		CaptureReplayTail: tailRec.Recording,
		Metadata: map[string]string{
			"version": "3.0.0",
			"email":   "tester" + "@example.com",
		},
		Now:      func() time.Time { return fixedTime },
		Reporter: func(r liveops.CrashReport) { captured = r },
	})
	cr.SetGPUAdapter(liveops.GPUAdapter{
		API:          "metal",
		Vendor:       "Apple",
		Architecture: "Apple9",
		Description:  "Apple M3 Max",
	})

	for i := 1; i <= 6; i++ {
		cr.Log("info", "render", "frame-"+string(rune('0'+i)))
	}
	cr.RecordStep(16*time.Millisecond, "world.update")

	macPath := "/" + "Users/alice/game/crash.go"
	if !cr.RunSafe(func() { panic("shader error at " + macPath) }) {
		t.Fatal("RunSafe did not report panic")
	}

	// Bounded log tail (capacity 4 -> frames 3, 4, 5, 6).
	if len(captured.Logs) != 4 || captured.Logs[0].Message != "frame-3" || captured.Logs[3].Message != "frame-6" {
		t.Fatalf("captured logs = %+v, want frames 3..6", captured.Logs)
	}
	if len(cr.LastLogs()) != 4 {
		t.Fatalf("LastLogs len = %d, want 4", len(cr.LastLogs()))
	}

	// Release-safe environment & GPU adapter metadata.
	if captured.Environment == nil {
		t.Fatal("Environment is nil")
	}
	if captured.Environment.OS != runtime.GOOS || captured.Environment.Arch != runtime.GOARCH || captured.Environment.NumCPU <= 0 {
		t.Fatalf("unexpected Environment: %+v", captured.Environment)
	}
	if captured.Environment.GPU == nil || captured.Environment.GPU.API != "metal" || captured.Environment.GPU.Description != "Apple M3 Max" {
		t.Fatalf("unexpected GPU adapter: %+v", captured.Environment.GPU)
	}

	// Rolling replay tail matches the final 10 ticks of the full recording.
	if captured.ReplayTail == nil || captured.ReplayTail.TotalSteps != 10 {
		t.Fatalf("ReplayTail = %+v, want TotalSteps=10", captured.ReplayTail)
	}
	if err := captured.ReplayTail.Validate(); err != nil {
		t.Fatalf("ReplayTail.Validate: %v", err)
	}
	fullPlayer := replay.NewPlayer(fullRec.Recording())
	for range 15 {
		fullPlayer.Step()
	}
	tailPlayer := replay.NewPlayer(captured.ReplayTail)
	for step := range 10 {
		fullPlayer.Step()
		tailPlayer.Step()
		for _, a := range actions {
			if tailPlayer.Pressed(a) != fullPlayer.Pressed(a) {
				t.Fatalf("step %d action %q pressed=%v, want %v", step, a, tailPlayer.Pressed(a), fullPlayer.Pressed(a))
			}
		}
		if tailPlayer.Axis("move_x") != fullPlayer.Axis("move_x") {
			t.Fatalf("step %d axis move_x=%v, want %v", step, tailPlayer.Axis("move_x"), fullPlayer.Axis("move_x"))
		}
	}

	// Queued JSON report round-trips Logs, Environment and ReplayTail cleanly.
	queued, err := liveops.LoadQueuedReports(queueDir)
	if err != nil || len(queued) != 1 {
		t.Fatalf("LoadQueuedReports = %v, len=%d", err, len(queued))
	}
	if len(queued[0].Logs) != 4 || queued[0].Environment == nil || queued[0].Environment.GPU == nil || queued[0].ReplayTail == nil || queued[0].ReplayTail.TotalSteps != 10 {
		t.Fatalf("queued report lost diagnostic fields: %+v", queued[0])
	}

	// CrashUploader runs crashreport.ScrubPII by default when Scrub is nil.
	origFP := queued[0].Fingerprint()
	var uploaded []liveops.CrashReport
	uploader := liveops.CrashUploader{
		QueueDir: queueDir,
		Upload: func(r liveops.CrashReport) error {
			uploaded = append(uploaded, r)
			return nil
		},
	}
	if err := uploader.Flush(); err != nil || len(uploaded) != 1 {
		t.Fatalf("Flush err=%v uploaded=%d", err, len(uploaded))
	}
	up := uploaded[0]
	if strings.Contains(up.Message, "alice") {
		t.Fatalf("default scrubber leaked home user in Message: %q", up.Message)
	}
	if _, hasEmail := up.Metadata["email"]; hasEmail {
		t.Fatalf("default scrubber leaked forbidden email key in Metadata: %v", up.Metadata)
	}
	if up.Metadata["version"] != "3.0.0" {
		t.Fatalf("safe metadata version lost: %v", up.Metadata)
	}
	if up.Fingerprint() != origFP {
		t.Fatalf("default scrubber altered Fingerprint: %s vs %s", up.Fingerprint(), origFP)
	}

	// Offline bundle export works end-to-end and scrubs all PII unconditionally.
	var bundle bytes.Buffer
	if err := liveops.ExportCrashBundle(&bundle, captured); err != nil {
		t.Fatalf("ExportCrashBundle failed: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(bundle.Bytes()), int64(bundle.Len()))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	seen := map[string]bool{}
	for _, f := range zr.File {
		seen[f.Name] = true
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "alice") || strings.Contains(string(data), "tester@example.com") {
			t.Fatalf("exported bundle %s leaked PII:\n%s", f.Name, string(data))
		}
		if f.Name == "replay.yaml" {
			dec, err := replay.Decode(data)
			if err != nil || dec.TotalSteps != 10 {
				t.Fatalf("bundle replay.yaml decode err=%v dec=%+v", err, dec)
			}
		}
	}
	for _, want := range []string{"crash.yaml", "logs.txt", "replay.yaml", "stack.txt"} {
		if !seen[want] {
			t.Errorf("bundle missing %s (got %v)", want, seen)
		}
	}
}

func TestReplayTailRecorderBoundedMemoryAndConcurrency(t *testing.T) {
	src := newSyntheticActionSource()
	rec := liveops.NewReplayTailRecorder(src, 7, 60, 64, []string{"jump"}, []string{"move_x"})
	rec.SetCheckpointInterval(32, func() string { return "h" })

	// Drive 2,000 ticks with frequent toggles so eviction runs repeatedly.
	for i := range 2000 {
		src.next["jump"] = i%5 < 2
		src.nextAxis["move_x"] = float64(i%7-3) * 0.25
		rec.Step()
	}
	if rec.TotalSteps() != 2000 || rec.MaxSteps() != 64 {
		t.Fatalf("total/max = %d/%d, want 2000/64", rec.TotalSteps(), rec.MaxSteps())
	}
	tail := rec.Recording()
	if tail.TotalSteps != 64 {
		t.Fatalf("tail.TotalSteps = %d, want 64", tail.TotalSteps)
	}
	if err := tail.Validate(); err != nil {
		t.Fatalf("tail.Validate: %v", err)
	}
	if len(tail.Events) > 64 {
		t.Fatalf("tail.Events = %d, exceeds window size 64", len(tail.Events))
	}

	// Verify concurrent Recording() calls while stepping are race-free.
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				snap := rec.Recording()
				if err := snap.Validate(); err != nil {
					t.Errorf("concurrent Recording invalid: %v", err)
					return
				}
			}
		}
	}()
	for i := range 200 {
		src.next["jump"] = i%2 == 0
		rec.Step()
	}
	close(stop)
	wg.Wait()

	// Reset restarts total steps cleanly.
	rec.Reset(88)
	if rec.TotalSteps() != 0 || rec.Seed() != 88 || rec.Recording().TotalSteps != 0 {
		t.Fatalf("Reset did not clear ReplayTailRecorder")
	}
}

func TestCrashReporterPanickingCallbacksAndScrubOption(t *testing.T) {
	var got liveops.CrashReport
	cr := liveops.NewCrashReporter(liveops.CrashOptions{
		LogCapacity: 2,
		GPUAdapter: func() liveops.GPUAdapter {
			panic("gpu query panic")
		},
		CaptureReplayTail: func() *replay.Recording {
			panic("replay panic")
		},
		Scrub:    crashreport.ScrubPII,
		Metadata: map[string]string{"email": "hidden" + "@example.com", "build": "rel-1"},
		Reporter: func(r liveops.CrashReport) { got = r },
	})
	cr.Log("error", "boot", "token=secret123456")
	if !cr.RunSafe(func() { panic("boom") }) {
		t.Fatal("RunSafe did not catch panic")
	}
	if got.Environment == nil || got.Environment.GPU != nil {
		t.Fatalf("expected non-nil Environment with nil GPU on panicking callback: %+v", got.Environment)
	}
	if got.ReplayTail != nil {
		t.Fatalf("expected nil ReplayTail on panicking callback, got %+v", got.ReplayTail)
	}
	if _, hasEmail := got.Metadata["email"]; hasEmail {
		t.Fatalf("Scrub option did not strip forbidden email metadata")
	}
	if len(got.Logs) != 1 || strings.Contains(got.Logs[0].Message, "secret123456") {
		t.Fatalf("Scrub option did not scrub log token: %+v", got.Logs)
	}
	// JSON marshal check with nil optional fields.
	if _, err := json.Marshal(got); err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
}

package liveops_test

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/analytics"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type funnelProvider struct {
	mu     sync.Mutex
	events []liveops.Event
}

func (p *funnelProvider) Send(e liveops.Event) error {
	p.mu.Lock()
	p.events = append(p.events, e)
	p.mu.Unlock()
	return nil
}

func (*funnelProvider) Flush() error { return nil }

func (p *funnelProvider) snapshot() []liveops.Event {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]liveops.Event, len(p.events))
	copy(out, p.events)
	return out
}

func assertPropInt64(t *testing.T, props map[string]any, key string, want int64) {
	t.Helper()
	got, ok := props[key]
	if !ok {
		t.Fatalf("missing property %q in %v", key, props)
	}
	v, ok := got.(int64)
	if !ok {
		t.Fatalf("property %q = %T(%v), want int64(%d)", key, got, got, want)
	}
	if v != want {
		t.Fatalf("property %q = %d, want %d", key, v, want)
	}
}

func assertPropString(t *testing.T, props map[string]any, key, want string) {
	t.Helper()
	got, ok := props[key]
	if !ok {
		t.Fatalf("missing property %q in %v", key, props)
	}
	v, ok := got.(string)
	if !ok {
		t.Fatalf("property %q = %T(%v), want string(%q)", key, got, got, want)
	}
	if v != want {
		t.Fatalf("property %q = %q, want %q", key, v, want)
	}
}

func assertPropBool(t *testing.T, props map[string]any, key string, want bool) {
	t.Helper()
	got, ok := props[key]
	if !ok {
		t.Fatalf("missing property %q in %v", key, props)
	}
	v, ok := got.(bool)
	if !ok {
		t.Fatalf("property %q = %T(%v), want bool(%v)", key, got, got, want)
	}
	if v != want {
		t.Fatalf("property %q = %v, want %v", key, v, want)
	}
}

func TestLoadFunnelStageOrderingAndDurations(t *testing.T) {
	p := &funnelProvider{}
	a := liveops.NewMemoryAnalytics(p)
	if err := a.SetConsent(liveops.ConsentGranted); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	f := liveops.NewLoadFunnel(a)
	f.SetClock(func() time.Time { return now })

	// Loader stages arrive in milliseconds from navigation start.
	f.MarkLoader(liveops.LoadStagePageOpen, 0)
	f.MarkLoader(liveops.LoadStageDownloadStart, 45.2)
	f.MarkLoader(liveops.LoadStageDownloadEnd, 845.4)
	f.MarkLoader(liveops.LoadStageCompileEnd, 1025.0)
	f.SetBytes(6_291_456)
	f.SetGPUBackend("webgpu")

	// Go startup milestones (navigation-origin from #1625).
	f.RecordStartup(liveops.LoadStartup{
		GoStart:         liveops.LoadStartupMark{Elapsed: 1075 * time.Millisecond, Recorded: true},
		FirstUpdate:     liveops.LoadStartupMark{Elapsed: 1120 * time.Millisecond, Recorded: true},
		FirstFrame:      liveops.LoadStartupMark{Elapsed: 1190 * time.Millisecond, Recorded: true},
		FirstAssetGroup: liveops.LoadStartupMark{Elapsed: 300 * time.Millisecond, Recorded: true},
	})
	now = now.Add(415 * time.Millisecond)
	f.Mark(liveops.LoadStageFirstAssetGroup)
	now = now.Add(50 * time.Millisecond)
	if !f.Finish() {
		t.Fatal("Finish() = false, want true")
	}

	events := p.snapshot()
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	ev := events[0]
	if ev.Name != liveops.EventLoad {
		t.Fatalf("event name = %q, want %q", ev.Name, liveops.EventLoad)
	}
	if err := analytics.ValidateEvent(ev, analytics.DefaultLimits()); err != nil {
		t.Fatalf("ValidateEvent failed: %v", err)
	}

	assertPropInt64(t, ev.Properties, "page_open_ms", 0)
	assertPropInt64(t, ev.Properties, "download_start_ms", 45)
	assertPropInt64(t, ev.Properties, "download_end_ms", 845)
	assertPropInt64(t, ev.Properties, "compile_end_ms", 1025)
	assertPropInt64(t, ev.Properties, "go_start_ms", 1075)
	assertPropInt64(t, ev.Properties, "first_update_ms", 1120)
	assertPropInt64(t, ev.Properties, "first_frame_ms", 1190)
	// First Go mark anchors at go_start (1075), then playable is +50ms later,
	// clamped monotonically >= first_frame (1190).
	assertPropInt64(t, ev.Properties, "first_asset_group_ms", 1190)
	assertPropInt64(t, ev.Properties, "playable_ms", 1190)
	assertPropInt64(t, ev.Properties, "download_ms", 800)
	assertPropInt64(t, ev.Properties, "compile_ms", 180)
	assertPropInt64(t, ev.Properties, "go_boot_ms", 50)
	assertPropInt64(t, ev.Properties, "first_asset_group_load_ms", 300)
	assertPropInt64(t, ev.Properties, "total_ms", 1190)
	assertPropInt64(t, ev.Properties, "bytes", 6_291_456)
	assertPropString(t, ev.Properties, "gpu_backend", "webgpu")
	assertPropBool(t, ev.Properties, "page_hidden", false)
	assertPropString(
		t,
		ev.Properties,
		"stage_order",
		"page_open,download_start,download_end,compile_end,go_start,first_update,first_frame,first_asset_group,playable",
	)
}

func TestLoadFunnelGuardsBadAndOutOfOrderTimestamps(t *testing.T) {
	t.Run("non-finite negative and out-of-order timestamps", func(t *testing.T) {
		p := &funnelProvider{}
		a := liveops.NewMemoryAnalytics(p)
		if err := a.SetConsent(liveops.ConsentGranted); err != nil {
			t.Fatal(err)
		}

		now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
		f := liveops.NewLoadFunnel(a)
		f.SetClock(func() time.Time { return now })

		// Non-finite and overflowing timestamps must be ignored.
		f.MarkLoader(liveops.LoadStagePageOpen, math.NaN())
		f.MarkLoader(liveops.LoadStageDownloadStart, math.Inf(1))
		f.MarkLoader(liveops.LoadStageDownloadEnd, math.Inf(-1))
		f.MarkLoader(liveops.LoadStageCompileEnd, 1e30)

		// Negative timestamps clamp to 0; out-of-order canonical stages clamp monotonically.
		f.MarkLoader(liveops.LoadStagePageOpen, -25)
		f.MarkLoader(liveops.LoadStageDownloadStart, 500)
		// Repeated mark for same stage must be ignored (first valid mark wins).
		f.MarkLoader(liveops.LoadStageDownloadStart, 10)
		// Out-of-order smaller timestamp must clamp up to download_start (500).
		f.MarkLoader(liveops.LoadStageDownloadEnd, 300)
		f.MarkLoader(liveops.LoadStageCompileEnd, 200)

		// Negative bytes ignored; largest positive kept.
		f.SetBytes(-100)
		f.SetBytes(1024)
		f.SetBytes(512)

		// Backward Go clock jump must clamp non-negative.
		f.Mark(liveops.LoadStageGoStart)
		now = now.Add(-2 * time.Second)
		f.Mark(liveops.LoadStageFirstFrame)
		now = now.Add(250 * time.Millisecond)

		// Invalid stage names must be ignored safely.
		f.Mark("")
		f.Mark("123invalid")
		f.Mark("bad stage")
		f.MarkLoader("bad/key", 10)
		f.MarkLoader(strings.Repeat("a", 80), 10)

		// Negative asset group duration clamps to 0.
		f.SetFirstAssetGroupDuration(-50 * time.Millisecond)

		if !f.Finish() {
			t.Fatal("Finish() = false, want true")
		}

		events := p.snapshot()
		if len(events) != 1 {
			t.Fatalf("events = %d, want 1", len(events))
		}
		ev := events[0]
		if err := analytics.ValidateEvent(ev, analytics.DefaultLimits()); err != nil {
			t.Fatalf("ValidateEvent failed: %v", err)
		}

		assertPropInt64(t, ev.Properties, "page_open_ms", 0)
		assertPropInt64(t, ev.Properties, "download_start_ms", 500)
		assertPropInt64(t, ev.Properties, "download_end_ms", 500)
		assertPropInt64(t, ev.Properties, "compile_end_ms", 500)
		assertPropInt64(t, ev.Properties, "go_start_ms", 500)
		assertPropInt64(t, ev.Properties, "first_frame_ms", 500)
		assertPropInt64(t, ev.Properties, "playable_ms", 500)
		assertPropInt64(t, ev.Properties, "download_ms", 0)
		assertPropInt64(t, ev.Properties, "compile_ms", 0)
		assertPropInt64(t, ev.Properties, "go_boot_ms", 0)
		assertPropInt64(t, ev.Properties, "first_asset_group_load_ms", 0)
		assertPropInt64(t, ev.Properties, "bytes", 1024)
	})

	t.Run("out-of-order arrival still emits canonical order and omits missing intervals", func(t *testing.T) {
		p := &funnelProvider{}
		a := liveops.NewMemoryAnalytics(p)
		if err := a.SetConsent(liveops.ConsentGranted); err != nil {
			t.Fatal(err)
		}
		f := liveops.NewLoadFunnel(a)

		// Report compile_end before download_end and skip download_start entirely.
		f.MarkLoader(liveops.LoadStageCompileEnd, 900)
		f.MarkLoader(liveops.LoadStageDownloadEnd, 700)
		if !f.Finish() {
			t.Fatal("Finish() = false, want true")
		}
		ev := p.snapshot()[0]
		if _, ok := ev.Properties["download_ms"]; ok {
			t.Fatalf("download_ms should be omitted when download_start is missing: %v", ev.Properties)
		}
		assertPropInt64(t, ev.Properties, "download_end_ms", 700)
		assertPropInt64(t, ev.Properties, "compile_end_ms", 900)
		assertPropInt64(t, ev.Properties, "compile_ms", 200)
		assertPropString(t, ev.Properties, "stage_order", "download_end,compile_end,playable")
	})

	t.Run("excess custom stages stay within analytics property limits", func(t *testing.T) {
		p := &funnelProvider{}
		a := liveops.NewMemoryAnalytics(p)
		if err := a.SetConsent(liveops.ConsentGranted); err != nil {
			t.Fatal(err)
		}
		f := liveops.NewLoadFunnel(a)
		for i := range 50 {
			f.MarkLoader(fmt.Sprintf("custom_stage_%02d", i), float64(i*10))
		}
		if !f.Finish() {
			t.Fatal("Finish() = false, want true")
		}
		ev := p.snapshot()[0]
		if err := analytics.ValidateEvent(ev, analytics.DefaultLimits()); err != nil {
			t.Fatalf("ValidateEvent failed with many custom stages: %v", err)
		}
		if len(ev.Properties) > analytics.DefaultMaxProperties {
			t.Fatalf("property count = %d, exceeds limit %d", len(ev.Properties), analytics.DefaultMaxProperties)
		}
	})
}

func TestLoadFunnelWaitsForConsentBeforeEmitting(t *testing.T) {
	p := &funnelProvider{}
	a := liveops.NewMemoryAnalytics(p)
	f := liveops.NewLoadFunnel(a)
	f.MarkLoader(liveops.LoadStageDownloadStart, 20)
	f.MarkLoader(liveops.LoadStageDownloadEnd, 220)

	// Nothing sent before consent.
	if f.Finish() || len(p.snapshot()) != 0 {
		t.Fatal("funnel emitted before consent")
	}
	if f.Flush() || len(p.snapshot()) != 0 {
		t.Fatal("Flush emitted before consent")
	}

	// Granting consent flushes the queued load event automatically, exactly once.
	if err := a.SetConsent(liveops.ConsentGranted); err != nil {
		t.Fatal(err)
	}
	if got := len(p.snapshot()); got != 1 {
		t.Fatalf("events after consent grant = %d, want 1", got)
	}

	// Repeated Finish and Flush are no-ops.
	if f.Finish() || f.Flush() || len(p.snapshot()) != 1 {
		t.Fatalf("duplicate emission: events = %d, want 1", len(p.snapshot()))
	}
}

func TestLoadFunnelDropsWhenConsentDeniedOrRevoked(t *testing.T) {
	t.Run("denied while pending drops cleanly", func(t *testing.T) {
		p := &funnelProvider{}
		a := liveops.NewMemoryAnalytics(p)
		f := liveops.NewLoadFunnel(a)
		f.MarkLoader(liveops.LoadStageDownloadStart, 10)
		if f.Finish() || len(p.snapshot()) != 0 {
			t.Fatal("emitted before consent")
		}
		if err := a.SetConsent(liveops.ConsentDenied); err != nil {
			t.Fatal(err)
		}
		if len(p.snapshot()) != 0 {
			t.Fatal("emitted after denial")
		}
		// Later granting consent in Settings must not retroactively replay the refused load.
		if err := a.SetConsent(liveops.ConsentGranted); err != nil {
			t.Fatal(err)
		}
		if f.Flush() || f.Finish() || len(p.snapshot()) != 0 {
			t.Fatalf("refused load replayed: events = %d", len(p.snapshot()))
		}
	})

	t.Run("already denied before Finish sends nothing", func(t *testing.T) {
		p := &funnelProvider{}
		a := liveops.NewMemoryAnalytics(p)
		if err := a.SetConsent(liveops.ConsentDenied); err != nil {
			t.Fatal(err)
		}
		f := liveops.NewLoadFunnel(a)
		if f.Finish() || len(p.snapshot()) != 0 {
			t.Fatal("emitted when consent denied")
		}
		if err := a.SetConsent(liveops.ConsentGranted); err != nil {
			t.Fatal(err)
		}
		if f.Flush() || len(p.snapshot()) != 0 {
			t.Fatal("replayed load that finished while consent was denied")
		}
	})

	t.Run("shared Consent manager opt-in grant, deny, GPC, and child mode", func(t *testing.T) {
		p := &funnelProvider{}
		consent := liveops.NewConsentWithOptions(liveops.ConsentOptions{
			Regime: liveops.OptIn,
			Policy: "2026-12",
		})
		an := liveops.NewAnalyticsWithConsent(consent, liveops.AnalyticsPurpose, p)
		defer an.Close()

		f := liveops.NewLoadFunnel(an)
		if f.Finish() || len(p.snapshot()) != 0 {
			t.Fatal("emitted before Consent.GrantAll")
		}
		if err := consent.GrantAll(liveops.ConsentSourcePrompt); err != nil {
			t.Fatal(err)
		}
		if got := len(p.snapshot()); got != 1 {
			t.Fatalf("events after Consent.GrantAll = %d, want 1", got)
		}
		if f.Finish() || f.Flush() || len(p.snapshot()) != 1 {
			t.Fatalf("events after repeat calls = %d, want 1", len(p.snapshot()))
		}

		// Opt-in denial via DenyAll.
		p2 := &funnelProvider{}
		consent2 := liveops.NewConsentWithOptions(liveops.ConsentOptions{Regime: liveops.OptIn, Policy: "2026-12"})
		an2 := liveops.NewAnalyticsWithConsent(consent2, liveops.AnalyticsPurpose, p2)
		defer an2.Close()
		f2 := liveops.NewLoadFunnel(an2)
		if f2.Finish() || len(p2.snapshot()) != 0 {
			t.Fatal("emitted before consent")
		}
		if err := consent2.DenyAll(liveops.ConsentSourcePrompt); err != nil {
			t.Fatal(err)
		}
		if err := consent2.GrantAll(liveops.ConsentSourceSettings); err != nil {
			t.Fatal(err)
		}
		if len(p2.snapshot()) != 0 {
			t.Fatalf("events after DenyAll = %d, want 0", len(p2.snapshot()))
		}

		// Opt-out with GPC stays silent.
		p3 := &funnelProvider{}
		consent3 := liveops.NewConsentWithOptions(liveops.ConsentOptions{Regime: liveops.OptOut, Policy: "2026-12", GPC: true})
		an3 := liveops.NewAnalyticsWithConsent(consent3, liveops.AnalyticsPurpose, p3)
		defer an3.Close()
		f3 := liveops.NewLoadFunnel(an3)
		if f3.Finish() || len(p3.snapshot()) != 0 {
			t.Fatalf("emitted under GPC: events = %d", len(p3.snapshot()))
		}

		// Child mode via AgeGate sends nothing even if GrantAll is called.
		p4 := &funnelProvider{}
		ageGate := liveops.NewAgeGateWithOptions(liveops.AgeGateOptions{ForceChildMode: true})
		consent4 := liveops.NewConsentWithOptions(liveops.ConsentOptions{
			Regime:  liveops.OptIn,
			Policy:  "2026-12",
			AgeGate: ageGate,
		})
		defer consent4.Close()
		an4 := liveops.NewAnalyticsWithConsent(consent4, liveops.AnalyticsPurpose, p4)
		defer an4.Close()
		f4 := liveops.NewLoadFunnel(an4)
		if f4.Finish() || len(p4.snapshot()) != 0 {
			t.Fatal("emitted in child mode")
		}
		_ = consent4.GrantAll(liveops.ConsentSourcePrompt)
		if f4.Flush() || len(p4.snapshot()) != 0 {
			t.Fatalf("emitted in child mode after GrantAll: events = %d", len(p4.snapshot()))
		}
	})
}

func TestLoadFunnelExternalStorageConsentFlush(t *testing.T) {
	p := &funnelProvider{}
	var an *liveops.Analytics
	var f *liveops.LoadFunnel
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		an = liveops.NewAnalytics(cx.Storage(), "liveops.consent.test", p)
		f = liveops.NewLoadFunnel(an)
		return core.View{}
	})

	if f.Finish() || len(p.snapshot()) != 0 {
		t.Fatal("emitted before storage consent")
	}
	// Simulate another instance persisting consent directly in core.Storage.
	app.Post(func() {
		if err := app.Storage().SetItem("liveops.consent.test", "granted"); err != nil {
			t.Errorf("SetItem: %v", err)
		}
	})
	app.Settle()

	if !f.Flush() || len(p.snapshot()) != 1 {
		t.Fatalf("Flush after external storage grant: events = %d, want 1", len(p.snapshot()))
	}
	if f.Flush() || f.Finish() || len(p.snapshot()) != 1 {
		t.Fatalf("second Flush emitted again: events = %d, want 1", len(p.snapshot()))
	}
}

func TestLoadFunnelEmitsOnceAndHandlesNil(t *testing.T) {
	var nilFunnel *liveops.LoadFunnel
	nilFunnel.Mark("download")
	nilFunnel.MarkLoader("download_start", 10)
	nilFunnel.SetBytes(100)
	nilFunnel.SetGPUBackend("webgpu")
	nilFunnel.SetPageHidden(true)
	nilFunnel.SetFirstAssetGroupDuration(time.Second)
	nilFunnel.RecordStartup(liveops.LoadStartup{})
	nilFunnel.SyncStartup()
	nilFunnel.AttachHost(nil)
	nilFunnel.HandleHostEvent(map[string]any{"stage": "download_start", "ms": 10.0})
	nilFunnel.Close()
	if nilFunnel.Finish() || nilFunnel.Flush() {
		t.Fatal("nil funnel returned true")
	}

	f := liveops.NewLoadFunnel(nil)
	f.Mark("download")
	f.Mark("compile")
	if f.Finish() || f.Flush() {
		t.Fatal("nil analytics emitted")
	}
}

func TestLoadFunnelPageHiddenFlag(t *testing.T) {
	t.Run("latches true even after returning visible before Finish", func(t *testing.T) {
		p := &funnelProvider{}
		a := liveops.NewMemoryAnalytics(p)
		if err := a.SetConsent(liveops.ConsentGranted); err != nil {
			t.Fatal(err)
		}
		f := liveops.NewLoadFunnel(a)
		f.SetPageHidden(true)
		f.SetPageHidden(false)
		if !f.Finish() {
			t.Fatal("Finish() = false")
		}
		assertPropBool(t, p.snapshot()[0].Properties, "page_hidden", true)
	})

	t.Run("hiding after Finish does not taint completed load", func(t *testing.T) {
		p := &funnelProvider{}
		a := liveops.NewMemoryAnalytics(p)
		f := liveops.NewLoadFunnel(a)
		// Finish before consent while never hidden.
		if f.Finish() {
			t.Fatal("Finish() = true before consent")
		}
		// Player switches tabs during gameplay before granting consent.
		f.SetPageHidden(true)
		f.SetGPUBackend("should-be-ignored")
		f.SetBytes(999_999)
		if err := a.SetConsent(liveops.ConsentGranted); err != nil {
			t.Fatal(err)
		}
		events := p.snapshot()
		if len(events) != 1 {
			t.Fatalf("events = %d, want 1", len(events))
		}
		assertPropBool(t, events[0].Properties, "page_hidden", false)
		if _, ok := events[0].Properties["gpu_backend"]; ok {
			t.Fatalf("gpu_backend mutated after Finish: %v", events[0].Properties)
		}
		if _, ok := events[0].Properties["bytes"]; ok {
			t.Fatalf("bytes mutated after Finish: %v", events[0].Properties)
		}
	})
}

func TestLoadFunnelStartupIntegration(t *testing.T) {
	t.Run("native startup marks anchored after loader marks when GoStart is unset", func(t *testing.T) {
		p := &funnelProvider{}
		a := liveops.NewMemoryAnalytics(p)
		if err := a.SetConsent(liveops.ConsentGranted); err != nil {
			t.Fatal(err)
		}
		f := liveops.NewLoadFunnel(a)
		f.MarkLoader(liveops.LoadStageDownloadStart, 50)
		f.MarkLoader(liveops.LoadStageDownloadEnd, 550)
		f.MarkLoader(liveops.LoadStageCompileEnd, 700)
		f.RecordStartup(liveops.LoadStartup{
			FirstUpdate:     liveops.LoadStartupMark{Elapsed: 30 * time.Millisecond, Recorded: true},
			FirstFrame:      liveops.LoadStartupMark{Elapsed: 80 * time.Millisecond, Recorded: true},
			FirstAssetGroup: liveops.LoadStartupMark{Elapsed: 210 * time.Millisecond, Recorded: true},
			Playable:        liveops.LoadStartupMark{Elapsed: 350 * time.Millisecond, Recorded: true},
		})
		if !f.Finish() {
			t.Fatal("Finish() = false")
		}
		ev := p.snapshot()[0]
		assertPropInt64(t, ev.Properties, "download_ms", 500)
		assertPropInt64(t, ev.Properties, "compile_ms", 150)
		assertPropInt64(t, ev.Properties, "first_update_ms", 730)
		assertPropInt64(t, ev.Properties, "first_frame_ms", 780)
		assertPropInt64(t, ev.Properties, "first_asset_group_load_ms", 210)
		assertPropInt64(t, ev.Properties, "playable_ms", 1050)
		assertPropInt64(t, ev.Properties, "total_ms", 1050)
	})

	t.Run("native-only startup marks with no loader marks", func(t *testing.T) {
		p := &funnelProvider{}
		a := liveops.NewMemoryAnalytics(p)
		if err := a.SetConsent(liveops.ConsentGranted); err != nil {
			t.Fatal(err)
		}
		f := liveops.NewLoadFunnel(a)
		f.RecordStartup(liveops.LoadStartup{
			FirstFrame:      liveops.LoadStartupMark{Elapsed: 42 * time.Millisecond, Recorded: true},
			FirstAssetGroup: liveops.LoadStartupMark{Elapsed: 120 * time.Millisecond, Recorded: true},
			Playable:        liveops.LoadStartupMark{Elapsed: 190 * time.Millisecond, Recorded: true},
		})
		f.SetGPUBackend("metal")
		if !f.Finish() {
			t.Fatal("Finish() = false")
		}
		ev := p.snapshot()[0]
		assertPropInt64(t, ev.Properties, "first_frame_ms", 42)
		assertPropInt64(t, ev.Properties, "first_asset_group_load_ms", 120)
		assertPropInt64(t, ev.Properties, "playable_ms", 190)
		assertPropInt64(t, ev.Properties, "total_ms", 190)
		assertPropString(t, ev.Properties, "gpu_backend", "metal")
	})

	t.Run("SyncStartup imports process startup timings when available", func(t *testing.T) {
		p := &funnelProvider{}
		a := liveops.NewMemoryAnalytics(p)
		if err := a.SetConsent(liveops.ConsentGranted); err != nil {
			t.Fatal(err)
		}
		gamedebug.MarkPlayable()
		snap := gamedebug.StartupTimings()

		f := liveops.NewLoadFunnel(a)
		f.SyncStartup()
		if !f.Finish() {
			t.Fatal("Finish() = false")
		}
		ev := p.snapshot()[0]
		if err := analytics.ValidateEvent(ev, analytics.DefaultLimits()); err != nil {
			t.Fatalf("ValidateEvent failed: %v", err)
		}
		if snap.Playable.Recorded {
			assertPropInt64(t, ev.Properties, "playable_ms", snap.Playable.Elapsed.Milliseconds())
		}
	})
}

func TestLoadFunnelHandleHostEventEdgeCases(t *testing.T) {
	p := &funnelProvider{}
	an := liveops.NewMemoryAnalytics(p)
	if err := an.SetConsent(liveops.ConsentGranted); err != nil {
		t.Fatal(err)
	}
	f := liveops.NewLoadFunnel(an)

	// Malformed/unexpected payloads must not panic.
	f.HandleHostEvent(nil)
	f.HandleHostEvent("unexpected")
	f.HandleHostEvent(123)
	f.HandleHostEvent([]any{
		"ignore-non-map",
		map[string]any{"stage": "download_start", "ms": json.Number("15")},
		map[string]any{"stage": "download_end", "elapsedMs": math.NaN(), "bytes": -50.0},
		map[string]any{"stage": "download_end", "elapsed_ms": json.Number("215"), "loaded": json.Number("2048")},
		map[string]any{"gpu_backend": "webgpu", "page_hidden": true},
	})
	f.HandleHostEvent([]map[string]any{
		{"stage": "compile_end", "ms": 315.0},
	})

	if !f.Finish() {
		t.Fatal("Finish() = false")
	}
	ev := p.snapshot()[0]
	if err := analytics.ValidateEvent(ev, analytics.DefaultLimits()); err != nil {
		t.Fatalf("ValidateEvent failed: %v", err)
	}
	assertPropInt64(t, ev.Properties, "download_start_ms", 15)
	assertPropInt64(t, ev.Properties, "download_end_ms", 215)
	assertPropInt64(t, ev.Properties, "compile_end_ms", 315)
	assertPropInt64(t, ev.Properties, "download_ms", 200)
	assertPropInt64(t, ev.Properties, "compile_ms", 100)
	assertPropInt64(t, ev.Properties, "bytes", 2048)
	assertPropString(t, ev.Properties, "gpu_backend", "webgpu")
	assertPropBool(t, ev.Properties, "page_hidden", true)
}

func TestLoadFunnelHostBridgeIntegration(t *testing.T) {
	host := core.NewHost()
	p := &funnelProvider{}
	an := liveops.NewMemoryAnalytics(p)
	if err := an.SetConsent(liveops.ConsentGranted); err != nil {
		t.Fatal(err)
	}

	var funnel *liveops.LoadFunnel
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		funnel = liveops.NewLoadFunnel(an)
		funnel.AttachHost(cx)
		return core.View{}
	}, nsgotest.Host(host))

	// Send single-stage, camelCase-alias, and batched host bridge events.
	host.Send(liveops.HostEventLoadStage, map[string]any{
		"stage": "pageOpen",
		"ms":    0.0,
	})
	host.Send(liveops.HostEventLoadStage, map[string]any{
		"stages": map[string]any{
			"downloadStart": 30.0,
			"downloadEnd":   630.0,
			"compileEnd":    780.0,
		},
		"bytes":      float64(4_194_304),
		"gpuBackend": "webgl2",
	})
	// Backgrounding the app during loading must latch page_hidden=true.
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleActive})
	app.Settle()

	if !funnel.Finish() {
		t.Fatal("Finish() = false")
	}

	events := p.snapshot()
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	ev := events[0]
	if err := analytics.ValidateEvent(ev, analytics.DefaultLimits()); err != nil {
		t.Fatalf("ValidateEvent failed: %v", err)
	}
	assertPropInt64(t, ev.Properties, "page_open_ms", 0)
	assertPropInt64(t, ev.Properties, "download_start_ms", 30)
	assertPropInt64(t, ev.Properties, "download_end_ms", 630)
	assertPropInt64(t, ev.Properties, "compile_end_ms", 780)
	assertPropInt64(t, ev.Properties, "download_ms", 600)
	assertPropInt64(t, ev.Properties, "compile_ms", 150)
	assertPropInt64(t, ev.Properties, "bytes", 4_194_304)
	assertPropString(t, ev.Properties, "gpu_backend", "webgl2")
	assertPropBool(t, ev.Properties, "page_hidden", true)
}

func TestLoadFunnelBatchProviderIntegration(t *testing.T) {
	var (
		mu       sync.Mutex
		uploaded []liveops.Event
	)
	bp, err := liveops.NewBatchProviderWithOptions(liveops.BatchOptions{
		Path:          filepath.Join(t.TempDir(), "analytics.jsonl"),
		AppVersion:    "1.2.3",
		Platform:      "web",
		Locale:        "en-US",
		FlushInterval: -1,
		Sink: func(batch []byte) error {
			mu.Lock()
			defer mu.Unlock()
			for line := range strings.SplitSeq(strings.TrimSpace(string(batch)), "\n") {
				if line == "" {
					continue
				}
				var ev liveops.Event
				if err := json.Unmarshal([]byte(line), &ev); err != nil {
					return err
				}
				uploaded = append(uploaded, ev)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer bp.Close()

	an := liveops.NewMemoryAnalytics(bp)
	f := liveops.NewLoadFunnel(an)
	f.MarkLoader(liveops.LoadStagePageOpen, 0)
	f.MarkLoader(liveops.LoadStageDownloadStart, 25)
	f.MarkLoader(liveops.LoadStageDownloadEnd, 525)
	f.MarkLoader(liveops.LoadStageCompileEnd, 675)
	f.SetBytes(5_000_000)
	f.SetGPUBackend("webgpu")

	if f.Finish() {
		t.Fatal("Finish() emitted before consent")
	}
	if err := an.SetConsent(liveops.ConsentGranted); err != nil {
		t.Fatal(err)
	}
	if err := an.Flush(); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(uploaded) != 1 {
		t.Fatalf("uploaded events = %d, want 1", len(uploaded))
	}
	ev := uploaded[0]
	if ev.Name != liveops.EventLoad {
		t.Fatalf("event name = %q, want %q", ev.Name, liveops.EventLoad)
	}
	if ev.Session == "" || ev.Install == "" || ev.Seq == 0 {
		t.Fatalf("missing batch session context: %+v", ev)
	}
	if ev.AppVersion != "1.2.3" || ev.Platform != "web" || ev.Locale != "en-US" {
		t.Fatalf("unexpected batch context: %+v", ev)
	}
}

func TestLoadFunnelConcurrentRace(t *testing.T) {
	p := &funnelProvider{}
	a := liveops.NewMemoryAnalytics(p)
	f := liveops.NewLoadFunnel(a)

	var (
		wg       sync.WaitGroup
		emittedN atomic.Int32
	)
	for i := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			f.MarkLoader(liveops.LoadStageDownloadStart, float64(10+id))
			f.MarkLoader(liveops.LoadStageDownloadEnd, float64(100+id))
			f.Mark(liveops.LoadStageFirstFrame)
			f.SetBytes(int64(1000 + id))
			f.SetGPUBackend("webgpu")
			f.SetPageHidden(id%2 == 0)
			if f.Finish() {
				emittedN.Add(1)
			}
			if f.Flush() {
				emittedN.Add(1)
			}
		}(i)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = a.SetConsent(liveops.ConsentGranted)
	}()
	wg.Wait()

	// Ensure flush settled if consent landed after all goroutines exited.
	if f.Flush() {
		emittedN.Add(1)
	}

	if got := len(p.snapshot()); got != 1 {
		t.Fatalf("concurrent emissions = %d, want exactly 1", got)
	}
}

type callbackProvider struct {
	mu     sync.Mutex
	onSend func(liveops.Event) error
	events []liveops.Event
}

func (p *callbackProvider) Send(e liveops.Event) error {
	p.mu.Lock()
	p.events = append(p.events, e)
	fn := p.onSend
	p.mu.Unlock()
	if fn != nil {
		return fn(e)
	}
	return nil
}

func (*callbackProvider) Flush() error { return nil }

func (p *callbackProvider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.events)
}

func TestLoadFunnelCustomStagesDoNotClobberDerivedDurations(t *testing.T) {
	p := &funnelProvider{}
	a := liveops.NewMemoryAnalytics(p)
	if err := a.SetConsent(liveops.ConsentGranted); err != nil {
		t.Fatal(err)
	}
	f := liveops.NewLoadFunnel(a)
	f.MarkLoader(liveops.LoadStageDownloadStart, 100)
	f.MarkLoader(liveops.LoadStageDownloadEnd, 600)
	f.MarkLoader(liveops.LoadStageCompileEnd, 750)
	f.MarkLoader(liveops.LoadStageGoStart, 800)
	f.SetFirstAssetGroupDuration(120 * time.Millisecond)

	// Host or caller sends custom stage names whose "<stage>_ms" collides with
	// derived duration keys.
	f.HandleHostEvent(map[string]any{
		"stages": map[string]any{
			"download":               99999.0,
			"compile":                99999.0,
			"go_boot":                99999.0,
			"first_asset_group_load": 99999.0,
			"total":                  99999.0,
			"custom_ok":              820.0,
		},
	})
	f.MarkLoader(liveops.LoadStagePlayable, 950)
	if !f.Finish() {
		t.Fatal("Finish() = false, want true")
	}

	ev := p.snapshot()[0]
	if err := analytics.ValidateEvent(ev, analytics.DefaultLimits()); err != nil {
		t.Fatalf("ValidateEvent failed: %v", err)
	}
	assertPropInt64(t, ev.Properties, "download_ms", 500)
	assertPropInt64(t, ev.Properties, "compile_ms", 150)
	assertPropInt64(t, ev.Properties, "go_boot_ms", 50)
	assertPropInt64(t, ev.Properties, "first_asset_group_load_ms", 120)
	assertPropInt64(t, ev.Properties, "total_ms", 950)
	assertPropInt64(t, ev.Properties, "custom_ok_ms", 820)
}

func TestLoadFunnelOversizedHostPayloadAndUTF8GPUBackend(t *testing.T) {
	p := &funnelProvider{}
	a := liveops.NewMemoryAnalytics(p)
	if err := a.SetConsent(liveops.ConsentGranted); err != nil {
		t.Fatal(err)
	}
	f := liveops.NewLoadFunnel(a)

	// Oversized stages map must still retain canonical stages and stay valid.
	bigStages := make(map[string]any, 2000)
	for i := range 2000 {
		bigStages[fmt.Sprintf("noise_%04d", i)] = float64(i)
	}
	bigStages["downloadStart"] = 50.0
	bigStages["downloadEnd"] = 450.0
	bigStages["compileEnd"] = 550.0

	f.HandleHostEvent(map[string]any{
		"stages": bigStages,
		"bytes":  -10,
		"loaded": uint32(8192),
	})

	// Multi-byte UTF-8 gpu_backend exceeding 256 bytes must truncate cleanly.
	longUTF8 := strings.Repeat("日", 100) // 300 bytes
	f.SetGPUBackend(longUTF8)

	if !f.Finish() {
		t.Fatal("Finish() = false, want true")
	}
	ev := p.snapshot()[0]
	if err := analytics.ValidateEvent(ev, analytics.DefaultLimits()); err != nil {
		t.Fatalf("ValidateEvent failed: %v", err)
	}
	assertPropInt64(t, ev.Properties, "download_start_ms", 50)
	assertPropInt64(t, ev.Properties, "download_end_ms", 450)
	assertPropInt64(t, ev.Properties, "compile_end_ms", 550)
	assertPropInt64(t, ev.Properties, "download_ms", 400)
	assertPropInt64(t, ev.Properties, "compile_ms", 100)
	assertPropInt64(t, ev.Properties, "bytes", 8192)
	gpu, ok := ev.Properties["gpu_backend"].(string)
	if !ok || !utf8.ValidString(gpu) || len(gpu) == 0 || len(gpu) > analytics.DefaultMaxPropertyStringLength {
		t.Fatalf("gpu_backend invalid UTF-8 or length: len=%d valid=%v", len(gpu), utf8.ValidString(gpu))
	}
}

func TestLoadFunnelCloseReentrantProviderAndRevocationEdgeCases(t *testing.T) {
	t.Run("Close while pending drops cleanly and does not emit on later grant", func(t *testing.T) {
		p := &funnelProvider{}
		a := liveops.NewMemoryAnalytics(p)
		f := liveops.NewLoadFunnel(a)
		if f.Finish() {
			t.Fatal("emitted before consent")
		}
		f.Close()
		if err := a.SetConsent(liveops.ConsentGranted); err != nil {
			t.Fatal(err)
		}
		if f.Flush() || len(p.snapshot()) != 0 {
			t.Fatalf("emitted after Close: events = %d", len(p.snapshot()))
		}
	})

	t.Run("ApplyGPC while pending drops cleanly", func(t *testing.T) {
		p := &funnelProvider{}
		consent := liveops.NewConsentWithOptions(liveops.ConsentOptions{Regime: liveops.OptIn, Policy: "2026-12"})
		an := liveops.NewAnalyticsWithConsent(consent, liveops.AnalyticsPurpose, p)
		defer an.Close()

		f := liveops.NewLoadFunnel(an)
		if f.Finish() {
			t.Fatal("emitted before consent")
		}
		if err := consent.ApplyGPC(); err != nil {
			t.Fatal(err)
		}
		if err := consent.GrantAll(liveops.ConsentSourceSettings); err != nil {
			t.Fatal(err)
		}
		if f.Flush() || len(p.snapshot()) != 0 {
			t.Fatalf("emitted after ApplyGPC: events = %d", len(p.snapshot()))
		}
	})

	t.Run("nil provider at Finish still drops on revocation", func(t *testing.T) {
		a := liveops.NewMemoryAnalytics(nil)
		if err := a.SetConsent(liveops.ConsentGranted); err != nil {
			t.Fatal(err)
		}
		f := liveops.NewLoadFunnel(a)
		if f.Finish() {
			t.Fatal("Finish() = true with nil provider")
		}
		if err := a.SetConsent(liveops.ConsentDenied); err != nil {
			t.Fatal(err)
		}
		p := &funnelProvider{}
		a.SetProvider(p)
		if err := a.SetConsent(liveops.ConsentGranted); err != nil {
			t.Fatal(err)
		}
		if f.Flush() || len(p.snapshot()) != 0 {
			t.Fatalf("replayed load after revocation: events = %d", len(p.snapshot()))
		}
	})

	t.Run("re-entrant provider callback does not deadlock or double-emit", func(t *testing.T) {
		var f *liveops.LoadFunnel
		var a *liveops.Analytics
		p := &callbackProvider{}
		p.onSend = func(liveops.Event) error {
			f.Flush()
			f.Finish()
			f.Close()
			_ = a.SetConsent(liveops.ConsentDenied)
			return nil
		}
		a = liveops.NewMemoryAnalytics(p)
		f = liveops.NewLoadFunnel(a)
		if f.Finish() {
			t.Fatal("emitted before consent")
		}
		if err := a.SetConsent(liveops.ConsentGranted); err != nil {
			t.Fatal(err)
		}
		if got := p.count(); got != 1 {
			t.Fatalf("events = %d, want 1", got)
		}
	})

	t.Run("concurrent Flush racing SetConsent never loses wakeup", func(t *testing.T) {
		for range 50 {
			p := &funnelProvider{}
			a := liveops.NewMemoryAnalytics(p)
			f := liveops.NewLoadFunnel(a)
			if f.Finish() {
				t.Fatal("emitted before consent")
			}
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				for range 20 {
					f.Flush()
				}
			}()
			go func() {
				defer wg.Done()
				_ = a.SetConsent(liveops.ConsentGranted)
			}()
			wg.Wait()
			if got := len(p.snapshot()); got != 1 {
				t.Fatalf("lost consent-grant wakeup: events = %d, want 1", got)
			}
		}
	})
}

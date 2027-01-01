package profiler

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func TestSetOpenBumpsSeqAndNotifiesOnChange(t *testing.T) {
	notified := 0
	s := New(Host{Notify: func() { notified++ }})
	seq0 := s.Seq()

	s.SetOpen(true)
	if s.Seq() <= seq0 || notified != 1 {
		t.Fatalf("SetOpen(true): Seq %d -> %d, notified %d times, want a larger Seq and 1 notification", seq0, s.Seq(), notified)
	}
	seq1 := s.Seq()
	s.SetOpen(true)
	if s.Seq() != seq1 || notified != 1 {
		t.Fatalf("SetOpen(true) again: Seq %d -> %d, notified %d times, want no change", seq1, s.Seq(), notified)
	}
}

// TestBackgroundFetchChangesTheEditorOnlyThroughPost opens the panel on a remote game before any view is mounted: the fetch runs on a goroutine of its own, so it must hand its refresh to Host.Post rather than call Host.Notify beside the goroutine that owns the editor.
func TestBackgroundFetchChangesTheEditorOnlyThroughPost(t *testing.T) {
	client := &fakeProfilerClient{fn: func(_ context.Context, name string, _ json.RawMessage) (json.RawMessage, error) {
		if name == mcp.ToolPerfFrameSpans {
			return json.RawMessage(`{"configured":true,"frame":7}`), nil
		}
		return json.RawMessage(`{}`), nil
	}}
	var notified atomic.Int32
	posted := make(chan func(), 1)
	s := New(Host{Notify: func() { notified.Add(1) }, Post: func(fn func()) { posted <- fn }})
	s.Attach(client, false, "test")
	before := notified.Load()
	s.SetOpen(true)
	var refresh func()
	select {
	case refresh = <-posted:
	case <-time.After(10 * time.Second):
		t.Fatal("the background fetch posted no refresh")
	}
	if got := notified.Load(); got != before+1 {
		t.Fatalf("%d notifications before the posted refresh ran, want only SetOpen's own", got-before)
	}
	if spans := s.Snapshot().FlameSpans; spans == nil || spans.Frame != 7 {
		t.Fatalf("FlameSpans = %+v, want the fetched frame 7", spans)
	}
	refresh()
	if got := notified.Load(); got != before+2 {
		t.Fatalf("%d notifications after the posted refresh ran, want 2", got-before)
	}
}

func TestNilStateIsDisconnected(t *testing.T) {
	var s *State
	s.SetOpen(true)
	s.SetScope(nil)
	if s.Open() || s.Connected() || s.PlayActive() || s.Seq() != 0 || s.Metric() != MetricFrame {
		t.Fatal("nil State reports state")
	}
	if err := s.Poll(context.Background()); err != ErrNotConnected {
		t.Fatalf("nil State Poll = %v, want ErrNotConnected", err)
	}
}

func TestProfilerOverflowAndSanitizeHelpers(t *testing.T) {
	if got := msToDuration(math.NaN()); got != 0 {
		t.Fatalf("msToDuration(NaN) = %v, want 0", got)
	}
	if got := msToDuration(math.Inf(1)); got != 0 {
		t.Fatalf("msToDuration(+Inf) = %v, want 0", got)
	}
	if got := msToDuration(-5); got != 0 {
		t.Fatalf("msToDuration(-5) = %v, want 0", got)
	}
	if got := msToDuration(1e18); got <= 0 || got > time.Duration(math.MaxInt64) {
		t.Fatalf("msToDuration(1e18) overflowed: %v", got)
	}

	hugeHeap := uint64(1) << 63
	got := formatUintBytes(hugeHeap)
	if !strings.HasSuffix(got, " GiB") || strings.HasPrefix(got, "0") || strings.HasPrefix(got, "-") {
		t.Fatalf("formatUintBytes(1<<63) = %q, want positive GiB", got)
	}

	zones := sortZones([]mcp.PerfZoneInfo{
		{Name: "nan_zone", LastMs: math.NaN(), AvgMs: math.Inf(1)},
		{Name: "real_zone", LastMs: 2.5, AvgMs: 1.5},
	})
	if len(zones) != 2 || zones[0].Name != "real_zone" || zones[1].LastMs != 0 || zones[1].AvgMs != 0 {
		t.Fatalf("sortZones with NaN/Inf = %+v", zones)
	}
}

func TestGPUResourceKindBadge(t *testing.T) {
	p := theme.Dark()
	if tag, bg, fg := gpuResourceKindBadge(render3d.GPUResourceTexture, p); tag != "TEX" || bg != p.Accent.Fill || fg != p.Accent.Fg {
		t.Fatalf("texture badge = (%q, %v, %v), want TEX with Accent", tag, bg, fg)
	}
	if tag, bg, fg := gpuResourceKindBadge(render3d.GPUResourceBuffer, p); tag != "BUF" || bg != p.Changed.Fill || fg != p.Changed.Fg {
		t.Fatalf("buffer badge = (%q, %v, %v), want BUF with Changed", tag, bg, fg)
	}
	if tag, bg, fg := gpuResourceKindBadge(render3d.GPUResourcePipeline, p); tag != "PIPE" || bg != p.Agent.Fill || fg != p.Agent.Fg {
		t.Fatalf("pipeline badge = (%q, %v, %v), want PIPE with Agent", tag, bg, fg)
	}
}

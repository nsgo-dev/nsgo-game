package profiler

import (
	"context"
	"encoding/json"
	"math"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
)

func TestFlamegraphLayoutEdgeCasesAndHitTesting(t *testing.T) {
	// Empty and nil snapshots never panic or emit rects.
	if l := layoutFlamegraph(nil, 400, 0, 1); len(l.Rects) != 0 || l.TotalMs != 0 {
		t.Fatalf("nil layout = %+v", l)
	}
	if l := layoutFlamegraph(&mcp.PerfFrameSpansResult{Configured: true, Frame: 1}, 400, 0, 1); len(l.Rects) != 0 || l.TotalMs != 0 {
		t.Fatalf("empty layout = %+v", l)
	}
	// Zero-duration frame handles zero-division cleanly.
	zeroDur := &mcp.PerfFrameSpansResult{
		Configured:      true,
		Frame:           1,
		TotalDurationMs: 0,
		CPUSpans:        []mcp.PerfFrameCPUSpan{{Name: "zero", Depth: 0, StartMs: 0, DurationMs: 0}},
	}
	if l := layoutFlamegraph(zeroDur, 400, 0, 1); len(l.Rects) != 0 || l.TotalMs != 0 {
		t.Fatalf("zero-duration layout = %+v", l)
	}

	// Deep nesting + narrow span + aligned GPU pass + NaN/Inf zoom bounds clamping.
	fs := &mcp.PerfFrameSpansResult{
		Configured:      true,
		Frame:           7,
		TotalDurationMs: 10.0,
		CPUSpans: []mcp.PerfFrameCPUSpan{
			{Name: "frame", Depth: 0, StartMs: 0, DurationMs: 10.0, SelfMs: 1.0},
			{Name: "update", Depth: 1, StartMs: 0, DurationMs: 4.0, SelfMs: 2.0},
			{Name: "physics", Depth: 2, StartMs: 1.0, DurationMs: 2.0, SelfMs: 1.999},
			{Name: "narrow_leaf", Depth: 5, StartMs: 2.5, DurationMs: 0.001, SelfMs: 0.001},
		},
		GPUPasses: []mcp.PerfFrameGPUPassSpan{
			{Name: "shadows", StartMs: 4.0, DurationMs: 2.0, DrawCalls: 14},
			{Name: "opaque", StartMs: 6.0, DurationMs: 4.0, DrawCalls: 42},
		},
	}

	layout := layoutFlamegraph(fs, 500, math.NaN(), math.Inf(1))
	if layout.ViewStart != 0 || layout.ViewEnd != 1 {
		t.Fatalf("expected NaN/Inf zoom bounds clamped to [0, 1], got [%v, %v]", layout.ViewStart, layout.ViewEnd)
	}
	if layout.MaxDepth != 5 || len(layout.Rects) != 6 {
		t.Fatalf("layout depth=%d rects=%d, want 5, 6", layout.MaxDepth, len(layout.Rects))
	}
	// Narrow span is clamped to at least flameMinSpanWidth so it remains visible and clickable.
	var narrow flameRect
	for _, r := range layout.Rects {
		if r.Name == "narrow_leaf" {
			narrow = r
		}
	}
	if !(narrow.W >= flameMinSpanWidth) {
		t.Fatalf("narrow_leaf width = %v, want >= %v", narrow.W, flameMinSpanWidth)
	}

	// Hit test CPU depth 0 span and GPU pass span.
	cpuHit := hitTestFlamegraph(layout, 25, layout.CPUTopY+5)
	if cpuHit == nil || cpuHit.Track != "cpu" || cpuHit.Index != 0 {
		t.Fatalf("cpuHit = %+v, want cpu index 0", cpuHit)
	}
	gpuHit := hitTestFlamegraph(layout, 400, layout.GPUTopY+5)
	if gpuHit == nil || gpuHit.Track != "gpu" || gpuHit.Index != 1 {
		t.Fatalf("gpuHit = %+v, want gpu index 1 (opaque)", gpuHit)
	}
	if miss := hitTestFlamegraph(layout, 25, 2); miss != nil {
		t.Fatalf("expected nil hit in ruler area, got %+v", miss)
	}
}

func TestFlameZoomPanBoundsClamping(t *testing.T) {
	s := New(Host{Notify: func() {}})
	s.ZoomFlame(math.NaN(), 0.5)
	s.ZoomFlame(-1, 0.5)
	if s.Snapshot().FlameViewStart != 0 || s.Snapshot().FlameViewEnd != 1 {
		t.Fatal("invalid zoom mutated view window")
	}

	s.ZoomFlame(0.5, 0.5)
	snap := s.Snapshot()
	if !(math.Abs(snap.FlameViewStart-0.25) <= 1e-6) || !(math.Abs(snap.FlameViewEnd-0.75) <= 1e-6) {
		t.Fatalf("zoomed window = [%v, %v], want [0.25, 0.75]", snap.FlameViewStart, snap.FlameViewEnd)
	}

	// Pan far left clamps cleanly to [0, 0.5].
	s.PanFlame(-10)
	snap = s.Snapshot()
	if snap.FlameViewStart != 0 || !(math.Abs(snap.FlameViewEnd-0.5) <= 1e-6) {
		t.Fatalf("left-clamped window = [%v, %v], want [0, 0.5]", snap.FlameViewStart, snap.FlameViewEnd)
	}

	// Pan far right clamps cleanly to [0.5, 1].
	s.PanFlame(10)
	snap = s.Snapshot()
	if !(math.Abs(snap.FlameViewStart-0.5) <= 1e-6) || snap.FlameViewEnd != 1 {
		t.Fatalf("right-clamped window = [%v, %v], want [0.5, 1]", snap.FlameViewStart, snap.FlameViewEnd)
	}

	s.ResetFlameZoom()
	snap = s.Snapshot()
	if snap.FlameViewStart != 0 || snap.FlameViewEnd != 1 {
		t.Fatalf("reset window = [%v, %v], want [0, 1]", snap.FlameViewStart, snap.FlameViewEnd)
	}
}

func TestFilterAndSortMemoryAssets(t *testing.T) {
	raw := mcp.PerfMemoryAssetsResult{
		Configured:  true,
		TotalBytes:  7 << 20,
		TotalAssets: 4,
		Assets: []mcp.PerfMemoryAsset{
			{Group: "ui", Name: "font.ttf", Kind: "other", Domain: "ram", Bytes: 512 << 10, Share: 7.1},
			{Group: "level1", Name: "sky.png", Kind: "image", Domain: "vram", Bytes: 4 << 20, Share: 57.1},
			{Group: "audio", Name: "bgm.pcm", Kind: "audio", Domain: "ram", Bytes: 2 << 20, Share: 28.6},
			{Group: "level1", Name: "atlas.png", Kind: "atlas", Domain: "vram", Bytes: 512 << 10, Share: 7.1},
		},
	}

	byBytesDesc := filterAndSortMemoryAssets(raw, "", "", MemorySortBytes, true)
	if byBytesDesc.Assets[0].Name != "sky.png" || byBytesDesc.Assets[1].Name != "bgm.pcm" {
		t.Fatalf("bytes desc = %+v", byBytesDesc.Assets)
	}

	byNameAsc := filterAndSortMemoryAssets(raw, "", "", MemorySortName, false)
	if byNameAsc.Assets[0].Name != "atlas.png" || byNameAsc.Assets[3].Name != "sky.png" {
		t.Fatalf("name asc = %+v", byNameAsc.Assets)
	}

	filtered := filterAndSortMemoryAssets(raw, "image", "sky", MemorySortBytes, true)
	if filtered.MatchedAssets != 1 || filtered.Assets[0].Name != "sky.png" {
		t.Fatalf("filtered = %+v", filtered)
	}
}

func TestFlameRequiredHeightAndRuneSafeTruncation(t *testing.T) {
	// Deep CPU nesting (12 depths) must grow requiredFlameHeight past the 132 pt minimum
	// so both deep CPU scopes and the GPU pass lane remain visible and hit-testable.
	spans := make([]mcp.PerfFrameCPUSpan, 12)
	for i := range spans {
		spans[i] = mcp.PerfFrameCPUSpan{Name: "depth", Depth: i, StartMs: 0, DurationMs: 10}
	}
	fs := &mcp.PerfFrameSpansResult{
		Frame:           1,
		TotalDurationMs: 10,
		CPUSpans:        spans,
		GPUPasses:       []mcp.PerfFrameGPUPassSpan{{Name: "opaque", StartMs: 2, DurationMs: 5}},
	}
	h := requiredFlameHeight(fs)
	if !(h > 132) {
		t.Fatalf("requiredFlameHeight for 12 depths = %v, want > 132", h)
	}
	layout := layoutFlamegraph(fs, 600, 0, 1)
	if !(h >= layout.TotalH) {
		t.Fatalf("requiredFlameHeight %v < layout.TotalH %v", h, layout.TotalH)
	}
	if hit := hitTestFlamegraph(layout, 200, layout.GPUTopY+5); hit == nil || hit.Track != "gpu" {
		t.Fatalf("expected GPU pass hit at deep layout y=%v, got %+v", layout.GPUTopY+5, hit)
	}

	// UTF-8 rune-safe truncation must never split multi-byte characters.
	truncated := truncateRunes("中文作用域名称_physics", 5)
	if !utf8.ValidString(truncated) {
		t.Fatalf("truncateRunes produced invalid UTF-8: %q", truncated)
	}
	if got := len([]rune(truncated)); got != 5 {
		t.Fatalf("truncateRunes rune count = %d (%q), want 5", got, truncated)
	}
}

type fakeProfilerClient struct {
	mu    sync.Mutex
	calls map[string]int
	fn    func(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error)
}

func (f *fakeProfilerClient) CallTool(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
	f.mu.Lock()
	if f.calls == nil {
		f.calls = make(map[string]int)
	}
	f.calls[name]++
	fn := f.fn
	f.mu.Unlock()
	return fn(ctx, name, args)
}

func (f *fakeProfilerClient) Close() error { return nil }

func (f *fakeProfilerClient) count(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[name]
}

func TestProfilerPollSkipsInactiveTabsPreservesPinnedFrameAndGuardsStaleRace(t *testing.T) {
	evicted := false
	blockFrameSpans := make(chan struct{})
	inFrameSpans := make(chan struct{}, 1)
	shouldBlock := false

	var mu sync.Mutex
	client := &fakeProfilerClient{
		fn: func(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
			switch name {
			case mcp.ToolPerfReadout:
				return json.Marshal(mcp.PerfReadoutResult{
					FPS: 60,
					Sources: mcp.PerfSources{
						Profiler: true,
						Memory:   true,
					},
				})
			case mcp.ToolPerfZones:
				return json.Marshal(mcp.PerfZonesResult{})
			case mcp.ToolPerfMemoryAssets:
				return json.Marshal(mcp.PerfMemoryAssetsResult{
					Configured:  true,
					TotalBytes:  1024,
					TotalAssets: 1,
					Assets:      []mcp.PerfMemoryAsset{{Group: "g", Name: "tex.png", Kind: "image", Domain: "vram", Bytes: 1024}},
				})
			case mcp.ToolPerfFrameSpans:
				mu.Lock()
				blk := shouldBlock
				ev := evicted
				mu.Unlock()
				if blk {
					select {
					case inFrameSpans <- struct{}{}:
					default:
					}
					<-blockFrameSpans
					return json.Marshal(mcp.PerfFrameSpansResult{
						Configured:      true,
						Frame:           1,
						TotalDurationMs: 5,
						CPUSpans:        []mcp.PerfFrameCPUSpan{{Name: "stale", DurationMs: 5}},
					})
				}
				var req struct {
					Mode  string `json:"mode"`
					Frame int    `json:"frame"`
				}
				_ = json.Unmarshal(args, &req)
				if req.Mode == "spike" {
					return json.Marshal(mcp.PerfFrameSpansResult{
						Configured:      true,
						Frame:           2,
						TotalDurationMs: 24,
						CPUSpans:        []mcp.PerfFrameCPUSpan{{Name: "spike_scope", DurationMs: 24}},
						AvailableFrames: []mcp.PerfFrameSpanSummary{{Frame: 1, DurationMs: 5}, {Frame: 2, DurationMs: 24}},
					})
				}
				if req.Frame == 2 && ev {
					// Simulate frame 2 evicted from the live ring buffer: Frame==0, newer AvailableFrames.
					return json.Marshal(mcp.PerfFrameSpansResult{
						Configured:      true,
						Frame:           0,
						AvailableFrames: []mcp.PerfFrameSpanSummary{{Frame: 125, DurationMs: 6}, {Frame: 126, DurationMs: 7}},
					})
				}
				return json.Marshal(mcp.PerfFrameSpansResult{
					Configured:      true,
					Frame:           3,
					TotalDurationMs: 4,
					CPUSpans:        []mcp.PerfFrameCPUSpan{{Name: "latest_scope", DurationMs: 4}},
					AvailableFrames: []mcp.PerfFrameSpanSummary{{Frame: 1, DurationMs: 5}, {Frame: 2, DurationMs: 24}, {Frame: 3, DurationMs: 4}},
				})
			}
			return json.RawMessage(`{}`), nil
		},
	}

	st := New(Host{Notify: func() {}})
	st.Attach(client, true, "test")

	// 1. Panel closed: Poll must NOT call game_perf_frame_spans or game_perf_memory_assets.
	if err := st.Poll(context.Background()); err != nil {
		t.Fatalf("closed Poll: %v", err)
	}
	if client.count(mcp.ToolPerfFrameSpans) != 0 || client.count(mcp.ToolPerfMemoryAssets) != 0 {
		t.Fatalf("closed panel polled flame/memory: spans=%d mem=%d", client.count(mcp.ToolPerfFrameSpans), client.count(mcp.ToolPerfMemoryAssets))
	}

	// 2. Open on MetricFlamegraph and pin spike frame 2.
	st.SetOpen(true)
	st.SetMetric(MetricFlamegraph)
	if _, err := st.SelectSpikeFlameFrame(context.Background()); err != nil {
		t.Fatalf("SelectSpikeFlameFrame: %v", err)
	}
	if got := st.Snapshot().FlameSpans; got == nil || got.Frame != 2 || len(got.CPUSpans) != 1 {
		t.Fatalf("pinned spike = %+v", got)
	}

	// 3. Evict frame 2 from ring buffer and Poll again: pinned frame 2 spans must be preserved
	//    while AvailableFrames updates to the newly retained frames.
	mu.Lock()
	evicted = true
	mu.Unlock()
	if err := st.Poll(context.Background()); err != nil {
		t.Fatalf("evicted Poll: %v", err)
	}
	got := st.Snapshot().FlameSpans
	if got == nil || got.Frame != 2 || len(got.CPUSpans) != 1 || got.CPUSpans[0].Name != "spike_scope" {
		t.Fatalf("pinned spike frame was wiped after ring eviction: %+v", got)
	}
	if len(got.AvailableFrames) != 2 || got.AvailableFrames[0].Frame != 125 {
		t.Fatalf("AvailableFrames not refreshed on evicted poll: %+v", got.AvailableFrames)
	}

	// 4. In-flight Poll race: start Poll that blocks on game_perf_frame_spans, then call SelectSpikeFlameFrame;
	//    when the stale Poll resumes, it must NOT overwrite the newer spike selection.
	mu.Lock()
	shouldBlock = true
	mu.Unlock()
	pollDone := make(chan error, 1)
	go func() {
		pollDone <- st.Poll(context.Background())
	}()
	<-inFrameSpans
	mu.Lock()
	shouldBlock = false
	mu.Unlock()
	if _, err := st.SelectSpikeFlameFrame(context.Background()); err != nil {
		t.Fatalf("concurrent SelectSpikeFlameFrame: %v", err)
	}
	close(blockFrameSpans)
	if err := <-pollDone; err != nil {
		t.Fatalf("blocked Poll returned err: %v", err)
	}
	if got := st.Snapshot().FlameSpans; got == nil || got.Frame != 2 || got.CPUSpans[0].Name != "spike_scope" {
		t.Fatalf("stale Poll overwrote newer flame selection: %+v", got)
	}

	// 5. Switching to MetricMemory triggers immediate memory assets fetch (inEditorPlay runs synchronously).
	st.SetMetric(MetricMemory)
	if snap := st.Snapshot(); snap.MemoryAssets == nil || snap.MemoryAssets.TotalAssets != 1 {
		t.Fatalf("expected immediate memory assets fetch on MetricMemory switch, got %+v", snap.MemoryAssets)
	}
}

func TestFlameSelectionInLatestModePinsFrame(t *testing.T) {
	var mu sync.Mutex
	latest := 40
	client := &fakeProfilerClient{
		fn: func(_ context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
			switch name {
			case mcp.ToolPerfReadout:
				return json.Marshal(mcp.PerfReadoutResult{Sources: mcp.PerfSources{Profiler: true}})
			case mcp.ToolPerfFrameSpans:
				var req struct {
					Frame int `json:"frame"`
				}
				if err := json.Unmarshal(args, &req); err != nil {
					return nil, err
				}
				mu.Lock()
				newest := latest
				mu.Unlock()
				frame := newest
				if req.Frame > 0 {
					frame = req.Frame
				}
				return json.Marshal(mcp.PerfFrameSpansResult{
					Configured:      true,
					Frame:           frame,
					TotalDurationMs: 1,
					CPUSpans:        []mcp.PerfFrameCPUSpan{{Name: "physics", DurationMs: 1, Frame: frame}},
					AvailableFrames: []mcp.PerfFrameSpanSummary{{Frame: newest, DurationMs: 1}},
				})
			}
			return json.RawMessage(`{}`), nil
		},
	}
	advance := func(frame int) {
		mu.Lock()
		latest = frame
		mu.Unlock()
	}

	st := New(Host{Notify: func() {}})
	st.Attach(client, true, "test")
	st.SetOpen(true)
	st.SetMetric(MetricFlamegraph)
	if err := st.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := st.Snapshot().FlameSpans; got == nil || got.Frame != 40 {
		t.Fatalf("latest flame frame = %+v, want 40", got)
	}

	// Hovering a span holds the latest frame on screen while the game advances.
	st.SetFlameHovered(&FlameSpanSelection{Track: "cpu", Index: 0})
	advance(55)
	if err := st.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	snap := st.Snapshot()
	if snap.FlameSpans.Frame != 40 || snap.FlameHovered == nil {
		t.Fatalf("while hovering: frame %d hovered %+v, want frame 40 still hovered", snap.FlameSpans.Frame, snap.FlameHovered)
	}
	if avail := snap.FlameSpans.AvailableFrames; len(avail) != 1 || avail[0].Frame != 55 {
		t.Fatalf("while hovering: available frames %+v, want the game's newest frame 55", avail)
	}

	// Clicking a span pins its frame, so later polls keep the frame and the selection.
	st.SetFlameSelected(&FlameSpanSelection{Track: "cpu", Index: 0})
	st.SetFlameHovered(nil)
	advance(70)
	if err := st.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	snap = st.Snapshot()
	if snap.FlamePinnedFrame != 40 || snap.FlameSpans.Frame != 40 || snap.FlameSelected == nil {
		t.Fatalf("after click: pinned %d frame %d selected %+v, want frame 40 pinned and selected", snap.FlamePinnedFrame, snap.FlameSpans.Frame, snap.FlameSelected)
	}

	// Following the latest frame again drops the pin.
	if _, err := st.SelectFlameFrame(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	if got := st.Snapshot(); got.FlamePinnedFrame != 0 || got.FlameSpans.Frame != 70 {
		t.Fatalf("after Latest: pinned %d frame %d, want 0 and 70", got.FlamePinnedFrame, got.FlameSpans.Frame)
	}
}

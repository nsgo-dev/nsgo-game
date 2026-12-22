package profiler

import (
	"math"
	"testing"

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
	if narrow.W < flameMinSpanWidth {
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
	if math.Abs(snap.FlameViewStart-0.25) > 1e-6 || math.Abs(snap.FlameViewEnd-0.75) > 1e-6 {
		t.Fatalf("zoomed window = [%v, %v], want [0.25, 0.75]", snap.FlameViewStart, snap.FlameViewEnd)
	}

	// Pan far left clamps cleanly to [0, 0.5].
	s.PanFlame(-10)
	snap = s.Snapshot()
	if snap.FlameViewStart != 0 || math.Abs(snap.FlameViewEnd-0.5) > 1e-6 {
		t.Fatalf("left-clamped window = [%v, %v], want [0, 0.5]", snap.FlameViewStart, snap.FlameViewEnd)
	}

	// Pan far right clamps cleanly to [0.5, 1].
	s.PanFlame(10)
	snap = s.Snapshot()
	if math.Abs(snap.FlameViewStart-0.5) > 1e-6 || snap.FlameViewEnd != 1 {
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

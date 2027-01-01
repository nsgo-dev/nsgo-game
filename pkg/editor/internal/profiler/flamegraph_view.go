package profiler

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

const (
	flameRulerHeight     float32 = 22
	flameRowHeight       float32 = 20
	flameRowGap          float32 = 2
	flameLaneHeaderH     float32 = 18
	flameMinSpanWidth    float32 = 2
	flameMinZoomWindow   float64 = 1e-4
	flameTimelineBarArea float32 = 44
)

func fetchFrameSpans(ctx context.Context, client Client, frame int, mode string) (*mcp.PerfFrameSpansResult, error) {
	if client == nil {
		return nil, ErrNotConnected
	}
	payload := map[string]any{}
	if frame > 0 {
		payload["frame"] = frame
	} else if mode == "spike" {
		payload["mode"] = "spike"
	} else {
		payload["mode"] = "latest"
	}
	argBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	raw, err := client.CallTool(ctx, mcp.ToolPerfFrameSpans, json.RawMessage(argBytes))
	if err != nil {
		return nil, err
	}
	var res mcp.PerfFrameSpansResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	sanitizeFrameSpansResult(&res)
	return &res, nil
}

func sanitizeFrameSpansResult(r *mcp.PerfFrameSpansResult) {
	if r == nil {
		return
	}
	if r.TotalDurationNs < 0 {
		r.TotalDurationNs = 0
	}
	r.TotalDurationMs = sanitizeNonNegFloat64(r.TotalDurationMs)
	if r.TotalDurationMs == 0 && r.TotalDurationNs > 0 {
		r.TotalDurationMs = float64(r.TotalDurationNs) / float64(time.Millisecond)
	}
	for i := range r.CPUSpans {
		sp := &r.CPUSpans[i]
		if sp.Depth < 0 {
			sp.Depth = 0
		}
		if sp.StartNs < 0 {
			sp.StartNs = 0
		}
		if sp.DurationNs < 0 {
			sp.DurationNs = 0
		}
		if sp.SelfNs < 0 {
			sp.SelfNs = 0
		}
		sp.StartMs = sanitizeNonNegFloat64(sp.StartMs)
		sp.DurationMs = sanitizeNonNegFloat64(sp.DurationMs)
		sp.SelfMs = sanitizeNonNegFloat64(sp.SelfMs)
	}
	for i := range r.GPUPasses {
		gp := &r.GPUPasses[i]
		if gp.StartNs < 0 {
			gp.StartNs = 0
		}
		if gp.DurationNs < 0 {
			gp.DurationNs = 0
		}
		if gp.DrawCalls < 0 {
			gp.DrawCalls = 0
		}
		gp.StartMs = sanitizeNonNegFloat64(gp.StartMs)
		gp.DurationMs = sanitizeNonNegFloat64(gp.DurationMs)
	}
	for i := range r.AvailableFrames {
		af := &r.AvailableFrames[i]
		if af.DurationNs < 0 {
			af.DurationNs = 0
		}
		af.DurationMs = sanitizeNonNegFloat64(af.DurationMs)
	}
}

func cloneFrameSpansResult(src *mcp.PerfFrameSpansResult) mcp.PerfFrameSpansResult {
	if src == nil {
		return mcp.PerfFrameSpansResult{}
	}
	cp := *src
	cp.CPUSpans = slices.Clone(src.CPUSpans)
	cp.GPUPasses = slices.Clone(src.GPUPasses)
	cp.AvailableFrames = slices.Clone(src.AvailableFrames)
	return cp
}

func (s *State) applyFetchedFlameLocked(pinnedFrame int, fetched *mcp.PerfFrameSpansResult) {
	if fetched == nil {
		return
	}
	// Preserve the already-captured pinned frame after it rolls out of the game's live ring buffer, and hold the latest frame while the pointer rests on one of its spans; either way refresh only the list of currently retained frames.
	keepPinned := pinnedFrame > 0 && fetched.Frame == 0 && s.flameSpans != nil && s.flameSpans.Frame == pinnedFrame
	keepHovered := pinnedFrame == 0 && s.flameHovered != nil && s.flameSpans != nil && s.flameSpans.Frame > 0 && fetched.Frame != s.flameSpans.Frame
	if keepPinned || keepHovered {
		cp := cloneFrameSpansResult(s.flameSpans)
		cp.AvailableFrames = slices.Clone(fetched.AvailableFrames)
		s.flameSpans = &cp
		return
	}
	prevFrame := 0
	if s.flameSpans != nil {
		prevFrame = s.flameSpans.Frame
	}
	s.flameSpans = fetched
	if prevFrame != fetched.Frame {
		s.flameSelected = nil
		s.flameHovered = nil
	}
}

func (s *State) refreshActiveTabAsync(metric Metric) {
	switch metric {
	case MetricFlamegraph, MetricFrame:
		s.dispatchFlameFetch(func(ctx context.Context) error {
			s.mu.Lock()
			client := s.client
			gen := s.generation
			mode := s.flameMode
			pinned := s.flamePinnedFrame
			reqGen := s.flameReqGen
			s.mu.Unlock()
			if client == nil {
				return ErrNotConnected
			}
			res, err := fetchFrameSpans(ctx, client, pinned, mode)
			if err != nil || res == nil {
				return err
			}
			s.mu.Lock()
			updated := false
			if s.generation == gen && s.client == client && s.flameReqGen == reqGen {
				s.applyFetchedFlameLocked(pinned, res)
				s.seq++
				updated = true
			}
			s.mu.Unlock()
			if updated {
				s.notifyFrom(ctx)
			}
			return nil
		})
	case MetricMemory:
		s.dispatchFlameFetch(func(ctx context.Context) error {
			s.mu.Lock()
			client := s.client
			gen := s.generation
			s.mu.Unlock()
			if client == nil {
				return ErrNotConnected
			}
			raw, err := client.CallTool(ctx, mcp.ToolPerfMemoryAssets, json.RawMessage(`{}`))
			if err != nil {
				return err
			}
			var res mcp.PerfMemoryAssetsResult
			if err := json.Unmarshal(raw, &res); err != nil {
				return err
			}
			sanitizeMemoryAssetsResult(&res)
			s.mu.Lock()
			updated := false
			if s.generation == gen && s.client == client {
				s.memoryAssets = &res
				s.seq++
				updated = true
			}
			s.mu.Unlock()
			if updated {
				s.notifyFrom(ctx)
			}
			return nil
		})
	}
}

// SelectFlameFrame fetches and pins a specific 1-based profiled frame (or latest when frame <= 0) for the Flamegraph view.
func (s *State) SelectFlameFrame(ctx context.Context, frame int) (*mcp.PerfFrameSpansResult, error) {
	if s == nil {
		return nil, ErrNotConnected
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	client := s.client
	gen := s.generation
	mode := "latest"
	if frame > 0 {
		mode = "frame"
	} else {
		frame = 0
	}
	s.flameMode = mode
	s.flamePinnedFrame = frame
	s.flameReqGen++
	reqGen := s.flameReqGen
	s.flameSelected = nil
	s.flameHovered = nil
	s.flameViewStart = 0
	s.flameViewEnd = 1
	s.seq++
	s.mu.Unlock()

	if client == nil {
		s.notifyFrom(ctx)
		return nil, ErrNotConnected
	}
	res, err := fetchFrameSpans(ctx, client, frame, mode)
	if err != nil {
		s.notifyFrom(ctx)
		return nil, err
	}
	s.mu.Lock()
	if s.generation == gen && s.client == client && s.flameReqGen == reqGen {
		s.applyFetchedFlameLocked(frame, res)
		s.seq++
	}
	s.mu.Unlock()
	s.notifyFrom(ctx)
	return res, nil
}

// SelectSpikeFlameFrame selects the slowest recorded frame via game_perf_frame_spans(mode="spike").
func (s *State) SelectSpikeFlameFrame(ctx context.Context) (*mcp.PerfFrameSpansResult, error) {
	if s == nil {
		return nil, ErrNotConnected
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	client := s.client
	gen := s.generation
	s.flameMode = "spike"
	s.flamePinnedFrame = 0
	s.flameReqGen++
	reqGen := s.flameReqGen
	s.flameSelected = nil
	s.flameHovered = nil
	s.flameViewStart = 0
	s.flameViewEnd = 1
	s.seq++
	s.mu.Unlock()

	if client == nil {
		s.notifyFrom(ctx)
		return nil, ErrNotConnected
	}
	res, err := fetchFrameSpans(ctx, client, 0, "spike")
	if err != nil {
		s.notifyFrom(ctx)
		return nil, err
	}
	s.mu.Lock()
	if s.generation == gen && s.client == client && s.flameReqGen == reqGen {
		s.flameSpans = res
		if res != nil && res.Frame > 0 {
			s.flamePinnedFrame = res.Frame
		}
		s.seq++
	}
	s.mu.Unlock()
	s.notifyFrom(ctx)
	return res, nil
}

// SelectFlameFrameFromUI selects frame (1-based, or <=0 for latest) and switches to MetricFlamegraph.
func (s *State) SelectFlameFrameFromUI(frame int) {
	if s == nil {
		return
	}
	s.SetOpen(true)
	s.SetMetric(MetricFlamegraph)
	s.dispatchFlameFetch(func(ctx context.Context) error {
		_, err := s.SelectFlameFrame(ctx, frame)
		return err
	})
}

// SelectSpikeFlameFrameFromUI opens the Profiler panel to MetricFlamegraph and loads the slowest spike frame.
func (s *State) SelectSpikeFlameFrameFromUI() {
	if s == nil {
		return
	}
	s.SetOpen(true)
	s.SetMetric(MetricFlamegraph)
	s.dispatchFlameFetch(func(ctx context.Context) error {
		_, err := s.SelectSpikeFlameFrame(ctx)
		return err
	})
}

// SelectLatestFlameFrameFromUI switches the Flamegraph back to following the latest frame.
func (s *State) SelectLatestFlameFrameFromUI() {
	if s == nil {
		return
	}
	s.dispatchFlameFetch(func(ctx context.Context) error {
		_, err := s.SelectFlameFrame(ctx, 0)
		return err
	})
}

// SelectTimelineBarFromUI maps a clicked bar index in the visible Frame chart to an available profiled frame and opens its Flamegraph.
func (s *State) SelectTimelineBarFromUI(visibleBarIdx, visibleCount int) {
	if s == nil || visibleCount <= 0 || visibleBarIdx < 0 || visibleBarIdx >= visibleCount {
		return
	}
	s.mu.Lock()
	var targetFrame int
	if s.flameSpans != nil && len(s.flameSpans.AvailableFrames) > 0 {
		avail := s.flameSpans.AvailableFrames
		// Align the rightmost bar of the visible timeline with the most recent profiled frame.
		fromEnd := (visibleCount - 1) - visibleBarIdx
		idx := len(avail) - 1 - fromEnd
		if idx < 0 {
			idx = 0
		}
		if idx >= len(avail) {
			idx = len(avail) - 1
		}
		targetFrame = avail[idx].Frame
	}
	s.mu.Unlock()
	s.SelectFlameFrameFromUI(targetFrame)
}

func (s *State) dispatchFlameFetch(fn func(ctx context.Context) error) {
	s.mu.Lock()
	client := s.client
	isLocal := client == nil || s.inEditorPlay
	if !isLocal {
		_, isLocal = client.(*bridgeClient)
	}
	s.mu.Unlock()
	if client == nil {
		return
	}
	if bound, ok := client.(scopeBoundClient); ok {
		if targetScope := bound.boundScope(); targetScope != nil && !targetScope.Disposed() {
			targetScope.Post(func() {
				ctx, cancel := context.WithTimeout(withBackground(context.Background()), 2*time.Second)
				_ = fn(ctx)
				cancel()
			})
			return
		}
	}
	if isLocal {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = fn(ctx)
		cancel()
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(withBackground(context.Background()), 2*time.Second)
		_ = fn(ctx)
		cancel()
	}()
}

// SetFlameSelected sets the clicked span in the Flamegraph view. Selecting a span while following the latest frame pins the displayed frame, so the next poll does not replace the frame and clear the selection.
func (s *State) SetFlameSelected(sel *FlameSpanSelection) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if flameSelectionsEqual(s.flameSelected, sel) {
		s.mu.Unlock()
		return
	}
	if sel == nil {
		s.flameSelected = nil
	} else {
		cp := *sel
		s.flameSelected = &cp
		if s.flamePinnedFrame == 0 && s.flameSpans != nil && s.flameSpans.Frame > 0 {
			s.flameMode = "frame"
			s.flamePinnedFrame = s.flameSpans.Frame
			// Drop any poll already fetching the latest frame.
			s.flameReqGen++
		}
	}
	s.seq++
	s.mu.Unlock()
	s.host.Notify()
}

// SetFlameHovered sets the currently hovered span in the Flamegraph view.
func (s *State) SetFlameHovered(sel *FlameSpanSelection) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if flameSelectionsEqual(s.flameHovered, sel) {
		s.mu.Unlock()
		return
	}
	if sel == nil {
		s.flameHovered = nil
	} else {
		cp := *sel
		s.flameHovered = &cp
	}
	s.seq++
	s.mu.Unlock()
	s.host.Notify()
}

// SetFlameZoomWindow sets the normalized horizontal view window [start, end] within [0, 1] with strict NaN/Inf/bounds clamping.
func (s *State) SetFlameZoomWindow(start, end float64) {
	if s == nil {
		return
	}
	start, end = clampFlameWindow(start, end)
	s.mu.Lock()
	changed := math.Abs(s.flameViewStart-start) > 1e-9 || math.Abs(s.flameViewEnd-end) > 1e-9
	if changed {
		s.flameViewStart = start
		s.flameViewEnd = end
		s.seq++
	}
	s.mu.Unlock()
	if changed {
		s.host.Notify()
	}
}

// ZoomFlame zooms the Flamegraph window by factor (< 1 zooms in, > 1 zooms out) around normalized anchor in [0, 1].
func (s *State) ZoomFlame(factor, anchor float64) {
	if s == nil || math.IsNaN(factor) || math.IsInf(factor, 0) || factor <= 0 {
		return
	}
	if math.IsNaN(anchor) || math.IsInf(anchor, 0) {
		anchor = 0.5
	}
	anchor = max(0, min(1, anchor))

	s.mu.Lock()
	curStart, curEnd := clampFlameWindow(s.flameViewStart, s.flameViewEnd)
	s.mu.Unlock()

	curSpan := curEnd - curStart
	newSpan := curSpan * factor
	if newSpan < flameMinZoomWindow {
		newSpan = flameMinZoomWindow
	}
	if newSpan > 1 {
		newSpan = 1
	}
	pivot := curStart + anchor*curSpan
	newStart := pivot - anchor*newSpan
	newEnd := newStart + newSpan
	s.SetFlameZoomWindow(newStart, newEnd)
}

// PanFlame shifts the zoomed Flamegraph window horizontally by deltaFrac (fraction of the current view width).
func (s *State) PanFlame(deltaFrac float64) {
	if s == nil || math.IsNaN(deltaFrac) || math.IsInf(deltaFrac, 0) || deltaFrac == 0 {
		return
	}
	s.mu.Lock()
	curStart, curEnd := clampFlameWindow(s.flameViewStart, s.flameViewEnd)
	s.mu.Unlock()

	span := curEnd - curStart
	shift := deltaFrac * span
	newStart := curStart + shift
	newEnd := curEnd + shift
	if newStart < 0 {
		newEnd -= newStart
		newStart = 0
	}
	if newEnd > 1 {
		newStart -= (newEnd - 1)
		newEnd = 1
	}
	s.SetFlameZoomWindow(newStart, newEnd)
}

// ResetFlameZoom restores the full [0, 1] horizontal flamegraph view.
func (s *State) ResetFlameZoom() {
	s.SetFlameZoomWindow(0, 1)
}

func clampFlameWindow(start, end float64) (float64, float64) {
	if math.IsNaN(start) || math.IsInf(start, 0) {
		start = 0
	}
	if math.IsNaN(end) || math.IsInf(end, 0) {
		end = 1
	}
	if start > end {
		start, end = end, start
	}
	if start < 0 {
		start = 0
	}
	if end > 1 {
		end = 1
	}
	if end-start < flameMinZoomWindow {
		mid := (start + end) * 0.5
		half := flameMinZoomWindow * 0.5
		start = mid - half
		end = mid + half
		if start < 0 {
			start = 0
			end = flameMinZoomWindow
		}
		if end > 1 {
			end = 1
			start = 1 - flameMinZoomWindow
		}
	}
	return start, end
}

func flameSelectionsEqual(a, b *FlameSpanSelection) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	if a == nil {
		return true
	}
	return *a == *b
}

type flameRect struct {
	Track string // "cpu" or "gpu"
	Index int
	Name  string
	X     float32
	Y     float32
	W     float32
	H     float32
	Depth int
}

type flamegraphLayout struct {
	TotalMs   float64
	ViewStart float64
	ViewEnd   float64
	MaxDepth  int
	CPUTopY   float32
	GPUTopY   float32
	TotalH    float32
	Rects     []flameRect
}

func requiredFlameHeight(fs *mcp.PerfFrameSpansResult) float32 {
	const minH float32 = 132
	if fs == nil {
		return minH
	}
	maxDepth := 0
	for _, sp := range fs.CPUSpans {
		if sp.Depth > maxDepth {
			maxDepth = sp.Depth
		}
	}
	cpuRows := maxDepth + 1
	if len(fs.CPUSpans) == 0 {
		cpuRows = 1
	}
	cpuTopY := flameRulerHeight + flameLaneHeaderH
	gpuTopY := cpuTopY + float32(cpuRows)*(flameRowHeight+flameRowGap) + 8 + flameLaneHeaderH
	totalH := gpuTopY + flameRowHeight + 10
	if totalH < minH {
		return minH
	}
	return totalH
}

func truncateRunes(s string, maxChars int) string {
	if maxChars <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxChars {
		return s
	}
	if maxChars == 1 {
		return "…"
	}
	return string(runes[:maxChars-1]) + "…"
}

func layoutFlamegraph(fs *mcp.PerfFrameSpansResult, width float32, viewStart, viewEnd float64) flamegraphLayout {
	vs, ve := clampFlameWindow(viewStart, viewEnd)
	layout := flamegraphLayout{
		ViewStart: vs,
		ViewEnd:   ve,
		CPUTopY:   flameRulerHeight + flameLaneHeaderH,
	}
	if fs == nil || width <= 0 || math.IsNaN(float64(width)) || math.IsInf(float64(width), 0) {
		layout.GPUTopY = layout.CPUTopY + flameRowHeight + flameLaneHeaderH
		layout.TotalH = layout.GPUTopY + flameRowHeight + 8
		return layout
	}

	totalMs := sanitizeNonNegFloat64(fs.TotalDurationMs)
	if totalMs <= 0 && fs.TotalDurationNs > 0 {
		totalMs = float64(fs.TotalDurationNs) / float64(time.Millisecond)
	}
	for _, sp := range fs.CPUSpans {
		end := sanitizeNonNegFloat64(sp.StartMs) + sanitizeNonNegFloat64(sp.DurationMs)
		if end > totalMs {
			totalMs = end
		}
		if sp.Depth > layout.MaxDepth {
			layout.MaxDepth = sp.Depth
		}
	}
	for _, gp := range fs.GPUPasses {
		end := sanitizeNonNegFloat64(gp.StartMs) + sanitizeNonNegFloat64(gp.DurationMs)
		if end > totalMs {
			totalMs = end
		}
	}
	layout.TotalMs = totalMs

	cpuRows := layout.MaxDepth + 1
	if len(fs.CPUSpans) == 0 {
		cpuRows = 1
	}
	layout.GPUTopY = layout.CPUTopY + float32(cpuRows)*(flameRowHeight+flameRowGap) + 8 + flameLaneHeaderH
	layout.TotalH = layout.GPUTopY + flameRowHeight + 10

	if totalMs <= 0 {
		return layout
	}

	viewSpan := ve - vs
	if viewSpan <= 0 {
		return layout
	}

	mapSpan := func(startMs, durMs float64) (x, w float32, ok bool) {
		sNorm := sanitizeNonNegFloat64(startMs) / totalMs
		eNorm := (sanitizeNonNegFloat64(startMs) + sanitizeNonNegFloat64(durMs)) / totalMs
		if eNorm < vs || sNorm > ve {
			return 0, 0, false
		}
		x0 := float32(((sNorm - vs) / viewSpan) * float64(width))
		x1 := float32(((eNorm - vs) / viewSpan) * float64(width))
		if x0 < 0 {
			x0 = 0
		}
		if x1 > width {
			x1 = width
		}
		spanW := x1 - x0
		if spanW < flameMinSpanWidth {
			spanW = flameMinSpanWidth
			if x0+spanW > width {
				x0 = max(float32(0), width-spanW)
			}
		}
		if spanW <= 0 {
			return 0, 0, false
		}
		return x0, spanW, true
	}

	layout.Rects = make([]flameRect, 0, len(fs.CPUSpans)+len(fs.GPUPasses))
	for i, sp := range fs.CPUSpans {
		x, w, ok := mapSpan(sp.StartMs, sp.DurationMs)
		if !ok {
			continue
		}
		depth := max(0, sp.Depth)
		y := layout.CPUTopY + float32(depth)*(flameRowHeight+flameRowGap)
		layout.Rects = append(layout.Rects, flameRect{
			Track: "cpu",
			Index: i,
			Name:  sp.Name,
			X:     x,
			Y:     y,
			W:     w,
			H:     flameRowHeight,
			Depth: depth,
		})
	}
	for i, gp := range fs.GPUPasses {
		x, w, ok := mapSpan(gp.StartMs, gp.DurationMs)
		if !ok {
			continue
		}
		layout.Rects = append(layout.Rects, flameRect{
			Track: "gpu",
			Index: i,
			Name:  gp.Name,
			X:     x,
			Y:     layout.GPUTopY,
			W:     w,
			H:     flameRowHeight,
		})
	}
	return layout
}

func hitTestFlamegraph(layout flamegraphLayout, x, y float32) *FlameSpanSelection {
	// Search backwards so top-drawn / narrower spans win on exact ties.
	for i := len(layout.Rects) - 1; i >= 0; i-- {
		r := layout.Rects[i]
		if x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H {
			return &FlameSpanSelection{Track: r.Track, Index: r.Index}
		}
	}
	return nil
}

func flameSpanColor(name string, track string, p theme.Palette) core.Color {
	if track == "gpu" {
		palette := gpuPassColors(p)
		return palette[hashString(name)%uint32(len(palette))]
	}
	palette := []core.Color{
		p.Accent.Fg,
		p.Changed.Fg,
		p.Added.Fg,
		p.Agent.Fg,
		p.Warning.Fg,
	}
	return palette[hashString(name)%uint32(len(palette))]
}

func hashString(s string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(s))
	return h.Sum32()
}

func drawFlameTimeline(d *core.Drawing, size core.Size, p theme.Palette, s Snapshot) {
	if d == nil || size.Width <= 0 || size.Height <= 0 {
		return
	}
	w := float32(size.Width)
	h := float32(size.Height)

	d.Save()
	d.SetFillColor(p.Bg).FillRect(0, 0, w, h)

	if s.FlameSpans == nil || len(s.FlameSpans.AvailableFrames) == 0 {
		d.Restore()
		return
	}

	frames := s.FlameSpans.AvailableFrames
	maxMs := 20.0
	for _, f := range frames {
		if f.DurationMs > maxMs {
			maxMs = f.DurationMs * 1.1
		}
	}
	if maxMs <= 0 || math.IsNaN(maxMs) || math.IsInf(maxMs, 0) {
		maxMs = 20.0
	}

	// 16.7 ms reference line.
	y16 := h - float32(min(1.0, missedThresholdMs/maxMs))*h
	d.SetStrokeColor(p.LineRaised).SetLineWidth(1).BeginPath().MoveTo(0, y16).LineTo(w, y16).Stroke()

	slotW := w / float32(len(frames))
	gap := float32(1)
	if slotW <= 3 {
		gap = 0
	}
	barW := max(float32(1), slotW-gap)

	for i, f := range frames {
		x := float32(i) * slotW
		bh := float32((max(0.0, f.DurationMs) / maxMs) * float64(h-4))
		if bh < 2 {
			bh = 2
		}
		if bh > h-2 {
			bh = h - 2
		}
		col := ui.Alpha(p.TextFaint, 0.50)
		if f.DurationMs > missedThresholdMs {
			col = p.Removed.Fg
		} else if f.DurationMs > overThresholdMs {
			col = p.Warning.Fg
		}
		if f.Frame == s.FlameSpans.Frame {
			col = p.Accent.Fg
		}
		d.SetFillColor(col).FillRect(x, h-bh, barW, bh)
		if f.Frame == s.FlameSpans.Frame {
			d.SetStrokeColor(p.TextPrimary).SetLineWidth(1.5).BeginPath().Rect(x, 1, max(float32(2), barW), h-2).Stroke()
		}
	}
	d.Restore()
}

func drawFlamegraph(st *State, d *core.Drawing, size core.Size, p theme.Palette, s Snapshot) flamegraphLayout {
	if d == nil || size.Width <= 0 || size.Height <= 0 {
		return flamegraphLayout{}
	}
	w := float32(size.Width)
	h := float32(size.Height)

	d.Save()
	d.SetFillColor(p.Bg).FillRect(0, 0, w, h)

	if s.FlameSpans == nil || !s.FlameSpans.Configured || (len(s.FlameSpans.CPUSpans) == 0 && len(s.FlameSpans.GPUPasses) == 0) {
		msg := st.host.T("profiler.flame.empty")
		if !s.Connected {
			msg = st.host.T("profiler.flame.disconnected")
		}
		d.SetFillColor(p.TextFaint).FillText(msg, 12, h/2+4, core.Font{Size: 12})
		d.Restore()
		return flamegraphLayout{}
	}

	layout := layoutFlamegraph(s.FlameSpans, w, s.FlameViewStart, s.FlameViewEnd)
	if layout.TotalMs <= 0 {
		d.SetFillColor(p.TextFaint).FillText(st.host.T("profiler.flame.zeroDuration"), 12, h/2+4, core.Font{Size: 12})
		d.Restore()
		return layout
	}

	// Time ruler across the top.
	font := core.Font{Family: core.FontMonospace, Size: 10}
	d.SetFillColor(p.Panel).FillRect(0, 0, w, flameRulerHeight)
	d.SetStrokeColor(p.Line).SetLineWidth(1).BeginPath().MoveTo(0, flameRulerHeight).LineTo(w, flameRulerHeight).Stroke()

	startMs := layout.ViewStart * layout.TotalMs
	endMs := layout.ViewEnd * layout.TotalMs
	spanMs := endMs - startMs
	const ticks = 6
	for i := 0; i <= ticks; i++ {
		frac := float64(i) / float64(ticks)
		tx := float32(frac * float64(w))
		tms := startMs + frac*spanMs
		d.SetStrokeColor(p.LineRaised).SetLineWidth(1).BeginPath().MoveTo(tx, 0).LineTo(tx, h).Stroke()
		label := fmt.Sprintf("%.2f ms", tms)
		lx := tx + 3
		if i == ticks {
			lx = max(float32(2), w-float32(len(label))*6.2-4)
		}
		d.SetFillColor(p.TextFaint).FillText(label, lx, 14, font)
	}

	// Track labels.
	d.SetFillColor(p.TextFaint).FillText(st.host.T("profiler.flame.cpuTrack"), 6, flameRulerHeight+13, font)
	d.SetStrokeColor(p.Line).SetLineWidth(1).BeginPath().MoveTo(0, layout.GPUTopY-flameLaneHeaderH).LineTo(w, layout.GPUTopY-flameLaneHeaderH).Stroke()
	d.SetFillColor(p.TextFaint).FillText(st.host.T("profiler.flame.gpuTrack"), 6, layout.GPUTopY-5, font)

	spanFont := core.Font{Family: core.FontMonospace, Size: 10.5}
	for _, r := range layout.Rects {
		col := flameSpanColor(r.Name, r.Track, p)
		fill := ui.Alpha(col, 0.24)
		border := ui.Alpha(col, 0.72)
		isHovered := s.FlameHovered != nil && s.FlameHovered.Track == r.Track && s.FlameHovered.Index == r.Index
		isSelected := s.FlameSelected != nil && s.FlameSelected.Track == r.Track && s.FlameSelected.Index == r.Index
		if isSelected {
			fill = ui.Alpha(col, 0.42)
			border = p.TextPrimary
		} else if isHovered {
			fill = ui.Alpha(col, 0.34)
			border = col
		}
		d.SetFillColor(fill).BeginPath().RoundRect(r.X, r.Y, r.W, r.H, 3).Fill()
		d.SetStrokeColor(border).SetLineWidth(1).BeginPath().RoundRect(r.X, r.Y, r.W, r.H, 3).Stroke()

		if r.W >= 28 {
			label := r.Name
			if r.Track == "cpu" && r.Index < len(s.FlameSpans.CPUSpans) {
				sp := s.FlameSpans.CPUSpans[r.Index]
				if r.W >= 96 {
					label = fmt.Sprintf("%s (%.2f ms)", sp.Name, sp.DurationMs)
				}
			} else if r.Track == "gpu" && r.Index < len(s.FlameSpans.GPUPasses) {
				gp := s.FlameSpans.GPUPasses[r.Index]
				if r.W >= 96 {
					label = fmt.Sprintf("%s (%.2f ms)", gp.Name, gp.DurationMs)
				}
			}
			maxChars := int((r.W - 8) / 6.3)
			if maxChars >= 2 {
				label = truncateRunes(label, maxChars)
				d.SetFillColor(p.TextPrimary).FillText(label, r.X+4, r.Y+13.5, spanFont)
			}
		}
	}

	if len(s.FlameSpans.GPUPasses) == 0 {
		d.SetFillColor(p.TextFaint).FillText(st.host.T("profiler.flame.noGPUPasses"), 6, layout.GPUTopY+13, font)
	}

	d.Restore()
	return layout
}

func flamegraphMainView(cx *core.Scope, st *State, p theme.Palette, snap *core.Memo[Snapshot]) core.Node {
	var timelineW float32
	var lastLayout flamegraphLayout
	var canvasW float32

	prevNextFrame := func(delta int) {
		s := st.Snapshot()
		if s.FlameSpans == nil || len(s.FlameSpans.AvailableFrames) == 0 {
			return
		}
		avail := s.FlameSpans.AvailableFrames
		curIdx := len(avail) - 1
		for i, f := range avail {
			if f.Frame == s.FlameSpans.Frame {
				curIdx = i
				break
			}
		}
		nextIdx := curIdx + delta
		if nextIdx < 0 {
			nextIdx = 0
		}
		if nextIdx >= len(avail) {
			nextIdx = len(avail) - 1
		}
		st.SelectFlameFrameFromUI(avail[nextIdx].Frame)
	}

	return core.View{
		TestID: "profiler-flamegraph-panel",
		Style: core.Style{
			FlexGrow:     1,
			MinHeight:    core.Pt(230),
			Background:   p.Raised,
			CornerRadius: 8,
			BorderWidth:  1,
			BorderColor:  p.LineRaised,
			Padding:      core.Symmetric(8, 12),
			Gap:          8,
			Overflow:     core.Hidden,
		},
		Children: []core.Node{
			// Controls row: frame title, spike/latest/prev/next buttons, zoom controls.
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Height:     core.Pt(28),
					Gap:        6,
				},
				Children: []core.Node{
					core.Text{
						TestID: "profiler-flame-title",
						ContentFunc: func() string {
							s := snap.Get()
							if s.FlameSpans == nil || s.FlameSpans.Frame == 0 {
								return st.host.T("profiler.flame.titleEmpty")
							}
							return st.host.T("profiler.flame.titleFrame",
								l10n.Param("frame", s.FlameSpans.Frame),
								l10n.Param("ms", fmt.Sprintf("%.2f", s.FlameSpans.TotalDurationMs)),
								l10n.Param("cpu", len(s.FlameSpans.CPUSpans)),
								l10n.Param("gpu", len(s.FlameSpans.GPUPasses)),
							)
						},
						Style: core.Style{
							FontFamily:  core.FontMonospace,
							FontSize:    11,
							FontWeight:  core.FontWeightSemibold,
							FontVariant: core.FontTabularNums,
							Color:       p.TextSecondary,
							FlexGrow:    1,
							FlexShrink:  core.Shrink(1),
							MinWidth:    core.Pt(0),
						},
					},
					actionButton(p, "profiler-flame-spike", func() string { return st.host.T("profiler.flame.spikeBtn") }, st.host.T("profiler.flame.spikeLabel"), false, func() {
						st.SelectSpikeFlameFrameFromUI()
					}),
					actionButton(p, "profiler-flame-latest", func() string { return st.host.T("profiler.flame.latestBtn") }, st.host.T("profiler.flame.latestLabel"), false, func() {
						st.SelectLatestFlameFrameFromUI()
					}),
					actionButton(p, "profiler-flame-prev", func() string { return "‹" }, st.host.T("profiler.flame.prevLabel"), false, func() {
						prevNextFrame(-1)
					}),
					actionButton(p, "profiler-flame-next", func() string { return "›" }, st.host.T("profiler.flame.nextLabel"), false, func() {
						prevNextFrame(1)
					}),
					actionButton(p, "profiler-flame-zoom-out", func() string { return "−" }, st.host.T("profiler.flame.zoomOutLabel"), false, func() {
						st.ZoomFlame(1.5, 0.5)
					}),
					actionButton(p, "profiler-flame-zoom-in", func() string { return "+" }, st.host.T("profiler.flame.zoomInLabel"), false, func() {
						st.ZoomFlame(1.0/1.5, 0.5)
					}),
					actionButton(p, "profiler-flame-zoom-reset", func() string { return st.host.T("profiler.flame.zoomReset") }, st.host.T("profiler.flame.zoomResetLabel"), false, func() {
						st.ResetFlameZoom()
					}),
				},
			},
			// Clickable frame timeline strip to select any retained frame.
			core.View{
				TestID: "profiler-flame-timeline-hit",
				Style: core.Style{
					Height:       core.Pt(core.Points(flameTimelineBarArea)),
					CornerRadius: 6,
					Background:   p.Bg,
					BorderWidth:  1,
					BorderColor:  p.Line,
					Cursor:       core.CursorPointer,
					Overflow:     core.Hidden,
				},
				OnMouseDown: func(ev core.MouseButtonEvent) {
					s := st.Snapshot()
					if s.FlameSpans == nil || len(s.FlameSpans.AvailableFrames) == 0 || timelineW <= 0 {
						return
					}
					frac := float64(ev.Position.X) / float64(timelineW)
					if math.IsNaN(frac) || math.IsInf(frac, 0) {
						return
					}
					idx := int(math.Floor(frac * float64(len(s.FlameSpans.AvailableFrames))))
					if idx < 0 {
						idx = 0
					}
					if idx >= len(s.FlameSpans.AvailableFrames) {
						idx = len(s.FlameSpans.AvailableFrames) - 1
					}
					st.SelectFlameFrameFromUI(s.FlameSpans.AvailableFrames[idx].Frame)
				},
				Children: []core.Node{
					core.Canvas{
						TestID: "profiler-flame-timeline",
						Label:  st.host.T("profiler.flame.timelineLabel"),
						Style:  core.Style{Width: core.Pct(100), Height: core.Pct(100)},
						Draw: func(d *core.Drawing, size core.Size) {
							timelineW = float32(size.Width)
							drawFlameTimeline(d, size, p, snap.Get())
						},
					},
				},
			},
			// Interactive CPU + GPU flamegraph canvas inside a vertical ScrollView so deep CPU nesting and the GPU lane are never clipped.
			// Keeping the 1pt border on the outer ScrollView keeps profiler-flame-canvas-hit borderless so pointer coordinates align 1:1 with drawn span rects.
			ui.ScrollView{
				TestID: "profiler-flame-scroll",
				Style: core.Style{
					FlexGrow:     1,
					FlexBasis:    core.Pt(0),
					MinHeight:    core.Pt(132),
					CornerRadius: 6,
					Background:   p.Bg,
					BorderWidth:  1,
					BorderColor:  p.LineRaised,
					Overflow:     core.Hidden,
				},
				Children: []core.Node{
					core.View{
						TestID: "profiler-flame-canvas-hit",
						StyleFunc: func() core.Style {
							h := requiredFlameHeight(snap.Get().FlameSpans)
							return core.Style{
								Width:      core.Pct(100),
								Height:     core.Pt(core.Points(h)),
								MinHeight:  core.Pt(132),
								Background: p.Bg,
								Overflow:   core.Hidden,
							}
						},
						OnMouseMove: func(ev core.MouseEvent) {
							hit := hitTestFlamegraph(lastLayout, float32(ev.Position.X), float32(ev.Position.Y))
							st.SetFlameHovered(hit)
						},
						OnMouseLeave: func(core.MouseEvent) {
							st.SetFlameHovered(nil)
						},
						OnMouseDown: func(ev core.MouseButtonEvent) {
							hit := hitTestFlamegraph(lastLayout, float32(ev.Position.X), float32(ev.Position.Y))
							st.SetFlameSelected(hit)
						},
						OnWheel: func(ev core.WheelEvent) bool {
							anchor := 0.5
							if canvasW > 0 {
								anchor = float64(ev.Position.X) / float64(canvasW)
							}
							if ev.Delta.Y < 0 {
								st.ZoomFlame(0.8, anchor)
							} else if ev.Delta.Y > 0 {
								st.ZoomFlame(1.25, anchor)
							} else if ev.Delta.X != 0 {
								st.PanFlame(float64(ev.Delta.X) / 200.0)
							}
							return true
						},
						Children: []core.Node{
							core.Canvas{
								TestID: "profiler-flame-canvas",
								Label:  st.host.T("profiler.flame.canvasLabel"),
								Style:  core.Style{Width: core.Pct(100), Height: core.Pct(100)},
								Draw: func(d *core.Drawing, size core.Size) {
									canvasW = float32(size.Width)
									lastLayout = drawFlamegraph(st, d, size, p, snap.Get())
								},
							},
						},
					},
				},
			},
			// Span inspector detail footer (shows hovered or clicked span timing breakdown).
			core.View{
				TestID: "profiler-flame-inspector",
				Style: core.Style{
					Height:       core.Pt(28),
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          10,
					Padding:      core.Symmetric(0, 10),
					CornerRadius: 6,
					Background:   p.Panel,
					BorderWidth:  1,
					BorderColor:  p.Line,
				},
				Children: []core.Node{
					core.Text{
						TestID: "profiler-flame-inspector-text",
						ContentFunc: func() string {
							s := snap.Get()
							return formatFlameInspectorLine(st, s)
						},
						Style: core.Style{
							FontFamily:  core.FontMonospace,
							FontSize:    11.5,
							FontVariant: core.FontTabularNums,
							Color:       p.TextSecondary,
							FlexGrow:    1,
							FlexShrink:  core.Shrink(1),
							MinWidth:    core.Pt(0),
						},
					},
				},
			},
		},
	}
}

func formatFlameInspectorLine(st *State, s Snapshot) string {
	if s.FlameSpans == nil || (len(s.FlameSpans.CPUSpans) == 0 && len(s.FlameSpans.GPUPasses) == 0) {
		return st.host.T("profiler.flame.inspectorHint")
	}
	sel := s.FlameHovered
	if sel == nil {
		sel = s.FlameSelected
	}
	if sel == nil {
		return st.host.T("profiler.flame.inspectorHint")
	}
	totalMs := sanitizeNonNegFloat64(s.FlameSpans.TotalDurationMs)
	pctOf := func(ms float64) float64 {
		if totalMs <= 0 {
			return 0
		}
		v := (ms / totalMs) * 100.0
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return 0
		}
		return v
	}

	if sel.Track == "cpu" && sel.Index >= 0 && sel.Index < len(s.FlameSpans.CPUSpans) {
		sp := s.FlameSpans.CPUSpans[sel.Index]
		return st.host.T("profiler.flame.inspectorCPU",
			l10n.Param("name", sp.Name),
			l10n.Param("dur", fmt.Sprintf("%.3f", sp.DurationMs)),
			l10n.Param("pct", fmt.Sprintf("%.1f", pctOf(sp.DurationMs))),
			l10n.Param("self", fmt.Sprintf("%.3f", sp.SelfMs)),
			l10n.Param("depth", sp.Depth),
			l10n.Param("start", fmt.Sprintf("%.3f", sp.StartMs)),
		)
	}
	if sel.Track == "gpu" && sel.Index >= 0 && sel.Index < len(s.FlameSpans.GPUPasses) {
		gp := s.FlameSpans.GPUPasses[sel.Index]
		return st.host.T("profiler.flame.inspectorGPU",
			l10n.Param("name", gp.Name),
			l10n.Param("dur", fmt.Sprintf("%.3f", gp.DurationMs)),
			l10n.Param("pct", fmt.Sprintf("%.1f", pctOf(gp.DurationMs))),
			l10n.Param("draws", gp.DrawCalls),
			l10n.Param("start", fmt.Sprintf("%.3f", gp.StartMs)),
		)
	}
	return st.host.T("profiler.flame.inspectorHint")
}

func flameSpansEqual(a, b *mcp.PerfFrameSpansResult) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	if a == nil {
		return true
	}
	return a.Configured == b.Configured &&
		a.Mode == b.Mode &&
		a.Frame == b.Frame &&
		a.TotalDurationNs == b.TotalDurationNs &&
		slices.Equal(a.CPUSpans, b.CPUSpans) &&
		slices.Equal(a.GPUPasses, b.GPUPasses) &&
		slices.Equal(a.AvailableFrames, b.AvailableFrames)
}

func memoryAssetsEqual(a, b *mcp.PerfMemoryAssetsResult) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	if a == nil {
		return true
	}
	return a.Configured == b.Configured &&
		a.TotalBytes == b.TotalBytes &&
		a.TotalBudget == b.TotalBudget &&
		a.OverBudget == b.OverBudget &&
		a.VRAMBytes == b.VRAMBytes &&
		a.RAMBytes == b.RAMBytes &&
		a.MatchedBytes == b.MatchedBytes &&
		a.TotalAssets == b.TotalAssets &&
		a.MatchedAssets == b.MatchedAssets &&
		a.Sort == b.Sort &&
		a.Desc == b.Desc &&
		slices.Equal(a.Assets, b.Assets)
}

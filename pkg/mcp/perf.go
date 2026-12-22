//go:build !release

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/automation"
)

var (
	schemaPerfReadout = json.RawMessage(`{
		"type": "object",
		"additionalProperties": false,
		"properties": {
			"include_history": {
				"type": "boolean",
				"description": "Include chronological per-frame timing samples from the debug overlay ring buffer (default false)."
			},
			"history_limit": {
				"type": "integer",
				"minimum": 0,
				"description": "Maximum number of most recent frame samples to return when include_history is true (omit or 0 for all retained samples)."
			},
			"include_zones": {
				"type": "boolean",
				"description": "Include per-zone timing summaries from the debug profiler if configured (default false)."
			},
			"zones_limit": {
				"type": "integer",
				"minimum": 0,
				"description": "Maximum number of top timing zones to return when include_zones is true (omit or 0 for all zones)."
			}
		}
	}`)

	schemaPerfZones = json.RawMessage(`{
		"type": "object",
		"additionalProperties": false,
		"properties": {
			"limit": {
				"type": "integer",
				"minimum": 0,
				"description": "Maximum number of top zones to return, sorted by recent frame cost (omit or 0 for all zones)."
			}
		}
	}`)

	schemaPerfMonitor = json.RawMessage(`{
		"type": "object",
		"additionalProperties": false,
		"required": ["name"],
		"properties": {
			"name": {
				"type": "string",
				"description": "Registered monitor name (for example \"entities/alive\" or \"game/enemies_alive\")."
			},
			"limit": {
				"type": "integer",
				"minimum": 0,
				"description": "Maximum number of most recent samples to return chronologically (omit or 0 for all retained samples)."
			}
		}
	}`)

	schemaPerfReset = json.RawMessage(`{
		"type": "object",
		"additionalProperties": false,
		"properties": {}
	}`)

	schemaPerfFrameSpans = json.RawMessage(`{
		"type": "object",
		"additionalProperties": false,
		"properties": {
			"frame": {
				"type": "integer",
				"minimum": 0,
				"description": "Optional 1-based profiled frame number to inspect (0 or omitted uses mode)."
			},
			"mode": {
				"type": "string",
				"enum": ["latest", "spike"],
				"description": "Frame selection when frame is omitted: \"latest\" (default) or \"spike\" (slowest retained frame)."
			}
		}
	}`)

	schemaPerfMemoryAssets = json.RawMessage(`{
		"type": "object",
		"additionalProperties": false,
		"properties": {
			"group": {
				"type": "string",
				"description": "Optional exact asset group filter (for example \"level1\" or \"audio\")."
			},
			"kind": {
				"type": "string",
				"enum": ["image", "atlas", "audio", "other"],
				"description": "Optional asset kind filter."
			},
			"domain": {
				"type": "string",
				"enum": ["vram", "ram"],
				"description": "Optional memory domain filter (\"vram\" or \"ram\")."
			},
			"query": {
				"type": "string",
				"description": "Optional case-insensitive substring filter matching asset name, group, or kind."
			},
			"sort": {
				"type": "string",
				"enum": ["bytes", "name", "group", "kind"],
				"description": "Column to sort by (default \"bytes\")."
			},
			"desc": {
				"type": "boolean",
				"description": "Sort descending when true, ascending when false (defaults to true for bytes and false for text columns)."
			},
			"limit": {
				"type": "integer",
				"minimum": 0,
				"description": "Maximum number of assets to return (omit or 0 for all matching assets)."
			}
		}
	}`)
)

func (b *Bridge) perfTools() []automation.Tool {
	return []automation.Tool{
		{
			Name:        ToolPerfReadout,
			Description: "Read live performance metrics matching the debug overlay: FPS, frame/update/draw durations and percentiles, draw statistics, allocations per frame, heap/GC counters, asset memory, latest named monitor values, and optional frame history or profiler zones.",
			InputSchema: schemaPerfReadout,
			Handler:     b.handlePerfReadout,
		},
		{
			Name:        ToolPerfZones,
			Description: "List named profiler timing zones sorted by recent per-frame cost (last, rolling average, peak milliseconds and call count).",
			InputSchema: schemaPerfZones,
			Handler:     b.handlePerfZones,
		},
		{
			Name:        ToolPerfMonitor,
			Description: "Read the chronological sample history and summary statistics (latest, min, max, avg) for one named runtime monitor registered on gamedebug.Monitors.",
			InputSchema: schemaPerfMonitor,
			Handler:     b.handlePerfMonitor,
		},
		{
			Name:        ToolPerfReset,
			Description: "Reset accumulated debug overlay frame timings, pushed draw statistics, profiler zone timings, GC monitor history, and named monitor samples. An active profiler trace recording keeps running.",
			InputSchema: schemaPerfReset,
			Handler:     b.handlePerfReset,
		},
		{
			Name:        ToolPerfFrameSpans,
			Description: "Inspect one profiled frame's nested CPU timing scopes (depth, start, inclusive duration, exclusive self duration) aligned with GPU render pass spans on the same frame timeline.",
			InputSchema: schemaPerfFrameSpans,
			Handler:     b.handlePerfFrameSpans,
		},
		{
			Name:        ToolPerfMemoryAssets,
			Description: "List individual tracked named assets from gamedebug.MemoryTracker with group, kind, VRAM/RAM domain, byte size, and share of total memory, with optional filtering and sorting.",
			InputSchema: schemaPerfMemoryAssets,
			Handler:     b.handlePerfMemoryAssets,
		},
	}
}

func (b *Bridge) activeProfiler() *gamedebug.Profiler {
	if b == nil {
		return nil
	}
	if b.cfg.Profiler != nil {
		return b.cfg.Profiler
	}
	if b.cfg.Overlay != nil {
		return b.cfg.Overlay.Profiler()
	}
	return nil
}

func (b *Bridge) activeGC() *gamedebug.GCMonitor {
	if b == nil {
		return nil
	}
	if b.cfg.GC != nil {
		return b.cfg.GC
	}
	if b.cfg.Overlay != nil {
		return b.cfg.Overlay.GC()
	}
	return nil
}

func (b *Bridge) activeMemory() *gamedebug.MemoryTracker {
	if b == nil {
		return nil
	}
	if b.cfg.Memory != nil {
		return b.cfg.Memory
	}
	if b.cfg.Overlay != nil {
		return b.cfg.Overlay.Memory()
	}
	return nil
}

func (b *Bridge) activeMonitors() *gamedebug.Monitors {
	if b == nil {
		return nil
	}
	if b.cfg.Monitors != nil {
		return b.cfg.Monitors
	}
	if b.cfg.Overlay != nil {
		return b.cfg.Overlay.Monitors()
	}
	return nil
}

func (b *Bridge) hasMonitorsSource() bool {
	m := b.activeMonitors()
	if m == nil {
		return false
	}
	return b.cfg.Monitors != nil || m.Len() > 0
}

func (b *Bridge) activeDrawCounter() *gamedebug.DrawCounter {
	if b == nil {
		return nil
	}
	if b.cfg.DrawCounter != nil {
		return b.cfg.DrawCounter
	}
	if b.cfg.Overlay != nil {
		return b.cfg.Overlay.DrawCounter()
	}
	return nil
}
func (b *Bridge) hasPerfSource() bool {
	if b == nil {
		return false
	}
	return b.cfg.Overlay != nil ||
		b.cfg.Profiler != nil ||
		b.cfg.GC != nil ||
		b.cfg.Memory != nil ||
		b.cfg.Monitors != nil ||
		b.cfg.DrawStatsFunc != nil ||
		b.cfg.DrawCounter != nil ||
		b.cfg.RenderStatsFunc != nil
}

type perfReadoutArgs struct {
	IncludeHistory bool `json:"include_history"`
	HistoryLimit   int  `json:"history_limit"`
	IncludeZones   bool `json:"include_zones"`
	ZonesLimit     int  `json:"zones_limit"`
}

func (b *Bridge) handlePerfReadout(_ context.Context, raw json.RawMessage) (any, error) {
	args, err := decodeArgs[perfReadoutArgs](raw)
	if err != nil {
		return nil, err
	}
	if args.HistoryLimit < 0 {
		return nil, fmt.Errorf("mcp: history_limit must be >= 0 (got %d)", args.HistoryLimit)
	}
	if args.ZonesLimit < 0 {
		return nil, fmt.Errorf("mcp: zones_limit must be >= 0 (got %d)", args.ZonesLimit)
	}
	if !b.hasPerfSource() {
		return nil, errors.New("mcp: no performance telemetry configured")
	}

	res := PerfReadoutResult{Startup: perfStartup()}
	var hasOverlayGPU bool

	if ov := b.cfg.Overlay; ov != nil {
		res.Sources.Overlay = true
		stats := ov.Stats()
		if stats != nil {
			n := stats.Len()
			res.SampleCount = n
			res.FPS = stats.FPS()
			avg := stats.Average()
			res.FrameMs = durationMs(avg.Total)
			res.UpdateMs = durationMs(avg.Update)
			res.DrawMs = durationMs(avg.Draw)
			if avg.HasGPU {
				res.GPUMs = durationMs(avg.GPU)
				hasOverlayGPU = true
			}

			latest := stats.Latest()
			res.LatestFrameMs = durationMs(latest.Total)
			res.LatestUpdateMs = durationMs(latest.Update)
			res.LatestDrawMs = durationMs(latest.Draw)
			if latest.HasGPU {
				res.LatestGPUMs = durationMs(latest.GPU)
				hasOverlayGPU = true
			}

			if n > 0 {
				samples := stats.Samples(make([]gamedebug.FrameSample, 0, n))
				totals := make([]time.Duration, len(samples))
				for i, s := range samples {
					totals[i] = s.Total
					if s.HasGPU {
						hasOverlayGPU = true
					}
				}
				slices.Sort(totals)
				res.MinFrameMs = durationMs(totals[0])
				res.MaxFrameMs = durationMs(totals[len(totals)-1])
				res.P50FrameMs = durationMs(percentileDuration(totals, 50))
				res.P95FrameMs = durationMs(percentileDuration(totals, 95))
				res.P99FrameMs = durationMs(percentileDuration(totals, 99))

				if args.IncludeHistory {
					start := 0
					if args.HistoryLimit > 0 && args.HistoryLimit < len(samples) {
						start = len(samples) - args.HistoryLimit
					}
					hist := make([]PerfFrameSample, 0, len(samples)-start)
					for _, s := range samples[start:] {
						var gpuMs float64
						if s.HasGPU {
							gpuMs = durationMs(s.GPU)
						}
						hist = append(hist, PerfFrameSample{
							FrameMs:  durationMs(s.Total),
							UpdateMs: durationMs(s.Update),
							DrawMs:   durationMs(s.Draw),
							GPUMs:    gpuMs,
							GCHitch:  s.GCHitch,
							Cause:    s.Cause,
						})
					}
					res.History = hist
				}
			}
		}
	}

	if b.cfg.DrawStatsFunc != nil {
		ds := b.cfg.DrawStatsFunc()
		res.Sources.DrawStats = true
		res.DrawCalls = ds.DrawCalls
		res.Sprites = ds.Sprites
		res.Batches = ds.Batches
		res.Triangles = ds.Triangles
		res.Vertices = ds.Vertices
	} else if b.cfg.DrawCounter != nil {
		dc := b.cfg.DrawCounter
		res.Sources.DrawStats = true
		res.DrawCalls = dc.DrawCalls()
		res.Sprites = dc.Sprites()
		res.Batches = dc.Batches()
	} else if b.cfg.Overlay != nil && b.cfg.Overlay.HasDrawStats() {
		ds := b.cfg.Overlay.DrawStats()
		res.Sources.DrawStats = true
		res.DrawCalls = ds.DrawCalls
		res.Sprites = ds.Sprites
		res.Batches = ds.Batches
		res.Triangles = ds.Triangles
		res.Vertices = ds.Vertices
	}
	if dc := b.activeDrawCounter(); dc != nil && len(dc.Reasons) > 0 {
		for reason, count := range dc.Reasons {
			if count <= 0 {
				continue
			}
			if res.DrawBreaks == nil {
				res.DrawBreaks = make(map[string]int, len(dc.Reasons))
			}
			res.DrawBreaks[reason] = count
		}
	}

	if b.cfg.RenderStatsFunc != nil {
		rs := b.cfg.RenderStatsFunc()
		rs.GPUMs = sanitizeJSONFloat(rs.GPUMs)
		if rs.GPUMs < 0 {
			rs.GPUMs = 0
		}
		if len(rs.Passes) > 0 {
			passes := make([]PerfPassTime, len(rs.Passes))
			var sumMs float64
			for i, pt := range rs.Passes {
				d := sanitizeJSONFloat(pt.DurationMs)
				if d < 0 {
					d = 0
				}
				passes[i] = PerfPassTime{
					Label:      pt.Label,
					DurationMs: d,
					Frame:      pt.Frame,
				}
				sumMs += d
			}
			rs.Passes = passes
			if rs.GPUMs == 0 && sumMs > 0 {
				rs.GPUMs = sumMs
			}
		}
		res.Sources.Render3D = true
		res.Render3D = &rs
		if !res.Sources.DrawStats {
			res.DrawCalls = rs.TotalDrawCalls
			res.Batches = rs.InstancedBatches
			res.Triangles = rs.Triangles
			res.Vertices = rs.Vertices
		}
		if res.GPUMs == 0 && rs.GPUMs > 0 {
			res.GPUMs = rs.GPUMs
		}
		if res.LatestGPUMs == 0 && rs.GPUMs > 0 {
			res.LatestGPUMs = rs.GPUMs
		}
	}

	if b.cfg.GPUTimingSupported != nil {
		res.Sources.GPUTiming = b.cfg.GPUTimingSupported()
	} else if hasOverlayGPU || (res.Render3D != nil && (res.Render3D.GPUMs > 0 || len(res.Render3D.Passes) > 0)) {
		res.Sources.GPUTiming = true
	}

	if gc := b.activeGC(); gc != nil {
		res.Sources.GC = true
		res.AllocsPerFrame = gc.AllocsPerFrame()
		res.AllocBytesPerFrame = gc.AllocBytesPerFrame()
		latestGC := gc.Latest()
		res.LastFrameAllocs = latestGC.AllocsDelta
		res.LastFrameAllocBytes = latestGC.AllocBytesDelta
		res.HeapBytes = gc.HeapObjectsBytes()
		res.GCCount = gc.TotalCycles()
		res.GCLastPauseMs = durationMs(gc.LastPause())
		res.GCMaxPauseMs = durationMs(gc.MaxPause())
		res.GCRecentHitches = gc.RecentHitches()
	}

	if mem := b.activeMemory(); mem != nil {
		res.Sources.Memory = true
		res.AssetMemory = memorySummaryFrom(mem)
	}

	if p := b.activeProfiler(); p != nil {
		res.Sources.Profiler = true
		if args.IncludeZones {
			res.Zones, _ = collectZones(p, args.ZonesLimit)
		}
	}

	if b.hasMonitorsSource() {
		res.Sources.Monitors = true
		series := b.activeMonitors().Series()
		if len(series) > 0 {
			monitors := make([]PerfMonitorValue, 0, len(series))
			for _, s := range series {
				monitors = append(monitors, PerfMonitorValue{
					Name:        s.Name,
					Unit:        s.Unit,
					Value:       sanitizeJSONFloat(s.Latest),
					SampleCount: len(s.Samples),
				})
			}
			res.Monitors = monitors
		}
	}

	return res, nil
}

func perfStartup() *PerfStartup {
	timing := gamedebug.StartupTimings()
	if !timing.HasMarks() {
		return nil
	}
	ms := func(mark gamedebug.StartupMark) *float64 {
		if !mark.Recorded {
			return nil
		}
		value := durationMs(mark.Elapsed)
		return &value
	}
	origin := "go_init"
	if timing.GoInit.Recorded {
		origin = "navigation"
	}
	return &PerfStartup{
		Origin:           origin,
		GoInitMs:         ms(timing.GoInit),
		FirstUpdateMs:    ms(timing.FirstUpdate),
		FirstDrawMs:      ms(timing.FirstDraw),
		PlayableMs:       ms(timing.Playable),
		FirstGroupName:   timing.FirstGroupName,
		FirstGroupLoadMs: ms(timing.FirstGroup),
	}
}

type perfZonesArgs struct {
	Limit int `json:"limit"`
}

func (b *Bridge) handlePerfZones(_ context.Context, raw json.RawMessage) (any, error) {
	args, err := decodeArgs[perfZonesArgs](raw)
	if err != nil {
		return nil, err
	}
	if args.Limit < 0 {
		return nil, fmt.Errorf("mcp: limit must be >= 0 (got %d)", args.Limit)
	}
	p := b.activeProfiler()
	if p == nil {
		return nil, errors.New("mcp: no profiler configured")
	}
	zones, total := collectZones(p, args.Limit)
	return PerfZonesResult{
		Recording:      p.Recording(),
		RecordedFrames: p.RecordedFrames(),
		Total:          total,
		Zones:          zones,
	}, nil
}

type perfMonitorArgs struct {
	Name  string `json:"name"`
	Limit int    `json:"limit"`
}

func (b *Bridge) handlePerfMonitor(_ context.Context, raw json.RawMessage) (any, error) {
	args, err := decodeArgs[perfMonitorArgs](raw)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(args.Name)
	if name == "" {
		return nil, errors.New("mcp: monitor name is required")
	}
	if args.Limit < 0 {
		return nil, fmt.Errorf("mcp: limit must be >= 0 (got %d)", args.Limit)
	}
	if !b.hasMonitorsSource() {
		return nil, errors.New("mcp: no monitors configured")
	}
	s, ok := b.activeMonitors().Get(name)
	if !ok {
		return nil, fmt.Errorf("mcp: monitor %q not found", name)
	}
	total := len(s.Samples)
	samples := s.Samples
	if args.Limit > 0 && args.Limit < len(samples) {
		samples = samples[len(samples)-args.Limit:]
	}
	outSamples := make([]float64, len(samples))
	var minV, maxV, sum float64
	for i, v := range samples {
		v = sanitizeJSONFloat(v)
		outSamples[i] = v
		if i == 0 || v < minV {
			minV = v
		}
		if i == 0 || v > maxV {
			maxV = v
		}
		sum += v
	}
	avgV := 0.0
	if len(outSamples) > 0 {
		avgV = sanitizeJSONFloat(sum / float64(len(outSamples)))
	}
	return PerfMonitorResult{
		Name:         s.Name,
		Unit:         s.Unit,
		Latest:       sanitizeJSONFloat(s.Latest),
		Min:          minV,
		Max:          maxV,
		Avg:          avgV,
		TotalSamples: total,
		Samples:      outSamples,
	}, nil
}

func (b *Bridge) handlePerfReset(_ context.Context, raw json.RawMessage) (any, error) {
	if _, err := decodeArgs[struct{}](raw); err != nil {
		return nil, err
	}
	if !b.hasPerfSource() {
		return nil, errors.New("mcp: no performance telemetry configured")
	}

	var res PerfResetResult
	if ov := b.cfg.Overlay; ov != nil {
		hadDraw := ov.HasDrawStats()
		hadCounter := ov.DrawCounter() != nil
		ov.ResetStats()
		res.ResetFrameStats = true
		if hadCounter || (hadDraw && !ov.HasDrawStats()) {
			res.ResetDrawStats = true
		}
	}
	if b.cfg.DrawCounter != nil {
		b.cfg.DrawCounter.Reset()
		res.ResetDrawStats = true
	}
	if p := b.activeProfiler(); p != nil {
		p.Reset()
		res.ResetProfiler = true
	}
	if gc := b.activeGC(); gc != nil {
		gc.Reset()
		res.ResetGC = true
	}
	if b.hasMonitorsSource() {
		b.activeMonitors().Reset()
		res.ResetMonitors = true
	}
	return res, nil
}

type perfFrameSpansArgs struct {
	Frame int    `json:"frame"`
	Mode  string `json:"mode"`
}

func (b *Bridge) handlePerfFrameSpans(_ context.Context, raw json.RawMessage) (any, error) {
	args, err := decodeArgs[perfFrameSpansArgs](raw)
	if err != nil {
		return nil, err
	}
	if args.Frame < 0 {
		return nil, fmt.Errorf("mcp: frame must be >= 0 (got %d)", args.Frame)
	}
	mode := strings.ToLower(strings.TrimSpace(args.Mode))
	switch mode {
	case "", "latest":
		mode = "latest"
	case "spike":
	default:
		return nil, fmt.Errorf("mcp: invalid frame spans mode %q (want \"latest\" or \"spike\")", args.Mode)
	}
	if args.Frame > 0 {
		mode = "frame"
	}

	res := PerfFrameSpansResult{
		Mode:            mode,
		CPUSpans:        []PerfFrameCPUSpan{},
		GPUPasses:       []PerfFrameGPUPassSpan{},
		AvailableFrames: []PerfFrameSpanSummary{},
	}
	p := b.activeProfiler()
	if p == nil {
		return res, nil
	}
	res.Configured = true

	var snap gamedebug.FrameSpanSnapshot
	if args.Frame > 0 {
		snap = p.FrameSpans(args.Frame)
	} else if mode == "spike" {
		snap = p.SpikeFrameSpans()
	} else {
		snap = p.FrameSpans(0)
	}

	res.Frame = snap.Frame
	res.TotalDurationNs = snap.TotalDurationNs
	res.TotalDurationMs = sanitizeJSONFloat(float64(snap.TotalDurationNs) / float64(time.Millisecond))

	if len(snap.CPUSpans) > 0 {
		res.CPUSpans = make([]PerfFrameCPUSpan, len(snap.CPUSpans))
		for i, sp := range snap.CPUSpans {
			res.CPUSpans[i] = PerfFrameCPUSpan{
				Name:       sp.Name,
				Depth:      sp.Depth,
				StartMs:    sanitizeJSONFloat(float64(sp.StartNs) / float64(time.Millisecond)),
				DurationMs: sanitizeJSONFloat(float64(sp.DurationNs) / float64(time.Millisecond)),
				SelfMs:     sanitizeJSONFloat(float64(sp.SelfNs) / float64(time.Millisecond)),
				StartNs:    sp.StartNs,
				DurationNs: sp.DurationNs,
				SelfNs:     sp.SelfNs,
				Frame:      sp.Frame,
			}
		}
	}

	if len(snap.GPUPasses) > 0 {
		res.GPUPasses = make([]PerfFrameGPUPassSpan, len(snap.GPUPasses))
		for i, gp := range snap.GPUPasses {
			res.GPUPasses[i] = PerfFrameGPUPassSpan{
				Name:       gp.Name,
				StartMs:    sanitizeJSONFloat(float64(gp.StartNs) / float64(time.Millisecond)),
				DurationMs: sanitizeJSONFloat(float64(gp.DurationNs) / float64(time.Millisecond)),
				StartNs:    gp.StartNs,
				DurationNs: gp.DurationNs,
				DrawCalls:  gp.DrawCalls,
				Frame:      gp.Frame,
			}
		}
	} else if mode == "latest" && b.cfg.RenderStatsFunc != nil {
		// Fall back to latest 3D render pass durations when no profiler GPU passes were recorded.
		rs := b.cfg.RenderStatsFunc()
		if len(rs.Passes) > 0 {
			res.GPUPasses = make([]PerfFrameGPUPassSpan, 0, len(rs.Passes))
			var cursorNs int64
			for _, pt := range rs.Passes {
				dMs := sanitizeJSONFloat(pt.DurationMs)
				if dMs < 0 {
					dMs = 0
				}
				const maxPassMs = 1e9
				if dMs > maxPassMs {
					dMs = maxPassMs
				}
				durNs := int64(math.Round(dMs * float64(time.Millisecond)))
				res.GPUPasses = append(res.GPUPasses, PerfFrameGPUPassSpan{
					Name:       pt.Label,
					StartMs:    sanitizeJSONFloat(float64(cursorNs) / float64(time.Millisecond)),
					DurationMs: dMs,
					StartNs:    cursorNs,
					DurationNs: durNs,
					Frame:      snap.Frame,
				})
				cursorNs += durNs
			}
			if cursorNs > res.TotalDurationNs {
				res.TotalDurationNs = cursorNs
				res.TotalDurationMs = sanitizeJSONFloat(float64(cursorNs) / float64(time.Millisecond))
			}
		}
	}

	if len(snap.AvailableFrames) > 0 {
		res.AvailableFrames = make([]PerfFrameSpanSummary, len(snap.AvailableFrames))
		for i, af := range snap.AvailableFrames {
			res.AvailableFrames[i] = PerfFrameSpanSummary{
				Frame:        af.Frame,
				DurationMs:   sanitizeJSONFloat(float64(af.DurationNs) / float64(time.Millisecond)),
				DurationNs:   af.DurationNs,
				CPUSpanCount: af.CPUSpanCount,
				GPUPassCount: af.GPUPassCount,
			}
		}
	}

	return res, nil
}

type perfMemoryAssetsArgs struct {
	Group  string `json:"group"`
	Kind   string `json:"kind"`
	Domain string `json:"domain"`
	Query  string `json:"query"`
	Sort   string `json:"sort"`
	Desc   *bool  `json:"desc"`
	Limit  int    `json:"limit"`
}

func (b *Bridge) handlePerfMemoryAssets(_ context.Context, raw json.RawMessage) (any, error) {
	args, err := decodeArgs[perfMemoryAssetsArgs](raw)
	if err != nil {
		return nil, err
	}
	if args.Limit < 0 {
		return nil, fmt.Errorf("mcp: limit must be >= 0 (got %d)", args.Limit)
	}
	kindFilter := strings.ToLower(strings.TrimSpace(args.Kind))
	switch kindFilter {
	case "", "image", "atlas", "audio", "other":
	default:
		return nil, fmt.Errorf("mcp: invalid memory asset kind %q", args.Kind)
	}
	domainFilter := strings.ToLower(strings.TrimSpace(args.Domain))
	switch domainFilter {
	case "", "vram", "ram":
	default:
		return nil, fmt.Errorf("mcp: invalid memory domain %q (want \"vram\" or \"ram\")", args.Domain)
	}
	sortBy := strings.ToLower(strings.TrimSpace(args.Sort))
	switch sortBy {
	case "", "bytes":
		sortBy = "bytes"
	case "name", "group", "kind":
	default:
		return nil, fmt.Errorf("mcp: invalid sort column %q (want \"bytes\", \"name\", \"group\", or \"kind\")", args.Sort)
	}
	desc := sortBy == "bytes"
	if args.Desc != nil {
		desc = *args.Desc
	}

	res := PerfMemoryAssetsResult{
		Sort:   sortBy,
		Desc:   desc,
		Assets: []PerfMemoryAsset{},
	}
	mem := b.activeMemory()
	if mem == nil {
		return res, nil
	}
	res.Configured = true
	all := mem.Assets()
	res.TotalAssets = len(all)
	for _, entry := range all {
		res.TotalBytes += entry.Bytes
		if entry.Domain == gamedebug.MemoryDomainVRAM {
			res.VRAMBytes += entry.Bytes
		} else {
			res.RAMBytes += entry.Bytes
		}
	}
	res.TotalBudget = mem.TotalBudget()
	res.OverBudget = res.TotalBudget > 0 && res.TotalBytes > res.TotalBudget

	groupFilter := strings.TrimSpace(args.Group)
	query := strings.ToLower(strings.TrimSpace(args.Query))
	filtered := make([]PerfMemoryAsset, 0, len(all))
	for _, entry := range all {
		domain := string(entry.Domain)
		kindStr := entry.Kind.String()
		if groupFilter != "" && entry.Group != groupFilter {
			continue
		}
		if kindFilter != "" && kindStr != kindFilter {
			continue
		}
		if domainFilter != "" && domain != domainFilter {
			continue
		}
		if query != "" &&
			!strings.Contains(strings.ToLower(entry.Name), query) &&
			!strings.Contains(strings.ToLower(entry.Group), query) &&
			!strings.Contains(kindStr, query) &&
			!strings.Contains(domain, query) {
			continue
		}
		share := 0.0
		if res.TotalBytes > 0 {
			share = sanitizeJSONFloat((float64(entry.Bytes) / float64(res.TotalBytes)) * 100.0)
		}
		res.MatchedBytes += entry.Bytes
		filtered = append(filtered, PerfMemoryAsset{
			Group:  entry.Group,
			Name:   entry.Name,
			Kind:   kindStr,
			Domain: domain,
			Bytes:  entry.Bytes,
			Share:  share,
		})
	}
	res.MatchedAssets = len(filtered)

	slices.SortFunc(filtered, func(a, b PerfMemoryAsset) int {
		var c int
		switch sortBy {
		case "name":
			c = strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
			if c == 0 {
				c = strings.Compare(a.Name, b.Name)
			}
		case "group":
			c = strings.Compare(strings.ToLower(a.Group), strings.ToLower(b.Group))
			if c == 0 {
				c = strings.Compare(a.Group, b.Group)
			}
		case "kind":
			c = strings.Compare(a.Kind, b.Kind)
		default: // "bytes"
			c = cmp.Compare(a.Bytes, b.Bytes)
		}
		if desc {
			c = -c
		}
		if c != 0 {
			return c
		}
		if c = cmp.Compare(b.Bytes, a.Bytes); c != 0 {
			return c
		}
		if c = strings.Compare(a.Group, b.Group); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})

	if args.Limit > 0 && len(filtered) > args.Limit {
		filtered = filtered[:args.Limit]
	}
	res.Assets = filtered
	return res, nil
}

func collectZones(p *gamedebug.Profiler, limit int) ([]PerfZoneInfo, int) {
	all := p.TopScopes(0)
	total := len(all)
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	zones := make([]PerfZoneInfo, 0, len(all))
	for _, sc := range all {
		zones = append(zones, PerfZoneInfo{
			Name:   sc.Name,
			LastMs: durationMs(sc.Total),
			AvgMs:  durationMs(sc.Avg),
			MaxMs:  durationMs(sc.Max),
			Calls:  sc.Calls,
		})
	}
	return zones, total
}

func memorySummaryFrom(mem *gamedebug.MemoryTracker) *PerfMemorySummary {
	total := mem.TotalBytes()
	budget := mem.TotalBudget()
	rawGroups := mem.Groups()
	groups := make([]PerfMemoryGroup, 0, len(rawGroups))
	for _, g := range rawGroups {
		var byKind map[string]int64
		if len(g.ByKind) > 0 {
			byKind = make(map[string]int64, len(g.ByKind))
			for kind, bytes := range g.ByKind {
				byKind[kind.String()] = bytes
			}
		}
		groups = append(groups, PerfMemoryGroup{
			Group:      g.Group,
			TotalBytes: g.TotalBytes,
			Budget:     g.Budget,
			OverBudget: g.OverBudget,
			Count:      g.Count,
			ByKind:     byKind,
		})
	}
	return &PerfMemorySummary{
		TotalBytes:  total,
		TotalBudget: budget,
		OverBudget:  budget > 0 && total > budget,
		Groups:      groups,
	}
}

func sanitizeJSONFloat(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

func durationMs(d time.Duration) float64 {
	return float64(d) / float64(time.Millisecond)
}

func percentileDuration(sorted []time.Duration, pct int) time.Duration {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	idx := (pct*(n-1) + 99) / 100
	if idx < 0 {
		idx = 0
	}
	if idx >= n {
		idx = n - 1
	}
	return sorted[idx]
}

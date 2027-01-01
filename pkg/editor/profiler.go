package editor

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/internal/profiler"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/ui"
)

var (
	// ErrProfilerNotConnected is returned by PollProfiler when no running game profiler client is connected.
	ErrProfilerNotConnected = profiler.ErrNotConnected
	// ErrNoProfilerFrames is returned by ExportProfilerTrace when no frames have been recorded yet.
	ErrNoProfilerFrames = profiler.ErrNoFrames
	// ErrProfilerProfileInProgress is returned when a second CPU profile is requested while one is already running.
	ErrProfilerProfileInProgress = profiler.ErrProfileInProgress
	// ErrNoProfilerProfileFile is returned by OpenProfilerInPprof when no saved .pprof profile file is available.
	ErrNoProfilerProfileFile = profiler.ErrNoProfileFile
)

type (
	// ProfilerMetric selects which time-series chart is shown in the full Profiler panel.
	ProfilerMetric = profiler.Metric
	// ProfilerProfileSortColumn selects which column orders the sampled CPU/heap function table.
	ProfilerProfileSortColumn = profiler.ProfileSortColumn
	// ProfilerMemorySortColumn selects which column orders the per-asset memory table.
	ProfilerMemorySortColumn = profiler.MemorySortColumn
	// ProfilerFlameSpanSelection identifies the selected or hovered CPU/GPU span in the Flamegraph tab.
	ProfilerFlameSpanSelection = profiler.FlameSpanSelection
	// ProfilerClient invokes a running game's MCP performance tools (game_perf_readout, game_perf_zones, game_perf_frame_spans, game_perf_memory_assets, game_perf_monitor, game_perf_reset, game_profile_cpu, game_profile_heap). Implementations must be safe to Close more than once.
	ProfilerClient = profiler.Client
	// ProfilerFrame is one chronological sample recorded by the editor's profiler from game_perf_readout and game_perf_zones.
	ProfilerFrame = profiler.Frame
	// ProfilerSpike describes the most prominent frame-time spike in the 60 s strip window.
	ProfilerSpike = profiler.Spike
	// ProfilerMonitorSeries is one named runtime monitor's recorded history and selection state in the editor's profiler.
	ProfilerMonitorSeries = profiler.MonitorSeries
	// ProfilerGPUPass summarizes one render pass's GPU execution time (last, rolling avg, peak) in the editor's profiler.
	ProfilerGPUPass = profiler.GPUPassSummary
	// ProfilerSnapshot is an immutable snapshot of the editor's profiler state for UI rendering and tests.
	ProfilerSnapshot = profiler.Snapshot
)

const (
	// ProfilerMetricFrame charts total frame, update, and draw times in milliseconds.
	ProfilerMetricFrame = profiler.MetricFrame
	// ProfilerMetricFPS charts frames per second over time.
	ProfilerMetricFPS = profiler.MetricFPS
	// ProfilerMetricAllocsGC charts allocations per frame, live heap bytes, and GC hitches over time.
	ProfilerMetricAllocsGC = profiler.MetricAllocsGC
	// ProfilerMetricMemory charts tracked asset memory against budgets over time.
	ProfilerMetricMemory = profiler.MetricMemory
	// ProfilerMetricMonitors charts selected named runtime monitors with their units over time.
	ProfilerMetricMonitors = profiler.MetricMonitors
	// ProfilerMetricProfiles displays the sampled CPU or heap function table and pprof actions.
	ProfilerMetricProfiles = profiler.MetricProfiles
	// ProfilerMetricGPU charts per-pass stacked GPU execution times and lists the per-pass table.
	ProfilerMetricGPU = profiler.MetricGPU
	// ProfilerMetricFrameDebug displays the 3D frame debugger: pass/draw tree, pass target thumbnail, draw-up-to-here scrubber, and GPU resources.
	ProfilerMetricFrameDebug = profiler.MetricFrameDebug
	// ProfilerMetricFlamegraph displays the interactive spike-frame CPU/GPU flamegraph.
	ProfilerMetricFlamegraph = profiler.MetricFlamegraph

	// ProfilerSortFlat orders sampled functions by self/flat time or bytes.
	ProfilerSortFlat = profiler.ProfileSortFlat
	// ProfilerSortCum orders sampled functions by cumulative time or bytes.
	ProfilerSortCum = profiler.ProfileSortCum
	// ProfilerSortFunction orders sampled functions alphabetically by function name.
	ProfilerSortFunction = profiler.ProfileSortFunction

	// ProfilerMemorySortBytes orders tracked assets by byte size.
	ProfilerMemorySortBytes = profiler.MemorySortBytes
	// ProfilerMemorySortName orders tracked assets alphabetically by name.
	ProfilerMemorySortName = profiler.MemorySortName
	// ProfilerMemorySortGroup orders tracked assets alphabetically by group.
	ProfilerMemorySortGroup = profiler.MemorySortGroup
	// ProfilerMemorySortKind orders tracked assets by kind.
	ProfilerMemorySortKind = profiler.MemorySortKind
)

// ConnectProfilerMCP connects to a running game's MCP server over transport using the official MCP Go SDK.
// Use it with &sdkmcp.CommandTransport{Command: ...}, &sdkmcp.IOTransport{...}, or sdkmcp.NewInMemoryTransports().
func ConnectProfilerMCP(ctx context.Context, transport sdkmcp.Transport) (ProfilerClient, error) {
	return profiler.ConnectMCP(ctx, transport)
}

// ConnectProfilerCommand connects to the running game in dir by launching `go tool nsgo mcp` (or custom args when provided) over an MCP stdio CommandTransport.
func ConnectProfilerCommand(ctx context.Context, dir string, args ...string) (ProfilerClient, error) {
	return profiler.ConnectCommand(ctx, dir, args...)
}

// ConnectProfilerScope returns a ProfilerClient that calls game_perf_* tools registered on cx via github.com/nsgo-dev/nsgo/automation.
// Call PollProfiler on cx's graph goroutine when invoking manually; background polling dispatches automatically onto cx.
func ConnectProfilerScope(cx *core.Scope) ProfilerClient {
	return profiler.ConnectScope(cx)
}

// NewBridgeProfilerClient returns a ProfilerClient backed directly by b's tool handlers without registering tools on a core.Scope.
func NewBridgeProfilerClient(b *mcp.Bridge) ProfilerClient {
	return profiler.NewBridgeClient(b)
}

// ProfilerStripView renders the Play-mode "FRAME TIME · LAST 60 S" strip directly below the game view while Play mode is active or a running game is connected to the profiler, matching docs/design/editor/PlayMode.dc.html. Pressing the strip's Profiler button opens the full Profiler panel.
func ProfilerStripView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	return profiler.StripView(cx, ed.profiler, rev)
}

// ProfilerPanelView renders the full docked Profiler panel below the viewport when Editor.ProfilerOpen reports true.
// It charts frame, update and draw time, FPS, allocations per frame, GC and asset memory over time, lists profiler zones from game_perf_zones sorted by cost, and provides Reset (game_perf_reset) and Chrome/Perfetto trace export through gamedebug.Profiler.WriteChromeTrace.
func ProfilerPanelView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	return profiler.PanelView(cx, ed.profiler, rev)
}

// newProfilerHost returns the callbacks the profiler reads the editor through.
func (e *Editor) newProfilerHost() profiler.Host {
	return profiler.Host{
		Notify:            e.notify,
		Post:              e.Post,
		Report:            e.report,
		ReportStatusError: e.reportStatusError,
		SetStatus:         func(status string) { e.Status = status },
		Playing:           e.Playing,
		MarkFrames: func() []int {
			marks := e.PlayMarks()
			frames := make([]int, len(marks))
			for i, m := range marks {
				frames[i] = m.Frame
			}
			return frames
		},
		CurrentPlayFrameAndRate: e.currentPlayFrameAndRate,
		ReplayWindowSeconds:     rollingReplayWindowSeconds,
		ProjectName: func() string {
			if e.Project == nil {
				return ""
			}
			return e.Project.Name
		},
		Palette:           func(cx *core.Scope) theme.Palette { return e.Palette(cx) },
		T:                 e.T,
		DockedStyle:       dockedStyle,
		OnExportTrace:     func() func(data []byte) error { return e.OnExportProfilerTrace },
		OpenSourceFile:    e.openProfilerSourceFile,
		OnOpenPprof:       func() func(profilePath string) error { return e.OnOpenProfilerPprof },
		CPUProfileSeconds: func() float64 { return e.ProfilerCPUSeconds },
		PollInterval:      func() time.Duration { return e.ProfilerPollInterval },
		CaptureFrame:      e.captureEditorFrame3D,
		InputField:        func(cx *core.Scope, in ui.Input) ui.Input { return specInputField(cx, e, in) },
	}
}

func (e *Editor) openProfilerSourceFile(file string, line int) error {
	clean := strings.TrimSpace(file)
	if filepath.IsAbs(clean) {
		if root := e.codeReviewProjectRoot(); root != "" {
			if rel, ok := profilerRelativeToRoot(root, clean); ok {
				clean = rel
			}
		}
	}
	return e.OpenCodeReviewInExternalEditor(filepath.ToSlash(clean), line)
}

func profilerRelativeToRoot(root, target string) (string, bool) {
	if rel, err := filepath.Rel(root, target); err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
		return rel, true
	}
	rootEval, rErr := filepath.EvalSymlinks(root)
	targetEval, tErr := filepath.EvalSymlinks(target)
	if rErr == nil && tErr == nil {
		if rel, err := filepath.Rel(rootEval, targetEval); err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			return rel, true
		}
	}
	return "", false
}

// prof returns the editor's profiler, nil for a nil editor or one not made by New, which the profiler treats as disconnected.
func (e *Editor) prof() *profiler.State {
	if e == nil {
		return nil
	}
	return e.profiler
}

// ProfilerOpen reports whether the full Profiler panel is currently visible below the viewport.
func (e *Editor) ProfilerOpen() bool { return e.prof().Open() }

// SetProfilerOpen opens or closes the full Profiler panel below the viewport.
func (e *Editor) SetProfilerOpen(open bool) { e.prof().SetOpen(open) }

// ProfilerConnected reports whether the editor's profiler is currently connected to a running game (remote MCP client or active Play-in-editor session).
func (e *Editor) ProfilerConnected() bool { return e.prof().Connected() }

// ProfilerMetric returns the currently active chart metric in the full Profiler panel.
func (e *Editor) ProfilerMetric() ProfilerMetric { return e.prof().Metric() }

// SetProfilerMetric selects the active time-series chart in the full Profiler panel.
func (e *Editor) SetProfilerMetric(metric ProfilerMetric) { e.prof().SetMetric(metric) }

// ProfilerMonitorSearch returns the current search query filtering the Profiler panel's Monitors tab.
func (e *Editor) ProfilerMonitorSearch() string { return e.prof().MonitorSearch() }

// SetProfilerMonitorSearch sets the search query filtering the Profiler panel's Monitors tab.
func (e *Editor) SetProfilerMonitorSearch(query string) { e.prof().SetMonitorSearch(query) }

// ProfilerMonitorSelected reports whether the named monitor is currently ticked for charting.
func (e *Editor) ProfilerMonitorSelected(name string) bool { return e.prof().MonitorSelected(name) }

// SetProfilerMonitorSelected explicitly ticks or unticks the named monitor on the Monitors chart.
func (e *Editor) SetProfilerMonitorSelected(name string, selected bool) {
	e.prof().SetMonitorSelected(name, selected)
}

// ToggleProfilerMonitor flips whether the named monitor is ticked on the Monitors chart.
func (e *Editor) ToggleProfilerMonitor(name string) { e.prof().ToggleMonitor(name) }

// ConnectProfiler connects the editor's profiler to client, polling game_perf_readout and game_perf_zones while connected.
// Any previously connected profiler client is closed first. Passing nil disconnects the profiler.
func (e *Editor) ConnectProfiler(client ProfilerClient) { e.prof().Connect(client) }

// DisconnectProfiler stops live polling and closes the connected profiler client, preserving recorded frames so the user can inspect or export them.
func (e *Editor) DisconnectProfiler() error { return e.prof().Disconnect() }

// PollProfiler queries game_perf_readout (including frame history) and game_perf_zones from the connected game, updates the recorded frame history and zone table, and refreshes the UI.
func (e *Editor) PollProfiler(ctx context.Context) error { return e.prof().Poll(ctx) }

// ResetProfiler resets accumulated performance counters in the connected game via game_perf_reset (when connected) and clears the editor's recorded profiler timeline and zone table.
func (e *Editor) ResetProfiler(ctx context.Context) error { return e.prof().Reset(ctx) }

// ProfilerSnapshot returns an immutable snapshot of the editor's current profiler readout, recorded frames, sorted zones, and highlighted spike. It is safe to call from any goroutine.
func (e *Editor) ProfilerSnapshot() ProfilerSnapshot { return e.prof().Snapshot() }

// ExportProfilerTrace exports all recorded frames (and their zones) as Chrome/Perfetto Trace Event Format JSON through gamedebug.Profiler.WriteChromeTrace.
func (e *Editor) ExportProfilerTrace(w io.Writer) error { return e.prof().ExportTrace(w) }

// ExportProfilerTraceFile writes the recorded profiler frames as Chrome/Perfetto Trace Event Format JSON to path.
func (e *Editor) ExportProfilerTraceFile(path string) error { return e.prof().ExportTraceFile(path) }

// RecordProfilerCPU invokes game_profile_cpu on the connected game for seconds (default 5 when <= 0), stores the summary, and switches the Profiler panel to the Profiles tab.
func (e *Editor) RecordProfilerCPU(ctx context.Context, seconds float64) (*mcp.ProfileResult, error) {
	return e.prof().RecordCPUProfile(ctx, seconds)
}

// CaptureProfilerHeap invokes game_profile_heap on the connected game, stores the summary, and switches the Profiler panel to the Profiles tab.
func (e *Editor) CaptureProfilerHeap(ctx context.Context) (*mcp.ProfileResult, error) {
	return e.prof().CaptureHeapProfile(ctx)
}

// SetProfilerProfileSort sets the sort column and direction of the sampled function table.
func (e *Editor) SetProfilerProfileSort(col ProfilerProfileSortColumn, desc bool) {
	e.prof().SetProfileSort(col, desc)
}

// ToggleProfilerProfileSort toggles the active sort column of the sampled function table.
func (e *Editor) ToggleProfilerProfileSort(col ProfilerProfileSortColumn) {
	e.prof().ToggleProfileSort(col)
}

// OpenProfilerFunction opens entry's source file and line in the author's external editor via OpenCodeReviewInExternalEditor.
func (e *Editor) OpenProfilerFunction(entry mcp.ProfileFunctionResult) error {
	return e.prof().OpenProfileFunction(entry)
}

// CaptureProfilerFrame captures one 3D frame (stopping after maxDraws draws when > 0 for "draw up to here" scrubbing), stores it in the Profiler panel's Frame Debug tab, and returns the immutable capture snapshot.
func (e *Editor) CaptureProfilerFrame(ctx context.Context, maxDraws int) (*render3d.CapturedFrame, error) {
	return e.prof().CaptureFrame(ctx, maxDraws)
}

// SetProfilerFrameCapture stores frame directly in the Profiler panel's Frame Debug tab.
func (e *Editor) SetProfilerFrameCapture(frame *render3d.CapturedFrame) {
	e.prof().SetFrameCapture(frame)
}

// SelectProfilerFramePass selects passIndex (0-based) in the Profiler panel's Frame Debug tab.
func (e *Editor) SelectProfilerFramePass(passIndex int) {
	e.prof().SelectFramePass(passIndex)
}

// SelectProfilerFrameDraw selects drawIndex (1-based) in the Profiler panel's Frame Debug tab and re-renders stopping after drawIndex when a frame capture hook or 3D scene is available.
func (e *Editor) SelectProfilerFrameDraw(drawIndex int) {
	e.prof().SelectFrameDraw(drawIndex)
}

// ScrubProfilerFrameDraws sets the Frame Debug tab's "draw up to here" draw limit (0 = full frame) and re-renders the captured frame.
func (e *Editor) ScrubProfilerFrameDraws(maxDraws int) {
	e.prof().ScrubFrameDraws(maxDraws)
}

func (e *Editor) captureEditorFrame3D(ctx context.Context, maxDraws int) (*render3d.CapturedFrame, error) {
	if e == nil {
		return nil, nil
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if e.OnCaptureProfilerFrame != nil {
		return e.OnCaptureProfilerFrame(ctx, maxDraws)
	}
	built, err := e.Scene3D()
	if err != nil {
		return nil, err
	}
	if built == nil || len(built.Drawables) == 0 {
		// No 3D drawables in the open scene: preserve any previously stored capture or return an empty v1 capture.
		if existing := e.prof().FrameCapture(); existing != nil {
			return existing, nil
		}
		res := render3d.Resources()
		texBytes, bufBytes := render3d.ResourceTotalsFromList(res)
		return &render3d.CapturedFrame{
			Version:      render3d.FrameCaptureVersion,
			MaxDraws:     maxDraws,
			TextureBytes: texBytes,
			BufferBytes:  bufBytes,
			Resources:    res,
		}, nil
	}

	const (
		captureW = 320
		captureH = 180
	)
	sr := gpu.NewSoftwareRenderer(captureW, captureH, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "editor.frame_capture",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()

	cam := e.Camera3D.SceneCamera(captureW, captureH)
	if _, err := r.PrepareScene(cam); err != nil {
		return nil, err
	}

	rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:       "editor.frame_capture.target",
		Width:       captureW,
		Height:      captureH,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = rt.Close() }()

	clearColor := r.ClearColor(e.background3D())
	passDesc := rt.PassDesc("scene", clearColor, 1)
	return r.CaptureFrame(passDesc, captureW, captureH, render3d.FrameCaptureOptions{
		MaxThumbnailWidth:  256,
		MaxThumbnailHeight: 144,
		MaxDraws:           maxDraws,
	})
}

// OpenProfilerInPprof launches `go tool pprof -http` on the latest saved profile file on desktop (or calls OnOpenProfilerPprof when set).
func (e *Editor) OpenProfilerInPprof() error {
	return e.prof().OpenProfileInPprof()
}

// SelectProfilerFlameFrame fetches and selects a specific 1-based profiled frame (or latest when frame <= 0) for the Flamegraph tab.
func (e *Editor) SelectProfilerFlameFrame(ctx context.Context, frame int) (*mcp.PerfFrameSpansResult, error) {
	return e.prof().SelectFlameFrame(ctx, frame)
}

// SelectProfilerSpikeFrame selects the slowest recorded frame for the Flamegraph tab.
func (e *Editor) SelectProfilerSpikeFrame(ctx context.Context) (*mcp.PerfFrameSpansResult, error) {
	return e.prof().SelectSpikeFlameFrame(ctx)
}

// SetProfilerFlameSelected selects a specific CPU or GPU span in the Flamegraph tab.
func (e *Editor) SetProfilerFlameSelected(sel *ProfilerFlameSpanSelection) {
	e.prof().SetFlameSelected(sel)
}

// SetProfilerFlameZoomWindow sets the normalized horizontal view window [start, end] within [0, 1] for the Flamegraph tab.
func (e *Editor) SetProfilerFlameZoomWindow(start, end float64) {
	e.prof().SetFlameZoomWindow(start, end)
}

// SetProfilerMemorySort sets the sort column and direction of the per-asset memory table.
func (e *Editor) SetProfilerMemorySort(col ProfilerMemorySortColumn, desc bool) {
	e.prof().SetMemorySort(col, desc)
}

// ToggleProfilerMemorySort toggles the active sort column of the per-asset memory table.
func (e *Editor) ToggleProfilerMemorySort(col ProfilerMemorySortColumn) {
	e.prof().ToggleMemorySort(col)
}

// SetProfilerMemoryKindFilter filters the per-asset memory table by kind ("" for all, "image", "atlas", "audio", "other").
func (e *Editor) SetProfilerMemoryKindFilter(kind string) {
	e.prof().SetMemoryKindFilter(kind)
}

// SetProfilerMemorySearch sets the search query filtering the per-asset memory table.
func (e *Editor) SetProfilerMemorySearch(query string) {
	e.prof().SetMemorySearch(query)
}

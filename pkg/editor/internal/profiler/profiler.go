// Package profiler is the editor's live profiler: the MCP clients that read a running game's game_perf_* tools, the recorded frame timeline and zone table, Chrome/Perfetto trace export, and the Play-mode strip and docked Profiler panel views. It never imports the editor; the editor builds a Host of callbacks and forwards its public Profiler methods to a State.
package profiler

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nsgo-dev/nsgo-game/internal/gotoolchain"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/automation"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

const (
	// defaultPollInterval is how often the editor polls game_perf_readout and game_perf_zones while connected to a running game.
	defaultPollInterval = 250 * time.Millisecond
	// maxFrames bounds recorded frame history to 60 seconds at 60 fps.
	maxFrames = 3600
	// stripBars is the number of frame bars shown in the Play-mode 60 s frame time strip (matching PlayMode.dc.html).
	stripBars = 150
	// overThresholdMs is the half-budget warning line (8.3 ms at 60 fps, matching PlayMode.dc.html).
	overThresholdMs = 8.3
	// missedThresholdMs is the missed-frame line (16.7 ms at 60 fps, matching PlayMode.dc.html).
	missedThresholdMs = 16.7
)

var (
	// ErrNotConnected is returned by Poll when no running game profiler client is connected.
	ErrNotConnected = errors.New("editor: profiler is not connected to a running game")
	// ErrNoFrames is returned by ExportTrace when no frames have been recorded yet.
	ErrNoFrames = errors.New("editor: no profiler frames recorded to export")
	// ErrProfileInProgress is returned when a second CPU profile is requested while one is already running.
	ErrProfileInProgress = errors.New("editor: CPU profile is already recording")
	// ErrNoProfileFile is returned by OpenProfileInPprof when no saved .pprof file is available to open.
	ErrNoProfileFile = errors.New("editor: no saved pprof profile file available")
)

// ProfileSortColumn selects which column orders the sampled CPU/heap function table.
type ProfileSortColumn int

const (
	// ProfileSortFlat orders functions by self/flat time or bytes.
	ProfileSortFlat ProfileSortColumn = iota
	// ProfileSortCum orders functions by cumulative time or bytes.
	ProfileSortCum
	// ProfileSortFunction orders functions alphabetically by name.
	ProfileSortFunction
)

// MemorySortColumn selects which column orders the per-asset memory table.
type MemorySortColumn int

const (
	// MemorySortBytes orders assets by tracked byte size.
	MemorySortBytes MemorySortColumn = iota
	// MemorySortName orders assets alphabetically by asset name.
	MemorySortName
	// MemorySortGroup orders assets alphabetically by owning group.
	MemorySortGroup
	// MemorySortKind orders assets by asset kind (image, atlas, audio, other).
	MemorySortKind
)

// FlameSpanSelection identifies one CPU scope or GPU pass span in the Flamegraph view.
type FlameSpanSelection struct {
	// Track is "cpu" or "gpu".
	Track string
	// Index is the 0-based index into FlameSpans.CPUSpans or FlameSpans.GPUPasses.
	Index int
}

// Metric selects which time-series chart is shown in the full Profiler panel.
type Metric int

const (
	// MetricFrame charts total frame, update, and draw times in milliseconds.
	MetricFrame Metric = iota
	// MetricFPS charts frames per second over time.
	MetricFPS
	// MetricAllocsGC charts allocations per frame, live heap bytes, and GC hitches over time.
	MetricAllocsGC
	// MetricMemory charts tracked asset memory against budgets over time.
	MetricMemory
	// MetricMonitors charts selected named runtime monitors with their units over time.
	MetricMonitors
	// MetricProfiles displays the sampled CPU or heap function table and pprof actions.
	MetricProfiles
	// MetricGPU charts stacked per-pass GPU execution times and lists the per-pass table.
	MetricGPU
	// MetricFrameDebug displays the 3D frame debugger: pass/draw tree, pass target thumbnail, draw-up-to-here scrubber, and GPU resources.
	MetricFrameDebug
	// MetricFlamegraph displays the interactive CPU/GPU frame flamegraph aligned on a single time axis.
	MetricFlamegraph
)

// String returns the human-readable label for m.
func (m Metric) String() string {
	switch m {
	case MetricFrame:
		return "Frame"
	case MetricFPS:
		return "FPS"
	case MetricAllocsGC:
		return "Allocs & GC"
	case MetricMemory:
		return "Memory"
	case MetricMonitors:
		return "Monitors"
	case MetricProfiles:
		return "Profiles"
	case MetricGPU:
		return "GPU"
	case MetricFrameDebug:
		return "Frame Debug"
	case MetricFlamegraph:
		return "Flamegraph"
	default:
		return "Unknown"
	}
}

// Client invokes a running game's MCP performance tools (game_perf_readout, game_perf_zones, game_perf_reset).
// Implementations must be safe to Close more than once.
type Client interface {
	CallTool(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error)
	Close() error
}

// Frame is one chronological sample recorded by the editor's profiler from game_perf_readout and game_perf_zones.
type Frame struct {
	Timestamp          time.Time
	FrameMs            float64
	UpdateMs           float64
	DrawMs             float64
	GPUMs              float64
	HasGPU             bool
	GPUPasses          []mcp.PerfPassTime
	FPS                float64
	AllocsPerFrame     float64
	AllocBytesPerFrame float64
	HeapBytes          uint64
	GCCount            uint64
	GCLastPauseMs      float64
	GCMaxPauseMs       float64
	GCRecentHitches    int
	GCHitch            bool
	AssetMemoryBytes   int64
	AssetMemoryBudget  int64
	AssetOverBudget    bool
	Cause              string
	Zones              []mcp.PerfZoneInfo
}

// GPUPassSummary summarizes one render pass's GPU execution time across recent recorded frames.
type GPUPassSummary struct {
	Label  string
	LastMs float64
	AvgMs  float64
	MaxMs  float64
	Frame  uint64
}

// Spike describes the most prominent frame-time spike in the 60 s strip window.
type Spike struct {
	// FrameIndex is the index into Snapshot.Frames.
	FrameIndex int
	// BarIndex is the index within the visible strip bars (0 .. stripBars-1).
	BarIndex int
	// PositionFrac is the horizontal fraction [0, 1] of the spike bar across the strip chart.
	PositionFrac float64
	// FrameMs is the spike frame duration in milliseconds.
	FrameMs float64
	// Cause is the game-supplied spike explanation or "GC pause" when known, or empty.
	Cause string
	// Label is the formatted callout pill text, such as "18.2 ms · first use of torch_glow compiled its shader".
	Label string
}

// MonitorSeries is one named runtime monitor's recorded history and selection state in the editor's profiler.
type MonitorSeries struct {
	Name     string
	Unit     string
	Prefix   string
	Label    string
	Latest   float64
	Samples  []float64
	Selected bool
}

// Snapshot is an immutable snapshot of the editor's profiler state for UI rendering and tests.
type Snapshot struct {
	Connected          bool
	InEditorPlay       bool
	SourceLabel        string
	Open               bool
	Metric             Metric
	HasReadout         bool
	Readout            mcp.PerfReadoutResult
	Zones              []mcp.PerfZoneInfo
	GPUTimingSupported bool
	GPUPasses          []GPUPassSummary
	Monitors           []MonitorSeries
	MonitorSearch      string
	Recording          bool
	RecordedFrames     int
	Frames             []Frame
	Spike              *Spike
	LastError          string
	Profile            *mcp.ProfileResult
	ProfileRecording   bool
	ProfileError       string
	ProfileSortColumn  ProfileSortColumn
	ProfileSortDesc    bool
	FrameCapture       *render3d.CapturedFrame
	FrameCaptureSeq    uint64
	FrameCaptureError  string
	FrameSelectedPass  int
	FrameSelectedDraw  int
	FrameMaxDraws      int
	FlameSpans         *mcp.PerfFrameSpansResult
	FlameMode          string
	FlamePinnedFrame   int
	FlameSelected      *FlameSpanSelection
	FlameHovered       *FlameSpanSelection
	FlameViewStart     float64
	FlameViewEnd       float64
	MemoryAssets       *mcp.PerfMemoryAssetsResult
	MemorySortColumn   MemorySortColumn
	MemorySortDesc     bool
	MemoryKindFilter   string
	MemorySearch       string
}

type scopeBoundClient interface {
	boundScope() *core.Scope
}

type mcpClient struct {
	mu      sync.Mutex
	session *sdkmcp.ClientSession
	label   string
}

// ConnectMCP connects to a running game's MCP server over transport using the official MCP Go SDK.
// Use it with &sdkmcp.CommandTransport{Command: ...}, &sdkmcp.IOTransport{...}, or sdkmcp.NewInMemoryTransports().
func ConnectMCP(ctx context.Context, transport sdkmcp.Transport) (Client, error) {
	if transport == nil {
		return nil, errors.New("editor: nil MCP transport")
	}
	client := sdkmcp.NewClient(&sdkmcp.Implementation{
		Name:    "nsgo-game-editor-profiler",
		Version: "1.0.0",
	}, nil)
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, fmt.Errorf("editor: connect profiler MCP client: %w", err)
	}
	return &mcpClient{
		session: session,
		label:   "Connected · MCP",
	}, nil
}

// ConnectCommand connects to the running game in dir by launching `go tool nsgo mcp` (or custom args when provided) over an MCP stdio CommandTransport.
func ConnectCommand(ctx context.Context, dir string, args ...string) (Client, error) {
	cmdArgs := args
	if len(cmdArgs) == 0 {
		cmdArgs = []string{"tool", "nsgo", "mcp"}
	}
	cmd := gotoolchain.Command(cmdArgs...)
	if dir != "" {
		cmd.Dir = dir
	}
	return ConnectMCP(ctx, &sdkmcp.CommandTransport{Command: cmd})
}

func (c *mcpClient) CallTool(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
	c.mu.Lock()
	sess := c.session
	c.mu.Unlock()
	if sess == nil {
		return nil, ErrNotConnected
	}
	var argVal any
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		if err := json.Unmarshal(trimmed, &argVal); err != nil {
			return nil, fmt.Errorf("editor: encode MCP args for %s: %w", name, err)
		}
	}
	res, err := sess.CallTool(ctx, &sdkmcp.CallToolParams{
		Name:      name,
		Arguments: argVal,
	})
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, fmt.Errorf("editor: empty MCP result for %s", name)
	}
	if res.IsError {
		return nil, errors.New(mcpResultText(res))
	}
	if res.StructuredContent != nil {
		raw, err := json.Marshal(res.StructuredContent)
		if err == nil && len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
			return raw, nil
		}
	}
	text := strings.TrimSpace(mcpResultText(res))
	if text == "" {
		return json.RawMessage("{}"), nil
	}
	return json.RawMessage(text), nil
}

func (c *mcpClient) Close() error {
	c.mu.Lock()
	sess := c.session
	c.session = nil
	c.mu.Unlock()
	if sess == nil {
		return nil
	}
	return sess.Close()
}

func mcpResultText(res *sdkmcp.CallToolResult) string {
	var parts []string
	for _, item := range res.Content {
		if tc, ok := item.(*sdkmcp.TextContent); ok && tc.Text != "" {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, "\n")
}

type scopeClient struct {
	cx *core.Scope
}

// ConnectScope returns a Client that calls game_perf_* tools registered on cx via github.com/nsgo-dev/nsgo/automation.
// Call Poll on cx's graph goroutine when invoking manually; background polling dispatches automatically onto cx.
func ConnectScope(cx *core.Scope) Client {
	if cx == nil {
		return nil
	}
	return &scopeClient{cx: cx}
}

func (c *scopeClient) boundScope() *core.Scope {
	if c == nil {
		return nil
	}
	return c.cx
}

func (c *scopeClient) CallTool(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
	if c == nil || c.cx == nil || c.cx.Disposed() {
		return nil, ErrNotConnected
	}
	return automation.Call(c.cx, ctx, name, args)
}

func (c *scopeClient) callToolAsync(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
	if c == nil || c.cx == nil || c.cx.Disposed() {
		return nil, ErrNotConnected
	}
	type asyncRes struct {
		raw json.RawMessage
		err error
	}
	ch := make(chan asyncRes, 1)
	c.cx.Post(func() {
		if c.cx.Disposed() {
			ch <- asyncRes{err: ErrNotConnected}
			return
		}
		automation.CallAsync(c.cx, ctx, name, args, func(raw json.RawMessage, err error) {
			select {
			case ch <- asyncRes{raw: raw, err: err}:
			default:
			}
		})
	})
	select {
	case res := <-ch:
		return res.raw, res.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *scopeClient) Close() error {
	return nil
}

type bridgeClient struct {
	bridge *mcp.Bridge
}

// NewBridgeClient returns a Client backed directly by b's tool handlers without registering tools on a core.Scope.
func NewBridgeClient(b *mcp.Bridge) Client {
	if b == nil {
		return nil
	}
	return &bridgeClient{bridge: b}
}

func (c *bridgeClient) CallTool(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
	if c == nil || c.bridge == nil {
		return nil, ErrNotConnected
	}
	return c.bridge.CallTool(ctx, name, args)
}

func (c *bridgeClient) Close() error {
	return nil
}

// Host is what the profiler needs from the editor that owns it. Every func must be set; New does not fill in defaults.
type Host struct {
	// Notify refreshes the editor UI after a profiler change; it runs on the UI goroutine.
	Notify func()
	// Post runs fn as the editor's owner: on the UI goroutine while a view is mounted, otherwise one at a time with the editor's other background callbacks. Work on the profiler's own goroutines changes the editor only through it.
	Post func(fn func())
	// Report shows err in the status bar and the Output panel; nil is ignored.
	Report func(err error)
	// ReportStatusError shows msg as an error in the status bar and the Output panel.
	ReportStatusError func(msg string)
	// SetStatus sets the status bar text without notifying; callers call Notify afterwards.
	SetStatus func(status string)
	// Playing reports whether Play mode is running in the editor.
	Playing func() bool
	// MarkFrames returns the simulation frame of each Play mark, in mark order.
	MarkFrames func() []int
	// CurrentPlayFrameAndRate returns the current simulation frame and the fixed step rate of the game in Play mode or the connected running game.
	CurrentPlayFrameAndRate func() (frame int, rate int)
	// ReplayWindowSeconds is the length in seconds of the rolling replay window the strip's mark pins are placed in.
	ReplayWindowSeconds int
	// ProjectName returns the open project's name, or "" when no project is open.
	ProjectName func() string
	// Palette returns the editor's current design tokens for cx.
	Palette func(cx *core.Scope) theme.Palette
	// DockedStyle returns fallback adjusted to fill its dock slot when cx renders inside the editor's dock area.
	DockedStyle func(cx *core.Scope, fallback core.Style) core.Style
	// OnExportTrace returns the callback the Export Trace button hands the trace JSON to, or nil to open a Save File dialog. It is read on every export.
	OnExportTrace func() func(data []byte) error
	// OpenSourceFile opens file at 1-based line in the author's external editor (e.g. Editor.OpenCodeReviewInExternalEditor).
	OpenSourceFile func(file string, line int) error
	// OnOpenPprof returns an optional test/override callback for Open in pprof; when nil, desktop builds launch `go tool pprof -http`.
	OnOpenPprof func() func(profilePath string) error
	// CPUProfileSeconds optionally overrides the duration (in seconds) of the Record CPU button; <= 0 defaults to 5.
	CPUProfileSeconds func() float64
	// T translates key into the editor's current language, filling in args, as Editor.T does.
	T func(key string, args ...l10n.Arg) string
	// PollInterval returns how often to poll a connected running game; zero or less means 250 ms. It is read each time polling starts.
	PollInterval func() time.Duration
	// CaptureFrame captures one 3D frame (stopping after maxDraws draws when > 0) for the Frame Debug tab and game_frame_capture MCP tool.
	CaptureFrame func(ctx context.Context, maxDraws int) (*render3d.CapturedFrame, error)
	// InputField wraps a ui.Input with the editor's spec focus ring and text-focus tracking (Editor.IsTyping). Optional in bare unit tests.
	InputField func(cx *core.Scope, in ui.Input) ui.Input
}

type monitorTrack struct {
	name        string
	unit        string
	latest      float64
	samples     []float64
	lastCount   int
	lastHistory []float64
}

// State is the profiler's connection, recorded frame timeline, zone table, named monitors and panel visibility. Its methods are safe on a nil *State, which acts as a disconnected profiler that records nothing.
type State struct {
	host Host

	mu           sync.Mutex
	seq          uint64
	generation   uint64
	open         bool
	metric       Metric
	client       Client
	inEditorPlay bool
	sourceLabel  string
	scope        *core.Scope
	pollStop     chan struct{}
	pollDone     chan struct{}
	pollCancel   context.CancelFunc

	hasReadout      bool
	readout         mcp.PerfReadoutResult
	zones           []mcp.PerfZoneInfo
	monitors        map[string]*monitorTrack
	monitorSelected map[string]bool
	monitorTouched  bool
	monitorSearch   string
	recording       bool
	recordedFrames  int
	frames          []Frame
	lastSampleCount int
	lastHistory     []mcp.PerfFrameSample
	lastErr         string

	profile          *mcp.ProfileResult
	profileRecording bool
	profileToken     uint64
	profileCancel    context.CancelFunc
	profileErr       string
	profileSortCol   ProfileSortColumn
	profileSortDesc  bool

	frameCapture      *render3d.CapturedFrame
	frameCaptureSeq   uint64
	frameCaptureErr   string
	frameSelectedPass int
	frameSelectedDraw int
	frameMaxDraws     int
	framePassRGBA     []*image.RGBA

	flameSpans       *mcp.PerfFrameSpansResult
	flameMode        string
	flamePinnedFrame int
	flameReqGen      uint64
	flameSelected    *FlameSpanSelection
	flameHovered     *FlameSpanSelection
	flameViewStart   float64
	flameViewEnd     float64

	memoryAssets     *mcp.PerfMemoryAssetsResult
	memorySortCol    MemorySortColumn
	memorySortDesc   bool
	memoryKindFilter string
	memorySearch     string
}

// New returns a disconnected profiler that calls back into host.
func New(host Host) *State {
	if host.T == nil {
		host.T = func(key string, _ ...l10n.Arg) string { return key }
	}
	return &State{
		host:            host,
		profileSortCol:  ProfileSortFlat,
		profileSortDesc: true,
		flameMode:       "latest",
		flameViewStart:  0,
		flameViewEnd:    1,
		memorySortCol:   MemorySortBytes,
		memorySortDesc:  true,
	}
}

// SetScope binds the editor's UI scope, onto which background polls post their UI refreshes and from which the Save File dialog of a trace export opens.
func (s *State) SetScope(cx *core.Scope) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.scope = cx
	s.mu.Unlock()
}

// PlayActive reports whether the profiler is attached to the editor's own Play-mode session.
func (s *State) PlayActive() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.client != nil && s.inEditorPlay
}

// Seq returns a counter that changes whenever the profiler's state does, for views to memoize on.
func (s *State) Seq() uint64 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seq
}

// Open reports whether the full Profiler panel is currently visible below the viewport.
func (s *State) Open() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.open
}

// SetOpen opens or closes the full Profiler panel below the viewport.
func (s *State) SetOpen(open bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	changed := s.open != open
	if changed {
		s.open = open
		s.seq++
	}
	shouldFetch := changed && open && s.client != nil
	metric := s.metric
	s.mu.Unlock()
	if changed {
		s.host.Notify()
	}
	if shouldFetch {
		s.refreshActiveTabAsync(metric)
	}
}

// Connected reports whether the editor's profiler is currently connected to a running game (remote MCP client or active Play-in-editor session).
func (s *State) Connected() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.client != nil
}

// Metric returns the currently active chart metric in the full Profiler panel.
func (s *State) Metric() Metric {
	if s == nil {
		return MetricFrame
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.metric
}

// SetMetric selects the active time-series chart in the full Profiler panel.
func (s *State) SetMetric(metric Metric) {
	if s == nil {
		return
	}
	if metric < MetricFrame || metric > MetricFlamegraph {
		metric = MetricFrame
	}
	s.mu.Lock()
	changed := s.metric != metric
	if changed {
		s.metric = metric
		s.seq++
	}
	shouldFetch := changed && s.open && s.client != nil
	s.mu.Unlock()
	if changed {
		s.host.Notify()
	}
	if shouldFetch {
		s.refreshActiveTabAsync(metric)
	}
}

// MonitorSearch returns the current search query filtering the Monitors tab list.
func (s *State) MonitorSearch() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.monitorSearch
}

// SetMonitorSearch updates the search query filtering the Monitors tab list.
func (s *State) SetMonitorSearch(query string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	changed := s.monitorSearch != query
	if changed {
		s.monitorSearch = query
		s.seq++
	}
	s.mu.Unlock()
	if changed {
		s.host.Notify()
	}
}

// MonitorSelected reports whether the named monitor is currently ticked for charting.
func (s *State) MonitorSelected(name string) bool {
	if s == nil || name == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.monitorSelected[name]
}

// SetMonitorSelected explicitly ticks or unticks the named monitor on the Monitors chart.
func (s *State) SetMonitorSelected(name string, selected bool) {
	if s == nil || name == "" {
		return
	}
	s.mu.Lock()
	if s.monitorSelected == nil {
		s.monitorSelected = make(map[string]bool)
	}
	changed := s.monitorSelected[name] != selected || !s.monitorTouched
	s.monitorTouched = true
	if selected {
		s.monitorSelected[name] = true
	} else {
		delete(s.monitorSelected, name)
	}
	if changed {
		s.seq++
	}
	s.mu.Unlock()
	if changed {
		s.host.Notify()
	}
}

// ToggleMonitor flips whether the named monitor is ticked on the Monitors chart.
func (s *State) ToggleMonitor(name string) {
	if s == nil || name == "" {
		return
	}
	s.mu.Lock()
	if s.monitorSelected == nil {
		s.monitorSelected = make(map[string]bool)
	}
	s.monitorTouched = true
	if s.monitorSelected[name] {
		delete(s.monitorSelected, name)
	} else {
		s.monitorSelected[name] = true
	}
	s.seq++
	s.mu.Unlock()
	s.host.Notify()
}

// Connect connects the editor's profiler to client, polling game_perf_readout and game_perf_zones while connected.
// Any previously connected profiler client is closed first. Passing nil disconnects the profiler.
func (s *State) Connect(client Client) {
	if s == nil {
		return
	}
	if client == nil {
		_ = s.Disconnect()
		return
	}
	label := "Connected · live"
	if mc, ok := client.(*mcpClient); ok && mc.label != "" {
		label = mc.label
	}
	s.Attach(client, false, label)
}

// Attach connects client under the source label label, clearing the recorded frames. inEditorPlay marks the editor's own Play-mode session, which the editor polls from its game loop instead of a background poller.
func (s *State) Attach(client Client, inEditorPlay bool, label string) {
	if s == nil {
		return
	}
	s.StopPoller()

	s.mu.Lock()
	prev := s.client
	prevProfileCancel := s.profileCancel
	s.generation++
	s.seq++
	s.client = client
	s.inEditorPlay = inEditorPlay
	s.sourceLabel = label
	s.lastErr = ""
	s.lastSampleCount = 0
	s.lastHistory = nil
	s.frames = nil
	s.zones = nil
	s.monitors = nil
	s.monitorSelected = nil
	s.monitorTouched = false
	s.monitorSearch = ""
	s.hasReadout = false
	s.readout = mcp.PerfReadoutResult{}
	s.recording = false
	s.recordedFrames = 0
	s.profile = nil
	s.profileRecording = false
	s.profileToken++
	s.profileCancel = nil
	s.profileErr = ""
	s.profileSortCol = ProfileSortFlat
	s.profileSortDesc = true
	s.flameSpans = nil
	s.flameMode = "latest"
	s.flamePinnedFrame = 0
	s.flameReqGen++
	s.flameSelected = nil
	s.flameHovered = nil
	s.flameViewStart = 0
	s.flameViewEnd = 1
	s.memoryAssets = nil
	s.memorySortCol = MemorySortBytes
	s.memorySortDesc = true
	s.memoryKindFilter = ""
	s.memorySearch = ""
	hasScope := s.scope != nil
	s.mu.Unlock()

	if prevProfileCancel != nil {
		prevProfileCancel()
	}
	if prev != nil && prev != client {
		_ = prev.Close()
	}

	// Play-in-editor drives Poll on the UI goroutine inside gameloop.Loop.Draw so local
	// gamedebug.Overlay and gamedebug.GCMonitor are never accessed concurrently from a background goroutine.
	if hasScope && !inEditorPlay {
		s.StartPoller()
	}
	s.host.Notify()
}

// Disconnect stops live polling and closes the connected profiler client, preserving recorded frames so the user can inspect or export them.
func (s *State) Disconnect() error {
	if s == nil {
		return nil
	}
	s.StopPoller()

	s.mu.Lock()
	prev := s.client
	prevProfileCancel := s.profileCancel
	if prev != nil || s.inEditorPlay || s.sourceLabel != "" || s.profileRecording {
		s.generation++
		s.seq++
	}
	s.client = nil
	s.inEditorPlay = false
	s.sourceLabel = ""
	s.profileRecording = false
	s.profileToken++
	s.profileCancel = nil
	s.mu.Unlock()

	if prevProfileCancel != nil {
		prevProfileCancel()
	}
	var closeErr error
	if prev != nil {
		closeErr = prev.Close()
	}
	s.postOrNotify()
	return closeErr
}

// DetachPlay disconnects the profiler when it is attached to the editor's Play-mode session and leaves a remote connection alone.
func (s *State) DetachPlay() {
	if s == nil {
		return
	}
	s.mu.Lock()
	isPlay := s.inEditorPlay
	s.mu.Unlock()
	if !isPlay {
		return
	}
	_ = s.Disconnect()
}

// StartPoller starts polling a connected remote game in the background, unless polling already runs or the profiler is attached to Play mode.
func (s *State) StartPoller() {
	if s == nil {
		return
	}
	interval := s.host.PollInterval()
	if interval <= 0 {
		interval = defaultPollInterval
	}

	s.mu.Lock()
	if s.client == nil || s.inEditorPlay || s.pollStop != nil {
		s.mu.Unlock()
		return
	}
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	pollCtx, pollCancel := context.WithCancel(withBackground(context.Background()))
	s.pollStop = stopCh
	s.pollDone = doneCh
	s.pollCancel = pollCancel
	client := s.client
	s.mu.Unlock()

	go func() {
		defer close(doneCh)
		defer pollCancel()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		pollOnce := func() {
			if bound, ok := client.(scopeBoundClient); ok {
				if targetScope := bound.boundScope(); targetScope != nil && !targetScope.Disposed() {
					done := make(chan struct{})
					targetScope.Post(func() {
						ctx, cancel := context.WithTimeout(pollCtx, 2*time.Second)
						_ = s.Poll(ctx)
						cancel()
						close(done)
					})
					select {
					case <-done:
					case <-stopCh:
					}
					return
				}
			}
			ctx, cancel := context.WithTimeout(pollCtx, 2*time.Second)
			_ = s.Poll(ctx)
			cancel()
		}

		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				pollOnce()
			}
		}
	}()
}

// StopPoller stops background polling and waits for an in-flight poll to finish.
func (s *State) StopPoller() {
	if s == nil {
		return
	}
	s.mu.Lock()
	stopCh := s.pollStop
	doneCh := s.pollDone
	cancel := s.pollCancel
	s.pollStop = nil
	s.pollDone = nil
	s.pollCancel = nil
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if stopCh != nil {
		close(stopCh)
	}
	if doneCh != nil {
		<-doneCh
	}
}

// backgroundKey marks the context of work that runs on one of the profiler's own goroutines rather than on the one that owns the editor.
type backgroundKey struct{}

// withBackground returns ctx marked as running off the editor's goroutine, so that notifyFrom posts instead of calling the host directly.
func withBackground(ctx context.Context) context.Context {
	return context.WithValue(ctx, backgroundKey{}, true)
}

// notifyFrom refreshes the editor UI after a change made under ctx. A background goroutine always posts: without a mounted view, calling the host directly would race with the goroutine that owns the editor, such as one about to mount a view.
func (s *State) notifyFrom(ctx context.Context) {
	if ctx.Value(backgroundKey{}) != nil {
		s.host.Post(s.host.Notify)
		return
	}
	s.postOrNotify()
}

func (s *State) postOrNotify() {
	if s == nil {
		return
	}
	s.mu.Lock()
	scope := s.scope
	s.mu.Unlock()
	if scope != nil && !scope.Disposed() {
		scope.Post(func() {
			s.host.Notify()
		})
		return
	}
	s.host.Notify()
}

// Poll queries game_perf_readout (including frame history) and game_perf_zones from the connected game, updates the recorded frame history and zone table, and refreshes the UI.
func (s *State) Poll(ctx context.Context) error {
	if s == nil {
		return ErrNotConnected
	}
	if ctx == nil {
		ctx = context.Background()
	}

	s.mu.Lock()
	client := s.client
	gen := s.generation
	s.mu.Unlock()
	if client == nil {
		return ErrNotConnected
	}

	readoutRaw, err := client.CallTool(ctx, mcp.ToolPerfReadout, json.RawMessage(`{"include_history":true,"include_zones":true}`))
	if err != nil {
		s.mu.Lock()
		stale := s.generation != gen || s.client != client
		if !stale {
			s.lastErr = err.Error()
			s.seq++
		}
		s.mu.Unlock()
		if !stale {
			s.notifyFrom(ctx)
		}
		return err
	}

	var readout mcp.PerfReadoutResult
	if err := json.Unmarshal(readoutRaw, &readout); err != nil {
		s.mu.Lock()
		stale := s.generation != gen || s.client != client
		if !stale {
			s.lastErr = err.Error()
			s.seq++
		}
		s.mu.Unlock()
		if !stale {
			s.notifyFrom(ctx)
		}
		return fmt.Errorf("editor: decode %s result: %w", mcp.ToolPerfReadout, err)
	}
	sanitizePerfReadout(&readout)

	zones := readout.Zones
	var recording bool
	var recordedFrames int
	var fetchedFlame *mcp.PerfFrameSpansResult
	s.mu.Lock()
	flameMode := s.flameMode
	flamePinned := s.flamePinnedFrame
	flameReqGen := s.flameReqGen
	wantFlame := s.open && (s.metric == MetricFlamegraph || s.metric == MetricFrame)
	wantMemory := s.open && s.metric == MetricMemory
	s.mu.Unlock()

	if readout.Sources.Profiler {
		if zonesRaw, zErr := client.CallTool(ctx, mcp.ToolPerfZones, json.RawMessage(`{}`)); zErr == nil {
			var zonesRes mcp.PerfZonesResult
			if json.Unmarshal(zonesRaw, &zonesRes) == nil {
				zones = zonesRes.Zones
				recording = zonesRes.Recording
				recordedFrames = zonesRes.RecordedFrames
			}
		}
		if wantFlame {
			if fs, fsErr := fetchFrameSpans(ctx, client, flamePinned, flameMode); fsErr == nil && fs != nil {
				fetchedFlame = fs
			}
		}
	}

	var fetchedMemory *mcp.PerfMemoryAssetsResult
	if readout.Sources.Memory && wantMemory {
		if memRaw, mErr := client.CallTool(ctx, mcp.ToolPerfMemoryAssets, json.RawMessage(`{}`)); mErr == nil {
			var memRes mcp.PerfMemoryAssetsResult
			if json.Unmarshal(memRaw, &memRes) == nil {
				sanitizeMemoryAssetsResult(&memRes)
				fetchedMemory = &memRes
			}
		}
	}

	type fetchedMonitor struct {
		meta      mcp.PerfMonitorValue
		result    mcp.PerfMonitorResult
		hasResult bool
	}
	var fetchedMonitors []fetchedMonitor
	if readout.Sources.Monitors && len(readout.Monitors) > 0 {
		fetchedMonitors = make([]fetchedMonitor, 0, len(readout.Monitors))
		for _, mv := range readout.Monitors {
			if mv.Name == "" {
				continue
			}
			fm := fetchedMonitor{meta: mv}
			if argBytes, mErr := json.Marshal(struct {
				Name string `json:"name"`
			}{Name: mv.Name}); mErr == nil {
				if monRaw, callErr := client.CallTool(ctx, mcp.ToolPerfMonitor, json.RawMessage(argBytes)); callErr == nil {
					var monRes mcp.PerfMonitorResult
					if json.Unmarshal(monRaw, &monRes) == nil {
						fm.result = monRes
						fm.hasResult = true
					}
				}
			}
			fetchedMonitors = append(fetchedMonitors, fm)
		}
	}

	now := time.Now()
	s.mu.Lock()
	if s.generation != gen || s.client != client {
		s.mu.Unlock()
		return nil
	}
	s.hasReadout = true
	s.readout = readout
	s.zones = sortZones(zones)
	s.recording = recording
	s.recordedFrames = recordedFrames
	if fetchedFlame != nil && s.flameReqGen == flameReqGen {
		s.applyFetchedFlameLocked(flamePinned, fetchedFlame)
	}
	if fetchedMemory != nil {
		s.memoryAssets = fetchedMemory
	}
	s.lastErr = ""
	s.mergeHistoryLocked(now, readout, s.zones)
	for _, fm := range fetchedMonitors {
		s.mergeMonitorLocked(fm.meta, fm.result, fm.hasResult)
	}
	s.seq++
	s.mu.Unlock()

	s.notifyFrom(ctx)
	return nil
}

func (s *State) mergeHistoryLocked(now time.Time, readout mcp.PerfReadoutResult, zones []mcp.PerfZoneInfo) {
	var assetBytes, assetBudget int64
	var assetOver bool
	if readout.AssetMemory != nil {
		assetBytes = readout.AssetMemory.TotalBytes
		assetBudget = readout.AssetMemory.TotalBudget
		assetOver = readout.AssetMemory.OverBudget
	}

	var gpuPasses []mcp.PerfPassTime
	var latestGPUPassesTotal float64
	if readout.Render3D != nil && len(readout.Render3D.Passes) > 0 {
		gpuPasses = slices.Clone(readout.Render3D.Passes)
		for _, pt := range gpuPasses {
			latestGPUPassesTotal += pt.DurationMs
		}
	}

	makeFrame := func(sample mcp.PerfFrameSample, withDetails bool) Frame {
		fps := readout.FPS
		if sample.FrameMs > 0 {
			fps = 1000.0 / sample.FrameMs
		}
		var frameZones []mcp.PerfZoneInfo
		if withDetails && len(zones) > 0 {
			frameZones = slices.Clone(zones)
		}
		gpuMs := sample.GPUMs
		var framePasses []mcp.PerfPassTime
		if withDetails && len(gpuPasses) > 0 {
			framePasses = slices.Clone(gpuPasses)
			if gpuMs <= 0 {
				if readout.LatestGPUMs > 0 {
					gpuMs = readout.LatestGPUMs
				} else if readout.GPUMs > 0 {
					gpuMs = readout.GPUMs
				} else if latestGPUPassesTotal > 0 {
					gpuMs = latestGPUPassesTotal
				}
			}
		} else if len(gpuPasses) > 0 && sample.GPUMs > 0 && latestGPUPassesTotal > 0 {
			// Scale the latest pass proportions to earlier frames in the same batch that reported gpu_ms.
			scale := sample.GPUMs / latestGPUPassesTotal
			framePasses = make([]mcp.PerfPassTime, len(gpuPasses))
			for i, pt := range gpuPasses {
				framePasses[i] = mcp.PerfPassTime{
					Label:      pt.Label,
					DurationMs: pt.DurationMs * scale,
					Frame:      pt.Frame,
				}
			}
		}
		hasGPU := sample.GPUMs > 0 || (readout.Sources.GPUTiming && (gpuMs > 0 || len(framePasses) > 0))
		return Frame{
			Timestamp:          now,
			FrameMs:            sample.FrameMs,
			UpdateMs:           sample.UpdateMs,
			DrawMs:             sample.DrawMs,
			GPUMs:              gpuMs,
			HasGPU:             hasGPU,
			GPUPasses:          framePasses,
			FPS:                fps,
			AllocsPerFrame:     readout.AllocsPerFrame,
			AllocBytesPerFrame: readout.AllocBytesPerFrame,
			HeapBytes:          readout.HeapBytes,
			GCCount:            readout.GCCount,
			GCLastPauseMs:      readout.GCLastPauseMs,
			GCMaxPauseMs:       readout.GCMaxPauseMs,
			GCRecentHitches:    readout.GCRecentHitches,
			GCHitch:            sample.GCHitch,
			AssetMemoryBytes:   assetBytes,
			AssetMemoryBudget:  assetBudget,
			AssetOverBudget:    assetOver,
			Cause:              sample.Cause,
			Zones:              frameZones,
		}
	}

	if len(readout.History) > 0 {
		newCount := historyDelta(s.lastHistory, s.lastSampleCount, readout.History, readout.SampleCount)
		start := len(readout.History) - newCount
		for i := start; i < len(readout.History); i++ {
			isLast := i == len(readout.History)-1
			s.frames = append(s.frames, makeFrame(readout.History[i], isLast))
		}
		if newCount == 0 && len(s.frames) > 0 {
			last := &s.frames[len(s.frames)-1]
			if len(zones) > 0 && len(last.Zones) == 0 {
				last.Zones = slices.Clone(zones)
			}
			if len(gpuPasses) > 0 && len(last.GPUPasses) == 0 {
				last.GPUPasses = slices.Clone(gpuPasses)
				if last.GPUMs <= 0 {
					if readout.LatestGPUMs > 0 {
						last.GPUMs = readout.LatestGPUMs
					} else if latestGPUPassesTotal > 0 {
						last.GPUMs = latestGPUPassesTotal
					}
				}
				if readout.Sources.GPUTiming {
					last.HasGPU = true
				}
			}
		}
		s.lastHistory = slices.Clone(readout.History)
		s.lastSampleCount = readout.SampleCount
	} else if readout.LatestFrameMs > 0 || readout.FrameMs > 0 || len(zones) > 0 || len(gpuPasses) > 0 || readout.GPUMs > 0 {
		frameMs := readout.LatestFrameMs
		if frameMs <= 0 {
			frameMs = readout.FrameMs
		}
		if frameMs <= 0 {
			for _, z := range zones {
				frameMs += z.LastMs
			}
		}
		gpuMs := readout.LatestGPUMs
		if gpuMs <= 0 {
			gpuMs = readout.GPUMs
		}
		if gpuMs <= 0 {
			gpuMs = latestGPUPassesTotal
		}
		sample := mcp.PerfFrameSample{
			FrameMs:  frameMs,
			UpdateMs: readout.LatestUpdateMs,
			DrawMs:   readout.LatestDrawMs,
			GPUMs:    gpuMs,
		}
		if sample.UpdateMs <= 0 {
			sample.UpdateMs = readout.UpdateMs
		}
		if sample.DrawMs <= 0 {
			sample.DrawMs = readout.DrawMs
		}
		s.frames = append(s.frames, makeFrame(sample, true))
	}

	if len(s.frames) > maxFrames {
		drop := len(s.frames) - maxFrames
		s.frames = slices.Clone(s.frames[drop:])
	}
}

func historyDelta(prev []mcp.PerfFrameSample, prevCount int, cur []mcp.PerfFrameSample, curCount int) int {
	if len(cur) == 0 {
		return 0
	}
	if len(prev) == 0 || prevCount == 0 || curCount < prevCount {
		return len(cur)
	}
	if curCount > prevCount && curCount < gamedebug.FrameHistory {
		delta := curCount - prevCount
		if delta > len(cur) {
			return len(cur)
		}
		return delta
	}
	// Ring buffer is full or sample count unchanged: find the longest suffix of prev that matches a prefix of cur.
	maxOverlap := min(len(prev), len(cur))
	for k := maxOverlap; k >= 1; k-- {
		if slices.Equal(prev[len(prev)-k:], cur[:k]) {
			return len(cur) - k
		}
	}
	return len(cur)
}

func (s *State) mergeMonitorLocked(meta mcp.PerfMonitorValue, res mcp.PerfMonitorResult, hasResult bool) {
	if s.monitors == nil {
		s.monitors = make(map[string]*monitorTrack)
	}
	track, ok := s.monitors[meta.Name]
	if !ok {
		track = &monitorTrack{name: meta.Name, unit: meta.Unit}
		s.monitors[meta.Name] = track
		if !s.monitorTouched && len(s.monitorSelected) < 3 {
			if s.monitorSelected == nil {
				s.monitorSelected = make(map[string]bool)
			}
			s.monitorSelected[meta.Name] = true
		}
	}
	if meta.Unit != "" {
		track.unit = meta.Unit
	}
	if hasResult {
		if res.Unit != "" {
			track.unit = res.Unit
		}
		track.latest = sanitizeFiniteFloat64(res.Latest)
		clean := make([]float64, len(res.Samples))
		for i, v := range res.Samples {
			clean[i] = sanitizeFiniteFloat64(v)
		}
		if len(clean) > 0 {
			newCount := floatHistoryDelta(track.lastHistory, track.lastCount, clean, res.TotalSamples)
			start := len(clean) - newCount
			track.samples = append(track.samples, clean[start:]...)
			if len(track.samples) > maxFrames {
				drop := len(track.samples) - maxFrames
				track.samples = slices.Clone(track.samples[drop:])
			}
			track.lastHistory = clean
			track.lastCount = res.TotalSamples
		}
		return
	}
	val := sanitizeFiniteFloat64(meta.Value)
	track.latest = val
	if meta.SampleCount > 0 {
		track.samples = append(track.samples, val)
		if len(track.samples) > maxFrames {
			drop := len(track.samples) - maxFrames
			track.samples = slices.Clone(track.samples[drop:])
		}
	}
}

func floatHistoryDelta(prev []float64, prevCount int, cur []float64, curCount int) int {
	if len(cur) == 0 {
		return 0
	}
	if len(prev) == 0 || prevCount == 0 || curCount < prevCount {
		return len(cur)
	}
	if curCount > prevCount && curCount < gamedebug.FrameHistory {
		delta := curCount - prevCount
		if delta > len(cur) {
			return len(cur)
		}
		return delta
	}
	maxOverlap := min(len(prev), len(cur))
	for k := maxOverlap; k >= 1; k-- {
		if slices.Equal(prev[len(prev)-k:], cur[:k]) {
			return len(cur) - k
		}
	}
	return len(cur)
}

func sanitizeFiniteFloat64(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

func splitMonitorName(name string) (prefix, label string) {
	if p, rest, ok := strings.Cut(name, "/"); ok && p != "" && rest != "" {
		return p + "/", rest
	}
	return "", name
}

func sanitizeNonNegFloat64(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return v
}

func sanitizePerfReadout(r *mcp.PerfReadoutResult) {
	if r == nil {
		return
	}
	r.FrameMs = sanitizeNonNegFloat64(r.FrameMs)
	r.UpdateMs = sanitizeNonNegFloat64(r.UpdateMs)
	r.DrawMs = sanitizeNonNegFloat64(r.DrawMs)
	r.GPUMs = sanitizeNonNegFloat64(r.GPUMs)
	r.LatestFrameMs = sanitizeNonNegFloat64(r.LatestFrameMs)
	r.LatestUpdateMs = sanitizeNonNegFloat64(r.LatestUpdateMs)
	r.LatestDrawMs = sanitizeNonNegFloat64(r.LatestDrawMs)
	r.LatestGPUMs = sanitizeNonNegFloat64(r.LatestGPUMs)
	r.P99FrameMs = sanitizeNonNegFloat64(r.P99FrameMs)
	r.FPS = sanitizeNonNegFloat64(r.FPS)
	r.AllocsPerFrame = sanitizeNonNegFloat64(r.AllocsPerFrame)
	r.AllocBytesPerFrame = sanitizeNonNegFloat64(r.AllocBytesPerFrame)
	r.GCLastPauseMs = sanitizeNonNegFloat64(r.GCLastPauseMs)
	r.GCMaxPauseMs = sanitizeNonNegFloat64(r.GCMaxPauseMs)
	if r.Render3D != nil {
		r.Render3D.GPUMs = sanitizeNonNegFloat64(r.Render3D.GPUMs)
		for i := range r.Render3D.Passes {
			r.Render3D.Passes[i].DurationMs = sanitizeNonNegFloat64(r.Render3D.Passes[i].DurationMs)
		}
	}
	for i := range r.History {
		r.History[i].FrameMs = sanitizeNonNegFloat64(r.History[i].FrameMs)
		r.History[i].UpdateMs = sanitizeNonNegFloat64(r.History[i].UpdateMs)
		r.History[i].DrawMs = sanitizeNonNegFloat64(r.History[i].DrawMs)
		r.History[i].GPUMs = sanitizeNonNegFloat64(r.History[i].GPUMs)
	}
}

func sortZones(zones []mcp.PerfZoneInfo) []mcp.PerfZoneInfo {
	if len(zones) == 0 {
		return nil
	}
	out := slices.Clone(zones)
	for i := range out {
		out[i].LastMs = sanitizeNonNegFloat64(out[i].LastMs)
		out[i].AvgMs = sanitizeNonNegFloat64(out[i].AvgMs)
		out[i].MaxMs = sanitizeNonNegFloat64(out[i].MaxMs)
	}
	slices.SortFunc(out, func(a, b mcp.PerfZoneInfo) int {
		if a.LastMs != b.LastMs {
			if a.LastMs > b.LastMs {
				return -1
			}
			return 1
		}
		if a.AvgMs != b.AvgMs {
			if a.AvgMs > b.AvgMs {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

// Reset resets accumulated performance counters in the connected game via game_perf_reset (when connected) and clears the editor's recorded profiler timeline and zone table.
func (s *State) Reset(ctx context.Context) error {
	if s == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	s.mu.Lock()
	client := s.client
	s.mu.Unlock()

	var resetErr error
	if client != nil {
		if _, err := client.CallTool(ctx, mcp.ToolPerfReset, json.RawMessage(`{}`)); err != nil {
			resetErr = err
		}
	}

	s.mu.Lock()
	s.generation++
	s.seq++
	s.hasReadout = false
	s.readout = mcp.PerfReadoutResult{}
	s.zones = nil
	s.frames = nil
	for _, tr := range s.monitors {
		tr.latest = 0
		tr.samples = nil
		tr.lastCount = 0
		tr.lastHistory = nil
	}
	s.lastSampleCount = 0
	s.lastHistory = nil
	s.recordedFrames = 0
	s.profile = nil
	s.profileErr = ""
	s.flameSpans = nil
	s.flamePinnedFrame = 0
	s.flameReqGen++
	s.flameSelected = nil
	s.flameHovered = nil
	s.flameViewStart = 0
	s.flameViewEnd = 1
	s.memoryAssets = nil
	if resetErr != nil {
		s.lastErr = resetErr.Error()
	} else {
		s.lastErr = ""
	}
	s.mu.Unlock()

	s.notifyFrom(ctx)
	return resetErr
}

// ResetFromUI resets the profiler for the panel's Reset button, off the UI goroutine when the client is a remote game, and reports a failure in the status bar.
func (s *State) ResetFromUI() {
	if s == nil {
		return
	}
	s.mu.Lock()
	client := s.client
	isLocal := client == nil || s.inEditorPlay
	if !isLocal {
		_, isLocal = client.(scopeBoundClient)
	}
	if !isLocal {
		_, isLocal = client.(*bridgeClient)
	}
	s.mu.Unlock()

	if isLocal {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err := s.Reset(ctx)
		cancel()
		s.host.Report(err)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(withBackground(context.Background()), 2*time.Second)
		err := s.Reset(ctx)
		cancel()
		if err != nil {
			s.mu.Lock()
			scope := s.scope
			s.mu.Unlock()
			if scope != nil && !scope.Disposed() {
				scope.Post(func() { s.host.Report(err) })
			}
		}
	}()
}

// Snapshot returns an immutable snapshot of the editor's current profiler readout, recorded frames, sorted zones, and highlighted spike. It is safe to call from any goroutine.
func (s *State) Snapshot() Snapshot {
	if s == nil {
		return Snapshot{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	frames := slices.Clone(s.frames)
	for i := range frames {
		if len(frames[i].Zones) > 0 {
			frames[i].Zones = slices.Clone(frames[i].Zones)
		}
		if len(frames[i].GPUPasses) > 0 {
			frames[i].GPUPasses = slices.Clone(frames[i].GPUPasses)
		}
	}
	zones := slices.Clone(s.zones)

	var monitors []MonitorSeries
	if len(s.monitors) > 0 {
		monitors = make([]MonitorSeries, 0, len(s.monitors))
		for _, tr := range s.monitors {
			prefix, label := splitMonitorName(tr.name)
			monitors = append(monitors, MonitorSeries{
				Name:     tr.name,
				Unit:     tr.unit,
				Prefix:   prefix,
				Label:    label,
				Latest:   tr.latest,
				Samples:  slices.Clone(tr.samples),
				Selected: s.monitorSelected[tr.name],
			})
		}
		slices.SortFunc(monitors, func(a, b MonitorSeries) int {
			if a.Prefix != b.Prefix {
				if a.Prefix == "" {
					return 1
				}
				if b.Prefix == "" {
					return -1
				}
				return strings.Compare(a.Prefix, b.Prefix)
			}
			return strings.Compare(a.Name, b.Name)
		})
	}

	readout := s.readout
	if readout.AssetMemory != nil {
		memCopy := *readout.AssetMemory
		memCopy.Groups = slices.Clone(readout.AssetMemory.Groups)
		readout.AssetMemory = &memCopy
	}
	if readout.Render3D != nil {
		rCopy := *readout.Render3D
		if len(readout.Render3D.Passes) > 0 {
			rCopy.Passes = slices.Clone(readout.Render3D.Passes)
		}
		readout.Render3D = &rCopy
	}
	if len(readout.Monitors) > 0 {
		readout.Monitors = slices.Clone(readout.Monitors)
	}

	gpuPasses := summarizeGPUPasses(frames, readout.Render3D)
	gpuSupported := readout.Sources.GPUTiming
	if !gpuSupported && len(gpuPasses) > 0 {
		gpuSupported = true
	}

	source := s.sourceLabel
	if source == "" {
		if s.client != nil {
			source = s.host.T("profiler.connectedLive")
		} else {
			source = s.host.T("profiler.disconnected")
		}
	}

	var profCopy *mcp.ProfileResult
	if s.profile != nil {
		cp := *s.profile
		cp.Functions = sortProfileFunctions(slices.Clone(s.profile.Functions), s.profileSortCol, s.profileSortDesc)
		profCopy = &cp
	}

	var flameCopy *mcp.PerfFrameSpansResult
	if s.flameSpans != nil {
		cp := cloneFrameSpansResult(s.flameSpans)
		flameCopy = &cp
	}
	var flameSelCopy, flameHoverCopy *FlameSpanSelection
	if s.flameSelected != nil {
		cp := *s.flameSelected
		flameSelCopy = &cp
	}
	if s.flameHovered != nil {
		cp := *s.flameHovered
		flameHoverCopy = &cp
	}
	var memAssetsCopy *mcp.PerfMemoryAssetsResult
	if s.memoryAssets != nil {
		cp := filterAndSortMemoryAssets(*s.memoryAssets, s.memoryKindFilter, s.memorySearch, s.memorySortCol, s.memorySortDesc)
		memAssetsCopy = &cp
	}

	return Snapshot{
		Connected:          s.client != nil,
		InEditorPlay:       s.inEditorPlay,
		SourceLabel:        source,
		Open:               s.open,
		Metric:             s.metric,
		HasReadout:         s.hasReadout,
		Readout:            readout,
		Zones:              zones,
		GPUTimingSupported: gpuSupported,
		GPUPasses:          gpuPasses,
		Monitors:           monitors,
		MonitorSearch:      s.monitorSearch,
		Recording:          s.recording,
		RecordedFrames:     s.recordedFrames,
		Frames:             frames,
		Spike:              detectSpike(frames),
		LastError:          s.lastErr,
		Profile:            profCopy,
		ProfileRecording:   s.profileRecording,
		ProfileError:       s.profileErr,
		ProfileSortColumn:  s.profileSortCol,
		ProfileSortDesc:    s.profileSortDesc,
		FrameCapture:       s.frameCapture.Clone(),
		FrameCaptureSeq:    s.frameCaptureSeq,
		FrameCaptureError:  s.frameCaptureErr,
		FrameSelectedPass:  s.frameSelectedPass,
		FrameSelectedDraw:  s.frameSelectedDraw,
		FrameMaxDraws:      s.frameMaxDraws,
		FlameSpans:         flameCopy,
		FlameMode:          s.flameMode,
		FlamePinnedFrame:   s.flamePinnedFrame,
		FlameSelected:      flameSelCopy,
		FlameHovered:       flameHoverCopy,
		FlameViewStart:     s.flameViewStart,
		FlameViewEnd:       s.flameViewEnd,
		MemoryAssets:       memAssetsCopy,
		MemorySortColumn:   s.memorySortCol,
		MemorySortDesc:     s.memorySortDesc,
		MemoryKindFilter:   s.memoryKindFilter,
		MemorySearch:       s.memorySearch,
	}
}

func detectSpike(frames []Frame) *Spike {
	if len(frames) == 0 {
		return nil
	}
	visibleStart := 0
	if len(frames) > stripBars {
		visibleStart = len(frames) - stripBars
	}
	visible := frames[visibleStart:]
	slotOffset := stripBars - len(visible)

	bestIdx := -1
	bestHasCause := false
	bestMs := 0.0
	for i, f := range visible {
		cause := spikeCauseFor(f)
		hasCause := cause != ""
		isSpike := f.FrameMs > missedThresholdMs || hasCause
		if !isSpike {
			continue
		}
		if bestIdx < 0 ||
			(hasCause && !bestHasCause) ||
			(hasCause == bestHasCause && f.FrameMs > bestMs) {
			bestIdx = i
			bestHasCause = hasCause
			bestMs = f.FrameMs
		}
	}
	if bestIdx < 0 {
		return nil
	}
	f := visible[bestIdx]
	cause := spikeCauseFor(f)
	label := fmt.Sprintf("%.1f ms", f.FrameMs)
	if cause != "" {
		label = fmt.Sprintf("%.1f ms · %s", f.FrameMs, cause)
	}
	barIndex := slotOffset + bestIdx
	return &Spike{
		FrameIndex:   visibleStart + bestIdx,
		BarIndex:     barIndex,
		PositionFrac: (float64(barIndex) + 0.5) / float64(stripBars),
		FrameMs:      f.FrameMs,
		Cause:        cause,
		Label:        label,
	}
}

func spikeCauseFor(f Frame) string {
	if s := strings.TrimSpace(f.Cause); s != "" {
		return s
	}
	if f.GCHitch {
		return "GC pause"
	}
	return ""
}

// ExportTrace exports all recorded frames (and their zones) as Chrome/Perfetto Trace Event Format JSON through gamedebug.Profiler.WriteChromeTrace.
func (s *State) ExportTrace(w io.Writer) error {
	if s == nil {
		return ErrNoFrames
	}
	if w == nil {
		return errors.New("editor: nil trace writer")
	}

	snap := s.Snapshot()
	if len(snap.Frames) == 0 {
		return ErrNoFrames
	}

	prof := gamedebug.NewProfiler(len(snap.Frames))
	clock := time.Unix(0, 0).UTC()
	prof.SetNow(func() time.Time { return clock })
	prof.StartRecording(len(snap.Frames))

	for frameIdx, f := range snap.Frames {
		frameStart := clock
		frameDur := msToDuration(f.FrameMs)
		updDur := msToDuration(f.UpdateMs)
		drawDur := msToDuration(f.DrawMs)
		if frameDur <= 0 {
			frameDur = updDur + drawDur
		}
		if frameDur <= 0 {
			for _, z := range f.Zones {
				frameDur += msToDuration(z.LastMs)
			}
		}
		if frameDur <= 0 {
			frameDur = time.Microsecond
		}

		prof.BeginFrame()
		frameTok := prof.Begin("frame")

		if updDur > 0 {
			uTok := prof.Begin("update")
			clock = clock.Add(updDur)
			prof.End(uTok)
		}
		if drawDur > 0 {
			dTok := prof.Begin("draw")
			clock = clock.Add(drawDur)
			prof.End(dTok)
		}

		frameEnd := frameStart.Add(frameDur)
		if clock.Before(frameEnd) {
			clock = frameEnd
		}
		prof.End(frameTok)

		// Record each named timing zone from the game on its own Perfetto track aligned to the frame start.
		zoneCursor := frameStart
		for _, z := range f.Zones {
			if z.Name == "" || z.Name == "frame" || z.Name == "update" || z.Name == "draw" {
				continue
			}
			zDur := msToDuration(z.LastMs)
			if zDur <= 0 {
				zDur = msToDuration(z.AvgMs)
			}
			if zDur <= 0 {
				continue
			}
			clock = zoneCursor
			zTok := prof.Begin(z.Name)
			zoneCursor = zoneCursor.Add(zDur)
			clock = zoneCursor
			prof.End(zTok)
		}

		// Record each named monitor series as a Chrome/Perfetto counter ("C") event aligned to the frame start.
		if len(snap.Monitors) > 0 {
			clock = frameStart
			for _, mon := range snap.Monitors {
				if len(mon.Samples) == 0 {
					continue
				}
				offset := len(snap.Frames) - len(mon.Samples)
				sampleIdx := frameIdx - offset
				if sampleIdx >= 0 && sampleIdx < len(mon.Samples) {
					prof.RecordCounter(mon.Name, mon.Unit, mon.Samples[sampleIdx])
				}
			}
		}

		// Record GPU render passes on the dedicated "GPU" Perfetto track aligned to the frame start.
		if len(f.GPUPasses) > 0 {
			gpuCursor := frameStart
			for _, gp := range f.GPUPasses {
				if gp.Label == "" {
					continue
				}
				dur := msToDuration(gp.DurationMs)
				clock = gpuCursor
				prof.RecordGPUPass(gp.Label, dur)
				gpuCursor = gpuCursor.Add(dur)
			}
		} else if f.HasGPU && f.GPUMs > 0 {
			clock = frameStart
			prof.RecordGPUPass("gpu", msToDuration(f.GPUMs))
		}

		if clock.Before(frameEnd) {
			clock = frameEnd
		}
		prof.EndFrame()
	}

	return prof.WriteChromeTrace(w)
}

func summarizeGPUPasses(frames []Frame, render3dStats *mcp.PerfRender3DStats) []GPUPassSummary {
	type acc struct {
		label  string
		lastMs float64
		sumMs  float64
		maxMs  float64
		count  int
		frame  uint64
	}
	var order []string
	byLabel := make(map[string]*acc)
	addSample := func(pt mcp.PerfPassTime) {
		if pt.Label == "" {
			return
		}
		a, ok := byLabel[pt.Label]
		if !ok {
			a = &acc{label: pt.Label}
			byLabel[pt.Label] = a
			order = append(order, pt.Label)
		}
		a.lastMs = pt.DurationMs
		a.sumMs += pt.DurationMs
		if pt.DurationMs > a.maxMs {
			a.maxMs = pt.DurationMs
		}
		a.count++
		if pt.Frame > 0 {
			a.frame = pt.Frame
		}
	}

	// Summarize over the visible window (last stripBars frames) so avg/max reflect recent gameplay.
	start := 0
	if len(frames) > stripBars {
		start = len(frames) - stripBars
	}
	for _, f := range frames[start:] {
		for _, pt := range f.GPUPasses {
			addSample(pt)
		}
	}
	if len(order) == 0 && render3dStats != nil {
		for _, pt := range render3dStats.Passes {
			addSample(pt)
		}
	}
	if len(order) == 0 {
		return nil
	}
	out := make([]GPUPassSummary, 0, len(order))
	for _, label := range order {
		a := byLabel[label]
		avg := 0.0
		if a.count > 0 {
			avg = a.sumMs / float64(a.count)
		}
		out = append(out, GPUPassSummary{
			Label:  a.label,
			LastMs: a.lastMs,
			AvgMs:  avg,
			MaxMs:  a.maxMs,
			Frame:  a.frame,
		})
	}
	return out
}

// ExportTraceFile writes the recorded profiler frames as Chrome/Perfetto Trace Event Format JSON to path.
func (s *State) ExportTraceFile(path string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("editor: empty trace export path")
	}
	var buf bytes.Buffer
	if err := s.ExportTrace(&buf); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		return err
	}
	s.host.SetStatus("Exported profiler trace: " + path)
	s.host.Notify()
	return nil
}

// ExportTraceFromUI exports the recorded frames for the panel's Export Trace button: to Host.OnExportTrace when it returns a callback, otherwise through a Save File dialog on the bound scope.
func (s *State) ExportTraceFromUI() {
	if s == nil {
		return
	}
	var buf bytes.Buffer
	if err := s.ExportTrace(&buf); err != nil {
		s.host.ReportStatusError("Profiler export failed: " + err.Error())
		return
	}
	data := buf.Bytes()
	if onExport := s.host.OnExportTrace(); onExport != nil {
		if err := onExport(data); err != nil {
			s.host.ReportStatusError("Profiler export failed: " + err.Error())
			return
		}
		s.host.SetStatus("Exported profiler trace")
		s.host.Notify()
		return
	}
	s.mu.Lock()
	scope := s.scope
	s.mu.Unlock()
	if scope != nil && !scope.Disposed() {
		defaultName := "profiler-trace.json"
		if name := s.host.ProjectName(); name != "" {
			defaultName = strings.ToLower(strings.ReplaceAll(name, " ", "-")) + "-trace.json"
		}
		scope.SaveFile(core.SaveOptions{
			Name: defaultName,
			MIME: "application/json",
			Data: data,
		}, func(saved bool, path string, err error) {
			if err != nil {
				s.host.ReportStatusError("Profiler export failed: " + err.Error())
				return
			}
			if !saved {
				return
			}
			if path != "" {
				s.host.SetStatus("Exported profiler trace: " + path)
			} else {
				s.host.SetStatus("Exported profiler trace")
			}
			s.host.Notify()
		})
		return
	}
	s.host.ReportStatusError("Profiler export failed: no export destination configured")
}

// RecordCPUProfile invokes game_profile_cpu on the connected game for seconds (defaults to 5 when <= 0), stores the resulting summary, switches the Profiler panel to the Profiles tab, and refreshes the UI. It returns ErrProfileInProgress while another CPU profile recording is active.
func (s *State) RecordCPUProfile(ctx context.Context, seconds float64) (*mcp.ProfileResult, error) {
	if s == nil {
		return nil, ErrNotConnected
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if seconds <= 0 {
		seconds = mcp.DefaultProfileCPUSeconds
	}

	runCtx, runCancel := context.WithCancel(ctx)
	defer runCancel()

	s.mu.Lock()
	client := s.client
	if client == nil {
		s.mu.Unlock()
		return nil, ErrNotConnected
	}
	if s.profileRecording {
		s.mu.Unlock()
		return nil, ErrProfileInProgress
	}
	gen := s.generation
	s.profileToken++
	token := s.profileToken
	s.profileRecording = true
	s.profileCancel = runCancel
	s.profileErr = ""
	s.metric = MetricProfiles
	s.seq++
	s.mu.Unlock()
	s.notifyFrom(ctx)

	args, err := json.Marshal(struct {
		Seconds float64 `json:"seconds"`
	}{Seconds: seconds})
	if err != nil {
		s.finishProfileError(ctx, gen, token, client, err)
		return nil, err
	}

	var raw json.RawMessage
	if sc, ok := client.(*scopeClient); ok {
		raw, err = sc.callToolAsync(runCtx, mcp.ToolProfileCPU, json.RawMessage(args))
	} else {
		raw, err = client.CallTool(runCtx, mcp.ToolProfileCPU, json.RawMessage(args))
	}
	if err != nil {
		s.finishProfileError(ctx, gen, token, client, err)
		return nil, err
	}

	var res mcp.ProfileResult
	if err := json.Unmarshal(raw, &res); err != nil {
		decErr := fmt.Errorf("editor: decode %s result: %w", mcp.ToolProfileCPU, err)
		s.finishProfileError(ctx, gen, token, client, decErr)
		return nil, decErr
	}

	s.mu.Lock()
	if s.profileToken == token {
		s.profileRecording = false
		s.profileCancel = nil
	}
	if s.generation == gen && s.client == client {
		cp := res
		cp.Functions = slices.Clone(res.Functions)
		s.profile = &cp
		s.profileErr = ""
		s.metric = MetricProfiles
		s.seq++
	}
	s.mu.Unlock()
	s.notifyFrom(ctx)
	return &res, nil
}

func (s *State) finishProfileError(ctx context.Context, gen, token uint64, client Client, err error) {
	s.mu.Lock()
	changed := false
	if s.profileToken == token {
		if s.profileRecording {
			changed = true
		}
		s.profileRecording = false
		s.profileCancel = nil
	}
	if s.generation == gen && s.client == client && err != nil {
		s.profileErr = err.Error()
		changed = true
	}
	if changed {
		s.seq++
	}
	s.mu.Unlock()
	if changed {
		s.notifyFrom(ctx)
	}
}

// RecordCPUProfileFromUI starts a 5 s CPU profile (or Host.CPUProfileSeconds when positive) off the UI goroutine for the Record CPU button and reports errors in the status bar.
func (s *State) RecordCPUProfileFromUI() {
	if s == nil {
		return
	}
	seconds := mcp.DefaultProfileCPUSeconds
	if s.host.CPUProfileSeconds != nil {
		if override := s.host.CPUProfileSeconds(); override > 0 {
			seconds = override
		}
	}
	s.mu.Lock()
	if s.client == nil {
		s.mu.Unlock()
		s.host.Report(ErrNotConnected)
		return
	}
	if s.profileRecording {
		s.mu.Unlock()
		s.host.Report(ErrProfileInProgress)
		return
	}
	gen := s.generation
	s.mu.Unlock()

	go func() {
		timeout := time.Duration(seconds*float64(time.Second)) + 10*time.Second
		ctx, cancel := context.WithTimeout(withBackground(context.Background()), timeout)
		res, err := s.RecordCPUProfile(ctx, seconds)
		cancel()
		s.host.Post(func() {
			if err != nil {
				s.mu.Lock()
				stale := s.generation != gen
				s.mu.Unlock()
				if stale && errors.Is(err, context.Canceled) {
					return
				}
				s.host.Report(err)
				return
			}
			if res != nil && res.Path != "" {
				s.host.SetStatus("Recorded CPU profile: " + res.Path)
			} else {
				s.host.SetStatus("Recorded CPU profile")
			}
			s.host.Notify()
		})
	}()
}

// CaptureHeapProfile invokes game_profile_heap on the connected game, stores the resulting summary, switches the Profiler panel to the Profiles tab, and refreshes the UI.
func (s *State) CaptureHeapProfile(ctx context.Context) (*mcp.ProfileResult, error) {
	if s == nil {
		return nil, ErrNotConnected
	}
	if ctx == nil {
		ctx = context.Background()
	}

	s.mu.Lock()
	client := s.client
	gen := s.generation
	s.mu.Unlock()
	if client == nil {
		return nil, ErrNotConnected
	}

	var raw json.RawMessage
	var err error
	if sc, ok := client.(*scopeClient); ok {
		raw, err = sc.callToolAsync(ctx, mcp.ToolProfileHeap, json.RawMessage(`{}`))
	} else {
		raw, err = client.CallTool(ctx, mcp.ToolProfileHeap, json.RawMessage(`{}`))
	}
	if err != nil {
		s.mu.Lock()
		if s.generation == gen && s.client == client {
			s.profileErr = err.Error()
			s.metric = MetricProfiles
			s.seq++
		}
		s.mu.Unlock()
		s.notifyFrom(ctx)
		return nil, err
	}

	var res mcp.ProfileResult
	if err := json.Unmarshal(raw, &res); err != nil {
		decErr := fmt.Errorf("editor: decode %s result: %w", mcp.ToolProfileHeap, err)
		s.mu.Lock()
		if s.generation == gen && s.client == client {
			s.profileErr = decErr.Error()
			s.metric = MetricProfiles
			s.seq++
		}
		s.mu.Unlock()
		s.notifyFrom(ctx)
		return nil, decErr
	}

	s.mu.Lock()
	if s.generation == gen && s.client == client {
		cp := res
		cp.Functions = slices.Clone(res.Functions)
		s.profile = &cp
		s.profileErr = ""
		s.metric = MetricProfiles
		s.seq++
	}
	s.mu.Unlock()
	s.notifyFrom(ctx)
	return &res, nil
}

// CaptureHeapProfileFromUI triggers a heap profile snapshot for the Heap snapshot button, off the UI goroutine for remote clients, and reports errors in the status bar.
func (s *State) CaptureHeapProfileFromUI() {
	if s == nil {
		return
	}
	s.mu.Lock()
	client := s.client
	isLocal := client == nil || s.inEditorPlay
	if !isLocal {
		_, isLocal = client.(*bridgeClient)
	}
	s.mu.Unlock()

	if client == nil {
		s.host.Report(ErrNotConnected)
		return
	}
	if isLocal {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		res, err := s.CaptureHeapProfile(ctx)
		cancel()
		if err != nil {
			s.host.Report(err)
			return
		}
		if res != nil && res.Path != "" {
			s.host.SetStatus("Captured heap snapshot: " + res.Path)
		} else {
			s.host.SetStatus("Captured heap snapshot")
		}
		s.host.Notify()
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(withBackground(context.Background()), 10*time.Second)
		res, err := s.CaptureHeapProfile(ctx)
		cancel()
		s.host.Post(func() {
			if err != nil {
				s.host.Report(err)
				return
			}
			if res != nil && res.Path != "" {
				s.host.SetStatus("Captured heap snapshot: " + res.Path)
			} else {
				s.host.SetStatus("Captured heap snapshot")
			}
			s.host.Notify()
		})
	}()
}

// SetProfileSort explicitly sets the active sort column and direction for the sampled function table.
func (s *State) SetProfileSort(col ProfileSortColumn, desc bool) {
	if s == nil {
		return
	}
	if col < ProfileSortFlat || col > ProfileSortFunction {
		col = ProfileSortFlat
	}
	s.mu.Lock()
	changed := s.profileSortCol != col || s.profileSortDesc != desc
	if changed {
		s.profileSortCol = col
		s.profileSortDesc = desc
		s.seq++
	}
	s.mu.Unlock()
	if changed {
		s.host.Notify()
	}
}

// ToggleProfileSort selects col for the sampled function table, flipping direction when col is already active.
func (s *State) ToggleProfileSort(col ProfileSortColumn) {
	if s == nil {
		return
	}
	if col < ProfileSortFlat || col > ProfileSortFunction {
		col = ProfileSortFlat
	}
	s.mu.Lock()
	if s.profileSortCol == col {
		s.profileSortDesc = !s.profileSortDesc
	} else {
		s.profileSortCol = col
		s.profileSortDesc = col != ProfileSortFunction
	}
	s.seq++
	s.mu.Unlock()
	s.host.Notify()
}

// OpenProfileFunction opens entry's source file and line in the external editor via Host.OpenSourceFile.
func (s *State) OpenProfileFunction(entry mcp.ProfileFunctionResult) error {
	if s == nil {
		return errors.New("editor: nil profiler")
	}
	file := strings.TrimSpace(entry.File)
	if file == "" {
		return errors.New("editor: profiled function has no source file")
	}
	if s.host.OpenSourceFile == nil {
		return errors.New("editor: external source opener is not configured")
	}
	return s.host.OpenSourceFile(file, entry.Line)
}

// OpenProfileFunctionFromUI opens entry's source location in the external editor and reports any error in the status bar.
func (s *State) OpenProfileFunctionFromUI(entry mcp.ProfileFunctionResult) {
	if err := s.OpenProfileFunction(entry); err != nil {
		s.host.Report(err)
	}
}

// OpenProfileInPprof opens the latest captured profile file in `go tool pprof -http` on desktop (or calls Host.OnOpenPprof when configured).
func (s *State) OpenProfileInPprof() error {
	if s == nil {
		return ErrNoProfileFile
	}
	s.mu.Lock()
	var profilePath string
	if s.profile != nil {
		profilePath = strings.TrimSpace(s.profile.AbsPath)
		if profilePath == "" {
			profilePath = strings.TrimSpace(s.profile.Path)
		}
	}
	s.mu.Unlock()
	if profilePath == "" {
		return ErrNoProfileFile
	}
	if s.host.OnOpenPprof != nil {
		if fn := s.host.OnOpenPprof(); fn != nil {
			if err := fn(profilePath); err != nil {
				return err
			}
			s.host.SetStatus("Opened pprof: " + filepath.Base(profilePath))
			s.host.Notify()
			return nil
		}
	}
	if err := launchPprofHTTP(profilePath); err != nil {
		return err
	}
	s.host.SetStatus("Opened pprof: " + filepath.Base(profilePath))
	s.host.Notify()
	return nil
}

// OpenProfileInPprofFromUI invokes OpenProfileInPprof for the Open in pprof button and reports errors in the status bar.
func (s *State) OpenProfileInPprofFromUI() {
	if err := s.OpenProfileInPprof(); err != nil {
		s.host.Report(err)
	}
}

func sortProfileFunctions(fns []mcp.ProfileFunctionResult, col ProfileSortColumn, desc bool) []mcp.ProfileFunctionResult {
	if len(fns) <= 1 {
		return fns
	}
	slices.SortFunc(fns, func(a, b mcp.ProfileFunctionResult) int {
		var c int
		switch col {
		case ProfileSortCum:
			c = cmp.Compare(a.Cum, b.Cum)
			if c == 0 {
				c = cmp.Compare(a.Flat, b.Flat)
			}
		case ProfileSortFunction:
			c = strings.Compare(strings.ToLower(a.Function), strings.ToLower(b.Function))
			if c == 0 {
				c = strings.Compare(a.Function, b.Function)
			}
		default: // ProfileSortFlat
			c = cmp.Compare(a.Flat, b.Flat)
			if c == 0 {
				c = cmp.Compare(a.Cum, b.Cum)
			}
		}
		if desc {
			c = -c
		}
		if c != 0 {
			return c
		}
		if c = strings.Compare(a.Function, b.Function); c != 0 {
			return c
		}
		return strings.Compare(a.Location, b.Location)
	})
	return fns
}

func msToDuration(ms float64) time.Duration {
	if ms <= 0 || math.IsNaN(ms) || math.IsInf(ms, 0) {
		return 0
	}
	const maxDurationMs = float64(math.MaxInt64/time.Millisecond) - 1
	if ms >= maxDurationMs {
		return time.Duration(math.MaxInt64 - int64(time.Millisecond))
	}
	return time.Duration(math.Round(ms * float64(time.Millisecond)))
}

func formatBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	return formatUintBytes(uint64(n))
}

func formatUintBytes(n uint64) string {
	const (
		kib = 1024
		mib = 1024 * kib
		gib = 1024 * mib
	)
	switch {
	case n >= gib:
		return fmt.Sprintf("%.2f GiB", float64(n)/float64(gib))
	case n >= mib:
		return fmt.Sprintf("%.2f MiB", float64(n)/float64(mib))
	case n >= kib:
		return fmt.Sprintf("%.1f KiB", float64(n)/float64(kib))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

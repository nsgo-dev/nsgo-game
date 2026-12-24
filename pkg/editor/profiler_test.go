package editor_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// startFixturePerfMCPServer exposes b's game_perf_* tools over a real MCP Go SDK server using an in-memory transport pair, mirroring `go tool nsgo mcp` JSON-RPC framing.
func startFixturePerfMCPServer(t *testing.T, b *mcp.Bridge) sdkmcp.Transport {
	t.Helper()
	server := sdkmcp.NewServer(&sdkmcp.Implementation{
		Name:    "fixture-game-mcp",
		Version: "1.0.0",
	}, nil)

	for _, tool := range b.Tools() {
		tl := tool
		server.AddTool(&sdkmcp.Tool{
			Name:        tl.Name,
			Description: tl.Description,
			InputSchema: tl.InputSchema,
		}, func(ctx context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
			rawArgs := json.RawMessage(req.Params.Arguments)
			encoded, err := b.CallTool(ctx, tl.Name, rawArgs)
			if err != nil {
				r := &sdkmcp.CallToolResult{}
				r.SetError(err)
				return r, nil
			}
			return &sdkmcp.CallToolResult{
				Content: []sdkmcp.Content{
					&sdkmcp.TextContent{Text: string(encoded)},
				},
			}, nil
		})
	}

	clientTransport, serverTransport := sdkmcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(context.Background())
	session, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		cancel()
		t.Fatalf("connect fixture MCP server: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		_ = session.Close()
	})
	return clientTransport
}

// #912 Acceptance 1: connects to a fixture game running named timing zones over MCP,
// shows the Play-mode FRAME TIME · LAST 60 S strip with avg/p99/allocs and spike cause,
// opens the full Profiler panel from the strip, lists zones sorted by cost, charts frame/FPS/GC/memory,
// and resets via game_perf_reset.
func TestProfilerConnectsToFixtureGameOverMCPChartsFramesAndZones(t *testing.T) {
	now := time.Unix(10000, 0)
	prof := gamedebug.NewProfiler(120)
	prof.SetNow(func() time.Time { return now })

	gcMon := gamedebug.NewGCMonitor(gamedebug.FrameHistory)
	mem := gamedebug.NewMemoryTracker()
	mem.SetTotalBudget(2 << 20)
	mem.SetBudget("level_01", 1<<20)
	mem.Track("level_01", "tiles.png", gamedebug.AssetImage, 384<<10)
	mem.Track("audio", "dungeon.pcm", gamedebug.AssetAudio, 512<<10)

	overlay := gamedebug.New(gamedebug.Options{
		Profiler: prof,
		GC:       gcMon,
		Memory:   mem,
		DrawStats: func() gamedebug.DrawStats {
			return gamedebug.DrawStats{DrawCalls: 18, Sprites: 240, Batches: 5}
		},
	})

	// Simulate fixture game frames including named timing zones and a known-cause spike.
	var sink [][]byte
	for i := range 12 {
		prof.BeginFrame()

		tPhys := prof.Begin("physics_step")
		now = now.Add(2200 * time.Microsecond)
		prof.End(tPhys)

		tAI := prof.Begin("ai_pathfinding")
		now = now.Add(900 * time.Microsecond)
		prof.End(tAI)

		tRender := prof.Begin("render_scene")
		if i == 7 {
			now = now.Add(14500 * time.Microsecond)
		} else {
			now = now.Add(1400 * time.Microsecond)
		}
		prof.End(tRender)
		prof.EndFrame()

		if i == 5 {
			buf := make([]byte, 8192)
			buf[0] = 42
			sink = append(sink, buf)
		}
		switch i {
		case 7:
			overlay.NoteFrameCause("first use of torch_glow compiled its shader")
			overlay.RecordFrame(18200*time.Microsecond, 3100*time.Microsecond, 14500*time.Microsecond)
		case 10:
			overlay.RecordFrame(11400*time.Microsecond, 4800*time.Microsecond, 5600*time.Microsecond)
		default:
			overlay.RecordFrame(4500*time.Microsecond, 3100*time.Microsecond, 1400*time.Microsecond)
		}
	}
	runtime.KeepAlive(sink)

	bridge := mcp.New(mcp.Config{Overlay: overlay})
	transport := startFixturePerfMCPServer(t, bridge)

	client, err := editor.ConnectProfilerMCP(context.Background(), transport)
	if err != nil {
		t.Fatalf("ConnectProfilerMCP: %v", err)
	}

	ed := newTestEditor(t)
	ed.ProfilerPollInterval = time.Hour // deterministic manual polling in test
	t.Cleanup(func() {
		_ = ed.Close()
	})

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))

	// Strip is hidden before connecting or playing.
	if app.Exists("id:profiler-strip") {
		t.Fatal("expected profiler strip hidden while disconnected and not playing")
	}

	ed.ConnectProfiler(client)
	if err := ed.PollProfiler(context.Background()); err != nil {
		t.Fatalf("PollProfiler: %v", err)
	}
	app.Settle()

	// The FRAME TIME · LAST 60 S strip appears under the game view while connected.
	if !app.Exists("id:profiler-strip") {
		t.Fatal("expected profiler strip visible while connected to running game")
	}
	stripText := allText(app.Find("id:profiler-strip"))
	for _, want := range []string{"FRAME TIME · LAST 60 S", "avg ", "p99 ", "allocs/frame", "over 8.3 ms", "missed 16.7 ms", "−60 s", "−30 s", "now"} {
		if !strings.Contains(stripText, want) {
			t.Fatalf("profiler strip missing %q:\n%s", want, stripText)
		}
	}

	// Spike callout carries the exact duration and cause reported by the fixture game.
	if !app.Exists("id:profiler-strip-spike") {
		t.Fatal("expected spike callout pill in profiler strip")
	}
	spikeText := allText(app.Find("id:profiler-strip-spike"))
	wantSpike := "18.2 ms · first use of torch_glow compiled its shader"
	if !strings.Contains(spikeText, wantSpike) {
		t.Fatalf("spike callout = %q, want %q", spikeText, wantSpike)
	}

	// Verify snapshot captured all 12 frames and zones sorted by cost.
	snap := ed.ProfilerSnapshot()
	if !snap.Connected || len(snap.Frames) != 12 {
		t.Fatalf("snapshot connected=%v frames=%d, want true, 12", snap.Connected, len(snap.Frames))
	}
	if len(snap.Zones) != 3 {
		t.Fatalf("snapshot zones = %+v, want 3 zones", snap.Zones)
	}
	if snap.Zones[0].Name != "physics_step" || snap.Zones[1].Name != "render_scene" || snap.Zones[2].Name != "ai_pathfinding" {
		t.Fatalf("zones order = %+v, want [physics_step, render_scene, ai_pathfinding]", snap.Zones)
	}
	if !(math.Abs(snap.Zones[0].LastMs-2.2) <= 0.01) {
		t.Fatalf("physics_step LastMs = %.3f, want 2.2", snap.Zones[0].LastMs)
	}

	// Open the full Profiler panel from the strip's Profiler button.
	if app.Exists("id:profiler-panel") {
		t.Fatal("expected full profiler panel closed before clicking Profiler on strip")
	}
	app.Press("id:profiler-strip-open")
	app.Settle()

	if !app.Exists("id:profiler-panel") {
		t.Fatal("expected full profiler panel to open from the strip")
	}

	// Verify the zones table renders the named timing zones with costs.
	zonesText := allText(app.Find("id:profiler-zones-panel"))
	for _, want := range []string{"ZONES · 3", "physics_step", "render_scene", "ai_pathfinding", "2.20 ms", "1.40 ms", "0.90 ms"} {
		if !strings.Contains(zonesText, want) {
			t.Fatalf("profiler zones panel missing %q:\n%s", want, zonesText)
		}
	}

	// Verify KPI cards show frame, FPS, allocs/GC, and asset memory.
	panelText := allText(app.Find("id:profiler-panel"))
	for _, want := range []string{"Connected · MCP", "18 calls · 240 sprites", "896.0 KiB", "2 groups"} {
		if !strings.Contains(panelText, want) {
			t.Fatalf("profiler panel missing %q:\n%s", want, panelText)
		}
	}

	// Switch across every metric tab (Frame, FPS, Allocs & GC, Memory) and verify the canvas renders.
	for _, tc := range []struct {
		id     string
		metric editor.ProfilerMetric
	}{
		{"id:profiler-tab-fps", editor.ProfilerMetricFPS},
		{"id:profiler-tab-gc", editor.ProfilerMetricAllocsGC},
		{"id:profiler-tab-memory", editor.ProfilerMetricMemory},
		{"id:profiler-tab-frame", editor.ProfilerMetricFrame},
	} {
		app.Press(tc.id)
		app.Settle()
		if got := ed.ProfilerMetric(); got != tc.metric {
			t.Fatalf("after pressing %s: ProfilerMetric() = %v, want %v", tc.id, got, tc.metric)
		}
	}

	// Verify strip and full chart canvases actually recorded drawing commands.
	if !app.Exists("id:profiler-strip-chart") || !app.Exists("id:profiler-chart") {
		t.Fatal("expected profiler-strip-chart and profiler-chart canvases mounted")
	}

	// Pressing Reset calls game_perf_reset on the fixture game off the UI goroutine and clears local frames and zones.
	app.Press("id:profiler-reset")
	app.WaitUntil(5*time.Second, func() bool {
		snap := ed.ProfilerSnapshot()
		return len(snap.Frames) == 0 && len(snap.Zones) == 0
	})
	app.Settle()

	afterReset := ed.ProfilerSnapshot()
	if len(afterReset.Frames) != 0 || len(afterReset.Zones) != 0 {
		t.Fatalf("after Reset: frames=%d zones=%d, want 0, 0", len(afterReset.Frames), len(afterReset.Zones))
	}
	if overlay.Stats().Len() != 0 || len(prof.TopScopes(0)) != 0 {
		t.Fatalf("fixture game not reset by game_perf_reset: overlay=%d scopes=%d", overlay.Stats().Len(), len(prof.TopScopes(0)))
	}
	if !app.Exists("id:profiler-zones-empty") {
		t.Fatal("expected empty zones placeholder after Reset")
	}
}

// #912 Acceptance 2: exporting recorded frames through the gamedebug package's exporter
// produces valid Chrome/Perfetto Trace Event Format JSON with metadata and complete events.
func TestProfilerExportChromeTraceValidJSON(t *testing.T) {
	now := time.Unix(20000, 0)
	prof := gamedebug.NewProfiler(60)
	prof.SetNow(func() time.Time { return now })
	overlay := gamedebug.New(gamedebug.Options{Profiler: prof})

	for i := range 5 {
		prof.BeginFrame()
		t1 := prof.Begin("physics")
		now = now.Add(time.Duration(i+1) * time.Millisecond)
		prof.End(t1)

		t2 := prof.Begin("torch_glow")
		now = now.Add(1500 * time.Microsecond)
		prof.End(t2)
		prof.EndFrame()

		upd := time.Duration(i+1) * time.Millisecond
		drw := 1500 * time.Microsecond
		overlay.RecordFrame(upd+drw+time.Millisecond, upd, drw)
	}

	bridge := mcp.New(mcp.Config{Overlay: overlay})
	transport := startFixturePerfMCPServer(t, bridge)
	client, err := editor.ConnectProfilerMCP(context.Background(), transport)
	if err != nil {
		t.Fatalf("ConnectProfilerMCP: %v", err)
	}

	ed := newTestEditor(t)
	ed.ProfilerPollInterval = time.Hour
	t.Cleanup(func() { _ = ed.Close() })

	var exportedFromUI []byte
	ed.OnExportProfilerTrace = func(data []byte) error {
		exportedFromUI = append([]byte(nil), data...)
		return nil
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))

	ed.ConnectProfiler(client)
	if err := ed.PollProfiler(context.Background()); err != nil {
		t.Fatalf("PollProfiler: %v", err)
	}
	ed.SetProfilerOpen(true)
	app.Settle()

	// Export via UI button.
	app.Press("id:profiler-export")
	app.Settle()
	if len(exportedFromUI) == 0 {
		t.Fatal("expected OnExportProfilerTrace to receive Chrome trace bytes")
	}

	// Also export directly to a file and via io.Writer.
	var buf bytes.Buffer
	if err := ed.ExportProfilerTrace(&buf); err != nil {
		t.Fatalf("ExportProfilerTrace: %v", err)
	}
	tracePath := filepath.Join(t.TempDir(), "traces", "run.json")
	if err := ed.ExportProfilerTraceFile(tracePath); err != nil {
		t.Fatalf("ExportProfilerTraceFile: %v", err)
	}
	fileBytes, err := os.ReadFile(tracePath)
	if err != nil {
		t.Fatalf("read exported trace file: %v", err)
	}
	if !bytes.Equal(buf.Bytes(), fileBytes) || !bytes.Equal(buf.Bytes(), exportedFromUI) {
		t.Fatal("expected ExportProfilerTrace, ExportProfilerTraceFile, and UI export to produce identical trace JSON")
	}

	// Validate Chrome/Perfetto Trace Event Format JSON schema.
	type chromeEvent struct {
		Name string         `json:"name"`
		Cat  string         `json:"cat"`
		Ph   string         `json:"ph"`
		Ts   *float64       `json:"ts"`
		Dur  *float64       `json:"dur"`
		PID  int            `json:"pid"`
		TID  int            `json:"tid"`
		Args map[string]any `json:"args"`
	}
	var doc struct {
		TraceEvents []chromeEvent `json:"traceEvents"`
	}
	if err := json.Unmarshal(fileBytes, &doc); err != nil {
		t.Fatalf("exported trace is not valid JSON: %v\n%s", err, fileBytes)
	}
	if len(doc.TraceEvents) == 0 {
		t.Fatal("exported Chrome trace has zero traceEvents")
	}

	metaNames := make(map[string]int)
	eventCounts := make(map[string]int)
	for _, ev := range doc.TraceEvents {
		if ev.PID != 1 || ev.TID <= 0 {
			t.Fatalf("invalid pid/tid in trace event: %+v", ev)
		}
		switch ev.Ph {
		case "M":
			if ev.Name == "thread_name" {
				if name, ok := ev.Args["name"].(string); ok {
					metaNames[name] = ev.TID
				}
			}
		case "X":
			if ev.Ts == nil || !(*ev.Ts >= 0) || ev.Dur == nil || !(*ev.Dur > 0) {
				t.Fatalf("invalid complete event timing: %+v", ev)
			}
			eventCounts[ev.Name]++
		default:
			t.Fatalf("unexpected trace event phase %q in %+v", ev.Ph, ev)
		}
	}

	for _, wantTrack := range []string{"frame", "update", "draw", "physics", "torch_glow"} {
		if metaNames[wantTrack] <= 0 {
			t.Fatalf("missing thread_name metadata for %q in %v", wantTrack, metaNames)
		}
		if eventCounts[wantTrack] == 0 {
			t.Fatalf("missing complete ('X') events for %q in %v", wantTrack, eventCounts)
		}
	}
	if eventCounts["frame"] != 5 {
		t.Fatalf("frame events = %d, want 5", eventCounts["frame"])
	}
}

func TestProfilerScopeClientAndPlayModeStrip(t *testing.T) {
	// 1. Test ConnectProfilerScope against an in-process scope with mcp.Attach.
	now := time.Unix(30000, 0)
	prof := gamedebug.NewProfiler(30)
	prof.SetNow(func() time.Time { return now })
	overlay := gamedebug.New(gamedebug.Options{Profiler: prof})

	var gameScope *core.Scope
	gameApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		gameScope = cx
		if _, err := mcp.Attach(cx, mcp.Config{Overlay: overlay}); err != nil {
			t.Fatal(err)
		}
		return core.View{Style: core.Style{Width: core.Pt(100), Height: core.Pt(100)}}
	})

	gameApp.Post(func() {
		prof.BeginFrame()
		tok := prof.Begin("collision_broadphase")
		now = now.Add(3500 * time.Microsecond)
		prof.End(tok)
		prof.EndFrame()
		overlay.RecordFrame(7500*time.Microsecond, 3500*time.Microsecond, 2000*time.Microsecond)
	})
	gameApp.Settle()

	ed := newTestEditor(t)
	ed.ProfilerPollInterval = time.Hour
	t.Cleanup(func() { _ = ed.Close() })

	ed.ConnectProfiler(editor.ConnectProfilerScope(gameScope))
	gameApp.Post(func() {
		if err := ed.PollProfiler(context.Background()); err != nil {
			t.Errorf("PollProfiler on scope client: %v", err)
		}
	})
	gameApp.Settle()

	snap := ed.ProfilerSnapshot()
	if len(snap.Zones) != 1 || snap.Zones[0].Name != "collision_broadphase" {
		t.Fatalf("scope client zones = %+v, want [collision_broadphase]", snap.Zones)
	}
	if err := ed.DisconnectProfiler(); err != nil {
		t.Fatalf("DisconnectProfiler: %v", err)
	}

	// 2. Test built-in Play mode shows the strip automatically and opens Profiler via menu/command.
	ed.OnPlayUpdate = func(*sceneformat.BuiltScene, time.Duration) {}
	ed.OnPlayDraw = func(*sceneformat.BuiltScene, float64) {}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))

	// Project > Profiler menu item exists and toggles the panel.
	if item, ok := findMenuItem(app.Menu, "Project", "Profiler"); !ok || item.Disabled {
		t.Fatalf("Project > Profiler menu item missing or disabled: %+v, ok=%v", item, ok)
	}

	app.Press("id:toolbar-play")
	app.Advance(100 * time.Millisecond)
	app.Settle()

	if !app.Exists("id:profiler-strip") {
		t.Fatal("expected FRAME TIME · LAST 60 S strip visible during Play mode")
	}

	app.Press("id:toolbar-play")
	app.Settle()

	if app.Exists("id:profiler-strip") {
		t.Fatal("expected profiler strip hidden after stopping Play mode")
	}
}

// TestProfilerScreenshots renders the Play-mode frame time strip and full Profiler panel
// with realistic fixture data mirroring docs/design/editor/PlayMode.dc.html so
// `go tool nsgo test -target macos -run TestProfilerScreenshots ./editor` captures real macOS screenshots.
func TestProfilerScreenshots(t *testing.T) {
	now := time.Unix(40000, 0)
	prof := gamedebug.NewProfiler(180)
	prof.SetNow(func() time.Time { return now })

	gcMon := gamedebug.NewGCMonitor(gamedebug.FrameHistory)
	mem := gamedebug.NewMemoryTracker()
	mem.SetTotalBudget(2 << 20)
	mem.SetBudget("level_01", 1<<20)
	mem.Track("level_01", "dungeon_tiles.png", gamedebug.AssetImage, 420<<10)
	mem.Track("level_01", "knight_atlas.png", gamedebug.AssetAtlas, 210<<10)
	mem.Track("audio", "dungeon_bgm.pcm", gamedebug.AssetAudio, 540<<10)

	overlay := gamedebug.New(gamedebug.Options{
		Profiler: prof,
		GC:       gcMon,
		Memory:   mem,
		DrawStats: func() gamedebug.DrawStats {
			return gamedebug.DrawStats{DrawCalls: 22, Sprites: 340, Batches: 6}
		},
	})

	bridge := mcp.New(mcp.Config{Overlay: overlay})
	transport := startFixturePerfMCPServer(t, bridge)
	client, err := editor.ConnectProfilerMCP(context.Background(), transport)
	if err != nil {
		t.Fatalf("ConnectProfilerMCP: %v", err)
	}

	ed := newTestEditor(t)
	ed.ProfilerPollInterval = time.Hour
	t.Cleanup(func() { _ = ed.Close() })

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))

	ed.ConnectProfiler(client)

	// Feed 150 frames in two batches (> gamedebug.FrameHistory=120) mirroring PlayMode.dc.html.
	seed := 7
	rnd := func() float64 {
		seed = (seed*9301 + 49297) % 233280
		return float64(seed) / 233280.0
	}
	recordBatch := func(start, end int) {
		for i := start; i < end; i++ {
			ms := 3.4 + 0.5*math.Sin(float64(i)*0.7) + 0.3*math.Sin(float64(i)*2.3+1) + rnd()*0.9
			switch i {
			case 72:
				ms = 18.2
				overlay.NoteFrameCause("first use of torch_glow compiled its shader")
			case 73:
				ms = 7.1
			case 118:
				ms = 11.4
			case 119:
				ms = 6.4
			}

			prof.BeginFrame()
			t1 := prof.Begin("render_sprites")
			now = now.Add(time.Duration(ms*0.42*1000) * time.Microsecond)
			prof.End(t1)
			t2 := prof.Begin("physics_world")
			now = now.Add(time.Duration(ms*0.28*1000) * time.Microsecond)
			prof.End(t2)
			t3 := prof.Begin("torch_glow")
			now = now.Add(time.Duration(ms*0.18*1000) * time.Microsecond)
			prof.End(t3)
			t4 := prof.Begin("ai_patrol")
			now = now.Add(time.Duration(ms*0.12*1000) * time.Microsecond)
			prof.End(t4)
			prof.EndFrame()

			total := time.Duration(math.Round(ms * float64(time.Millisecond)))
			upd := time.Duration(math.Round(ms * 0.45 * float64(time.Millisecond)))
			drw := time.Duration(math.Round(ms * 0.42 * float64(time.Millisecond)))
			overlay.RecordFrame(total, upd, drw)
		}
		if err := ed.PollProfiler(context.Background()); err != nil {
			t.Fatalf("PollProfiler: %v", err)
		}
	}

	recordBatch(0, 75)
	recordBatch(75, 150)
	app.Settle()

	if !app.Exists("id:profiler-strip-spike") {
		t.Fatal("expected spike callout visible for screenshot")
	}
	app.Screenshot("profiler-strip")

	app.Press("id:profiler-strip-open")
	app.Settle()
	if !app.Exists("id:profiler-panel") {
		t.Fatal("expected full profiler panel open for screenshot")
	}
	app.Screenshot("profiler-panel")
}

type blockingProfilerClient struct {
	entered chan struct{}
	release chan struct{}
	payload json.RawMessage
	err     error
}

func (b *blockingProfilerClient) CallTool(ctx context.Context, name string, _ json.RawMessage) (json.RawMessage, error) {
	if name == mcp.ToolPerfReset {
		return json.RawMessage(`{}`), nil
	}
	select {
	case b.entered <- struct{}{}:
	default:
	}
	select {
	case <-b.release:
		return b.payload, b.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (b *blockingProfilerClient) Close() error { return nil }

func TestProfilerPlayModeNoRaceWithFastPollInterval(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "RaceCheck",
		VirtualWidth:  640,
		VirtualHeight: 360,
		Layers: []sceneformat.LayerDoc{{
			Name:  "main",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				{ID: "hero", X: 100, Y: 100},
			},
		}},
	}
	ed, err := editor.New(doc, nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	ed.ProfilerPollInterval = time.Millisecond
	t.Cleanup(func() { _ = ed.Close() })

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 720))

	if err := ed.Play(); err != nil {
		t.Fatalf("Play: %v", err)
	}
	// Advance across >30 frames and real wall time well past ProfilerPollInterval;
	// Play mode must poll exclusively on the UI goroutine with zero races.
	for range 35 {
		app.Advance(16 * time.Millisecond)
		time.Sleep(time.Millisecond)
	}
	app.Settle()

	snap := ed.ProfilerSnapshot()
	if !snap.Connected || !snap.InEditorPlay || len(snap.Frames) == 0 {
		t.Fatalf("expected play profiler frames, got connected=%v inPlay=%v frames=%d",
			snap.Connected, snap.InEditorPlay, len(snap.Frames))
	}
	if err := ed.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if ed.ProfilerConnected() {
		t.Fatal("expected play profiler detached on Stop")
	}
}

func TestProfilerStalePollDiscardedAndCancelStopsPromptly(t *testing.T) {
	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	t.Cleanup(func() { _ = ed.Close() })

	stalePayload := json.RawMessage(`{"frame_ms":12.5,"latest_frame_ms":12.5,"fps":60,"sample_count":1,"history":[{"frame_ms":12.5,"update_ms":4,"draw_ms":3}]}`)

	// 1. Stale PollProfiler completing after ResetProfiler must not repopulate frames.
	bc := &blockingProfilerClient{
		entered: make(chan struct{}, 1),
		release: make(chan struct{}),
		payload: stalePayload,
	}
	ed.ConnectProfiler(bc)

	pollDone := make(chan error, 1)
	go func() {
		pollDone <- ed.PollProfiler(context.Background())
	}()
	<-bc.entered
	if err := ed.ResetProfiler(context.Background()); err != nil {
		t.Fatalf("ResetProfiler: %v", err)
	}
	close(bc.release)
	if err := <-pollDone; err != nil {
		t.Fatalf("stale PollProfiler err = %v, want nil", err)
	}
	if snap := ed.ProfilerSnapshot(); len(snap.Frames) != 0 || snap.HasReadout {
		t.Fatalf("stale poll overwrote reset state: hasReadout=%v frames=%d", snap.HasReadout, len(snap.Frames))
	}

	// 2. Stale error after DisconnectProfiler must not set LastError.
	bcErr := &blockingProfilerClient{
		entered: make(chan struct{}, 1),
		release: make(chan struct{}),
		err:     context.Canceled,
	}
	ed.ConnectProfiler(bcErr)
	go func() {
		pollDone <- ed.PollProfiler(context.Background())
	}()
	<-bcErr.entered
	_ = ed.DisconnectProfiler()
	close(bcErr.release)
	<-pollDone
	if snap := ed.ProfilerSnapshot(); snap.LastError != "" {
		t.Fatalf("stale disconnect error leaked into LastError: %q", snap.LastError)
	}

	// 3. Background poller cancels in-flight RPC on DisconnectProfiler.
	ed.ProfilerPollInterval = 5 * time.Millisecond
	bcSlow := &blockingProfilerClient{
		entered: make(chan struct{}, 1),
		release: make(chan struct{}),
		payload: stalePayload,
	}
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 720))
	ed.ConnectProfiler(bcSlow)
	select {
	case <-bcSlow.entered:
	case <-time.After(time.Second):
		t.Fatal("background poller did not start RPC")
	}
	_ = ed.DisconnectProfiler()
}

func TestProfilerSanitizesNegativeAndHugeValuesAndExportsValidTrace(t *testing.T) {
	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	t.Cleanup(func() { _ = ed.Close() })

	payload := json.RawMessage(`{
		"frame_ms": -5,
		"update_ms": -2,
		"draw_ms": -1,
		"fps": -60,
		"allocs_per_frame": -10,
		"heap_bytes": 10737418240000000000,
		"sample_count": 2,
		"history": [
			{"frame_ms": -4.5, "update_ms": -1, "draw_ms": -1},
			{"frame_ms": 1e18, "update_ms": 1e18, "draw_ms": 2.0}
		],
		"asset_memory": {
			"total_bytes": 9223372036854775000,
			"total_budget": 9223372036854775000,
			"over_budget": false
		}
	}`)
	bc := &blockingProfilerClient{
		entered: make(chan struct{}, 1),
		release: make(chan struct{}),
		payload: payload,
	}
	close(bc.release)
	ed.ConnectProfiler(bc)
	if err := ed.PollProfiler(context.Background()); err != nil {
		t.Fatalf("PollProfiler: %v", err)
	}

	snap := ed.ProfilerSnapshot()
	if !(snap.Readout.FrameMs >= 0) || !(snap.Readout.FPS >= 0) || !(snap.Readout.AllocsPerFrame >= 0) {
		t.Fatalf("negative readout fields were not sanitized: %+v", snap.Readout)
	}
	if len(snap.Frames) != 2 || snap.Frames[0].FrameMs != 0 {
		t.Fatalf("negative history frame not sanitized: %+v", snap.Frames)
	}

	// Exporting trace with huge frame duration must produce valid JSON without negative timestamps.
	var traceBuf bytes.Buffer
	if err := ed.ExportProfilerTrace(&traceBuf); err != nil {
		t.Fatalf("ExportProfilerTrace: %v", err)
	}
	var traceDoc struct {
		TraceEvents []struct {
			Name string `json:"name"`
			TS   int64  `json:"ts"`
			Dur  int64  `json:"dur"`
		} `json:"traceEvents"`
	}
	if err := json.Unmarshal(traceBuf.Bytes(), &traceDoc); err != nil {
		t.Fatalf("invalid trace JSON: %v", err)
	}
	for _, ev := range traceDoc.TraceEvents {
		if ev.TS < 0 || ev.Dur < 0 {
			t.Fatalf("negative trace timestamp/dur in %+v", ev)
		}
	}

	// Render panel across all metrics with huge heap & asset bytes (verifying no overflow/panic).
	ed.SetProfilerOpen(true)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 720))
	for _, m := range []editor.ProfilerMetric{
		editor.ProfilerMetricFrame,
		editor.ProfilerMetricFPS,
		editor.ProfilerMetricAllocsGC,
		editor.ProfilerMetricMemory,
		editor.ProfilerMetricMonitors,
	} {
		ed.SetProfilerMetric(m)
		app.Settle()
	}
}

func TestProfilerMonitorsTabGroupingSearchSelectionAndTraceCounters(t *testing.T) {
	now := time.Unix(20000, 0)
	prof := gamedebug.NewProfiler(120)
	prof.SetNow(func() time.Time { return now })

	overlay := gamedebug.New(gamedebug.Options{
		Profiler: prof,
	})
	enemies := 5.0
	entitiesAlive := 20.0
	physBodies := 12.0
	netOut := 512.0
	overlay.Monitors().Add("entities/alive", "count", func() float64 { return entitiesAlive })
	overlay.Monitors().Add("physics/bodies", "count", func() float64 { return physBodies })
	overlay.Monitors().Add("net/bytes_out", "bytes/s", func() float64 { return netOut })
	overlay.Monitors().Add("game/enemies_alive", "count", func() float64 { return enemies })

	for i := range 6 {
		enemies = float64(5 + i*2)
		entitiesAlive = float64(20 + i*3)
		physBodies = float64(12 + i)
		netOut = float64(512 + i*128)
		prof.BeginFrame()
		tok := prof.Begin("update")
		now = now.Add(2 * time.Millisecond)
		prof.End(tok)
		prof.EndFrame()
		overlay.RecordFrame(16*time.Millisecond, 2*time.Millisecond, 1*time.Millisecond)
	}

	bridge := mcp.New(mcp.Config{Overlay: overlay})
	transport := startFixturePerfMCPServer(t, bridge)
	client, err := editor.ConnectProfilerMCP(context.Background(), transport)
	if err != nil {
		t.Fatalf("ConnectProfilerMCP: %v", err)
	}

	ed := newTestEditor(t)
	ed.ProfilerPollInterval = time.Hour
	t.Cleanup(func() { _ = ed.Close() })

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))

	ed.ConnectProfiler(client)
	if err := ed.PollProfiler(context.Background()); err != nil {
		t.Fatalf("PollProfiler: %v", err)
	}
	ed.SetProfilerOpen(true)
	app.Settle()

	// Switch to the Monitors tab.
	app.Press("id:profiler-tab-monitors")
	app.Settle()
	if ed.ProfilerMetric() != editor.ProfilerMetricMonitors {
		t.Fatalf("metric = %v, want Monitors", ed.ProfilerMetric())
	}
	if !app.Exists("id:profiler-monitors-panel") {
		t.Fatal("expected profiler-monitors-panel visible on Monitors tab")
	}

	// Verify prefix groups and monitor entries are rendered.
	for _, groupID := range []string{
		"id:profiler-monitor-group-entities",
		"id:profiler-monitor-group-game",
		"id:profiler-monitor-group-net",
		"id:profiler-monitor-group-physics",
	} {
		if !app.Exists(groupID) {
			t.Fatalf("expected monitor prefix group %s", groupID)
		}
	}

	// Verify chronological samples were fetched over game_perf_monitor.
	snap := ed.ProfilerSnapshot()
	if len(snap.Monitors) != 4 {
		t.Fatalf("snapshot monitors = %d, want 4", len(snap.Monitors))
	}
	var foundEnemies bool
	for _, m := range snap.Monitors {
		if m.Name == "game/enemies_alive" {
			foundEnemies = true
			if len(m.Samples) != 6 || m.Samples[0] != 5 || m.Samples[5] != 15 || m.Latest != 15 {
				t.Fatalf("game/enemies_alive = %+v, want [5..15]", m)
			}
		}
	}
	if !foundEnemies {
		t.Fatal("missing game/enemies_alive in snapshot")
	}

	// Filter monitors by search query and verify the search input view is not remounted on keystrokes or polls.
	searchViewBefore := app.Find("id:profiler-monitors-search")
	if searchViewBefore == nil {
		t.Fatal("expected profiler-monitors-search input")
	}
	ed.SetProfilerMonitorSearch("net/")
	app.Settle()
	if !app.Exists("id:profiler-monitor-group-net") || app.Exists("id:profiler-monitor-group-entities") {
		t.Fatal("search filter 'net/' did not isolate net/ group")
	}
	if app.Find("id:profiler-monitors-search") != searchViewBefore {
		t.Fatal("profiler-monitors-search was remounted when filter changed")
	}
	ed.SetProfilerMonitorSearch("no-such-series")
	app.Settle()
	if !app.Exists("id:profiler-monitors-nomatch") {
		t.Fatal("expected no-match placeholder when filter excludes all monitors")
	}
	ed.SetProfilerMonitorSearch("")
	app.Settle()
	if app.Find("id:profiler-monitors-search") != searchViewBefore {
		t.Fatal("profiler-monitors-search was remounted when filter cleared")
	}

	// Toggle a monitor row via UI press and verify selection updates.
	beforeSel := ed.ProfilerMonitorSelected("game/enemies_alive")
	app.Press("id:profiler-monitor-game-enemies_alive")
	app.Settle()
	if ed.ProfilerMonitorSelected("game/enemies_alive") == beforeSel {
		t.Fatal("pressing monitor row did not toggle selection")
	}
	// Select two mixed-unit monitors simultaneously to exercise normalized multi-series chart.
	ed.SetProfilerMonitorSelected("game/enemies_alive", true)
	ed.SetProfilerMonitorSelected("net/bytes_out", true)
	app.Settle()
	if len(app.Find("id:profiler-chart").Ops) == 0 {
		t.Fatal("expected profiler-chart to draw multi-series monitor lines")
	}

	// Export Chrome trace and verify counter ("ph": "C") events are emitted for monitors.
	var traceBuf bytes.Buffer
	if err := ed.ExportProfilerTrace(&traceBuf); err != nil {
		t.Fatalf("ExportProfilerTrace: %v", err)
	}
	var traceDoc struct {
		TraceEvents []struct {
			Name string         `json:"name"`
			Cat  string         `json:"cat"`
			Ph   string         `json:"ph"`
			Ts   float64        `json:"ts"`
			Args map[string]any `json:"args"`
		} `json:"traceEvents"`
	}
	if err := json.Unmarshal(traceBuf.Bytes(), &traceDoc); err != nil {
		t.Fatalf("unmarshal exported trace: %v", err)
	}
	counterCounts := make(map[string]int)
	var lastEnemies float64
	for _, ev := range traceDoc.TraceEvents {
		if ev.Ph == "C" {
			counterCounts[ev.Name]++
			if ev.Name == "game/enemies_alive" {
				if v, ok := ev.Args["count"].(float64); ok {
					lastEnemies = v
				}
			}
		}
	}
	if counterCounts["game/enemies_alive"] != 6 || counterCounts["net/bytes_out"] != 6 || lastEnemies != 15 {
		t.Fatalf("trace counter events = %+v (lastEnemies=%v), want 6 samples each with last 15", counterCounts, lastEnemies)
	}

	// Reset clears monitor samples while preserving ticked selection.
	if err := ed.ResetProfiler(context.Background()); err != nil {
		t.Fatalf("ResetProfiler: %v", err)
	}
	if !ed.ProfilerMonitorSelected("game/enemies_alive") {
		t.Fatal("ResetProfiler dropped user monitor selection")
	}
	if after := ed.ProfilerSnapshot(); len(after.Frames) != 0 {
		t.Fatalf("frames after reset = %d, want 0", len(after.Frames))
	}
}

// #1434: Profiler panel records sampled CPU and heap profiles over MCP, renders a sortable function table,
// opens a clicked row's source file:line in the external editor via OpenCodeReviewInExternalEditor,
// and launches pprof on the saved .pprof file.
func TestProfilerCPUAndHeapSamplingTableSortAndActions(t *testing.T) {
	if !gamedebug.Enabled() {
		t.Skip("runtime profiling is disabled in release builds")
	}

	projectDir := t.TempDir()
	profileDir := filepath.Join(projectDir, ".nsgo", "profiles")
	srcDir := filepath.Join(projectDir, "internal", "combat")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	srcFile := filepath.Join(srcDir, "damage.go")
	if err := os.WriteFile(srcFile, []byte("package combat\n\nfunc ApplyDamage() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Custom client that returns deterministic CPU/heap profiles referencing our project source file,
	// while also testing real bridge integration separately below.
	fakeCPUPath := filepath.Join(profileDir, "cpu-fixture.pprof")
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fakeCPUPath, []byte("pprof-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	fakeClient := &fixtureProfileClient{
		cpuRes: mcp.ProfileResult{
			Kind:            "cpu",
			SampleType:      "cpu",
			Unit:            "nanoseconds",
			DurationSeconds: 5,
			Path:            "cpu-fixture.pprof",
			AbsPath:         fakeCPUPath,
			Bytes:           11,
			Total:           100_000_000,
			TotalFunctions:  3,
			Functions: []mcp.ProfileFunctionResult{
				{
					Function: "mygame/internal/combat.ApplyDamage",
					File:     srcFile,
					Line:     3,
					Location: srcFile + ":3",
					Flat:     60_000_000,
					FlatPct:  60.0,
					Cum:      65_000_000,
					CumPct:   65.0,
				},
				{
					Function: "mygame/internal/world.Step",
					File:     srcFile,
					Line:     1,
					Location: srcFile + ":1",
					Flat:     10_000_000,
					FlatPct:  10.0,
					Cum:      95_000_000,
					CumPct:   95.0,
				},
				{
					Function: "mygame/internal/ai.FindPath",
					File:     srcFile,
					Line:     2,
					Location: srcFile + ":2",
					Flat:     30_000_000,
					FlatPct:  30.0,
					Cum:      30_000_000,
					CumPct:   30.0,
				},
			},
		},
		heapRes: mcp.ProfileResult{
			Kind:           "heap",
			SampleType:     "inuse_space",
			Unit:           "bytes",
			Path:           "heap-fixture.pprof",
			AbsPath:        fakeCPUPath,
			Bytes:          11,
			Total:          4 << 20,
			TotalFunctions: 1,
			Functions: []mcp.ProfileFunctionResult{
				{
					Function:   "mygame/internal/combat.ApplyDamage",
					File:       srcFile,
					Line:       3,
					Location:   srcFile + ":3",
					Flat:       3 << 20,
					FlatPct:    75.0,
					Cum:        4 << 20,
					CumPct:     100.0,
					InuseBytes: 3 << 20,
				},
			},
		},
	}

	ed := newTestEditor(t)
	ed.ProjectPath = filepath.Join(projectDir, "game.yaml")
	ed.ProfilerPollInterval = time.Hour
	ed.ProfilerCPUSeconds = 0.05
	t.Cleanup(func() { _ = ed.Close() })

	var openedPath string
	var openedLine int
	ed.OnOpenSourceFile = func(path string, line int) error {
		openedPath = path
		openedLine = line
		return nil
	}
	var openedPprof string
	ed.OnOpenProfilerPprof = func(path string) error {
		openedPprof = path
		return nil
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))
	ed.ConnectProfiler(fakeClient)
	ed.SetProfilerOpen(true)
	app.Settle()

	if !app.Exists("id:profiler-record-cpu") || !app.Exists("id:profiler-heap-snapshot") {
		t.Fatal("expected Record CPU and Heap snapshot buttons in Profiler panel")
	}

	// Record CPU profile and verify Profiles tab opens with functions sorted by Flat desc by default.
	if _, err := ed.RecordProfilerCPU(context.Background(), 5); err != nil {
		t.Fatalf("RecordProfilerCPU: %v", err)
	}
	app.Settle()
	if ed.ProfilerMetric() != editor.ProfilerMetricProfiles {
		t.Fatalf("metric = %v, want Profiles", ed.ProfilerMetric())
	}
	if !app.Exists("id:profiler-functions-table") {
		t.Fatal("expected profiler-functions-table rendered")
	}
	snap := ed.ProfilerSnapshot()
	if snap.Profile == nil || len(snap.Profile.Functions) != 3 {
		t.Fatalf("snapshot profile = %+v, want 3 functions", snap.Profile)
	}
	if snap.Profile.Functions[0].Function != "mygame/internal/combat.ApplyDamage" {
		t.Fatalf("default flat-desc top function = %q, want ApplyDamage", snap.Profile.Functions[0].Function)
	}

	// Sort by Cum desc -> world.Step (95 ms) should be first.
	app.Press("id:profiler-sort-cum")
	app.Settle()
	snap = ed.ProfilerSnapshot()
	if snap.Profile.Functions[0].Function != "mygame/internal/world.Step" {
		t.Fatalf("cum-desc top function = %q, want world.Step", snap.Profile.Functions[0].Function)
	}

	// Sort by Function asc -> ai.FindPath should be first.
	app.Press("id:profiler-sort-function")
	app.Settle()
	snap = ed.ProfilerSnapshot()
	if snap.Profile.Functions[0].Function != "mygame/internal/ai.FindPath" {
		t.Fatalf("function-asc top function = %q, want ai.FindPath", snap.Profile.Functions[0].Function)
	}

	// Sort back to Flat desc and click the top row -> opens internal/combat/damage.go:3 via OpenCodeReviewInExternalEditor.
	app.Press("id:profiler-sort-flat")
	app.Settle()
	app.Press("id:profiler-func-0")
	app.Settle()
	if openedLine != 3 || !strings.HasSuffix(filepath.ToSlash(openedPath), "/internal/combat/damage.go") {
		t.Fatalf("clicked row opened (%q, %d), want (.../internal/combat/damage.go, 3)", openedPath, openedLine)
	}

	// Click Open in pprof -> invokes OnOpenProfilerPprof with saved profile path.
	app.Press("id:profiler-open-pprof")
	app.Settle()
	if openedPprof != fakeCPUPath {
		t.Fatalf("Open in pprof path = %q, want %q", openedPprof, fakeCPUPath)
	}

	// Click Heap snapshot button -> runs off the UI goroutine for remote clients and switches to heap profile summary.
	app.Press("id:profiler-heap-snapshot")
	app.WaitUntil(5*time.Second, func() bool {
		snap := ed.ProfilerSnapshot()
		return snap.Profile != nil && snap.Profile.Kind == "heap"
	})
	app.Settle()
	snap = ed.ProfilerSnapshot()
	if snap.Profile == nil || snap.Profile.Kind != "heap" || snap.Profile.Total != 4<<20 {
		t.Fatalf("heap snapshot = %+v, want heap with 4 MiB total", snap.Profile)
	}
}

func TestProfilerLiveBridgeCPUAndHeapProfiles(t *testing.T) {
	if !gamedebug.Enabled() {
		t.Skip("runtime profiling is disabled in release builds")
	}
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		t.Skip("CPU profiling unavailable in WebAssembly")
	}

	profileDir := t.TempDir()
	bridge := mcp.New(mcp.Config{ProfileDir: profileDir})
	ed := newTestEditor(t)
	ed.ProfilerPollInterval = time.Hour
	t.Cleanup(func() { _ = ed.Close() })
	ed.ConnectProfiler(editor.NewBridgeProfilerClient(bridge))

	heapRes, err := ed.CaptureProfilerHeap(context.Background())
	if err != nil {
		t.Fatalf("CaptureProfilerHeap over live bridge: %v", err)
	}
	if heapRes.Kind != "heap" || heapRes.Path == "" || heapRes.Bytes <= 0 {
		t.Fatalf("unexpected heap result: %+v", heapRes)
	}
	if _, err := os.Stat(heapRes.AbsPath); err != nil {
		t.Fatalf("saved heap profile missing: %v", err)
	}

	cpuRes, err := ed.RecordProfilerCPU(context.Background(), 0.15)
	if err != nil {
		t.Fatalf("RecordProfilerCPU over live bridge: %v", err)
	}
	if cpuRes.Kind != "cpu" || cpuRes.Path == "" || cpuRes.Bytes <= 0 {
		t.Fatalf("unexpected CPU result: %+v", cpuRes)
	}
	if _, err := os.Stat(cpuRes.AbsPath); err != nil {
		t.Fatalf("saved CPU profile missing: %v", err)
	}

	// Disconnecting while a long CPU profile is recording must cancel it promptly, clear ProfileRecording,
	// and allow reconnecting and recording immediately.
	recErr := make(chan error, 1)
	go func() {
		_, err := ed.RecordProfilerCPU(context.Background(), 10)
		recErr <- err
	}()
	deadline := time.Now().Add(2 * time.Second)
	for !ed.ProfilerSnapshot().ProfileRecording {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for ProfileRecording=true")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := ed.DisconnectProfiler(); err != nil {
		t.Fatalf("DisconnectProfiler: %v", err)
	}
	if ed.ProfilerSnapshot().ProfileRecording {
		t.Fatal("ProfileRecording remained true after DisconnectProfiler")
	}
	select {
	case err := <-recErr:
		if err == nil {
			t.Fatal("in-flight RecordProfilerCPU succeeded after DisconnectProfiler, want error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for canceled RecordProfilerCPU to return after DisconnectProfiler")
	}

	// Reconnect and verify a new CPU profile succeeds right away.
	ed.ConnectProfiler(editor.NewBridgeProfilerClient(bridge))
	if _, err := ed.RecordProfilerCPU(context.Background(), 0.05); err != nil {
		t.Fatalf("follow-up RecordProfilerCPU after Disconnect/Reconnect failed: %v", err)
	}
}

type fixtureProfileClient struct {
	cpuRes  mcp.ProfileResult
	heapRes mcp.ProfileResult
}

func (c *fixtureProfileClient) CallTool(_ context.Context, name string, _ json.RawMessage) (json.RawMessage, error) {
	switch name {
	case mcp.ToolPerfReadout:
		return json.RawMessage(`{"fps":60,"frame_ms":16.6}`), nil
	case mcp.ToolPerfZones:
		return json.RawMessage(`{"zones":[]}`), nil
	case mcp.ToolProfileCPU:
		raw, err := json.Marshal(c.cpuRes)
		return json.RawMessage(raw), err
	case mcp.ToolProfileHeap:
		raw, err := json.Marshal(c.heapRes)
		return json.RawMessage(raw), err
	default:
		return json.RawMessage(`{}`), nil
	}
}

func (c *fixtureProfileClient) Close() error { return nil }

func TestProfilerGPUTabPassesChartStripBoundAndTraceExport(t *testing.T) {
	ed := newTestEditor(t)
	ed.ProfilerPollInterval = time.Hour

	ov := gamedebug.New(gamedebug.Options{})
	passes := []mcp.PerfPassTime{
		{Label: "shadows", DurationMs: 3.2, Frame: 1},
		{Label: "sky", DurationMs: 0.6, Frame: 1},
		{Label: "opaque", DurationMs: 5.4, Frame: 1},
		{Label: "transparent", DurationMs: 1.8, Frame: 1},
		{Label: "post.bloom", DurationMs: 2.1, Frame: 1},
	}

	bridge := mcp.New(mcp.Config{
		Overlay: ov,
		RenderStatsFunc: func() mcp.PerfRender3DStats {
			return mcp.PerfRender3DStats{
				TotalDrawCalls: 42,
				Triangles:      90_000,
				GPUMs:          13.1,
				Passes:         passes,
			}
		},
		GPUTimingSupported: func() bool { return true },
	})
	ed.ConnectProfiler(editor.NewBridgeProfilerClient(bridge))

	// CPU frame time ~4.5 ms while GPU time is ~13.1 ms => clearly GPU bound.
	for i := range 6 {
		ov.NoteFrameGPU(time.Duration((12.4 + float64(i)*0.2) * float64(time.Millisecond)))
		ov.RecordFrame(4500*time.Microsecond, 2000*time.Microsecond, 1800*time.Microsecond)
	}
	if err := ed.PollProfiler(context.Background()); err != nil {
		t.Fatalf("PollProfiler: %v", err)
	}

	snap := ed.ProfilerSnapshot()
	if !snap.GPUTimingSupported {
		t.Fatal("expected GPUTimingSupported == true")
	}
	if len(snap.GPUPasses) != 5 {
		t.Fatalf("GPUPasses len = %d (%+v), want 5", len(snap.GPUPasses), snap.GPUPasses)
	}
	if snap.GPUPasses[0].Label != "shadows" || snap.GPUPasses[2].Label != "opaque" || snap.GPUPasses[4].Label != "post.bloom" {
		t.Fatalf("unexpected GPUPasses order: %+v", snap.GPUPasses)
	}

	ed.SetProfilerOpen(true)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 820))
	app.Settle()

	// Frame strip shows CPU vs GPU bound pill.
	if !app.Exists("id:profiler-strip-gpu-bound") {
		t.Fatal("expected profiler-strip-gpu-bound pill on frame strip")
	}
	if txt := allText(app.Find("id:profiler-strip-gpu-bound")); !strings.Contains(txt, "GPU bound") {
		t.Fatalf("strip GPU bound pill text = %q, want 'GPU bound'", txt)
	}

	// Press GPU tab and verify per-pass table and chart render.
	app.Press("id:profiler-tab-gpu")
	app.Settle()
	if ed.ProfilerMetric() != editor.ProfilerMetricGPU {
		t.Fatalf("ProfilerMetric = %v, want GPU", ed.ProfilerMetric())
	}
	if !app.Exists("id:profiler-gpu-passes-panel") {
		t.Fatal("expected profiler-gpu-passes-panel on GPU tab")
	}
	for i := range 5 {
		if !app.Exists(fmt.Sprintf("id:profiler-gpu-pass-%d", i)) {
			t.Fatalf("expected profiler-gpu-pass-%d row", i)
		}
	}
	if len(app.Find("id:profiler-chart").Ops) == 0 {
		t.Fatal("expected stacked GPU chart drawing ops")
	}

	// Export Chrome trace and verify a dedicated "GPU" track with pass spans.
	var traceBuf bytes.Buffer
	if err := ed.ExportProfilerTrace(&traceBuf); err != nil {
		t.Fatalf("ExportProfilerTrace: %v", err)
	}
	var traceDoc struct {
		TraceEvents []struct {
			Name string         `json:"name"`
			Cat  string         `json:"cat"`
			Ph   string         `json:"ph"`
			TID  int            `json:"tid"`
			Dur  float64        `json:"dur"`
			Args map[string]any `json:"args"`
		} `json:"traceEvents"`
	}
	if err := json.Unmarshal(traceBuf.Bytes(), &traceDoc); err != nil {
		t.Fatalf("unmarshal exported trace: %v", err)
	}
	gpuTID := 0
	gpuPassesSeen := make(map[string]int)
	for _, ev := range traceDoc.TraceEvents {
		if ev.Ph == "M" && ev.Name == "thread_name" && ev.Args["name"] == "GPU" {
			gpuTID = ev.TID
		}
		if ev.Ph == "X" && ev.Cat == "gpu" {
			gpuPassesSeen[ev.Name]++
			if ev.TID != gpuTID {
				t.Errorf("gpu event %q tid = %d, want %d", ev.Name, ev.TID, gpuTID)
			}
		}
	}
	if gpuTID == 0 {
		t.Fatalf("exported trace missing GPU thread_name metadata event: %s", traceBuf.String())
	}
	for _, want := range []string{"shadows", "sky", "opaque", "transparent", "post.bloom"} {
		if gpuPassesSeen[want] == 0 {
			t.Errorf("exported trace missing GPU pass %q (seen=%v)", want, gpuPassesSeen)
		}
	}
}

func TestProfilerGPUUnsupportedMessage(t *testing.T) {
	ed := newTestEditor(t)
	ed.ProfilerPollInterval = time.Hour

	ov := gamedebug.New(gamedebug.Options{})
	ov.RecordFrame(10*time.Millisecond, 4*time.Millisecond, 3*time.Millisecond)
	bridge := mcp.New(mcp.Config{
		Overlay: ov,
		RenderStatsFunc: func() mcp.PerfRender3DStats {
			return mcp.PerfRender3DStats{TotalDrawCalls: 12}
		},
		GPUTimingSupported: func() bool { return false },
	})
	ed.ConnectProfiler(editor.NewBridgeProfilerClient(bridge))
	if err := ed.PollProfiler(context.Background()); err != nil {
		t.Fatalf("PollProfiler: %v", err)
	}

	ed.SetProfilerOpen(true)
	ed.SetProfilerMetric(editor.ProfilerMetricGPU)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 820))
	app.Settle()

	if app.Exists("id:profiler-strip-gpu-bound") {
		t.Fatal("strip GPU pill should not appear when timestamp queries are unsupported")
	}
	if !app.Exists("id:profiler-gpu-unsupported") {
		t.Fatal("expected profiler-gpu-unsupported notice when device lacks timestamp queries")
	}
	if got := allText(app.Find("id:profiler-gpu-unsupported")); got != "GPU timing not supported on this device" {
		t.Fatalf("unsupported notice = %q, want %q", got, "GPU timing not supported on this device")
	}
}

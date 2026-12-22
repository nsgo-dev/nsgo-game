//go:build release

package gamedebug_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/expr"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/framedata"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestReleaseBuildIsDisabledZeroCostStub(t *testing.T) {
	if gamedebug.Enabled() {
		t.Fatal("Enabled() = true in release build, want false")
	}
	gamedebug.MarkPlayable()
	if got := gamedebug.StartupTimings(); got != (gamedebug.Startup{}) {
		t.Fatalf("StartupTimings() = %+v in release build, want empty", got)
	}

	dbg := gamedebug.New(gamedebug.Options{
		ToggleKey: "F3",
		Visible:   true,
		TargetFPS: 60,
		LineWidth: 2,
		Scenes: func() []gamedebug.SceneSnapshot {
			t.Error("Options.Scenes called in release build")
			return nil
		},
		AI: func() gamedebug.AISnapshot {
			t.Error("Options.AI called in release build")
			return gamedebug.AISnapshot{}
		},
	})

	if dbg.Visible() {
		t.Fatal("Visible() = true in release build, want false")
	}
	dbg.SetVisible(true)
	dbg.Toggle()
	dbg.NoteFrameCause("shader compile")
	dbg.RecordFrame(16*time.Millisecond, 4*time.Millisecond, 2*time.Millisecond)
	if dbg.Visible() {
		t.Fatal("Visible() became true after SetVisible/Toggle in release build")
	}

	var updates, draws int
	loop := &gameloop.Loop{
		Rate:   60,
		Update: func(time.Duration) { updates++ },
		Draw:   func(float64) { draws++ },
	}
	dbg.WrapLoop(loop)

	sp := sprite.NewSprite(sprite.Frame{Name: "hero", W: 16, H: 16, Width: 16, Height: 16})
	batch := &sprite.Batch{Sprites: []*sprite.Sprite{&sp}}
	shapes := gamedebug.ShapeOverlay{LineWidth: 2}
	box := core.Bounds{Origin: core.Point{X: 1, Y: 2}, Size: core.Size{Width: 10, Height: 12}}
	fighter := &framedata.Fighter{Moves: &framedata.Doc{Version: 1, Moves: []framedata.Move{{
		Name: "idle", Length: 1, Loop: true,
		Boxes: []framedata.Box{{Kind: framedata.KindHurt, Start: 1, End: 1, Width: 10, Height: 10}},
	}}}, Neutral: "idle"}
	(&framedata.World{Fighters: []*framedata.Fighter{fighter}}).Step()

	btIns := ai.NewBTInspector(ai.Named("root", ai.Action(func(time.Duration) ai.Status { return ai.StatusRunning })))
	fsm := flow.NewMachine("idle")
	steer := gamedebug.SteeringDebug{
		Agent:           ai.Agent{Pos: core.Point{X: 10, Y: 20}, Vel: core.Point{X: 5, Y: 0}, Radius: 8},
		DesiredVelocity: core.Point{X: 10, Y: 0},
		Target:          core.Point{X: 50, Y: 20},
		HasTarget:       true,
		Path:            []core.Point{{X: 10, Y: 20}, {X: 50, Y: 20}},
	}

	var viewNode core.Node
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		dbg.Attach(cx)
		loop.Run(cx)
		viewNode = dbg.View(cx)
		return core.View{
			Style: core.Style{Width: core.Pt(200), Height: core.Pt(200)},
			Children: []core.Node{
				core.Canvas{
					TestID: "canvas",
					Style:  core.Style{Width: core.Pt(200), Height: core.Pt(200)},
					Draw: func(d *core.Drawing, size core.Size) {
						dbg.Stats().DrawGraph(d, size, 60)
						dbg.DrawShapes(d, func(s *gamedebug.ShapeOverlay) {
							t.Error("DrawShapes callback invoked in release build")
							s.DrawBox(d, box, core.RGB(0x22C55E))
						})
						dbg.DrawBox(d, box, core.RGB(0x22C55E))
						dbg.DrawCircle(d, 10, 10, 5, core.RGB(0x38BDF8))
						dbg.DrawSpriteBounds(d, &sp, core.RGB(0xF59E0B))
						dbg.DrawBatchBounds(d, batch, core.RGB(0xF59E0B))
						shapes.DrawBox(d, box, core.RGB(0x22C55E))
						shapes.DrawCircle(d, 10, 10, 5, core.RGB(0x38BDF8))
						shapes.DrawSpriteBounds(d, &sp, core.RGB(0xF59E0B))
						shapes.DrawBatchBounds(d, batch, core.RGB(0xF59E0B))
						dbg.DrawFighterBoxes(d, fighter, core.RGB(0x38BDF8), core.RGB(0xEF4444))
						shapes.DrawFighterBoxes(d, fighter, core.RGB(0x38BDF8), core.RGB(0xEF4444))
						dbg.DrawSteering(d, steer)
						dbg.DrawVector(d, steer.Agent.Pos, steer.Agent.Vel, core.RGB(0x22C55E))
						dbg.DrawPath(d, steer.Path, core.RGB(0xA78BFA))
						dbg.DrawTarget(d, steer.Target, core.RGB(0xF59E0B))
						shapes.DrawSteering(d, steer)
						shapes.DrawVector(d, steer.Agent.Pos, steer.Agent.Vel, core.RGB(0x22C55E))
						shapes.DrawPath(d, steer.Path, core.RGB(0xA78BFA))
						shapes.DrawTarget(d, steer.Target, core.RGB(0xF59E0B))
					},
				},
				viewNode,
			},
		}
	})

	if viewNode != nil {
		t.Fatalf("View(cx) = %#v in release build, want nil", viewNode)
	}
	if app.Exists("debug-overlay") {
		t.Fatal("debug-overlay exists in release build")
	}

	if dbg.Paused() {
		t.Fatal("Paused() = true in release build, want false")
	}
	dbg.TogglePause()
	app.Key("F3")
	if dbg.Visible() || app.Exists("debug-overlay") {
		t.Fatal("pressing F3 showed overlay in release build")
	}
	// The loop control keys and panel are stripped too: nothing pauses, steps or rescales the loop.
	for _, key := range []string{"f8", "pause", "F10", "-", "=", "shift+="} {
		app.Key(key)
	}
	if loop.Paused || loop.TimeScale != 0 {
		t.Fatalf("loop control key changed the loop in release build: Paused=%v TimeScale=%v", loop.Paused, loop.TimeScale)
	}

	app.Advance(100 * time.Millisecond)
	if updates == 0 || draws == 0 {
		t.Fatalf("loop did not run normally after WrapLoop: updates=%d draws=%d", updates, draws)
	}

	dbg.RecordFrame(16*time.Millisecond, 4*time.Millisecond, 3*time.Millisecond)
	dbg.SetDrawStats(gamedebug.DrawStats{DrawCalls: 5, Sprites: 10})
	if dbg.HasDrawStats() || dbg.DrawStats() != (gamedebug.DrawStats{}) || dbg.DrawCounter() != nil || dbg.DrawBreaks() != nil {
		t.Fatal("Overlay recorded DrawStats or DrawCounter in release build")
	}
	dc := &gamedebug.DrawCounter{}
	dc.Atlas(10)
	dc.Single("mirror")
	dbgDC := gamedebug.New(gamedebug.Options{DrawCounter: dc})
	if dbgDC.HasDrawStats() || dbgDC.DrawCounter() != nil || dbgDC.DrawBreaks() != nil || dbgDC.DrawStats() != (gamedebug.DrawStats{}) {
		t.Fatal("Overlay exposed DrawCounter in release build")
	}
	dbg.ResetStats()
	dbg.SetScenes([]gamedebug.SceneSnapshot{{Name: "world"}})
	dbg.RefreshScenes()
	dbg.SetAI(gamedebug.BehaviorTreeSnapshot("guard", btIns))
	dbg.SetAI(gamedebug.BehaviorTreeBlackboardSnapshot("guard", btIns, ai.NewBlackboard()))
	dbg.SetAI(gamedebug.StateMachineSnapshot("guard", fsm))
	dbg.SetAIs([]gamedebug.AISnapshot{gamedebug.BehaviorTreeSnapshot("guard", btIns)})
	dbg.RefreshAI()
	if dbg.HasAI() || dbg.HasNet() || len(dbg.AISnapshots()) != 0 || len(gamedebug.BlackboardSnapshot(ai.NewBlackboard())) != 0 {
		t.Fatal("AI/Net release stubs returned non-empty state")
	}
	if got := dbg.AISnapshot(); got.Agent != "" || len(got.Tree) != 0 || got.Machine != nil || len(got.Blackboard) != 0 {
		t.Fatalf("AISnapshot() in release = %+v, want zero", got)
	}
	dbg.SetNet(gamedebug.NetSnapshot{
		Peers: []gamedebug.NetPeerStats{{Peer: 1, State: "connected", BytesPerSec: 128}},
		Replication: &gamedebug.NetReplicationStats{
			Entities: 3,
		},
	})
	dbg.RefreshNet()
	if got := dbg.NetSnapshot(); len(got.Peers) != 0 || len(got.Channels) != 0 || got.Replication != nil {
		t.Fatalf("NetSnapshot() in release = %+v, want zero", got)
	}
	dbg.ClearNet()
	_ = gamedebug.CloneAISnapshot(gamedebug.AISnapshot{Agent: "x"})
	_ = gamedebug.CloneNetSnapshot(gamedebug.NetSnapshot{})
	dbg.ClearAI()

	stats := dbg.Stats()
	stats.Record(16*time.Millisecond, 4*time.Millisecond, 3*time.Millisecond)
	if stats.Len() != 0 || stats.FPS() != 0 || stats.MaxTotal() != 0 || stats.Latest() != (gamedebug.FrameSample{}) || stats.At(0) != (gamedebug.FrameSample{}) || stats.Average() != (gamedebug.FrameSample{}) {
		t.Fatal("FrameStats recorded data in release build")
	}
	if out := stats.Samples(nil); len(out) != 0 {
		t.Fatalf("Samples() returned %d items in release build, want 0", len(out))
	}
	stats.Reset()

	if n := len(app.Find("canvas").Ops); n != 0 {
		t.Fatalf("canvas recorded %d ops in release build, want 0", n)
	}

	// Console release stubs.
	c := gamedebug.NewConsole()
	c.AttachLoop(loop)
	vFloat := 1.5
	vInt := 3
	vBool := true
	vStr := "hello"
	c.RegisterCommand("cmd", "help", func([]string) (string, error) {
		t.Error("console command invoked in release build")
		return "bad", nil
	})
	c.RegisterFunc("double", expr.Func{
		Params: []expr.Kind{expr.KindNumber},
		Result: expr.KindNumber,
		Call: func(args []expr.Value) (expr.Value, error) {
			t.Error("console expression function invoked in release build")
			return expr.Number(0), nil
		},
	})
	c.RegisterFloat("f", 0, 10, &vFloat)
	c.RegisterInt("i", 0, 10, &vInt)
	c.RegisterBool("b", &vBool)
	c.RegisterString("s", &vStr)
	if out, err := c.Exec("set f 9"); out != "" || err != nil || vFloat != 1.5 {
		t.Fatalf("Console.Exec in release = (%q, %v), vFloat=%v", out, err, vFloat)
	}
	if out, err := c.Exec("eval double(f)"); out != "" || err != nil {
		t.Fatalf("Console.Exec(eval) in release = (%q, %v)", out, err)
	}
	if len(c.Tunables()) != 0 || len(c.Commands()) != 0 || c.HasCommand("help") {
		t.Fatal("Console Tunables/Commands/HasCommand returned data in release build")
	}
	if _, ok := c.Tunable("f"); ok {
		t.Fatal("Console.Tunable returned true in release build")
	}
	if ch, err := c.SetTunable("f", 2.0, false); ch != (gamedebug.TunableChange{}) || err == nil || vFloat != 1.5 {
		t.Fatalf("Console.SetTunable in release = (%+v, %v), vFloat=%v; want an error and no change", ch, err, vFloat)
	}
	if len(c.History()) != 0 || c.HistoryPrev() != "" || c.HistoryNext() != "" || len(c.Entries()) != 0 || len(c.Complete("s")) != 0 {
		t.Fatal("Console history/entries/complete returned data in release build")
	}
	if err := c.SaveTunables(app.Storage(), "k"); err != nil {
		t.Fatalf("SaveTunables in release error = %v", err)
	}
	if err := c.LoadTunables(app.Storage(), "k"); err != nil {
		t.Fatalf("LoadTunables in release error = %v", err)
	}
	_ = gamedebug.ConsoleView(nil, c)

	// Profiler release stubs.
	p := gamedebug.NewProfiler(300)
	p.SetNow(time.Now)
	p.SetTraceContext(context.Background())
	p.StartRecording(10)
	p.BeginFrame()
	tok := p.Begin("physics")
	p.End(tok)
	p.Scope("render").End()
	p.RecordCounter("game/enemies", "count", 12)
	p.RecordGPUPass("shadows", time.Millisecond)
	p.RecordGPUPassWithDraws("opaque", time.Millisecond, 10)
	p.EndFrame()
	p.StopRecording()
	if p.Recording() || p.RecordedFrames() != 0 || len(p.TopScopes(5)) != 0 || len(p.FrameSpanSummaries()) != 0 || p.FrameSpans(0).Frame != 0 || p.SpikeFrameSpans().Frame != 0 {
		t.Fatal("Profiler recorded data in release build")
	}
	p.Reset()
	var traceBuf bytes.Buffer
	if err := p.WriteChromeTrace(&traceBuf); err != nil || traceBuf.Len() != 0 {
		t.Fatalf("WriteChromeTrace in release = (len=%d, err=%v), want (0, nil)", traceBuf.Len(), err)
	}

	// MemoryTracker release stubs + pure estimates.
	mem := gamedebug.NewMemoryTracker()
	mem.OnBudget = func(g gamedebug.GroupMemory) { t.Fatalf("OnBudget called in release build with %+v", g) }
	mem.SetBudget("lvl", 10)
	mem.SetTotalBudget(10)
	mem.Track("lvl", "a.png", gamedebug.AssetImage, 1000)
	if mem.GroupBytes("lvl") != 0 || mem.TotalBytes() != 0 || mem.TotalBudget() != 0 || len(mem.Groups()) != 0 || len(mem.Assets()) != 0 {
		t.Fatal("MemoryTracker recorded bytes in release build")
	}
	if err := mem.CheckBudget("lvl"); err != nil {
		t.Fatalf("CheckBudget in release error = %v", err)
	}
	if err := mem.CheckAllBudgets(); err != nil {
		t.Fatalf("CheckAllBudgets in release error = %v", err)
	}
	mem.Untrack("lvl", "a.png")
	mem.ReleaseGroup("lvl")
	if gamedebug.EstimateImageBytes(4, 4) != 64 || gamedebug.EstimatePCMBytes(10, 2, 2) != 40 {
		t.Fatal("Estimate helpers returned wrong values in release build")
	}

	// GCMonitor and alloc helper release stubs.
	gc := gamedebug.NewGCMonitor(60)
	if sample := gc.SampleFrame(16 * time.Millisecond); sample != (gamedebug.GCFrameSample{}) {
		t.Fatalf("GCMonitor.SampleFrame in release = %+v, want zero", sample)
	}
	if gc.TotalCycles() != 0 || gc.MaxPause() != 0 || gc.LastPause() != 0 || gc.RecentHitches() != 0 || gc.HeapObjectsBytes() != 0 || gc.AllocsPerFrame() != 0 || gc.AllocBytesPerFrame() != 0 || gc.Len() != 0 || gc.At(0) != (gamedebug.GCFrameSample{}) || gc.Latest() != (gamedebug.GCFrameSample{}) {
		t.Fatal("GCMonitor returned non-zero metrics in release build")
	}
	gc.Reset()
	if got := gamedebug.MeasureAllocs(10, func() { _ = make([]byte, 64) }); got != 0 {
		t.Fatalf("MeasureAllocs in release = %v, want 0", got)
	}
	gamedebug.AssertZeroAllocs(t, 10, func() { _ = make([]byte, 64) })

	// Named monitor release stubs.
	monitors := gamedebug.NewMonitors(4)
	monitors.Add("entities", "count", func() float64 { return 1 })
	gamedebug.MonitorEntities(monitors, entities.NewWorld())
	gamedebug.MonitorParticles(monitors, func() []*particles.Emitter { return nil })
	gamedebug.MonitorPhysics(monitors, &physics.World{})
	gamedebug.MonitorRigidPhysics(monitors, &physics.RigidWorld{})
	gamedebug.MonitorPhysics3D(monitors, physics3d.NewWorld())
	monitors.Sample()
	if monitors.Len() != 0 {
		t.Fatalf("Monitors.Len in release = %d, want 0", monitors.Len())
	}
	if _, ok := monitors.Get(gamedebug.MonitorNameEntitiesAlive); ok {
		t.Fatal("Monitors.Get returned true in release build")
	}
	if series := monitors.Series(); len(series) != 0 {
		t.Fatalf("Monitors.Series in release = %+v, want empty", series)
	}
	monitors.Reset()

	// Overlay accessors in release build.
	if dbg.Console() == nil || dbg.Profiler() == nil || dbg.Monitors() == nil || dbg.Memory() == nil || dbg.GC() == nil || dbg.VLog() == nil {
		t.Fatal("Overlay release accessors returned nil")
	}
	// Gameplay debugger & touch toggle release stubs.
	if dbg.HandleTouch(core.TouchEvent{Phase: core.TouchEnd}) {
		t.Fatal("HandleTouch returned true in release build")
	}
	child := core.View{TestID: "child"}
	if got, ok := dbg.WrapView(nil, child).(core.View); !ok || got.TestID != child.TestID {
		t.Fatal("WrapView wrapped child in release build")
	}
	dbg.RegisterCategory(nil)
	if dbg.UnregisterCategory("x") || dbg.Categories() != nil || dbg.PickedEntity() != "" || dbg.CategorySnapshots() != nil {
		t.Fatal("gameplay debugger category stubs returned non-empty state in release build")
	}
	dbg.SetPickedEntity("enemy")
	dbg.RefreshCategories()
	dbg.DrawCategories(nil)
	dbg.DrawVLog(nil, "enemy", 1, core.RGB(0x38BDF8))
	shapes.DrawVLogShapes(nil, nil, core.RGB(0x38BDF8))

	// Panic recorder release stubs.
	if rec := gamedebug.RecordPanic("boom", []byte("stack"), "ctx"); rec != (gamedebug.PanicRecord{}) {
		t.Fatalf("RecordPanic in release = %+v, want zero", rec)
	}
	if rec, ok := gamedebug.Recover("ctx"); ok || rec != (gamedebug.PanicRecord{}) {
		t.Fatalf("Recover in release = (%+v, %v), want zero/false", rec, ok)
	}
	ran := false
	if rec, panicked := gamedebug.RecoverFunc("ctx", func() { ran = true }); !ran || panicked || rec != (gamedebug.PanicRecord{}) {
		t.Fatalf("RecoverFunc in release ran=%v panicked=%v rec=%+v", ran, panicked, rec)
	}
	if rec, ok := gamedebug.LastPanic(); ok || rec != (gamedebug.PanicRecord{}) {
		t.Fatalf("LastPanic in release = (%+v, %v), want zero/false", rec, ok)
	}
	gamedebug.ClearPanic()

	// Movie capture release stubs.
	if _, err := gamedebug.RecordMovie(nil, loop, gamedebug.MovieOptions{Dir: t.TempDir(), FPS: 30, Frames: 1}); err == nil {
		t.Fatal("RecordMovie succeeded in release build, want error")
	}
	if _, err := gamedebug.StartMovie(nil, loop, gamedebug.MovieOptions{Dir: t.TempDir(), FPS: 30, Frames: 1}); err == nil {
		t.Fatal("StartMovie succeeded in release build, want error")
	}
	if _, ok, err := gamedebug.DevMovieOptions(); ok || err != nil {
		t.Fatalf("DevMovieOptions in release = (ok=%v, err=%v), want (false, nil)", ok, err)
	}

	// Runtime CPU/heap profiling release stubs.
	var cpuBuf, heapBuf bytes.Buffer
	if err := gamedebug.StartCPUProfile(&cpuBuf); err != nil || cpuBuf.Len() != 0 {
		t.Fatalf("StartCPUProfile in release = (len=%d, err=%v), want (0, nil)", cpuBuf.Len(), err)
	}
	gamedebug.StopCPUProfile()
	if b, err := gamedebug.ProfileCPU(10 * time.Millisecond); err != nil || len(b) != 0 {
		t.Fatalf("ProfileCPU in release = (len=%d, err=%v), want (0, nil)", len(b), err)
	}
	if err := gamedebug.WriteHeapProfile(&heapBuf); err != nil || heapBuf.Len() != 0 {
		t.Fatalf("WriteHeapProfile in release = (len=%d, err=%v), want (0, nil)", heapBuf.Len(), err)
	}
	if b, err := gamedebug.ProfileHeap(); err != nil || len(b) != 0 {
		t.Fatalf("ProfileHeap in release = (len=%d, err=%v), want (0, nil)", len(b), err)
	}
	if sum, err := gamedebug.Summarize([]byte("ignored"), 10); err != nil || sum.Total != 0 || len(sum.Entries) != 0 {
		t.Fatalf("Summarize in release = (%+v, %v), want zero", sum, err)
	}
}

func TestReleaseBuildLinksNoOverlayCode(t *testing.T) {
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" || runtime.GOOS == "android" || runtime.GOOS == "ios" {
		t.Skip("symbol inspection requires a native desktop executable")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	out, err := exec.Command("go", "tool", "nm", exe).CombinedOutput()
	if err != nil {
		t.Skipf("go tool nm unavailable: %v", err)
	}
	syms := string(out)
	for _, forbidden := range []string{
		"game/pkg/tooling/gamedebug.(*Overlay).aiInspectorView",
		"game/pkg/tooling/gamedebug.buildAITreeView",
		"game/pkg/tooling/gamedebug.buildAIMachineView",
		"game/pkg/tooling/gamedebug.resolveSteeringColors",
		"game/pkg/tooling/gamedebug.overlayPanelStyle",
		"game/pkg/tooling/gamedebug.(*Overlay).sceneInspectorView",
		"game/pkg/tooling/gamedebug.(*Overlay).gameplayDebuggerView",
		"game/pkg/tooling/gamedebug.(*threeFingerTapDetector).handle",
		"game/pkg/tooling/gamedebug.drawVLogShape",
		"game/pkg/tooling/gamedebug.decodeStrictLine",
		"game/pkg/tooling/gamedebug.(*VLog).addEntry",
		"game/pkg/tooling/gamedebug.(*Overlay).snapshotCategories",
		"game/pkg/tooling/gamedebug.summarizePprof",
		"github.com/google/pprof/profile.ParseData",
	} {
		if strings.Contains(syms, forbidden) {
			t.Fatalf("release binary linked debug overlay symbol %q", forbidden)
		}
	}
}

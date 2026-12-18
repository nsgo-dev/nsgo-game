package editor_test

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestEditorProfilerScreenshots mounts the real NSGo Game Editor on macOS with fixture
// performance telemetry mirroring docs/design/editor/PlayMode.dc.html and captures
// screenshots of the Play-mode frame time strip and the full Profiler panel.
func TestEditorProfilerScreenshots(t *testing.T) {
	ed, err := editor.NewDemo()
	if err != nil {
		t.Fatalf("NewDemo: %v", err)
	}
	ed.ProfilerPollInterval = time.Hour
	t.Cleanup(func() { _ = ed.Close() })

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

	var (
		entitiesAlive = 48.0
		enemiesAlive  = 12.0
		particlesCnt  = 110.0
		physBodies    = 36.0
		netBytesOut   = 2400.0
	)
	overlay.Monitors().Add("entities/alive", "count", func() float64 { return entitiesAlive })
	overlay.Monitors().Add("particles/active", "count", func() float64 { return particlesCnt })
	overlay.Monitors().Add("physics/bodies", "count", func() float64 { return physBodies })
	overlay.Monitors().Add("net/bytes_out", "bytes/s", func() float64 { return netBytesOut })
	overlay.Monitors().Add("game/enemies_alive", "count", func() float64 { return enemiesAlive })

	var latestGPUPasses []mcp.PerfPassTime
	var latestGPUMs float64

	bridge := mcp.New(mcp.Config{
		Overlay:    overlay,
		ProfileDir: t.TempDir(),
		RenderStatsFunc: func() mcp.PerfRender3DStats {
			return mcp.PerfRender3DStats{
				TotalDrawCalls: 22,
				Triangles:      64_000,
				GPUMs:          latestGPUMs,
				Passes:         latestGPUPasses,
			}
		},
		GPUTimingSupported: func() bool { return true },
	})
	ed.ConnectProfiler(editor.NewBridgeProfilerClient(bridge))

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

			entitiesAlive = math.Round(42 + float64(i)*0.35 + 4*math.Sin(float64(i)*0.18))
			enemiesAlive = math.Round(10 + float64(i)*0.18 + 3*math.Cos(float64(i)*0.22))
			particlesCnt = math.Round(80 + 45*math.Abs(math.Sin(float64(i)*0.12)) + rnd()*14)
			physBodies = math.Round(32 + float64(i)*0.2)
			netBytesOut = math.Round(1800 + 900*math.Sin(float64(i)*0.15) + float64(i)*12)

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
			shadowMs := 2.4 + 0.4*math.Sin(float64(i)*0.15)
			skyMs := 0.5 + 0.1*math.Cos(float64(i)*0.2)
			opaqueMs := 4.8 + 0.9*math.Sin(float64(i)*0.3+0.5)
			transpMs := 1.3 + 0.3*math.Abs(math.Sin(float64(i)*0.25))
			postMs := 2.2 + 0.4*math.Cos(float64(i)*0.18)
			if i == 72 {
				opaqueMs = 9.4
				postMs = 4.2
			}
			gpuTotalMs := shadowMs + skyMs + opaqueMs + transpMs + postMs
			latestGPUMs = gpuTotalMs
			latestGPUPasses = []mcp.PerfPassTime{
				{Label: "shadows", DurationMs: shadowMs, Frame: uint64(i + 1)},
				{Label: "sky", DurationMs: skyMs, Frame: uint64(i + 1)},
				{Label: "opaque", DurationMs: opaqueMs, Frame: uint64(i + 1)},
				{Label: "transparent", DurationMs: transpMs, Frame: uint64(i + 1)},
				{Label: "post.bloom", DurationMs: postMs, Frame: uint64(i + 1)},
			}
			overlay.NoteFrameGPU(time.Duration(math.Round(gpuTotalMs * float64(time.Millisecond))))
			overlay.RecordFrame(total, upd, drw)
		}
		if err := ed.PollProfiler(context.Background()); err != nil {
			t.Fatalf("PollProfiler: %v", err)
		}
	}

	recordBatch(0, 75)
	recordBatch(75, 150)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))
	app.Settle()

	if !app.Exists("id:profiler-strip-spike") {
		t.Fatal("expected spike callout visible in profiler strip")
	}
	app.Screenshot("profiler/strip")

	app.Press("id:profiler-strip-open")
	app.Settle()
	if !app.Exists("id:profiler-panel") {
		t.Fatal("expected full profiler panel open after pressing Profiler button")
	}
	app.Screenshot("profiler/panel")

	app.Press("id:profiler-tab-gpu")
	app.Settle()
	if !app.Exists("id:profiler-gpu-passes-panel") {
		t.Fatal("expected GPU passes panel visible after pressing GPU tab")
	}
	app.Screenshot("profiler/gpu")

	app.Press("id:profiler-tab-monitors")
	app.Settle()
	if !app.Exists("id:profiler-monitors-panel") {
		t.Fatal("expected monitors panel visible after pressing Monitors tab")
	}
	app.Screenshot("profiler/monitors")

	if gamedebug.Enabled() {
		app.Press("id:profiler-heap-snapshot")
		app.Settle()
		if !app.Exists("id:profiler-profiles-panel") {
			t.Fatal("expected profiles panel visible after pressing Heap snapshot")
		}
		app.Screenshot("profiler/profiles")
	}
}

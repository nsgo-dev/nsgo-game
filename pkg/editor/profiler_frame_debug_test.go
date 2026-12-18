package editor_test

import (
	"bytes"
	"context"
	"image/png"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func new3DFrameDebugEditor(t *testing.T) *editor.Editor {
	t.Helper()
	// Populate a small 3D scene with directional shadows, opaque boxes/sphere, and a translucent glass object.
	doc := &sceneformat.SceneDoc{
		Version:         sceneformat.CurrentVersion,
		Name:            "frame_debug_scene",
		VirtualWidth:    640,
		VirtualHeight:   360,
		BackgroundColor: "#141824",
		Layers: []sceneformat.LayerDoc{{
			Name:  "world",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				{
					ID:    "sun",
					Name:  "Sun",
					Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Color: "#FFF4DC", Intensity: sceneformat.Float32(2.8), Shadows: true},
					RotX:  -45,
					RotY:  30,
				},
				{
					ID:     "floor",
					Name:   "Stone Floor",
					Mesh:   sceneformat.MeshBox,
					ScaleX: sceneformat.Float32(6),
					ScaleY: sceneformat.Float32(0.2),
					ScaleZ: sceneformat.Float32(6),
					Y:      -0.1,
				},
				{
					ID:   "crate",
					Name: "Hero Crate",
					Mesh: sceneformat.MeshBox,
					X:    -1.0,
					Y:    0.5,
				},
				{
					ID:   "orb",
					Name: "Teal Orb",
					Mesh: sceneformat.MeshSphere,
					X:    1.1,
					Y:    0.55,
				},
				{
					ID:    "glass_shield",
					Name:  "Glass Shield",
					Mesh:  sceneformat.MeshCapsule,
					X:     0.1,
					Y:     0.6,
					PosZ:  1.1,
					Alpha: sceneformat.Float32(0.45),
				},
			},
		}},
	}
	ed, err := editor.New(doc, nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	ed.SetLanguage("en")
	ed.ProfilerPollInterval = time.Hour
	t.Cleanup(func() { _ = ed.Close() })
	ed.ViewMode = editor.ViewMode3D
	ed.Camera3D = editor.OrbitCamera3D{
		Target:   [3]float32{0, 0.4, 0},
		Distance: 5.5,
		Yaw:      0.55,
		Pitch:    0.42,
		FOV:      45,
		Near:     0.1,
		Far:      100,
	}
	return ed
}

func TestEditorProfilerFrameDebugCaptureAndScrub(t *testing.T) {
	ed := new3DFrameDebugEditor(t)
	ed.SetProfilerOpen(true)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))
	app.Settle()

	// Switch to Frame Debug tab.
	if !app.Exists("id:profiler-tab-frame-debug") {
		t.Fatal("expected profiler-tab-frame-debug tab button")
	}
	app.Press("id:profiler-tab-frame-debug")
	app.Settle()

	if !app.Exists("id:profiler-frame-debug-panel") {
		t.Fatal("expected profiler-frame-debug-panel after pressing Frame Debug tab")
	}
	if !app.Exists("id:profiler-frame-empty") {
		t.Fatal("expected empty state before capturing a frame")
	}

	// Capture a real 3D frame from the open 3D scene!
	app.Press("id:profiler-frame-capture")
	app.Settle()

	snap := ed.ProfilerSnapshot()
	if snap.FrameCapture == nil {
		t.Fatal("expected FrameCapture populated after pressing Capture Frame")
	}
	fc := snap.FrameCapture
	if fc.TotalPasses < 2 {
		t.Fatalf("TotalPasses = %d, want >= 2 (shadows/opaque/transparent)", fc.TotalPasses)
	}
	if fc.TotalDraws < 4 || fc.ExecutedDraws != fc.TotalDraws {
		t.Fatalf("TotalDraws/ExecutedDraws = %d/%d, want >= 4 and equal", fc.TotalDraws, fc.ExecutedDraws)
	}
	if len(fc.Resources) == 0 {
		t.Fatal("expected non-empty GPU resources list in FrameCapture")
	}
	texSum, bufSum := render3d.ResourceTotalsFromList(fc.Resources)
	if texSum != fc.TextureBytes || bufSum != fc.BufferBytes {
		t.Fatalf("resource totals tex:%d buf:%d != capture totals tex:%d buf:%d", texSum, bufSum, fc.TextureBytes, fc.BufferBytes)
	}

	// Verify target thumbnail PNG is valid on the selected pass.
	if len(fc.Passes[snap.FrameSelectedPass].Target.PNG) == 0 {
		t.Fatal("expected target PNG on selected pass")
	}
	if _, err := png.Decode(bytes.NewReader(fc.Passes[snap.FrameSelectedPass].Target.PNG)); err != nil {
		t.Fatalf("selected pass PNG decode: %v", err)
	}

	if !app.Exists("id:profiler-frame-pass-0") {
		t.Fatal("expected pass 0 row in tree")
	}
	if !app.Exists("id:profiler-frame-draw-1") {
		t.Fatal("expected draw 1 row in tree")
	}
	if !app.Exists("id:profiler-frame-target-image") {
		t.Fatal("expected pass target preview image")
	}
	if !app.Exists("id:profiler-frame-resource-0") {
		t.Fatal("expected GPU resource row 0")
	}

	// Click draw 2 to scrub "draw up to here".
	app.Press("id:profiler-frame-draw-2")
	app.Settle()

	scrubSnap := ed.ProfilerSnapshot()
	if scrubSnap.FrameMaxDraws != 2 || scrubSnap.FrameSelectedDraw != 2 {
		t.Fatalf("scrub state = max:%d sel:%d, want 2/2", scrubSnap.FrameMaxDraws, scrubSnap.FrameSelectedDraw)
	}
	if scrubSnap.FrameCapture.ExecutedDraws != 2 {
		t.Fatalf("scrubbed ExecutedDraws = %d, want 2", scrubSnap.FrameCapture.ExecutedDraws)
	}

	// Step forward one draw via scrubber Next button.
	app.Press("id:profiler-frame-scrub-next")
	app.Settle()
	if got := ed.ProfilerSnapshot().FrameMaxDraws; got != 3 {
		t.Fatalf("after scrub-next FrameMaxDraws = %d, want 3", got)
	}

	// Reset to full frame via All button.
	app.Press("id:profiler-frame-scrub-full")
	app.Settle()
	fullSnap := ed.ProfilerSnapshot()
	if fullSnap.FrameMaxDraws != 0 || fullSnap.FrameCapture.ExecutedDraws != fullSnap.FrameCapture.TotalDraws {
		t.Fatalf("after scrub-full max=%d exec=%d/%d", fullSnap.FrameMaxDraws, fullSnap.FrameCapture.ExecutedDraws, fullSnap.FrameCapture.TotalDraws)
	}
}

func TestEditorProfilerFrameDebugScreenshots(t *testing.T) {
	ed := new3DFrameDebugEditor(t)

	// Attach fixture telemetry so the Profiler panel looks realistic alongside Frame Debug.
	prof := gamedebug.NewProfiler(60)
	overlay := gamedebug.New(gamedebug.Options{Profiler: prof})
	bridge := mcp.New(mcp.Config{
		Overlay: overlay,
		RenderStatsFunc: func() mcp.PerfRender3DStats {
			return mcp.PerfRender3DStats{
				TotalDrawCalls: 8,
				Triangles:      3840,
				GPUMs:          6.4,
				Passes: []mcp.PerfPassTime{
					{Label: "shadows.directional", DurationMs: 1.8, Frame: 1},
					{Label: "opaque", DurationMs: 3.5, Frame: 1},
					{Label: "transparent", DurationMs: 1.1, Frame: 1},
				},
			}
		},
		GPUTimingSupported: func() bool { return true },
	})
	ed.ConnectProfiler(editor.NewBridgeProfilerClient(bridge))
	for range 12 {
		overlay.NoteFrameGPU(6400 * time.Microsecond)
		overlay.RecordFrame(8200*time.Microsecond, 3100*time.Microsecond, 4200*time.Microsecond)
	}
	if err := ed.PollProfiler(context.Background()); err != nil {
		t.Fatalf("PollProfiler: %v", err)
	}
	ed.SetProfilerOpen(true)
	ed.SetProfilerMetric(editor.ProfilerMetricGPU)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))
	app.Settle()

	// Before screenshot: Profiler GPU tab (aggregate per-pass timings only, no pass/draw tree or GPU resource breakdown).
	app.Screenshot("frame-debugger/before")

	// Switch to Frame Debug tab, capture the 3D scene, and scrub to draw 5 so both executed and skipped draws, target preview, and GPU resource list are visible.
	app.Press("id:profiler-tab-frame-debug")
	app.Settle()
	app.Press("id:profiler-frame-capture")
	app.Settle()
	snap := ed.ProfilerSnapshot()
	if snap.FrameCapture != nil && snap.FrameCapture.TotalDraws >= 4 {
		ed.SelectProfilerFrameDraw(snap.FrameCapture.TotalDraws - 1)
		app.Settle()
	}

	// After screenshot: Frame Debug tab with pass & draw tree, selected pass target preview, draw-up-to-here scrubber, draw state bar, and GPU resources sorted by size.
	app.Screenshot("frame-debugger/after")
}

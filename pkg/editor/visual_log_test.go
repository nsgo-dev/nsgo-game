package editor_test

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	gamemcp "github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func setupVisualLogFixture(t *testing.T) (*editor.Editor, string) {
	t.Helper()
	dir := t.TempDir()
	sceneDir := filepath.Join(dir, "scenes")
	if err := os.MkdirAll(sceneDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte(`version: 1
name: dungeon-run
id: dev.example.dungeonrun
appVersion: 1.0.0
window:
  width: 640
  height: 360
autoload:
  mainScene: level_01
  scenes:
    - name: level_01
      path: scenes/level_01.scene.yaml
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nsgo.yaml"), []byte("name: dungeon-run\nid: dev.example.dungeonrun\nversion: 1.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sceneDir, "level_01.scene.yaml"), []byte(macosPlayModeScene), 0o644); err != nil {
		t.Fatal(err)
	}

	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProjectFile("scenes/level_01.scene.yaml"); err != nil {
		t.Fatal(err)
	}
	ed.PlayRate = 60
	ed.SetAppearance(editor.AppearanceDark)
	_ = ed.SetLanguage(editor.LanguageEnglish)
	return ed, dir
}

func populateSampleVisualLog(vlog *gamedebug.VLog) {
	// Step 12: guard patrols with a path, sight circle, and patrol label.
	vlog.Logf(12, "slime_01", "ai", gamedebug.VLogInfo, "patrol waypoint %d", 1)
	vlog.Logf(12, "knight", "stats", gamedebug.VLogInfo, "hp=100 stamina=80")
	vlog.Path(12, "slime_01", [][3]float32{{120, 260, 0}, {240, 250, 0}, {340, 280, 0}})
	vlog.Circle(12, "slime_01", [3]float32{340, 280, 0}, 48)
	vlog.Text(12, "slime_01", [3]float32{300, 224, 0}, "patrol")

	// Step 13: intermediate step for prev/next scrubbing.
	vlog.Logf(13, "slime_01", "perception", gamedebug.VLogWarn, "spotted knight at (100,222)")
	vlog.Line(13, "slime_01", [3]float32{340, 280, 0}, [3]float32{100, 222, 0})

	// Step 14: guard attempts chase, hits plank edge and logs error + hazard box + arrow + text.
	vlog.Logf(14, "slime_01", "nav", gamedebug.VLogError, "path blocked at plank edge")
	vlog.Arrow(14, "slime_01", [3]float32{340, 280, 0}, [3]float32{240, 256, 0})
	vlog.Box(14, "slime_01", [3]float32{220, 236, 0}, [3]float32{276, 276, 0})
	vlog.Text(14, "slime_01", [3]float32{210, 222, 0}, "blocked")
}

func TestRollingReplaySavesCompanionVisualLogFile(t *testing.T) {
	ed, dir := setupVisualLogFixture(t)
	var mark editor.PlayMark
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(800, 600))
	app.Post(func() {
		if err := ed.Play(); err != nil {
			t.Errorf("Play: %v", err)
			return
		}
		ed.SetPlayPaused(true)
		ed.StepPlay(15)
		populateSampleVisualLog(ed.PlayVLog())
		var err error
		mark, err = ed.AddPlayMark()
		if err != nil {
			t.Errorf("AddPlayMark: %v", err)
		}
	})
	app.Settle()
	if t.Failed() {
		return
	}
	wantVLogRel := editor.ReplayVLogPath(mark.ReplayPath)
	if mark.VLogPath != wantVLogRel {
		t.Fatalf("mark.VLogPath = %q, want %q", mark.VLogPath, wantVLogRel)
	}
	vlogAbs := filepath.Join(dir, filepath.FromSlash(mark.VLogPath))
	if _, err := os.Stat(vlogAbs); err != nil {
		t.Fatalf("companion visual log file missing at %s: %v", vlogAbs, err)
	}

	// Reload into a fresh editor instance via LoadVisualLogFile.
	ed2, _ := setupVisualLogFixture(t)
	if err := ed2.LoadVisualLogFile(vlogAbs); err != nil {
		t.Fatalf("LoadVisualLogFile: %v", err)
	}
	minStep, maxStep, ok := ed2.VisualLogStepRange()
	if !ok || minStep != 12 || maxStep != 14 {
		t.Fatalf("StepRange = (%d, %d, %v), want (12, 14, true)", minStep, maxStep, ok)
	}
	entries, shapes := ed2.VisualLogQuery("slime_01", "", "nav", gamedebug.VLogError, 14, 14)
	if len(entries) != 1 || !strings.Contains(entries[0].Message, "blocked") {
		t.Fatalf("loaded entries = %+v", entries)
	}
	if len(shapes) != 3 {
		t.Fatalf("loaded shapes at step 14 = %d, want 3", len(shapes))
	}
}

func TestVisualLogPanelFiltersAndTimelineScrubRedrawsShapes(t *testing.T) {
	ed, _ := setupVisualLogFixture(t)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 800))

	app.Post(func() {
		if err := ed.Play(); err != nil {
			t.Errorf("Play: %v", err)
		}
		ed.SetPlayPaused(true)
		ed.StepPlay(14)
		populateSampleVisualLog(ed.PlayVLog())
		ed.LoadVisualLog(ed.PlayVLog())
		ed.SetVisualLogOpen(true)
		ed.SetVisualLogStep(12)
	})
	app.Settle()

	if !app.Exists("id:visual-log-panel") {
		t.Fatal("expected docked visual-log-panel")
	}
	if !app.Exists("id:visual-log-entity-slime_01") || !app.Exists("id:visual-log-entity-knight") {
		t.Fatal("expected both slime_01 and knight in entity list")
	}

	// Verify step 12 shapes draw over the paused viewport.
	vpBefore := app.Find("id:editor-viewport")
	if vpBefore == nil {
		t.Fatal("missing editor-viewport")
	}
	if !hasDrawTextContaining(vpBefore.Drawing, "patrol") {
		t.Fatal("expected step 12 viewport drawing to include 'patrol' shape label")
	}
	if hasDrawTextContaining(vpBefore.Drawing, "blocked") {
		t.Fatal("step 12 viewport drawing should not include step 14 'blocked' label")
	}

	// Render viewport PNG for step 12 (before scrub).
	var dBefore core.Drawing
	ed.DrawViewport(&dBefore, core.Size{Width: 640, Height: 360})
	renderedBefore, err := gamemcp.RenderPNG(&dBefore, 640, 360, ed.Palette(nil).Viewport)
	if err != nil {
		t.Fatalf("RenderPNG before: %v", err)
	}
	pngBefore := renderedBefore.PNG
	app.Screenshot("visual-log/before")

	// Filter entity search to "slime" and confirm knight is filtered out.
	app.Post(func() {
		ed.SetVisualLogSearch("slime")
	})
	app.Settle()
	if app.Exists("id:visual-log-entity-knight") {
		t.Fatal("entity search 'slime' should hide knight")
	}
	if !app.Exists("id:visual-log-entity-slime_01") {
		t.Fatal("entity search 'slime' should keep slime_01")
	}

	// Scrub forward via the panel's Next Step button twice (12 -> 13 -> 14).
	app.Press("id:visual-log-step-next")
	if ed.VisualLogStep() != 13 {
		t.Fatalf("step after first next press = %d, want 13", ed.VisualLogStep())
	}
	app.Press("id:visual-log-step-next")
	if ed.VisualLogStep() != 14 {
		t.Fatalf("step after second next press = %d, want 14", ed.VisualLogStep())
	}
	app.Settle()

	// Verify step 14 shapes replaced step 12 shapes on the paused viewport.
	vpAfter := app.Find("id:editor-viewport")
	if !hasDrawTextContaining(vpAfter.Drawing, "blocked") {
		t.Fatal("expected step 14 viewport drawing to include 'blocked' shape label")
	}
	if hasDrawTextContaining(vpAfter.Drawing, "patrol") {
		t.Fatal("step 14 viewport drawing should no longer include step 12 'patrol' label")
	}

	// Render viewport PNG for step 14 (after scrub) and prove pixels changed.
	var dAfter core.Drawing
	ed.DrawViewport(&dAfter, core.Size{Width: 640, Height: 360})
	renderedAfter, err := gamemcp.RenderPNG(&dAfter, 640, 360, ed.Palette(nil).Viewport)
	if err != nil {
		t.Fatalf("RenderPNG after: %v", err)
	}
	pngAfter := renderedAfter.PNG
	if bytes.Equal(pngBefore, pngAfter) {
		t.Fatal("viewport PNG before and after scrubbing timeline are identical")
	}
	app.Screenshot("visual-log/after")

	// Category & level filters work on step 14 entries.
	app.Press("id:visual-log-level-error")
	if ed.VisualLogLevel() != gamedebug.VLogError {
		t.Fatalf("VisualLogLevel = %q, want error", ed.VisualLogLevel())
	}
	if got := ed.VisualLogVisibleEntries(); len(got) != 1 || got[0].Category != "nav" {
		t.Fatalf("filtered error entries at step 14 = %+v", got)
	}

	// Optional screenshot regeneration into docs/screenshots/visual-log/{before,after}.png.
	if os.Getenv("UPDATE_VISUAL_LOG_SCREENSHOTS") == "1" {
		outDir := filepath.Join("..", "..", "docs", "screenshots", "visual-log")
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(outDir, "before.png"), pngBefore, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(outDir, "after.png"), pngAfter, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func hasDrawTextContaining(d *core.Drawing, substr string) bool {
	for _, op := range d.Ops {
		if op.Kind == core.DrawFillText && strings.Contains(d.OpText(&op), substr) {
			return true
		}
	}
	return false
}

func TestVisualLogEdgeCasesEmptyOOBNaNAndRoundTrip(t *testing.T) {
	ed, dir := setupVisualLogFixture(t)

	// Empty log scrubbing must stay at step 0 and inactive.
	ed.SetVisualLogStep(99)
	ed.StepVisualLog(5)
	ed.StepVisualLog(-5)
	if ed.VisualLogStep() != 0 || ed.VisualLogScrubActive() {
		t.Fatalf("empty log scrub = (step=%d, active=%v), want (0, false)", ed.VisualLogStep(), ed.VisualLogScrubActive())
	}

	// Entries carrying both Message and Fields + non-info Level must round-trip faithfully.
	entries := []gamedebug.VLogEntry{
		{
			Step:     10,
			Entity:   "guard",
			Category: "ai",
			Level:    gamedebug.VLogWarn,
			Message:  "low stamina",
			Fields:   []gamedebug.Field{{Name: "stamina", Value: "5"}},
		},
	}
	shapes := []gamedebug.VLogShape{
		{Step: 10, Entity: "guard", Kind: gamedebug.VLogShapeCircle, Points: [][3]float32{{10, 20, 0}}, Radius: 15},
		{Step: 10, Entity: "guard", Kind: gamedebug.VLogShapeCircle, Points: [][3]float32{{float32(math.NaN()), 0, 0}}, Radius: 15},
	}
	ed.LoadVisualLogData(entries, shapes)
	ed.SetVisualLogOpen(true)

	// OOB scrub and extreme delta must clamp cleanly without overflow/underflow.
	ed.SetVisualLogStep(999)
	if ed.VisualLogStep() != 10 {
		t.Fatalf("clamped OOB step = %d, want 10", ed.VisualLogStep())
	}
	ed.StepVisualLog(math.MinInt64)
	if ed.VisualLogStep() != 10 {
		t.Fatalf("clamped MinInt64 step = %d, want 10", ed.VisualLogStep())
	}
	ed.StepVisualLog(math.MaxInt64)
	if ed.VisualLogStep() != 10 {
		t.Fatalf("clamped MaxInt64 step = %d, want 10", ed.VisualLogStep())
	}

	// Viewport draw with a NaN shape must not emit NaN ops.
	var d core.Drawing
	ed.DrawViewport(&d, core.Size{Width: 640, Height: 360})
	for _, op := range d.Ops {
		if math.IsNaN(float64(op.X)) || math.IsNaN(float64(op.Y)) || math.IsNaN(float64(op.W)) || math.IsNaN(float64(op.H)) {
			t.Fatalf("DrawViewport emitted NaN draw op: %+v", op)
		}
	}

	// SaveVisualLogFile -> LoadVisualLogFile round-trip preserves level, message, and fields.
	outPath := filepath.Join(dir, "replays", "roundtrip.vlog.jsonl")
	if err := ed.SaveVisualLogFile(outPath); err != nil {
		t.Fatalf("SaveVisualLogFile: %v", err)
	}
	if err := ed.SaveVisualLogFile("   "); err == nil {
		t.Fatal("SaveVisualLogFile with blank path succeeded, want error")
	}

	ed2, _ := setupVisualLogFixture(t)
	if err := ed2.LoadVisualLogFile(outPath); err != nil {
		t.Fatalf("LoadVisualLogFile: %v", err)
	}
	gotE, gotS := ed2.VisualLogQuery("guard", "", "ai", gamedebug.VLogWarn, 10, 10)
	if len(gotE) != 1 || gotE[0].Message != "low stamina" || len(gotE[0].Fields) != 1 || gotE[0].Fields[0].Value != "5" {
		t.Fatalf("round-tripped entries = %+v, want 1 warn entry with message + fields", gotE)
	}
	if len(gotS) != 1 {
		t.Fatalf("round-tripped finite shapes = %d, want 1", len(gotS))
	}
}

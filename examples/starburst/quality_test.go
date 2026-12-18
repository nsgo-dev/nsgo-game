package main

import (
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/quality"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// lowEndAndroid is a budget Android phone as NSGo reports it.
var lowEndAndroid = core.Environment{
	OS:          core.OSAndroid,
	Idiom:       core.IdiomPhone,
	DeviceModel: "Samsung SM-A045F",
	OSVersion:   core.OSVersion{Major: 33},
}

func startStarburst(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *GameController) {
	t.Helper()
	var gc *GameController
	opts = append([]nsgotest.Option{nsgotest.Size(960, 540)}, opts...)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var node core.Node
		gc, node = NewGameView(cx, 4242)
		return node
	}, opts...)
	return app, gc
}

func TestLowEndAndroidStartsOnTheLowPreset(t *testing.T) {
	app, gc := startStarburst(t, nsgotest.Environment(lowEndAndroid))
	low := quality.DefaultPreset(quality.Low)
	if gc.Quality.Level() != quality.Low || !gc.Quality.Auto() || gc.Arena.Quality != low {
		t.Fatalf("started at %v (auto %v) with preset %+v, want low", gc.Quality.Level(), gc.Quality.Auto(), gc.Arena.Quality)
	}
	if got := app.Find("arena-canvas").ResolutionScale; got != 0.5 {
		t.Fatalf("canvas resolution scale = %v, want 0.5", got)
	}
	if gc.Arena.explosions.MaxParticles != 128 || gc.Arena.sparks.MaxParticles != 64 || gc.Arena.thruster.MaxParticles != 40 {
		t.Fatalf("particle budgets %d/%d/%d, want 128/64/40", gc.Arena.explosions.MaxParticles, gc.Arena.sparks.MaxParticles, gc.Arena.thruster.MaxParticles)
	}
	if got := qualityButton(t, app); got != "AUTO: LOW" {
		t.Fatalf("quality button = %q, want AUTO: LOW", got)
	}
	// Two seconds at the target frame rate, as a low-end phone that holds 30 fps runs, keep the low preset.
	for range 60 {
		gc.Quality.Observe(time.Second / 30)
	}
	if gc.Quality.Level() != quality.Low {
		t.Fatalf("30 fps moved the level to %v", gc.Quality.Level())
	}
}

func TestRecentIPhoneStartsHighAndSlowFramesStepItDown(t *testing.T) {
	app, gc := startStarburst(t, nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, DeviceModel: "iPhone15,2"}))
	if gc.Quality.Level() != quality.High || gc.Arena.Quality != quality.DefaultPreset(quality.High) {
		t.Fatalf("an iPhone 14 Pro started at %v", gc.Quality.Level())
	}
	slowWindow := func() {
		app.Post(func() {
			for range 30 + 90 {
				gc.Quality.Observe(time.Second / 20)
			}
		})
		app.Settle()
	}
	slowWindow()
	if gc.Quality.Level() != quality.High || gc.Arena.Quality != quality.DefaultPreset(quality.High) {
		t.Fatalf("first slow window changed the preset: level %v, arena preset %+v", gc.Quality.Level(), gc.Arena.Quality)
	}
	if got := app.Find("arena-canvas").ResolutionScale; got != 0.85 {
		t.Fatalf("canvas resolution scale = %v, want 0.85", got)
	}
	slowWindow()
	if gc.Quality.Level() != quality.Medium || gc.Arena.Quality != quality.DefaultPreset(quality.Medium) {
		t.Fatalf("after slow frames: level %v, arena preset %+v", gc.Quality.Level(), gc.Arena.Quality)
	}
	if got := app.Find("arena-canvas").ResolutionScale; got != 0.75 {
		t.Fatalf("canvas resolution scale = %v, want 0.75", got)
	}
}

func TestLowCanvasResolutionScreenshots(t *testing.T) {
	if nsgotest.Target() != "web" {
		t.Skip("captures the browser canvas at phone size")
	}
	var gc *GameController
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var node core.Node
		gc, node = NewGameView(cx, 4242)
		return node
	}, nsgotest.Size(640, 360))
	app.Post(func() {
		if err := gc.Quality.SetSetting("low"); err != nil {
			t.Fatal(err)
		}
		gc.Loop.SetPaused(true)
		gc.canvasScale.Set(1)
		gc.syncUI()
	})
	app.Screenshot("quality-low-full-resolution")
	app.Post(func() { gc.canvasScale.Set(gc.Quality.CanvasScale()) })
	app.Settle()
	if got := app.Find("arena-canvas").ResolutionScale; got != 0.5 {
		t.Fatalf("canvas resolution scale = %v, want 0.5", got)
	}
	app.Screenshot("quality-low-half-resolution")
}

// TestLowCanvasResolutionGolden renders Starburst's arena canvas on a phone-sized
// Low-preset window at its active 0.5 resolution scale (320×180 backing pixels)
// and compares the result against testdata/golden/low_half_scale.png.
func TestLowCanvasResolutionGolden(t *testing.T) {
	var gc *GameController
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var node core.Node
		gc, node = NewGameView(cx, 4242)
		return node
	}, nsgotest.Size(640, 360), nsgotest.Environment(lowEndAndroid))
	app.Post(func() {
		gc.Loop.SetPaused(true)
		for range 30 {
			gc.Arena.Step(FixedDT)
		}
		gc.frameSig.Set(gc.frameSig.GetUntracked() + 1)
		gc.syncUI()
	})
	app.Settle()

	canvas := app.Find("arena-canvas")
	if canvas.ResolutionScale != 0.5 {
		t.Fatalf("canvas resolution scale = %v, want 0.5", canvas.ResolutionScale)
	}
	w := int(math.Round(float64(canvas.Frame.Size.Width) * float64(canvas.ResolutionScale)))
	h := int(math.Round(float64(canvas.Frame.Size.Height) * float64(canvas.ResolutionScale)))
	if w != 320 || h != 180 {
		t.Fatalf("scaled backing size = %dx%d, want 320x180", w, h)
	}
	scaled := *canvas.Drawing
	ops := make([]core.DrawOp, 0, len(canvas.Drawing.Ops)+1)
	ops = append(ops, core.DrawOp{Kind: core.DrawScale, X: canvas.ResolutionScale, Y: canvas.ResolutionScale})
	ops = append(ops, canvas.Drawing.Ops...)
	scaled.Ops = ops

	img := gametest.RenderOps(w, h, &scaled, gametest.RenderOptions{
		Background: color.RGBA{R: 0x04, G: 0x07, B: 0x0E, A: 0xFF},
	})
	goldenPath := gametest.GoldenPath("", "low_half_scale")
	diff, mismatched, err := gametest.CompareGolden(img, goldenPath, gametest.ShouldUpdateGolden())
	if err != nil {
		t.Fatal(err)
	}
	if limit := w * h / 1000; mismatched > limit {
		dir := t.TempDir()
		_ = gametest.WritePNG(dir+"/low_half_scale.got.png", img)
		_ = gametest.WritePNG(dir+"/low_half_scale.diff.png", diff)
		t.Fatalf("0.5-scale canvas differs from %s in %d pixels, more than %d (got and diff in %s); rerun with UPDATE_GOLDEN=1 if the change is intended", goldenPath, mismatched, limit, dir)
	}
}

func TestLoopFrameTimesReachTheSelector(t *testing.T) {
	app, gc := startStarburst(t, nsgotest.Environment(lowEndAndroid))
	// nsgotest runs 60 frames a second, well inside the 30 fps target, so auto steps the phone up once it has watched long enough.
	app.Advance(2 * time.Second)
	if gc.Quality.Level() != quality.Low {
		t.Fatalf("stepped up to %v within 2 s", gc.Quality.Level())
	}
	app.Advance(6 * time.Second)
	if gc.Quality.Level() != quality.Medium || gc.Arena.Quality != quality.DefaultPreset(quality.Medium) {
		t.Fatalf("after 8 s of 60 fps: level %v, preset %+v, want medium", gc.Quality.Level(), gc.Arena.Quality)
	}
	if got := qualityButton(t, app); got != "AUTO: MEDIUM" {
		t.Fatalf("quality button = %q, want AUTO: MEDIUM", got)
	}
}

func TestQualityButtonCyclesAndStoresTheSetting(t *testing.T) {
	var gc *GameController
	var store *save.DefaultSettingsStore
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		store = save.NewStorageSettingsStore(cx.Storage(), "starburst")
		var node core.Node
		gc, node = NewGameView(cx, 4242)
		return node
	}, nsgotest.Size(960, 540), nsgotest.Environment(lowEndAndroid))

	for _, want := range []struct{ setting, label string }{
		{"low", "LOW"}, {"medium", "MEDIUM"}, {"high", "HIGH"}, {"auto", "AUTO: LOW"}, {"low", "LOW"},
	} {
		app.Press("btn-quality")
		app.Settle()
		if got := qualityButton(t, app); got != want.label {
			t.Fatalf("button = %q, want %q", got, want.label)
		}
		stored, err := store.Load()
		if err != nil {
			t.Fatal(err)
		}
		if stored.Display.Quality != want.setting || gc.Quality.Setting() != want.setting {
			t.Fatalf("stored %q, selector %q, want %q", stored.Display.Quality, gc.Quality.Setting(), want.setting)
		}
	}
	app.Press("btn-quality")
	app.Settle()
	if gc.Quality.Level() != quality.Medium || gc.Arena.Quality != quality.DefaultPreset(quality.Medium) {
		t.Fatalf("medium setting: level %v, preset %+v", gc.Quality.Level(), gc.Arena.Quality)
	}
	// A fixed setting holds against slow frames.
	for range 1000 {
		gc.Quality.Observe(time.Second / 10)
	}
	if gc.Quality.Level() != quality.Medium {
		t.Fatalf("slow frames moved a fixed setting to %v", gc.Quality.Level())
	}
}

func TestStoredSettingOverridesTheDevice(t *testing.T) {
	var gc *GameController
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := save.DefaultSettings()
		s.Display.Quality = "high"
		if err := save.NewStorageSettingsStore(cx.Storage(), "starburst").Save(s); err != nil {
			t.Fatal(err)
		}
		var node core.Node
		gc, node = NewGameView(cx, 4242)
		return node
	}, nsgotest.Size(960, 540), nsgotest.Environment(lowEndAndroid))
	if gc.Quality.Level() != quality.High || gc.Quality.Auto() || gc.Arena.Quality != quality.DefaultPreset(quality.High) {
		t.Fatalf("stored high on a low-end phone: level %v, auto %v", gc.Quality.Level(), gc.Quality.Auto())
	}
}

// drawOps steps a stress-mode arena at preset p and returns the draw ops of its last frame and its live particles.
func drawOps(p quality.Preset) (ops, particles int) {
	a := NewArena(2026)
	a.ApplyQuality(p)
	a.SetStressMode(true)
	d := core.Drawing{}
	for range 120 {
		a.Step(FixedDT)
	}
	a.DrawWorld(&d)
	return len(d.Ops), a.ActiveParticles()
}

func TestLowPresetDrawsLess(t *testing.T) {
	highOps, highParticles := drawOps(quality.DefaultPreset(quality.High))
	lowOps, lowParticles := drawOps(quality.DefaultPreset(quality.Low))
	if lowOps >= highOps || lowParticles >= highParticles {
		t.Fatalf("low draws %d ops and %d particles, high %d and %d; want fewer at low", lowOps, lowParticles, highOps, highParticles)
	}
	if lowParticles > 128+64+40 {
		t.Fatalf("low runs %d particles, past its budgets", lowParticles)
	}
}

func BenchmarkArenaPresets(b *testing.B) {
	for _, level := range quality.Levels() {
		b.Run(level.String(), func(b *testing.B) {
			a := NewArena(2026)
			a.ApplyQuality(quality.DefaultPreset(level))
			a.SetStressMode(true)
			d := core.Drawing{Ops: make([]core.DrawOp, 0, 8192)}
			for range 20 {
				a.Step(FixedDT)
				d.Ops = d.Ops[:0]
				a.DrawWorld(&d)
			}
			b.ReportAllocs()
			for b.Loop() {
				a.Step(FixedDT)
				d.Ops = d.Ops[:0]
				a.DrawWorld(&d)
			}
			b.ReportMetric(float64(len(d.Ops)), "ops")
		})
	}
}

// qualityButton returns the quality button's label, the text of its one child.
func qualityButton(t *testing.T, app *nsgotest.App) string {
	t.Helper()
	btn := app.Find("btn-quality")
	if len(btn.Children) != 1 {
		t.Fatalf("quality button has %d children, want its label", len(btn.Children))
	}
	return btn.Children[0].Text
}

func TestPausedFramesDoNotStepQualityUp(t *testing.T) {
	app, gc := startStarburst(t, nsgotest.Environment(lowEndAndroid))
	gc.Arena.SetPaused(true)
	// Paused frames are cheap; counting them would climb a low-end phone to a level gameplay cannot hold.
	app.Advance(20 * time.Second)
	if gc.Quality.Level() != quality.Low {
		t.Fatalf("20 s on the pause screen moved the level to %v", gc.Quality.Level())
	}
	gc.Arena.SetPaused(false)
	app.Advance(8 * time.Second)
	if gc.Quality.Level() != quality.Medium {
		t.Fatalf("after 8 s of 60 fps play: level %v, want medium", gc.Quality.Level())
	}
}

func TestCycleQualityKeepsSettingsANewerBuildWrote(t *testing.T) {
	var gc *GameController
	var newer *save.DefaultSettingsStore
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		newer = save.NewStorageSettingsStore(cx.Storage(), "starburst", save.WithSettingsVersion(2))
		s := save.DefaultSettings()
		s.Display.Quality = "high"
		s.Locale = "fr"
		if err := newer.Save(s); err != nil {
			t.Fatal(err)
		}
		var node core.Node
		gc, node = NewGameView(cx, 4242)
		return node
	}, nsgotest.Size(960, 540), nsgotest.Environment(lowEndAndroid))

	if err := gc.CycleQuality(); err == nil {
		t.Fatal("CycleQuality saved over settings it could not read")
	}
	if gc.Quality.Setting() != "low" {
		t.Fatalf("the setting did not apply for this run: %q", gc.Quality.Setting())
	}
	app.Settle()
	stored, err := newer.Load()
	if err != nil {
		t.Fatal(err)
	}
	if stored.Display.Quality != "high" || stored.Locale != "fr" {
		t.Fatalf("newer settings were overwritten: quality %q, locale %q", stored.Display.Quality, stored.Locale)
	}
}

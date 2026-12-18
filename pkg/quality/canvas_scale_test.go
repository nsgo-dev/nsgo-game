package quality_test

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/quality"
	"github.com/nsgo-dev/nsgo/core"
)

func TestSelectorReducesCanvasScaleBeforeChangingPreset(t *testing.T) {
	cfg := quality.DefaultConfig()
	cfg.Presets.Medium.Sampling = "nearest"
	cfg.Devices = []quality.DeviceRule{{Model: "test", Level: quality.High}}
	cfg.Adapt = quality.Adapt{WindowFrames: 10, UpgradeWindows: 1, ResolutionSteps: &quality.ResolutionSteps{1, 0.9, 0.85, 0.7, 0.4}}
	sel, err := quality.NewSelector(cfg, quality.Device{Model: "test"})
	if err != nil {
		t.Fatal(err)
	}
	(*cfg.Adapt.ResolutionSteps)[1] = 0.99
	var levels []quality.Level
	var scales []float32
	var samplings []core.ImageSampling
	sel.OnChange = func(level quality.Level, _ quality.Preset) { levels = append(levels, level) }
	sel.OnCanvasChange = func(scale float32, sampling core.ImageSampling) {
		scales = append(scales, scale)
		samplings = append(samplings, sampling)
	}
	for i, want := range []float32{0.9, 0.85, 0.75, 0.7, 0.5, 0.4} {
		var changedLevel bool
		for range 40 {
			changedLevel = sel.Observe(time.Second/20) || changedLevel
		}
		if changedLevel != (i == 2 || i == 4) {
			t.Fatalf("Observe reported a level change = %v at scale %v", changedLevel, want)
		}
		if got := sel.CanvasScale(); got != want {
			t.Fatalf("CanvasScale = %v, want %v", got, want)
		}
	}
	if !slices.Equal(levels, []quality.Level{quality.Medium, quality.Low}) {
		t.Fatalf("level transitions = %v", levels)
	}
	if !slices.Equal(scales, []float32{0.9, 0.85, 0.75, 0.7, 0.5, 0.4}) {
		t.Fatalf("canvas notifications = %v", scales)
	}
	if !slices.Equal(samplings, []core.ImageSampling{core.ImageSamplingSmooth, core.ImageSamplingSmooth, core.ImageSamplingNearest, core.ImageSamplingNearest, core.ImageSamplingSmooth, core.ImageSamplingSmooth}) {
		t.Fatalf("sampling notifications = %v", samplings)
	}
	if got := sel.Preset().ResolutionScale; got != 0.5 {
		t.Fatalf("preset scale = %v, want original low scale", got)
	}

	if err := sel.SetSetting("low"); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		sel.Observe(time.Second / 20)
	}
	if got := sel.CanvasScale(); got != 0.5 {
		t.Fatalf("fixed Low canvas scale = %v, want 0.5", got)
	}
	if err := sel.SetSetting(quality.SettingAuto); err != nil {
		t.Fatal(err)
	}
	if got := sel.CanvasScale(); got != 1 {
		t.Fatalf("reset Auto canvas scale = %v, want 1", got)
	}
}

func TestCanvasConfigYAMLRoundTripsUnchanged(t *testing.T) {
	const doc = `version: 2
presets:
  low:
    resolution_scale: 0.5
    particle_scale: 0.25
    effects: false
    shadows: false
    sampling: nearest
  medium:
    resolution_scale: 0.75
    particle_scale: 0.6
    effects: true
    shadows: false
    sampling: smooth
  high:
    resolution_scale: 1
    particle_scale: 1
    effects: true
    shadows: true
adapt:
  target_fps: 30
  window_frames: 90
  upgrade_windows: 4
  resolution_steps:
    - 0.85
    - 0.65
`
	cfg, err := quality.ParseConfig([]byte(doc))
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	if cfg.Presets.Low.Sampling != "nearest" || cfg.Presets.Medium.Sampling != "smooth" || cfg.Presets.High.Sampling != "" {
		t.Fatalf("samplings = %q/%q/%q", cfg.Presets.Low.Sampling, cfg.Presets.Medium.Sampling, cfg.Presets.High.Sampling)
	}
	if cfg.Adapt.ResolutionSteps == nil || !slices.Equal(*cfg.Adapt.ResolutionSteps, quality.ResolutionSteps{0.85, 0.65}) {
		t.Fatalf("resolution_steps = %v, want [0.85 0.65]", cfg.Adapt.ResolutionSteps)
	}
	out, err := quality.EncodeConfig(cfg)
	if err != nil {
		t.Fatalf("EncodeConfig: %v", err)
	}
	if string(out) != doc {
		t.Fatalf("round trip changed the document:\n%s\nwant:\n%s", out, doc)
	}

	sel, err := quality.NewSelector(cfg, quality.Device{OS: core.OSAndroid, Idiom: core.IdiomPhone})
	if err != nil {
		t.Fatalf("NewSelector: %v", err)
	}
	if got := sel.CanvasSampling(); got != core.ImageSamplingNearest {
		t.Fatalf("Low CanvasSampling = %v, want nearest", got)
	}
	if err := sel.SetSetting("medium"); err != nil {
		t.Fatal(err)
	}
	if got := sel.CanvasSampling(); got != core.ImageSamplingSmooth {
		t.Fatalf("Medium CanvasSampling = %v, want smooth", got)
	}
	if err := sel.SetSetting("high"); err != nil {
		t.Fatal(err)
	}
	if got := sel.CanvasSampling(); got != core.ImageSamplingSmooth {
		t.Fatalf("High CanvasSampling = %v, want smooth", got)
	}
}

package qualityview_test

import (
	"runtime"
	"testing"

	"github.com/nsgo-dev/game/pkg/quality"
	"github.com/nsgo-dev/game/pkg/quality/qualityview"
	"github.com/nsgo-dev/game/pkg/save"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestScaleSize(t *testing.T) {
	low := quality.DefaultPreset(quality.Low)
	if got := qualityview.ScaleSize(low, core.Size{Width: 640, Height: 360}); got != (core.Size{Width: 320, Height: 180}) {
		t.Fatalf("low ScaleSize = %v, want {320 180}", got)
	}
	var zero quality.Preset
	in := core.Size{Width: 640, Height: 360}
	if got := qualityview.ScaleSize(zero, in); got != in {
		t.Fatalf("zero preset ScaleSize = %v, want unchanged %v", got, in)
	}
}

func TestImageSamplingAndCanvasSampling(t *testing.T) {
	if got := qualityview.ImageSampling(quality.SamplingSmooth); got != core.ImageSamplingSmooth {
		t.Fatalf("ImageSampling(smooth) = %v, want smooth", got)
	}
	if got := qualityview.ImageSampling(quality.SamplingNearest); got != core.ImageSamplingNearest {
		t.Fatalf("ImageSampling(nearest) = %v, want nearest", got)
	}
	if got := qualityview.CanvasSampling(nil); got != core.ImageSamplingSmooth {
		t.Fatalf("CanvasSampling(nil) = %v, want smooth", got)
	}
	cfg := quality.DefaultConfig()
	cfg.Presets.Low.Sampling = "nearest"
	sel, err := quality.NewSelector(cfg, quality.Device{OS: quality.OSAndroid, Idiom: quality.IdiomPhone})
	if err != nil {
		t.Fatal(err)
	}
	if got := qualityview.CanvasSampling(sel); got != core.ImageSamplingNearest {
		t.Fatalf("CanvasSampling(low) = %v, want nearest", got)
	}
}

func TestDeviceFromEnvDoesNotUseWasmCPUPlaceholder(t *testing.T) {
	if runtime.GOARCH == "wasm" {
		var d quality.Device
		nsgotest.Start(t, func(cx *core.Scope) core.Node { d = qualityview.DeviceFromEnv(cx.Env()); return core.View{} })
		if d.CPUs != 0 {
			t.Fatalf("wasm CPUs = %d, want 0", d.CPUs)
		}
	}
}

func TestDeviceFromEnvReadsALowEndAndroidPhone(t *testing.T) {
	var d quality.Device
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		d = qualityview.DeviceFromEnv(cx.Env())
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, DeviceModel: "Samsung SM-A045F", OSVersion: core.OSVersion{Major: 33}}))
	if d.OS != quality.OSAndroid || d.Idiom != quality.IdiomPhone || d.Model != "Samsung SM-A045F" || d.OSVersion.Major != 33 || d.CPUs < 1 {
		t.Fatalf("DeviceFromEnv = %+v", d)
	}
	sel, err := quality.NewSelector(quality.DefaultConfig(), d)
	if err != nil {
		t.Fatal(err)
	}
	if sel.Level() != quality.Low || sel.Preset() != quality.DefaultPreset(quality.Low) || !sel.Auto() {
		t.Fatalf("a low-end Android phone starts at %v (auto %v), want low", sel.Level(), sel.Auto())
	}
}

func TestDeviceFromViewReadsTheViewDevice(t *testing.T) {
	var (
		d    quality.Device
		caps gpu.DeviceCapabilities
	)
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID: "quality-gpu",
			Style:  core.Style{Width: core.Pt(64), Height: core.Pt(64)},
			OnReady: func(dev *gpu.Device) {
				caps = dev.Capabilities()
				d = qualityview.DeviceFromView(cx.Env(), dev)
			},
		})
	}, nsgotest.Size(64, 64), nsgotest.NoGPUCompute(), nsgotest.Environment(core.Environment{OS: core.OSWeb, Idiom: core.IdiomDesktop}))
	if d.GPU == nil {
		t.Fatal("DeviceFromView left GPU nil")
	}
	wantGPU := quality.GPUCapabilities{
		Compute:           caps.Features.Compute,
		CompressedFormats: len(caps.CompressedFormats),
	}
	if *d.GPU != wantGPU {
		t.Fatalf("DeviceFromView GPU = %+v, want %+v", *d.GPU, wantGPU)
	}
	if d.OS != quality.OSWeb || d.Idiom != quality.IdiomDesktop {
		t.Fatalf("DeviceFromView = %+v, want the environment's web desktop", d)
	}
	if !caps.Features.Compute {
		if got := quality.Classify(d); got != quality.Low {
			t.Fatalf("a desktop whose GPU has no compute starts at %v, want low", got)
		}
	}
	if got := qualityview.DeviceFromView(nil, nil); got.GPU != nil {
		t.Fatalf("DeviceFromView(nil, nil) has GPU %+v, want nil", got.GPU)
	}
}

// TestSaveSettingsNormalizeLikeNormalizeSetting checks that save.Settings, which is stable and so keeps its own copy of the setting's names, reads a quality setting as NormalizeSetting does and falls back to auto for one it refuses.
func TestSaveSettingsNormalizeLikeNormalizeSetting(t *testing.T) {
	if got := save.DefaultSettings().Display.Quality; got != quality.SettingAuto {
		t.Fatalf("save.DefaultSettings().Display.Quality = %q, want %q", got, quality.SettingAuto)
	}
	for _, in := range []string{"", "auto", " AUTO ", "low", " Low ", "MEDIUM", "high", " High ", "ultra", "Level(3)", "lo w"} {
		want, err := quality.NormalizeSetting(in)
		if err != nil {
			want = quality.SettingAuto
		}
		s := save.DefaultSettings()
		s.Display.Quality = in
		s.Validate()
		if s.Display.Quality != want {
			t.Errorf("save.Settings.Validate(%q) = %q, want %q", in, s.Display.Quality, want)
		}
	}
}

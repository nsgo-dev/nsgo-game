package scenemodel_test

import (
	"image"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
	_ "github.com/nsgo-dev/nsgo/gpu/headless"
)

// TestBackendVisualParity renders every scene of the 7-category 3D visual
// parity corpus on NSGo's software renderer (reference) and the host's hardware
// GPU renderer (Metal on macOS, Direct3D 11 on Windows, OpenGL/EGL on Linux),
// asserting non-blank output, perceptual/per-channel parity within documented
// per-backend tolerances, fast total execution, and zero leaked GPU resources.
//
// Set NSGO_REQUIRE_HARDWARE_GPU=1 in CI to fail loudly instead of skipping when
// the host hardware GPU cannot be initialized, and NSGO_PARITY_DIFF_DIR to save
// side-by-side composite diff PNGs and JSON reports on mismatch.
func TestBackendVisualParity(t *testing.T) {
	const (
		w = scenemodel.BackendParityWidth
		h = scenemodel.BackendParityHeight
	)
	corpus, err := scenemodel.BackendParityCorpus(w, h)
	if err != nil {
		t.Fatalf("BackendParityCorpus: %v", err)
	}
	if len(corpus) != 7 {
		t.Fatalf("corpus has %d scenes, want 7", len(corpus))
	}

	hr := gametest.OpenHardwareRenderer(t, w, h, gpu.FormatDepth24Plus)
	hwDev := hr.Device()
	api := hwDev.Adapter().API
	t.Logf("hardware GPU adapter: api=%s vendor=%q arch=%q desc=%q",
		api, hwDev.Adapter().Vendor, hwDev.Adapter().Architecture, hwDev.Adapter().Description)

	beforeRes := render3d.ResourceSummary()
	suiteStart := time.Now()

	// Render deterministic software references concurrently across available CPU cores;
	// hardware frames execute sequentially on hr because HardwareRenderer belongs to one goroutine.
	type swResult struct {
		img     *image.RGBA
		err     error
		elapsed time.Duration
	}
	swResults := make([]swResult, len(corpus))
	workers := min(len(corpus), max(1, runtime.GOMAXPROCS(0)))
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i, scene := range corpus {
		wg.Add(1)
		go func(idx int, s scenemodel.BackendParityScene) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			start := time.Now()
			img, err := scenemodel.RenderBackendParitySoftware(s, w, h)
			swResults[idx] = swResult{img: img, err: err, elapsed: time.Since(start)}
		}(i, scene)
	}
	wg.Wait()

	for i, scene := range corpus {
		t.Run(scene.Name, func(t *testing.T) {
			sw := swResults[i]
			if sw.err != nil {
				t.Fatalf("software reference render failed: %v", sw.err)
			}

			hwStart := time.Now()
			hwImg := renderBackendParityHardware(t, hr, scene, w, h)
			hwElapsed := time.Since(hwStart)

			metrics := gametest.AssertBackendParity(t, scene.Name, sw.img, hwImg, gametest.ParityOptions{
				API: api,
			})
			t.Logf("[%s] (%s) api=%s RMSE=%.3f PSNR=%.2fdB SSIM=%.4f maxDiff=%d exceeding=%.2f%% nonDom=%.3f refNonDom=%.3f sw=%s hw=%s",
				scene.Name, scene.Category, api,
				metrics.RMSE, metrics.PSNR, metrics.SSIM, metrics.MaxChannelDiff,
				metrics.ExceedingRatio*100, metrics.NonDominantRatio, metrics.RefNonDominantRatio,
				sw.elapsed.Round(time.Millisecond), hwElapsed.Round(time.Millisecond))
		})
	}

	elapsed := time.Since(suiteStart)
	t.Logf("total backend parity suite elapsed: %s (%d scenes, api=%s)", elapsed.Round(time.Millisecond), len(corpus), api)

	if afterRes := render3d.ResourceSummary(); afterRes != beforeRes {
		t.Errorf("GPU resource leak detected across parity corpus: before=%+v after=%+v", beforeRes, afterRes)
	}
}

func renderBackendParityHardware(t *testing.T, hr *gpu.HardwareRenderer, scene scenemodel.BackendParityScene, w, h int) *image.RGBA {
	t.Helper()
	dev := hr.Device()
	enc := dev.BeginEncoder()
	cleanup, err := scenemodel.RecordBackendParityScene(dev, enc, scene, w, h)
	if err != nil {
		t.Fatalf("RecordBackendParityScene(%s): %v", scene.Name, err)
	}
	defer func() {
		if err := cleanup(); err != nil {
			t.Errorf("cleanup(%s): %v", scene.Name, err)
		}
	}()

	dev.Submit(enc.Finish())
	img, err := hr.Image()
	if err != nil {
		t.Fatalf("HardwareRenderer.Image(%s): %v (lastError=%v)", scene.Name, err, hr.LastError())
	}
	if err := hr.LastError(); err != nil {
		t.Fatalf("HardwareRenderer.LastError(%s): %v", scene.Name, err)
	}
	return img
}

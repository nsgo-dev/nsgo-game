package lightbake

import (
	"testing"

	"github.com/nsgo-dev/nsgo/gpu"
	_ "github.com/nsgo-dev/nsgo/gpu/headless"
)

func TestCameraGPU(t *testing.T) {
	if _, err := gpu.CompileWGSL(traceWGSL); err != nil {
		t.Fatal(err)
	}
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers {
		t.Skip("adapter lacks storage buffers")
	}
	t.Log(hw.Device().Adapter().API)
	scene := cornerScene()
	o := CameraRenderOptions{Width: 83, Height: 53, Samples: 4, Bounces: 2}
	cpu, err := renderSceneCamera(scene, frontCamera(), o)
	if err != nil {
		t.Fatal(err)
	}
	o.Hardware = hw
	img, err := renderSceneCamera(scene, frontCamera(), o)
	if err != nil {
		t.Fatal(err)
	}
	var total, delta float32
	for i, c := range cpu.Pix {
		total += c.Len()
		delta += c.Sub(img.Pix[i]).Len()
	}
	if !(total > 0 && delta < 0.005*total) {
		t.Fatalf("radiance difference %v over %v", delta, total)
	}
}

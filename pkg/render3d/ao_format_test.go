package render3d_test

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestAmbientOcclusionTakesOneChannel checks that the raw and the blurred ambient occlusion of both passes take one byte for each pixel.
func TestAmbientOcclusionTakesOneChannel(t *testing.T) {
	const w, h = 64, 48
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	ssao, err := render3d.NewSSAOPass(nil, sr.Device(), render3d.SSAOPassOptions{Label: "one-channel-ssao", Width: w, Height: h, Config: render3d.DefaultSSAOConfig()})
	if err != nil {
		t.Fatal(err)
	}
	defer ssao.Close()
	gtao, err := render3d.NewGTAOPass(nil, sr.Device(), render3d.GTAOPassOptions{Label: "one-channel-gtao", Width: w, Height: h, Config: render3d.DefaultGTAOConfig()})
	if err != nil {
		t.Fatal(err)
	}
	defer gtao.Close()
	found := 0
	for _, r := range render3d.Resources() {
		if !strings.HasPrefix(r.Label, "one-channel-") || !strings.Contains(r.Label, ".raw") && !strings.Contains(r.Label, ".blur") || r.Kind != render3d.GPUResourceTexture {
			continue
		}
		found++
		if r.Format != gpu.FormatR8Unorm.String() || r.Bytes > w*h {
			t.Errorf("%s is %s with %d bytes", r.Label, r.Format, r.Bytes)
		}
	}
	if found != 4 {
		t.Errorf("found %d ambient occlusion textures, want 4", found)
	}
}

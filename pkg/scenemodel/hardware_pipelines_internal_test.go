package scenemodel

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
	_ "github.com/nsgo-dev/nsgo/gpu/headless"
)

// TestToonAndFeaturePipelinesCompileOnHardware creates the toon and feature pipelines of pipeline group 0 for every shader variant (tone mapped and linear, with and without vertex colors, normal maps and lobe maps) on the hardware device when there is one, so a shader the software device accepts but the hardware backend cannot compile fails here (#3940). The other groups only change pipeline state, and Metal compiles each pipeline separately, so making them all would take minutes.
func TestToonAndFeaturePipelinesCompileOnHardware(t *testing.T) {
	hr, err := gpu.NewHardwareRenderer(64, 48, gpu.FormatDepth24Plus)
	if err != nil {
		t.Skipf("no hardware GPU device: %v", err)
	}
	t.Cleanup(hr.Close)
	dev := hr.Device()
	doc, err := sceneformat.Parse(fmt.Appendf(nil, mirrorPipelineDoc, sceneformat.CurrentVersion))
	if err != nil {
		t.Fatal(err)
	}
	built, err := Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	const group0 = 1
	for _, linear := range []bool{false, true} {
		r, err := NewRenderer(nil, dev, built, RendererOptions{Label: fmt.Sprintf("hw.linear=%v", linear), LinearOutput: linear})
		if err != nil {
			t.Fatalf("NewRenderer(linear=%v): %v", linear, err)
		}
		for _, colored := range []bool{false, true} {
			if err := r.ensureToonPipelineGroups(group0, colored); err != nil {
				t.Fatalf("toon pipelines (linear=%v colored=%v): %v", linear, colored, err)
			}
			for _, normalMapped := range []bool{false, true} {
				for v := range 3 {
					lobeMapped, specularLayer := v > 0, v > 1
					if err := r.ensureFeaturePipelineGroups(group0, colored, normalMapped, lobeMapped, specularLayer); err != nil {
						t.Fatalf("feature pipelines (linear=%v colored=%v normalMapped=%v lobeMapped=%v specularLayer=%v): %v", linear, colored, normalMapped, lobeMapped, specularLayer, err)
					}
				}
			}
		}
		// The hardware device compiles a pipeline when the next submission reaches it and reports a failure on WaitIdle.
		dev.Submit(dev.BeginEncoder().Finish())
		hr.WaitIdle()
		if err := hr.LastError(); err != nil {
			t.Fatalf("linear=%v: %v", linear, err)
		}
		if err := r.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	}
}

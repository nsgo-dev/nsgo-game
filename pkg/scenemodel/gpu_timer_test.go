package scenemodel_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestRendererGPUTimerLabelsPassesAndPopulatesRenderStats(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "gpu-timer-scene",
		Environment: &sceneformat.EnvironmentDoc{
			Sky: &sceneformat.SkyDoc{
				Kind:    sceneformat.SkyGradient,
				Zenith:  "#204080",
				Horizon: "#a0c0e0",
				Ground:  "#2b2622",
			},
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:    "sun",
					RotX:  -0.9,
					RotY:  0.4,
					Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Color: "#ffffff", Intensity: sceneformat.Float32(2), Shadows: true},
				},
				{
					ID:     "ground",
					ScaleX: sceneformat.Float32(4),
					ScaleZ: sceneformat.Float32(4),
					Mesh:   sceneformat.MeshPlane,
				},
				{
					ID:   "crate",
					Y:    0.5,
					Mesh: sceneformat.MeshBox,
				},
				{
					ID:   "glass",
					Y:    1.0,
					PosZ: 1.0,
					Mesh: sceneformat.MeshBox,
				},
				{
					ID:     "cam",
					Y:      2.0,
					PosZ:   6.0,
					RotX:   -0.25,
					Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective},
				},
			},
		}},
	}

	world := scene3d.NewScene()
	built, err := scenemodel.Build(doc, world.Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	// Mark the "glass" part as alpha-blended so the transparent pass executes.
	for i := range built.Drawables {
		if built.Drawables[i].Object == "glass" && len(built.Drawables[i].Parts) > 0 {
			built.Drawables[i].Parts[0].Material.AlphaMode = render3d.AlphaBlend
			built.Drawables[i].Parts[0].Material.BaseColor.W = 0.5
		}
	}

	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "gpu-timer"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	timer, err := render3d.NewGPUTimer(nil, dev)
	if err != nil {
		t.Fatalf("NewGPUTimer: %v", err)
	}
	t.Cleanup(func() { _ = timer.Close() })

	r.SetGPUTimer(timer)
	if r.GPUTimer() != timer {
		t.Fatal("Renderer.GPUTimer() did not return attached timer")
	}

	cam, ok := built.ActiveCamera(1)
	if !ok || cam == nil {
		t.Fatal("ActiveCamera returned none")
	}

	passDesc := gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: r.ClearColor(core.RGB(0x10141c)),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1,
		},
	}

	// Frame 1 records passes; Frame 2's PrepareScene surfaces Frame 1's GPU timings in RenderStats.
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene frame 1: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordScene(enc, passDesc)
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("frame 1 software error: %v", err)
	}

	stats, err := r.PrepareScene(cam)
	if err != nil {
		t.Fatalf("PrepareScene frame 2: %v", err)
	}
	wantLabels := []string{"shadows", "sky", "opaque", "transparent"}
	if len(stats.Passes) != len(wantLabels) {
		t.Fatalf("stats.Passes = %+v, want %v", stats.Passes, wantLabels)
	}
	for i, label := range wantLabels {
		if stats.Passes[i].Label != label {
			t.Errorf("stats.Passes[%d].Label = %q, want %q", i, stats.Passes[i].Label, label)
		}
		if stats.Passes[i].Frame != 1 {
			t.Errorf("stats.Passes[%d].Frame = %d, want 1", i, stats.Passes[i].Frame)
		}
	}
	if !(stats.GPUMs > 0) {
		t.Errorf("stats.GPUMs = %v, want > 0", stats.GPUMs)
	}

	// Frame 2 submission + Frame 3 PrepareScene must not mutate Frame 2's returned stats.Passes.
	enc2 := dev.BeginEncoder()
	r.RecordScene(enc2, passDesc)
	dev.Submit(enc2.Finish())
	sr.WaitIdle()
	stats3, err := r.PrepareScene(cam)
	if err != nil {
		t.Fatalf("PrepareScene frame 3: %v", err)
	}
	if len(stats3.Passes) != len(wantLabels) || stats3.Passes[0].Frame != 2 {
		t.Fatalf("frame 3 stats.Passes = %+v, want frame 2 results", stats3.Passes)
	}
	if stats.Passes[0].Frame != 1 {
		t.Fatalf("previous stats.Passes[0].Frame mutated to %d, want 1 (slice aliasing bug)", stats.Passes[0].Frame)
	}

	// Detaching the timer via SetGPUTimer(nil) clears it and returns to untimed rendering.
	r.SetGPUTimer(nil)
	if r.GPUTimer() != nil {
		t.Fatal("SetGPUTimer(nil) did not clear timer")
	}
	statsUntimed, err := r.PrepareScene(cam)
	if err != nil {
		t.Fatalf("PrepareScene untimed: %v", err)
	}
	if len(statsUntimed.Passes) != 0 || statsUntimed.GPUMs != 0 {
		t.Fatalf("expected no GPU timings after SetGPUTimer(nil), got GPUMs=%v Passes=%+v", statsUntimed.GPUMs, statsUntimed.Passes)
	}
	enc3 := dev.BeginEncoder()
	r.RecordScene(enc3, passDesc)
	dev.Submit(enc3.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("untimed software error: %v", err)
	}
}

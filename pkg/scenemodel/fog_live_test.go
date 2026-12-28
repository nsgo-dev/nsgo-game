package scenemodel_test

import (
	"image"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestRendererFollowsFogChanges changes Built.Environment.Fog between two frames of one Renderer, as a game moving through the time of day does, and checks the second frame shows the new fog: Prepare uploads the fog again after it changes instead of keeping what setup wrote.
func TestRendererFollowsFogChanges(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Environment: &sceneformat.EnvironmentDoc{
			AmbientColor:     "#ffffff",
			AmbientIntensity: sceneformat.Float32(1),
			Fog:              &sceneformat.FogDoc{Mode: sceneformat.FogLinear, Color: "#808080", Start: 1, End: 8},
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "box", Y: 0.5, PosZ: -6, Mesh: sceneformat.MeshBox},
				{ID: "cam", Y: 0.5, PosZ: 2, Camera: &sceneformat.Camera3DDoc{Current: true, Near: sceneformat.Float32(0.1), Far: sceneformat.Float32(50)}},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	const w, h = 32, 32
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "fog-live"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	cam, _ := built.ActiveCamera(1)
	frame := func() image.Image {
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		src := sr.Image()
		img := image.NewRGBA(src.Bounds())
		copy(img.Pix, src.Pix)
		return img
	}
	before := frame().(*image.RGBA).RGBAAt(w/2, h/2)
	built.Environment.Fog.Color = math3d.Vec3{X: 1}
	after := frame().(*image.RGBA).RGBAAt(w/2, h/2)
	if int(after.R)-int(after.G) < int(before.R)-int(before.G)+40 {
		t.Fatalf("box pixel %v after turning the fog red, %v before; want it much redder", after, before)
	}
}

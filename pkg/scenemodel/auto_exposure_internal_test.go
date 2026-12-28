package scenemodel

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

const autoExposureCamerasYAML = `version: 4
name: Auto exposure cameras
environment:
  sky: {kind: color, color: "#101830"}
  tonemapping: aces
  ambientIntensity: 0.05
  autoExposure: {minEV: -8, maxEV: 8, speed: 1.5}
layers:
  - name: world
    objects:
      - id: sun
        rotX: -1.2
        light: {kind: directional, intensity: 10}
      - id: floor
        scaleX: 40
        scaleZ: 40
        mesh: plane
      - id: cam_floor
        y: 3
        rotX: -1.5
        camera: {fov: 50, current: true}
      - id: cam_sky
        y: 3
        rotX: 1.5
        camera: {fov: 50}
`

// TestRendererAdvanceAutoExposure draws through a Renderer's internal HDR target and checks that a frame with no time advanced converges, and that AdvanceAutoExposure's accumulated time adapts at the scene's speed.
func TestRendererAdvanceAutoExposure(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(autoExposureCamerasYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	const w, h = 32, 18
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := NewRenderer(nil, dev, built, RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if !r.bloomPost.HasAutoExposure() {
		t.Fatal("a renderer for an auto exposure scene should tone-map through its internal HDR target")
	}
	r.SetViewport(w, h)
	cams := map[string]*scene3d.Camera{}
	for _, id := range []string{"cam_floor", "cam_sky"} {
		c, err := imageCameraObject(built, id)
		if err != nil {
			t.Fatalf("camera %s: %v", id, err)
		}
		cams[id] = c.SceneCamera(float32(w) / h)
	}
	frame := func(id string) float32 {
		t.Helper()
		if _, err := r.PrepareScene(cams[id]); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := dev.BeginEncoder()
		r.RecordScene(enc, gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
		})
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		st, err := r.bloomPost.AutoExposure().ReadState(dev)
		if err != nil {
			t.Fatalf("ReadState: %v", err)
		}
		return st.EV
	}
	skyEV := frame("cam_sky")
	floorEV := frame("cam_floor")
	if !(skyEV-floorEV >= 2) {
		t.Fatalf("converged EVs sky %v and floor %v: the dark sky should need at least 2 more stops", skyEV, floorEV)
	}
	// Ignored times leave the next frame converging.
	r.AdvanceAutoExposure(-1)
	r.AdvanceAutoExposure(float32(math.NaN()))
	r.AdvanceAutoExposure(float32(math.Inf(1)))
	if got := frame("cam_sky"); got != skyEV {
		t.Errorf("frame after ignored AdvanceAutoExposure calls: EV %v, want converged %v", got, skyEV)
	}
	frame("cam_floor")
	r.AdvanceAutoExposure(0.2)
	r.AdvanceAutoExposure(0.1)
	want := built.Environment.AutoExposure.AdaptEV(floorEV, skyEV, 0.3)
	if got := frame("cam_sky"); !(math.Abs(float64(got-want)) <= 0.002) {
		t.Errorf("EV after 0.3 s toward the sky = %v, want %v (from %v toward %v at speed %v)", got, want, floorEV, skyEV, built.Environment.AutoExposure.Speed)
	}
	if got := frame("cam_sky"); got != skyEV {
		t.Errorf("frame without advanced time: EV %v, want converged %v", got, skyEV)
	}
}

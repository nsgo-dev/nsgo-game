package scenemodel_test

import (
	"image"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	_ "github.com/nsgo-dev/nsgo/gpu/headless"
)

// TestClipPlanesOnHardwareMatchSoftware draws a plane that cuts through a lit scene on the host's GPU and on the software renderer. The scene shader is large enough for Apple's compiler to lose its discards, which smaller shaders do not show (nsgo-dev/nsgo#6049). The loss changes from draw to draw, so each case is drawn several times.
func TestClipPlanesOnHardwareMatchSoftware(t *testing.T) {
	const size = 64
	draw := func(t *testing.T, dev *gpu.Device, wait func(), lastError func() error, img func() (*image.RGBA, error), toon bool) *image.RGBA {
		t.Helper()
		built, _, char, cam := build256JointSkinnedScene(t)
		if toon {
			char.Parts[0].Material.Shading, char.Parts[0].Material.Toon = scenemodel.MaterialToon, scenemodel.ToonShading{Bands: 3}
		}
		r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth32Float, ShadowResolution: 128})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		defer r.Close()
		r.SetViewport(size, size)
		r.SetClipPlanes(render3d.ClipPlanes{Planes: []render3d.ClipPlane{{Normal: math3d.Vec3{Y: -1}, Distance: 0.3}}})
		r.BeginFrame()
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := dev.BeginEncoder()
		r.RecordScene(enc, gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		dev.Submit(enc.Finish())
		wait()
		if err := lastError(); err != nil {
			t.Fatalf("draw: %v", err)
		}
		src, err := img()
		if err != nil {
			t.Fatalf("Image: %v", err)
		}
		out := image.NewRGBA(src.Bounds())
		copy(out.Pix, src.Pix)
		return out
	}
	for _, tc := range []struct {
		name string
		toon bool
	}{{"lit", false}, {"toon", true}} {
		t.Run(tc.name, func(t *testing.T) {
			hr := gametest.OpenHardwareRenderer(t, size, size, gpu.FormatDepth32Float)
			sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth32Float)
			defer sr.Close()
			want := draw(t, sr.Device(), sr.WaitIdle, sr.LastError, func() (*image.RGBA, error) { return sr.Image(), nil }, tc.toon)
			for range 3 {
				got := draw(t, hr.Device(), hr.WaitIdle, hr.LastError, hr.Image, tc.toon)
				differ := 0
				for i := 0; i < len(want.Pix); i += 4 {
					for c := range 3 {
						if d := int(want.Pix[i+c]) - int(got.Pix[i+c]); d > 8 || d < -8 {
							differ++
							break
						}
					}
				}
				// Edges may round to either side; a lost discard shows in hundreds of pixels.
				if differ > size {
					t.Errorf("%d of %d pixels differ from the software renderer", differ, size*size)
				}
			}
		})
	}
}

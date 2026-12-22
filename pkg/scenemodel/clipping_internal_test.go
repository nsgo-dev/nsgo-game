package scenemodel

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestRendererClipZeroVariantOverheadWhenInactive(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	sc := scene3d.NewScene()
	n := scene3d.NewNode("quad")
	_ = sc.Root().AddChild(n)
	n.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -0.1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 0.1}})
	quad := render3d.Mesh{
		Positions: []math3d.Vec3{{X: -1, Y: -1}, {X: 1, Y: -1}, {X: 1, Y: 1}, {X: -1, Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
	built := &Built{
		Drawables: []*Drawable{{
			Object: "quad",
			Node:   n,
			Parts: []Part{{
				Mesh: quad,
				Material: Material{
					BaseColor: math3d.Vec4{X: 0.8, Y: 0.2, Z: 0.2, W: 1},
					Roughness: 0.5,
				},
			}},
		}},
	}

	r, err := NewRenderer(nil, dev, built, RendererOptions{Label: "clip.overhead"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 3, 1, 0.1, 10)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, Intensity: 1},
	}

	renderFrame := func() {
		r.BeginFrame()
		if _, err := r.Prepare(cam, lights); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := dev.BeginEncoder()
		r.RecordScene(enc, gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x0c121a),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreStore,
				ClearDepth:   1,
			},
		})
		dev.Submit(enc.Finish())
		sr.WaitIdle()
	}

	// Unclipped draw must compile zero clipped pipelines and allocate zero clip draw buffers.
	renderFrame()
	if got := r.clipPipelineCount(); got != 0 {
		t.Fatalf("inactive clipPipelineCount = %d, want 0", got)
	}

	// Invalid / zero-normal planes must also stay on the zero-overhead fast path.
	r.SetClipPlanes(render3d.ClipPlanes{
		Planes: []render3d.ClipPlane{{Normal: math3d.Vec3{}, Distance: 1}},
	})
	renderFrame()
	if got := r.clipPipelineCount(); got != 0 {
		t.Fatalf("invalid-plane clipPipelineCount = %d, want 0", got)
	}

	// Activating a valid plane lazily compiles the clipped pipeline variant.
	r.SetClipPlanes(render3d.ClipPlanes{
		Planes: []render3d.ClipPlane{{Normal: math3d.Vec3{X: 1}}},
	})
	renderFrame()
	if got := r.clipPipelineCount(); got == 0 {
		t.Fatalf("active clipPipelineCount = 0, want > 0")
	}
}

package scenemodel_test

import (
	"image"
	"testing"

	"github.com/nsgo-dev/game/pkg/gametest"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// csgHolesSceneYAML has a polygon with a hole in each extrusion mode: a washer extruded by depth, a hollow pipe swept along a path, and a hollow ring spun by 270 degrees so the hole shows in both end caps.
const csgHolesSceneYAML = `version: 4
layers:
  - name: level
    objects:
      - id: washer
        x: -2.4
        csg:
          shape: polygon
          mode: depth
          depth: 0.3
          points: [[-1, -1], [1, -1], [1, 1], [-1, 1]]
          holes:
            - [[-0.4, -0.4], [-0.4, 0.4], [0.4, 0.4], [0.4, -0.4]]
        material: materials/plaster.material.yaml
      - id: pipeRoute
        path3d:
          points:
            - {p: [-0.8, -1.2, 1.5]}
            - {p: [0.8, -1.2, -1.5], in: [-0.8, 0, 0]}
      - id: pipe
        csg:
          shape: polygon
          mode: path
          path: pipeRoute
          interval: 0.25
          points: [[-0.3, -0.3], [0.3, -0.3], [0.3, 0.3], [-0.3, 0.3]]
          holes:
            - [[-0.2, -0.2], [-0.2, 0.2], [0.2, 0.2], [0.2, -0.2]]
        material: materials/trim.material.yaml
      - id: ring
        x: 2.4
        csg:
          shape: polygon
          mode: spin
          spinDegrees: 270
          spinSides: 24
          points: [[0.4, -0.4], [1.1, -0.4], [1.1, 0.4], [0.4, 0.4]]
          holes:
            - [[0.6, -0.2], [0.6, 0.2], [0.9, 0.2], [0.9, -0.2]]
        material: materials/inner.material.yaml
`

// TestCSGPolygonHolesGoldenRender renders polygons with holes in depth, path and spin modes through scenemodel.Renderer on the software GPU.
func TestCSGPolygonHolesGoldenRender(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(csgHolesSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), csgTestAssets())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	sr := gpu.NewSoftwareRenderer(renderWidth, renderHeight, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "csg_holes"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.6, Y: 4.2, Z: 6.2}, math3d.DegToRad(45), float32(renderWidth)/renderHeight, 0.1, 40)
	cam.LookAt(math3d.Vec3{X: 0, Y: -0.4, Z: 0}, math3d.Vec3Up())
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.3, Y: 0.32, Z: 0.38}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.5, Y: -0.8, Z: -0.4},
			Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.9},
			Intensity: 3.0,
		}},
	}
	if _, err := r.Prepare(cam, lights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "csg_holes",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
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
	assertReference(t, gametest.GoldenPath("", "csg_holes"), img)
}

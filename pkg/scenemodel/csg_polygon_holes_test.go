package scenemodel_test

import (
	"image"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// csgPolygonHolesSceneYAML is issue #3206's scene: a square washer in depth mode and a hollow pipe swept in path mode.
const csgPolygonHolesSceneYAML = `version: 4
name: PolygonHoles
layers:
  - name: level
    objects:
      - id: sun
        rotX: -0.9
        rotY: 0.5
        light: {kind: directional}
      - id: cam
        posZ: 6
        "y": 2
        rotX: -0.3
        camera: {current: true, fov: 50}
      - id: washer
        x: -1.5
        material: materials/plaster.material.yaml
        csg:
          shape: polygon
          mode: depth
          depth: 0.3
          points: [[-1, -1], [1, -1], [1, 1], [-1, 1]]
          holes:
            - [[-0.4, -0.4], [-0.4, 0.4], [0.4, 0.4], [0.4, -0.4]]
      - id: pipeRoute
        path3d:
          points:
            - {p: [0.5, 0, 0]}
            - {p: [2.5, 0, -1], in: [-0.8, 0, 0]}
      - id: pipe
        material: materials/trim.material.yaml
        csg:
          shape: polygon
          mode: path
          path: pipeRoute
          points: [[-0.3, -0.3], [0.3, -0.3], [0.3, 0.3], [-0.3, 0.3]]
          holes:
            - [[-0.2, -0.2], [-0.2, 0.2], [0.2, 0.2], [0.2, -0.2]]
`

// csgPolygonHolesSpinSceneYAML revolves a hollow profile by a partial spinDegrees so both start and end caps show the hole.
const csgPolygonHolesSpinSceneYAML = `version: 4
name: PolygonHolesSpin
layers:
  - name: level
    objects:
      - id: elbow
        material: materials/inner.material.yaml
        csg:
          shape: polygon
          mode: spin
          spinDegrees: 220
          spinSides: 32
          points: [[0.8, -0.8], [2.2, -0.8], [2.2, 0.8], [0.8, 0.8]]
          holes:
            - [[1.2, -0.4], [1.2, 0.4], [1.8, 0.4], [1.8, -0.4]]
`

func TestCSGPolygonHolesBuildAndBake(t *testing.T) {
	scenemodel.ClearCSGCache()
	doc, err := sceneformat.Parse([]byte(csgPolygonHolesSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), csgTestAssets())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	partsByObject := func(id string) []scenemodel.Part {
		for _, d := range built.Drawables {
			if d.Object == id {
				return d.Parts
			}
		}
		return nil
	}
	washerParts := partsByObject("washer")
	if len(washerParts) != 1 {
		t.Fatalf("washer parts = %d, want 1", len(washerParts))
	}
	wantWasherVol := (4.0 - 0.64) * 0.3
	if got := meshVolume(washerParts[0].Mesh); !(math.Abs(got-wantWasherVol) <= 1e-4) {
		t.Errorf("washer volume = %v, want %v", got, wantWasherVol)
	}
	pipeParts := partsByObject("pipe")
	if len(pipeParts) != 1 {
		t.Fatalf("pipe parts = %d, want 1", len(pipeParts))
	}
	if got := meshVolume(pipeParts[0].Mesh); !(got > 0) {
		t.Errorf("pipe volume = %v, want > 0", got)
	}

	// BakeCSG works without changes for polygon shapes with holes.
	glb, tris, err := scenemodel.BakeCSG(doc, "washer", csgTestAssets())
	if err != nil {
		t.Fatalf("BakeCSG washer: %v", err)
	}
	if tris == 0 {
		t.Fatal("BakeCSG washer produced 0 triangles")
	}
	if _, err := gltf.Load(glb, nil); err != nil {
		t.Fatalf("baked washer GLB failed to load: %v", err)
	}
}

func renderCSGPolygonHoles(t *testing.T, label, yamlSrc string, eye, at math3d.Vec3, fovDeg float32) *image.RGBA {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(yamlSrc))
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
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: label})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	cam := scene3d.NewPerspectiveCamera(eye, math3d.DegToRad(fovDeg), float32(renderWidth)/renderHeight, 0.1, 30)
	cam.LookAt(at, math3d.Vec3Up())
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.3, Y: 0.32, Z: 0.38}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.45, Y: -0.75, Z: -0.5},
			Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.9},
			Intensity: 2.8,
		}},
	}
	if _, err := r.Prepare(cam, lights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            label,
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
	return img
}

func TestCSGPolygonHolesGoldenRender(t *testing.T) {
	scenemodel.ClearCSGCache()
	t.Run("washer_and_pipe", func(t *testing.T) {
		img := renderCSGPolygonHoles(
			t,
			"csg_polygon_holes",
			csgPolygonHolesSceneYAML,
			math3d.Vec3{X: 0.0, Y: 1.6, Z: 5.2},
			math3d.Vec3{X: 0.0, Y: 0.0, Z: -0.3},
			48,
		)
		assertReference(t, gametest.GoldenPath("", "csg_polygon_holes"), img)
	})
	t.Run("spin_partial_caps", func(t *testing.T) {
		img := renderCSGPolygonHoles(
			t,
			"csg_polygon_holes_spin",
			csgPolygonHolesSpinSceneYAML,
			math3d.Vec3{X: 0.5, Y: 2.2, Z: 5.4},
			math3d.Vec3{X: 0.0, Y: 0.0, Z: 0.0},
			48,
		)
		assertReference(t, gametest.GoldenPath("", "csg_polygon_holes_spin"), img)
	})
}

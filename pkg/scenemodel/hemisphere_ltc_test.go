package scenemodel_test

import (
	"errors"
	"image"
	"image/color"
	"math"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type mapImageResolver map[string]image.Image

func (m mapImageResolver) Model(string) (*gltf.Document, error) {
	return nil, errors.New("no models")
}

func (m mapImageResolver) Image(path string) (image.Image, error) {
	if img, ok := m[path]; ok {
		return img, nil
	}
	return nil, errors.New("image not found: " + path)
}

func renderSceneModelTest(t *testing.T, built *scenemodel.Built, w, h int, opts ...nsgotest.Option) *image.RGBA {
	t.Helper()
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("ActiveCamera returned false")
	}
	var r *scenemodel.Renderer
	startOpts := append([]nsgotest.Option{nsgotest.Size(core.Points(w), core.Points(h)), nsgotest.ManualFrames()}, opts...)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID:      "hemi-ltc-view",
			Style:       core.Style{Width: core.Pt(core.Points(w)), Height: core.Pt(core.Points(h))},
			DepthFormat: gpu.FormatDepth24Plus,
			OnReady: func(dev *gpu.Device) {
				var err error
				r, err = scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{
					Label:       "hemi-ltc-test",
					DepthFormat: gpu.FormatDepth24Plus,
				})
				if err != nil {
					t.Fatalf("NewRenderer: %v", err)
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				if r == nil {
					return
				}
				fw, fh := frame.Size()
				r.SetViewport(float32(fw), float32(fh))
				if _, err := r.PrepareScene(cam); err != nil {
					t.Fatalf("PrepareScene: %v", err)
				}
				r.RecordShadows(frame)
				pass := frame.BeginRenderPass(gpu.RenderPassDesc{
					Label: "hemi-ltc-pass",
					ColorAttachments: []gpu.ColorAttachment{{
						LoadOp:     gpu.LoadClear,
						StoreOp:    gpu.StoreStore,
						ClearColor: r.ClearColor(core.RGB(0x000000)),
					}},
					DepthStencil: &gpu.DepthStencilAttachment{
						DepthLoadOp:  gpu.LoadClear,
						DepthStoreOp: gpu.StoreDiscard,
						ClearDepth:   1,
					},
				})
				r.DrawSky(pass)
				r.Draw(pass)
				pass.End()
				frame.Submit()
			},
		})
	}, startOpts...)
	app.Advance(16 * time.Millisecond)
	img, err := app.GPUReadPixels("id:hemi-ltc-view")
	if err != nil {
		t.Fatalf("GPUReadPixels: %v", err)
	}
	return img
}

func TestBuiltHemisphereLightAndEnvironment(t *testing.T) {
	// 1. Environment hemisphere populates LightRig and SceneLights.
	envDoc, err := sceneformat.Parse([]byte(`version: 4
environment:
  ambientIntensity: 0
  hemisphere:
    skyColor: "#0080ff"
    groundColor: "#ff4000"
    intensity: 0.75
    up: [0, 3, 4]
`))
	if err != nil {
		t.Fatalf("Parse envDoc: %v", err)
	}
	envBuilt, err := scenemodel.Build(envDoc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build envDoc: %v", err)
	}
	rig := envBuilt.LightRig()
	if rig.Hemisphere.Intensity != 0.75 || !rig.Hemisphere.EffectiveUp().ApproxEqual(math3d.Vec3{Y: 0.6, Z: 0.8}, 1e-4) {
		t.Fatalf("environment hemisphere rig = %+v", rig.Hemisphere)
	}
	dynRig := envBuilt.DynamicLightRig()
	if dynRig.Hemisphere.Intensity != 0 {
		t.Fatalf("DynamicLightRig should zero static environment hemisphere, got %+v", dynRig.Hemisphere)
	}

	// 2. A LightHemisphere object overrides environment.hemisphere and follows node rotation.
	objDoc, err := sceneformat.Parse([]byte(`version: 4
environment:
  ambientIntensity: 0
  hemisphere:
    skyColor: "#ffffff"
    groundColor: "#000000"
    intensity: 0.2
layers:
  - name: world
    objects:
      - id: sky_fill
        rotZ: -1.5707963
        light:
          kind: hemisphere
          color: "#00ff00"
          groundColor: "#ff0000"
          intensity: 0.9
          bake: dynamic
`))
	if err != nil {
		t.Fatalf("Parse objDoc: %v", err)
	}
	objBuilt, err := scenemodel.Build(objDoc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build objDoc: %v", err)
	}
	rig2, _ := objBuilt.SceneLights()
	if rig2.Hemisphere.Intensity != 0.9 {
		t.Fatalf("object hemisphere intensity = %v, want 0.9", rig2.Hemisphere.Intensity)
	}
	// Rotating local +Y by -pi/2 around Z aligns Up with +X.
	if !rig2.Hemisphere.EffectiveUp().ApproxEqual(math3d.Vec3{X: 1}, 1e-3) {
		t.Fatalf("rotated hemisphere Up = %v, want (1, 0, 0)", rig2.Hemisphere.EffectiveUp())
	}
	dynRig2 := objBuilt.DynamicLightRig()
	if dynRig2.Hemisphere.Intensity != 0.9 {
		t.Fatalf("DynamicLightRig dropped dynamic hemisphere object: %+v", dynRig2.Hemisphere)
	}
}

func TestBuiltAreaLightShapesTwoSidedAndProjector(t *testing.T) {
	splitImg := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			if x < 4 {
				splitImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
			} else {
				splitImg.SetNRGBA(x, y, color.NRGBA{R: 0, G: 255, B: 0, A: 255})
			}
		}
	}
	resolver := mapImageResolver{"tex/split.png": splitImg}
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: disk_lamp
        "y": 2
        rotX: -1.5708
        light:
          kind: area
          size: [2, 1]
          shape: disk
          twoSided: true
          projector: tex/split.png
          intensity: 10
      - id: tube_lamp
        "y": 2
        light:
          kind: area
          size: [3, 0.2]
          shape: tube
          intensity: 12
      - id: sphere_lamp
        "y": 2
        light:
          kind: area
          size: [0.6, 0.6]
          shape: sphere
          intensity: 8
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Lights) != 3 || built.Lights[0].Projector == nil {
		t.Fatalf("expected area light projector texture to be loaded, lights=%d", len(built.Lights))
	}
	_, local := built.SceneLights()
	if len(local) != 3 {
		t.Fatalf("local count = %d, want 3", len(local))
	}
	if local[0].Shape != render3d.AreaShapeDisk || !local[0].TwoSided || !(math.Abs(float64(local[0].HalfWidth-1.0)) <= 1e-4) {
		t.Fatalf("disk light = %+v", local[0])
	}
	if local[1].Shape != render3d.AreaShapeTube || !(math.Abs(float64(local[1].HalfWidth-1.5)) <= 1e-4) {
		t.Fatalf("tube light = %+v", local[1])
	}
	if local[2].Shape != render3d.AreaShapeSphere || !(math.Abs(float64(local[2].HalfWidth-0.3)) <= 1e-4) {
		t.Fatalf("sphere light = %+v", local[2])
	}
}

func TestHemisphereLightSceneRenderGPU(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
environment:
  ambientIntensity: 0
  hemisphere:
    skyColor: "#1050ff"
    groundColor: "#ff4010"
    intensity: 1.0
layers:
  - name: world
    objects:
      - id: ball
        mesh: sphere
        scaleX: 1.5
        scaleY: 1.5
        scaleZ: 1.5
      - id: cam
        posZ: 4
        camera:
          fov: 45
          current: true
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	const w, h = 96, 96
	for _, tc := range []struct {
		name string
		opts []nsgotest.Option
	}{
		{"clustered", nil},
		{"fallback", []nsgotest.Option{nsgotest.NoGPUCompute()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			img := renderSceneModelTest(t, built, w, h, tc.opts...)
			topPx := img.RGBAAt(w/2, h/2-18)
			botPx := img.RGBAAt(w/2, h/2+18)
			if int(topPx.B) < int(topPx.R)+50 {
				t.Errorf("sphere top pixel %v not blue sky-lit", topPx)
			}
			if int(botPx.R) < int(botPx.B)+50 {
				t.Errorf("sphere bottom pixel %v not red ground-lit", botPx)
			}
		})
	}
}

func TestAreaLightProjectorAndTwoSidedSceneRenderGPU(t *testing.T) {
	splitImg := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			if x < 16 {
				splitImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 10, B: 10, A: 255})
			} else {
				splitImg.SetNRGBA(x, y, color.NRGBA{R: 10, G: 255, B: 10, A: 255})
			}
		}
	}
	resolver := mapImageResolver{"tex/split.png": splitImg}

	// Area light at Y=1.2 facing UP (+Y via rotX: +1.5708) with twoSided: true and split red/green projector,
	// so the floor at Y=0 is on the BACK side of the panel and only receives light because twoSided is true.
	doc, err := sceneformat.Parse([]byte(`version: 4
environment:
  ambientIntensity: 0
layers:
  - name: world
    objects:
      - id: floor
        scaleX: 8
        scaleZ: 8
        mesh: plane
      - id: panel
        "y": 1.2
        rotX: 1.5707963
        light:
          kind: area
          size: [3, 2]
          shape: rect
          twoSided: true
          projector: tex/split.png
          intensity: 20
      - id: cam
        "y": 4.2
        posZ: 0.01
        rotX: -1.568
        camera:
          fov: 50
          current: true
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	const w, h = 96, 96
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	img := renderSceneModelTest(t, built, w, h)
	leftPx := img.RGBAAt(w/2-18, h/2)
	rightPx := img.RGBAAt(w/2+18, h/2)
	if int(leftPx.R) < int(leftPx.G)+35 {
		t.Errorf("left floor pixel %v not red-lit by back side of twoSided split projector", leftPx)
	}
	if int(rightPx.G) < int(rightPx.R)+35 {
		t.Errorf("right floor pixel %v not green-lit by back side of twoSided split projector", rightPx)
	}
}

func TestAreaLightSphereScaleYZeroSurvives(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: orb_flat_y
        scaleX: 2
        scaleY: 0
        light:
          kind: area
          size: [1, 1]
          shape: sphere
          intensity: 10
      - id: orb_flat_x
        scaleX: 0
        scaleY: 2
        light:
          kind: area
          size: [1, 1]
          shape: sphere
          intensity: 10
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	_, local := built.SceneLights()
	if len(local) != 1 {
		t.Fatalf("expected 1 surviving sphere light (scaleY: 0 kept, scaleX: 0 dropped), got %d", len(local))
	}
	if local[0].Shape != render3d.AreaShapeSphere || !(math.Abs(float64(local[0].HalfWidth-1.0)) <= 1e-4) {
		t.Fatalf("surviving sphere light = %+v, want sphere HalfWidth=1.0", local[0])
	}
}

func TestHemisphereLightInToonAndTransmissiveScenesGPU(t *testing.T) {
	fsys := fstest.MapFS{
		"materials/toon.material.yaml":  {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nshading: toon\ntoon:\n  bands: 3\n")},
		"materials/glass.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nroughness: 0.4\ntransmission: 0.35\n")},
	}
	assets := scenemodel.NewAssets(fsys)

	// Verify hemisphere_fill(n) illuminates toon materials on live GPU.
	toonDoc, err := sceneformat.Parse([]byte(`version: 4
environment:
  ambientIntensity: 0
  iblIntensity: 0
  tonemapping: none
  hemisphere:
    skyColor: "#1040ff"
    groundColor: "#ff3010"
    intensity: 1.0
layers:
  - name: world
    objects:
      - id: ball
        mesh: sphere
        scaleX: 1.5
        scaleY: 1.5
        scaleZ: 1.5
        material: materials/toon.material.yaml
      - id: cam
        posZ: 4
        camera:
          fov: 45
          current: true
`))
	if err != nil {
		t.Fatalf("Parse toonDoc: %v", err)
	}
	const w, h = 64, 64
	toonBuilt, err := scenemodel.Build(toonDoc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build toonDoc: %v", err)
	}
	toonImg := renderSceneModelTest(t, toonBuilt, w, h)
	topPx := toonImg.RGBAAt(w/2, h/2-12)
	botPx := toonImg.RGBAAt(w/2, h/2+12)
	if int(topPx.B) < int(topPx.R)+50 {
		t.Errorf("toon sphere top pixel %v not blue sky-lit by hemisphere_fill", topPx)
	}
	if int(botPx.R) < int(botPx.B)+50 {
		t.Errorf("toon sphere bottom pixel %v not red ground-lit by hemisphere_fill", botPx)
	}

	// Verify twoSided area light illuminates toon materials from behind (not planar back-face culled).
	toonTwoSidedDoc, err := sceneformat.Parse([]byte(`version: 4
environment:
  ambientIntensity: 0
  iblIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - id: floor
        scaleX: 8
        scaleZ: 8
        mesh: plane
        material: materials/toon.material.yaml
      - id: panel
        "y": 1.2
        rotX: 1.5707963
        light:
          kind: area
          color: "#20ff40"
          intensity: 18
          range: 8
          size: [1.5, 1.5]
          twoSided: true
      - id: cam
        "y": 3.0
        posZ: 3.0
        rotX: -0.785398
        camera:
          fov: 45
          current: true
`))
	if err != nil {
		t.Fatalf("Parse toonTwoSidedDoc: %v", err)
	}
	toonTwoSidedBuilt, err := scenemodel.Build(toonTwoSidedDoc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build toonTwoSidedDoc: %v", err)
	}
	toonTwoSidedImg := renderSceneModelTest(t, toonTwoSidedBuilt, w, h)
	floorPx := toonTwoSidedImg.RGBAAt(w/2, h/2)
	if floorPx.G < 80 {
		t.Errorf("toon floor under back-facing twoSided area light = %v, want green illumination >= 80", floorPx)
	}

	// Verify hemisphere_fill(n) illuminates transmissive materials on live GPU.
	transDoc, err := sceneformat.Parse([]byte(`version: 4
environment:
  ambientIntensity: 0
  iblIntensity: 0
  tonemapping: none
  hemisphere:
    skyColor: "#1040ff"
    groundColor: "#ff3010"
    intensity: 1.0
layers:
  - name: world
    objects:
      - id: glass_ball
        mesh: sphere
        scaleX: 1.5
        scaleY: 1.5
        scaleZ: 1.5
        material: materials/glass.material.yaml
      - id: cam
        posZ: 4
        camera:
          fov: 45
          current: true
`))
	if err != nil {
		t.Fatalf("Parse transDoc: %v", err)
	}
	transBuilt, err := scenemodel.Build(transDoc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build transDoc: %v", err)
	}
	transImg := renderSceneModelTest(t, transBuilt, w, h)
	tTop := transImg.RGBAAt(w/2, h/2-12)
	tBot := transImg.RGBAAt(w/2, h/2+12)
	if int(tTop.B) < int(tTop.R)+40 {
		t.Errorf("transmissive sphere top pixel %v not blue sky-lit by hemisphere_fill", tTop)
	}
	if int(tBot.R) < int(tBot.B)+40 {
		t.Errorf("transmissive sphere bottom pixel %v not red ground-lit by hemisphere_fill", tBot)
	}
}

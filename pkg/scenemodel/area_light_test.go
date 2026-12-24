package scenemodel_test

import (
	"image"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const areaLightReproSceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: floor
        scaleX: 8
        scaleZ: 8
        mesh: plane
      - id: ball
        "y": 0.5
        mesh: sphere
      - id: softbox
        "y": 2
        rotX: -1.5708
        light:
          kind: area
          size: [2, 1]
          intensity: 20
          color: "#fff4e0"
      - id: cam
        "y": 2.5
        posZ: 5
        rotX: -0.4
        camera:
          fov: 50
          current: true
`

func TestBuiltSceneLightsRoutesAreaLightWithWorldScale(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: rig
        scaleX: 2
        scaleY: 3
        children:
          - id: softbox
            "y": 2
            rotX: -1.5708
            scaleX: 1.5
            scaleY: 0.5
            light:
              kind: area
              size: [2, 1]
              intensity: 20
              range: 15
              color: "#fff4e0"
              lightMask: 5
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !built.HasSceneLighting() {
		t.Fatal("HasSceneLighting() = false for scene with area light")
	}

	// Area lights must never enter LightRig or ShadowLights.
	rigOnly := built.LightRig()
	if len(rigOnly.Directional) != 0 || len(rigOnly.Point) != 0 || len(rigOnly.Spot) != 0 {
		t.Fatalf("LightRig unexpectedly included area light: %+v", rigOnly)
	}
	sd, sp, ss := built.ShadowLights()
	if sd != nil || sp != nil || ss != nil {
		t.Fatalf("ShadowLights unexpectedly returned a light for area light")
	}

	rig, local := built.SceneLights()
	if len(rig.Directional) != 0 || len(rig.Point) != 0 || len(rig.Spot) != 0 {
		t.Fatalf("SceneLights rig unexpectedly non-empty: %+v", rig)
	}
	if len(local) != 1 {
		t.Fatalf("SceneLights local count = %d, want 1", len(local))
	}
	cl := local[0]
	if cl.Kind != render3d.ClusterLightArea {
		t.Fatalf("Kind = %v, want ClusterLightArea", cl.Kind)
	}
	// World scale: X = 2 * 1.5 = 3 -> width = 2 * 3 = 6 -> halfWidth = 3.
	// Y = 3 * 0.5 = 1.5 -> height = 1 * 1.5 = 1.5 -> halfHeight = 0.75.
	if !(math.Abs(float64(cl.HalfWidth-3.0)) <= 1e-4) || !(math.Abs(float64(cl.HalfHeight-0.75)) <= 1e-4) {
		t.Fatalf("half extents = (%v, %v), want (3, 0.75)", cl.HalfWidth, cl.HalfHeight)
	}
	if !cl.Direction.ApproxEqual(math3d.Vec3{Y: -1}, 1e-3) {
		t.Fatalf("Direction = %v, want (0, -1, 0)", cl.Direction)
	}
	if !cl.Right.ApproxEqual(math3d.Vec3{X: 1}, 1e-3) {
		t.Fatalf("Right = %v, want (1, 0, 0)", cl.Right)
	}
	if cl.Intensity != 20 || cl.Range != 15 || cl.LightMask != 5 {
		t.Fatalf("light params = (intensity=%v range=%v mask=%d), want (20, 15, 5)", cl.Intensity, cl.Range, cl.LightMask)
	}

	// Verify blackbody temperature tints area light linear color.
	tempDoc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: warm_panel
        "y": 2
        rotX: -1.5708
        light:
          kind: area
          size: [2, 1]
          color: "#ffffff"
          temperature: 2700
          intensity: 10
`))
	if err != nil {
		t.Fatalf("Parse tempDoc: %v", err)
	}
	tempBuilt, err := scenemodel.Build(tempDoc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build tempDoc: %v", err)
	}
	_, tempLocal := tempBuilt.SceneLights()
	if len(tempLocal) != 1 {
		t.Fatalf("tempLocal count = %d, want 1", len(tempLocal))
	}
	wantTint := render3d.BlackbodyColor(2700)
	if !tempLocal[0].Color.ApproxEqual(wantTint, 1e-4) {
		t.Fatalf("area light temperature color = %v, want %v", tempLocal[0].Color, wantTint)
	}
}

func TestAreaLightReproGoldenFullAndNoGPUCompute(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(areaLightReproSceneYAML))
	if err != nil {
		t.Fatalf("Parse repro: %v", err)
	}

	const (
		viewW = 160
		viewH = 120
	)

	profiles := []struct {
		name        string
		opts        []nsgotest.Option
		wantCluster bool
		golden      string
	}{
		{name: "full", wantCluster: true, golden: "area_light_repro_full"},
		{name: "no-gpu-compute", opts: []nsgotest.Option{nsgotest.NoGPUCompute()}, wantCluster: false, golden: "area_light_repro_fallback"},
	}

	images := make(map[string]*image.RGBA, len(profiles))
	for _, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			world := scene3d.NewScene()
			built, err := scenemodel.Build(doc, world.Root(), nil)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			cam, ok := built.ActiveCamera(float32(viewW) / float32(viewH))
			if !ok {
				t.Fatal("ActiveCamera returned false")
			}

			var r *scenemodel.Renderer
			opts := append([]nsgotest.Option{nsgotest.Size(viewW, viewH), nsgotest.ManualFrames()}, prof.opts...)
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID:      "area-repro-view",
					Style:       core.Style{Width: core.Pt(viewW), Height: core.Pt(viewH)},
					DepthFormat: gpu.FormatDepth24Plus,
					OnReady: func(dev *gpu.Device) {
						var err error
						r, err = scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{
							Label:       "area-repro-" + prof.name,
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
							Label: "area-repro",
							ColorAttachments: []gpu.ColorAttachment{{
								LoadOp:     gpu.LoadClear,
								StoreOp:    gpu.StoreStore,
								ClearColor: r.ClearColor(core.RGB(0x0a0c12)),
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
			}, opts...)

			app.Advance(16 * time.Millisecond)

			sys := r.ClusteredLights()
			if sys == nil {
				t.Fatal("ClusteredLights() is nil")
			}
			if sys.IsClustered() != prof.wantCluster || sys.IsFallback() == prof.wantCluster {
				t.Fatalf("mode mismatch: IsClustered=%v IsFallback=%v, wantCluster=%v", sys.IsClustered(), sys.IsFallback(), prof.wantCluster)
			}
			stats := sys.LastStats()
			if stats.InputLights != 1 || stats.VisibleLights != 1 {
				t.Fatalf("stats = %+v, want 1 input and 1 visible area light", stats)
			}

			img, err := app.GPUReadPixels("id:area-repro-view")
			if err != nil {
				t.Fatalf("GPUReadPixels: %v", err)
			}
			images[prof.name] = img
			assertReference(t, gametest.GoldenPath("", prof.golden), img)

			// Verify the top of the sphere and the floor beside it are visibly lit by the warm softbox.
			px := func(p math3d.Vec3) (int, int) {
				clip := cam.ViewProj().MulVec4(p.Vec4(1))
				return int((clip.X/clip.W + 1) / 2 * viewW), int((1 - clip.Y/clip.W) / 2 * viewH)
			}
			bx, by := px(math3d.Vec3{X: 0, Y: 0.95, Z: 0.2})
			ballC := img.RGBAAt(bx, by)
			if ballC.R < 120 {
				t.Errorf("%s: ball top pixel (%d,%d) = %v, want bright highlight", prof.name, bx, by, ballC)
			}
			fx, fy := px(math3d.Vec3{X: 1.4, Y: 0, Z: 0.5})
			floorC := img.RGBAAt(fx, fy)
			if floorC.R < 40 || floorC.R <= floorC.B {
				t.Errorf("%s: floor pixel (%d,%d) = %v, want warm lit surface", prof.name, fx, fy, floorC)
			}
		})
	}

	// Both storage-buffer and 16-light uniform fallback paths must agree on this 1-light scene.
	if fullImg, fbImg := images["full"], images["no-gpu-compute"]; fullImg != nil && fbImg != nil {
		for y := range viewH {
			for x := range viewW {
				a, b := fullImg.RGBAAt(x, y), fbImg.RGBAAt(x, y)
				if a != b {
					t.Fatalf("full vs fallback pixel mismatch at (%d,%d): full=%v fallback=%v", x, y, a, b)
				}
			}
		}
	}
}

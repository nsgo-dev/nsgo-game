package scenemodel_test

import (
	"bytes"
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestLightFade(t *testing.T) {
	nan := float32(math.NaN())
	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))

	for _, tc := range []struct {
		name       string
		fade       sceneformat.FadeSettings
		distance   float32
		wantLight  float32
		wantShadow float32
	}{
		{"off", sceneformat.FadeSettings{}, 100, 1, 1},
		{"off-inf-distance", sceneformat.FadeSettings{}, posInf, 1, 1},
		{"before", sceneformat.FadeSettings{Begin: 10, Length: 10}, 5, 1, 1},
		{"at-begin", sceneformat.FadeSettings{Begin: 10, Length: 10}, 10, 1, 1},
		{"midpoint", sceneformat.FadeSettings{Begin: 10, Length: 10}, 15, 0.5, 0.5},
		{"after", sceneformat.FadeSettings{Begin: 10, Length: 10}, 20, 0, 0},
		{"past-end", sceneformat.FadeSettings{Begin: 10, Length: 10}, 35, 0, 0},
		{"hard-cut-before", sceneformat.FadeSettings{Begin: 10}, 9.9, 1, 1},
		{"hard-cut-at", sceneformat.FadeSettings{Begin: 10}, 10, 0, 0},
		{"hard-cut-after", sceneformat.FadeSettings{Begin: 10}, 15, 0, 0},
		{"begin-zero-with-length", sceneformat.FadeSettings{Length: 10}, 5, 0.5, 0.5},
		{"shadow-start-earlier", sceneformat.FadeSettings{Begin: 10, Length: 10, Shadow: 5}, 10, 1, 0.5},
		{"shadow-faded-before-light", sceneformat.FadeSettings{Begin: 20, Length: 5, Shadow: 5}, 12, 1, 0},
		{"shadow-clamped-to-light", sceneformat.FadeSettings{Begin: 10, Length: 10, Shadow: 20}, 15, 0.5, 0.5},
		{"shadow-clamped-at-light-end", sceneformat.FadeSettings{Begin: 10, Length: 10, Shadow: 25}, 20, 0, 0},
		{"shadow-only-hard-cut", sceneformat.FadeSettings{Shadow: 10}, 10, 1, 0},
		{"negative-distance", sceneformat.FadeSettings{Begin: 10, Length: 4}, -5, 1, 1},
		{"nan-distance", sceneformat.FadeSettings{Begin: 10, Length: 4}, nan, 1, 1},
		{"neg-inf-distance", sceneformat.FadeSettings{Begin: 10, Length: 4}, negInf, 1, 1},
		{"pos-inf-distance", sceneformat.FadeSettings{Begin: 10, Length: 4}, posInf, 0, 0},
		{"sanitized-params", sceneformat.FadeSettings{Begin: nan, Length: -2, Shadow: posInf}, 5, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			light, shadow := scenemodel.LightFade(tc.fade, tc.distance)
			if math.IsNaN(float64(light)) || math.IsNaN(float64(shadow)) {
				t.Fatalf("LightFade(%+v, %v) returned NaN: (%v, %v)", tc.fade, tc.distance, light, shadow)
			}
			if !(math.Abs(float64(light-tc.wantLight)) <= 1e-6) || !(math.Abs(float64(shadow-tc.wantShadow)) <= 1e-6) {
				t.Fatalf("LightFade(%+v, %v) = (%v, %v), want (%v, %v)", tc.fade, tc.distance, light, shadow, tc.wantLight, tc.wantShadow)
			}
			if !(shadow <= light+1e-6) {
				t.Fatalf("shadow fade %v exceeds light fade %v", shadow, light)
			}
		})
	}
}

func TestLightFadeRigClusterAndShadowLights(t *testing.T) {
	// Active camera at (0, 0, 6).
	// lamp-near at (0, 0, 2): d = 4 (< begin 8) -> full intensity 4.
	// lamp-mid at (0, 0, -4): d = 10 (midpoint of 8..12) -> half intensity 2.
	// lamp-far at (0, 0, -12): d = 18 (>= 12) -> skipped from rig and clusters.
	// spot-shadow-faded at (0, 0, -6): d = 12, fade {begin: 30, length: 4, shadow: 5} -> light 1.0, shadow 0.0.
	// spot-shadow-active at (0, 0, 0): d = 6, no fade -> takes slot 0 and ShadowLights().
	const src = `version: 4
name: FadeRig
layers:
  - name: world
    objects:
      - id: cam
        posZ: 6
        camera:
          fov: 60
          current: true
      - id: sun
        rotX: -0.7
        light:
          kind: directional
          intensity: 3
          shadows: true
      - id: lamp-near
        posZ: 2
        light:
          kind: point
          intensity: 4
          range: 6
          fade: {begin: 8, length: 4}
      - id: lamp-mid
        posZ: -4
        light:
          kind: point
          intensity: 4
          range: 6
          fade: {begin: 8, length: 4}
      - id: lamp-far
        posZ: -12
        light:
          kind: point
          intensity: 4
          range: 6
          fade: {begin: 8, length: 4}
      - id: spot-shadow-faded
        posZ: -6
        rotX: -1.5708
        light:
          kind: spot
          intensity: 6
          range: 10
          outerCone: 40
          shadows: true
          fade: {begin: 30, length: 4, shadow: 5}
      - id: spot-shadow-active
        posZ: 0
        rotX: -1.5708
        light:
          kind: spot
          intensity: 5
          range: 10
          outerCone: 40
          shadows: true
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Mutating Fade on a directional light in Go must never fade it.
	for _, l := range built.Lights {
		if l.Object == "sun" {
			l.Doc.Fade = sceneformat.FadeSettings{Begin: 0.1, Length: 0.1}
		}
	}

	rig := built.LightRig()
	if len(rig.Directional) != 1 || rig.Directional[0].Intensity != 3 {
		t.Fatalf("LightRig().Directional = %+v, want 1 directional light at intensity 3", rig.Directional)
	}
	if len(rig.Point) != 2 {
		t.Fatalf("len(LightRig().Point) = %d, want 2 (lamp-far faded out)", len(rig.Point))
	}
	if !(math.Abs(float64(rig.Point[0].Intensity-4)) <= 1e-5) || !(math.Abs(float64(rig.Point[1].Intensity-2)) <= 1e-5) {
		t.Fatalf("LightRig().Point intensities = (%v, %v), want (4, 2)", rig.Point[0].Intensity, rig.Point[1].Intensity)
	}
	if len(rig.Spot) != 2 || rig.Spot[0].Position.Z != 0 || rig.Spot[1].Position.Z != -6 {
		t.Fatalf("LightRig().Spot order = %+v, want active shadow caster (Z=0) in slot 0 and shadow-faded spot (Z=-6) in slot 1", rig.Spot)
	}

	// LightRigNear from (0, 0, -12) makes lamp-far full (d=0), lamp-mid full (d=8), and lamp-near faded out (d=14).
	rigFar := built.LightRigNear(math3d.Vec3{Z: -12})
	if len(rigFar.Point) != 2 {
		t.Fatalf("len(LightRigNear(0,0,-12).Point) = %d, want 2 (lamp-near faded out)", len(rigFar.Point))
	}
	if rigFar.Point[0].Position.Z != -4 || rigFar.Point[1].Position.Z != -12 {
		t.Fatalf("LightRigNear(0,0,-12).Point positions Z = (%v, %v), want (-4, -12)", rigFar.Point[0].Position.Z, rigFar.Point[1].Position.Z)
	}

	// SceneLights uses the active 3D camera at (0, 0, 6):
	// rig.Spot[0] must be spot-shadow-active (Z=0), while lamp-near, lamp-mid and spot-shadow-faded live in local clusters.
	sRig, local := built.SceneLights()
	if len(sRig.Point) != 0 {
		t.Fatalf("len(SceneLights().rig.Point) = %d, want 0", len(sRig.Point))
	}
	if len(sRig.Spot) != 1 || sRig.Spot[0].Position.Z != 0 {
		t.Fatalf("SceneLights().rig.Spot = %+v, want spot-shadow-active at Z=0", sRig.Spot)
	}
	if len(local) != 3 {
		t.Fatalf("len(SceneLights().local) = %d, want 3 (lamp-near, lamp-mid, spot-shadow-faded; lamp-far dropped)", len(local))
	}
	if !(math.Abs(float64(local[0].Intensity-4)) <= 1e-5) || !(math.Abs(float64(local[1].Intensity-2)) <= 1e-5) {
		t.Fatalf("SceneLights() point cluster intensities = (%v, %v), want (4, 2)", local[0].Intensity, local[1].Intensity)
	}

	// ShadowLights uses the active 3D camera and picks spot-shadow-active (matching rig.Spot[0]).
	dirS, ptS, spotS := built.ShadowLights()
	if dirS == nil || ptS != nil || spotS == nil || spotS.Position.Z != 0 {
		t.Fatalf("ShadowLights() = (dir=%v, pt=%v, spot=%+v), want dir active, pt nil, spot at Z=0", dirS != nil, ptS != nil, spotS)
	}

	// Lights without fade produce identical rigs to a zero-fade baseline regardless of camera position.
	const noFadeSrc = `version: 4
name: NoFadeBaseline
layers:
  - name: world
    objects:
      - id: p1
        posZ: 2
        light: {kind: point, intensity: 4, range: 6}
      - id: p2
        posZ: -20
        light: {kind: point, intensity: 4, range: 6}
`
	nfDoc, err := sceneformat.Parse([]byte(noFadeSrc))
	if err != nil {
		t.Fatalf("Parse noFade: %v", err)
	}
	nfBuilt, err := scenemodel.Build(nfDoc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build noFade: %v", err)
	}
	a := nfBuilt.LightRigNear(math3d.Vec3{Z: 0})
	b := nfBuilt.LightRigNear(math3d.Vec3{Z: 100})
	if len(a.Point) != len(b.Point) || a.Point[0] != b.Point[0] || a.Point[1] != b.Point[1] {
		t.Fatalf("lights without fade changed with camera position: %+v vs %+v", a.Point, b.Point)
	}
}

const lightFadeReproScene = `version: 4
name: FadeRow
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 40
        scaleZ: 40
        mesh: plane
      - id: box
        "y": 0.5
        posZ: -6
        mesh: box
      - id: cam
        "y": 2
        posZ: 6
        camera:
          fov: 60
          current: true
      - id: lamp-near
        "y": 1
        posZ: 2
        light:
          kind: point
          color: "#ffcc88"
          intensity: 4
          range: 6
          fade: {begin: 8, length: 4}
      - id: lamp-mid
        "y": 1
        posZ: -4
        light:
          kind: point
          color: "#ffcc88"
          intensity: 4
          range: 6
          fade: {begin: 8, length: 4}
      - id: lamp-far
        "y": 1
        posZ: -12
        light:
          kind: point
          color: "#ffcc88"
          intensity: 4
          range: 6
          fade: {begin: 8, length: 4}
      - id: spot
        "y": 4
        posZ: -6
        rotX: -1.5708
        light:
          kind: spot
          intensity: 6
          range: 10
          outerCone: 40
          shadows: true
          fade: {begin: 30, length: 5, shadow: 10}
`

func stripFadeLines(src string) string {
	var out []string
	for _, line := range strings.Split(src, "\n") {
		if strings.Contains(line, "fade:") {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func removeLampFar(src string) string {
	start := strings.Index(src, "      - id: lamp-far\n")
	end := strings.Index(src, "      - id: spot\n")
	if start < 0 || end <= start {
		return src
	}
	return src[:start] + src[end:]
}

func renderFadeSceneProfile(t *testing.T, src string, w, h int, camOverride func(*scene3d.Camera), extraOpts ...nsgotest.Option) (*image.RGBA, *scene3d.Camera) {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	world := scene3d.NewScene()
	built, err := scenemodel.Build(doc, world.Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("ActiveCamera returned false")
	}
	if camOverride != nil {
		camOverride(cam)
	}
	var r *scenemodel.Renderer
	opts := append([]nsgotest.Option{nsgotest.Size(core.Points(w), core.Points(h)), nsgotest.ManualFrames()}, extraOpts...)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID:      "fade-view",
			Style:       core.Style{Width: core.Pt(core.Points(w)), Height: core.Pt(core.Points(h))},
			DepthFormat: gpu.FormatDepth24Plus,
			OnReady: func(dev *gpu.Device) {
				var err error
				r, err = scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{
					Label:       "fade-repro",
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
					Label: "fade-repro",
					ColorAttachments: []gpu.ColorAttachment{{
						LoadOp:     gpu.LoadClear,
						StoreOp:    gpu.StoreStore,
						ClearColor: core.RGB(0x000000),
					}},
					DepthStencil: &gpu.DepthStencilAttachment{
						DepthLoadOp:  gpu.LoadClear,
						DepthStoreOp: gpu.StoreDiscard,
						ClearDepth:   1,
					},
				})
				r.Draw(pass)
				pass.End()
				frame.Submit()
			},
		})
	}, opts...)
	app.Advance(16 * time.Millisecond)
	img, err := app.GPUReadPixels("id:fade-view")
	if err != nil {
		t.Fatalf("GPUReadPixels: %v", err)
	}
	return img, cam
}

func projectWorldToPixel(cam *scene3d.Camera, w, h int, p math3d.Vec3) (int, int, bool) {
	screen, _, vis := cam.WorldToScreen(p, float32(w), float32(h))
	if !vis {
		return 0, 0, false
	}
	px := int(math.Round(float64(screen.X)))
	py := int(math.Round(float64(screen.Y)))
	return px, py, px >= 0 && px < w && py >= 0 && py < h
}

func avgLumaPatch(img *image.RGBA, cx, cy, radius int) float64 {
	b := img.Bounds()
	var sum float64
	var n int
	for y := max(b.Min.Y, cy-radius); y <= min(b.Max.Y-1, cy+radius); y++ {
		for x := max(b.Min.X, cx-radius); x <= min(b.Max.X-1, cx+radius); x++ {
			c := img.RGBAAt(x, y)
			sum += 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

func TestLightFadeReproFullAndNoGPUCompute(t *testing.T) {
	const (
		viewW = 160
		viewH = 120
	)
	noFadeSrc := stripFadeLines(lightFadeReproScene)
	withoutFarSrc := removeLampFar(lightFadeReproScene)

	// Render repro scene with and without fade on both full and NoGPUCompute profiles.
	var fullFaded *image.RGBA
	for _, prof := range []struct {
		name string
		opts []nsgotest.Option
	}{
		{"full", nil},
		{"no-gpu-compute", []nsgotest.Option{nsgotest.NoGPUCompute()}},
	} {
		t.Run(prof.name, func(t *testing.T) {
			faded, cam := renderFadeSceneProfile(t, lightFadeReproScene, viewW, viewH, nil, prof.opts...)
			fadedAgain, _ := renderFadeSceneProfile(t, lightFadeReproScene, viewW, viewH, nil, prof.opts...)
			if !bytes.Equal(faded.Pix, fadedAgain.Pix) {
				t.Fatalf("%s: repeated renders are not deterministic", prof.name)
			}
			unfaded, _ := renderFadeSceneProfile(t, noFadeSrc, viewW, viewH, nil, prof.opts...)
			withoutFar, _ := renderFadeSceneProfile(t, withoutFarSrc, viewW, viewH, nil, prof.opts...)

			if prof.name == "full" {
				fullFaded = faded
			} else if fullFaded != nil {
				var maxDiff int
				for i := range faded.Pix {
					d := int(faded.Pix[i]) - int(fullFaded.Pix[i])
					if d < 0 {
						d = -d
					}
					if d > maxDiff {
						maxDiff = d
					}
				}
				if maxDiff > 2 {
					t.Fatalf("full vs NoGPUCompute max channel diff = %d, want <= 2", maxDiff)
				}
			}

			// Floor patches directly beneath lamp-near (Z=2), lamp-mid (Z=-4), and lamp-far (Z=-12), offset slightly in X to avoid the box silhouette.
			nearX, nearY, ok := projectWorldToPixel(cam, viewW, viewH, math3d.Vec3{X: 0.8, Y: 0, Z: 2})
			if !ok {
				t.Fatal("lamp-near floor sample out of frame")
			}
			midX, midY, ok := projectWorldToPixel(cam, viewW, viewH, math3d.Vec3{X: 1.5, Y: 0, Z: -4})
			if !ok {
				t.Fatal("lamp-mid floor sample out of frame")
			}
			farX, farY, ok := projectWorldToPixel(cam, viewW, viewH, math3d.Vec3{X: 2.0, Y: 0, Z: -12})
			if !ok {
				t.Fatal("lamp-far floor sample out of frame")
			}

			nearFaded := avgLumaPatch(faded, nearX, nearY, 2)
			nearUnfaded := avgLumaPatch(unfaded, nearX, nearY, 2)
			if !(math.Abs(nearFaded-nearUnfaded) <= 3) {
				t.Fatalf("lamp-near luma faded=%.1f unfaded=%.1f, want unchanged within 3", nearFaded, nearUnfaded)
			}

			midFaded := avgLumaPatch(faded, midX, midY, 2)
			midUnfaded := avgLumaPatch(unfaded, midX, midY, 2)
			if !(midFaded < midUnfaded-12) {
				t.Fatalf("lamp-mid luma faded=%.1f unfaded=%.1f, want visibly dimmer with fade", midFaded, midUnfaded)
			}
			if !(midFaded >= 10) {
				t.Fatalf("lamp-mid luma faded=%.1f, want still visibly lit at midpoint", midFaded)
			}

			farFaded := avgLumaPatch(faded, farX, farY, 2)
			farUnfaded := avgLumaPatch(unfaded, farX, farY, 2)
			farRemoved := avgLumaPatch(withoutFar, farX, farY, 2)
			if !(farUnfaded >= farRemoved+15) {
				t.Fatalf("lamp-far unfaded luma=%.1f removed=%.1f, want visibly lit without fade", farUnfaded, farRemoved)
			}
			if !(math.Abs(farFaded-farRemoved) <= 1) {
				t.Fatalf("lamp-far faded luma=%.1f removed=%.1f, want lamp-far completely faded out", farFaded, farRemoved)
			}
		})
	}

	// Verify spot shadow lightening from fade.shadow on a dedicated view looking straight at the shadow under a floating box.
	// Camera at (0, 2, 6), spot at (0, 4, -6) -> d = sqrt(4+144) = 12.166, fade {begin: 30, length: 5, shadow: 10} -> shadowFade ~0.60.
	const spotShadowFadeScene = `version: 4
name: SpotShadowFade
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 40
        scaleZ: 40
        mesh: plane
      - id: blocker
        "y": 1.6
        posZ: -6
        mesh: box
      - id: cam
        "y": 2
        posZ: 6
        camera:
          fov: 45
          current: true
      - id: spot
        "y": 4
        posZ: -6
        rotX: -1.5708
        light:
          kind: spot
          intensity: 12
          range: 12
          outerCone: 45
          shadows: true
          fade: {begin: 30, length: 5, shadow: 10}
`
	spotNoFade := stripFadeLines(spotShadowFadeScene)
	lookShadow := func(cam *scene3d.Camera) {
		cam.LookAt(math3d.Vec3{Y: 0, Z: -6}, math3d.Vec3Up())
	}
	for _, prof := range []struct {
		name string
		opts []nsgotest.Option
	}{
		{"spot-shadow-full", nil},
		{"spot-shadow-no-gpu-compute", []nsgotest.Option{nsgotest.NoGPUCompute()}},
	} {
		t.Run(prof.name, func(t *testing.T) {
			faded, cam := renderFadeSceneProfile(t, spotShadowFadeScene, viewW, viewH, lookShadow, prof.opts...)
			unfaded, _ := renderFadeSceneProfile(t, spotNoFade, viewW, viewH, lookShadow, prof.opts...)
			sx, sy, ok := projectWorldToPixel(cam, viewW, viewH, math3d.Vec3{X: 0, Y: 0, Z: -6})
			if !ok {
				t.Fatal("shadow sample out of frame")
			}
			lumaFaded := avgLumaPatch(faded, sx, sy, 2)
			lumaUnfaded := avgLumaPatch(unfaded, sx, sy, 2)
			if !(lumaFaded > lumaUnfaded+15) {
				t.Fatalf("spot shadow under blocker: faded=%.1f unfaded=%.1f, want faded shadow visibly lighter", lumaFaded, lumaUnfaded)
			}
		})
	}
}

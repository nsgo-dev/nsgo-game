package scenemodel_test

import (
	"errors"
	"image"
	"image/color"
	"io/fs"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/quality"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// makeWindowCookie builds a 32x32 window-mullion cookie: 4 bright panes separated by a dark central cross and dark outer border.
func makeWindowCookie(pane color.NRGBA) *image.NRGBA {
	const n = 32
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			border := x < 3 || x >= n-3 || y < 3 || y >= n-3
			mullion := (x >= n/2-2 && x < n/2+2) || (y >= n/2-2 && y < n/2+2)
			if border || mullion {
				img.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 255})
			} else {
				img.SetNRGBA(x, y, pane)
			}
		}
	}
	return img
}

// makeCheckerCookie builds a 32x32 4x4 checkerboard cookie.
func makeCheckerCookie(hi, lo color.NRGBA) *image.NRGBA {
	const n = 32
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			if ((x/8)+(y/8))%2 == 0 {
				img.SetNRGBA(x, y, hi)
			} else {
				img.SetNRGBA(x, y, lo)
			}
		}
	}
	return img
}

func renderProjectorSceneProfile(t *testing.T, built *scenemodel.Built, w, h int, cam *scene3d.Camera, opts ...nsgotest.Option) (*image.RGBA, bool) {
	t.Helper()
	var (
		r           *scenemodel.Renderer
		initErr     error
		isClustered bool
		drew        bool
	)
	appOpts := append([]nsgotest.Option{nsgotest.Size(core.Points(w), core.Points(h)), nsgotest.ManualFrames()}, opts...)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID:      "projector-view",
			Style:       core.Style{Width: core.Pt(core.Points(w)), Height: core.Pt(core.Points(h))},
			DepthFormat: gpu.FormatDepth24Plus,
			OnReady: func(dev *gpu.Device) {
				r, initErr = scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{
					Label:          "projector-test",
					DepthFormat:    gpu.FormatDepth24Plus,
					CookieTileSize: 64,
				})
				if r != nil {
					isClustered = r.ClusteredLights().IsClustered()
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				if r == nil {
					return
				}
				fw, fh := frame.Size()
				r.SetViewport(float32(fw), float32(fh))
				if _, err := r.PrepareScene(cam); err != nil {
					t.Errorf("PrepareScene: %v", err)
					return
				}
				r.RecordShadows(frame)
				pass := frame.BeginRenderPass(gpu.RenderPassDesc{
					ColorAttachments: []gpu.ColorAttachment{{
						LoadOp:     gpu.LoadClear,
						StoreOp:    gpu.StoreStore,
						ClearColor: r.ClearColor(core.RGB(0x080a10)),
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
				drew = true
			},
		})
	}, appOpts...)
	app.Advance(16 * time.Millisecond)
	if initErr != nil {
		t.Fatalf("NewRenderer: %v", initErr)
	}
	if !drew {
		t.Fatal("gpu.View did not draw")
	}
	shot, err := app.GPUReadPixels("id:projector-view")
	if err != nil {
		t.Fatalf("GPUReadPixels: %v", err)
	}
	return shot, isClustered
}

// spotProjectorReproYAML matches issue #3233's repro scene.
const spotProjectorReproYAML = `version: 4
name: Cookie
layers:
  - name: world
    objects:
      - id: floor
        scaleX: 8
        scaleZ: 8
        mesh: plane
      - id: spot
        "y": 4
        rotX: -1.5707964
        light:
          kind: spot
          color: '#ffffff'
          intensity: 14
          range: 12
          outerCone: 35
          projector: textures/window.png
      - id: cam
        "y": 6
        posZ: 6
        rotX: -0.8
        camera:
          projection: perspective
          fov: 50
          current: true
`

// TestSpotProjectorCookieGoldenRender draws issue #3233's repro scene (a spot light projecting a window cookie onto a plane) on both Full and NoGPUCompute profiles and compares against testdata/golden/spot_projector_cookie.png.
func TestSpotProjectorCookieGoldenRender(t *testing.T) {
	fsys := fstest.MapFS{
		"textures/window.png": {Data: encodePNG(t, makeWindowCookie(color.NRGBA{R: 255, G: 245, B: 220, A: 255}))},
	}
	doc, err := sceneformat.Parse([]byte(spotProjectorReproYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Lights) != 1 || built.Lights[0].Projector == nil {
		t.Fatalf("expected built.Lights[0].Projector to be populated")
	}

	const w, h = 160, 120
	cam, ok := built.ActiveCamera(float32(w) / h)
	if !ok {
		t.Fatal("no active camera")
	}

	for _, tc := range []struct {
		name string
		opts []nsgotest.Option
	}{
		{"full", nil},
		{"no-gpu-compute", []nsgotest.Option{nsgotest.NoGPUCompute()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img, _ := renderProjectorSceneProfile(t, built, w, h, cam, tc.opts...)
			assertReference(t, gametest.GoldenPath("", "spot_projector_cookie"), img)

			// Verify the window mullion directly below the spot light at (0, 0, 0) is dark while the 4 surrounding panes are bright.
			px := func(p math3d.Vec3) color.RGBA {
				clip := cam.ViewProj().MulVec4(p.Vec4(1))
				x := int((clip.X/clip.W + 1) * 0.5 * w)
				y := int((1 - clip.Y/clip.W) * 0.5 * h)
				return img.RGBAAt(x, y)
			}
			center := px(math3d.Vec3{X: 0, Y: 0, Z: 0})
			pane := px(math3d.Vec3{X: 0.9, Y: 0, Z: 0.9})
			if center.R > 40 {
				t.Errorf("mullion center pixel = %v, want dark (< 40)", center)
			}
			if pane.R < 100 {
				t.Errorf("window pane pixel = %v, want bright (>= 100)", pane)
			}
		})
	}
}

const spotProjectorShadowCookieYAML = `version: 4
name: ShadowCookie
layers:
  - name: world
    objects:
      - id: floor
        scaleX: 8
        scaleZ: 8
        mesh: plane
      - id: blocker
        x: 0.7
        "y": 1.6
        posZ: 0.7
        scaleX: 0.8
        scaleY: 0.8
        scaleZ: 0.8
        mesh: box
      - id: spot
        "y": 4.5
        rotX: -1.5707964
        light:
          kind: spot
          color: '#ffffff'
          intensity: 18
          range: 14
          outerCone: 38
          shadows: true
          projector: textures/checker.png
      - id: cam
        "y": 6.5
        posZ: 5.5
        rotX: -0.85
        camera:
          projection: perspective
          fov: 50
          current: true
`

// TestSpotProjectorShadowAndCookieGoldenRender draws a shadowed spot light carrying both a shadow caster and a checker cookie texture and compares against testdata/golden/spot_projector_shadow_cookie.png.
func TestSpotProjectorShadowAndCookieGoldenRender(t *testing.T) {
	fsys := fstest.MapFS{
		"textures/checker.png": {Data: encodePNG(t, makeCheckerCookie(color.NRGBA{R: 255, G: 230, B: 180, A: 255}, color.NRGBA{R: 10, G: 10, B: 10, A: 255}))},
	}
	doc, err := sceneformat.Parse([]byte(spotProjectorShadowCookieYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	const w, h = 160, 120
	cam, ok := built.ActiveCamera(float32(w) / h)
	if !ok {
		t.Fatal("no active camera")
	}

	for _, tc := range []struct {
		name string
		opts []nsgotest.Option
	}{
		{"full", nil},
		{"no-gpu-compute", []nsgotest.Option{nsgotest.NoGPUCompute()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img, _ := renderProjectorSceneProfile(t, built, w, h, cam, tc.opts...)
			assertReference(t, gametest.GoldenPath("", "spot_projector_shadow_cookie"), img)

			// Verify both cookie contrast on the unshadowed side and shadow darkening behind the blocker.
			px := func(p math3d.Vec3) color.RGBA {
				clip := cam.ViewProj().MulVec4(p.Vec4(1))
				x := int((clip.X/clip.W + 1) * 0.5 * w)
				y := int((1 - clip.Y/clip.W) * 0.5 * h)
				return img.RGBAAt(x, y)
			}
			// Blocker at (0.7, 1.6, 0.7) projects its shadow radially outward around (1.1, 0, 1.1).
			shadowed := px(math3d.Vec3{X: 1.1, Y: 0, Z: 1.1})
			if shadowed.R > 35 {
				t.Errorf("shadowed ground pixel = %v, want dark (< 35)", shadowed)
			}
			// Scan the unshadowed negative-X side of the floor inside the cone for both bright and dark checker squares.
			var minBright, maxBright uint8 = 255, 0
			for _, p := range []math3d.Vec3{
				{X: -1.4, Z: -1.4}, {X: -0.5, Z: -1.4}, {X: -1.4, Z: -0.5}, {X: -0.5, Z: -0.5},
				{X: -1.4, Z: 0.5}, {X: -0.5, Z: 0.5},
			} {
				c := px(p)
				if c.R < minBright {
					minBright = c.R
				}
				if c.R > maxBright {
					maxBright = c.R
				}
			}
			if maxBright < 100 || int(maxBright)-int(minBright) < 60 {
				t.Errorf("unshadowed checker contrast too low: minR=%d maxR=%d", minBright, maxBright)
			}
		})
	}
}

const spotProjectorClusteredYAML = `version: 4
name: ClusteredCookies
layers:
  - name: world
    objects:
      - id: floor
        scaleX: 16
        scaleZ: 8
        mesh: plane
      - id: spot_left
        x: -4.2
        "y": 3.5
        rotX: -1.5707964
        light:
          kind: spot
          color: '#ffffff'
          intensity: 14
          range: 10
          innerCone: 20
          outerCone: 30
          projector: textures/red_checker.png
      - id: spot_mid
        x: 0
        "y": 3.5
        rotX: -1.5707964
        light:
          kind: spot
          color: '#ffffff'
          intensity: 14
          range: 10
          innerCone: 20
          outerCone: 30
          projector: textures/blue_window.png
      - id: spot_right
        x: 4.2
        "y": 3.5
        rotX: -1.5707964
        light:
          kind: spot
          color: '#ffffff'
          intensity: 14
          range: 10
          innerCone: 20
          outerCone: 30
      - id: cam
        "y": 7.5
        posZ: 5.5
        rotX: -0.95
        camera:
          projection: perspective
          fov: 55
          current: true
`

// TestSpotProjectorClusteredMultiCookieGoldenRender draws three unshadowed clustered spot lights (two with different cookies and one without) on both Full (storage-buffer clustered) and NoGPUCompute (uniform-buffer fallback) profiles and compares against testdata/golden/spot_projector_clustered.png.
func TestSpotProjectorClusteredMultiCookieGoldenRender(t *testing.T) {
	fsys := fstest.MapFS{
		"textures/red_checker.png": {Data: encodePNG(t, makeCheckerCookie(color.NRGBA{R: 255, G: 30, B: 30, A: 255}, color.NRGBA{R: 0, G: 0, B: 0, A: 255}))},
		"textures/blue_window.png": {Data: encodePNG(t, makeWindowCookie(color.NRGBA{R: 40, G: 140, B: 255, A: 255}))},
	}
	doc, err := sceneformat.Parse([]byte(spotProjectorClusteredYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	const w, h = 192, 108
	cam, ok := built.ActiveCamera(float32(w) / h)
	if !ok {
		t.Fatal("no active camera")
	}

	for _, tc := range []struct {
		name        string
		opts        []nsgotest.Option
		wantCluster bool
	}{
		{"full", nil, true},
		{"no-gpu-compute", []nsgotest.Option{nsgotest.NoGPUCompute()}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img, isClustered := renderProjectorSceneProfile(t, built, w, h, cam, tc.opts...)
			if isClustered != tc.wantCluster {
				t.Fatalf("IsClustered = %v, want %v", isClustered, tc.wantCluster)
			}
			assertReference(t, gametest.GoldenPath("", "spot_projector_clustered"), img)

			px := func(p math3d.Vec3) color.RGBA {
				clip := cam.ViewProj().MulVec4(p.Vec4(1))
				x := int((clip.X/clip.W + 1) * 0.5 * w)
				y := int((1 - clip.Y/clip.W) * 0.5 * h)
				return img.RGBAAt(x, y)
			}

			// Left spot (red checker): must have red-dominant bright squares and dark squares.
			var leftRedMax, leftBlueAtRedMax uint8
			for _, off := range [][2]float32{{-0.6, -0.6}, {0.6, -0.6}, {-0.6, 0.6}, {0.6, 0.6}} {
				c := px(math3d.Vec3{X: -4.2 + off[0], Z: off[1]})
				if c.R > leftRedMax {
					leftRedMax = c.R
					leftBlueAtRedMax = c.B
				}
			}
			if leftRedMax < 100 || leftRedMax <= leftBlueAtRedMax+60 {
				t.Errorf("left spot should project red cookie: maxR=%d B=%d", leftRedMax, leftBlueAtRedMax)
			}

			// Middle spot (blue window): center mullion is dark while pane is blue-dominant.
			midCenter := px(math3d.Vec3{X: 0, Z: 0})
			midPane := px(math3d.Vec3{X: 0.7, Z: 0.7})
			if midCenter.B > 40 {
				t.Errorf("middle spot window mullion = %v, want dark", midCenter)
			}
			if midPane.B < 100 || midPane.B <= midPane.R+60 {
				t.Errorf("middle spot window pane = %v, want blue-dominant", midPane)
			}

			// Right spot (no cookie): center directly under spot is bright neutral white.
			rightCenter := px(math3d.Vec3{X: 4.2, Z: 0})
			if rightCenter.R < 120 || rightCenter.G < 120 || rightCenter.B < 120 {
				t.Errorf("right unprojected spot center = %v, want bright white", rightCenter)
			}
		})
	}
}

func TestSpotProjectorBuildErrors(t *testing.T) {
	fsys := fstest.MapFS{
		"textures/corrupt.png": {Data: []byte("not a valid png image")},
	}
	assets := scenemodel.NewAssets(fsys)

	cases := []struct {
		name       string
		projector  string
		models     scenemodel.ModelResolver
		wantNotExt bool
	}{
		{"missing file", "textures/missing.png", assets, true},
		{"undecodable file", "textures/corrupt.png", assets, false},
		{"nil resolver", "textures/window.png", nil, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers: []sceneformat.LayerDoc{{
					Name: "world",
					Objects: []sceneformat.ObjectDoc{{
						ID: "lamp",
						Light: &sceneformat.LightDoc{
							Kind:      sceneformat.LightSpot,
							Projector: tc.projector,
						},
					}},
				}},
			}
			_, err := scenemodel.Build(doc, scene3d.NewScene().Root(), tc.models)
			if err == nil {
				t.Fatalf("Build succeeded, want error for %s", tc.name)
			}
			if !strings.Contains(err.Error(), "lamp") || !strings.Contains(err.Error(), "light.projector") {
				t.Errorf("Build error %q must name object %q and field %q", err.Error(), "lamp", "light.projector")
			}
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Build error = %v, want FieldError", err)
			}
			wantPath := []string{"layers", "0", "objects", "0", "light", "projector"}
			if !slices.Equal(fe.Path, wantPath) {
				t.Errorf("FieldError.Path = %v, want %v", fe.Path, wantPath)
			}
			if tc.wantNotExt && !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("missing projector error = %v, want errors.Is(..., fs.ErrNotExist)", err)
			}
		})
	}
}

func TestCookieTileSizeForQualityAndValidation(t *testing.T) {
	if got := scenemodel.CookieTileSizeForQuality(quality.DefaultPreset(quality.Low)); got != 128 {
		t.Errorf("Low CookieTileSizeForQuality = %d, want 128", got)
	}
	if got := scenemodel.CookieTileSizeForQuality(quality.DefaultPreset(quality.Medium)); got != 256 {
		t.Errorf("Medium CookieTileSizeForQuality = %d, want 256", got)
	}
	if got := scenemodel.CookieTileSizeForQuality(quality.DefaultPreset(quality.High)); got != 512 {
		t.Errorf("High CookieTileSizeForQuality = %d, want 512", got)
	}
	if got := scenemodel.CookieTileSizeForQuality(quality.Preset{}); got != render3d.DefaultCookieTileSize {
		t.Errorf("zero preset CookieTileSizeForQuality = %d, want %d", got, render3d.DefaultCookieTileSize)
	}

	doc, err := sceneformat.Parse([]byte("version: 4\nname: empty\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	defer sr.Close()
	for _, bad := range []uint32{8, 100, 2048} {
		if r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{CookieTileSize: bad}); err == nil {
			_ = r.Close()
			t.Errorf("NewRenderer(CookieTileSize=%d) succeeded, want error", bad)
		}
	}
}

func makeHalfSplitCookie() *image.NRGBA {
	const n = 32
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			if x >= n/2 {
				img.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
			} else {
				img.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 255})
			}
		}
	}
	return img
}

// TestSpotProjectorNodeRollAndVerticalSweep verifies issue #4450 end-to-end through scenemodel:
// 1. Built.LightRig, Built.SceneLights, and Built.ShadowLights populate SpotLight.Up / ClusterLight.Up from the light node's rotated local +Y axis.
// 2. Pitching a spot light from rotX = -1.42 through -pi/2 (crossing |dir.Y| = 0.99) keeps the right-half white cookie on world +X without flipping.
// 3. Rolling the spot light 90 degrees about its axis rotates the rendered cookie by 90 degrees in both clustered and shadowed paths.
func TestSpotProjectorNodeRollAndVerticalSweep(t *testing.T) {
	fsys := fstest.MapFS{
		"textures/half.png": {Data: encodePNG(t, makeHalfSplitCookie())},
	}
	const src = `version: 4
name: SpotCookieRoll
layers:
  - name: world
    objects:
      - id: floor
        scaleX: 10
        scaleZ: 10
        mesh: plane
      - id: spot
        "y": 2
        rotX: -1.5707964
        light:
          kind: spot
          color: '#ffffff'
          intensity: 12
          range: 12
          innerCone: 30
          outerCone: 60
          projector: textures/half.png
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	spotNode := built.Lights[0].Node

	// Check LightRig and SceneLights Up propagation across a vertical sweep from rotX = -1.4 to -pi/2.
	for _, rotX := range []float32{-1.4, -1.42, -1.43, -1.5, float32(-math.Pi / 2)} {
		q := math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, rotX)
		spotNode.Local.Rot = q
		wantUp := q.RotateVec3(math3d.Vec3Up())

		rig := built.LightRig()
		if len(rig.Spot) != 1 || !(rig.Spot[0].Up.Sub(wantUp).Len() <= 1e-5) {
			t.Fatalf("rotX=%v: LightRig.Spot[0].Up = %v, want %v", rotX, rig.Spot[0].Up, wantUp)
		}
		_, local := built.SceneLights()
		if len(local) != 1 || !(local[0].Up.Sub(wantUp).Len() <= 1e-5) {
			t.Fatalf("rotX=%v: SceneLights local[0].Up = %v, want %v", rotX, local[0].Up, wantUp)
		}
	}

	// Verify ShadowLights populates the same Up when shadows are enabled.
	built.Lights[0].Doc.Shadows = true
	spotNode.Local.Rot = math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, float32(-math.Pi/2))
	_, _, shadowSpot := built.ShadowLights()
	if shadowSpot == nil || !(shadowSpot.Up.Sub(math3d.Vec3{Z: -1}).Len() <= 1e-5) {
		t.Fatalf("ShadowLights spot Up = %v, want (0,0,-1)", shadowSpot)
	}

	// Render with a top-down orthographic camera for both shadowed (rig slot 0) and unshadowed (clustered) spot lights.
	const w, h = 64, 64
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 6}, 6, 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
	sampleWorld := func(img *image.RGBA, p math3d.Vec3) color.RGBA {
		clip := cam.ViewProj().MulVec4(p.Vec4(1))
		x := int(math.Floor(float64((clip.X/clip.W + 1) * 0.5 * w)))
		y := int(math.Floor(float64((1 - clip.Y/clip.W) * 0.5 * h)))
		return img.RGBAAt(x, y)
	}

	for _, tc := range []struct {
		name     string
		shadowed bool
		opts     []nsgotest.Option
	}{
		{"clustered-full", false, nil},
		{"clustered-no-gpu-compute", false, []nsgotest.Option{nsgotest.NoGPUCompute()}},
		{"shadowed-rig", true, nil},
	} {
		built.Lights[0].Doc.Shadows = tc.shadowed
		t.Run(tc.name, func(t *testing.T) {
			// 1) rotX = -1.42 (|dir.Y| < 0.99): right half of cookie lights world +X.
			spotNode.Local.Rot = math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, -1.42)
			imgTilt, _ := renderProjectorSceneProfile(t, built, w, h, cam, tc.opts...)
			dirTilt := spotNode.Local.Rot.RotateVec3(math3d.Vec3Forward())
			centerTilt := math3d.Vec3{Y: 2}.Add(dirTilt.Scale(-2 / dirTilt.Y))
			tiltPosX := sampleWorld(imgTilt, centerTilt.Add(math3d.Vec3{X: 0.6}))
			tiltNegX := sampleWorld(imgTilt, centerTilt.Add(math3d.Vec3{X: -0.6}))
			if tiltPosX.R < 140 || tiltNegX.R > 35 {
				t.Errorf("rotX=-1.42: +X=%v (want bright), -X=%v (want dark)", tiltPosX, tiltNegX)
			}

			// 2) rotX = -pi/2 (|dir.Y| = 1.0 > 0.99): right half MUST stay on world +X (no 180-deg flip).
			qDown := math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, float32(-math.Pi/2))
			spotNode.Local.Rot = qDown
			imgDown, _ := renderProjectorSceneProfile(t, built, w, h, cam, tc.opts...)
			downPosX := sampleWorld(imgDown, math3d.Vec3{X: 0.6})
			downNegX := sampleWorld(imgDown, math3d.Vec3{X: -0.6})
			if downPosX.R < 140 || downNegX.R > 35 {
				t.Errorf("rotX=-pi/2: +X=%v (want bright), -X=%v (want dark)", downPosX, downNegX)
			}

			// 3) Roll 90 degrees about the light's own axis (local +Z, which is world +Y when pointing down):
			// local +X rotates to local +Y = world -Z, so the lit half moves from +X to -Z.
			qRolled := qDown.Mul(math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, float32(math.Pi/2)))
			spotNode.Local.Rot = qRolled
			imgRoll, _ := renderProjectorSceneProfile(t, built, w, h, cam, tc.opts...)
			rollNegZ := sampleWorld(imgRoll, math3d.Vec3{Z: -0.6})
			rollPosZ := sampleWorld(imgRoll, math3d.Vec3{Z: 0.6})
			if rollNegZ.R < 140 || rollPosZ.R > 35 {
				t.Errorf("rolled +90 deg: -Z=%v (want bright), +Z=%v (want dark)", rollNegZ, rollPosZ)
			}
		})
	}
}

func TestSpotProjectorParentTransformUpOrthonormalAndFinite(t *testing.T) {
	const src = `version: 4
name: SpotParentScale
layers:
  - name: world
    objects:
      - id: rig_parent
        children:
          - id: spot
            "y": 3
            rotX: -1.5707964
            light:
              kind: spot
              color: '#ffffff'
              intensity: 10
              range: 12
              outerCone: 45
              shadows: true
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	parent := built.Lights[0].Node.Parent()
	if parent == nil {
		t.Fatal("missing rig_parent node")
	}

	checkAxes := func(t *testing.T, label string, dir, up math3d.Vec3) {
		t.Helper()
		for _, v := range []math3d.Vec3{dir, up} {
			if math.IsNaN(float64(v.X)) || math.IsNaN(float64(v.Y)) || math.IsNaN(float64(v.Z)) ||
				math.IsInf(float64(v.X), 0) || math.IsInf(float64(v.Y), 0) || math.IsInf(float64(v.Z), 0) {
				t.Fatalf("%s: non-finite axis dir=%v up=%v", label, dir, up)
			}
		}
		if !(math.Abs(float64(dir.Len()-1)) <= 1e-5) {
			t.Errorf("%s: |dir| = %v, want 1 (dir=%v)", label, dir.Len(), dir)
		}
		if !(math.Abs(float64(up.Len()-1)) <= 1e-5) {
			t.Errorf("%s: |up| = %v, want 1 (up=%v)", label, up.Len(), up)
		}
		if !(math.Abs(float64(dir.Dot(up))) <= 1e-5) {
			t.Errorf("%s: dir.Dot(up) = %v, want 0 (dir=%v, up=%v)", label, dir.Dot(up), dir, up)
		}
	}

	cases := []struct {
		name  string
		rot   math3d.Quat
		scale math3d.Vec3
	}{
		{"rotated", math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.7).Mul(math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.4)), math3d.Vec3One()},
		{"non-uniform-scale", math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.5), math3d.Vec3{X: 2, Y: 1, Z: 1}},
		{"mirrored-scale", math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.5), math3d.Vec3{X: -1, Y: 1, Z: 1}},
		{"zero-y-scale", math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.5), math3d.Vec3{X: 1, Y: 0, Z: 1}},
		{"zero-all-scale", math3d.QuatIdentity(), math3d.Vec3Zero()},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parent.Local.Rot = tc.rot
			parent.Local.Scale = tc.scale

			// Shadowed path: LightRig, SceneLights (rig.Spot), and ShadowLights.
			built.Lights[0].Doc.Shadows = true
			rig := built.LightRig()
			if len(rig.Spot) != 1 {
				t.Fatalf("LightRig len(Spot) = %d, want 1", len(rig.Spot))
			}
			checkAxes(t, "LightRig", rig.Spot[0].Direction, rig.Spot[0].Up)

			sRig, _ := built.SceneLights()
			if len(sRig.Spot) != 1 {
				t.Fatalf("SceneLights (shadowed) len(Spot) = %d, want 1", len(sRig.Spot))
			}
			checkAxes(t, "SceneLights.rig", sRig.Spot[0].Direction, sRig.Spot[0].Up)

			_, _, shSpot := built.ShadowLights()
			if shSpot == nil {
				t.Fatal("ShadowLights spot is nil")
			}
			checkAxes(t, "ShadowLights", shSpot.Direction, shSpot.Up)

			// Unshadowed clustered path: SceneLights local ClusterLight.
			built.Lights[0].Doc.Shadows = false
			_, local := built.SceneLights()
			if len(local) != 1 {
				t.Fatalf("SceneLights (unshadowed) len(local) = %d, want 1", len(local))
			}
			checkAxes(t, "SceneLights.local", local[0].Direction, local[0].Up)
		})
	}
}

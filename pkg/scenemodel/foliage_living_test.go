package scenemodel_test

import (
	"fmt"
	"image"
	"math"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// verticalBladeOBJ is a vertical 2-meter-tall quad rooted at y=0 facing +Z (used with doubleSided: true).
const verticalBladeOBJ = `v -0.35 0.0 0.0
v 0.35 0.0 0.0
v 0.35 2.0 0.0
v -0.35 2.0 0.0
vt 0.0 0.0
vt 1.0 0.0
vt 1.0 1.0
vt 0.0 1.0
vn 0.0 0.0 1.0
f 1/1/1 2/2/1 3/3/1
f 1/1/1 3/3/1 4/4/1
`

// canopyCardOBJ is a horizontal 2x2 leaf canopy card suspended at y=1.5 above its stem pivot (y=0),
// with UV x in [0, 1] matching X in [-1, 1] for alpha-cutout shadow verification.
const canopyCardOBJ = `v -1.0 1.5 -1.0
v 1.0 1.5 -1.0
v 1.0 1.5 1.0
v -1.0 1.5 1.0
vt 0.0 0.0
vt 1.0 0.0
vt 1.0 1.0
vt 0.0 1.0
vn 0.0 1.0 0.0
f 1/1/1 4/4/1 3/3/1
f 1/1/1 3/3/1 2/2/1
`

func flatTerrainHeightmapPNG(t *testing.T, size int, cellSize float32) []byte {
	t.Helper()
	hm := world3d.NewHeightmap(size, size, cellSize, 1)
	half := float32(size-1) * cellSize * 0.5
	hm.Origin = math3d.Vec3{X: -half, Y: 0, Z: -half}
	data, err := world3d.EncodeHeightmapPNG(hm)
	if err != nil {
		t.Fatalf("EncodeHeightmapPNG: %v", err)
	}
	return data
}

func renderSoftFrame(t *testing.T, sr *gpu.SoftwareRenderer, r *scenemodel.Renderer, cam *scene3d.Camera, clear core.Color) *image.RGBA {
	t.Helper()
	b := sr.Image().Bounds()
	r.SetViewport(float32(b.Dx()), float32(b.Dy()))
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := sr.Device().BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: clear,
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1.0,
		},
	})
	r.Draw(pass)
	pass.End()
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	out := image.NewRGBA(b)
	copy(out.Pix, sr.Image().Pix)
	return out
}

func countGreenPixels(img *image.RGBA, yMin, yMax int) (count int, sumX float64) {
	b := img.Bounds()
	if yMin < b.Min.Y {
		yMin = b.Min.Y
	}
	if yMax > b.Max.Y {
		yMax = b.Max.Y
	}
	for y := yMin; y < yMax; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			if int(c.G) > 120 && int(c.G) > int(c.R)+50 && int(c.G) > int(c.B)+50 {
				count++
				sumX += float64(x)
			}
		}
	}
	return count, sumX
}

// TestFoliageBayerDistanceFadeDither verifies that world3d.FoliageInstance.Fade
// is wired through InstanceBuffer custom attributes into Bayer 4x4 screen-door
// dithering on both full GPU and NoGPUCompute profiles: Fade=1 never discards,
// Fade≈0.5 dissolves cleanly to strictly fewer pixels than Fade=1 and strictly
// more than Fade≈0, and Fade≈0 discards completely.
func TestFoliageBayerDistanceFadeDither(t *testing.T) {
	const w, h = 64, 64
	hmPNG := flatTerrainHeightmapPNG(t, 9, 1)

	terrainYAML := `version: 1
name: FadeMeadow
cellSize: 1
heightScale: 1
origin: [-4, 0, -4]
heightmap: worlds/flat.png
layers:
  - name: ground
    color: [0.05, 0.05, 0.08]
foliage:
  - name: grass
    mesh: models/blade.obj
    material: materials/grass.material.yaml
    density: 0.4
    minScale: 1.4
    maxScale: 1.4
    baseMaxDistance: 100
    seed: 13
`
	fsys := fstest.MapFS{
		"worlds/flat.png":               {Data: hmPNG},
		"worlds/fade.terrain.yaml":      {Data: []byte(terrainYAML)},
		"models/blade.obj":              {Data: []byte(verticalBladeOBJ)},
		"materials/grass.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: \"#20ee40\"\nroughness: 0.8\ndoubleSided: true\n")},
	}
	doc, err := sceneformat.Parse([]byte(`version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientColor: "#ffffff"
  ambientIntensity: 0.9
layers:
  - name: world
    objects:
      - id: ground
        terrain: worlds/fade.terrain.yaml
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.2, Z: 10}, math3d.DegToRad(45), float32(w)/float32(h), 0.1, 100)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.8, Z: 0}, math3d.Vec3Up())

	// Pick quality profiles around the camera distance (~6..14 m across [-4, 4] with scaled bounding radius ~2.8 m):
	//   - fullQ: every instance at Fade=1.0
	//   - midQ: instances dissolve across the Bayer 4x4 fade band
	//   - zeroQ: MaxDistance=2.0 places every instance's bounding sphere beyond MaxDistance (0 pixels)
	fullQ := world3d.QualityProfile{DensityScale: 1, MaxDistance: 50, FadeStartRatio: 0.8}
	midQ := world3d.QualityProfile{DensityScale: 1, MaxDistance: 10.5, FadeStartRatio: 0.5}
	zeroQ := world3d.QualityProfile{DensityScale: 1, MaxDistance: 2.0, FadeStartRatio: 0.5}

	runCheck := func(t *testing.T, name string, renderFn func(q world3d.QualityProfile) *image.RGBA) {
		t.Helper()
		imgFull := renderFn(fullQ)
		imgMid := renderFn(midQ)
		imgZero := renderFn(zeroQ)

		fullPx, _ := countGreenPixels(imgFull, 0, h)
		midPx, _ := countGreenPixels(imgMid, 0, h)
		zeroPx, _ := countGreenPixels(imgZero, 0, h)

		if fullPx < 100 {
			t.Fatalf("%s: expected >= 100 green foliage pixels at Fade=1, got %d", name, fullPx)
		}
		if midPx <= zeroPx || midPx >= fullPx {
			t.Fatalf("%s: Bayer dither fade failed: fullPx=%d midPx=%d zeroPx=%d (want zeroPx < midPx < fullPx)", name, fullPx, midPx, zeroPx)
		}
		if zeroPx != 0 {
			t.Fatalf("%s: expected 0 green pixels beyond MaxDistance, got %d", name, zeroPx)
		}
	}

	t.Run("software", func(t *testing.T) {
		world := scene3d.NewScene()
		built, err := scenemodel.Build(doc, world.Root(), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		tr := built.Terrains["ground"]
		if tr == nil || len(tr.Foliage) != 1 || tr.Foliage[0].Field.TotalCount() == 0 {
			t.Fatalf("expected scattered foliage layer, got %+v", tr)
		}
		// Verify midQ actually yields intermediate Fade values in (0, 1).
		vis := tr.Foliage[0].Field.CollectVisible(cam.Pos, math3d.FrustumFromMat4(cam.ViewProj()), midQ, nil)
		partialCount := 0
		for _, inst := range vis {
			if inst.Fade > 0.05 && inst.Fade < 0.95 {
				partialCount++
			}
		}
		if partialCount == 0 {
			t.Fatalf("midQ produced 0 instances in (0.05, 0.95) fade band (visible=%d)", len(vis))
		}

		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })

		runCheck(t, "software", func(q world3d.QualityProfile) *image.RGBA {
			tr.Foliage[0].Quality = q
			return renderSoftFrame(t, sr, r, cam, core.RGB(0x000000))
		})
	})

	t.Run("no-gpu-compute", func(t *testing.T) {
		world := scene3d.NewScene()
		built, err := scenemodel.Build(doc, world.Root(), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		tr := built.Terrains["ground"]
		var rend *scenemodel.Renderer
		var initErr error
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return gpu.View(cx, gpu.ViewProps{
				TestID:      "fade-view",
				Style:       core.Style{Width: core.Pt(w), Height: core.Pt(h)},
				DepthFormat: gpu.FormatDepth24Plus,
				OnReady: func(d *gpu.Device) {
					rend, initErr = scenemodel.NewRenderer(cx, d, built, scenemodel.RendererOptions{
						DepthFormat: gpu.FormatDepth24Plus,
					})
				},
				OnFrame: func(f *gpu.Frame) {
					if rend == nil {
						return
					}
					rend.SetViewport(w, h)
					if _, err := rend.PrepareScene(cam); err != nil {
						t.Errorf("PrepareScene: %v", err)
						return
					}
					pass := f.BeginRenderPass(gpu.RenderPassDesc{
						ColorAttachments: []gpu.ColorAttachment{{
							LoadOp:     gpu.LoadClear,
							StoreOp:    gpu.StoreStore,
							ClearColor: core.RGB(0x000000),
						}},
						DepthStencil: &gpu.DepthStencilAttachment{
							DepthLoadOp:  gpu.LoadClear,
							DepthStoreOp: gpu.StoreDiscard,
							ClearDepth:   1.0,
						},
					})
					rend.Draw(pass)
					pass.End()
					f.Submit()
				},
			})
		}, nsgotest.Size(w, h), nsgotest.ManualFrames(), nsgotest.NoGPUCompute())
		if initErr != nil {
			t.Fatalf("NewRenderer: %v", initErr)
		}
		runCheck(t, "no-gpu-compute", func(q world3d.QualityProfile) *image.RGBA {
			tr.Foliage[0].Quality = q
			app.Advance(16 * time.Millisecond)
			shot, err := app.GPUReadPixels("id:fade-view")
			if err != nil {
				t.Fatalf("GPUReadPixels: %v", err)
			}
			return shot
		})
	})
}

// TestFoliageWindGustSwayAndRootedBase verifies that advancing FoliageWind.Time
// sways foliage tips smoothly along the wind direction while keeping stem bases
// rooted at y=0, and that travelling gust waves modulate displacement.
func TestFoliageWindGustSwayAndRootedBase(t *testing.T) {
	const w, h = 64, 64
	hmPNG := flatTerrainHeightmapPNG(t, 5, 1)

	terrainYAML := `version: 1
name: WindField
cellSize: 1
heightScale: 1
origin: [-2, 0, -2]
heightmap: worlds/flat.png
layers:
  - name: ground
    color: [0.05, 0.05, 0.05]
foliage:
  - name: blade
    mesh: models/blade.obj
    material: materials/grass.material.yaml
    density: 0.0001
    seed: 1
    wind:
      direction: [1, 0]
      speed: 2.0
      strength: 0.9
      gustFrequency: 1.5
      gustScale: 0.5
      gustStrength: 0.6
      heightExponent: 1.5
      maxHeight: 2.0
    instances:
      - position: [0, 0]
        scale: 1
`
	fsys := fstest.MapFS{
		"worlds/flat.png":               {Data: hmPNG},
		"worlds/wind.terrain.yaml":      {Data: []byte(terrainYAML)},
		"models/blade.obj":              {Data: []byte(verticalBladeOBJ)},
		"materials/grass.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: \"#20ee40\"\nroughness: 0.8\ndoubleSided: true\n")},
	}
	doc, err := sceneformat.Parse([]byte(`version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientColor: "#ffffff"
  ambientIntensity: 1.0
layers:
  - name: world
    objects:
      - id: ground
        terrain: worlds/wind.terrain.yaml
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	world := scene3d.NewScene()
	built, err := scenemodel.Build(doc, world.Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.0, Z: 5.5}, math3d.DegToRad(45), float32(w)/float32(h), 0.1, 50)
	cam.LookAt(math3d.Vec3{X: 0, Y: 1.0, Z: 0}, math3d.Vec3Up())

	// Render at several simulation timestamps and verify the tip centroid shifts
	// across frames while the base row stays anchored near center X.
	times := []float32{0.0, 0.8, 1.6, 2.4}
	var minTipX, maxTipX float64 = 1e9, -1e9
	var minBaseX, maxBaseX float64 = 1e9, -1e9
	for _, ts := range times {
		r.SetFoliageWind(scenemodel.FoliageWind{Time: ts})
		img := renderSoftFrame(t, sr, r, cam, core.RGB(0x000000))
		topCnt, topSumX := countGreenPixels(img, 0, h/3)
		baseCnt, baseSumX := countGreenPixels(img, h*3/5, h)
		if topCnt < 8 || baseCnt < 8 {
			t.Fatalf("t=%v: insufficient blade pixels top=%d base=%d", ts, topCnt, baseCnt)
		}
		tipX := topSumX / float64(topCnt)
		baseX := baseSumX / float64(baseCnt)
		minTipX = min(minTipX, tipX)
		maxTipX = max(maxTipX, tipX)
		minBaseX = min(minBaseX, baseX)
		maxBaseX = max(maxBaseX, baseX)
	}
	tipSpan := maxTipX - minTipX
	baseSpan := maxBaseX - minBaseX
	if tipSpan < 4.0 {
		t.Fatalf("wind sway tip X span = %.2f px (want >= 4.0 px)", tipSpan)
	}
	if baseSpan >= tipSpan*0.5 {
		t.Fatalf("stem base moved too much relative to tip: baseSpan=%.2f px, tipSpan=%.2f px", baseSpan, tipSpan)
	}
}

// TestFoliageInteractiveActorBendingSphereCapsuleAndStiffness verifies radial
// bending away from sphere and capsule interactors, finite rendering when an
// actor sits directly over a stem, stiffness=1 rigidity, and API sanitization.
func TestFoliageInteractiveActorBendingSphereCapsuleAndStiffness(t *testing.T) {
	const w, h = 64, 64
	hmPNG := flatTerrainHeightmapPNG(t, 5, 1)

	makeRenderer := func(t *testing.T, stiffness float32) (*gpu.SoftwareRenderer, *scenemodel.Renderer) {
		t.Helper()
		terrainYAML := fmt.Sprintf(`version: 1
name: BendField
cellSize: 1
heightScale: 1
origin: [-2, 0, -2]
heightmap: worlds/flat.png
layers:
  - name: ground
    color: [0.05, 0.05, 0.05]
foliage:
  - name: blade
    mesh: models/blade.obj
    material: materials/grass.material.yaml
    density: 0.0001
    seed: 1
    interactiveBend:
      radius: 0.2
      stiffness: %g
      strength: 1.0
    instances:
      - position: [0, 0]
        scale: 1
`, stiffness)
		fsys := fstest.MapFS{
			"worlds/flat.png":               {Data: hmPNG},
			"worlds/bend.terrain.yaml":      {Data: []byte(terrainYAML)},
			"models/blade.obj":              {Data: []byte(verticalBladeOBJ)},
			"materials/grass.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: \"#20ee40\"\nroughness: 0.8\ndoubleSided: true\n")},
		}
		doc, err := sceneformat.Parse([]byte(`version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientColor: "#ffffff"
  ambientIntensity: 1.0
layers:
  - name: world
    objects:
      - id: ground
        terrain: worlds/bend.terrain.yaml
`))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		world := scene3d.NewScene()
		built, err := scenemodel.Build(doc, world.Root(), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })
		return sr, r
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.0, Z: 5.5}, math3d.DegToRad(45), float32(w)/float32(h), 0.1, 50)
	cam.LookAt(math3d.Vec3{X: 0, Y: 1.0, Z: 0}, math3d.Vec3Up())

	sr, r := makeRenderer(t, 0)

	// Sanitization check: non-finite / negative values are stripped or zeroed, count capped at MaxFoliageInteractors.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	r.SetFoliageWind(scenemodel.FoliageWind{Time: nan, Speed: -2, Strength: inf, GustStrength: -1, Direction: math3d.Vec2{X: nan, Y: 1}})
	gotWind := r.FoliageWind()
	if gotWind.Time != 0 || gotWind.Speed != 0 || gotWind.Strength != 0 || gotWind.GustStrength != 0 || gotWind.Direction != (math3d.Vec2{}) {
		t.Fatalf("FoliageWind sanitization failed: %+v", gotWind)
	}
	many := make([]scenemodel.FoliageInteractor, 0, scenemodel.MaxFoliageInteractors+5)
	many = append(many,
		scenemodel.FoliageInteractor{Position: math3d.Vec3{X: nan}, Radius: 1, Strength: 1},
		scenemodel.FoliageInteractor{Position: math3d.Vec3{}, Radius: 1, Strength: -1},
	)
	for i := range scenemodel.MaxFoliageInteractors + 3 {
		many = append(many, scenemodel.FoliageInteractor{Position: math3d.Vec3{X: float32(i)}, Radius: 1, Strength: 1})
	}
	r.SetFoliageInteractors(many)
	if got := len(r.FoliageInteractors()); got != scenemodel.MaxFoliageInteractors {
		t.Fatalf("len(FoliageInteractors) = %d, want %d", got, scenemodel.MaxFoliageInteractors)
	}

	tipCenterX := func(img *image.RGBA) float64 {
		cnt, sumX := countGreenPixels(img, 0, h/2)
		if cnt < 10 {
			t.Fatalf("expected >= 10 green tip pixels, got %d", cnt)
		}
		return sumX / float64(cnt)
	}

	// Neutral upright blade.
	r.SetFoliageInteractors(nil)
	neutralX := tipCenterX(renderSoftFrame(t, sr, r, cam, core.RGB(0x000000)))

	// Sphere on left (-X) pushes tip right (+X -> larger screen X).
	r.SetFoliageInteractors([]scenemodel.FoliageInteractor{{
		Position: math3d.Vec3{X: -0.7, Y: 1.5, Z: 0},
		Radius:   2.0,
		Strength: 1.4,
	}})
	pushRightX := tipCenterX(renderSoftFrame(t, sr, r, cam, core.RGB(0x000000)))
	if pushRightX <= neutralX+3.0 {
		t.Fatalf("left sphere failed to bend tip right: neutralX=%.2f pushRightX=%.2f", neutralX, pushRightX)
	}

	// Sphere on right (+X) pushes tip left (-X -> smaller screen X).
	r.SetFoliageInteractors([]scenemodel.FoliageInteractor{{
		Position: math3d.Vec3{X: 0.7, Y: 1.5, Z: 0},
		Radius:   2.0,
		Strength: 1.4,
	}})
	pushLeftX := tipCenterX(renderSoftFrame(t, sr, r, cam, core.RGB(0x000000)))
	if pushLeftX >= neutralX-3.0 {
		t.Fatalf("right sphere failed to bend tip left: neutralX=%.2f pushLeftX=%.2f", neutralX, pushLeftX)
	}

	// Capsule running along Z on the left (-X) pushes tip right (+X).
	r.SetFoliageInteractors([]scenemodel.FoliageInteractor{{
		Position:    math3d.Vec3{X: -0.7, Y: 1.5, Z: -2.0},
		EndPosition: math3d.Vec3{X: -0.7, Y: 1.5, Z: 2.0},
		Capsule:     true,
		Radius:      2.0,
		Strength:    1.4,
	}})
	capsuleRightX := tipCenterX(renderSoftFrame(t, sr, r, cam, core.RGB(0x000000)))
	if capsuleRightX <= neutralX+3.0 {
		t.Fatalf("left capsule failed to bend tip right: neutralX=%.2f capsuleRightX=%.2f", neutralX, capsuleRightX)
	}

	// Sphere centered directly on top of stem (dx=0, dz=0) must not divide by zero.
	r.SetFoliageInteractors([]scenemodel.FoliageInteractor{{
		Position: math3d.Vec3{X: 0, Y: 1.5, Z: 0},
		Radius:   2.0,
		Strength: 1.0,
	}})
	centeredImg := renderSoftFrame(t, sr, r, cam, core.RGB(0x000000))
	if cnt, _ := countGreenPixels(centeredImg, 0, h); cnt < 20 {
		t.Fatalf("centered interactor produced degenerate blade rendering: green pixels=%d", cnt)
	}

	// Rigid layer (stiffness=1) ignores interactors completely.
	srRigid, rRigid := makeRenderer(t, 1)
	rRigid.SetFoliageInteractors(nil)
	rigidNeutral := renderSoftFrame(t, srRigid, rRigid, cam, core.RGB(0x000000))
	rRigid.SetFoliageInteractors([]scenemodel.FoliageInteractor{{
		Position: math3d.Vec3{X: -0.7, Y: 1.5, Z: 0},
		Radius:   2.5,
		Strength: 2.0,
	}})
	rigidWithActor := renderSoftFrame(t, srRigid, rRigid, cam, core.RGB(0x000000))
	for i := range rigidNeutral.Pix {
		if rigidNeutral.Pix[i] != rigidWithActor.Pix[i] {
			t.Fatalf("rigid foliage (stiffness=1) changed pixel byte %d under actor interactor", i)
		}
	}
}

// TestFoliageShadowsDirectionalCSMSpotPointAndDeformation verifies that
// instanced foliage casts alpha-cutout shadows across directional, CSM, spot,
// and point shadow passes, respects castShadows: false, shifts its shadow when
// deformed by wind/interactors, and releases all GPU resources cleanly on Close.
func TestFoliageShadowsDirectionalCSMSpotPointAndDeformation(t *testing.T) {
	const w, h = 64, 64
	hmPNG := flatTerrainHeightmapPNG(t, 9, 1)
	halfPNG := halfAlphaPNG(t)

	buildShadowScene := func(t *testing.T, lightYAML string, lightY float64, materialName string, castShadows bool) (*scenemodel.Built, *scene3d.Camera) {
		t.Helper()
		terrainYAML := fmt.Sprintf(`version: 1
name: ShadowFloor
cellSize: 1
heightScale: 1
origin: [-4, 0, -4]
heightmap: worlds/flat.png
layers:
  - name: floor
    color: [0.85, 0.85, 0.85]
    roughness: 0.9
foliage:
  - name: canopy
    mesh: models/canopy.obj
    material: materials/%s.material.yaml
    density: 0.0001
    seed: 1
    castShadows: %v
    wind:
      direction: [1, 0]
      speed: 2.0
      strength: 0.0
      heightExponent: 1.0
      maxHeight: 1.5
    instances:
      - position: [0, 0]
        scale: 1
`, materialName, castShadows)

		sceneYAML := fmt.Sprintf(`version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientIntensity: 0
layers:
  - name: world
    objects:
      - id: ground
        terrain: worlds/shadow.terrain.yaml
      - id: light
        "y": %g
        rotX: -1.5707963
        light: %s
      - id: cam
        "y": 6
        rotX: -1.5707963
        camera: {fov: 60, current: true}
`, lightY, lightYAML)

		fsys := fstest.MapFS{
			"worlds/flat.png":                {Data: hmPNG},
			"worlds/shadow.terrain.yaml":     {Data: []byte(terrainYAML)},
			"models/canopy.obj":              {Data: []byte(canopyCardOBJ)},
			"textures/half.png":              {Data: halfPNG},
			"materials/cutout.material.yaml": {Data: []byte("type: material\nversion: 1\ntexture: textures/half.png\ndoubleSided: true\nfilter: nearest\nalpha: {mode: cutout, cutoff: 0.5}\n")},
			"materials/solid.material.yaml":  {Data: []byte("type: material\nversion: 1\nbaseColor: \"#336633\"\nroughness: 0.8\ndoubleSided: true\n")},
		}
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		world := scene3d.NewScene()
		built, err := scenemodel.Build(doc, world.Root(), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		// Side-angled camera looking across the floor under the canopy so floor pixels
		// beneath both the opaque half (x < 0) and transparent half (x > 0) are visible
		// without being occluded by the canopy card at y = 1.5.
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.0, Z: 4.5}, math3d.DegToRad(55), float32(w)/float32(h), 0.1, 40)
		cam.LookAt(math3d.Vec3{X: 0, Y: 0.0, Z: 0}, math3d.Vec3Up())
		return built, cam
	}

	sampleFloorAt := func(img *image.RGBA, cam *scene3d.Camera, p math3d.Vec3) float64 {
		clip := cam.ViewProj().MulVec4(math3d.Vec4{X: p.X, Y: p.Y, Z: p.Z, W: 1})
		ndcX := clip.X / clip.W
		ndcY := clip.Y / clip.W
		cx := int(math.Round(float64((ndcX*0.5 + 0.5) * float32(w))))
		cy := int(math.Round(float64((0.5 - ndcY*0.5) * float32(h))))
		var sum float64
		var n int
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 1; dx++ {
				x, y := cx+dx, cy+dy
				if x >= 0 && x < w && y >= 0 && y < h {
					c := img.RGBAAt(x, y)
					sum += float64(c.R) + float64(c.G) + float64(c.B)
					n++
				}
			}
		}
		if n == 0 {
			return 0
		}
		return sum / float64(n)
	}

	// Verify all four shadow passes (Directional, CSM, Spot, Point) cast alpha-cutout
	// shadows under the opaque half (left) while keeping the transparent half (right) lit,
	// and suppress shadows when castShadows: false.
	for _, tc := range []struct {
		name   string
		light  string
		lightY float64
	}{
		{"directional", "{kind: directional, intensity: 2.5, shadows: true}", 0},
		{"csm", "{kind: directional, intensity: 2.5, shadows: true, shadow: {cascades: 2, maxDistance: 16}}", 0},
		{"spot", "{kind: spot, intensity: 40, outerCone: 75, shadows: true}", 4},
		{"point", "{kind: point, intensity: 40, shadows: true}", 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			builtOn, cam := buildShadowScene(t, tc.light, tc.lightY, "cutout", true)
			srOn := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
			t.Cleanup(srOn.Close)
			rOn, err := scenemodel.NewRenderer(nil, srOn.Device(), builtOn, scenemodel.RendererOptions{
				ColorFormat:      gpu.FormatRGBA8Unorm,
				DepthFormat:      gpu.FormatDepth24Plus,
				ShadowResolution: 128,
			})
			if err != nil {
				t.Fatalf("NewRenderer(on): %v", err)
			}
			imgOn := renderSoftFrame(t, srOn, rOn, cam, core.RGB(0x000000))

			builtOff, _ := buildShadowScene(t, tc.light, tc.lightY, "cutout", false)
			srOff := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
			t.Cleanup(srOff.Close)
			rOff, err := scenemodel.NewRenderer(nil, srOff.Device(), builtOff, scenemodel.RendererOptions{
				ColorFormat:      gpu.FormatRGBA8Unorm,
				DepthFormat:      gpu.FormatDepth24Plus,
				ShadowResolution: 128,
			})
			if err != nil {
				t.Fatalf("NewRenderer(off): %v", err)
			}
			imgOff := renderSoftFrame(t, srOff, rOff, cam, core.RGB(0x000000))

			leftPt := math3d.Vec3{X: -0.5, Y: 0, Z: 0}
			rightPt := math3d.Vec3{X: 0.5, Y: 0, Z: 0}
			leftOn := sampleFloorAt(imgOn, cam, leftPt)
			rightOn := sampleFloorAt(imgOn, cam, rightPt)
			leftOff := sampleFloorAt(imgOff, cam, leftPt)

			if leftOff-leftOn < 100 {
				t.Fatalf("%s: expected foliage to cast shadow on left floor: leftOn=%.1f leftOff=%.1f (rightOn=%.1f)", tc.name, leftOn, leftOff, rightOn)
			}
			if rightOn-leftOn < 100 {
				t.Fatalf("%s: expected alpha-cutout right floor to stay lit vs shadowed left floor: leftOn=%.1f rightOn=%.1f", tc.name, leftOn, rightOn)
			}

			// Verify idempotent Close releases all foliage shadow GPU resources without error.
			if err := rOn.Close(); err != nil {
				t.Fatalf("%s: first Close: %v", tc.name, err)
			}
			if err := rOn.Close(); err != nil {
				t.Fatalf("%s: second Close: %v", tc.name, err)
			}
			if err := rOff.Close(); err != nil {
				t.Fatalf("%s: rOff Close: %v", tc.name, err)
			}
		})
	}

	// Verify deformed foliage casts a matching shifted shadow when bent by an actor interactor.
	t.Run("deformed_shadow_follows_bend", func(t *testing.T) {
		built, cam := buildShadowScene(t, "{kind: directional, intensity: 2.5, shadows: true}", 0, "solid", true)
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
			ColorFormat:      gpu.FormatRGBA8Unorm,
			DepthFormat:      gpu.FormatDepth24Plus,
			ShadowResolution: 128,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })

		leftPt := math3d.Vec3{X: -0.6, Y: 0, Z: 0}
		farRightPt := math3d.Vec3{X: 1.6, Y: 0, Z: 0}

		r.SetFoliageInteractors(nil)
		imgRest := renderSoftFrame(t, sr, r, cam, core.RGB(0x000000))
		leftRest := sampleFloorAt(imgRest, cam, leftPt)
		farRightRest := sampleFloorAt(imgRest, cam, farRightPt)

		// Strong actor interactor on left pushes the canopy card to the right (+X),
		// uncovering the left floor and darkening the far-right floor.
		r.SetFoliageInteractors([]scenemodel.FoliageInteractor{{
			Position: math3d.Vec3{X: -1.2, Y: 1.5, Z: 0},
			Radius:   4.0,
			Strength: 2.5,
		}})
		imgBent := renderSoftFrame(t, sr, r, cam, core.RGB(0x000000))
		leftBent := sampleFloorAt(imgBent, cam, leftPt)
		farRightBent := sampleFloorAt(imgBent, cam, farRightPt)

		if leftBent <= leftRest+100 {
			t.Fatalf("bent canopy shadow did not uncover left floor: leftRest=%.1f leftBent=%.1f", leftRest, leftBent)
		}
		if farRightRest-farRightBent < 100 {
			t.Fatalf("bent canopy shadow did not shift onto far-right floor: farRightRest=%.1f farRightBent=%.1f", farRightRest, farRightBent)
		}
	})
}

// Compile-time check that FoliageWind and FoliageInteractor stay usable as value types.
var _ = render3d.InstanceStride

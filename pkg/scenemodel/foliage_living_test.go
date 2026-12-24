package scenemodel_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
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
// is wired through InstanceBuffer custom attributes into GPU Bayer 4x4 screen-door
// dithering on both full GPU and NoGPUCompute profiles:
//   - midQ keeps the exact same uploaded instance count as fullQ (proving GPU
//     Bayer discard rather than CPU culling) while reducing lit pixels.
//   - tinyFadeQ uploads instances with 0 < Fade < 0.03 (< 0.5/16) and proves the
//     GPU Bayer fragment discard removes 100% of pixels.
func TestFoliageBayerDistanceFadeDither(t *testing.T) {
	const w, h = 64, 64
	hmPNG := flatTerrainHeightmapPNG(t, 3, 1)

	terrainYAML := `version: 1
name: FadeMeadow
cellSize: 1
heightScale: 1
origin: [-1, 0, -1]
heightmap: worlds/flat.png
layers:
  - name: ground
    color: [0.05, 0.05, 0.08]
foliage:
  - name: grass
    mesh: models/blade.obj
    material: materials/grass.material.yaml
    density: 3.0
    minScale: 1.4
    maxScale: 1.4
    baseMaxDistance: 100
    boundingRadius: 0.5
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

	// All instances sit within [-1, 1]^2 at sphere distance ~8.3..10.4 m from camPos (0, 1.2, 10):
	//   - fullQ: every instance at Fade=1.0
	//   - midQ: MaxDistance=14, FadeStart=7 -> EVERY instance stays uploaded (same count as fullQ!)
	//     with Fade strictly inside (0.1, 0.9), proving pixel reduction comes purely from GPU Bayer dithering.
	fullQ := world3d.QualityProfile{DensityScale: 1, MaxDistance: 50, FadeStartRatio: 0.8}
	midQ := world3d.QualityProfile{DensityScale: 1, MaxDistance: 14.0, FadeStartRatio: 0.5}

	// Compute tinyFadeQ from the field so at least one instance is uploaded with 0 < Fade < 0.025 (< 0.5/16).
	buildTinyQ := func(field *world3d.FoliageField) world3d.QualityProfile {
		visAll := field.CollectVisible(cam.Pos, math3d.FrustumFromMat4(cam.ViewProj()), fullQ, nil)
		minDist := float32(1e9)
		for _, inst := range visAll {
			p := math3d.Vec3{X: inst.Transform[12], Y: inst.Transform[13], Z: inst.Transform[14]}
			d := p.Sub(cam.Pos).Len() - 0.5*1.4
			minDist = min(minDist, d)
		}
		// Place minDist at 93% through a 2 m fade span so smoothstep fade is ~0.014 < 0.03125 (0.5/16).
		return world3d.QualityProfile{DensityScale: 1, MaxDistance: minDist + 0.14, FadeStartRatio: (minDist - 1.86) / (minDist + 0.14)}
	}

	runCheck := func(t *testing.T, name string, field *world3d.FoliageField, renderFn func(q world3d.QualityProfile) *image.RGBA) {
		t.Helper()
		frustum := math3d.FrustumFromMat4(cam.ViewProj())
		visFull := field.CollectVisible(cam.Pos, frustum, fullQ, nil)
		visMid := field.CollectVisible(cam.Pos, frustum, midQ, nil)
		tinyQ := buildTinyQ(field)
		visTiny := field.CollectVisible(cam.Pos, frustum, tinyQ, nil)

		if len(visFull) == 0 || len(visMid) != len(visFull) {
			t.Fatalf("%s: expected equal uploaded instance count for fullQ (%d) and midQ (%d) to isolate GPU Bayer discard", name, len(visFull), len(visMid))
		}
		partialCount := 0
		for _, inst := range visMid {
			if inst.Fade > 0.1 && inst.Fade < 0.9 {
				partialCount++
			}
		}
		if partialCount == 0 {
			t.Fatalf("%s: midQ produced 0 instances in (0.1, 0.9) fade band", name)
		}
		if len(visTiny) == 0 {
			t.Fatalf("%s: tinyQ produced 0 uploaded instances; want >0 uploaded with 0 < Fade < 0.03125", name)
		}
		for _, inst := range visTiny {
			if !(inst.Fade > 0) || !(inst.Fade < 0.03125) {
				t.Fatalf("%s: tinyQ instance Fade=%v, want in (0, 0.03125) to test GPU Bayer full discard", name, inst.Fade)
			}
		}

		imgFull := renderFn(fullQ)
		imgMid := renderFn(midQ)
		imgTiny := renderFn(tinyQ)

		fullPx, _ := countGreenPixels(imgFull, 0, h)
		midPx, _ := countGreenPixels(imgMid, 0, h)
		tinyPx, _ := countGreenPixels(imgTiny, 0, h)

		if fullPx < 100 {
			t.Fatalf("%s: expected >= 100 green foliage pixels at Fade=1, got %d", name, fullPx)
		}
		if midPx <= tinyPx || midPx >= fullPx {
			t.Fatalf("%s: GPU Bayer dither fade failed (equal %d instances uploaded): fullPx=%d midPx=%d tinyPx=%d", name, len(visFull), fullPx, midPx, tinyPx)
		}
		if tinyPx != 0 {
			t.Fatalf("%s: expected 0 green pixels when all %d uploaded instances have Fade < 0.5/16, got %d", name, len(visTiny), tinyPx)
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

		runCheck(t, "software", tr.Foliage[0].Field, func(q world3d.QualityProfile) *image.RGBA {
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
		runCheck(t, "no-gpu-compute", tr.Foliage[0].Field, func(q world3d.QualityProfile) *image.RGBA {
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
	if !(tipSpan >= 4.0) {
		t.Fatalf("wind sway tip X span = %.2f px (want >= 4.0 px)", tipSpan)
	}
	if !(baseSpan < tipSpan*0.5) {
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
	if !(pushRightX > neutralX+3.0) {
		t.Fatalf("left sphere failed to bend tip right: neutralX=%.2f pushRightX=%.2f", neutralX, pushRightX)
	}

	// Sphere on right (+X) pushes tip left (-X -> smaller screen X).
	r.SetFoliageInteractors([]scenemodel.FoliageInteractor{{
		Position: math3d.Vec3{X: 0.7, Y: 1.5, Z: 0},
		Radius:   2.0,
		Strength: 1.4,
	}})
	pushLeftX := tipCenterX(renderSoftFrame(t, sr, r, cam, core.RGB(0x000000)))
	if !(pushLeftX < neutralX-3.0) {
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
	if !(capsuleRightX > neutralX+3.0) {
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

			if !(leftOff-leftOn >= 100) {
				t.Fatalf("%s: expected foliage to cast shadow on left floor: leftOn=%.1f leftOff=%.1f (rightOn=%.1f)", tc.name, leftOn, leftOff, rightOn)
			}
			if !(rightOn-leftOn >= 100) {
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

		if !(leftBent > leftRest+100) {
			t.Fatalf("bent canopy shadow did not uncover left floor: leftRest=%.1f leftBent=%.1f", leftRest, leftBent)
		}
		if !(farRightRest-farRightBent >= 100) {
			t.Fatalf("bent canopy shadow did not shift onto far-right floor: farRightRest=%.1f farRightBent=%.1f", farRightRest, farRightBent)
		}
	})
}

// Compile-time check that FoliageWind and FoliageInteractor stay usable as value types.
var _ = render3d.InstanceStride

// buildMultiPartFoliageGLTF builds an embedded glTF with:
//   - node 0 ("trunk"): vertical quad y in [0, 1.0], identity transform
//   - node 1 ("canopy"): horizontal/rotated local quad whose vertices live in local XY/XZ
//     with rotation [-90° around X] and translation [0, 1.0, 0] (mapping local +Z in [0, 1.0]
//     to instance +Y in [1.0, 2.0]) so local_pos.y == 0 on every canopy vertex while inst_y spans [1, 2]!
func buildMultiPartFoliageGLTF(t *testing.T) []byte {
	t.Helper()
	var bin bytes.Buffer
	writeFloats := func(vals ...float32) (offset, length int) {
		offset = bin.Len()
		for _, v := range vals {
			_ = binary.Write(&bin, binary.LittleEndian, v)
		}
		return offset, bin.Len() - offset
	}
	writeU16 := func(vals ...uint16) (offset, length int) {
		offset = bin.Len()
		for _, v := range vals {
			_ = binary.Write(&bin, binary.LittleEndian, v)
		}
		for bin.Len()%4 != 0 {
			bin.WriteByte(0)
		}
		return offset, len(vals) * 2
	}

	// Trunk mesh: x in [-0.3, 0.3], y in [0.0, 1.0], z = 0
	tPosOff, tPosLen := writeFloats(
		-0.3, 0.0, 0.0,
		0.3, 0.0, 0.0,
		0.3, 1.0, 0.0,
		-0.3, 1.0, 0.0,
	)
	tNormOff, tNormLen := writeFloats(
		0, 0, 1, 0, 0, 1, 0, 0, 1, 0, 0, 1,
	)
	tIdxOff, tIdxLen := writeU16(0, 1, 2, 0, 2, 3)

	// Canopy mesh: authored flat in XZ (y == 0 everywhere, z in [0, -1]) and rotated +90 deg around X
	// so RotateX(+90°) maps (x, 0, -u) -> (x, +u, 0), translated to y = 1.0 -> instance Y spans [1.0, 2.0]!
	cPosOff, cPosLen := writeFloats(
		-0.3, 0.0, 0.0,
		0.3, 0.0, 0.0,
		0.3, 0.0, -1.0,
		-0.3, 0.0, -1.0,
	)
	cNormOff, cNormLen := writeFloats(
		0, 1, 0, 0, 1, 0, 0, 1, 0, 0, 1, 0,
	)
	cIdxOff, cIdxLen := writeU16(0, 1, 2, 0, 2, 3)

	// Quaternion for +90 deg around +X: (sin(pi/4), 0, 0, cos(pi/4)).
	s := float32(math.Sqrt2 * 0.5)
	doc := map[string]any{
		"asset": map[string]any{"version": "2.0"},
		"scene": 0,
		"scenes": []any{
			map[string]any{"nodes": []int{0, 1}},
		},
		"nodes": []any{
			map[string]any{"name": "trunk", "mesh": 0},
			map[string]any{
				"name":        "canopy",
				"mesh":        1,
				"translation": []float32{0, 1.0, 0},
				"rotation":    []float32{s, 0, 0, s},
			},
		},
		"meshes": []any{
			map[string]any{"name": "trunk_mesh", "primitives": []any{map[string]any{
				"attributes": map[string]any{"POSITION": 0, "NORMAL": 1},
				"indices":    2,
			}}},
			map[string]any{"name": "canopy_mesh", "primitives": []any{map[string]any{
				"attributes": map[string]any{"POSITION": 3, "NORMAL": 4},
				"indices":    5,
			}}},
		},
		"buffers": []any{map[string]any{
			"byteLength": bin.Len(),
			"uri":        "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes()),
		}},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": tPosOff, "byteLength": tPosLen},
			map[string]any{"buffer": 0, "byteOffset": tNormOff, "byteLength": tNormLen},
			map[string]any{"buffer": 0, "byteOffset": tIdxOff, "byteLength": tIdxLen},
			map[string]any{"buffer": 0, "byteOffset": cPosOff, "byteLength": cPosLen},
			map[string]any{"buffer": 0, "byteOffset": cNormOff, "byteLength": cNormLen},
			map[string]any{"buffer": 0, "byteOffset": cIdxOff, "byteLength": cIdxLen},
		},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": 4, "type": "VEC3", "min": []float32{-0.3, 0, 0}, "max": []float32{0.3, 1, 0}},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": 4, "type": "VEC3"},
			map[string]any{"bufferView": 2, "componentType": 5123, "count": 6, "type": "SCALAR"},
			map[string]any{"bufferView": 3, "componentType": 5126, "count": 4, "type": "VEC3", "min": []float32{-0.3, 0, -1}, "max": []float32{0.3, 0, 0}},
			map[string]any{"bufferView": 4, "componentType": 5126, "count": 4, "type": "VEC3"},
			map[string]any{"bufferView": 5, "componentType": 5123, "count": 6, "type": "SCALAR"},
		},
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("json.Marshal glTF: %v", err)
	}
	return raw
}

// TestFoliageMultiPartTransformedGLTFDeformation verifies that multi-part glTF
// foliage with translated/rotated child nodes (where the canopy has local_pos.y == 0
// everywhere and relies on LocalMatrix for instance Y in [1, 2]) computes
// layerMaxY across all parts and keeps trunk and canopy seamlessly joined under wind sway.
func TestFoliageMultiPartTransformedGLTFDeformation(t *testing.T) {
	const w, h = 64, 64
	hmPNG := flatTerrainHeightmapPNG(t, 5, 1)
	gltfBytes := buildMultiPartFoliageGLTF(t)

	terrainYAML := `version: 1
name: MultiPartTree
cellSize: 1
heightScale: 1
origin: [-2, 0, -2]
heightmap: worlds/flat.png
layers:
  - name: ground
    color: [0.05, 0.05, 0.05]
foliage:
  - name: tree
    mesh: models/tree.gltf
    material: materials/tree.material.yaml
    density: 0.0001
    seed: 1
    wind:
      direction: [1, 0]
      speed: 2.0
      strength: 1.0
      gustFrequency: 1.5
      gustScale: 0.5
      gustStrength: 0.5
      heightExponent: 1.0
    instances:
      - position: [0, 0]
        scale: 1
`
	fsys := fstest.MapFS{
		"worlds/flat.png":              {Data: hmPNG},
		"worlds/tree.terrain.yaml":     {Data: []byte(terrainYAML)},
		"models/tree.gltf":             {Data: gltfBytes},
		"materials/tree.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: \"#20ee40\"\nroughness: 0.8\ndoubleSided: true\n")},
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
        terrain: worlds/tree.terrain.yaml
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

	// At t=0.8 (near wind peak), verify the rotated canopy (top third of image) sways
	// strongly AND stays connected to the trunk top across the middle seam (y=1.0, center row).
	r.SetFoliageWind(scenemodel.FoliageWind{Time: 0.8})
	imgWind := renderSoftFrame(t, sr, r, cam, core.RGB(0x000000))

	r.SetFoliageWind(scenemodel.FoliageWind{Time: 0, Strength: 0, GustStrength: 0, Override: true})
	imgRest := renderSoftFrame(t, sr, r, cam, core.RGB(0x000000))

	topRestCnt, topRestSum := countGreenPixels(imgRest, 0, h/3)
	topWindCnt, topWindSum := countGreenPixels(imgWind, 0, h/3)
	if topRestCnt < 8 || topWindCnt < 8 {
		t.Fatalf("expected rotated canopy pixels rest=%d wind=%d", topRestCnt, topWindCnt)
	}
	topRestX := topRestSum / float64(topRestCnt)
	topWindX := topWindSum / float64(topWindCnt)
	if !(math.Abs(topWindX-topRestX) >= 3.0) {
		t.Fatalf("rotated canopy with local_pos.y==0 failed to sway via local_y_row: restX=%.2f windX=%.2f", topRestX, topWindX)
	}

	// Check continuity at the trunk/canopy seam around image center row (h/2): trunk top
	// (rows h/2+1..h/2+4) and canopy bottom (rows h/2-4..h/2-1) must stay aligned horizontally.
	aboveCnt, aboveSum := countGreenPixels(imgWind, h/2-4, h/2)
	belowCnt, belowSum := countGreenPixels(imgWind, h/2, h/2+4)
	if aboveCnt < 4 || belowCnt < 4 {
		t.Fatalf("seam lost continuity under wind: aboveCnt=%d belowCnt=%d", aboveCnt, belowCnt)
	}
	aboveX := aboveSum / float64(aboveCnt)
	belowX := belowSum / float64(belowCnt)
	if !(math.Abs(aboveX-belowX) <= 2.5) {
		t.Fatalf("trunk/canopy tore apart at seam: canopyBottomX=%.2f trunkTopX=%.2f", aboveX, belowX)
	}
}

// TestFoliageOffFrustumScatteredShadowCasting verifies that scattered (non-explicit)
// foliage standing BEHIND the camera frustum still casts visible shadows onto the
// ground in front of the camera without popping out when the camera turns away.
func TestFoliageOffFrustumScatteredShadowCasting(t *testing.T) {
	const w, h = 64, 64
	hmPNG := flatTerrainHeightmapPNG(t, 13, 1)

	// Density map that is white ONLY in the far +Z band (z in [3.5, 5.5], behind the camera at z=2.0).
	dmImg := image.NewGray(image.Rect(0, 0, 12, 12))
	for y := range 12 {
		for x := range 12 {
			// y=10..11 corresponds to z in [4.0, 6.0]; x=4..7 corresponds to x in [-2.0, 2.0].
			if y >= 10 && x >= 4 && x <= 7 {
				dmImg.SetGray(x, y, color.Gray{Y: 255})
			}
		}
	}
	dmPNG := encodePNG(t, dmImg)

	makeBuilt := func(castShadows bool) *scenemodel.Built {
		terrainYAML := fmt.Sprintf(`version: 1
name: BehindCamShadow
cellSize: 1
heightScale: 1
origin: [-6, 0, -6]
heightmap: worlds/flat.png
layers:
  - name: floor
    color: [0.85, 0.85, 0.85]
    roughness: 0.9
foliage:
  - name: behind_trees
    mesh: models/canopy.obj
    material: materials/solid.material.yaml
    densityMap: worlds/behind_density.png
    density: 2.5
    minScale: 1.5
    maxScale: 1.5
    baseMaxDistance: 30
    boundingRadius: 1.5
    castShadows: %v
    seed: 5
`, castShadows)
		// Directional light pointing along -Z and -Y so canopies behind the camera (z ≈ 5, y = 2.25)
		// project their shadows forward onto the visible floor in front of the camera (z ≈ -1..+1).
		sceneYAML := `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientIntensity: 0
layers:
  - name: world
    objects:
      - id: ground
        terrain: worlds/shadow.terrain.yaml
      - id: sun
        rotX: -0.55
        light: {kind: directional, intensity: 2.5, shadows: true}
`
		fsys := fstest.MapFS{
			"worlds/flat.png":               {Data: hmPNG},
			"worlds/behind_density.png":     {Data: dmPNG},
			"worlds/shadow.terrain.yaml":    {Data: []byte(terrainYAML)},
			"models/canopy.obj":             {Data: []byte(canopyCardOBJ)},
			"materials/solid.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: \"#225522\"\nroughness: 0.8\ndoubleSided: true\n")},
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
		return built
	}

	// Camera at z=2.0 looking strictly forward along -Z so every scattered tree at z>=4 is behind the camera.
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.8, Z: 2.0}, math3d.DegToRad(50), float32(w)/float32(h), 0.1, 40)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.0, Z: -3.0}, math3d.Vec3Up())

	builtOn := makeBuilt(true)
	field := builtOn.Terrains["ground"].Foliage[0].Field
	q := world3d.DefaultQualityProfile(world3d.QualityHigh)
	frustum := math3d.FrustumFromMat4(cam.ViewProj())
	visInFrustum := field.CollectVisible(cam.Pos, frustum, q, nil)
	offFrustum := field.CollectOutsideFrustum(cam.Pos, frustum, q, nil)
	if len(visInFrustum) != 0 {
		t.Fatalf("expected 0 scattered instances inside camera frustum, got %d", len(visInFrustum))
	}
	if len(offFrustum) == 0 {
		t.Fatal("expected >0 scattered instances behind the camera via CollectOutsideFrustum")
	}

	renderOne := func(b *scenemodel.Built) *image.RGBA {
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		r, err := scenemodel.NewRenderer(nil, sr.Device(), b, scenemodel.RendererOptions{
			ColorFormat:      gpu.FormatRGBA8Unorm,
			DepthFormat:      gpu.FormatDepth24Plus,
			ShadowResolution: 128,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })
		return renderSoftFrame(t, sr, r, cam, core.RGB(0x000000))
	}

	imgOn := renderOne(builtOn)
	imgOff := renderOne(makeBuilt(false))

	darkenedPixels := 0
	for y := h / 2; y < h; y++ {
		for x := range w {
			a := imgOn.RGBAAt(x, y)
			b := imgOff.RGBAAt(x, y)
			sumOn := int(a.R) + int(a.G) + int(a.B)
			sumOff := int(b.R) + int(b.G) + int(b.B)
			if sumOff-sumOn > 100 {
				darkenedPixels++
			}
		}
	}
	if darkenedPixels < 40 {
		t.Fatalf("off-frustum scattered foliage behind camera failed to cast shadow onto visible floor (darkenedPixels=%d, offFrustum=%d)", darkenedPixels, len(offFrustum))
	}
}

// TestFoliageWindOverrideMultiLayerAndDirectionFallback verifies multi-layer
// wind isolation vs Override: true, float32-overflow-safe [1e20, 0] direction,
// invalid layer direction fallback to global.Direction, and degenerate zero-length capsule.
func TestFoliageWindOverrideMultiLayerAndDirectionFallback(t *testing.T) {
	const w, h = 64, 64
	hmPNG := flatTerrainHeightmapPNG(t, 5, 1)

	terrainYAML := `version: 1
name: MultiLayer
cellSize: 1
heightScale: 1
origin: [-2, 0, -2]
heightmap: worlds/flat.png
layers:
  - name: ground
    color: [0.05, 0.05, 0.05]
foliage:
  - name: wind_grass
    mesh: models/blade.obj
    material: materials/green.material.yaml
    density: 0.0001
    seed: 1
    wind:
      direction: [1e20, 0]
      speed: 2.0
      strength: 0.9
      heightExponent: 1.0
      maxHeight: 2.0
    instances:
      - position: [-1.0, 0]
        scale: 1
  - name: static_rock
    mesh: models/blade.obj
    material: materials/red.material.yaml
    density: 0.0001
    seed: 2
    instances:
      - position: [1.0, 0]
        scale: 1
`
	fsys := fstest.MapFS{
		"worlds/flat.png":               {Data: hmPNG},
		"worlds/multi.terrain.yaml":     {Data: []byte(terrainYAML)},
		"models/blade.obj":              {Data: []byte(verticalBladeOBJ)},
		"materials/green.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: \"#20ee40\"\nroughness: 0.8\ndoubleSided: true\n")},
		"materials/red.material.yaml":   {Data: []byte("type: material\nversion: 1\nbaseColor: \"#ee2040\"\nroughness: 0.8\ndoubleSided: true\n")},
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
        terrain: worlds/multi.terrain.yaml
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

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.0, Z: 6.0}, math3d.DegToRad(50), float32(w)/float32(h), 0.1, 50)
	cam.LookAt(math3d.Vec3{X: 0, Y: 1.0, Z: 0}, math3d.Vec3Up())

	countRed := func(img *image.RGBA) (int, float64) {
		var c int
		var sx float64
		for y := 0; y < h/2; y++ {
			for x := range w {
				px := img.RGBAAt(x, y)
				if int(px.R) > 120 && int(px.R) > int(px.G)+50 && int(px.R) > int(px.B)+50 {
					c++
					sx += float64(x)
				}
			}
		}
		return c, sx
	}

	// 1. Silenced baseline (Override: true with strength 0).
	r.SetFoliageWind(scenemodel.FoliageWind{Time: 0.8, Override: true})
	imgZero := renderSoftFrame(t, sr, r, cam, core.RGB(0x000000))
	gCnt0, gSum0 := countGreenPixels(imgZero, 0, h/2)
	rCnt0, rSum0 := countRed(imgZero)
	gRestX, rRestX := gSum0/float64(gCnt0), rSum0/float64(rCnt0)

	// 2. Clock advance only (Override: false): green layer with [1e20, 0] direction sways,
	// while red layer without authored wind stays static.
	r.SetFoliageWind(scenemodel.FoliageWind{Time: 0.8})
	imgLayer := renderSoftFrame(t, sr, r, cam, core.RGB(0x000000))
	gCnt1, gSum1 := countGreenPixels(imgLayer, 0, h/2)
	rCnt1, rSum1 := countRed(imgLayer)
	gLayerX, rLayerX := gSum1/float64(gCnt1), rSum1/float64(rCnt1)
	if !(math.Abs(gLayerX-gRestX) >= 3.0) {
		t.Fatalf("wind layer with [1e20, 0] direction failed to sway: restX=%.2f layerX=%.2f", gRestX, gLayerX)
	}
	if !(math.Abs(rLayerX-rRestX) <= 0.5) {
		t.Fatalf("static layer unexpectedly moved without global fallback: restX=%.2f layerX=%.2f", rRestX, rLayerX)
	}

	// 3. Invalid programmatic layer direction (NaN) falls back to global.Direction (-X).
	built.Terrains["ground"].Foliage[0].Field.Layer.Wind.Direction = math3d.Vec2{X: float32(math.NaN()), Y: 0}
	r.SetFoliageWind(scenemodel.FoliageWind{Time: 0.8, Direction: math3d.Vec2{X: -1, Y: 0}})
	imgFallback := renderSoftFrame(t, sr, r, cam, core.RGB(0x000000))
	gCnt2, gSum2 := countGreenPixels(imgFallback, 0, h/2)
	gFallbackX := gSum2 / float64(gCnt2)
	if !((gFallbackX-gRestX)*(gLayerX-gRestX) < 0) {
		t.Fatalf("invalid layer direction did not fall back to opposite global.Direction: restX=%.2f +X=%.2f fallback-X=%.2f", gRestX, gLayerX, gFallbackX)
	}

	// 4. Degenerate zero-length capsule (Capsule: true, Position == EndPosition) bends cleanly like a sphere.
	r.SetFoliageWind(scenemodel.FoliageWind{Override: true})
	r.SetFoliageInteractors([]scenemodel.FoliageInteractor{{
		Position:    math3d.Vec3{X: 0.3, Y: 1.5, Z: 0},
		EndPosition: math3d.Vec3{X: 0.3, Y: 1.5, Z: 0},
		Capsule:     true,
		Radius:      2.0,
		Strength:    1.4,
	}})
	imgCap := renderSoftFrame(t, sr, r, cam, core.RGB(0x000000))
	rCntCap, rSumCap := countRed(imgCap)
	if rCntCap < 8 {
		t.Fatalf("degenerate zero-length capsule produced invalid rendering: red pixels=%d", rCntCap)
	}
	if rCapX := rSumCap / float64(rCntCap); !(rCapX > rRestX+2.0) {
		t.Fatalf("degenerate zero-length capsule on left of red blade did not push it right: restX=%.2f capX=%.2f", rRestX, rCapX)
	}
}

// TestFoliageAuxiliaryShadingsSSAOCustomAlphaBlendAndFadedShadow verifies:
//   - Auxiliary shadings (Unlit, Depth, Normal, ObjectID) compile and honor Bayer fade/wind.
//   - RecordDepthPrepass (SSAO) draws deformed/fading foliage cleanly and excludes AlphaBlend & custom-shader foliage.
//   - Custom-shader and AlphaBlend foliage cast zero phantom shadows.
//   - Faded foliage casts proportionally lighter dithered shadows.
//   - worldBounds() ignores non-finite BoundingRadius/Scale and pads horizontally for wind sway.
func TestFoliageAuxiliaryShadingsSSAOCustomAlphaBlendAndFadedShadow(t *testing.T) {
	const w, h = 64, 64
	hmPNG := flatTerrainHeightmapPNG(t, 5, 1)

	const flatCustomWGSL = `
struct PBRDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
}

@group(2) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;

struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> @builtin(position) vec4<f32> {
	return camera.view_proj * (pbr_draw.model * vec4<f32>(in.pos, 1.0));
}

@fragment
fn fs_main() -> @location(0) vec4<f32> {
	return vec4<f32>(1.0, 0.0, 1.0, 1.0);
}
`
	// 1. Custom-material & AlphaBlend foliage must cast ZERO shadows and write ZERO SSAO depth prepass draws.
	t.Run("custom_and_alphablend_skip_shadow_and_ssao", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			mat  string
		}{
			{"alphablend", "materials/blend.material.yaml"},
			{"custom_shader", "materials/custom.material.yaml"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				terrainYAML := fmt.Sprintf(`version: 1
name: SkipFloor
cellSize: 1
heightScale: 1
origin: [-2, 0, -2]
heightmap: worlds/flat.png
layers:
  - name: floor
    color: [0.85, 0.85, 0.85]
    roughness: 0.9
foliage:
  - name: canopy
    mesh: models/canopy.obj
    material: %s
    density: 0.0001
    seed: 1
    instances:
      - position: [0, 0]
        scale: 1
`, tc.mat)
				sceneYAML := `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientIntensity: 0
  ssao: {radius: 0.6, intensity: 1.2, samples: 4}
layers:
  - name: world
    objects:
      - id: ground
        terrain: worlds/skip.terrain.yaml
      - id: sun
        rotX: -1.5707963
        light: {kind: directional, intensity: 2.5, shadows: true}
`
				fsys := fstest.MapFS{
					"worlds/flat.png":                {Data: hmPNG},
					"worlds/skip.terrain.yaml":       {Data: []byte(terrainYAML)},
					"models/canopy.obj":              {Data: []byte(canopyCardOBJ)},
					"shaders/custom.wgsl":            {Data: []byte(flatCustomWGSL)},
					"materials/blend.material.yaml":  {Data: []byte("type: material\nversion: 1\nbaseColor: \"#33663380\"\ndoubleSided: true\nalpha: {mode: blend}\n")},
					"materials/custom.material.yaml": {Data: []byte("type: material\nversion: 1\nshader: shaders/custom.wgsl\n")},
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

				cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.0, Z: 4.5}, math3d.DegToRad(55), float32(w)/float32(h), 0.1, 40)
				cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())
				r.SetViewport(w, h)
				if _, err := r.PrepareScene(cam); err != nil {
					t.Fatalf("PrepareScene: %v", err)
				}
				enc := sr.Device().BeginEncoder()
				r.RecordShadows(enc)
				if err := r.RecordDepthPrepass(enc); err != nil {
					t.Fatalf("RecordDepthPrepass: %v", err)
				}
				// Only terrain chunk(s) should be drawn in depth prepass — the 1-chunk flat terrain is 1 draw;
				// skipped foliage must not add a second depth-prepass draw.
				if got := r.Plan().Stats.DepthPrepassDraws; got != 1 {
					t.Fatalf("%s: DepthPrepassDraws = %d, want 1 (terrain only; foliage skipped)", tc.name, got)
				}
				pass := enc.BeginRenderPass(gpu.RenderPassDesc{
					ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
					DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
				})
				r.Draw(pass)
				pass.End()
				sr.Device().Submit(enc.Finish())
				sr.WaitIdle()
				if err := sr.LastError(); err != nil {
					t.Fatalf("software renderer: %v", err)
				}
				// Floor at (0, 0, 0) must stay brightly lit (no phantom shadow cast by skipped foliage).
				c := sr.Image().RGBAAt(w/2, h/2)
				if sum := int(c.R) + int(c.G) + int(c.B); sum < 500 {
					t.Fatalf("%s: floor center darkened to %d (phantom shadow from skipped foliage)", tc.name, sum)
				}
			})
		}
	})

	// 2. Auxiliary shadings + SSAO depth prepass + worldBounds non-finite safety & sway padding + faded shadow dithering.
	t.Run("aux_shadings_ssao_faded_shadow_and_bounds", func(t *testing.T) {
		terrainYAML := `version: 1
name: AuxSSAO
cellSize: 1
heightScale: 1
origin: [-2, 0, -2]
heightmap: worlds/flat.png
layers:
  - name: floor
    color: [0.85, 0.85, 0.85]
    roughness: 0.9
foliage:
  - name: canopy
    mesh: models/canopy.obj
    material: materials/solid.material.yaml
    density: 0.4
    minScale: 1.0
    maxScale: 1.0
    baseMaxDistance: 40
    boundingRadius: 2.1
    wind:
      direction: [1, 0]
      speed: 2.0
      strength: 0.4
      gustStrength: 0.3
    seed: 11
`
		sceneYAML := `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientIntensity: 0
  ssao: {radius: 0.6, intensity: 1.2, samples: 4}
layers:
  - name: world
    objects:
      - id: ground
        terrain: worlds/aux.terrain.yaml
      - id: sun
        rotX: -1.5707963
        light: {kind: directional, intensity: 2.5, shadows: true}
`
		fsys := fstest.MapFS{
			"worlds/flat.png":               {Data: hmPNG},
			"worlds/aux.terrain.yaml":       {Data: []byte(terrainYAML)},
			"models/canopy.obj":             {Data: []byte(canopyCardOBJ)},
			"materials/solid.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: \"#20dd40\"\nroughness: 0.8\ndoubleSided: true\n")},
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

		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.0, Z: 7.5}, math3d.DegToRad(45), float32(w)/float32(h), 0.1, 40)
		cam.LookAt(math3d.Vec3{X: 0, Y: 0.3, Z: 0}, math3d.Vec3Up())
		tr := built.Terrains["ground"]

		// SSAO depth prepass with deformed + fading foliage runs cleanly and counts foliage draws.
		tr.Foliage[0].Quality = world3d.QualityProfile{DensityScale: 1, MaxDistance: 9.0, FadeStartRatio: 0.3}
		r.SetFoliageWind(scenemodel.FoliageWind{Time: 0.5})
		r.SetViewport(w, h)
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene(ssao): %v", err)
		}
		enc := sr.Device().BeginEncoder()
		r.RecordShadows(enc)
		if err := r.RecordDepthPrepass(enc); err != nil {
			t.Fatalf("RecordDepthPrepass: %v", err)
		}
		if got := r.Plan().Stats.DepthPrepassDraws; got < 2 {
			t.Fatalf("expected terrain + fading foliage in SSAO depth prepass, got DepthPrepassDraws=%d", got)
		}
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("ssao software render: %v", err)
		}

		// Verify faded shadow dithering: Fade=1 casts strictly darker floor shadow than Fade in (0.05, 0.7)
		// with the exact same uploaded canopy count.
		solidQ := world3d.QualityProfile{DensityScale: 1, MaxDistance: 40, FadeStartRatio: 0.8}
		frustum := math3d.FrustumFromMat4(cam.ViewProj())
		visSolid := tr.Foliage[0].Field.CollectVisible(cam.Pos, frustum, solidQ, nil)
		minD, maxD := float32(1e9), float32(0)
		for _, inst := range visSolid {
			p := math3d.Vec3{X: inst.Transform[12], Y: inst.Transform[13], Z: inst.Transform[14]}
			d := p.Sub(cam.Pos).Len() - 2.1
			minD = min(minD, d)
			maxD = max(maxD, d)
		}
		// Place every instance well into the fade band (Fade in (0.05, 0.7)) while keeping all of them uploaded.
		fadedMax := maxD + 0.6
		fadedStart := max(minD-4.0, 0)
		fadedQ := world3d.QualityProfile{DensityScale: 1, MaxDistance: fadedMax, FadeStartRatio: fadedStart / fadedMax}
		visFaded := tr.Foliage[0].Field.CollectVisible(cam.Pos, frustum, fadedQ, nil)
		if len(visSolid) == 0 || len(visFaded) != len(visSolid) {
			t.Fatalf("expected equal canopy count for faded shadow check: solid=%d faded=%d", len(visSolid), len(visFaded))
		}
		for i, inst := range visFaded {
			if !(inst.Fade > 0) || !(inst.Fade < 0.75) {
				t.Fatalf("visFaded[%d].Fade = %v, want in (0, 0.75)", i, inst.Fade)
			}
		}
		tr.Foliage[0].Quality = solidQ
		imgSolidShadow := renderSoftFrame(t, sr, r, cam, core.RGB(0x000000))
		tr.Foliage[0].Quality = fadedQ
		imgFadedShadow := renderSoftFrame(t, sr, r, cam, core.RGB(0x000000))
		var sumSolid, sumFaded int
		for y := h / 2; y < h*7/8; y++ {
			for x := w / 6; x < w*5/6; x++ {
				a := imgSolidShadow.RGBAAt(x, y)
				b := imgFadedShadow.RGBAAt(x, y)
				sumSolid += int(a.R) + int(a.G) + int(a.B)
				sumFaded += int(b.R) + int(b.G) + int(b.B)
			}
		}
		if sumFaded <= sumSolid+500 {
			t.Fatalf("expected faded foliage shadow to transmit more light than solid shadow: sumSolid=%d sumFaded=%d", sumSolid, sumFaded)
		}

		// Auxiliary shadings (Unlit, Depth, Normal, ObjectID) compile and render with wind + fade.
		for _, sh := range []scenemodel.Shading{
			scenemodel.ShadingUnlit,
			scenemodel.ShadingDepth,
			scenemodel.ShadingNormal,
			scenemodel.ShadingObjectID,
		} {
			if err := r.SetShading(sh); err != nil {
				t.Fatalf("SetShading(%s): %v", sh, err)
			}
			img := renderSoftFrame(t, sr, r, cam, core.RGB(0x000000))
			nonBlack := 0
			for i := 0; i < len(img.Pix); i += 4 {
				if img.Pix[i] != 0 || img.Pix[i+1] != 0 || img.Pix[i+2] != 0 {
					nonBlack++
				}
			}
			if nonBlack < 50 {
				t.Fatalf("shading %s rendered only %d non-black pixels", sh, nonBlack)
			}
		}
		if err := r.SetShading(scenemodel.ShadingLit); err != nil {
			t.Fatalf("SetShading(Lit): %v", err)
		}

		// worldBounds() non-finite safety & horizontal wind sway padding check via ShadowInfo().
		r.SetFoliageWind(scenemodel.FoliageWind{Strength: 0, GustStrength: 0, Override: true})
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene(rest): %v", err)
		}
		extentRest := r.ShadowInfo().Directional.Extent

		// Poison BoundingRadius and an explicit instance Scale with NaN/+Inf; directional shadow must stay active & finite.
		tr.Foliage[0].Field.Layer.BoundingRadius = float32(math.NaN())
		tr.Foliage[0].Field.Layer.Instances = []world3d.FoliageInstanceDoc{
			{Position: [2]float32{0, 0}, Scale: float32(math.Inf(1))},
		}
		r.SetFoliageWind(scenemodel.FoliageWind{Strength: 4.0, GustStrength: 2.0, Override: true})
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene(sway+nonfinite): %v", err)
		}
		infoSway := r.ShadowInfo().Directional
		if !infoSway.Active || math.IsNaN(float64(infoSway.Extent)) || math.IsInf(float64(infoSway.Extent), 0) {
			t.Fatalf("non-finite BoundingRadius/Scale poisoned directional shadow info: %+v", infoSway)
		}
		if !(infoSway.Extent > extentRest) {
			t.Fatalf("horizontal wind sway did not expand directional shadow extent: rest=%.3f sway=%.3f", extentRest, infoSway.Extent)
		}
	})
}

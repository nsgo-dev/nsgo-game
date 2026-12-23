package scenemodel_test

import (
	"bytes"
	"image"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func renderEnvControlSoftFrame(t *testing.T, sr *gpu.SoftwareRenderer, prePass func(enc render3d.RenderPassTarget), draw func(pass *gpu.RenderPass)) *image.RGBA {
	t.Helper()
	dev := sr.Device()
	enc := dev.BeginEncoder()
	if prePass != nil {
		prePass(enc)
	}
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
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
	draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	dst := image.NewRGBA(src.Rect)
	copy(dst.Pix, src.Pix)
	return dst
}

func makeCardinalHDRBytes(t *testing.T) []byte {
	t.Helper()
	img, err := render3d.NewHDRImage(128, 64)
	if err != nil {
		t.Fatal(err)
	}
	for y := range img.Height {
		theta := (float64(y) + 0.5) / float64(img.Height) * math.Pi
		for x := range img.Width {
			phi := ((float64(x)+0.5)/float64(img.Width) - 0.5) * 2 * math.Pi
			dx := math.Sin(theta) * math.Cos(phi)
			dy := math.Cos(theta)
			dz := math.Sin(theta) * math.Sin(phi)
			ax, ay, az := math.Abs(dx), math.Abs(dy), math.Abs(dz)
			var col [3]float32
			switch {
			case ax >= ay && ax >= az:
				if dx >= 0 {
					col = [3]float32{2.0, 0.05, 0.05} // +X Red
				} else {
					col = [3]float32{0.05, 2.0, 0.05} // -X Green
				}
			case ay >= ax && ay >= az:
				if dy >= 0 {
					col = [3]float32{0.1, 0.2, 2.0} // +Y Blue
				} else {
					col = [3]float32{2.0, 1.8, 0.1} // -Y Yellow
				}
			default:
				if dz >= 0 {
					col = [3]float32{0.05, 1.8, 2.0} // +Z Cyan
				} else {
					col = [3]float32{2.0, 0.1, 2.0} // -Z Magenta
				}
			}
			img.Set(x, y, col)
		}
	}
	var buf bytes.Buffer
	if err := render3d.EncodeHDR(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeCheckerHDRBytes(t *testing.T) []byte {
	t.Helper()
	img, err := render3d.NewHDRImage(128, 64)
	if err != nil {
		t.Fatal(err)
	}
	for y := range img.Height {
		for x := range img.Width {
			if ((x/4)+(y/4))%2 == 0 {
				img.Set(x, y, [3]float32{0.9, 0.9, 0.9})
			} else {
				img.Set(x, y, [3]float32{0.05, 0.05, 0.05})
			}
		}
	}
	var buf bytes.Buffer
	if err := render3d.EncodeHDR(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeFloorMarkerHDRBytes(t *testing.T) []byte {
	t.Helper()
	img, err := render3d.NewHDRImage(128, 64)
	if err != nil {
		t.Fatal(err)
	}
	for y := range img.Height {
		theta := (float64(y) + 0.5) / float64(img.Height) * math.Pi
		for x := range img.Width {
			phi := ((float64(x)+0.5)/float64(img.Width) - 0.5) * 2 * math.Pi
			dx := math.Sin(theta) * math.Cos(phi)
			dy := math.Cos(theta)
			switch {
			case dy < -0.92:
				img.Set(x, y, [3]float32{0.95, 0.05, 0.05}) // Nadir Red
			case dy < 0:
				if dx > 0 {
					img.Set(x, y, [3]float32{0.05, 0.9, 0.1}) // +X floor Green
				} else {
					img.Set(x, y, [3]float32{0.05, 0.75, 0.95}) // -X floor Cyan
				}
			default:
				img.Set(x, y, [3]float32{0.1, 0.2, 0.95}) // Upper dome Blue
			}
		}
	}
	var buf bytes.Buffer
	if err := render3d.EncodeHDR(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func lumaVarianceRGBA(img *image.RGBA) float64 {
	b := img.Bounds()
	n := float64(b.Dx() * b.Dy())
	var mean float64
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			mean += (float64(c.R) + float64(c.G) + float64(c.B)) / 3.0
		}
	}
	mean /= n
	var variance float64
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			d := (float64(c.R)+float64(c.G)+float64(c.B))/3.0 - mean
			variance += d * d
		}
	}
	return variance / n
}

func TestRendererBackgroundBlurrinessAndIntensity(t *testing.T) {
	// Nil-receiver safety.
	var nilR *scenemodel.Renderer
	nilR.SetBackgroundBlurriness(0.5)
	nilR.SetBackgroundIntensity(0.5)
	nilR.SetEnvironmentRotation(math3d.QuatIdentity())
	nilR.SetSkyboxRotation(math3d.QuatIdentity())
	nilR.SetGroundedSkybox(render3d.GroundedSkyboxParams{Height: 1, Radius: 10})
	if nilR.BackgroundBlurriness() != 0 || nilR.BackgroundIntensity() != 1 || nilR.EnvironmentRotation() != math3d.QuatIdentity() || nilR.SkyboxRotation() != math3d.QuatIdentity() || nilR.GroundedSkybox().Enabled() {
		t.Fatal("nil Renderer getters did not return safe defaults")
	}

	assets := scenemodel.NewAssets(fstest.MapFS{
		"env/checker.hdr":               {Data: makeCheckerHDRBytes(t)},
		"materials/matte.material.yaml": {Data: []byte("version: 1\ntype: material\nbaseColor: '#cccccc'\nmetallic: 0\nroughness: 0.7\n")},
	})
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "BG Controls",
		Environment: &sceneformat.EnvironmentDoc{
			Sky:                  &sceneformat.SkyDoc{Kind: sceneformat.SkyHDR, HDR: "env/checker.hdr", RadianceSize: 64},
			AmbientIntensity:     sceneformat.Float32(0),
			IBLIntensity:         sceneformat.Float32(1),
			BackgroundBlurriness: 0.25,
			BackgroundIntensity:  sceneformat.Float32(1.0),
			Tonemapping:          sceneformat.TonemapNone,
			Exposure:             sceneformat.Float32(1),
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cam", PosZ: 3, Camera: &sceneformat.Camera3DDoc{Current: true}},
				{ID: "ball", Mesh: sceneformat.MeshSphere, Material: "materials/matte.material.yaml"},
			},
		}},
	}

	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "bg-ctrl"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	if r.BackgroundBlurriness() != 0.25 || r.BackgroundIntensity() != 1.0 {
		t.Fatalf("initial controls = (blur=%v, int=%v), want (0.25, 1.0)", r.BackgroundBlurriness(), r.BackgroundIntensity())
	}

	cam, ok := built.ActiveCamera(1)
	if !ok {
		t.Fatal("missing active camera")
	}

	renderFrame := func() (*image.RGBA, render3d.RenderStats) {
		stats, err := r.PrepareScene(cam)
		if err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		img := renderEnvControlSoftFrame(t, sr, nil, func(pass *gpu.RenderPass) {
			r.Draw(pass)
			r.DrawSky(pass)
		})
		return img, stats
	}

	// Verify monotonic blur smoothing across BackgroundBlurriness 0 -> 0.5 -> 1.0 with zero texture allocations.
	r.SetBackgroundBlurriness(0)
	imgB0, stats0 := renderFrame()
	r.SetBackgroundBlurriness(0.5)
	imgB5, stats5 := renderFrame()
	r.SetBackgroundBlurriness(1.0)
	imgB1, stats1 := renderFrame()
	if stats0.TextureBytes != stats5.TextureBytes || stats0.TextureBytes != stats1.TextureBytes {
		t.Fatalf("TextureBytes changed across BackgroundBlurriness updates: %d -> %d -> %d", stats0.TextureBytes, stats5.TextureBytes, stats1.TextureBytes)
	}

	// Measure skybox variance on top band above sphere (y in [0, 12]).
	topVar := func(img *image.RGBA) float64 {
		sub := img.SubImage(image.Rect(0, 0, w, 12)).(*image.RGBA)
		return lumaVarianceRGBA(sub)
	}
	v0, v5, v1 := topVar(imgB0), topVar(imgB5), topVar(imgB1)
	if !(v0 > v5 && v5 > v1) {
		t.Fatalf("expected top-band skybox variance to decrease monotonically: v(0)=%.2f v(0.5)=%.2f v(1.0)=%.2f", v0, v5, v1)
	}

	// Verify BackgroundIntensity scales skybox without changing the IBL-lit sphere center pixel.
	r.SetBackgroundBlurriness(1.0) // uniform skybox color at corner
	r.SetBackgroundIntensity(1.0)
	imgInt1, _ := renderFrame()
	r.SetBackgroundIntensity(0.25)
	imgIntQ, _ := renderFrame()
	r.SetBackgroundIntensity(0.0)
	imgInt0, _ := renderFrame()

	s1 := imgInt1.RGBAAt(w/2, h/2)
	sQ := imgIntQ.RGBAAt(w/2, h/2)
	s0 := imgInt0.RGBAAt(w/2, h/2)
	if s1 != sQ || s1 != s0 {
		t.Fatalf("sphere IBL center pixel changed with BackgroundIntensity: 1.0=%v 0.25=%v 0.0=%v", s1, sQ, s0)
	}
	if s1.R == 0 && s1.G == 0 && s1.B == 0 {
		t.Fatal("expected IBL-lit sphere at center, got black")
	}

	bg1 := imgInt1.RGBAAt(2, 2)
	bgQ := imgIntQ.RGBAAt(2, 2)
	bg0 := imgInt0.RGBAAt(2, 2)
	if !(bg1.R > bgQ.R+20 && bgQ.R > 20 && bg0.R == 0 && bg0.G == 0 && bg0.B == 0) {
		t.Fatalf("unexpected skybox BackgroundIntensity response: 1.0=%v 0.25=%v 0.0=%v", bg1, bgQ, bg0)
	}
}

func TestRendererEnvRotationCoherentZeroCubemapAllocations(t *testing.T) {
	assets := scenemodel.NewAssets(fstest.MapFS{
		"env/cardinal.hdr":               {Data: makeCardinalHDRBytes(t)},
		"materials/chrome.material.yaml": {Data: []byte("version: 1\ntype: material\nbaseColor: '#ffffff'\nmetallic: 1\nroughness: 0.05\n")},
		"materials/matte.material.yaml":  {Data: []byte("version: 1\ntype: material\nbaseColor: '#ffffff'\nmetallic: 0\nroughness: 1.0\n")},
	})
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Env Rotation",
		Environment: &sceneformat.EnvironmentDoc{
			Sky:              &sceneformat.SkyDoc{Kind: sceneformat.SkyHDR, HDR: "env/cardinal.hdr", RadianceSize: 32},
			AmbientIntensity: sceneformat.Float32(0),
			IBLIntensity:     sceneformat.Float32(1),
			Tonemapping:      sceneformat.TonemapReinhard,
			Exposure:         sceneformat.Float32(1),
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cam", PosZ: 4, Camera: &sceneformat.Camera3DDoc{Current: true}},
				{ID: "chrome", Mesh: sceneformat.MeshSphere, X: -1.1, Material: "materials/chrome.material.yaml"},
				{ID: "matte", Mesh: sceneformat.MeshSphere, X: 1.1, Material: "materials/matte.material.yaml"},
			},
		}},
	}

	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	const w, h = 96, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "env-rot"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("missing active camera")
	}

	renderFrame := func() (*image.RGBA, render3d.RenderStats) {
		stats, err := r.PrepareScene(cam)
		if err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		img := renderEnvControlSoftFrame(t, sr, nil, func(pass *gpu.RenderPass) {
			r.Draw(pass)
			r.DrawSky(pass)
		})
		return img, stats
	}

	img0, stats0 := renderFrame()
	beforeTex, beforeBuf := render3d.ResourceTotals()

	q90 := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/2)
	r.SetEnvironmentRotation(q90)
	img90, stats90 := renderFrame()
	afterTex, afterBuf := render3d.ResourceTotals()

	if stats0.TextureBytes != stats90.TextureBytes || afterTex != beforeTex || afterBuf != beforeBuf {
		t.Fatalf("GPU resources allocated during SetEnvironmentRotation: stats %d->%d tex %d->%d buf %d->%d",
			stats0.TextureBytes, stats90.TextureBytes, beforeTex, afterTex, beforeBuf, afterBuf)
	}

	// Top-center skybox pixel looks along -Z: unrotated = Magenta, +90Y = Red (+X rotated to -Z).
	sky0 := img0.RGBAAt(w/2, 2)
	sky90 := img90.RGBAAt(w/2, 2)
	if !(sky0.R > 160 && sky0.B > 160 && sky0.G < 120) {
		t.Fatalf("unrotated skybox (-Z) = %v, want Magenta", sky0)
	}
	if !(sky90.R > 160 && sky90.G < 120 && sky90.B < 120) {
		t.Fatalf("rotated +90Y skybox (-Z) = %v, want Red (+X)", sky90)
	}

	// Left chrome sphere center reflects +Z: unrotated = Cyan, +90Y = Green (-X rotated to +Z).
	// Right matte sphere center normal faces +Z: unrotated = Cyan-tinted (B > R), +90Y = Green-tinted (G > B && G > R).
	projectPixel := func(p math3d.Vec3) (int, int) {
		clip := cam.ViewProj().MulVec4(math3d.Vec4{X: p.X, Y: p.Y, Z: p.Z, W: 1})
		ndcX := clip.X / clip.W
		ndcY := clip.Y / clip.W
		return int((ndcX*0.5 + 0.5) * float32(w)), int((0.5 - ndcY*0.5) * float32(h))
	}
	chromeX, chromeY := projectPixel(math3d.Vec3{X: -1.1, Y: 0, Z: 0.5})
	matteX, matteY := projectPixel(math3d.Vec3{X: 1.1, Y: 0, Z: 0.5})
	ch0, ch90 := img0.RGBAAt(chromeX, chromeY), img90.RGBAAt(chromeX, chromeY)
	mt0, mt90 := img0.RGBAAt(matteX, matteY), img90.RGBAAt(matteX, matteY)
	if !(ch0.G > 140 && ch0.B > 140 && ch0.R < 110) {
		t.Fatalf("unrotated chrome reflection = %v, want Cyan", ch0)
	}
	if !(ch90.G > 140 && ch90.R < 110 && ch90.B < 110) {
		t.Fatalf("rotated +90Y chrome reflection = %v, want Green", ch90)
	}
	if !(mt0.B > mt0.R+15) {
		t.Fatalf("unrotated matte diffuse = %v, want B > R", mt0)
	}
	if !(mt90.G > mt90.B+15 && mt90.G > mt90.R+15) {
		t.Fatalf("rotated +90Y matte diffuse = %v, want Green-dominant", mt90)
	}

	// Independent SetSkyboxRotation rotates only skybox while preserving IBL on both spheres.
	r.SetSkyboxRotation(math3d.QuatIdentity())
	imgIndep, _ := renderFrame()
	if gotSky := imgIndep.RGBAAt(w/2, 2); !(gotSky.R > 160 && gotSky.B > 160 && gotSky.G < 120) {
		t.Fatalf("independent SetSkyboxRotation(identity) skybox = %v, want Magenta", gotSky)
	}
	if gotChrome := imgIndep.RGBAAt(chromeX, chromeY); gotChrome != ch90 {
		t.Fatalf("independent SetSkyboxRotation altered chrome IBL: %v vs %v", gotChrome, ch90)
	}
	if gotMatte := imgIndep.RGBAAt(matteX, matteY); gotMatte != mt90 {
		t.Fatalf("independent SetSkyboxRotation altered matte IBL: %v vs %v", gotMatte, mt90)
	}
}

func TestRendererGroundedSkyboxParallaxAndComposition(t *testing.T) {
	assets := scenemodel.NewAssets(fstest.MapFS{
		"env/floor.hdr": {Data: makeFloorMarkerHDRBytes(t)},
	})
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Grounded Showcase",
		Environment: &sceneformat.EnvironmentDoc{
			Sky: &sceneformat.SkyDoc{
				Kind:         sceneformat.SkyHDR,
				HDR:          "env/floor.hdr",
				RadianceSize: 32,
				GroundProjection: &sceneformat.GroundProjectionDoc{
					Height: 2,
					Radius: 40,
				},
			},
			AmbientIntensity: sceneformat.Float32(0),
			IBLIntensity:     sceneformat.Float32(0),
			Tonemapping:      sceneformat.TonemapNone,
			Exposure:         sceneformat.Float32(1),
		},
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "cam", Y: 2, Camera: &sceneformat.Camera3DDoc{Current: true}}},
		}},
	}

	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "grounded-sm"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	if got := r.GroundedSkybox(); !got.Enabled() || got.Height != 2 || got.Radius != 40 {
		t.Fatalf("initial GroundedSkybox = %+v, want Height=2 Radius=40", got)
	}

	renderCam := func(pos, target, up math3d.Vec3) *image.RGBA {
		cam := scene3d.NewPerspectiveCamera(pos, math3d.DegToRad(60), 1, 0.1, 100)
		cam.LookAt(target, up)
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		return renderEnvControlSoftFrame(t, sr, nil, func(pass *gpu.RenderPass) {
			r.DrawSky(pass)
		})
	}

	// Looking down from (0,2,0) sees Red nadir; moving horizontally to (4,2,0) looking straight down sees Green +X floor parallax.
	cOrigin := renderCam(math3d.Vec3{X: 0, Y: 2, Z: 0}, math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{Z: -1}).RGBAAt(w/2, h/2)
	cShifted := renderCam(math3d.Vec3{X: 4, Y: 2, Z: 0}, math3d.Vec3{X: 4, Y: 0, Z: 0}, math3d.Vec3{Z: -1}).RGBAAt(w/2, h/2)
	if !(cOrigin.R > 200 && cOrigin.G < 80) {
		t.Fatalf("looking down at origin = %v, want Red nadir", cOrigin)
	}
	if !(cShifted.G > 180 && cShifted.R < 80) {
		t.Fatalf("looking down from X=4 = %v, want Green +X floor parallax", cShifted)
	}

	// Rotating 180 deg around Y swaps +X Green floor to -X Cyan floor.
	r.SetEnvironmentRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi))
	cRot := renderCam(math3d.Vec3{X: 4, Y: 2, Z: 0}, math3d.Vec3{X: 4, Y: 0, Z: 0}, math3d.Vec3{Z: -1}).RGBAAt(w/2, h/2)
	if !(cRot.B > 180 && cRot.G > 150 && cRot.R < 80) {
		t.Fatalf("grounded + 180Y rotation = %v, want Cyan", cRot)
	}

	// Disabling GroundedSkybox at runtime reverts to infinite skybox (looking down from X=4 sees Red nadir again).
	r.SetEnvironmentRotation(math3d.QuatIdentity())
	r.SetGroundedSkybox(render3d.GroundedSkyboxParams{})
	cInf := renderCam(math3d.Vec3{X: 4, Y: 2, Z: 0}, math3d.Vec3{X: 4, Y: 0, Z: 0}, math3d.Vec3{Z: -1}).RGBAAt(w/2, h/2)
	if !(cInf.R > 200 && cInf.G < 80) {
		t.Fatalf("disabled GroundedSkybox looking down from X=4 = %v, want Red nadir", cInf)
	}
}

func TestRendererEnvRotationWithSkyDocUpdate(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Dynamic Sky + EnvRotation",
		Environment: &sceneformat.EnvironmentDoc{
			Sky: &sceneformat.SkyDoc{
				Kind:         sceneformat.SkyProcedural,
				Top:          "#2040a0",
				Horizon:      "#a0b0c0",
				Ground:       "#202020",
				RadianceSize: 32,
				SunDiskScale: 1.0,
				Update:       "automatic",
			},
			AmbientIntensity: sceneformat.Float32(0),
			IBLIntensity:     sceneformat.Float32(1),
			Tonemapping:      sceneformat.TonemapReinhard,
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cam", PosZ: 3, Camera: &sceneformat.Camera3DDoc{Current: true}},
				{ID: "sun", RotX: -0.6, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(3)}},
				{ID: "ball", Mesh: sceneformat.MeshSphere},
			},
		}},
	}

	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "dyn-env-rot"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	cam, ok := built.ActiveCamera(1)
	if !ok {
		t.Fatal("missing camera")
	}
	stepFrame := func() {
		r.BeginFrame()
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		renderEnvControlSoftFrame(t, sr, func(enc render3d.RenderPassTarget) {
			if err := r.RecordSkyIBL(enc); err != nil {
				t.Fatalf("RecordSkyIBL: %v", err)
			}
		}, func(pass *gpu.RenderPass) {
			r.Draw(pass)
			r.DrawSky(pass)
		})
	}

	// Frame 1 seeds PMREM.
	stepFrame()
	updatesAfterSeed := r.SkyIBLStats().Updates
	if updatesAfterSeed == 0 {
		t.Fatal("expected initial automatic PMREM seed")
	}

	// Rotating environment at runtime must NOT trigger any PMREM rebake.
	r.SetEnvironmentRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.75))
	stepFrame()
	if got := r.SkyIBLStats().Updates; got != updatesAfterSeed {
		t.Fatalf("SetEnvironmentRotation triggered PMREM rebake: updates %d -> %d", updatesAfterSeed, got)
	}

	// Rotating the directional sun light still triggers automatic PMREM rebake while preserving runtime EnvironmentRotation.
	built.Lights[0].Node.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, -1.2))
	stepFrame()
	if got := r.SkyIBLStats().Updates; got <= updatesAfterSeed {
		t.Fatalf("sun light change did not trigger automatic PMREM rebake: updates=%d", got)
	}
	if r.EnvironmentRotation().ApproxEqual(math3d.QuatIdentity(), 1e-4) {
		t.Fatal("runtime EnvironmentRotation was lost after automatic SkyDoc.Update rebake")
	}
}

func TestRendererBackgroundIntensityEdgeCasesAndSkyColor(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	ninf := float32(math.Inf(-1))

	t.Run("nil_and_closed_receiver_and_invalid_inputs", func(t *testing.T) {
		var nilR *scenemodel.Renderer
		if nilR.BackgroundBlurriness() != 0 {
			t.Fatalf("nil BackgroundBlurriness = %v, want 0", nilR.BackgroundBlurriness())
		}
		if nilR.BackgroundIntensity() != 1 {
			t.Fatalf("nil BackgroundIntensity = %v, want 1", nilR.BackgroundIntensity())
		}
		if nilR.EnvironmentRotation() != math3d.QuatIdentity() {
			t.Fatalf("nil EnvironmentRotation = %v, want identity", nilR.EnvironmentRotation())
		}
		if nilR.SkyboxRotation() != math3d.QuatIdentity() {
			t.Fatalf("nil SkyboxRotation = %v, want identity", nilR.SkyboxRotation())
		}
		if nilR.GroundedSkybox() != (render3d.GroundedSkyboxParams{}) {
			t.Fatalf("nil GroundedSkybox = %+v, want zero", nilR.GroundedSkybox())
		}
		// Must not panic on nil receiver.
		nilR.SetBackgroundBlurriness(0.5)
		nilR.SetBackgroundIntensity(0.5)
		nilR.SetEnvironmentRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.5))
		nilR.SetSkyboxRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.5))
		nilR.SetGroundedSkybox(render3d.GroundedSkyboxParams{Height: 2, Radius: 20})

		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Name:    "Edge Cases",
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{ID: "cam", PosZ: 3, Camera: &sceneformat.Camera3DDoc{Current: true}},
				},
			}},
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "edge"})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}

		// Sanitization of NaN/Inf/negative/out-of-range inputs on live renderer.
		for _, v := range []float32{nan, inf, ninf, -0.5} {
			r.SetBackgroundBlurriness(v)
			if got := r.BackgroundBlurriness(); got != 0 {
				t.Fatalf("SetBackgroundBlurriness(%v) -> %v, want 0", v, got)
			}
		}
		r.SetBackgroundBlurriness(2.5)
		if got := r.BackgroundBlurriness(); got != 1 {
			t.Fatalf("SetBackgroundBlurriness(2.5) -> %v, want 1", got)
		}

		for _, v := range []float32{nan, inf, ninf, -1} {
			r.SetBackgroundIntensity(v)
			if got := r.BackgroundIntensity(); got != 0 {
				t.Fatalf("SetBackgroundIntensity(%v) -> %v, want 0", v, got)
			}
		}

		for _, q := range []math3d.Quat{{}, {X: nan, W: 1}, {Y: inf, W: 1}, {Z: ninf, W: 1}} {
			r.SetEnvironmentRotation(q)
			if got := r.EnvironmentRotation(); got != math3d.QuatIdentity() {
				t.Fatalf("SetEnvironmentRotation(%v) -> %v, want identity", q, got)
			}
			r.SetSkyboxRotation(q)
			if got := r.SkyboxRotation(); got != math3d.QuatIdentity() {
				t.Fatalf("SetSkyboxRotation(%v) -> %v, want identity", q, got)
			}
		}

		for _, g := range []render3d.GroundedSkyboxParams{
			{Height: 2, Radius: -10},
			{Height: nan, Radius: 20},
			{Height: 2, Radius: inf},
			{Height: 2, Radius: 20, Center: math3d.Vec3{X: nan}},
		} {
			r.SetGroundedSkybox(g)
			if got := r.GroundedSkybox(); got.Enabled() {
				t.Fatalf("SetGroundedSkybox(%+v) unexpectedly enabled: %+v", g, got)
			}
		}

		// Closed renderer resets to default getter values and ignores subsequent mutations.
		if err := r.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		qRot := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.5)
		gSet := render3d.GroundedSkyboxParams{Height: 2, Radius: 30}
		r.SetBackgroundBlurriness(0.9)
		r.SetBackgroundIntensity(0.1)
		r.SetEnvironmentRotation(qRot)
		r.SetSkyboxRotation(qRot)
		r.SetGroundedSkybox(gSet)
		if r.BackgroundBlurriness() != 0 || r.BackgroundIntensity() != 1 ||
			r.EnvironmentRotation() != math3d.QuatIdentity() ||
			r.SkyboxRotation() != math3d.QuatIdentity() ||
			r.GroundedSkybox() != (render3d.GroundedSkyboxParams{}) {
			t.Fatalf("closed renderer returned non-default/mutated state: blur=%v int=%v envRot=%v skyRot=%v grounded=%+v",
				r.BackgroundBlurriness(), r.BackgroundIntensity(), r.EnvironmentRotation(), r.SkyboxRotation(), r.GroundedSkybox())
		}
	})

	t.Run("yaml_zero_background_intensity_black_backdrop_preserves_ibl", func(t *testing.T) {
		assets := scenemodel.NewAssets(fstest.MapFS{
			"env/cardinal.hdr":              {Data: makeCardinalHDRBytes(t)},
			"materials/matte.material.yaml": {Data: []byte("version: 1\ntype: material\nbaseColor: '#ffffff'\nmetallic: 0\nroughness: 1\n")},
		})
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Name:    "Zero BG Intensity YAML",
			Environment: &sceneformat.EnvironmentDoc{
				Sky:                 &sceneformat.SkyDoc{Kind: sceneformat.SkyHDR, HDR: "env/cardinal.hdr", RadianceSize: 32},
				BackgroundIntensity: sceneformat.Float32(0),
				AmbientIntensity:    sceneformat.Float32(0),
				IBLIntensity:        sceneformat.Float32(1),
				Tonemapping:         sceneformat.TonemapReinhard,
				Exposure:            sceneformat.Float32(1),
			},
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{ID: "cam", PosZ: 3, Camera: &sceneformat.Camera3DDoc{Current: true}},
					{ID: "ball", Mesh: sceneformat.MeshSphere, Material: "materials/matte.material.yaml"},
				},
			}},
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		const w, h = 48, 48
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "yaml-bg0"})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })

		if got := r.BackgroundIntensity(); got != 0 {
			t.Fatalf("initial BackgroundIntensity from YAML 0 = %v, want 0", got)
		}
		cam, ok := built.ActiveCamera(1)
		if !ok {
			t.Fatal("missing active camera")
		}
		render := func() *image.RGBA {
			if _, err := r.PrepareScene(cam); err != nil {
				t.Fatalf("PrepareScene: %v", err)
			}
			return renderEnvControlSoftFrame(t, sr, nil, func(pass *gpu.RenderPass) {
				r.Draw(pass)
				r.DrawSky(pass)
			})
		}

		img0 := render()
		bg0 := img0.RGBAAt(2, 2)
		ball0 := img0.RGBAAt(w/2, h/2)
		if bg0.R != 0 || bg0.G != 0 || bg0.B != 0 {
			t.Fatalf("YAML backgroundIntensity=0 backdrop = %v, want black", bg0)
		}
		if ball0.R == 0 && ball0.G == 0 && ball0.B == 0 {
			t.Fatal("expected IBL-lit sphere at center under backgroundIntensity=0, got black")
		}

		// Restoring intensity to 1 lights up the backdrop while keeping IBL on the sphere identical.
		r.SetBackgroundIntensity(1)
		img1 := render()
		if got := img1.RGBAAt(w/2, h/2); got != ball0 {
			t.Fatalf("sphere IBL changed between backgroundIntensity 0 and 1: %v vs %v", ball0, got)
		}
		if bg1 := img1.RGBAAt(2, 2); bg1.R < 100 && bg1.G < 100 && bg1.B < 100 {
			t.Fatalf("restored backgroundIntensity=1 backdrop = %v, want bright sky", bg1)
		}
		r.SetBackgroundIntensity(0)
		imgBack0 := render()
		if bgBack0 := imgBack0.RGBAAt(2, 2); bgBack0.R != 0 || bgBack0.G != 0 || bgBack0.B != 0 {
			t.Fatalf("runtime SetBackgroundIntensity(0) backdrop = %v, want black", bgBack0)
		}
	})

	t.Run("sky_color_clear_color_scales_with_background_intensity", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Name:    "SkyColor ClearColor",
			Environment: &sceneformat.EnvironmentDoc{
				Sky:         &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#cc6633"},
				Tonemapping: sceneformat.TonemapNone,
				Exposure:    sceneformat.Float32(1),
			},
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{ID: "cam", PosZ: 3, Camera: &sceneformat.Camera3DDoc{Current: true}},
				},
			}},
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "sky-color"})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })

		fallback := core.RGB(0x112233)
		c1 := r.ClearColor(fallback)
		r.SetBackgroundIntensity(0.25)
		cQ := r.ClearColor(fallback)
		r.SetBackgroundIntensity(0)
		c0 := r.ClearColor(fallback)

		redByte := func(c core.Color) uint8 { return uint8((c >> 24) & 0xff) }
		r1, rQ, r0 := redByte(c1), redByte(cQ), redByte(c0)
		if !(r1 > rQ+40 && rQ > 15 && c0 == core.RGB(0x000000)) {
			t.Fatalf("unexpected SkyColor ClearColor scaling: 1.0=%#08x (R=%d) 0.25=%#08x (R=%d) 0.0=%#08x (R=%d)", uint32(c1), r1, uint32(cQ), rQ, uint32(c0), r0)
		}
	})
}

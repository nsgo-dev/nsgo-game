package render3d_test

import (
	"errors"
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func makeQuadrantCookieImage(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	half := size / 2
	for y := range size {
		for x := range size {
			var c color.NRGBA
			switch {
			case x < half && y < half:
				c = color.NRGBA{R: 255, G: 32, B: 32, A: 255} // top-left: red
			case x >= half && y < half:
				c = color.NRGBA{R: 32, G: 255, B: 32, A: 255} // top-right: green
			case x < half && y >= half:
				c = color.NRGBA{R: 32, G: 64, B: 255, A: 255} // bottom-left: blue
			default:
				c = color.NRGBA{R: 240, G: 240, B: 240, A: 255} // bottom-right: white
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func makeCheckerCookieImage(size, cell int, hi, lo color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			if ((x/cell)+(y/cell))%2 == 0 {
				img.SetNRGBA(x, y, hi)
			} else {
				img.SetNRGBA(x, y, lo)
			}
		}
	}
	return img
}

func makeCookiePlaneMesh(w, d float32) render3d.Mesh {
	hw, hd := w*0.5, d*0.5
	n := math3d.Vec3{Y: 1}
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -hw, Y: 0, Z: -hd},
			{X: -hw, Y: 0, Z: hd},
			{X: hw, Y: 0, Z: hd},
			{X: hw, Y: 0, Z: -hd},
		},
		Normals: []math3d.Vec3{n, n, n, n},
		UVs: []math3d.Vec2{
			{X: 0, Y: 0},
			{X: 0, Y: 1},
			{X: 1, Y: 1},
			{X: 1, Y: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func TestSpotCookieValidation(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	tex, err := render3d.UploadTexture(nil, dev, makeQuadrantCookieImage(8), render3d.TextureUpload{SRGB: true, Projector: true})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}
	if err := tex.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	spot := render3d.SpotLight{
		Position:       math3d.Vec3{Y: 4},
		Direction:      math3d.Vec3{Y: -1},
		Color:          math3d.Vec3One(),
		Intensity:      4,
		Range:          10,
		OuterConeAngle: 0.6,
		Projector:      tex,
	}
	if err := spot.Validate(); !errors.Is(err, render3d.ErrInvalidLight) {
		t.Fatalf("SpotLight.Validate(closed projector) = %v, want ErrInvalidLight", err)
	}

	clSpot := render3d.NewSpotClusterLight(math3d.Vec3{Y: 4}, math3d.Vec3{Y: -1}, math3d.Vec3One(), 4, 10, 0.2, 0.6)
	clSpot.Projector = tex
	if err := clSpot.Validate(); !errors.Is(err, render3d.ErrInvalidClusterLight) {
		t.Fatalf("ClusterLight.Validate(closed projector) = %v, want ErrInvalidClusterLight", err)
	}

	validTex, err := render3d.UploadTexture(nil, dev, makeQuadrantCookieImage(8), render3d.TextureUpload{SRGB: true, Projector: true})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}
	defer validTex.Close()

	plainTex, err := render3d.UploadTexture(nil, dev, makeQuadrantCookieImage(8), render3d.TextureUpload{SRGB: true})
	if err != nil {
		t.Fatalf("UploadTexture without Projector: %v", err)
	}
	defer plainTex.Close()
	spot.Projector = plainTex
	if err := spot.Validate(); !errors.Is(err, render3d.ErrInvalidLight) {
		t.Fatalf("SpotLight.Validate(projector uploaded without TextureUpload.Projector) = %v, want ErrInvalidLight", err)
	}
	clSpot.Projector = plainTex
	if err := clSpot.Validate(); !errors.Is(err, render3d.ErrInvalidClusterLight) {
		t.Fatalf("ClusterLight.Validate(projector uploaded without TextureUpload.Projector) = %v, want ErrInvalidClusterLight", err)
	}
	if err := plainTex.UpdateImage(dev, makeQuadrantCookieImage(8)); err != nil {
		t.Fatalf("UpdateImage: %v", err)
	}
	if err := spot.Validate(); !errors.Is(err, render3d.ErrInvalidLight) {
		t.Fatalf("SpotLight.Validate after UpdateImage on a non-projector texture = %v, want ErrInvalidLight", err)
	}
	spot.Projector = validTex
	if err := spot.Validate(); err != nil {
		t.Fatalf("SpotLight.Validate(projector texture) = %v", err)
	}

	clPt := render3d.NewPointClusterLight(math3d.Vec3{Y: 2}, math3d.Vec3One(), 4, 10)
	clPt.Projector = validTex
	if err := clPt.Validate(); !errors.Is(err, render3d.ErrInvalidClusterLight) {
		t.Fatalf("ClusterLight.Validate(point with projector) = %v, want ErrInvalidClusterLight", err)
	}
	clArea, err := render3d.ClusterLightFromArea(render3d.AreaLight{Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, Right: math3d.Vec3{X: 1}, Width: 1, Height: 1, Color: math3d.Vec3One(), Intensity: 4, Range: 10})
	if err != nil {
		t.Fatalf("ClusterLightFromArea: %v", err)
	}
	clArea.Projector = plainTex
	if err := clArea.Validate(); !errors.Is(err, render3d.ErrInvalidClusterLight) {
		t.Fatalf("ClusterLight.Validate(area projector uploaded without TextureUpload.Projector) = %v, want ErrInvalidClusterLight", err)
	}
	clArea.Projector = validTex
	if err := clArea.Validate(); err != nil {
		t.Fatalf("ClusterLight.Validate(area with projector texture) = %v", err)
	}

	for _, bad := range []uint32{8, 100, 2048} {
		if _, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{}, render3d.LightBufferOptions{CookieTileSize: bad}); !errors.Is(err, render3d.ErrInvalidLight) {
			t.Errorf("NewLightBuffer(CookieTileSize=%d) = %v, want ErrInvalidLight", bad, err)
		}
		cfg := render3d.DefaultClusterConfig()
		cfg.CookieTileSize = bad
		if err := cfg.Validate(); !errors.Is(err, render3d.ErrInvalidClusterConfig) {
			t.Errorf("ClusterConfig{CookieTileSize:%d}.Validate() = %v, want ErrInvalidClusterConfig", bad, err)
		}
	}
}

func TestClusteredSpotCookieAtlasOverflowIsAnError(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	sys, err := render3d.NewClusteredLightSystem(nil, dev, render3d.DefaultClusterConfig())
	if err != nil {
		t.Fatalf("NewClusteredLightSystem: %v", err)
	}
	defer sys.Close()

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 6}, 12, 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
	lights := make([]render3d.ClusterLight, 0, render3d.MaxSpotLights+1)
	for i := range render3d.MaxSpotLights + 1 {
		tex, err := render3d.UploadTexture(nil, dev, makeQuadrantCookieImage(8), render3d.TextureUpload{SRGB: true, Projector: true})
		if err != nil {
			t.Fatalf("UploadTexture %d: %v", i, err)
		}
		defer tex.Close()
		l := render3d.NewSpotClusterLight(math3d.Vec3{X: float32(i) - 4, Y: 3}, math3d.Vec3{Y: -1}, math3d.Vec3One(), 4, 10, 0.2, 0.6)
		l.Projector = tex
		lights = append(lights, l)
	}

	if _, err := sys.UpdateCamera(dev, cam, 16, 16, render3d.LightRig{}, lights[:render3d.MaxSpotLights]); err != nil {
		t.Fatalf("UpdateCamera(%d distinct projectors) = %v, want nil", render3d.MaxSpotLights, err)
	}
	if _, err := sys.UpdateCamera(dev, cam, 16, 16, render3d.LightRig{}, lights); !errors.Is(err, render3d.ErrInvalidLight) {
		t.Fatalf("UpdateCamera(%d distinct projectors) = %v, want ErrInvalidLight", len(lights), err)
	}
}

func TestSpotCookieViewProjAndCPUReference(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	defer sr.Close()

	cookie, err := render3d.UploadTexture(nil, sr.Device(), makeQuadrantCookieImage(16), render3d.TextureUpload{SRGB: true, Projector: true})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}
	defer cookie.Close()

	spot := render3d.SpotLight{
		Position:       math3d.Vec3{Y: 4},
		Direction:      math3d.Vec3{Y: -1},
		Color:          math3d.Vec3One(),
		Intensity:      8,
		Range:          12,
		InnerConeAngle: 0.2,
		OuterConeAngle: math3d.DegToRad(35),
		Projector:      cookie,
	}

	gotVP := render3d.SpotCookieViewProj(spot)
	wantVP := render3d.SpotShadowViewProj(spot, render3d.DefaultLocalShadowNear, spot.Range)
	for i := range 16 {
		if !(math.Abs(float64(gotVP[i]-wantVP[i])) <= 1e-6) {
			t.Fatalf("SpotCookieViewProj[%d] = %v, want %v", i, gotVP[i], wantVP[i])
		}
	}

	wide := spot
	wide.OuterConeAngle = math.Pi / 2
	wideVP := render3d.SpotCookieViewProj(wide)
	for i, f := range wideVP {
		if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
			t.Fatalf("SpotCookieViewProj(pi/2)[%d] = %v, want finite", i, f)
		}
	}

	plain := spot
	plain.Projector = nil
	if got := render3d.EvaluateSpotCookie(plain, math3d.Vec3{}); got != (math3d.Vec3{X: 1, Y: 1, Z: 1}) {
		t.Fatalf("EvaluateSpotCookie(nil) = %v, want (1,1,1)", got)
	}

	if got := render3d.EvaluateSpotCookie(spot, math3d.Vec3{Y: 6}); got != (math3d.Vec3{}) {
		t.Fatalf("EvaluateSpotCookie(behind) = %v, want zero", got)
	}
	if got := render3d.EvaluateSpotCookie(spot, math3d.Vec3{X: 10, Y: 0, Z: 0}); got != (math3d.Vec3{}) {
		t.Fatalf("EvaluateSpotCookie(outside) = %v, want zero", got)
	}

	samples := []math3d.Vec3{
		{X: -1, Y: 0, Z: -1},
		{X: 1, Y: 0, Z: -1},
		{X: -1, Y: 0, Z: 1},
		{X: 1, Y: 0, Z: 1},
	}
	var sawRed, sawGreen, sawBlue, sawWhite bool
	for _, p := range samples {
		c := render3d.EvaluateSpotCookie(spot, p)
		switch {
		case c.X > 0.8 && c.Y < 0.05 && c.Z < 0.05:
			sawRed = true
		case c.Y > 0.8 && c.X < 0.05 && c.Z < 0.05:
			sawGreen = true
		case c.Z > 0.8 && c.X < 0.05 && c.Y < 0.1:
			sawBlue = true
		case c.X > 0.7 && c.Y > 0.7 && c.Z > 0.7:
			sawWhite = true
		default:
			t.Errorf("unexpected cookie sample at %v: %v", p, c)
		}
	}
	if !sawRed || !sawGreen || !sawBlue || !sawWhite {
		t.Fatalf("expected all 4 quadrants (R=%v G=%v B=%v W=%v)", sawRed, sawGreen, sawBlue, sawWhite)
	}
}

func TestSpotCookieGPUMatchesShadePointAndCachesUploads(t *testing.T) {
	const w, h = 128, 128
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	cookieImg := makeQuadrantCookieImage(64)
	cookie, err := render3d.UploadTexture(nil, dev, cookieImg, render3d.TextureUpload{Label: "quadrant", SRGB: true, Projector: true})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}
	defer cookie.Close()

	gpuMesh, err := render3d.UploadMesh(nil, dev, makeCookiePlaneMesh(8, 8), render3d.MeshUpload{Label: "plane"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer gpuMesh.Close()

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 6}, 6, float32(w)/h, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	camBuf.WriteCamera(cam)

	mat := render3d.PBRMaterial{BaseColor: math3d.Vec3One(), Metallic: 0, Roughness: 1}
	drawBuf, err := render3d.NewPBRDrawBuffer(nil, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat), false)
	if err != nil {
		t.Fatalf("NewPBRDrawBuffer: %v", err)
	}
	defer drawBuf.Close()

	rig := render3d.LightRig{
		Spot: []render3d.SpotLight{{
			Position:       math3d.Vec3{Y: 4},
			Direction:      math3d.Vec3{Y: -1},
			Color:          math3d.Vec3One(),
			Intensity:      12,
			Range:          12,
			InnerConeAngle: math3d.DegToRad(25),
			OuterConeAngle: math3d.DegToRad(35),
			Projector:      cookie,
		}},
	}
	lightBuf, err := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{Label: "lights", CookieTileSize: 64})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	defer lightBuf.Close()

	if got := lightBuf.CookieAtlasUploads(); got != 1 {
		t.Fatalf("initial CookieAtlasUploads = %d, want 1", got)
	}
	for range 5 {
		if err := lightBuf.Update(dev, rig); err != nil {
			t.Fatalf("Update: %v", err)
		}
	}
	if got := lightBuf.CookieAtlasUploads(); got != 1 {
		t.Fatalf("CookieAtlasUploads after repeated Updates = %d, want 1", got)
	}

	pipe, err := render3d.NewLitPBRPipeline(nil, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), gpu.FormatDepth24Plus)
	if err != nil {
		t.Fatalf("NewLitPBRPipeline: %v", err)
	}
	defer pipe.Close()

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	lightBuf.Bind(pass)
	pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
	gpuMesh.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	img := sr.Image()

	probeWorld := []math3d.Vec3{
		{X: -0.9, Y: 0, Z: -0.9},
		{X: 0.9, Y: 0, Z: -0.9},
		{X: -0.9, Y: 0, Z: 0.9},
		{X: 0.9, Y: 0, Z: 0.9},
		{X: 2.8, Y: 0, Z: 2.8},
	}
	vp := cam.ViewProj()
	for _, wp := range probeWorld {
		clip := vp.MulVec4(wp.Vec4(1))
		px := int(math.Floor(float64((clip.X/clip.W + 1) * 0.5 * w)))
		py := int(math.Floor(float64((1 - clip.Y/clip.W) * 0.5 * h)))
		got := img.RGBAAt(px, py)
		ndcX := (float32(px)+0.5)/w*2 - 1
		ndcY := 1 - (float32(py)+0.5)/h*2
		centerW := math3d.Vec3{X: ndcX * 3, Y: 0, Z: -ndcY * 3}
		wantLin := render3d.ShadePoint(centerW, math3d.Vec3{Y: 1}, math3d.Vec3{Y: 1}, mat, rig)
		wantSRGB := render3d.LinearToSRGB(wantLin)
		wantR := uint8(math.Round(float64(wantSRGB.X) * 255))
		wantG := uint8(math.Round(float64(wantSRGB.Y) * 255))
		wantB := uint8(math.Round(float64(wantSRGB.Z) * 255))
		diff := func(a, b uint8) int {
			d := int(a) - int(b)
			if d < 0 {
				return -d
			}
			return d
		}
		if diff(got.R, wantR) > 3 || diff(got.G, wantG) > 3 || diff(got.B, wantB) > 3 {
			t.Errorf("pixel (%d,%d) at world %v: GPU=(%d,%d,%d), CPU ShadePoint=(%d,%d,%d)", px, py, centerW, got.R, got.G, got.B, wantR, wantG, wantB)
		}
	}

	if err := cookie.UpdateImage(dev, makeCheckerCookieImage(64, 16, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, color.NRGBA{A: 255})); err != nil {
		t.Fatalf("UpdateImage: %v", err)
	}
	if err := lightBuf.Update(dev, rig); err != nil {
		t.Fatalf("Update after UpdateImage: %v", err)
	}
	if got := lightBuf.CookieAtlasUploads(); got != 2 {
		t.Fatalf("CookieAtlasUploads after UpdateImage = %d, want 2", got)
	}
}

func TestClusteredSpotCookiePerLightSelectionAndZeroAllocs(t *testing.T) {
	profiles := []struct {
		name string
		opts []nsgotest.Option
	}{
		{"full", nil},
		{"no-gpu-compute", []nsgotest.Option{nsgotest.NoGPUCompute()}},
	}
	for _, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			const w, h = 144, 72
			var (
				dev     *gpu.Device
				sys     *render3d.ClusteredLightSystem
				mesh    *render3d.GPUMesh
				camBuf  *render3d.CameraBuffer
				drawBuf *render3d.PBRDrawBuffer
				pipe    *gpu.Pipeline
				cookieA *render3d.GPUTexture
				cookieB *render3d.GPUTexture
				lights  []render3d.ClusterLight
				cam     = scene3d.NewOrthographicCamera(math3d.Vec3{Y: 6}, 6, float32(w)/h, 0.1, 20)
				mat     = render3d.PBRMaterial{BaseColor: math3d.Vec3One(), Metallic: 0, Roughness: 1}
			)
			cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})

			opts := append([]nsgotest.Option{nsgotest.Size(w, h), nsgotest.ManualFrames()}, prof.opts...)
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID:      "clustered-cookie-view",
					Style:       core.Style{Width: core.Pt(w), Height: core.Pt(h)},
					DepthFormat: gpu.FormatDepth24Plus,
					OnReady: func(d *gpu.Device) {
						dev = d
						var err error
						if cookieA, err = render3d.UploadTexture(cx, d, makeCheckerCookieImage(32, 8, color.NRGBA{R: 255, G: 30, B: 30, A: 255}, color.NRGBA{R: 0, G: 0, B: 0, A: 255}), render3d.TextureUpload{SRGB: true, Projector: true}); err != nil {
							t.Fatalf("UploadTexture A: %v", err)
						}
						if cookieB, err = render3d.UploadTexture(cx, d, makeCheckerCookieImage(32, 8, color.NRGBA{R: 30, G: 80, B: 255, A: 255}, color.NRGBA{R: 0, G: 0, B: 0, A: 255}), render3d.TextureUpload{SRGB: true, Projector: true}); err != nil {
							t.Fatalf("UploadTexture B: %v", err)
						}
						cfg := render3d.DefaultClusterConfig()
						cfg.CookieTileSize = 64
						if sys, err = render3d.NewClusteredLightSystem(cx, d, cfg); err != nil {
							t.Fatalf("NewClusteredLightSystem: %v", err)
						}
						if mesh, err = render3d.UploadMesh(cx, d, makeCookiePlaneMesh(14, 6), render3d.MeshUpload{}); err != nil {
							t.Fatalf("UploadMesh: %v", err)
						}
						if camBuf, err = render3d.NewCameraBuffer(cx, d); err != nil {
							t.Fatalf("NewCameraBuffer: %v", err)
						}
						if drawBuf, err = render3d.NewPBRDrawBuffer(cx, d, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat), false); err != nil {
							t.Fatalf("NewPBRDrawBuffer: %v", err)
						}
						if pipe, err = render3d.NewClusteredLitPBRPipeline(cx, d, camBuf.Layout(), sys, drawBuf.Layout(), gpu.FormatDepth24Plus); err != nil {
							t.Fatalf("NewClusteredLitPBRPipeline: %v", err)
						}
						spotA, _ := render3d.ClusterLightFromSpot(render3d.SpotLight{
							Position: math3d.Vec3{X: -4, Y: 3.5}, Direction: math3d.Vec3{Y: -1},
							Color: math3d.Vec3One(), Intensity: 14, Range: 10,
							InnerConeAngle: math3d.DegToRad(20), OuterConeAngle: math3d.DegToRad(30),
							Projector: cookieA,
						})
						spotB, _ := render3d.ClusterLightFromSpot(render3d.SpotLight{
							Position: math3d.Vec3{X: 0, Y: 3.5}, Direction: math3d.Vec3{Y: -1},
							Color: math3d.Vec3One(), Intensity: 14, Range: 10,
							InnerConeAngle: math3d.DegToRad(20), OuterConeAngle: math3d.DegToRad(30),
							Projector: cookieB,
						})
						spotPlain, _ := render3d.ClusterLightFromSpot(render3d.SpotLight{
							Position: math3d.Vec3{X: 4, Y: 3.5}, Direction: math3d.Vec3{Y: -1},
							Color: math3d.Vec3One(), Intensity: 14, Range: 10,
							InnerConeAngle: math3d.DegToRad(20), OuterConeAngle: math3d.DegToRad(30),
						})
						lights = []render3d.ClusterLight{spotA, spotB, spotPlain}
					},
					OnFrame: func(frame *gpu.Frame) {
						d := frame.Device()
						camBuf.WriteCamera(cam)
						if _, err := sys.UpdateCamera(d, cam, w, h, render3d.LightRig{}, lights); err != nil {
							t.Fatalf("UpdateCamera: %v", err)
						}
						pass := frame.BeginRenderPass(gpu.RenderPassDesc{
							ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
							DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
						})
						pass.SetPipeline(pipe)
						pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
						sys.Bind(pass)
						pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
						mesh.Draw(pass)
						pass.End()
						frame.Submit()
					},
				})
			}, opts...)
			app.Advance(16 * time.Millisecond)

			shot, err := app.GPUReadPixels("id:clustered-cookie-view")
			if err != nil {
				t.Fatalf("GPUReadPixels: %v", err)
			}
			if sys.CookieAtlasUploads() != 2 {
				t.Fatalf("CookieAtlasUploads = %d, want 2 (cookieA + cookieB)", sys.CookieAtlasUploads())
			}

			if prof.name == "full" && dev != nil {
				for range 5 {
					if _, err := sys.UpdateCamera(dev, cam, w, h, render3d.LightRig{}, lights); err != nil {
						t.Fatalf("repeated UpdateCamera: %v", err)
					}
				}
				if sys.CookieAtlasUploads() != 2 {
					t.Errorf("CookieAtlasUploads after repeated Updates = %d, want 2", sys.CookieAtlasUploads())
				}
				allocs := testing.AllocsPerRun(20, func() {
					_, _ = sys.UpdateCamera(nil, cam, w, h, render3d.LightRig{}, lights)
				})
				if allocs != 0 {
					t.Errorf("steady-state UpdateCamera(nil) with cookies allocs = %v, want 0", allocs)
				}
			}

			vp := cam.ViewProj()
			for _, wp := range []math3d.Vec3{
				{X: -4.4, Y: 0, Z: -0.4},
				{X: -3.6, Y: 0, Z: -0.4},
				{X: -0.4, Y: 0, Z: -0.4},
				{X: 0.4, Y: 0, Z: -0.4},
				{X: 4.0, Y: 0, Z: 0.0},
			} {
				clip := vp.MulVec4(wp.Vec4(1))
				px := int(math.Floor(float64((clip.X/clip.W + 1) * 0.5 * w)))
				py := int(math.Floor(float64((1 - clip.Y/clip.W) * 0.5 * h)))
				got := shot.RGBAAt(px, py)
				ndcX := (float32(px)+0.5)/w*2 - 1
				ndcY := 1 - (float32(py)+0.5)/h*2
				centerW := math3d.Vec3{X: ndcX * 6, Y: 0, Z: -ndcY * 3}
				wantLin := render3d.ShadeClusteredPoint(centerW, math3d.Vec3{Y: 1}, math3d.Vec3{Y: 1}, mat, render3d.LightRig{}, lights)
				wantSRGB := render3d.LinearToSRGB(wantLin)
				wantR := uint8(math.Round(float64(wantSRGB.X) * 255))
				wantG := uint8(math.Round(float64(wantSRGB.Y) * 255))
				wantB := uint8(math.Round(float64(wantSRGB.Z) * 255))
				absDiff := func(a, b uint8) int {
					if a > b {
						return int(a - b)
					}
					return int(b - a)
				}
				if absDiff(got.R, wantR) > 4 || absDiff(got.G, wantG) > 4 || absDiff(got.B, wantB) > 4 {
					t.Errorf("%s pixel (%d,%d) at %v: GPU=(%d,%d,%d), CPU=(%d,%d,%d)", prof.name, px, py, centerW, got.R, got.G, got.B, wantR, wantG, wantB)
				}
			}
		})
	}
}

func makeHalfSplitCookieImage(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	half := size / 2
	for y := range size {
		for x := range size {
			if x >= half {
				img.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
			} else {
				img.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 255})
			}
		}
	}
	return img
}

func TestSpotCookieRollCPUAndGPU(t *testing.T) {
	const w, h = 128, 128
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	cookie, err := render3d.UploadTexture(nil, dev, makeQuadrantCookieImage(64), render3d.TextureUpload{Label: "quadrant-roll", SRGB: true, Projector: true})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}
	defer cookie.Close()

	gpuMesh, err := render3d.UploadMesh(nil, dev, makeCookiePlaneMesh(8, 8), render3d.MeshUpload{Label: "plane"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer gpuMesh.Close()

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 6}, 6, float32(w)/h, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	camBuf.WriteCamera(cam)

	mat := render3d.PBRMaterial{BaseColor: math3d.Vec3One(), Metallic: 0, Roughness: 1}
	drawBuf, err := render3d.NewPBRDrawBuffer(nil, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat), false)
	if err != nil {
		t.Fatalf("NewPBRDrawBuffer: %v", err)
	}
	defer drawBuf.Close()

	lightBuf, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{}, render3d.LightBufferOptions{Label: "lights", CookieTileSize: 64})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	defer lightBuf.Close()

	pipe, err := render3d.NewLitPBRPipeline(nil, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), gpu.FormatDepth24Plus)
	if err != nil {
		t.Fatalf("NewLitPBRPipeline: %v", err)
	}
	defer pipe.Close()

	baseProbes := []math3d.Vec3{
		{X: -0.9, Y: 0, Z: -0.9}, // top-left (red at 0 deg)
		{X: 0.9, Y: 0, Z: -0.9},  // top-right (green at 0 deg)
		{X: -0.9, Y: 0, Z: 0.9},  // bottom-left (blue at 0 deg)
		{X: 0.9, Y: 0, Z: 0.9},   // bottom-right (white at 0 deg)
	}
	dir := math3d.Vec3{Y: -1}
	baseUp := math3d.Vec3{Z: -1} // local +Y after rotX = -pi/2

	baseSpot := render3d.SpotLight{
		Position:       math3d.Vec3{Y: 4},
		Direction:      dir,
		Up:             baseUp,
		Color:          math3d.Vec3One(),
		Intensity:      12,
		Range:          12,
		InnerConeAngle: math3d.DegToRad(25),
		OuterConeAngle: math3d.DegToRad(35),
		Projector:      cookie,
	}
	baseSamples := make([]math3d.Vec3, len(baseProbes))
	for i, p := range baseProbes {
		baseSamples[i] = render3d.EvaluateSpotCookie(baseSpot, p)
	}
	// Confirm canonical quadrant assignment at 0 degrees: red at (-X,-Z), green at (+X,-Z), blue at (-X,+Z), white at (+X,+Z).
	if !(baseSamples[0].X >= 0.8) || !(baseSamples[0].Y <= 0.05) ||
		!(baseSamples[1].Y >= 0.8) || !(baseSamples[1].X <= 0.05) ||
		!(baseSamples[2].Z >= 0.8) || !(baseSamples[2].X <= 0.05) ||
		!(baseSamples[3].X >= 0.7) || !(baseSamples[3].Y >= 0.7) || !(baseSamples[3].Z >= 0.7) {
		t.Fatalf("unexpected 0-deg quadrant samples: %v", baseSamples)
	}

	vp := cam.ViewProj()
	for _, deg := range []float32{0, 90, 180, 270} {
		qRoll := math3d.QuatFromAxisAngle(dir, math3d.DegToRad(deg))
		spot := baseSpot
		spot.Up = qRoll.RotateVec3(baseUp)

		// Verify CPU EvaluateSpotCookie rotates the projected cookie by exactly deg.
		for i, p0 := range baseProbes {
			pRot := qRoll.RotateVec3(p0)
			got := render3d.EvaluateSpotCookie(spot, pRot)
			want := baseSamples[i]
			if !(math.Abs(float64(got.X-want.X)) <= 1e-4) || !(math.Abs(float64(got.Y-want.Y)) <= 1e-4) || !(math.Abs(float64(got.Z-want.Z)) <= 1e-4) {
				t.Errorf("roll %v deg probe %d at %v: EvaluateSpotCookie = %v, want %v", deg, i, pRot, got, want)
			}
		}

		// Verify ClusterLightFromSpot propagates Up and matches SpotLight shading.
		cl, err := render3d.ClusterLightFromSpot(spot)
		if err != nil {
			t.Fatalf("ClusterLightFromSpot(%v deg): %v", deg, err)
		}
		if cl.Up != spot.Up {
			t.Fatalf("ClusterLightFromSpot(%v deg).Up = %v, want %v", deg, cl.Up, spot.Up)
		}

		// Verify GPU GPULightBuffer rendering matches CPU ShadePoint and ShadeClusteredPoint.
		rig := render3d.LightRig{Spot: []render3d.SpotLight{spot}}
		if err := lightBuf.Update(dev, rig); err != nil {
			t.Fatalf("lightBuf.Update(%v deg): %v", deg, err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		lightBuf.Bind(pass)
		pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
		gpuMesh.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer(%v deg): %v", deg, err)
		}
		img := sr.Image()

		for _, wp := range baseProbes {
			clip := vp.MulVec4(wp.Vec4(1))
			px := int(math.Floor(float64((clip.X/clip.W + 1) * 0.5 * w)))
			py := int(math.Floor(float64((1 - clip.Y/clip.W) * 0.5 * h)))
			got := img.RGBAAt(px, py)
			ndcX := (float32(px)+0.5)/w*2 - 1
			ndcY := 1 - (float32(py)+0.5)/h*2
			centerW := math3d.Vec3{X: ndcX * 3, Y: 0, Z: -ndcY * 3}
			wantRig := render3d.ShadePoint(centerW, math3d.Vec3{Y: 1}, math3d.Vec3{Y: 1}, mat, rig)
			wantCl := render3d.ShadeClusteredPoint(centerW, math3d.Vec3{Y: 1}, math3d.Vec3{Y: 1}, mat, render3d.LightRig{}, []render3d.ClusterLight{cl})
			if !(math.Abs(float64(wantRig.X-wantCl.X)) <= 1e-4) || !(math.Abs(float64(wantRig.Y-wantCl.Y)) <= 1e-4) || !(math.Abs(float64(wantRig.Z-wantCl.Z)) <= 1e-4) {
				t.Errorf("roll %v deg at %v: ShadePoint=%v != ShadeClusteredPoint=%v", deg, centerW, wantRig, wantCl)
			}
			wantSRGB := render3d.LinearToSRGB(wantRig)
			wantR := uint8(math.Round(float64(wantSRGB.X) * 255))
			wantG := uint8(math.Round(float64(wantSRGB.Y) * 255))
			wantB := uint8(math.Round(float64(wantSRGB.Z) * 255))
			absDiff := func(a, b uint8) int {
				if a > b {
					return int(a - b)
				}
				return int(b - a)
			}
			if absDiff(got.R, wantR) > 3 || absDiff(got.G, wantG) > 3 || absDiff(got.B, wantB) > 3 {
				t.Errorf("roll %v deg pixel (%d,%d) at %v: GPU=(%d,%d,%d), CPU=(%d,%d,%d)", deg, px, py, centerW, got.R, got.G, got.B, wantR, wantG, wantB)
			}
		}
	}
}

func TestClusteredSpotCookieRollGPUMatchesCPU(t *testing.T) {
	for _, prof := range []struct {
		name string
		opts []nsgotest.Option
	}{
		{"full", nil},
		{"no-gpu-compute", []nsgotest.Option{nsgotest.NoGPUCompute()}},
	} {
		t.Run(prof.name, func(t *testing.T) {
			const w, h = 96, 96
			var (
				sys     *render3d.ClusteredLightSystem
				mesh    *render3d.GPUMesh
				camBuf  *render3d.CameraBuffer
				drawBuf *render3d.PBRDrawBuffer
				pipe    *gpu.Pipeline
				cookie  *render3d.GPUTexture
				lights  []render3d.ClusterLight
				cam     = scene3d.NewOrthographicCamera(math3d.Vec3{Y: 6}, 6, 1, 0.1, 20)
				mat     = render3d.PBRMaterial{BaseColor: math3d.Vec3One(), Metallic: 0, Roughness: 1}
			)
			cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
			dir := math3d.Vec3{Y: -1}
			up90 := math3d.QuatFromAxisAngle(dir, math3d.DegToRad(90)).RotateVec3(math3d.Vec3{Z: -1})

			opts := append([]nsgotest.Option{nsgotest.Size(w, h), nsgotest.ManualFrames()}, prof.opts...)
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID:      "clustered-cookie-roll-view",
					Style:       core.Style{Width: core.Pt(w), Height: core.Pt(h)},
					DepthFormat: gpu.FormatDepth24Plus,
					OnReady: func(d *gpu.Device) {
						var err error
						if cookie, err = render3d.UploadTexture(cx, d, makeQuadrantCookieImage(64), render3d.TextureUpload{SRGB: true, Projector: true}); err != nil {
							t.Fatalf("UploadTexture: %v", err)
						}
						cfg := render3d.DefaultClusterConfig()
						cfg.CookieTileSize = 64
						if sys, err = render3d.NewClusteredLightSystem(cx, d, cfg); err != nil {
							t.Fatalf("NewClusteredLightSystem: %v", err)
						}
						if mesh, err = render3d.UploadMesh(cx, d, makeCookiePlaneMesh(8, 8), render3d.MeshUpload{}); err != nil {
							t.Fatalf("UploadMesh: %v", err)
						}
						if camBuf, err = render3d.NewCameraBuffer(cx, d); err != nil {
							t.Fatalf("NewCameraBuffer: %v", err)
						}
						if drawBuf, err = render3d.NewPBRDrawBuffer(cx, d, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat), false); err != nil {
							t.Fatalf("NewPBRDrawBuffer: %v", err)
						}
						if pipe, err = render3d.NewClusteredLitPBRPipeline(cx, d, camBuf.Layout(), sys, drawBuf.Layout(), gpu.FormatDepth24Plus); err != nil {
							t.Fatalf("NewClusteredLitPBRPipeline: %v", err)
						}
						cl, err := render3d.ClusterLightFromSpot(render3d.SpotLight{
							Position: math3d.Vec3{Y: 4}, Direction: dir, Up: up90,
							Color: math3d.Vec3One(), Intensity: 12, Range: 12,
							InnerConeAngle: math3d.DegToRad(25), OuterConeAngle: math3d.DegToRad(35),
							Projector: cookie,
						})
						if err != nil {
							t.Fatalf("ClusterLightFromSpot: %v", err)
						}
						lights = []render3d.ClusterLight{cl}
					},
					OnFrame: func(frame *gpu.Frame) {
						d := frame.Device()
						camBuf.WriteCamera(cam)
						if _, err := sys.UpdateCamera(d, cam, w, h, render3d.LightRig{}, lights); err != nil {
							t.Fatalf("UpdateCamera: %v", err)
						}
						pass := frame.BeginRenderPass(gpu.RenderPassDesc{
							ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
							DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
						})
						pass.SetPipeline(pipe)
						pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
						sys.Bind(pass)
						pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
						mesh.Draw(pass)
						pass.End()
						frame.Submit()
					},
				})
			}, opts...)
			app.Advance(16 * time.Millisecond)

			shot, err := app.GPUReadPixels("id:clustered-cookie-roll-view")
			if err != nil {
				t.Fatalf("GPUReadPixels: %v", err)
			}
			vp := cam.ViewProj()
			for _, wp := range []math3d.Vec3{
				{X: -0.9, Y: 0, Z: -0.9},
				{X: 0.9, Y: 0, Z: -0.9},
				{X: -0.9, Y: 0, Z: 0.9},
				{X: 0.9, Y: 0, Z: 0.9},
			} {
				clip := vp.MulVec4(wp.Vec4(1))
				px := int(math.Floor(float64((clip.X/clip.W + 1) * 0.5 * w)))
				py := int(math.Floor(float64((1 - clip.Y/clip.W) * 0.5 * h)))
				got := shot.RGBAAt(px, py)
				ndcX := (float32(px)+0.5)/w*2 - 1
				ndcY := 1 - (float32(py)+0.5)/h*2
				centerW := math3d.Vec3{X: ndcX * 3, Y: 0, Z: -ndcY * 3}
				wantLin := render3d.ShadeClusteredPoint(centerW, math3d.Vec3{Y: 1}, math3d.Vec3{Y: 1}, mat, render3d.LightRig{}, lights)
				wantSRGB := render3d.LinearToSRGB(wantLin)
				wantR := uint8(math.Round(float64(wantSRGB.X) * 255))
				wantG := uint8(math.Round(float64(wantSRGB.Y) * 255))
				wantB := uint8(math.Round(float64(wantSRGB.Z) * 255))
				absDiff := func(a, b uint8) int {
					if a > b {
						return int(a - b)
					}
					return int(b - a)
				}
				if absDiff(got.R, wantR) > 4 || absDiff(got.G, wantG) > 4 || absDiff(got.B, wantB) > 4 {
					t.Errorf("%s pixel (%d,%d) at %v: GPU=(%d,%d,%d), CPU=(%d,%d,%d)", prof.name, px, py, centerW, got.R, got.G, got.B, wantR, wantG, wantB)
				}
			}
		})
	}
}

func TestSpotCookieVerticalSweepNoFlip(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	defer sr.Close()

	cookie, err := render3d.UploadTexture(nil, sr.Device(), makeHalfSplitCookieImage(32), render3d.TextureUpload{SRGB: true, Projector: true})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}
	defer cookie.Close()

	// Sweep rotX continuously from -1.4 through -pi/2, crossing |dir.Y| = 0.99 (~ -1.429).
	// The right half of the cookie (white) must stay on world +X with zero 90/180-degree flip.
	const steps = 24
	var prevVP math3d.Mat4
	for i := 0; i <= steps; i++ {
		rotX := float32(-1.4) + float32(i)/steps*(float32(-math.Pi/2)-float32(-1.4))
		q := math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, rotX)
		dir := q.RotateVec3(math3d.Vec3Forward())
		up := q.RotateVec3(math3d.Vec3Up())

		spot := render3d.SpotLight{
			Position:       math3d.Vec3{Y: 2},
			Direction:      dir,
			Up:             up,
			Color:          math3d.Vec3One(),
			Intensity:      10,
			Range:          12,
			InnerConeAngle: math3d.DegToRad(30),
			OuterConeAngle: math3d.DegToRad(60),
			Projector:      cookie,
		}
		vp := render3d.SpotCookieViewProj(spot)
		if i > 0 {
			maxDelta := float32(0)
			for k := range 16 {
				d := float32(math.Abs(float64(vp[k] - prevVP[k])))
				maxDelta = max(maxDelta, d)
			}
			if !(maxDelta <= 0.25) {
				t.Fatalf("step %d (rotX=%v, dir.Y=%v): discontinuous jump in SpotCookieViewProj (maxDelta=%v)", i, rotX, dir.Y, maxDelta)
			}
		}
		prevVP = vp

		// Intersect the spot axis with the y = 0 floor plane: t = -pos.Y / dir.Y.
		floorCenter := spot.Position.Add(dir.Scale(-spot.Position.Y / dir.Y))
		lit := render3d.EvaluateSpotCookie(spot, floorCenter.Add(math3d.Vec3{X: 0.4}))
		dark := render3d.EvaluateSpotCookie(spot, floorCenter.Add(math3d.Vec3{X: -0.4}))
		if !(lit.X >= 0.9) || !(lit.Y >= 0.9) || !(lit.Z >= 0.9) {
			t.Errorf("step %d (rotX=%v, dir.Y=%v): +X half = %v, want bright white", i, rotX, dir.Y, lit)
		}
		if !(dark.X <= 0.05) || !(dark.Y <= 0.05) || !(dark.Z <= 0.05) {
			t.Errorf("step %d (rotX=%v, dir.Y=%v): -X half = %v, want dark black", i, rotX, dir.Y, dark)
		}
	}
}

func TestSpotCookieUpFallbacksAndUnchangedPaths(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	defer sr.Close()

	cookie, err := render3d.UploadTexture(nil, sr.Device(), makeQuadrantCookieImage(16), render3d.TextureUpload{SRGB: true, Projector: true})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}
	defer cookie.Close()

	nan := float32(math.NaN())
	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))

	for _, dir := range []math3d.Vec3{
		{X: 0, Y: -1, Z: 0},               // |dir.Y| > 0.99
		{X: 0.2, Y: -0.8, Z: -0.56568542}, // |dir.Y| <= 0.99
	} {
		base := render3d.SpotLight{
			Position:       math3d.Vec3{Y: 4},
			Direction:      dir,
			Color:          math3d.Vec3One(),
			Intensity:      10,
			Range:          12,
			InnerConeAngle: 0.2,
			OuterConeAngle: math3d.DegToRad(35),
			Projector:      cookie,
		}
		wantFallback := render3d.SpotCookieViewProj(base)
		wantShadow := render3d.SpotShadowViewProj(base, render3d.DefaultLocalShadowNear, base.Range)
		for i := range 16 {
			if !(math.Abs(float64(wantFallback[i]-wantShadow[i])) <= 1e-6) {
				t.Fatalf("dir %v: zero-Up SpotCookieViewProj[%d] = %v, want SpotShadowViewProj %v", dir, i, wantFallback[i], wantShadow[i])
			}
		}

		// Non-finite, zero, tiny, and collinear/nearly-collinear Up must all fall back cleanly with no NaNs.
		fallbackUps := []math3d.Vec3{
			{},
			{X: nan, Y: 1, Z: 0},
			{X: 0, Y: posInf, Z: 0},
			{X: 0, Y: 0, Z: negInf},
			{X: 0, Y: 0, Z: -1e-20},
			dir,
			dir.Neg(),
			dir.Scale(5),
			dir.Add(math3d.Vec3{X: 1e-8}),
			dir.Add(math3d.Vec3{X: 1e-7}),
		}
		for idx, badUp := range fallbackUps {
			s := base
			s.Up = badUp
			got := render3d.SpotCookieViewProj(s)
			for i, f := range got {
				if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
					t.Fatalf("dir %v fallback[%d] (Up=%v): element %d is %v", dir, idx, badUp, i, f)
				}
				if !(math.Abs(float64(f-wantFallback[i])) <= 1e-6) {
					t.Errorf("dir %v fallback[%d] (Up=%v): VP[%d] = %v, want fallback %v", dir, idx, badUp, i, f, wantFallback[i])
					break
				}
			}
			c := render3d.EvaluateSpotCookie(s, math3d.Vec3{X: 0.5, Y: 0, Z: -0.5})
			if math.IsNaN(float64(c.X)) || math.IsNaN(float64(c.Y)) || math.IsNaN(float64(c.Z)) {
				t.Fatalf("dir %v fallback[%d]: EvaluateSpotCookie returned NaN %v", dir, idx, c)
			}
		}
	}

	// Unnormalized, huge, tiny, tilted, and negative Up vectors behave cleanly.
	unitSpot := render3d.SpotLight{
		Position:       math3d.Vec3{Y: 4},
		Direction:      math3d.Vec3{Y: -1},
		Up:             math3d.Vec3{Z: -1},
		Color:          math3d.Vec3One(),
		Intensity:      10,
		Range:          12,
		InnerConeAngle: 0.2,
		OuterConeAngle: math3d.DegToRad(35),
		Projector:      cookie,
	}
	wantUnit := render3d.SpotCookieViewProj(unitSpot)
	for _, scaledUp := range []math3d.Vec3{
		{Z: -50},
		{Z: -1e20},
		{Z: -1e-4},
		{Y: -3, Z: -1}, // tilted toward Direction, projects to (0, 0, -1)
	} {
		s := unitSpot
		s.Up = scaledUp
		got := render3d.SpotCookieViewProj(s)
		for i := range 16 {
			if !(math.Abs(float64(got[i]-wantUnit[i])) <= 1e-5) {
				t.Errorf("Up=%v: VP[%d] = %v, want %v", scaledUp, i, got[i], wantUnit[i])
				break
			}
		}
	}

	// Negative Up flips the cookie 180 degrees relative to +Up.
	negSpot := unitSpot
	negSpot.Up = unitSpot.Up.Neg()
	posSample := render3d.EvaluateSpotCookie(unitSpot, math3d.Vec3{X: 0.8, Y: 0, Z: -0.8})
	negSample := render3d.EvaluateSpotCookie(negSpot, math3d.Vec3{X: -0.8, Y: 0, Z: 0.8})
	if !(math.Abs(float64(posSample.X-negSample.X)) <= 1e-4) || !(math.Abs(float64(posSample.Y-negSample.Y)) <= 1e-4) || !(math.Abs(float64(posSample.Z-negSample.Z)) <= 1e-4) {
		t.Errorf("negative Up 180-deg sample = %v, want %v", negSample, posSample)
	}

	// Zero, non-finite, and huge Direction vectors must produce finite SpotCookieViewProj matrices (falling back to (0, -1, 0) when degenerate/non-finite) without NaN leaks.
	downFallback := render3d.SpotCookieViewProj(render3d.SpotLight{
		Position:       math3d.Vec3{Y: 4},
		Direction:      math3d.Vec3{Y: -1},
		Up:             math3d.Vec3{Z: -1},
		Color:          math3d.Vec3One(),
		Intensity:      10,
		Range:          12,
		InnerConeAngle: 0.2,
		OuterConeAngle: math3d.DegToRad(35),
		Projector:      cookie,
	})
	for idx, testDir := range []math3d.Vec3{
		{},
		{X: nan, Y: -1, Z: 0},
		{X: 0, Y: posInf, Z: 0},
		{X: 0, Y: negInf, Z: 0},
		{X: 0, Y: -1e20, Z: 0},
	} {
		s := render3d.SpotLight{
			Position:       math3d.Vec3{Y: 4},
			Direction:      testDir,
			Up:             math3d.Vec3{Z: -1},
			Color:          math3d.Vec3One(),
			Intensity:      10,
			Range:          12,
			InnerConeAngle: 0.2,
			OuterConeAngle: math3d.DegToRad(35),
			Projector:      cookie,
		}
		got := render3d.SpotCookieViewProj(s)
		for i, f := range got {
			if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
				t.Fatalf("dirCase[%d] (Direction=%v): VP[%d] = %v, want finite", idx, testDir, i, f)
			}
			if !(math.Abs(float64(f-downFallback[i])) <= 1e-5) {
				t.Errorf("dirCase[%d] (Direction=%v): VP[%d] = %v, want (0,-1,0) VP %v", idx, testDir, i, f, downFallback[i])
				break
			}
		}
		c := render3d.EvaluateSpotCookie(s, math3d.Vec3{X: 0.5, Y: 0, Z: -0.5})
		if math.IsNaN(float64(c.X)) || math.IsNaN(float64(c.Y)) || math.IsNaN(float64(c.Z)) {
			t.Fatalf("dirCase[%d] (Direction=%v): EvaluateSpotCookie returned NaN %v", idx, testDir, c)
		}
	}

	// Non-finite Position or worldPos must return (0, 0, 0) instead of sampling texel (0, 0) (which is red).
	for idx, badPos := range []math3d.Vec3{
		{X: nan, Y: 4},
		{Y: posInf},
		{Z: negInf},
	} {
		badLight := unitSpot
		badLight.Position = badPos
		if got := render3d.EvaluateSpotCookie(badLight, math3d.Vec3{X: 0.5, Y: 0, Z: -0.5}); got != (math3d.Vec3{}) {
			t.Errorf("non-finite Position[%d] (%v): EvaluateSpotCookie = %v, want zero", idx, badPos, got)
		}
		if got := render3d.EvaluateSpotCookie(unitSpot, badPos); got != (math3d.Vec3{}) {
			t.Errorf("non-finite worldPos[%d] (%v): EvaluateSpotCookie = %v, want zero", idx, badPos, got)
		}
	}

	// Shadow maps and unprojected spot lights must be completely unchanged by Up.
	rolled := unitSpot
	rolled.Up = math3d.Vec3{X: 1}
	shadowBase := render3d.SpotShadowViewProj(unitSpot, render3d.DefaultLocalShadowNear, unitSpot.Range)
	shadowRolled := render3d.SpotShadowViewProj(rolled, render3d.DefaultLocalShadowNear, rolled.Range)
	if shadowBase != shadowRolled {
		t.Fatalf("SpotShadowViewProj changed when Up changed: %v vs %v", shadowBase, shadowRolled)
	}

	plainA := unitSpot
	plainA.Projector = nil
	plainA.Up = math3d.Vec3{}
	plainB := plainA
	plainB.Up = math3d.Vec3{X: 1}
	mat := render3d.PBRMaterial{BaseColor: math3d.Vec3One(), Metallic: 0, Roughness: 0.6}
	p := math3d.Vec3{X: 0.6, Y: 0, Z: -0.4}
	if plainA.Attenuation(p) != plainB.Attenuation(p) {
		t.Errorf("unprojected SpotLight.Attenuation changed with Up")
	}
	if render3d.ShadePoint(p, math3d.Vec3{Y: 1}, math3d.Vec3{Y: 1}, mat, render3d.LightRig{Spot: []render3d.SpotLight{plainA}}) !=
		render3d.ShadePoint(p, math3d.Vec3{Y: 1}, math3d.Vec3{Y: 1}, mat, render3d.LightRig{Spot: []render3d.SpotLight{plainB}}) {
		t.Errorf("unprojected ShadePoint changed with Up")
	}
	clA, _ := render3d.ClusterLightFromSpot(plainA)
	clB, _ := render3d.ClusterLightFromSpot(plainB)
	if render3d.ShadeClusteredPoint(p, math3d.Vec3{Y: 1}, math3d.Vec3{Y: 1}, mat, render3d.LightRig{}, []render3d.ClusterLight{clA}) !=
		render3d.ShadeClusteredPoint(p, math3d.Vec3{Y: 1}, math3d.Vec3{Y: 1}, mat, render3d.LightRig{}, []render3d.ClusterLight{clB}) {
		t.Errorf("unprojected ShadeClusteredPoint changed with Up")
	}
}

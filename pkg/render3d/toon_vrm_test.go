package render3d_test

import (
	"image"
	"image/color"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func vrmSolidNRGBA(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func renderToonQuadPixel(t *testing.T, sr *gpu.SoftwareRenderer, mat render3d.ToonMaterial, light render3d.ToonLight, quadNormal math3d.Vec3) color.NRGBA {
	t.Helper()
	dev := sr.Device()

	defaults := toonDefaults(t, nil, dev, false)
	defer func() { _ = defaults.Close() }()
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3}, math3d.DegToRad(45), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer func() { _ = camBuf.Close() }()
	camBuf.WriteCamera(cam)

	tr, err := render3d.NewToonRenderer(nil, dev, render3d.ToonRendererOptions{
		CameraLayout: camBuf.Layout(),
		ColorFormat:  dev.SurfaceFormat(),
		DepthFormat:  gpu.FormatDepth24Plus,
		DoubleSided:  true,
	})
	if err != nil {
		t.Fatalf("NewToonRenderer: %v", err)
	}
	defer func() { _ = tr.Close() }()
	gpuMat, err := tr.NewMaterial(nil, dev, defaults, mat, "vrm-toon")
	if err != nil {
		t.Fatalf("NewMaterial: %v", err)
	}
	defer func() { _ = gpuMat.Close() }()

	n := quadNormal.Norm()
	mesh := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -2, Y: -2, Z: 0},
			{X: 2, Y: -2, Z: 0},
			{X: 2, Y: 2, Z: 0},
			{X: -2, Y: 2, Z: 0},
		},
		Normals: []math3d.Vec3{n, n, n, n},
		UVs: []math3d.Vec2{
			{X: 0, Y: 1},
			{X: 1, Y: 1},
			{X: 1, Y: 0},
			{X: 0, Y: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	gpuMesh, err := render3d.UploadMesh(nil, dev, mesh, render3d.MeshUpload{Label: "quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer func() { _ = gpuMesh.Close() }()

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	tr.Begin()
	if err := tr.Draw(dev, pass, camBuf.BindGroup(), light, render3d.ToonDraw{
		Mesh:      gpuMesh,
		Material:  gpuMat,
		Transform: math3d.Mat4Identity(),
	}); err != nil {
		t.Fatalf("ToonRenderer.Draw: %v", err)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	img := sr.Image()
	b := img.Bounds()
	px := img.RGBAAt(b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2)
	return color.NRGBA(px)
}

func TestToonVRMMToonExtendedPropertiesGPU(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	backLight := render3d.ToonLight{
		Key: render3d.DirectionalLight{
			Direction: math3d.Vec3{Z: 1}, // shines along +Z, so +Z facing quad is in shadow (N·L = -1)
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 1,
		},
	}
	frontLight := render3d.ToonLight{
		Key: render3d.DirectionalLight{
			Direction: math3d.Vec3{Z: -1}, // shines onto +Z quad (N·L = +1)
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 1,
		},
	}

	// 1. ShadeMultiplyTexture modulates shaded color cleanly.
	blueShadeTex, err := render3d.UploadTexture(nil, dev, vrmSolidNRGBA(2, 2, color.NRGBA{R: 0, G: 0, B: 255, A: 255}), render3d.TextureUpload{SRGB: true})
	if err != nil {
		t.Fatalf("UploadTexture shade: %v", err)
	}
	defer func() { _ = blueShadeTex.Close() }()
	matShade := render3d.ToonMaterial{
		BaseColorFactor:      [4]float32{1, 1, 1, 1},
		ShadowColor:          [3]float32{1, 1, 1},
		Bands:                2,
		ShadeMultiplyTexture: blueShadeTex,
	}
	pxShade := renderToonQuadPixel(t, sr, matShade, backLight, math3d.Vec3{Z: 1})
	if pxShade.B < 240 || pxShade.R > 15 || pxShade.G > 15 {
		t.Errorf("ShadeMultiplyTexture blue pixel = %+v, want blue", pxShade)
	}

	// 2. ShadingShiftTexture shifts a shadowed surface into the lit band.
	whiteShiftTex, err := render3d.UploadTexture(nil, dev, vrmSolidNRGBA(2, 2, color.NRGBA{R: 255, G: 255, B: 255, A: 255}), render3d.TextureUpload{})
	if err != nil {
		t.Fatalf("UploadTexture shift: %v", err)
	}
	defer func() { _ = whiteShiftTex.Close() }()
	matNoShift := render3d.ToonMaterial{
		BaseColorFactor: [4]float32{1, 1, 1, 1},
		ShadowColor:     [3]float32{0.1, 0.1, 0.1},
		Bands:           2,
	}
	// Light at grazing angle (N·L = 0.25 < 0.5 -> dark band).
	grazingLight := render3d.ToonLight{
		Key: render3d.DirectionalLight{
			Direction: math3d.Vec3{X: 0.968, Z: -0.25}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 1,
		},
	}
	pxDark := renderToonQuadPixel(t, sr, matNoShift, grazingLight, math3d.Vec3{Z: 1})
	matShift := matNoShift
	matShift.ShadingShiftTexture = whiteShiftTex
	matShift.ShadingShiftTextureScale = 0.5 // 0.25 + 0.5 = 0.75 > 0.5 -> lit band!
	pxLit := renderToonQuadPixel(t, sr, matShift, grazingLight, math3d.Vec3{Z: 1})
	if pxLit.R <= pxDark.R+100 {
		t.Errorf("ShadingShiftTexture did not lift pixel into lit band: dark=%+v lit=%+v", pxDark, pxLit)
	}

	// 3. MatcapTexture + MatcapFactor adds view-space spherical normal color.
	greenMatcapTex, err := render3d.UploadTexture(nil, dev, vrmSolidNRGBA(2, 2, color.NRGBA{R: 0, G: 255, B: 0, A: 255}), render3d.TextureUpload{SRGB: true})
	if err != nil {
		t.Fatalf("UploadTexture matcap: %v", err)
	}
	defer func() { _ = greenMatcapTex.Close() }()
	matMatcap := render3d.ToonMaterial{
		BaseColorFactor: [4]float32{0, 0, 0, 1},
		Bands:           2,
		MatcapTexture:   greenMatcapTex,
		MatcapFactor:    [3]float32{1, 1, 1},
	}
	pxMatcap := renderToonQuadPixel(t, sr, matMatcap, frontLight, math3d.Vec3{Z: 1})
	if pxMatcap.G < 240 || pxMatcap.R > 15 || pxMatcap.B > 15 {
		t.Errorf("MatcapTexture green pixel = %+v, want green", pxMatcap)
	}

	// 4. RimMultiplyTexture modulates Fresnel rim color.
	redRimTex, err := render3d.UploadTexture(nil, dev, vrmSolidNRGBA(2, 2, color.NRGBA{R: 255, G: 0, B: 0, A: 255}), render3d.TextureUpload{SRGB: true})
	if err != nil {
		t.Fatalf("UploadTexture rim: %v", err)
	}
	defer func() { _ = redRimTex.Close() }()
	matRim := render3d.ToonMaterial{
		BaseColorFactor:    [4]float32{0, 0, 0, 1},
		Bands:              2,
		RimColor:           [3]float32{1, 1, 1},
		RimThreshold:       0.2,
		RimMultiplyTexture: redRimTex,
	}
	// Normal tilted away from view (+X, slight +Z) gives high Fresnel (1 - N·V > 0.5).
	pxRim := renderToonQuadPixel(t, sr, matRim, backLight, math3d.Vec3{X: 0.95, Z: 0.31}.Norm())
	if pxRim.R < 240 || pxRim.G > 15 || pxRim.B > 15 {
		t.Errorf("RimMultiplyTexture red pixel = %+v, want red", pxRim)
	}

	// 5. UVAnimation scroll modulated by UVAnimationMaskTexture.b visibly shifts sampled texel.
	splitImg := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			if x < 2 {
				splitImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
			} else {
				splitImg.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 255, A: 255})
			}
		}
	}
	splitTex, err := render3d.UploadTexture(nil, dev, splitImg, render3d.TextureUpload{SRGB: true})
	if err != nil {
		t.Fatalf("UploadTexture split: %v", err)
	}
	defer func() { _ = splitTex.Close() }()
	nearRepeat, err := render3d.NewGPUSampler(nil, dev, render3d.SamplerOptions{
		MinFilter: gpu.FilterNearest, MagFilter: gpu.FilterNearest,
		AddressU: gpu.AddressRepeat, AddressV: gpu.AddressRepeat,
	})
	if err != nil {
		t.Fatalf("NewGPUSampler: %v", err)
	}
	defer func() { _ = nearRepeat.Close() }()
	// Center of quad has UV=(0.5, 0.5) -> blue half at t=0; scrollX=+0.5 at t=1 wraps to UV.x=1.0 -> red half!
	matUV0 := render3d.ToonMaterial{
		BaseColorFactor:    [4]float32{1, 1, 1, 1},
		BaseColorTexture:   splitTex,
		BaseColorSampler:   nearRepeat,
		Bands:              2,
		UVAnimationScrollX: 0.5,
		UVAnimationTime:    0.0,
	}
	pxT0 := renderToonQuadPixel(t, sr, matUV0, frontLight, math3d.Vec3{Z: 1})
	matUV1 := matUV0
	matUV1.UVAnimationTime = 1.2
	pxT1 := renderToonQuadPixel(t, sr, matUV1, frontLight, math3d.Vec3{Z: 1})
	if pxT0 == pxT1 {
		t.Errorf("UVAnimation did not shift sampled pixel between t=0 (%+v) and t=1.2 (%+v)", pxT0, pxT1)
	}
	// Verify mask blue=0 freezes UV animation at t=1.2.
	zeroMaskTex, err := render3d.UploadTexture(nil, dev, vrmSolidNRGBA(2, 2, color.NRGBA{R: 255, G: 255, B: 0, A: 255}), render3d.TextureUpload{})
	if err != nil {
		t.Fatalf("UploadTexture zeroMask: %v", err)
	}
	defer func() { _ = zeroMaskTex.Close() }()
	matUVMasked := matUV1
	matUVMasked.UVAnimationMaskTexture = zeroMaskTex
	pxMasked := renderToonQuadPixel(t, sr, matUVMasked, frontLight, math3d.Vec3{Z: 1})
	if pxMasked != pxT0 {
		t.Errorf("UVAnimationMaskTexture(b=0) pixel = %+v, want unchanged t=0 pixel %+v", pxMasked, pxT0)
	}

	// 6. RimLightingMixFactor blends rim color with scene lighting (0 = unlit white, 1 = red key light).
	redLight := render3d.ToonLight{
		Key: render3d.DirectionalLight{
			Direction: math3d.Vec3{Z: -1},
			Color:     math3d.Vec3{X: 1, Y: 0, Z: 0},
			Intensity: 1,
		},
	}
	matRimUnlit := render3d.ToonMaterial{
		BaseColorFactor:      [4]float32{0, 0, 0, 1},
		Bands:                2,
		RimColor:             [3]float32{1, 1, 1},
		RimThreshold:         0.2,
		RimLightingMixFactor: 0,
	}
	matRimLit := matRimUnlit
	matRimLit.RimLightingMixFactor = 1
	// N·L = 0.714 >= 0.5 (lit band = 1) while 1 - N·V = 0.286 >= RimThreshold (0.2).
	grazingN := math3d.Vec3{X: 0.7, Z: 0.714}.Norm()
	pxRimUnlit := renderToonQuadPixel(t, sr, matRimUnlit, redLight, grazingN)
	pxRimLit := renderToonQuadPixel(t, sr, matRimLit, redLight, grazingN)
	if pxRimUnlit.G < 200 || pxRimUnlit.B < 200 {
		t.Errorf("RimLightingMixFactor=0 pixel = %+v, want white unlit rim", pxRimUnlit)
	}
	if pxRimLit.R < 200 || pxRimLit.G > 20 || pxRimLit.B > 20 {
		t.Errorf("RimLightingMixFactor=1 under red light pixel = %+v, want red-tinted rim", pxRimLit)
	}
	// Verify CPU EvaluateToon parity for RimLightingMixFactor.
	evalLit := render3d.EvaluateToon(matRimLit, render3d.ToonEvalInput{
		Normal:     grazingN,
		ToLight:    math3d.Vec3{Z: 1},
		ViewDir:    math3d.Vec3{Z: 1},
		LightColor: math3d.Vec3{X: 1, Y: 0, Z: 0},
	})
	if !(evalLit[0] >= 0.9) || !(evalLit[1] <= 0.01) || !(evalLit[2] <= 0.01) {
		t.Errorf("EvaluateToon(RimLightingMixFactor=1) = %v, want ~(1, 0, 0)", evalLit)
	}
}

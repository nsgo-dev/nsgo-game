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

func mcMakeGradientMatcapImage(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		v := (float64(y) + 0.5) / float64(size)
		for x := range size {
			u := (float64(x) + 0.5) / float64(size)
			r := uint8(math.Round(math.Max(0, math.Min(1, u)) * 255))
			g := uint8(math.Round(math.Max(0, math.Min(1, 1.0-v)) * 255))
			b := uint8(math.Round(math.Max(0, math.Min(1, 0.25+0.5*u*v)) * 255))
			img.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: 255})
		}
	}
	return img
}

func mcSRGBByteToLinear(b uint8) float32 {
	s := float64(b) / 255.0
	if s <= 0.04045 {
		return float32(s / 12.92)
	}
	return float32(math.Pow((s+0.055)/1.055, 2.4))
}

func mcSampleNRGBALinear(img *image.NRGBA, uv math3d.Vec2) [4]float32 {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	fx := float64(uv.X)*float64(w) - 0.5
	fy := float64(uv.Y)*float64(h) - 0.5
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	tx := float32(fx - float64(x0))
	ty := float32(fy - float64(y0))
	clampI := func(v, hi int) int {
		if v < 0 {
			return 0
		}
		if v > hi {
			return hi
		}
		return v
	}
	at := func(x, y int) [4]float32 {
		c := img.NRGBAAt(clampI(x, w-1), clampI(y, h-1))
		return [4]float32{
			mcSRGBByteToLinear(c.R),
			mcSRGBByteToLinear(c.G),
			mcSRGBByteToLinear(c.B),
			float32(c.A) / 255.0,
		}
	}
	c00 := at(x0, y0)
	c10 := at(x0+1, y0)
	c01 := at(x0, y0+1)
	c11 := at(x0+1, y0+1)
	var out [4]float32
	for i := range 4 {
		top := c00[i]*(1-tx) + c10[i]*tx
		bot := c01[i]*(1-tx) + c11[i]*tx
		out[i] = top*(1-ty) + bot*ty
	}
	return out
}

func mcQuadMesh(normal math3d.Vec3, flipWinding bool) render3d.Mesh {
	n := normal.Norm()
	pos := []math3d.Vec3{
		{X: -1, Y: -1, Z: 0},
		{X: 1, Y: -1, Z: 0},
		{X: 1, Y: 1, Z: 0},
		{X: -1, Y: 1, Z: 0},
	}
	nrms := []math3d.Vec3{n, n, n, n}
	uvs := []math3d.Vec2{
		{X: 0, Y: 1},
		{X: 1, Y: 1},
		{X: 1, Y: 0},
		{X: 0, Y: 0},
	}
	indices := []uint32{0, 1, 2, 0, 2, 3}
	if flipWinding {
		indices = []uint32{0, 2, 1, 0, 3, 2}
	}
	return render3d.Mesh{
		Positions: pos,
		Normals:   nrms,
		UVs:       uvs,
		Indices:   indices,
	}
}

func mcReadbackRGBA8(t *testing.T, dev *gpu.Device, tex *gpu.Texture) *image.RGBA {
	t.Helper()
	d := tex.Desc()
	var (
		img     *image.RGBA
		readErr error
		done    bool
	)
	dev.ReadTexture(tex, gpu.TextureRegion{Width: d.Width, Height: d.Height}, func(b []byte, err error) {
		readErr = err
		done = true
		if err == nil {
			img = image.NewRGBA(image.Rect(0, 0, int(d.Width), int(d.Height)))
			copy(img.Pix, b)
		}
	})
	if !done {
		t.Fatal("ReadTexture did not complete synchronously")
	}
	if readErr != nil {
		t.Fatalf("ReadTexture: %v", readErr)
	}
	return img
}

func mcSoftwarePassDesc(clear core.Color, clearDepth float32) gpu.RenderPassDesc {
	return gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: clear,
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   clearDepth,
		},
	}
}

func mcAssertPixelNear(t *testing.T, label string, got, want color.RGBA, tol int) {
	t.Helper()
	diff := func(a, b uint8) int {
		d := int(a) - int(b)
		if d < 0 {
			return -d
		}
		return d
	}
	if diff(got.R, want.R) > tol || diff(got.G, want.G) > tol || diff(got.B, want.B) > tol || diff(got.A, want.A) > tol {
		t.Errorf("%s: pixel = (%d,%d,%d,%d), want (%d,%d,%d,%d) ±%d", label, got.R, got.G, got.B, got.A, want.R, want.G, want.B, want.A, tol)
	}
}

func TestMatcapUVMathAndPoleGuard(t *testing.T) {
	// Front-facing viewDir=(0,0,1), normal=(0,0,1) -> center (0.5, 0.5).
	uvCenter := render3d.EvaluateMatcapUV(math3d.Vec3{Z: 1}, math3d.Vec3{Z: 1})
	if !(math.Abs(float64(uvCenter.X-0.5)) <= 1e-5) || !(math.Abs(float64(uvCenter.Y-0.5)) <= 1e-5) {
		t.Fatalf("center UV = %v, want (0.5, 0.5)", uvCenter)
	}

	// Right-facing normal=(1,0,0) -> u = 0.995, v = 0.5.
	uvRight := render3d.EvaluateMatcapUV(math3d.Vec3{Z: 1}, math3d.Vec3{X: 1})
	if !(math.Abs(float64(uvRight.X-0.995)) <= 1e-5) || !(math.Abs(float64(uvRight.Y-0.5)) <= 1e-5) {
		t.Fatalf("right UV = %v, want (0.995, 0.5)", uvRight)
	}

	// Up-facing normal=(0,1,0) -> u = 0.5, v = 0.005 (top of texture).
	uvUp := render3d.EvaluateMatcapUV(math3d.Vec3{Z: 1}, math3d.Vec3{Y: 1})
	if !(math.Abs(float64(uvUp.X-0.5)) <= 1e-5) || !(math.Abs(float64(uvUp.Y-0.005)) <= 1e-5) {
		t.Fatalf("up UV = %v, want (0.5, 0.005)", uvUp)
	}

	// Pole guard: |viewDir.Y| > 0.999 must not produce NaN or Inf.
	for _, vd := range []math3d.Vec3{{Y: 1}, {Y: -1}, {X: 1e-6, Y: 0.99999, Z: 0}, {}} {
		uv := render3d.EvaluateMatcapUV(vd, math3d.Vec3{X: 0.3, Y: 0.4, Z: 0.86})
		if math.IsNaN(float64(uv.X)) || math.IsNaN(float64(uv.Y)) || !(uv.X >= 0) || !(uv.X <= 1) || !(uv.Y >= 0) || !(uv.Y <= 1) {
			t.Fatalf("pole/degenerate viewDir=%v produced invalid UV=%v", vd, uv)
		}
	}

	// AlphaMask discard and keep.
	mat := render3d.DefaultMatcapMaterial()
	mat.AlphaMode = render3d.AlphaMask
	mat.AlphaCutoff = 0.5
	mat.Color = [4]float32{1, 1, 1, 0.25}
	s := render3d.ShadeMatcapCPU(mat, [4]float32{1, 1, 1, 1}, math3d.Vec3{Z: 1}, math3d.Vec3{Z: 1})
	if !s.Discarded {
		t.Fatal("expected AlphaMask fragment below cutoff to be discarded")
	}
	mat.Color[3] = 0.8
	s = render3d.ShadeMatcapCPU(mat, [4]float32{0.5, 0.25, 0.75, 1}, math3d.Vec3{Z: 1}, math3d.Vec3{Z: 1})
	if s.Discarded || s.Linear[3] != 1 {
		t.Fatalf("expected surviving AlphaMask alpha=1, got %+v", s)
	}
}

func TestMatcapPipelineLiveGPUParityAndNormalMap(t *testing.T) {
	baseSummary := render3d.ResourceSummary()

	const size = 64
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer func() { _ = camBuf.Close() }()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3}, 60*math.Pi/180, 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})
	camBuf.WriteCamera(cam)
	viewMat := cam.ViewMatrix()

	mcImg := mcMakeGradientMatcapImage(64)
	mcTex, err := render3d.UploadTexture(nil, dev, mcImg, render3d.TextureUpload{
		Label: "test.matcap.grad",
		SRGB:  true,
	})
	if err != nil {
		t.Fatalf("UploadTexture matcap: %v", err)
	}
	defer func() { _ = mcTex.Close() }()

	// Tangent-space normal map tilted strongly in +X and +Y: (0.85, 0.75, 0.85) -> tangent (~0.7, ~0.5, ~0.7).
	normImg := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	normByte := color.NRGBA{R: 217, G: 191, B: 217, A: 255}
	for y := range 4 {
		for x := range 4 {
			normImg.SetNRGBA(x, y, normByte)
		}
	}
	normTex, err := render3d.UploadTexture(nil, dev, normImg, render3d.TextureUpload{
		Label: "test.matcap.normal",
		SRGB:  false,
	})
	if err != nil {
		t.Fatalf("UploadTexture normal: %v", err)
	}
	defer func() { _ = normTex.Close() }()

	pipe, err := render3d.NewMatcapPipeline(nil, dev, camBuf.Layout(), render3d.MatcapPipelineOptions{
		Label:       "test.matcap",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewMatcapPipeline: %v", err)
	}
	defer func() { _ = pipe.Close() }()

	renderAndRead := func(mesh *render3d.GPUMesh, tangentBuf *gpu.Buffer, mat render3d.MatcapMaterial) color.RGBA {
		pipe.BeginFrame()
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(mcSoftwarePassDesc(core.RGB(0x000000), 1.0))
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		if tangentBuf != nil {
			if err := pipe.DrawWithTangents(pass, mesh, tangentBuf, math3d.Mat4Identity(), mat); err != nil {
				t.Fatalf("DrawWithTangents: %v", err)
			}
		} else {
			if err := pipe.Draw(pass, mesh, math3d.Mat4Identity(), mat); err != nil {
				t.Fatalf("Draw: %v", err)
			}
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return sr.Image().RGBAAt(size/2, size/2)
	}

	// 1. Tilted geometric normal + tint parity against CPU reference.
	tiltedN := math3d.Vec3{X: 0.55, Y: 0.35, Z: 0.75}.Norm()
	tiltedMesh, err := render3d.UploadMesh(nil, dev, mcQuadMesh(tiltedN, false), render3d.MeshUpload{Label: "tilted"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer func() { _ = tiltedMesh.Close() }()

	mat1 := render3d.DefaultMatcapMaterial()
	mat1.Texture = mcTex
	mat1.Color = [4]float32{0.8, 0.9, 1.0, 1.0}
	got1 := renderAndRead(tiltedMesh, nil, mat1)
	nView1 := viewMat.MulVec4(math3d.Vec4{X: tiltedN.X, Y: tiltedN.Y, Z: tiltedN.Z, W: 0}).XYZ().Norm()
	viewPos := viewMat.MulVec4(math3d.Vec4{W: 1}).XYZ()
	viewDir := viewPos.Neg().Norm()
	uv1 := render3d.EvaluateMatcapUV(viewDir, nView1)
	want1 := render3d.ShadeMatcapCPU(mat1, mcSampleNRGBALinear(mcImg, uv1), viewDir, nView1).RGBA8()
	mcAssertPixelNear(t, "tilted normal matcap", got1, want1, 4)

	// 2. Tangent-space normal map perturbation parity.
	flatN := math3d.Vec3{Z: 1}
	flatMesh, err := render3d.UploadMesh(nil, dev, mcQuadMesh(flatN, false), render3d.MeshUpload{Label: "flat"})
	if err != nil {
		t.Fatalf("UploadMesh flat: %v", err)
	}
	defer func() { _ = flatMesh.Close() }()
	tangent := math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1}
	tanBuf, err := render3d.UploadMatcapTangents(nil, dev, []math3d.Vec4{tangent, tangent, tangent, tangent}, render3d.MeshUpload{Label: "flat"})
	if err != nil {
		t.Fatalf("UploadMatcapTangents: %v", err)
	}
	defer func() { _ = tanBuf.Close() }()

	mat2 := render3d.DefaultMatcapMaterial()
	mat2.Texture = mcTex
	mat2.NormalMap = normTex
	mat2.NormalScale = 1.0
	got2 := renderAndRead(flatMesh, tanBuf, mat2)

	normTexel := [3]float32{float32(normByte.R) / 255, float32(normByte.G) / 255, float32(normByte.B) / 255}
	perturbedW := render3d.PerturbMatcapNormal(flatN, tangent, normTexel, 1.0, false, true)
	perturbedV := viewMat.MulVec4(math3d.Vec4{X: perturbedW.X, Y: perturbedW.Y, Z: perturbedW.Z, W: 0}).XYZ().Norm()
	uv2 := render3d.EvaluateMatcapUV(viewDir, perturbedV)
	want2 := render3d.ShadeMatcapCPU(mat2, mcSampleNRGBALinear(mcImg, uv2), viewDir, perturbedV).RGBA8()
	mcAssertPixelNear(t, "normal-mapped matcap", got2, want2, 5)

	// Verify normal map actually changed pixel relative to unperturbed front normal.
	uvUnperturbed := render3d.EvaluateMatcapUV(viewDir, flatN)
	wantUnperturbed := render3d.ShadeMatcapCPU(mat2, mcSampleNRGBALinear(mcImg, uvUnperturbed), viewDir, flatN).RGBA8()
	if !(math.Abs(float64(int(got2.R)-int(wantUnperturbed.R))) >= 20) {
		t.Errorf("normal map had no visible effect: got=%v unperturbed=%v", got2, wantUnperturbed)
	}

	// 3. DoubleSided back-face normal flip (winding flipped -> !front_facing -> flips normal (-0.5,-0.3,-0.8) to (+0.5,+0.3,+0.8)).
	backN := math3d.Vec3{X: -0.5, Y: -0.3, Z: -0.8}.Norm()
	backMesh, err := render3d.UploadMesh(nil, dev, mcQuadMesh(backN, true), render3d.MeshUpload{Label: "back"})
	if err != nil {
		t.Fatalf("UploadMesh back: %v", err)
	}
	defer func() { _ = backMesh.Close() }()

	mat3 := render3d.DefaultMatcapMaterial()
	mat3.Texture = mcTex
	mat3.DoubleSided = true
	got3 := renderAndRead(backMesh, nil, mat3)
	flippedW := backN.Neg()
	flippedV := viewMat.MulVec4(math3d.Vec4{X: flippedW.X, Y: flippedW.Y, Z: flippedW.Z, W: 0}).XYZ().Norm()
	uv3 := render3d.EvaluateMatcapUV(viewDir, flippedV)
	want3 := render3d.ShadeMatcapCPU(mat3, mcSampleNRGBALinear(mcImg, uv3), viewDir, flippedV).RGBA8()
	mcAssertPixelNear(t, "double-sided backface flip", got3, want3, 5)

	// 4. Fallback 1x1 white matcap texture with tint.
	mat4 := render3d.DefaultMatcapMaterial()
	mat4.Color = [4]float32{0.25, 0.5, 0.75, 1.0}
	got4 := renderAndRead(flatMesh, nil, mat4)
	want4 := render3d.ShadeMatcapCPU(mat4, [4]float32{1, 1, 1, 1}, viewDir, flatN).RGBA8()
	mcAssertPixelNear(t, "fallback white matcap + tint", got4, want4, 3)

	// Clean up explicitly and verify zero resource leaks.
	_ = pipe.Close()
	_ = tanBuf.Close()
	_ = backMesh.Close()
	_ = flatMesh.Close()
	_ = tiltedMesh.Close()
	_ = normTex.Close()
	_ = mcTex.Close()
	_ = camBuf.Close()
	afterSummary := render3d.ResourceSummary()
	if afterSummary != baseSummary {
		t.Errorf("resource leak after MatcapPipeline Close: got %+v, want %+v", afterSummary, baseSummary)
	}
}

func TestMatcapSingleGammaSRGBTarget(t *testing.T) {
	const size = 32
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer func() { _ = camBuf.Close() }()
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3}, 60*math.Pi/180, 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})
	camBuf.WriteCamera(cam)

	mesh, err := render3d.UploadMesh(nil, dev, mcQuadMesh(math3d.Vec3{Z: 1}, false), render3d.MeshUpload{Label: "srgb.quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer func() { _ = mesh.Close() }()

	// Linear 0.214 encodes to ~0.50 sRGB (~128/255). Double-gamma would encode to ~187/255.
	mat := render3d.DefaultMatcapMaterial()
	mat.Color = [4]float32{0.214, 0.214, 0.214, 1.0}
	want := render3d.ShadeMatcapCPU(mat, [4]float32{1, 1, 1, 1}, math3d.Vec3{Z: 1}, math3d.Vec3{Z: 1}).RGBA8()

	for _, tc := range []struct {
		name string
		fmt  gpu.TextureFormat
	}{
		{"RGBA8Unorm", gpu.FormatRGBA8Unorm},
		{"RGBA8UnormSRGB", gpu.FormatRGBA8UnormSRGB},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
				Label:       "matcap." + tc.name,
				Width:       size,
				Height:      size,
				ColorFormat: tc.fmt,
				DepthFormat: gpu.FormatDepth24Plus,
			})
			if err != nil {
				t.Fatalf("CreateRenderTarget: %v", err)
			}
			defer func() { _ = rt.Close() }()

			pipe, err := render3d.NewMatcapPipeline(nil, dev, camBuf.Layout(), render3d.MatcapPipelineOptions{
				Label:       "matcap." + tc.name,
				ColorFormat: tc.fmt,
				DepthFormat: gpu.FormatDepth24Plus,
			})
			if err != nil {
				t.Fatalf("NewMatcapPipeline: %v", err)
			}
			defer func() { _ = pipe.Close() }()

			pipe.BeginFrame()
			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{
					Texture:    rt.Color,
					LoadOp:     gpu.LoadClear,
					StoreOp:    gpu.StoreStore,
					ClearColor: core.RGB(0x000000),
				}},
				DepthStencil: &gpu.DepthStencilAttachment{
					Texture:      rt.Depth,
					DepthLoadOp:  gpu.LoadClear,
					DepthStoreOp: gpu.StoreStore,
					ClearDepth:   1.0,
				},
			})
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			if err := pipe.Draw(pass, mesh, math3d.Mat4Identity(), mat); err != nil {
				t.Fatalf("Draw: %v", err)
			}
			pass.End()
			dev.Submit(enc.Finish())
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}

			img := mcReadbackRGBA8(t, dev, rt.Color)
			mcAssertPixelNear(t, tc.name+" single-gamma", img.RGBAAt(size/2, size/2), want, 4)
		})
	}
}

func TestMatcapRetainedDeviceLossAndRestore(t *testing.T) {
	var (
		pipe    *render3d.MatcapPipeline
		mesh    *render3d.GPUMesh
		mcTex   *render3d.GPUTexture
		camBuf  *render3d.CameraBuffer
		frames  int
		mcImg   = mcMakeGradientMatcapImage(32)
		mat     = render3d.DefaultMatcapMaterial()
	)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3}, 60*math.Pi/180, 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID: "viewport",
			Style:  core.Style{Width: core.Pt(48), Height: core.Pt(48)},
			OnReady: func(dev *gpu.Device) {
				var err error
				camBuf, err = render3d.NewCameraBuffer(cx, dev)
				if err != nil {
					t.Fatalf("NewCameraBuffer: %v", err)
				}
				if mcTex == nil {
					mcTex, err = render3d.UploadTexture(cx, dev, mcImg, render3d.TextureUpload{
						Label:    "retained.matcap",
						SRGB:     true,
						Retained: true,
					})
					if err != nil {
						t.Fatalf("UploadTexture: %v", err)
					}
				}
				if mesh == nil {
					mesh, err = render3d.UploadMesh(cx, dev, mcQuadMesh(math3d.Vec3{Z: 1}, false), render3d.MeshUpload{
						Label:    "retained.quad",
						Retained: true,
					})
					if err != nil {
						t.Fatalf("UploadMesh: %v", err)
					}
				}
				if pipe == nil {
					pipe, err = render3d.NewMatcapPipeline(cx, dev, camBuf.Layout(), render3d.MatcapPipelineOptions{
						Label:       "retained.matcap.pipe",
						ColorFormat: dev.SurfaceFormat(),
						Retained:    true,
					})
					if err != nil {
						t.Fatalf("NewMatcapPipeline: %v", err)
					}
				} else {
					pipe.SetDevice(dev)
				}
				mat.Texture = mcTex
				mat.Color = [4]float32{0.85, 0.7, 0.95, 1.0}
			},
			OnFrame: func(frame *gpu.Frame) {
				frames++
				if !pipe.Valid() || !mesh.Valid() {
					return
				}
				camBuf.WriteCamera(cam)
				pipe.BeginFrame()
				pass := frame.BeginRenderPass(gpu.RenderPassDesc{
					ColorAttachments: []gpu.ColorAttachment{{
						LoadOp:     gpu.LoadClear,
						StoreOp:    gpu.StoreStore,
						ClearColor: core.RGB(0x000000),
					}},
				})
				pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
				if err := pipe.Draw(pass, mesh, math3d.Mat4Identity(), mat); err != nil {
					t.Errorf("Draw: %v", err)
				}
				pass.End()
			},
		})
	}, nsgotest.Size(48, 48), nsgotest.ManualFrames())

	app.Advance(16 * time.Millisecond)
	imgBefore, err := app.GPUReadPixels("id:viewport")
	if err != nil {
		t.Fatalf("GPUReadPixels before loss: %v", err)
	}
	b := imgBefore.Bounds()
	pxBefore := imgBefore.RGBAAt(b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2)
	if pxBefore.R == 0 && pxBefore.G == 0 && pxBefore.B == 0 {
		t.Fatalf("expected non-black MatCap pixel before device loss, got %v", pxBefore)
	}

	app.TriggerGPUDeviceLost("id:viewport", nsgotest.GPULostContextLost, "context lost")
	if pipe.Valid() || mesh.Valid() {
		t.Fatalf("expected invalid resources during device loss: pipe=%v mesh=%v", pipe.Valid(), mesh.Valid())
	}

	app.RestoreGPUDevice("id:viewport")
	if !pipe.Valid() || !mesh.Valid() {
		t.Fatalf("retained resources not restored: pipe=%v mesh=%v", pipe.Valid(), mesh.Valid())
	}

	beforeFrames := frames
	app.Advance(16 * time.Millisecond)
	if frames == beforeFrames {
		t.Fatal("OnFrame did not run after device restore")
	}
	imgAfter, err := app.GPUReadPixels("id:viewport")
	if err != nil {
		t.Fatalf("GPUReadPixels after restore: %v", err)
	}
	pxAfter := imgAfter.RGBAAt(b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2)
	mcAssertPixelNear(t, "retained matcap post-restore", pxAfter, pxBefore, 3)
}

func TestMatcapValidationAndScopeDisposal(t *testing.T) {
	if _, err := render3d.NewMatcapPipeline(nil, nil, nil, render3d.MatcapPipelineOptions{}); err == nil {
		t.Fatal("expected error for nil device")
	}
	bad := render3d.DefaultMatcapMaterial()
	bad.Color[0] = float32(math.NaN())
	if err := bad.Validate(); !errors.Is(err, render3d.ErrInvalidMatcap) {
		t.Fatalf("NaN color Validate err = %v, want ErrInvalidMatcap", err)
	}
	bad = render3d.DefaultMatcapMaterial()
	bad.Color[3] = 1.5
	if err := bad.Validate(); !errors.Is(err, render3d.ErrInvalidMatcap) {
		t.Fatalf("Alpha > 1 Validate err = %v, want ErrInvalidMatcap", err)
	}

	// Disposed scope must be rejected and normal scope disposal must release all tracked GPU resources.
	base := render3d.ResourceSummary()
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	sc := testNewRootScope(t)
	camBuf, err := render3d.NewCameraBuffer(sc, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	pipe, err := render3d.NewMatcapPipeline(sc, dev, camBuf.Layout(), render3d.MatcapPipelineOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewMatcapPipeline: %v", err)
	}
	if !pipe.Valid() {
		t.Fatal("expected valid pipeline while scope is alive")
	}
	sc.Dispose()
	if pipe.Valid() {
		t.Fatal("expected invalid pipeline after scope disposal")
	}
	if _, err := render3d.NewMatcapPipeline(sc, dev, camBuf.Layout(), render3d.MatcapPipelineOptions{}); !errors.Is(err, render3d.ErrInvalidMatcap) {
		t.Fatalf("disposed scope err = %v, want ErrInvalidMatcap", err)
	}
	if after := render3d.ResourceSummary(); after != base {
		t.Errorf("resource leak after scope disposal: got %+v, want %+v", after, base)
	}
}

func TestWireframePipelineHardwareAndSoftwareBackends(t *testing.T) {
	// Quad centered at origin spanning [-0.9, 0.9]^2 in XY:
	// Triangle 0: (-0.9,-0.9), (0.9,-0.9), (0.9,0.9)
	// Triangle 1: (-0.9,-0.9), (0.9,0.9), (-0.9,0.9)
	// The shared diagonal runs right through (0, 0) (center pixel of viewport!),
	// while (-0.45, +0.45) and (+0.45, -0.45) sit squarely inside triangle interiors.
	quad := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.9, Y: -0.9, Z: 0},
			{X: 0.9, Y: -0.9, Z: 0},
			{X: 0.9, Y: 0.9, Z: 0},
			{X: -0.9, Y: 0.9, Z: 0},
		},
		Normals: []math3d.Vec3{
			{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	wfCPU, err := render3d.BuildWireframeMesh(quad)
	if err != nil {
		t.Fatalf("BuildWireframeMesh: %v", err)
	}
	if len(wfCPU.Positions) != 6 {
		t.Fatalf("expanded vertex count = %d, want 6", len(wfCPU.Positions))
	}

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 2}, 2, 1, 0.1, 10)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})

	bgColor := core.RGB(0x0000FF) // Pure blue background

	checkWireframeOnly := func(t *testing.T, img *image.RGBA) {
		t.Helper()
		b := img.Bounds()
		cx := b.Min.X + b.Dx()/2
		cy := b.Min.Y + b.Dy()/2
		// Center pixel sits on the diagonal edge: must be bright red wireframe edge.
		edgePx := img.RGBAAt(cx, cy)
		if edgePx.R < 180 || edgePx.G > 40 {
			t.Errorf("wireframe-only diagonal edge pixel = %v, want bright red", edgePx)
		}
		// Upper-left interior (~28% from left, ~28% from top -> (-0.44, +0.44) in ortho): must stay blue background!
		ix := b.Min.X + (b.Dx()*28)/100
		iy := b.Min.Y + (b.Dy()*28)/100
		intPx := img.RGBAAt(ix, iy)
		if intPx.B < 220 || intPx.R > 20 || intPx.G > 20 {
			t.Errorf("wireframe-only interior pixel at (%d,%d) = %v, want pure blue background", ix, iy, intPx)
		}
	}

	checkSolidPlusWireframe := func(t *testing.T, img *image.RGBA) {
		t.Helper()
		b := img.Bounds()
		cx := b.Min.X + b.Dx()/2
		cy := b.Min.Y + b.Dy()/2
		// Center pixel sits on diagonal edge: must be bright white edge.
		edgePx := img.RGBAAt(cx, cy)
		if edgePx.R < 180 || edgePx.G < 180 || edgePx.B < 180 {
			t.Errorf("solid+wireframe diagonal edge pixel = %v, want bright white", edgePx)
		}
		// Interior pixel must be solid green fill (not blue background!).
		ix := b.Min.X + (b.Dx()*28)/100
		iy := b.Min.Y + (b.Dy()*28)/100
		intPx := img.RGBAAt(ix, iy)
		if intPx.G < 200 || intPx.R > 30 || intPx.B > 30 {
			t.Errorf("solid+wireframe interior pixel at (%d,%d) = %v, want green fill", ix, iy, intPx)
		}
	}

	// 1. SoftwareRenderer backend (fwidth == 0 fallback path).
	t.Run("SoftwareRenderer", func(t *testing.T) {
		base := render3d.ResourceSummary()
		const sz = 64
		sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		camBuf.WriteCamera(cam)

		wfMesh, err := render3d.UploadWireframeMesh(nil, dev, wfCPU, render3d.MeshUpload{Label: "sw.wf"})
		if err != nil {
			t.Fatalf("UploadWireframeMesh: %v", err)
		}
		pipe, err := render3d.NewWireframePipeline(nil, dev, camBuf.Layout(), render3d.WireframePipelineOptions{
			Label:       "sw.wf.pipe",
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewWireframePipeline: %v", err)
		}

		// Mode A: transparent wireframe-only (red edges over blue background).
		matWireOnly := render3d.WireframeMaterial{
			Color:     [4]float32{1, 0, 0, 1},
			LineWidth: 2.0,
		}
		pipe.BeginFrame()
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(mcSoftwarePassDesc(bgColor, 1.0))
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		if err := pipe.Draw(pass, wfMesh, math3d.Mat4Identity(), matWireOnly); err != nil {
			t.Fatalf("Draw wireframe-only: %v", err)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		checkWireframeOnly(t, sr.Image())

		// Mode B: solid green fill + white crisp wireframe edges.
		matSolid := render3d.WireframeMaterial{
			Color:       [4]float32{1, 1, 1, 1},
			LineWidth:   2.0,
			FillColor:   [3]float32{0, 1, 0},
			FillOpacity: 1.0,
		}
		pipe.BeginFrame()
		enc = dev.BeginEncoder()
		pass = enc.BeginRenderPass(mcSoftwarePassDesc(bgColor, 1.0))
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		if err := pipe.Draw(pass, wfMesh, math3d.Mat4Identity(), matSolid); err != nil {
			t.Fatalf("Draw solid+wireframe: %v", err)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		checkSolidPlusWireframe(t, sr.Image())

		_ = pipe.Close()
		_ = wfMesh.Close()
		_ = camBuf.Close()
		if after := render3d.ResourceSummary(); after != base {
			t.Errorf("resource leak after SoftwareRenderer wireframe Close: got %+v, want %+v", after, base)
		}
	})

	// 2. Default / Hardware GPU backend via nsgotest (live fwidth(bary) path).
	t.Run("HardwareGPU", func(t *testing.T) {
		var (
			pipe   *render3d.WireframePipeline
			wfMesh *render3d.GPUWireframeMesh
			camBuf *render3d.CameraBuffer
			mode   int // 0 = wireframe-only, 1 = solid+wireframe
		)
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return gpu.View(cx, gpu.ViewProps{
				TestID: "wfview",
				Style:  core.Style{Width: core.Pt(64), Height: core.Pt(64)},
				OnReady: func(dev *gpu.Device) {
					var err error
					camBuf, err = render3d.NewCameraBuffer(cx, dev)
					if err != nil {
						t.Fatalf("NewCameraBuffer: %v", err)
					}
					wfMesh, err = render3d.UploadWireframeMesh(cx, dev, wfCPU, render3d.MeshUpload{Label: "hw.wf"})
					if err != nil {
						t.Fatalf("UploadWireframeMesh: %v", err)
					}
					pipe, err = render3d.NewWireframePipeline(cx, dev, camBuf.Layout(), render3d.WireframePipelineOptions{
						Label:       "hw.wf.pipe",
						ColorFormat: dev.SurfaceFormat(),
					})
					if err != nil {
						t.Fatalf("NewWireframePipeline: %v", err)
					}
				},
				OnFrame: func(frame *gpu.Frame) {
					if !pipe.Valid() || !wfMesh.Valid() {
						return
					}
					camBuf.WriteCamera(cam)
					pipe.BeginFrame()
					pass := frame.BeginRenderPass(gpu.RenderPassDesc{
						ColorAttachments: []gpu.ColorAttachment{{
							LoadOp:     gpu.LoadClear,
							StoreOp:    gpu.StoreStore,
							ClearColor: bgColor,
						}},
					})
					pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
					mat := render3d.WireframeMaterial{
						Color:     [4]float32{1, 0, 0, 1},
						LineWidth: 2.5,
					}
					if mode == 1 {
						mat = render3d.WireframeMaterial{
							Color:       [4]float32{1, 1, 1, 1},
							LineWidth:   2.5,
							FillColor:   [3]float32{0, 1, 0},
							FillOpacity: 1.0,
						}
					}
					if err := pipe.Draw(pass, wfMesh, math3d.Mat4Identity(), mat); err != nil {
						t.Errorf("Draw: %v", err)
					}
					pass.End()
				},
			})
		}, nsgotest.Size(64, 64), nsgotest.ManualFrames())

		app.Advance(16 * time.Millisecond)
		imgWireOnly, err := app.GPUReadPixels("id:wfview")
		if err != nil {
			t.Fatalf("GPUReadPixels wireframe-only: %v", err)
		}
		checkWireframeOnly(t, imgWireOnly)

		app.Post(func() { mode = 1 })
		app.Settle()
		app.Advance(16 * time.Millisecond)
		imgSolid, err := app.GPUReadPixels("id:wfview")
		if err != nil {
			t.Fatalf("GPUReadPixels solid+wireframe: %v", err)
		}
		checkSolidPlusWireframe(t, imgSolid)
	})
}

func TestWireframeDepthStandardAndReversedZAndSRGB(t *testing.T) {
	base := render3d.ResourceSummary()

	quad := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1, Y: -1, Z: 0},
			{X: 1, Y: -1, Z: 0},
			{X: 1, Y: 1, Z: 0},
			{X: -1, Y: 1, Z: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	wfCPU, err := render3d.BuildWireframeMesh(quad)
	if err != nil {
		t.Fatalf("BuildWireframeMesh: %v", err)
	}

	const sz = 48
	for _, reversedZ := range []bool{false, true} {
		name := "StandardZ"
		if reversedZ {
			name = "ReversedZ"
		}
		t.Run(name, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth32Float)
			defer sr.Close()
			dev := sr.Device()

			camBuf, err := render3d.NewCameraBuffer(nil, dev)
			if err != nil {
				t.Fatalf("NewCameraBuffer: %v", err)
			}
			defer func() { _ = camBuf.Close() }()

			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, 60*math.Pi/180, 1, 0.5, 50)
			cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})
			cam.Projection.ReversedZ = reversedZ
			camBuf.WriteCamera(cam)

			wfMesh, err := render3d.UploadWireframeMesh(nil, dev, wfCPU, render3d.MeshUpload{Label: name + ".wf"})
			if err != nil {
				t.Fatalf("UploadWireframeMesh: %v", err)
			}
			defer func() { _ = wfMesh.Close() }()

			pipe, err := render3d.NewWireframePipeline(nil, dev, camBuf.Layout(), render3d.WireframePipelineOptions{
				Label:       name + ".pipe",
				ColorFormat: gpu.FormatRGBA8Unorm,
				DepthFormat: gpu.FormatDepth32Float,
				ReversedZ:   reversedZ,
			})
			if err != nil {
				t.Fatalf("NewWireframePipeline: %v", err)
			}
			defer func() { _ = pipe.Close() }()

			// Draw near green solid-fill wireframe at Z = 0, THEN draw far red solid-fill wireframe at Z = -2.
			// Depth test must keep the near green quad in front!
			nearMat := render3d.WireframeMaterial{
				Color:       [4]float32{0, 1, 0, 1},
				LineWidth:   2.0,
				FillColor:   [3]float32{0, 1, 0},
				FillOpacity: 1.0,
			}
			farMat := render3d.WireframeMaterial{
				Color:       [4]float32{1, 0, 0, 1},
				LineWidth:   2.0,
				FillColor:   [3]float32{1, 0, 0},
				FillOpacity: 1.0,
			}

			pipe.BeginFrame()
			enc := dev.BeginEncoder()
			desc := mcSoftwarePassDesc(core.RGB(0x000000), render3d.ClearDepth(reversedZ))
			pass := enc.BeginRenderPass(desc)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			if err := pipe.Draw(pass, wfMesh, math3d.Translate(math3d.Vec3{Z: 0}), nearMat); err != nil {
				t.Fatalf("Draw near: %v", err)
			}
			if err := pipe.Draw(pass, wfMesh, math3d.Translate(math3d.Vec3{Z: -2}), farMat); err != nil {
				t.Fatalf("Draw far: %v", err)
			}
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}
			px := sr.Image().RGBAAt(sz/2, sz/2)
			if px.G < 220 || px.R > 20 {
				t.Errorf("%s depth test failed: center pixel = %v, want near green", name, px)
			}

			// Now verify NoDepthTest draws far red over near green.
			farMat.NoDepthTest = true
			pipe.BeginFrame()
			enc = dev.BeginEncoder()
			pass = enc.BeginRenderPass(desc)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			if err := pipe.Draw(pass, wfMesh, math3d.Translate(math3d.Vec3{Z: 0}), nearMat); err != nil {
				t.Fatalf("Draw near: %v", err)
			}
			if err := pipe.Draw(pass, wfMesh, math3d.Translate(math3d.Vec3{Z: -2}), farMat); err != nil {
				t.Fatalf("Draw far NoDepthTest: %v", err)
			}
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			pxOverlay := sr.Image().RGBAAt(sz/2, sz/2)
			if pxOverlay.R < 220 || pxOverlay.G > 20 {
				t.Errorf("%s NoDepthTest failed: center pixel = %v, want far red overlay", name, pxOverlay)
			}
		})
	}

	// Single-gamma test on FormatRGBA8UnormSRGB for wireframe fill.
	t.Run("SingleGammaSRGB", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		defer func() { _ = camBuf.Close() }()
		cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 2}, 2, 1, 0.1, 10)
		cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})
		camBuf.WriteCamera(cam)

		wfMesh, err := render3d.UploadWireframeMesh(nil, dev, wfCPU, render3d.MeshUpload{Label: "srgb.wf"})
		if err != nil {
			t.Fatalf("UploadWireframeMesh: %v", err)
		}
		defer func() { _ = wfMesh.Close() }()

		rt, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
			Label:       "wf.srgb",
			Width:       32,
			Height:      32,
			ColorFormat: gpu.FormatRGBA8UnormSRGB,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("CreateRenderTarget: %v", err)
		}
		defer func() { _ = rt.Close() }()

		pipe, err := render3d.NewWireframePipeline(nil, dev, camBuf.Layout(), render3d.WireframePipelineOptions{
			Label:       "wf.srgb.pipe",
			ColorFormat: gpu.FormatRGBA8UnormSRGB,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewWireframePipeline: %v", err)
		}
		defer func() { _ = pipe.Close() }()

		mat := render3d.WireframeMaterial{
			Color:       [4]float32{0.214, 0.214, 0.214, 1.0},
			LineWidth:   2.0,
			FillColor:   [3]float32{0.214, 0.214, 0.214},
			FillOpacity: 1.0,
		}
		pipe.BeginFrame()
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				Texture:    rt.Color,
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				Texture:      rt.Depth,
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreStore,
				ClearDepth:   1.0,
			},
		})
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		if err := pipe.Draw(pass, wfMesh, math3d.Mat4Identity(), mat); err != nil {
			t.Fatalf("Draw: %v", err)
		}
		pass.End()
		dev.Submit(enc.Finish())

		img := mcReadbackRGBA8(t, dev, rt.Color)
		// Linear 0.214 -> sRGB ~128 (NOT ~187 from double-gamma).
		mcAssertPixelNear(t, "wireframe sRGB single-gamma", img.RGBAAt(16, 16), color.RGBA{R: 128, G: 128, B: 128, A: 255}, 5)
	})

	if after := render3d.ResourceSummary(); after != base {
		t.Errorf("resource leak after wireframe depth/sRGB tests: got %+v, want %+v", after, base)
	}
}

func TestMatcapDrawColoredAndUVRotationAndValidation(t *testing.T) {
	base := render3d.ResourceSummary()

	// 1. Validate UVTransform rejection on NaN/Inf.
	badUV := render3d.DefaultMatcapMaterial()
	badUV.UVTransform.Scale[0] = float32(math.NaN())
	if err := badUV.Validate(); !errors.Is(err, render3d.ErrInvalidMatcap) {
		t.Fatalf("NaN UVTransform Validate err = %v, want ErrInvalidMatcap", err)
	}
	badUV = render3d.DefaultMatcapMaterial()
	badUV.UVTransform.Offset[1] = float32(math.Inf(1))
	if err := badUV.Validate(); !errors.Is(err, render3d.ErrInvalidMatcap) {
		t.Fatalf("Inf UVTransform Validate err = %v, want ErrInvalidMatcap", err)
	}

	const size = 48
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer func() { _ = camBuf.Close() }()
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 3}, 2, 1, 0.1, 10)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})
	camBuf.WriteCamera(cam)

	pipe, err := render3d.NewMatcapPipeline(nil, dev, camBuf.Layout(), render3d.MatcapPipelineOptions{
		Label:       "test.matcap.colored",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewMatcapPipeline: %v", err)
	}
	defer func() { _ = pipe.Close() }()

	// 2. DrawColored must multiply COLOR_0 vertex colors (both without and with tangents).
	baseMesh := mcQuadMesh(math3d.Vec3{Z: 1}, false)
	vcol := math3d.Vec4{X: 0.25, Y: 0.8, Z: 0.1, W: 1.0}
	cm := render3d.ColoredMesh{
		Positions: baseMesh.Positions,
		Normals:   baseMesh.Normals,
		UVs:       baseMesh.UVs,
		Colors:    []math3d.Vec4{vcol, vcol, vcol, vcol},
		Indices:   baseMesh.Indices,
	}
	gpuColored, err := render3d.UploadColoredMesh(nil, dev, cm, render3d.MeshUpload{Label: "mc.colored"})
	if err != nil {
		t.Fatalf("UploadColoredMesh: %v", err)
	}
	defer func() { _ = gpuColored.Close() }()

	// Invalid (closed) non-nil tangentBuf must return ErrInvalidMatcap rather than silently degrading.
	closedTan, err := render3d.UploadMatcapTangents(nil, dev, []math3d.Vec4{
		{X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1},
	}, render3d.MeshUpload{Label: "mc.closed.tan"})
	if err != nil {
		t.Fatalf("UploadMatcapTangents: %v", err)
	}
	_ = closedTan.Close()

	pipe.BeginFrame()
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(mcSoftwarePassDesc(core.RGB(0x000000), 1.0))
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	if err := pipe.DrawColored(pass, gpuColored, closedTan, math3d.Mat4Identity(), render3d.DefaultMatcapMaterial()); !errors.Is(err, render3d.ErrInvalidMatcap) {
		t.Fatalf("DrawColored with closed tangentBuf err = %v, want ErrInvalidMatcap", err)
	}
	// Now draw valid colored mesh without tangents.
	matColor := render3d.DefaultMatcapMaterial()
	matColor.Color = [4]float32{0.8, 0.5, 1.0, 1.0}
	if err := pipe.DrawColored(pass, gpuColored, nil, math3d.Mat4Identity(), matColor); err != nil {
		t.Fatalf("DrawColored: %v", err)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	gotColored := sr.Image().RGBAAt(size/2, size/2)
	wantMat := matColor
	wantMat.Color = [4]float32{
		matColor.Color[0] * vcol.X,
		matColor.Color[1] * vcol.Y,
		matColor.Color[2] * vcol.Z,
		matColor.Color[3] * vcol.W,
	}
	wantColored := render3d.ShadeMatcapCPU(wantMat, [4]float32{1, 1, 1, 1}, math3d.Vec3{Z: 1}, math3d.Vec3{Z: 1}).RGBA8()
	mcAssertPixelNear(t, "DrawColored vertex color multiply", gotColored, wantColored, 4)

	// 3. UVRotation = pi/2 must match glTF KHR_texture_transform / sm_transform_uv:
	//    (u', v') = (c*u + s*v, -s*u + c*v) -> at pi/2: (u', v') = (v, -u).
	//    Put a 2x2 normal map where top-right (u in [0.5,1), v in [0,0.5)) tilts strongly +X
	//    and bottom-right (u in [0.5,1), v in [0.5,1)) tilts strongly -X.
	//    Sample at UV = (0.75, 0.25) with UVRotation = 0 -> (0.75, 0.25) -> +X tilt.
	//    With UVRotation = pi/2 and Offset = (0, 1): (u', v') = (0.25, 1 - 0.75) = (0.25, 0.25) -> top-left (+Y tilt)!
	norm2x2 := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	norm2x2.SetNRGBA(0, 0, color.NRGBA{R: 128, G: 240, B: 180, A: 255}) // top-left: +Y tilt (high G -> low v -> high matcap G)
	norm2x2.SetNRGBA(1, 0, color.NRGBA{R: 240, G: 128, B: 180, A: 255}) // top-right: +X tilt (high R -> high u -> high matcap R)
	norm2x2.SetNRGBA(0, 1, color.NRGBA{R: 15, G: 128, B: 180, A: 255})  // bottom-left: -X tilt (low R -> low u -> low matcap R)
	norm2x2.SetNRGBA(1, 1, color.NRGBA{R: 128, G: 15, B: 180, A: 255})  // bottom-right: -Y tilt (low G -> high v -> low matcap G)

	normTex, err := render3d.UploadTexture(nil, dev, norm2x2, render3d.TextureUpload{
		Label: "uvrot.norm",
		SRGB:  false,
	})
	if err != nil {
		t.Fatalf("UploadTexture norm2x2: %v", err)
	}
	defer func() { _ = normTex.Close() }()
	nearestSamp, err := render3d.NewGPUSampler(nil, dev, render3d.SamplerOptions{
		Label:     "uvrot.nearest",
		MinFilter: gpu.FilterNearest,
		MagFilter: gpu.FilterNearest,
		AddressU:  gpu.AddressRepeat,
		AddressV:  gpu.AddressRepeat,
	})
	if err != nil {
		t.Fatalf("NewGPUSampler: %v", err)
	}
	defer func() { _ = nearestSamp.Close() }()

	mcTex, err := render3d.UploadTexture(nil, dev, mcMakeGradientMatcapImage(64), render3d.TextureUpload{
		Label: "uvrot.mc",
		SRGB:  true,
	})
	if err != nil {
		t.Fatalf("UploadTexture mc: %v", err)
	}
	defer func() { _ = mcTex.Close() }()

	// Constant UV = (0.75, 0.25) across the quad so center pixel samples deterministically.
	uvMesh := mcQuadMesh(math3d.Vec3{Z: 1}, false)
	for i := range uvMesh.UVs {
		uvMesh.UVs[i] = math3d.Vec2{X: 0.75, Y: 0.25}
	}
	gpuUVMesh, err := render3d.UploadMesh(nil, dev, uvMesh, render3d.MeshUpload{Label: "uvrot.mesh"})
	if err != nil {
		t.Fatalf("UploadMesh uvrot: %v", err)
	}
	defer func() { _ = gpuUVMesh.Close() }()

	tanBuf, err := render3d.UploadMatcapTangents(nil, dev, []math3d.Vec4{
		{X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1},
	}, render3d.MeshUpload{Label: "uvrot.tan"})
	if err != nil {
		t.Fatalf("UploadMatcapTangents: %v", err)
	}
	defer func() { _ = tanBuf.Close() }()

	matRot := render3d.DefaultMatcapMaterial()
	matRot.Texture = mcTex
	matRot.NormalMap = normTex
	matRot.NormalSampler = nearestSamp
	matRot.NormalScale = 1.0
	matRot.UVRotation = math.Pi / 2
	matRot.UVTransform = render3d.UVTransform{Scale: [2]float32{1, 1}, Offset: [2]float32{0, 1}}

	pipe.BeginFrame()
	enc = dev.BeginEncoder()
	pass = enc.BeginRenderPass(mcSoftwarePassDesc(core.RGB(0x000000), 1.0))
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	if err := pipe.DrawWithTangents(pass, gpuUVMesh, tanBuf, math3d.Mat4Identity(), matRot); err != nil {
		t.Fatalf("DrawWithTangents UVRotation: %v", err)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	gotRot := sr.Image().RGBAAt(size/2, size/2)
	// Under glTF KHR_texture_transform (+pi/2): (0.75, 0.25) -> (0.25, -0.75) + (0, 1) = (0.25, 0.25) = top-left (+Y tilt):
	// high G (>190) and mid R (~128). Opposite rotation would hit bottom-right (-Y tilt, G < 90)!
	if gotRot.G < 180 || !(math.Abs(float64(gotRot.R)-128) <= 25) {
		t.Errorf("UVRotation=pi/2 sampled wrong quadrant: pixel=%v, want top-left +Y tilt (R~128, G>180)", gotRot)
	}

	// 4. Mirrored XOR parity: Mirrored: true + negative-det Scale(-1,1,1) cancels to FrontCCW (front face kept).
	mirrorPipe, err := render3d.NewMatcapPipeline(nil, dev, camBuf.Layout(), render3d.MatcapPipelineOptions{
		Label:       "test.matcap.mirror.xor",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
		Mirrored:    true,
	})
	if err != nil {
		t.Fatalf("NewMatcapPipeline mirror: %v", err)
	}
	mirrorPipe.BeginFrame()
	enc = dev.BeginEncoder()
	pass = enc.BeginRenderPass(mcSoftwarePassDesc(core.RGB(0x000000), 1.0))
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	// Flip winding on mesh (CW) AND scale by (-1, 1, 1) -> screen winding becomes CCW;
	// Wait: standard CCW mesh * Scale(-1, 1, 1) becomes CW on screen;
	// Mirrored: true means the mesh's vertices already carry an odd reflection (e.g. joint mirror),
	// so multiplying by Scale(-1, 1, 1) restores CCW on screen -> XOR (true != true == false -> FrontCCW)!
	cwMesh, err := render3d.UploadMesh(nil, dev, mcQuadMesh(math3d.Vec3{Z: 1}, true), render3d.MeshUpload{Label: "cw.quad"})
	if err != nil {
		t.Fatalf("UploadMesh cw: %v", err)
	}
	negScale := math3d.Scale(math3d.Vec3{X: -1, Y: 1, Z: 1})
	if err := mirrorPipe.Draw(pass, cwMesh, negScale, render3d.DefaultMatcapMaterial()); err != nil {
		t.Fatalf("mirrorPipe.Draw: %v", err)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	pxMirror := sr.Image().RGBAAt(size/2, size/2)
	if pxMirror.R < 240 || pxMirror.G < 240 || pxMirror.B < 240 {
		t.Errorf("Mirrored XOR parity failed: pixel=%v, want visible white front face", pxMirror)
	}

	_ = cwMesh.Close()
	_ = mirrorPipe.Close()
	_ = tanBuf.Close()
	_ = gpuUVMesh.Close()
	_ = mcTex.Close()
	_ = nearestSamp.Close()
	_ = normTex.Close()
	_ = gpuColored.Close()
	_ = pipe.Close()
	_ = camBuf.Close()
	if after := render3d.ResourceSummary(); after != base {
		t.Errorf("resource leak after colored/uvrot/mirror tests: got %+v, want %+v", after, base)
	}
}

func TestWireframeRetainedDeviceLossAndValidation(t *testing.T) {
	// 1. WireframeMesh.Validate group checks.
	validQuad := render3d.Mesh{
		Positions: []math3d.Vec3{{X: -1, Y: -1, Z: 0}, {X: 1, Y: -1, Z: 0}, {X: 1, Y: 1, Z: 0}},
	}
	wf, err := render3d.BuildWireframeMesh(validQuad)
	if err != nil {
		t.Fatalf("BuildWireframeMesh: %v", err)
	}
	badNeg := wf
	badNeg.Groups = []render3d.MeshGroup{{Start: 0, Count: 3, MaterialIndex: -1}}
	if err := badNeg.Validate(); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("negative MaterialIndex err = %v, want ErrInvalidMesh", err)
	}
	badAlign := wf
	badAlign.Groups = []render3d.MeshGroup{{Start: 1, Count: 2, MaterialIndex: 0}}
	if err := badAlign.Validate(); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("unaligned group err = %v, want ErrInvalidMesh", err)
	}
	badRange := wf
	badRange.Groups = []render3d.MeshGroup{{Start: 0, Count: 6, MaterialIndex: 0}}
	if err := badRange.Validate(); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("out-of-range group err = %v, want ErrInvalidMesh", err)
	}

	// 2. WireframePipeline Retained device loss + restore via nsgotest.
	quad := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.9, Y: -0.9, Z: 0},
			{X: 0.9, Y: -0.9, Z: 0},
			{X: 0.9, Y: 0.9, Z: 0},
			{X: -0.9, Y: 0.9, Z: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	wfCPU, err := render3d.BuildWireframeMesh(quad)
	if err != nil {
		t.Fatalf("BuildWireframeMesh quad: %v", err)
	}
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 2}, 2, 1, 0.1, 10)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})

	var (
		pipe   *render3d.WireframePipeline
		wfMesh *render3d.GPUWireframeMesh
		camBuf *render3d.CameraBuffer
		frames int
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID: "wf-retained",
			Style:  core.Style{Width: core.Pt(48), Height: core.Pt(48)},
			OnReady: func(dev *gpu.Device) {
				var err error
				camBuf, err = render3d.NewCameraBuffer(cx, dev)
				if err != nil {
					t.Fatalf("NewCameraBuffer: %v", err)
				}
				if wfMesh == nil {
					wfMesh, err = render3d.UploadWireframeMesh(cx, dev, wfCPU, render3d.MeshUpload{
						Label:    "retained.wf.mesh",
						Retained: true,
					})
					if err != nil {
						t.Fatalf("UploadWireframeMesh: %v", err)
					}
				}
				if pipe == nil {
					pipe, err = render3d.NewWireframePipeline(cx, dev, camBuf.Layout(), render3d.WireframePipelineOptions{
						Label:       "retained.wf.pipe",
						ColorFormat: dev.SurfaceFormat(),
						Retained:    true,
					})
					if err != nil {
						t.Fatalf("NewWireframePipeline: %v", err)
					}
				} else {
					pipe.SetDevice(dev)
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				frames++
				if !pipe.Valid() || !wfMesh.Valid() {
					return
				}
				camBuf.WriteCamera(cam)
				pipe.BeginFrame()
				pass := frame.BeginRenderPass(gpu.RenderPassDesc{
					ColorAttachments: []gpu.ColorAttachment{{
						LoadOp:     gpu.LoadClear,
						StoreOp:    gpu.StoreStore,
						ClearColor: core.RGB(0x000040),
					}},
				})
				pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
				mat := render3d.WireframeMaterial{
					Color:     [4]float32{1, 1, 0, 1},
					LineWidth: 2.5,
				}
				if err := pipe.Draw(pass, wfMesh, math3d.Mat4Identity(), mat); err != nil {
					t.Errorf("Draw: %v", err)
				}
				pass.End()
			},
		})
	}, nsgotest.Size(48, 48), nsgotest.ManualFrames())

	app.Advance(16 * time.Millisecond)
	imgBefore, err := app.GPUReadPixels("id:wf-retained")
	if err != nil {
		t.Fatalf("GPUReadPixels before: %v", err)
	}
	b := imgBefore.Bounds()
	pxBefore := imgBefore.RGBAAt(b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2)
	if pxBefore.R < 180 || pxBefore.G < 180 {
		t.Fatalf("expected bright yellow diagonal edge before loss, got %v", pxBefore)
	}

	app.TriggerGPUDeviceLost("id:wf-retained", nsgotest.GPULostContextLost, "lost")
	if pipe.Valid() || wfMesh.Valid() {
		t.Fatalf("expected invalid resources during loss: pipe=%v mesh=%v", pipe.Valid(), wfMesh.Valid())
	}
	app.RestoreGPUDevice("id:wf-retained")
	if !pipe.Valid() || !wfMesh.Valid() {
		t.Fatalf("retained wireframe resources not restored: pipe=%v mesh=%v", pipe.Valid(), wfMesh.Valid())
	}
	before := frames
	app.Advance(16 * time.Millisecond)
	if frames == before {
		t.Fatal("OnFrame did not run after restore")
	}
	imgAfter, err := app.GPUReadPixels("id:wf-retained")
	if err != nil {
		t.Fatalf("GPUReadPixels after: %v", err)
	}
	pxAfter := imgAfter.RGBAAt(b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2)
	mcAssertPixelNear(t, "retained wireframe post-restore", pxAfter, pxBefore, 3)
}

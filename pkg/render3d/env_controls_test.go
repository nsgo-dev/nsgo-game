package render3d_test

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func renderEnvSoftFrame(t *testing.T, sr *gpu.SoftwareRenderer, clearDepth float32, draw func(pass *gpu.RenderPass)) *image.RGBA {
	t.Helper()
	dev := sr.Device()
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   clearDepth,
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

func makeAsymmetricHDRCubemap(size int) *render3d.HDRCubemap {
	cm, err := render3d.NewHDRCubemap(size)
	if err != nil {
		panic(err)
	}
	inv := 1.0 / float64(size)
	for face := range gpu.CubeFace(6) {
		for py := range size {
			v := float32((float64(py) + 0.5) * inv)
			for px := range size {
				u := float32((float64(px) + 0.5) * inv)
				d := render3d.CubeFaceDirection(face, u, v)
				// Smooth asymmetric multi-lobe HDR radiance field with distinct RGB peaks along non-aligned axes.
				r := 0.2 + 3.5*math.Pow(math.Max(0, float64(d.X)*0.8+float64(d.Y)*0.5+float64(d.Z)*0.33), 4)
				g := 0.15 + 2.8*math.Pow(math.Max(0, -float64(d.X)*0.4+float64(d.Y)*0.7-float64(d.Z)*0.59), 4)
				b := 0.1 + 4.0*math.Pow(math.Max(0, float64(d.X)*0.2-float64(d.Y)*0.6+float64(d.Z)*0.77), 4)
				cm.Faces[face][py*size+px] = [3]float32{float32(r), float32(g), float32(b)}
			}
		}
	}
	return cm
}

func rotateHDRCubemapCPU(src *render3d.HDRCubemap, q math3d.Quat) *render3d.HDRCubemap {
	dst, err := render3d.NewHDRCubemap(src.Size)
	if err != nil {
		panic(err)
	}
	invQ := q.Norm().Inverse()
	inv := 1.0 / float64(src.Size)
	for face := range gpu.CubeFace(6) {
		for py := range src.Size {
			v := float32((float64(py) + 0.5) * inv)
			for px := range src.Size {
				u := float32((float64(px) + 0.5) * inv)
				d := render3d.CubeFaceDirection(face, u, v)
				dst.Faces[face][py*src.Size+px] = src.Sample(invQ.RotateVec3(d))
			}
		}
	}
	return dst
}

func TestIrradianceSHRotateMatchesRotatedCubemap(t *testing.T) {
	baseCube := makeAsymmetricHDRCubemap(32)
	baseSH, err := render3d.ComputeIrradianceSHHDR(baseCube)
	if err != nil {
		t.Fatalf("ComputeIrradianceSHHDR: %v", err)
	}

	rotations := []struct {
		name string
		q    math3d.Quat
	}{
		{"identity", math3d.QuatIdentity()},
		{"neg_identity", math3d.Quat{W: -1}},
		{"yaw_90", math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/2)},
		{"pitch_90", math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, math.Pi/2)},
		{"roll_180", math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, math.Pi)},
		{"yaw_180", math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi)},
		{"arbitrary_axis_angle", math3d.QuatFromAxisAngle(math3d.Vec3{X: 0.37, Y: -0.81, Z: 0.45}.Norm(), 1.23)},
		{"euler_xyz", math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.7).Mul(math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, -1.1)).Mul(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, 0.42))},
	}

	sampleNormals := []math3d.Vec3{
		{X: 1, Y: 0, Z: 0},
		{X: -1, Y: 0, Z: 0},
		{X: 0, Y: 1, Z: 0},
		{X: 0, Y: -1, Z: 0},
		{X: 0, Y: 0, Z: 1},
		{X: 0, Y: 0, Z: -1},
		math3d.Vec3{X: 1, Y: 2, Z: 3}.Norm(),
		math3d.Vec3{X: -2, Y: 1, Z: -1.5}.Norm(),
		math3d.Vec3{X: 0.5, Y: -0.8, Z: 0.2}.Norm(),
	}

	for _, tc := range rotations {
		t.Run(tc.name, func(t *testing.T) {
			rotSH := baseSH.Rotate(tc.q)
			invQ := tc.q.Norm().Inverse()

			// 1. Exact algebraic invariance: Evaluate(n) on rotated SH == Evaluate(q^-1 * n) on base SH.
			for _, n := range sampleNormals {
				got := rotSH.Evaluate(n)
				want := baseSH.Evaluate(invQ.RotateVec3(n))
				for ch := range 3 {
					if diff := math.Abs(float64(got[ch] - want[ch])); !(diff <= 1e-4) {
						t.Fatalf("Evaluate(%v) ch %d = %v, want %v (diff %v)", n, ch, got[ch], want[ch], diff)
					}
				}
			}

			// 2. Match ComputeIrradianceSHHDR on a rotated cubemap.
			rotCube := rotateHDRCubemapCPU(baseCube, tc.q)
			refSH, err := render3d.ComputeIrradianceSHHDR(rotCube)
			if err != nil {
				t.Fatalf("ComputeIrradianceSHHDR(rotCube): %v", err)
			}
			for k := range 9 {
				for ch := range 3 {
					if diff := math.Abs(float64(rotSH.Coeff[k][ch] - refSH.Coeff[k][ch])); !(diff <= 0.03) {
						t.Errorf("coeff[%d][%d] = %v, ref rotated cubemap = %v (diff %v)", k, ch, rotSH.Coeff[k][ch], refSH.Coeff[k][ch], diff)
					}
				}
			}
		})
	}

	// Composition: R(q2*q1) == R(q2)(R(q1)) and inverse: R(q^-1)(R(q)) == identity.
	q1 := math3d.QuatFromAxisAngle(math3d.Vec3{X: 1, Y: 2, Z: -1}.Norm(), 0.85)
	q2 := math3d.QuatFromAxisAngle(math3d.Vec3{X: -0.5, Y: 0.3, Z: 1}.Norm(), -1.4)
	composed := baseSH.Rotate(q2.Mul(q1))
	sequential := baseSH.Rotate(q1).Rotate(q2)
	roundTrip := baseSH.Rotate(q1).Rotate(q1.Inverse())
	for k := range 9 {
		for ch := range 3 {
			if diff := math.Abs(float64(composed.Coeff[k][ch] - sequential.Coeff[k][ch])); !(diff <= 1e-4) {
				t.Errorf("composition mismatch coeff[%d][%d]: %v vs %v", k, ch, composed.Coeff[k][ch], sequential.Coeff[k][ch])
			}
			if diff := math.Abs(float64(roundTrip.Coeff[k][ch] - baseSH.Coeff[k][ch])); !(diff <= 1e-4) {
				t.Errorf("inverse round-trip mismatch coeff[%d][%d]: %v vs %v", k, ch, roundTrip.Coeff[k][ch], baseSH.Coeff[k][ch])
			}
		}
	}

	// Non-unit quat normalization and zero/NaN/Inf sanitization.
	scaledQ := math3d.Quat{X: q1.X * 5, Y: q1.Y * 5, Z: q1.Z * 5, W: q1.W * 5}
	gotScaled := baseSH.Rotate(scaledQ)
	wantQ1 := baseSH.Rotate(q1)
	for k := range 9 {
		for ch := range 3 {
			if diff := math.Abs(float64(gotScaled.Coeff[k][ch] - wantQ1.Coeff[k][ch])); !(diff <= 1e-4) {
				t.Errorf("non-unit quat coeff[%d][%d]: %v vs %v", k, ch, gotScaled.Coeff[k][ch], wantQ1.Coeff[k][ch])
			}
		}
	}
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	for _, bad := range []math3d.Quat{
		{},
		{X: nan, W: 1},
		{Y: inf, W: 1},
	} {
		if got := baseSH.Rotate(bad); got != baseSH {
			t.Errorf("bad quat %v did not return identity SH", bad)
		}
	}
}

func makeCheckerCubemap(size int) *render3d.Cubemap {
	cm := &render3d.Cubemap{}
	for face := range 6 {
		img := image.NewRGBA(image.Rect(0, 0, size, size))
		for y := range size {
			for x := range size {
				// Combine coarse (size/2) and fine (4x4) checkerboards so mid-level
				// mips still retain coarse contrast while fine detail averages out,
				// and the 1x1 top mip collapses both to the shared mean (130).
				v := 130
				if ((x/(size/2))+(y/(size/2)))%2 == 0 {
					v += 55
				} else {
					v -= 55
				}
				if ((x/4)+(y/4))%2 == 0 {
					v += 55
				} else {
					v -= 55
				}
				c := uint8(v)
				img.SetRGBA(x, y, color.RGBA{R: c, G: c, B: c, A: 255})
			}
		}
		cm.Faces[face] = img
	}
	return cm
}

func imageLumaVariance(img *image.RGBA) (mean, variance float64) {
	b := img.Bounds()
	n := float64(b.Dx() * b.Dy())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			mean += (float64(c.R) + float64(c.G) + float64(c.B)) / 3.0
		}
	}
	mean /= n
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			l := (float64(c.R) + float64(c.G) + float64(c.B)) / 3.0
			d := l - mean
			variance += d * d
		}
	}
	variance /= n
	return mean, variance
}

func TestBackgroundBlurrinessMonotonicSmoothing(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cm := makeCheckerCubemap(64)
	cube, err := render3d.UploadCubemap(nil, dev, cm, render3d.CubemapUpload{
		Label:        "blur-checker",
		GenerateMips: true,
	})
	if err != nil {
		t.Fatalf("UploadCubemap: %v", err)
	}
	t.Cleanup(func() { _ = cube.Close() })
	if cube.MipLevels() < 5 {
		t.Fatalf("expected >= 5 mip levels, got %d", cube.MipLevels())
	}

	pipe, err := render3d.NewSkyboxPipeline(nil, dev, render3d.SkyboxPipelineDesc{
		Label:       "blur-sky",
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewSkyboxPipeline: %v", err)
	}
	t.Cleanup(func() { _ = pipe.Close() })

	bg, err := pipe.BindCubemap(nil, cube)
	if err != nil {
		t.Fatalf("BindCubemap: %v", err)
	}
	t.Cleanup(func() { _ = bg.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(70), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{Z: -1}, math3d.Vec3Up())

	renderWithBlur := func(blur float32) *image.RGBA {
		u := render3d.NewSkyboxUniform(cam)
		u.BackgroundBlurriness = blur
		// Leave u.MaxLOD = 0 on blur=0.5 to also exercise SkyboxPipeline's boundMaxLOD fallback.
		if blur == 1.0 {
			u.MaxLOD = cube.MaxLOD()
		}
		pipe.Write(u)
		return renderEnvSoftFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
			pipe.Draw(pass, bg)
		})
	}

	mean0, var0 := imageLumaVariance(renderWithBlur(0.0))
	mean5, var5 := imageLumaVariance(renderWithBlur(0.5))
	mean1, var1 := imageLumaVariance(renderWithBlur(1.0))

	if !(var0 > var5 && var5 > var1) {
		t.Fatalf("expected variance to decrease monotonically with blurriness: var(0)=%.2f var(0.5)=%.2f var(1.0)=%.2f", var0, var5, var1)
	}
	if !(var0 >= 500) || !(var1 <= 10) {
		t.Fatalf("unexpected blur variance bounds: var(0)=%.2f (want >500), var(1.0)=%.2f (want <10)", var0, var1)
	}
	if !(math.Abs(mean0-mean1) <= 15) {
		t.Fatalf("mean luminance drifted under blur: mean(0)=%.2f mean(1.0)=%.2f (mean0.5=%.2f)", mean0, mean1, mean5)
	}
}

func TestBackgroundIntensityScalesBackdropWithoutAlteringIBL(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cm := cardinalCubemap(16)
	sh, err := render3d.ComputeIrradianceSH(cm)
	if err != nil {
		t.Fatalf("ComputeIrradianceSH: %v", err)
	}
	pref, err := render3d.PrefilterEnvironment(cm, render3d.PrefilterOptions{BaseSize: 16, MipLevels: 4, SampleCount: 16})
	if err != nil {
		t.Fatalf("PrefilterEnvironment: %v", err)
	}
	skyCube, err := render3d.UploadCubemap(nil, dev, cm, render3d.CubemapUpload{Label: "bg-int-sky"})
	if err != nil {
		t.Fatalf("UploadCubemap sky: %v", err)
	}
	t.Cleanup(func() { _ = skyCube.Close() })
	prefCube, err := render3d.UploadCubemap(nil, dev, pref, render3d.CubemapUpload{Label: "bg-int-pref"})
	if err != nil {
		t.Fatalf("UploadCubemap pref: %v", err)
	}
	t.Cleanup(func() { _ = prefCube.Close() })

	skyPipe, err := render3d.NewSkyboxPipeline(nil, dev, render3d.SkyboxPipelineDesc{
		Label:       "bg-int-sky-pipe",
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewSkyboxPipeline: %v", err)
	}
	t.Cleanup(func() { _ = skyPipe.Close() })
	skyBG, err := skyPipe.BindCubemap(nil, skyCube)
	if err != nil {
		t.Fatalf("BindCubemap: %v", err)
	}
	t.Cleanup(func() { _ = skyBG.Close() })

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	iblBuf, err := render3d.NewGPUIBLBuffer(nil, dev, prefCube, render3d.NewIBLUniform(sh, prefCube, 1.0), render3d.IBLBufferOptions{Label: "bg-int-ibl"})
	if err != nil {
		t.Fatalf("NewGPUIBLBuffer: %v", err)
	}
	t.Cleanup(func() { _ = iblBuf.Close() })

	sphereMesh := uvSphereMesh(0.7, 16, 12)
	gpuMesh, err := render3d.UploadMesh(nil, dev, sphereMesh, render3d.MeshUpload{Label: "bg-int-sphere"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = gpuMesh.Close() })

	matLayout, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Entries: []gpu.BindGroupLayoutEntry{{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform}},
	})
	if err != nil {
		t.Fatalf("matLayout: %v", err)
	}
	t.Cleanup(func() { _ = matLayout.Close() })

	var matBytes [96]byte
	model := math3d.Mat4Identity()
	for i, f := range model {
		binary.LittleEndian.PutUint32(matBytes[i*4:], math.Float32bits(f))
	}
	putMat := func(off int, v float32) { binary.LittleEndian.PutUint32(matBytes[off:], math.Float32bits(v)) }
	putMat(64, 0.85)
	putMat(68, 0.85)
	putMat(72, 0.85)
	putMat(76, 1.0)
	putMat(80, 0.2)  // metallic
	putMat(84, 0.35) // roughness
	putMat(88, 1.0)  // ao

	matBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{Size: 96, Usage: gpu.UsageUniform | gpu.UsageCopyDst, Data: matBytes[:]})
	if err != nil {
		t.Fatalf("matBuf: %v", err)
	}
	t.Cleanup(func() { _ = matBuf.Close() })
	matBG, err := dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Layout:  matLayout,
		Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: matBuf, Size: 96}},
	})
	if err != nil {
		t.Fatalf("matBG: %v", err)
	}
	t.Cleanup(func() { _ = matBG.Close() })

	mod, err := gpu.CompileWGSL(makeIBLSphereWGSL())
	if err != nil {
		t.Fatalf("CompileWGSL: %v", err)
	}
	spherePipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       []*gpu.BindGroupLayout{camBuf.Layout(), matLayout, iblBuf.Layout()},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullBack},
		DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth24Plus, DepthWrite: true, DepthCompare: gpu.CompareLess},
		Targets:       []gpu.ColorTargetState{{Format: dev.SurfaceFormat(), WriteMask: gpu.ColorWriteAll}},
	})
	if err != nil {
		t.Fatalf("spherePipe: %v", err)
	}
	t.Cleanup(func() { _ = spherePipe.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3}, math3d.DegToRad(50), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	renderScene := func(bgIntensity float32) *image.RGBA {
		u := render3d.NewSkyboxUniform(cam)
		u.BackgroundIntensity = bgIntensity
		skyPipe.Write(u)
		return renderEnvSoftFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
			pass.SetPipeline(spherePipe)
			pass.SetBindGroup(0, camBuf.BindGroup())
			pass.SetBindGroup(1, matBG)
			pass.SetBindGroup(testIBLGroup, iblBuf.BindGroup())
			gpuMesh.Draw(pass)
			skyPipe.Draw(pass, skyBG)
		})
	}

	imgFull := renderScene(1.0)
	imgQuarter := renderScene(0.25)
	imgZero := renderScene(0.0)

	// Center pixel hits the IBL-lit sphere: must stay pixel-identical across all BackgroundIntensity values.
	cFull := imgFull.RGBAAt(w/2, h/2)
	cQuarter := imgQuarter.RGBAAt(w/2, h/2)
	cZero := imgZero.RGBAAt(w/2, h/2)
	if cFull != cQuarter || cFull != cZero {
		t.Fatalf("sphere IBL center pixel changed with BackgroundIntensity: full=%v quarter=%v zero=%v", cFull, cQuarter, cZero)
	}
	if cFull.R == 0 && cFull.G == 0 && cFull.B == 0 {
		t.Fatalf("expected lit sphere at center, got black")
	}

	// Corner pixel hits the skybox (-Z Magenta): scales proportionally and goes black at 0.
	bgFull := imgFull.RGBAAt(2, 2)
	bgQuarter := imgQuarter.RGBAAt(2, 2)
	bgZero := imgZero.RGBAAt(2, 2)
	if bgFull.R < 180 || bgQuarter.R >= bgFull.R/2 || bgQuarter.R < 30 {
		t.Fatalf("unexpected skybox scaling: full=%v quarter=%v", bgFull, bgQuarter)
	}
	if bgZero.R != 0 || bgZero.G != 0 || bgZero.B != 0 {
		t.Fatalf("expected black skybox at BackgroundIntensity=0, got %v", bgZero)
	}
}

func TestEnvRotationCoherentSkyboxAndIBLZeroAllocs(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	// Cardinal cubemap: +X Red, -X Green, +Y Blue, -Y Yellow, +Z Cyan, -Z Magenta.
	cm := cardinalCubemap(16)
	sh, err := render3d.ComputeIrradianceSH(cm)
	if err != nil {
		t.Fatalf("ComputeIrradianceSH: %v", err)
	}
	pref, err := render3d.PrefilterEnvironment(cm, render3d.PrefilterOptions{BaseSize: 16, MipLevels: 4, SampleCount: 16})
	if err != nil {
		t.Fatalf("PrefilterEnvironment: %v", err)
	}
	skyCube, err := render3d.UploadCubemap(nil, dev, cm, render3d.CubemapUpload{Label: "rot-sky"})
	if err != nil {
		t.Fatalf("UploadCubemap sky: %v", err)
	}
	t.Cleanup(func() { _ = skyCube.Close() })
	prefCube, err := render3d.UploadCubemap(nil, dev, pref, render3d.CubemapUpload{Label: "rot-pref"})
	if err != nil {
		t.Fatalf("UploadCubemap pref: %v", err)
	}
	t.Cleanup(func() { _ = prefCube.Close() })

	skyPipe, err := render3d.NewSkyboxPipeline(nil, dev, render3d.SkyboxPipelineDesc{
		Label:       "rot-sky-pipe",
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewSkyboxPipeline: %v", err)
	}
	t.Cleanup(func() { _ = skyPipe.Close() })
	skyBG, err := skyPipe.BindCubemap(nil, skyCube)
	if err != nil {
		t.Fatalf("BindCubemap: %v", err)
	}
	t.Cleanup(func() { _ = skyBG.Close() })

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	iblBuf, err := render3d.NewGPUIBLBuffer(nil, dev, prefCube, render3d.NewIBLUniform(sh, prefCube, 1.0), render3d.IBLBufferOptions{Label: "rot-ibl"})
	if err != nil {
		t.Fatalf("NewGPUIBLBuffer: %v", err)
	}
	t.Cleanup(func() { _ = iblBuf.Close() })

	sphereMesh := uvSphereMesh(0.75, 16, 12)
	gpuMesh, err := render3d.UploadMesh(nil, dev, sphereMesh, render3d.MeshUpload{Label: "rot-sphere"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = gpuMesh.Close() })

	matLayout, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Entries: []gpu.BindGroupLayoutEntry{{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform}},
	})
	if err != nil {
		t.Fatalf("matLayout: %v", err)
	}
	t.Cleanup(func() { _ = matLayout.Close() })

	makeMatBG := func(metallic, roughness float32) (*gpu.Buffer, *gpu.BindGroup) {
		var matBytes [96]byte
		model := math3d.Mat4Identity()
		for i, f := range model {
			binary.LittleEndian.PutUint32(matBytes[i*4:], math.Float32bits(f))
		}
		put := func(off int, v float32) { binary.LittleEndian.PutUint32(matBytes[off:], math.Float32bits(v)) }
		put(64, 1.0)
		put(68, 1.0)
		put(72, 1.0)
		put(76, 1.0)
		put(80, metallic)
		put(84, roughness)
		put(88, 1.0)
		buf, err := dev.CreateBuffer(nil, gpu.BufferDesc{Size: 96, Usage: gpu.UsageUniform | gpu.UsageCopyDst, Data: matBytes[:]})
		if err != nil {
			t.Fatalf("matBuf: %v", err)
		}
		bg, err := dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
			Layout:  matLayout,
			Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: buf, Size: 96}},
		})
		if err != nil {
			t.Fatalf("matBG: %v", err)
		}
		return buf, bg
	}
	chromeBuf, chromeBG := makeMatBG(1.0, 0.05)
	t.Cleanup(func() { _ = chromeBG.Close(); _ = chromeBuf.Close() })
	matteBuf, matteBG := makeMatBG(0.0, 1.0)
	t.Cleanup(func() { _ = matteBG.Close(); _ = matteBuf.Close() })

	mod, err := gpu.CompileWGSL(makeIBLSphereWGSL())
	if err != nil {
		t.Fatalf("CompileWGSL: %v", err)
	}
	spherePipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       []*gpu.BindGroupLayout{camBuf.Layout(), matLayout, iblBuf.Layout()},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullBack},
		DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth24Plus, DepthWrite: true, DepthCompare: gpu.CompareLess},
		Targets:       []gpu.ColorTargetState{{Format: dev.SurfaceFormat(), WriteMask: gpu.ColorWriteAll}},
	})
	if err != nil {
		t.Fatalf("spherePipe: %v", err)
	}
	t.Cleanup(func() { _ = spherePipe.Close() })

	// Camera at +Z looking toward -Z:
	// - Skybox corner sees -Z (unrotated = Magenta).
	// - Sphere center normal = +Z, view = +Z, reflection = +Z (unrotated = Cyan).
	// Rotate environment by +90 deg around +Y:
	//   R(+X) = -Z (so -Z now shows +X Red!)
	//   R(-X) = +Z (so +Z now shows -X Green!)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3}, math3d.DegToRad(50), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	beforeTex, beforeBuf := render3d.ResourceTotals()

	renderRot := func(q math3d.Quat, matBG *gpu.BindGroup) *image.RGBA {
		su := render3d.NewSkyboxUniform(cam)
		su.Rotation = q
		skyPipe.Write(su)

		iu := render3d.NewIBLUniform(sh, prefCube, 1.0)
		iu.Rotation = q
		if err := iblBuf.Update(dev, iu); err != nil {
			t.Fatalf("iblBuf.Update: %v", err)
		}
		return renderEnvSoftFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
			pass.SetPipeline(spherePipe)
			pass.SetBindGroup(0, camBuf.BindGroup())
			pass.SetBindGroup(1, matBG)
			pass.SetBindGroup(testIBLGroup, iblBuf.BindGroup())
			gpuMesh.Draw(pass)
			skyPipe.Draw(pass, skyBG)
		})
	}

	q90 := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/2)
	chrome0 := renderRot(math3d.QuatIdentity(), chromeBG)
	chrome90 := renderRot(q90, chromeBG)
	matte0 := renderRot(math3d.QuatIdentity(), matteBG)
	matte90 := renderRot(q90, matteBG)

	afterTex, afterBuf := render3d.ResourceTotals()
	if afterTex != beforeTex || afterBuf != beforeBuf {
		t.Fatalf("ResourceTotals changed during runtime EnvironmentRotation: tex %d->%d buf %d->%d", beforeTex, afterTex, beforeBuf, afterBuf)
	}

	// Skybox at corner: unrotated -Z = Magenta (high R, low G, high B); +90Y moves +X Red to -Z (high R, low G, low B).
	bg0 := chrome0.RGBAAt(2, 2)
	bg90 := chrome90.RGBAAt(2, 2)
	if !(bg0.R > 180 && bg0.B > 180 && bg0.G < 90) {
		t.Fatalf("unrotated skybox (-Z) = %v, want Magenta", bg0)
	}
	if !(bg90.R > 180 && bg90.G < 90 && bg90.B < 90) {
		t.Fatalf("rotated +90Y skybox (-Z) = %v, want Red (+X)", bg90)
	}

	// Chrome sphere specular reflection (+Z): unrotated = Cyan (low R, high G, high B); +90Y moves -X Green to +Z (low R, high G, low B).
	sp0 := chrome0.RGBAAt(w/2, h/2)
	sp90 := chrome90.RGBAAt(w/2, h/2)
	if !(sp0.G > 140 && sp0.B > 140 && sp0.R < 90) {
		t.Fatalf("unrotated chrome reflection (+Z) = %v, want Cyan", sp0)
	}
	if !(sp90.G > 140 && sp90.R < 90 && sp90.B < 90) {
		t.Fatalf("rotated +90Y chrome reflection (+Z) = %v, want Green (-X)", sp90)
	}

	// Matte sphere diffuse SH (+Z normal): unrotated sees Cyan (+Z) => B > R; +90Y moves -X Green to +Z => G > B and G > R!
	mt0 := matte0.RGBAAt(w/2, h/2)
	mt90 := matte90.RGBAAt(w/2, h/2)
	if !(mt0.B > mt0.R+20) {
		t.Fatalf("unrotated matte diffuse (+Z) = %v, expected Cyan-tinted B > R", mt0)
	}
	if !(mt90.G > mt90.B+20 && mt90.G > mt90.R+20) {
		t.Fatalf("rotated +90Y matte diffuse (+Z) = %v, expected Green-tinted G > B, R", mt90)
	}
}

func TestGroundedSkyboxParamsAndDirectionReference(t *testing.T) {
	if (render3d.GroundedSkyboxParams{}).Enabled() {
		t.Fatal("zero GroundedSkyboxParams must be disabled")
	}
	if err := (render3d.GroundedSkyboxParams{}).Validate(); err != nil {
		t.Fatalf("zero GroundedSkyboxParams.Validate: %v", err)
	}
	valid := render3d.GroundedSkyboxParams{Height: 2, Radius: 50, Center: math3d.Vec3{X: 1, Y: 0, Z: -2}}
	if !valid.Enabled() {
		t.Fatal("valid GroundedSkyboxParams must be enabled")
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid.Validate: %v", err)
	}
	nan := float32(math.NaN())
	for _, bad := range []render3d.GroundedSkyboxParams{
		{Height: -1, Radius: 10},
		{Height: 1, Radius: -10},
		{Height: 0, Radius: 10},
		{Height: nan, Radius: 10},
		{Height: 1, Radius: nan},
		{Height: 1, Radius: 10, Center: math3d.Vec3{X: nan}},
	} {
		if err := bad.Validate(); !errors.Is(err, render3d.ErrInvalidCubemap) {
			t.Errorf("bad %+v: err = %v, want ErrInvalidCubemap", bad, err)
		}
		if bad.Sanitize().Enabled() {
			t.Errorf("bad %+v sanitized to enabled", bad)
		}
	}

	// Capture-origin invariance: camera at (Center.X, Center.Y + Height, Center.Z) reproduces dir identically.
	captureOrigin := math3d.Vec3{X: valid.Center.X, Y: valid.Center.Y + valid.Height, Z: valid.Center.Z}
	for _, d := range []math3d.Vec3{
		{X: 0, Y: -1, Z: 0},
		{X: 0, Y: 1, Z: 0},
		{X: 1, Y: 0, Z: 0},
		math3d.Vec3{X: 0.4, Y: -0.3, Z: -0.8}.Norm(),
		math3d.Vec3{X: -0.6, Y: 0.5, Z: 0.2}.Norm(),
	} {
		got := render3d.ProjectGroundedSkyboxDirection(captureOrigin, d, valid)
		if !(got.Sub(d).Len() <= 1e-4) {
			t.Errorf("at capture origin, dir %v projected to %v", d, got)
		}
	}

	// Horizon continuity near dir.y = 0 and camera outside dome (zero NaN).
	outsideCam := math3d.Vec3{X: 200, Y: 10, Z: 0}
	for _, dy := range []float32{-1e-7, -1e-5, 0, 1e-5, 1e-7} {
		d := math3d.Vec3{X: 1, Y: dy, Z: 0}.Norm()
		got := render3d.ProjectGroundedSkyboxDirection(outsideCam, d, valid)
		if math.IsNaN(float64(got.X)) || math.IsNaN(float64(got.Y)) || math.IsNaN(float64(got.Z)) {
			t.Fatalf("NaN for outsideCam dir %v", d)
		}
	}
}

func makeFloorMarkerCubemap(size int) *render3d.Cubemap {
	// Lower hemisphere encodes radial distance from nadir (-Y):
	// near nadir (angle < 20 deg from -Y) -> bright Red;
	// mid floor ring -> bright Green;
	// upper hemisphere (y >= 0) -> bright Blue with a Yellow stripe near +X.
	cm := &render3d.Cubemap{}
	inv := 1.0 / float64(size)
	for face := range gpu.CubeFace(6) {
		img := image.NewRGBA(image.Rect(0, 0, size, size))
		for py := range size {
			v := float32((float64(py) + 0.5) * inv)
			for px := range size {
				u := float32((float64(px) + 0.5) * inv)
				d := render3d.CubeFaceDirection(face, u, v)
				var c color.RGBA
				switch {
				case d.Y < -0.92:
					c = color.RGBA{R: 250, G: 20, B: 20, A: 255} // Nadir bullseye: Red
				case d.Y < 0:
					if d.X > 0 {
						c = color.RGBA{R: 20, G: 230, B: 40, A: 255} // +X floor: Green
					} else {
						c = color.RGBA{R: 20, G: 190, B: 230, A: 255} // -X floor: Cyan
					}
				default:
					if d.X > 0.7 {
						c = color.RGBA{R: 240, G: 230, B: 30, A: 255} // +X sky: Yellow
					} else {
						c = color.RGBA{R: 30, G: 60, B: 240, A: 255} // Upper dome: Blue
					}
				}
				img.SetRGBA(xInt(px), xInt(py), c)
			}
		}
		cm.Faces[face] = img
	}
	return cm
}

func xInt(v int) int { return v }

func TestGroundedSkyboxParallaxDomeAndComposition(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cm := makeFloorMarkerCubemap(32)
	cube, err := render3d.UploadCubemap(nil, dev, cm, render3d.CubemapUpload{Label: "grounded-cube", GenerateMips: true})
	if err != nil {
		t.Fatalf("UploadCubemap: %v", err)
	}
	t.Cleanup(func() { _ = cube.Close() })

	grounded := render3d.GroundedSkyboxParams{Height: 2, Radius: 40, Center: math3d.Vec3Zero()}

	// Test both standard-Z and Reversed-Z skybox pipelines.
	for _, revZ := range []bool{false, true} {
		name := "standard_z"
		if revZ {
			name = "reversed_z"
		}
		t.Run(name, func(t *testing.T) {
			pipe, err := render3d.NewSkyboxPipeline(nil, dev, render3d.SkyboxPipelineDesc{
				Label:       "grounded-" + name,
				DepthFormat: gpu.FormatDepth24Plus,
				ReversedZ:   revZ,
			})
			if err != nil {
				t.Fatalf("NewSkyboxPipeline: %v", err)
			}
			t.Cleanup(func() { _ = pipe.Close() })
			bg, err := pipe.BindCubemap(nil, cube)
			if err != nil {
				t.Fatalf("BindCubemap: %v", err)
			}
			t.Cleanup(func() { _ = bg.Close() })

			clearDepth := float32(1.0)
			if revZ {
				clearDepth = 0.0
			}

			makeProj := func(ortho bool) math3d.Mat4 {
				if ortho {
					if revZ {
						return math3d.OrthoReversedZO(-4, 4, -4, 4, 0.1, 100)
					}
					return math3d.Ortho(-4, 4, -4, 4, 0.1, 100)
				}
				if revZ {
					return math3d.PerspectiveReversedZO(math3d.DegToRad(60), 1, 0.1, 100)
				}
				return math3d.Perspective(math3d.DegToRad(60), 1, 0.1, 100)
			}

			renderView := func(pos, target, up math3d.Vec3, ortho bool, rot math3d.Quat, blur, bgInt float32) *image.RGBA {
				view := math3d.LookAt(pos, target, up)
				proj := makeProj(ortho)
				u := render3d.NewSkyboxUniformFromMatrices(view, proj)
				u.Grounded = grounded
				u.Rotation = rot
				u.BackgroundBlurriness = blur
				u.BackgroundIntensity = bgInt
				pipe.Write(u)
				return renderEnvSoftFrame(t, sr, clearDepth, func(pass *gpu.RenderPass) {
					pipe.Draw(pass, bg)
				})
			}

			// 1. Floor parallax: looking straight down from (0, 2, 0) hits nadir (Red),
			// while moving horizontally to (4, 2, 0) looking straight down hits (4, 0, 0) -> +X floor (Green)!
			downOrigin := renderView(math3d.Vec3{X: 0, Y: 2, Z: 0}, math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{Z: -1}, false, math3d.QuatIdentity(), 0, 1)
			downShifted := renderView(math3d.Vec3{X: 4, Y: 2, Z: 0}, math3d.Vec3{X: 4, Y: 0, Z: 0}, math3d.Vec3{Z: -1}, false, math3d.QuatIdentity(), 0, 1)
			c0 := downOrigin.RGBAAt(w/2, h/2)
			cShift := downShifted.RGBAAt(w/2, h/2)
			if !(c0.R > 200 && c0.G < 60) {
				t.Fatalf("looking down at origin = %v, want Red nadir", c0)
			}
			if !(cShift.G > 180 && cShift.R < 60) {
				t.Fatalf("looking down from X=4 = %v, want Green +X floor parallax", cShift)
			}

			// 2. Floor lock across horizontal + vertical camera move: aiming at (0, 0, 0) from (3, 4, 0) still hits nadir Red!
			aimedAnchor := renderView(math3d.Vec3{X: 3, Y: 4, Z: 0}, math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up(), false, math3d.QuatIdentity(), 0, 1)
			cAnchor := aimedAnchor.RGBAAt(w/2, h/2)
			if !(cAnchor.R > 200 && cAnchor.G < 60) {
				t.Fatalf("aiming at floor anchor (0,0,0) from (3,4,0) = %v, want Red nadir lock", cAnchor)
			}

			// 3. Upper hemisphere dome projection: looking upward at +Y sees Blue dome.
			lookUp := renderView(math3d.Vec3{X: 2, Y: 2, Z: 0}, math3d.Vec3{X: 2, Y: 10, Z: 0}, math3d.Vec3{Z: -1}, false, math3d.QuatIdentity(), 0, 1)
			cUp := lookUp.RGBAAt(w/2, h/2)
			if !(cUp.B > 180 && cUp.R < 80) {
				t.Fatalf("looking up at dome = %v, want Blue", cUp)
			}

			// 4. Composition with EnvironmentRotation (180 deg yaw swaps +X Green floor and -X Cyan floor).
			rot180 := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi)
			downRot := renderView(math3d.Vec3{X: 4, Y: 2, Z: 0}, math3d.Vec3{X: 4, Y: 0, Z: 0}, math3d.Vec3{Z: -1}, false, rot180, 0, 1)
			cRot := downRot.RGBAAt(w/2, h/2)
			if !(cRot.B > 180 && cRot.G > 140 && cRot.R < 60) {
				t.Fatalf("looking down from X=4 with 180 deg EnvironmentRotation = %v, want Cyan (-X floor)", cRot)
			}

			// 5. Composition with BackgroundIntensity = 0.5 dims the floor cleanly.
			downDim := renderView(math3d.Vec3{X: 0, Y: 2, Z: 0}, math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{Z: -1}, false, math3d.QuatIdentity(), 0, 0.5)
			cDim := downDim.RGBAAt(w/2, h/2)
			if !(cDim.R > 80 && cDim.R < 160) {
				t.Fatalf("grounded skybox with BackgroundIntensity=0.5 = %v, want ~half Red", cDim)
			}

			// 6. Orthographic camera looking straight down at (0,0,0) renders Red bullseye at center and Green/Cyan on the sides!
			orthoImg := renderView(math3d.Vec3{X: 0, Y: 2, Z: 0}, math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{Z: -1}, true, math3d.QuatIdentity(), 0, 1)
			cOrthoCenter := orthoImg.RGBAAt(w/2, h/2)
			cOrthoRight := orthoImg.RGBAAt(w-4, h/2)
			if !(cOrthoCenter.R > 200 && cOrthoCenter.G < 60) {
				t.Fatalf("ortho grounded center = %v, want Red nadir", cOrthoCenter)
			}
			if !(cOrthoRight.G > 140 && cOrthoRight.R < 80) {
				t.Fatalf("ortho grounded right = %v, want Green/Cyan floor parallax", cOrthoRight)
			}
		})
	}
}

func TestProbeIBLUniformSkyRotationLeavesLocalProbeUnrotated(t *testing.T) {
	u := render3d.ProbeIBLUniform{
		Intensity:   1,
		SkyWeight:   1,
		SkyRotation: math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/2),
	}
	if err := u.Validate(); err != nil {
		t.Fatalf("valid ProbeIBLUniform with SkyRotation: %v", err)
	}
	uBad := u
	uBad.SkyRotation.X = float32(math.NaN())
	if err := uBad.Validate(); !errors.Is(err, render3d.ErrInvalidProbe) {
		t.Fatalf("NaN SkyRotation err = %v, want ErrInvalidProbe", err)
	}
	var dst [render3d.ProbeIBLUniformSize]byte
	if allocs := testing.AllocsPerRun(50, func() { u.Encode(dst[:]) }); allocs != 0 {
		t.Fatalf("ProbeIBLUniform.Encode allocs = %v, want 0", allocs)
	}
	// Verify sky_inv_rot rows are written at offset 256..304.
	readF32 := func(off int) float32 {
		return math.Float32frombits(binary.LittleEndian.Uint32(dst[off:]))
	}
	// +90 deg around Y -> R = [[0,0,1],[0,1,0],[-1,0,0]], R^-1 = [[0,0,-1],[0,1,0],[1,0,0]].
	if !(math.Abs(float64(readF32(256+8)+1)) <= 1e-4) || !(math.Abs(float64(readF32(272+4)-1)) <= 1e-4) || !(math.Abs(float64(readF32(288)-1)) <= 1e-4) {
		t.Fatalf("unexpected encoded sky_inv_rot rows: [%v,%v,%v] [%v,%v,%v] [%v,%v,%v]",
			readF32(256), readF32(260), readF32(264),
			readF32(272), readF32(276), readF32(280),
			readF32(288), readF32(292), readF32(296))
	}

	t.Run("gpu_sky_rotates_local_probe_unrotated", func(t *testing.T) {
		const w, h = 32, 32
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		dev := sr.Device()

		cm := cardinalCubemap(16)
		pref, err := render3d.PrefilterEnvironment(cm, render3d.PrefilterOptions{BaseSize: 16, MipLevels: 4, SampleCount: 16})
		if err != nil {
			t.Fatalf("PrefilterEnvironment: %v", err)
		}
		skyCube, err := render3d.UploadCubemap(nil, dev, pref, render3d.CubemapUpload{Label: "probe-sky"})
		if err != nil {
			t.Fatalf("UploadCubemap sky: %v", err)
		}
		t.Cleanup(func() { _ = skyCube.Close() })
		localCube, err := render3d.UploadCubemap(nil, dev, pref, render3d.CubemapUpload{Label: "probe-local"})
		if err != nil {
			t.Fatalf("UploadCubemap local: %v", err)
		}
		t.Cleanup(func() { _ = localCube.Close() })

		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3}, math3d.DegToRad(50), 1, 0.1, 100)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		t.Cleanup(func() { _ = camBuf.Close() })
		camBuf.WriteCamera(cam)

		lightBuf, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{}, render3d.LightBufferOptions{})
		if err != nil {
			t.Fatalf("NewLightBuffer: %v", err)
		}
		t.Cleanup(func() { _ = lightBuf.Close() })

		mat := render3d.PBRMaterial{
			BaseColor: math3d.Vec3One(),
			Metallic:  1.0,
			Roughness: 0.05,
		}
		drawBuf, err := render3d.NewPBRDrawBuffer(nil, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat), false)
		if err != nil {
			t.Fatalf("NewPBRDrawBuffer: %v", err)
		}
		t.Cleanup(func() { _ = drawBuf.Close() })

		probeIBL, err := render3d.NewGPUProbeIBLBuffer(nil, dev, render3d.ProbeIBLBufferOptions{Label: "probe-sky-rot"})
		if err != nil {
			t.Fatalf("NewGPUProbeIBLBuffer: %v", err)
		}
		t.Cleanup(func() { _ = probeIBL.Close() })

		pipe, err := render3d.NewLitPBRProbeIBLPipeline(nil, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), probeIBL.Layout(), gpu.FormatDepth24Plus)
		if err != nil {
			t.Fatalf("NewLitPBRProbeIBLPipeline: %v", err)
		}
		quad, err := render3d.UploadMesh(nil, dev, probeQuadMesh(3), render3d.MeshUpload{Label: "probe-quad"})
		if err != nil {
			t.Fatalf("UploadMesh: %v", err)
		}
		t.Cleanup(func() { _ = quad.Close() })

		drawBuf.Write(dev, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat))

		renderProbe := func(skyWeight float32, probe0 *render3d.GPUCubemap, probe0Weight float32, skyRot math3d.Quat) color.RGBA {
			pu := render3d.ProbeIBLUniform{
				Intensity:   1,
				SkyMaxLOD:   skyCube.MaxLOD(),
				SkyWeight:   skyWeight,
				SkyRotation: skyRot,
			}
			if probe0 != nil {
				pu.Probe0Weight = probe0Weight
				pu.Probe0MaxLOD = probe0.MaxLOD()
			}
			if err := probeIBL.Update(dev, pu, probe0, nil, skyCube); err != nil {
				t.Fatalf("probeIBL.Update: %v", err)
			}
			img := renderEnvSoftFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
				pass.SetPipeline(pipe)
				pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
				lightBuf.Bind(pass)
				pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
				probeIBL.Bind(pass)
				quad.Draw(pass)
			})
			return img.RGBAAt(w/2, h/2)
		}

		q90 := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/2)

		// Sky-only: +Z reflection is Cyan unrotated, Green (-X rotated to +Z) under +90Y SkyRotation.
		skyId := renderProbe(1, nil, 0, math3d.QuatIdentity())
		skyRot := renderProbe(1, nil, 0, q90)
		if !(skyId.G > 180 && skyId.B > 180 && skyId.R < 140) {
			t.Fatalf("sky-only unrotated reflection = %v, want Cyan", skyId)
		}
		if !(skyRot.G > 180 && skyRot.R < 140 && skyRot.B < 140) {
			t.Fatalf("sky-only +90Y SkyRotation reflection = %v, want Green", skyRot)
		}

		// Local probe-only: +Z reflection stays Cyan regardless of SkyRotation.
		locId := renderProbe(0, localCube, 1, math3d.QuatIdentity())
		locRot := renderProbe(0, localCube, 1, q90)
		if !(locId.G > 180 && locId.B > 180 && locId.R < 140) {
			t.Fatalf("local-probe unrotated reflection = %v, want Cyan", locId)
		}
		if locRot != locId {
			t.Fatalf("SkyRotation altered local probe reflection: unrotated=%v rotated=%v", locId, locRot)
		}
	})
}

func TestEquirectangularSkyboxEnvControls(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	pipe, err := render3d.NewEquirectangularSkyboxPipeline(nil, dev, render3d.SkyboxPipelineDesc{
		Label:       "equirect-env-ctrl",
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewEquirectangularSkyboxPipeline: %v", err)
	}
	t.Cleanup(func() { _ = pipe.Close() })

	t.Run("blurriness_auto_maxlod", func(t *testing.T) {
		const tw, th = 64, 32
		img := image.NewRGBA(image.Rect(0, 0, tw, th))
		for y := range th {
			for x := range tw {
				v := 130
				if ((x/16)+(y/16))%2 == 0 {
					v += 55
				} else {
					v -= 55
				}
				if ((x/2)+(y/2))%2 == 0 {
					v += 55
				} else {
					v -= 55
				}
				c := uint8(v)
				img.SetRGBA(x, y, color.RGBA{R: c, G: c, B: c, A: 255})
			}
		}
		tex, err := render3d.UploadTexture(nil, dev, img, render3d.TextureUpload{
			Label:   "equirect-checker",
			Mipmaps: true,
		})
		if err != nil {
			t.Fatalf("UploadTexture: %v", err)
		}
		t.Cleanup(func() { _ = tex.Close() })
		bg, err := pipe.BindTexture(nil, tex)
		if err != nil {
			t.Fatalf("BindTexture: %v", err)
		}
		t.Cleanup(func() { _ = bg.Close() })

		cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(70), 1, 0.1, 100)
		cam.LookAt(math3d.Vec3{Z: -1}, math3d.Vec3Up())

		renderBlur := func(blur float32) *image.RGBA {
			u := render3d.NewSkyboxUniform(cam)
			u.BackgroundBlurriness = blur
			// Leave u.MaxLOD = 0 to verify EquirectangularSkyboxPipeline.boundMaxLOD fallback.
			pipe.Write(u)
			return renderEnvSoftFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
				pipe.Draw(pass, bg)
			})
		}
		_, v0 := imageLumaVariance(renderBlur(0.0))
		_, v5 := imageLumaVariance(renderBlur(0.5))
		_, v1 := imageLumaVariance(renderBlur(1.0))
		if !(v0 > v5 && v5 > v1) {
			t.Fatalf("expected equirectangular blur variance to decrease monotonically: var(0)=%.2f var(0.5)=%.2f var(1.0)=%.2f", v0, v5, v1)
		}
		if !(v0 >= 300) || !(v1 <= 10) {
			t.Fatalf("unexpected equirectangular blur variance bounds: var(0)=%.2f var(1.0)=%.2f", v0, v1)
		}
	})

	t.Run("intensity_rotation_and_grounded", func(t *testing.T) {
		const tw, th = 64, 32
		img := image.NewRGBA(image.Rect(0, 0, tw, th))
		for y := range th {
			v := (float64(y) + 0.5) / float64(th)
			theta := v * math.Pi
			sinT, cosT := math.Sin(theta), math.Cos(theta)
			for x := range tw {
				u := (float64(x) + 0.5) / float64(tw)
				phi := (u - 0.5) * 2 * math.Pi
				dx := sinT * math.Cos(phi)
				dy := cosT
				dz := sinT * math.Sin(phi)
				var c color.RGBA
				switch {
				case dy < -0.92:
					c = color.RGBA{R: 240, G: 20, B: 20, A: 255} // Nadir red bullseye
				case dy < -0.25 && dx > 0.25:
					c = color.RGBA{R: 20, G: 230, B: 20, A: 255} // +X floor green
				case math.Abs(dz) >= math.Abs(dx) && dz < 0:
					c = color.RGBA{R: 230, G: 20, B: 230, A: 255} // -Z horizon magenta
				case math.Abs(dx) >= math.Abs(dz) && dx > 0:
					c = color.RGBA{R: 230, G: 20, B: 20, A: 255} // +X horizon red
				default:
					c = color.RGBA{R: 20, G: 40, B: 220, A: 255} // Blue elsewhere
				}
				img.SetRGBA(x, y, c)
			}
		}
		tex, err := render3d.UploadTexture(nil, dev, img, render3d.TextureUpload{Label: "equirect-cardinal"})
		if err != nil {
			t.Fatalf("UploadTexture: %v", err)
		}
		t.Cleanup(func() { _ = tex.Close() })
		bg, err := pipe.BindTexture(nil, tex)
		if err != nil {
			t.Fatalf("BindTexture: %v", err)
		}
		t.Cleanup(func() { _ = bg.Close() })

		renderDir := func(pos, target, up math3d.Vec3, rot math3d.Quat, bgInt float32, grounded render3d.GroundedSkyboxParams) color.RGBA {
			cam := scene3d.NewPerspectiveCamera(pos, math3d.DegToRad(60), 1, 0.1, 100)
			cam.LookAt(target, up)
			u := render3d.NewSkyboxUniform(cam)
			u.Rotation = rot
			u.BackgroundIntensity = bgInt
			u.Grounded = grounded
			pipe.Write(u)
			frame := renderEnvSoftFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
				pipe.Draw(pass, bg)
			})
			return frame.RGBAAt(w/2, h/2)
		}

		// BackgroundIntensity: 1.0 (Magenta) -> 0.25 (dim Magenta) -> 0.0 (black).
		c1 := renderDir(math3d.Vec3Zero(), math3d.Vec3{Z: -1}, math3d.Vec3Up(), math3d.QuatIdentity(), 1.0, render3d.GroundedSkyboxParams{})
		cQ := renderDir(math3d.Vec3Zero(), math3d.Vec3{Z: -1}, math3d.Vec3Up(), math3d.QuatIdentity(), 0.25, render3d.GroundedSkyboxParams{})
		c0 := renderDir(math3d.Vec3Zero(), math3d.Vec3{Z: -1}, math3d.Vec3Up(), math3d.QuatIdentity(), 0.0, render3d.GroundedSkyboxParams{})
		if !(c1.R > 180 && c1.B > 180 && c1.G < 80) {
			t.Fatalf("equirect -Z intensity=1.0 = %v, want Magenta", c1)
		}
		if !(cQ.R > 25 && cQ.R < c1.R-80 && c0.R == 0 && c0.G == 0 && c0.B == 0) {
			t.Fatalf("unexpected equirect BackgroundIntensity response: 1.0=%v 0.25=%v 0.0=%v", c1, cQ, c0)
		}

		// Rotation: +90Y maps +X (Red) to -Z.
		q90 := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/2)
		cRot := renderDir(math3d.Vec3Zero(), math3d.Vec3{Z: -1}, math3d.Vec3Up(), q90, 1.0, render3d.GroundedSkyboxParams{})
		if !(cRot.R > 180 && cRot.G < 80 && cRot.B < 80) {
			t.Fatalf("equirect -Z with +90Y rotation = %v, want Red (+X)", cRot)
		}

		// GroundedSkybox parallax: looking down at (0, 0, 0) sees Red nadir; shifting to X=4 sees Green +X floor.
		g := render3d.GroundedSkyboxParams{Height: 2, Radius: 40}
		cNadir := renderDir(math3d.Vec3{X: 0, Y: 2, Z: 0}, math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{Z: -1}, math3d.QuatIdentity(), 1.0, g)
		cFloor := renderDir(math3d.Vec3{X: 4, Y: 2, Z: 0}, math3d.Vec3{X: 4, Y: 0, Z: 0}, math3d.Vec3{Z: -1}, math3d.QuatIdentity(), 1.0, g)
		if !(cNadir.R > 180 && cNadir.G < 80) {
			t.Fatalf("equirect grounded nadir = %v, want Red", cNadir)
		}
		if !(cFloor.G > 160 && cFloor.R < 80) {
			t.Fatalf("equirect grounded X=4 parallax = %v, want Green (+X floor)", cFloor)
		}
	})
}

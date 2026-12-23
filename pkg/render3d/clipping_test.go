package render3d

import (
	"encoding/binary"
	"errors"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestClipPlaneValidationAndMath(t *testing.T) {
	p := NewClipPlane(math3d.Vec3{X: 3, Y: 4, Z: 0}, 5)
	if err := p.Validate(); err != nil {
		t.Fatalf("NewClipPlane.Validate: %v", err)
	}
	if !(math.Abs(float64(p.Normal.X-0.6)) <= 1e-6) || !(math.Abs(float64(p.Normal.Y-0.8)) <= 1e-6) {
		t.Fatalf("normalized normal = %v, want (0.6, 0.8, 0)", p.Normal)
	}
	if !(math.Abs(float64(p.Distance-1)) <= 1e-6) {
		t.Fatalf("distance = %v, want 1", p.Distance)
	}

	pt := ClipPlaneFromPointNormal(math3d.Vec3{X: 2, Y: 0, Z: 0}, math3d.Vec3{X: 2, Y: 0, Z: 0})
	if err := pt.Validate(); err != nil {
		t.Fatalf("ClipPlaneFromPointNormal.Validate: %v", err)
	}
	if !(math.Abs(float64(pt.SignedDistance(math3d.Vec3{X: 2}))) <= 1e-6) {
		t.Fatalf("SignedDistance on plane = %v, want 0", pt.SignedDistance(math3d.Vec3{X: 2}))
	}
	if pt.Clips(math3d.Vec3{X: 2}) {
		t.Fatalf("exact boundary dot+d == 0 must not clip")
	}
	if !pt.Clips(math3d.Vec3{X: 1.999}) {
		t.Fatalf("point on negative half-space must clip")
	}
	if pt.Clips(math3d.Vec3{X: 2.001}) {
		t.Fatalf("point on positive half-space must not clip")
	}
	if pt.Clips(math3d.Vec3{X: float32(math.NaN())}) {
		t.Fatalf("NaN point must not clip")
	}

	invalid := []ClipPlane{
		{},
		{Normal: math3d.Vec3{X: 1e-10}},
		{Normal: math3d.Vec3{X: float32(math.NaN()), Y: 1}},
		{Normal: math3d.Vec3{X: float32(math.Inf(1))}},
		{Normal: math3d.Vec3{X: 1}, Distance: float32(math.NaN())},
		{Normal: math3d.Vec3{X: 1}, Distance: float32(math.Inf(-1))},
		{Normal: math3d.Vec3{X: 1e-5}, Distance: 1e35}, // overflows float32 on normalization
	}
	for i, bad := range invalid {
		if err := bad.Validate(); !errors.Is(err, ErrInvalidClipPlane) {
			t.Errorf("invalid[%d].Validate() = %v, want ErrInvalidClipPlane", i, err)
		}
		if _, ok := bad.Normalized(); ok {
			t.Errorf("invalid[%d].Normalized() ok = true, want false", i)
		}
	}
}

func TestClipPlanesModesAndSanitization(t *testing.T) {
	// Empty planes never clip.
	var empty ClipPlanes
	if empty.Active() || empty.ActiveCount() != 0 {
		t.Fatalf("empty ClipPlanes reported active")
	}
	if empty.ShouldClip(math3d.Vec3{X: -10, Y: -10}) {
		t.Fatalf("empty ClipPlanes clipped point")
	}

	px := ClipPlane{Normal: math3d.Vec3{X: 1}, Distance: 0} // keep x >= 0, discard x < 0
	py := ClipPlane{Normal: math3d.Vec3{Y: 1}, Distance: 0} // keep y >= 0, discard y < 0

	union := ClipPlanes{Planes: []ClipPlane{px, py}, Intersection: false}
	inter := ClipPlanes{Planes: []ClipPlane{px, py}, Intersection: true}

	cases := []struct {
		pt        math3d.Vec3
		wantUnion bool
		wantInter bool
	}{
		{math3d.Vec3{X: 1, Y: 1}, false, false},
		{math3d.Vec3{X: -1, Y: 1}, true, false},
		{math3d.Vec3{X: 1, Y: -1}, true, false},
		{math3d.Vec3{X: -1, Y: -1}, true, true},
		{math3d.Vec3{X: 0, Y: 0}, false, false},
		{math3d.Vec3{X: -1, Y: 0}, true, false},
		{math3d.Vec3{X: float32(math.NaN()), Y: -1}, false, false},
		{math3d.Vec3{X: float32(math.NaN()), Y: float32(math.NaN())}, false, false},
	}
	for _, tc := range cases {
		if got := union.ShouldClip(tc.pt); got != tc.wantUnion {
			t.Errorf("union.ShouldClip(%v) = %v, want %v", tc.pt, got, tc.wantUnion)
		}
		if got := inter.ShouldClip(tc.pt); got != tc.wantInter {
			t.Errorf("inter.ShouldClip(%v) = %v, want %v", tc.pt, got, tc.wantInter)
		}
	}

	// Sanitized drops invalid entries, normalizes normals, truncates > MaxClipPlanes, and isolates slice mutations.
	raw := ClipPlanes{
		Planes: []ClipPlane{
			{}, // invalid: zero normal
			{Normal: math3d.Vec3{X: float32(math.NaN())}}, // invalid
			{Normal: math3d.Vec3{X: 2}, Distance: 1},      // valid -> (1,0,0), d=0.5
			{Normal: math3d.Vec3{Y: 3}, Distance: -2},
			{Normal: math3d.Vec3{Z: 4}},
			{Normal: math3d.Vec3{X: -1}},
			{Normal: math3d.Vec3{Y: -1}},
			{Normal: math3d.Vec3{Z: -1}},
			{Normal: math3d.Vec3{X: 1, Y: 1}},
			{Normal: math3d.Vec3{X: 1, Z: 1}},
			{Normal: math3d.Vec3{Y: 1, Z: 1}}, // 9th valid -> truncated
		},
		Intersection: true,
		ClipShadows:  true,
	}
	if err := raw.Validate(); !errors.Is(err, ErrInvalidClipPlane) {
		t.Fatalf("raw.Validate() = %v, want ErrInvalidClipPlane", err)
	}
	san := raw.Sanitized()
	if len(san.Planes) != MaxClipPlanes {
		t.Fatalf("len(san.Planes) = %d, want %d", len(san.Planes), MaxClipPlanes)
	}
	if !san.Intersection || !san.ClipShadows {
		t.Fatalf("sanitized flags lost: %+v", san)
	}
	if err := san.Validate(); err != nil {
		t.Fatalf("san.Validate() = %v", err)
	}

	// Encode layout check.
	var buf [ClipPlanesUniformSize]byte
	out := san.Encode(buf[:])
	if len(out) != ClipPlanesUniformSize {
		t.Fatalf("Encode len = %d, want %d", len(out), ClipPlanesUniformSize)
	}
	if got := binary.LittleEndian.Uint32(out[0:4]); got != MaxClipPlanes {
		t.Fatalf("encoded count = %d, want %d", got, MaxClipPlanes)
	}
	if got := binary.LittleEndian.Uint32(out[4:8]); got != 1 {
		t.Fatalf("encoded intersection = %d, want 1", got)
	}
	if nx := math.Float32frombits(binary.LittleEndian.Uint32(out[16:20])); !(math.Abs(float64(nx-1)) <= 1e-6) {
		t.Fatalf("encoded plane[0].x = %v, want 1", nx)
	}
	if d0 := math.Float32frombits(binary.LittleEndian.Uint32(out[28:32])); !(math.Abs(float64(d0-0.5)) <= 1e-6) {
		t.Fatalf("encoded plane[0].d = %v, want 0.5", d0)
	}

	// CPU material evaluators honor Material.ClipPlanes / UnlitMaterial.ClipPlanes.
	mat := DefaultMaterial()
	mat.ClipPlanes = &union
	if res := EvaluateMaterial(MaterialEvalInput{Material: mat, WorldPos: math3d.Vec3{X: -0.5, Y: 0.5}, Normal: math3d.Vec3{Z: 1}}); !res.Discarded {
		t.Fatalf("EvaluateMaterial did not discard clipped fragment")
	}
	if res := EvaluateMaterial(MaterialEvalInput{Material: mat, WorldPos: math3d.Vec3{X: 0.5, Y: 0.5}, Normal: math3d.Vec3{Z: 1}}); res.Discarded {
		t.Fatalf("EvaluateMaterial discarded unclipped fragment")
	}
	if res := EvaluateOpticalMaterial(mat, OpticalMaterialEvalInput{MaterialEvalInput: MaterialEvalInput{WorldPos: math3d.Vec3{X: -0.5, Y: 0.5}, Normal: math3d.Vec3{Z: 1}}}); !res.Discarded {
		t.Fatalf("EvaluateOpticalMaterial did not discard clipped fragment")
	}
	if res := EvaluateOpticalMaterial(mat, OpticalMaterialEvalInput{MaterialEvalInput: MaterialEvalInput{WorldPos: math3d.Vec3{X: 0.5, Y: 0.5}, Normal: math3d.Vec3{Z: 1}}}); res.Discarded {
		t.Fatalf("EvaluateOpticalMaterial discarded unclipped fragment")
	}
	um := DefaultUnlitMaterial()
	um.ClipPlanes = &union
	white := [4]float32{1, 1, 1, 1}
	if res := EvaluateUnlitAt(um, math3d.Vec3{X: -0.5, Y: 0.5}, white, white); !res.Discarded {
		t.Fatalf("EvaluateUnlitAt did not discard clipped fragment")
	}
	if res := EvaluateUnlitAt(um, math3d.Vec3{X: 0.5, Y: 0.5}, white, white); res.Discarded {
		t.Fatalf("EvaluateUnlitAt discarded unclipped fragment")
	}
}

func TestGPUClipPlanesLifecycleAndGuards(t *testing.T) {
	if _, err := NewGPUClipPlanes(nil, nil, ClipPlanes{}, ClipPlanesBufferOptions{}); err == nil {
		t.Fatalf("NewGPUClipPlanes(nil dev) succeeded, want error")
	}
	if _, err := ClipPlanesBindGroupLayout(nil, nil); err == nil {
		t.Fatalf("ClipPlanesBindGroupLayout(nil dev) succeeded, want error")
	}
	var nilCP *GPUClipPlanes
	if nilCP.Valid() || nilCP.Layout() != nil || nilCP.BindGroup() != nil || nilCP.ByteSize() != 0 {
		t.Fatalf("nil GPUClipPlanes returned non-zero state")
	}
	if err := nilCP.Close(); err != nil {
		t.Fatalf("nil Close: %v", err)
	}

	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	// Disposed scope guard.
	sc := core.NewRoot(core.RootOptions{})
	sc.Dispose()
	if _, err := NewGPUClipPlanes(sc, dev, ClipPlanes{}, ClipPlanesBufferOptions{}); err == nil {
		t.Fatalf("NewGPUClipPlanes with disposed scope succeeded, want error")
	}

	before := ResourceSummary()
	cp, err := NewGPUClipPlanes(nil, dev, ClipPlanes{
		Planes: []ClipPlane{{Normal: math3d.Vec3{X: 2}, Distance: 0}},
	}, ClipPlanesBufferOptions{Label: "test.clip"})
	if err != nil {
		t.Fatalf("NewGPUClipPlanes: %v", err)
	}
	if !cp.Valid() || cp.Layout() == nil || cp.BindGroup() == nil || cp.ByteSize() != ClipPlanesUniformSize {
		t.Fatalf("invalid GPUClipPlanes state: valid=%v size=%d", cp.Valid(), cp.ByteSize())
	}
	got := cp.Planes()
	if len(got.Planes) != 1 || !(math.Abs(float64(got.Planes[0].Normal.X-1)) <= 1e-6) {
		t.Fatalf("Planes() = %+v, want normalized (1,0,0)", got)
	}
	// Mutating returned slice must not affect cp.
	got.Planes[0].Normal.X = 99
	if cp.Planes().Planes[0].Normal.X != 1 {
		t.Fatalf("Planes() did not return a defensive clone")
	}
	if err := cp.Update(dev, ClipPlanes{
		Planes:       []ClipPlane{{Normal: math3d.Vec3{Y: 1}}, {Normal: math3d.Vec3{Z: 1}}},
		Intersection: true,
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if len(cp.Planes().Planes) != 2 || !cp.Planes().Intersection {
		t.Fatalf("Update did not persist state: %+v", cp.Planes())
	}
	if err := cp.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := cp.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if after := ResourceSummary(); after != before {
		t.Fatalf("GPU resource leak after Close: before=%+v after=%+v", before, after)
	}
}

// clipTestQuad returns a 2x2 quad in XY (x in [-1,1], y in [-1,1], z=0) facing +Z.
func clipTestQuad() Mesh {
	n := math3d.Vec3{Z: 1}
	return Mesh{
		Positions: []math3d.Vec3{
			{X: -1, Y: -1, Z: 0},
			{X: 1, Y: -1, Z: 0},
			{X: 1, Y: 1, Z: 0},
			{X: -1, Y: 1, Z: 0},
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
}

func isClearPixel(got, clear color.RGBA) bool {
	diff := func(a, b uint8) uint8 {
		if a > b {
			return a - b
		}
		return b - a
	}
	return diff(got.R, clear.R) <= 2 && diff(got.G, clear.G) <= 2 && diff(got.B, clear.B) <= 2
}

func TestClipPlanesRenderBuiltInPipelines(t *testing.T) {
	const size = 32
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	quadMesh := clipTestQuad()
	quad, err := UploadMesh(nil, dev, quadMesh, MeshUpload{Label: "clip.quad"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = quad.Close() })
	whiteV := math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
	coloredQuad, err := UploadColoredMesh(nil, dev, ColoredMesh{
		Positions: quadMesh.Positions,
		Normals:   quadMesh.Normals,
		UVs:       quadMesh.UVs,
		Colors:    []math3d.Vec4{whiteV, whiteV, whiteV, whiteV},
		Indices:   quadMesh.Indices,
	}, MeshUpload{Label: "clip.colored_quad"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = coloredQuad.Close() })

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 2, 1, 0.1, 10)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	camBuf, err := NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	camBuf.WriteCamera(cam)

	clipGPU, err := NewGPUClipPlanes(nil, dev, ClipPlanes{}, ClipPlanesBufferOptions{Label: "test.clip"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clipGPU.Close() })

	matDefs, err := NewMaterialDefaults(nil, dev, MaterialDefaultsOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = matDefs.Close() })

	extDefs, err := NewExtendedMaterialDefaults(nil, dev, MaterialDefaultsOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = extDefs.Close() })

	optDefs, err := NewOpticalMaterialDefaults(nil, dev, MaterialDefaultsOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = optDefs.Close() })

	pbrMatSpec := DefaultMaterial()
	pbrMatSpec.BaseColorFactor = [4]float32{0.9, 0.2, 0.2, 1}
	pbrMatSpec.EmissiveFactor = [3]float32{0.5, 0.1, 0.1}
	pbrMatSpec.DoubleSided = true

	gpuMat, err := NewGPUMaterial(nil, dev, matDefs, pbrMatSpec, MaterialUpload{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gpuMat.Close() })
	pbrPipe, err := NewMaterialPipeline(nil, dev, camBuf.Layout(), matDefs.Layout(), MaterialPipelineOptions{
		DepthFormat:      gpu.FormatDepth24Plus,
		DoubleSided:      true,
		ClipPlanesLayout: clipGPU.Layout(),
	})
	if err != nil {
		t.Fatalf("NewMaterialPipeline: %v", err)
	}
	t.Cleanup(func() { _ = pbrPipe.Close() })

	extMat, err := NewGPUExtendedMaterial(nil, dev, extDefs, pbrMatSpec, MaterialUpload{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = extMat.Close() })
	extPipe, err := NewExtendedMaterialPipeline(nil, dev, camBuf.Layout(), extDefs.Layout(), ExtendedMaterialPipelineOptions{
		DepthFormat:      gpu.FormatDepth24Plus,
		DoubleSided:      true,
		ClipPlanesLayout: clipGPU.Layout(),
	})
	if err != nil {
		t.Fatalf("NewExtendedMaterialPipeline: %v", err)
	}
	t.Cleanup(func() { _ = extPipe.Close() })

	optMat, err := NewGPUOpticalMaterial(nil, dev, optDefs, pbrMatSpec, MaterialUpload{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = optMat.Close() })
	optPipe, err := NewOpticalMaterialPipeline(nil, dev, camBuf.Layout(), optDefs.Layout(), OpticalMaterialPipelineOptions{
		DepthFormat:      gpu.FormatDepth24Plus,
		DoubleSided:      true,
		ClipPlanesLayout: clipGPU.Layout(),
	})
	if err != nil {
		t.Fatalf("NewOpticalMaterialPipeline: %v", err)
	}
	t.Cleanup(func() { _ = optPipe.Close() })

	unlitSpec := DefaultUnlitMaterial()
	unlitSpec.BaseColorFactor = [4]float32{0.2, 0.85, 0.3, 1}
	unlitSpec.DoubleSided = true
	gpuUnlit, err := NewGPUUnlitMaterial(nil, dev, matDefs, unlitSpec, MaterialUpload{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gpuUnlit.Close() })
	unlitPipe, err := NewUnlitPipeline(nil, dev, camBuf.Layout(), matDefs.UnlitLayout(), UnlitPipelineOptions{
		DepthFormat:      gpu.FormatDepth24Plus,
		DoubleSided:      true,
		ClipPlanesLayout: clipGPU.Layout(),
	})
	if err != nil {
		t.Fatalf("NewUnlitPipeline: %v", err)
	}
	t.Cleanup(func() { _ = unlitPipe.Close() })

	lightRig := LightRig{
		Ambient: AmbientLight{Color: math3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}, Intensity: 1},
		Directional: []DirectionalLight{
			{Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 2},
		},
	}
	lightBuf, err := NewLightBuffer(nil, dev, lightRig, LightBufferOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lightBuf.Close() })
	drawU := NewPBRDrawUniform(math3d.Mat4Identity(), PBRMaterial{
		BaseColor: math3d.Vec3{X: 0.2, Y: 0.4, Z: 0.9},
		Metallic:  0.1,
		Roughness: 0.5,
	})
	drawBuf, err := NewPBRDrawBuffer(nil, dev, nil, drawU, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = drawBuf.Close() })
	litPipe, err := NewLitPBRPipelineWithOptions(nil, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), LitPBRPipelineOptions{
		DepthFormat:      gpu.FormatDepth24Plus,
		ClipPlanesLayout: clipGPU.Layout(),
	})
	if err != nil {
		t.Fatalf("NewLitPBRPipelineWithOptions: %v", err)
	}
	t.Cleanup(func() { _ = litPipe.Close() })

	toonSpec := DefaultToonMaterial()
	toonSpec.BaseColorFactor = [4]float32{0.9, 0.8, 0.2, 1}
	gpuToon, err := NewGPUToonMaterial(nil, dev, matDefs, toonSpec, ToonMaterialOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gpuToon.Close() })
	toonSceneLay, err := ToonSceneBindingLayout(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = toonSceneLay.Close() })
	toonSceneBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Size:  ToonSceneUniformSize,
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = toonSceneBuf.Close() })
	ts := NewToonSceneUniform(math3d.Mat4Identity(), ToonLight{
		Key:     DirectionalLight{Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 1},
		Ambient: AmbientLight{Color: math3d.Vec3{X: 0.3, Y: 0.3, Z: 0.3}, Intensity: 1},
	})
	dev.WriteBuffer(toonSceneBuf, 0, ts.AppendUniformData(nil))
	toonSceneBG, err := dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Layout:  toonSceneLay,
		Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: toonSceneBuf, Size: ToonSceneUniformSize}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = toonSceneBG.Close() })
	toonPipe, err := NewToonPipeline(nil, dev, ToonPipelineOptions{
		CameraLayout:     camBuf.Layout(),
		MaterialLayout:   gpuToon.Layout(),
		SceneLayout:      toonSceneLay,
		DepthFormat:      gpu.FormatDepth24Plus,
		DoubleSided:      true,
		ClipPlanesLayout: clipGPU.Layout(),
	})
	if err != nil {
		t.Fatalf("NewToonPipeline: %v", err)
	}
	t.Cleanup(func() { _ = toonPipe.Close() })

	clearCol := color.RGBA{R: 12, G: 18, B: 26, A: 255}
	renderOne := func(draw func(pass *gpu.RenderPass)) (tl, tr, bl, br color.RGBA) {
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x0c121a),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreStore,
				ClearDepth:   1,
			},
		})
		draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		img := sr.Image()
		return img.RGBAAt(size/4, size/4),
			img.RGBAAt(3*size/4, size/4),
			img.RGBAAt(size/4, 3*size/4),
			img.RGBAAt(3*size/4, 3*size/4)
	}

	pipelines := []struct {
		name string
		draw func(pass *gpu.RenderPass)
	}{
		{
			name: "MaterialPipeline",
			draw: func(pass *gpu.RenderPass) {
				pass.SetPipeline(pbrPipe)
				pass.SetBindGroup(CameraGroup, camBuf.BindGroup())
				pass.SetBindGroup(MaterialGroup, gpuMat.BindGroup())
				clipGPU.BindAt(pass, 2)
				quad.Draw(pass)
			},
		},
		{
			name: "ExtendedMaterialPipeline",
			draw: func(pass *gpu.RenderPass) {
				pass.SetPipeline(extPipe)
				pass.SetBindGroup(CameraGroup, camBuf.BindGroup())
				pass.SetBindGroup(MaterialGroup, extMat.BindGroup())
				clipGPU.BindAt(pass, 2)
				quad.Draw(pass)
			},
		},
		{
			name: "OpticalMaterialPipeline",
			draw: func(pass *gpu.RenderPass) {
				pass.SetPipeline(optPipe)
				pass.SetBindGroup(CameraGroup, camBuf.BindGroup())
				pass.SetBindGroup(MaterialGroup, optMat.BindGroup())
				clipGPU.BindAt(pass, 2)
				quad.Draw(pass)
			},
		},
		{
			name: "UnlitPipeline",
			draw: func(pass *gpu.RenderPass) {
				pass.SetPipeline(unlitPipe)
				pass.SetBindGroup(CameraGroup, camBuf.BindGroup())
				pass.SetBindGroup(MaterialGroup, gpuUnlit.BindGroup())
				clipGPU.BindAt(pass, 2)
				coloredQuad.Draw(pass)
			},
		},
		{
			name: "LitPBRPipeline",
			draw: func(pass *gpu.RenderPass) {
				pass.SetPipeline(litPipe)
				pass.SetBindGroup(CameraGroup, camBuf.BindGroup())
				pass.SetBindGroup(LightGroup, lightBuf.BindGroup())
				pass.SetBindGroup(PBRDrawGroup, drawBuf.BindGroup())
				clipGPU.BindAt(pass, 3)
				quad.Draw(pass)
			},
		},
		{
			name: "ToonPipeline",
			draw: func(pass *gpu.RenderPass) {
				pass.SetPipeline(toonPipe)
				pass.SetBindGroup(CameraGroup, camBuf.BindGroup())
				pass.SetBindGroup(ToonMaterialGroup, gpuToon.BindGroup())
				pass.SetBindGroup(ToonSceneGroup, toonSceneBG)
				clipGPU.BindAt(pass, 3)
				quad.Draw(pass)
			},
		},
	}

	unionPlanes := ClipPlanes{
		Planes: []ClipPlane{
			{Normal: math3d.Vec3{X: 1}}, // discard x < 0
			{Normal: math3d.Vec3{Y: 1}}, // discard y < 0
		},
		Intersection: false,
	}
	interPlanes := ClipPlanes{
		Planes:       unionPlanes.Planes,
		Intersection: true,
	}

	for _, tc := range pipelines {
		t.Run(tc.name, func(t *testing.T) {
			// Union: only top-right (x > 0, y > 0) survives.
			if err := clipGPU.Update(dev, unionPlanes); err != nil {
				t.Fatal(err)
			}
			tl, tr, bl, br := renderOne(tc.draw)
			if !isClearPixel(tl, clearCol) || isClearPixel(tr, clearCol) || !isClearPixel(bl, clearCol) || !isClearPixel(br, clearCol) {
				t.Fatalf("union quadrants (tl=%v tr=%v bl=%v br=%v), want only tr non-clear (%v)", tl, tr, bl, br, clearCol)
			}

			// Intersection: only bottom-left (x < 0 AND y < 0) is discarded.
			if err := clipGPU.Update(dev, interPlanes); err != nil {
				t.Fatal(err)
			}
			tl, tr, bl, br = renderOne(tc.draw)
			if isClearPixel(tl, clearCol) || isClearPixel(tr, clearCol) || !isClearPixel(bl, clearCol) || isClearPixel(br, clearCol) {
				t.Fatalf("intersection quadrants (tl=%v tr=%v bl=%v br=%v), want only bl clear (%v)", tl, tr, bl, br, clearCol)
			}

			// Zero planes: all four quadrants survive.
			if err := clipGPU.Update(dev, ClipPlanes{}); err != nil {
				t.Fatal(err)
			}
			tl, tr, bl, br = renderOne(tc.draw)
			if isClearPixel(tl, clearCol) || isClearPixel(tr, clearCol) || isClearPixel(bl, clearCol) || isClearPixel(br, clearCol) {
				t.Fatalf("empty clip quadrants (tl=%v tr=%v bl=%v br=%v), want all non-clear (%v)", tl, tr, bl, br, clearCol)
			}
		})
	}
}

func TestShadowClipPlanes(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cardMesh := cutoutTestCard(1)
	card, err := UploadMesh(nil, dev, Mesh{
		Positions: cardMesh.Positions,
		Normals:   cardMesh.Normals,
		UVs:       cardMesh.UVs,
		Indices:   cardMesh.Indices,
	}, MeshUpload{})
	if err != nil {
		t.Fatal(err)
	}
	white, err := UploadTexturePixels(nil, dev, PixelBuffer{
		Width: 1, Height: 1, Format: gpu.FormatRGBA8Unorm, Pixels: []byte{255, 255, 255, 255},
	}, TextureUpload{})
	if err != nil {
		t.Fatal(err)
	}
	nearest, err := NewGPUSampler(nil, dev, SamplerNearestClamp())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = card.Close()
		_ = white.Close()
		_ = nearest.Close()
	})

	dirModel := math3d.Translate(math3d.Vec3{Y: 1})
	localModel := math3d.Translate(math3d.Vec3{Y: 2})

	dir, err := NewDirectionalShadowMap(nil, dev, ShadowMapOptions{Resolution: 64, CullMode: gpu.CullBack})
	if err != nil {
		t.Fatal(err)
	}
	dirCfg := DefaultDirectionalShadowConfig()
	dirCfg.Direction = math3d.Vec3{Y: -1}
	dirCfg.OrthoSize = 4
	dirCfg.Resolution = 64
	if _, err := dir.Update(dev, dirCfg); err != nil {
		t.Fatal(err)
	}

	csmCfg := DefaultCSMConfig()
	csmCfg.Resolution = 64
	csm, err := NewCascadedShadowMap(nil, dev, csmCfg)
	if err != nil {
		t.Fatal(err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 5}, math3d.DegToRad(60), 1, 0.5, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
	frame := FitCascadesFromCamera(cam, math3d.Vec3{Y: -1}, csm.Config())

	spotLight := SpotLight{Direction: math3d.Vec3{Y: 1}, Range: 10, Intensity: 1, OuterConeAngle: math3d.DegToRad(60)}
	spot, err := NewSpotShadowMap(nil, dev, SpotShadowConfig{Resolution: 64})
	if err != nil {
		t.Fatal(err)
	}
	if err := spot.Update(dev, spotLight); err != nil {
		t.Fatal(err)
	}
	atlas, err := NewSpotShadowAtlas(nil, dev, SpotShadowConfig{Resolution: 32})
	if err != nil {
		t.Fatal(err)
	}
	if err := atlas.Update(dev, []SpotLight{spotLight}); err != nil {
		t.Fatal(err)
	}
	point, err := NewPointShadowMap(nil, dev, PointShadowConfig{FaceResolution: 32})
	if err != nil {
		t.Fatal(err)
	}
	if err := point.Update(dev, PointLight{Range: 10, Intensity: 1}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = dir.Close()
		_ = csm.Close()
		_ = spot.Close()
		_ = atlas.Close()
		_ = point.Close()
	})

	targets := []cutoutTarget{
		{
			name: "directional",
			record: func(enc *gpu.Encoder, draw func(func(*GPUMesh) bool, func(ShadowCutoutMesh, ShadowCutout) bool)) {
				pass := dir.BeginShadowPass(dev, enc)
				draw(
					func(m *GPUMesh) bool { return dir.DrawCasterWithMode(pass, m, dirModel, ShadowDoubleSided) },
					func(m ShadowCutoutMesh, c ShadowCutout) bool {
						return dir.DrawCutoutCaster(pass, m, dirModel, ShadowDoubleSided, false, c)
					},
				)
				pass.End()
			},
			depth: func() []float32 { return cutoutReadDepth(t, dev, dir.DepthTexture()) },
			pipes: func() int { return dir.cutout.pipelineCount() },
		},
		{
			name: "cascades",
			record: func(enc *gpu.Encoder, draw func(func(*GPUMesh) bool, func(ShadowCutoutMesh, ShadowCutout) bool)) {
				if err := csm.Update(dev, frame); err != nil {
					t.Fatal(err)
				}
				for i := range csm.CascadeCount() {
					pass := csm.BeginCascadePass(enc, i)
					draw(
						func(m *GPUMesh) bool { return csm.DrawCaster(pass, m, dirModel) },
						func(m ShadowCutoutMesh, c ShadowCutout) bool { return csm.DrawCutoutCaster(pass, m, dirModel, c) },
					)
					pass.End()
				}
			},
			depth: func() []float32 { return cutoutReadDepth(t, dev, csm.DepthTexture()) },
			pipes: func() int { return csm.cutout.pipelineCount() },
		},
		{
			name: "spot",
			record: func(enc *gpu.Encoder, draw func(func(*GPUMesh) bool, func(ShadowCutoutMesh, ShadowCutout) bool)) {
				pass := spot.BeginShadowPass(dev, enc)
				draw(
					func(m *GPUMesh) bool { return spot.DrawCasterWithMode(pass, m, localModel, ShadowDoubleSided) },
					func(m ShadowCutoutMesh, c ShadowCutout) bool {
						return spot.DrawCutoutCaster(pass, m, localModel, ShadowDoubleSided, false, c)
					},
				)
				pass.End()
			},
			depth: func() []float32 { return cutoutReadDepth(t, dev, spot.DepthTexture()) },
			pipes: func() int { return spot.res.cutout.pipelineCount() },
		},
		{
			name: "spot_atlas",
			record: func(enc *gpu.Encoder, draw func(func(*GPUMesh) bool, func(ShadowCutoutMesh, ShadowCutout) bool)) {
				if err := atlas.Update(dev, []SpotLight{spotLight}); err != nil {
					t.Fatal(err)
				}
				pass := atlas.BeginTilePass(dev, enc, 0)
				draw(
					func(m *GPUMesh) bool { return atlas.DrawCasterWithMode(pass, m, localModel, ShadowDoubleSided) },
					func(m ShadowCutoutMesh, c ShadowCutout) bool {
						return atlas.DrawCutoutCaster(pass, m, localModel, ShadowDoubleSided, false, c)
					},
				)
				pass.End()
			},
			depth: func() []float32 { return cutoutReadDepth(t, dev, atlas.DepthTexture()) },
			pipes: func() int { return atlas.res.cutout.pipelineCount() },
		},
		{
			name: "point",
			record: func(enc *gpu.Encoder, draw func(func(*GPUMesh) bool, func(ShadowCutoutMesh, ShadowCutout) bool)) {
				if err := point.Update(dev, PointLight{Range: 10, Intensity: 1}); err != nil {
					t.Fatal(err)
				}
				for face := range gpu.CubeFace(PointShadowFaceCount) {
					pass := point.BeginFacePass(dev, enc, face)
					draw(
						func(m *GPUMesh) bool { return point.DrawCasterWithMode(pass, m, localModel, ShadowDoubleSided) },
						func(m ShadowCutoutMesh, c ShadowCutout) bool {
							return point.DrawCutoutCaster(pass, m, localModel, ShadowDoubleSided, false, c)
						},
					)
					pass.End()
				}
			},
			depth: func() []float32 { return cutoutReadDepth(t, dev, point.DepthTexture()) },
			pipes: func() int { return point.res.cutout.pipelineCount() },
		},
	}

	halfNoShadow := ClipPlanes{Planes: []ClipPlane{{Normal: math3d.Vec3{X: 1}}}, ClipShadows: false}
	halfClip := ClipPlanes{Planes: []ClipPlane{{Normal: math3d.Vec3{X: 1}}}, ClipShadows: true}
	interClip := ClipPlanes{
		Planes: []ClipPlane{
			{Normal: math3d.Vec3{X: 1}},
			{Normal: math3d.Vec3{Z: 1}},
		},
		Intersection: true,
		ClipShadows:  true,
	}
	secondClip := ClipPlanes{Planes: []ClipPlane{{Normal: math3d.Vec3{Z: 1}}}, ClipShadows: true}

	for _, target := range targets {
		t.Run(target.name, func(t *testing.T) {
			run := func(draw func(func(*GPUMesh) bool, func(ShadowCutoutMesh, ShadowCutout) bool)) int {
				enc := dev.BeginEncoder()
				target.record(enc, draw)
				dev.Submit(enc.Finish())
				sr.WaitIdle()
				return cutoutWritten(target.depth())
			}

			opaqueN := run(func(opaque func(*GPUMesh) bool, _ func(ShadowCutoutMesh, ShadowCutout) bool) {
				if !opaque(card) {
					t.Fatal("opaque DrawCaster returned false")
				}
			})
			if opaqueN < 16 {
				t.Fatalf("opaque caster wrote only %d depth texels", opaqueN)
			}
			if got := target.pipes(); got != 0 {
				t.Fatalf("opaque caster created %d cutout/clip pipelines, want 0", got)
			}

			// ClipShadows: false retains full unclipped shadow depth.
			fullN := run(func(_ func(*GPUMesh) bool, cutout func(ShadowCutoutMesh, ShadowCutout) bool) {
				if !cutout(card, ShadowCutout{Texture: white, Sampler: nearest, Alpha: 1, ClipPlanes: &halfNoShadow}) {
					t.Fatal("unclipped-shadow DrawCutoutCaster returned false")
				}
			})
			if fullN != opaqueN {
				t.Fatalf("ClipShadows=false wrote %d texels, want %d", fullN, opaqueN)
			}

			// Half-clipped card (x >= 0): writes ~half the texels.
			halfN := run(func(_ func(*GPUMesh) bool, cutout func(ShadowCutoutMesh, ShadowCutout) bool) {
				if !cutout(card, ShadowCutout{Texture: white, Sampler: nearest, Alpha: 1, ClipPlanes: &halfClip}) {
					t.Fatal("half-clipped DrawCutoutCaster returned false")
				}
			})
			wantHalf := opaqueN / 2
			tol := max(wantHalf/6, 4)
			if halfN < wantHalf-tol || halfN > wantHalf+tol {
				t.Fatalf("half-clipped shadow wrote %d texels, want %d +/- %d (opaque=%d)", halfN, wantHalf, tol, opaqueN)
			}

			// Intersection mode (discard only x < 0 AND z < 0): writes ~3/4 the texels.
			threeQtrN := run(func(_ func(*GPUMesh) bool, cutout func(ShadowCutoutMesh, ShadowCutout) bool) {
				if !cutout(card, ShadowCutout{Texture: white, Sampler: nearest, Alpha: 1, ClipPlanes: &interClip}) {
					t.Fatal("intersection DrawCutoutCaster returned false")
				}
			})
			want34 := (opaqueN * 3) / 4
			if threeQtrN < want34-tol || threeQtrN > want34+tol {
				t.Fatalf("intersection-clipped shadow wrote %d texels, want %d +/- %d (opaque=%d)", threeQtrN, want34, tol, opaqueN)
			}

			// Combined primary (x >= 0) + secondary (z >= 0): writes ~1/4 the texels.
			qtrN := run(func(_ func(*GPUMesh) bool, cutout func(ShadowCutoutMesh, ShadowCutout) bool) {
				if !cutout(card, ShadowCutout{
					Texture:             white,
					Sampler:             nearest,
					Alpha:               1,
					ClipPlanes:          &halfClip,
					SecondaryClipPlanes: &secondClip,
				}) {
					t.Fatal("combined DrawCutoutCaster returned false")
				}
			})
			want14 := opaqueN / 4
			if qtrN < want14-tol || qtrN > want14+tol {
				t.Fatalf("combined primary+secondary clipped shadow wrote %d texels, want %d +/- %d (opaque=%d)", qtrN, want14, tol, opaqueN)
			}
		})
	}
}

func TestClipPlanesAlphaMaskRetainedLinearShadowGrowAndZeroLeaks(t *testing.T) {
	before := ResourceSummary()

	const size = 64
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	// All resources created with cx == nil and Retained: true to verify nil-scope
	// resource tracking + zero-leak cleanup on Close().
	clip, err := NewGPUClipPlanes(nil, dev, ClipPlanes{
		Planes: []ClipPlane{{Normal: math3d.Vec3{X: 1}}}, // keep x >= 0
	}, ClipPlanesBufferOptions{Label: "test.retained.clip", Retained: true})
	if err != nil {
		t.Fatalf("NewGPUClipPlanes(nil, Retained=true): %v", err)
	}

	camBuf, err := NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 2, 1, 0.1, 10)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	matDefs, err := NewMaterialDefaults(nil, dev, MaterialDefaultsOptions{Retained: true})
	if err != nil {
		t.Fatal(err)
	}

	// 2x2 texture: top row (v < 0.5) opaque red, bottom row (v >= 0.5) transparent.
	maskTex, err := UploadTexturePixels(nil, dev, PixelBuffer{
		Width:  2,
		Height: 2,
		Format: gpu.FormatRGBA8Unorm,
		Pixels: []byte{
			255, 40, 40, 255, 255, 40, 40, 255,
			255, 40, 40, 0, 255, 40, 40, 0,
		},
	}, TextureUpload{Label: "clip.mask", Retained: true})
	if err != nil {
		t.Fatal(err)
	}
	nearest, err := NewGPUSampler(nil, dev, SamplerNearestClamp())
	if err != nil {
		t.Fatal(err)
	}
	quad, err := UploadMesh(nil, dev, clipTestQuad(), MeshUpload{Label: "clip.quad", Retained: true})
	if err != nil {
		t.Fatal(err)
	}

	// 1. AlphaMask + ClipPlanes + LinearOutput: true on NewMaterialPipeline.
	matScope := core.NewRoot(core.RootOptions{})
	matPipe, err := NewMaterialPipeline(matScope, dev, camBuf.Layout(), matDefs.Layout(), MaterialPipelineOptions{
		DepthFormat:      gpu.FormatDepth24Plus,
		AlphaMode:        AlphaMask,
		DoubleSided:      true,
		LinearOutput:     true,
		ClipPlanesLayout: clip.Layout(),
	})
	if err != nil {
		t.Fatalf("NewMaterialPipeline(AlphaMask+LinearOutput+Clip): %v", err)
	}
	mat := DefaultMaterial()
	mat.BaseColorFactor = [4]float32{1, 1, 1, 1}
	mat.BaseColorTexture = maskTex
	mat.BaseColorSampler = nearest
	mat.EmissiveFactor = [3]float32{0.8, 0.1, 0.1}
	mat.AlphaMode = AlphaMask
	mat.AlphaCutoff = 0.5
	mat.DoubleSided = true
	gpuMat, err := NewGPUMaterial(nil, dev, matDefs, mat, MaterialUpload{
		Retained: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	bg := core.RGBA(0x000040, 1)
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: bg,
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1.0,
		},
	})
	pass.SetPipeline(matPipe)
	pass.SetBindGroup(CameraGroup, camBuf.BindGroup())
	gpuMat.Bind(pass)
	clip.BindAt(pass, 2)
	quad.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()

	img := sr.Image()
	isBG := func(x, y int) bool {
		c := img.RGBAAt(x, y)
		return c.R < 15 && c.G < 15 && c.B > 40
	}
	// Top-right (x > 0, v < 0.5): survives both AlphaMask and ClipPlanes.
	if isBG(3*size/4, size/4) {
		t.Fatalf("AlphaMask+ClipPlanes top-right clipped unexpectedly: %v", img.RGBAAt(3*size/4, size/4))
	}
	// Top-left (x < 0, v < 0.5): discarded by ClipPlanes.
	if !isBG(size/4, size/4) {
		t.Fatalf("AlphaMask+ClipPlanes top-left not clipped: %v", img.RGBAAt(size/4, size/4))
	}
	// Bottom-right (x > 0, v >= 0.5): discarded by AlphaMask.
	if !isBG(3*size/4, 3*size/4) {
		t.Fatalf("AlphaMask+ClipPlanes bottom-right not alpha-masked: %v", img.RGBAAt(3*size/4, 3*size/4))
	}

	// 2. ShadowCutout with > 16 distinct clip plane sets (exercises shadowClipState.grow + resetSlots)
	// and Retained: true with cx == nil.
	dirShadow, err := NewDirectionalShadowMap(nil, dev, ShadowMapOptions{
		Label:      "clip.grow.shadow",
		Resolution: 32,
		MaxCasters: 64,
		Retained:   true,
	})
	if err != nil {
		t.Fatalf("NewDirectionalShadowMap: %v", err)
	}
	dirCfg := DefaultDirectionalShadowConfig()
	dirCfg.Direction = math3d.Vec3{Y: -1}
	dirCfg.OrthoSize = 4
	dirCfg.Resolution = 32
	if _, err := dirShadow.Update(dev, dirCfg); err != nil {
		t.Fatal(err)
	}
	cm := cutoutTestCard(1)
	cardMesh, err := UploadMesh(nil, dev, Mesh{
		Positions: cm.Positions,
		Normals:   cm.Normals,
		UVs:       cm.UVs,
		Indices:   cm.Indices,
	}, MeshUpload{Label: "clip.grow.card"})
	if err != nil {
		t.Fatal(err)
	}
	whiteTex, err := UploadTexturePixels(nil, dev, PixelBuffer{
		Width: 1, Height: 1, Format: gpu.FormatRGBA8Unorm, Pixels: []byte{255, 255, 255, 255},
	}, TextureUpload{Label: "clip.grow.white"})
	if err != nil {
		t.Fatal(err)
	}
	for passIdx := range 2 {
		enc := dev.BeginEncoder()
		sp := dirShadow.BeginShadowPass(dev, enc)
		for i := range 20 {
			cp := ClipPlanes{
				Planes:      []ClipPlane{{Normal: math3d.Vec3{X: 1}, Distance: -0.5 + float32(i)*0.05}},
				ClipShadows: true,
			}
			if !dirShadow.DrawCutoutCaster(sp, cardMesh, math3d.Mat4Identity(), ShadowDoubleSided, false, ShadowCutout{
				Texture:    whiteTex,
				Sampler:    nearest,
				Alpha:      1,
				ClipPlanes: &cp,
			}) {
				t.Fatalf("pass %d caster %d DrawCutoutCaster returned false", passIdx, i)
			}
		}
		sp.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
	}
	if dirShadow.cutout.clip.capacity < 20 {
		t.Fatalf("expected shadowClipState.grow() capacity >= 20, got %d", dirShadow.cutout.clip.capacity)
	}

	// Close everything explicitly (cx == nil for shadow map & clip buffer) and assert zero ResourceSummary leaks.
	matScope.Dispose()
	for _, closer := range []interface{ Close() error }{
		dirShadow, cardMesh, whiteTex, gpuMat, quad, nearest, maskTex, matDefs, camBuf, clip,
	} {
		if err := closer.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	}
	if after := ResourceSummary(); after != before {
		t.Fatalf("ResourceSummary leak with cx==nil after Close: before=%+v after=%+v", before, after)
	}
}

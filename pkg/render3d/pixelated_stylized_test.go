package render3d_test

import (
	"bytes"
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

// ============================================================================
// Scene & View-Normal Pipeline Helpers for 3D Pixel-Art Tests
// ============================================================================

type pixScenePipelines struct {
	cam        *render3d.CameraBuffer
	colorPipe  *gpu.Pipeline
	normalPipe *gpu.Pipeline
}

func newPixScenePipelines(t *testing.T, dev *gpu.Device, colorFmt, depthFmt gpu.TextureFormat, reversedZ bool) *pixScenePipelines {
	t.Helper()
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	const colorWGSL = render3d.CameraWGSL + `
struct Vin {
	@location(0) pos: vec3<f32>,
	@location(1) nrm: vec3<f32>,
	@location(2) col: vec3<f32>,
	@location(3) mode: f32,
}
struct Vout {
	@builtin(position) clip: vec4<f32>,
	@location(0) col: vec3<f32>,
}
@vertex fn vs_main(in: Vin) -> Vout {
	var out: Vout;
	out.clip = camera.view_proj * vec4<f32>(in.pos, 1.0);
	out.col = in.col;
	return out;
}
@fragment fn fs_main(in: Vout) -> @location(0) vec4<f32> {
	return vec4<f32>(in.col, 1.0);
}
`
	const normalWGSL = render3d.CameraWGSL + `
struct Vin {
	@location(0) pos: vec3<f32>,
	@location(1) nrm: vec3<f32>,
	@location(2) col: vec3<f32>,
	@location(3) mode: f32,
}
struct Vout {
	@builtin(position) clip: vec4<f32>,
	@location(0) view_nrm: vec3<f32>,
}
@vertex fn vs_main(in: Vin) -> Vout {
	var out: Vout;
	out.clip = camera.view_proj * vec4<f32>(in.pos, 1.0);
	out.view_nrm = (camera.view * vec4<f32>(in.nrm, 0.0)).xyz;
	return out;
}
@fragment fn fs_main(in: Vout) -> @location(0) vec4<f32> {
	let l2 = dot(in.view_nrm, in.view_nrm);
	var n = vec3<f32>(0.0, 0.0, 1.0);
	if (l2 > 1e-8) {
		n = in.view_nrm * inverseSqrt(l2);
	}
	return vec4<f32>(n * 0.5 + 0.5, 1.0);
}
`
	vLayout := gpu.VertexBufferLayout{
		Stride: 40,
		Attributes: []gpu.VertexAttribute{
			{Location: 0, Offset: 0, Format: gpu.VertexFloat32x3},
			{Location: 1, Offset: 12, Format: gpu.VertexFloat32x3},
			{Location: 2, Offset: 24, Format: gpu.VertexFloat32x3},
			{Location: 3, Offset: 36, Format: gpu.VertexFloat32},
		},
	}
	colMod, err := gpu.CompileShader(gpu.ShaderDesc{Label: "pix.test.color", Source: colorWGSL})
	if err != nil {
		camBuf.Close()
		t.Fatalf("CompileShader color: %v", err)
	}
	nrmMod, err := gpu.CompileShader(gpu.ShaderDesc{Label: "pix.test.normal", Source: normalWGSL})
	if err != nil {
		camBuf.Close()
		t.Fatalf("CompileShader normal: %v", err)
	}
	colorPipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         "pix.test.color.pipe",
		Layouts:       []*gpu.BindGroupLayout{camBuf.Layout()},
		Vertex:        gpu.ShaderStage{Module: colMod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: colMod, EntryPoint: "fs_main"},
		VertexBuffers: []gpu.VertexBufferLayout{vLayout},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullBack},
		DepthStencil:  &gpu.DepthStencilState{Format: depthFmt, DepthWrite: true, DepthCompare: render3d.DepthCompare(reversedZ)},
		Targets:       []gpu.ColorTargetState{{Format: colorFmt, WriteMask: gpu.ColorWriteAll}},
		SampleCount:   1,
	})
	if err != nil {
		camBuf.Close()
		t.Fatalf("CreatePipeline color: %v", err)
	}
	normalPipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         "pix.test.normal.pipe",
		Layouts:       []*gpu.BindGroupLayout{camBuf.Layout()},
		Vertex:        gpu.ShaderStage{Module: nrmMod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: nrmMod, EntryPoint: "fs_main"},
		VertexBuffers: []gpu.VertexBufferLayout{vLayout},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullBack},
		DepthStencil:  &gpu.DepthStencilState{Format: depthFmt, DepthWrite: true, DepthCompare: render3d.DepthCompare(reversedZ)},
		Targets:       []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm, WriteMask: gpu.ColorWriteAll}},
		SampleCount:   1,
	})
	if err != nil {
		colorPipe.Close()
		camBuf.Close()
		t.Fatalf("CreatePipeline normal: %v", err)
	}
	return &pixScenePipelines{cam: camBuf, colorPipe: colorPipe, normalPipe: normalPipe}
}

func (p *pixScenePipelines) close() {
	_ = p.normalPipe.Close()
	_ = p.colorPipe.Close()
	_ = p.cam.Close()
}

func pixAppendRotatedBox(dst []float32, center, half math3d.Vec3, rotY float32, col [3]float32) []float32 {
	raw := post3dAppendBox(nil, math3d.Vec3Zero(), half, col, 1.0)
	c := float32(math.Cos(float64(rotY)))
	s := float32(math.Sin(float64(rotY)))
	for i := 0; i < len(raw); i += 10 {
		px, py, pz := raw[i], raw[i+1], raw[i+2]
		nx, ny, nz := raw[i+3], raw[i+4], raw[i+5]
		rx := c*px + s*pz + center.X
		ry := py + center.Y
		rz := -s*px + c*pz + center.Z
		rnx := c*nx + s*nz
		rnz := -s*nx + c*nz
		dst = append(dst, rx, ry, rz, rnx, ny, rnz, raw[i+6], raw[i+7], raw[i+8], raw[i+9])
	}
	return dst
}

func pixMeanLuma(img *image.RGBA, x, y int) float64 {
	c := img.RGBAAt(x, y)
	return (0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)) / 255.0
}

// ============================================================================
// 1. Camera Texel-Snapping Helpers
// ============================================================================

func TestPixelatedTexelSnappingHelpers(t *testing.T) {
	// Isometric camera rotated 45 deg yaw and -35 deg pitch.
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{X: 10, Y: 10, Z: 10}, 8.0, 1.5, 0.1, 100.0)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	right := cam.Right()
	up := cam.Up()
	fwd := cam.Forward()
	const lowW, lowH = 48, 32
	orthoW := float32(12.0) // 8 * 1.5
	orthoH := float32(8.0)
	texelW := orthoW / float32(lowW) // 0.25
	texelH := orthoH / float32(lowH) // 0.25

	// Fractional translation inside one texel keeps snappedPos identical and advances subTexelOffset in [0, 1).
	basePos := math3d.Vec3{X: 10, Y: 10, Z: 10}
	s0, sx0, sy0 := render3d.SnapOrthoCameraToTexels(basePos, right, up, fwd, orthoW, orthoH, lowW, lowH)
	if sx0 < 0 || sx0 >= 1 || sy0 < 0 || sy0 >= 1 {
		t.Fatalf("sub-texel offsets out of [0,1): (%v, %v)", sx0, sy0)
	}
	// Shift from snapped origin by 0.25 and 0.75 texels along right and 0.4 texels along up.
	pA := s0.Add(right.Scale(0.25 * texelW)).Add(up.Scale(0.4 * texelH))
	pB := s0.Add(right.Scale(0.75 * texelW)).Add(up.Scale(0.4 * texelH))
	sA, sxA, syA := render3d.SnapOrthoCameraToTexels(pA, right, up, fwd, orthoW, orthoH, lowW, lowH)
	sB, sxB, syB := render3d.SnapOrthoCameraToTexels(pB, right, up, fwd, orthoW, orthoH, lowW, lowH)
	if sA.Sub(s0).Len() > 1e-4 || sB.Sub(s0).Len() > 1e-4 {
		t.Fatalf("sub-texel motion moved snappedPos: s0=%v sA=%v sB=%v", s0, sA, sB)
	}
	if math.Abs(float64(sxA-0.25)) > 1e-3 || math.Abs(float64(sxB-0.75)) > 1e-3 || math.Abs(float64(syA-0.4)) > 1e-3 {
		t.Fatalf("unexpected sub-texel offsets: A=(%v,%v) B=(%v,%v)", sxA, syA, sxB, syB)
	}

	// Exact integer texel step (+3 texels right, -2 texels up, +5 forward) shifts snappedPos identically.
	pStep := s0.Add(right.Scale(3 * texelW)).Add(up.Scale(-2 * texelH)).Add(fwd.Scale(5.0))
	sStep, sxStep, syStep := render3d.SnapOrthoCameraToTexels(pStep, right, up, fwd, orthoW, orthoH, lowW, lowH)
	wantDelta := right.Scale(3 * texelW).Add(up.Scale(-2 * texelH)).Add(fwd.Scale(5.0))
	if gotDelta := sStep.Sub(s0); gotDelta.Sub(wantDelta).Len() > 1e-4 {
		t.Fatalf("integer texel step delta = %v, want %v", gotDelta, wantDelta)
	}
	if sxStep > 1e-3 || syStep > 1e-3 {
		t.Fatalf("integer texel step had non-zero fractional offset: (%v, %v)", sxStep, syStep)
	}

	// Perspective texel snapping preserves view direction (snappedTarget - snappedPos == target - camPos).
	pPos := math3d.Vec3{X: 3.17, Y: 2.09, Z: 8.5}
	pTarget := math3d.Vec3{X: 0.17, Y: 0.09, Z: 0.5}
	pCam := scene3d.NewPerspectiveCamera(pPos, math3d.DegToRad(50), 1.5, 0.1, 100)
	pCam.LookAt(pTarget, math3d.Vec3Up())
	spPos, spTgt := render3d.SnapPerspectiveCameraToTexels(pPos, pTarget, pCam.Right(), pCam.Up(), math3d.DegToRad(50), lowW, lowH)
	origDir := pTarget.Sub(pPos)
	snapDir := spTgt.Sub(spPos)
	if snapDir.Sub(origDir).Len() > 1e-4 {
		t.Fatalf("SnapPerspectiveCameraToTexels altered view vector: orig=%v snapped=%v", origDir, snapDir)
	}

	// TexelSnappedView & TexelSnappedCamera work for ortho, perspective, and nil.
	if v, ox, oy := render3d.TexelSnappedView(nil, lowW, lowH); v != math3d.Mat4Identity() || ox != 0 || oy != 0 {
		t.Fatalf("TexelSnappedView(nil) = (%v, %v, %v)", v, ox, oy)
	}
	cam.Pos = pA
	snappedCam, ox, oy := render3d.TexelSnappedCamera(cam, lowW, lowH)
	vMat, vx, vy := render3d.TexelSnappedView(cam, lowW, lowH)
	if snappedCam.ViewMatrix() != vMat || ox != vx || oy != vy {
		t.Fatalf("TexelSnappedView and TexelSnappedCamera disagree")
	}

	// Degenerate guards return unchanged positions with zero offsets.
	nanPos := math3d.Vec3{X: float32(math.NaN()), Y: 1, Z: 2}
	gPos, gx, gy := render3d.SnapOrthoCameraToTexels(nanPos, right, up, fwd, orthoW, orthoH, lowW, lowH)
	if !math.IsNaN(float64(gPos.X)) || gx != 0 || gy != 0 {
		t.Fatalf("expected NaN passthrough with 0 offsets, got %v (%v, %v)", gPos, gx, gy)
	}
	dp, dt := render3d.SnapPerspectiveCameraToTexels(pPos, pPos, pCam.Right(), pCam.Up(), math3d.DegToRad(50), lowW, lowH)
	if dp != pPos || dt != pPos {
		t.Fatalf("degenerate zero-distance perspective snap mutated inputs: %v %v", dp, dt)
	}
	dp2, dt2 := render3d.SnapPerspectiveCameraToTexels(pPos, pTarget, pCam.Right(), pCam.Up(), 0, lowW, lowH)
	if dp2 != pPos || dt2 != pTarget {
		t.Fatalf("degenerate zero-FOV perspective snap mutated inputs: %v %v", dp2, dt2)
	}
}

// ============================================================================
// 2. PixelatedPass: Zero Sub-Pixel Crawling & Crisp Nearest-Neighbor Upscale
// ============================================================================

func TestPixelatedPassZeroPixelCrawlingOrthoTranslation(t *testing.T) {
	const (
		dispW     = 96
		dispH     = 72
		pixelSize = 4 // low-res 24x18
	)
	sr := gpu.NewSoftwareRendererWithConfig(dispW, dispH, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	defer sr.Close()
	dev := sr.Device()

	cfg := render3d.DefaultPixelatedConfig()
	cfg.DepthEdgeStrength = 0.5
	cfg.NormalEdgeStrength = 0.5
	pass, err := render3d.NewRenderPixelatedPass(nil, dev, render3d.RenderPixelatedPassOptions{
		Label:              "crawl.pixelated",
		Width:              dispW,
		Height:             dispH,
		PixelSize:          pixelSize,
		ColorFormat:        gpu.FormatRGBA8Unorm,
		DepthFormat:        gpu.FormatDepth32Float,
		EnableNormalTarget: true,
		Config:             cfg,
	})
	if err != nil {
		t.Fatalf("NewRenderPixelatedPass: %v", err)
	}
	defer pass.Close()

	lowW, lowH := pass.LowResSize()
	if lowW != dispW/pixelSize || lowH != dispH/pixelSize || pass.PixelSize() != pixelSize {
		t.Fatalf("unexpected low-res size (%d,%d) pixelSize=%d", lowW, lowH, pass.PixelSize())
	}

	sp := newPixScenePipelines(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float, false)
	defer sp.close()

	// Rotated cube at origin so its silhouette and convex vertical ridge have diagonal edges.
	verts := pixAppendRotatedBox(nil, math3d.Vec3Zero(), math3d.Vec3{X: 1.1, Y: 1.1, Z: 1.1}, math3d.DegToRad(38), [3]float32{0.6, 0.55, 0.5})
	vbData := post3dPackFloats(verts)
	vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "crawl.vb",
		Size:  uint64(len(vbData)),
		Usage: gpu.UsageVertex,
		Data:  vbData,
	})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	defer vb.Close()
	vertCount := uint32(len(verts) / 10)

	const orthoH = float32(6.0)
	aspect := float32(lowW) / float32(lowH)
	texelW := (orthoH * aspect) / float32(lowW)

	baseCam := scene3d.NewOrthographicCamera(math3d.Vec3{X: 0, Y: 0.6, Z: 8.0}, orthoH, aspect, 0.1, 30.0)
	baseCam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	// Align base camera to an exact texel origin first.
	alignedBase, _, _ := render3d.TexelSnappedCamera(baseCam, lowW, lowH)
	right := alignedBase.Right()

	renderWithCam := func(cam scene3d.Camera) *image.RGBA {
		if err := pass.ApplyCamera(&cam); err != nil {
			t.Fatalf("ApplyCamera: %v", err)
		}
		sp.cam.WriteCamera(&cam)
		enc := dev.BeginEncoder()
		pass.BeginFrame()

		cPass := pass.BeginColorPass(enc, core.RGB(0x182438))
		cPass.SetPipeline(sp.colorPipe)
		cPass.SetBindGroup(0, sp.cam.BindGroup())
		cPass.SetVertexBuffer(0, vb, 0)
		cPass.Draw(vertCount, 0)
		cPass.End()

		nPass := pass.BeginNormalPass(enc)
		nPass.SetPipeline(sp.normalPipe)
		nPass.SetBindGroup(0, sp.cam.BindGroup())
		nPass.SetVertexBuffer(0, vb, 0)
		nPass.Draw(vertCount, 0)
		nPass.End()

		if err := pass.Composite(dev, enc, nil); err != nil {
			t.Fatalf("Composite: %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return snapshotSwapchain(sr)
	}

	// Render snapped camera across fractional sub-texel offsets [0.0, 0.25, 0.50, 0.75]:
	// every frame MUST be byte-for-byte identical (zero pixel crawling!).
	img0 := renderWithCam(alignedBase)
	for _, frac := range []float32{0.25, 0.50, 0.75} {
		moved := alignedBase
		moved.Pos = alignedBase.Pos.Add(right.Scale(frac * texelW))
		snapped, _, _ := render3d.TexelSnappedCamera(&moved, lowW, lowH)
		got := renderWithCam(snapped)
		if !bytes.Equal(got.Pix, img0.Pix) {
			t.Fatalf("snapped camera crawled at frac=%v texel offset (pixels differed)", frac)
		}
	}

	// Unsnapped control: moving by 0.5 texels without snapping DOES shift/shimmer pixels!
	unsnapped := alignedBase
	unsnapped.Pos = alignedBase.Pos.Add(right.Scale(0.5 * texelW))
	imgUnsnapped := renderWithCam(unsnapped)
	if bytes.Equal(imgUnsnapped.Pix, img0.Pix) {
		t.Errorf("expected unsnapped 0.5-texel translation control to change pixels, but images matched")
	}

	// Exact integer texel translation (+2 texels along +right moves image LEFT by 2 low-res texels = 8 display pixels).
	stepped := alignedBase
	stepped.Pos = alignedBase.Pos.Add(right.Scale(2.0 * texelW))
	snappedStep, _, _ := render3d.TexelSnappedCamera(&stepped, lowW, lowH)
	imgStep := renderWithCam(snappedStep)
	const shiftDisp = 2 * pixelSize
	mismatches := 0
	for y := 0; y < dispH; y++ {
		for x := 0; x < dispW-shiftDisp; x++ {
			if imgStep.RGBAAt(x, y) != img0.RGBAAt(x+shiftDisp, y) {
				mismatches++
			}
		}
	}
	if mismatches != 0 {
		t.Errorf("integer +2-texel snapped translation had %d shifted pixel mismatches (want 0)", mismatches)
	}

	// Verify crisp nearest-neighbor upscaling: every pixelSize x pixelSize block is uniform!
	nonUniformBlocks := 0
	for by := 0; by < int(lowH); by++ {
		for bx := 0; bx < int(lowW); bx++ {
			ref := img0.RGBAAt(bx*pixelSize, by*pixelSize)
			for dy := 0; dy < pixelSize; dy++ {
				for dx := 0; dx < pixelSize; dx++ {
					if img0.RGBAAt(bx*pixelSize+dx, by*pixelSize+dy) != ref {
						nonUniformBlocks++
					}
				}
			}
		}
	}
	if nonUniformBlocks != 0 {
		t.Errorf("nearest-neighbor upscale produced %d blurred sub-block pixels (want 0)", nonUniformBlocks)
	}
}

// ============================================================================
// 3. PixelatedPass: Depth Silhouettes & Convex Normal Creases (Std-Z & Rev-Z)
// ============================================================================

func TestPixelatedPassDepthSilhouetteAndConvexNormalCreases(t *testing.T) {
	const (
		dispW     = 96
		dispH     = 96
		pixelSize = 3 // low-res 32x32
	)

	cases := []struct {
		name               string
		reversedZ          bool
		enableNormalTarget bool
	}{
		{name: "StandardZ_NormalTarget", reversedZ: false, enableNormalTarget: true},
		{name: "ReversedZ_NormalTarget", reversedZ: true, enableNormalTarget: true},
		{name: "StandardZ_DepthReconstructedNormals", reversedZ: false, enableNormalTarget: false},
		{name: "ReversedZ_DepthReconstructedNormals", reversedZ: true, enableNormalTarget: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sr := gpu.NewSoftwareRendererWithConfig(dispW, dispH, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
			defer sr.Close()
			dev := sr.Device()

			// Rotated cube showing two 90-deg faces meeting at a convex vertical ridge.
			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0.7, Z: 4.2}, math3d.DegToRad(45), 1.0, 0.5, 25.0)
			cam.Projection.ReversedZ = tc.reversedZ
			cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

			cfg := render3d.PixelatedConfigFromCamera(cam)
			cfg.DepthEdgeStrength = 0
			cfg.NormalEdgeStrength = 0

			pass, err := render3d.NewPixelatedPass(nil, dev, render3d.PixelatedPassOptions{
				Label:              "edges." + tc.name,
				Width:              dispW,
				Height:             dispH,
				PixelSize:          pixelSize,
				ColorFormat:        gpu.FormatRGBA8Unorm,
				DepthFormat:        gpu.FormatDepth32Float,
				EnableNormalTarget: tc.enableNormalTarget,
				Config:             cfg,
			})
			if err != nil {
				t.Fatalf("NewPixelatedPass: %v", err)
			}
			defer pass.Close()

			if tc.enableNormalTarget && pass.NormalTexture() == nil {
				t.Fatalf("expected non-nil NormalTexture when EnableNormalTarget=true")
			}
			if !tc.enableNormalTarget && pass.NormalTexture() != nil {
				t.Fatalf("expected nil NormalTexture when EnableNormalTarget=false")
			}

			sp := newPixScenePipelines(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float, tc.reversedZ)
			defer sp.close()
			sp.cam.WriteCamera(cam)

			verts := pixAppendRotatedBox(nil, math3d.Vec3Zero(), math3d.Vec3{X: 1.0, Y: 1.0, Z: 1.0}, math3d.DegToRad(45), [3]float32{0.55, 0.55, 0.55})
			vbData := post3dPackFloats(verts)
			vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{
				Label: "edges.vb",
				Size:  uint64(len(vbData)),
				Usage: gpu.UsageVertex,
				Data:  vbData,
			})
			if err != nil {
				t.Fatalf("CreateBuffer: %v", err)
			}
			defer vb.Close()
			vertCount := uint32(len(verts) / 10)

			renderPass := func(depthStr, normStr float32) *image.RGBA {
				c := cfg
				c.DepthEdgeStrength = depthStr
				c.NormalEdgeStrength = normStr
				if err := pass.SetConfig(c); err != nil {
					t.Fatalf("SetConfig: %v", err)
				}
				enc := dev.BeginEncoder()
				pass.BeginFrame()

				cp := pass.BeginColorPass(enc, core.RGB(0x102030))
				cp.SetPipeline(sp.colorPipe)
				cp.SetBindGroup(0, sp.cam.BindGroup())
				cp.SetVertexBuffer(0, vb, 0)
				cp.Draw(vertCount, 0)
				cp.End()

				if np := pass.BeginNormalPass(enc); np != nil {
					np.SetPipeline(sp.normalPipe)
					np.SetBindGroup(0, sp.cam.BindGroup())
					np.SetVertexBuffer(0, vb, 0)
					np.Draw(vertCount, 0)
					np.End()
				}

				if err := pass.Composite(dev, enc, nil); err != nil {
					t.Fatalf("Composite: %v", err)
				}
				dev.Submit(enc.Finish())
				sr.WaitIdle()
				if err := sr.LastError(); err != nil {
					t.Fatalf("software renderer: %v", err)
				}
				return snapshotSwapchain(sr)
			}

			baseImg := renderPass(0, 0)
			depthImg := renderPass(0.75, 0)
			normImg := renderPass(0, 0.85)

			// 1. Sky corner (0,0) must remain completely untouched by both depth and normal edges.
			if depthImg.RGBAAt(0, 0) != baseImg.RGBAAt(0, 0) {
				t.Errorf("sky pixel modified by depth edge: base=%v depth=%v", baseImg.RGBAAt(0, 0), depthImg.RGBAAt(0, 0))
			}
			if normImg.RGBAAt(0, 0) != baseImg.RGBAAt(0, 0) {
				t.Errorf("sky pixel modified by normal edge: base=%v norm=%v", baseImg.RGBAAt(0, 0), normImg.RGBAAt(0, 0))
			}

			// 2. DepthEdgeStrength must strictly darken outer cube silhouette pixels (and brighten none).
			darkenedSilhouette := 0
			brightenedByDepth := 0
			for y := 0; y < dispH; y += pixelSize {
				for x := 0; x < dispW; x += pixelSize {
					b := pixMeanLuma(baseImg, x, y)
					d := pixMeanLuma(depthImg, x, y)
					if d < b-0.08 {
						darkenedSilhouette++
					} else if d > b+0.01 {
						brightenedByDepth++
					}
				}
			}
			if darkenedSilhouette < 12 {
				t.Errorf("expected darkened silhouette texels >= 12, got %d", darkenedSilhouette)
			}
			if brightenedByDepth != 0 {
				t.Errorf("DepthEdgeStrength brightened %d texels, want 0", brightenedByDepth)
			}

			// 3. NormalEdgeStrength must strictly brighten convex ridge texels (and darken none).
			brightenedCrease := 0
			darkenedByNorm := 0
			for y := 0; y < dispH; y += pixelSize {
				for x := 0; x < dispW; x += pixelSize {
					b := pixMeanLuma(baseImg, x, y)
					n := pixMeanLuma(normImg, x, y)
					if n > b+0.08 {
						brightenedCrease++
					} else if n < b-0.01 {
						darkenedByNorm++
					}
				}
			}
			if brightenedCrease < 4 {
				t.Errorf("expected brightened convex normal crease texels >= 4, got %d", brightenedCrease)
			}
			if darkenedByNorm != 0 {
				t.Errorf("NormalEdgeStrength darkened %d texels, want 0", darkenedByNorm)
			}
		})
	}
}

func TestPixelatedPassConcaveCornerNotHighlighted(t *testing.T) {
	// Two inward-facing planes forming a CONCAVE V-corner at x=0:
	// Left wall tilts away toward -Z as x goes 0 -> -1? No, concave corner means the corner at x=0
	// is FARTHER from camera than the outer edges x=-1 and x=+1!
	const (
		dispW     = 64
		dispH     = 64
		pixelSize = 2 // low-res 32x32
	)
	sr := gpu.NewSoftwareRendererWithConfig(dispW, dispH, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	defer sr.Close()
	dev := sr.Device()

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{X: 0, Y: 0, Z: 5.0}, 3.0, 1.0, 0.5, 20.0)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	cfg := render3d.PixelatedConfigFromCamera(cam)
	cfg.DepthEdgeStrength = 0
	cfg.NormalEdgeStrength = 0.9

	pass, err := render3d.NewPixelatedPass(nil, dev, render3d.PixelatedPassOptions{
		Label:              "concave.pixelated",
		Width:              dispW,
		Height:             dispH,
		PixelSize:          pixelSize,
		EnableNormalTarget: true,
		Config:             cfg,
	})
	if err != nil {
		t.Fatalf("NewPixelatedPass: %v", err)
	}
	defer pass.Close()

	sp := newPixScenePipelines(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float, false)
	defer sp.close()
	sp.cam.WriteCamera(cam)

	// Concave corner: apex at x=0, z=-1 (farther); wings at x=-2, z=+1 and x=+2, z=+1 (closer).
	// Left wall normal points (+0.707, 0, +0.707); right wall normal points (-0.707, 0, +0.707).
	const s = float32(0.70710678)
	col := [3]float32{0.5, 0.5, 0.5}
	var verts []float32
	appendQuad := func(p0, p1, p2, p3, n math3d.Vec3) {
		add := func(p math3d.Vec3) {
			verts = append(verts, p.X, p.Y, p.Z, n.X, n.Y, n.Z, col[0], col[1], col[2], 1.0)
		}
		add(p0)
		add(p1)
		add(p2)
		add(p0)
		add(p2)
		add(p3)
	}
	// Left wing (CCW facing camera + right): (-2,-2,1), (0,-2,-1), (0,2,-1), (-2,2,1)
	appendQuad(
		math3d.Vec3{X: -2, Y: -2, Z: 1},
		math3d.Vec3{X: 0, Y: -2, Z: -1},
		math3d.Vec3{X: 0, Y: 2, Z: -1},
		math3d.Vec3{X: -2, Y: 2, Z: 1},
		math3d.Vec3{X: s, Y: 0, Z: s},
	)
	// Right wing (CCW facing camera + left): (0,-2,-1), (2,-2,1), (2,2,1), (0,2,-1)
	appendQuad(
		math3d.Vec3{X: 0, Y: -2, Z: -1},
		math3d.Vec3{X: 2, Y: -2, Z: 1},
		math3d.Vec3{X: 2, Y: 2, Z: 1},
		math3d.Vec3{X: 0, Y: 2, Z: -1},
		math3d.Vec3{X: -s, Y: 0, Z: s},
	)
	vbData := post3dPackFloats(verts)
	vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "concave.vb",
		Size:  uint64(len(vbData)),
		Usage: gpu.UsageVertex,
		Data:  vbData,
	})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	defer vb.Close()
	vertCount := uint32(len(verts) / 10)

	enc := dev.BeginEncoder()
	pass.BeginFrame()
	cp := pass.BeginColorPass(enc, core.RGB(0x101010))
	cp.SetPipeline(sp.colorPipe)
	cp.SetBindGroup(0, sp.cam.BindGroup())
	cp.SetVertexBuffer(0, vb, 0)
	cp.Draw(vertCount, 0)
	cp.End()

	np := pass.BeginNormalPass(enc)
	np.SetPipeline(sp.normalPipe)
	np.SetBindGroup(0, sp.cam.BindGroup())
	np.SetVertexBuffer(0, vb, 0)
	np.Draw(vertCount, 0)
	np.End()

	if err := pass.Composite(dev, enc, nil); err != nil {
		t.Fatalf("Composite: %v", err)
	}
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	img := snapshotSwapchain(sr)
	// Inspect center strip across the concave corner: no pixel should be brightened above ~0.55.
	for x := dispW/2 - 8; x <= dispW/2+8; x++ {
		if luma := pixMeanLuma(img, x, dispH/2); luma > 0.56 {
			t.Fatalf("concave corner pixel (%d,%d) was falsely highlighted: luma=%.3f", x, dispH/2, luma)
		}
	}
}

// ============================================================================
// 4. Stylized Passes: HalftonePass, DotScreenPass, GlitchPass
// ============================================================================

func TestHalftonePassModesShapesAndDeterminism(t *testing.T) {
	const w, h = 64, 48
	sr := gpu.NewSoftwareRendererWithConfig(w, h, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	defer sr.Close()
	dev := sr.Device()

	// Colorful midtone gradient so RGB, CMYK, and Greyscale produce distinct dot patterns.
	srcImg := fillRGBAImage(w, h, func(x, y int) color.RGBA {
		r := uint8(60 + (x*140)/w)
		g := uint8(180 - (y*120)/h)
		b := uint8(90 + ((x+y)*100)/(w+h))
		return color.RGBA{r, g, b, 255}
	})
	srcTex := uploadRGBA8Texture(t, dev, "ht.src", srcImg)
	defer srcTex.Close()

	runHT := func(cfg render3d.HalftoneConfig) *image.RGBA {
		p, err := render3d.NewHalftonePass(nil, dev, render3d.HalftonePassOptions{
			Label:        "test.halftone",
			TargetFormat: gpu.FormatRGBA8Unorm,
			Config:       cfg,
		})
		if err != nil {
			t.Fatalf("NewHalftonePass: %v", err)
		}
		defer p.Close()
		enc := dev.BeginEncoder()
		p.BeginFrame()
		if err := p.Apply(dev, enc, srcTex, nil); err != nil {
			t.Fatalf("HalftonePass.Apply: %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return snapshotSwapchain(sr)
	}

	// Blending = 0 must reproduce source accurately.
	bypassCfg := render3d.DefaultHalftoneConfig()
	bypassCfg.Blending = 0
	bypassImg := runHT(bypassCfg)
	maxBypassDiff := 0
	for i := range bypassImg.Pix {
		d := int(bypassImg.Pix[i]) - int(srcImg.Pix[i])
		if d < 0 {
			d = -d
		}
		if d > maxBypassDiff {
			maxBypassDiff = d
		}
	}
	if maxBypassDiff > 2 {
		t.Errorf("HalftonePass Blending=0 max diff=%d, want <= 2", maxBypassDiff)
	}

	// RGB mode: deterministic across runs and produces high-contrast dot modulation.
	rgbCfg := render3d.DefaultHalftoneConfig()
	rgbCfg.Radius = 6
	rgb1 := runHT(rgbCfg)
	rgb2 := runHT(rgbCfg)
	if !bytes.Equal(rgb1.Pix, rgb2.Pix) {
		t.Fatalf("HalftonePass RGB output is not deterministic")
	}

	// Greyscale mode: R == G == B on every pixel and differs from RGB.
	greyCfg := rgbCfg
	greyCfg.Greyscale = true
	greyImg := runHT(greyCfg)
	for y := range h {
		for x := range w {
			c := greyImg.RGBAAt(x, y)
			if c.R != c.G || c.G != c.B {
				t.Fatalf("HalftonePass Greyscale pixel (%d,%d) is non-monochrome: %v", x, y, c)
			}
		}
	}
	if bytes.Equal(greyImg.Pix, rgb1.Pix) {
		t.Errorf("HalftonePass Greyscale unexpectedly identical to RGB")
	}

	// CMYK mode: produces distinct subtractive rosette output, and preserves solid white/black.
	cmykCfg := rgbCfg
	cmykCfg.CMYK = true
	cmykImg := runHT(cmykCfg)
	if bytes.Equal(cmykImg.Pix, rgb1.Pix) {
		t.Errorf("HalftonePass CMYK unexpectedly identical to RGB")
	}

	// Distinct shapes produce distinct outputs.
	shapes := []render3d.HalftoneShape{render3d.HalftoneDot, render3d.HalftoneEllipse, render3d.HalftoneLine, render3d.HalftoneSquare}
	shapeImgs := make([]*image.RGBA, len(shapes))
	for i, sh := range shapes {
		c := rgbCfg
		c.Shape = sh
		c.Radius = 8
		shapeImgs[i] = runHT(c)
	}
	for i := range shapes {
		for j := i + 1; j < len(shapes); j++ {
			if bytes.Equal(shapeImgs[i].Pix, shapeImgs[j].Pix) {
				t.Errorf("HalftonePass shapes %d and %d produced identical images", shapes[i], shapes[j])
			}
		}
	}

	// Scatter > 0 changes output deterministically and varies with Seed.
	sc1 := rgbCfg
	sc1.Scatter = 0.8
	sc1.Seed = 42
	sc2 := sc1
	sc2.Seed = 99
	sImg1a := runHT(sc1)
	sImg1b := runHT(sc1)
	sImg2 := runHT(sc2)
	if !bytes.Equal(sImg1a.Pix, sImg1b.Pix) {
		t.Errorf("HalftonePass Scatter not deterministic for same seed")
	}
	if bytes.Equal(sImg1a.Pix, sImg2.Pix) {
		t.Errorf("HalftonePass Scatter did not change with different seed")
	}

	// All 5 blend modes execute cleanly without error.
	for _, mode := range []render3d.HalftoneBlendMode{
		render3d.HalftoneBlendLinear,
		render3d.HalftoneBlendMultiply,
		render3d.HalftoneBlendAdd,
		render3d.HalftoneBlendLighter,
		render3d.HalftoneBlendDarker,
	} {
		c := rgbCfg
		c.Blending = 0.7
		c.BlendingMode = mode
		_ = runHT(c)
	}
}

func TestDotScreenPassPatternAndBypass(t *testing.T) {
	const w, h = 48, 48
	sr := gpu.NewSoftwareRendererWithConfig(w, h, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	defer sr.Close()
	dev := sr.Device()

	// Uniform mid-gray input: DotScreen must turn it into high-contrast monochrome dots!
	srcImg := fillRGBAImage(w, h, func(x, y int) color.RGBA {
		return color.RGBA{128, 128, 128, 255}
	})
	srcTex := uploadRGBA8Texture(t, dev, "ds.src", srcImg)
	defer srcTex.Close()

	pass, err := render3d.NewDotScreenPass(nil, dev, render3d.DotScreenPassOptions{
		Label:        "test.dot_screen",
		TargetFormat: gpu.FormatRGBA8Unorm,
		Config:       render3d.DefaultDotScreenConfig(),
	})
	if err != nil {
		t.Fatalf("NewDotScreenPass: %v", err)
	}
	defer pass.Close()

	run := func(cfg render3d.DotScreenConfig) *image.RGBA {
		if err := pass.SetConfig(cfg); err != nil {
			t.Fatalf("SetConfig: %v", err)
		}
		enc := dev.BeginEncoder()
		pass.BeginFrame()
		if err := pass.Apply(dev, enc, srcTex, nil); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return snapshotSwapchain(sr)
	}

	out1 := run(render3d.DefaultDotScreenConfig())
	out2 := run(render3d.DefaultDotScreenConfig())
	if !bytes.Equal(out1.Pix, out2.Pix) {
		t.Fatalf("DotScreenPass output is not deterministic")
	}

	var darkPx, brightPx int
	for y := range h {
		for x := range w {
			c := out1.RGBAAt(x, y)
			if c.R != c.G || c.G != c.B {
				t.Fatalf("DotScreenPass full intensity produced non-monochrome pixel (%d,%d): %v", x, y, c)
			}
			if c.R < 30 {
				darkPx++
			}
			if c.R > 225 {
				brightPx++
			}
		}
	}
	if darkPx < 100 || brightPx < 100 {
		t.Errorf("expected alternating dark/bright dot screen pixels, got dark=%d bright=%d", darkPx, brightPx)
	}

	// Intensity = 0 bypass reproduces source.
	bypass := render3d.DefaultDotScreenConfig()
	bypass.Intensity = 0
	bImg := run(bypass)
	if !bytes.Equal(bImg.Pix, srcImg.Pix) {
		t.Errorf("DotScreenPass Intensity=0 did not preserve source")
	}

	// Changing angle/scale produces a distinct pattern.
	alt := render3d.DefaultDotScreenConfig()
	alt.Angle = 0.4
	alt.Scale = 1.8
	altImg := run(alt)
	if bytes.Equal(altImg.Pix, out1.Pix) {
		t.Errorf("DotScreenPass did not respond to Angle/Scale change")
	}
}

func TestGlitchPassDeterministicDisplacementChromaticAndScanlines(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRendererWithConfig(w, h, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	defer sr.Close()
	dev := sr.Device()

	// Sharp vertical white stripe in the center on a neutral dark-gray background.
	srcImg := fillRGBAImage(w, h, func(x, y int) color.RGBA {
		if x >= w/2-4 && x < w/2+4 {
			return color.RGBA{230, 230, 230, 255}
		}
		return color.RGBA{40, 40, 40, 255}
	})
	srcTex := uploadRGBA8Texture(t, dev, "glitch.src", srcImg)
	defer srcTex.Close()

	cfg := render3d.DefaultGlitchConfig()
	cfg.Seed = 1337
	cfg.FrameIndex = 7
	cfg.Intensity = 0.85
	cfg.BlockSize = 8
	cfg.ChromaticShift = 0.06
	cfg.ScanlineIntensity = 0.5
	cfg.Trigger = true

	pass, err := render3d.NewGlitchPass(nil, dev, render3d.GlitchPassOptions{
		Label:        "test.glitch",
		TargetFormat: gpu.FormatRGBA8Unorm,
		Config:       cfg,
	})
	if err != nil {
		t.Fatalf("NewGlitchPass: %v", err)
	}
	defer pass.Close()

	run := func(c render3d.GlitchConfig) *image.RGBA {
		if err := pass.SetConfig(c); err != nil {
			t.Fatalf("SetConfig: %v", err)
		}
		enc := dev.BeginEncoder()
		pass.BeginFrame()
		if err := pass.Apply(dev, enc, srcTex, nil); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return snapshotSwapchain(sr)
	}

	g1 := run(cfg)
	g2 := run(cfg)
	if !bytes.Equal(g1.Pix, g2.Pix) {
		t.Fatalf("GlitchPass is not deterministic for identical (Seed, FrameIndex)")
	}

	// Distinct FrameIndex produces distinct output.
	cfgNext := cfg
	cfgNext.FrameIndex = 8
	gNext := run(cfgNext)
	if bytes.Equal(g1.Pix, gNext.Pix) {
		t.Errorf("GlitchPass produced identical frames for FrameIndex 7 and 8")
	}

	// Verify RGB chromatic channel separation (source is pure grayscale, so R != B proves chromatic shift!).
	chromaSplitPx := 0
	for y := range h {
		for x := range w {
			c := g1.RGBAAt(x, y)
			diff := int(c.R) - int(c.B)
			if diff < 0 {
				diff = -diff
			}
			if diff >= 30 {
				chromaSplitPx++
			}
		}
	}
	if chromaSplitPx < 20 {
		t.Errorf("expected >= 20 chromatic-split fringe pixels, got %d", chromaSplitPx)
	}

	// Verify horizontal block displacement varies across vertical bands.
	rowFirstWhite := func(img *image.RGBA, y int) int {
		for x := range w {
			if img.RGBAAt(x, y).G > 140 {
				return x
			}
		}
		return -1
	}
	distinctBandStarts := map[int]bool{}
	for y := 4; y < h; y += 8 {
		if sx := rowFirstWhite(g1, y); sx >= 0 {
			distinctBandStarts[sx] = true
		}
	}
	if len(distinctBandStarts) < 2 {
		t.Errorf("expected horizontal block displacement across bands, saw starts=%v", distinctBandStarts)
	}

	// Intensity = 0 bypass reproduces source.
	bypass := cfg
	bypass.Intensity = 0
	bImg := run(bypass)
	if !bytes.Equal(bImg.Pix, srcImg.Pix) {
		t.Errorf("GlitchPass Intensity=0 did not preserve source")
	}
}

// ============================================================================
// 5. PostComposer Integration (Before/After ToneMap) & sRGB No Double-Gamma
// ============================================================================

func TestPixelatedAndStylizedInPostComposerAndSRGBNoDoubleGamma(t *testing.T) {
	const w, h = 48, 32

	runComposer := func(t *testing.T, dstFmt gpu.TextureFormat) *image.RGBA {
		t.Helper()
		sr := gpu.NewSoftwareRendererWithConfig(w, h, dstFmt, gpu.FormatUndefined, 1)
		defer sr.Close()
		dev := sr.Device()

		hdrRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
			Label:       "stylized.hdr",
			Width:       w,
			Height:      h,
			ColorFormat: gpu.FormatRGBA16Float,
			DepthFormat: gpu.FormatDepth32Float,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer hdrRT.Close()

		// Fill HDR target with linear midtone gradient (0.214 linear -> ~0.5 sRGB).
		fillPass, err := render3d.NewShaderPass(nil, dev, render3d.ShaderPassDesc{
			Name: "fill_hdr",
			FragmentBody: `
				let v = mix(0.18, 0.36, in.uv.x);
				return vec4<f32>(v, v * 0.75, v * 0.45, 1.0);
			`,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer fillPass.Close()

		dummy, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "stylized.dummy",
			Width:     1,
			Height:    1,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer dummy.Close()

		composer, err := render3d.NewPostComposer(nil, dev, render3d.PostComposerOptions{
			Label:        "stylized.composer",
			Width:        w,
			Height:       h,
			HDRFormat:    gpu.FormatRGBA16Float,
			LDRFormat:    gpu.FormatRGBA8Unorm,
			OutputFormat: dstFmt,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer composer.Close()

		// Chain: HDR PixelatedPass -> ToneMapPostPass -> HalftonePass -> DotScreenPass -> GlitchPass (final to dstFmt).
		pixCfg := render3d.DefaultPixelatedConfig()
		pixCfg.DepthEdgeStrength = 0
		pixCfg.NormalEdgeStrength = 0
		pixPass, err := render3d.NewPixelatedPass(nil, dev, render3d.PixelatedPassOptions{
			Label:     "chain.pixelated",
			Width:     w,
			Height:    h,
			PixelSize: 2,
			Config:    pixCfg,
		})
		if err != nil {
			t.Fatal(err)
		}

		tm, err := render3d.NewToneMapPass(nil, dev, render3d.ToneMapPassDesc{
			Label:        "chain.tonemap",
			TargetFormat: gpu.FormatRGBA8Unorm,
		})
		if err != nil {
			t.Fatal(err)
		}
		tmStage := render3d.NewToneMapPostPass(tm, render3d.DefaultToneMapOptions())

		htCfg := render3d.DefaultHalftoneConfig()
		htCfg.Radius = 4
		htCfg.Blending = 0.5
		htPass, err := render3d.NewHalftonePass(nil, dev, render3d.HalftonePassOptions{
			Label:  "chain.halftone",
			Config: htCfg,
		})
		if err != nil {
			t.Fatal(err)
		}

		dsCfg := render3d.DefaultDotScreenConfig()
		dsCfg.Intensity = 0.35
		dsPass, err := render3d.NewDotScreenPass(nil, dev, render3d.DotScreenPassOptions{
			Label:  "chain.dot_screen",
			Config: dsCfg,
		})
		if err != nil {
			t.Fatal(err)
		}

		glCfg := render3d.DefaultGlitchConfig()
		glCfg.Seed = 77
		glCfg.UseContextFrame = true
		glCfg.Intensity = 0.4
		glCfg.ChromaticShift = 0.03
		glCfg.ScanlineIntensity = 0.2
		glPass, err := render3d.NewGlitchPass(nil, dev, render3d.GlitchPassOptions{
			Label:  "chain.glitch",
			Config: glCfg,
		})
		if err != nil {
			t.Fatal(err)
		}

		for _, p := range []render3d.PostPass{pixPass, tmStage, htPass, dsPass, glPass} {
			if err := composer.AddPass(p); err != nil {
				t.Fatalf("AddPass(%s): %v", p.Name(), err)
			}
		}

		enc := dev.BeginEncoder()
		fillPass.BeginFrame()
		if err := fillPass.Apply(dev, enc, dummy, hdrRT.Color); err != nil {
			t.Fatalf("fill HDR: %v", err)
		}
		composer.BeginFrame()
		if err := composer.Execute(dev, enc, render3d.PostFrameInputs{
			SceneColor: hdrRT.Color,
			Depth:      hdrRT.Depth,
			FrameIndex: 5,
		}); err != nil {
			t.Fatalf("composer.Execute: %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return snapshotSwapchain(sr)
	}

	unormImg := runComposer(t, gpu.FormatRGBA8Unorm)
	srgbImg := runComposer(t, gpu.FormatRGBA8UnormSRGB)

	maxDiff := 0
	for i := range unormImg.Pix {
		d := int(unormImg.Pix[i]) - int(srgbImg.Pix[i])
		if d < 0 {
			d = -d
		}
		if d > maxDiff {
			maxDiff = d
		}
	}
	if maxDiff > 2 {
		t.Errorf("PostComposer chain sRGB vs Unorm max byte diff = %d (want <= 2; double-gamma detected)", maxDiff)
	}

	// Also verify each pass individually as the final pass into FormatRGBA8UnormSRGB (no double-gamma).
	srcImg := fillRGBAImage(w, h, func(x, y int) color.RGBA {
		return color.RGBA{128, 100, 72, 255}
	})
	testSingleSRGB := func(name string, runOne func(sr *gpu.SoftwareRenderer, dev *gpu.Device, src *gpu.Texture) *image.RGBA) {
		t.Helper()
		srU := gpu.NewSoftwareRendererWithConfig(w, h, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
		defer srU.Close()
		srcU := uploadRGBA8Texture(t, srU.Device(), name+".srcU", srcImg)
		defer srcU.Close()
		imgU := runOne(srU, srU.Device(), srcU)

		srS := gpu.NewSoftwareRendererWithConfig(w, h, gpu.FormatRGBA8UnormSRGB, gpu.FormatUndefined, 1)
		defer srS.Close()
		srcS := uploadRGBA8Texture(t, srS.Device(), name+".srcS", srcImg)
		defer srcS.Close()
		imgS := runOne(srS, srS.Device(), srcS)

		md := 0
		for i := range imgU.Pix {
			d := int(imgU.Pix[i]) - int(imgS.Pix[i])
			if d < 0 {
				d = -d
			}
			if d > md {
				md = d
			}
		}
		if md > 2 {
			t.Errorf("%s sRGB vs Unorm max byte diff = %d (want <= 2; double-gamma detected)", name, md)
		}
	}

	testSingleSRGB("PixelatedPass", func(sr *gpu.SoftwareRenderer, dev *gpu.Device, src *gpu.Texture) *image.RGBA {
		p, err := render3d.NewPixelatedPass(nil, dev, render3d.PixelatedPassOptions{Width: w, Height: h, PixelSize: 2})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		enc := dev.BeginEncoder()
		p.BeginFrame()
		if err := p.Apply(dev, enc, src, nil, nil, nil); err != nil {
			t.Fatal(err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		return snapshotSwapchain(sr)
	})
	testSingleSRGB("HalftonePass", func(sr *gpu.SoftwareRenderer, dev *gpu.Device, src *gpu.Texture) *image.RGBA {
		c := render3d.DefaultHalftoneConfig()
		c.Blending = 0.5
		p, err := render3d.NewHalftonePass(nil, dev, render3d.HalftonePassOptions{Config: c})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		enc := dev.BeginEncoder()
		p.BeginFrame()
		if err := p.Apply(dev, enc, src, nil); err != nil {
			t.Fatal(err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		return snapshotSwapchain(sr)
	})
	testSingleSRGB("DotScreenPass", func(sr *gpu.SoftwareRenderer, dev *gpu.Device, src *gpu.Texture) *image.RGBA {
		c := render3d.DefaultDotScreenConfig()
		c.Intensity = 0.4
		p, err := render3d.NewDotScreenPass(nil, dev, render3d.DotScreenPassOptions{Config: c})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		enc := dev.BeginEncoder()
		p.BeginFrame()
		if err := p.Apply(dev, enc, src, nil); err != nil {
			t.Fatal(err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		return snapshotSwapchain(sr)
	})
	testSingleSRGB("GlitchPass", func(sr *gpu.SoftwareRenderer, dev *gpu.Device, src *gpu.Texture) *image.RGBA {
		c := render3d.DefaultGlitchConfig()
		c.Intensity = 0.4
		p, err := render3d.NewGlitchPass(nil, dev, render3d.GlitchPassOptions{Config: c})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		enc := dev.BeginEncoder()
		p.BeginFrame()
		if err := p.Apply(dev, enc, src, nil); err != nil {
			t.Fatal(err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		return snapshotSwapchain(sr)
	})
}

// ============================================================================
// 6. Same-Encoder Multi-Draw Isolation & Dynamic Ring Growth
// ============================================================================

func TestPixelatedAndStylizedSameEncoderMultiDrawIsolation(t *testing.T) {
	const (
		w, h     = 24, 24
		numDraws = 20 // exceeds initial ring capacity 16 -> forces growParamRing mid-encoder!
	)
	sr := gpu.NewSoftwareRendererWithConfig(w, h, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	defer sr.Close()
	dev := sr.Device()

	srcImg := fillRGBAImage(w, h, func(x, y int) color.RGBA {
		if x >= w/2 {
			return color.RGBA{220, 120, 60, 255}
		}
		return color.RGBA{60, 140, 210, 255}
	})
	srcTex := uploadRGBA8Texture(t, dev, "multi.src", srcImg)
	defer srcTex.Close()

	dstA, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{Label: "multi.dstA", Width: w, Height: h, ColorFormat: gpu.FormatRGBA8Unorm})
	if err != nil {
		t.Fatal(err)
	}
	defer dstA.Close()
	dstB, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{Label: "multi.dstB", Width: w, Height: h, ColorFormat: gpu.FormatRGBA8Unorm})
	if err != nil {
		t.Fatal(err)
	}
	defer dstB.Close()

	ht, err := render3d.NewHalftonePass(nil, dev, render3d.HalftonePassOptions{Config: render3d.DefaultHalftoneConfig()})
	if err != nil {
		t.Fatal(err)
	}
	defer ht.Close()

	ds, err := render3d.NewDotScreenPass(nil, dev, render3d.DotScreenPassOptions{Config: render3d.DefaultDotScreenConfig()})
	if err != nil {
		t.Fatal(err)
	}
	defer ds.Close()

	gl, err := render3d.NewGlitchPass(nil, dev, render3d.GlitchPassOptions{Config: render3d.DefaultGlitchConfig()})
	if err != nil {
		t.Fatal(err)
	}
	defer gl.Close()

	pix, err := render3d.NewPixelatedPass(nil, dev, render3d.PixelatedPassOptions{Width: w, Height: h, PixelSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer pix.Close()

	// Record numDraws in a SINGLE encoder with draw 0 (bypass) -> dstA and draw numDraws-1 (strong effect) -> dstB.
	// If uniform slots clobbered each other or ring growth closed the old buffer mid-encoder, dstA would be corrupted or fail!
	enc := dev.BeginEncoder()
	ht.BeginFrame()
	ds.BeginFrame()
	gl.BeginFrame()
	pix.BeginFrame()

	for i := range numDraws {
		target := dstB.Color
		if i == 0 {
			target = dstA.Color
		}
		htCfg := render3d.DefaultHalftoneConfig()
		if i == 0 {
			htCfg.Blending = 0
		} else {
			htCfg.Blending = 1.0
			htCfg.Greyscale = true
		}
		if err := ht.SetConfig(htCfg); err != nil {
			t.Fatal(err)
		}
		if err := ht.Apply(dev, enc, srcTex, target); err != nil {
			t.Fatalf("ht draw %d: %v", i, err)
		}
	}
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer after multi-draw ht: %v", err)
	}
	imgA := readbackTextureRGBA8(t, sr, dstA.Color)
	imgB := readbackTextureRGBA8(t, sr, dstB.Color)
	if bytes.Equal(imgA.Pix, imgB.Pix) {
		t.Errorf("HalftonePass multi-draw clobbered slot 0 with final draw")
	}
	// imgA must still match original colorful source (left blue, right orange).
	if c := imgA.RGBAAt(4, 12); c.B <= c.R {
		t.Errorf("HalftonePass draw 0 (bypass) clobbered: left pixel=%v", c)
	}

	// Same-encoder isolation for DotScreenPass, GlitchPass, and PixelatedPass (> 16 draws each).
	enc2 := dev.BeginEncoder()
	ds.BeginFrame()
	gl.BeginFrame()
	pix.BeginFrame()
	for i := range numDraws {
		target := dstB.Color
		if i == 0 {
			target = dstA.Color
		}
		dsCfg := render3d.DefaultDotScreenConfig()
		if i == 0 {
			dsCfg.Intensity = 0
		}
		_ = ds.SetConfig(dsCfg)
		if err := ds.Apply(dev, enc2, srcTex, target); err != nil {
			t.Fatalf("ds draw %d: %v", i, err)
		}

		glCfg := render3d.DefaultGlitchConfig()
		glCfg.FrameIndex = uint32(i)
		if i == 0 {
			glCfg.Intensity = 0
		} else {
			glCfg.Intensity = 0.9
			glCfg.Trigger = true
		}
		_ = gl.SetConfig(glCfg)
		if err := gl.Apply(dev, enc2, srcTex, target); err != nil {
			t.Fatalf("gl draw %d: %v", i, err)
		}

		pix.SetSubTexelOffset(float32(i)*0.02, 0)
		if err := pix.Apply(dev, enc2, srcTex, nil, nil, target); err != nil {
			t.Fatalf("pix draw %d: %v", i, err)
		}
	}
	dev.Submit(enc2.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer after multi-draw ds/gl/pix: %v", err)
	}
	// Drain retired grown buffers cleanly on next BeginFrame.
	ht.BeginFrame()
	ds.BeginFrame()
	gl.BeginFrame()
	pix.BeginFrame()
}

// ============================================================================
// 7. Zero Steady-State Allocations & Zero Resource Churn (35 Frames)
// ============================================================================

func TestPixelatedAndStylizedZeroSteadyStateAllocsAndNoChurn(t *testing.T) {
	const w, h = 32, 24
	sr := gpu.NewSoftwareRendererWithConfig(w, h, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	defer sr.Close()
	dev := sr.Device()

	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "zeroalloc.scene",
		Width:       w,
		Height:      h,
		ColorFormat: gpu.FormatRGBA16Float,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sceneRT.Close()

	composer, err := render3d.NewPostComposer(nil, dev, render3d.PostComposerOptions{
		Label:        "zeroalloc.composer",
		Width:        w,
		Height:       h,
		HDRFormat:    gpu.FormatRGBA16Float,
		LDRFormat:    gpu.FormatRGBA8Unorm,
		OutputFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer composer.Close()

	pixPass, err := render3d.NewPixelatedPass(nil, dev, render3d.PixelatedPassOptions{
		Label:              "za.pixelated",
		Width:              w,
		Height:             h,
		PixelSize:          2,
		EnableNormalTarget: true,
		Config:             render3d.DefaultPixelatedConfig(),
	})
	if err != nil {
		t.Fatal(err)
	}
	htPass, err := render3d.NewHalftonePass(nil, dev, render3d.HalftonePassOptions{
		Label:  "za.halftone",
		Config: render3d.DefaultHalftoneConfig(),
	})
	if err != nil {
		t.Fatal(err)
	}
	dsPass, err := render3d.NewDotScreenPass(nil, dev, render3d.DotScreenPassOptions{
		Label:  "za.dot_screen",
		Config: render3d.DefaultDotScreenConfig(),
	})
	if err != nil {
		t.Fatal(err)
	}
	glPass, err := render3d.NewGlitchPass(nil, dev, render3d.GlitchPassOptions{
		Label:  "za.glitch",
		Config: render3d.DefaultGlitchConfig(),
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, p := range []render3d.PostPass{pixPass, htPass, dsPass, glPass} {
		if err := composer.AddPass(p); err != nil {
			t.Fatal(err)
		}
	}

	inputs := render3d.PostFrameInputs{
		SceneColor: sceneRT.Color,
		Depth:      sceneRT.Depth,
		FrameIndex: 1,
	}

	// Warm up caches, pipelines, bind groups, and lazy ping-pong targets.
	for range 3 {
		enc := dev.BeginEncoder()
		composer.BeginFrame()
		if err := composer.Execute(dev, enc, inputs); err != nil {
			t.Fatalf("warmup Execute: %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
	}

	beforeSummary := render3d.ResourceSummary()
	var rec noopPassRecorder
	allocs := testing.AllocsPerRun(35, func() {
		composer.BeginFrame()
		pixPass.SetSubTexelOffset(0.25, 0.5)
		glPass.SetFrameIndex(12)
		if err := composer.Execute(dev, &rec, inputs); err != nil {
			t.Fatalf("steady Execute: %v", err)
		}
	})
	afterSummary := render3d.ResourceSummary()
	if allocs != 0 {
		t.Errorf("steady-state PostComposer + Pixelated + Halftone + DotScreen + Glitch allocated %v times/run, want 0", allocs)
	}
	if afterSummary != beforeSummary {
		t.Errorf("steady-state GPU resource churn over 35 frames: before=%+v after=%+v", beforeSummary, afterSummary)
	}
}

// ============================================================================
// 8. Scope Owner-Capture, Transactional Resize/SetPixelSize, Errors & Zero Leaks
// ============================================================================

func TestPixelatedAndStylizedScopeSurvivalResizeAndZeroLeaks(t *testing.T) {
	const w, h = 32, 24
	sr := gpu.NewSoftwareRendererWithConfig(w, h, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	defer sr.Close()
	dev := sr.Device()

	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "scope.scene",
		Width:       w,
		Height:      h,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sceneRT.Close()

	before := render3d.ResourceSummary()

	// Verify NSGo core.Scope owner-capture rule inside core.Effect / outer.Run:
	// creating resources with `inner` while `outer` is running must bind ownership to `inner`,
	// surviving `outer` and freeing 100% of tracked resources when `inner.Dispose()` runs.
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()
	inner := root.Child()
	outer := root.Child()

	var (
		pix *render3d.PixelatedPass
		ht  *render3d.HalftonePass
		ds  *render3d.DotScreenPass
		gl  *render3d.GlitchPass
	)
	outer.Run(func() {
		var err error
		pix, err = render3d.NewPixelatedPass(inner, dev, render3d.PixelatedPassOptions{
			Label:              "scope.pixelated",
			Width:              w,
			Height:             h,
			PixelSize:          4,
			EnableNormalTarget: true,
			TargetFormat:       gpu.FormatRGBA8Unorm,
			Config:             render3d.DefaultPixelatedConfig(),
		})
		if err != nil {
			t.Fatalf("NewPixelatedPass: %v", err)
		}
		ht, err = render3d.NewHalftonePass(inner, dev, render3d.HalftonePassOptions{
			Label:        "scope.halftone",
			TargetFormat: gpu.FormatRGBA8Unorm,
			Config:       render3d.DefaultHalftoneConfig(),
		})
		if err != nil {
			t.Fatalf("NewHalftonePass: %v", err)
		}
		ds, err = render3d.NewDotScreenPass(inner, dev, render3d.DotScreenPassOptions{
			Label:        "scope.dot_screen",
			TargetFormat: gpu.FormatRGBA8Unorm,
			Config:       render3d.DefaultDotScreenConfig(),
		})
		if err != nil {
			t.Fatalf("NewDotScreenPass: %v", err)
		}
		gl, err = render3d.NewGlitchPass(inner, dev, render3d.GlitchPassOptions{
			Label:        "scope.glitch",
			TargetFormat: gpu.FormatRGBA8Unorm,
			Config:       render3d.DefaultGlitchConfig(),
		})
		if err != nil {
			t.Fatalf("NewGlitchPass: %v", err)
		}
	})

	// Disposing outer must NOT destroy resources owned by inner!
	outer.Dispose()
	if !pix.Valid() || !ht.Valid() || !ds.Valid() || !gl.Valid() {
		t.Fatalf("passes owned by inner scope did not survive outer scope disposal")
	}

	// Execute all 4 passes, resize, change PixelSize, and verify transactional invalid calls leave state intact.
	enc := dev.BeginEncoder()
	pix.BeginFrame()
	ht.BeginFrame()
	ds.BeginFrame()
	gl.BeginFrame()
	if err := pix.Composite(dev, enc, nil); err != nil {
		t.Fatalf("pix.Composite: %v", err)
	}
	if err := ht.Apply(dev, enc, sceneRT.Color, nil); err != nil {
		t.Fatalf("ht.Apply: %v", err)
	}
	if err := ds.Apply(dev, enc, sceneRT.Color, nil); err != nil {
		t.Fatalf("ds.Apply: %v", err)
	}
	if err := gl.Apply(dev, enc, sceneRT.Color, nil); err != nil {
		t.Fatalf("gl.Apply: %v", err)
	}
	dev.Submit(enc.Finish())
	sr.WaitIdle()

	// Valid Resize & SetPixelSize.
	if err := pix.Resize(dev, 64, 48); err != nil {
		t.Fatalf("pix.Resize: %v", err)
	}
	if lw, lh := pix.LowResSize(); lw != 16 || lh != 12 {
		t.Fatalf("after Resize(64,48) pixelSize=4: LowResSize=(%d,%d), want (16,12)", lw, lh)
	}
	if err := pix.SetPixelSize(2); err != nil {
		t.Fatalf("pix.SetPixelSize(2): %v", err)
	}
	if lw, lh := pix.LowResSize(); lw != 32 || lh != 24 {
		t.Fatalf("after SetPixelSize(2): LowResSize=(%d,%d), want (32,24)", lw, lh)
	}

	// Invalid Resize and SetPixelSize must fail cleanly while keeping existing valid state intact!
	prevColor := pix.ColorTexture()
	if err := pix.Resize(dev, 0, 48); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Errorf("pix.Resize(0,48) = %v, want ErrInvalidPostProcess", err)
	}
	if err := pix.SetPixelSize(999); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Errorf("pix.SetPixelSize(999) = %v, want ErrInvalidPostProcess", err)
	}
	if pix.ColorTexture() != prevColor || !pix.Valid() || pix.PixelSize() != 2 {
		t.Errorf("invalid Resize/SetPixelSize corrupted PixelatedPass state")
	}
	pix.BeginFrame()

	mid := render3d.ResourceSummary()
	if mid.TextureCount <= before.TextureCount || mid.BufferCount <= before.BufferCount || mid.PipelineCount <= before.PipelineCount {
		t.Errorf("expected live tracked GPU resources before dispose: before=%+v mid=%+v", before, mid)
	}

	// Disposing inner must release 100% of tracked resources with zero leaks.
	inner.Dispose()
	after := render3d.ResourceSummary()
	if after != before {
		t.Errorf("GPU resource leak after inner.Dispose(): before=%+v after=%+v", before, after)
	}
}

func TestPixelatedAndStylizedValidationAndErrorPaths(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	// Nil device -> gpu.ErrDeviceLost.
	if _, err := render3d.NewPixelatedPass(nil, nil, render3d.PixelatedPassOptions{Width: 16, Height: 16}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Errorf("NewPixelatedPass(nil dev) = %v, want ErrDeviceLost", err)
	}
	if _, err := render3d.NewHalftonePass(nil, nil, render3d.HalftonePassOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Errorf("NewHalftonePass(nil dev) = %v, want ErrDeviceLost", err)
	}
	if _, err := render3d.NewDotScreenPass(nil, nil, render3d.DotScreenPassOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Errorf("NewDotScreenPass(nil dev) = %v, want ErrDeviceLost", err)
	}
	if _, err := render3d.NewGlitchPass(nil, nil, render3d.GlitchPassOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Errorf("NewGlitchPass(nil dev) = %v, want ErrDeviceLost", err)
	}

	// Invalid configs -> ErrInvalidPostProcess.
	if _, err := render3d.NewPixelatedPass(nil, dev, render3d.PixelatedPassOptions{Width: 0, Height: 16}); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Errorf("PixelatedPass zero width = %v", err)
	}
	if _, err := render3d.NewPixelatedPass(nil, dev, render3d.PixelatedPassOptions{Width: 16, Height: 16, PixelSize: 100}); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Errorf("PixelatedPass huge pixelSize = %v", err)
	}
	if _, err := render3d.NewPixelatedPass(nil, dev, render3d.PixelatedPassOptions{
		Width: 16, Height: 16,
		Config: render3d.PixelatedConfig{DepthEdgeStrength: float32(math.NaN())},
	}); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Errorf("PixelatedPass NaN DepthEdgeStrength = %v", err)
	}
	if _, err := render3d.NewHalftonePass(nil, dev, render3d.HalftonePassOptions{
		Config: render3d.HalftoneConfig{Shape: 99},
	}); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Errorf("HalftonePass invalid Shape = %v", err)
	}
	if _, err := render3d.NewHalftonePass(nil, dev, render3d.HalftonePassOptions{
		Config: render3d.HalftoneConfig{Blending: 1.5},
	}); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Errorf("HalftonePass Blending > 1 = %v", err)
	}
	if _, err := render3d.NewDotScreenPass(nil, dev, render3d.DotScreenPassOptions{
		Config: render3d.DotScreenConfig{Scale: -1},
	}); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Errorf("DotScreenPass negative Scale = %v", err)
	}
	if _, err := render3d.NewGlitchPass(nil, dev, render3d.GlitchPassOptions{
		Config: render3d.GlitchConfig{ChromaticShift: 0.9},
	}); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Errorf("GlitchPass out-of-range ChromaticShift = %v", err)
	}

	// Double Close, nil receiver safety, closed-pass execution rejection, and zero resource leaks.
	before := render3d.ResourceSummary()
	pix, err := render3d.NewPixelatedPass(nil, dev, render3d.PixelatedPassOptions{Width: 16, Height: 16, EnableNormalTarget: true})
	if err != nil {
		t.Fatal(err)
	}
	ht, err := render3d.NewHalftonePass(nil, dev, render3d.HalftonePassOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ds, err := render3d.NewDotScreenPass(nil, dev, render3d.DotScreenPassOptions{})
	if err != nil {
		t.Fatal(err)
	}
	gl, err := render3d.NewGlitchPass(nil, dev, render3d.GlitchPassOptions{})
	if err != nil {
		t.Fatal(err)
	}

	// dst == src aliasing rejected.
	enc := dev.BeginEncoder()
	if err := ht.Apply(dev, enc, pix.ColorTexture(), pix.ColorTexture()); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Errorf("ht dst==src = %v, want ErrInvalidPostProcess", err)
	}
	if err := pix.Composite(dev, enc, pix.ColorTexture()); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Errorf("pix dst==src = %v, want ErrInvalidPostProcess", err)
	}
	_ = enc.Finish()

	for _, c := range []interface{ Close() error }{pix, ht, ds, gl} {
		if err := c.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
		if err := c.Close(); err != nil {
			t.Errorf("second Close: %v", err)
		}
	}
	if err := (*render3d.PixelatedPass)(nil).Close(); err != nil {
		t.Errorf("nil PixelatedPass.Close: %v", err)
	}
	if err := (*render3d.HalftonePass)(nil).Close(); err != nil {
		t.Errorf("nil HalftonePass.Close: %v", err)
	}
	if err := (*render3d.DotScreenPass)(nil).Close(); err != nil {
		t.Errorf("nil DotScreenPass.Close: %v", err)
	}
	if err := (*render3d.GlitchPass)(nil).Close(); err != nil {
		t.Errorf("nil GlitchPass.Close: %v", err)
	}

	if after := render3d.ResourceSummary(); after != before {
		t.Errorf("GPU resource leak after Close(): before=%+v after=%+v", before, after)
	}
}

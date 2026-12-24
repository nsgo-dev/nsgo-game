package render3d_test

import (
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
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const (
	lfTestWidth  = 160
	lfTestHeight = 120
)

func TestLensflareValidationAndShapes(t *testing.T) {
	wantNames := map[render3d.LensflareElementShape]string{
		render3d.LensflareShapeGlow:      "glow",
		render3d.LensflareShapeRing:      "ring",
		render3d.LensflareShapeHex:       "hex",
		render3d.LensflareShapeStarburst: "starburst",
	}
	for shape, want := range wantNames {
		if !shape.Valid() {
			t.Fatalf("shape %d expected Valid()", shape)
		}
		if got := shape.String(); got != want {
			t.Fatalf("shape %d String() = %q, want %q", shape, got, want)
		}
		for _, sz := range []int{8, 16, 64} {
			imgA, err := render3d.LensflareTextureImage(shape, sz)
			if err != nil {
				t.Fatalf("LensflareTextureImage(%s, %d): %v", shape, sz, err)
			}
			imgB, err := render3d.LensflareTextureImage(shape, sz)
			if err != nil {
				t.Fatalf("LensflareTextureImage(%s, %d) repeat: %v", shape, sz, err)
			}
			if len(imgA.Pix) != len(imgB.Pix) {
				t.Fatalf("procedural texture length mismatch for %s (%d)", shape, sz)
			}
			for i := range imgA.Pix {
				if imgA.Pix[i] != imgB.Pix[i] {
					t.Fatalf("procedural texture %s (%d) not deterministic at byte %d", shape, sz, i)
				}
			}
			var maxInterior uint8
			for y := 0; y < sz; y++ {
				for x := 0; x < sz; x++ {
					v := imgA.NRGBAAt(x, y).R
					if v > maxInterior {
						maxInterior = v
					}
				}
			}
			minPeak := uint8(50)
			if sz >= 32 {
				minPeak = 150
			}
			if maxInterior < minPeak {
				t.Fatalf("procedural texture %s (%d) peak intensity %d too dim (want >= %d)", shape, sz, maxInterior, minPeak)
			}
			// Corners and edge midpoints must reach exact 0 so quads never display square seams even at small sizes.
			mid := sz / 2
			borderPts := [][2]int{
				{0, 0}, {sz - 1, 0}, {0, sz - 1}, {sz - 1, sz - 1},
				{mid, 0}, {mid, sz - 1}, {0, mid}, {sz - 1, mid},
			}
			for _, pt := range borderPts {
				if got := imgA.NRGBAAt(pt[0], pt[1]).R; got != 0 {
					t.Fatalf("procedural texture %s (%d) border pixel %v = %d, want 0", shape, sz, pt, got)
				}
			}
		}
	}

	if invalid := render3d.LensflareElementShape(99); invalid.Valid() || invalid.String() != "unknown" {
		t.Fatalf("unexpected invalid shape behavior: valid=%v str=%q", invalid.Valid(), invalid.String())
	}
	if _, err := render3d.LensflareTextureImage(render3d.LensflareElementShape(99), 64); !errors.Is(err, render3d.ErrInvalidLensflare) {
		t.Fatalf("expected ErrInvalidLensflare for invalid shape, got %v", err)
	}
	if _, err := render3d.LensflareTextureImage(render3d.LensflareShapeGlow, 0); !errors.Is(err, render3d.ErrInvalidLensflare) {
		t.Fatalf("expected ErrInvalidLensflare for zero size, got %v", err)
	}

	pt := render3d.NewPointLensflare(math3d.Vec3{X: 1, Y: 2, Z: -5}, math3d.Vec3{X: 1, Y: 0.9, Z: 0.8})
	if err := pt.Validate(); err != nil {
		t.Fatalf("NewPointLensflare.Validate(): %v", err)
	}
	if len(pt.Elements) == 0 {
		t.Fatalf("NewPointLensflare should populate default elements")
	}

	sun := render3d.NewSunLensflare(math3d.Vec3{X: 0.3, Y: 0.5, Z: -1}, math3d.Vec3{X: 1, Y: 1, Z: 1})
	if err := sun.Validate(); err != nil {
		t.Fatalf("NewSunLensflare.Validate(): %v", err)
	}

	badFlares := []render3d.Lensflare{
		{Position: math3d.Vec3{X: float32(math.NaN())}, Intensity: 1},
		{Directional: true, Direction: math3d.Vec3{}, Intensity: 1},
		{Directional: true, Direction: math3d.Vec3{X: 1e25, Y: 0, Z: 0}, Intensity: 1},
		{Color: math3d.Vec3{X: -0.1, Y: 1, Z: 1}, Intensity: 1},
		{Intensity: float32(math.Inf(1))},
		{DepthBias: -0.01, Intensity: 1},
		{Intensity: 1, Elements: []render3d.LensflareElement{{Shape: render3d.LensflareElementShape(77)}}},
		{Intensity: 1, Elements: []render3d.LensflareElement{{Distance: float32(math.NaN())}}},
	}
	for i, bf := range badFlares {
		if err := bf.Validate(); !errors.Is(err, render3d.ErrInvalidLensflare) {
			t.Fatalf("badFlares[%d] expected ErrInvalidLensflare, got %v", i, err)
		}
	}

	// Reject negative or non-finite ViewportWidth/ViewportHeight in NewLensflarePass (0 remains default).
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	badOpts := []render3d.LensflarePassOptions{
		{ViewportWidth: -1},
		{ViewportHeight: -10},
		{ViewportWidth: float32(math.NaN())},
		{ViewportHeight: float32(math.Inf(1))},
	}
	for i, opt := range badOpts {
		if p, err := render3d.NewLensflarePass(nil, sr.Device(), opt); !errors.Is(err, render3d.ErrInvalidLensflare) {
			if p != nil {
				_ = p.Close()
			}
			t.Fatalf("badOpts[%d] = %v, want ErrInvalidLensflare", i, err)
		}
	}
}

func TestProjectLensflarePointAndSun(t *testing.T) {
	aspect := float32(lfTestWidth) / float32(lfTestHeight)
	for _, revZ := range []bool{false, true} {
		name := "standard_z"
		proj := scene3d.PerspectiveProjection(math3d.DegToRad(50), aspect, 0.5, 100)
		if revZ {
			name = "reversed_z"
			proj = scene3d.PerspectiveReversedProjection(math3d.DegToRad(50), aspect, 0.5, 100)
		}
		t.Run(name, func(t *testing.T) {
			cam := scene3d.Camera{Pos: math3d.Vec3{Z: 5}, Projection: proj}
			cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
			vp := cam.ViewProj()

			// Off-center point light in front of camera.
			ptPos := math3d.Vec3{X: 1.5, Y: 0.9, Z: -3.0}
			ptFlare := render3d.NewPointLensflare(ptPos, math3d.Vec3{X: 1, Y: 1, Z: 1})
			p := render3d.ProjectLensflare(ptFlare, vp, lfTestWidth, lfTestHeight, revZ)
			if !p.Visible {
				t.Fatalf("expected point flare visible")
			}
			if !(p.NDC.X > 0) || !(p.NDC.Y > 0) {
				t.Fatalf("expected upper-right NDC (+X,+Y), got %+v", p.NDC)
			}
			if !(p.Depth > 0) || !(p.Depth < 1) {
				t.Fatalf("expected interior depth in (0,1), got %v", p.Depth)
			}
			// Verify ghosts at Distance = -0.5, 0, 0.5, 1.0, 1.5, 2.0 lie strictly on the light-to-center line.
			for _, dist := range []float32{-0.5, 0, 0.5, 1.0, 1.5, 2.0} {
				eNDC := render3d.LensflareElementNDC(p.NDC, dist)
				wantX := p.NDC.X * (1 - dist)
				wantY := p.NDC.Y * (1 - dist)
				if !(math.Abs(float64(eNDC.X-wantX)) <= 1e-6) || !(math.Abs(float64(eNDC.Y-wantY)) <= 1e-6) {
					t.Fatalf("distance=%v: got NDC %+v, want (%v, %v)", dist, eNDC, wantX, wantY)
				}
				// 2D cross product with lightNDC must be 0 (strictly collinear through origin).
				cross := eNDC.X*p.NDC.Y - eNDC.Y*p.NDC.X
				if !(math.Abs(float64(cross)) <= 1e-6) {
					t.Fatalf("distance=%v: element %+v not collinear with light %+v (cross=%v)", dist, eNDC, p.NDC, cross)
				}
			}
			centerPx := render3d.LensflareElementScreen(p.NDC, 1.0, lfTestWidth, lfTestHeight)
			if !(math.Abs(float64(centerPx.X-lfTestWidth*0.5)) <= 1e-4) || !(math.Abs(float64(centerPx.Y-lfTestHeight*0.5)) <= 1e-4) {
				t.Fatalf("Distance=1.0 screen pos = %+v, want exact viewport center", centerPx)
			}

			// Directional sun must project identically regardless of camera world translation.
			sunDir := math3d.Vec3{X: 0.25, Y: 0.18, Z: -1.0}
			sunFlare := render3d.NewSunLensflare(sunDir, math3d.Vec3{X: 1, Y: 1, Z: 1})
			sp1 := render3d.ProjectLensflare(sunFlare, vp, lfTestWidth, lfTestHeight, revZ)
			if !sp1.Visible {
				t.Fatalf("expected directional sun visible")
			}
			wantSunDepth := float32(1)
			if revZ {
				wantSunDepth = 0
			}
			if sp1.Depth != wantSunDepth {
				t.Fatalf("sun depth = %v, want %v", sp1.Depth, wantSunDepth)
			}

			farCam := scene3d.Camera{Pos: math3d.Vec3{X: 50000, Y: -20000, Z: 90000}, Projection: proj}
			farCam.LookAt(farCam.Pos.Add(math3d.Vec3{Z: -1}), math3d.Vec3Up())
			sp2 := render3d.ProjectLensflare(sunFlare, farCam.ViewProj(), lfTestWidth, lfTestHeight, revZ)
			if !sp2.Visible {
				t.Fatalf("expected directional sun visible at large world offset")
			}
			if !(math.Abs(float64(sp1.NDC.X-sp2.NDC.X)) <= 1e-5) || !(math.Abs(float64(sp1.NDC.Y-sp2.NDC.Y)) <= 1e-5) {
				t.Fatalf("directional sun NDC drifted with camera translation: %+v vs %+v", sp1.NDC, sp2.NDC)
			}

			// Behind-camera flares must be culled (clip.W <= 0).
			behindPt := render3d.NewPointLensflare(math3d.Vec3{Z: 15}, math3d.Vec3{X: 1, Y: 1, Z: 1})
			if render3d.ProjectLensflare(behindPt, vp, lfTestWidth, lfTestHeight, revZ).Visible {
				t.Fatalf("expected behind-camera point flare to be culled")
			}
			behindSun := render3d.NewSunLensflare(math3d.Vec3{Z: 1}, math3d.Vec3{X: 1, Y: 1, Z: 1})
			if render3d.ProjectLensflare(behindSun, vp, lfTestWidth, lfTestHeight, revZ).Visible {
				t.Fatalf("expected behind-camera directional sun flare to be culled")
			}

			// Non-finite inputs must never panic or report visible.
			nanFlare := render3d.NewPointLensflare(math3d.Vec3{X: float32(math.NaN()), Z: -3}, math3d.Vec3{X: 1, Y: 1, Z: 1})
			if render3d.ProjectLensflare(nanFlare, vp, lfTestWidth, lfTestHeight, revZ).Visible {
				t.Fatalf("expected NaN flare culled")
			}
			if render3d.ProjectLensflare(ptFlare, vp, 0, lfTestHeight, revZ).Visible {
				t.Fatalf("expected zero-width viewport culled")
			}
		})
	}
}

func TestProjectLensflareEdgeFade(t *testing.T) {
	vp := math3d.Mat4Identity()
	// Identity viewProj maps (x, y, 0.5) directly to NDC (x, y), depth 0.5.
	center := render3d.ProjectLensflare(render3d.Lensflare{Position: math3d.Vec3{X: 0.2, Y: 0.1, Z: 0.5}, EdgeFade: 0.2}, vp, 100, 100, false)
	nearEdge := render3d.ProjectLensflare(render3d.Lensflare{Position: math3d.Vec3{X: 0.90, Y: 0.0, Z: 0.5}, EdgeFade: 0.2}, vp, 100, 100, false)
	closerEdge := render3d.ProjectLensflare(render3d.Lensflare{Position: math3d.Vec3{X: 0.96, Y: 0.0, Z: 0.5}, EdgeFade: 0.2}, vp, 100, 100, false)
	outside := render3d.ProjectLensflare(render3d.Lensflare{Position: math3d.Vec3{X: 1.05, Y: 0.0, Z: 0.5}, EdgeFade: 0.2}, vp, 100, 100, false)

	if !center.Visible || center.EdgeFade != 1 {
		t.Fatalf("center fade = %v (vis=%v), want 1", center.EdgeFade, center.Visible)
	}
	if !nearEdge.Visible || !(nearEdge.EdgeFade > 0) || !(nearEdge.EdgeFade < 1) {
		t.Fatalf("nearEdge fade = %v (vis=%v), want strictly in (0, 1)", nearEdge.EdgeFade, nearEdge.Visible)
	}
	if !closerEdge.Visible || !(closerEdge.EdgeFade < nearEdge.EdgeFade) || !(closerEdge.EdgeFade > 0) {
		t.Fatalf("closerEdge fade = %v should be in (0, %v)", closerEdge.EdgeFade, nearEdge.EdgeFade)
	}
	if outside.Visible {
		t.Fatalf("outside viewport flare should be culled")
	}

	// Negative EdgeFade disables margin fading inside [-1, 1].
	noFade := render3d.ProjectLensflare(render3d.Lensflare{Position: math3d.Vec3{X: 0.98, Y: 0.0, Z: 0.5}, EdgeFade: -1}, vp, 100, 100, false)
	if !noFade.Visible || noFade.EdgeFade != 1 {
		t.Fatalf("negative EdgeFade should keep full brightness inside viewport: %+v", noFade)
	}
}

func newLensflareScenePipeline(t *testing.T, dev *gpu.Device, colorFmt, depthFmt gpu.TextureFormat, revZ bool) *post3dScenePipeline {
	t.Helper()
	cam, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	mod, err := gpu.CompileWGSL(post3dSceneWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL: %v", err)
	}
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:    "lensflare.test.scene",
		Vertex:   gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment: gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:  []*gpu.BindGroupLayout{render3d.CameraGroup: cam.Layout()},
		VertexBuffers: []gpu.VertexBufferLayout{{
			Stride: 10 * 4,
			Attributes: []gpu.VertexAttribute{
				{Location: 0, Offset: 0, Format: gpu.VertexFloat32x3},
				{Location: 1, Offset: 3 * 4, Format: gpu.VertexFloat32x3},
				{Location: 2, Offset: 6 * 4, Format: gpu.VertexFloat32x4},
			},
		}},
		Primitive:    gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
		DepthStencil: render3d.DepthStencilState(depthFmt, true, revZ),
		Targets:      []gpu.ColorTargetState{{Format: colorFmt, WriteMask: gpu.ColorWriteAll}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline scene: %v", err)
	}
	return &post3dScenePipeline{cam: cam, pipe: pipe}
}

func readbackRenderTexture(t *testing.T, dev *gpu.Device, rt *render3d.RenderTexture) *image.NRGBA {
	t.Helper()
	img, err := rt.ReadPixels(dev)
	if err != nil {
		t.Fatalf("rt.ReadPixels: %v", err)
	}
	return img
}

func samplePatchMeanLuma(img *image.NRGBA, cx, cy, half int) float64 {
	b := img.Bounds()
	x0 := max(b.Min.X, cx-half)
	x1 := min(b.Max.X, cx+half+1)
	y0 := max(b.Min.Y, cy-half)
	y1 := min(b.Max.Y, cy+half+1)
	var sum float64
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.NRGBAAt(x, y)
			sum += (0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)) / 255.0
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

func TestLensflareGPUOcclusionFadeStandardAndReversedZ(t *testing.T) {
	for _, revZ := range []bool{false, true} {
		name := "standard_z"
		if revZ {
			name = "reversed_z"
		}
		t.Run(name, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(lfTestWidth, lfTestHeight, gpu.FormatDepth32Float)
			defer sr.Close()
			dev := sr.Device()

			rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
				Label:       "lf.scene." + name,
				Width:       lfTestWidth,
				Height:      lfTestHeight,
				ColorFormat: gpu.FormatRGBA8Unorm,
				DepthFormat: gpu.FormatDepth32Float,
			})
			if err != nil {
				t.Fatalf("NewRenderTexture: %v", err)
			}
			defer func() { _ = rt.Close() }()

			sp := newLensflareScenePipeline(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float, revZ)
			defer func() {
				_ = sp.pipe.Close()
				_ = sp.cam.Close()
			}()

			lfPass, err := render3d.NewLensflarePass(nil, dev, render3d.LensflarePassOptions{
				Label:          "lf.pass." + name,
				ColorFormat:    gpu.FormatRGBA8Unorm,
				ReversedZ:      revZ,
				ViewportWidth:  lfTestWidth,
				ViewportHeight: lfTestHeight,
			})
			if err != nil {
				t.Fatalf("NewLensflarePass: %v", err)
			}
			defer func() { _ = lfPass.Close() }()

			aspect := float32(lfTestWidth) / float32(lfTestHeight)
			proj := scene3d.PerspectiveProjection(math3d.DegToRad(50), aspect, 0.5, 50)
			if revZ {
				proj = scene3d.PerspectiveReversedProjection(math3d.DegToRad(50), aspect, 0.5, 50)
			}
			cam := scene3d.Camera{Pos: math3d.Vec3{Z: 0}, Projection: proj}
			cam.LookAt(math3d.Vec3{Z: -1}, math3d.Vec3Up())
			sp.cam.WriteCamera(&cam)

			// Point light in upper-right quadrant at z = -5.
			lightPos := math3d.Vec3{X: 1.2, Y: 0.7, Z: -5.0}
			flare := render3d.NewPointLensflare(
				lightPos,
				math3d.Vec3{X: 1, Y: 1, Z: 1},
				render3d.LensflareElement{Shape: render3d.LensflareShapeGlow, Size: 28, Distance: 0.0, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}},
				render3d.LensflareElement{Shape: render3d.LensflareShapeHex, Size: 26, Distance: 1.0, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}},
				render3d.LensflareElement{Shape: render3d.LensflareShapeGlow, Size: 24, Distance: 1.5, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}},
			)
			flare.ApertureRadius = 12

			projected := render3d.ProjectLensflare(flare, cam.ViewProj(), lfTestWidth, lfTestHeight, revZ)
			if !projected.Visible {
				t.Fatalf("test light not visible")
			}
			srcX, srcY := int(math.Round(float64(projected.Screen.X))), int(math.Round(float64(projected.Screen.Y)))
			ctrPx := render3d.LensflareElementScreen(projected.NDC, 1.0, lfTestWidth, lfTestHeight)
			ctrX, ctrY := int(math.Round(float64(ctrPx.X))), int(math.Round(float64(ctrPx.Y)))
			oppPx := render3d.LensflareElementScreen(projected.NDC, 1.5, lfTestWidth, lfTestHeight)
			oppX, oppY := int(math.Round(float64(oppPx.X))), int(math.Round(float64(oppPx.Y)))

			renderCase := func(occluderVerts []float32) *image.NRGBA {
				lfPass.BeginFrame()
				var vb *gpu.Buffer
				var vertCount uint32
				if len(occluderVerts) > 0 {
					var berr error
					vb, berr = dev.CreateBuffer(nil, gpu.BufferDesc{
						Label: "lf.occluder",
						Usage: gpu.UsageVertex,
						Data:  post3dPackFloats(occluderVerts),
					})
					if berr != nil {
						t.Fatalf("CreateBuffer occluder: %v", berr)
					}
					defer func() { _ = vb.Close() }()
					vertCount = uint32(len(occluderVerts) / 10)
				}
				enc := dev.BeginEncoder()
				scenePass := enc.BeginRenderPass(rt.PassDesc("scene", core.RGB(0x000000), render3d.ClearDepth(revZ)))
				if vb != nil {
					sp.draw(scenePass, vb, vertCount)
				}
				scenePass.End()

				if err := lfPass.Encode(enc, rt.ColorTexture(), rt.DepthTexture(), &cam, flare); err != nil {
					t.Fatalf("LensflarePass.Encode: %v", err)
				}
				dev.Submit(enc.Finish())
				return readbackRenderTexture(t, dev, rt)
			}

			// 1. Unoccluded: source, center ghost (Distance=1.0), and opposite ghost (Distance=1.5) all render brightly.
			imgFull := renderCase(nil)
			fullSrc := samplePatchMeanLuma(imgFull, srcX, srcY, 3)
			fullCtr := samplePatchMeanLuma(imgFull, ctrX, ctrY, 3)
			fullOpp := samplePatchMeanLuma(imgFull, oppX, oppY, 3)
			if !(fullSrc >= 0.25) || !(fullCtr >= 0.25) || !(fullOpp >= 0.25) {
				t.Fatalf("unoccluded flare too dim: src=%.3f ctr=%.3f opp=%.3f", fullSrc, fullCtr, fullOpp)
			}

			// 2. Partially occluded: dark opaque quad at z=-3 whose right edge passes right through the light ray
			//    (at z=-3, light ray is at x = 1.2 * 3/5 = 0.72, y = 0.7 * 3/5 = 0.42), covering the left half of the aperture!
			occZ := float32(-3.0)
			rayX := lightPos.X * (occZ / lightPos.Z)
			rayY := lightPos.Y * (occZ / lightPos.Z)
			var halfVerts []float32
			halfVerts = post3dAppendQuad(halfVerts,
				math3d.Vec3{X: rayX - 2.0, Y: rayY - 1.5, Z: occZ},
				math3d.Vec3{X: rayX, Y: rayY - 1.5, Z: occZ},
				math3d.Vec3{X: rayX, Y: rayY + 1.5, Z: occZ},
				math3d.Vec3{X: rayX - 2.0, Y: rayY + 1.5, Z: occZ},
				math3d.Vec3{Z: 1}, [3]float32{0, 0, 0}, 1.0,
			)
			imgPartial := renderCase(halfVerts)
			partSrc := samplePatchMeanLuma(imgPartial, srcX, srcY, 3)
			partCtr := samplePatchMeanLuma(imgPartial, ctrX, ctrY, 3)
			if !(partSrc > 0.08*fullSrc && partSrc < 0.85*fullSrc) {
				t.Fatalf("expected smooth partial occlusion at source: partial=%.3f full=%.3f", partSrc, fullSrc)
			}
			if !(partCtr > 0.08*fullCtr && partCtr < 0.85*fullCtr) {
				t.Fatalf("expected smooth partial occlusion at center ghost: partial=%.3f full=%.3f", partCtr, fullCtr)
			}

			// 3. Fully occluded: wide dark quad in front of light covering entire aperture.
			var fullOccVerts []float32
			fullOccVerts = post3dAppendQuad(fullOccVerts,
				math3d.Vec3{X: rayX - 2.0, Y: rayY - 2.0, Z: occZ},
				math3d.Vec3{X: rayX + 2.0, Y: rayY - 2.0, Z: occZ},
				math3d.Vec3{X: rayX + 2.0, Y: rayY + 2.0, Z: occZ},
				math3d.Vec3{X: rayX - 2.0, Y: rayY + 2.0, Z: occZ},
				math3d.Vec3{Z: 1}, [3]float32{0, 0, 0}, 1.0,
			)
			imgBlocked := renderCase(fullOccVerts)
			blkSrc := samplePatchMeanLuma(imgBlocked, srcX, srcY, 3)
			blkCtr := samplePatchMeanLuma(imgBlocked, ctrX, ctrY, 3)
			blkOpp := samplePatchMeanLuma(imgBlocked, oppX, oppY, 3)
			if !(blkSrc <= 0.01) || !(blkCtr <= 0.01) || !(blkOpp <= 0.01) {
				t.Fatalf("fully occluded flare should fade to 0: src=%.4f ctr=%.4f opp=%.4f", blkSrc, blkCtr, blkOpp)
			}

			// 4. Occluder BEHIND the point light (z = -9, behind light at z = -5): flare must stay fully visible.
			backZ := float32(-9.0)
			backX := lightPos.X * (backZ / lightPos.Z)
			backY := lightPos.Y * (backZ / lightPos.Z)
			var behindVerts []float32
			behindVerts = post3dAppendQuad(behindVerts,
				math3d.Vec3{X: backX - 4.0, Y: backY - 4.0, Z: backZ},
				math3d.Vec3{X: backX + 4.0, Y: backY - 4.0, Z: backZ},
				math3d.Vec3{X: backX + 4.0, Y: backY + 4.0, Z: backZ},
				math3d.Vec3{X: backX - 4.0, Y: backY + 4.0, Z: backZ},
				math3d.Vec3{Z: 1}, [3]float32{0, 0, 0}, 1.0,
			)
			imgBehind := renderCase(behindVerts)
			behSrc := samplePatchMeanLuma(imgBehind, srcX, srcY, 3)
			behCtr := samplePatchMeanLuma(imgBehind, ctrX, ctrY, 3)
			if !(behSrc >= 0.95*fullSrc) || !(behCtr >= 0.95*fullCtr) {
				t.Fatalf("background geometry behind point light falsely occluded flare: behind=(%.3f, %.3f) full=(%.3f, %.3f)", behSrc, behCtr, fullSrc, fullCtr)
			}
		})
	}
}

func TestLensflareGPUDirectionalSunOcclusion(t *testing.T) {
	for _, revZ := range []bool{false, true} {
		name := "standard_z"
		if revZ {
			name = "reversed_z"
		}
		t.Run(name, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(lfTestWidth, lfTestHeight, gpu.FormatDepth32Float)
			defer sr.Close()
			dev := sr.Device()

			rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
				Label:       "lf.sun." + name,
				Width:       lfTestWidth,
				Height:      lfTestHeight,
				ColorFormat: gpu.FormatRGBA8Unorm,
				DepthFormat: gpu.FormatDepth32Float,
			})
			if err != nil {
				t.Fatalf("NewRenderTexture: %v", err)
			}
			defer func() { _ = rt.Close() }()

			sp := newLensflareScenePipeline(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float, revZ)
			defer func() {
				_ = sp.pipe.Close()
				_ = sp.cam.Close()
			}()

			lfPass, err := render3d.NewLensflarePass(nil, dev, render3d.LensflarePassOptions{
				Label:          "lf.sun.pass." + name,
				ColorFormat:    gpu.FormatRGBA8Unorm,
				ReversedZ:      revZ,
				ViewportWidth:  lfTestWidth,
				ViewportHeight: lfTestHeight,
			})
			if err != nil {
				t.Fatalf("NewLensflarePass: %v", err)
			}
			defer func() { _ = lfPass.Close() }()

			aspect := float32(lfTestWidth) / float32(lfTestHeight)
			proj := scene3d.PerspectiveProjection(math3d.DegToRad(50), aspect, 0.5, 100)
			if revZ {
				proj = scene3d.PerspectiveReversedProjection(math3d.DegToRad(50), aspect, 0.5, 100)
			}
			cam := scene3d.Camera{Pos: math3d.Vec3Zero(), Projection: proj}
			cam.LookAt(math3d.Vec3{Z: -1}, math3d.Vec3Up())
			sp.cam.WriteCamera(&cam)

			sunDir := math3d.Vec3{X: 0.25, Y: 0.15, Z: -1.0}
			sun := render3d.NewSunLensflare(
				sunDir,
				math3d.Vec3{X: 1, Y: 0.95, Z: 0.85},
				render3d.LensflareElement{Shape: render3d.LensflareShapeStarburst, Size: 30, Distance: 0.0},
				render3d.LensflareElement{Shape: render3d.LensflareShapeGlow, Size: 24, Distance: 1.0},
			)
			sun.ApertureRadius = 8

			renderSun := func(withOccluder bool) *image.NRGBA {
				lfPass.BeginFrame()
				enc := dev.BeginEncoder()
				scenePass := enc.BeginRenderPass(rt.PassDesc("sun.scene", core.RGB(0x000000), render3d.ClearDepth(revZ)))
				if withOccluder {
					// Far wall at z = -25 covering the entire screen: any written depth must occlude the infinite sun.
					var verts []float32
					verts = post3dAppendQuad(verts,
						math3d.Vec3{X: -30, Y: -30, Z: -25},
						math3d.Vec3{X: 30, Y: -30, Z: -25},
						math3d.Vec3{X: 30, Y: 30, Z: -25},
						math3d.Vec3{X: -30, Y: 30, Z: -25},
						math3d.Vec3{Z: 1}, [3]float32{0, 0, 0}, 1.0,
					)
					vb, berr := dev.CreateBuffer(nil, gpu.BufferDesc{Label: "sun.occ", Usage: gpu.UsageVertex, Data: post3dPackFloats(verts)})
					if berr != nil {
						t.Fatalf("CreateBuffer: %v", berr)
					}
					defer func() { _ = vb.Close() }()
					sp.draw(scenePass, vb, uint32(len(verts)/10))
				}
				scenePass.End()
				if err := lfPass.Encode(enc, rt.ColorTexture(), rt.DepthTexture(), &cam, sun); err != nil {
					t.Fatalf("Encode sun: %v", err)
				}
				dev.Submit(enc.Finish())
				return readbackRenderTexture(t, dev, rt)
			}

			clearImg := renderSun(false)
			ctrClear := samplePatchMeanLuma(clearImg, lfTestWidth/2, lfTestHeight/2, 3)
			if !(ctrClear >= 0.25) {
				t.Fatalf("unoccluded directional sun ghost too dim: %.3f", ctrClear)
			}

			occImg := renderSun(true)
			ctrOcc := samplePatchMeanLuma(occImg, lfTestWidth/2, lfTestHeight/2, 3)
			if !(ctrOcc <= 0.01) {
				t.Fatalf("occluded directional sun ghost should fade to 0, got %.4f", ctrOcc)
			}
		})
	}
}

func TestLensflareGPUMultiFlareCustomTextureAndLifecycle(t *testing.T) {
	baseTexBytes, baseBufBytes := render3d.ResourceTotals()

	sr := gpu.NewSoftwareRenderer(lfTestWidth, lfTestHeight, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	var cx *core.Scope

	rt, err := render3d.NewRenderTexture(cx, dev, render3d.RenderTextureDesc{
		Label:       "lf.multi",
		Width:       lfTestWidth,
		Height:      lfTestHeight,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture: %v", err)
	}

	// Custom green circular sprite texture.
	customImg := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			dx := (float64(x) + 0.5 - 16.0) / 16.0
			dy := (float64(y) + 0.5 - 16.0) / 16.0
			if dx*dx+dy*dy < 0.8*0.8 {
				customImg.SetNRGBA(x, y, color.NRGBA{R: 0, G: 255, B: 0, A: 255})
			}
		}
	}
	customTex, err := render3d.UploadTexture(cx, dev, customImg, render3d.TextureUpload{Label: "lf.custom"})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}

	lfPass, err := render3d.NewLensflarePass(cx, dev, render3d.LensflarePassOptions{
		Label:          "lf.multi.pass",
		ColorFormat:    gpu.FormatRGBA8Unorm,
		ViewportWidth:  lfTestWidth,
		ViewportHeight: lfTestHeight,
	})
	if err != nil {
		t.Fatalf("NewLensflarePass: %v", err)
	}
	if !lfPass.Valid() {
		t.Fatalf("expected Valid() immediately after creation")
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(50), float32(lfTestWidth)/float32(lfTestHeight), 0.5, 50)
	cam.LookAt(math3d.Vec3{Z: -1}, math3d.Vec3Up())

	// Draw two distinct flares (red on left, blue on right) + a custom green texture at center
	// in the SAME encoder with nil depthTex to prove dynamic-offset isolation and nil-depth fallback.
	leftPos := math3d.Vec3{X: -1.4, Y: 0, Z: -5}
	rightPos := math3d.Vec3{X: 1.4, Y: 0, Z: -5}
	redFlare := render3d.NewPointLensflare(
		leftPos,
		math3d.Vec3{X: 1, Y: 0, Z: 0},
		render3d.LensflareElement{Shape: render3d.LensflareShapeGlow, Size: 24, Distance: 0},
		render3d.LensflareElement{Texture: customTex, Size: 20, Distance: 1.0, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}},
	)
	// Override redFlare's tint so custom green element keeps green: put custom green on a white flare at center.
	redFlare.Elements = redFlare.Elements[:1]
	blueFlare := render3d.NewPointLensflare(
		rightPos,
		math3d.Vec3{X: 0, Y: 0, Z: 1},
		render3d.LensflareElement{Shape: render3d.LensflareShapeRing, Size: 24, Distance: 0},
		render3d.LensflareElement{Texture: customTex, Size: 22, Distance: 1.0, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}},
	)
	blueFlare.Color = math3d.Vec3{X: 1, Y: 1, Z: 1}
	blueFlare.Elements[0].Color = math3d.Vec3{X: 0, Y: 0, Z: 1}

	lfPass.BeginFrame()
	enc := dev.BeginEncoder()
	clearPass := rt.BeginPass(enc, core.RGB(0x000000))
	clearPass.End()
	if err := lfPass.Encode(enc, rt.ColorTexture(), nil, cam, redFlare, blueFlare); err != nil {
		t.Fatalf("Encode multi-flare nil depth: %v", err)
	}
	dev.Submit(enc.Finish())

	img := readbackRenderTexture(t, dev, rt)
	leftProj := render3d.ProjectLensflare(redFlare, cam.ViewProj(), lfTestWidth, lfTestHeight, false)
	rightProj := render3d.ProjectLensflare(blueFlare, cam.ViewProj(), lfTestWidth, lfTestHeight, false)
	lx, ly := int(math.Round(float64(leftProj.Screen.X))), int(math.Round(float64(leftProj.Screen.Y)))
	rx, ry := int(math.Round(float64(rightProj.Screen.X))), int(math.Round(float64(rightProj.Screen.Y)))

	leftPix := img.NRGBAAt(lx, ly)
	if leftPix.R < 150 || leftPix.B > 10 {
		t.Fatalf("left red flare corrupted (uniform clobbering?): %+v", leftPix)
	}
	// Ring element has peak at radius ~0.72 * halfSize (~8 px from center).
	var maxBlue uint8
	for dy := -12; dy <= 12; dy++ {
		for dx := -12; dx <= 12; dx++ {
			c := img.NRGBAAt(rx+dx, ry+dy)
			if c.B > maxBlue {
				maxBlue = c.B
			}
		}
	}
	if maxBlue < 150 {
		t.Fatalf("right blue ring flare too dim (maxB=%d)", maxBlue)
	}
	ctrPix := img.NRGBAAt(lfTestWidth/2, lfTestHeight/2)
	if ctrPix.G < 180 || ctrPix.R > 10 || ctrPix.B > 10 {
		t.Fatalf("custom green texture ghost at center unexpected color: %+v", ctrPix)
	}

	// Exercise dynamic uniform buffer growth (>128 element draws in a single frame).
	lfPass.BeginFrame()
	manyElems := make([]render3d.LensflareElement, 140)
	for i := range manyElems {
		manyElems[i] = render3d.LensflareElement{
			Shape:          render3d.LensflareElementShape(i % 4),
			Size:           10,
			Distance:       float32(i) * 0.01,
			RotateToCenter: i%2 == 0,
		}
	}
	growFlare := render3d.NewPointLensflare(leftPos, math3d.Vec3{X: 0.01, Y: 0.01, Z: 0.01}, manyElems...)
	enc2 := dev.BeginEncoder()
	if err := lfPass.Encode(enc2, rt.ColorTexture(), rt.DepthTexture(), cam, growFlare); err != nil {
		t.Fatalf("Encode >128 elements (uniform buffer growth): %v", err)
	}
	dev.Submit(enc2.Finish())
	// Next BeginFrame flushes retired growth buffer.
	lfPass.BeginFrame()

	// Verify render3d.Resources() reports lensflare allocations while open.
	foundTex, foundBuf := false, false
	for _, res := range render3d.Resources() {
		if res.Owner == "lensflare" {
			if res.Kind == render3d.GPUResourceTexture {
				foundTex = true
			}
			if res.Kind == render3d.GPUResourceBuffer {
				foundBuf = true
			}
		}
	}
	if !foundTex || !foundBuf {
		t.Fatalf("expected lensflare texture and buffer entries in render3d.Resources() (tex=%v buf=%v)", foundTex, foundBuf)
	}

	// Idempotent Close() + post-Close() safety + zero resource leak.
	if err := lfPass.Close(); err != nil {
		t.Fatalf("LensflarePass.Close: %v", err)
	}
	if err := lfPass.Close(); err != nil {
		t.Fatalf("second LensflarePass.Close: %v", err)
	}
	if lfPass.Valid() {
		t.Fatalf("expected Valid() == false after Close()")
	}
	// Post-Close calls must be safe no-ops.
	lfPass.BeginFrame()
	lfPass.SetViewport(100, 100)
	lfPass.SetReversedZ(true)
	enc3 := dev.BeginEncoder()
	if err := lfPass.Encode(enc3, rt.ColorTexture(), rt.DepthTexture(), cam, redFlare); err != nil {
		t.Fatalf("post-Close Encode returned unexpected error: %v", err)
	}
	dev.Submit(enc3.Finish())

	_ = customTex.Close()
	_ = rt.Close()

	afterTexBytes, afterBufBytes := render3d.ResourceTotals()
	if afterTexBytes != baseTexBytes || afterBufBytes != baseBufBytes {
		t.Fatalf("GPU resource leak after Close: tex %d->%d, buf %d->%d", baseTexBytes, afterTexBytes, baseBufBytes, afterBufBytes)
	}
}

func TestLensflareScopeDisposalAndResize(t *testing.T) {
	baseTexBytes, baseBufBytes := render3d.ResourceTotals()

	var (
		rt     *render3d.RenderTexture
		lfPass *render3d.LensflarePass
		show   *core.Signal[bool]
		device *gpu.Device
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		show = core.NewSignal(cx, true)
		return core.Show{When: show.Get, Then: func(cx *core.Scope) core.Node {
			return gpu.View(cx, gpu.ViewProps{
				Style: core.Style{Width: core.Pt(16), Height: core.Pt(16)},
				OnReady: func(dev *gpu.Device) {
					var err error
					device = dev
					rt, err = render3d.NewRenderTexture(cx, dev, render3d.RenderTextureDesc{
						Width:       32,
						Height:      32,
						ColorFormat: gpu.FormatRGBA8Unorm,
						DepthFormat: gpu.FormatDepth32Float,
					})
					if err != nil {
						t.Fatalf("NewRenderTexture: %v", err)
					}
					lfPass, err = render3d.NewLensflarePass(cx, dev, render3d.LensflarePassOptions{
						Label:       "lf.scoped",
						ColorFormat: gpu.FormatRGBA8Unorm,
					})
					if err != nil {
						t.Fatalf("NewLensflarePass: %v", err)
					}
				},
			})
		}}
	}, nsgotest.Size(16, 16), nsgotest.ManualFrames())

	if !rt.Valid() || !lfPass.Valid() {
		t.Fatal("RenderTexture and LensflarePass must be valid while mounted")
	}

	// Resize target repeatedly across frames to exercise child-scope bind group replacement without accumulation.
	app.Post(func() {
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(50), 1, 0.5, 50)
		cam.LookAt(math3d.Vec3{Z: -1}, math3d.Vec3Up())
		flare := render3d.NewPointLensflare(math3d.Vec3{X: 0.2, Y: 0.1, Z: -4}, math3d.Vec3{X: 1, Y: 1, Z: 1})
		for i := range 5 {
			if _, err := rt.Resize(device, uint32(32+i*4), uint32(32+i*4)); err != nil {
				t.Errorf("Resize %d: %v", i, err)
				return
			}
			lfPass.BeginFrame()
			enc := device.BeginEncoder()
			p := rt.BeginPass(enc, core.RGB(0x000000))
			p.End()
			if err := lfPass.Encode(enc, rt.ColorTexture(), rt.DepthTexture(), cam, flare); err != nil {
				t.Errorf("Encode %d: %v", i, err)
				return
			}
			device.Submit(enc.Finish())
		}
		show.Set(false)
	})
	app.Settle()

	if lfPass.Valid() {
		t.Fatal("LensflarePass should become invalid after its owning scope disposes")
	}
	afterTexBytes, afterBufBytes := render3d.ResourceTotals()
	if afterTexBytes != baseTexBytes || afterBufBytes != baseBufBytes {
		t.Fatalf("GPU resource leak after scope disposal: tex %d->%d, buf %d->%d", baseTexBytes, afterTexBytes, baseBufBytes, afterBufBytes)
	}
}

func TestLensflareRotateToCenterNonSquareAspect(t *testing.T) {
	// Non-square 2:1 viewport: a light at NDC (+0.5, +0.5) sits at pixel (120, 20),
	// while viewport center is (80, 40). The true pixel-space light-to-center line has
	// slope dy/dx = -1/2 (screen delta (-40, +20) = direction (-2, +1)), NOT 45 degrees (-1, +1).
	const w, h = 160, 80
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:       "lf.rot2to1",
		Width:       w,
		Height:      h,
		ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture: %v", err)
	}
	defer func() { _ = rt.Close() }()

	// Anisotropic horizontal streak texture: bright thin bar along local X (y in [29, 34]), dark elsewhere.
	barImg := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := 29; y <= 34; y++ {
		for x := 4; x < 60; x++ {
			barImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	barTex, err := render3d.UploadTexture(nil, dev, barImg, render3d.TextureUpload{Label: "lf.bar"})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}
	defer func() { _ = barTex.Close() }()

	lfPass, err := render3d.NewLensflarePass(nil, dev, render3d.LensflarePassOptions{
		Label:          "lf.rot2to1.pass",
		ColorFormat:    gpu.FormatRGBA8Unorm,
		ViewportWidth:  w,
		ViewportHeight: h,
	})
	if err != nil {
		t.Fatalf("NewLensflarePass: %v", err)
	}
	defer func() { _ = lfPass.Close() }()

	// Identity viewProj maps Position (0.5, 0.5, 0.5) directly to NDC (+0.5, +0.5).
	flare := render3d.NewPointLensflare(
		math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5},
		math3d.Vec3{X: 1, Y: 1, Z: 1},
		render3d.LensflareElement{
			Texture:        barTex,
			Size:           64,
			Distance:       1.0, // centered at (80, 40)
			RotateToCenter: true,
		},
	)

	lfPass.BeginFrame()
	enc := dev.BeginEncoder()
	p := rt.BeginPass(enc, core.RGB(0x000000))
	p.End()
	if err := lfPass.EncodeWithViewProj(enc, rt.ColorTexture(), nil, math3d.Mat4Identity(), flare); err != nil {
		t.Fatalf("EncodeWithViewProj: %v", err)
	}
	dev.Submit(enc.Finish())

	img := readbackRenderTexture(t, dev, rt)
	// True 2:1 axis points (+20, -10) and (-20, +10) from center (80, 40) must be bright.
	onAxisA := samplePatchMeanLuma(img, 80+20, 40-10, 1)
	onAxisB := samplePatchMeanLuma(img, 80-20, 40+10, 1)
	// Wrong 1:1 45-degree diagonal (+16, -16) and (-16, +16) from center (80, 40) must stay dark.
	wrongDiagA := samplePatchMeanLuma(img, 80+16, 40-16, 1)
	wrongDiagB := samplePatchMeanLuma(img, 80-16, 40+16, 1)
	if !(onAxisA >= 0.5) || !(onAxisB >= 0.5) {
		t.Fatalf("RotateToCenter bar did not align along 2:1 pixel axis: onAxis=(%.3f, %.3f)", onAxisA, onAxisB)
	}
	if !(wrongDiagA <= 0.1) || !(wrongDiagB <= 0.1) {
		t.Fatalf("RotateToCenter bar leaked onto 1:1 NDC diagonal: wrongDiag=(%.3f, %.3f)", wrongDiagA, wrongDiagB)
	}
}

func TestLensflareDistantStandardZSunAndInfiniteReversedZPoint(t *testing.T) {
	t.Run("distant_standard_z_sun_occluded", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(lfTestWidth, lfTestHeight, gpu.FormatDepth32Float)
		defer sr.Close()
		dev := sr.Device()

		rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
			Label:       "lf.dist_sun",
			Width:       lfTestWidth,
			Height:      lfTestHeight,
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth32Float,
		})
		if err != nil {
			t.Fatalf("NewRenderTexture: %v", err)
		}
		defer func() { _ = rt.Close() }()

		sp := newLensflareScenePipeline(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float, false)
		defer func() {
			_ = sp.pipe.Close()
			_ = sp.cam.Close()
		}()

		lfPass, err := render3d.NewLensflarePass(nil, dev, render3d.LensflarePassOptions{
			Label:       "lf.dist_sun.pass",
			ColorFormat: gpu.FormatRGBA8Unorm,
		})
		if err != nil {
			t.Fatalf("NewLensflarePass: %v", err)
		}
		defer func() { _ = lfPass.Close() }()

		// Near=0.1, Far=1000: a solid wall at z=-550 writes standard-Z depth ~0.999918 (> 1 - 1e-4, < 1 - 1e-6).
		aspect := float32(lfTestWidth) / float32(lfTestHeight)
		cam := scene3d.Camera{
			Pos:        math3d.Vec3Zero(),
			Projection: scene3d.PerspectiveProjection(math3d.DegToRad(50), aspect, 0.1, 1000),
		}
		cam.LookAt(math3d.Vec3{Z: -1}, math3d.Vec3Up())
		sp.cam.WriteCamera(&cam)

		sun := render3d.NewSunLensflare(
			math3d.Vec3{X: 0.2, Y: 0.1, Z: -1.0},
			math3d.Vec3{X: 1, Y: 1, Z: 1},
			render3d.LensflareElement{Shape: render3d.LensflareShapeGlow, Size: 28, Distance: 1.0},
		)
		sun.ApertureRadius = 6

		var verts []float32
		verts = post3dAppendQuad(verts,
			math3d.Vec3{X: -800, Y: -800, Z: -550},
			math3d.Vec3{X: 800, Y: -800, Z: -550},
			math3d.Vec3{X: 800, Y: 800, Z: -550},
			math3d.Vec3{X: -800, Y: 800, Z: -550},
			math3d.Vec3{Z: 1}, [3]float32{0, 0, 0}, 1.0,
		)
		vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{Label: "dist.wall", Usage: gpu.UsageVertex, Data: post3dPackFloats(verts)})
		if err != nil {
			t.Fatalf("CreateBuffer: %v", err)
		}
		defer func() { _ = vb.Close() }()

		lfPass.BeginFrame()
		enc := dev.BeginEncoder()
		scenePass := enc.BeginRenderPass(rt.PassDesc("dist.scene", core.RGB(0x000000), render3d.ClearDepth(false)))
		sp.draw(scenePass, vb, uint32(len(verts)/10))
		scenePass.End()
		if err := lfPass.Encode(enc, rt.ColorTexture(), rt.DepthTexture(), &cam, sun); err != nil {
			t.Fatalf("Encode: %v", err)
		}
		dev.Submit(enc.Finish())

		img := readbackRenderTexture(t, dev, rt)
		if got := samplePatchMeanLuma(img, lfTestWidth/2, lfTestHeight/2, 3); !(got <= 0.01) {
			t.Fatalf("distant standard-Z wall at z=-550 failed to occlude directional sun (luma=%.4f)", got)
		}
	})

	t.Run("infinite_reversed_z_distant_point_light", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(lfTestWidth, lfTestHeight, gpu.FormatDepth32Float)
		defer sr.Close()
		dev := sr.Device()

		rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
			Label:       "lf.inf_revz",
			Width:       lfTestWidth,
			Height:      lfTestHeight,
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth32Float,
		})
		if err != nil {
			t.Fatalf("NewRenderTexture: %v", err)
		}
		defer func() { _ = rt.Close() }()

		sp := newLensflareScenePipeline(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float, true)
		defer func() {
			_ = sp.pipe.Close()
			_ = sp.cam.Close()
		}()

		lfPass, err := render3d.NewLensflarePass(nil, dev, render3d.LensflarePassOptions{
			Label:       "lf.inf_revz.pass",
			ColorFormat: gpu.FormatRGBA8Unorm,
			ReversedZ:   true,
		})
		if err != nil {
			t.Fatalf("NewLensflarePass: %v", err)
		}
		defer func() { _ = lfPass.Close() }()

		aspect := float32(lfTestWidth) / float32(lfTestHeight)
		cam := scene3d.Camera{
			Pos:        math3d.Vec3Zero(),
			Projection: scene3d.PerspectiveReversedProjection(math3d.DegToRad(50), aspect, 0.5, float32(math.Inf(1))),
		}
		cam.LookAt(math3d.Vec3{Z: -1}, math3d.Vec3Up())
		sp.cam.WriteCamera(&cam)

		// Verify projection for both z=-500 and z=-2000 under infinite reversed-Z.
		for _, distZ := range []float32{-500, -2000} {
			pr := render3d.ProjectLensflare(render3d.NewPointLensflare(math3d.Vec3{X: 10, Y: 5, Z: distZ}, math3d.Vec3{X: 1, Y: 1, Z: 1}), cam.ViewProj(), lfTestWidth, lfTestHeight, true)
			if !pr.Visible || !(pr.Depth > 0) || !(pr.Depth < 1) {
				t.Fatalf("infinite reversed-Z projection at z=%v failed: %+v", distZ, pr)
			}
		}

		// Distant point light at z = -800.
		ptFlare := render3d.NewPointLensflare(
			math3d.Vec3{X: 40, Y: 20, Z: -800},
			math3d.Vec3{X: 1, Y: 1, Z: 1},
			render3d.LensflareElement{Shape: render3d.LensflareShapeGlow, Size: 28, Distance: 1.0},
		)
		ptFlare.ApertureRadius = 6

		renderWithWallAt := func(wallZ float32) float64 {
			lfPass.BeginFrame()
			enc := dev.BeginEncoder()
			scenePass := enc.BeginRenderPass(rt.PassDesc("inf.scene", core.RGB(0x000000), render3d.ClearDepth(true)))
			if wallZ != 0 {
				var verts []float32
				verts = post3dAppendQuad(verts,
					math3d.Vec3{X: -2000, Y: -2000, Z: wallZ},
					math3d.Vec3{X: 2000, Y: -2000, Z: wallZ},
					math3d.Vec3{X: 2000, Y: 2000, Z: wallZ},
					math3d.Vec3{X: -2000, Y: 2000, Z: wallZ},
					math3d.Vec3{Z: 1}, [3]float32{0, 0, 0}, 1.0,
				)
				vb, berr := dev.CreateBuffer(nil, gpu.BufferDesc{Label: "inf.wall", Usage: gpu.UsageVertex, Data: post3dPackFloats(verts)})
				if berr != nil {
					t.Fatalf("CreateBuffer: %v", berr)
				}
				defer func() { _ = vb.Close() }()
				sp.draw(scenePass, vb, uint32(len(verts)/10))
			}
			scenePass.End()
			if err := lfPass.Encode(enc, rt.ColorTexture(), rt.DepthTexture(), &cam, ptFlare); err != nil {
				t.Fatalf("Encode: %v", err)
			}
			dev.Submit(enc.Finish())
			return samplePatchMeanLuma(readbackRenderTexture(t, dev, rt), lfTestWidth/2, lfTestHeight/2, 3)
		}

		clearLuma := renderWithWallAt(0)
		frontLuma := renderWithWallAt(-500)
		backLuma := renderWithWallAt(-1800)
		if !(clearLuma >= 0.25) {
			t.Fatalf("unoccluded distant reversed-Z point light too dim: %.3f", clearLuma)
		}
		if !(frontLuma <= 0.01) {
			t.Fatalf("foreground wall at z=-500 failed to occlude point light at z=-800: %.4f", frontLuma)
		}
		if !(backLuma >= 0.95*clearLuma) {
			t.Fatalf("background wall at z=-1800 falsely occluded point light at z=-800: back=%.3f clear=%.3f", backLuma, clearLuma)
		}
	})
}

func TestLensflareCameraReversedZSelection(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(lfTestWidth, lfTestHeight, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:       "lf.revz_select",
		Width:       lfTestWidth,
		Height:      lfTestHeight,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture: %v", err)
	}
	defer func() { _ = rt.Close() }()

	sp := newLensflareScenePipeline(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float, false)
	defer func() {
		_ = sp.pipe.Close()
		_ = sp.cam.Close()
	}()

	// Configure pass with ReversedZ: true, then render with a standard-Z camera.
	// Encode/Draw must trust cam.Projection.ReversedZ (false) rather than inverting depth tests.
	lfPass, err := render3d.NewLensflarePass(nil, dev, render3d.LensflarePassOptions{
		Label:       "lf.revz_select.pass",
		ColorFormat: gpu.FormatRGBA8Unorm,
		ReversedZ:   true,
	})
	if err != nil {
		t.Fatalf("NewLensflarePass: %v", err)
	}
	defer func() { _ = lfPass.Close() }()

	cam := scene3d.Camera{
		Pos:        math3d.Vec3Zero(),
		Projection: scene3d.PerspectiveProjection(math3d.DegToRad(50), float32(lfTestWidth)/float32(lfTestHeight), 0.5, 50),
	}
	cam.LookAt(math3d.Vec3{Z: -1}, math3d.Vec3Up())
	sp.cam.WriteCamera(&cam)

	flare := render3d.NewPointLensflare(
		math3d.Vec3{X: 0, Y: 0, Z: -5},
		math3d.Vec3{X: 1, Y: 1, Z: 1},
		render3d.LensflareElement{Shape: render3d.LensflareShapeGlow, Size: 28, Distance: 0},
	)
	flare.ApertureRadius = 6

	var verts []float32
	verts = post3dAppendQuad(verts,
		math3d.Vec3{X: -3, Y: -3, Z: -3},
		math3d.Vec3{X: 3, Y: -3, Z: -3},
		math3d.Vec3{X: 3, Y: 3, Z: -3},
		math3d.Vec3{X: -3, Y: 3, Z: -3},
		math3d.Vec3{Z: 1}, [3]float32{0, 0, 0}, 1.0,
	)
	vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{Label: "stdz.occ", Usage: gpu.UsageVertex, Data: post3dPackFloats(verts)})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	defer func() { _ = vb.Close() }()

	lfPass.BeginFrame()
	enc := dev.BeginEncoder()
	scenePass := enc.BeginRenderPass(rt.PassDesc("stdz.scene", core.RGB(0x000000), render3d.ClearDepth(false)))
	sp.draw(scenePass, vb, uint32(len(verts)/10))
	scenePass.End()
	if err := lfPass.Encode(enc, rt.ColorTexture(), rt.DepthTexture(), &cam, flare); err != nil {
		t.Fatalf("Encode standard-Z cam on reversed-Z pass: %v", err)
	}
	dev.Submit(enc.Finish())

	if got := samplePatchMeanLuma(readbackRenderTexture(t, dev, rt), lfTestWidth/2, lfTestHeight/2, 3); !(got <= 0.01) {
		t.Fatalf("standard-Z camera on ReversedZ:true pass inverted occlusion (luma=%.4f, want ~0)", got)
	}
}

type spyPassTarget struct {
	began int
}

func (s *spyPassTarget) BeginRenderPass(desc gpu.RenderPassDesc) *gpu.RenderPass {
	s.began++
	return nil
}

func TestLensflareTextureDescriptorValidation(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	lfPass, err := render3d.NewLensflarePass(nil, dev, render3d.LensflarePassOptions{
		Label:       "lf.validate",
		ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewLensflarePass: %v", err)
	}
	defer func() { _ = lfPass.Close() }()

	rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:       "lf.valid_rt",
		Width:       32,
		Height:      32,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture: %v", err)
	}
	defer func() { _ = rt.Close() }()

	msaaRT, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:       "lf.msaa_rt",
		Width:       32,
		Height:      32,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
		SampleCount: 4,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture MSAA: %v", err)
	}
	defer func() { _ = msaaRT.Close() }()

	arrColorTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "lf.arr_color",
		Dimension: gpu.Dim2DArray,
		Width:     32,
		Height:    32,
		Layers:    2,
		Format:    gpu.FormatRGBA8Unorm,
		Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled,
	})
	if err != nil {
		t.Fatalf("CreateTexture arrColor: %v", err)
	}
	defer func() { _ = arrColorTex.Close() }()

	arrDepthTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "lf.arr_depth",
		Dimension: gpu.Dim2DArray,
		Width:     32,
		Height:    32,
		Layers:    2,
		Format:    gpu.FormatDepth32Float,
		Usage:     gpu.TextureSampled,
	})
	if err != nil {
		t.Fatalf("CreateTexture arrDepth: %v", err)
	}
	defer func() { _ = arrDepthTex.Close() }()

	unsampledDepth, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "lf.unsampled_depth",
		Dimension: gpu.Dim2D,
		Width:     32,
		Height:    32,
		Format:    gpu.FormatDepth32Float,
		Usage:     gpu.TextureRenderAttachment,
	})
	if err != nil {
		t.Fatalf("CreateTexture unsampledDepth: %v", err)
	}
	defer func() { _ = unsampledDepth.Close() }()

	sampledOnlyColor, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "lf.sampled_only_color",
		Dimension: gpu.Dim2D,
		Width:     32,
		Height:    32,
		Format:    gpu.FormatRGBA8Unorm,
		Usage:     gpu.TextureSampled,
	})
	if err != nil {
		t.Fatalf("CreateTexture sampledOnlyColor: %v", err)
	}
	defer func() { _ = sampledOnlyColor.Close() }()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(50), 1, 0.5, 50)
	cam.LookAt(math3d.Vec3{Z: -1}, math3d.Vec3Up())
	flare := render3d.NewPointLensflare(math3d.Vec3{Z: -4}, math3d.Vec3{X: 1, Y: 1, Z: 1})

	// Invalid dstColor or sceneDepth must fail BEFORE opening a render pass.
	spy := &spyPassTarget{}
	badCases := []struct {
		name  string
		dst   *gpu.Texture
		depth *gpu.Texture
	}{
		{"nil_dst", nil, nil},
		{"depth_as_dst", rt.DepthTexture(), nil},
		{"non_render_attachment_dst", sampledOnlyColor, nil},
		{"array_dst", arrColorTex, nil},
		{"msaa_scene_depth", rt.ColorTexture(), msaaRT.DepthTexture()},
		{"color_as_scene_depth", rt.ColorTexture(), rt.ColorTexture()},
		{"array_scene_depth", rt.ColorTexture(), arrDepthTex},
		{"unsampled_scene_depth", rt.ColorTexture(), unsampledDepth},
	}
	for _, tc := range badCases {
		err := lfPass.Encode(spy, tc.dst, tc.depth, cam, flare)
		if !errors.Is(err, render3d.ErrInvalidLensflare) {
			t.Errorf("%s: Encode err = %v, want ErrInvalidLensflare", tc.name, err)
		}
		if spy.began != 0 {
			t.Errorf("%s: Encode opened %d render passes for invalid input", tc.name, spy.began)
		}
	}

	// Custom element texture rejections: depth texture, array texture, and closed GPUTexture.
	depthElemTex, err := render3d.WrapGPUTexture(rt.DepthTexture())
	if err != nil {
		t.Fatalf("WrapGPUTexture(depth): %v", err)
	}
	defer func() { _ = depthElemTex.Close() }()

	arrElemTex, err := render3d.WrapGPUTexture(arrColorTex)
	if err != nil {
		t.Fatalf("WrapGPUTexture(array): %v", err)
	}
	defer func() { _ = arrElemTex.Close() }()

	closedElemTex, err := render3d.UploadTexture(nil, dev, image.NewNRGBA(image.Rect(0, 0, 4, 4)), render3d.TextureUpload{Label: "lf.closed_elem"})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}
	_ = closedElemTex.Close()

	for _, tc := range []struct {
		name string
		tex  *render3d.GPUTexture
	}{
		{"depth_elem", depthElemTex},
		{"array_elem", arrElemTex},
		{"closed_elem", closedElemTex},
	} {
		badFlare := render3d.NewPointLensflare(
			math3d.Vec3{Z: -4},
			math3d.Vec3{X: 1, Y: 1, Z: 1},
			render3d.LensflareElement{Texture: tc.tex, Size: 16, Distance: 0},
		)
		enc := dev.BeginEncoder()
		err := lfPass.Encode(enc, rt.ColorTexture(), nil, cam, badFlare)
		if !errors.Is(err, render3d.ErrInvalidLensflare) {
			t.Errorf("%s: Encode err = %v, want ErrInvalidLensflare", tc.name, err)
		}
		dev.Submit(enc.Finish())
	}
}

func TestLensflareDirectDrawDepthMSAAAndLifecycleEdgeCases(t *testing.T) {
	t.Run("direct_draw_with_depth_and_msaa4", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth32Float)
		defer sr.Close()
		dev := sr.Device()

		msaaRT, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
			Label:       "lf.msaa4",
			Width:       64,
			Height:      64,
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth32Float,
			SampleCount: 4,
		})
		if err != nil {
			t.Fatalf("NewRenderTexture MSAA4: %v", err)
		}
		defer func() { _ = msaaRT.Close() }()

		lfPass, err := render3d.NewLensflarePass(nil, dev, render3d.LensflarePassOptions{
			Label:          "lf.msaa4.pass",
			ColorFormat:    gpu.FormatRGBA8Unorm,
			DepthFormat:    gpu.FormatDepth32Float,
			SampleCount:    4,
			ViewportWidth:  64,
			ViewportHeight: 64,
		})
		if err != nil {
			t.Fatalf("NewLensflarePass MSAA4: %v", err)
		}
		defer func() { _ = lfPass.Close() }()

		cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(50), 1, 0.5, 50)
		cam.LookAt(math3d.Vec3{Z: -1}, math3d.Vec3Up())
		flare := render3d.NewPointLensflare(
			math3d.Vec3{Z: -4},
			math3d.Vec3{X: 1, Y: 1, Z: 1},
			render3d.LensflareElement{Shape: render3d.LensflareShapeGlow, Size: 24, Distance: 0},
		)

		lfPass.BeginFrame()
		enc := dev.BeginEncoder()
		pass := msaaRT.BeginPass(enc, core.RGB(0x000000))
		if err := lfPass.Draw(pass, nil, cam, flare); err != nil {
			t.Fatalf("Draw MSAA4: %v", err)
		}
		if err := lfPass.DrawWithViewProj(pass, nil, cam.ViewProj(), flare); err != nil {
			t.Fatalf("DrawWithViewProj MSAA4: %v", err)
		}
		pass.End()
		dev.Submit(enc.Finish())

		img := readbackRenderTexture(t, dev, msaaRT)
		if got := samplePatchMeanLuma(img, 32, 32, 2); !(got >= 0.25) {
			t.Fatalf("MSAA4 direct Draw too dim: %.3f", got)
		}
	})

	t.Run("unframed_cache_eviction_and_resizes", func(t *testing.T) {
		baseTexBytes, baseBufBytes := render3d.ResourceTotals()
		sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
		defer sr.Close()
		dev := sr.Device()

		lfPass, err := render3d.NewLensflarePass(nil, dev, render3d.LensflarePassOptions{
			Label:       "lf.unframed",
			ColorFormat: gpu.FormatRGBA8Unorm,
		})
		if err != nil {
			t.Fatalf("NewLensflarePass: %v", err)
		}

		// Create 12 distinct RenderTextures (> depthCache cap 8) and draw all in ONE encoder
		// WITHOUT calling BeginFrame(), verifying evicted bind groups are deferred and never closed mid-encoder.
		rts := make([]*render3d.RenderTexture, 12)
		for i := range rts {
			rts[i], err = render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
				Label:       "lf.unframed.rt",
				Width:       32,
				Height:      32,
				ColorFormat: gpu.FormatRGBA8Unorm,
				DepthFormat: gpu.FormatDepth32Float,
			})
			if err != nil {
				t.Fatalf("NewRenderTexture[%d]: %v", i, err)
			}
		}

		cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(50), 1, 0.5, 50)
		cam.LookAt(math3d.Vec3{Z: -1}, math3d.Vec3Up())
		flare := render3d.NewPointLensflare(
			math3d.Vec3{Z: -4},
			math3d.Vec3{X: 1, Y: 1, Z: 1},
			render3d.LensflareElement{Shape: render3d.LensflareShapeGlow, Size: 16, Distance: 0},
		)

		enc := dev.BeginEncoder()
		for i, rt := range rts {
			p := rt.BeginPass(enc, core.RGB(0x000000))
			p.End()
			if err := lfPass.Encode(enc, rt.ColorTexture(), rt.DepthTexture(), cam, flare); err != nil {
				t.Fatalf("unframed Encode[%d]: %v", i, err)
			}
		}
		dev.Submit(enc.Finish())

		// Every target (including the earliest evicted ones) must have rendered cleanly.
		for i, rt := range rts {
			if got := samplePatchMeanLuma(readbackRenderTexture(t, dev, rt), 16, 16, 1); !(got >= 0.2) {
				t.Fatalf("unframed rt[%d] failed to render (evicted bind group closed early?): luma=%.3f", i, got)
			}
		}

		// Close early targets to exercise invalid-entry pruning on cache miss, then encode into a resized target.
		for i := 0; i < 6; i++ {
			_ = rts[i].Close()
		}
		if _, err := rts[6].Resize(dev, 40, 40); err != nil {
			t.Fatalf("Resize: %v", err)
		}
		enc2 := dev.BeginEncoder()
		p := rts[6].BeginPass(enc2, core.RGB(0x000000))
		p.End()
		if err := lfPass.Encode(enc2, rts[6].ColorTexture(), rts[6].DepthTexture(), cam, flare); err != nil {
			t.Fatalf("unframed post-resize Encode: %v", err)
		}
		dev.Submit(enc2.Finish())

		if err := lfPass.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		for i := 6; i < len(rts); i++ {
			_ = rts[i].Close()
		}

		afterTexBytes, afterBufBytes := render3d.ResourceTotals()
		if afterTexBytes != baseTexBytes || afterBufBytes != baseBufBytes {
			t.Fatalf("GPU resource leak after unframed lifecycle: tex %d->%d, buf %d->%d", baseTexBytes, afterTexBytes, baseBufBytes, afterBufBytes)
		}
	})

	t.Run("disposed_scope_and_lost_device", func(t *testing.T) {
		var (
			capturedScope *core.Scope
			capturedDev   *gpu.Device
			lfPass        *render3d.LensflarePass
			rt            *render3d.RenderTexture
			show          *core.Signal[bool]
		)
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			show = core.NewSignal(cx, true)
			return core.Show{When: show.Get, Then: func(child *core.Scope) core.Node {
				capturedScope = child
				return gpu.View(child, gpu.ViewProps{
					TestID: "lensflare-lost-view",
					Style:  core.Style{Width: core.Pt(16), Height: core.Pt(16)},
					OnReady: func(dev *gpu.Device) {
						var err error
						capturedDev = dev
						rt, err = render3d.NewRenderTexture(child, dev, render3d.RenderTextureDesc{
							Width:       16,
							Height:      16,
							ColorFormat: gpu.FormatRGBA8Unorm,
						})
						if err != nil {
							t.Fatalf("NewRenderTexture: %v", err)
						}
						lfPass, err = render3d.NewLensflarePass(child, dev, render3d.LensflarePassOptions{
							Label:       "lf.lost",
							ColorFormat: gpu.FormatRGBA8Unorm,
						})
						if err != nil {
							t.Fatalf("NewLensflarePass: %v", err)
						}
					},
				})
			}}
		}, nsgotest.Size(16, 16), nsgotest.ManualFrames())

		// Simulate device loss: NewLensflarePass, Encode, and Draw must return gpu.ErrDeviceLost.
		app.TriggerGPUDeviceLost("id:lensflare-lost-view", nsgotest.GPULostContextLost, "context lost")
		app.Settle()

		app.Post(func() {
			if _, err := render3d.NewLensflarePass(capturedScope, capturedDev, render3d.LensflarePassOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
				t.Errorf("NewLensflarePass on lost device = %v, want gpu.ErrDeviceLost", err)
			}
			cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(50), 1, 0.5, 50)
			flare := render3d.NewPointLensflare(math3d.Vec3{Z: -4}, math3d.Vec3{X: 1, Y: 1, Z: 1})
			if err := lfPass.Encode(&spyPassTarget{}, rt.ColorTexture(), nil, cam, flare); !errors.Is(err, gpu.ErrDeviceLost) {
				t.Errorf("Encode on lost device = %v, want gpu.ErrDeviceLost", err)
			}
			if err := lfPass.Draw(nil, nil, cam, flare); !errors.Is(err, gpu.ErrDeviceLost) {
				t.Errorf("Draw on lost device = %v, want gpu.ErrDeviceLost", err)
			}
			show.Set(false)
		})
		app.Settle()

		// Disposed scope must be rejected by NewLensflarePass on a live device.
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth32Float)
		defer sr.Close()
		if _, err := render3d.NewLensflarePass(capturedScope, sr.Device(), render3d.LensflarePassOptions{}); !errors.Is(err, render3d.ErrInvalidLensflare) {
			t.Fatalf("NewLensflarePass on disposed scope = %v, want ErrInvalidLensflare", err)
		}
	})
}

package render3d_test

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// buildStylizedCubeLUTText creates a deterministic warm-teal/amber cinematic 3D .cube LUT text document of edge size n for testing ParseCubeLUT and GPU LUT grading.
func buildStylizedCubeLUTText(n int) string {
	var sb strings.Builder
	sb.WriteString("# Stylized cinematic teal-amber test LUT\r\n")
	sb.WriteString("TITLE \"Warm Teal Amber\"\r\n")
	fmt.Fprintf(&sb, "LUT_3D_SIZE %d\r\n", n)
	sb.WriteString("DOMAIN_MIN 0.0 0.0 0.0\r\n")
	sb.WriteString("DOMAIN_MAX 1.0 1.0 1.0\r\n\r\n")
	inv := 1.0 / float64(n-1)
	for b := range n {
		bf := float64(b) * inv
		for g := range n {
			gf := float64(g) * inv
			for r := range n {
				rf := float64(r) * inv
				// Lift shadows slightly toward cool teal, warm midtones/highlights toward amber.
				luma := 0.2126*rf + 0.7152*gf + 0.0722*bf
				warm := math.Max(0, math.Min(1, (luma-0.25)/0.75))
				cool := 1.0 - warm
				or := math.Max(0, math.Min(1, rf*1.08+0.06*warm-0.04*cool))
				og := math.Max(0, math.Min(1, gf*1.02+0.02*warm+0.02*cool))
				ob := math.Max(0, math.Min(1, bf*0.92-0.08*warm+0.08*cool))
				fmt.Fprintf(&sb, "%.6f %.6f %.6f\n", or, og, ob)
			}
		}
	}
	return sb.String()
}

func TestCubeLUTStripResamplesAboveMaxStripSize(t *testing.T) {
	id, err := render3d.IdentityLUT(render3d.MaxLUTSize)
	if err != nil {
		t.Fatalf("IdentityLUT(%d): %v", render3d.MaxLUTSize, err)
	}
	strip, err := id.StripImage()
	if err != nil {
		t.Fatalf("StripImage: %v", err)
	}
	n := render3d.MaxLUTStripSize
	if b := strip.Bounds(); b.Dx() != n*n || b.Dy() != n {
		t.Fatalf("65-point cube strip is %dx%d, want %dx%d", b.Dx(), b.Dy(), n*n, n)
	}
	// The resampled identity cube must stay an identity on the 64-point grid within RGBA8 quantization.
	for _, c := range [][3]int{{0, 0, 0}, {n - 1, n - 1, n - 1}, {17, 40, 5}, {63, 1, 32}} {
		r, g, b := c[0], c[1], c[2]
		px := strip.NRGBAAt(b*n+r, g)
		want := func(i int) uint8 { return uint8(math.Round(float64(i) / float64(n-1) * 255)) }
		for ch, got := range []uint8{px.R, px.G, px.B} {
			if d := int(got) - int(want(c[ch])); d < -1 || d > 1 {
				t.Errorf("strip texel %v channel %d = %d, want %d", c, ch, got, want(c[ch]))
			}
		}
	}
	if _, err := render3d.ValidateLUTStripDimensions(65*65, 65); !errors.Is(err, render3d.ErrInvalidLUT) {
		t.Errorf("ValidateLUTStripDimensions(4225, 65) = %v, want ErrInvalidLUT (wider than 4096 texels)", err)
	}
}

func TestCubeLUTParserAndAdversarial(t *testing.T) {
	// Identity LUT round-trip & sampling.
	for _, sz := range []int{2, 8, 16, 32} {
		id, err := render3d.IdentityLUT(sz)
		if err != nil {
			t.Fatalf("IdentityLUT(%d): %v", sz, err)
		}
		strip, err := id.StripImage()
		if err != nil {
			t.Fatalf("StripImage(%d): %v", sz, err)
		}
		gotSz, err := render3d.ValidateLUTStripDimensions(strip.Bounds().Dx(), strip.Bounds().Dy())
		if err != nil || gotSz != sz {
			t.Fatalf("ValidateLUTStripDimensions(%dx%d) = (%d, %v), want (%d, nil)", strip.Bounds().Dx(), strip.Bounds().Dy(), gotSz, err, sz)
		}
		for _, sample := range []math3d.Vec3{
			{X: 0, Y: 0, Z: 0},
			{X: 1, Y: 1, Z: 1},
			{X: 0.23, Y: 0.61, Z: 0.87},
			{X: 0.91, Y: 0.12, Z: 0.44},
		} {
			got := id.Sample(sample)
			if !got.ApproxEqual(sample, 1e-5) {
				t.Errorf("IdentityLUT(%d).Sample(%v) = %v", sz, sample, got)
			}
		}
	}

	// Valid .cube with UTF-8 BOM, CRLF, comments, TITLE, and DOMAIN_MIN/MAX.
	cubeText := "\xEF\xBB\xBF" + buildStylizedCubeLUTText(8)
	parsed, err := render3d.ParseCubeLUT([]byte(cubeText))
	if err != nil {
		t.Fatalf("ParseCubeLUT valid: %v", err)
	}
	if parsed.Title != "Warm Teal Amber" || parsed.Size != 8 || len(parsed.Entries) != 512 {
		t.Fatalf("unexpected parsed LUT metadata: title=%q size=%d entries=%d", parsed.Title, parsed.Size, len(parsed.Entries))
	}

	// LoadCubeLUT via io.Reader.
	fromReader, err := render3d.LoadCubeLUT(strings.NewReader(buildStylizedCubeLUTText(4)))
	if err != nil || fromReader.Size != 4 {
		t.Fatalf("LoadCubeLUT: size=%v err=%v", fromReader, err)
	}

	// Custom DOMAIN_MIN / DOMAIN_MAX resampling into StripImage.
	customDomain := `
LUT_3D_SIZE 2
DOMAIN_MIN 0.2 0.2 0.2
DOMAIN_MAX 0.8 0.8 0.8
0 0 0
1 0 0
0 1 0
1 1 0
0 0 1
1 0 1
0 1 1
1 1 1
`
	domLUT, err := render3d.ParseCubeLUT([]byte(customDomain))
	if err != nil {
		t.Fatalf("ParseCubeLUT custom domain: %v", err)
	}
	if got := domLUT.Sample(math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}); !got.ApproxEqual(math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, 1e-5) {
		t.Errorf("custom domain midpoint = %v, want (0.5, 0.5, 0.5)", got)
	}
	if _, err := domLUT.StripImage(); err != nil {
		t.Fatalf("custom domain StripImage: %v", err)
	}

	// Adversarial / malformed inputs must all fail with ErrInvalidLUT.
	badInputs := map[string]string{
		"empty":                "",
		"comments only":        "# hello\n# world\n",
		"missing size":         "0 0 0\n1 1 1\n",
		"1d lut refused":       "LUT_1D_SIZE 4\n0 0 0\n0.3 0.3 0.3\n0.6 0.6 0.6\n1 1 1\n",
		"size too small":       "LUT_3D_SIZE 1\n0 0 0\n",
		"size too large":       "LUT_3D_SIZE 66\n",
		"non integer size":     "LUT_3D_SIZE abc\n",
		"extra size args":      "LUT_3D_SIZE 2 3\n",
		"duplicate size":       "LUT_3D_SIZE 2\nLUT_3D_SIZE 2\n",
		"duplicate domain min": "LUT_3D_SIZE 2\nDOMAIN_MIN 0 0 0\nDOMAIN_MIN 0 0 0\n",
		"duplicate domain max": "LUT_3D_SIZE 2\nDOMAIN_MAX 1 1 1\nDOMAIN_MAX 1 1 1\n",
		"inverted domain":      "LUT_3D_SIZE 2\nDOMAIN_MIN 1 0 0\nDOMAIN_MAX 0 1 1\n0 0 0\n1 0 0\n0 1 0\n1 1 0\n0 0 1\n1 0 1\n0 1 1\n1 1 1\n",
		"unknown keyword":      "FOO_BAR 1\nLUT_3D_SIZE 2\n",
		"keyword after data":   "LUT_3D_SIZE 2\n0 0 0\nTITLE late\n",
		"nan entry":            "LUT_3D_SIZE 2\nNaN 0 0\n1 0 0\n0 1 0\n1 1 0\n0 0 1\n1 0 1\n0 1 1\n1 1 1\n",
		"inf entry":            "LUT_3D_SIZE 2\n+Inf 0 0\n1 0 0\n0 1 0\n1 1 0\n0 0 1\n1 0 1\n0 1 1\n1 1 1\n",
		"two floats on row":    "LUT_3D_SIZE 2\n0 0\n",
		"four floats on row":   "LUT_3D_SIZE 2\n0 0 0 1\n",
		"too few entries":      "LUT_3D_SIZE 2\n0 0 0\n1 0 0\n",
		"too many entries":     "LUT_3D_SIZE 2\n0 0 0\n1 0 0\n0 1 0\n1 1 0\n0 0 1\n1 0 1\n0 1 1\n1 1 1\n0.5 0.5 0.5\n",
		"bad domain min float": "LUT_3D_SIZE 2\nDOMAIN_MIN NaN 0 0\n",
		"bad domain max count": "LUT_3D_SIZE 2\nDOMAIN_MAX 1 1\n",
	}
	for name, src := range badInputs {
		t.Run(name, func(t *testing.T) {
			if _, err := render3d.ParseCubeLUT([]byte(src)); !errors.Is(err, render3d.ErrInvalidLUT) {
				t.Errorf("ParseCubeLUT(%s) = %v, want ErrInvalidLUT", name, err)
			}
		})
	}
	if _, err := render3d.LoadCubeLUT(nil); !errors.Is(err, render3d.ErrInvalidLUT) {
		t.Errorf("LoadCubeLUT(nil) = %v, want ErrInvalidLUT", err)
	}
	if _, err := render3d.IdentityLUT(1); !errors.Is(err, render3d.ErrInvalidLUT) {
		t.Errorf("IdentityLUT(1) = %v, want ErrInvalidLUT", err)
	}
	if _, err := render3d.IdentityLUT(66); !errors.Is(err, render3d.ErrInvalidLUT) {
		t.Errorf("IdentityLUT(66) = %v, want ErrInvalidLUT", err)
	}
	if _, err := render3d.ValidateLUTStripDimensions(64, 16); !errors.Is(err, render3d.ErrInvalidLUT) {
		t.Errorf("ValidateLUTStripDimensions(64, 16) = %v, want ErrInvalidLUT", err)
	}

	// Quoted TITLE containing '#', tabs, and trailing comments on data lines.
	quotedCube := "TITLE \"Look #1\" # trailing comment\r\nLUT_3D_SIZE\t2 # cube\r\n0\t0\t0 # black\r\n1 0 0\r\n0 1 0\r\n1 1 0\r\n0 0 1\r\n1 0 1\r\n0 1 1\r\n1 1 1\r\n"
	qLUT, err := render3d.ParseCubeLUT([]byte(quotedCube))
	if err != nil {
		t.Fatalf("ParseCubeLUT(quoted # title): %v", err)
	}
	if qLUT.Title != "Look #1" {
		t.Errorf("Title = %q, want %q", qLUT.Title, "Look #1")
	}

	// Huge LUT_3D_SIZE and equal DOMAIN_MIN == DOMAIN_MAX must fail cleanly.
	for name, src := range map[string]string{
		"huge overflow size": "LUT_3D_SIZE 999999999\n",
		"equal domain":       "LUT_3D_SIZE 2\nDOMAIN_MIN 0.5 0 0\nDOMAIN_MAX 0.5 1 1\n0 0 0\n1 0 0\n0 1 0\n1 1 0\n0 0 1\n1 0 1\n0 1 1\n1 1 1\n",
	} {
		if _, err := render3d.ParseCubeLUT([]byte(src)); !errors.Is(err, render3d.ErrInvalidLUT) {
			t.Errorf("ParseCubeLUT(%s) = %v, want ErrInvalidLUT", name, err)
		}
	}

	// CubeLUT.Sample and ApplyToneMapWithLUT must survive NaN/Inf inputs and manually-constructed oversized LUT.Size whose cube overflows int to 0.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	id2, err := render3d.IdentityLUT(2)
	if err != nil {
		t.Fatalf("IdentityLUT(2): %v", err)
	}
	if got := id2.Sample(math3d.Vec3{X: nan, Y: inf, Z: -inf}); math.IsNaN(float64(got.X)) || math.IsNaN(float64(got.Y)) || math.IsNaN(float64(got.Z)) {
		t.Errorf("CubeLUT.Sample(NaN/Inf) = %v, want finite clamped RGB", got)
	}
	overflowLUT := &render3d.CubeLUT{Size: 1 << 22} // (1<<22)^3 overflows 64-bit int to 0
	if got := overflowLUT.Sample(math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}); !got.ApproxEqual(math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, 1e-6) {
		t.Errorf("overflowLUT.Sample = %v, want passthrough (0.5, 0.5, 0.5)", got)
	}
	tmGot := render3d.ApplyToneMapWithLUT(math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, render3d.DefaultToneMapOptions(), overflowLUT, 1.0)
	if math.IsNaN(float64(tmGot.X)) || math.IsNaN(float64(tmGot.Y)) || math.IsNaN(float64(tmGot.Z)) {
		t.Errorf("ApplyToneMapWithLUT(overflowLUT) = %v, want finite", tmGot)
	}
}

func renderGradingReferenceScene(t *testing.T, width, height int, setup func(dev *gpu.Device) render3d.ToneMapOptions) *image.RGBA {
	t.Helper()
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	hdr, err := render3d.NewHDRTarget(nil, dev, render3d.HDRTargetDesc{
		Width:       uint32(width),
		Height:      uint32(height),
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewHDRTarget: %v", err)
	}
	t.Cleanup(func() { _ = hdr.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.4, Z: 4.0}, math3d.DegToRad(48), float32(width)/float32(height), 0.1, 30)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.6, Z: 0}, math3d.Vec3Up())

	sp := newPost3dScenePipeline(t, nil, dev, hdr.Format(), hdr.DepthFormat())
	t.Cleanup(func() { _ = sp.cam.Close() })
	sp.cam.WriteCamera(cam)

	var verts []float32
	// Warm neutral floor
	verts = post3dAppendQuad(verts,
		math3d.Vec3{X: -6, Y: 0, Z: 6}, math3d.Vec3{X: 6, Y: 0, Z: 6},
		math3d.Vec3{X: 6, Y: 0, Z: -6}, math3d.Vec3{X: -6, Y: 0, Z: -6},
		math3d.Vec3Up(), [3]float32{0.32, 0.34, 0.38}, 0.5)
	// Red, green, blue, and gold HDR blocks across the frame
	verts = post3dAppendBox(verts, math3d.Vec3{X: -1.4, Y: 0.55, Z: -0.2}, math3d.Vec3{X: 0.45, Y: 0.55, Z: 0.45}, [3]float32{1.5, 0.22, 0.18}, 0.5)
	verts = post3dAppendBox(verts, math3d.Vec3{X: -0.45, Y: 0.75, Z: -0.5}, math3d.Vec3{X: 0.45, Y: 0.75, Z: 0.45}, [3]float32{0.2, 1.35, 0.35}, 0.5)
	verts = post3dAppendBox(verts, math3d.Vec3{X: 0.55, Y: 0.65, Z: -0.3}, math3d.Vec3{X: 0.45, Y: 0.65, Z: 0.45}, [3]float32{0.18, 0.45, 1.8}, 0.5)
	verts = post3dAppendBox(verts, math3d.Vec3{X: 1.45, Y: 0.5, Z: 0.1}, math3d.Vec3{X: 0.4, Y: 0.5, Z: 0.4}, [3]float32{2.2, 1.4, 0.3}, 1.0)

	vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{Label: "grading.verts", Usage: gpu.UsageVertex, Data: post3dPackFloats(verts)})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	t.Cleanup(func() { _ = vb.Close() })

	opts := setup(dev)

	tonePass, err := render3d.NewToneMapPass(nil, dev, render3d.ToneMapPassDesc{TargetFormat: dev.SurfaceFormat()})
	if err != nil {
		t.Fatalf("NewToneMapPass: %v", err)
	}
	t.Cleanup(func() { _ = tonePass.Close() })

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(hdr.RenderPassDesc(core.RGB(0x162238), 1))
	sp.draw(pass, vb, uint32(len(verts)/10))
	pass.End()

	resolve := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
	})
	if err := tonePass.DrawTarget(resolve, dev, hdr, opts); err != nil {
		t.Fatalf("DrawTarget: %v", err)
	}
	resolve.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	return sr.Image()
}

func TestColorAdjustGoldensAndParity(t *testing.T) {
	const w, h = 96, 72
	baseOpts := render3d.ToneMapOptions{Operator: render3d.ToneMapACES, Exposure: 1.0}
	baseImg := renderGradingReferenceScene(t, w, h, func(_ *gpu.Device) render3d.ToneMapOptions {
		return baseOpts
	})

	// Brightness golden
	brightImg := renderGradingReferenceScene(t, w, h, func(_ *gpu.Device) render3d.ToneMapOptions {
		o := baseOpts
		o.Adjust = render3d.ColorAdjust{Brightness: 1.45}
		return o
	})
	assertReference(t, "grading_brightness", brightImg)
	if !(meanLuma(brightImg) > meanLuma(baseImg)+0.05) {
		t.Errorf("brightness 1.45 mean luma %.3f did not exceed baseline %.3f", meanLuma(brightImg), meanLuma(baseImg))
	}

	// Contrast golden
	contrastImg := renderGradingReferenceScene(t, w, h, func(_ *gpu.Device) render3d.ToneMapOptions {
		o := baseOpts
		o.Adjust = render3d.ColorAdjust{Contrast: 1.6}
		return o
	})
	assertReference(t, "grading_contrast", contrastImg)
	if post3dMaxChannelDiff(contrastImg, baseImg) < 20 {
		t.Errorf("contrast 1.6 did not visibly differ from baseline")
	}

	// Saturation = 0 (monochrome) golden
	grayImg := renderGradingReferenceScene(t, w, h, func(_ *gpu.Device) render3d.ToneMapOptions {
		o := baseOpts
		adj := render3d.DefaultColorAdjust()
		adj.Saturation = 0
		o.Adjust = adj
		return o
	})
	assertReference(t, "grading_desaturate", grayImg)
	for y := range h {
		for x := range w {
			c := grayImg.RGBAAt(x, y)
			if absDiffU8(c.R, c.G) > 1 || absDiffU8(c.G, c.B) > 1 {
				t.Fatalf("grayscale pixel (%d,%d) = %v is not neutral", x, y, c)
			}
		}
	}

	// Saturation boost golden
	satImg := renderGradingReferenceScene(t, w, h, func(_ *gpu.Device) render3d.ToneMapOptions {
		o := baseOpts
		o.Adjust = render3d.ColorAdjust{Saturation: 1.85}
		return o
	})
	assertReference(t, "grading_saturate", satImg)
	if post3dMaxChannelDiff(satImg, baseImg) < 15 {
		t.Errorf("saturation 1.85 did not visibly differ from baseline")
	}

	// Verify CPU ApplyToneMap parity against GPU on solid HDR patches + hardware sRGB target.
	sr := gpu.NewSoftwareRenderer(32, 16, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	hdr, err := render3d.NewHDRTarget(nil, dev, render3d.HDRTargetDesc{Width: 32, Height: 16})
	if err != nil {
		t.Fatalf("NewHDRTarget: %v", err)
	}
	t.Cleanup(func() { _ = hdr.Close() })
	srgbDst, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "grading.srgb.dst",
		Width:     32,
		Height:    16,
		MipLevels: 1,
		Format:    gpu.FormatRGBA8UnormSRGB,
		Usage:     gpu.TextureRenderAttachment | gpu.TextureCopySrc,
	})
	if err != nil {
		t.Fatalf("CreateTexture srgbDst: %v", err)
	}
	t.Cleanup(func() { _ = srgbDst.Close() })

	unormPass, err := render3d.NewToneMapPass(nil, dev, render3d.ToneMapPassDesc{TargetFormat: dev.SurfaceFormat()})
	if err != nil {
		t.Fatalf("NewToneMapPass unorm: %v", err)
	}
	t.Cleanup(func() { _ = unormPass.Close() })
	srgbPass, err := render3d.NewToneMapPass(nil, dev, render3d.ToneMapPassDesc{TargetFormat: gpu.FormatRGBA8UnormSRGB})
	if err != nil {
		t.Fatalf("NewToneMapPass srgb: %v", err)
	}
	t.Cleanup(func() { _ = srgbPass.Close() })

	mod, err := gpu.CompileWGSL(hdrPatchWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL: %v", err)
	}
	patchLayout, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Entries: []gpu.BindGroupLayoutEntry{{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform}},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupLayoutDesc: %v", err)
	}
	t.Cleanup(func() { _ = patchLayout.Close() })
	patchPipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Vertex:   gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment: gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:  []*gpu.BindGroupLayout{patchLayout},
		VertexBuffers: []gpu.VertexBufferLayout{{
			Stride:     12,
			Attributes: []gpu.VertexAttribute{{Location: 0, Offset: 0, Format: gpu.VertexFloat32x3}},
		}},
		Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
		Targets:   []gpu.ColorTargetState{{Format: hdr.Format(), WriteMask: gpu.ColorWriteAll}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline: %v", err)
	}
	t.Cleanup(func() { _ = patchPipe.Close() })

	quadVerts := post3dPackFloats([]float32{-1, -1, 0, 3, -1, 0, -1, 3, 0})
	quadVB, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageVertex, Data: quadVerts})
	if err != nil {
		t.Fatalf("CreateBuffer quadVB: %v", err)
	}
	t.Cleanup(func() { _ = quadVB.Close() })

	inColor := math3d.Vec3{X: 0.9, Y: 0.45, Z: 0.2}
	colBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Usage: gpu.UsageUniform,
		Data:  post3dPackFloats([]float32{inColor.X, inColor.Y, inColor.Z, 1}),
	})
	if err != nil {
		t.Fatalf("CreateBuffer colBuf: %v", err)
	}
	t.Cleanup(func() { _ = colBuf.Close() })
	colBG, err := dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Layout:  patchLayout,
		Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: colBuf, Size: 16}},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupDesc: %v", err)
	}
	t.Cleanup(func() { _ = colBG.Close() })

	gradeOpts := render3d.ToneMapOptions{
		Operator: render3d.ToneMapACES,
		Exposure: 1.2,
		Adjust: render3d.ColorAdjust{
			Enabled:    true,
			Brightness: 1.15,
			Contrast:   1.25,
			Saturation: 0.7,
		},
	}

	enc := dev.BeginEncoder()
	p := enc.BeginRenderPass(hdr.RenderPassDesc(core.RGB(0), 1))
	p.SetPipeline(patchPipe)
	p.SetBindGroup(0, colBG)
	p.SetVertexBuffer(0, quadVB, 0)
	p.Draw(3, 0)
	p.End()

	r1 := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}}})
	if err := unormPass.DrawTarget(r1, dev, hdr, gradeOpts); err != nil {
		t.Fatalf("unormPass.DrawTarget: %v", err)
	}
	r1.End()

	r2 := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{Texture: srgbDst, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}}})
	if err := srgbPass.DrawTarget(r2, dev, hdr, gradeOpts); err != nil {
		t.Fatalf("srgbPass.DrawTarget: %v", err)
	}
	r2.End()

	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	want := vec3ToRGBA(render3d.ApplyToneMap(inColor, gradeOpts))
	gotUnorm := sr.Image().RGBAAt(16, 8)
	if !nearRGB(gotUnorm, want, 2) {
		t.Errorf("GPU ColorAdjust %v != CPU ApplyToneMap %v", gotUnorm, want)
	}

	var srgbPx []byte
	dev.ReadTexture(srgbDst, gpu.TextureRegion{Width: 32, Height: 16}, func(rgba []byte, err error) {
		if err != nil {
			t.Fatalf("ReadTexture srgbDst: %v", err)
		}
		srgbPx = append([]byte(nil), rgba...)
	})
	sr.WaitIdle()
	off := (8*32 + 16) * 4
	gotSRGB := color.RGBA{R: srgbPx[off], G: srgbPx[off+1], B: srgbPx[off+2], A: srgbPx[off+3]}
	if !nearRGB(gotSRGB, gotUnorm, 2) {
		t.Errorf("hardware sRGB target ColorAdjust %v != unorm %v (double gamma?)", gotSRGB, gotUnorm)
	}
}

func TestLUTIdentityAndStylizedCubeGolden(t *testing.T) {
	const w, h = 96, 72
	baseOpts := render3d.ToneMapOptions{Operator: render3d.ToneMapACES, Exposure: 1.0}
	baseImg := renderGradingReferenceScene(t, w, h, func(_ *gpu.Device) render3d.ToneMapOptions {
		return baseOpts
	})

	// Identity LUT (both 16^3 and 32^3) must leave EVERY pixel unchanged within 1/255.
	for _, lutSize := range []int{16, 32} {
		t.Run(fmt.Sprintf("identity_%d", lutSize), func(t *testing.T) {
			idImg := renderGradingReferenceScene(t, w, h, func(dev *gpu.Device) render3d.ToneMapOptions {
				id, err := render3d.IdentityLUT(lutSize)
				if err != nil {
					t.Fatalf("IdentityLUT(%d): %v", lutSize, err)
				}
				tex, err := render3d.UploadCubeLUT(nil, dev, id, false)
				if err != nil {
					t.Fatalf("UploadCubeLUT(%d): %v", lutSize, err)
				}
				t.Cleanup(func() { _ = tex.Close() })
				o := baseOpts
				o.Adjust = render3d.ColorAdjust{LUT: tex, LUTStrength: 1.0}
				return o
			})
			if diff := post3dMaxChannelDiff(baseImg, idImg); diff > 1 {
				t.Errorf("identity %d^3 LUT max channel diff = %d/255, want <= 1/255", lutSize, diff)
			}
		})
	}

	// Stylized .cube LUT golden + strength blend verification.
	cubeData := []byte(buildStylizedCubeLUTText(16))
	cubeLUT, err := render3d.ParseCubeLUT(cubeData)
	if err != nil {
		t.Fatalf("ParseCubeLUT: %v", err)
	}

	fullLUTImg := renderGradingReferenceScene(t, w, h, func(dev *gpu.Device) render3d.ToneMapOptions {
		tex, err := render3d.UploadCubeLUT(nil, dev, cubeLUT, false)
		if err != nil {
			t.Fatalf("UploadCubeLUT: %v", err)
		}
		t.Cleanup(func() { _ = tex.Close() })
		o := baseOpts
		o.Adjust = render3d.ColorAdjust{LUT: tex, LUTStrength: 1.0}
		return o
	})
	assertReference(t, "grading_cube_lut", fullLUTImg)

	halfLUTImg := renderGradingReferenceScene(t, w, h, func(dev *gpu.Device) render3d.ToneMapOptions {
		tex, err := render3d.UploadCubeLUT(nil, dev, cubeLUT, false)
		if err != nil {
			t.Fatalf("UploadCubeLUT: %v", err)
		}
		t.Cleanup(func() { _ = tex.Close() })
		o := baseOpts
		o.Adjust = render3d.ColorAdjust{LUT: tex, LUTStrength: 0.5}
		return o
	})

	diffFull := post3dMaxChannelDiff(baseImg, fullLUTImg)
	diffHalf := post3dMaxChannelDiff(baseImg, halfLUTImg)
	if diffFull < 15 {
		t.Errorf("stylized .cube LUT max diff vs baseline = %d, want >= 15", diffFull)
	}
	if diffHalf == 0 || diffHalf >= diffFull {
		t.Errorf("50%% LUT strength diff = %d, want strictly between 0 and full diff %d", diffHalf, diffFull)
	}
}

func TestAutoExposureDarkRoomAdaptationAndGolden(t *testing.T) {
	// CPU reference checks.
	cfg := render3d.AutoExposure{
		Enabled: true,
		MinEV:   -4.0,
		MaxEV:   4.0,
		Speed:   2.5,
		Scale:   1.0,
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("AutoExposure.Validate: %v", err)
	}
	brightTarget := cfg.TargetEV(2.5)
	darkTarget := cfg.TargetEV(0.025)
	if !(brightTarget < -2.0 && darkTarget > 2.0) {
		t.Fatalf("unexpected target EVs: bright=%.3f dark=%.3f", brightTarget, darkTarget)
	}
	if clamped := cfg.TargetEV(1e-9); clamped != cfg.MaxEV {
		t.Errorf("very dark TargetEV = %v, want MaxEV %v", clamped, cfg.MaxEV)
	}
	if clamped := cfg.TargetEV(1e6); clamped != cfg.MinEV {
		t.Errorf("very bright TargetEV = %v, want MinEV %v", clamped, cfg.MinEV)
	}
	// Non-positive or NaN dt must not move EV.
	if got := cfg.AdaptEV(1.0, 3.0, 0); got != 1.0 {
		t.Errorf("AdaptEV(dt=0) = %v, want 1.0", got)
	}
	if got := cfg.AdaptEV(1.0, 3.0, float32(math.NaN())); got != 1.0 {
		t.Errorf("AdaptEV(dt=NaN) = %v, want 1.0", got)
	}

	// GPU multi-frame test: enter a dark room after adapting to a bright exterior.
	const w, h = 64, 48
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	hdr, err := render3d.NewHDRTarget(nil, dev, render3d.HDRTargetDesc{
		Width:       w,
		Height:      h,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewHDRTarget: %v", err)
	}
	t.Cleanup(func() { _ = hdr.Close() })

	ae, err := render3d.NewAutoExposurePass(nil, dev, render3d.AutoExposurePassOptions{Config: cfg})
	if err != nil {
		t.Fatalf("NewAutoExposurePass: %v", err)
	}
	t.Cleanup(func() { _ = ae.Close() })

	tonePass, err := render3d.NewToneMapPass(nil, dev, render3d.ToneMapPassDesc{TargetFormat: dev.SurfaceFormat()})
	if err != nil {
		t.Fatalf("NewToneMapPass: %v", err)
	}
	t.Cleanup(func() { _ = tonePass.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.2, Z: 3.5}, math3d.DegToRad(50), float32(w)/float32(h), 0.1, 30)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.6, Z: 0}, math3d.Vec3Up())
	sp := newPost3dScenePipeline(t, nil, dev, hdr.Format(), hdr.DepthFormat())
	t.Cleanup(func() { _ = sp.cam.Close() })
	sp.cam.WriteCamera(cam)

	buildRoom := func(scale float32) (*gpu.Buffer, uint32) {
		var verts []float32
		// Room floor, back wall, and a landmark box inside the room.
		verts = post3dAppendQuad(verts,
			math3d.Vec3{X: -4, Y: 0, Z: 4}, math3d.Vec3{X: 4, Y: 0, Z: 4},
			math3d.Vec3{X: 4, Y: 0, Z: -4}, math3d.Vec3{X: -4, Y: 0, Z: -4},
			math3d.Vec3Up(), [3]float32{0.6 * scale, 0.55 * scale, 0.5 * scale}, 1.0)
		verts = post3dAppendQuad(verts,
			math3d.Vec3{X: -4, Y: 0, Z: -3}, math3d.Vec3{X: 4, Y: 0, Z: -3},
			math3d.Vec3{X: 4, Y: 4, Z: -3}, math3d.Vec3{X: -4, Y: 4, Z: -3},
			math3d.Vec3{Z: 1}, [3]float32{0.45 * scale, 0.5 * scale, 0.6 * scale}, 1.0)
		verts = post3dAppendBox(verts, math3d.Vec3{X: 0, Y: 0.6, Z: -0.6}, math3d.Vec3{X: 0.6, Y: 0.6, Z: 0.6},
			[3]float32{0.9 * scale, 0.65 * scale, 0.35 * scale}, 1.0)
		vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageVertex, Data: post3dPackFloats(verts)})
		if err != nil {
			t.Fatalf("CreateBuffer: %v", err)
		}
		t.Cleanup(func() { _ = vb.Close() })
		return vb, uint32(len(verts) / 10)
	}

	brightVB, brightCount := buildRoom(4.0) // bright daylight exterior
	darkVB, darkCount := buildRoom(0.035)   // dim cave/room interior

	renderFrame := func(vb *gpu.Buffer, count uint32, clear core.Color, dt float32) (*image.RGBA, render3d.AutoExposureState) {
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(hdr.RenderPassDesc(clear, 1))
		sp.draw(pass, vb, count)
		pass.End()
		if err := ae.Apply(dev, enc, hdr.ColorTexture(), dt); err != nil {
			t.Fatalf("AutoExposurePass.Apply: %v", err)
		}
		resolve := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}}})
		if err := tonePass.DrawTarget(resolve, dev, hdr, render3d.ToneMapOptions{
			Operator:     render3d.ToneMapACES,
			Exposure:     1.0,
			AutoExposure: ae,
		}); err != nil {
			t.Fatalf("ToneMapPass.DrawTarget: %v", err)
		}
		resolve.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		st, err := ae.ReadState(dev)
		if err != nil {
			t.Fatalf("ReadState: %v", err)
		}
		return cloneRGBA(sr.Image()), st
	}

	// Step 1: snap in the bright room.
	_, brightState := renderFrame(brightVB, brightCount, core.RGB(0xFFFFFF), 1.0/30.0)
	if !(brightState.EV < -1.0) {
		t.Fatalf("bright room EV = %.3f, want < -1.0", brightState.EV)
	}

	// Step 2: walk into the dark room and adapt over 24 frames at 20 Hz (1.2s).
	var (
		frame1Img  *image.RGBA
		frame24Img *image.RGBA
		prevEV     = brightState.EV
		frame1EV   float32
		frame8EV   float32
		frame24EV  float32
	)
	const dt = float32(1.0 / 20.0)
	for frame := 1; frame <= 24; frame++ {
		img, st := renderFrame(darkVB, darkCount, core.RGB(0x040508), dt)
		if !(st.EV >= prevEV-1e-3) {
			t.Fatalf("frame %d EV regressed from %.3f to %.3f", frame, prevEV, st.EV)
		}
		prevEV = st.EV
		switch frame {
		case 1:
			frame1Img = img
			frame1EV = st.EV
		case 8:
			frame8EV = st.EV
		case 24:
			frame24Img = img
			frame24EV = st.EV
		}
	}

	if !(frame1EV < frame8EV && frame8EV < frame24EV) {
		t.Errorf("EV did not adapt smoothly upward: f1=%.3f f8=%.3f f24=%.3f", frame1EV, frame8EV, frame24EV)
	}
	if !(frame24EV >= 1.5) {
		t.Errorf("adapted dark-room EV = %.3f, want >= 1.5", frame24EV)
	}
	luma1 := meanLuma(frame1Img)
	luma24 := meanLuma(frame24Img)
	if !(luma24 > luma1+0.15) {
		t.Errorf("dark room did not visibly brighten: frame1 luma=%.3f, frame24 luma=%.3f", luma1, luma24)
	}
	assertReference(t, "auto_exposure_dark_room_adapted", frame24Img)
}

func buildGlossyFloorSceneVerts() []float32 {
	var verts []float32
	// Dark glossy floor at y = 0.
	verts = post3dAppendQuad(verts,
		math3d.Vec3{X: -6, Y: 0, Z: 6}, math3d.Vec3{X: 6, Y: 0, Z: 6},
		math3d.Vec3{X: 6, Y: 0, Z: -8}, math3d.Vec3{X: -6, Y: 0, Z: -8},
		math3d.Vec3Up(), [3]float32{0.08, 0.10, 0.14}, 1.0)
	// Bright red pillar on the left.
	verts = post3dAppendBox(verts, math3d.Vec3{X: -1.1, Y: 0.9, Z: -1.6}, math3d.Vec3{X: 0.45, Y: 0.9, Z: 0.45}, [3]float32{1.8, 0.2, 0.18}, 1.0)
	// Bright cyan pillar in the center.
	verts = post3dAppendBox(verts, math3d.Vec3{X: 0.0, Y: 1.1, Z: -2.0}, math3d.Vec3{X: 0.45, Y: 1.1, Z: 0.45}, [3]float32{0.15, 1.5, 1.8}, 1.0)
	// Bright gold pillar on the right.
	verts = post3dAppendBox(verts, math3d.Vec3{X: 1.15, Y: 0.85, Z: -1.5}, math3d.Vec3{X: 0.45, Y: 0.85, Z: 0.45}, [3]float32{2.0, 1.4, 0.2}, 1.0)
	return verts
}

func TestSSRGlossyFloorGoldenAndFallback(t *testing.T) {
	const w, h = 128, 96
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.15, Z: 3.2}, math3d.DegToRad(50), float32(w)/float32(h), 0.2, 30)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.35, Z: -1.5}, math3d.Vec3Up())

	ssrCfg := render3d.SSRConfigFromCamera(cam)
	ssrCfg.MaxSteps = 48
	ssrCfg.Stride = 0.16
	ssrCfg.MaxDistance = 10.0
	ssrCfg.DepthTolerance = 0.2
	ssrCfg.FadeIn = 0.02
	ssrCfg.FadeOut = 0.15
	ssrCfg.Intensity = 0.85

	stack, err := render3d.NewPostStack3D(nil, dev, render3d.PostStack3DOptions{
		Width:        w,
		Height:       h,
		ColorFormat:  gpu.FormatRGBA16Float,
		DepthFormat:  gpu.FormatDepth32Float,
		OutputFormat: gpu.FormatRGBA8Unorm,
		EnableSSR:    true,
		SSR:          ssrCfg,
	})
	if err != nil {
		t.Fatalf("NewPostStack3D: %v", err)
	}
	t.Cleanup(func() { _ = stack.Close() })

	sp := newPost3dScenePipeline(t, nil, dev, stack.ColorFormat(), stack.DepthFormat())
	t.Cleanup(func() { _ = sp.cam.Close() })
	sp.cam.WriteCamera(cam)

	verts := buildGlossyFloorSceneVerts()
	vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{Label: "ssr.verts", Usage: gpu.UsageVertex, Data: post3dPackFloats(verts)})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	t.Cleanup(func() { _ = vb.Close() })

	renderSSR := func() *image.RGBA {
		enc := dev.BeginEncoder()
		pass := stack.BeginScenePass(enc, core.RGB(0x0a101d))
		sp.draw(pass, vb, uint32(len(verts)/10))
		pass.End()
		if err := stack.ApplyScene(dev, enc, nil); err != nil {
			t.Fatalf("ApplyScene: %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return cloneRGBA(sr.Image())
	}

	// Render with SSR enabled.
	ssrImg := renderSSR()
	assertReference(t, "ssr_glossy_floor", ssrImg)

	// Render baseline with SSR disabled.
	if err := stack.SetSSR(false, render3d.SSRConfig{}); err != nil {
		t.Fatalf("SetSSR(false): %v", err)
	}
	baseImg := renderSSR()

	// Check the floor region (bottom third of the frame) picked up strong colored reflections.
	floorDiff := 0
	reflectedPixels := 0
	for y := h * 2 / 3; y < h-6; y++ {
		for x := 12; x < w-12; x++ {
			a := ssrImg.RGBAAt(x, y)
			b := baseImg.RGBAAt(x, y)
			d := max(int(absDiffU8(a.R, b.R)), max(int(absDiffU8(a.G, b.G)), int(absDiffU8(a.B, b.B))))
			if d > floorDiff {
				floorDiff = d
			}
			if d >= 25 {
				reflectedPixels++
			}
		}
	}
	if floorDiff < 60 || reflectedPixels < 80 {
		t.Errorf("SSR floor reflection too weak: maxDiff=%d reflectedPixels=%d (want >=60 and >=80)", floorDiff, reflectedPixels)
	}

	// Sky pixels at the top of the frame must remain untouched (fallback on miss / sky depth).
	skyDiff := 0
	for y := range 8 {
		for x := range w {
			a := ssrImg.RGBAAt(x, y)
			b := baseImg.RGBAAt(x, y)
			d := max(int(absDiffU8(a.R, b.R)), max(int(absDiffU8(a.G, b.G)), int(absDiffU8(a.B, b.B))))
			if d > skyDiff {
				skyDiff = d
			}
		}
	}
	if skyDiff > 1 {
		t.Errorf("SSR modified sky pixels by %d, want <= 1", skyDiff)
	}

	// Test optional normal+roughness target: left half glossy (roughness=0.05), right half matte (roughness=0.90 >= cutoff 0.5).
	nrTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "ssr.normal_roughness",
		Width:     w,
		Height:    h,
		MipLevels: 1,
		Format:    gpu.FormatRGBA8Unorm,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture normalRoughness: %v", err)
	}
	t.Cleanup(func() { _ = nrTex.Close() })

	// Transform world up (0,1,0) into view space for the floor normal.
	viewMat := cam.ViewMatrix()
	vn := math3d.Vec3{X: viewMat[4], Y: viewMat[5], Z: viewMat[6]}.Norm()
	nx := uint8(math.Round(float64(vn.X*0.5+0.5) * 255))
	ny := uint8(math.Round(float64(vn.Y*0.5+0.5) * 255))
	nz := uint8(math.Round(float64(vn.Z*0.5+0.5) * 255))
	nrPix := make([]byte, w*h*4)
	for y := range h {
		for x := range w {
			off := (y*w + x) * 4
			nrPix[off+0] = nx
			nrPix[off+1] = ny
			nrPix[off+2] = nz
			if x < w/2 {
				nrPix[off+3] = 12 // roughness ~0.05 -> reflects
			} else {
				nrPix[off+3] = 230 // roughness ~0.90 >= 0.5 -> skipped, falls back to scene/IBL
			}
		}
	}
	dev.WriteTextureMip(nrTex, 0, 0, nrPix, w*4)

	if err := stack.SetSSR(true, ssrCfg); err != nil {
		t.Fatalf("SetSSR(true): %v", err)
	}
	stack.SetSSRNormalTexture(nrTex)
	maskedImg := renderSSR()

	leftDiff, rightDiff := 0, 0
	for y := h * 2 / 3; y < h-6; y++ {
		for x := 12; x < w/2-4; x++ {
			a, b := maskedImg.RGBAAt(x, y), baseImg.RGBAAt(x, y)
			leftDiff = max(leftDiff, max(int(absDiffU8(a.R, b.R)), max(int(absDiffU8(a.G, b.G)), int(absDiffU8(a.B, b.B)))))
		}
		for x := w/2 + 4; x < w-12; x++ {
			a, b := maskedImg.RGBAAt(x, y), baseImg.RGBAAt(x, y)
			rightDiff = max(rightDiff, max(int(absDiffU8(a.R, b.R)), max(int(absDiffU8(a.G, b.G)), int(absDiffU8(a.B, b.B)))))
		}
	}
	if leftDiff < 50 {
		t.Errorf("glossy left half max diff = %d, want >= 50", leftDiff)
	}
	if rightDiff > 1 {
		t.Errorf("matte right half (roughness >= cutoff) max diff = %d, want <= 1 (fallback to IBL/scene)", rightDiff)
	}

	// Verify GPUTimer records "post.ssr".
	timer, err := render3d.NewGPUTimer(nil, dev)
	if err != nil {
		t.Fatalf("NewGPUTimer: %v", err)
	}
	t.Cleanup(func() { _ = timer.Close() })
	stack.SetSSRNormalTexture(nil)
	stack.SetGPUTimer(timer)
	timer.BeginFrame()
	frame := dev.BeginFrame(time.Now())
	scenePass := stack.BeginScenePass(frame, core.RGB(0x0a101d))
	sp.draw(scenePass, vb, uint32(len(verts)/10))
	scenePass.End()
	if err := stack.ApplyScene(dev, frame, nil); err != nil {
		t.Fatalf("ApplyScene timed: %v", err)
	}
	frame.Submit()
	var labels []string
	for _, p := range timer.Last() {
		labels = append(labels, p.Label)
	}
	foundSSR := false
	for _, l := range labels {
		if l == "post.ssr" {
			foundSSR = true
		}
	}
	if !foundSSR {
		t.Errorf("GPUTimer passes = %v, want \"post.ssr\"", labels)
	}
}

func TestGradingAutoExposureSSRProfiles(t *testing.T) {
	cubeLUT, err := render3d.ParseCubeLUT([]byte(buildStylizedCubeLUTText(8)))
	if err != nil {
		t.Fatalf("ParseCubeLUT: %v", err)
	}

	for _, tc := range []struct {
		name string
		opts []nsgotest.Option
	}{
		{"full", []nsgotest.Option{nsgotest.Size(64, 48)}},
		{"no_gpu_compute", []nsgotest.Option{nsgotest.Size(64, 48), nsgotest.NoGPUCompute()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var (
				stack    *render3d.PostStack3D
				hdrOut   *render3d.HDRTarget
				ae       *render3d.AutoExposurePass
				tonePass *render3d.ToneMapPass
				lutTex   *render3d.GPUTexture
				sp       *post3dScenePipeline
				vb       *gpu.Buffer
				frames   int
				runErr   error
			)
			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.15, Z: 3.2}, math3d.DegToRad(50), 64.0/48.0, 0.2, 30)
			cam.LookAt(math3d.Vec3{X: 0, Y: 0.35, Z: -1.5}, math3d.Vec3Up())
			verts := buildGlossyFloorSceneVerts()

			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID:      "grading-ssr-view",
					Style:       core.Style{Width: core.Pt(64), Height: core.Pt(48)},
					DepthFormat: gpu.FormatDepth24Plus,
					OnReady: func(d *gpu.Device) {
						if stack == nil {
							var err error
							stack, err = render3d.NewPostStack3D(cx, d, render3d.PostStack3DOptions{
								Width:        64,
								Height:       48,
								ColorFormat:  gpu.FormatRGBA16Float,
								DepthFormat:  gpu.FormatDepth32Float,
								OutputFormat: gpu.FormatRGBA16Float,
								Retained:     true,
								EnableSSR:    true,
								SSR:          render3d.SSRConfigFromCamera(cam),
							})
							if err != nil {
								runErr = err
								return
							}
							hdrOut, err = render3d.NewHDRTarget(cx, d, render3d.HDRTargetDesc{
								Width:    64,
								Height:   48,
								Retained: true,
							})
							if err != nil {
								runErr = err
								return
							}
							ae, err = render3d.NewAutoExposurePass(cx, d, render3d.AutoExposurePassOptions{
								Retained: true,
								Config:   render3d.DefaultAutoExposure(),
							})
							if err != nil {
								runErr = err
								return
							}
							tonePass, err = render3d.NewToneMapPass(cx, d, render3d.ToneMapPassDesc{
								TargetFormat: d.SurfaceFormat(),
								Retained:     true,
							})
							if err != nil {
								runErr = err
								return
							}
							lutTex, err = render3d.UploadCubeLUT(cx, d, cubeLUT, true)
							if err != nil {
								runErr = err
								return
							}
							vb, err = d.CreateBuffer(cx, gpu.BufferDesc{
								Usage:    gpu.UsageVertex,
								Data:     post3dPackFloats(verts),
								Retained: true,
							})
							if err != nil {
								runErr = err
								return
							}
						}
						sp = newPost3dScenePipeline(t, cx, d, stack.ColorFormat(), stack.DepthFormat())
					},
					OnFrame: func(frame *gpu.Frame) {
						if stack == nil || sp == nil || vb == nil || hdrOut == nil || ae == nil || tonePass == nil {
							return
						}
						d := frame.Device()
						sp.cam.WriteCamera(cam)
						pass := stack.BeginScenePass(frame, core.RGB(0x0a101d))
						sp.draw(pass, vb, uint32(len(verts)/10))
						pass.End()
						if err := stack.ApplyScene(d, frame, hdrOut.ColorTexture()); err != nil {
							runErr = err
							return
						}
						if err := ae.Apply(d, frame, hdrOut.ColorTexture(), 1.0/30.0); err != nil {
							runErr = err
							return
						}
						resolve := frame.BeginRenderPass(gpu.RenderPassDesc{
							ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
						})
						if err := tonePass.DrawTarget(resolve, d, hdrOut, render3d.ToneMapOptions{
							Operator:     render3d.ToneMapACES,
							Exposure:     1.0,
							AutoExposure: ae,
							Adjust: render3d.ColorAdjust{
								Brightness:  1.05,
								Contrast:    1.1,
								Saturation:  1.1,
								LUT:         lutTex,
								LUTStrength: 0.75,
							},
						}); err != nil {
							runErr = err
							resolve.End()
							return
						}
						resolve.End()
						frame.Submit()
						frames++
					},
				})
			}, tc.opts...)

			app.Advance(48 * time.Millisecond)
			if runErr != nil {
				t.Fatalf("gpu.View error: %v", runErr)
			}
			if frames == 0 {
				t.Fatal("rendered 0 frames")
			}
			img, err := app.GPUReadPixels("id:grading-ssr-view")
			if err != nil {
				t.Fatalf("GPUReadPixels: %v", err)
			}
			if !(meanLuma(img) >= 0.05) {
				t.Errorf("frame appears black (mean luma %.4f)", meanLuma(img))
			}

			// Retained device-loss restoration must keep rendering cleanly.
			app.TriggerGPUDeviceLost("id:grading-ssr-view", nsgotest.GPULostContextLost, "context lost")
			app.RestoreGPUDevice("id:grading-ssr-view")
			prev := frames
			app.Advance(48 * time.Millisecond)
			if runErr != nil {
				t.Fatalf("after device restore: %v", runErr)
			}
			if frames <= prev {
				t.Fatalf("no frames after device restore (before=%d after=%d)", prev, frames)
			}
		})
	}
}

// noOpRenderPassRecorder satisfies render3d.RenderPassRecorder without GPU software rasterization so steady-state Go heap allocations in the pass recording paths can be measured directly with testing.AllocsPerRun.
type noopPassRecorder struct {
	pass gpu.RenderPass
}

func (r *noopPassRecorder) BeginRenderPass(_ gpu.RenderPassDesc) *gpu.RenderPass {
	return &r.pass
}

func TestGradingAutoExposureSSRZeroAllocs(t *testing.T) {
	const w, h = 32, 24
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.2, Z: 3.0}, math3d.DegToRad(50), float32(w)/float32(h), 0.2, 30)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	stack, err := render3d.NewPostStack3D(nil, dev, render3d.PostStack3DOptions{
		Width:        w,
		Height:       h,
		ColorFormat:  gpu.FormatRGBA16Float,
		DepthFormat:  gpu.FormatDepth32Float,
		OutputFormat: gpu.FormatRGBA16Float,
		EnableSSR:    true,
		SSR:          render3d.SSRConfigFromCamera(cam),
	})
	if err != nil {
		t.Fatalf("NewPostStack3D: %v", err)
	}
	t.Cleanup(func() { _ = stack.Close() })

	hdrOut, err := render3d.NewHDRTarget(nil, dev, render3d.HDRTargetDesc{Width: w, Height: h})
	if err != nil {
		t.Fatalf("NewHDRTarget: %v", err)
	}
	t.Cleanup(func() { _ = hdrOut.Close() })

	ae, err := render3d.NewAutoExposurePass(nil, dev, render3d.AutoExposurePassOptions{Config: render3d.DefaultAutoExposure()})
	if err != nil {
		t.Fatalf("NewAutoExposurePass: %v", err)
	}
	t.Cleanup(func() { _ = ae.Close() })

	idLUT, err := render3d.IdentityLUT(8)
	if err != nil {
		t.Fatalf("IdentityLUT: %v", err)
	}
	lutTex, err := render3d.UploadCubeLUT(nil, dev, idLUT, false)
	if err != nil {
		t.Fatalf("UploadCubeLUT: %v", err)
	}
	t.Cleanup(func() { _ = lutTex.Close() })

	tonePass, err := render3d.NewToneMapPass(nil, dev, render3d.ToneMapPassDesc{TargetFormat: dev.SurfaceFormat()})
	if err != nil {
		t.Fatalf("NewToneMapPass: %v", err)
	}
	t.Cleanup(func() { _ = tonePass.Close() })

	tmOpts := render3d.ToneMapOptions{
		Operator:     render3d.ToneMapACES,
		Exposure:     1.0,
		AutoExposure: ae,
		Adjust: render3d.ColorAdjust{
			Brightness:  1.1,
			Contrast:    1.05,
			Saturation:  1.05,
			LUT:         lutTex,
			LUTStrength: 0.8,
		},
	}

	// Warm up 4 full frames so all bind-group caches (including ToneMapPass's 2-slot ping-pong cache) are populated.
	for range 4 {
		enc := dev.BeginEncoder()
		if err := stack.ApplyScene(dev, enc, hdrOut.ColorTexture()); err != nil {
			t.Fatalf("warmup ApplyScene: %v", err)
		}
		if err := ae.Apply(dev, enc, hdrOut.ColorTexture(), 1.0/60.0); err != nil {
			t.Fatalf("warmup AutoExposure.Apply: %v", err)
		}
		rp := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}}})
		if err := tonePass.DrawTarget(rp, dev, hdrOut, tmOpts); err != nil {
			t.Fatalf("warmup ToneMapPass.DrawTarget: %v", err)
		}
		rp.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
	}

	var uniBuf [render3d.ToneMapUniformSize]byte
	if allocs := testing.AllocsPerRun(100, func() {
		_ = render3d.AppendToneMapUniforms(uniBuf[:0], tmOpts)
	}); allocs != 0 {
		t.Errorf("AppendToneMapUniforms allocs = %v, want 0", allocs)
	}

	// Measure steady-state allocations on our pass code (using a real encoder for WriteBuffer and a noop RenderPassRecorder so NSGo's software command encoder allocations are not attributed to render3d). Wait: verify WriteBuffer itself does not allocate in steady state, and measure SSRPass.Apply, PostStack3D.ApplyScene, AutoExposurePass.Apply, and ToneMapPass.DrawTarget with a single pre-allocated RenderPass!
	var rec noopPassRecorder
	ssrPass := stack.SSR()
	sceneCol := stack.SceneTarget().Color
	sceneDepth := stack.SceneTarget().Depth
	outCol := hdrOut.ColorTexture()

	if allocs := testing.AllocsPerRun(50, func() {
		if err := ssrPass.Apply(dev, &rec, sceneCol, sceneDepth, outCol); err != nil {
			t.Fatalf("SSRPass.Apply: %v", err)
		}
	}); allocs != 0 {
		t.Errorf("SSRPass.Apply steady-state allocs = %v, want 0", allocs)
	}

	if allocs := testing.AllocsPerRun(50, func() {
		if err := stack.ApplyScene(dev, &rec, outCol); err != nil {
			t.Fatalf("PostStack3D.ApplyScene(SSR): %v", err)
		}
	}); allocs != 0 {
		t.Errorf("PostStack3D.ApplyScene(SSR) steady-state allocs = %v, want 0", allocs)
	}

	if allocs := testing.AllocsPerRun(50, func() {
		if err := ae.Apply(dev, &rec, outCol, 1.0/60.0); err != nil {
			t.Fatalf("AutoExposurePass.Apply: %v", err)
		}
	}); allocs != 0 {
		t.Errorf("AutoExposurePass.Apply steady-state allocs = %v, want 0", allocs)
	}

	if allocs := testing.AllocsPerRun(50, func() {
		if err := tonePass.DrawTarget(&rec.pass, dev, hdrOut, tmOpts); err != nil {
			t.Fatalf("ToneMapPass.DrawTarget: %v", err)
		}
	}); allocs != 0 {
		t.Errorf("ToneMapPass.DrawTarget(ColorAdjust+LUT+AutoExposure) steady-state allocs = %v, want 0", allocs)
	}
}

func TestAutoExposureAndSSRValidationAndLifecycle(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	// AutoExposure validation
	for _, tc := range []struct {
		name string
		cfg  render3d.AutoExposure
	}{
		{"nan minEV", render3d.AutoExposure{MinEV: nan, MaxEV: 2}},
		{"inf maxEV", render3d.AutoExposure{MinEV: -2, MaxEV: inf}},
		{"minEV > maxEV", render3d.AutoExposure{MinEV: 3, MaxEV: 1}},
		{"neg speed", render3d.AutoExposure{MinEV: -2, MaxEV: 2, Speed: -1}},
		{"nan speed", render3d.AutoExposure{MinEV: -2, MaxEV: 2, Speed: nan}},
		{"neg scale", render3d.AutoExposure{MinEV: -2, MaxEV: 2, Scale: -0.5}},
		{"inf scale", render3d.AutoExposure{MinEV: -2, MaxEV: 2, Scale: inf}},
	} {
		if err := tc.cfg.Validate(); !errors.Is(err, render3d.ErrInvalidPostProcess) {
			t.Errorf("AutoExposure(%s).Validate = %v, want ErrInvalidPostProcess", tc.name, err)
		}
	}

	// SSRConfig validation
	validSSR := render3d.DefaultSSRConfig()
	for _, tc := range []struct {
		name   string
		mutate func(*render3d.SSRConfig)
	}{
		{"steps too small", func(c *render3d.SSRConfig) { c.MaxSteps = 2 }},
		{"steps too large", func(c *render3d.SSRConfig) { c.MaxSteps = 200 }},
		{"neg binary steps", func(c *render3d.SSRConfig) { c.BinarySteps = -1 }},
		{"binary steps > 8", func(c *render3d.SSRConfig) { c.BinarySteps = 9 }},
		{"neg stride", func(c *render3d.SSRConfig) { c.Stride = -0.1 }},
		{"nan maxDistance", func(c *render3d.SSRConfig) { c.MaxDistance = nan }},
		{"neg depthTol", func(c *render3d.SSRConfig) { c.DepthTolerance = -0.01 }},
		{"inf fadeIn", func(c *render3d.SSRConfig) { c.FadeIn = inf }},
		{"neg fadeOut", func(c *render3d.SSRConfig) { c.FadeOut = -0.2 }},
		{"roughness > 1", func(c *render3d.SSRConfig) { c.RoughnessCutoff = 1.5 }},
		{"neg roughness", func(c *render3d.SSRConfig) { c.RoughnessCutoff = -0.1 }},
		{"intensity > 1", func(c *render3d.SSRConfig) { c.Intensity = 1.2 }},
		{"neg intensity", func(c *render3d.SSRConfig) { c.Intensity = -0.2 }},
		{"bad near/far", func(c *render3d.SSRConfig) { c.Near = 5; c.Far = 2 }},
		{"singular proj", func(c *render3d.SSRConfig) { c.ProjMatrix = math3d.Mat4{0: 1} }},
		{"nan proj", func(c *render3d.SSRConfig) { c.ProjMatrix = math3d.Mat4{0: nan} }},
	} {
		cfg := validSSR
		tc.mutate(&cfg)
		if err := cfg.Validate(); !errors.Is(err, render3d.ErrInvalidPostProcess) {
			t.Errorf("SSRConfig(%s).Validate = %v, want ErrInvalidPostProcess", tc.name, err)
		}
	}

	// Nil receiver safety
	var (
		nilAE  *render3d.AutoExposurePass
		nilSSR *render3d.SSRPass
	)
	if nilAE.Valid() || nilAE.ExposureTexture() != nil || nilAE.Close() != nil {
		t.Error("nil AutoExposurePass methods returned unexpected values")
	}
	nilAE.Reset()
	nilAE.ResetToEV(0)
	if nilSSR.Valid() || nilSSR.Width() != 0 || nilSSR.Height() != 0 || nilSSR.Close() != nil {
		t.Error("nil SSRPass methods returned unexpected values")
	}

	// Nil device & Close idempotency
	if _, err := render3d.NewAutoExposurePass(nil, nil, render3d.AutoExposurePassOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Errorf("NewAutoExposurePass(nil dev) = %v, want ErrDeviceLost", err)
	}
	if _, err := render3d.NewSSRPass(nil, nil, render3d.SSRPassOptions{Width: 16, Height: 16}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Errorf("NewSSRPass(nil dev) = %v, want ErrDeviceLost", err)
	}

	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	ae, err := render3d.NewAutoExposurePass(nil, dev, render3d.AutoExposurePassOptions{})
	if err != nil {
		t.Fatalf("NewAutoExposurePass: %v", err)
	}
	if err := ae.Close(); err != nil {
		t.Fatalf("ae.Close: %v", err)
	}
	if err := ae.Close(); err != nil {
		t.Fatalf("second ae.Close: %v", err)
	}
	if ae.Valid() {
		t.Error("closed AutoExposurePass still reports Valid()")
	}

	ssr, err := render3d.NewSSRPass(nil, dev, render3d.SSRPassOptions{Width: 16, Height: 16})
	if err != nil {
		t.Fatalf("NewSSRPass: %v", err)
	}
	if err := ssr.Close(); err != nil {
		t.Fatalf("ssr.Close: %v", err)
	}
	if err := ssr.Close(); err != nil {
		t.Fatalf("second ssr.Close: %v", err)
	}
	if ssr.Valid() {
		t.Error("closed SSRPass still reports Valid()")
	}

	// AutoExposure EV bounds below -16 must clamp both MinEV and MaxEV inside [-16, 16].
	extremeDark := render3d.AutoExposure{Enabled: true, MinEV: -25, MaxEV: -20, Speed: 1, Scale: 1}
	if got := extremeDark.TargetEV(1.0); got != -16 {
		t.Errorf("extremeDark.TargetEV = %v, want clamped -16", got)
	}
	if got := extremeDark.AdaptEV(0, -20, 1.0); got != -16 {
		t.Errorf("extremeDark.AdaptEV = %v, want clamped -16", got)
	}

	// Unapplied AutoExposurePass bound to ToneMapPass must use neutral 1.0x exposure instead of zeroed -16 EV black.
	freshAE, err := render3d.NewAutoExposurePass(nil, dev, render3d.AutoExposurePassOptions{})
	if err != nil {
		t.Fatalf("NewAutoExposurePass(fresh): %v", err)
	}
	t.Cleanup(func() { _ = freshAE.Close() })
	const tw, th = 16, 16
	hdr, err := render3d.NewHDRTarget(nil, dev, render3d.HDRTargetDesc{Width: tw, Height: th})
	if err != nil {
		t.Fatalf("NewHDRTarget: %v", err)
	}
	t.Cleanup(func() { _ = hdr.Close() })
	tmPass, err := render3d.NewToneMapPass(nil, dev, render3d.ToneMapPassDesc{TargetFormat: dev.SurfaceFormat()})
	if err != nil {
		t.Fatalf("NewToneMapPass: %v", err)
	}
	t.Cleanup(func() { _ = tmPass.Close() })

	renderWithAE := func(aeRef *render3d.AutoExposurePass) color.RGBA {
		enc := dev.BeginEncoder()
		p := enc.BeginRenderPass(hdr.RenderPassDesc(core.RGB(0x808080), 1))
		p.End()
		r := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}}})
		if err := tmPass.DrawTarget(r, dev, hdr, render3d.ToneMapOptions{
			Operator:     render3d.ToneMapNone,
			Exposure:     1.0,
			AutoExposure: aeRef,
		}); err != nil {
			t.Fatalf("ToneMapPass.DrawTarget: %v", err)
		}
		r.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		return sr.Image().RGBAAt(tw/2, th/2)
	}
	fixedPx := renderWithAE(nil)
	unappliedPx := renderWithAE(freshAE)
	if !nearRGB(unappliedPx, fixedPx, 1) {
		t.Errorf("unapplied AutoExposurePass produced %v, want neutral fixed %v", unappliedPx, fixedPx)
	}

	// AutoExposurePass.Apply must sanitize NaN/+Inf HDR pixels without propagating NaN across the mip chain.
	nanTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "ae.nan.hdr",
		Width:     4,
		Height:    4,
		MipLevels: 1,
		Format:    gpu.FormatRGBA16Float,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture nanTex: %v", err)
	}
	t.Cleanup(func() { _ = nanTex.Close() })
	// IEEE 754 binary16: 0x7E00 = quiet NaN, 0x7C00 = +Inf, 0x3C00 = 1.0
	f16Pix := make([]byte, 4*4*8)
	for i := 0; i < 4*4; i++ {
		off := i * 8
		var rBits, gBits, bBits uint16 = 0x3C00, 0x3C00, 0x3C00
		if i%3 == 0 {
			rBits = 0x7E00 // NaN
		} else if i%3 == 1 {
			gBits = 0x7C00 // +Inf
		}
		f16Pix[off+0], f16Pix[off+1] = byte(rBits), byte(rBits>>8)
		f16Pix[off+2], f16Pix[off+3] = byte(gBits), byte(gBits>>8)
		f16Pix[off+4], f16Pix[off+5] = byte(bBits), byte(bBits>>8)
		f16Pix[off+6], f16Pix[off+7] = 0x00, 0x3C
	}
	dev.WriteTextureMip(nanTex, 0, 0, f16Pix, 4*8)
	enc := dev.BeginEncoder()
	if err := freshAE.Apply(dev, enc, nanTex, 1.0/30.0); err != nil {
		t.Fatalf("AutoExposurePass.Apply(NaN/Inf HDR): %v", err)
	}
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	st, err := freshAE.ReadState(dev)
	if err != nil {
		t.Fatalf("ReadState(NaN/Inf HDR): %v", err)
	}
	if math.IsNaN(float64(st.EV)) || math.IsInf(float64(st.EV), 0) || math.IsNaN(float64(st.Exposure)) || math.IsInf(float64(st.Exposure), 0) {
		t.Errorf("AutoExposurePass produced non-finite state on NaN/Inf HDR: %+v", st)
	}

	// PostStack3D.Apply must validate SSR normal texture dimensions and aliasing.
	stack, err := render3d.NewPostStack3D(nil, dev, render3d.PostStack3DOptions{
		Width:        tw,
		Height:       th,
		ColorFormat:  gpu.FormatRGBA16Float,
		DepthFormat:  gpu.FormatDepth32Float,
		OutputFormat: gpu.FormatRGBA8Unorm,
		EnableSSR:    true,
		SSR:          render3d.DefaultSSRConfig(),
	})
	if err != nil {
		t.Fatalf("NewPostStack3D: %v", err)
	}
	t.Cleanup(func() { _ = stack.Close() })
	wrongSizeNormal, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "ssr.bad.normal",
		Width:     8,
		Height:    8,
		MipLevels: 1,
		Format:    gpu.FormatRGBA8Unorm,
		Usage:     gpu.TextureSampled,
	})
	if err != nil {
		t.Fatalf("CreateTexture wrongSizeNormal: %v", err)
	}
	t.Cleanup(func() { _ = wrongSizeNormal.Close() })
	stack.SetSSRNormalTexture(wrongSizeNormal)
	encBad := dev.BeginEncoder()
	if err := stack.ApplyScene(dev, encBad, nil); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Errorf("PostStack3D.ApplyScene(wrong-size SSR normal) = %v, want ErrInvalidPostProcess", err)
	}
	_ = encBad.Finish()
}

func meanLuma(img *image.RGBA) float64 {
	b := img.Bounds()
	var sum float64
	n := float64(b.Dx() * b.Dy())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			sum += (0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)) / 255.0
		}
	}
	return sum / n
}

// TestGenerateGradingSSRScreenshots writes before.png and after.png into SCREENSHOT_OUT_DIR when that environment variable is set, rendering the same glossy-floor 3D scene before (fixed tone mapping, no SSR, no color grading) and after (SSR + auto exposure + cinematic .cube LUT + color adjustments).
func TestGenerateGradingSSRScreenshots(t *testing.T) {
	dir := os.Getenv("SCREENSHOT_OUT_DIR")
	if dir == "" {
		t.Skip("set SCREENSHOT_OUT_DIR to write before/after comparison PNGs")
	}
	const w, h = 320, 180
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.25, Z: 3.4}, math3d.DegToRad(48), float32(w)/float32(h), 0.2, 30)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.45, Z: -1.5}, math3d.Vec3Up())

	ssrCfg := render3d.SSRConfigFromCamera(cam)
	ssrCfg.MaxSteps = 40
	ssrCfg.Stride = 0.16
	ssrCfg.MaxDistance = 11.0
	ssrCfg.DepthTolerance = 0.2
	ssrCfg.FadeIn = 0.02
	ssrCfg.FadeOut = 0.15
	ssrCfg.Intensity = 0.85

	stack, err := render3d.NewPostStack3D(nil, dev, render3d.PostStack3DOptions{
		Width:        w,
		Height:       h,
		ColorFormat:  gpu.FormatRGBA16Float,
		DepthFormat:  gpu.FormatDepth32Float,
		OutputFormat: gpu.FormatRGBA16Float,
		EnableSSR:    false,
		SSR:          ssrCfg,
	})
	if err != nil {
		t.Fatalf("NewPostStack3D: %v", err)
	}
	t.Cleanup(func() { _ = stack.Close() })

	hdrOut, err := render3d.NewHDRTarget(nil, dev, render3d.HDRTargetDesc{Width: w, Height: h})
	if err != nil {
		t.Fatalf("NewHDRTarget: %v", err)
	}
	t.Cleanup(func() { _ = hdrOut.Close() })

	ae, err := render3d.NewAutoExposurePass(nil, dev, render3d.AutoExposurePassOptions{
		Config: render3d.AutoExposure{Enabled: true, MinEV: -2.0, MaxEV: 2.0, Speed: 3.0, Scale: 1.15},
	})
	if err != nil {
		t.Fatalf("NewAutoExposurePass: %v", err)
	}
	t.Cleanup(func() { _ = ae.Close() })

	cubeLUT, err := render3d.ParseCubeLUT([]byte(buildStylizedCubeLUTText(16)))
	if err != nil {
		t.Fatalf("ParseCubeLUT: %v", err)
	}
	lutTex, err := render3d.UploadCubeLUT(nil, dev, cubeLUT, false)
	if err != nil {
		t.Fatalf("UploadCubeLUT: %v", err)
	}
	t.Cleanup(func() { _ = lutTex.Close() })

	tonePass, err := render3d.NewToneMapPass(nil, dev, render3d.ToneMapPassDesc{TargetFormat: dev.SurfaceFormat()})
	if err != nil {
		t.Fatalf("NewToneMapPass: %v", err)
	}
	t.Cleanup(func() { _ = tonePass.Close() })

	sp := newPost3dScenePipeline(t, nil, dev, stack.ColorFormat(), stack.DepthFormat())
	t.Cleanup(func() { _ = sp.cam.Close() })
	sp.cam.WriteCamera(cam)

	verts := buildGlossyFloorSceneVerts()
	vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageVertex, Data: post3dPackFloats(verts)})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	t.Cleanup(func() { _ = vb.Close() })

	renderOut := func(enableSSR, useAutoExp bool, adj render3d.ColorAdjust) *image.RGBA {
		if err := stack.SetSSR(enableSSR, ssrCfg); err != nil {
			t.Fatalf("SetSSR: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := stack.BeginScenePass(enc, core.RGB(0x0b1220))
		sp.draw(pass, vb, uint32(len(verts)/10))
		pass.End()
		if err := stack.ApplyScene(dev, enc, hdrOut.ColorTexture()); err != nil {
			t.Fatalf("ApplyScene: %v", err)
		}
		var aeRef *render3d.AutoExposurePass
		if useAutoExp {
			ae.Reset()
			if err := ae.Apply(dev, enc, hdrOut.ColorTexture(), 1.0/30.0); err != nil {
				t.Fatalf("AutoExposure.Apply: %v", err)
			}
			aeRef = ae
		}
		resolve := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}}})
		if err := tonePass.DrawTarget(resolve, dev, hdrOut, render3d.ToneMapOptions{
			Operator:     render3d.ToneMapACES,
			Exposure:     1.0,
			AutoExposure: aeRef,
			Adjust:       adj,
		}); err != nil {
			t.Fatalf("ToneMapPass.DrawTarget: %v", err)
		}
		resolve.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		return cloneRGBA(sr.Image())
	}

	beforeImg := renderOut(false, false, render3d.ColorAdjust{})
	afterImg := renderOut(true, true, render3d.ColorAdjust{
		Brightness:  1.05,
		Contrast:    1.12,
		Saturation:  1.15,
		LUT:         lutTex,
		LUTStrength: 0.85,
	})

	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	for name, img := range map[string]*image.RGBA{"before.png": beforeImg, "after.png": afterImg} {
		var buf bytes.Buffer
		enc := &png.Encoder{CompressionLevel: png.BestCompression}
		if err := enc.Encode(&buf, img); err != nil {
			t.Fatalf("Encode %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644); err != nil {
			t.Fatalf("WriteFile %s: %v", name, err)
		}
	}
}

func TestSSRHalfResAndAnisotropicRoughnessBlur(t *testing.T) {
	// Validate RoughnessBlur rejects negative and non-finite values.
	badNeg := render3d.DefaultSSRConfig()
	badNeg.RoughnessBlur = -0.1
	if !errors.Is(badNeg.Validate(), render3d.ErrInvalidPostProcess) {
		t.Fatalf("expected ErrInvalidPostProcess for negative RoughnessBlur, got %v", badNeg.Validate())
	}
	badNaN := render3d.DefaultSSRConfig()
	badNaN.RoughnessBlur = float32(math.NaN())
	if !errors.Is(badNaN.Validate(), render3d.ErrInvalidPostProcess) {
		t.Fatalf("expected ErrInvalidPostProcess for NaN RoughnessBlur, got %v", badNaN.Validate())
	}

	// Odd viewport dimensions exercise floor(w/2) x floor(h/2) half-res target allocation and bilinear upsampling.
	const w, h = 97, 73
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.15, Z: 3.2}, math3d.DegToRad(50), float32(w)/float32(h), 0.2, 30)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.35, Z: -1.5}, math3d.Vec3Up())

	ssrCfg := render3d.SSRConfigFromCamera(cam)
	ssrCfg.MaxSteps = 40
	ssrCfg.Stride = 0.16
	ssrCfg.MaxDistance = 10.0
	ssrCfg.DepthTolerance = 0.2
	ssrCfg.Intensity = 0.85
	ssrCfg.HalfRes = true
	ssrCfg.RoughnessBlur = 1.0

	stack, err := render3d.NewPostStack3D(nil, dev, render3d.PostStack3DOptions{
		Width:        w,
		Height:       h,
		ColorFormat:  gpu.FormatRGBA16Float,
		DepthFormat:  gpu.FormatDepth32Float,
		OutputFormat: gpu.FormatRGBA8Unorm,
		EnableSSR:    true,
		SSR:          ssrCfg,
	})
	if err != nil {
		t.Fatalf("NewPostStack3D(HalfRes SSR): %v", err)
	}
	t.Cleanup(func() { _ = stack.Close() })

	sp := newPost3dScenePipeline(t, nil, dev, stack.ColorFormat(), stack.DepthFormat())
	t.Cleanup(func() { _ = sp.cam.Close() })
	sp.cam.WriteCamera(cam)

	verts := buildGlossyFloorSceneVerts()
	vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{Label: "ssr.half.verts", Usage: gpu.UsageVertex, Data: post3dPackFloats(verts)})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	t.Cleanup(func() { _ = vb.Close() })

	renderFrame := func() *image.RGBA {
		enc := dev.BeginEncoder()
		pass := stack.BeginScenePass(enc, core.RGB(0x0a101d))
		sp.draw(pass, vb, uint32(len(verts)/10))
		pass.End()
		if err := stack.ApplyScene(dev, enc, nil); err != nil {
			t.Fatalf("ApplyScene: %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return cloneRGBA(sr.Image())
	}

	halfAnisoImg := renderFrame()

	// Disable SSR for unreflected baseline and verify HalfRes + RoughnessBlur added strong floor reflections.
	if err := stack.SetSSR(false, render3d.SSRConfig{}); err != nil {
		t.Fatalf("SetSSR(false): %v", err)
	}
	baseImg := renderFrame()

	floorDiff := 0
	for y := h * 2 / 3; y < h-4; y++ {
		for x := 8; x < w-8; x++ {
			a, b := halfAnisoImg.RGBAAt(x, y), baseImg.RGBAAt(x, y)
			floorDiff = max(floorDiff, max(int(absDiffU8(a.R, b.R)), max(int(absDiffU8(a.G, b.G)), int(absDiffU8(a.B, b.B)))))
		}
	}
	if floorDiff < 40 {
		t.Fatalf("HalfRes + RoughnessBlur floor max diff = %d, want >= 40", floorDiff)
	}

	// Verify runtime toggle back to FullRes and Resize recreate/release half-res target cleanly.
	if !stack.SSR().Valid() {
		t.Fatalf("expected SSRPass.Valid() == true in HalfRes mode")
	}
	fullCfg := ssrCfg
	fullCfg.HalfRes = false
	fullCfg.RoughnessBlur = 0
	if err := stack.SetSSR(true, fullCfg); err != nil {
		t.Fatalf("SetSSR(FullRes): %v", err)
	}
	if !stack.SSR().Valid() {
		t.Fatalf("expected SSRPass.Valid() == true after switching to FullRes")
	}
	_ = renderFrame()

	if err := stack.SetSSR(true, ssrCfg); err != nil {
		t.Fatalf("SetSSR(HalfRes again): %v", err)
	}
	if err := stack.SSR().Resize(dev, w, h); err != nil {
		t.Fatalf("SSRPass.Resize: %v", err)
	}
	if !stack.SSR().Valid() {
		t.Fatalf("expected SSRPass.Valid() == true after HalfRes Resize")
	}
	_ = renderFrame()
}

const ssrScreenshotNormalRoughWGSL = render3d.CameraWGSL + `
struct SSRNRIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) color: vec4<f32>,
}

struct SSRNROut {
	@builtin(position) clip: vec4<f32>,
	@location(0) view_n: vec3<f32>,
	@location(1) roughness: f32,
}

@vertex
fn vs_nr(in: SSRNRIn) -> SSRNROut {
	var out: SSRNROut;
	out.clip = camera.view_proj * vec4<f32>(in.pos, 1.0);
	out.view_n = (camera.view * vec4<f32>(in.normal, 0.0)).xyz;
	out.roughness = in.color.a;
	return out;
}

@fragment
fn fs_nr(in: SSRNROut) -> @location(0) vec4<f32> {
	let n = normalize(in.view_n);
	return vec4<f32>(n * 0.5 + vec3<f32>(0.5, 0.5, 0.5), clamp(in.roughness, 0.0, 1.0));
}
`

func buildWetStreetSSRSceneVerts() (sceneVerts, normRoughVerts []float32) {
	addQuad := func(a, b, c, d, n math3d.Vec3, col [3]float32, rough float32) {
		sceneVerts = post3dAppendQuad(sceneVerts, a, b, c, d, n, col, 1.0)
		normRoughVerts = post3dAppendQuad(normRoughVerts, a, b, c, d, n, col, rough)
	}
	addBox := func(center, half math3d.Vec3, col [3]float32, mode, rough float32) {
		sceneVerts = post3dAppendBox(sceneVerts, center, half, col, mode)
		normRoughVerts = post3dAppendBox(normRoughVerts, center, half, col, rough)
	}

	// Dark wet-asphalt roadway at y = 0 (semi-glossy wet pavement roughness = 0.22).
	addQuad(
		math3d.Vec3{X: -6.5, Y: 0, Z: 6}, math3d.Vec3{X: 6.5, Y: 0, Z: 6},
		math3d.Vec3{X: 6.5, Y: 0, Z: -10}, math3d.Vec3{X: -6.5, Y: 0, Z: -10},
		math3d.Vec3Up(), [3]float32{0.032, 0.040, 0.060}, 0.22)
	// Matte night building silhouettes behind the storefront signs (roughness = 0.90 >= RoughnessCutoff).
	addBox(math3d.Vec3{X: -3.2, Y: 1.4, Z: -4.8}, math3d.Vec3{X: 1.2, Y: 1.4, Z: 0.4}, [3]float32{0.05, 0.065, 0.10}, 0.5, 0.90)
	addBox(math3d.Vec3{X: 0.0, Y: 1.8, Z: -5.4}, math3d.Vec3{X: 1.5, Y: 1.8, Z: 0.4}, [3]float32{0.045, 0.06, 0.095}, 0.5, 0.90)
	addBox(math3d.Vec3{X: 3.1, Y: 1.5, Z: -4.9}, math3d.Vec3{X: 1.2, Y: 1.5, Z: 0.4}, [3]float32{0.05, 0.065, 0.10}, 0.5, 0.90)

	type signPillar struct {
		x, z, halfW, halfH float32
		frame              [3]float32
		neon               [3]float32
		accent             [3]float32
	}
	signs := []signPillar{
		{x: -1.70, z: -1.75, halfW: 0.34, halfH: 1.05, frame: [3]float32{0.09, 0.06, 0.10}, neon: [3]float32{2.6, 0.28, 0.55}, accent: [3]float32{3.0, 1.9, 1.4}},
		{x: -0.56, z: -2.15, halfW: 0.34, halfH: 1.25, frame: [3]float32{0.05, 0.09, 0.13}, neon: [3]float32{0.20, 2.05, 2.75}, accent: [3]float32{1.8, 2.9, 3.2}},
		{x: 0.58, z: -1.95, halfW: 0.34, halfH: 1.12, frame: [3]float32{0.11, 0.08, 0.05}, neon: [3]float32{2.85, 1.65, 0.22}, accent: [3]float32{3.2, 2.8, 1.5}},
		{x: 1.72, z: -1.65, halfW: 0.34, halfH: 0.98, frame: [3]float32{0.05, 0.10, 0.08}, neon: [3]float32{0.24, 2.35, 1.30}, accent: [3]float32{1.8, 3.1, 2.2}},
	}
	for _, s := range signs {
		// Matte sign housing resting on the wet pavement (roughness = 0.88 skips self-SSR on vertical walls).
		addBox(
			math3d.Vec3{X: s.x, Y: s.halfH, Z: s.z},
			math3d.Vec3{X: s.halfW, Y: s.halfH, Z: 0.28},
			s.frame, 0.5, 0.88)
		for band := 0; band < 4; band++ {
			by := 0.30 + float32(band)*(s.halfH*0.44)
			col := s.neon
			if band%2 == 1 {
				col = s.accent
			}
			addBox(
				math3d.Vec3{X: s.x, Y: by, Z: s.z + 0.04},
				math3d.Vec3{X: s.halfW * 0.84, Y: 0.10, Z: 0.27},
				col, 1.0, 0.88)
		}
	}
	return sceneVerts, normRoughVerts
}

// TestGenerateSSRHalfResAnisoScreenshots writes before.png (full-res 1-tap sharp mirror SSR) and after.png (HalfRes premultiplied SSR + 6-tap anisotropic GGX RoughnessBlur) into SCREENSHOT_OUT_DIR when set.
func TestGenerateSSRHalfResAnisoScreenshots(t *testing.T) {
	dir := os.Getenv("SCREENSHOT_OUT_DIR")
	if dir == "" {
		t.Skip("set SCREENSHOT_OUT_DIR to write before/after HalfRes + anisotropic SSR PNGs")
	}
	const w, h = 480, 270
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.08, Z: 3.35}, math3d.DegToRad(48), float32(w)/float32(h), 0.2, 30)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.32, Z: -1.8}, math3d.Vec3Up())

	baseSSR := render3d.SSRConfigFromCamera(cam)
	baseSSR.MaxSteps = 56
	baseSSR.BinarySteps = 6
	baseSSR.Stride = 0.12
	baseSSR.MaxDistance = 12.0
	baseSSR.DepthTolerance = 0.22
	baseSSR.FadeIn = 0.02
	baseSSR.FadeOut = 0.16
	baseSSR.RoughnessCutoff = 0.65
	baseSSR.Intensity = 0.92

	stack, err := render3d.NewPostStack3D(nil, dev, render3d.PostStack3DOptions{
		Width:        w,
		Height:       h,
		ColorFormat:  gpu.FormatRGBA16Float,
		DepthFormat:  gpu.FormatDepth32Float,
		OutputFormat: gpu.FormatRGBA16Float,
		EnableSSR:    true,
		SSR:          baseSSR,
	})
	if err != nil {
		t.Fatalf("NewPostStack3D: %v", err)
	}
	t.Cleanup(func() { _ = stack.Close() })

	normTarget, err := render3d.NewHDRTarget(nil, dev, render3d.HDRTargetDesc{
		Width:       w,
		Height:      h,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewHDRTarget(normTarget): %v", err)
	}
	t.Cleanup(func() { _ = normTarget.Close() })
	stack.SetSSRNormalTexture(normTarget.ColorTexture())

	hdrOut, err := render3d.NewHDRTarget(nil, dev, render3d.HDRTargetDesc{Width: w, Height: h})
	if err != nil {
		t.Fatalf("NewHDRTarget: %v", err)
	}
	t.Cleanup(func() { _ = hdrOut.Close() })

	tonePass, err := render3d.NewToneMapPass(nil, dev, render3d.ToneMapPassDesc{TargetFormat: dev.SurfaceFormat()})
	if err != nil {
		t.Fatalf("NewToneMapPass: %v", err)
	}
	t.Cleanup(func() { _ = tonePass.Close() })

	sp := newPost3dScenePipeline(t, nil, dev, stack.ColorFormat(), stack.DepthFormat())
	t.Cleanup(func() { _ = sp.cam.Close() })
	sp.cam.WriteCamera(cam)

	nrMod, err := gpu.CompileWGSL(ssrScreenshotNormalRoughWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL(nr): %v", err)
	}
	nrPipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:    "ssr.screenshot.nr.pipe",
		Vertex:   gpu.ShaderStage{Module: nrMod, EntryPoint: "vs_nr"},
		Fragment: gpu.ShaderStage{Module: nrMod, EntryPoint: "fs_nr"},
		Layouts:  []*gpu.BindGroupLayout{render3d.CameraGroup: sp.cam.Layout()},
		VertexBuffers: []gpu.VertexBufferLayout{{
			Stride: 10 * 4,
			Attributes: []gpu.VertexAttribute{
				{Location: 0, Offset: 0, Format: gpu.VertexFloat32x3},
				{Location: 1, Offset: 3 * 4, Format: gpu.VertexFloat32x3},
				{Location: 2, Offset: 6 * 4, Format: gpu.VertexFloat32x4},
			},
		}},
		Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
		DepthStencil: &gpu.DepthStencilState{
			Format:       normTarget.DepthFormat(),
			DepthWrite:   true,
			DepthCompare: gpu.CompareLess,
		},
		Targets: []gpu.ColorTargetState{{Format: normTarget.Format(), WriteMask: gpu.ColorWriteAll}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline(nr): %v", err)
	}
	t.Cleanup(func() { _ = nrPipe.Close() })

	verts, nrVerts := buildWetStreetSSRSceneVerts()
	vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageVertex, Data: post3dPackFloats(verts)})
	if err != nil {
		t.Fatalf("CreateBuffer(vb): %v", err)
	}
	t.Cleanup(func() { _ = vb.Close() })
	nrVB, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageVertex, Data: post3dPackFloats(nrVerts)})
	if err != nil {
		t.Fatalf("CreateBuffer(nrVB): %v", err)
	}
	t.Cleanup(func() { _ = nrVB.Close() })

	// Pre-render view-space normal + roughness G-buffer once (sky clears to roughness 1.0).
	{
		enc := dev.BeginEncoder()
		np := enc.BeginRenderPass(normTarget.RenderPassDesc(core.RGBA(0x8080ff, 1), 1))
		np.SetPipeline(nrPipe)
		np.SetBindGroup(render3d.CameraGroup, sp.cam.BindGroup())
		np.SetVertexBuffer(0, nrVB, 0)
		np.Draw(uint32(len(nrVerts)/10), 0)
		np.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
	}

	renderVariant := func(halfRes bool, roughnessBlur float32) *image.RGBA {
		cfg := baseSSR
		cfg.HalfRes = halfRes
		cfg.RoughnessBlur = roughnessBlur
		if err := stack.SetSSR(true, cfg); err != nil {
			t.Fatalf("SetSSR(half=%v, blur=%.2f): %v", halfRes, roughnessBlur, err)
		}
		enc := dev.BeginEncoder()
		pass := stack.BeginScenePass(enc, core.RGB(0x060913))
		sp.draw(pass, vb, uint32(len(verts)/10))
		pass.End()
		if err := stack.ApplyScene(dev, enc, hdrOut.ColorTexture()); err != nil {
			t.Fatalf("ApplyScene: %v", err)
		}
		resolve := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}}})
		if err := tonePass.DrawTarget(resolve, dev, hdrOut, render3d.ToneMapOptions{
			Operator: render3d.ToneMapACES,
			Exposure: 1.05,
		}); err != nil {
			t.Fatalf("ToneMapPass.DrawTarget: %v", err)
		}
		resolve.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return cloneRGBA(sr.Image())
	}

	beforeImg := renderVariant(false, 0)
	afterImg := renderVariant(true, 0.95)

	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	for name, img := range map[string]*image.RGBA{"before.png": beforeImg, "after.png": afterImg} {
		var buf bytes.Buffer
		enc := &png.Encoder{CompressionLevel: png.BestCompression}
		if err := enc.Encode(&buf, img); err != nil {
			t.Fatalf("Encode %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644); err != nil {
			t.Fatalf("WriteFile %s: %v", name, err)
		}
	}
}

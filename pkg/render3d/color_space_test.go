package render3d_test

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestColorSpaceMetadataAndGPUMapping(t *testing.T) {
	want := []struct {
		cs      render3d.ColorSpace
		name    string
		hdr     bool
		linear  bool
		wideGam bool
	}{
		{render3d.ColorSpaceAuto, "auto", false, false, false},
		{render3d.ColorSpaceLinearSRGB, "linear-srgb", false, true, false},
		{render3d.ColorSpaceSRGB, "srgb", false, false, false},
		{render3d.ColorSpaceLinearDisplayP3, "linear-display-p3", false, true, true},
		{render3d.ColorSpaceDisplayP3, "display-p3", false, false, true},
		{render3d.ColorSpaceExtendedLinearSRGB, "extended-linear-srgb", true, true, true},
		{render3d.ColorSpaceHDR10PQ, "hdr10-pq", true, false, true},
		{render3d.ColorSpaceHDR10HLG, "hdr10-hlg", true, false, true},
	}
	for _, tc := range want {
		if !tc.cs.Valid() {
			t.Errorf("%v.Valid() = false, want true", tc.cs)
		}
		if got := tc.cs.String(); got != tc.name {
			t.Errorf("%v.String() = %q, want %q", tc.cs, got, tc.name)
		}
		if tc.cs.IsHDR() != tc.hdr || tc.cs.IsLinear() != tc.linear || tc.cs.IsWideGamut() != tc.wideGam {
			t.Errorf("%s flags = (hdr:%v, lin:%v, wide:%v), want (%v, %v, %v)",
				tc.name, tc.cs.IsHDR(), tc.cs.IsLinear(), tc.cs.IsWideGamut(), tc.hdr, tc.linear, tc.wideGam)
		}
	}
	bad := render3d.ColorSpace(99)
	if bad.Valid() || bad.String() != "unknown" {
		t.Errorf("invalid ColorSpace: valid=%v name=%q", bad.Valid(), bad.String())
	}

	gpuMap := map[gpu.ColorSpace]render3d.ColorSpace{
		gpu.ColorSpaceDefault:            render3d.ColorSpaceSRGB,
		gpu.ColorSpaceSRGB:               render3d.ColorSpaceSRGB,
		gpu.ColorSpaceDisplayP3:          render3d.ColorSpaceDisplayP3,
		gpu.ColorSpaceExtendedLinearSRGB: render3d.ColorSpaceExtendedLinearSRGB,
		gpu.ColorSpaceHDR10PQ:            render3d.ColorSpaceHDR10PQ,
		gpu.ColorSpaceHDR10HLG:           render3d.ColorSpaceHDR10HLG,
		gpu.ColorSpace(255):              render3d.ColorSpaceSRGB,
	}
	for in, wantCS := range gpuMap {
		if got := render3d.ColorSpaceFromGPU(in); got != wantCS {
			t.Errorf("ColorSpaceFromGPU(%v) = %v, want %v", in, got, wantCS)
		}
	}

	// Verify auto-adaptation and hardware-sRGB no-double-gamma resolution rules.
	resolveCases := []struct {
		name   string
		opts   render3d.ToneMapOptions
		surfCS gpu.ColorSpace
		dstFmt gpu.TextureFormat
		want   render3d.ColorSpace
	}{
		{"auto srgb unorm", render3d.DefaultToneMapOptions(), gpu.ColorSpaceSRGB, gpu.FormatRGBA8Unorm, render3d.ColorSpaceSRGB},
		{"auto srgb hw-srgb", render3d.DefaultToneMapOptions(), gpu.ColorSpaceSRGB, gpu.FormatRGBA8UnormSRGB, render3d.ColorSpaceLinearSRGB},
		{"auto p3 unorm", render3d.DefaultToneMapOptions(), gpu.ColorSpaceDisplayP3, gpu.FormatRGBA8Unorm, render3d.ColorSpaceDisplayP3},
		{"auto p3 hw-srgb", render3d.DefaultToneMapOptions(), gpu.ColorSpaceDisplayP3, gpu.FormatRGBA8UnormSRGB, render3d.ColorSpaceLinearDisplayP3},
		{"auto scrgb float16", render3d.DefaultToneMapOptions(), gpu.ColorSpaceExtendedLinearSRGB, gpu.FormatRGBA16Float, render3d.ColorSpaceExtendedLinearSRGB},
		{"auto scrgb fallback on unorm", render3d.DefaultToneMapOptions(), gpu.ColorSpaceExtendedLinearSRGB, gpu.FormatRGBA8Unorm, render3d.ColorSpaceSRGB},
		{"auto pq rgb10a2", render3d.DefaultToneMapOptions(), gpu.ColorSpaceHDR10PQ, gpu.FormatRGB10A2Unorm, render3d.ColorSpaceHDR10PQ},
		{"auto pq float16", render3d.DefaultToneMapOptions(), gpu.ColorSpaceHDR10PQ, gpu.FormatRGBA16Float, render3d.ColorSpaceHDR10PQ},
		{"auto pq fallback on rgba8 unorm", render3d.DefaultToneMapOptions(), gpu.ColorSpaceHDR10PQ, gpu.FormatRGBA8Unorm, render3d.ColorSpaceSRGB},
		{"auto pq fallback on bgra8 unorm", render3d.DefaultToneMapOptions(), gpu.ColorSpaceHDR10PQ, gpu.FormatBGRA8Unorm, render3d.ColorSpaceSRGB},
		{"auto hlg rgb10a2", render3d.DefaultToneMapOptions(), gpu.ColorSpaceHDR10HLG, gpu.FormatRGB10A2Unorm, render3d.ColorSpaceHDR10HLG},
		{"auto hlg float16", render3d.DefaultToneMapOptions(), gpu.ColorSpaceHDR10HLG, gpu.FormatRGBA16Float, render3d.ColorSpaceHDR10HLG},
		{"auto hlg fallback on rgba8 unorm", render3d.DefaultToneMapOptions(), gpu.ColorSpaceHDR10HLG, gpu.FormatRGBA8Unorm, render3d.ColorSpaceSRGB},
		{"auto pq fallback on hw-srgb", render3d.DefaultToneMapOptions(), gpu.ColorSpaceHDR10PQ, gpu.FormatRGBA8UnormSRGB, render3d.ColorSpaceLinearSRGB},
		{"explicit pq on rgba8 unorm honored", render3d.ToneMapOptions{OutputColorSpace: render3d.ColorSpaceHDR10PQ}, gpu.ColorSpaceSRGB, gpu.FormatRGBA8Unorm, render3d.ColorSpaceHDR10PQ},
		{"explicit hlg on rgba8 unorm honored", render3d.ToneMapOptions{OutputColorSpace: render3d.ColorSpaceHDR10HLG}, gpu.ColorSpaceSRGB, gpu.FormatRGBA8Unorm, render3d.ColorSpaceHDR10HLG},
		{"explicit p3 on hw-srgb avoids double gamma", render3d.ToneMapOptions{OutputColorSpace: render3d.ColorSpaceDisplayP3}, gpu.ColorSpaceSRGB, gpu.FormatRGBA8UnormSRGB, render3d.ColorSpaceLinearDisplayP3},
		{"explicit linear flag with p3", render3d.ToneMapOptions{OutputColorSpace: render3d.ColorSpaceDisplayP3, LinearOutput: true}, gpu.ColorSpaceSRGB, gpu.FormatRGBA16Float, render3d.ColorSpaceLinearDisplayP3},
		{"legacy linear output", render3d.ToneMapOptions{LinearOutput: true}, gpu.ColorSpaceDisplayP3, gpu.FormatRGBA16Float, render3d.ColorSpaceLinearSRGB},
	}
	for _, tc := range resolveCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := render3d.ResolveColorSpace(tc.opts, tc.surfCS, tc.dstFmt); got != tc.want {
				t.Errorf("ResolveColorSpace = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestGamutMatricesAndTransferFunctions(t *testing.T) {
	white := math3d.Vec3{X: 1, Y: 1, Z: 1}
	black := math3d.Vec3{}
	if got := render3d.LinearSRGBToDisplayP3(white); !got.ApproxEqual(white, 1e-6) {
		t.Errorf("LinearSRGBToDisplayP3(white) = %v", got)
	}
	if got := render3d.LinearSRGBToRec2020(white); !got.ApproxEqual(white, 1e-6) {
		t.Errorf("LinearSRGBToRec2020(white) = %v", got)
	}
	if got := render3d.LinearSRGBToDisplayP3(black); got != black {
		t.Errorf("LinearSRGBToDisplayP3(black) = %v", got)
	}
	if got := render3d.LinearSRGBToRec2020(black); got != black {
		t.Errorf("LinearSRGBToRec2020(black) = %v", got)
	}

	samples := []math3d.Vec3{
		{X: 1, Y: 0, Z: 0},
		{X: 0, Y: 1, Z: 0},
		{X: 0, Y: 0, Z: 1},
		{X: 0.72, Y: 0.31, Z: 0.14},
		{X: 0.05, Y: 0.88, Z: 0.63},
		{X: 1.5, Y: -0.05, Z: 0.25},
	}
	for _, c := range samples {
		p3 := render3d.LinearSRGBToDisplayP3(c)
		backP3 := render3d.DisplayP3ToLinearSRGB(p3)
		if !backP3.ApproxEqual(c, 1e-5) {
			t.Errorf("Display-P3 round-trip(%v) = %v", c, backP3)
		}
		r2020 := render3d.LinearSRGBToRec2020(c)
		back2020 := render3d.Rec2020ToLinearSRGB(r2020)
		if !back2020.ApproxEqual(c, 1e-5) {
			t.Errorf("Rec.2020 round-trip(%v) = %v", c, back2020)
		}
	}

	// Pure Display-P3 red lies outside Rec.709 (negative G and B in linear sRGB).
	p3RedInSRGB := render3d.DisplayP3ToLinearSRGB(math3d.Vec3{X: 1, Y: 0, Z: 0})
	if !(p3RedInSRGB.X > 1.2 && p3RedInSRGB.Y < 0 && p3RedInSRGB.Z < 0) {
		t.Errorf("DisplayP3ToLinearSRGB(red) = %v, want R>1.2 and G,B<0", p3RedInSRGB)
	}

	// PQ reference values (ITU-R BT.2408 / SMPTE ST 2084).
	if got := render3d.LinearToPQChannel(203.0 / 10000.0); !(math.Abs(float64(got)-0.580689) <= 1e-4) {
		t.Errorf("LinearToPQ(203 nits) = %v, want ~0.580689", got)
	}
	if got := render3d.LinearToPQChannel(1000.0 / 10000.0); !(math.Abs(float64(got)-0.751827) <= 1e-4) {
		t.Errorf("LinearToPQ(1000 nits) = %v, want ~0.751827", got)
	}
	if got := render3d.LinearToPQChannel(-1); got != 0 {
		t.Errorf("LinearToPQ(-1) = %v, want 0", got)
	}
	if got := render3d.LinearToPQChannel(float32(math.NaN())); got != 0 {
		t.Errorf("LinearToPQ(NaN) = %v, want 0", got)
	}
	if got := render3d.PQToLinearChannel(float32(math.NaN())); got != 0 {
		t.Errorf("PQToLinear(NaN) = %v, want 0", got)
	}
	for i := 0; i <= 500; i++ {
		v := float32(i) / 500.0
		pq := render3d.LinearToPQChannel(v)
		back := render3d.PQToLinearChannel(pq)
		if !(math.Abs(float64(back-v)) <= 2e-4) {
			t.Fatalf("PQ round-trip failed at %v: pq=%v back=%v", v, pq, back)
		}
	}

	// HLG reference values (ARIB STD-B67 / ITU-R BT.2100).
	if got := render3d.LinearToHLGChannel(1.0 / 12.0); !(math.Abs(float64(got)-0.5) <= 1e-5) {
		t.Errorf("LinearToHLG(1/12) = %v, want 0.5", got)
	}
	if got := render3d.LinearToHLGChannel(1.0); !(math.Abs(float64(got)-1.0) <= 1e-5) {
		t.Errorf("LinearToHLG(1.0) = %v, want 1.0", got)
	}
	if got := render3d.LinearToHLGChannel(float32(math.NaN())); got != 0 {
		t.Errorf("LinearToHLG(NaN) = %v, want 0", got)
	}
	if got := render3d.HLGToLinearChannel(float32(math.NaN())); got != 0 {
		t.Errorf("HLGToLinear(NaN) = %v, want 0", got)
	}
	for i := 0; i <= 500; i++ {
		v := float32(i) / 500.0
		hlg := render3d.LinearToHLGChannel(v)
		back := render3d.HLGToLinearChannel(hlg)
		if !(math.Abs(float64(back-v)) <= 1e-4) {
			t.Fatalf("HLG round-trip failed at %v: hlg=%v back=%v", v, hlg, back)
		}
	}
	v3 := math3d.Vec3{X: 0.02, Y: 0.25, Z: 0.85}
	if back := render3d.PQToLinear(render3d.LinearToPQ(v3)); !back.ApproxEqual(v3, 2e-4) {
		t.Errorf("PQ Vec3 round-trip = %v, want %v", back, v3)
	}
	if back := render3d.HLGToLinear(render3d.LinearToHLG(v3)); !back.ApproxEqual(v3, 1e-4) {
		t.Errorf("HLG Vec3 round-trip = %v, want %v", back, v3)
	}
}

func TestExtendedColorAdjustSemantics(t *testing.T) {
	// Go zero-value ColorAdjust must be an exact identity no-op.
	var zero render3d.ColorAdjust
	sample := math3d.Vec3{X: 0.62, Y: 0.41, Z: 0.23}
	if got := zero.ApplyLinear(sample); got != sample {
		t.Errorf("zero ColorAdjust.ApplyLinear = %v, want %v", got, sample)
	}
	if got := zero.Apply(sample); got != sample {
		t.Errorf("zero ColorAdjust.Apply = %v, want %v", got, sample)
	}
	if coeffs := render3d.WhiteBalanceLMSCoeffs(0, 0); coeffs != (math3d.Vec3{X: 1, Y: 1, Z: 1}) {
		t.Errorf("WhiteBalanceLMSCoeffs(0, 0) = %v, want (1,1,1)", coeffs)
	}

	// White balance directionality on neutral gray.
	gray := math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}
	warm := (render3d.ColorAdjust{Temperature: 0.7}).ApplyLinear(gray)
	if !(warm.X > warm.Z+0.05) {
		t.Errorf("warm white balance = %v, want R > B", warm)
	}
	cool := (render3d.ColorAdjust{Temperature: -0.7}).ApplyLinear(gray)
	if !(cool.Z > cool.X+0.05) {
		t.Errorf("cool white balance = %v, want B > R", cool)
	}
	magenta := (render3d.ColorAdjust{Tint: 0.7}).ApplyLinear(gray)
	if !(magenta.Y < magenta.X && magenta.Y < magenta.Z) {
		t.Errorf("magenta tint = %v, want G < R and G < B", magenta)
	}
	green := (render3d.ColorAdjust{Tint: -0.7}).ApplyLinear(gray)
	if !(green.Y > green.X && green.Y > green.Z) {
		t.Errorf("green tint = %v, want G > R and G > B", green)
	}

	// 3-way Lift / Gamma / Gain.
	lifted := (render3d.ColorAdjust{Lift: [3]float32{0.1, 0.05, 0}}).Apply(math3d.Vec3{})
	if !lifted.ApproxEqual(math3d.Vec3{X: 0.1, Y: 0.05, Z: 0}, 1e-5) {
		t.Errorf("Lift on black = %v, want (0.1, 0.05, 0)", lifted)
	}
	gammaUp := (render3d.ColorAdjust{Gamma: [3]float32{0.5, 0, -0.5}}).Apply(gray)
	if !(gammaUp.X > 0.5 && math.Abs(float64(gammaUp.Y-0.5)) < 1e-5 && gammaUp.Z < 0.5) {
		t.Errorf("Gamma on gray = %v, want R>0.5, G==0.5, B<0.5", gammaUp)
	}
	gained := (render3d.ColorAdjust{Gain: [3]float32{0.5, 0, -0.5}}).Apply(gray)
	if !gained.ApproxEqual(math3d.Vec3{X: 0.75, Y: 0.5, Z: 0.25}, 1e-5) {
		t.Errorf("Gain on gray = %v, want (0.75, 0.5, 0.25)", gained)
	}

	// HueShift: +120 deg rotates R->G, -120 deg rotates R->B, neutral gray invariant.
	red := math3d.Vec3{X: 1, Y: 0, Z: 0}
	if got := (render3d.ColorAdjust{HueShift: 120}).Apply(red); !got.ApproxEqual(math3d.Vec3{X: 0, Y: 1, Z: 0}, 1e-4) {
		t.Errorf("HueShift(+120) red = %v, want green", got)
	}
	if got := (render3d.ColorAdjust{HueShift: -120}).Apply(red); !got.ApproxEqual(math3d.Vec3{X: 0, Y: 0, Z: 1}, 1e-4) {
		t.Errorf("HueShift(-120) red = %v, want blue", got)
	}
	if got := (render3d.ColorAdjust{HueShift: 73}).Apply(gray); !got.ApproxEqual(gray, 1e-5) {
		t.Errorf("HueShift(73) neutral gray = %v, want %v", got, gray)
	}

	// Adversarial NaN / Inf / extreme values must normalize cleanly.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	adj := render3d.ColorAdjust{
		Temperature: nan,
		Tint:        inf,
		Lift:        [3]float32{nan, 5, -5},
		Gamma:       [3]float32{-inf, -1, 2},
		Gain:        [3]float32{nan, -9, 99},
		HueShift:    nan,
	}
	norm := adj.Normalized()
	if norm.Temperature != 0 || norm.Tint != 0 || norm.HueShift != 0 {
		t.Errorf("normalized bad scalars = %+v", norm)
	}
	if norm.Lift != ([3]float32{0, 1, -1}) || norm.Gamma != ([3]float32{0, -1, 1}) || norm.Gain != ([3]float32{0, -1, 4}) {
		t.Errorf("normalized bad vectors = %+v", norm)
	}
	out := adj.Apply(sample)
	if math.IsNaN(float64(out.X)) || math.IsNaN(float64(out.Y)) || math.IsNaN(float64(out.Z)) {
		t.Errorf("Apply produced NaN: %v", out)
	}
}

func decodeFloat16Channel(lo, hi byte) float32 {
	h := uint16(lo) | uint16(hi)<<8
	sign := h & 0x8000
	exp := int((h >> 10) & 0x1f)
	frac := uint32(h & 0x03ff)
	var v float64
	switch exp {
	case 0:
		v = math.Ldexp(float64(frac), -24)
	case 31:
		if frac == 0 {
			v = math.Inf(1)
		} else {
			v = math.NaN()
		}
	default:
		v = math.Ldexp(1.0+float64(frac)/1024.0, exp-15)
	}
	if sign != 0 {
		v = -v
	}
	return float32(v)
}

func decodeRGBA16FloatPixel(px []byte, x, y, w int) [4]float32 {
	off := (y*w + x) * 8
	return [4]float32{
		decodeFloat16Channel(px[off+0], px[off+1]),
		decodeFloat16Channel(px[off+2], px[off+3]),
		decodeFloat16Channel(px[off+4], px[off+5]),
		decodeFloat16Channel(px[off+6], px[off+7]),
	}
}

func decodeRGB10A2Pixel(px []byte, x, y, w int) [4]float32 {
	off := (y*w + x) * 4
	v := binary.LittleEndian.Uint32(px[off:])
	return [4]float32{
		float32(v&0x3ff) / 1023.0,
		float32((v>>10)&0x3ff) / 1023.0,
		float32((v>>20)&0x3ff) / 1023.0,
		float32((v>>30)&0x3) / 3.0,
	}
}

func TestToneMapWideGamutHDRAndExtendedGradingCPUGPUParity(t *testing.T) {
	beforeRes := len(render3d.Resources())

	const w, h = 16, 16
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	hdr, err := render3d.NewHDRTarget(nil, dev, render3d.HDRTargetDesc{Width: w, Height: h})
	if err != nil {
		t.Fatalf("NewHDRTarget: %v", err)
	}
	defer hdr.Close()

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
	defer patchLayout.Close()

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
	defer patchPipe.Close()

	quadVB, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Usage: gpu.UsageVertex,
		Data:  post3dPackFloats([]float32{-1, -1, 0, 3, -1, 0, -1, 3, 0}),
	})
	if err != nil {
		t.Fatalf("CreateBuffer quadVB: %v", err)
	}
	defer quadVB.Close()

	colBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
		Data:  post3dPackFloats([]float32{0, 0, 0, 1}),
	})
	if err != nil {
		t.Fatalf("CreateBuffer colBuf: %v", err)
	}
	defer colBuf.Close()

	colBG, err := dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Layout:  patchLayout,
		Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: colBuf, Size: 16}},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupDesc: %v", err)
	}
	defer colBG.Close()

	renderToFormat := func(t *testing.T, dstFmt gpu.TextureFormat, inColor math3d.Vec3, opts render3d.ToneMapOptions) [4]float32 {
		t.Helper()
		dst, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "cs.dst." + dstFmt.String(),
			Width:     w,
			Height:    h,
			MipLevels: 1,
			Format:    dstFmt,
			Usage:     gpu.TextureRenderAttachment | gpu.TextureCopySrc,
		})
		if err != nil {
			t.Fatalf("CreateTexture(%v): %v", dstFmt, err)
		}
		defer dst.Close()

		tm, err := render3d.NewToneMapPass(nil, dev, render3d.ToneMapPassDesc{TargetFormat: dstFmt})
		if err != nil {
			t.Fatalf("NewToneMapPass(%v): %v", dstFmt, err)
		}
		defer tm.Close()

		dev.WriteBuffer(colBuf, 0, post3dPackFloats([]float32{inColor.X, inColor.Y, inColor.Z, 1}))
		enc := dev.BeginEncoder()
		p1 := enc.BeginRenderPass(hdr.RenderPassDesc(core.RGB(0), 1))
		p1.SetPipeline(patchPipe)
		p1.SetBindGroup(0, colBG)
		p1.SetVertexBuffer(0, quadVB, 0)
		p1.Draw(3, 0)
		p1.End()

		p2 := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{Texture: dst, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
		})
		if err := tm.DrawTarget(p2, dev, hdr, opts); err != nil {
			t.Fatalf("DrawTarget: %v", err)
		}
		p2.End()

		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}

		var raw []byte
		dev.ReadTexture(dst, gpu.TextureRegion{Width: w, Height: h}, func(px []byte, err error) {
			if err != nil {
				t.Fatalf("ReadTexture(%v): %v", dstFmt, err)
			}
			raw = append([]byte(nil), px...)
		})
		sr.WaitIdle()

		switch dstFmt {
		case gpu.FormatRGBA16Float:
			return decodeRGBA16FloatPixel(raw, w/2, h/2, w)
		case gpu.FormatRGB10A2Unorm:
			return decodeRGB10A2Pixel(raw, w/2, h/2, w)
		default:
			off := ((h/2)*w + w/2) * 4
			return [4]float32{float32(raw[off]) / 255.0, float32(raw[off+1]) / 255.0, float32(raw[off+2]) / 255.0, float32(raw[off+3]) / 255.0}
		}
	}

	assertClose := func(t *testing.T, label string, got [4]float32, want math3d.Vec3, tol float64) {
		t.Helper()
		if !(math.Abs(float64(got[0]-want.X)) <= tol) ||
			!(math.Abs(float64(got[1]-want.Y)) <= tol) ||
			!(math.Abs(float64(got[2]-want.Z)) <= tol) {
			t.Errorf("%s: GPU (%.4f, %.4f, %.4f) != CPU (%.4f, %.4f, %.4f) (tol %.4f)",
				label, got[0], got[1], got[2], want.X, want.Y, want.Z, tol)
		}
	}

	hdrColor := math3d.Vec3{X: 3.2, Y: 1.1, Z: 0.35}
	midColor := math3d.Vec3{X: 0.85, Y: 0.32, Z: 0.12}

	// 1. Display-P3 on RGBA8Unorm and RGBA8UnormSRGB (verify no double-gamma!).
	p3Opts := render3d.ToneMapOptions{
		Operator:         render3d.ToneMapACES,
		Exposure:         1.0,
		OutputColorSpace: render3d.ColorSpaceDisplayP3,
	}
	wantP3 := render3d.ApplyToneMap(midColor, p3Opts)
	gotP3Unorm := renderToFormat(t, gpu.FormatRGBA8Unorm, midColor, p3Opts)
	gotP3SRGB := renderToFormat(t, gpu.FormatRGBA8UnormSRGB, midColor, p3Opts)
	assertClose(t, "DisplayP3 RGBA8Unorm", gotP3Unorm, wantP3, 2.0/255.0)
	assertClose(t, "DisplayP3 RGBA8UnormSRGB (no double gamma)", gotP3SRGB, wantP3, 2.0/255.0)
	// Confirm Display-P3 actually differs from sRGB on saturated red.
	wantSRGB := render3d.ApplyToneMap(midColor, render3d.ToneMapOptions{Operator: render3d.ToneMapACES, Exposure: 1.0, OutputColorSpace: render3d.ColorSpaceSRGB})
	if !(math.Abs(float64(wantP3.X-wantSRGB.X)) >= 0.02) {
		t.Errorf("Display-P3 red %.4f did not differ from sRGB %.4f", wantP3.X, wantSRGB.X)
	}

	// 2. Linear Display-P3 and Linear sRGB on RGBA16Float.
	for _, cs := range []render3d.ColorSpace{render3d.ColorSpaceLinearSRGB, render3d.ColorSpaceLinearDisplayP3} {
		opts := render3d.ToneMapOptions{Operator: render3d.ToneMapNeutral, Exposure: 1.1, OutputColorSpace: cs}
		got := renderToFormat(t, gpu.FormatRGBA16Float, midColor, opts)
		assertClose(t, cs.String()+" RGBA16Float", got, render3d.ApplyToneMap(midColor, opts), 0.005)
	}

	// 3. ExtendedLinearSRGB (scRGB) on RGBA16Float across all operators, preserving HDR > 1.0 and wide-gamut < 0.0.
	for _, op := range []render3d.ToneMapOperator{
		render3d.ToneMapNone,
		render3d.ToneMapReinhard,
		render3d.ToneMapACES,
		render3d.ToneMapNeutral,
		render3d.ToneMapAgX,
	} {
		opts := render3d.ToneMapOptions{
			Operator:         op,
			Exposure:         1.0,
			OutputColorSpace: render3d.ColorSpaceExtendedLinearSRGB,
			PaperWhiteNits:   200,
			MaxLuminanceNits: 1000,
		}
		want := render3d.ApplyToneMap(hdrColor, opts)
		got := renderToFormat(t, gpu.FormatRGBA16Float, hdrColor, opts)
		assertClose(t, "scRGB "+op.String(), got, want, 0.02)
		if !(got[0] > 1.0) {
			t.Errorf("scRGB %s highlight %.3f was clipped instead of exceeding paper white (1.0)", op, got[0])
		}
	}
	// Wide-gamut negative scRGB components preserved under ToneMapNone and ToneMapReinhard.
	wideNeg := render3d.DisplayP3ToLinearSRGB(math3d.Vec3{X: 1.0, Y: 0.0, Z: 0.0})
	for _, op := range []render3d.ToneMapOperator{render3d.ToneMapNone, render3d.ToneMapReinhard} {
		opts := render3d.ToneMapOptions{
			Operator:         op,
			Exposure:         1.0,
			OutputColorSpace: render3d.ColorSpaceExtendedLinearSRGB,
			PaperWhiteNits:   80,
			MaxLuminanceNits: 1000,
		}
		want := render3d.ApplyToneMap(wideNeg, opts)
		got := renderToFormat(t, gpu.FormatRGBA16Float, wideNeg, opts)
		assertClose(t, "scRGB negative wide-gamut "+op.String(), got, want, 0.005)
		if !(got[1] < -0.02 && got[2] < -0.01) {
			t.Errorf("scRGB %s lost negative wide-gamut channels: %v", op, got)
		}
	}

	// gpu.ColorSpaceExtendedLinearSRGB defines 1.0 as the SDR reference white, so diffuse white stays 1.0 whatever PaperWhiteNits is.
	for _, paperWhite := range []float32{80, 203, 400} {
		opts := render3d.ToneMapOptions{
			Operator:         render3d.ToneMapNone,
			Exposure:         1.0,
			OutputColorSpace: render3d.ColorSpaceExtendedLinearSRGB,
			PaperWhiteNits:   paperWhite,
			MaxLuminanceNits: 1000,
		}
		white := math3d.Vec3{X: 1, Y: 1, Z: 1}
		label := fmt.Sprintf("scRGB paper white %.0f nits", paperWhite)
		cpu := render3d.ApplyToneMap(white, opts)
		assertClose(t, label+" CPU", [4]float32{cpu.X, cpu.Y, cpu.Z, 1}, white, 1e-5)
		assertClose(t, label+" GPU", renderToFormat(t, gpu.FormatRGBA16Float, white, opts), white, 0.005)
	}

	// 4. HDR10 PQ on RGB10A2Unorm and RGBA16Float.
	pqOpts := render3d.ToneMapOptions{
		Operator:         render3d.ToneMapACES,
		Exposure:         1.0,
		OutputColorSpace: render3d.ColorSpaceHDR10PQ,
		PaperWhiteNits:   203,
		MaxLuminanceNits: 1000,
	}
	wantPQWhite := render3d.ApplyToneMap(math3d.Vec3{X: 1, Y: 1, Z: 1}, pqOpts)
	wantPQHigh := render3d.ApplyToneMap(hdrColor, pqOpts)
	gotPQ10 := renderToFormat(t, gpu.FormatRGB10A2Unorm, hdrColor, pqOpts)
	gotPQ16 := renderToFormat(t, gpu.FormatRGBA16Float, hdrColor, pqOpts)
	assertClose(t, "HDR10PQ RGB10A2Unorm", gotPQ10, wantPQHigh, 3.0/1023.0)
	assertClose(t, "HDR10PQ RGBA16Float", gotPQ16, wantPQHigh, 0.004)
	if !(wantPQHigh.X > wantPQWhite.X+0.05) {
		t.Errorf("HDR10PQ highlight %.4f did not rise above SDR white %.4f", wantPQHigh.X, wantPQWhite.X)
	}

	// 5. HDR10 HLG on RGB10A2Unorm and RGBA16Float.
	hlgOpts := render3d.ToneMapOptions{
		Operator:         render3d.ToneMapNeutral,
		Exposure:         1.0,
		OutputColorSpace: render3d.ColorSpaceHDR10HLG,
		PaperWhiteNits:   203,
		MaxLuminanceNits: 1000,
	}
	wantHLGWhite := render3d.ApplyToneMap(math3d.Vec3{X: 1, Y: 1, Z: 1}, hlgOpts)
	wantHLGHigh := render3d.ApplyToneMap(hdrColor, hlgOpts)
	gotHLG10 := renderToFormat(t, gpu.FormatRGB10A2Unorm, hdrColor, hlgOpts)
	gotHLG16 := renderToFormat(t, gpu.FormatRGBA16Float, hdrColor, hlgOpts)
	assertClose(t, "HDR10HLG RGB10A2Unorm", gotHLG10, wantHLGHigh, 3.0/1023.0)
	assertClose(t, "HDR10HLG RGBA16Float", gotHLG16, wantHLGHigh, 0.004)
	if !(wantHLGHigh.X > wantHLGWhite.X+0.05) {
		t.Errorf("HDR10HLG highlight %.4f did not rise above SDR white %.4f", wantHLGHigh.X, wantHLGWhite.X)
	}

	// 6. Combined extended ColorAdjust (White Balance + Lift/Gamma/Gain + HueShift + BCS) CPU/GPU parity on both unorm & sRGB targets + Display-P3.
	gradeOpts := render3d.ToneMapOptions{
		Operator:         render3d.ToneMapACES,
		Exposure:         1.15,
		OutputColorSpace: render3d.ColorSpaceSRGB,
		Adjust: render3d.ColorAdjust{
			Enabled:     true,
			Brightness:  1.08,
			Contrast:    1.12,
			Saturation:  1.15,
			Temperature: 0.35,
			Tint:        -0.2,
			Lift:        [3]float32{0.03, 0.01, -0.02},
			Gamma:       [3]float32{0.15, 0.0, -0.1},
			Gain:        [3]float32{0.12, 0.04, -0.05},
			HueShift:    25,
		},
	}
	wantGrade := render3d.ApplyToneMap(midColor, gradeOpts)
	gotGradeUnorm := renderToFormat(t, gpu.FormatRGBA8Unorm, midColor, gradeOpts)
	gotGradeSRGB := renderToFormat(t, gpu.FormatRGBA8UnormSRGB, midColor, gradeOpts)
	assertClose(t, "ExtendedGrading sRGB unorm", gotGradeUnorm, wantGrade, 2.0/255.0)
	assertClose(t, "ExtendedGrading sRGB hw-srgb", gotGradeSRGB, wantGrade, 2.0/255.0)

	gradeP3 := gradeOpts
	gradeP3.OutputColorSpace = render3d.ColorSpaceDisplayP3
	wantGradeP3 := render3d.ApplyToneMap(midColor, gradeP3)
	gotGradeP3Unorm := renderToFormat(t, gpu.FormatRGBA8Unorm, midColor, gradeP3)
	gotGradeP3SRGB := renderToFormat(t, gpu.FormatRGBA8UnormSRGB, midColor, gradeP3)
	assertClose(t, "ExtendedGrading DisplayP3 unorm", gotGradeP3Unorm, wantGradeP3, 2.0/255.0)
	assertClose(t, "ExtendedGrading DisplayP3 hw-srgb", gotGradeP3SRGB, wantGradeP3, 2.0/255.0)

	// Explicitly close hdr before resource-leak check.
	_ = hdr.Close()
	if afterRes := len(render3d.Resources()); afterRes != beforeRes {
		t.Errorf("render3d.Resources() leaked: before=%d after=%d", beforeRes, afterRes)
	}
}

func build3DLText(n, outBits int, withMeshHeader, withShaper bool, fn func(r, g, b float64) (float64, float64, float64)) string {
	var sb strings.Builder
	sb.WriteString("# Autodesk .3dl test LUT\r\n")
	if withMeshHeader {
		inPower := int(math.Round(math.Log2(float64(n - 1))))
		sb.WriteString("3DMESH\r\n")
		fmt.Fprintf(&sb, "Mesh %d %d\r\n", inPower, outBits)
	}
	if withShaper {
		for i := range n {
			if i > 0 {
				sb.WriteByte(' ')
			}
			v := int(math.Round(float64(i) * 1023.0 / float64(n-1)))
			fmt.Fprintf(&sb, "%d", v)
		}
		sb.WriteString("\r\n")
	}
	outMax := float64((int(1) << outBits) - 1)
	inv := 1.0 / float64(n-1)
	// .3dl stores blue-fastest (R outer, G middle, B inner).
	for r := range n {
		rf := float64(r) * inv
		for g := range n {
			gf := float64(g) * inv
			for b := range n {
				bf := float64(b) * inv
				or, og, ob := fn(rf, gf, bf)
				fmt.Fprintf(&sb, "%d %d %d\n",
					int(math.Round(math.Max(0, math.Min(1, or))*outMax)),
					int(math.Round(math.Max(0, math.Min(1, og))*outMax)),
					int(math.Round(math.Max(0, math.Min(1, ob))*outMax)),
				)
			}
		}
	}
	return sb.String()
}

func Test3DLLUTParserAxisOrderAndGPUGuard(t *testing.T) {
	// 1. Standard 17^3 (10-bit), 33^3 (12-bit + Mesh header), and 65^3 (16-bit) identity LUTs.
	identity := func(r, g, b float64) (float64, float64, float64) { return r, g, b }
	for _, tc := range []struct {
		name           string
		size           int
		bits           int
		withMeshHeader bool
		withShaper     bool
	}{
		{"17_10bit_shaper", 17, 10, false, true},
		{"33_12bit_mesh_shaper", 33, 12, true, true},
		{"65_16bit_shaper", 65, 16, false, true},
		{"4_10bit_headerless", 4, 10, false, false},
		{"3_12bit_shaper", 3, 12, false, true},
		{"3_10bit_headerless", 3, 10, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := "\xEF\xBB\xBF" + build3DLText(tc.size, tc.bits, tc.withMeshHeader, tc.withShaper, identity)
			lut, err := render3d.Parse3DLLUT([]byte(raw))
			if err != nil {
				t.Fatalf("Parse3DLLUT(%s): %v", tc.name, err)
			}
			if lut.Size != tc.size || len(lut.Entries) != tc.size*tc.size*tc.size {
				t.Fatalf("size=%d entries=%d, want %d", lut.Size, len(lut.Entries), tc.size)
			}
			for _, pt := range []math3d.Vec3{
				{X: 0, Y: 0, Z: 0},
				{X: 1, Y: 0, Z: 0},
				{X: 0, Y: 1, Z: 0},
				{X: 0, Y: 0, Z: 1},
				{X: 0.25, Y: 0.625, Z: 0.875},
				{X: 1, Y: 1, Z: 1},
			} {
				got := lut.Sample(pt)
				if !got.ApproxEqual(pt, 2e-3) {
					t.Errorf("Sample(%v) = %v, want %v", pt, got, pt)
				}
			}
			strip, err := lut.StripImage()
			if err != nil {
				t.Fatalf("StripImage(%s): %v", tc.name, err)
			}
			wantN := min(tc.size, render3d.MaxLUTStripSize)
			if strip.Bounds().Dx() != wantN*wantN || strip.Bounds().Dy() != wantN {
				t.Errorf("strip dims = %dx%d, want %dx%d", strip.Bounds().Dx(), strip.Bounds().Dy(), wantN*wantN, wantN)
			}
		})
	}

	// 2. Asymmetric channel-swapping LUT to prove blue-fastest -> red-fastest transpose is exact!
	// Maps (R, G, B) -> (0.1 + 0.8*G, 0.2 + 0.7*B, 0.05 + 0.9*R).
	asym := func(r, g, b float64) (float64, float64, float64) {
		return 0.1 + 0.8*g, 0.2 + 0.7*b, 0.05 + 0.9*r
	}
	asym3dl := build3DLText(9, 12, true, true, asym)
	fsys := fstest.MapFS{
		"luts/asym.3dl": &fstest.MapFile{Data: []byte(asym3dl)},
	}
	lut, err := render3d.Load3DLLUTFS(fsys, "luts/asym.3dl")
	if err != nil {
		t.Fatalf("Load3DLLUTFS: %v", err)
	}
	for _, pt := range []math3d.Vec3{
		{X: 1, Y: 0, Z: 0},
		{X: 0, Y: 1, Z: 0},
		{X: 0, Y: 0, Z: 1},
		{X: 0.25, Y: 0.75, Z: 0.5},
	} {
		or, og, ob := asym(float64(pt.X), float64(pt.Y), float64(pt.Z))
		want := math3d.Vec3{X: float32(or), Y: float32(og), Z: float32(ob)}
		got := lut.Sample(pt)
		if !got.ApproxEqual(want, 2e-3) {
			t.Errorf("asymmetric .3dl Sample(%v) = %v, want %v (axis transpose broken?)", pt, got, want)
		}
	}

	// 3. End-to-end GPU ToneMapPass parity with .3dl LUT.
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()
	hdr, err := render3d.NewHDRTarget(nil, dev, render3d.HDRTargetDesc{Width: 16, Height: 16})
	if err != nil {
		t.Fatalf("NewHDRTarget: %v", err)
	}
	defer hdr.Close()
	lutTex, err := render3d.UploadCubeLUT(nil, dev, lut, false)
	if err != nil {
		t.Fatalf("UploadCubeLUT(.3dl): %v", err)
	}
	defer lutTex.Close()
	tm, err := render3d.NewToneMapPass(nil, dev, render3d.ToneMapPassDesc{TargetFormat: dev.SurfaceFormat()})
	if err != nil {
		t.Fatalf("NewToneMapPass: %v", err)
	}
	defer tm.Close()

	inColor := math3d.Vec3{X: 0.9, Y: 0.25, Z: 0.6}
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
	defer patchLayout.Close()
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
	defer patchPipe.Close()
	quadVB, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageVertex, Data: post3dPackFloats([]float32{-1, -1, 0, 3, -1, 0, -1, 3, 0})})
	if err != nil {
		t.Fatalf("CreateBuffer quadVB: %v", err)
	}
	defer quadVB.Close()
	colBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageUniform, Data: post3dPackFloats([]float32{inColor.X, inColor.Y, inColor.Z, 1})})
	if err != nil {
		t.Fatalf("CreateBuffer colBuf: %v", err)
	}
	defer colBuf.Close()
	colBG, err := dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Layout:  patchLayout,
		Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: colBuf, Size: 16}},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupDesc: %v", err)
	}
	defer colBG.Close()

	enc := dev.BeginEncoder()
	p1 := enc.BeginRenderPass(hdr.RenderPassDesc(core.RGB(0), 1))
	p1.SetPipeline(patchPipe)
	p1.SetBindGroup(0, colBG)
	p1.SetVertexBuffer(0, quadVB, 0)
	p1.Draw(3, 0)
	p1.End()
	opts := render3d.ToneMapOptions{
		Operator: render3d.ToneMapNone,
		Exposure: 1.0,
		Adjust:   render3d.ColorAdjust{LUT: lutTex, LUTStrength: 0.8},
	}
	p2 := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}}})
	if err := tm.DrawTarget(p2, dev, hdr, opts); err != nil {
		t.Fatalf("DrawTarget: %v", err)
	}
	p2.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	wantCol := vec3ToRGBA(render3d.ApplyToneMapWithLUT(inColor, opts, lut, 0.8))
	gotCol := sr.Image().RGBAAt(8, 8)
	if !nearRGB(gotCol, wantCol, 3) {
		t.Errorf("GPU .3dl LUT pixel %v != CPU %v", gotCol, wantCol)
	}

	// 4. Adversarial inputs must all fail cleanly with ErrInvalidLUT.
	bad := map[string]string{
		"empty":                "",
		"comments only":        "# just comments\n\n",
		"non-cubic count":      "0 0 0\n1023 1023 1023\n",
		"truncated":            "0 1023\n0 0 0\n1023 0 0\n",
		"too many entries":     "0 1023\n0 0 0\n0 0 1023\n0 1023 0\n0 1023 1023\n1023 0 0\n1023 0 1023\n1023 1023 0\n1023 1023 1023\n0 0 0\n",
		"negative value":       "0 1023\n-1 0 0\n0 0 1023\n0 1023 0\n0 1023 1023\n1023 0 0\n1023 0 1023\n1023 1023 0\n1023 1023 1023\n",
		"above 16-bit max":     "0 1023\n70000 0 0\n0 0 1023\n0 1023 0\n0 1023 1023\n1023 0 0\n1023 0 1023\n1023 1023 0\n1023 1023 1023\n",
		"non-numeric":          "0 1023\nabc 0 0\n",
		"shaper not ascending": "0 512 512 1023\n",
		"shaper too small":     "0\n0 0 0\n",
		"mesh mismatch shaper": "Mesh 2 10\n0 1023\n",
		"mesh exceeds outBits": "Mesh 1 10\n0 512 1023\n2048 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n0 0 0\n",
		"unknown keyword":      "FOO 1 2\n",
		"mesh after data":      "0 1023\nMesh 4 12\n",
		"bad mesh power":       "Mesh 9 12\n",
		"bad mesh outBits":     "Mesh 4 20\n",
	}
	for name, src := range bad {
		t.Run("bad_"+name, func(t *testing.T) {
			if _, err := render3d.Parse3DLLUT([]byte(src)); !errors.Is(err, render3d.ErrInvalidLUT) {
				t.Errorf("Parse3DLLUT(%s) = %v, want ErrInvalidLUT", name, err)
			}
		})
	}
	if _, err := render3d.Load3DLLUT(nil); !errors.Is(err, render3d.ErrInvalidLUT) {
		t.Errorf("Load3DLLUT(nil) = %v, want ErrInvalidLUT", err)
	}
	if _, err := render3d.Load3DLLUTFS(nil, "a.3dl"); !errors.Is(err, render3d.ErrInvalidLUT) {
		t.Errorf("Load3DLLUTFS(nil) = %v, want ErrInvalidLUT", err)
	}
}

func TestHDRMidtoneAnchorAcrossMaxLuminance(t *testing.T) {
	midGray := math3d.Vec3{X: 0.18, Y: 0.18, Z: 0.18}
	white := math3d.Vec3{X: 1.0, Y: 1.0, Z: 1.0}
	const paperWhite float32 = 203.0
	// gpu.ColorSpaceExtendedLinearSRGB defines 1.0 as the SDR reference white, so paper white is 1.0 in scRGB.
	const scRGBScale float32 = 1.0

	for _, op := range []render3d.ToneMapOperator{render3d.ToneMapACES, render3d.ToneMapAgX, render3d.ToneMapNeutral} {
		t.Run(op.String(), func(t *testing.T) {
			sdrOpts := render3d.ToneMapOptions{
				Operator:         op,
				Exposure:         1.0,
				OutputColorSpace: render3d.ColorSpaceExtendedLinearSRGB,
				PaperWhiteNits:   paperWhite,
				MaxLuminanceNits: paperWhite,
			}
			sdrMid := render3d.ApplyToneMap(midGray, sdrOpts)
			for _, maxLum := range []float32{203, 1000, 4000} {
				opts := sdrOpts
				opts.MaxLuminanceNits = maxLum
				gotMid := render3d.ApplyToneMap(midGray, opts)
				if !(math.Abs(float64(gotMid.X-sdrMid.X)) <= 1e-5) {
					t.Errorf("%s maxLum=%.0f mid-gray %.5f drifted from SDR %.5f", op, maxLum, gotMid.X, sdrMid.X)
				}
				gotWhite := render3d.ApplyToneMap(white, opts)
				// Diffuse white must remain anchored near paper white (within 1.1x paperWhite, never lifted 50%+).
				if !(gotWhite.X <= scRGBScale*1.1) {
					t.Errorf("%s maxLum=%.0f diffuse white %.4f exceeded 1.1x paper white (%.4f)", op, maxLum, gotWhite.X, scRGBScale*1.1)
				}
				// HDR highlights must increase monotonically and stay bounded by peakRatio * scRGBScale.
				peakLimit := (maxLum / paperWhite) * scRGBScale
				prev := gotWhite.X
				for _, hi := range []float32{2.0, 5.0, 20.0} {
					v := render3d.ApplyToneMap(math3d.Vec3{X: hi, Y: hi, Z: hi}, opts)
					if !(maxLum <= paperWhite) && !(v.X > prev) {
						t.Errorf("%s maxLum=%.0f highlight %.1f (%.4f) did not rise above %.4f", op, maxLum, hi, v.X, prev)
					}
					if !(v.X <= peakLimit+1e-3) {
						t.Errorf("%s maxLum=%.0f highlight %.1f (%.4f) exceeded peak %.4f", op, maxLum, hi, v.X, peakLimit)
					}
					prev = v.X
				}
			}
		})
	}
}

func TestHDR10HLGSubUnitMaxLuminanceParity(t *testing.T) {
	const w, h = 16, 16
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	hdr, err := render3d.NewHDRTarget(nil, dev, render3d.HDRTargetDesc{Width: w, Height: h})
	if err != nil {
		t.Fatalf("NewHDRTarget: %v", err)
	}
	defer hdr.Close()
	dst, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "hlg.subunit.dst",
		Width:     w,
		Height:    h,
		MipLevels: 1,
		Format:    gpu.FormatRGBA16Float,
		Usage:     gpu.TextureRenderAttachment | gpu.TextureCopySrc,
	})
	if err != nil {
		t.Fatalf("CreateTexture: %v", err)
	}
	defer dst.Close()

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
	defer patchLayout.Close()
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
	defer patchPipe.Close()
	quadVB, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageVertex, Data: post3dPackFloats([]float32{-1, -1, 0, 3, -1, 0, -1, 3, 0})})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	defer quadVB.Close()

	inColor := math3d.Vec3{X: 1.8, Y: 0.7, Z: 0.25}
	colBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageUniform, Data: post3dPackFloats([]float32{inColor.X, inColor.Y, inColor.Z, 1})})
	if err != nil {
		t.Fatalf("CreateBuffer colBuf: %v", err)
	}
	defer colBuf.Close()
	colBG, err := dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Layout:  patchLayout,
		Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: colBuf, Size: 16}},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupDesc: %v", err)
	}
	defer colBG.Close()

	tm, err := render3d.NewToneMapPass(nil, dev, render3d.ToneMapPassDesc{TargetFormat: gpu.FormatRGBA16Float})
	if err != nil {
		t.Fatalf("NewToneMapPass: %v", err)
	}
	defer tm.Close()

	opts := render3d.ToneMapOptions{
		Operator:         render3d.ToneMapACES,
		Exposure:         1.0,
		OutputColorSpace: render3d.ColorSpaceHDR10HLG,
		PaperWhiteNits:   0.2,
		MaxLuminanceNits: 0.8,
	}
	enc := dev.BeginEncoder()
	p1 := enc.BeginRenderPass(hdr.RenderPassDesc(core.RGB(0), 1))
	p1.SetPipeline(patchPipe)
	p1.SetBindGroup(0, colBG)
	p1.SetVertexBuffer(0, quadVB, 0)
	p1.Draw(3, 0)
	p1.End()
	p2 := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{Texture: dst, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}}})
	if err := tm.DrawTarget(p2, dev, hdr, opts); err != nil {
		t.Fatalf("DrawTarget: %v", err)
	}
	p2.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	var raw []byte
	dev.ReadTexture(dst, gpu.TextureRegion{Width: w, Height: h}, func(px []byte, err error) {
		if err != nil {
			t.Fatalf("ReadTexture: %v", err)
		}
		raw = append([]byte(nil), px...)
	})
	sr.WaitIdle()
	got := decodeRGBA16FloatPixel(raw, w/2, h/2, w)
	want := render3d.ApplyToneMap(inColor, opts)
	for i, wv := range []float32{want.X, want.Y, want.Z} {
		if !(math.Abs(float64(got[i]-wv)) <= 0.005) {
			t.Errorf("HLG sub-unit MaxLuminanceNits ch %d: GPU %.4f != CPU %.4f", i, got[i], wv)
		}
	}
}

func TestToneMapColorSpaceAutoEndToEndSwapchain(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks headless software swapchain ColorSpaceAuto adaptation")
	}

	cases := []struct {
		name           string
		reqCS          gpu.ColorSpace
		wantSurfaceCS  render3d.ColorSpace
		wantOff8BitCS  render3d.ColorSpace
		tol            float64
	}{
		{"DisplayP3", gpu.ColorSpaceDisplayP3, render3d.ColorSpaceDisplayP3, render3d.ColorSpaceDisplayP3, 2.0 / 255.0},
		{"ExtendedLinearSRGB", gpu.ColorSpaceExtendedLinearSRGB, render3d.ColorSpaceExtendedLinearSRGB, render3d.ColorSpaceSRGB, 0.02},
		{"HDR10PQ", gpu.ColorSpaceHDR10PQ, render3d.ColorSpaceHDR10PQ, render3d.ColorSpaceSRGB, 3.0 / 1023.0},
		{"HDR10HLG", gpu.ColorSpaceHDR10HLG, render3d.ColorSpaceHDR10HLG, render3d.ColorSpaceSRGB, 3.0 / 1023.0},
	}

	inColor := math3d.Vec3{X: 2.4, Y: 0.75, Z: 0.2}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var (
				gotDev         *gpu.Device
				gotSurfCS      render3d.ColorSpace
				gotOff8CS      render3d.ColorSpace
				surfPixel      [4]float32
				off8Pixel      [4]float32
				renderErr      error
			)
			nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID:     "cs-auto-" + tc.name,
					ColorSpace: tc.reqCS,
					Style:      core.Style{FlexGrow: 1},
					OnReady: func(dev *gpu.Device) {
						gotDev = dev
						autoOpts := render3d.ToneMapOptions{
							Operator: render3d.ToneMapACES,
							Exposure: 1.0,
							// OutputColorSpace left at ColorSpaceAuto (zero value).
						}
						gotSurfCS = render3d.ResolveOutputColorSpace(autoOpts, dev, dev.SurfaceFormat())
						gotOff8CS = render3d.ResolveOutputColorSpace(autoOpts, dev, gpu.FormatRGBA8Unorm)

						const w, h = 16, 16
						hdr, err := render3d.NewHDRTarget(cx, dev, render3d.HDRTargetDesc{Width: w, Height: h})
						if err != nil {
							renderErr = err
							return
						}
						mod, err := gpu.CompileWGSL(hdrPatchWGSL)
						if err != nil {
							renderErr = err
							return
						}
						patchLayout, err := dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
							Entries: []gpu.BindGroupLayoutEntry{{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform}},
						})
						if err != nil {
							renderErr = err
							return
						}
						patchPipe, err := dev.CreatePipeline(cx, gpu.PipelineDesc{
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
							renderErr = err
							return
						}
						quadVB, err := dev.CreateBuffer(cx, gpu.BufferDesc{Usage: gpu.UsageVertex, Data: post3dPackFloats([]float32{-1, -1, 0, 3, -1, 0, -1, 3, 0})})
						if err != nil {
							renderErr = err
							return
						}
						colBuf, err := dev.CreateBuffer(cx, gpu.BufferDesc{Usage: gpu.UsageUniform, Data: post3dPackFloats([]float32{inColor.X, inColor.Y, inColor.Z, 1})})
						if err != nil {
							renderErr = err
							return
						}
						colBG, err := dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
							Layout:  patchLayout,
							Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: colBuf, Size: 16}},
						})
						if err != nil {
							renderErr = err
							return
						}
						surfFmt := dev.SurfaceFormat()
						surfDst, err := dev.CreateTexture(cx, gpu.TextureDesc{
							Label:     "cs.auto.surf",
							Width:     w,
							Height:    h,
							MipLevels: 1,
							Format:    surfFmt,
							Usage:     gpu.TextureRenderAttachment | gpu.TextureCopySrc,
						})
						if err != nil {
							renderErr = err
							return
						}
						off8Dst, err := dev.CreateTexture(cx, gpu.TextureDesc{
							Label:     "cs.auto.off8",
							Width:     w,
							Height:    h,
							MipLevels: 1,
							Format:    gpu.FormatRGBA8Unorm,
							Usage:     gpu.TextureRenderAttachment | gpu.TextureCopySrc,
						})
						if err != nil {
							renderErr = err
							return
						}
						surfPass, err := render3d.NewToneMapPass(cx, dev, render3d.ToneMapPassDesc{TargetFormat: surfFmt})
						if err != nil {
							renderErr = err
							return
						}
						off8Pass, err := render3d.NewToneMapPass(cx, dev, render3d.ToneMapPassDesc{TargetFormat: gpu.FormatRGBA8Unorm})
						if err != nil {
							renderErr = err
							return
						}

						enc := dev.BeginEncoder()
						p1 := enc.BeginRenderPass(hdr.RenderPassDesc(core.RGB(0), 1))
						p1.SetPipeline(patchPipe)
						p1.SetBindGroup(0, colBG)
						p1.SetVertexBuffer(0, quadVB, 0)
						p1.Draw(3, 0)
						p1.End()

						p2 := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{Texture: surfDst, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}}})
						if err := surfPass.DrawTarget(p2, dev, hdr, autoOpts); err != nil {
							renderErr = err
							return
						}
						p2.End()

						p3 := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{Texture: off8Dst, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}}})
						if err := off8Pass.DrawTarget(p3, dev, hdr, autoOpts); err != nil {
							renderErr = err
							return
						}
						p3.End()
						dev.Submit(enc.Finish())

						dev.ReadTexture(surfDst, gpu.TextureRegion{Width: w, Height: h}, func(px []byte, err error) {
							if err != nil {
								renderErr = err
								return
							}
							switch surfFmt {
							case gpu.FormatRGBA16Float:
								surfPixel = decodeRGBA16FloatPixel(px, w/2, h/2, w)
							case gpu.FormatRGB10A2Unorm:
								surfPixel = decodeRGB10A2Pixel(px, w/2, h/2, w)
							default:
								off := ((h/2)*w + w/2) * 4
								surfPixel = [4]float32{float32(px[off]) / 255.0, float32(px[off+1]) / 255.0, float32(px[off+2]) / 255.0, float32(px[off+3]) / 255.0}
							}
						})
						dev.ReadTexture(off8Dst, gpu.TextureRegion{Width: w, Height: h}, func(px []byte, err error) {
							if err != nil {
								renderErr = err
								return
							}
							off := ((h/2)*w + w/2) * 4
							off8Pixel = [4]float32{float32(px[off]) / 255.0, float32(px[off+1]) / 255.0, float32(px[off+2]) / 255.0, float32(px[off+3]) / 255.0}
						})
					},
				})
			}, nsgotest.Size(16, 16))

			if gotDev == nil {
				t.Fatal("device never became ready")
			}
			if renderErr != nil {
				t.Fatalf("render error: %v", renderErr)
			}
			if gotDev.SurfaceColorSpace() != tc.reqCS {
				t.Fatalf("SurfaceColorSpace() = %v, want %v", gotDev.SurfaceColorSpace(), tc.reqCS)
			}
			if gotSurfCS != tc.wantSurfaceCS {
				t.Errorf("ResolveOutputColorSpace(surface) = %v, want %v", gotSurfCS, tc.wantSurfaceCS)
			}
			if gotOff8CS != tc.wantOff8BitCS {
				t.Errorf("ResolveOutputColorSpace(RGBA8Unorm) = %v, want %v", gotOff8CS, tc.wantOff8BitCS)
			}

			wantSurf := render3d.ApplyToneMap(inColor, render3d.ToneMapOptions{
				Operator:         render3d.ToneMapACES,
				Exposure:         1.0,
				OutputColorSpace: tc.wantSurfaceCS,
			})
			for i, wv := range []float32{wantSurf.X, wantSurf.Y, wantSurf.Z} {
				if !(math.Abs(float64(surfPixel[i]-wv)) <= tc.tol) {
					t.Errorf("%s ColorSpaceAuto surface ch %d: GPU %.4f != CPU %.4f (tol %.4f)", tc.name, i, surfPixel[i], wv, tc.tol)
				}
			}
			wantOff8 := render3d.ApplyToneMap(inColor, render3d.ToneMapOptions{
				Operator:         render3d.ToneMapACES,
				Exposure:         1.0,
				OutputColorSpace: tc.wantOff8BitCS,
			})
			for i, wv := range []float32{wantOff8.X, wantOff8.Y, wantOff8.Z} {
				if !(math.Abs(float64(off8Pixel[i]-wv)) <= 2.0/255.0) {
					t.Errorf("%s ColorSpaceAuto RGBA8 fallback ch %d: GPU %.4f != CPU %.4f", tc.name, i, off8Pixel[i], wv)
				}
			}
		})
	}
}

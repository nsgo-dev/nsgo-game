package render3d_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"io"
	"math"
	"runtime"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

type ddsBuildSpec struct {
	width     uint32
	height    uint32
	mipCount  uint32
	cubemap   bool
	dx10      bool
	dxgiFmt   uint32
	pfFlags   uint32
	fourCC    uint32
	bitCount  uint32
	rMask     uint32
	gMask     uint32
	bMask     uint32
	aMask     uint32
	caps2     uint32
	resDim    uint32
	arraySize uint32
	payload   []byte
}

func makeFourCC(s string) uint32 {
	return uint32(s[0]) | uint32(s[1])<<8 | uint32(s[2])<<16 | uint32(s[3])<<24
}

func buildDDS(s ddsBuildSpec) []byte {
	var buf bytes.Buffer
	buf.WriteString("DDS ")
	var hdr [124]byte
	binary.LittleEndian.PutUint32(hdr[0:4], 124)
	flags := uint32(0x1 | 0x2 | 0x4 | 0x1000)
	if s.mipCount > 1 {
		flags |= 0x20000
	}
	binary.LittleEndian.PutUint32(hdr[4:8], flags)
	binary.LittleEndian.PutUint32(hdr[8:12], s.height)
	binary.LittleEndian.PutUint32(hdr[12:16], s.width)
	binary.LittleEndian.PutUint32(hdr[24:28], s.mipCount)

	// Pixel format at offset 72.
	binary.LittleEndian.PutUint32(hdr[72:76], 32)
	if s.dx10 {
		binary.LittleEndian.PutUint32(hdr[76:80], 0x4)
		binary.LittleEndian.PutUint32(hdr[80:84], makeFourCC("DX10"))
	} else {
		binary.LittleEndian.PutUint32(hdr[76:80], s.pfFlags)
		binary.LittleEndian.PutUint32(hdr[80:84], s.fourCC)
		binary.LittleEndian.PutUint32(hdr[84:88], s.bitCount)
		binary.LittleEndian.PutUint32(hdr[88:92], s.rMask)
		binary.LittleEndian.PutUint32(hdr[92:96], s.gMask)
		binary.LittleEndian.PutUint32(hdr[96:100], s.bMask)
		binary.LittleEndian.PutUint32(hdr[100:104], s.aMask)
	}
	caps := uint32(0x1000)
	if s.mipCount > 1 || s.cubemap {
		caps |= 0x8
	}
	if s.mipCount > 1 {
		caps |= 0x400000
	}
	binary.LittleEndian.PutUint32(hdr[104:108], caps)
	caps2 := s.caps2
	if s.cubemap && !s.dx10 && caps2 == 0 {
		caps2 = 0x200 | 0xFC00
	}
	binary.LittleEndian.PutUint32(hdr[108:112], caps2)
	buf.Write(hdr[:])

	if s.dx10 {
		var dx10 [20]byte
		binary.LittleEndian.PutUint32(dx10[0:4], s.dxgiFmt)
		resDim := s.resDim
		if resDim == 0 {
			resDim = 3
		}
		binary.LittleEndian.PutUint32(dx10[4:8], resDim)
		if s.cubemap {
			binary.LittleEndian.PutUint32(dx10[8:12], 0x4)
		}
		arrSz := s.arraySize
		if arrSz == 0 {
			arrSz = 1
		}
		binary.LittleEndian.PutUint32(dx10[12:16], arrSz)
		buf.Write(dx10[:])
	}
	buf.Write(s.payload)
	return buf.Bytes()
}

func encodeBCLevelsViaKTX2(t *testing.T, img image.Image, format ktx2.Format, mipmaps bool) (raw []byte, mipCount int) {
	t.Helper()
	kdata, err := ktx2.Encode(img, ktx2.Options{Format: format, Mipmaps: mipmaps})
	if err != nil {
		t.Fatalf("ktx2.Encode(%s): %v", format, err)
	}
	kt, err := ktx2.Decode(kdata)
	if err != nil {
		t.Fatalf("ktx2.Decode: %v", err)
	}
	var out bytes.Buffer
	for _, lvl := range kt.Levels {
		out.Write(lvl.Data)
	}
	return out.Bytes(), len(kt.Levels)
}

func float32ToHalfTest(f float32) uint16 {
	bits := math.Float32bits(f)
	sign := uint16((bits >> 16) & 0x8000)
	exp := int((bits>>23)&0xFF) - 127 + 15
	mant := bits & 0x007FFFFF
	if exp <= 0 {
		return sign
	}
	if exp >= 31 {
		return sign | 0x7C00
	}
	return sign | uint16(exp<<10) | uint16(mant>>13)
}

func drawDDSTexture(t *testing.T, sr *gpu.SoftwareRenderer, ddsBytes []byte, opts render3d.DDSUpload) (*render3d.GPUTexture, *image.RGBA) {
	t.Helper()
	dev := sr.Device()
	layout, err := render3d.TextureBindingLayout(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	pipe := clipTexturedPipeline(t, nil, dev, layout, "fs_main", gpu.FormatUndefined)
	tex, err := render3d.LoadDDSFromBytes(nil, dev, ddsBytes, opts)
	if err != nil {
		t.Fatalf("LoadDDSFromBytes: %v", err)
	}
	samp, err := render3d.NewGPUSampler(nil, dev, render3d.SamplerNearestClamp())
	if err != nil {
		t.Fatal(err)
	}
	bg, err := render3d.BindTexture(nil, dev, layout, tex, samp)
	if err != nil {
		t.Fatal(err)
	}
	gm, err := render3d.UploadMesh(nil, dev, texturedQuadMesh(-1, -1, 1, 1, 0, 0, 1, 1), render3d.MeshUpload{})
	if err != nil {
		t.Fatal(err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}}})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, bg)
	gm.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	return tex, sr.Image()
}

func TestDecodeDDSDX9AndDX10Formats(t *testing.T) {
	t.Run("DX9 RGBA8 BGRA8 RGBX8 BGR24 R8 RG8", func(t *testing.T) {
		// 2x1 BGRA8 (A8R8G8B8): pixel 0 = red, pixel 1 = green alpha=128
		bgra := buildDDS(ddsBuildSpec{
			width: 2, height: 1, mipCount: 1,
			pfFlags: 0x41, bitCount: 32,
			rMask: 0x00FF0000, gMask: 0x0000FF00, bMask: 0x000000FF, aMask: 0xFF000000,
			payload: []byte{0, 0, 255, 255, 0, 255, 0, 128},
		})
		d, err := render3d.DecodeDDSBytes(bgra)
		if err != nil {
			t.Fatalf("BGRA8: %v", err)
		}
		if d.Format != render3d.DDSFormatBGRA8 || d.DX10 || d.IsCubemap || d.MipCount != 1 {
			t.Fatalf("unexpected header: %+v", d)
		}
		rgba, err := d.DecodeRGBA(0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if rgba.NRGBAAt(0, 0) != (color.NRGBA{255, 0, 0, 255}) || rgba.NRGBAAt(1, 0) != (color.NRGBA{0, 255, 0, 128}) {
			t.Fatalf("BGRA8 decoded = %v, %v", rgba.NRGBAAt(0, 0), rgba.NRGBAAt(1, 0))
		}

		// X8B8G8R8 (alpha mask = 0) should force alpha = 255.
		rgbx := buildDDS(ddsBuildSpec{
			width: 1, height: 1, mipCount: 1,
			pfFlags: 0x40, bitCount: 32,
			rMask: 0x000000FF, gMask: 0x0000FF00, bMask: 0x00FF0000, aMask: 0,
			payload: []byte{10, 20, 30, 0},
		})
		dRGBX, err := render3d.DecodeDDSBytes(rgbx)
		if err != nil {
			t.Fatalf("RGBX8: %v", err)
		}
		gotRGBX, err := dRGBX.DecodeRGBA(0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if gotRGBX.NRGBAAt(0, 0) != (color.NRGBA{10, 20, 30, 255}) {
			t.Fatalf("RGBX8 = %v, want opaque {10 20 30 255}", gotRGBX.NRGBAAt(0, 0))
		}

		// 24-bit BGR
		bgr24 := buildDDS(ddsBuildSpec{
			width: 1, height: 1, mipCount: 1,
			pfFlags: 0x40, bitCount: 24,
			rMask: 0x00FF0000, gMask: 0x0000FF00, bMask: 0x000000FF,
			payload: []byte{50, 100, 200},
		})
		d24, err := render3d.DecodeDDSBytes(bgr24)
		if err != nil {
			t.Fatalf("BGR24: %v", err)
		}
		got24, err := d24.DecodeRGBA(0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got24.NRGBAAt(0, 0) != (color.NRGBA{200, 100, 50, 255}) {
			t.Fatalf("BGR24 = %v, want {200 100 50 255}", got24.NRGBAAt(0, 0))
		}

		// L8 luminance (DDPF_LUMINANCE) -> R8, A8 alpha (DDPF_ALPHA) -> R8, L8A8 -> RG8.
		l8 := buildDDS(ddsBuildSpec{width: 1, height: 1, mipCount: 1, pfFlags: 0x20000, bitCount: 8, rMask: 0xFF, payload: []byte{177}})
		if dL8, err := render3d.DecodeDDSBytes(l8); err != nil || dL8.Format != render3d.DDSFormatR8 {
			t.Fatalf("L8: d=%+v err=%v", dL8, err)
		}
		a8 := buildDDS(ddsBuildSpec{width: 1, height: 1, mipCount: 1, pfFlags: 0x2, bitCount: 8, aMask: 0xFF, payload: []byte{99}})
		if dA8, err := render3d.DecodeDDSBytes(a8); err != nil || dA8.Format != render3d.DDSFormatR8 {
			t.Fatalf("A8: d=%+v err=%v", dA8, err)
		}
		l8a8 := buildDDS(ddsBuildSpec{width: 1, height: 1, mipCount: 1, pfFlags: 0x20001, bitCount: 16, rMask: 0x00FF, aMask: 0xFF00, payload: []byte{10, 200}})
		if dLA, err := render3d.DecodeDDSBytes(l8a8); err != nil || dLA.Format != render3d.DDSFormatRG8 {
			t.Fatalf("L8A8: d=%+v err=%v", dLA, err)
		}
	})

	t.Run("DX9 and DX10 BC1 BC2 BC3 BC4 BC5 BC7", func(t *testing.T) {
		quad := quadrantImage(8, 255)
		bc1Raw, bc1Mips := encodeBCLevelsViaKTX2(t, quad, ktx2.FormatBC1, true)
		bc3Raw, bc3Mips := encodeBCLevelsViaKTX2(t, quad, ktx2.FormatBC3, true)
		bc7Raw, bc7Mips := encodeBCLevelsViaKTX2(t, quad, ktx2.FormatBC7, true)

		// DX9 DXT1 (BC1) with 4 mips
		dBC1, err := render3d.DecodeDDSBytes(buildDDS(ddsBuildSpec{
			width: 8, height: 8, mipCount: uint32(bc1Mips),
			pfFlags: 0x4, fourCC: makeFourCC("DXT1"), payload: bc1Raw,
		}))
		if err != nil || dBC1.Format != render3d.DDSFormatBC1 || dBC1.MipCount != 4 {
			t.Fatalf("DX9 BC1: d=%+v err=%v", dBC1, err)
		}
		imgBC1, err := dBC1.DecodeRGBA(0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if p := imgBC1.NRGBAAt(1, 1); p.R < 210 || p.G > 50 || p.B > 50 {
			t.Fatalf("BC1 decoded top-left = %v, want ~red", p)
		}

		// DX9 DXT5 (BC3)
		dBC3, err := render3d.DecodeDDSBytes(buildDDS(ddsBuildSpec{
			width: 8, height: 8, mipCount: uint32(bc3Mips),
			pfFlags: 0x4, fourCC: makeFourCC("DXT5"), payload: bc3Raw,
		}))
		if err != nil || dBC3.Format != render3d.DDSFormatBC3 || dBC3.MipCount != 4 {
			t.Fatalf("DX9 BC3: d=%+v err=%v", dBC3, err)
		}

		// DX10 BC7 SRGB
		dBC7, err := render3d.DecodeDDSBytes(buildDDS(ddsBuildSpec{
			width: 8, height: 8, mipCount: uint32(bc7Mips),
			dx10: true, dxgiFmt: 99, payload: bc7Raw,
		}))
		if err != nil || dBC7.Format != render3d.DDSFormatBC7SRGB || !dBC7.DX10 || dBC7.MipCount != 4 {
			t.Fatalf("DX10 BC7: d=%+v err=%v", dBC7, err)
		}
		imgBC7, err := dBC7.DecodeRGBA(0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if p := imgBC7.NRGBAAt(6, 1); p.G < 180 || p.R > 50 {
			t.Fatalf("BC7 decoded top-right = %v, want ~green", p)
		}

		// DX9 DXT3 (BC2): 4x4 block with alpha=0x8 (0x88=136) and solid RGB565 blue (0x001F).
		var bc2Block [16]byte
		binary.LittleEndian.PutUint64(bc2Block[0:8], 0x8888888888888888)
		binary.LittleEndian.PutUint16(bc2Block[8:10], 0x001F)
		binary.LittleEndian.PutUint16(bc2Block[10:12], 0x001F)
		dBC2, err := render3d.DecodeDDSBytes(buildDDS(ddsBuildSpec{
			width: 4, height: 4, mipCount: 1,
			pfFlags: 0x4, fourCC: makeFourCC("DXT3"), payload: bc2Block[:],
		}))
		if err != nil {
			t.Fatalf("BC2: %v", err)
		}
		imgBC2, err := dBC2.DecodeRGBA(0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if p := imgBC2.NRGBAAt(2, 2); p != (color.NRGBA{0, 0, 255, 136}) {
			t.Fatalf("BC2 pixel = %v, want {0 0 255 136}", p)
		}

		// DX9 DXT2 (premultiplied BC2): premultiplied RGB=(0, 0, ~136) with alpha=0x88 (136) unpremultiplies back to straight (0, 0, 255, 136).
		var dxt2Block [16]byte
		binary.LittleEndian.PutUint64(dxt2Block[0:8], 0x8888888888888888)
		// RGB565 for (0, 0, 136): b5 = 16 -> 0x0010 -> expands to 132.
		binary.LittleEndian.PutUint16(dxt2Block[8:10], 0x0010)
		binary.LittleEndian.PutUint16(dxt2Block[10:12], 0x0010)
		dDXT2, err := render3d.DecodeDDSBytes(buildDDS(ddsBuildSpec{
			width: 4, height: 4, mipCount: 1,
			pfFlags: 0x4, fourCC: makeFourCC("DXT2"), payload: dxt2Block[:],
		}))
		if err != nil || !dDXT2.Premultiplied {
			t.Fatalf("DXT2: d=%+v err=%v", dDXT2, err)
		}
		imgDXT2, err := dDXT2.DecodeRGBA(0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if p := imgDXT2.NRGBAAt(1, 1); p.A != 136 || p.B < 240 {
			t.Fatalf("DXT2 unpremultiplied pixel = %v, want B>=240 A=136", p)
		}

		// DX9 ATI1 (BC4) & ATI2 (BC5): constant endpoints (200, 200) and (200, 200)+(100, 100).
		bc4Block := [8]byte{200, 200, 0, 0, 0, 0, 0, 0}
		dBC4, err := render3d.DecodeDDSBytes(buildDDS(ddsBuildSpec{
			width: 4, height: 4, mipCount: 1,
			pfFlags: 0x4, fourCC: makeFourCC("ATI1"), payload: bc4Block[:],
		}))
		if err != nil {
			t.Fatalf("BC4: %v", err)
		}
		imgBC4, err := dBC4.DecodeRGBA(0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if p := imgBC4.NRGBAAt(1, 1); p != (color.NRGBA{200, 0, 0, 255}) {
			t.Fatalf("BC4 pixel = %v, want {200 0 0 255}", p)
		}

		bc5Block := [16]byte{200, 200, 0, 0, 0, 0, 0, 0, 100, 100, 0, 0, 0, 0, 0, 0}
		dBC5, err := render3d.DecodeDDSBytes(buildDDS(ddsBuildSpec{
			width: 4, height: 4, mipCount: 1,
			pfFlags: 0x4, fourCC: makeFourCC("ATI2"), payload: bc5Block[:],
		}))
		if err != nil {
			t.Fatalf("BC5: %v", err)
		}
		imgBC5, err := dBC5.DecodeRGBA(0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if p := imgBC5.NRGBAAt(1, 1); p != (color.NRGBA{200, 100, 0, 255}) {
			t.Fatalf("BC5 pixel = %v, want {200 100 0 255}", p)
		}
	})

	t.Run("RGBA16F and RGBA32F to HDRImage", func(t *testing.T) {
		var f16 [8]byte
		binary.LittleEndian.PutUint16(f16[0:2], float32ToHalfTest(8.0))
		binary.LittleEndian.PutUint16(f16[2:4], float32ToHalfTest(2.5))
		binary.LittleEndian.PutUint16(f16[4:6], float32ToHalfTest(0.5))
		binary.LittleEndian.PutUint16(f16[6:8], float32ToHalfTest(1.0))

		d16, err := render3d.DecodeDDSBytes(buildDDS(ddsBuildSpec{
			width: 1, height: 1, mipCount: 1,
			pfFlags: 0x4, fourCC: 113, payload: f16[:],
		}))
		if err != nil || d16.Format != render3d.DDSFormatRGBA16F {
			t.Fatalf("DX9 RGBA16F: d=%+v err=%v", d16, err)
		}
		hdr, err := d16.ToHDRImage(0, 0)
		if err != nil {
			t.Fatalf("ToHDRImage(16F): %v", err)
		}
		if err := hdr.Validate(); err != nil {
			t.Fatalf("HDR Validate: %v", err)
		}
		if got := hdr.At(0, 0); got != ([3]float32{8.0, 2.5, 0.5}) {
			t.Fatalf("HDR16F pixel = %v, want [8 2.5 0.5]", got)
		}

		// DX10 RGBA32F with negative, NaN, and +Inf sanitization.
		var f32 [16]byte
		binary.LittleEndian.PutUint32(f32[0:4], math.Float32bits(-2.0))
		binary.LittleEndian.PutUint32(f32[4:8], math.Float32bits(float32(math.Inf(1))))
		binary.LittleEndian.PutUint32(f32[8:12], math.Float32bits(12.25))
		binary.LittleEndian.PutUint32(f32[12:16], math.Float32bits(1.0))
		d32, err := render3d.DecodeDDSBytes(buildDDS(ddsBuildSpec{
			width: 1, height: 1, mipCount: 1,
			dx10: true, dxgiFmt: 2, payload: f32[:],
		}))
		if err != nil {
			t.Fatalf("DX10 RGBA32F: %v", err)
		}
		hdr32, err := d32.ToHDRImage(0, 0)
		if err != nil || hdr32.Validate() != nil {
			t.Fatalf("ToHDRImage(32F): err=%v", err)
		}
		if got := hdr32.At(0, 0); got != ([3]float32{0, 65504, 12.25}) {
			t.Fatalf("HDR32F sanitized = %v, want [0 65504 12.25]", got)
		}
	})
}

func TestUploadDDS2DNativeAndFallbackDraw(t *testing.T) {
	const size = 32
	quad := quadrantImage(16, 255)
	bc1Raw, bc1Mips := encodeBCLevelsViaKTX2(t, quad, ktx2.FormatBC1, true)
	bc7Raw, bc7Mips := encodeBCLevelsViaKTX2(t, quad, ktx2.FormatBC7, true)

	srRef := gpu.NewSoftwareRenderer(size, size, gpu.FormatUndefined)
	t.Cleanup(srRef.Close)
	_, refImg := drawKTX2(t, srRef, encodeKTX2(t, quad, ktx2.FormatRGBA8, false, false, "nearest"))

	ddsBC1 := buildDDS(ddsBuildSpec{
		width: 16, height: 16, mipCount: uint32(bc1Mips),
		pfFlags: 0x4, fourCC: makeFourCC("DXT1"), payload: bc1Raw,
	})
	ddsBC7 := buildDDS(ddsBuildSpec{
		width: 16, height: 16, mipCount: uint32(bc7Mips),
		dx10: true, dxgiFmt: 98, payload: bc7Raw,
	})

	for _, tc := range []struct {
		name     string
		data     []byte
		features gpu.Features
		opts     render3d.DDSUpload
		wantFmt  gpu.TextureFormat
	}{
		{"bc1 native", ddsBC1, features(true, false, false), render3d.DDSUpload{}, gpu.FormatBC1RGBAUnorm},
		{"bc1 native forced srgb", ddsBC1, features(true, false, false), render3d.DDSUpload{ColorSpace: render3d.DDSColorSpaceSRGB}, gpu.FormatBC1RGBAUnormSRGB},
		{"bc1 cpu fallback", ddsBC1, features(false, false, false), render3d.DDSUpload{}, gpu.FormatRGBA8Unorm},
		{"bc7 native", ddsBC7, features(true, false, false), render3d.DDSUpload{}, gpu.FormatBC7RGBAUnorm},
		{"bc7 cpu fallback", ddsBC7, features(false, false, false), render3d.DDSUpload{}, gpu.FormatRGBA8Unorm},
		{"bc7 force rgba8", ddsBC7, features(true, false, false), render3d.DDSUpload{ForceRGBA8: true}, gpu.FormatRGBA8Unorm},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sr := gpu.NewSoftwareRendererFromConfig(size, size, gpu.SoftwareRendererConfig{Features: new(tc.features)})
			t.Cleanup(sr.Close)
			tex, img := drawDDSTexture(t, sr, tc.data, tc.opts)
			defer tex.Close()
			if tex.Format() != tc.wantFmt || tex.MipLevels() != 5 {
				t.Fatalf("tex = %s %d mips, want %s 5 mips", tex.Format(), tex.MipLevels(), tc.wantFmt)
			}
			if !tc.wantFmt.IsSRGB() {
				assertSameQuadrants(t, img, refImg, 6)
			}
		})
	}

	// BC4 -> R8Unorm and BC5 -> RG8Unorm upload check.
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	bc4DDS := buildDDS(ddsBuildSpec{width: 4, height: 4, mipCount: 1, dx10: true, dxgiFmt: 80, payload: make([]byte, 8)})
	tex4, err := render3d.LoadDDSFromBytes(nil, sr.Device(), bc4DDS, render3d.DDSUpload{})
	if err != nil || tex4.Format() != gpu.FormatR8Unorm {
		t.Fatalf("BC4 upload: tex=%v err=%v", tex4, err)
	}
	tex4.Close()

	bc5DDS := buildDDS(ddsBuildSpec{width: 4, height: 4, mipCount: 1, dx10: true, dxgiFmt: 83, payload: make([]byte, 16)})
	tex5, err := render3d.LoadDDSFromBytes(nil, sr.Device(), bc5DDS, render3d.DDSUpload{})
	if err != nil || tex5.Format() != gpu.FormatRG8Unorm {
		t.Fatalf("BC5 upload: tex=%v err=%v", tex5, err)
	}
	tex5.Close()

	// Odd-sized BC1 (6x6) falls back to RGBA8 even on a BC-capable device.
	oddRaw, _ := encodeBCLevelsViaKTX2(t, image.NewNRGBA(image.Rect(0, 0, 6, 6)), ktx2.FormatBC1, false)
	oddDDS := buildDDS(ddsBuildSpec{width: 6, height: 6, mipCount: 1, pfFlags: 0x4, fourCC: makeFourCC("DXT1"), payload: oddRaw})
	texOdd, err := render3d.LoadDDSFromBytes(nil, sr.Device(), oddDDS, render3d.DDSUpload{})
	if err != nil || texOdd.Format() != gpu.FormatRGBA8Unorm {
		t.Fatalf("odd BC1 upload: tex=%v err=%v", texOdd, err)
	}
	texOdd.Close()

	// RGBA32F and BGRA8SRGB fall back cleanly when ExtendedFormats is disabled.
	noExt := features(false, false, false)
	noExt.ExtendedFormats = false
	srNoExt := gpu.NewSoftwareRendererFromConfig(8, 8, gpu.SoftwareRendererConfig{Features: new(noExt)})
	t.Cleanup(srNoExt.Close)

	// RGBA32F with negative values preserves signs when falling back to RGBA16Float without ExtendedFormats.
	var negF32 bytes.Buffer
	for range 4 {
		_ = binary.Write(&negF32, binary.LittleEndian, float32(-0.75))
		_ = binary.Write(&negF32, binary.LittleEndian, float32(0.5))
		_ = binary.Write(&negF32, binary.LittleEndian, float32(math.NaN()))
		_ = binary.Write(&negF32, binary.LittleEndian, float32(1.0))
	}
	f32DDS := buildDDS(ddsBuildSpec{width: 2, height: 2, mipCount: 1, dx10: true, dxgiFmt: 2, payload: negF32.Bytes()})
	tex32F, err := render3d.LoadDDSFromBytes(nil, srNoExt.Device(), f32DDS, render3d.DDSUpload{})
	if err != nil || tex32F.Format() != gpu.FormatRGBA16Float {
		t.Fatalf("RGBA32F fallback without ExtendedFormats: tex=%v err=%v", tex32F, err)
	}
	// Sample the uploaded RGBA16Float texture in a shader that maps negative R -> bright red so we prove negative float values survived downcast.
	{
		dev := srNoExt.Device()
		layout, err := render3d.TextureBindingLayout(nil, dev)
		if err != nil {
			t.Fatal(err)
		}
		mod, err := gpu.CompileWGSL(`
@group(0) @binding(0) var tex: texture_2d<f32>;
@group(0) @binding(1) var samp: sampler;
struct VIn { @location(0) pos: vec3<f32>, @location(1) n: vec3<f32>, @location(2) uv: vec2<f32> }
struct VOut { @builtin(position) pos: vec4<f32>, @location(0) uv: vec2<f32> }
@vertex fn vs_main(v: VIn) -> VOut { var o: VOut; o.pos = vec4<f32>(v.pos, 1.0); o.uv = v.uv; return o; }
@fragment fn fs_main(in: VOut) -> @location(0) vec4<f32> {
	let s = textureSample(tex, samp, in.uv);
	return vec4<f32>(max(-s.r, 0.0), max(s.g, 0.0), max(s.b, 0.0), 1.0);
}
`)
		if err != nil {
			t.Fatal(err)
		}
		pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
			Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
			Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
			Layouts:       []*gpu.BindGroupLayout{layout},
			VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			Targets:       []gpu.ColorTargetState{{Format: dev.SurfaceFormat(), WriteMask: gpu.ColorWriteAll}},
		})
		if err != nil {
			t.Fatal(err)
		}
		samp, err := render3d.NewGPUSampler(nil, dev, render3d.SamplerNearestClamp())
		if err != nil {
			t.Fatal(err)
		}
		bg, err := render3d.BindTexture(nil, dev, layout, tex32F, samp)
		if err != nil {
			t.Fatal(err)
		}
		gm, err := render3d.UploadMesh(nil, dev, texturedQuadMesh(-1, -1, 1, 1, 0, 0, 1, 1), render3d.MeshUpload{})
		if err != nil {
			t.Fatal(err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}}})
		pass.SetPipeline(pipe)
		pass.SetBindGroup(0, bg)
		gm.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		srNoExt.WaitIdle()
		px := srNoExt.Image().RGBAAt(4, 4)
		// -(-0.75) = 0.75 (~191), g = 0.5 (~128), NaN -> 0
		if px.R < 175 || px.R > 205 || px.G < 115 || px.G > 140 || px.B > 5 {
			t.Fatalf("signed float32->16F fallback pixel = %v, want ~{191 128 0 255}", px)
		}
	}
	tex32F.Close()

	bgraSRGBDDS := buildDDS(ddsBuildSpec{width: 2, height: 2, mipCount: 1, dx10: true, dxgiFmt: 91, payload: make([]byte, 2*2*4)})
	texBGRA, err := render3d.LoadDDSFromBytes(nil, srNoExt.Device(), bgraSRGBDDS, render3d.DDSUpload{})
	if err != nil || texBGRA.Format() != gpu.FormatRGBA8UnormSRGB {
		t.Fatalf("BGRA8SRGB fallback without ExtendedFormats: tex=%v err=%v", texBGRA, err)
	}
	texBGRA.Close()

	// Cross-kind rejection: 2D to UploadDDSCubemap AND cubemap to UploadDDS.
	if _, err := render3d.LoadDDSCubeFromBytes(nil, sr.Device(), oddDDS, render3d.DDSUpload{}); !errors.Is(err, render3d.ErrInvalidCubemap) {
		t.Fatalf("2D to LoadDDSCubeFromBytes: err=%v, want ErrInvalidCubemap", err)
	}
	cubeImg := &render3d.DDSImage{
		Width: 4, Height: 4, MipCount: 1, FaceCount: 6, IsCubemap: true, Format: render3d.DDSFormatRGBA8,
		Faces: make([][]render3d.DDSMip, 6),
	}
	for i := range 6 {
		cubeImg.Faces[i] = []render3d.DDSMip{{Width: 4, Height: 4, Data: make([]byte, 64)}}
	}
	if _, err := render3d.UploadDDS(nil, sr.Device(), cubeImg, render3d.DDSUpload{}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("cubemap to UploadDDS: err=%v, want ErrInvalidTexture", err)
	}

	// UploadDDS / UploadDDSCubemap reject hand-crafted mismatched mip dimensions, excessive mips, and CPU decode budget overflow.
	badMipDim := &render3d.DDSImage{
		Width: 8, Height: 8, MipCount: 2, FaceCount: 1, Format: render3d.DDSFormatRGBA8,
		Faces: [][]render3d.DDSMip{{{Width: 8, Height: 8, Data: make([]byte, 256)}, {Width: 8, Height: 8, Data: make([]byte, 256)}}},
	}
	if _, err := render3d.UploadDDS(nil, sr.Device(), badMipDim, render3d.DDSUpload{}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("mismatched mip dim to UploadDDS: err=%v, want ErrInvalidTexture", err)
	}
	if _, err := (&render3d.DDSImage{
		Width: 4, Height: 4, MipCount: 1, FaceCount: 6, IsCubemap: true, Format: render3d.DDSFormatRGBA8,
		Faces: [][]render3d.DDSMip{
			{{Width: 4, Height: 4, Data: make([]byte, 64)}, {Width: 2, Height: 2, Data: make([]byte, 16)}},
			{{Width: 4, Height: 4, Data: make([]byte, 64)}},
			{{Width: 4, Height: 4, Data: make([]byte, 64)}},
			{{Width: 4, Height: 4, Data: make([]byte, 64)}},
			{{Width: 4, Height: 4, Data: make([]byte, 64)}},
			{{Width: 4, Height: 4, Data: make([]byte, 64)}},
		},
	}).ToCubemap(); !errors.Is(err, render3d.ErrInvalidCubemap) {
		t.Fatalf("mismatched face mip counts to ToCubemap: err=%v, want ErrInvalidCubemap", err)
	}

	// 6-face 4096x4096 BC1 cubemap (48 MiB compressed) expands to 384 MiB RGBA8 > 256 MiB limit; must fail before decoding.
	bigFace := render3d.DDSMip{Width: 4096, Height: 4096, Data: make([]byte, 4096*4096/2)}
	bigCube := &render3d.DDSImage{
		Width: 4096, Height: 4096, MipCount: 1, FaceCount: 6, IsCubemap: true, Format: render3d.DDSFormatBC1,
		Faces: [][]render3d.DDSMip{{bigFace}, {bigFace}, {bigFace}, {bigFace}, {bigFace}, {bigFace}},
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := render3d.UploadDDSCubemap(nil, srNoExt.Device(), bigCube, render3d.DDSUpload{}); !errors.Is(err, render3d.ErrInvalidCubemap) {
		t.Fatalf("oversized CPU decode cubemap: err=%v, want ErrInvalidCubemap", err)
	}
	runtime.ReadMemStats(&after)
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 4<<20 {
		t.Fatalf("oversized CPU decode cubemap allocated %d bytes before failing", grew)
	}
}

func TestDecodeAndUploadDDSCubemap(t *testing.T) {
	// 6-face 4x4 mipmapped (3 mips: 4x4, 2x2, 1x1) DX10 RGBA16F cubemap.
	faceColors := [6][3]float32{
		{4, 0, 0},
		{0, 4, 0},
		{0, 0, 4},
		{4, 4, 0},
		{0, 4, 4},
		{4, 0, 4},
	}
	var payload bytes.Buffer
	mipSizes := []int{4, 2, 1}
	for face := range 6 {
		c := faceColors[face]
		for _, sz := range mipSizes {
			for range sz * sz {
				var px [8]byte
				binary.LittleEndian.PutUint16(px[0:2], float32ToHalfTest(c[0]))
				binary.LittleEndian.PutUint16(px[2:4], float32ToHalfTest(c[1]))
				binary.LittleEndian.PutUint16(px[4:6], float32ToHalfTest(c[2]))
				binary.LittleEndian.PutUint16(px[6:8], float32ToHalfTest(1.0))
				payload.Write(px[:])
			}
		}
	}

	ddsData := buildDDS(ddsBuildSpec{
		width: 4, height: 4, mipCount: 3, cubemap: true, dx10: true, dxgiFmt: 10, payload: payload.Bytes(),
	})
	d, err := render3d.DecodeDDSBytes(ddsData)
	if err != nil {
		t.Fatalf("DecodeDDSBytes cubemap: %v", err)
	}
	if !d.IsCubemap || d.FaceCount != 6 || d.MipCount != 3 || d.Format != render3d.DDSFormatRGBA16F {
		t.Fatalf("unexpected cubemap metadata: %+v", d)
	}
	hdrCube, err := d.ToHDRCubemap()
	if err != nil {
		t.Fatalf("ToHDRCubemap: %v", err)
	}
	if hdrCube.MipLevels() != 3 || hdrCube.At(gpu.CubeFacePosX, 0, 0) != faceColors[0] || hdrCube.At(gpu.CubeFaceNegZ, 3, 3) != faceColors[5] {
		t.Fatalf("HDRCubemap face mismatch: %v / %v", hdrCube.At(gpu.CubeFacePosX, 0, 0), hdrCube.At(gpu.CubeFaceNegZ, 3, 3))
	}

	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	gpuCube, err := render3d.LoadDDSCubeFromBytes(nil, sr.Device(), ddsData, render3d.DDSUpload{Label: "dds-hdr-cube"})
	if err != nil {
		t.Fatalf("LoadDDSCubeFromBytes: %v", err)
	}
	defer gpuCube.Close()
	if gpuCube.Size() != 4 || gpuCube.MipLevels() != 3 || gpuCube.Format() != gpu.FormatRGBA16Float {
		t.Fatalf("GPUCubemap = %d %d mips %s", gpuCube.Size(), gpuCube.MipLevels(), gpuCube.Format())
	}

	// DX9 BC1 6-face cubemap also loads and converts to *Cubemap.
	var bc1CubePayload bytes.Buffer
	for range 6 {
		raw, _ := encodeBCLevelsViaKTX2(t, quadrantImage(4, 255), ktx2.FormatBC1, false)
		bc1CubePayload.Write(raw)
	}
	dx9CubeData := buildDDS(ddsBuildSpec{
		width: 4, height: 4, mipCount: 1, cubemap: true,
		pfFlags: 0x4, fourCC: makeFourCC("DXT1"), payload: bc1CubePayload.Bytes(),
	})
	dx9Cube, err := render3d.DecodeDDSBytes(dx9CubeData)
	if err != nil {
		t.Fatalf("DX9 BC1 cubemap: %v", err)
	}
	if _, err := dx9Cube.ToCubemap(); err != nil {
		t.Fatalf("ToCubemap: %v", err)
	}
	gpuBC1Cube, err := render3d.UploadDDSCubemap(nil, sr.Device(), dx9Cube, render3d.DDSUpload{})
	if err != nil {
		t.Fatalf("UploadDDSCubemap(BC1): %v", err)
	}
	defer gpuBC1Cube.Close()
	if gpuBC1Cube.Format() != gpu.FormatBC1RGBAUnorm {
		t.Fatalf("BC1 cubemap format = %s, want BC1RGBAUnorm", gpuBC1Cube.Format())
	}
}

// bc6hMode11Solid returns a BC6H mode 11 block (10-bit endpoints, no transform) whose first endpoint is (r, g, b) and whose indices are all zero, so all 16 texels decode to that endpoint.
func bc6hMode11Solid(r, g, b uint32) []byte {
	var blk [16]byte
	put := func(pos, n int, v uint32) {
		for i := range n {
			if v>>i&1 != 0 {
				blk[(pos+i)/8] |= 1 << ((pos + i) % 8)
			}
		}
	}
	put(0, 5, 0x03)
	put(5, 10, r)
	put(15, 10, g)
	put(25, 10, b)
	return blk[:]
}

func TestDecodeAndUploadDDSBC6H(t *testing.T) {
	// UF16 endpoint (464, 1023, 0) unquantizes to the halves 0x383F (0.53076171875), 0x7BFF (65504) and 0.
	uf16Block := bc6hMode11Solid(464, 0x3FF, 0)
	// SF16 endpoint (-512, 511, 256) unquantizes to the halves 0xFBFF (-65504), 0x7BFF (65504) and 0x3E1F (1.5302734375).
	sf16Block := bc6hMode11Solid(0x200, 0x1FF, 0x100)

	for _, tc := range []struct {
		name    string
		dxgi    uint32
		block   []byte
		format  render3d.DDSFormat
		str     string
		wantHDR [3]float32
		wantLDR color.NRGBA
	}{
		{"uf16", 95, uf16Block, render3d.DDSFormatBC6HUF16, "BC6H_UF16", [3]float32{0.53076171875, 65504, 0}, color.NRGBA{135, 255, 0, 255}},
		{"sf16", 96, sf16Block, render3d.DDSFormatBC6HSF16, "BC6H_SF16", [3]float32{0, 65504, 1.5302734375}, color.NRGBA{0, 255, 255, 255}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.format
			if f.String() != tc.str || !f.IsCompressed() || !f.IsFloat() || f.IsSRGB() || f.BytesPerBlock() != 16 || f.LevelByteSize(6, 5) != 64 {
				t.Fatalf("%s metadata: %q compressed=%v float=%v srgb=%v bpb=%d level=%d", tc.str, f.String(), f.IsCompressed(), f.IsFloat(), f.IsSRGB(), f.BytesPerBlock(), f.LevelByteSize(6, 5))
			}
			if gf, ok := f.GPUFormat(); ok || gf != gpu.FormatUndefined {
				t.Fatalf("%s GPUFormat = %s %v, want CPU decoding", tc.str, gf, ok)
			}
			data := buildDDS(ddsBuildSpec{width: 4, height: 4, mipCount: 1, dx10: true, dxgiFmt: tc.dxgi, payload: tc.block})
			d, err := render3d.DecodeDDSBytes(data)
			if err != nil || d.Format != tc.format || !d.DX10 {
				t.Fatalf("DecodeDDSBytes: d=%+v err=%v", d, err)
			}
			hdr, err := d.ToHDRImage(0, 0)
			if err != nil || hdr.Validate() != nil {
				t.Fatalf("ToHDRImage: err=%v", err)
			}
			if got := hdr.At(3, 3); got != tc.wantHDR {
				t.Fatalf("ToHDRImage texel = %v, want %v", got, tc.wantHDR)
			}
			ldr, err := d.DecodeRGBA(0, 0)
			if err != nil {
				t.Fatal(err)
			}
			if got := ldr.NRGBAAt(2, 1); got != tc.wantLDR {
				t.Fatalf("DecodeRGBA texel = %v, want clamped %v", got, tc.wantLDR)
			}

			for _, up := range []struct {
				name    string
				opts    render3d.DDSUpload
				wantFmt gpu.TextureFormat
			}{
				{"default", render3d.DDSUpload{}, gpu.FormatRGBA16Float},
				{"srgb override stays linear", render3d.DDSUpload{ColorSpace: render3d.DDSColorSpaceSRGB}, gpu.FormatRGBA16Float},
				{"force rgba8", render3d.DDSUpload{ForceRGBA8: true}, gpu.FormatRGBA8Unorm},
			} {
				t.Run(up.name, func(t *testing.T) {
					sr := gpu.NewSoftwareRendererFromConfig(8, 8, gpu.SoftwareRendererConfig{Features: new(features(true, false, false))})
					t.Cleanup(sr.Close)
					tex, img := drawDDSTexture(t, sr, data, up.opts)
					defer tex.Close()
					if tex.Format() != up.wantFmt || tex.MipLevels() != 1 {
						t.Fatalf("tex = %s %d mips, want %s 1 mip", tex.Format(), tex.MipLevels(), up.wantFmt)
					}
					px := img.RGBAAt(4, 4)
					want := tc.wantLDR
					if absDiffU8(px.R, want.R) > 2 || absDiffU8(px.G, want.G) > 2 || absDiffU8(px.B, want.B) > 2 {
						t.Fatalf("drawn pixel = %v, want ~%v", px, want)
					}
				})
			}
		})
	}

	t.Run("cubemap", func(t *testing.T) {
		// 6-face 4x4 cubemap with 3 mips (4x4, 2x2, 1x1), one block per level; face i holds red endpoint 100*(i+1).
		var payload bytes.Buffer
		for face := range 6 {
			for range 3 {
				payload.Write(bc6hMode11Solid(uint32(100*(face+1)), 0, 0x3FF))
			}
		}
		data := buildDDS(ddsBuildSpec{width: 4, height: 4, mipCount: 3, cubemap: true, dx10: true, dxgiFmt: 95, payload: payload.Bytes()})
		d, err := render3d.DecodeDDSBytes(data)
		if err != nil || !d.IsCubemap || d.MipCount != 3 || d.Format != render3d.DDSFormatBC6HUF16 {
			t.Fatalf("DecodeDDSBytes cubemap: d=%+v err=%v", d, err)
		}
		hdrCube, err := d.ToHDRCubemap()
		if err != nil {
			t.Fatalf("ToHDRCubemap: %v", err)
		}
		// Red endpoint 100 unquantizes to ((100<<16)+0x8000)>>10 = 6432 and finishes to the half (6432*31)>>6 = 0x0C2B.
		if got := hdrCube.At(gpu.CubeFacePosX, 1, 1); got[0] != 0.0002543926239013672 || got[1] != 0 || got[2] != 65504 {
			t.Fatalf("HDRCubemap +X texel = %v", got)
		}
		if !(hdrCube.At(gpu.CubeFaceNegZ, 0, 0)[0] > hdrCube.At(gpu.CubeFacePosX, 0, 0)[0]) {
			t.Fatalf("HDRCubemap faces are not distinct: %v vs %v", hdrCube.At(gpu.CubeFaceNegZ, 0, 0), hdrCube.At(gpu.CubeFacePosX, 0, 0))
		}

		sr := gpu.NewSoftwareRendererFromConfig(8, 8, gpu.SoftwareRendererConfig{Features: new(features(true, false, false))})
		t.Cleanup(sr.Close)
		cube, err := render3d.LoadDDSCubeTexture(nil, sr.Device(), bytes.NewReader(data), render3d.DDSUpload{Label: "bc6h-cube"})
		if err != nil {
			t.Fatalf("LoadDDSCubeTexture: %v", err)
		}
		defer cube.Close()
		if cube.Size() != 4 || cube.MipLevels() != 3 || cube.Format() != gpu.FormatRGBA16Float {
			t.Fatalf("GPUCubemap = %d %d mips %s, want 4 3 mips RGBA16Float", cube.Size(), cube.MipLevels(), cube.Format())
		}
		cube8, err := render3d.LoadDDSCubeTexture(nil, sr.Device(), bytes.NewReader(data), render3d.DDSUpload{ForceRGBA8: true})
		if err != nil {
			t.Fatalf("LoadDDSCubeTexture(ForceRGBA8): %v", err)
		}
		defer cube8.Close()
		if cube8.Format() != gpu.FormatRGBA8Unorm {
			t.Fatalf("ForceRGBA8 GPUCubemap format = %s, want RGBA8Unorm", cube8.Format())
		}
	})
}

func TestDecodeDDSRejectsMalformedAndOversized(t *testing.T) {
	if _, err := render3d.DecodeDDS(nil); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("nil reader: err = %v", err)
	}
	badHdrSize := buildDDS(ddsBuildSpec{width: 4, height: 4, mipCount: 1, dx10: true, dxgiFmt: 28, payload: make([]byte, 64)})
	binary.LittleEndian.PutUint32(badHdrSize[4:8], 120)

	cases := map[string][]byte{
		"empty":              nil,
		"bad magic":          append([]byte("NOPE"), make([]byte, 128)...),
		"bad header size":    badHdrSize,
		"zero dims":          buildDDS(ddsBuildSpec{width: 0, height: 4, mipCount: 1, dx10: true, dxgiFmt: 28}),
		"too large dims":     buildDDS(ddsBuildSpec{width: 32768, height: 32768, mipCount: 1, dx10: true, dxgiFmt: 28}),
		"too many mips":      buildDDS(ddsBuildSpec{width: 4, height: 4, mipCount: 10, dx10: true, dxgiFmt: 28, payload: make([]byte, 1024)}),
		"int32 wrap mips":    buildDDS(ddsBuildSpec{width: 4, height: 4, mipCount: 0x80000001, dx10: true, dxgiFmt: 28, payload: make([]byte, 1024)}),
		"16bit rgb with a":   buildDDS(ddsBuildSpec{width: 2, height: 2, mipCount: 1, pfFlags: 0x41, bitCount: 16, rMask: 0x00FF, gMask: 0xFF00, bMask: 0, aMask: 0xF000, payload: make([]byte, 8)}),
		"incomplete cubemap": buildDDS(ddsBuildSpec{width: 4, height: 4, mipCount: 1, caps2: 0x200 | 0x400, pfFlags: 0x4, fourCC: makeFourCC("DXT1"), payload: make([]byte, 64)}),
		"non-square cubemap": buildDDS(ddsBuildSpec{width: 8, height: 4, mipCount: 1, cubemap: true, dx10: true, dxgiFmt: 28, payload: make([]byte, 1024)}),
		"3d volume":          buildDDS(ddsBuildSpec{width: 4, height: 4, mipCount: 1, caps2: 0x200000, pfFlags: 0x4, fourCC: makeFourCC("DXT1"), payload: make([]byte, 64)}),
		"dx10 3d":            buildDDS(ddsBuildSpec{width: 4, height: 4, mipCount: 1, dx10: true, dxgiFmt: 28, resDim: 4, payload: make([]byte, 64)}),
		"dx10 array":         buildDDS(ddsBuildSpec{width: 4, height: 4, mipCount: 1, dx10: true, dxgiFmt: 28, arraySize: 2, payload: make([]byte, 128)}),
		"unknown dxgi":       buildDDS(ddsBuildSpec{width: 4, height: 4, mipCount: 1, dx10: true, dxgiFmt: 999, payload: make([]byte, 64)}),
		"unknown fourcc":     buildDDS(ddsBuildSpec{width: 4, height: 4, mipCount: 1, pfFlags: 0x4, fourCC: makeFourCC("ZZZZ"), payload: make([]byte, 64)}),
		"truncated payload":  buildDDS(ddsBuildSpec{width: 8, height: 8, mipCount: 1, dx10: true, dxgiFmt: 28, payload: make([]byte, 16)}),
		"truncated bc6h":     buildDDS(ddsBuildSpec{width: 8, height: 8, mipCount: 1, dx10: true, dxgiFmt: 96, payload: make([]byte, 48)}),
		"exceeds byte limit": buildDDS(ddsBuildSpec{width: 16384, height: 16384, mipCount: 1, dx10: true, dxgiFmt: 28}),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := render3d.DecodeDDSBytes(data)
			runtime.ReadMemStats(&after)
			if !errors.Is(err, render3d.ErrInvalidTexture) {
				t.Fatalf("err = %v, want ErrInvalidTexture", err)
			}
			if grew := after.TotalAlloc - before.TotalAlloc; grew > 4<<20 {
				t.Fatalf("allocated %d bytes before failing", grew)
			}
		})
	}

	// Opaque streaming reader (no Len/Size) with huge valid-under-budget header (16384x4096 RGBA8 = 256 MiB)
	// truncated after header must read incrementally and fail without pre-allocating 256 MiB.
	hugeOpaque := buildDDS(ddsBuildSpec{width: 16384, height: 4096, mipCount: 1, dx10: true, dxgiFmt: 28, payload: make([]byte, 256)})
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := render3d.DecodeDDS(io.NopCloser(bytes.NewReader(hugeOpaque)))
	runtime.ReadMemStats(&after)
	if !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("opaque truncated DDS: err = %v, want ErrInvalidTexture", err)
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 4<<20 {
		t.Fatalf("opaque truncated DDS allocated %d bytes before failing", grew)
	}
}

func FuzzDecodeDDS(f *testing.F) {
	f.Add([]byte{})
	f.Add(buildDDS(ddsBuildSpec{width: 4, height: 4, mipCount: 1, dx10: true, dxgiFmt: 28, payload: make([]byte, 64)}))
	f.Add(buildDDS(ddsBuildSpec{width: 4, height: 4, mipCount: 1, pfFlags: 0x4, fourCC: makeFourCC("DXT1"), payload: make([]byte, 8)}))
	f.Add(buildDDS(ddsBuildSpec{width: 4, height: 4, mipCount: 1, cubemap: true, dx10: true, dxgiFmt: 71, payload: make([]byte, 48)}))

	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := render3d.DecodeDDSBytes(data)
		if err != nil {
			if !errors.Is(err, render3d.ErrInvalidTexture) {
				t.Fatalf("error %v does not wrap ErrInvalidTexture", err)
			}
			return
		}
		if d.Width <= 0 || d.Height <= 0 || len(d.Faces) != d.FaceCount {
			t.Fatalf("inconsistent DDSImage %+v", d)
		}
		if d.Width*d.Height <= 65536 {
			if _, err := d.DecodeRGBA(0, 0); err != nil {
				t.Fatalf("DecodeRGBA(0,0) failed on valid DDS: %v", err)
			}
		}
	})
}

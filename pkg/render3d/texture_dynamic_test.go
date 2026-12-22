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
	"github.com/nsgo-dev/nsgo/gpu"
)

func readTexMipSync(t *testing.T, dev *gpu.Device, sr *gpu.SoftwareRenderer, tex *gpu.Texture, mip uint32) []byte {
	t.Helper()
	var (
		got     []byte
		readErr error
		called  bool
	)
	dev.ReadTexture(tex, gpu.TextureRegion{MipLevel: mip}, func(rgba []byte, err error) {
		got = append([]byte(nil), rgba...)
		readErr = err
		called = true
	})
	sr.WaitIdle()
	if !called {
		t.Fatalf("ReadTexture(mip=%d): callback not invoked", mip)
	}
	if readErr != nil {
		t.Fatalf("ReadTexture(mip=%d): %v", mip, readErr)
	}
	return got
}

func solidPixels(w, h int, rgba [4]byte) []byte {
	pix := make([]byte, w*h*4)
	for i := 0; i < len(pix); i += 4 {
		copy(pix[i:i+4], rgba[:])
	}
	return pix
}

func solidPaddedPixels(w, h, stride int, rgba [4]byte, pad byte) []byte {
	pix := make([]byte, h*stride)
	for i := range pix {
		pix[i] = pad
	}
	for y := range h {
		for x := range w {
			off := y*stride + x*4
			copy(pix[off:off+4], rgba[:])
		}
	}
	return pix
}

func TestTextureUpdateRegionAndSubImage(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	baseColor := [4]byte{20, 40, 60, 255}
	patchColor := [4]byte{200, 100, 50, 255}
	const texW, texH = 8, 8

	tex, err := render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
		Width:  texW,
		Height: texH,
		Format: gpu.FormatRGBA8Unorm,
		Pixels: solidPixels(texW, texH, baseColor),
	}, render3d.TextureUpload{Label: "region-base"})
	if err != nil {
		t.Fatalf("UploadTexturePixels: %v", err)
	}
	t.Cleanup(func() { _ = tex.Close() })

	// Update interior 3x2 region at (2, 3) using a padded stride (20 bytes/row instead of 12).
	const rx, ry, rw, rh = 2, 3, 3, 2
	const paddedStride = 20
	err = tex.UpdateRegion(dev, rx, ry, render3d.PixelBuffer{
		Width:  rw,
		Height: rh,
		Stride: paddedStride,
		Format: gpu.FormatRGBA8Unorm,
		Pixels: solidPaddedPixels(rw, rh, paddedStride, patchColor, 0xEE),
	})
	if err != nil {
		t.Fatalf("UpdateRegion: %v", err)
	}

	got := readTexMipSync(t, dev, sr, tex.Texture(), 0)
	if len(got) != texW*texH*4 {
		t.Fatalf("ReadTexture len = %d, want %d", len(got), texW*texH*4)
	}
	for y := range texH {
		for x := range texW {
			off := (y*texW + x) * 4
			px := [4]byte{got[off], got[off+1], got[off+2], got[off+3]}
			inside := x >= rx && x < rx+rw && y >= ry && y < ry+rh
			want := baseColor
			if inside {
				want = patchColor
			}
			if px != want {
				t.Fatalf("texel (%d,%d) = %v, want %v (inside=%v)", x, y, px, want, inside)
			}
		}
	}

	// UpdateSubImage with a non-zero-origin *image.NRGBA sub-image at (5, 1).
	subSrc := image.NewNRGBA(image.Rect(0, 0, 6, 6))
	subColor := color.NRGBA{R: 15, G: 210, B: 90, A: 128}
	for y := 2; y < 4; y++ {
		for x := 3; x < 5; x++ {
			subSrc.SetNRGBA(x, y, subColor)
		}
	}
	if err := tex.UpdateSubImage(dev, 5, 1, subSrc.SubImage(image.Rect(3, 2, 5, 4))); err != nil {
		t.Fatalf("UpdateSubImage(NRGBA sub): %v", err)
	}

	// UpdateSubImage with premultiplied *image.RGBA at (0, 6), 2x2.
	rgbaImg := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			// Premultiplied (128, 64, 0, 128) -> straight ~(255, 128, 0, 128).
			rgbaImg.SetRGBA(x, y, color.RGBA{R: 128, G: 64, B: 0, A: 128})
		}
	}
	if err := tex.UpdateSubImage(dev, 0, 6, rgbaImg); err != nil {
		t.Fatalf("UpdateSubImage(RGBA): %v", err)
	}

	got = readTexMipSync(t, dev, sr, tex.Texture(), 0)
	for y := range texH {
		for x := range texW {
			off := (y*texW + x) * 4
			px := [4]byte{got[off], got[off+1], got[off+2], got[off+3]}
			switch {
			case x >= rx && x < rx+rw && y >= ry && y < ry+rh:
				if px != patchColor {
					t.Fatalf("first patch (%d,%d) disturbed: got %v want %v", x, y, px, patchColor)
				}
			case x >= 5 && x < 7 && y >= 1 && y < 3:
				want := [4]byte{subColor.R, subColor.G, subColor.B, subColor.A}
				if px != want {
					t.Fatalf("NRGBA sub (%d,%d) = %v, want %v", x, y, px, want)
				}
			case x >= 0 && x < 2 && y >= 6 && y < 8:
				if px[0] < 253 || px[1] < 126 || px[1] > 129 || px[2] != 0 || px[3] != 128 {
					t.Fatalf("RGBA sub (%d,%d) = %v, want ~[255 128 0 128]", x, y, px)
				}
			default:
				if px != baseColor {
					t.Fatalf("untouched texel (%d,%d) = %v, want %v", x, y, px, baseColor)
				}
			}
		}
	}

	// Verify R8Unorm and RG8Unorm sub-rect updates leave surrounding texels untouched.
	r8Init := bytes.Repeat([]byte{33}, 16)
	r8Tex, err := render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
		Width: 4, Height: 4, Format: gpu.FormatR8Unorm, Pixels: r8Init,
	}, render3d.TextureUpload{Label: "r8-region"})
	if err != nil {
		t.Fatalf("UploadTexturePixels R8: %v", err)
	}
	t.Cleanup(func() { _ = r8Tex.Close() })
	if err := r8Tex.UpdateRegion(dev, 1, 2, render3d.PixelBuffer{
		Width: 2, Height: 1, Format: gpu.FormatR8Unorm, Pixels: []byte{200, 210},
	}); err != nil {
		t.Fatalf("UpdateRegion R8: %v", err)
	}
	r8Got := readTexMipSync(t, dev, sr, r8Tex.Texture(), 0)
	r8Step := len(r8Got) / 16
	if r8Step != 1 && r8Step != 4 {
		t.Fatalf("R8 ReadTexture len = %d, want 16 or 64", len(r8Got))
	}
	for y := range 4 {
		for x := range 4 {
			want := byte(33)
			if y == 2 && x == 1 {
				want = 200
			} else if y == 2 && x == 2 {
				want = 210
			}
			if got := r8Got[(y*4+x)*r8Step]; got != want {
				t.Fatalf("R8 (%d,%d) = %d, want %d", x, y, got, want)
			}
		}
	}

	rg8Init := bytes.Repeat([]byte{10, 20}, 16)
	rg8Tex, err := render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
		Width: 4, Height: 4, Format: gpu.FormatRG8Unorm, Pixels: rg8Init,
	}, render3d.TextureUpload{Label: "rg8-region"})
	if err != nil {
		t.Fatalf("UploadTexturePixels RG8: %v", err)
	}
	t.Cleanup(func() { _ = rg8Tex.Close() })
	if err := rg8Tex.UpdateRegion(dev, 2, 1, render3d.PixelBuffer{
		Width: 2, Height: 2, Format: gpu.FormatRG8Unorm,
		Pixels: []byte{100, 150, 100, 150, 100, 150, 100, 150},
	}); err != nil {
		t.Fatalf("UpdateRegion RG8: %v", err)
	}
	rg8Got := readTexMipSync(t, dev, sr, rg8Tex.Texture(), 0)
	rg8Step := len(rg8Got) / 16
	if rg8Step != 2 && rg8Step != 4 {
		t.Fatalf("RG8 ReadTexture len = %d, want 32 or 64", len(rg8Got))
	}
	for y := range 4 {
		for x := range 4 {
			off := (y*4 + x) * rg8Step
			inside := x >= 2 && x < 4 && y >= 1 && y < 3
			wantR, wantG := byte(10), byte(20)
			if inside {
				wantR, wantG = 100, 150
			}
			if rg8Got[off] != wantR || rg8Got[off+1] != wantG {
				t.Fatalf("RG8 (%d,%d) = (%d,%d), want (%d,%d)", x, y, rg8Got[off], rg8Got[off+1], wantR, wantG)
			}
		}
	}
}

func TestTextureUpdateRegionValidationErrors(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	tex, err := render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
		Width: 4, Height: 4, Format: gpu.FormatRGBA8Unorm, Pixels: make([]byte, 4*4*4),
	}, render3d.TextureUpload{Label: "region-err"})
	if err != nil {
		t.Fatalf("UploadTexturePixels: %v", err)
	}
	defer func() { _ = tex.Close() }()

	valid2x2 := render3d.PixelBuffer{Width: 2, Height: 2, Format: gpu.FormatRGBA8Unorm, Pixels: make([]byte, 16)}

	errCases := []struct {
		name string
		x, y uint32
		buf  render3d.PixelBuffer
	}{
		{"x+w exceeds width", 3, 0, valid2x2},
		{"y+h exceeds height", 0, 3, valid2x2},
		{"x == width", 4, 0, render3d.PixelBuffer{Width: 1, Height: 1, Pixels: make([]byte, 4)}},
		{"y == height", 0, 4, render3d.PixelBuffer{Width: 1, Height: 1, Pixels: make([]byte, 4)}},
		{"x uint32 wraparound", math.MaxUint32, 0, valid2x2},
		{"y uint32 wraparound", 0, math.MaxUint32, valid2x2},
		{"zero width", 0, 0, render3d.PixelBuffer{Width: 0, Height: 2, Pixels: make([]byte, 8)}},
		{"zero height", 0, 0, render3d.PixelBuffer{Width: 2, Height: 0, Pixels: make([]byte, 8)}},
		{"short pixels", 0, 0, render3d.PixelBuffer{Width: 2, Height: 2, Pixels: make([]byte, 15)}},
		{"short padded pixels", 0, 0, render3d.PixelBuffer{Width: 2, Height: 2, Stride: 12, Pixels: make([]byte, 19)}},
		{"wrong format R8 into RGBA8", 0, 0, render3d.PixelBuffer{Width: 2, Height: 2, Format: gpu.FormatR8Unorm, Pixels: make([]byte, 4)}},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tex.UpdateRegion(dev, tc.x, tc.y, tc.buf); !errors.Is(err, render3d.ErrInvalidTexture) {
				t.Fatalf("UpdateRegion(%s) = %v, want ErrInvalidTexture", tc.name, err)
			}
		})
	}

	if err := tex.UpdateRegion(nil, 0, 0, valid2x2); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("UpdateRegion(nil dev) = %v, want ErrDeviceLost", err)
	}
	if err := tex.UpdateSubImage(dev, 0, 0, nil); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UpdateSubImage(nil img) = %v, want ErrInvalidTexture", err)
	}

	var nilTex *render3d.GPUTexture
	if err := nilTex.UpdateRegion(dev, 0, 0, valid2x2); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("nil.UpdateRegion = %v, want ErrInvalidTexture", err)
	}

	// Read-only wrapped texture (missing TextureCopyDst).
	roRaw, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "ro", Dimension: gpu.Dim2D, Width: 4, Height: 4, Format: gpu.FormatRGBA8Unorm,
		Usage: gpu.TextureSampled,
	})
	if err != nil {
		t.Fatalf("CreateTexture ro: %v", err)
	}
	defer func() { _ = roRaw.Close() }()
	roWrap, err := render3d.WrapGPUTexture(roRaw)
	if err != nil {
		t.Fatalf("WrapGPUTexture ro: %v", err)
	}
	defer func() { _ = roWrap.Close() }()
	if err := roWrap.UpdateRegion(dev, 0, 0, valid2x2); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UpdateRegion on non-CopyDst texture = %v, want ErrInvalidTexture", err)
	}

	// Array texture (non-2D).
	arrRaw, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "arr", Dimension: gpu.Dim2DArray, Width: 4, Height: 4, Layers: 2, Format: gpu.FormatRGBA8Unorm,
		Usage: gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture arr: %v", err)
	}
	defer func() { _ = arrRaw.Close() }()
	arrWrap, err := render3d.WrapGPUTexture(arrRaw)
	if err != nil {
		t.Fatalf("WrapGPUTexture arr: %v", err)
	}
	defer func() { _ = arrWrap.Close() }()
	if err := arrWrap.UpdateRegion(dev, 0, 0, valid2x2); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UpdateRegion on Dim2DArray = %v, want ErrInvalidTexture", err)
	}

	// Compressed texture rejection (when device supports a block format).
	for _, compFmt := range []gpu.TextureFormat{gpu.FormatBC7RGBAUnorm, gpu.FormatBC1RGBAUnorm, gpu.FormatETC2RGBA8Unorm, gpu.FormatASTC4x4Unorm} {
		if !dev.SupportsCompressedFormat(compFmt) {
			continue
		}
		compRaw, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label: "comp", Dimension: gpu.Dim2D, Width: 4, Height: 4, Format: compFmt,
			Usage: gpu.TextureSampled | gpu.TextureCopyDst,
		})
		if err != nil {
			t.Fatalf("CreateTexture(%s): %v", compFmt, err)
		}
		compWrap, err := render3d.WrapGPUTexture(compRaw)
		if err != nil {
			_ = compRaw.Close()
			t.Fatalf("WrapGPUTexture(%s): %v", compFmt, err)
		}
		if err := compWrap.UpdateRegion(dev, 0, 0, valid2x2); !errors.Is(err, render3d.ErrInvalidTexture) {
			t.Errorf("UpdateRegion on compressed %s = %v, want ErrInvalidTexture", compFmt, err)
		}
		if err := compWrap.UpdateMip(dev, 0, render3d.PixelBuffer{Width: 4, Height: 4, Pixels: make([]byte, 64)}); !errors.Is(err, render3d.ErrInvalidTexture) {
			t.Errorf("UpdateMip on compressed %s = %v, want ErrInvalidTexture", compFmt, err)
		}
		if err := compWrap.GenerateMipmaps(dev); !errors.Is(err, render3d.ErrInvalidTexture) {
			t.Errorf("GenerateMipmaps on compressed %s = %v, want ErrInvalidTexture", compFmt, err)
		}
		_ = compWrap.Close()
		_ = compRaw.Close()
		break
	}

	// Closed texture rejection.
	_ = tex.Close()
	if err := tex.UpdateRegion(dev, 0, 0, valid2x2); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UpdateRegion(closed) = %v, want ErrInvalidTexture", err)
	}
}

func TestUploadTextureMipsAndUpdateMip(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	baseTexBytes, baseBufBytes := render3d.ResourceTotals()

	red := [4]byte{255, 0, 0, 255}
	green := [4]byte{0, 255, 0, 255}
	blue := [4]byte{0, 0, 255, 255}
	yellow := [4]byte{255, 255, 0, 255}

	levels := []render3d.PixelBuffer{
		{Width: 4, Height: 4, Format: gpu.FormatRGBA8Unorm, Pixels: solidPixels(4, 4, red)},
		{Width: 2, Height: 2, Stride: 16, Format: gpu.FormatRGBA8Unorm, Pixels: solidPaddedPixels(2, 2, 16, green, 0xAA)},
		{Width: 1, Height: 1, Format: gpu.FormatRGBA8Unorm, Pixels: solidPixels(1, 1, blue)},
	}

	tex, err := render3d.UploadTextureMips(nil, dev, levels, render3d.TextureUpload{Label: "custom-mips"})
	if err != nil {
		t.Fatalf("UploadTextureMips: %v", err)
	}
	if tex.Width() != 4 || tex.Height() != 4 || tex.MipLevels() != 3 || !tex.Owned() {
		t.Fatalf("metadata = %dx%d mips=%d owned=%v, want 4x4 mips=3 owned=true", tex.Width(), tex.Height(), tex.MipLevels(), tex.Owned())
	}
	// 4x4*4 (64) + 2x2*4 (16) + 1x1*4 (4) = 84 bytes.
	if got := tex.ByteSize(); got != 84 {
		t.Fatalf("ByteSize = %d, want 84", got)
	}
	afterTexBytes, afterBufBytes := render3d.ResourceTotals()
	if afterTexBytes-baseTexBytes != 84 || afterBufBytes != baseBufBytes {
		t.Fatalf("ResourceTotals delta = (%d, %d), want (84, 0)", afterTexBytes-baseTexBytes, afterBufBytes-baseBufBytes)
	}

	// Verify each mip level matches its exact distinct caller color (not box-filtered average).
	checkMipSolid := func(mip uint32, want [4]byte) {
		t.Helper()
		px := readTexMipSync(t, dev, sr, tex.Texture(), mip)
		mw, mh := gpu.MipSize(4, 4, mip)
		if len(px) != int(mw*mh*4) {
			t.Fatalf("mip %d len = %d, want %d", mip, len(px), mw*mh*4)
		}
		for i := 0; i < len(px); i += 4 {
			got := [4]byte{px[i], px[i+1], px[i+2], px[i+3]}
			if got != want {
				t.Fatalf("mip %d pixel %d = %v, want %v", mip, i/4, got, want)
			}
		}
	}
	checkMipSolid(0, red)
	checkMipSolid(1, green)
	checkMipSolid(2, blue)

	// UpdateMip level 1 to yellow (with padded stride); mip 0 and mip 2 must stay untouched.
	if err := tex.UpdateMip(dev, 1, render3d.PixelBuffer{
		Width: 2, Height: 2, Stride: 12, Format: gpu.FormatRGBA8Unorm,
		Pixels: solidPaddedPixels(2, 2, 12, yellow, 0xCC),
	}); err != nil {
		t.Fatalf("UpdateMip(1): %v", err)
	}
	checkMipSolid(0, red)
	checkMipSolid(1, yellow)
	checkMipSolid(2, blue)

	// UpdateRegion on custom-mip texture updates only mip 0 without overwriting custom mip 1 or mip 2.
	cyan := [4]byte{0, 255, 255, 255}
	if err := tex.UpdateRegion(dev, 1, 1, render3d.PixelBuffer{
		Width: 2, Height: 2, Pixels: solidPixels(2, 2, cyan),
	}); err != nil {
		t.Fatalf("UpdateRegion on custom-mip texture: %v", err)
	}
	checkMipSolid(1, yellow)
	checkMipSolid(2, blue)

	// Also verify UpdateMip works on a wrapped writable mipmapped texture.
	rawMipTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "wrapped-mips", Dimension: gpu.Dim2D, Width: 4, Height: 4, MipLevels: 3,
		Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture wrapped-mips: %v", err)
	}
	defer func() { _ = rawMipTex.Close() }()
	wrapMip, err := render3d.WrapGPUTexture(rawMipTex)
	if err != nil {
		t.Fatalf("WrapGPUTexture: %v", err)
	}
	if err := wrapMip.UpdateMip(dev, 2, render3d.PixelBuffer{Width: 1, Height: 1, Pixels: solidPixels(1, 1, yellow)}); err != nil {
		t.Fatalf("wrapped UpdateMip(2): %v", err)
	}
	if got := readTexMipSync(t, dev, sr, rawMipTex, 2); !bytes.Equal(got, yellow[:]) {
		t.Fatalf("wrapped mip 2 = %v, want %v", got, yellow)
	}
	_ = wrapMip.Close()

	// Non-power-of-two progression (5x3 -> 2x1 -> 1x1) and partial chain (2 of 3 levels).
	npotTex, err := render3d.UploadTextureMips(nil, dev, []render3d.PixelBuffer{
		{Width: 5, Height: 3, Format: gpu.FormatR8Unorm, Pixels: bytes.Repeat([]byte{40}, 15)},
		{Width: 2, Height: 1, Format: gpu.FormatR8Unorm, Pixels: []byte{180, 180}},
	}, render3d.TextureUpload{Label: "npot-r8"})
	if err != nil {
		t.Fatalf("UploadTextureMips npot: %v", err)
	}
	if npotTex.MipLevels() != 2 || npotTex.ByteSize() != 17 {
		t.Fatalf("npot metadata = mips:%d bytes:%d, want 2 / 17", npotTex.MipLevels(), npotTex.ByteSize())
	}
	npotMip1 := readTexMipSync(t, dev, sr, npotTex.Texture(), 1)
	npotStep := len(npotMip1) / 2
	if (npotStep != 1 && npotStep != 4) || npotMip1[0] != 180 || npotMip1[npotStep] != 180 {
		t.Fatalf("npot mip 1 = %v, want R=180 for both texels", npotMip1)
	}
	_ = npotTex.Close()

	// Closing must untrack the full mip-chain byte size cleanly.
	if err := tex.Close(); err != nil {
		t.Fatalf("tex.Close: %v", err)
	}
	endTexBytes, endBufBytes := render3d.ResourceTotals()
	if endTexBytes != baseTexBytes || endBufBytes != baseBufBytes {
		t.Fatalf("ResourceTotals after Close = (%d, %d), want (%d, %d)", endTexBytes, endBufBytes, baseTexBytes, baseBufBytes)
	}
}

func TestUploadTextureMipsAndUpdateMipValidationErrors(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	// Empty levels slice.
	if _, err := render3d.UploadTextureMips(nil, dev, nil, render3d.TextureUpload{}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UploadTextureMips(empty) = %v, want ErrInvalidTexture", err)
	}
	// Too many mip levels (4x4 supports at most 3 levels).
	tooMany := []render3d.PixelBuffer{
		{Width: 4, Height: 4, Pixels: make([]byte, 64)},
		{Width: 2, Height: 2, Pixels: make([]byte, 16)},
		{Width: 1, Height: 1, Pixels: make([]byte, 4)},
		{Width: 1, Height: 1, Pixels: make([]byte, 4)},
	}
	if _, err := render3d.UploadTextureMips(nil, dev, tooMany, render3d.TextureUpload{}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UploadTextureMips(tooMany) = %v, want ErrInvalidTexture", err)
	}
	// Mismatched mip dimensions.
	badDims := []render3d.PixelBuffer{
		{Width: 4, Height: 4, Pixels: make([]byte, 64)},
		{Width: 3, Height: 2, Pixels: make([]byte, 24)},
	}
	if _, err := render3d.UploadTextureMips(nil, dev, badDims, render3d.TextureUpload{}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UploadTextureMips(badDims) = %v, want ErrInvalidTexture", err)
	}
	// Inconsistent format across levels.
	badFmt := []render3d.PixelBuffer{
		{Width: 4, Height: 4, Format: gpu.FormatRGBA8Unorm, Pixels: make([]byte, 64)},
		{Width: 2, Height: 2, Format: gpu.FormatR8Unorm, Pixels: make([]byte, 4)},
	}
	if _, err := render3d.UploadTextureMips(nil, dev, badFmt, render3d.TextureUpload{}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UploadTextureMips(badFmt) = %v, want ErrInvalidTexture", err)
	}
	// Inconsistent sRGB vs linear across levels when opts.SRGB == false.
	badSRGB := []render3d.PixelBuffer{
		{Width: 4, Height: 4, Format: gpu.FormatRGBA8Unorm, Pixels: make([]byte, 64)},
		{Width: 2, Height: 2, Format: gpu.FormatRGBA8UnormSRGB, Pixels: make([]byte, 16)},
	}
	if _, err := render3d.UploadTextureMips(nil, dev, badSRGB, render3d.TextureUpload{}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UploadTextureMips(badSRGB) = %v, want ErrInvalidTexture", err)
	}
	// Short pixels in level 1.
	shortLvl := []render3d.PixelBuffer{
		{Width: 4, Height: 4, Pixels: make([]byte, 64)},
		{Width: 2, Height: 2, Pixels: make([]byte, 12)},
	}
	if _, err := render3d.UploadTextureMips(nil, dev, shortLvl, render3d.TextureUpload{}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UploadTextureMips(shortLvl) = %v, want ErrInvalidTexture", err)
	}
	// Nil device.
	if _, err := render3d.UploadTextureMips(nil, nil, []render3d.PixelBuffer{{Width: 2, Height: 2, Pixels: make([]byte, 16)}}, render3d.TextureUpload{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("UploadTextureMips(nil dev) = %v, want ErrDeviceLost", err)
	}

	// UpdateMip validation errors.
	tex, err := render3d.UploadTextureMips(nil, dev, []render3d.PixelBuffer{
		{Width: 4, Height: 4, Pixels: make([]byte, 64)},
		{Width: 2, Height: 2, Pixels: make([]byte, 16)},
	}, render3d.TextureUpload{})
	if err != nil {
		t.Fatalf("UploadTextureMips: %v", err)
	}
	defer func() { _ = tex.Close() }()

	if err := tex.UpdateMip(dev, 2, render3d.PixelBuffer{Width: 1, Height: 1, Pixels: make([]byte, 4)}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UpdateMip(out-of-range level) = %v, want ErrInvalidTexture", err)
	}
	if err := tex.UpdateMip(dev, 1, render3d.PixelBuffer{Width: 4, Height: 4, Pixels: make([]byte, 64)}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UpdateMip(wrong size) = %v, want ErrInvalidTexture", err)
	}
	if err := tex.UpdateMip(dev, 1, render3d.PixelBuffer{Width: 2, Height: 2, Format: gpu.FormatR8Unorm, Pixels: make([]byte, 4)}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UpdateMip(wrong format) = %v, want ErrInvalidTexture", err)
	}
	if err := tex.UpdateMip(nil, 1, render3d.PixelBuffer{Width: 2, Height: 2, Pixels: make([]byte, 16)}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("UpdateMip(nil dev) = %v, want ErrDeviceLost", err)
	}
}

func TestTextureGPUMipmapsNativeAndFallback(t *testing.T) {
	modes := []struct {
		name     string
		features *gpu.Features // nil uses default software renderer (MipmapGeneration: true)
	}{
		{"native-gpu-mipgen", nil},
		{"fallback-without-feature", &gpu.Features{Depth32Float: true}},
	}

	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			var sr *gpu.SoftwareRenderer
			if mode.features == nil {
				sr = gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
			} else {
				sr = gpu.NewSoftwareRendererWithFeatures(16, 16, gpu.FormatUndefined, *mode.features)
			}
			t.Cleanup(sr.Close)
			dev := sr.Device()

			baseTexBytes, baseBufBytes := render3d.ResourceTotals()

			// 1. sRGB 4x4 black/white 2x2 checkerboard with GPUMipmaps: true (Mipmaps left false!).
			bw := checkerImage(4, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, color.NRGBA{R: 0, G: 0, B: 0, A: 255})
			tex, err := render3d.UploadTexture(nil, dev, bw, render3d.TextureUpload{
				Label:      "gpu-mips-srgb",
				SRGB:       true,
				GPUMipmaps: true,
			})
			if err != nil {
				t.Fatalf("UploadTexture(GPUMipmaps): %v", err)
			}
			if tex.MipLevels() != 3 {
				t.Fatalf("MipLevels = %d, want 3", tex.MipLevels())
			}
			// Must include TextureRenderAttachment so shader fallback works on backends without Features.MipmapGeneration.
			if tex.Texture().Desc().Usage&gpu.TextureRenderAttachment == 0 {
				t.Fatal("GPUMipmaps texture missing TextureRenderAttachment usage")
			}

			// Mip 2 (1x1) of black/white 50/50 checkerboard in linear light is linear 0.5 -> sRGB ~188.
			mip2 := readTexMipSync(t, dev, sr, tex.Texture(), 2)
			if len(mip2) != 4 || mip2[0] < 185 || mip2[0] > 190 || mip2[3] != 255 {
				t.Fatalf("initial sRGB mip 2 = %v, want ~[188 188 188 255]", mip2)
			}

			// 2. UpdatePixels with solid red -> mip 2 becomes solid red.
			redImg := image.NewNRGBA(image.Rect(0, 0, 4, 4))
			for y := range 4 {
				for x := range 4 {
					redImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
				}
			}
			if err := tex.UpdateImage(dev, redImg); err != nil {
				t.Fatalf("UpdateImage: %v", err)
			}
			mip2 = readTexMipSync(t, dev, sr, tex.Texture(), 2)
			if mip2[0] != 255 || mip2[1] != 0 || mip2[2] != 0 || mip2[3] != 255 {
				t.Fatalf("after UpdateImage mip 2 = %v, want [255 0 0 255]", mip2)
			}

			// 3. UpdateRegion half the 4x4 texture (left 2x4) to green -> mip 2 becomes linear average (0.5, 0.5, 0) -> sRGB (~188, ~188, 0, 255).
			greenPatch := solidPixels(2, 4, [4]byte{0, 255, 0, 255})
			if err := tex.UpdateRegion(dev, 0, 0, render3d.PixelBuffer{
				Width: 2, Height: 4, Format: gpu.FormatRGBA8UnormSRGB, Pixels: greenPatch,
			}); err != nil {
				t.Fatalf("UpdateRegion: %v", err)
			}
			mip2 = readTexMipSync(t, dev, sr, tex.Texture(), 2)
			if mip2[0] < 185 || mip2[0] > 190 || mip2[1] < 185 || mip2[1] > 190 || mip2[2] != 0 || mip2[3] != 255 {
				t.Fatalf("after UpdateRegion mip 2 = %v, want ~[188 188 0 255]", mip2)
			}

			// 4. Explicit GenerateMipmaps after UpdateMip(0, solid blue) -> mip 2 becomes solid blue.
			if err := tex.UpdateMip(dev, 0, render3d.PixelBuffer{
				Width: 4, Height: 4, Pixels: solidPixels(4, 4, [4]byte{0, 0, 255, 255}),
			}); err != nil {
				t.Fatalf("UpdateMip(0): %v", err)
			}
			if err := tex.GenerateMipmaps(dev); err != nil {
				t.Fatalf("GenerateMipmaps: %v", err)
			}
			mip2 = readTexMipSync(t, dev, sr, tex.Texture(), 2)
			if mip2[0] != 0 || mip2[1] != 0 || mip2[2] != 255 || mip2[3] != 255 {
				t.Fatalf("after GenerateMipmaps mip 2 = %v, want [0 0 255 255]", mip2)
			}

			// 5. Verify R8Unorm and RG8Unorm with GPUMipmaps + UpdateRegion.
			r8Tex, err := render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
				Width: 2, Height: 2, Format: gpu.FormatR8Unorm, Pixels: []byte{0, 0, 0, 0},
			}, render3d.TextureUpload{Label: "gpu-mips-r8", GPUMipmaps: true})
			if err != nil {
				t.Fatalf("UploadTexturePixels R8 GPUMipmaps: %v", err)
			}
			if err := r8Tex.UpdateRegion(dev, 0, 0, render3d.PixelBuffer{
				Width: 2, Height: 1, Format: gpu.FormatR8Unorm, Pixels: []byte{200, 200},
			}); err != nil {
				t.Fatalf("R8 UpdateRegion: %v", err)
			}
			r8Mip1 := readTexMipSync(t, dev, sr, r8Tex.Texture(), 1)
			if (len(r8Mip1) != 1 && len(r8Mip1) != 4) || r8Mip1[0] < 99 || r8Mip1[0] > 101 {
				t.Fatalf("R8 mip 1 = %v, want R~100", r8Mip1)
			}
			_ = r8Tex.Close()

			rg8Tex, err := render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
				Width: 2, Height: 2, Format: gpu.FormatRG8Unorm, Pixels: []byte{0, 200, 0, 200, 0, 200, 0, 200},
			}, render3d.TextureUpload{Label: "gpu-mips-rg8", GPUMipmaps: true})
			if err != nil {
				t.Fatalf("UploadTexturePixels RG8 GPUMipmaps: %v", err)
			}
			if err := rg8Tex.UpdateRegion(dev, 0, 0, render3d.PixelBuffer{
				Width: 2, Height: 1, Format: gpu.FormatRG8Unorm, Pixels: []byte{200, 0, 200, 0},
			}); err != nil {
				t.Fatalf("RG8 UpdateRegion: %v", err)
			}
			rg8Mip1 := readTexMipSync(t, dev, sr, rg8Tex.Texture(), 1)
			if (len(rg8Mip1) != 2 && len(rg8Mip1) != 4) || rg8Mip1[0] < 99 || rg8Mip1[0] > 101 || rg8Mip1[1] < 99 || rg8Mip1[1] > 101 {
				t.Fatalf("RG8 mip 1 = %v, want RG~(100, 100)", rg8Mip1)
			}
			_ = rg8Tex.Close()

			// 6. On fallback device without Features.MipmapGeneration, GenerateMipmaps on a CPU-only mip texture (no TextureRenderAttachment) returns ErrUnsupported.
			if mode.features != nil {
				cpuOnly, err := render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
					Width: 4, Height: 4, Pixels: make([]byte, 64),
				}, render3d.TextureUpload{Mipmaps: true})
				if err != nil {
					t.Fatalf("UploadTexturePixels cpuOnly: %v", err)
				}
				if err := cpuOnly.GenerateMipmaps(dev); !errors.Is(err, gpu.ErrUnsupported) {
					t.Fatalf("GenerateMipmaps(cpuOnly without feature) = %v, want ErrUnsupported", err)
				}
				_ = cpuOnly.Close()
			}

			// Close and verify zero leaked GPU resources (including mipDownsampler scratch textures/buffers).
			if err := tex.Close(); err != nil {
				t.Fatalf("tex.Close: %v", err)
			}
			endTexBytes, endBufBytes := render3d.ResourceTotals()
			if endTexBytes != baseTexBytes || endBufBytes != baseBufBytes {
				t.Fatalf("ResourceTotals after Close = (%d, %d), want (%d, %d)", endTexBytes, endBufBytes, baseTexBytes, baseBufBytes)
			}
		})
	}
}

func TestWrapGPUTextureAndMaterialBindings(t *testing.T) {
	const size = 32
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	// Create a caller-owned sRGB GPU texture directly via gpu.Device.
	rawTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "external-video-plane",
		Dimension: gpu.Dim2D,
		Width:     4,
		Height:    4,
		MipLevels: 2,
		Format:    gpu.FormatRGBA8UnormSRGB,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture: %v", err)
	}
	defer func() { _ = rawTex.Close() }()

	// Fill with vivid sRGB orange (220, 128, 40, 255).
	orange := [4]byte{220, 128, 40, 255}
	dev.WriteTextureMip(rawTex, 0, 0, solidPixels(4, 4, orange), 4*4)
	dev.WriteTextureMip(rawTex, 1, 0, solidPixels(2, 2, orange), 2*4)

	baseTexBytes, baseBufBytes := render3d.ResourceTotals()

	wrapped, err := render3d.WrapGPUTexture(rawTex)
	if err != nil {
		t.Fatalf("WrapGPUTexture: %v", err)
	}
	if wrapped.Width() != 4 || wrapped.Height() != 4 || wrapped.MipLevels() != 2 || wrapped.Layers() != 1 ||
		wrapped.Format() != gpu.FormatRGBA8UnormSRGB || !wrapped.SRGB() || wrapped.Owned() ||
		!wrapped.Valid() || wrapped.Texture() != rawTex || wrapped.ByteSize() != 80 {
		t.Fatalf("wrapped metadata unexpected: %dx%d mips=%d layers=%d fmt=%s srgb=%v owned=%v valid=%v sameTex=%v bytes=%d",
			wrapped.Width(), wrapped.Height(), wrapped.MipLevels(), wrapped.Layers(),
			wrapped.Format(), wrapped.SRGB(), wrapped.Owned(), wrapped.Valid(), wrapped.Texture() == rawTex, wrapped.ByteSize())
	}

	// Wrapping must NOT add to ResourceTotals.
	wrapTexBytes, wrapBufBytes := render3d.ResourceTotals()
	if wrapTexBytes != baseTexBytes || wrapBufBytes != baseBufBytes {
		t.Fatalf("ResourceTotals changed on WrapGPUTexture: before=(%d,%d) after=(%d,%d)", baseTexBytes, baseBufBytes, wrapTexBytes, wrapBufBytes)
	}

	// 1. Bind to CustomMaterial via SetTexture and verify rendered pixel matches sRGB-decoded orange.
	const customWGSL = `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}
struct VertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}
@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.pos = vec4<f32>(in.pos, 1.0);
	out.uv = in.uv;
	return out;
}
@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return textureSample(albedo, albedo_sampler, in.uv);
}
`
	customMat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:       "wrap-custom",
		Language:    render3d.ShaderWGSL,
		Source:      customWGSL,
		Params:      []render3d.ShaderParamDesc{{Name: "albedo", Kind: render3d.ParamTexture}},
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	samp, err := render3d.NewGPUSampler(nil, dev, render3d.SamplerNearestClamp())
	if err != nil {
		t.Fatalf("NewGPUSampler: %v", err)
	}
	if err := customMat.SetTexture("albedo", wrapped, samp); err != nil {
		t.Fatalf("CustomMaterial.SetTexture: %v", err)
	}
	if err := customMat.Sync(dev); err != nil {
		t.Fatalf("CustomMaterial.Sync: %v", err)
	}
	quadMesh, err := render3d.UploadMesh(nil, dev, texturedQuadMesh(-1, -1, 1, 1, 0, 0, 1, 1), render3d.MeshUpload{Label: "wrap-quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	customMat.Draw(pass, quadMesh)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	// sRGB (220, 128, 40) decodes to linear (~0.716, ~0.216, ~0.021) -> (~182, ~55, ~5) in RGBA8Unorm target.
	wantPixel(t, sr.Image(), size/2, size/2, color.RGBA{R: 182, G: 55, B: 5, A: 255})

	// 2. Bind to GPUMaterial (PBR BaseColorTexture) and verify rendered pixel reflects orange tint (R > G > B).
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defaults, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
	if err != nil {
		t.Fatalf("NewMaterialDefaults: %v", err)
	}
	mat := render3d.DefaultMaterial()
	mat.BaseColorTexture = wrapped
	mat.BaseColorSampler = samp
	mat.MetallicFactor = 0
	mat.RoughnessFactor = 1
	gpuMat, err := render3d.NewGPUMaterial(nil, dev, defaults, mat, render3d.MaterialUpload{Label: "wrap-pbr"})
	if err != nil {
		t.Fatalf("NewGPUMaterial: %v", err)
	}
	matPipe, err := render3d.NewMaterialPipeline(nil, dev, camBuf.Layout(), defaults.Layout(), render3d.MaterialPipelineOptions{
		Label:       "wrap-pbr-pipe",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewMaterialPipeline: %v", err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.5}, math3d.DegToRad(50), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	planeMesh, err := render3d.UploadMesh(nil, dev, texturedQuadMesh(-2, -2, 2, 2, 0, 0, 1, 1), render3d.MeshUpload{Label: "wrap-pbr-quad"})
	if err != nil {
		t.Fatalf("UploadMesh plane: %v", err)
	}
	enc2 := dev.BeginEncoder()
	pass2 := enc2.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass2.SetPipeline(matPipe)
	pass2.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	gpuMat.Bind(pass2)
	planeMesh.Draw(pass2)
	pass2.End()
	dev.Submit(enc2.Finish())
	sr.WaitIdle()
	pbrPx := sr.Image().RGBAAt(size/2, size/2)
	if pbrPx.A != 255 || pbrPx.R <= pbrPx.G || pbrPx.G <= pbrPx.B || pbrPx.R < 100 {
		t.Fatalf("GPUMaterial rendered pixel = %v, want warm orange-tinted lit surface (R > G > B, R >= 100)", pbrPx)
	}

	// Clean up test materials/meshes before verifying ResourceTotals around wrapped.Close().
	_ = customMat.Close()
	_ = gpuMat.Close()
	_ = defaults.Close()
	_ = camBuf.Close()
	_ = quadMesh.Close()
	_ = planeMesh.Close()
	_ = samp.Close()
	_ = matPipe.Close()

	// 3. Close wrapped handle: wrapper detaches (Valid == false, Texture == nil), caller's rawTex stays Valid & usable!
	if err := wrapped.Close(); err != nil {
		t.Fatalf("wrapped.Close: %v", err)
	}
	if err := wrapped.Close(); err != nil {
		t.Fatalf("second wrapped.Close: %v", err)
	}
	if wrapped.Valid() || wrapped.Texture() != nil {
		t.Fatalf("closed wrapper state: valid=%v tex=%v, want false / nil", wrapped.Valid(), wrapped.Texture())
	}
	if !rawTex.Valid() {
		t.Fatal("caller's underlying *gpu.Texture was closed by wrapped.Close()")
	}
	// Verify rawTex still holds its data and can be wrapped again.
	if px := readTexMipSync(t, dev, sr, rawTex, 0); !bytes.Equal(px[:4], orange[:]) {
		t.Fatalf("rawTex pixel 0 after wrapped.Close = %v, want %v", px[:4], orange)
	}
	rewrap, err := render3d.WrapGPUTexture(rawTex)
	if err != nil {
		t.Fatalf("re-WrapGPUTexture: %v", err)
	}
	_ = rewrap.Close()

	endTexBytes, endBufBytes := render3d.ResourceTotals()
	if endTexBytes != baseTexBytes || endBufBytes != baseBufBytes {
		t.Fatalf("ResourceTotals after WrapGPUTexture lifecycle = (%d, %d), want (%d, %d)", endTexBytes, endBufBytes, baseTexBytes, baseBufBytes)
	}
}

func TestWrapGPUTextureValidationErrors(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	if _, err := render3d.WrapGPUTexture(nil); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("WrapGPUTexture(nil) = %v, want ErrInvalidTexture", err)
	}

	closedTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Dimension: gpu.Dim2D, Width: 2, Height: 2, Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureSampled,
	})
	if err != nil {
		t.Fatalf("CreateTexture: %v", err)
	}
	_ = closedTex.Close()
	if _, err := render3d.WrapGPUTexture(closedTex); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("WrapGPUTexture(closed) = %v, want ErrInvalidTexture", err)
	}

	nonSampled, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Dimension: gpu.Dim2D, Width: 2, Height: 2, Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture nonSampled: %v", err)
	}
	defer func() { _ = nonSampled.Close() }()
	if _, err := render3d.WrapGPUTexture(nonSampled); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("WrapGPUTexture(non-sampled) = %v, want ErrInvalidTexture", err)
	}

	cubeTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Dimension: gpu.DimCube, Width: 2, Height: 2, Layers: 6, Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureSampled,
	})
	if err != nil {
		t.Fatalf("CreateTexture cube: %v", err)
	}
	defer func() { _ = cubeTex.Close() }()
	if _, err := render3d.WrapGPUTexture(cubeTex); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("WrapGPUTexture(DimCube) = %v, want ErrInvalidTexture", err)
	}

	if dev.SupportsTexture3D() {
		volTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Dimension: gpu.Dim3D, Width: 2, Height: 2, Depth: 2, Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureSampled,
		})
		if err != nil {
			t.Fatalf("CreateTexture 3D: %v", err)
		}
		defer func() { _ = volTex.Close() }()
		if _, err := render3d.WrapGPUTexture(volTex); !errors.Is(err, render3d.ErrInvalidTexture) {
			t.Fatalf("WrapGPUTexture(Dim3D) = %v, want ErrInvalidTexture", err)
		}
	}

	if dev.Features().MSAA4x {
		msaaTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Dimension: gpu.Dim2D, Width: 2, Height: 2, SampleCount: 4, Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureRenderAttachment,
		})
		if err != nil {
			t.Fatalf("CreateTexture MSAA: %v", err)
		}
		defer func() { _ = msaaTex.Close() }()
		if _, err := render3d.WrapGPUTexture(msaaTex); !errors.Is(err, render3d.ErrInvalidTexture) {
			t.Fatalf("WrapGPUTexture(MSAA) = %v, want ErrInvalidTexture", err)
		}
	}
}

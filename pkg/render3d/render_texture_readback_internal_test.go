package render3d

import (
	"encoding/binary"
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo/gpu"
)

func TestDecodeReadback256ByteRowStrideAndFormats(t *testing.T) {
	const (
		w = 3
		h = 2
	)
	// Test 256-byte aligned row stride for RGBA8Unorm (row = 12 bytes, padded to 256 bytes).
	padded := make([]byte, 256*h)
	// Row 0 pixels: (10,20,30,255), (40,50,60,255), (70,80,90,255)
	copy(padded[0:], []byte{10, 20, 30, 255, 40, 50, 60, 255, 70, 80, 90, 255})
	// Row 1 starts at byte offset 256.
	copy(padded[256:], []byte{100, 110, 120, 255, 130, 140, 150, 255, 160, 170, 180, 255})

	img, err := decodeReadbackNRGBA(padded, w, h, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatalf("decodeReadbackNRGBA padded RGBA8: %v", err)
	}
	if got := img.NRGBAAt(2, 1); got.R != 160 || got.G != 170 || got.B != 180 || got.A != 255 {
		t.Fatalf("padded RGBA8 pixel (2,1) = %v, want {160 170 180 255}", got)
	}
	// Also test last-row-unpadded 256-byte staging layout: (h-1)*256 + w*4 bytes.
	imgShortTail, err := decodeReadbackNRGBA(padded[:256+w*4], w, h, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatalf("decodeReadbackNRGBA short-tail padded RGBA8: %v", err)
	}
	if got := imgShortTail.NRGBAAt(2, 1); got.R != 160 || got.G != 170 || got.B != 180 || got.A != 255 {
		t.Fatalf("short-tail padded RGBA8 pixel (2,1) = %v, want {160 170 180 255}", got)
	}

	// Test R8Unorm packed 1-byte layout (D3D11), 256-byte padded layouts (259B short tail, 512B full, 1x1 256B), and 4-byte RGBA layout (OpenGL/software).
	r8Packed := []byte{64, 128, 255, 16, 32, 48}
	r8Img, err := decodeReadbackNRGBA(r8Packed, w, h, gpu.FormatR8Unorm)
	if err != nil {
		t.Fatalf("decodeReadbackNRGBA R8 packed: %v", err)
	}
	if got := r8Img.NRGBAAt(1, 0); got.R != 128 || got.G != 0 || got.B != 0 || got.A != 255 {
		t.Fatalf("R8 packed pixel (1,0) = %v, want {128 0 0 255}", got)
	}
	r8F32, err := decodeReadbackFloat32(r8Packed, w, h, gpu.FormatR8Unorm)
	if err != nil {
		t.Fatalf("decodeReadbackFloat32 R8 packed: %v", err)
	}
	if !(math.Abs(float64(r8F32[4]-128.0/255.0)) <= 1e-5) || r8F32[7] != 1 {
		t.Fatalf("R8 packed float pixel (1,0) = %v", r8F32[4:8])
	}
	r8PadFull := make([]byte, 512)
	copy(r8PadFull[0:], []byte{64, 128, 255})
	copy(r8PadFull[256:], []byte{16, 32, 48})
	for name, buf := range map[string][]byte{"full_512": r8PadFull, "short_tail_259": r8PadFull[:259]} {
		imgP, err := decodeReadbackNRGBA(buf, w, h, gpu.FormatR8Unorm)
		if err != nil {
			t.Fatalf("decodeReadbackNRGBA R8 padded %s: %v", name, err)
		}
		if got := imgP.NRGBAAt(2, 1); got.R != 48 || got.G != 0 || got.B != 0 || got.A != 255 {
			t.Fatalf("R8 padded %s pixel (2,1) = %v, want {48 0 0 255}", name, got)
		}
	}
	r8OnePadded := make([]byte, 256)
	r8OnePadded[0] = 200
	if img1, err := decodeReadbackNRGBA(r8OnePadded, 1, 1, gpu.FormatR8Unorm); err != nil {
		t.Fatalf("decodeReadbackNRGBA R8 1x1 256B: %v", err)
	} else if got := img1.NRGBAAt(0, 0); got.R != 200 || got.G != 0 || got.B != 0 || got.A != 255 {
		t.Fatalf("R8 1x1 256B = %v, want {200 0 0 255}", got)
	}
	r8RGBA := make([]byte, w*h*4)
	copy(r8RGBA[4:8], []byte{128, 0, 0, 255})
	if img4, err := decodeReadbackNRGBA(r8RGBA, w, h, gpu.FormatR8Unorm); err != nil {
		t.Fatalf("decodeReadbackNRGBA R8 4-bpp: %v", err)
	} else if got := img4.NRGBAAt(1, 0); got.R != 128 || got.A != 255 {
		t.Fatalf("R8 4-bpp pixel (1,0) = %v, want {128 0 0 255}", got)
	}

	// Test RG8Unorm packed 2-byte layout, 256-byte padded layouts (262B short tail, 512B full, 1x1 256B), and 4-byte RGBA layout.
	rg8Packed := []byte{10, 20, 30, 40, 50, 60, 70, 80, 90, 100, 110, 120}
	rg8Img, err := decodeReadbackNRGBA(rg8Packed, w, h, gpu.FormatRG8Unorm)
	if err != nil {
		t.Fatalf("decodeReadbackNRGBA RG8 packed: %v", err)
	}
	if got := rg8Img.NRGBAAt(0, 1); got.R != 70 || got.G != 80 || got.B != 0 || got.A != 255 {
		t.Fatalf("RG8 packed pixel (0,1) = %v, want {70 80 0 255}", got)
	}
	rg8PadFull := make([]byte, 512)
	copy(rg8PadFull[0:], []byte{10, 20, 30, 40, 50, 60})
	copy(rg8PadFull[256:], []byte{70, 80, 90, 100, 110, 120})
	for name, buf := range map[string][]byte{"full_512": rg8PadFull, "short_tail_262": rg8PadFull[:262]} {
		imgP, err := decodeReadbackNRGBA(buf, w, h, gpu.FormatRG8Unorm)
		if err != nil {
			t.Fatalf("decodeReadbackNRGBA RG8 padded %s: %v", name, err)
		}
		if got := imgP.NRGBAAt(2, 1); got.R != 110 || got.G != 120 || got.B != 0 || got.A != 255 {
			t.Fatalf("RG8 padded %s pixel (2,1) = %v, want {110 120 0 255}", name, got)
		}
	}
	rg8OnePadded := make([]byte, 256)
	rg8OnePadded[0], rg8OnePadded[1] = 150, 210
	if img1, err := decodeReadbackNRGBA(rg8OnePadded, 1, 1, gpu.FormatRG8Unorm); err != nil {
		t.Fatalf("decodeReadbackNRGBA RG8 1x1 256B: %v", err)
	} else if got := img1.NRGBAAt(0, 0); got.R != 150 || got.G != 210 || got.B != 0 || got.A != 255 {
		t.Fatalf("RG8 1x1 256B = %v, want {150 210 0 255}", got)
	}

	// Non-256-byte short-tail padded buffer whose length is divisible by height (3x4 RGBA8 with 64-byte pitch short tail = 64*3+12 = 204) must be rejected instead of computing bogus stride 51.
	if _, err := decodeReadbackNRGBA(make([]byte, 204), 3, 4, gpu.FormatRGBA8Unorm); !errors.Is(err, ErrInvalidRenderTexture) {
		t.Fatalf("ambiguous 204B 3x4 RGBA8 = %v, want ErrInvalidRenderTexture", err)
	}

	// Test sRGB formats decode RGB to linear light in decodeReadbackFloat32 while keeping alpha linear.
	for _, srgbFmt := range []gpu.TextureFormat{gpu.FormatRGBA8UnormSRGB, gpu.FormatBGRA8UnormSRGB} {
		// sRGB 188 corresponds to ~0.503 linear; alpha 128 corresponds to 128/255 linear.
		fLin, err := decodeReadbackFloat32([]byte{188, 128, 0, 128}, 1, 1, srgbFmt)
		if err != nil {
			t.Fatalf("decodeReadbackFloat32 %s: %v", srgbFmt, err)
		}
		if !(math.Abs(float64(fLin[0]-0.5029)) <= 0.01) || !(math.Abs(float64(fLin[1]-0.2159)) <= 0.01) || fLin[2] != 0 || !(math.Abs(float64(fLin[3]-128.0/255.0)) <= 1e-4) {
			t.Fatalf("decodeReadbackFloat32 %s = %v, want linear ~[0.503 0.216 0 0.502]", srgbFmt, fLin)
		}
	}

	// Test RGBA32Float with negative and >1.0 HDR values plus 256-byte row padding.
	f32Padded := make([]byte, 256*2)
	writeF32 := func(dst []byte, vals [4]float32) {
		for i, v := range vals {
			binary.LittleEndian.PutUint32(dst[i*4:], math.Float32bits(v))
		}
	}
	writeF32(f32Padded[0:], [4]float32{-1.25, 3.5, 0.5, 1.0})
	writeF32(f32Padded[256:], [4]float32{2.0, -0.5, 0.25, 0.75})
	f32Out, err := decodeReadbackFloat32(f32Padded, 1, 2, gpu.FormatRGBA32Float)
	if err != nil {
		t.Fatalf("decodeReadbackFloat32 RGBA32F padded: %v", err)
	}
	if f32Out[0] != -1.25 || f32Out[1] != 3.5 || f32Out[4] != 2.0 || f32Out[5] != -0.5 {
		t.Fatalf("RGBA32F padded = %v", f32Out)
	}
	f32Img, err := decodeReadbackNRGBA(f32Padded, 1, 2, gpu.FormatRGBA32Float)
	if err != nil {
		t.Fatalf("decodeReadbackNRGBA RGBA32F padded: %v", err)
	}
	if got := f32Img.NRGBAAt(0, 0); got.R != 0 || got.G != 255 || got.B != 128 || got.A != 255 {
		t.Fatalf("RGBA32F clamped NRGBA (0,0) = %v, want {0 255 128 255}", got)
	}

	// Test R32Float, RGB10A2Unorm, RG11B10Float.
	r32Raw := make([]byte, 4)
	binary.LittleEndian.PutUint32(r32Raw, math.Float32bits(2.75))
	r32F, err := decodeReadbackFloat32(r32Raw, 1, 1, gpu.FormatR32Float)
	if err != nil || r32F[0] != 2.75 || r32F[3] != 1 {
		t.Fatalf("R32Float = %v, err=%v", r32F, err)
	}

	rgb10Raw := make([]byte, 4)
	// R=1023, G=512, B=0, A=3
	binary.LittleEndian.PutUint32(rgb10Raw, 1023|(512<<10)|(3<<30))
	rgb10F, err := decodeReadbackFloat32(rgb10Raw, 1, 1, gpu.FormatRGB10A2Unorm)
	if err != nil || !(math.Abs(float64(rgb10F[0]-1)) <= 1e-4) || !(math.Abs(float64(rgb10F[1]-512.0/1023.0)) <= 1e-4) || rgb10F[2] != 0 || rgb10F[3] != 1 {
		t.Fatalf("RGB10A2Unorm = %v, err=%v", rgb10F, err)
	}

	// RG11B10Float: R=1.0 (exp=15, mant=0 -> 15<<6), G=2.0 (exp=16 -> 16<<6), B=0.5 (exp=14 -> 14<<5)
	rg11Raw := make([]byte, 4)
	binary.LittleEndian.PutUint32(rg11Raw, (15<<6)|((16<<6)<<11)|((14<<5)<<22))
	rg11F, err := decodeReadbackFloat32(rg11Raw, 1, 1, gpu.FormatRG11B10Float)
	if err != nil || rg11F[0] != 1.0 || rg11F[1] != 2.0 || rg11F[2] != 0.5 || rg11F[3] != 1.0 {
		t.Fatalf("RG11B10Float = %v, err=%v", rg11F, err)
	}

	// Test overflow / huge allocation guard and short buffer error.
	if err := checkReadbackAllocBytes(1<<20, 1<<20, 4); !errors.Is(err, ErrInvalidRenderTexture) {
		t.Fatalf("huge alloc check = %v, want ErrInvalidRenderTexture", err)
	}
	if _, err := decodeReadbackNRGBA([]byte{1, 2, 3}, 2, 2, gpu.FormatRGBA8Unorm); !errors.Is(err, ErrInvalidRenderTexture) {
		t.Fatalf("short buffer = %v, want ErrInvalidRenderTexture", err)
	}
	if _, err := decodeReadbackNRGBA(make([]byte, 16), 2, 2, gpu.FormatDepth24Plus); !errors.Is(err, ErrInvalidRenderTexture) {
		t.Fatalf("unsupported format = %v, want ErrInvalidRenderTexture", err)
	}
}

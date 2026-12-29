package render3d

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/nsgo-dev/nsgo/gpu"
)

func makeBenchOpaqueRGBA(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			off := img.PixOffset(x, y)
			img.Pix[off+0] = uint8((x*5 + y*3) & 0xff)
			img.Pix[off+1] = uint8((x*3 + y*7) & 0xff)
			img.Pix[off+2] = uint8((x*11 + y*2) & 0xff)
			img.Pix[off+3] = 255
		}
	}
	return img
}

func makeBenchNRGBA(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			off := img.PixOffset(x, y)
			img.Pix[off+0] = uint8((x*5 + y*3) & 0xff)
			img.Pix[off+1] = uint8((x*3 + y*7) & 0xff)
			img.Pix[off+2] = uint8((x*11 + y*2) & 0xff)
			img.Pix[off+3] = uint8(200 + ((x + y) & 55))
		}
	}
	return img
}

func makeBenchNRGBA64(w, h int) *image.NRGBA64 {
	img := image.NewNRGBA64(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA64(x, y, color.NRGBA64{
				R: uint16((x*257 + y*131) & 0xffff),
				G: uint16((x*131 + y*257) & 0xffff),
				B: uint16(((x + y) * 193) & 0xffff),
				A: uint16(0xffff),
			})
		}
	}
	return img
}

func makeBenchEncodedJPEG(b *testing.B, w, h int) *EncodedImage {
	b.Helper()
	src := makeBenchOpaqueRGBA(w, h)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, &jpeg.Options{Quality: 85}); err != nil {
		b.Fatal(err)
	}
	enc, err := NewEncodedImage(buf.Bytes())
	if err != nil {
		b.Fatal(err)
	}
	return enc
}

func makeBenchEncodedPNG(b *testing.B, img image.Image) *EncodedImage {
	b.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		b.Fatal(err)
	}
	enc, err := NewEncodedImage(buf.Bytes())
	if err != nil {
		b.Fatal(err)
	}
	return enc
}

func Benchmark5255_PixelBufferFromImageRGBA8_YCbCr420_1024(b *testing.B) {
	img := makeBenchYCbCr(1024, 1024, image.YCbCrSubsampleRatio420)
	b.SetBytes(1024 * 1024 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := PixelBufferFromImageRGBA8(img); err != nil {
			b.Fatal(err)
		}
	}
}

func Benchmark5255_PixelBufferFromImageRGBA8_YCbCr420_2048(b *testing.B) {
	img := makeBenchYCbCr(2048, 2048, image.YCbCrSubsampleRatio420)
	b.SetBytes(2048 * 2048 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := PixelBufferFromImageRGBA8(img); err != nil {
			b.Fatal(err)
		}
	}
}

func Benchmark5255_PixelBufferFromImageRGBA8_YCbCr444_1024(b *testing.B) {
	img := makeBenchYCbCr(1024, 1024, image.YCbCrSubsampleRatio444)
	b.SetBytes(1024 * 1024 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := PixelBufferFromImageRGBA8(img); err != nil {
			b.Fatal(err)
		}
	}
}

func Benchmark5255_PixelBufferFromImageRGBA8_RGBA_Opaque_1024(b *testing.B) {
	img := makeBenchOpaqueRGBA(1024, 1024)
	b.SetBytes(1024 * 1024 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := PixelBufferFromImageRGBA8(img); err != nil {
			b.Fatal(err)
		}
	}
}

func Benchmark5255_PixelBufferFromImageRGBA8_RGBA_Alpha_1024(b *testing.B) {
	img := makeBenchRGBA(1024, 1024)
	b.SetBytes(1024 * 1024 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := PixelBufferFromImageRGBA8(img); err != nil {
			b.Fatal(err)
		}
	}
}

func Benchmark5255_PixelBufferFromImageRGBA8_NRGBA_1024(b *testing.B) {
	img := makeBenchNRGBA(1024, 1024)
	b.SetBytes(1024 * 1024 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := PixelBufferFromImageRGBA8(img); err != nil {
			b.Fatal(err)
		}
	}
}

func Benchmark5255_PixelBufferFromImageRGBA8_Gray_1024(b *testing.B) {
	img := makeBenchGray(1024, 1024)
	b.SetBytes(1024 * 1024 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := PixelBufferFromImageRGBA8(img); err != nil {
			b.Fatal(err)
		}
	}
}

func Benchmark5255_PixelBufferFromImageRGBA8_Paletted_1024(b *testing.B) {
	img := makeBenchPaletted(1024, 1024)
	b.SetBytes(1024 * 1024 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := PixelBufferFromImageRGBA8(img); err != nil {
			b.Fatal(err)
		}
	}
}

func Benchmark5255_PixelBufferFromImageRGBA8_NRGBA64_512(b *testing.B) {
	img := makeBenchNRGBA64(512, 512)
	b.SetBytes(512 * 512 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := PixelBufferFromImageRGBA8(img); err != nil {
			b.Fatal(err)
		}
	}
}

func Benchmark5255_EncodedImage_JPEG_1024_ToRGBA8(b *testing.B) {
	enc := makeBenchEncodedJPEG(b, 1024, 1024)
	b.SetBytes(1024 * 1024 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := PixelBufferFromImageRGBA8(enc); err != nil {
			b.Fatal(err)
		}
	}
}

func Benchmark5255_EncodedImage_PNG_Opaque_1024_ToRGBA8(b *testing.B) {
	enc := makeBenchEncodedPNG(b, makeBenchOpaqueRGBA(1024, 1024))
	b.SetBytes(1024 * 1024 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := PixelBufferFromImageRGBA8(enc); err != nil {
			b.Fatal(err)
		}
	}
}

func Benchmark5255_EncodedImage_PNG_Alpha_1024_ToRGBA8(b *testing.B) {
	enc := makeBenchEncodedPNG(b, makeBenchNRGBA(1024, 1024))
	b.SetBytes(1024 * 1024 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := PixelBufferFromImageRGBA8(enc); err != nil {
			b.Fatal(err)
		}
	}
}

func Benchmark5255_DownsampleBox_2x2_SRGB_1024(b *testing.B) {
	src := makeBenchFoliageRGBA8(1024, 1024)
	dst := make([]byte, 512*512*4)
	b.SetBytes(1024 * 1024 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		downsamplePixelsBoxInto(dst, src, 1024, 1024, 512, 512, 4, true)
	}
}

func Benchmark5255_DownsampleBox_2x2_Linear_1024(b *testing.B) {
	src := makeBenchFoliageRGBA8(1024, 1024)
	dst := make([]byte, 512*512*4)
	b.SetBytes(1024 * 1024 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		downsamplePixelsBoxInto(dst, src, 1024, 1024, 512, 512, 4, false)
	}
}

func Benchmark5255_DownsampleBox_Odd_SRGB_1500to1024(b *testing.B) {
	src := makeBenchFoliageRGBA8(1500, 1500)
	dst := make([]byte, 1024*1024*4)
	b.SetBytes(1500 * 1500 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		downsamplePixelsBoxInto(dst, src, 1500, 1500, 1024, 1024, 4, true)
	}
}

func Benchmark5255_DownsampleBox_Odd_Linear_1500to1024(b *testing.B) {
	src := makeBenchFoliageRGBA8(1500, 1500)
	dst := make([]byte, 1024*1024*4)
	b.SetBytes(1500 * 1500 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		downsamplePixelsBoxInto(dst, src, 1500, 1500, 1024, 1024, 4, false)
	}
}

func benchUploaderStreamBatch(b *testing.B, imgs []image.Image, srgb, mipmaps bool) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()
	u := NewUploader(nil, dev, UploaderOptions{
		BytesPerFrame: 64 << 20,
		ChunkBytes:    4 << 20,
		Workers:       4,
	})
	defer func() { _ = u.Close() }()

	texes := make([]*GPUTexture, len(imgs))
	handles := make([]*UploadHandle, len(imgs))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for i, img := range imgs {
			idx := i
			src := img
			handles[idx] = u.QueueTexture(
				context.Background(),
				PriorityNormal,
				func(context.Context) (image.Image, error) { return src, nil },
				func(gt *GPUTexture, err error) {
					if err != nil {
						b.Errorf("upload %d failed: %v", idx, err)
						return
					}
					texes[idx] = gt
				},
				TextureUpload{SRGB: srgb, Mipmaps: mipmaps},
			)
		}
		for u.Pending() > 0 {
			u.Step()
		}
		for i, gt := range texes {
			if gt != nil {
				_ = gt.Close()
				texes[i] = nil
			}
		}
	}
}

func Benchmark5255_Uploader_StreamYCbCr_1024_Mips_x4(b *testing.B) {
	imgs := make([]image.Image, 4)
	for i := range imgs {
		imgs[i] = makeBenchYCbCr(1024, 1024, image.YCbCrSubsampleRatio420)
	}
	b.SetBytes(4 * 1024 * 1024 * 4)
	benchUploaderStreamBatch(b, imgs, true, true)
}

func Benchmark5255_Uploader_StreamJPEG_1024_Mips_x4(b *testing.B) {
	imgs := make([]image.Image, 4)
	enc := makeBenchEncodedJPEG(b, 1024, 1024)
	for i := range imgs {
		imgs[i] = enc
	}
	b.SetBytes(4 * 1024 * 1024 * 4)
	benchUploaderStreamBatch(b, imgs, true, true)
}

func Benchmark5255_Uploader_StreamPNG_Opaque_1024_Mips_x4(b *testing.B) {
	imgs := make([]image.Image, 4)
	enc := makeBenchEncodedPNG(b, makeBenchOpaqueRGBA(1024, 1024))
	for i := range imgs {
		imgs[i] = enc
	}
	b.SetBytes(4 * 1024 * 1024 * 4)
	benchUploaderStreamBatch(b, imgs, true, true)
}

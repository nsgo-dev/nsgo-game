package render3d

import (
	"image"
	"image/color"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func makeBenchYCbCr(w, h int, ratio image.YCbCrSubsampleRatio) *image.YCbCr {
	img := image.NewYCbCr(image.Rect(0, 0, w, h), ratio)
	for y := range h {
		for x := range w {
			yi := img.YOffset(x, y)
			ci := img.COffset(x, y)
			img.Y[yi] = uint8((x*3 + y*5) & 0xff)
			img.Cb[ci] = uint8((x*7 + y*2 + 64) & 0xff)
			img.Cr[ci] = uint8((x*2 + y*11 + 128) & 0xff)
		}
	}
	return img
}

func makeBenchRGBA(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			a := uint8(255)
			switch (x + y) & 7 {
			case 0:
				a = 0
			case 1:
				a = 128
			case 2:
				a = 200
			}
			r := uint8((uint32((x*5+y*3)&0xff) * uint32(a)) / 255)
			g := uint8((uint32((x*3+y*7)&0xff) * uint32(a)) / 255)
			b := uint8((uint32((x*11+y*2)&0xff) * uint32(a)) / 255)
			off := img.PixOffset(x, y)
			img.Pix[off+0] = r
			img.Pix[off+1] = g
			img.Pix[off+2] = b
			img.Pix[off+3] = a
		}
	}
	return img
}

func makeBenchGray(w, h int) *image.Gray {
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Pix[img.PixOffset(x, y)] = uint8((x*7 + y*13) & 0xff)
		}
	}
	return img
}

func makeBenchPaletted(w, h int) *image.Paletted {
	pal := make(color.Palette, 256)
	for i := range 256 {
		pal[i] = color.NRGBA{R: uint8(i), G: uint8(255 - i), B: uint8((i * 3) & 0xff), A: uint8(255 - (i & 31))}
	}
	img := image.NewPaletted(image.Rect(0, 0, w, h), pal)
	for y := range h {
		for x := range w {
			img.Pix[img.PixOffset(x, y)] = uint8((x*5 + y*9) & 0xff)
		}
	}
	return img
}

func makeBenchFoliageRGBA8(w, h int) []byte {
	pix := make([]byte, w*h*4)
	for y := range h {
		for x := range w {
			off := (y*w + x) * 4
			pix[off+0] = uint8((x*3 + 40) & 0xff)
			pix[off+1] = uint8((y*5 + 140) & 0xff)
			pix[off+2] = uint8(((x + y) * 2) & 0xff)
			// Mix of transparent background, solid leaf interior, and 1-2px alpha edges.
			if (x&15) < 5 && (y&15) < 7 {
				if (x&15) == 4 || (y&15) == 6 {
					pix[off+3] = 160
				} else {
					pix[off+3] = 255
				}
			}
		}
	}
	return pix
}

func makeBenchSkinnedMesh(verts int) SkinnedMesh {
	pos := make([]math3d.Vec3, verts)
	nrm := make([]math3d.Vec3, verts)
	uvs := make([]math3d.Vec2, verts)
	joints := make([][4]uint16, verts)
	weights := make([]math3d.Vec4, verts)
	tangents := make([]math3d.Vec4, verts)
	linColors := make([]math3d.Vec4, verts)
	uv2s := make([]math3d.Vec2, verts)
	for i := range verts {
		f := float32(i)
		pos[i] = math3d.Vec3{X: f * 0.001, Y: f * 0.002, Z: f * 0.003}
		nrm[i] = math3d.Vec3{X: 0, Y: 1, Z: 0}
		uvs[i] = math3d.Vec2{X: f * 0.001, Y: f * 0.001}
		joints[i] = [4]uint16{uint16(i % 64), uint16((i + 1) % 64), uint16((i + 2) % 64), 0}
		weights[i] = math3d.Vec4{X: 0.5, Y: 0.3, Z: 0.2, W: 0}
		tangents[i] = math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1}
		linColors[i] = math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
		uv2s[i] = math3d.Vec2{X: f * 0.0005, Y: f * 0.0005}
	}
	tris := verts - 2
	indices := make([]uint32, tris*3)
	for i := range tris {
		indices[i*3+0] = uint32(i)
		indices[i*3+1] = uint32(i + 1)
		indices[i*3+2] = uint32(i + 2)
	}
	return SkinnedMesh{
		Positions:    pos,
		Normals:      nrm,
		UVs:          uvs,
		Joints:       joints,
		Weights:      weights,
		Indices:      indices,
		JointCount:   64,
		Tangents:     tangents,
		LinearColors: linColors,
		UV2s:         uv2s,
	}
}

func BenchmarkPass2_PixelBufferFromImageRGBA8_YCbCr420_1024(b *testing.B) {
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

func BenchmarkPass2_PixelBufferFromImageRGBA8_YCbCr420_2048(b *testing.B) {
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

func BenchmarkPass2_PixelBufferFromImageRGBA8_YCbCr444_1024(b *testing.B) {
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

func BenchmarkPass2_PixelBufferFromImageRGBA8_RGBA_1024(b *testing.B) {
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

func BenchmarkPass2_PixelBufferFromImageRGBA8_Gray_1024(b *testing.B) {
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

func BenchmarkPass2_PixelBufferFromImageRGBA8_Paletted_1024(b *testing.B) {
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

func benchMipChain(b *testing.B, w, h int, srgb bool, cutoff float32) {
	src := makeBenchFoliageRGBA8(w, h)
	mips := gpu.MaxMipLevels(uint32(w), uint32(h))
	lvl1W, lvl1H := max(1, w>>1), max(1, h>>1)
	bufA := make([]byte, lvl1W*lvl1H*4)
	bufB := make([]byte, max(1, lvl1W>>1)*max(1, lvl1H>>1)*4)
	scaled := make([]byte, lvl1W*lvl1H*4)
	b.SetBytes(int64(w * h * 4))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		cur := src
		curW, curH := w, h
		cov, hasCov := newAlphaCoverage(cur, w, h, 4, cutoff)
		for lvl := uint32(1); lvl < mips; lvl++ {
			nextW, nextH := max(1, curW>>1), max(1, curH>>1)
			var dst []byte
			if lvl&1 == 1 {
				dst = bufA[:nextW*nextH*4]
			} else {
				dst = bufB[:nextW*nextH*4]
			}
			downsamplePixelsBoxInto(dst, cur, curW, curH, nextW, nextH, 4, srgb)
			cur = dst
			curW, curH = nextW, nextH
			if hasCov {
				_ = cov.remap(scaled[:len(cur)], cur, curW, curH)
			}
		}
		if hasCov {
			cov.release()
		}
	}
}

func BenchmarkPass2_MipChain_SRGB_1024(b *testing.B) {
	benchMipChain(b, 1024, 1024, true, 0)
}

func BenchmarkPass2_MipChain_SRGB_2048(b *testing.B) {
	benchMipChain(b, 2048, 2048, true, 0)
}

func BenchmarkPass2_MipChain_Linear_1024(b *testing.B) {
	benchMipChain(b, 1024, 1024, false, 0)
}

func BenchmarkPass2_MipChain_AlphaCoverage_1024(b *testing.B) {
	benchMipChain(b, 1024, 1024, true, 0.5)
}

func BenchmarkPass2_UploadTexture_YCbCr_1024_SRGB_Mips(b *testing.B) {
	img := makeBenchYCbCr(1024, 1024, image.YCbCrSubsampleRatio420)
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()
	b.SetBytes(1024 * 1024 * 4)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tex, err := UploadTexture(nil, dev, img, TextureUpload{SRGB: true, Mipmaps: true})
		if err != nil {
			b.Fatal(err)
		}
		_ = tex.Close()
	}
}

func BenchmarkPass2_UploadFullSkinnedMesh_10k(b *testing.B) {
	sm := makeBenchSkinnedMesh(10000)
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		g, err := UploadFullSkinnedMesh(nil, dev, sm, MeshUpload{Label: "bench"})
		if err != nil {
			b.Fatal(err)
		}
		_ = g.Close()
	}
}

func BenchmarkPass2_GPUBoneTextureUpdate_40Chars64Bones(b *testing.B) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()
	bt, err := NewGPUBoneTexture(nil, dev, BoneTextureOptions{
		Label:            "bench",
		JointCapacity:    64,
		InitialRingSlots: 64,
	})
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = bt.Close() }()

	mats := make([]math3d.Mat4, 64)
	for i := range mats {
		mats[i] = math3d.TRS(
			math3d.Vec3{X: float32(i) * 0.1, Y: 0.2, Z: -0.1},
			math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, float32(i)*0.05),
			math3d.Vec3One(),
		)
	}

	// Warm up ring capacity.
	bt.BeginFrame()
	for range 40 {
		if err := bt.Update(dev, mats); err != nil {
			b.Fatal(err)
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		bt.BeginFrame()
		for range 40 {
			if err := bt.Update(dev, mats); err != nil {
				b.Fatal(err)
			}
		}
	}
}

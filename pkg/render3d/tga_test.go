package render3d_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"io"
	"runtime"
	"testing"
	"testing/iotest"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

type tgaSpec struct {
	id         []byte
	cmType     byte
	imageType  byte
	cmFirst    uint16
	cmLen      uint16
	cmDepth    byte
	width      uint16
	height     uint16
	pixelDepth byte
	descriptor byte
	colorMap   []byte
	pixels     []byte
}

func buildTGA(s tgaSpec) []byte {
	var buf bytes.Buffer
	var hdr [18]byte
	hdr[0] = byte(len(s.id))
	hdr[1] = s.cmType
	hdr[2] = s.imageType
	binary.LittleEndian.PutUint16(hdr[3:5], s.cmFirst)
	binary.LittleEndian.PutUint16(hdr[5:7], s.cmLen)
	hdr[7] = s.cmDepth
	binary.LittleEndian.PutUint16(hdr[12:14], s.width)
	binary.LittleEndian.PutUint16(hdr[14:16], s.height)
	hdr[16] = s.pixelDepth
	hdr[17] = s.descriptor
	buf.Write(hdr[:])
	buf.Write(s.id)
	buf.Write(s.colorMap)
	buf.Write(s.pixels)
	return buf.Bytes()
}

func encodeTGARLE(pixels []byte, bpp int) []byte {
	var out bytes.Buffer
	n := len(pixels) / bpp
	i := 0
	for i < n {
		// Check for run of identical pixels (at least 2).
		run := 1
		for i+run < n && run < 128 && bytes.Equal(pixels[(i+run)*bpp:(i+run+1)*bpp], pixels[i*bpp:(i+1)*bpp]) {
			run++
		}
		if run >= 2 {
			out.WriteByte(0x80 | byte(run-1))
			out.Write(pixels[i*bpp : (i+1)*bpp])
			i += run
			continue
		}
		litStart := i
		i++
		for i < n && i-litStart < 128 {
			if i+1 < n && bytes.Equal(pixels[i*bpp:(i+1)*bpp], pixels[(i+1)*bpp:(i+2)*bpp]) {
				break
			}
			i++
		}
		litLen := i - litStart
		out.WriteByte(byte(litLen - 1))
		out.Write(pixels[litStart*bpp : i*bpp])
	}
	return out.Bytes()
}

func packRGB555(r5, g5, b5 uint16, a1 bool) [2]byte {
	v := (r5 << 10) | (g5 << 5) | b5
	if a1 {
		v |= 0x8000
	}
	var out [2]byte
	binary.LittleEndian.PutUint16(out[:], v)
	return out
}

func TestDecodeTGAFormatsAndOrigins(t *testing.T) {
	// 2x2 canonical top-left pixel grid:
	// (0,0)=Red, (1,0)=Green, (0,1)=Blue, (1,1)=SemiTransparentYellow
	want := [2][2]color.NRGBA{
		{{R: 255, G: 0, B: 0, A: 255}, {R: 0, G: 255, B: 0, A: 255}},
		{{R: 0, G: 0, B: 255, A: 255}, {R: 255, G: 255, B: 0, A: 128}},
	}

	// Test all four origins with both raw (type 2) and RLE (type 10) 32-bit BGRA.
	for _, tc := range []struct {
		name       string
		descriptor byte
		order      [][2]int // (x, y) in stream order
	}{
		{"top-left", 0x28, [][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}}},
		{"bottom-left", 0x08, [][2]int{{0, 1}, {1, 1}, {0, 0}, {1, 0}}},
		{"top-right", 0x38, [][2]int{{1, 0}, {0, 0}, {1, 1}, {0, 1}}},
		{"bottom-right", 0x18, [][2]int{{1, 1}, {0, 1}, {1, 0}, {0, 0}}},
	} {
		raw := make([]byte, 0, 16)
		for _, pt := range tc.order {
			c := want[pt[1]][pt[0]]
			raw = append(raw, c.B, c.G, c.R, c.A)
		}
		for _, rle := range []bool{false, true} {
			imgType := byte(2)
			payload := raw
			mode := "raw"
			if rle {
				imgType = 10
				payload = encodeTGARLE(raw, 4)
				mode = "rle"
			}
			t.Run("32bit_"+tc.name+"_"+mode, func(t *testing.T) {
				data := buildTGA(tgaSpec{
					id:         []byte("nsgo-tga"),
					imageType:  imgType,
					width:      2,
					height:     2,
					pixelDepth: 32,
					descriptor: tc.descriptor,
					pixels:     payload,
				})
				got, err := render3d.DecodeTGABytes(data)
				if err != nil {
					t.Fatalf("DecodeTGABytes: %v", err)
				}
				for y := range 2 {
					for x := range 2 {
						if p := got.NRGBAAt(x, y); p != want[y][x] {
							t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, p, want[y][x])
						}
					}
				}
				// Verify streaming parity with 1-byte chunks.
				gotStream, err := render3d.DecodeTGA(iotest.OneByteReader(bytes.NewReader(data)))
				if err != nil {
					t.Fatalf("DecodeTGA(OneByteReader): %v", err)
				}
				if !bytes.Equal(got.Pix, gotStream.Pix) {
					t.Fatal("streaming decode differs from byte slice decode")
				}
			})
		}
	}

	// 24-bit BGR raw + RLE (with ignored color map present on true-color image).
	t.Run("24bit_bgr_raw_and_rle", func(t *testing.T) {
		raw := []byte{
			0, 0, 255, // (0,0) red
			0, 255, 0, // (1,0) green
			255, 0, 0, // (0,1) blue
			255, 0, 0, // (1,1) blue (exercises RLE run)
		}
		for _, imgType := range []byte{2, 10} {
			payload := raw
			if imgType == 10 {
				payload = encodeTGARLE(raw, 3)
			}
			data := buildTGA(tgaSpec{
				cmType:     1,
				cmLen:      2,
				cmDepth:    24,
				colorMap:   []byte{1, 2, 3, 4, 5, 6},
				imageType:  imgType,
				width:      2,
				height:     2,
				pixelDepth: 24,
				descriptor: 0x20,
				pixels:     payload,
			})
			got, err := render3d.DecodeTGABytes(data)
			if err != nil {
				t.Fatalf("type %d: %v", imgType, err)
			}
			if got.NRGBAAt(0, 0) != (color.NRGBA{255, 0, 0, 255}) || got.NRGBAAt(1, 0) != (color.NRGBA{0, 255, 0, 255}) ||
				got.NRGBAAt(0, 1) != (color.NRGBA{0, 0, 255, 255}) || got.NRGBAAt(1, 1) != (color.NRGBA{0, 0, 255, 255}) {
				t.Fatalf("type %d unexpected pixels: %v", imgType, got.Pix)
			}
		}
	})

	// 16-bit A1R5G5B5 (alphaBits=1) and X1R5G5B5 (alphaBits=0).
	t.Run("16bit_a1r5g5b5_and_x1r5g5b5", func(t *testing.T) {
		p0 := packRGB555(31, 0, 0, true)
		p1 := packRGB555(0, 31, 0, false)
		raw := append(p0[:], p1[:]...)

		a1Data := buildTGA(tgaSpec{imageType: 2, width: 2, height: 1, pixelDepth: 16, descriptor: 0x21, pixels: raw})
		gotA1, err := render3d.DecodeTGABytes(a1Data)
		if err != nil {
			t.Fatalf("A1R5G5B5: %v", err)
		}
		if gotA1.NRGBAAt(0, 0) != (color.NRGBA{255, 0, 0, 255}) || gotA1.NRGBAAt(1, 0) != (color.NRGBA{0, 255, 0, 0}) {
			t.Fatalf("A1R5G5B5 got %v, %v", gotA1.NRGBAAt(0, 0), gotA1.NRGBAAt(1, 0))
		}

		x1Data := buildTGA(tgaSpec{imageType: 2, width: 2, height: 1, pixelDepth: 16, descriptor: 0x20, pixels: raw})
		gotX1, err := render3d.DecodeTGABytes(x1Data)
		if err != nil {
			t.Fatalf("X1R5G5B5: %v", err)
		}
		if gotX1.NRGBAAt(1, 0) != (color.NRGBA{0, 255, 0, 255}) {
			t.Fatalf("X1R5G5B5 pixel(1,0) = %v, want opaque green", gotX1.NRGBAAt(1, 0))
		}

		// 15-bit truecolor ignores bit 15 and always produces opaque alpha.
		d15 := buildTGA(tgaSpec{imageType: 2, width: 2, height: 1, pixelDepth: 15, descriptor: 0x20, pixels: raw})
		got15, err := render3d.DecodeTGABytes(d15)
		if err != nil {
			t.Fatalf("15-bit: %v", err)
		}
		if got15.NRGBAAt(0, 0) != (color.NRGBA{255, 0, 0, 255}) || got15.NRGBAAt(1, 0) != (color.NRGBA{0, 255, 0, 255}) {
			t.Fatalf("15-bit got %v, %v", got15.NRGBAAt(0, 0), got15.NRGBAAt(1, 0))
		}
	})

	// 8-bit and 16-bit grayscale (raw + RLE).
	t.Run("grayscale_8_and_16", func(t *testing.T) {
		raw8 := []byte{10, 10, 10, 200, 200, 50}
		data8 := buildTGA(tgaSpec{imageType: 11, width: 3, height: 2, pixelDepth: 8, descriptor: 0x20, pixels: encodeTGARLE(raw8, 1)})
		got8, err := render3d.DecodeTGABytes(data8)
		if err != nil {
			t.Fatalf("gray8 RLE: %v", err)
		}
		if got8.NRGBAAt(0, 0) != (color.NRGBA{10, 10, 10, 255}) || got8.NRGBAAt(0, 1) != (color.NRGBA{200, 200, 200, 255}) || got8.NRGBAAt(2, 1) != (color.NRGBA{50, 50, 50, 255}) {
			t.Fatalf("gray8 pixels mismatch: %v", got8.Pix)
		}

		raw16 := []byte{120, 64, 240, 255}
		data16 := buildTGA(tgaSpec{imageType: 3, width: 2, height: 1, pixelDepth: 16, descriptor: 0x28, pixels: raw16})
		got16, err := render3d.DecodeTGABytes(data16)
		if err != nil {
			t.Fatalf("gray16: %v", err)
		}
		if got16.NRGBAAt(0, 0) != (color.NRGBA{120, 120, 120, 64}) || got16.NRGBAAt(1, 0) != (color.NRGBA{240, 240, 240, 255}) {
			t.Fatalf("gray16 pixels mismatch: %v", got16.Pix)
		}

		// 16-bit grayscale with alphaBits=0 is opaque 16-bit luminance (high byte used, A=255).
		raw16Opaque := []byte{0x00, 0x80, 0xFF, 0x40}
		data16Opaque := buildTGA(tgaSpec{imageType: 3, width: 2, height: 1, pixelDepth: 16, descriptor: 0x20, pixels: raw16Opaque})
		got16Opaque, err := render3d.DecodeTGABytes(data16Opaque)
		if err != nil {
			t.Fatalf("gray16 opaque: %v", err)
		}
		if got16Opaque.NRGBAAt(0, 0) != (color.NRGBA{0x80, 0x80, 0x80, 255}) || got16Opaque.NRGBAAt(1, 0) != (color.NRGBA{0x40, 0x40, 0x40, 255}) {
			t.Fatalf("gray16 opaque mismatch: %v", got16Opaque.Pix)
		}
	})

	// Color-mapped 8-bit and 16-bit with non-zero first entry, raw + RLE.
	t.Run("colormap_8_and_16", func(t *testing.T) {
		cm := []byte{
			0, 0, 255, 255, // entry 10: red
			0, 255, 0, 180, // entry 11: green a=180
			255, 0, 0, 255, // entry 12: blue
		}
		rawIdx8 := []byte{10, 11, 11, 12}
		for _, imgType := range []byte{1, 9} {
			payload := rawIdx8
			if imgType == 9 {
				payload = encodeTGARLE(rawIdx8, 1)
			}
			data := buildTGA(tgaSpec{
				cmType:     1,
				cmFirst:    10,
				cmLen:      3,
				cmDepth:    32,
				colorMap:   cm,
				imageType:  imgType,
				width:      2,
				height:     2,
				pixelDepth: 8,
				descriptor: 0x28,
				pixels:     payload,
			})
			got, err := render3d.DecodeTGABytes(data)
			if err != nil {
				t.Fatalf("colormap 8-bit type %d: %v", imgType, err)
			}
			if got.NRGBAAt(0, 0) != (color.NRGBA{255, 0, 0, 255}) || got.NRGBAAt(1, 0) != (color.NRGBA{0, 255, 0, 180}) || got.NRGBAAt(1, 1) != (color.NRGBA{0, 0, 255, 255}) {
				t.Fatalf("colormap 8-bit type %d mismatch: %v", imgType, got.Pix)
			}
		}

		// 16-bit palette indices with cmFirst=300 (above uint8 range).
		var rawIdx16 []byte
		for _, v := range []uint16{300, 301, 301, 302} {
			var b [2]byte
			binary.LittleEndian.PutUint16(b[:], v)
			rawIdx16 = append(rawIdx16, b[:]...)
		}
		for _, imgType := range []byte{1, 9} {
			payload := rawIdx16
			if imgType == 9 {
				payload = encodeTGARLE(rawIdx16, 2)
			}
			data := buildTGA(tgaSpec{
				cmType:     1,
				cmFirst:    300,
				cmLen:      3,
				cmDepth:    32,
				colorMap:   cm,
				imageType:  imgType,
				width:      2,
				height:     2,
				pixelDepth: 16,
				descriptor: 0x28,
				pixels:     payload,
			})
			got, err := render3d.DecodeTGABytes(data)
			if err != nil {
				t.Fatalf("colormap 16-bit type %d: %v", imgType, err)
			}
			if got.NRGBAAt(0, 0) != (color.NRGBA{255, 0, 0, 255}) || got.NRGBAAt(1, 0) != (color.NRGBA{0, 255, 0, 180}) || got.NRGBAAt(1, 1) != (color.NRGBA{0, 0, 255, 255}) {
				t.Fatalf("colormap 16-bit type %d mismatch: %v", imgType, got.Pix)
			}
		}
	})

	// RLE packet spanning multiple rows.
	t.Run("rle_spanning_rows", func(t *testing.T) {
		// 3x3 image = 9 pixels in a single RLE packet of 9 red pixels.
		payload := []byte{0x80 | 8, 10, 20, 240}
		data := buildTGA(tgaSpec{imageType: 10, width: 3, height: 3, pixelDepth: 24, descriptor: 0x20, pixels: payload})
		got, err := render3d.DecodeTGABytes(data)
		if err != nil {
			t.Fatalf("spanning RLE: %v", err)
		}
		for y := range 3 {
			for x := range 3 {
				if p := got.NRGBAAt(x, y); p != (color.NRGBA{240, 20, 10, 255}) {
					t.Fatalf("(%d,%d) = %v, want {240 20 10 255}", x, y, p)
				}
			}
		}
	})
}

func TestLoadTGATextureDrawsOnSoftwareRenderer(t *testing.T) {
	const size = 16
	raw := []byte{
		20, 40, 230, 255, // (0,0) red-ish
		30, 210, 40, 255, // (1,0) green-ish
		220, 50, 30, 255, // (0,1) blue-ish
		40, 220, 230, 255, // (1,1) yellow-ish
	}
	tgaData := buildTGA(tgaSpec{
		imageType:  10,
		width:      2,
		height:     2,
		pixelDepth: 32,
		descriptor: 0x28,
		pixels:     encodeTGARLE(raw, 4),
	})

	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	tex, err := render3d.LoadTGAFromBytes(nil, dev, tgaData, render3d.TextureUpload{Label: "tga-test"})
	if err != nil {
		t.Fatalf("LoadTGAFromBytes: %v", err)
	}
	defer tex.Close()
	if tex.Width() != 2 || tex.Height() != 2 || tex.Format() != gpu.FormatRGBA8Unorm {
		t.Fatalf("tex = %dx%d %s, want 2x2 RGBA8Unorm", tex.Width(), tex.Height(), tex.Format())
	}

	layout, err := render3d.TextureBindingLayout(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	pipe := clipTexturedPipeline(t, nil, dev, layout, "fs_main", gpu.FormatUndefined)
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
	img := sr.Image()
	tl := img.RGBAAt(size/4, size/4)
	if tl.R < 220 || tl.G > 50 || tl.B > 30 {
		t.Fatalf("top-left rendered pixel = %v, want ~{230 40 20 255}", tl)
	}
}

func TestDecodeTGARejectsMalformedAndOversized(t *testing.T) {
	if _, err := render3d.DecodeTGA(nil); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("nil reader: err = %v, want ErrInvalidTexture", err)
	}
	cases := map[string][]byte{
		"empty":          nil,
		"short header":   make([]byte, 10),
		"zero dims":      buildTGA(tgaSpec{imageType: 2, width: 0, height: 4, pixelDepth: 24}),
		"bad type":       buildTGA(tgaSpec{imageType: 99, width: 2, height: 2, pixelDepth: 24}),
		"bad depth":      buildTGA(tgaSpec{imageType: 2, width: 2, height: 2, pixelDepth: 12}),
		"missing cm":     buildTGA(tgaSpec{imageType: 1, width: 2, height: 2, pixelDepth: 8}),
		"cm oob index":   buildTGA(tgaSpec{cmType: 1, cmFirst: 5, cmLen: 2, cmDepth: 24, colorMap: make([]byte, 6), imageType: 1, width: 1, height: 1, pixelDepth: 8, pixels: []byte{7}}),
		"truncated raw":  buildTGA(tgaSpec{imageType: 2, width: 4, height: 4, pixelDepth: 32, pixels: make([]byte, 8)}),
		"rle overflow":   buildTGA(tgaSpec{imageType: 10, width: 2, height: 2, pixelDepth: 24, pixels: []byte{0x80 | 5, 1, 2, 3}}),
		"rle truncated":  buildTGA(tgaSpec{imageType: 10, width: 2, height: 2, pixelDepth: 24, pixels: []byte{0x03, 1, 2, 3}}),
		"huge raw dims":  buildTGA(tgaSpec{imageType: 2, width: 16384, height: 16384, pixelDepth: 32}),
		"huge rle dims":  buildTGA(tgaSpec{imageType: 10, width: 8192, height: 8192, pixelDepth: 8, pixels: []byte{0xFF, 0}}),
		"bad cm type":    buildTGA(tgaSpec{cmType: 3, imageType: 2, width: 2, height: 2, pixelDepth: 24, pixels: make([]byte, 12)}),
		"truncated id":   buildTGA(tgaSpec{id: []byte("abcd"), imageType: 2, width: 1, height: 1, pixelDepth: 24})[:19],
		"over pixel cap": buildTGA(tgaSpec{imageType: 3, width: 16384, height: 8192, pixelDepth: 8}),
		"interleaved 2w": buildTGA(tgaSpec{imageType: 2, width: 2, height: 2, pixelDepth: 24, descriptor: 0x40, pixels: make([]byte, 12)}),
		"interleaved 4w": buildTGA(tgaSpec{imageType: 2, width: 2, height: 2, pixelDepth: 24, descriptor: 0x80, pixels: make([]byte, 12)}),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := render3d.DecodeTGABytes(data)
			runtime.ReadMemStats(&after)
			if !errors.Is(err, render3d.ErrInvalidTexture) {
				t.Fatalf("err = %v, want ErrInvalidTexture", err)
			}
			if grew := after.TotalAlloc - before.TotalAlloc; grew > 4<<20 {
				t.Fatalf("allocated %d bytes before failing", grew)
			}
		})
	}

	// Opaque streaming reader with huge valid-but-truncated dimensions must also not preallocate.
	hugeTrunc := buildTGA(tgaSpec{imageType: 3, width: 8192, height: 8192, pixelDepth: 8, pixels: make([]byte, 1024)})
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := render3d.DecodeTGA(io.NopCloser(bytes.NewReader(hugeTrunc)))
	runtime.ReadMemStats(&after)
	if !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("opaque huge truncated: err = %v, want ErrInvalidTexture", err)
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 4<<20 {
		t.Fatalf("opaque huge truncated allocated %d bytes", grew)
	}
}

func FuzzDecodeTGA(f *testing.F) {
	f.Add([]byte{})
	f.Add(buildTGA(tgaSpec{imageType: 2, width: 2, height: 2, pixelDepth: 24, descriptor: 0x20, pixels: make([]byte, 12)}))
	f.Add(buildTGA(tgaSpec{imageType: 10, width: 2, height: 2, pixelDepth: 32, descriptor: 0x08, pixels: encodeTGARLE(make([]byte, 16), 4)}))
	f.Add(buildTGA(tgaSpec{cmType: 1, cmLen: 2, cmDepth: 24, colorMap: make([]byte, 6), imageType: 9, width: 2, height: 2, pixelDepth: 8, pixels: []byte{0x83, 0}}))

	f.Fuzz(func(t *testing.T, data []byte) {
		img, err := render3d.DecodeTGABytes(data)
		if err != nil {
			if !errors.Is(err, render3d.ErrInvalidTexture) {
				t.Fatalf("error %v does not wrap ErrInvalidTexture", err)
			}
			return
		}
		if img == nil || img.Bounds().Dx() <= 0 || img.Bounds().Dy() <= 0 {
			t.Fatalf("invalid decoded image %v", img)
		}
		if len(img.Pix) != img.Bounds().Dx()*img.Bounds().Dy()*4 {
			t.Fatalf("unexpected Pix len %d for %v", len(img.Pix), img.Bounds())
		}
	})
}

var _ image.Image = (*image.NRGBA)(nil)

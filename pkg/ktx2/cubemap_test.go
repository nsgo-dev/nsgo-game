package ktx2_test

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
)

// floatCubeLevels returns a size x size cubemap mip chain whose channels are exactly representable as half floats, including HDR values well above 1.
func floatCubeLevels(size int) [][6]*ktx2.FloatImage {
	var levels [][6]*ktx2.FloatImage
	for lvl := range ktx2.MipLevelCount(size, size) {
		w, h := ktx2.MipDimensions(size, size, lvl)
		var faces [6]*ktx2.FloatImage
		for face := range 6 {
			img := ktx2.NewFloatImage(w, h)
			for i := range w * h {
				img.Pix[i*4+0] = float32(face*64+i) / 8 // up to a few hundred
				img.Pix[i*4+1] = float32(lvl) + 0.25
				img.Pix[i*4+2] = float32(i%7) * 1024
				img.Pix[i*4+3] = 1
			}
			faces[face] = img
		}
		levels = append(levels, faces)
	}
	return levels
}

func TestEncodeFloatCubemapRoundTrip(t *testing.T) {
	levels := floatCubeLevels(8)
	for _, tc := range []struct {
		name     string
		opts     ktx2.FloatOptions
		format   ktx2.Format
		vk       uint32
		typeSize uint32
	}{
		{"rgba16f", ktx2.FloatOptions{}, ktx2.FormatRGBA16F, ktx2.VkFormatR16G16B16A16SFloat, 2},
		{"rgba16f_zlib", ktx2.FloatOptions{Format: ktx2.FormatRGBA16F, Supercompression: ktx2.SupercompressionZLIB}, ktx2.FormatRGBA16F, ktx2.VkFormatR16G16B16A16SFloat, 2},
		{"rgba32f", ktx2.FloatOptions{Format: ktx2.FormatRGBA32F}, ktx2.FormatRGBA32F, ktx2.VkFormatR32G32B32A32SFloat, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := ktx2.EncodeFloatCubemap(levels, tc.opts)
			if err != nil {
				t.Fatalf("EncodeFloatCubemap: %v", err)
			}
			if err := ktx2.Validate(data); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			h, idx, err := ktx2.DecodeHeader(data)
			if err != nil {
				t.Fatal(err)
			}
			if h.VkFormat != tc.vk || h.TypeSize != tc.typeSize || h.FaceCount != 6 || h.PixelWidth != 8 || h.PixelHeight != 8 || h.PixelDepth != 0 || h.LayerCount != 0 || len(idx) != 4 {
				t.Fatalf("header = %+v with %d levels", h, len(idx))
			}
			dfd, err := ktx2.ParseDFD(data[h.DFDByteOffset : h.DFDByteOffset+h.DFDByteLength])
			if err != nil {
				t.Fatal(err)
			}
			if dfd.ColorModel != ktx2.DFDModelRGBSDA || dfd.TransferFunction != ktx2.DFDTransferLinear || len(dfd.Samples) != 4 {
				t.Fatalf("DFD = %+v", dfd)
			}
			for i, s := range dfd.Samples {
				if s.ChannelType&(ktx2.DFDSampleFloat|ktx2.DFDSampleSigned) != ktx2.DFDSampleFloat|ktx2.DFDSampleSigned || int(s.BitLength)+1 != int(tc.typeSize)*8 {
					t.Errorf("DFD sample %d = %+v, want a signed float of %d bits", i, s, tc.typeSize*8)
				}
			}

			if _, err := ktx2.Decode(data); err == nil || !strings.Contains(err.Error(), "DecodeCubemap") {
				t.Errorf("Decode of a cubemap err = %v, want a pointer to DecodeCubemap", err)
			}
			tex, err := ktx2.DecodeCubemap(data)
			if err != nil {
				t.Fatalf("DecodeCubemap: %v", err)
			}
			if tex.Format != tc.format || tex.Faces != 6 || tex.SRGB || len(tex.Levels) != len(levels) {
				t.Fatalf("decoded format=%s faces=%d srgb=%v levels=%d", tex.Format, tex.Faces, tex.SRGB, len(tex.Levels))
			}
			for lvl := range levels {
				for face := range 6 {
					got, err := tex.DecodeFaceFloat(lvl, face)
					if err != nil {
						t.Fatalf("DecodeFaceFloat(%d, %d): %v", lvl, face, err)
					}
					want := levels[lvl][face]
					if got.Width != want.Width || got.Height != want.Height {
						t.Fatalf("level %d face %d is %dx%d, want %dx%d", lvl, face, got.Width, got.Height, want.Width, want.Height)
					}
					for i := range want.Pix {
						if got.Pix[i] != want.Pix[i] {
							t.Fatalf("level %d face %d channel %d = %v, want %v", lvl, face, i, got.Pix[i], want.Pix[i])
						}
					}
				}
			}
			if _, err := tex.DecodeLevelRGBA(0); err == nil {
				t.Error("DecodeLevelRGBA of a cubemap succeeded, want an error naming the per-face decoders")
			}
			if _, err := tex.Transcode(ktx2.FormatRGBA8); err == nil {
				t.Error("Transcode of a cubemap succeeded, want an error")
			}
			if _, err := tex.NewTranscoder(ktx2.FormatRGBA8); err == nil {
				t.Error("NewTranscoder of a cubemap succeeded, want an error")
			}
			if _, err := tex.FaceData(0, 6); err == nil {
				t.Error("FaceData(0, 6) succeeded, want an out-of-range error")
			}
		})
	}
}

func TestEncodeFloatSaturatesAndRefusesNonFinite(t *testing.T) {
	img := ktx2.NewFloatImage(2, 1)
	copy(img.Pix, []float32{1e9, -1e9, 65504, 1, 0.1, -2, 0, 1})
	data, err := ktx2.EncodeFloat([]*ktx2.FloatImage{img}, ktx2.FloatOptions{})
	if err != nil {
		t.Fatalf("EncodeFloat: %v", err)
	}
	tex, err := ktx2.Decode(data)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	got, err := tex.DecodeFaceFloat(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []float32{65504, -65504, 65504, 1, 0.099975586, -2, 0, 1}
	for i := range want {
		if got.Pix[i] != want[i] {
			t.Errorf("channel %d = %v, want %v", i, got.Pix[i], want[i])
		}
	}
	rgba, err := ktx2.DecodeRGBA(data, 0)
	if err != nil {
		t.Fatalf("DecodeRGBA: %v", err)
	}
	if c := rgba.NRGBAAt(0, 0); c != (color.NRGBA{R: 255, G: 0, B: 255, A: 255}) {
		t.Errorf("clamped texel 0 = %v", c)
	}
	if c := rgba.NRGBAAt(1, 0); c != (color.NRGBA{R: 25, G: 0, B: 0, A: 255}) {
		t.Errorf("clamped texel 1 = %v", c)
	}

	for _, bad := range []float32{float32(math.NaN()), float32(math.Inf(1))} {
		img.Pix[5] = bad
		if _, err := ktx2.EncodeFloat([]*ktx2.FloatImage{img}, ktx2.FloatOptions{}); err == nil {
			t.Errorf("EncodeFloat with a %v channel succeeded", bad)
		}
	}
}

func TestEncodeFloatRefusesBadShapes(t *testing.T) {
	square := func(n int) *ktx2.FloatImage { return ktx2.NewFloatImage(n, n) }
	cases := map[string]func() ([]byte, error){
		"non_float_format": func() ([]byte, error) {
			return ktx2.EncodeFloat([]*ktx2.FloatImage{square(4)}, ktx2.FloatOptions{Format: ktx2.FormatRGBA8})
		},
		"no_levels": func() ([]byte, error) { return ktx2.EncodeFloat(nil, ktx2.FloatOptions{}) },
		"wrong_mip_size": func() ([]byte, error) {
			return ktx2.EncodeFloat([]*ktx2.FloatImage{square(4), square(1)}, ktx2.FloatOptions{})
		},
		"too_many_levels": func() ([]byte, error) {
			return ktx2.EncodeFloat([]*ktx2.FloatImage{square(1), square(1)}, ktx2.FloatOptions{})
		},
		"non_square_cube": func() ([]byte, error) {
			img := ktx2.NewFloatImage(4, 2)
			return ktx2.EncodeFloatCubemap([][6]*ktx2.FloatImage{{img, img, img, img, img, img}}, ktx2.FloatOptions{})
		},
		"nil_face": func() ([]byte, error) {
			img := square(2)
			return ktx2.EncodeFloatCubemap([][6]*ktx2.FloatImage{{img, img, nil, img, img, img}}, ktx2.FloatOptions{})
		},
		"float_through_encode": func() ([]byte, error) {
			return ktx2.Encode(image.NewNRGBA(image.Rect(0, 0, 4, 4)), ktx2.Options{Format: ktx2.FormatRGBA16F})
		},
	}
	for name, encode := range cases {
		if _, err := encode(); err == nil {
			t.Errorf("%s: encode succeeded, want an error", name)
		}
	}
}

func TestEncodeCubemapRoundTrip(t *testing.T) {
	var faces [6]image.Image
	for i := range faces {
		img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
		for y := range 8 {
			for x := range 8 {
				img.SetNRGBA(x, y, color.NRGBA{R: uint8(i * 40), G: uint8(x * 30), B: uint8(y * 30), A: 255})
			}
		}
		faces[i] = img
	}
	for _, format := range []ktx2.Format{ktx2.FormatRGBA8, ktx2.FormatBC7} {
		t.Run(string(format), func(t *testing.T) {
			data, err := ktx2.EncodeCubemap(faces, ktx2.Options{Format: format, Mipmaps: true, Supercompression: ktx2.SupercompressionZLIB})
			if err != nil {
				t.Fatalf("EncodeCubemap: %v", err)
			}
			if err := ktx2.Validate(data); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			tex, err := ktx2.DecodeCubemap(data)
			if err != nil {
				t.Fatalf("DecodeCubemap: %v", err)
			}
			if tex.Format != format || tex.Faces != 6 || len(tex.Levels) != 4 {
				t.Fatalf("decoded format=%s faces=%d levels=%d", tex.Format, tex.Faces, len(tex.Levels))
			}
			for face := range 6 {
				// Each face must decode exactly as the same image encoded alone as a 2D texture.
				flat, err := ktx2.Encode(faces[face], ktx2.Options{Format: format, Mipmaps: true})
				if err != nil {
					t.Fatal(err)
				}
				for lvl := range tex.Levels {
					got, err := tex.DecodeFaceRGBA(lvl, face)
					if err != nil {
						t.Fatalf("DecodeFaceRGBA(%d, %d): %v", lvl, face, err)
					}
					want, err := ktx2.DecodeRGBA(flat, lvl)
					if err != nil {
						t.Fatal(err)
					}
					if psnr := computePSNR(got, want, true); !math.IsInf(psnr, 1) {
						t.Errorf("level %d face %d differs from the 2D encoding (PSNR %.1f dB)", lvl, face, psnr)
					}
				}
				top, err := tex.DecodeFaceRGBA(3, face)
				if err != nil {
					t.Fatalf("DecodeFaceRGBA(3, %d): %v", face, err)
				}
				if r := top.NRGBAAt(0, 0).R; !(math.Abs(float64(r)-float64(face*40)) <= 4) {
					t.Errorf("face %d 1x1 mip red = %d, want about %d", face, r, face*40)
				}
			}
		})
	}

	odd := faces
	odd[4] = image.NewNRGBA(image.Rect(0, 0, 4, 4))
	if _, err := ktx2.EncodeCubemap(odd, ktx2.Options{}); err == nil {
		t.Error("EncodeCubemap with a face of another size succeeded")
	}
}

func TestValidateCubemapHeader(t *testing.T) {
	data, err := ktx2.EncodeFloatCubemap(floatCubeLevels(4)[:1], ktx2.FloatOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func([]byte){
		"three_faces": func(b []byte) { binary.LittleEndian.PutUint32(b[36:40], 3) },
		"non_square":  func(b []byte) { binary.LittleEndian.PutUint32(b[24:28], 2) },
		"one_face":    func(b []byte) { binary.LittleEndian.PutUint32(b[36:40], 1) },
	} {
		cp := append([]byte(nil), data...)
		mutate(cp)
		if _, err := ktx2.DecodeCubemap(cp); err == nil {
			t.Errorf("%s: DecodeCubemap succeeded, want an error", name)
		}
	}
	flat, err := ktx2.Encode(image.NewNRGBA(image.Rect(0, 0, 4, 4)), ktx2.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ktx2.DecodeCubemap(flat); err == nil {
		t.Error("DecodeCubemap of a 2D texture succeeded")
	}
}

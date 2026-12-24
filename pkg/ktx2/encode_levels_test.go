package ktx2_test

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
)

var encodableFormats = []ktx2.Format{
	ktx2.FormatRGBA8, ktx2.FormatBC1, ktx2.FormatBC3, ktx2.FormatBC4, ktx2.FormatBC5, ktx2.FormatBC7,
	ktx2.FormatETC2, ktx2.FormatETC2RGBA, ktx2.FormatEACR11, ktx2.FormatEACRG11, ktx2.FormatASTC4x4, ktx2.FormatUASTC,
}

func asImages(mips []*image.NRGBA) []image.Image {
	out := make([]image.Image, len(mips))
	for i, m := range mips {
		out[i] = m
	}
	return out
}

func solidNRGBA(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func TestEncodeLevelsMatchesEncodeWithGeneratedMipmaps(t *testing.T) {
	for _, src := range []*image.NRGBA{makeGradientImage(13, 7, true), makeGradientImage(16, 16, false)} {
		for _, format := range encodableFormats {
			for _, srgb := range []bool{false, true} {
				if _, err := format.VkFormat(srgb); err != nil {
					continue
				}
				for _, sc := range []uint32{ktx2.SupercompressionNone, ktx2.SupercompressionZLIB} {
					opts := ktx2.Options{Format: format, Mipmaps: true, SRGB: srgb, Supercompression: sc, KVD: map[string]string{"GameAsset": "levels"}}
					want, err := ktx2.Encode(src, opts)
					if err != nil {
						t.Fatalf("Encode(%s, srgb=%v, sc=%d): %v", format, srgb, sc, err)
					}
					got, err := ktx2.EncodeLevels(asImages(ktx2.GenerateMipmaps(src, srgb)), opts)
					if err != nil {
						t.Fatalf("EncodeLevels(%s, srgb=%v, sc=%d): %v", format, srgb, sc, err)
					}
					if !bytes.Equal(got, want) {
						t.Fatalf("%dx%d %s srgb=%v sc=%d: EncodeLevels differs from Encode with Mipmaps", src.Rect.Dx(), src.Rect.Dy(), format, srgb, sc)
					}
				}
			}
		}
	}
}

func TestEncodeLevelsWritesCustomLevels(t *testing.T) {
	// Each level is a solid colour no box filter of level 0 would produce, given as a different image type, a non-zero origin or a 0-origin sub-image whose stride is wider than the level and whose neighbouring pixels must not leak in.
	colors := []color.NRGBA{{R: 200, G: 30, B: 30, A: 255}, {R: 30, G: 200, B: 30, A: 255}, {R: 30, G: 30, B: 200, A: 255}, {R: 250, G: 250, B: 10, A: 255}, {R: 90, G: 90, B: 90, A: 255}}
	levels := make([]image.Image, len(colors))
	for i, c := range colors {
		w, h := ktx2.MipDimensions(16, 8, i)
		switch i % 4 {
		case 0:
			levels[i] = solidNRGBA(w, h, c)
		case 1:
			rgba := image.NewRGBA(image.Rect(0, 0, w, h))
			for p := 0; p < len(rgba.Pix); p += 4 {
				copy(rgba.Pix[p:p+4], []uint8{c.R, c.G, c.B, c.A})
			}
			levels[i] = rgba
		case 2:
			big := solidNRGBA(w+3, h+2, c)
			levels[i] = big.SubImage(image.Rect(3, 2, w+3, h+2))
		default:
			big := solidNRGBA(w+5, h+1, color.NRGBA{R: 7, G: 7, B: 7, A: 7})
			for y := range h {
				for x := range w {
					big.SetNRGBA(x, y, c)
				}
			}
			levels[i] = big.SubImage(image.Rect(0, 0, w, h))
		}
	}

	t.Run("RGBA8 bit-exact", func(t *testing.T) {
		data, err := ktx2.EncodeLevels(levels, ktx2.Options{Format: ktx2.FormatRGBA8, Supercompression: ktx2.SupercompressionZLIB})
		if err != nil {
			t.Fatal(err)
		}
		if err := ktx2.Validate(data); err != nil {
			t.Fatal(err)
		}
		h, idx, err := ktx2.DecodeHeader(data)
		if err != nil || h.LevelCount != 5 || len(idx) != 5 {
			t.Fatalf("header levels = %d/%d, err %v; want 5", h.LevelCount, len(idx), err)
		}
		for i, c := range colors {
			w, ht := ktx2.MipDimensions(16, 8, i)
			img, err := ktx2.DecodeRGBA(data, i)
			if err != nil {
				t.Fatalf("DecodeRGBA level %d: %v", i, err)
			}
			if img.Rect.Dx() != w || img.Rect.Dy() != ht {
				t.Fatalf("level %d decoded %v, want %dx%d", i, img.Rect, w, ht)
			}
			if !bytes.Equal(img.Pix, solidNRGBA(w, ht, c).Pix) {
				t.Fatalf("level %d decoded %v, want solid %v", i, img.NRGBAAt(0, 0), c)
			}
		}
	})

	t.Run("RGBA8 ReadLevel holds each level's pixels", func(t *testing.T) {
		data, err := ktx2.EncodeLevels(levels, ktx2.Options{})
		if err != nil {
			t.Fatal(err)
		}
		for i, c := range colors {
			raw, w, ht, err := ktx2.ReadLevel(data, i)
			if err != nil {
				t.Fatalf("ReadLevel %d: %v", i, err)
			}
			if !bytes.Equal(raw, solidNRGBA(w, ht, c).Pix) {
				t.Fatalf("ReadLevel %d is not level %d's pixels", i, i)
			}
		}
	})

	t.Run("block formats decode each level's colour", func(t *testing.T) {
		for _, format := range []ktx2.Format{ktx2.FormatBC1, ktx2.FormatBC7, ktx2.FormatETC2, ktx2.FormatASTC4x4, ktx2.FormatUASTC} {
			data, err := ktx2.EncodeLevels(levels, ktx2.Options{Format: format})
			if err != nil {
				t.Fatalf("%s: %v", format, err)
			}
			if format == ktx2.FormatUASTC {
				// Every level is opaque; the translucent pixels beside the wide-stride level must not make the DFD RGBA.
				if tex, err := ktx2.Decode(data); err != nil || tex.HasAlpha {
					t.Fatalf("UASTC HasAlpha = %v, err %v; want an opaque texture", tex != nil && tex.HasAlpha, err)
				}
			}
			for i, c := range colors {
				raw, w, ht, err := ktx2.ReadLevel(data, i)
				if err != nil || len(raw) != format.LevelByteSize(w, ht) {
					t.Fatalf("%s ReadLevel %d: %d bytes, err %v; want %d", format, i, len(raw), err, format.LevelByteSize(w, ht))
				}
				img, err := ktx2.DecodeRGBA(data, i)
				if err != nil {
					t.Fatalf("%s DecodeRGBA level %d: %v", format, i, err)
				}
				got := img.NRGBAAt(w-1, ht-1)
				if d := max(absDiff(got.R, c.R), absDiff(got.G, c.G), absDiff(got.B, c.B)); d > 8 {
					t.Fatalf("%s level %d decoded %v, want about %v", format, i, got, c)
				}
			}
		}
	})

	t.Run("partial chain", func(t *testing.T) {
		data, err := ktx2.EncodeLevels(levels[:2], ktx2.Options{Format: ktx2.FormatBC3})
		if err != nil {
			t.Fatal(err)
		}
		tex, err := ktx2.Decode(data)
		if err != nil {
			t.Fatal(err)
		}
		if len(tex.Levels) != 2 || tex.Levels[1].Width != 8 || tex.Levels[1].Height != 4 {
			t.Fatalf("levels = %+v, want 16x8 and 8x4", tex.Levels)
		}
	})

	t.Run("alpha below an opaque base level", func(t *testing.T) {
		fading := []image.Image{solidNRGBA(8, 8, color.NRGBA{R: 255, A: 255}), solidNRGBA(4, 4, color.NRGBA{R: 255, A: 128})}
		data, err := ktx2.EncodeLevels(fading, ktx2.Options{Format: ktx2.FormatUASTC})
		if err != nil {
			t.Fatal(err)
		}
		tex, err := ktx2.Decode(data)
		if err != nil {
			t.Fatal(err)
		}
		if !tex.HasAlpha || tex.DFD.Samples[0].ChannelType != ktx2.DFDChannelUASTCRGBA {
			t.Fatalf("HasAlpha=%v channel=%d, want an RGBA UASTC texture", tex.HasAlpha, tex.DFD.Samples[0].ChannelType)
		}
		img, err := ktx2.DecodeRGBA(data, 1)
		if err != nil {
			t.Fatal(err)
		}
		if a := img.NRGBAAt(1, 1).A; absDiff(a, 128) > 4 {
			t.Fatalf("level 1 alpha = %d, want about 128", a)
		}
	})
}

func absDiff(a, b uint8) int {
	return int(math.Abs(float64(a) - float64(b)))
}

func TestEncodeLevelsRejectsBadChains(t *testing.T) {
	chain := asImages(ktx2.GenerateMipmaps(makeGradientImage(8, 4, false), false))
	cases := []struct {
		name   string
		levels []image.Image
		opts   ktx2.Options
		want   string
	}{
		{"no levels", nil, ktx2.Options{}, "no levels"},
		{"nil base", []image.Image{nil}, ktx2.Options{}, "level 0 is a nil image"},
		{"empty base", []image.Image{image.NewNRGBA(image.Rect(0, 0, 0, 4))}, ktx2.Options{}, "invalid image dimensions"},
		{"nil level", []image.Image{chain[0], nil}, ktx2.Options{}, "level 1 is a nil image"},
		{"wrong level size", []image.Image{chain[0], chain[2]}, ktx2.Options{}, "level 1 is 2x1, want 4x2"},
		{"level wider than its mip", []image.Image{chain[0], chain[1], image.NewNRGBA(image.Rect(0, 0, 2, 2))}, ktx2.Options{}, "level 2 is 2x2, want 2x1"},
		{"too many levels", append(append([]image.Image{}, chain...), chain[len(chain)-1]), ktx2.Options{}, "5 levels exceed the 4"},
		{"ETC1S", chain, ktx2.Options{Format: ktx2.FormatETC1S}, "FormatETC1S"},
		{"sRGB BC5", chain, ktx2.Options{Format: ktx2.FormatBC5, SRGB: true}, "no sRGB variant"},
		{"Zstandard", chain, ktx2.Options{Supercompression: ktx2.SupercompressionZstandard}, "supercompression"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ktx2.EncodeLevels(tc.levels, tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("EncodeLevels error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

func TestEncodeLevelsWriterMatchesEncodeLevels(t *testing.T) {
	levels := asImages(ktx2.GenerateMipmaps(makeGradientImage(8, 8, true), true))
	opts := ktx2.Options{Format: ktx2.FormatBC7, SRGB: true}
	want, err := ktx2.EncodeLevels(levels, opts)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := ktx2.EncodeLevelsWriter(&buf, levels, opts); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf.Bytes(), want) {
		t.Fatal("EncodeLevelsWriter wrote different bytes from EncodeLevels")
	}
	if err := ktx2.EncodeLevelsWriter(&buf, nil, opts); err == nil {
		t.Fatal("EncodeLevelsWriter accepted no levels")
	}
}

// channelPSNR is the PSNR of channel ch between a and b.
func channelPSNR(a, b *image.NRGBA, ch int) float64 {
	var mse float64
	n := 0
	for i := ch; i < len(a.Pix); i += 4 {
		d := float64(a.Pix[i]) - float64(b.Pix[i])
		mse += d * d
		n++
	}
	mse /= float64(n)
	if mse == 0 {
		return math.Inf(1)
	}
	return 10 * math.Log10(255*255/mse)
}

func TestOneAndTwoChannelFormats(t *testing.T) {
	src := makeGradientImage(32, 32, false)
	cases := []struct {
		format   ktx2.Format
		vk       uint32
		model    uint8
		channels []uint8
		minPSNR  float64
	}{
		{ktx2.FormatBC4, ktx2.VkFormatBC4UnormBlock, ktx2.DFDModelBC4, []uint8{ktx2.DFDChannelBC4Data}, 40},
		{ktx2.FormatBC5, ktx2.VkFormatBC5UnormBlock, ktx2.DFDModelBC5, []uint8{ktx2.DFDChannelBC5Red, ktx2.DFDChannelBC5Green}, 40},
		{ktx2.FormatEACR11, ktx2.VkFormatEACR11UnormBlock, ktx2.DFDModelETC2, []uint8{ktx2.DFDChannelETC2Red}, 40},
		{ktx2.FormatEACRG11, ktx2.VkFormatEACR11G11UnormBlock, ktx2.DFDModelETC2, []uint8{ktx2.DFDChannelETC2Red, ktx2.DFDChannelETC2Green}, 40},
	}
	for _, tc := range cases {
		t.Run(string(tc.format), func(t *testing.T) {
			if f, srgb, ok := ktx2.FormatFromVk(tc.vk); !ok || f != tc.format || srgb {
				t.Fatalf("FormatFromVk(%d) = %s, %v, %v", tc.vk, f, srgb, ok)
			}
			if tc.format.HasAlpha() || !tc.format.IsBlockCompressed() || tc.format.BlockBytes() != 8*len(tc.channels) {
				t.Fatalf("HasAlpha=%v BlockBytes=%d", tc.format.HasAlpha(), tc.format.BlockBytes())
			}
			if _, err := ktx2.Encode(src, ktx2.Options{Format: tc.format, SRGB: true}); err == nil {
				t.Fatal("Encode accepted an sRGB single/dual-channel format")
			}
			data, err := ktx2.Encode(src, ktx2.Options{Format: tc.format, Mipmaps: true})
			if err != nil {
				t.Fatal(err)
			}
			if err := ktx2.Validate(data); err != nil {
				t.Fatal(err)
			}
			tex, err := ktx2.Decode(data)
			if err != nil {
				t.Fatal(err)
			}
			if tex.Header.VkFormat != tc.vk || tex.Format != tc.format || tex.SRGB || tex.HasAlpha || tex.DFD.ColorModel != tc.model || tex.DFD.TransferFunction != ktx2.DFDTransferLinear || len(tex.DFD.Samples) != len(tc.channels) {
				t.Fatalf("decoded vk=%d format=%s srgb=%v alpha=%v model=%d transfer=%d samples=%d", tex.Header.VkFormat, tex.Format, tex.SRGB, tex.HasAlpha, tex.DFD.ColorModel, tex.DFD.TransferFunction, len(tex.DFD.Samples))
			}
			for i, ch := range tc.channels {
				s := tex.DFD.Samples[i]
				if s.ChannelType != ch || s.BitOffset != uint16(64*i) || s.BitLength != 63 {
					t.Fatalf("sample %d = %+v, want channel %d at bit %d", i, s, ch, 64*i)
				}
			}
			if tex.DFD.BytesPlane[0] != uint8(8*len(tc.channels)) {
				t.Fatalf("bytesPlane0 = %d", tex.DFD.BytesPlane[0])
			}

			dec, err := ktx2.DecodeRGBA(data, 0)
			if err != nil {
				t.Fatal(err)
			}
			for ch := range 2 {
				if ch < len(tc.channels) {
					if p := channelPSNR(src, dec, ch); !(p >= tc.minPSNR) {
						t.Fatalf("channel %d PSNR = %.2f dB, want >= %.0f", ch, p, tc.minPSNR)
					}
				} else if dec.Pix[ch] != 0 {
					t.Fatalf("missing channel %d decoded %d, want 0", ch, dec.Pix[ch])
				}
			}
			if dec.Pix[2] != 0 || dec.Pix[3] != 255 {
				t.Fatalf("blue/alpha = %d/%d, want 0/255", dec.Pix[2], dec.Pix[3])
			}
			if _, err := ktx2.DecodeRGBA(data, 5); err != nil {
				t.Fatalf("1x1 level: %v", err)
			}

			// Flat values decode exactly, including both ends of the range.
			for _, v := range []uint8{0, 1, 77, 128, 254, 255} {
				flat := solidNRGBA(4, 4, color.NRGBA{R: v, G: 255 - v, B: 9, A: 255})
				raw, err := ktx2.Encode(flat, ktx2.Options{Format: tc.format})
				if err != nil {
					t.Fatal(err)
				}
				got, err := ktx2.DecodeRGBA(raw, 0)
				if err != nil {
					t.Fatal(err)
				}
				c := got.NRGBAAt(2, 3)
				if c.R != v || (len(tc.channels) == 2 && c.G != 255-v) {
					t.Fatalf("flat %d/%d decoded %v", v, 255-v, c)
				}
			}

			// Transcoding into and out of the format goes through RGBA.
			rgba, err := ktx2.Encode(src, ktx2.Options{})
			if err != nil {
				t.Fatal(err)
			}
			rgbaTex, err := ktx2.Decode(rgba)
			if err != nil {
				t.Fatal(err)
			}
			lvls, err := rgbaTex.Transcode(tc.format)
			if err != nil {
				t.Fatal(err)
			}
			if lvls[0].Width != 32 || len(lvls[0].Data) != tc.format.LevelByteSize(32, 32) {
				t.Fatalf("transcoded %dx%d %d bytes", lvls[0].Width, lvls[0].Height, len(lvls[0].Data))
			}
			back, err := tex.Transcode(ktx2.FormatRGBA8)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(back[0].Data, dec.Pix) {
				t.Fatal("transcoding to RGBA8 differs from DecodeRGBA")
			}
		})
	}
}

package ktx2_test

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
)

// arrayLayers returns n distinct w x h layers with alpha, so every layer of an array decodes to something only it holds.
func arrayLayers(n, w, h int) []image.Image {
	layers := make([]image.Image, n)
	for i := range n {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				img.SetNRGBA(x, y, color.NRGBA{R: uint8(x*20 + i*70), G: uint8(y*30 + i*40), B: uint8((x + y) * 9 * (i + 1)), A: uint8(255 - (x+y+i)%3*60)})
			}
		}
		layers[i] = img
	}
	return layers
}

func decodeKTX2(t *testing.T, data []byte) *ktx2.Texture {
	t.Helper()
	tex, err := ktx2.Decode(data)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	return tex
}

// TestEncodeArrayMatchesSingleLayers checks that EncodeArray writes layerCount and, at every level, the image of each layer back to back as Encode writes that layer alone, so every layer decodes as the single texture would.
func TestEncodeArrayMatchesSingleLayers(t *testing.T) {
	layers := arrayLayers(3, 12, 8)
	for _, format := range []ktx2.Format{ktx2.FormatRGBA8, ktx2.FormatBC1, ktx2.FormatBC3, ktx2.FormatBC7, ktx2.FormatETC2, ktx2.FormatETC2RGBA, ktx2.FormatASTC4x4, ktx2.FormatUASTC} {
		for _, zlib := range []bool{false, true} {
			name := string(format)
			opts := ktx2.Options{Format: format, Mipmaps: true, SRGB: format == ktx2.FormatBC7}
			if zlib {
				name += "/zlib"
				opts.Supercompression = ktx2.SupercompressionZLIB
			}
			t.Run(name, func(t *testing.T) {
				data, err := ktx2.EncodeArray(layers, opts)
				if err != nil {
					t.Fatal(err)
				}
				arr := decodeKTX2(t, data)
				if arr.Header.LayerCount != 3 || arr.Layers != 3 || arr.LayerCount() != 3 {
					t.Fatalf("layerCount %d, Layers %d, LayerCount() %d; want 3", arr.Header.LayerCount, arr.Layers, arr.LayerCount())
				}
				singles := make([]*ktx2.Texture, len(layers))
				for i, img := range layers {
					one, err := ktx2.Encode(img, opts)
					if err != nil {
						t.Fatal(err)
					}
					singles[i] = decodeKTX2(t, one)
					if singles[i].Layers != 0 || singles[i].LayerCount() != 1 {
						t.Fatalf("single texture has Layers %d, LayerCount() %d; want 0 and 1", singles[i].Layers, singles[i].LayerCount())
					}
				}
				if len(arr.Levels) != len(singles[0].Levels) {
					t.Fatalf("array has %d levels, a layer alone %d", len(arr.Levels), len(singles[0].Levels))
				}
				for lvl := range arr.Levels {
					var want []byte
					for _, s := range singles {
						want = append(want, s.Levels[lvl].Data...)
					}
					if !bytes.Equal(arr.Levels[lvl].Data, want) {
						t.Fatalf("level %d holds %d bytes that are not the layers' own %d bytes back to back", lvl, len(arr.Levels[lvl].Data), len(want))
					}
					for i, s := range singles {
						got, err := arr.DecodeLayerRGBA(lvl, i)
						if err != nil {
							t.Fatalf("DecodeLayerRGBA(%d, %d): %v", lvl, i, err)
						}
						wantImg, err := s.DecodeLevelRGBA(lvl)
						if err != nil {
							t.Fatal(err)
						}
						if !bytes.Equal(got.Pix, wantImg.Pix) {
							t.Fatalf("level %d layer %d decodes differently from the layer encoded alone", lvl, i)
						}
					}
				}
			})
		}
	}
}

// TestEncodeArrayRGBA8IsBitExact holds the issue's acceptance: a 4-layer RGBA8 array written by EncodeArray loads back with every layer bit-exact.
func TestEncodeArrayRGBA8IsBitExact(t *testing.T) {
	layers := arrayLayers(4, 7, 5)
	data, err := ktx2.EncodeArray(layers, ktx2.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := ktx2.Validate(data); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	tex := decodeKTX2(t, data)
	for i, img := range layers {
		got, err := tex.DecodeLayerRGBA(0, i)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got.Pix, ktx2.ToNRGBA(img).Pix) {
			t.Errorf("layer %d is not bit-exact", i)
		}
	}
	base, err := tex.DecodeLevelRGBA(0)
	if err != nil || !bytes.Equal(base.Pix, ktx2.ToNRGBA(layers[0]).Pix) {
		t.Errorf("DecodeLevelRGBA(0) is not layer 0 (err %v)", err)
	}
	if _, err := ktx2.DecodeRGBA(data, 0); err != nil {
		t.Errorf("DecodeRGBA: %v", err)
	}
	for _, layer := range []int{-1, 4} {
		if _, err := tex.DecodeLayerRGBA(0, layer); err == nil {
			t.Errorf("DecodeLayerRGBA(0, %d) succeeded", layer)
		}
	}
}

func TestEncodeArrayRefuses(t *testing.T) {
	for name, layers := range map[string][]image.Image{
		"no layers":      nil,
		"nil layer":      {image.NewNRGBA(image.Rect(0, 0, 4, 4)), nil},
		"different size": {image.NewNRGBA(image.Rect(0, 0, 4, 4)), image.NewNRGBA(image.Rect(0, 0, 4, 8))},
		"too many":       make([]image.Image, 2049),
	} {
		if _, err := ktx2.EncodeArray(layers, ktx2.Options{}); err == nil {
			t.Errorf("%s: EncodeArray succeeded", name)
		}
	}
}

// TestTranscodeArrayMatchesSingleLayers checks that Transcode, TranscodeLevel and the stepped Transcoder convert every layer of a UASTC array as they convert each layer alone, through the direct block transcoders and through decoding.
func TestTranscodeArrayMatchesSingleLayers(t *testing.T) {
	layers := arrayLayers(3, 16, 12)
	opts := ktx2.Options{Format: ktx2.FormatUASTC, Mipmaps: true}
	data, err := ktx2.EncodeArray(layers, opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []ktx2.Format{ktx2.FormatBC7, ktx2.FormatBC1, ktx2.FormatBC3, ktx2.FormatETC2, ktx2.FormatETC2RGBA, ktx2.FormatASTC4x4, ktx2.FormatRGBA8, ktx2.FormatUASTC} {
		t.Run(string(target), func(t *testing.T) {
			arr := decodeKTX2(t, data)
			got, err := arr.Transcode(target)
			if err != nil {
				t.Fatal(err)
			}
			want := make([][]byte, len(got))
			for _, img := range layers {
				one, err := ktx2.Encode(img, opts)
				if err != nil {
					t.Fatal(err)
				}
				levels, err := decodeKTX2(t, one).Transcode(target)
				if err != nil {
					t.Fatal(err)
				}
				for lvl, l := range levels {
					want[lvl] = append(want[lvl], l.Data...)
				}
			}
			tr, err := decodeKTX2(t, data).NewTranscoder(target)
			if err != nil {
				t.Fatal(err)
			}
			for !tr.Step(time.Nanosecond) {
			}
			stepped, err := tr.Levels()
			if err != nil {
				t.Fatal(err)
			}
			for lvl := range got {
				if !bytes.Equal(got[lvl].Data, want[lvl]) {
					t.Fatalf("Transcode level %d differs from the layers transcoded alone", lvl)
				}
				if !bytes.Equal(stepped[lvl].Data, want[lvl]) {
					t.Fatalf("Transcoder level %d differs from the layers transcoded alone", lvl)
				}
			}
		})
	}
}

func readArrayFixture(t *testing.T, name string) *ktx2.Texture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "ref", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := ktx2.Validate(data); err != nil {
		t.Fatalf("Validate %s: %v", name, err)
	}
	tex := decodeKTX2(t, data)
	if tex.Layers != 4 || len(tex.Levels) != 5 || tex.Width != 16 || tex.Height != 16 {
		t.Fatalf("%s: %d layers, %d levels, %dx%d; want 4 layers of 5 levels at 16x16", name, tex.Layers, len(tex.Levels), tex.Width, tex.Height)
	}
	return tex
}

// arrayLayerPNG returns the source image of layer of the ktx create fixtures, made opaque when opaque is set, as the UASTC fixture was made.
func arrayLayerPNG(t *testing.T, layer int, opaque bool) *image.NRGBA {
	t.Helper()
	img := loadRefPNG(t, "array_layer"+itoa(layer)+".png")
	if opaque {
		for i := 3; i < len(img.Pix); i += 4 {
			img.Pix[i] = 255
		}
	}
	return img
}

// TestKTXCreateArrays loads the texture arrays `ktx create --layers 4` writes, uncompressed, Zstandard-supercompressed, UASTC and BasisLZ/ETC1S, and checks each layer against the image it was made from, at the base level and, for the ordering of levels and layers, at level 1.
func TestKTXCreateArrays(t *testing.T) {
	for _, tc := range []struct {
		name   string
		opaque bool
		tol    int
	}{
		{"array_rgba8_layers4.ktx2", false, 0},
		{"array_rgba8_zstd_layers4.ktx2", false, 0},
		{"array_uastc_layers4.ktx2", true, 8},
		{"array_etc1s_alpha_layers4.ktx2", false, 12},
	} {
		t.Run(strings.TrimSuffix(tc.name, ".ktx2"), func(t *testing.T) {
			tex := readArrayFixture(t, tc.name)
			wants := make([]*image.NRGBA, 4)
			for layer := range wants {
				wants[layer] = arrayLayerPNG(t, layer, tc.opaque)
			}
			for layer, want := range wants {
				got, err := tex.DecodeLayerRGBA(0, layer)
				if err != nil {
					t.Fatalf("layer %d: %v", layer, err)
				}
				assertImagesMatch(t, got, want, tc.tol)

				// ktx create filters mipmaps with a Lanczos kernel, which rings across the edges of the layers' quadrants, so level 1 is only checked to show, at each quadrant's middle, the color of this layer rather than of another.
				mip, err := tex.DecodeLayerRGBA(1, layer)
				if err != nil {
					t.Fatalf("layer %d level 1: %v", layer, err)
				}
				for _, p := range []image.Point{{2, 2}, {5, 2}, {2, 5}, {5, 5}} {
					g := mip.NRGBAAt(p.X, p.Y)
					closest := -1
					for other, w := range wants {
						if closest < 0 || nrgbaDist(g, w.NRGBAAt(p.X*2, p.Y*2)) < nrgbaDist(g, wants[closest].NRGBAAt(p.X*2, p.Y*2)) {
							closest = other
						}
					}
					if closest != layer {
						t.Errorf("layer %d level 1 pixel %v = %v is the color of layer %d", layer, p, g, closest)
					}
				}
			}
		})
	}
}

func nrgbaDist(a, b color.NRGBA) int {
	return absInt(int(a.R)-int(b.R)) + absInt(int(a.G)-int(b.G)) + absInt(int(a.B)-int(b.B)) + absInt(int(a.A)-int(b.A))
}

// TestKTXCreateArraysTranscode transcodes the Basis Universal arrays `ktx create` writes to every direct block target and checks each layer of the result.
func TestKTXCreateArraysTranscode(t *testing.T) {
	for _, tc := range []struct {
		name   string
		opaque bool
		tol    int
	}{
		{"array_uastc_layers4.ktx2", true, 12},
		{"array_etc1s_alpha_layers4.ktx2", false, 16},
	} {
		for _, target := range []ktx2.Format{ktx2.FormatBC7, ktx2.FormatBC3, ktx2.FormatETC2RGBA, ktx2.FormatASTC4x4} {
			t.Run(strings.TrimSuffix(tc.name, ".ktx2")+"/"+string(target), func(t *testing.T) {
				tex := readArrayFixture(t, tc.name)
				levels, err := tex.Transcode(target)
				if err != nil {
					t.Fatal(err)
				}
				out := &ktx2.Texture{Format: target, SRGB: tex.SRGB, Width: tex.Width, Height: tex.Height, Layers: tex.Layers, Levels: levels}
				for layer := range 4 {
					got, err := out.DecodeLayerRGBA(0, layer)
					if err != nil {
						t.Fatalf("layer %d: %v", layer, err)
					}
					assertImagesMatch(t, got, arrayLayerPNG(t, layer, tc.opaque), tc.tol)
				}
			})
		}
	}
}

func TestValidateRefusesBadArrays(t *testing.T) {
	data, err := ktx2.EncodeArray(arrayLayers(4, 4, 4), ktx2.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for name, layerCount := range map[string]uint32{"more layers than the levels hold": 5, "over the layer limit": 4096} {
		bad := bytes.Clone(data)
		binary.LittleEndian.PutUint32(bad[32:36], layerCount)
		if err := ktx2.Validate(bad); err == nil {
			t.Errorf("%s: Validate accepted layerCount %d", name, layerCount)
		}
		if _, err := ktx2.Decode(bad); err == nil {
			t.Errorf("%s: Decode accepted layerCount %d", name, layerCount)
		}
	}
}

// TestDecodeRefusesInflatedArray checks that the inflated-size limit counts every layer: 64 layers of a 4096x4096 BC1 level are 512 MiB, refused before anything is decompressed.
func TestDecodeRefusesInflatedArray(t *testing.T) {
	const w, layers = 4096, 64
	base, err := ktx2.EncodeArray(arrayLayers(layers, 4, 4), ktx2.Options{Format: ktx2.FormatBC1})
	if err != nil {
		t.Fatal(err)
	}
	size := ktx2.FormatBC1.LevelByteSize(w, w) * layers
	data := repackKTX2Supercompressed(t, base, ktx2.SupercompressionZstandard, [][]byte{zstdRLEFrame(size, 0)})
	binary.LittleEndian.PutUint32(data[20:24], w)
	binary.LittleEndian.PutUint32(data[24:28], w)
	binary.LittleEndian.PutUint64(data[ktx2.HeaderSize+16:ktx2.HeaderSize+24], uint64(size))
	if err := ktx2.Validate(data); err != nil {
		t.Fatalf("crafted file must be structurally valid: %v", err)
	}
	if n := allocatedBytes(func() { _, err = ktx2.Decode(data) }); n > 1<<20 {
		t.Errorf("Decode allocated %d bytes before refusing, want under 1 MiB", n)
	}
	if err == nil {
		t.Fatal("Decode accepted 64 layers inflating to 512 MiB")
	}
}

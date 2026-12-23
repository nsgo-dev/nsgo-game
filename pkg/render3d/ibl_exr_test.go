package render3d

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// exrTestRadiance is the panorama the EXR fixtures in testdata/exr hold, written by Blender with each codec from a 64x32 image whose top-left pixel is (0, 0) and with a bright 3x3 sun at (10, 5).
func exrTestRadiance(x, y int) [3]float64 {
	if math.Abs(float64(x-10)) <= 1 && math.Abs(float64(y-5)) <= 1 {
		return [3]float64{40, 36, 30}
	}
	return [3]float64{
		0.05 + float64(x)/63*2,
		0.02 + float64(y)/31*0.5,
		0.3 * (1 + math.Sin(float64(x)*0.4)*math.Cos(float64(y)*0.3)),
	}
}

func TestDecodeEXRFixtures(t *testing.T) {
	for _, name := range []string{"pano_none_half", "pano_rle_half", "pano_zips_half", "pano_zip_half", "pano_piz_half", "pano_zip_float", "pano_piz_float"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", "exr", name+".exr"))
			if err != nil {
				t.Fatal(err)
			}
			img, err := DecodeEXR(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("DecodeEXR: %v", err)
			}
			if img.Width != 64 || img.Height != 32 {
				t.Fatalf("size = %dx%d, want 64x32", img.Width, img.Height)
			}
			// Half-float keeps 11 significant bits; float is exact up to Blender's float32 storage.
			tol := 1.0 / 2048
			if strings.HasSuffix(name, "_float") {
				tol = 1e-6
			}
			for y := range 32 {
				for x := range 64 {
					want := exrTestRadiance(x, y)
					got := img.At(x, y)
					for c := range 3 {
						if d := math.Abs(float64(got[c]) - want[c]); !(d <= tol*math.Max(want[c], 1e-2)) {
							t.Fatalf("pixel (%d, %d) channel %d = %v, want %v", x, y, c, got[c], want[c])
						}
					}
				}
			}
			viaHDR, err := DecodeHDR(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("DecodeHDR on EXR: %v", err)
			}
			if viaHDR.At(10, 5) != img.At(10, 5) || viaHDR.At(63, 31) != img.At(63, 31) {
				t.Fatal("DecodeHDR and DecodeEXR disagree")
			}
		})
	}
}

func TestDecodeEXRRejectsUnsupportedFeatures(t *testing.T) {
	base, err := os.ReadFile(filepath.Join("testdata", "exr", "pano_zip_half.exr"))
	if err != nil {
		t.Fatal(err)
	}
	pxr24, err := os.ReadFile(filepath.Join("testdata", "exr", "pano_pxr24_half.exr"))
	if err != nil {
		t.Fatal(err)
	}
	withVersion := func(flags byte) []byte {
		b := bytes.Clone(base)
		b[5] |= flags
		return b
	}
	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		{"pxr24", pxr24, "compression PXR24 is not supported"},
		{"tiled", withVersion(0x02), "tiled"},
		{"deep", withVersion(0x08), "deep"},
		{"multipart", withVersion(0x10), "multi-part"},
		{"version", append([]byte{0x76, 0x2f, 0x31, 0x01, 3, 0, 0, 0}, base[8:]...), "version 3"},
		{"no magic", []byte("#?RADIANCE"), "magic"},
	} {
		_, err := DecodeEXR(bytes.NewReader(tc.data))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want mention of %q", tc.name, err, tc.want)
		}
	}
}

func TestDecodeEXRTruncatedAndCorruptFail(t *testing.T) {
	for _, name := range []string{"pano_rle_half", "pano_zip_half", "pano_piz_half", "pano_piz_float"} {
		data, err := os.ReadFile(filepath.Join("testdata", "exr", name+".exr"))
		if err != nil {
			t.Fatal(err)
		}
		for n := 0; n < len(data); n += 1 + n/16 {
			if _, err := DecodeEXR(bytes.NewReader(data[:n])); err == nil {
				t.Fatalf("%s truncated to %d of %d bytes decoded without error", name, n, len(data))
			}
		}
		// Flipping bytes in the compressed payload must fail or decode, never panic.
		for i := len(data) / 2; i < len(data); i += 97 {
			b := bytes.Clone(data)
			b[i] ^= 0x5a
			_, _ = DecodeEXR(bytes.NewReader(b))
		}
	}
}

func TestDecodeEXRHugeDeclaredSizeDoesNotAllocate(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "exr", "pano_zip_half.exr"))
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(data, []byte("dataWindow\x00box2i\x00"))
	if i < 0 {
		t.Fatal("fixture has no dataWindow")
	}
	v := i + len("dataWindow\x00box2i\x00") + 4
	huge := bytes.Clone(data)
	// (0, 0)-(16383, 8191): 128 Mi pixels exceeds the HDR pixel limit; smaller windows pass it but need more chunk offsets or more decoded bytes than the 4 KiB file can hold.
	for _, tc := range []struct {
		xMax, yMax uint32
		want       string
	}{{16383, 8191, "dimensions"}, {2047, 8191, "offset table"}, {8191, 63, "expansion ratio"}} {
		binary.LittleEndian.PutUint32(huge[v+8:], tc.xMax)
		binary.LittleEndian.PutUint32(huge[v+12:], tc.yMax)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := DecodeEXR(bytes.NewReader(huge))
		runtime.ReadMemStats(&after)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%dx%d: err = %v, want mention of %q", tc.xMax+1, tc.yMax+1, err, tc.want)
		}
		if grew := after.TotalAlloc - before.TotalAlloc; grew > 8<<20 {
			t.Errorf("%dx%d: allocated %d bytes before failing", tc.xMax+1, tc.yMax+1, grew)
		}
	}
}

func FuzzDecodeEXR(f *testing.F) {
	for _, name := range []string{"pano_rle_half", "pano_zips_half", "pano_piz_half"} {
		data, err := os.ReadFile(filepath.Join("testdata", "exr", name+".exr"))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		img, err := DecodeEXR(bytes.NewReader(data))
		if err != nil {
			return
		}
		if err := img.Validate(); err != nil {
			t.Fatalf("decoded image fails Validate: %v", err)
		}
	})
}

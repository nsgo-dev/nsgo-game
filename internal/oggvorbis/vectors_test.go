package oggvorbis

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// maxVectorError is the largest difference allowed between a decoded sample and libvorbis's 16-bit decode of it: the 16-bit rounding of the reference (half a step) plus a step and a half of difference between the two decoders, which comes from float32 rounding and, for floor 0, from libvorbis computing its curve through lookup-table approximations of cosine, square root and exponent.
const maxVectorError = 2.0 / 32768

// vectorDir returns the reference vector directory, skipping the test in a downloaded copy of the module, which leaves it out.
func vectorDir(t testing.TB) string {
	t.Helper()
	if _, err := os.Stat(filepath.Join("testdata", "go.mod")); err != nil {
		t.Skip("the reference vectors are not part of the published module")
	}
	return "testdata"
}

func readReference(t *testing.T, path string) []float32 {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ref := make([]float32, len(raw)/2)
	for i := range ref {
		ref[i] = float32(int16(binary.LittleEndian.Uint16(raw[2*i:]))) / 32768
	}
	return ref
}

// TestReferenceVectors decodes each test vector, encoded by libvorbis or FFmpeg at sample rates from 8 kHz to 96 kHz with one, two or six channels and short and long blocks, and compares it with libvorbisfile's decode sample by sample, length included.
func TestReferenceVectors(t *testing.T) {
	checkVectors(t, vectorDir(t), true)
}

// TestExternalVectors checks the .ogg files in the directory OGGVORBIS_VECTORS names, such as Xiph's test vectors (https://people.xiph.org/~xiphmont/test-vectors/vorbis/), against the libvorbis decode beside each as <name>.pcm, raw signed 16-bit little-endian interleaved samples. A file cut inside a page compares what decodes before the cut, as libvorbisfile returns it. The nightly workflow downloads Xiph's vectors and decodes them with libvorbis for it.
func TestExternalVectors(t *testing.T) {
	dir := os.Getenv("OGGVORBIS_VECTORS")
	if dir == "" {
		t.Skip("OGGVORBIS_VECTORS is not set")
	}
	checkVectors(t, dir, false)
}

func checkVectors(t *testing.T, dir string, wantBlockSizes bool) {
	oggs, err := filepath.Glob(filepath.Join(dir, "*.ogg"))
	if err != nil || len(oggs) == 0 {
		t.Fatalf("no vectors in %s: %v", dir, err)
	}
	blockSizes := map[int]bool{}
	for _, path := range oggs {
		name := strings.TrimSuffix(filepath.Base(path), ".ogg")
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			got, rate, ch, err := DecodeAll(bytes.NewReader(data))
			if err != nil && (err != io.ErrUnexpectedEOF || wantBlockSizes) {
				t.Fatalf("DecodeAll: %v", err)
			}
			ref := readReference(t, strings.TrimSuffix(path, ".ogg")+".pcm")
			if len(got) != len(ref) {
				t.Fatalf("decoded %d samples (%d frames of %d channels at %d Hz), libvorbis decodes %d", len(got), len(got)/ch, ch, rate, len(ref))
			}
			worst, at := 0.0, 0
			for i := range got {
				d := math.Abs(float64(got[i] - ref[i]))
				if math.IsNaN(d) {
					t.Fatalf("sample %d (frame %d) is NaN: got %v, libvorbis %v", i, i/ch, got[i], ref[i])
				}
				if d > worst {
					worst, at = d, i
				}
			}
			t.Logf("%d frames of %d channels at %d Hz, largest difference from libvorbis %.3g", len(got)/ch, ch, rate, worst)
			if !(worst <= maxVectorError) {
				t.Fatalf("sample %d (frame %d) differs from libvorbis by %.3g, more than %.3g", at, at/ch, worst, maxVectorError)
			}
			rd, err := NewReader(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			blockSizes[rd.dec.blocksize[0]] = true
			blockSizes[rd.dec.blocksize[1]] = true
		})
	}
	for _, want := range []int{256, 512, 1024, 2048} {
		if wantBlockSizes && !blockSizes[want] {
			t.Errorf("no vector uses %d-sample blocks; the vectors cover %v", want, blockSizes)
		}
	}
}

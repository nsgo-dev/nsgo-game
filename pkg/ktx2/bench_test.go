package ktx2_test

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
)

// uastc1024Budget returns the maximum acceptable average time for transcoding
// one 1024x1024 UASTC level to target, keeping >= 10x improvement over the old
// decode-and-encode path with headroom for CI runner variance.
func uastc1024Budget(target ktx2.Format) time.Duration {
	if runtime.GOARCH == "wasm" {
		switch target {
		case ktx2.FormatBC7:
			return 120 * time.Millisecond
		case ktx2.FormatASTC4x4:
			return 100 * time.Millisecond
		case ktx2.FormatBC3:
			return 120 * time.Millisecond
		case ktx2.FormatETC2, ktx2.FormatETC2RGBA:
			return 250 * time.Millisecond
		case ktx2.FormatRGBA8:
			return 180 * time.Millisecond
		default:
			return 250 * time.Millisecond
		}
	}
	switch target {
	case ktx2.FormatBC7:
		return 45 * time.Millisecond
	case ktx2.FormatASTC4x4:
		return 45 * time.Millisecond
	case ktx2.FormatBC3:
		return 45 * time.Millisecond
	case ktx2.FormatETC2, ktx2.FormatETC2RGBA:
		return 80 * time.Millisecond
	case ktx2.FormatRGBA8:
		return 60 * time.Millisecond
	default:
		return 80 * time.Millisecond
	}
}

// BenchmarkTranscodeUASTC measures what render3d.LoadKTX2 does when transcoding
// a UASTC level into a GPU block format or RGBA8, and enforces the per-1024x1024
// level budget on both native and js/wasm targets.
func BenchmarkTranscodeUASTC(b *testing.B) {
	for _, size := range []int{1024, 2048} {
		img := image.NewNRGBA(image.Rect(0, 0, size, size))
		for y := range size {
			for x := range size {
				i := img.PixOffset(x, y)
				img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = uint8(x), uint8(y), uint8(x^y), 255
			}
		}
		data, err := ktx2.Encode(img, ktx2.Options{Format: ktx2.FormatUASTC})
		if err != nil {
			b.Fatal(err)
		}
		tex, err := ktx2.Decode(data)
		if err != nil {
			b.Fatal(err)
		}
		for _, target := range []ktx2.Format{
			ktx2.FormatBC7,
			ktx2.FormatETC2,
			ktx2.FormatETC2RGBA,
			ktx2.FormatBC3,
			ktx2.FormatASTC4x4,
			ktx2.FormatRGBA8,
		} {
			b.Run(fmt.Sprintf("%s/%d", target, size), func(b *testing.B) {
				for b.Loop() {
					if _, err := tex.Transcode(target); err != nil {
						b.Fatal(err)
					}
				}
				if b.N > 0 {
					per := b.Elapsed() / time.Duration(b.N)
					b.ReportMetric(float64(per)/float64(time.Millisecond), "ms/op")
					if size == 1024 {
						if budget := uastc1024Budget(target); per > budget {
							b.Errorf("%s 1024x1024 took %v/op, over the %v budget (%s/%s)", target, per, budget, runtime.GOOS, runtime.GOARCH)
						}
					}
				}
			})
		}
	}
}

// BenchmarkTranscodeETC1S measures direct BasisLZ/ETC1S transcoding across block targets.
func BenchmarkTranscodeETC1S(b *testing.B) {
	raw, err := os.ReadFile(filepath.Join("testdata", "ref", "etc1s_alpha_srgb.ktx2"))
	if err != nil {
		b.Fatal(err)
	}
	tex, err := ktx2.Decode(raw)
	if err != nil {
		b.Fatal(err)
	}
	for _, target := range []ktx2.Format{
		ktx2.FormatETC2,
		ktx2.FormatETC2RGBA,
		ktx2.FormatBC1,
		ktx2.FormatBC3,
		ktx2.FormatBC7,
		ktx2.FormatASTC4x4,
		ktx2.FormatRGBA8,
	} {
		b.Run(string(target), func(b *testing.B) {
			for b.Loop() {
				if _, err := tex.Transcode(target); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

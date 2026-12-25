package audioconv_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/audioconv"
)

// TestAfconvertBitrateLimit checks the bitrate afconvert is asked for: the requested one, or the highest AAC allows for the sample rate and channel count when that is lower. More than two channels keep the requested one, which may be above the stereo limit.
func TestAfconvertBitrateLimit(t *testing.T) {
	for _, c := range []struct{ rate, channels, bitrate, want int }{
		{8000, 1, 0, 24},
		{8000, 2, 0, 48},
		{11025, 1, 0, 32},
		{12000, 2, 0, 64},
		{16000, 1, 0, 48},
		{16000, 2, 0, 96},
		{22050, 1, 0, 64},
		{22050, 1, 48, 48},
		{22050, 1, 192, 64},
		{22050, 2, 0, 128},
		{22050, 2, 192, 128},
		{24000, 1, 0, 64},
		{32000, 1, 0, 96},
		{32000, 2, 256, 192},
		{37800, 1, 0, 96},
		{44100, 1, 0, 128},
		{44100, 1, 320, 256},
		{44100, 2, 192, 192},
		{48000, 2, 512, 320},
		{96000, 2, 512, 320},
		{11000, 6, 0, 128},
		{44100, 6, 512, 512},
	} {
		t.Run(fmt.Sprintf("%d Hz %d ch %d kbps", c.rate, c.channels, c.bitrate), func(t *testing.T) {
			r := &fakeRunner{bins: map[string]string{"afconvert": "/usr/bin/afconvert"}}
			enc := &audioconv.Encoder{Runner: r, GOOS: "darwin"}
			dir := t.TempDir()
			buf, out := sineBuffer(c.rate, c.channels, 440, 0.5, 64), filepath.Join(dir, "out.m4a")
			asked := func() string {
				t.Helper()
				i := slices.Index(r.lastArg, "-b")
				if i < 0 || i+1 >= len(r.lastArg) {
					t.Fatalf("ran %v without a bitrate", r.lastArg)
				}
				return r.lastArg[i+1]
			}
			want := strconv.Itoa(c.want * 1000)
			if err := enc.ConvertBuffer(context.Background(), buf, out, audioconv.FormatAAC, audioconv.Options{Bitrate: c.bitrate}); err != nil {
				t.Fatal(err)
			}
			if got := asked(); got != want {
				t.Errorf("ConvertBuffer asked afconvert for %s bit/s, want %s", got, want)
			}
			in := filepath.Join(dir, "in.wav")
			if err := audioconv.WriteWAVFile(in, buf); err != nil {
				t.Fatal(err)
			}
			if err := enc.ConvertToAAC(context.Background(), in, out, c.bitrate); err != nil {
				t.Fatal(err)
			}
			if got := asked(); got != want {
				t.Errorf("ConvertToAAC asked afconvert for %s bit/s, want %s", got, want)
			}
		})
	}
}

// afconvertRunner runs real commands on a machine it presents as having no encoder but afconvert.
type afconvertRunner struct{}

func (afconvertRunner) LookPath(file string) (string, error) {
	if file != "afconvert" {
		return "", errors.New("not found")
	}
	return exec.LookPath(file)
}

func (afconvertRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

// TestAfconvertEncodesEveryRate has the real afconvert encode mono and stereo at the default bitrate and at one above every limit, for the rates AAC has and one it lacks.
func TestAfconvertEncodesEveryRate(t *testing.T) {
	enc := &audioconv.Encoder{Runner: afconvertRunner{}}
	if _, err := enc.Tool(context.Background(), audioconv.FormatAAC); err != nil {
		t.Skip(err)
	}
	for _, rate := range []int{8000, 11025, 12000, 16000, 22050, 24000, 32000, 37800, 44100, 48000, 96000} {
		for _, channels := range []int{1, 2} {
			for _, bitrate := range []int{0, 512} {
				out := filepath.Join(t.TempDir(), "out.m4a")
				if err := enc.ConvertBuffer(context.Background(), sineBuffer(rate, channels, 440, 0.5, rate/4), out, audioconv.FormatAAC, audioconv.Options{Bitrate: bitrate}); err != nil {
					t.Errorf("%d Hz, %d channels, bitrate %d: %v", rate, channels, bitrate, err)
					continue
				}
				if info, err := os.Stat(out); err != nil || info.Size() == 0 {
					t.Errorf("%d Hz, %d channels, bitrate %d: no output (%v)", rate, channels, bitrate, err)
				}
			}
		}
	}
}

package assetbuild_test

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetbuild"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/audioconv"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/manifest"
)

// alignmentSignal is the test sound of TestCompressedLoopsLandWhereAuthored as a function of time in seconds: a sum of sines at random frequencies from 100 Hz to 5 kHz with random phases. It is band-limited below the Nyquist frequency of every rate the test uses, so it can be evaluated at any of them, and broadband, so cross-correlating it with a decoding finds the decoder's offset to within a sample.
type alignmentSignal struct {
	freq, phase []float64
}

func newAlignmentSignal() alignmentSignal {
	r := rand.New(rand.NewPCG(5116, 1))
	var s alignmentSignal
	for range 64 {
		s.freq = append(s.freq, 100+r.Float64()*4900)
		s.phase = append(s.phase, r.Float64()*2*math.Pi)
	}
	return s
}

func (s alignmentSignal) at(t float64) float64 {
	var v float64
	for i, f := range s.freq {
		v += math.Sin(2*math.Pi*f*t + s.phase[i])
	}
	return 0.03 * v
}

// sampled returns frames frames of s at rate, the first at time 0.
func (s alignmentSignal) sampled(rate, frames int) []float64 {
	out := make([]float64, frames)
	for i := range out {
		out[i] = s.at(float64(i) / float64(rate))
	}
	return out
}

// lag returns by how many frames decoded, mono audio at rate, trails s around frame center, to a fraction of a frame: the offset of the window of decoded that best matches s, searched up to maxLag frames either way, refined by fitting a parabola through the correlation around its peak.
func (s alignmentSignal) lag(decoded []float64, rate, center, maxLag int) float64 {
	const window = 4096
	from := center - window/2
	ref := s.sampled(rate, center+window/2+maxLag)
	corr := func(d int) float64 {
		var c float64
		for n := from; n < from+window; n++ {
			if m := n - d; m >= 0 && n < len(decoded) {
				c += decoded[n] * ref[m]
			}
		}
		return c
	}
	best, bestC := 0, math.Inf(-1)
	for d := -maxLag; d <= maxLag; d++ {
		if c := corr(d); c > bestC {
			best, bestC = d, c
		}
	}
	l, r := corr(best-1), corr(best+1)
	if den := l - 2*bestC + r; den < 0 {
		return float64(best) + 0.5*(l-r)/den
	}
	return float64(best)
}

// alignmentDecoder decodes the file at path to mono samples and their rate.
type alignmentDecoder struct {
	name   string
	decode func(t *testing.T, path string) ([]float64, int)
	// aacOnly says the decoder does not trim the priming of an MP3 ffmpeg wrote.
	aacOnly bool
}

// alignmentDecoders returns the decoders on this machine that trim an encoder's priming and padding as the edit list of an .m4a and the LAME header of an MP3 record them: ffmpeg's, and on macOS Core Audio's through afconvert, the decoder behind AVFoundation, for AAC only. Core Audio reads the delay and padding of a LAME header only when its encoder string starts with "LAME", and ffmpeg writes "Lavc", so an MP3 ffmpeg wrote decodes there 576 frames late; that is for NSGo's Apple backend to trim, not for the manifest to offset.
func alignmentDecoders() []alignmentDecoder {
	var decoders []alignmentDecoder
	if ffmpeg, err := exec.LookPath("ffmpeg"); err == nil {
		decoders = append(decoders, alignmentDecoder{"ffmpeg", func(t *testing.T, path string) ([]float64, int) {
			t.Helper()
			out := filepath.Join(t.TempDir(), "decoded.wav")
			if msg, err := exec.Command(ffmpeg, "-v", "error", "-i", path, "-ac", "1", "-c:a", "pcm_f32le", out).CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg decode %s: %v\n%s", path, err, msg)
			}
			return readMono(t, out)
		}, false})
	}
	if runtime.GOOS == "darwin" {
		if afconvert, err := exec.LookPath("afconvert"); err == nil {
			decoders = append(decoders, alignmentDecoder{"afconvert", func(t *testing.T, path string) ([]float64, int) {
				t.Helper()
				out := filepath.Join(t.TempDir(), "decoded.wav")
				if msg, err := exec.Command(afconvert, "-f", "WAVE", "-d", "LEF32", "-c", "1", path, out).CombinedOutput(); err != nil {
					t.Fatalf("afconvert decode %s: %v\n%s", path, err, msg)
				}
				return readMono(t, out)
			}, true})
		}
	}
	return decoders
}

func readMono(t *testing.T, path string) ([]float64, int) {
	t.Helper()
	buf, err := audioconv.ReadWAVFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if buf.Channels != 1 {
		t.Fatalf("%s has %d channels, want 1", path, buf.Channels)
	}
	return buf.Samples, buf.SampleRate
}

// TestCompressedLoopsLandWhereAuthored converts a looping sound to AAC and MP3 with the encoder game assets runs, decodes the output as a player that trims the encoder's priming and padding does, and checks that the loop the manifest records lands within two samples of the audio authored there, at the loop start and at the loop end, with and without a change of rate (#5061). It needs ffmpeg, or on macOS afconvert for AAC, to encode, and skips without one; nightly installs ffmpeg.
func TestCompressedLoopsLandWhereAuthored(t *testing.T) {
	if testing.Short() {
		t.Skip("encodes and decodes real files")
	}
	decoders := alignmentDecoders()
	if len(decoders) == 0 {
		t.Skip("no decoder: install ffmpeg")
	}
	sig := newAlignmentSignal()
	cases := []struct {
		format, ext string
		srcRate     int
		rate        int // the audio target's rate; 0 keeps the source's
		bitrate     int // the audio target's bitrate in kbps; 0 for the default of 128, which afconvert refuses for mono AAC at 22050 Hz
	}{
		{"aac", "m4a", 44100, 0, 0},
		{"aac", "m4a", 44100, 48000, 0},
		{"aac", "m4a", 48000, 22050, 64},
		{"mp3", "mp3", 44100, 0, 0},
		{"mp3", "mp3", 44100, 48000, 0},
		{"mp3", "mp3", 48000, 22050, 64},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%s %d to %d", c.format, c.srcRate, cmp.Or(c.rate, c.srcRate)), func(t *testing.T) {
			if _, err := (&audioconv.Encoder{}).Tool(context.Background(), audioconv.Format(c.format)); err != nil {
				t.Skip(err)
			}
			// Two seconds, looping from a frame just past 0.5 s to one just past 1.5 s, off any codec frame boundary.
			frames, loop := 2*c.srcRate, audioconv.Loop{Start: c.srcRate/2 + 333, End: c.srcRate*3/2 + 777}
			root := t.TempDir()
			src := &audioconv.Buffer{SampleRate: c.srcRate, Channels: 1, Samples: sig.sampled(c.srcRate, frames)}
			var wav bytes.Buffer
			if err := audioconv.EncodeWAV(&wav, src); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(root, "sfx/theme.wav"), wav.Bytes())
			out := "assets/theme." + c.ext
			target := "    - in: sfx/theme.wav\n      out: " + out + "\n      format: " + c.format + "\n"
			if c.rate != 0 {
				target += fmt.Sprintf("      rate: %d\n", c.rate)
			}
			if c.bitrate != 0 {
				target += fmt.Sprintf("      bitrate: %d\n", c.bitrate)
			}
			writeFile(t, filepath.Join(root, "game.yaml"), []byte("version: 2\nname: Loop\nid: dev.example.loop\nappVersion: '1'\nwindow: {width: 320, height: 240}\nassets:\n  audio:\n"+target+"  manifest:\n    in: assets\n    out: gen/assets_gen.go\n"))
			writeFile(t, filepath.Join(root, "sfx/theme.wav.import.yaml"), fmt.Appendf(nil, "version: 1\naudio: {format: %s, loop: {start: %d, end: %d}}\n", c.format, loop.Start, loop.End))
			var recorded *manifest.Loop
			for _, target := range build(t, root, assetbuild.Builder{}).Targets {
				if target.ID == "audio "+out {
					recorded = target.Loop
				}
			}
			if recorded == nil {
				t.Fatal("the build recorded no loop")
			}
			gen, err := os.ReadFile(filepath.Join(root, "gen/assets_gen.go"))
			if err != nil {
				t.Fatal(err)
			}
			if call := fmt.Sprintf("SoundTheme, %d, %d)", int64(recorded.Start), int64(recorded.End)); !bytes.Contains(gen, []byte(call)) {
				t.Fatalf("the manifest does not register the reported loop %v:\n%s", *recorded, gen)
			}
			for _, d := range decoders {
				if d.aacOnly && c.format != "aac" {
					continue
				}
				t.Run(d.name, func(t *testing.T) {
					decoded, decRate := d.decode(t, filepath.Join(root, out))
					for _, p := range []struct {
						name       string
						authored   int
						recordedAt time.Duration
					}{{"start", loop.Start, recorded.Start}, {"end", loop.End, recorded.End}} {
						// Frame at of the decoding plays the source's audio from lag frames before it, so the loop misses the authored frame, placed on the decoding's time axis, by at - lag minus that place.
						at := p.recordedAt.Seconds() * float64(decRate)
						lag := sig.lag(decoded, decRate, int(math.Round(at)), 4096)
						miss := at - lag - float64(p.authored)/float64(c.srcRate)*float64(decRate)
						t.Logf("loop %s: recorded at frame %.2f of %d decoded at %d Hz; decoding trails the source by %.2f frames; the loop misses by %.2f frames", p.name, at, len(decoded), decRate, lag, miss)
						if math.Abs(miss) > 2 {
							t.Errorf("the loop %s lands %.2f frames from the audio authored there (decoding trails the source by %.2f frames)", p.name, miss, lag)
						}
					}
				})
			}
		})
	}
}

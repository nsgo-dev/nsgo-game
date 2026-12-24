package sound

import (
	"encoding/binary"
	"math"
	"math/cmplx"
	"math/rand/v2"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
)

func TestRealFFTMatchesDFTAndRoundTrips(t *testing.T) {
	const n = 32
	plan := newRealFFT(n)
	rng := rand.New(rand.NewPCG(1, 2))
	in := make([]float64, n)
	for i := range in {
		in[i] = rng.Float64()*2 - 1
	}
	spec := make([]complex128, n/2+1)
	scratch := make([]complex128, n/2)
	plan.forward(in, spec, scratch)
	for k := range spec {
		var want complex128
		for i, x := range in {
			want += complex(x, 0) * cmplx.Exp(complex(0, -2*math.Pi*float64(k*i)/n))
		}
		if !(cmplx.Abs(spec[k]-want) <= 1e-9) {
			t.Fatalf("bin %d = %v, want %v", k, spec[k], want)
		}
	}
	back := make([]float64, n)
	plan.inverse(spec, back, scratch)
	for i := range in {
		if !(math.Abs(back[i]-in[i]) <= 1e-12) {
			t.Fatalf("round trip sample %d = %v, want %v", i, back[i], in[i])
		}
	}
}

// directConvolution returns ir's taps, normalized as Convolution normalizes them, convolved with one channel of x and delayed by the partition latency.
func directConvolution(x, taps []float64) []float64 {
	y := make([]float64, len(x))
	for n := range y {
		var acc float64
		for k, h := range taps {
			if i := n - ConvolutionPartitionFrames - k; i >= 0 {
				acc += h * x[i]
			}
		}
		y[n] = acc
	}
	return y
}

func normalizedTaps(ir *ImpulseResponse) [][]float64 {
	taps := make([][]float64, ir.Channels)
	var energy float64
	for c := range taps {
		var e float64
		for f := range ir.Frames() {
			s := ir.Samples[f*ir.Channels+c]
			taps[c] = append(taps[c], s)
			e += s * s
		}
		energy = max(energy, e)
	}
	for _, ch := range taps {
		for i := range ch {
			ch[i] /= math.Sqrt(energy)
		}
	}
	return taps
}

func randomIR(seed uint64, channels, frames, rate int) *ImpulseResponse {
	rng := rand.New(rand.NewPCG(seed, seed+1))
	s := make([]float64, frames*channels)
	for i := range s {
		s[i] = rng.Float64()*2 - 1
	}
	return &ImpulseResponse{SampleRate: rate, Channels: channels, Samples: s}
}

func deinterleave(s []float32, channels, c int) []float64 {
	out := make([]float64, len(s)/channels)
	for i := range out {
		out[i] = float64(s[i*channels+c])
	}
	return out
}

func TestConvolutionMatchesDirectConvolution(t *testing.T) {
	cases := []struct {
		name               string
		irChannels, busChs int
	}{
		{"mono IR on stereo bus", 1, 2},
		{"stereo IR on stereo bus", 2, 2},
		{"stereo IR on mono bus", 2, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ir := randomIR(7, tc.irChannels, 900, 48000)
			taps := normalizedTaps(ir)
			if tc.busChs == 1 && tc.irChannels == 2 {
				for i := range taps[0] {
					taps[0][i] = 0.5 * (taps[0][i] + taps[1][i])
				}
				taps = taps[:1]
			}
			const frames = 3000
			x := make([]float32, frames*tc.busChs)
			rng := rand.New(rand.NewPCG(3, 4))
			for i := range x {
				x[i] = float32(rng.Float64() - 0.5)
			}
			inputs := make([][]float64, tc.busChs)
			for c := range inputs {
				inputs[c] = deinterleave(x, tc.busChs, c)
			}
			inst := Convolution(ir, 1).(StatefulBusEffect).Instance(48000, tc.busChs)
			// Irregular block sizes check that state carries across calls that split partitions.
			for off, step := 0, 0; off < frames; step++ {
				n := min(frames-off, []int{100, 333, 7, 512}[step%4])
				inst.Process(x[off*tc.busChs : (off+n)*tc.busChs])
				off += n
			}
			for c := range tc.busChs {
				want := directConvolution(inputs[c], taps[c%len(taps)])
				got := deinterleave(x, tc.busChs, c)
				for i := range want {
					if !(math.Abs(got[i]-want[i]) <= 1e-5) {
						t.Fatalf("channel %d frame %d = %v, want %v", c, i, got[i], want[i])
					}
				}
			}
		})
	}
}

func TestConvolutionSkipsSilenceAndResumesExactly(t *testing.T) {
	ir := randomIR(13, 2, 900, 48000)
	taps := normalizedTaps(ir)
	// Two bursts with a gap longer than the IR plus the latency, so the tail rings out and the instance idles before the second burst.
	const frames, burst, gapEnd = 6000, 700, 4100
	x := make([]float32, frames*2)
	rng := rand.New(rand.NewPCG(5, 6))
	for f := range frames {
		if f < burst || f >= gapEnd {
			x[2*f] = float32(rng.Float64() - 0.5)
			x[2*f+1] = float32(rng.Float64() - 0.5)
		}
	}
	inputs := [][]float64{deinterleave(x, 2, 0), deinterleave(x, 2, 1)}
	inst := Convolution(ir, 1).(StatefulBusEffect).Instance(48000, 2).(*convolutionInstance)
	idled := false
	for off, step := 0, 0; off < frames; step++ {
		n := min(frames-off, []int{100, 333, 7, 512}[step%4])
		inst.Process(x[off*2 : (off+n)*2])
		off += n
		idled = idled || inst.chans[0].silent > inst.parts
	}
	if !idled {
		t.Fatal("the instance never skipped the silent gap")
	}
	for c := range 2 {
		want := directConvolution(inputs[c], taps[c])
		got := deinterleave(x, 2, c)
		for i := range want {
			if !(math.Abs(got[i]-want[i]) <= 1e-5) {
				t.Fatalf("channel %d frame %d = %v, want %v", c, i, got[i], want[i])
			}
		}
	}
}

func TestConvolutionOfflineMatchesInstanceAndMixesWet(t *testing.T) {
	ir := randomIR(11, 1, 400, 48000)
	const frames = 2000
	samples := make([]float64, frames)
	for i := range samples {
		samples[i] = math.Sin(float64(i) * 0.05)
	}
	dry := append([]float64(nil), samples...)
	wetOnly := append([]float64(nil), samples...)
	Convolution(ir, 1).ProcessSamples(wetOnly, 48000, 1)
	ProcessSamples(samples, 48000, 1, Convolution(ir, 0.25))
	for i := range samples {
		want := 0.75*dry[i] + 0.25*wetOnly[i]
		if !(math.Abs(samples[i]-want) <= 1e-9) {
			t.Fatalf("sample %d = %v, want %v", i, samples[i], want)
		}
	}
	block := make([]float32, frames)
	for i := range block {
		block[i] = float32(dry[i])
	}
	Convolution(ir, 1).(StatefulBusEffect).Instance(48000, 1).Process(block)
	for i := range block {
		if !(math.Abs(float64(block[i])-wetOnly[i]) <= 1e-5) {
			t.Fatalf("instance sample %d = %v, offline %v", i, block[i], wetOnly[i])
		}
	}
}

func TestConvolutionInvalidImpulseResponseBypasses(t *testing.T) {
	for _, ir := range []*ImpulseResponse{
		nil,
		{SampleRate: 48000, Channels: 3, Samples: make([]float64, 9)},
		{SampleRate: 0, Channels: 1, Samples: []float64{1}},
		{SampleRate: 48000, Channels: 1},
		{SampleRate: 48000, Channels: 1, Samples: []float64{math.NaN()}},
	} {
		s := []float64{0.1, 0.2, 0.3, 0.4}
		Convolution(ir, 1).ProcessSamples(s, 48000, 1)
		if s[0] != 0.1 || s[3] != 0.4 {
			t.Fatalf("Convolution(%+v) changed samples to %v", ir, s)
		}
		if _, ok := Convolution(ir, 1).(StatefulBusEffect).Instance(48000, 2).(noopEffectInstance); !ok {
			t.Fatalf("Convolution(%+v).Instance is not a no-op", ir)
		}
	}
}

func TestConvolutionKeepsItsOwnCopyOfTheImpulseResponse(t *testing.T) {
	ir := &ImpulseResponse{SampleRate: 48000, Channels: 1, Samples: []float64{1}}
	fx := Convolution(ir, 1)
	ir.Samples[0] = 0
	block := make([]float32, 2*ConvolutionPartitionFrames)
	block[0] = 1
	fx.(StatefulBusEffect).Instance(48000, 1).Process(block)
	if block[ConvolutionPartitionFrames] != 1 {
		t.Fatalf("delayed impulse = %v, want 1 from the IR as given", block[ConvolutionPartitionFrames])
	}
}

// decayingIR returns a mono or stereo impulse response of a direct impulse followed by white noise whose energy falls 60 dB in rt60 seconds.
func decayingIR(seed uint64, channels, rate int, rt60, seconds float64) *ImpulseResponse {
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b9))
	frames := int(seconds * float64(rate))
	s := make([]float64, frames*channels)
	for f := range frames {
		env := math.Pow(10, -3*float64(f)/(rt60*float64(rate)))
		for c := range channels {
			s[f*channels+c] = 0.3 * env * (rng.Float64()*2 - 1)
		}
	}
	for c := range channels {
		s[c] = 1
	}
	return &ImpulseResponse{SampleRate: rate, Channels: channels, Samples: s}
}

// measureRT60 estimates a response's reverberation time in seconds from the slope of its Schroeder energy decay curve between -5 and -35 dB (T30).
func measureRT60(t *testing.T, x []float64, rate int) float64 {
	t.Helper()
	edc := make([]float64, len(x))
	var acc float64
	for i := len(x) - 1; i >= 0; i-- {
		acc += x[i] * x[i]
		edc[i] = acc
	}
	total := edc[0]
	var n, sx, sy, sxx, sxy float64
	for i, e := range edc {
		db := 10 * math.Log10(e/total)
		if db > -5 || db < -35 {
			continue
		}
		ts := float64(i) / float64(rate)
		n++
		sx += ts
		sy += db
		sxx += ts * ts
		sxy += ts * db
	}
	if !(n >= 2) {
		t.Fatal("energy decay curve does not span -5 to -35 dB")
	}
	slope := (n*sxy - sx*sy) / (n*sxx - sx*sx)
	return -60 / slope
}

func TestConvolutionImpulseDecaysWithTheImpulseResponsesRT60(t *testing.T) {
	cases := []struct {
		name     string
		irRate   int
		channels int
		rt60     float64
	}{
		{"mono IR at the mixer rate", 48000, 1, 1.2},
		{"stereo IR resampled from 44.1 kHz", 44100, 2, 0.8},
		{"stereo IR resampled from 96 kHz", 96000, 2, 0.5},
	}
	const mixRate = 48000
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ir := decayingIR(5, tc.channels, tc.irRate, tc.rt60, 1.6*tc.rt60)
			inst := Convolution(ir, 1).(StatefulBusEffect).Instance(mixRate, 2)
			frames := int(1.7*tc.rt60*mixRate) + 2*ConvolutionPartitionFrames
			block := make([]float32, frames*2)
			block[0], block[1] = 1, 1
			for off := 0; off < frames; off += 480 {
				end := min(frames, off+480)
				inst.Process(block[off*2 : end*2])
			}
			for c := range ir.Channels {
				irCh := make([]float64, ir.Frames())
				for f := range irCh {
					irCh[f] = ir.Samples[f*ir.Channels+c]
				}
				want := measureRT60(t, irCh, ir.SampleRate)
				got := measureRT60(t, deinterleave(block, 2, c), mixRate)
				if !(math.Abs(got-want)/want <= 0.03) {
					t.Fatalf("channel %d RT60 = %.4fs, want %.4fs within 3%%", c, got, want)
				}
				if !(math.Abs(want-tc.rt60)/tc.rt60 <= 0.1) {
					t.Fatalf("channel %d test IR RT60 = %.4fs, built for %.4fs", c, want, tc.rt60)
				}
			}
		})
	}
}

func TestResampleImpulseResponseKeepsAToneAndItsLength(t *testing.T) {
	const from, to, hz = 44100, 48000, 1000.0
	in := make([]float64, from)
	for i := range in {
		in[i] = math.Sin(2 * math.Pi * hz * float64(i) / from)
	}
	out := resampleImpulseResponse(in, 1, from, to)
	if len(out) != to {
		t.Fatalf("resampled %d frames, want %d", len(out), to)
	}
	for i := 1000; i < len(out)-1000; i++ {
		want := math.Sin(2 * math.Pi * hz * float64(i) / to)
		if !(math.Abs(out[i]-want) <= 2e-3) {
			t.Fatalf("frame %d = %v, want %v", i, out[i], want)
		}
	}
}

// testWAV encodes interleaved samples as a RIFF/WAVE file with the given fmt format tag, bit depth and, when extensible, a WAVE_FORMAT_EXTENSIBLE header naming format as its subformat.
func testWAV(format, bits, channels, rate int, extensible bool, samples []float64) []byte {
	bytesPer := bits / 8
	var data []byte
	for _, s := range samples {
		b := make([]byte, bytesPer)
		switch {
		case format == wavFormatFloat && bits == 32:
			binary.LittleEndian.PutUint32(b, math.Float32bits(float32(s)))
		case format == wavFormatFloat && bits == 64:
			binary.LittleEndian.PutUint64(b, math.Float64bits(s))
		case bits == 8:
			b[0] = byte(int(math.Round(s*127)) + 128)
		case bits == 16:
			binary.LittleEndian.PutUint16(b, uint16(int16(math.Round(s*32767))))
		case bits == 24:
			v := int32(math.Round(s * 8388607))
			b[0], b[1], b[2] = byte(v), byte(v>>8), byte(v>>16)
		default:
			binary.LittleEndian.PutUint32(b, uint32(int32(math.Round(s*2147483647))))
		}
		data = append(data, b...)
	}
	fmtChunk := make([]byte, 16)
	tag := format
	if extensible {
		fmtChunk = make([]byte, 40)
		tag = wavFormatExtensible
		binary.LittleEndian.PutUint16(fmtChunk[16:18], 22)
		binary.LittleEndian.PutUint16(fmtChunk[18:20], uint16(bits))
		binary.LittleEndian.PutUint16(fmtChunk[24:26], uint16(format))
	}
	binary.LittleEndian.PutUint16(fmtChunk[0:2], uint16(tag))
	binary.LittleEndian.PutUint16(fmtChunk[2:4], uint16(channels))
	binary.LittleEndian.PutUint32(fmtChunk[4:8], uint32(rate))
	binary.LittleEndian.PutUint32(fmtChunk[8:12], uint32(rate*channels*bytesPer))
	binary.LittleEndian.PutUint16(fmtChunk[12:14], uint16(channels*bytesPer))
	binary.LittleEndian.PutUint16(fmtChunk[14:16], uint16(bits))
	out := []byte("RIFF\x00\x00\x00\x00WAVE")
	chunk := func(id string, body []byte) {
		h := make([]byte, 8)
		copy(h, id)
		binary.LittleEndian.PutUint32(h[4:], uint32(len(body)))
		out = append(out, h...)
		out = append(out, body...)
		if len(body)%2 == 1 {
			out = append(out, 0)
		}
	}
	chunk("fmt ", fmtChunk)
	chunk("LIST", []byte("INFOxyz"))
	chunk("data", data)
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	return out
}

func TestDecodeImpulseResponseFormats(t *testing.T) {
	samples := []float64{0.5, -0.25, 0.125, -1, 0, 0.75}
	cases := []struct {
		name       string
		format     int
		bits       int
		extensible bool
		tol        float64
	}{
		{"8-bit PCM", wavFormatPCM, 8, false, 1.0 / 64},
		{"16-bit PCM", wavFormatPCM, 16, false, 1e-4},
		{"24-bit PCM", wavFormatPCM, 24, false, 1e-6},
		{"24-bit extensible PCM", wavFormatPCM, 24, true, 1e-6},
		{"32-bit PCM", wavFormatPCM, 32, false, 1e-8},
		{"32-bit float", wavFormatFloat, 32, false, 1e-7},
		{"64-bit extensible float", wavFormatFloat, 64, true, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ir, err := DecodeImpulseResponse(testWAV(tc.format, tc.bits, 2, 44100, tc.extensible, samples))
			if err != nil {
				t.Fatalf("DecodeImpulseResponse: %v", err)
			}
			if ir.SampleRate != 44100 || ir.Channels != 2 || ir.Frames() != 3 {
				t.Fatalf("decoded %d Hz, %d channels, %d frames; want 44100 Hz, 2 channels, 3 frames", ir.SampleRate, ir.Channels, ir.Frames())
			}
			for i, want := range samples {
				if !(math.Abs(ir.Samples[i]-want) <= tc.tol) {
					t.Fatalf("sample %d = %v, want %v", i, ir.Samples[i], want)
				}
			}
		})
	}
}

func TestDecodeImpulseResponseRefusesBadFiles(t *testing.T) {
	long := make([]float64, int(MaxImpulseResponseDuration.Seconds()*8000)+1)
	noData := testWAV(wavFormatPCM, 16, 1, 8000, false, nil)
	noData = noData[:len(noData)-8] // drop the empty data chunk header
	cases := []struct {
		name, want string
		wav        []byte
	}{
		{"not a WAV", "not a RIFF/WAVE file", []byte("OggS")},
		{"three channels", "3 channels", testWAV(wavFormatPCM, 16, 3, 8000, false, make([]float64, 3))},
		{"12-bit", "unsupported sample format", testWAV(wavFormatPCM, 12, 1, 8000, false, nil)},
		{"16-bit float", "unsupported sample format", testWAV(wavFormatFloat, 16, 1, 8000, false, make([]float64, 2))},
		{"no frames", "no sample frames", testWAV(wavFormatPCM, 16, 1, 8000, false, nil)},
		{"no data chunk", "missing data chunk", noData},
		{"too long", "longer than", testWAV(wavFormatPCM, 16, 1, 8000, false, long)},
		{"NaN", "not finite", testWAV(wavFormatFloat, 32, 1, 8000, false, []float64{0, math.NaN()})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeImpulseResponse(tc.wav)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("DecodeImpulseResponse error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

func TestLoadImpulseResponseNamesTheFile(t *testing.T) {
	fsys := fstest.MapFS{
		"rooms/hall.ir.wav": {Data: testWAV(wavFormatPCM, 24, 1, 48000, false, []float64{1, 0.5})},
		"rooms/bad.ir.wav":  {Data: []byte("nope")},
	}
	ir, err := LoadImpulseResponse(fsys, "rooms/hall.ir.wav")
	if err != nil || ir.Frames() != 2 {
		t.Fatalf("LoadImpulseResponse = %+v, %v; want 2 frames", ir, err)
	}
	if _, err := LoadImpulseResponse(fsys, "rooms/missing.ir.wav"); err == nil || !strings.Contains(err.Error(), "rooms/missing.ir.wav") {
		t.Fatalf("missing file error = %v, want it to name the file", err)
	}
	if _, err := LoadImpulseResponse(fsys, "rooms/bad.ir.wav"); err == nil || !strings.Contains(err.Error(), "rooms/bad.ir.wav") {
		t.Fatalf("bad file error = %v, want it to name the file", err)
	}
}

// maxSecondDifference returns the largest |y[n+1] - 2y[n] + y[n-1]| of one channel of interleaved y between frames from and to. A pure tone at f Hz has at most (2πf/rate)² times its amplitude, while a click (a step or a corner in the waveform) shows as a spike.
func maxSecondDifference(y []float32, channels, c, from, to int) float64 {
	var peak float64
	for f := max(from, 1); f < to-1; f++ {
		d := float64(y[(f+1)*channels+c]) - 2*float64(y[f*channels+c]) + float64(y[(f-1)*channels+c])
		peak = max(peak, math.Abs(d))
	}
	return peak
}

func TestConvolutionZonesCrossfadeWithoutClicks(t *testing.T) {
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()
	const rate = 48000
	m, err := NewRealtimeMixer(root, "convolution_zones", SoftwareOutputOptions{
		SampleRate: rate,
		Channels:   2,
		OpenOutput: func(_ *core.Scope, _ audio.OutputConfig) (PCMOutput, error) {
			return noopInternalPCMOutput{}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewRealtimeMixer: %v", err)
	}
	m.SetGroupEffects("hall", Convolution(decayingIR(21, 2, rate, 0.4, 0.5), 1))
	m.SetGroupEffects("cave", Convolution(decayingIR(22, 1, 44100, 0.25, 0.3), 1))

	// A 110 Hz tone loops seamlessly over one second, so every room's steady output is a pure tone.
	tone := make([]float64, rate*2)
	for f := range rate {
		v := 0.3 * math.Sin(2*math.Pi*110*float64(f)/rate)
		tone[2*f], tone[2*f+1] = v, v
	}
	fx := m.PCMEffect(PCM{Samples: tone, SampleRate: rate, Channels: 2}, "world", 0)
	if !fx.Play(audio.Voice{Loop: true, Volume: 1}) {
		t.Fatal("Play failed")
	}
	m.SetZones("world",
		Zone{Name: "hall", Shape: BoxZoneFromCenterSize(V3(0, 0, 0), V3(10, 10, 10)), SendBus: "hall", ReverbSend: 0.8, Fade: 300 * time.Millisecond},
		Zone{Name: "cave", Shape: BoxZoneFromCenterSize(V3(20, 0, 0), V3(10, 10, 10)), SendBus: "cave", ReverbSend: 0.8, Fade: 300 * time.Millisecond},
	)

	const gameFrame = rate / 60
	var out []float32
	buf := make([]float32, gameFrame*2)
	step := func(pos Vec3, seconds float64) {
		for range int(seconds * 60) {
			m.StepZones3D(pos, time.Second/60)
			if n := m.RenderSoftware(buf); n != gameFrame {
				t.Fatalf("RenderSoftware rendered %d frames, want %d", n, gameFrame)
			}
			out = append(out, buf...)
		}
	}
	step(V3(0, 0, 0), 1.5)  // into the hall
	step(V3(20, 0, 0), 1.5) // across to the cave
	if got := m.BusSend("world", "hall"); got != 0 {
		t.Fatalf("hall send after leaving = %v, want 0", got)
	}

	sec := func(s float64) int { return int(s * rate) }
	for c := range 2 {
		steadyHall := maxSecondDifference(out, 2, c, sec(0.9), sec(1.5))
		steadyCave := maxSecondDifference(out, 2, c, sec(2.4), sec(3.0))
		crossfade := maxSecondDifference(out, 2, c, sec(1.5), sec(2.4))
		if steadyHall == 0 || steadyCave == 0 {
			t.Fatalf("channel %d is silent in a room", c)
		}
		// Negated so a NaN, which max propagates, fails the check instead of passing it.
		if limit := 2 * max(steadyHall, steadyCave); !(crossfade <= limit) {
			t.Fatalf("channel %d crossfade peak second difference %.3g exceeds %.3g (hall %.3g, cave %.3g): the send stepped and clicked", c, crossfade, limit, steadyHall, steadyCave)
		}
	}
}

func BenchmarkConvolutionBlock(b *testing.B) {
	const rate = 48000
	ir := decayingIR(9, 2, rate, 1.3, 2)
	inst := Convolution(ir, 0.5).(StatefulBusEffect).Instance(rate, 2)
	block := make([]float32, ConvolutionPartitionFrames*2)
	rng := rand.New(rand.NewPCG(1, 1))
	for i := range block {
		block[i] = float32(rng.Float64() - 0.5)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		inst.Process(block)
	}
	perBlock := b.Elapsed().Seconds() / float64(b.N)
	b.ReportMetric(perBlock*1e6, "µs/block")
	b.ReportMetric(100*perBlock/(float64(ConvolutionPartitionFrames)/rate), "%realtime")
}

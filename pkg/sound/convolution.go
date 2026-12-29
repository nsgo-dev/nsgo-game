package sound

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"sync"
	"time"
)

// MaxImpulseResponseDuration is the longest impulse response Convolution uses: DecodeImpulseResponse refuses a longer file, and Convolution ignores what an in-memory ImpulseResponse holds past it.
const MaxImpulseResponseDuration = 10 * time.Second

// ConvolutionPartitionFrames is the partition length of Convolution's uniformly partitioned FFT convolution: the wet signal lags the dry one by this many frames (5.3 ms at 48 kHz), and every block of this many frames costs one forward and one inverse FFT plus one complex multiply-add per partition and bin.
const ConvolutionPartitionFrames = 256

// ImpulseResponse is a recorded or baked room response that Convolution reverberates a bus with: interleaved samples normalized to [-1, 1] at SampleRate, mono or stereo.
type ImpulseResponse struct {
	// SampleRate is the impulse response's frame rate in hertz; Convolution resamples it to the mixer's rate.
	SampleRate int
	// Channels is 1 for a mono impulse response or 2 for stereo.
	Channels int
	// Samples holds Frames() * Channels interleaved samples.
	Samples []float64
}

// Frames returns the number of frames in ir.
func (ir *ImpulseResponse) Frames() int {
	if ir == nil || ir.Channels <= 0 {
		return 0
	}
	return len(ir.Samples) / ir.Channels
}

// Duration returns how long ir lasts.
func (ir *ImpulseResponse) Duration() time.Duration {
	if ir == nil || ir.SampleRate <= 0 {
		return 0
	}
	return time.Duration(float64(ir.Frames()) / float64(ir.SampleRate) * float64(time.Second))
}

// Validate reports whether ir is a mono or stereo impulse response with a positive sample rate, whole frames, at least one frame and only finite samples.
func (ir *ImpulseResponse) Validate() error {
	switch {
	case ir == nil:
		return errors.New("sound: nil impulse response")
	case ir.SampleRate <= 0:
		return fmt.Errorf("sound: impulse response sample rate %d must be positive", ir.SampleRate)
	case ir.Channels != 1 && ir.Channels != 2:
		return fmt.Errorf("sound: impulse response has %d channels, want 1 or 2", ir.Channels)
	case len(ir.Samples)%ir.Channels != 0:
		return fmt.Errorf("sound: impulse response sample count %d is not a multiple of its %d channels", len(ir.Samples), ir.Channels)
	case len(ir.Samples) == 0:
		return errors.New("sound: impulse response has no samples")
	}
	for i, s := range ir.Samples {
		if !finite(s) {
			return fmt.Errorf("sound: impulse response sample %d is not finite", i)
		}
	}
	return nil
}

// LoadImpulseResponse reads the WAV file at name in fsys and decodes it with DecodeImpulseResponse.
func LoadImpulseResponse(fsys fs.FS, name string) (*ImpulseResponse, error) {
	if fsys == nil {
		return nil, fmt.Errorf("sound: no file system to load impulse response %q from", name)
	}
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, fmt.Errorf("sound: impulse response: %w", err)
	}
	ir, err := DecodeImpulseResponse(data)
	if err != nil {
		return nil, fmt.Errorf("sound: impulse response %s: %w", name, err)
	}
	return ir, nil
}

const (
	wavFormatPCM        = 1
	wavFormatFloat      = 3
	wavFormatExtensible = 0xFFFE
)

// DecodeImpulseResponse decodes a mono or stereo RIFF/WAVE impulse response: 8-, 16-, 24- or 32-bit integer PCM, or 32- or 64-bit float, in a plain or WAVE_FORMAT_EXTENSIBLE fmt chunk. It refuses a file longer than MaxImpulseResponseDuration or holding a non-finite sample.
func DecodeImpulseResponse(wav []byte) (*ImpulseResponse, error) {
	if len(wav) < 12 || string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return nil, errors.New("not a RIFF/WAVE file")
	}
	var (
		format, bitsPerSample, blockAlign int
		channels, sampleRate              int
		hasFmt                            bool
		data                              []byte
		hasData                           bool
	)
	for offset := 12; offset+8 <= len(wav); {
		id := string(wav[offset : offset+4])
		size := int(binary.LittleEndian.Uint32(wav[offset+4 : offset+8]))
		start := offset + 8
		if size < 0 || size > len(wav)-start {
			return nil, fmt.Errorf("truncated %q chunk", id)
		}
		chunk := wav[start : start+size]
		switch id {
		case "fmt ":
			if size < 16 {
				return nil, errors.New("fmt chunk too short")
			}
			format = int(binary.LittleEndian.Uint16(chunk[0:2]))
			channels = int(binary.LittleEndian.Uint16(chunk[2:4]))
			sampleRate = int(binary.LittleEndian.Uint32(chunk[4:8]))
			blockAlign = int(binary.LittleEndian.Uint16(chunk[12:14]))
			bitsPerSample = int(binary.LittleEndian.Uint16(chunk[14:16]))
			if format == wavFormatExtensible {
				if size < 40 {
					return nil, errors.New("extensible fmt chunk too short")
				}
				format = int(binary.LittleEndian.Uint16(chunk[24:26]))
			}
			hasFmt = true
		case "data":
			data = chunk
			hasData = true
		}
		offset = start + size + size&1
	}
	if !hasFmt {
		return nil, errors.New("missing fmt chunk")
	}
	if !hasData {
		return nil, errors.New("missing data chunk")
	}
	if channels != 1 && channels != 2 {
		return nil, fmt.Errorf("%d channels, want 1 or 2", channels)
	}
	if sampleRate <= 0 {
		return nil, fmt.Errorf("sample rate %d must be positive", sampleRate)
	}
	bytesPerSample := bitsPerSample / 8
	switch {
	case format == wavFormatPCM && (bitsPerSample == 8 || bitsPerSample == 16 || bitsPerSample == 24 || bitsPerSample == 32):
	case format == wavFormatFloat && (bitsPerSample == 32 || bitsPerSample == 64):
	default:
		return nil, fmt.Errorf("unsupported sample format %d with %d bits; want 8-, 16-, 24- or 32-bit PCM or 32- or 64-bit float", format, bitsPerSample)
	}
	if blockAlign != bytesPerSample*channels {
		return nil, fmt.Errorf("block align %d does not match %d channels of %d bits", blockAlign, channels, bitsPerSample)
	}
	frames := len(data) / blockAlign
	if maxFrames := int(MaxImpulseResponseDuration.Seconds() * float64(sampleRate)); frames > maxFrames {
		return nil, fmt.Errorf("lasts %v, longer than the %v a convolution uses", time.Duration(float64(frames)/float64(sampleRate)*float64(time.Second)), MaxImpulseResponseDuration)
	}
	if frames == 0 {
		return nil, errors.New("has no sample frames")
	}
	samples := make([]float64, frames*channels)
	for i := range samples {
		b := data[i*bytesPerSample : (i+1)*bytesPerSample]
		var v float64
		switch {
		case format == wavFormatFloat && bitsPerSample == 32:
			v = float64(math.Float32frombits(binary.LittleEndian.Uint32(b)))
		case format == wavFormatFloat:
			v = math.Float64frombits(binary.LittleEndian.Uint64(b))
		case bitsPerSample == 8:
			v = (float64(b[0]) - 128) / 128
		case bitsPerSample == 16:
			v = float64(int16(binary.LittleEndian.Uint16(b))) / (1 << 15)
		case bitsPerSample == 24:
			u := int32(b[0]) | int32(b[1])<<8 | int32(b[2])<<16
			v = float64(u<<8>>8) / (1 << 23)
		default:
			v = float64(int32(binary.LittleEndian.Uint32(b))) / (1 << 31)
		}
		if !finite(v) {
			return nil, fmt.Errorf("sample %d is not finite", i)
		}
		samples[i] = v
	}
	return &ImpulseResponse{SampleRate: sampleRate, Channels: channels, Samples: samples}, nil
}

// Convolution returns a convolution reverb that gives a bus the room of ir: every channel is convolved with the impulse response through uniformly partitioned FFT convolution, so its cost per block is bounded whatever the IR's length.
//
// The wet signal mixes with the dry one at wet, clamped to [0, 1], and lags it by ConvolutionPartitionFrames. A mono IR reverberates every channel alike; a stereo IR convolves each stereo channel with its own channel of the IR, and a mono bus with their average. The IR is resampled to the mixer's rate when the bus first runs at that rate and scaled so its louder channel has unit energy, so the wet signal is about as loud as the dry one whatever the room's length. Convolution keeps its own copy of ir, ignores what it holds past MaxImpulseResponseDuration, and leaves samples unchanged when ir fails Validate.
//
// One block of ConvolutionPartitionFrames frames through a 2 s stereo IR at 48 kHz costs one multiply-add of 257 complex bins for each of its 375 partitions per channel; BenchmarkConvolutionBlock measures it.
func Convolution(ir *ImpulseResponse, wet float64) BusEffect {
	e := &convolutionEffect{wet: clampUnit(wet)}
	if ir.Validate() != nil {
		return e
	}
	frames := min(ir.Frames(), int(MaxImpulseResponseDuration.Seconds()*float64(ir.SampleRate)))
	e.ir = &ImpulseResponse{
		SampleRate: ir.SampleRate,
		Channels:   ir.Channels,
		Samples:    append([]float64(nil), ir.Samples[:frames*ir.Channels]...),
	}
	return e
}

type convolutionEffect struct {
	ir  *ImpulseResponse
	wet float64

	mu      sync.Mutex
	kernels map[convolutionKernelKey]*convolutionKernel
}

type convolutionKernelKey struct {
	sampleRate int
	monoBus    bool
}

// convolutionKernel is an impulse response cut into ConvolutionPartitionFrames-long partitions, each zero-padded and transformed to ConvolutionPartitionFrames+1 bins; it is shared read-only by every instance at its rate and layout.
type convolutionKernel struct {
	partitions int
	spectra    []splitSpectrum // per kernel channel, partitions*(ConvolutionPartitionFrames+1) bins
}

var (
	convolutionFFTOnce sync.Once
	convolutionFFTPlan *realFFT
)

func convolutionFFT() *realFFT {
	convolutionFFTOnce.Do(func() { convolutionFFTPlan = newRealFFT(2 * ConvolutionPartitionFrames) })
	return convolutionFFTPlan
}

// kernel returns the impulse response's partitioned spectra at sampleRate for a mono bus or a bus of two or more channels, building and caching them on first use.
func (e *convolutionEffect) kernel(sampleRate int, monoBus bool) *convolutionKernel {
	key := convolutionKernelKey{sampleRate: sampleRate, monoBus: monoBus}
	e.mu.Lock()
	defer e.mu.Unlock()
	if k, ok := e.kernels[key]; ok {
		return k
	}
	k := buildConvolutionKernel(e.ir, sampleRate, monoBus)
	if e.kernels == nil {
		e.kernels = map[convolutionKernelKey]*convolutionKernel{}
	}
	e.kernels[key] = k
	return k
}

func buildConvolutionKernel(ir *ImpulseResponse, sampleRate int, monoBus bool) *convolutionKernel {
	channels := ir.Channels
	samples := ir.Samples
	if ir.SampleRate != sampleRate {
		samples = resampleImpulseResponse(samples, channels, ir.SampleRate, sampleRate)
	}
	frames := len(samples) / channels
	var energy float64
	for c := range channels {
		var e float64
		for f := range frames {
			s := samples[f*channels+c]
			e += s * s
		}
		energy = max(energy, e)
	}
	scale := 0.0
	if energy > 0 {
		scale = 1 / math.Sqrt(energy)
	}
	taps := make([][]float64, channels)
	for c := range taps {
		taps[c] = make([]float64, frames)
		for f := range frames {
			taps[c][f] = samples[f*channels+c] * scale
		}
	}
	if monoBus && channels == 2 {
		for f := range frames {
			taps[0][f] = 0.5 * (taps[0][f] + taps[1][f])
		}
		taps = taps[:1]
	}

	const (
		b    = ConvolutionPartitionFrames
		bins = b + 1
	)
	plan := convolutionFFT()
	parts := max(1, (frames+b-1)/b)
	k := &convolutionKernel{partitions: parts, spectra: make([]splitSpectrum, len(taps))}
	padded := make([]float64, 2*b)
	spec := make([]complex128, bins)
	scratch := make([]complex128, b)
	for c, h := range taps {
		k.spectra[c] = newSplitSpectrum(parts * bins)
		for p := range parts {
			clear(padded)
			copy(padded[:b], h[min(p*b, len(h)):min((p+1)*b, len(h))])
			plan.forward(padded, spec, scratch)
			k.spectra[c].store(p*bins, spec)
		}
	}
	return k
}

// splitSpectrum holds complex bins as separate float32 real and imaginary parts, which halves the memory the frequency-domain multiply-add streams through per block compared with complex128.
type splitSpectrum struct {
	re, im []float32
}

func newSplitSpectrum(n int) splitSpectrum {
	return splitSpectrum{re: make([]float32, n), im: make([]float32, n)}
}

func (s splitSpectrum) store(at int, bins []complex128) {
	re, im := s.re[at:at+len(bins)], s.im[at:at+len(bins)]
	for i, v := range bins {
		re[i] = float32(real(v))
		im[i] = float32(imag(v))
	}
}

const (
	resampleZeroCrossings = 32
	resampleTableSteps    = 512 // table entries per zero crossing
)

var (
	resampleTableOnce sync.Once
	resampleTable     []float64 // Blackman-windowed sinc at u = i/resampleTableSteps for u in [0, resampleZeroCrossings]
)

func windowedSincTable() []float64 {
	resampleTableOnce.Do(func() {
		n := resampleZeroCrossings*resampleTableSteps + 1
		resampleTable = make([]float64, n+1)
		for i := range n {
			u := float64(i) / resampleTableSteps
			x := u / resampleZeroCrossings
			window := 0.42 + 0.5*math.Cos(math.Pi*x) + 0.08*math.Cos(2*math.Pi*x)
			s := 1.0
			if i > 0 {
				s = math.Sin(math.Pi*u) / (math.Pi * u)
			}
			resampleTable[i] = s * window
		}
	})
	return resampleTable
}

// resampleImpulseResponse converts interleaved samples from rate from to rate to with a Blackman-windowed sinc interpolator whose cutoff sits at the lower of the two Nyquist frequencies, so downsampling does not alias.
func resampleImpulseResponse(samples []float64, channels, from, to int) []float64 {
	table := windowedSincTable()
	inFrames := len(samples) / channels
	ratio := float64(to) / float64(from)
	outFrames := max(1, int((int64(inFrames)*int64(to)+int64(from)-1)/int64(from)))
	cutoff := min(1.0, ratio)
	halfWidth := resampleZeroCrossings / cutoff
	out := make([]float64, outFrames*channels)
	for m := range outFrames {
		t := float64(m) / ratio
		lo := max(0, int(math.Ceil(t-halfWidth)))
		hi := min(inFrames-1, int(math.Floor(t+halfWidth)))
		for k := lo; k <= hi; k++ {
			pos := math.Abs(t-float64(k)) * cutoff * resampleTableSteps
			i := int(pos)
			if i >= len(table)-1 {
				continue
			}
			frac := pos - float64(i)
			w := cutoff * (table[i] + (table[i+1]-table[i])*frac)
			for c := range channels {
				out[m*channels+c] += samples[k*channels+c] * w
			}
		}
	}
	return out
}

// ProcessSamples convolves samples with the impulse response from silence, as the other effects run offline; the reverb tail past the end of samples is cut off.
func (e *convolutionEffect) ProcessSamples(samples []float64, sampleRate, channels int) {
	if len(samples) < channels {
		return
	}
	inst, ok := e.Instance(sampleRate, channels).(*convolutionInstance)
	if !ok {
		return
	}
	for i := 0; i+channels <= len(samples); i += channels {
		for c := range channels {
			samples[i+c] = inst.mix(c, samples[i+c])
		}
		inst.advance()
	}
}

// Instance creates a stateful convolution processor that keeps its input history and pending output across blocks, so the reverb tail rings out after the input stops.
func (e *convolutionEffect) Instance(sampleRate, channels int) EffectInstance {
	if e.ir == nil || e.wet <= 0 || !validStreamConfig(sampleRate, channels) {
		return noopEffectInstance{}
	}
	const b = ConvolutionPartitionFrames
	k := e.kernel(min(sampleRate, maxEffectiveSampleRate), channels == 1)
	inst := &convolutionInstance{
		channels: channels,
		wet:      e.wet,
		dry:      1 - e.wet,
		parts:    k.partitions,
		plan:     convolutionFFT(),
		timeBuf:  make([]float64, 2*b),
		spec:     make([]complex128, b+1),
		accRe:    make([]float64, b+1),
		accIm:    make([]float64, b+1),
		scratch:  make([]complex128, b),
		chans:    make([]convolutionChannel, channels),
	}
	for c := range inst.chans {
		inst.chans[c] = convolutionChannel{
			kernel: k.spectra[c%len(k.spectra)],
			input:  make([]float64, 2*b),
			output: make([]float64, b),
			fdl:    newSplitSpectrum(k.partitions * (b + 1)),
		}
	}
	return inst
}

type convolutionInstance struct {
	channels int
	wet, dry float64
	parts    int
	pos      int
	plan     *realFFT
	timeBuf  []float64
	spec     []complex128
	accRe    []float64
	accIm    []float64
	scratch  []complex128
	chans    []convolutionChannel
}

// convolutionChannel is one channel's overlap-save state: the previous and current input partitions, the wet output being played out, and the frequency-domain delay line of past input spectra.
type convolutionChannel struct {
	kernel splitSpectrum
	input  []float64
	output []float64
	fdl    splitSpectrum
	head   int
	// silent counts the consecutive input partitions that held only zeros. Once it exceeds the partition count, every window in the delay line is silent, so the tail has rung out and convolve skips the transforms, which keeps an idle room bus from costing a full convolution every block.
	silent int
}

// Process convolves an interleaved block in place.
func (s *convolutionInstance) Process(block []float32) {
	for i := 0; i+s.channels <= len(block); i += s.channels {
		for c := range s.channels {
			block[i+c] = float32(s.mix(c, float64(block[i+c])))
		}
		s.advance()
	}
}

// mix queues x as channel c's next input and returns it mixed with the wet output due at this frame.
func (s *convolutionInstance) mix(c int, x float64) float64 {
	ch := &s.chans[c]
	ch.input[ConvolutionPartitionFrames+s.pos] = x
	return x*s.dry + ch.output[s.pos]*s.wet
}

// advance moves to the next frame, convolving the partition just filled on every channel once it is full.
func (s *convolutionInstance) advance() {
	s.pos++
	if s.pos < ConvolutionPartitionFrames {
		return
	}
	s.pos = 0
	for c := range s.chans {
		s.convolve(&s.chans[c])
	}
}

func (s *convolutionInstance) convolve(ch *convolutionChannel) {
	const (
		b    = ConvolutionPartitionFrames
		bins = b + 1
	)
	ch.silent++
	for _, v := range ch.input[b:] {
		if v != 0 {
			ch.silent = 0
			break
		}
	}
	// The windows in the delay line span the last parts+1 partitions, so with that many silent ones the output is silent too. Clearing the slot this window would fill keeps every slot silent, so the delay line is ready when sound returns.
	if ch.silent > s.parts {
		ch.silent = s.parts + 1
		clear(ch.fdl.re[ch.head*bins : (ch.head+1)*bins])
		clear(ch.fdl.im[ch.head*bins : (ch.head+1)*bins])
		clear(ch.output)
		clear(ch.input)
		ch.head++
		if ch.head == s.parts {
			ch.head = 0
		}
		return
	}
	s.plan.forward(ch.input, s.spec, s.scratch)
	ch.fdl.store(ch.head*bins, s.spec)
	accRe, accIm := s.accRe[:bins], s.accIm[:bins]
	clear(accRe)
	clear(accIm)
	_ = accRe[bins-1]
	_ = accIm[bins-1]
	slot := ch.head
	fdlRe, fdlIm := ch.fdl.re, ch.fdl.im
	kerRe, kerIm := ch.kernel.re, ch.kernel.im
	for p := range s.parts {
		fBase := slot * bins
		kBase := p * bins
		xr := fdlRe[fBase : fBase+bins]
		xi := fdlIm[fBase : fBase+bins]
		hr := kerRe[kBase : kBase+bins]
		hi := kerIm[kBase : kBase+bins]
		_ = xr[bins-1]
		_ = xi[bins-1]
		_ = hr[bins-1]
		_ = hi[bins-1]
		k := 0
		for ; k+3 < bins; k += 4 {
			a0, b0, c0, d0 := xr[k], xi[k], hr[k], hi[k]
			a1, b1, c1, d1 := xr[k+1], xi[k+1], hr[k+1], hi[k+1]
			a2, b2, c2, d2 := xr[k+2], xi[k+2], hr[k+2], hi[k+2]
			a3, b3, c3, d3 := xr[k+3], xi[k+3], hr[k+3], hi[k+3]
			accRe[k] += float64(a0*c0 - b0*d0)
			accIm[k] += float64(a0*d0 + b0*c0)
			accRe[k+1] += float64(a1*c1 - b1*d1)
			accIm[k+1] += float64(a1*d1 + b1*c1)
			accRe[k+2] += float64(a2*c2 - b2*d2)
			accIm[k+2] += float64(a2*d2 + b2*c2)
			accRe[k+3] += float64(a3*c3 - b3*d3)
			accIm[k+3] += float64(a3*d3 + b3*c3)
		}
		for ; k < bins; k++ {
			a, bb, c, d := xr[k], xi[k], hr[k], hi[k]
			accRe[k] += float64(a*c - bb*d)
			accIm[k] += float64(a*d + bb*c)
		}
		slot--
		if slot < 0 {
			slot = s.parts - 1
		}
	}
	for k := range s.spec {
		s.spec[k] = complex(accRe[k], accIm[k])
	}
	s.plan.inverse(s.spec, s.timeBuf, s.scratch)
	for i := range b {
		ch.output[i] = flushDenormal(s.timeBuf[b+i])
	}
	copy(ch.input[:b], ch.input[b:])
	ch.head++
	if ch.head == s.parts {
		ch.head = 0
	}
}

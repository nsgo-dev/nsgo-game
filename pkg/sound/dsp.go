package sound

import (
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"math"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
)

// BusEffect transforms interleaved normalized PCM samples in [-1, 1] in place.
// Implementations must keep per-run filter and delay state local to each call so an effect can be reused across buffers, sample rates, and channel layouts.
type BusEffect interface {
	ProcessSamples(samples []float64, sampleRate, channels int)
}

// EffectChain applies a sequence of bus effects in order and itself satisfies BusEffect.
type EffectChain []BusEffect

// ProcessSamples runs every non-nil effect in c in order on interleaved samples.
func (c EffectChain) ProcessSamples(samples []float64, sampleRate, channels int) {
	ProcessSamples(samples, sampleRate, channels, c...)
}

// ProcessWAV decodes a 16-bit PCM WAV buffer, runs c over its samples, and re-encodes a 16-bit PCM WAV buffer.
func (c EffectChain) ProcessWAV(wav []byte) ([]byte, error) {
	return ProcessWAV(wav, c...)
}

// ProcessSamples runs each non-nil effect in chain in order on interleaved normalized PCM samples in [-1, 1].
func ProcessSamples(samples []float64, sampleRate, channels int, chain ...BusEffect) {
	if sampleRate <= 0 || channels <= 0 || len(samples) < channels || len(chain) == 0 {
		return
	}
	for _, fx := range chain {
		if fx != nil {
			fx.ProcessSamples(samples, sampleRate, channels)
		}
	}
}

// ProcessWAV decodes a 16-bit PCM WAV buffer, applies chain to its samples, and returns a re-encoded 16-bit PCM WAV buffer.
func ProcessWAV(wav []byte, chain ...BusEffect) ([]byte, error) {
	samples, sampleRate, channels, err := DecodeWAV(wav)
	if err != nil {
		return nil, err
	}
	ProcessSamples(samples, sampleRate, channels, chain...)
	return EncodeWAV(samples, sampleRate, channels)
}

// DecodeWAV decodes an 8/16/24/32-bit integer PCM or 32-bit IEEE float RIFF/WAVE buffer (including WAVE_FORMAT_EXTENSIBLE) into interleaved normalized samples in [-1, 1].
func DecodeWAV(wav []byte) (samples []float64, sampleRate, channels int, err error) {
	if len(wav) < 12 || string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return nil, 0, 0, &StreamError{Format: "wav", Op: "decode", Err: fmt.Errorf("%w: invalid WAV header", ErrInvalidStream)}
	}
	var (
		hasFmt        bool
		hasData       bool
		isFloat       bool
		bitsPerSample int
		pcm           []byte
	)
	offset := 12
	for offset+8 <= len(wav) {
		id := string(wav[offset : offset+4])
		sizeU32 := binary.LittleEndian.Uint32(wav[offset+4 : offset+8])
		dataStart := offset + 8
		if uint64(sizeU32) > uint64(len(wav)-dataStart) {
			return nil, 0, 0, &StreamError{Format: "wav", Op: "decode", Err: fmt.Errorf("%w: truncated WAV %q chunk", ErrTruncatedStream, id)}
		}
		size := int(sizeU32)
		chunk := wav[dataStart : dataStart+size]
		switch id {
		case "fmt ":
			sr, ch, bps, flt, ferr := parseWAVFmtChunk(chunk)
			if ferr != nil {
				return nil, 0, 0, ferr
			}
			sampleRate, channels, bitsPerSample, isFloat = sr, ch, bps, flt
			hasFmt = true
		case "data":
			pcm = chunk
			hasData = true
		}
		pad := size & 1
		if pad > len(wav)-(dataStart+size) {
			break
		}
		offset = dataStart + size + pad
	}
	if !hasFmt {
		return nil, 0, 0, &StreamError{Format: "wav", Op: "decode", Err: fmt.Errorf("%w: WAV missing fmt chunk", ErrInvalidStream)}
	}
	if !hasData {
		return nil, 0, 0, &StreamError{Format: "wav", Op: "decode", Err: fmt.Errorf("%w: WAV missing data chunk", ErrInvalidStream)}
	}
	bytesPerSample := bitsPerSample / 8
	frameBytes := channels * bytesPerSample
	if frameBytes <= 0 || len(pcm)%frameBytes != 0 {
		return nil, 0, 0, &StreamError{Format: "wav", Op: "decode", Err: fmt.Errorf("%w: WAV data length not aligned to frame size", ErrInvalidStream)}
	}
	n := len(pcm) / bytesPerSample
	samples = make([]float64, n)
	decodeWAVSamplesFloat64(samples, pcm, bytesPerSample, isFloat)
	return samples, sampleRate, channels, nil
}

// EncodeWAV encodes interleaved normalized samples in [-1, 1] as a canonical 16-bit signed linear PCM RIFF/WAVE buffer.
func EncodeWAV(samples []float64, sampleRate, channels int) ([]byte, error) {
	if sampleRate <= 0 || channels <= 0 {
		return nil, errors.New("sound: sampleRate and channels must be positive")
	}
	if len(samples)%channels != 0 {
		return nil, errors.New("sound: sample count must be a multiple of channels")
	}
	dataSize := uint64(len(samples)) * 2
	if dataSize+36 > math.MaxUint32 {
		return nil, errors.New("sound: WAV buffer exceeds maximum RIFF size")
	}
	out := make([]byte, wavHeaderSize+int(dataSize))
	if err := putWAVHeader(out, int(dataSize), sampleRate, channels); err != nil {
		return nil, err
	}
	for i, s := range samples {
		binary.LittleEndian.PutUint16(out[44+i*2:46+i*2], uint16(floatToPCM16(s)))
	}
	return out, nil
}

const wavHeaderSize = 44

// putWAVHeader writes the canonical 44-byte header of a 16-bit PCM WAV holding dataSize bytes of samples to the start of out.
func putWAVHeader(out []byte, dataSize, sampleRate, channels int) error {
	if uint64(dataSize)+36 > math.MaxUint32 {
		return errors.New("sound: WAV buffer exceeds maximum RIFF size")
	}
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], uint32(36+dataSize))
	copy(out[8:12], "WAVE")
	copy(out[12:16], "fmt ")
	binary.LittleEndian.PutUint32(out[16:20], 16)
	binary.LittleEndian.PutUint16(out[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(out[22:24], uint16(channels))
	binary.LittleEndian.PutUint32(out[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(out[28:32], uint32(sampleRate*channels*2))
	binary.LittleEndian.PutUint16(out[32:34], uint16(channels*2))
	binary.LittleEndian.PutUint16(out[34:36], 16)
	copy(out[36:40], "data")
	binary.LittleEndian.PutUint32(out[40:44], uint32(dataSize))
	return nil
}

func floatToPCM16(x float64) int16 {
	if math.IsNaN(x) {
		return 0
	}
	v := math.Round(x * 32768.0)
	if v >= 32767 {
		return 32767
	}
	if v <= -32768 {
		return -32768
	}
	return int16(v)
}

// SetGroupEffects configures the DSP bus effect chain for group, replacing any previous chain. Passing no effects clears group's chain.
// When real-time software output is enabled on m, the updated chain takes effect live on the next audio render block without re-baking sources.
func (m *Mixer) SetGroupEffects(group string, effects ...BusEffect) {
	delete(m.dryLogged, group)
	if len(effects) == 0 {
		delete(m.effects, group)
		if m.rt != nil {
			m.rt.setBusEffects(group, nil)
		}
		return
	}
	if m.effects == nil {
		m.effects = map[string]EffectChain{}
	}
	chain := make(EffectChain, len(effects))
	copy(chain, effects)
	m.effects[group] = chain
	if m.rt != nil {
		m.rt.setBusEffects(group, chain)
	}
}

// GroupEffects returns a copy of the DSP bus effect chain configured for group, or nil when none is set.
func (m *Mixer) GroupEffects(group string) EffectChain {
	chain := m.effects[group]
	if len(chain) == 0 {
		return nil
	}
	out := make(EffectChain, len(chain))
	copy(out, chain)
	return out
}

// ProcessSource applies group's configured DSP bus chain to an in-memory 16-bit PCM WAV audio.Source and returns a new audio.Source containing the processed WAV bytes. When group has no effects configured, src is returned unchanged.
func (m *Mixer) ProcessSource(group string, src audio.Source) (audio.Source, error) {
	chain := m.effects[group]
	if len(chain) == 0 {
		return src, nil
	}
	if len(src.Data) == 0 {
		return audio.Source{}, errors.New("sound: ProcessSource requires in-memory WAV audio.Source.Data")
	}
	processed, err := ProcessWAV(src.Data, chain...)
	if err != nil {
		return audio.Source{}, err
	}
	return audio.Source{Data: processed}, nil
}

// process applies group's configured bus chain to src as ProcessSource does. A source the chain cannot run on — one without in-memory 16-bit PCM WAV data — is returned unchanged, with one log line per group saying its effects are skipped for it, so a game that ships compressed audio hears it dry rather than in silence or not at all.
func (m *Mixer) process(group string, src audio.Source) audio.Source {
	if len(m.effects[group]) == 0 || sourceEmpty(src) {
		return src
	}
	processed, err := m.ProcessSource(group, src)
	if err == nil {
		return processed
	}
	if !m.dryLogged[group] {
		if m.dryLogged == nil {
			m.dryLogged = map[string]bool{}
		}
		m.dryLogged[group] = true
		log.Printf("game/sound: group %q has effects, which apply only to in-memory 16-bit PCM WAV sources; playing this source without them (%v)", group, err)
	}
	return src
}

// platformSource prepares src for the platform's audio.Player and audio.LoadSound as process does, first transcoding in-memory Ogg Vorbis, Ogg Opus, or FLAC data to WAV because the platform decoders do not all read those codecs. Data that does not decode is passed on unchanged so the player reports the error.
func (m *Mixer) platformSource(group string, src audio.Source) audio.Source {
	if isOgg(src.Data) || isFLAC(src.Data) {
		if wav, err := streamToWAV(src.Data); err == nil {
			src.Data = wav
		}
	}
	return m.process(group, src)
}

type biquadKind int

const (
	biquadLowPass biquadKind = iota
	biquadHighPass
	biquadBandPass
	biquadNotch
	biquadPeaking
	biquadLowShelf
	biquadHighShelf
)

type biquadEffect struct {
	kind     biquadKind
	cutoffHz float64
	q        float64
	gainDB   float64
}

// LowPass returns a 2nd-order RBJ biquad low-pass filter attenuating frequencies above cutoffHz. A non-positive q defaults to Butterworth (1/sqrt(2)).
func LowPass(cutoffHz, q float64) BusEffect {
	return biquadEffect{kind: biquadLowPass, cutoffHz: cutoffHz, q: q}
}

// HighPass returns a 2nd-order RBJ biquad high-pass filter attenuating frequencies below cutoffHz. A non-positive q defaults to Butterworth (1/sqrt(2)).
func HighPass(cutoffHz, q float64) BusEffect {
	return biquadEffect{kind: biquadHighPass, cutoffHz: cutoffHz, q: q}
}

// BandPass returns a 2nd-order RBJ band-pass filter keeping the octave around hz and attenuating both sides. A non-positive q defaults to Butterworth (1/sqrt(2)).
func BandPass(hz, q float64) BusEffect {
	return biquadEffect{kind: biquadBandPass, cutoffHz: hz, q: q}
}

// Notch returns a 2nd-order RBJ notch filter cutting the band around hz, for hum, feedback and narrow resonances. A non-positive q defaults to Butterworth (1/sqrt(2)).
func Notch(hz, q float64) BusEffect {
	return biquadEffect{kind: biquadNotch, cutoffHz: hz, q: q}
}

// PeakingEQ returns a 2nd-order RBJ peaking equalizer band at hz, boosting or cutting by gainDB. A non-positive q defaults to Butterworth (1/sqrt(2)).
func PeakingEQ(hz, gainDB, q float64) BusEffect {
	return biquadEffect{kind: biquadPeaking, cutoffHz: hz, q: q, gainDB: gainDB}
}

// LowShelf returns a 2nd-order RBJ low-shelf filter that raises or lowers everything below hz by gainDB. A non-positive q defaults to Butterworth (1/sqrt(2)).
func LowShelf(hz, gainDB, q float64) BusEffect {
	return biquadEffect{kind: biquadLowShelf, cutoffHz: hz, q: q, gainDB: gainDB}
}

// HighShelf returns a 2nd-order RBJ high-shelf filter that raises or lowers everything above hz by gainDB. A non-positive q defaults to Butterworth (1/sqrt(2)).
func HighShelf(hz, gainDB, q float64) BusEffect {
	return biquadEffect{kind: biquadHighShelf, cutoffHz: hz, q: q, gainDB: gainDB}
}

// EQBandKind selects the filter shape of an EQBand.
type EQBandKind int

const (
	// EQBandPeaking boosts or cuts a bell band around Hz (the default).
	EQBandPeaking EQBandKind = iota
	// EQBandLowShelf boosts or cuts everything below Hz.
	EQBandLowShelf
	// EQBandHighShelf boosts or cuts everything above Hz.
	EQBandHighShelf
)

// EQBand is one band of EQ: the center or corner frequency in hertz, the gain in dB, the resonance (where 0 is Butterworth, 1/sqrt(2)), and optional Kind (defaulting to EQBandPeaking).
type EQBand struct {
	Hz, GainDB, Q float64
	Kind          EQBandKind
}

// EQ returns a chain of equalizer bands (peaking, low-shelf or high-shelf) applied in order, so one bus effect shapes several frequencies at once. A band with a zero or non-finite gain is skipped.
func EQ(bands ...EQBand) BusEffect {
	return eqEffect{bands: append([]EQBand(nil), bands...)}
}

type eqEffect struct{ bands []EQBand }

func eqBandBiquad(b EQBand) biquadEffect {
	kind := biquadPeaking
	switch b.Kind {
	case EQBandLowShelf:
		kind = biquadLowShelf
	case EQBandHighShelf:
		kind = biquadHighShelf
	}
	return biquadEffect{kind: kind, cutoffHz: b.Hz, q: b.Q, gainDB: b.GainDB}
}

func (e eqEffect) ProcessSamples(samples []float64, sampleRate, channels int) {
	for _, b := range e.bands {
		if b.GainDB == 0 || !finite(b.GainDB) {
			continue
		}
		eqBandBiquad(b).ProcessSamples(samples, sampleRate, channels)
	}
}

type biquadCoeffs struct {
	b0, b1, b2, a1, a2 float64
	bypass             bool
	zero               bool
}

func computeBiquadCoeffs(b biquadEffect, sampleRate int) biquadCoeffs {
	if sampleRate <= 0 || !finite(b.cutoffHz) || !finite(b.gainDB) {
		return biquadCoeffs{bypass: true}
	}
	nyquist := 0.5 * float64(sampleRate)
	fc := b.cutoffHz
	if fc <= 0 {
		if b.kind == biquadLowPass {
			return biquadCoeffs{zero: true}
		}
		return biquadCoeffs{bypass: true}
	}
	if fc >= nyquist {
		if b.kind == biquadLowPass {
			return biquadCoeffs{bypass: true}
		}
		fc = 0.499 * float64(sampleRate)
	}
	q := b.q
	if !finite(q) || q <= 0 {
		q = 1 / math.Sqrt2
	} else {
		q = clampRange(q, 1e-4, 1e4)
	}
	gainDB := clampRange(b.gainDB, -120, 120)

	w0 := 2 * math.Pi * fc / float64(sampleRate)
	cosW0 := math.Cos(w0)
	sinW0 := math.Sin(w0)
	alpha := sinW0 / (2 * q)
	if alpha < 5e-8 {
		if b.kind == biquadLowPass {
			return biquadCoeffs{zero: true}
		}
		if alpha < 1e-12 {
			return biquadCoeffs{bypass: true}
		}
	}
	halfSin := math.Sin(0.5 * w0)
	oneMinusCos := 2 * halfSin * halfSin

	var b0, b1, b2, a0, a1, a2 float64
	switch b.kind {
	case biquadLowPass:
		b0 = 0.5 * oneMinusCos
		b1 = oneMinusCos
		b2 = b0
		a0 = 1 + alpha
		a1 = -2 * cosW0
		a2 = 1 - alpha
	case biquadHighPass:
		b0 = (1 + cosW0) / 2
		b1 = -(1 + cosW0)
		b2 = b0
		a0 = 1 + alpha
		a1 = -2 * cosW0
		a2 = 1 - alpha
	case biquadBandPass:
		b0 = alpha
		b1 = 0
		b2 = -alpha
		a0 = 1 + alpha
		a1 = -2 * cosW0
		a2 = 1 - alpha
	case biquadNotch:
		b0 = 1
		b1 = -2 * cosW0
		b2 = 1
		a0 = 1 + alpha
		a1 = -2 * cosW0
		a2 = 1 - alpha
	case biquadPeaking:
		a := math.Pow(10, gainDB/40)
		b0 = 1 + alpha*a
		b1 = -2 * cosW0
		b2 = 1 - alpha*a
		a0 = 1 + alpha/a
		a1 = -2 * cosW0
		a2 = 1 - alpha/a
	case biquadLowShelf:
		a := math.Pow(10, gainDB/40)
		twoSqrtAAlpha := 2 * math.Sqrt(a) * alpha
		b0 = a * ((a + 1) - (a-1)*cosW0 + twoSqrtAAlpha)
		b1 = 2 * a * ((a - 1) - (a+1)*cosW0)
		b2 = a * ((a + 1) - (a-1)*cosW0 - twoSqrtAAlpha)
		a0 = (a + 1) + (a-1)*cosW0 + twoSqrtAAlpha
		a1 = -2 * ((a - 1) + (a+1)*cosW0)
		a2 = (a + 1) + (a-1)*cosW0 - twoSqrtAAlpha
	case biquadHighShelf:
		a := math.Pow(10, gainDB/40)
		twoSqrtAAlpha := 2 * math.Sqrt(a) * alpha
		b0 = a * ((a + 1) + (a-1)*cosW0 + twoSqrtAAlpha)
		b1 = -2 * a * ((a - 1) + (a+1)*cosW0)
		b2 = a * ((a + 1) + (a-1)*cosW0 - twoSqrtAAlpha)
		a0 = (a + 1) - (a-1)*cosW0 + twoSqrtAAlpha
		a1 = 2 * ((a - 1) - (a+1)*cosW0)
		a2 = (a + 1) - (a-1)*cosW0 - twoSqrtAAlpha
	}
	if !finite(a0) || math.Abs(a0) < 1e-18 {
		return biquadCoeffs{bypass: true}
	}
	c := biquadCoeffs{
		b0: b0 / a0,
		b1: b1 / a0,
		b2: b2 / a0,
		a1: a1 / a0,
		a2: a2 / a0,
	}
	if !finite(c.b0) || !finite(c.b1) || !finite(c.b2) || !finite(c.a1) || !finite(c.a2) {
		return biquadCoeffs{bypass: true}
	}
	return c
}

func (b biquadEffect) ProcessSamples(samples []float64, sampleRate, channels int) {
	if sampleRate <= 0 || channels <= 0 || len(samples) < channels {
		return
	}
	coeffs := computeBiquadCoeffs(b, sampleRate)
	if coeffs.bypass {
		return
	}
	if coeffs.zero {
		clear(samples)
		return
	}
	for c := range channels {
		var z1, z2 float64
		for i := c; i < len(samples); i += channels {
			x := samples[i]
			y := coeffs.b0*x + z1
			z1 = flushDenormal(coeffs.b1*x - coeffs.a1*y + z2)
			z2 = flushDenormal(coeffs.b2*x - coeffs.a2*y)
			samples[i] = y
		}
	}
}

type delayEffect struct {
	delay    time.Duration
	feedback float64
	wet      float64
}

// Delay returns a feedback delay line with echo spacing delay, feedback clamped to [0, 0.99], and dry/wet mix wet clamped to [0, 1].
func Delay(delay time.Duration, feedback, wet float64) BusEffect {
	return delayEffect{delay: delay, feedback: feedback, wet: wet}
}

const (
	maxAudioChannels       = 64
	maxDelaySeconds        = 60.0
	maxDelaySamples        = 4 * 1024 * 1024
	maxEffectiveSampleRate = 384000
	maxLookaheadFrames     = 4096
)

func flushDenormal(v float64) float64 {
	if math.Abs(v) < 1e-30 {
		return 0
	}
	return v
}

func delayFramesFor(d time.Duration, sampleRate, channels int) int {
	if d <= 0 || sampleRate <= 0 || channels <= 0 {
		return 0
	}
	secs := min(d.Seconds(), maxDelaySeconds)
	sr := min(sampleRate, maxEffectiveSampleRate)
	frames := int(math.Round(secs * float64(sr)))
	maxFrames := max(1, maxDelaySamples/channels)
	if frames > maxFrames {
		frames = maxFrames
	}
	return frames
}

func (d delayEffect) ProcessSamples(samples []float64, sampleRate, channels int) {
	if sampleRate <= 0 || channels <= 0 || len(samples) < channels || d.delay <= 0 {
		return
	}
	wet := clampUnit(d.wet)
	if wet <= 0 {
		return
	}
	feedback := clampRange(d.feedback, 0, 0.99)
	delayFrames := delayFramesFor(d.delay, sampleRate, channels)
	if delayFrames <= 0 {
		return
	}
	dry := 1 - wet
	frames := len(samples) / channels
	for c := range channels {
		buf := make([]float64, delayFrames)
		pos := 0
		for f := range frames {
			idx := f*channels + c
			in := samples[idx]
			delayed := buf[pos]
			buf[pos] = flushDenormal(in + delayed*feedback)
			pos++
			if pos >= delayFrames {
				pos = 0
			}
			samples[idx] = in*dry + delayed*wet
		}
	}
}

type reverbEffect struct {
	roomSize float64
	damping  float64
	wet      float64
}

// Reverb returns a Schroeder/Freeverb-style comb and allpass reverb with roomSize, damping, and wet clamped to [0, 1].
func Reverb(roomSize, damping, wet float64) BusEffect {
	return reverbEffect{roomSize: roomSize, damping: damping, wet: wet}
}

var (
	freeverbCombTunings    = [8]int{1116, 1188, 1277, 1356, 1422, 1491, 1557, 1617}
	freeverbAllpassTunings = [4]int{556, 441, 341, 225}
)

type combFilter struct {
	buf      []float64
	idx      int
	filterSt float64
}

func (c *combFilter) process(in, feedback, damp1, damp2 float64) float64 {
	out := c.buf[c.idx]
	c.filterSt = flushDenormal(out*damp2 + c.filterSt*damp1)
	c.buf[c.idx] = flushDenormal(in + c.filterSt*feedback)
	c.idx++
	if c.idx >= len(c.buf) {
		c.idx = 0
	}
	return out
}

type allpassFilter struct {
	buf []float64
	idx int
}

func (a *allpassFilter) process(in float64) float64 {
	bufOut := a.buf[a.idx]
	out := -in + bufOut
	a.buf[a.idx] = flushDenormal(in + bufOut*0.5)
	a.idx++
	if a.idx >= len(a.buf) {
		a.idx = 0
	}
	return out
}

func (r reverbEffect) ProcessSamples(samples []float64, sampleRate, channels int) {
	if sampleRate <= 0 || channels <= 0 || len(samples) < channels {
		return
	}
	wet := clampUnit(r.wet)
	if wet <= 0 {
		return
	}
	roomSize := clampUnit(r.roomSize)
	damping := clampUnit(r.damping)

	const (
		fixedGain  = 0.015
		scaleWet   = 3.0
		scaleDamp  = 0.4
		scaleRoom  = 0.28
		offsetRoom = 0.7
		stereoDiff = 23
	)
	feedback := offsetRoom + roomSize*scaleRoom
	damp1 := damping * scaleDamp
	damp2 := 1 - damp1
	dry := 1 - wet
	wetGain := wet * scaleWet
	rateScale := float64(min(sampleRate, maxEffectiveSampleRate)) / 44100.0
	frames := len(samples) / channels

	for c := range channels {
		spread := 0
		if c%2 == 1 {
			spread = stereoDiff
		}
		var combs [8]combFilter
		for k, base := range freeverbCombTunings {
			n := max(1, int(math.Round(float64(base+spread)*rateScale)))
			combs[k] = combFilter{buf: make([]float64, n)}
		}
		var allpasses [4]allpassFilter
		for k, base := range freeverbAllpassTunings {
			n := max(1, int(math.Round(float64(base+spread)*rateScale)))
			allpasses[k] = allpassFilter{buf: make([]float64, n)}
		}
		for f := range frames {
			idx := f*channels + c
			in := samples[idx]
			scaled := in * fixedGain
			var acc float64
			for k := range combs {
				acc += combs[k].process(scaled, feedback, damp1, damp2)
			}
			for k := range allpasses {
				acc = allpasses[k].process(acc)
			}
			samples[idx] = in*dry + acc*wetGain
		}
	}
}

type gainEffect struct {
	factor float64
}

// Gain returns an effect that scales every sample by factor.
func Gain(factor float64) BusEffect {
	return gainEffect{factor: factor}
}

func (g gainEffect) ProcessSamples(samples []float64, sampleRate, channels int) {
	if sampleRate <= 0 || channels <= 0 || len(samples) < channels || math.IsNaN(g.factor) || math.IsInf(g.factor, 0) {
		return
	}
	for i := range samples {
		samples[i] *= g.factor
	}
}

type bitcrushEffect struct {
	bits       int
	downsample int
}

// Bitcrush returns a retro lo-fi effect that quantizes samples to bits precision (1 to 15; values outside that range leave bit depth unchanged) and holds every downsample-th frame (values <= 1 disable downsampling).
func Bitcrush(bits int, downsample int) BusEffect {
	return bitcrushEffect{bits: bits, downsample: downsample}
}

func (b bitcrushEffect) ProcessSamples(samples []float64, sampleRate, channels int) {
	if sampleRate <= 0 || channels <= 0 || len(samples) < channels {
		return
	}
	quantize := b.bits >= 1 && b.bits < 16
	levels := math.Exp2(float64(b.bits - 1))
	hold := max(b.downsample, 1)
	if !quantize && hold <= 1 {
		return
	}
	frames := len(samples) / channels
	for c := range channels {
		var held float64
		for f := range frames {
			idx := f*channels + c
			if f%hold == 0 {
				v := samples[idx]
				if quantize {
					v = math.Round(v*levels) / levels
				}
				held = v
			}
			samples[idx] = held
		}
	}
}

func clampUnit(v float64) float64 {
	return clampRange(v, 0, 1)
}

func clampRange(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
		return lo
	}
	return min(max(v, lo), hi)
}

type compressorEffect struct {
	thresholdDB, ratio, attackMs, releaseMs float64
	sidechain                               string
}

// Compressor returns a feed-forward peak compressor. Above thresholdDB dBFS, each channel's level rises only 1/ratio dB for every dB its input rises. The level it follows moves toward a louder peak over attackMs and back down over releaseMs milliseconds, where 0 or less reacts at once, and starts at silence on every ProcessSamples call like the other effects' state. A ratio of 1 or less, or a NaN or infinite parameter, leaves samples unchanged.
func Compressor(thresholdDB, ratio, attackMs, releaseMs float64) BusEffect {
	return compressorEffect{thresholdDB: thresholdDB, ratio: ratio, attackMs: attackMs, releaseMs: releaseMs}
}

// SidechainCompressor returns a feed-forward peak compressor keyed from another bus named sidechain in SoftwareMixer.
// When sidechain is empty it behaves like Compressor. In offline ProcessSamples (where no external bus signal is present), a non-empty sidechain keys on silence and leaves samples unchanged.
func SidechainCompressor(thresholdDB, ratio, attackMs, releaseMs float64, sidechain string) BusEffect {
	return compressorEffect{
		thresholdDB: thresholdDB,
		ratio:       ratio,
		attackMs:    attackMs,
		releaseMs:   releaseMs,
		sidechain:   sidechain,
	}
}

func compressorSmoothing(ms float64, sampleRate int) float64 {
	if ms <= 0 || sampleRate <= 0 {
		return 0
	}
	return math.Exp(-1000 / (ms * float64(sampleRate)))
}

func (c compressorEffect) ProcessSamples(s []float64, sampleRate, channels int) {
	if sampleRate <= 0 || channels <= 0 || len(s) < channels || !finite(c.thresholdDB) || !finite(c.ratio) || c.ratio <= 1 || !finite(c.attackMs) || !finite(c.releaseMs) {
		return
	}
	if c.sidechain != "" {
		// No external sidechain bus signal is active in single-buffer offline processing.
		return
	}
	attack, release := compressorSmoothing(c.attackMs, sampleRate), compressorSmoothing(c.releaseMs, sampleRate)
	threshold := math.Pow(10, clampRange(c.thresholdDB, -300, 300)/20)
	exponent := 1/c.ratio - 1
	env := make([]float64, channels)
	for i, x := range s {
		ch := i % channels
		level := math.Abs(x)
		k := release
		if level > env[ch] {
			k = attack
		}
		env[ch] = flushDenormal(level + k*(env[ch]-level))
		if env[ch] > threshold {
			s[i] = x * math.Pow(env[ch]/threshold, exponent)
		}
	}
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

type limiterEffect struct {
	ceilingDB float64
	releaseMs float64
	lookahead bool
}

// Limiter returns an effect that clips every sample to ceilingDB dBFS, so no sample's magnitude exceeds it. A NaN ceiling leaves samples unchanged.
func Limiter(ceilingDB float64) BusEffect { return limiterEffect{ceilingDB: ceilingDB} }

// LookaheadLimiter returns a true-peak-safe lookahead brickwall limiter with a 5ms lookahead window and exponential release over releaseMs milliseconds.
// It detects inter-sample peaks with a 4x polyphase windowed-sinc estimator, smoothly lowers gain across linked channels ahead of peaks, recovers over releaseMs, and clamps output to ceilingDB dBFS so no sample exceeds the ceiling.
// A non-finite ceilingDB or releaseMs, or a negative releaseMs, leaves samples unchanged.
func LookaheadLimiter(ceilingDB, releaseMs float64) BusEffect {
	return limiterEffect{ceilingDB: ceilingDB, releaseMs: releaseMs, lookahead: true}
}

func (l limiterEffect) ProcessSamples(s []float64, sampleRate, channels int) {
	if !l.lookahead {
		if math.IsNaN(l.ceilingDB) || math.IsInf(l.ceilingDB, 1) {
			return
		}
		ceiling := math.Pow(10, l.ceilingDB/20)
		if !finite(ceiling) {
			return
		}
		for i, x := range s {
			if x > ceiling {
				s[i] = ceiling
			} else if x < -ceiling {
				s[i] = -ceiling
			}
		}
		return
	}
	if sampleRate <= 0 || channels <= 0 || len(s) < channels || !finite(l.ceilingDB) || !finite(l.releaseMs) || l.releaseMs < 0 {
		return
	}
	ceiling := math.Pow(10, l.ceilingDB/20)
	if !finite(ceiling) {
		return
	}
	if ceiling <= 0 {
		clear(s)
		return
	}
	core := newLookaheadLimiterCore(ceiling, l.releaseMs, sampleRate, channels)
	frames := len(s) / channels
	look := core.lookahead
	frameBuf := make([]float64, channels)
	zeros := make([]float64, channels)
	// Latency-compensated offline pass: feed frames through lookahead and write aligned output.
	for f := range frames + look {
		var in []float64
		if f < frames {
			in = s[f*channels : (f+1)*channels]
		} else {
			in = zeros
		}
		core.stepFrame(in, frameBuf)
		if f >= look {
			outIdx := (f - look) * channels
			copy(s[outIdx:outIdx+channels], frameBuf)
		}
	}
}

// lanczos4Phases holds normalized 8-tap Lanczos-4 polyphase kernels for 4x oversampling at fractional offsets 0.25, 0.50 and 0.75.
var (
	lanczos4PhasesOnce sync.Once
	lanczos4Phases     [3][8]float64
)

func ensureLanczos4Phases() {
	lanczos4PhasesOnce.Do(func() {
		lanczos4Phases = computeLanczos4Phases()
	})
}

func computeLanczos4Phases() [3][8]float64 {
	var phases [3][8]float64
	fracs := [3]float64{0.25, 0.5, 0.75}
	for p, frac := range fracs {
		var sum float64
		for k := range 8 {
			// Sample indices relative to the center interval [3, 4]: x = (3 + frac) - k
			x := (3.0 + frac) - float64(k)
			var w float64
			if math.Abs(x) < 1e-12 {
				w = 1
			} else if math.Abs(x) < 4 {
				px := math.Pi * x
				px4 := px / 4.0
				w = (math.Sin(px) / px) * (math.Sin(px4) / px4)
			}
			phases[p][k] = w
			sum += w
		}
		for k := range 8 {
			phases[p][k] /= sum
		}
	}
	return phases
}

// lookaheadLimiterCore implements a zero-allocation, true-peak-safe linked-channel lookahead limiter.
type lookaheadLimiterCore struct {
	channels    int
	lookahead   int
	ceiling     float64
	attackCoeff float64
	relCoeff    float64
	gain        float64
	delayBuf    []float64 // lookahead * channels
	delayPos    int
	hist        []float64 // channels * 8 ring buffer for 4x true-peak FIR
	histPos     int
	dequeIdx    []int     // monotonic decreasing peak deque (indices)
	dequeVal    []float64 // monotonic decreasing peak deque (values)
	dequeHead   int
	dequeCount  int
	frameIndex  int
}

func newLookaheadLimiterCore(ceiling, releaseMs float64, sampleRate, channels int) *lookaheadLimiterCore {
	ensureLanczos4Phases()
	sr := min(sampleRate, maxEffectiveSampleRate)
	look := int(math.Round(0.005 * float64(sr)))
	if look < 8 {
		look = 8
	}
	if look > maxLookaheadFrames {
		look = maxLookaheadFrames
	}
	attackCoeff := math.Exp(-6.0 / float64(look))
	relCoeff := compressorSmoothing(releaseMs, sampleRate)
	return &lookaheadLimiterCore{
		channels:    channels,
		lookahead:   look,
		ceiling:     ceiling,
		attackCoeff: attackCoeff,
		relCoeff:    relCoeff,
		gain:        1,
		delayBuf:    make([]float64, look*channels),
		hist:        make([]float64, channels*8),
		dequeIdx:    make([]int, look),
		dequeVal:    make([]float64, look),
	}
}

func (c *lookaheadLimiterCore) detectTruePeak(ch int, sample float64) float64 {
	base := ch * 8
	c.hist[base+c.histPos] = sample
	peak := math.Abs(sample)
	for p := range 3 {
		var acc float64
		for k := range 8 {
			// Oldest sample is at (histPos+1)&7, newest is at histPos.
			idx := (c.histPos + 1 + k) & 7
			acc += lanczos4Phases[p][k] * c.hist[base+idx]
		}
		if a := math.Abs(acc); a > peak {
			peak = a
		}
	}
	return peak
}

func (c *lookaheadLimiterCore) pushPeak(val float64) float64 {
	capLen := c.lookahead
	// Drop expired front elements outside the lookahead window.
	for c.dequeCount > 0 && c.frameIndex-c.dequeIdx[c.dequeHead] >= capLen {
		c.dequeHead++
		if c.dequeHead >= capLen {
			c.dequeHead = 0
		}
		c.dequeCount--
	}
	// Pop back elements <= val to maintain monotonic decreasing order.
	for c.dequeCount > 0 {
		back := c.dequeHead + c.dequeCount - 1
		if back >= capLen {
			back -= capLen
		}
		if c.dequeVal[back] <= val {
			c.dequeCount--
		} else {
			break
		}
	}
	// Push new element at back.
	tail := c.dequeHead + c.dequeCount
	if tail >= capLen {
		tail -= capLen
	}
	c.dequeIdx[tail] = c.frameIndex
	c.dequeVal[tail] = val
	c.dequeCount++
	return c.dequeVal[c.dequeHead]
}

// stepFrame ingests one frame of length channels, updates the lookahead envelope, and writes the delayed, limited frame into out.
func (c *lookaheadLimiterCore) stepFrame(in, out []float64) {
	var framePeak float64
	for ch := range c.channels {
		tp := c.detectTruePeak(ch, in[ch])
		if tp > framePeak {
			framePeak = tp
		}
	}
	c.histPos = (c.histPos + 1) & 7

	winPeak := c.pushPeak(framePeak)
	c.frameIndex++

	targetGain := 1.0
	if winPeak > c.ceiling && winPeak > 0 {
		targetGain = c.ceiling / winPeak
	}
	if targetGain < c.gain {
		c.gain = targetGain + c.attackCoeff*(c.gain-targetGain)
	} else if c.relCoeff == 0 {
		c.gain = targetGain
	} else {
		c.gain = targetGain + c.relCoeff*(c.gain-targetGain)
	}

	dBase := c.delayPos * c.channels
	for ch := range c.channels {
		delayed := c.delayBuf[dBase+ch]
		c.delayBuf[dBase+ch] = in[ch]
		y := delayed * c.gain
		if y > c.ceiling {
			y = c.ceiling
		} else if y < -c.ceiling {
			y = -c.ceiling
		}
		out[ch] = y
	}
	c.delayPos++
	if c.delayPos >= c.lookahead {
		c.delayPos = 0
	}
}

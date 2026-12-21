package sound

import (
	"math"
	"math/bits"
	"sync"
	"sync/atomic"
)

const (
	// DefaultAnalyserFFTSize is the default FFT window length for Analyser.
	DefaultAnalyserFFTSize = 2048
	// MinAnalyserFFTSize is the minimum supported power-of-two FFT window length for Analyser.
	MinAnalyserFFTSize = 32
	// MaxAnalyserFFTSize is the maximum supported power-of-two FFT window length for Analyser.
	MaxAnalyserFFTSize = 16384
	// DefaultAnalyserSmoothing is the default exponential spectrum smoothing factor in [0, 1).
	DefaultAnalyserSmoothing float32 = 0.8
	// DefaultAnalyserMinDB is the default decibel floor mapped to 0 in normalized frequency data.
	DefaultAnalyserMinDB float32 = -100
	// DefaultAnalyserMaxDB is the default decibel ceiling mapped to 1 in normalized frequency data.
	DefaultAnalyserMaxDB float32 = -30
)

const maxAnalyserSmoothing = 0.999

// WindowFunc selects the time-domain window applied before computing an Analyser FFT.
type WindowFunc int

const (
	// WindowHann applies a periodic Hann window (default).
	WindowHann WindowFunc = iota
	// WindowBlackman applies a periodic Blackman window with lower sidelobes and a wider main lobe.
	WindowBlackman
	// WindowRect applies a rectangular (unweighted) window for exact Parseval energy conservation.
	WindowRect
)

// AnalyserOptions configures a real-time FFT spectrum, waveform, band-energy, and RMS/peak Analyser.
type AnalyserOptions struct {
	// FFTSize is the radix-2 FFT window length in frames, rounded and clamped to a power of two in
	// [MinAnalyserFFTSize, MaxAnalyserFFTSize] (32–16384; defaults to DefaultAnalyserFFTSize, 2048).
	FFTSize int
	// HopSize is the number of frames between consecutive FFT and smoothing updates (defaults to FFTSize/4, clamped to [1, FFTSize]). Updates run at fixed hop boundaries of the input stream, so the spectrum and its smoothing do not depend on how callers or mixers split audio into blocks.
	HopSize int
	// SampleRate is the stream sample rate in Hz used for direct Process/Push calls (defaults to 48000).
	// When attached to a SoftwareMixer or SoftwareVoice via StatefulBusEffect.Instance, the mixer's
	// actual sample rate is used automatically.
	SampleRate int
	// Channels is the interleaved channel count used for direct Process/Push calls (defaults to 2).
	// Multi-channel audio is downmixed to mono for FFT and waveform snapshots while RMS and Peak
	// measure across all channels. When attached via StatefulBusEffect.Instance, the stream's actual
	// channel count is used automatically.
	Channels int
	// Window selects the time-domain FFT window function (WindowHann by default).
	Window WindowFunc
	// Smoothing is the per-hop exponential smoothing factor in [0, 1) applied to linear FFT magnitudes once every HopSize frames, giving a time constant of -HopSize / (SampleRate * ln(Smoothing)) seconds.
	// When 0 and HasSmoothing is false, Smoothing defaults to DefaultAnalyserSmoothing (0.8).
	// Set HasSmoothing: true with Smoothing: 0 (or start from DefaultAnalyserOptions) to disable smoothing.
	Smoothing float32
	// HasSmoothing distinguishes an explicit Smoothing of 0 from an unset zero value.
	HasSmoothing bool
	// MinDB is the decibel floor mapped to 0 in FrequencyData and used as the finite silence floor in
	// FrequencyDataDB. When both MinDB and MaxDB are 0 (or MinDB >= MaxDB), defaults to DefaultAnalyserMinDB (-100).
	MinDB float32
	// MaxDB is the decibel ceiling mapped to 1 in FrequencyData. When both MinDB and MaxDB are 0
	// (or MinDB >= MaxDB), defaults to DefaultAnalyserMaxDB (-30). Setting a negative MinDB with MaxDB: 0
	// maps [MinDB, 0 dBFS] directly.
	MaxDB float32
}

// DefaultAnalyserOptions returns AnalyserOptions populated with Web Audio AnalyserNode-compatible defaults
// (2048-point Hann FFT with a 512-frame hop, 48 kHz stereo, 0.8 smoothing, -100 to -30 dB range).
func DefaultAnalyserOptions() AnalyserOptions {
	return AnalyserOptions{
		FFTSize:      DefaultAnalyserFFTSize,
		HopSize:      DefaultAnalyserFFTSize / 4,
		SampleRate:   defaultSoftwareSampleRate,
		Channels:     defaultSoftwareChannels,
		Window:       WindowHann,
		Smoothing:    DefaultAnalyserSmoothing,
		HasSmoothing: true,
		MinDB:        DefaultAnalyserMinDB,
		MaxDB:        DefaultAnalyserMaxDB,
	}
}

// Analyser performs real-time, zero-allocation pure-Go radix-2 FFT spectrum analysis, time-domain
// waveform capture, frequency-band energy metering, and linear RMS/peak metering.
//
// Analyser implements BusEffect, StatefulBusEffect, and EffectInstance as a bit-transparent
// pass-through tap attachable to any SoftwareMixer bus or SoftwareVoice, and also provides direct
// Push and PushMono entry points for standalone callers.
//
// Concurrency contract: each Analyser supports a single active audio producer at a time (one
// attached SoftwareMixer bus/SoftwareVoice EffectInstance or one goroutine calling Process, Push,
// or PushMono). Audio writes publish wait-free into a pre-allocated triple buffer so any number of
// concurrent readers on game or UI goroutines may call FrequencyData, FrequencyDataDB,
// TimeDomainData, AverageFrequency, BandEnergy, RMS, Peak, and Reset safely without data races
// and with zero heap allocations when supplied with reusable destination slices.
type Analyser struct {
	opts       AnalyserOptions
	resetEpoch atomic.Uint64
	exchange   atomic.Pointer[analyserExchange]
	direct     *analyserInstance
}

// Compile-time interface checks.
var (
	_ BusEffect         = (*Analyser)(nil)
	_ StatefulBusEffect = (*Analyser)(nil)
	_ EffectInstance    = (*Analyser)(nil)
)

// NewAnalyser creates a real-time Analyser configured with opts.
func NewAnalyser(opts AnalyserOptions) *Analyser {
	norm := normalizeAnalyserOptions(opts)
	a := &Analyser{opts: norm}
	ex := newAnalyserExchange(norm, norm.SampleRate, norm.Channels, &a.resetEpoch, 0)
	a.direct = newAnalyserInstance(norm, norm.SampleRate, norm.Channels, ex, &a.resetEpoch, 0)
	a.exchange.Store(ex)
	return a
}

func (a *Analyser) effectiveOptions() AnalyserOptions {
	if a.opts.FFTSize > 0 {
		return a.opts
	}
	return normalizeAnalyserOptions(a.opts)
}

// FFTSize returns the analyser's normalized power-of-two FFT window length in frames.
func (a *Analyser) FFTSize() int {
	if a == nil {
		return 0
	}
	if ex := a.exchange.Load(); ex != nil {
		return ex.fftSize
	}
	return a.opts.FFTSize
}

// FrequencyBinCount returns the number of frequency bins reported by FrequencyData and
// FrequencyDataDB (always FFTSize / 2).
func (a *Analyser) FrequencyBinCount() int {
	if a == nil {
		return 0
	}
	if ex := a.exchange.Load(); ex != nil {
		return ex.binCount
	}
	return a.opts.FFTSize / 2
}

// SampleRate returns the active stream sample rate in Hz.
func (a *Analyser) SampleRate() int {
	if a == nil {
		return 0
	}
	if ex := a.exchange.Load(); ex != nil {
		return ex.sampleRate
	}
	return a.opts.SampleRate
}

// Channels returns the active stream channel count.
func (a *Analyser) Channels() int {
	if a == nil {
		return 0
	}
	if ex := a.exchange.Load(); ex != nil {
		return ex.channels
	}
	return a.opts.Channels
}

// Instance creates a stateful, bit-transparent stream tap processor for sampleRate and channels,
// satisfying StatefulBusEffect. Audio samples pass through unmodified and analysis queries on a
// read the live output of the returned EffectInstance.
func (a *Analyser) Instance(sampleRate, channels int) EffectInstance {
	if a == nil || !validStreamConfig(sampleRate, channels) {
		return noopEffectInstance{}
	}
	opts := a.effectiveOptions()
	ep := a.resetEpoch.Load()
	ex := newAnalyserExchange(opts, sampleRate, channels, &a.resetEpoch, ep)
	inst := newAnalyserInstance(opts, sampleRate, channels, ex, &a.resetEpoch, ep)
	a.exchange.Store(ex)
	return inst
}

// Process analyzes an interleaved float32 PCM block without modifying a single bit of block,
// satisfying EffectInstance with zero heap allocations. Any incomplete trailing frame is ignored.
func (a *Analyser) Process(block []float32) {
	if a == nil || a.direct == nil || len(block) < a.direct.channels {
		return
	}
	switched := a.exchange.Load() != a.direct.ex
	if switched {
		a.direct.clearStateInPlace()
		a.direct.seenEpoch = a.resetEpoch.Load()
	}
	a.direct.Process(block)
	if switched {
		a.exchange.Store(a.direct.ex)
	}
}

// Push feeds interleaved float32 PCM samples directly into a without modifying interleaved,
// using a's configured channel count with zero heap allocations. Any incomplete trailing frame is ignored.
func (a *Analyser) Push(interleaved []float32) {
	a.Process(interleaved)
}

// PushMono feeds mono float32 PCM samples directly into a without modifying samples,
// with zero heap allocations.
func (a *Analyser) PushMono(samples []float32) {
	if a == nil || a.direct == nil || len(samples) == 0 {
		return
	}
	switched := a.exchange.Load() != a.direct.ex
	if switched {
		a.direct.clearStateInPlace()
		a.direct.seenEpoch = a.resetEpoch.Load()
	}
	a.direct.processMono(samples)
	if switched {
		a.exchange.Store(a.direct.ex)
	}
}

// ProcessSamples analyzes an interleaved float64 PCM buffer non-destructively (without modifying
// samples), satisfying BusEffect.
func (a *Analyser) ProcessSamples(samples []float64, sampleRate, channels int) {
	if a == nil || !validStreamConfig(sampleRate, channels) || len(samples) < channels {
		return
	}
	opts := a.effectiveOptions()
	ep := a.resetEpoch.Load()
	ex := newAnalyserExchange(opts, sampleRate, channels, &a.resetEpoch, ep)
	inst := newAnalyserInstance(opts, sampleRate, channels, ex, &a.resetEpoch, ep)
	a.exchange.Store(ex)
	const chunkFrames = 256
	buf := make([]float32, chunkFrames*channels)
	totalFrames := len(samples) / channels
	for off := 0; off < totalFrames; off += chunkFrames {
		n := min(chunkFrames, totalFrames-off)
		ns := n * channels
		src := samples[off*channels : (off+n)*channels]
		for i := range ns {
			buf[i] = float32(src[i])
		}
		inst.Process(buf[:ns])
	}
}

// Reset immediately clears all published query results to silence and schedules a lock-free,
// zero-allocation in-place reset of internal ring buffers and smoothing state on the next
// Process, Push, or PushMono call.
func (a *Analyser) Reset() {
	if a == nil {
		return
	}
	a.resetEpoch.Add(1)
}

// FrequencyData copies the latest smoothed frequency spectrum normalized to [0, 1] (mapped linearly
// from [MinDB, MaxDB]) into dst and returns the populated slice of length FrequencyBinCount().
// When cap(dst) >= FrequencyBinCount(), dst's backing array is reused with zero heap allocations.
func (a *Analyser) FrequencyData(dst []float32) []float32 {
	if a == nil {
		if dst == nil {
			return nil
		}
		return dst[:0]
	}
	ex := a.exchange.Load()
	if ex == nil {
		return dst[:0]
	}
	return ex.readFrequencyNorm(dst)
}

// FrequencyDataDB copies the latest smoothed frequency spectrum in decibels (dBFS, floored cleanly
// at MinDB so silence is always finite) into dst and returns the populated slice of length
// FrequencyBinCount(). When cap(dst) >= FrequencyBinCount(), dst's backing array is reused with
// zero heap allocations.
func (a *Analyser) FrequencyDataDB(dst []float32) []float32 {
	if a == nil {
		if dst == nil {
			return nil
		}
		return dst[:0]
	}
	ex := a.exchange.Load()
	if ex == nil {
		return dst[:0]
	}
	return ex.readFrequencyDB(dst)
}

// TimeDomainData copies the most recent FFTSize mono-downmixed time-domain samples in chronological
// order (oldest at index 0, newest at index FFTSize-1) into dst and returns the populated slice.
// When cap(dst) >= FFTSize(), dst's backing array is reused with zero heap allocations.
func (a *Analyser) TimeDomainData(dst []float32) []float32 {
	if a == nil {
		if dst == nil {
			return nil
		}
		return dst[:0]
	}
	ex := a.exchange.Load()
	if ex == nil {
		return dst[:0]
	}
	return ex.readTimeDomain(dst)
}

// AverageFrequency returns the arithmetic mean of all normalized [0, 1] frequency bins.
func (a *Analyser) AverageFrequency() float32 {
	if a == nil {
		return 0
	}
	ex := a.exchange.Load()
	if ex == nil {
		return 0
	}
	return ex.readAverageFrequency()
}

// BandEnergy returns the mean normalized [0, 1] energy across FFT bins whose center frequencies
// fall within [minHz, maxHz]. When [minHz, maxHz] is a valid narrow sub-bin interval inside
// [0, SampleRate/2) containing no bin center, it falls back to the nearest bin center. Invalid,
// non-finite, inverted, or out-of-range frequency bounds return 0 cleanly without allocating.
func (a *Analyser) BandEnergy(minHz, maxHz float64) float32 {
	if a == nil {
		return 0
	}
	ex := a.exchange.Load()
	if ex == nil {
		return 0
	}
	return ex.readBandEnergy(minHz, maxHz)
}

// RMS returns the linear root-mean-square amplitude (>= 0, finite) across all channels over the
// analysis window.
func (a *Analyser) RMS() float32 {
	if a == nil {
		return 0
	}
	ex := a.exchange.Load()
	if ex == nil {
		return 0
	}
	return ex.readRMS()
}

// Peak returns the linear peak absolute sample amplitude (>= 0, finite) across all channels over
// the analysis window.
func (a *Analyser) Peak() float32 {
	if a == nil {
		return 0
	}
	ex := a.exchange.Load()
	if ex == nil {
		return 0
	}
	return ex.readPeak()
}

func normalizeAnalyserOptions(opts AnalyserOptions) AnalyserOptions {
	if opts.SampleRate <= 0 {
		opts.SampleRate = defaultSoftwareSampleRate
	}
	if opts.Channels <= 0 {
		opts.Channels = defaultSoftwareChannels
	}
	if opts.Channels > maxAudioChannels {
		opts.Channels = maxAudioChannels
	}
	opts.FFTSize = normalizeAnalyserFFTSize(opts.FFTSize)
	if opts.HopSize <= 0 {
		opts.HopSize = opts.FFTSize / 4
	}
	opts.HopSize = min(opts.HopSize, opts.FFTSize)
	if opts.Window < WindowHann || opts.Window > WindowRect {
		opts.Window = WindowHann
	}

	sm := float64(opts.Smoothing)
	if opts.HasSmoothing {
		if !finite(sm) || sm < 0 {
			opts.Smoothing = 0
		} else if sm > maxAnalyserSmoothing {
			opts.Smoothing = maxAnalyserSmoothing
		}
	} else {
		if !finite(sm) || opts.Smoothing == 0 {
			opts.Smoothing = DefaultAnalyserSmoothing
		} else if sm < 0 {
			opts.Smoothing = 0
		} else if sm > maxAnalyserSmoothing {
			opts.Smoothing = maxAnalyserSmoothing
		}
	}
	opts.HasSmoothing = true

	minDB := float64(opts.MinDB)
	maxDB := float64(opts.MaxDB)
	if !finite(minDB) {
		minDB = float64(DefaultAnalyserMinDB)
	}
	if !finite(maxDB) {
		maxDB = float64(DefaultAnalyserMaxDB)
	}
	if minDB == 0 && maxDB == 0 {
		minDB = float64(DefaultAnalyserMinDB)
		maxDB = float64(DefaultAnalyserMaxDB)
	} else if minDB == 0 && maxDB < 0 {
		minDB = float64(DefaultAnalyserMinDB)
		if minDB >= maxDB {
			minDB = maxDB - 70
		}
	}
	if minDB >= maxDB {
		minDB = float64(DefaultAnalyserMinDB)
		maxDB = float64(DefaultAnalyserMaxDB)
	}
	opts.MinDB = float32(minDB)
	opts.MaxDB = float32(maxDB)
	return opts
}

func normalizeAnalyserFFTSize(n int) int {
	if n <= 0 {
		return DefaultAnalyserFFTSize
	}
	if n <= MinAnalyserFFTSize {
		return MinAnalyserFFTSize
	}
	if n >= MaxAnalyserFFTSize {
		return MaxAnalyserFFTSize
	}
	p := 1 << bits.Len(uint(n-1))
	lo := p >> 1
	if n-lo < p-n {
		return max(lo, MinAnalyserFFTSize)
	}
	return min(p, MaxAnalyserFFTSize)
}

func newAnalyserFFTPlan(n int, wf WindowFunc) *fftPlan {
	bins := n/2 + 1
	p := &fftPlan{
		n:          n,
		bins:       bins,
		window:     make([]float64, n),
		bitRev:     make([]int, n),
		twiddleCos: make([]float64, n/2),
		twiddleSin: make([]float64, n/2),
	}
	invN := 1.0 / float64(n)
	for i := range n {
		var w float64
		switch wf {
		case WindowRect:
			w = 1.0
		case WindowBlackman:
			phase := 2.0 * math.Pi * float64(i) * invN
			w = 0.42 - 0.5*math.Cos(phase) + 0.08*math.Cos(2.0*phase)
			if w < 0 {
				w = 0
			}
		default: // WindowHann
			w = 0.5 * (1.0 - math.Cos(2.0*math.Pi*float64(i)*invN))
		}
		p.window[i] = w
		p.windowSum += w
		p.windowPow += w * w
	}
	logN := bits.TrailingZeros(uint(n))
	for i := range n {
		p.bitRev[i] = int(bits.Reverse(uint(i)) >> (bits.UintSize - logN))
	}
	for k := range n / 2 {
		angle := -2.0 * math.Pi * float64(k) * invN
		p.twiddleCos[k] = math.Cos(angle)
		p.twiddleSin[k] = math.Sin(angle)
	}
	return p
}

type analyserSlot struct {
	freqNorm []float32
	freqDB   []float32
	timeDom  []float32
	avgFreq  float32
	rms      float32
	peak     float32
}

// analyserExchange is a wait-free SPSC triple buffer bridging the single audio writer
// and concurrent engine/UI readers (serialized among themselves via readMu without ever
// blocking the audio writer).
type analyserExchange struct {
	sampleRate int
	channels   int
	fftSize    int
	binCount   int
	minDB      float32
	resetEpoch *atomic.Uint64
	slots      [3]analyserSlot
	slotEpochs [3]uint64
	writeIdx   int // writer-only
	middle     atomic.Uint32
	readMu     sync.Mutex
	readIdx    int // protected by readMu
}

func newAnalyserExchange(opts AnalyserOptions, sampleRate, channels int, resetEpoch *atomic.Uint64, initialEpoch uint64) *analyserExchange {
	binCount := opts.FFTSize / 2
	ex := &analyserExchange{
		sampleRate: sampleRate,
		channels:   channels,
		fftSize:    opts.FFTSize,
		binCount:   binCount,
		minDB:      opts.MinDB,
		resetEpoch: resetEpoch,
		writeIdx:   0,
		readIdx:    2,
	}
	ex.middle.Store(1) // clean slot 1
	for i := range 3 {
		ex.slotEpochs[i] = initialEpoch
		db := make([]float32, binCount)
		for k := range db {
			db[k] = opts.MinDB
		}
		ex.slots[i] = analyserSlot{
			freqNorm: make([]float32, binCount),
			freqDB:   db,
			timeDom:  make([]float32, opts.FFTSize),
		}
	}
	return ex
}

func (ex *analyserExchange) acquireWriteSlot() *analyserSlot {
	return &ex.slots[ex.writeIdx]
}

func (ex *analyserExchange) publishWriteSlot(epoch uint64) {
	ex.slotEpochs[ex.writeIdx] = epoch
	prev := ex.middle.Swap(uint32(ex.writeIdx) | tripleDirtyBit)
	ex.writeIdx = int(prev & tripleSlotMask)
}

// lockRead acquires readMu, refreshes readIdx if a newer slot was published, and reports
// whether the current read slot is active (false when Reset ran more recently than Publish).
func (ex *analyserExchange) lockRead() (*analyserSlot, bool) {
	ex.readMu.Lock()
	if ex.middle.Load()&tripleDirtyBit != 0 {
		got := ex.middle.Swap(uint32(ex.readIdx))
		ex.readIdx = int(got & tripleSlotMask)
	}
	wantEpoch := uint64(0)
	if ex.resetEpoch != nil {
		wantEpoch = ex.resetEpoch.Load()
	}
	if ex.slotEpochs[ex.readIdx] < wantEpoch {
		return nil, false
	}
	return &ex.slots[ex.readIdx], true
}

func reuseFloat32Slice(dst []float32, n int) []float32 {
	if cap(dst) < n {
		return make([]float32, n)
	}
	return dst[:n]
}

func (ex *analyserExchange) readFrequencyNorm(dst []float32) []float32 {
	out := reuseFloat32Slice(dst, ex.binCount)
	slot, ok := ex.lockRead()
	if !ok {
		clear(out)
		ex.readMu.Unlock()
		return out
	}
	copy(out, slot.freqNorm)
	ex.readMu.Unlock()
	return out
}

func (ex *analyserExchange) readFrequencyDB(dst []float32) []float32 {
	out := reuseFloat32Slice(dst, ex.binCount)
	slot, ok := ex.lockRead()
	if !ok {
		minDB := ex.minDB
		for i := range out {
			out[i] = minDB
		}
		ex.readMu.Unlock()
		return out
	}
	copy(out, slot.freqDB)
	ex.readMu.Unlock()
	return out
}

func (ex *analyserExchange) readTimeDomain(dst []float32) []float32 {
	out := reuseFloat32Slice(dst, ex.fftSize)
	slot, ok := ex.lockRead()
	if !ok {
		clear(out)
		ex.readMu.Unlock()
		return out
	}
	copy(out, slot.timeDom)
	ex.readMu.Unlock()
	return out
}

func (ex *analyserExchange) readAverageFrequency() float32 {
	slot, ok := ex.lockRead()
	if !ok {
		ex.readMu.Unlock()
		return 0
	}
	v := slot.avgFreq
	ex.readMu.Unlock()
	return v
}

func (ex *analyserExchange) readBandEnergy(minHz, maxHz float64) float32 {
	if !finite(minHz) || !finite(maxHz) || minHz > maxHz || maxHz < 0 || ex.sampleRate <= 0 || ex.binCount <= 0 {
		return 0
	}
	nyquist := 0.5 * float64(ex.sampleRate)
	if minHz >= nyquist {
		return 0
	}
	loHz := max(minHz, 0)
	hiHz := min(maxHz, nyquist)
	binHz := float64(ex.sampleRate) / float64(ex.fftSize)

	loBin := int(math.Ceil(loHz / binHz))
	hiBin := int(math.Floor(hiHz / binHz))
	if loBin < 0 {
		loBin = 0
	}
	if hiBin >= ex.binCount {
		hiBin = ex.binCount - 1
	}
	if loBin > hiBin {
		// Narrow valid sub-bin query inside [0, nyquist): sample nearest bin center.
		nearest := int(math.Round(0.5 * (loHz + hiHz) / binHz))
		if nearest < 0 {
			nearest = 0
		} else if nearest >= ex.binCount {
			nearest = ex.binCount - 1
		}
		loBin, hiBin = nearest, nearest
	}

	slot, ok := ex.lockRead()
	if !ok {
		ex.readMu.Unlock()
		return 0
	}
	var sum float64
	for k := loBin; k <= hiBin; k++ {
		sum += float64(slot.freqNorm[k])
	}
	ex.readMu.Unlock()
	return float32(sum / float64(hiBin-loBin+1))
}

func (ex *analyserExchange) readRMS() float32 {
	slot, ok := ex.lockRead()
	if !ok {
		ex.readMu.Unlock()
		return 0
	}
	v := slot.rms
	ex.readMu.Unlock()
	return v
}

func (ex *analyserExchange) readPeak() float32 {
	slot, ok := ex.lockRead()
	if !ok {
		ex.readMu.Unlock()
		return 0
	}
	v := slot.peak
	ex.readMu.Unlock()
	return v
}

type analyserInstance struct {
	opts       AnalyserOptions
	sampleRate int
	channels   int
	ex         *analyserExchange
	resetEpoch *atomic.Uint64
	seenEpoch  uint64

	plan     *fftPlan
	fftN     int
	ringMask int
	binCount int

	ringMono []float32
	ringSq   []float64
	ringPeak []float64
	ringPos  int
	filled   int
	hopCount int

	fftRe    []float64
	fftIm    []float64
	smoothed []float64
	magDB    []float32
	magNorm  []float32
	avgFreq  float32
	rms      float32
	peak     float32
}

func newAnalyserInstance(opts AnalyserOptions, sampleRate, channels int, ex *analyserExchange, resetEpoch *atomic.Uint64, initialEpoch uint64) *analyserInstance {
	plan := newAnalyserFFTPlan(opts.FFTSize, opts.Window)
	binCount := opts.FFTSize / 2
	inst := &analyserInstance{
		opts:       opts,
		sampleRate: sampleRate,
		channels:   channels,
		ex:         ex,
		resetEpoch: resetEpoch,
		seenEpoch:  initialEpoch,
		plan:       plan,
		fftN:       opts.FFTSize,
		ringMask:   opts.FFTSize - 1,
		binCount:   binCount,
		ringMono:   make([]float32, opts.FFTSize),
		ringSq:     make([]float64, opts.FFTSize),
		ringPeak:   make([]float64, opts.FFTSize),
		fftRe:      make([]float64, opts.FFTSize),
		fftIm:      make([]float64, opts.FFTSize),
		smoothed:   make([]float64, binCount),
		magDB:      make([]float32, binCount),
		magNorm:    make([]float32, binCount),
	}
	for k := range inst.magDB {
		inst.magDB[k] = opts.MinDB
	}
	return inst
}

func (a *analyserInstance) clearStateInPlace() {
	clear(a.ringMono)
	clear(a.ringSq)
	clear(a.ringPeak)
	a.ringPos = 0
	a.filled = 0
	a.hopCount = 0
	clear(a.fftRe)
	clear(a.fftIm)
	clear(a.smoothed)
	clear(a.magNorm)
	for k := range a.magDB {
		a.magDB[k] = a.opts.MinDB
	}
	a.avgFreq = 0
	a.rms = 0
	a.peak = 0
}

func (a *analyserInstance) syncReset() {
	if a.resetEpoch != nil {
		if ep := a.resetEpoch.Load(); ep != a.seenEpoch {
			a.clearStateInPlace()
			a.seenEpoch = ep
		}
	}
}

// Process analyzes block non-destructively with zero heap allocations.
func (a *analyserInstance) Process(block []float32) {
	ch := a.channels
	if ch <= 0 || len(block) < ch {
		return
	}
	a.syncReset()

	frames := len(block) / ch
	if ch == 1 {
		for f := range frames {
			x := sanitizePCM64(float64(block[f]))
			a.writeFrame(x, x*x, math.Abs(x))
		}
	} else {
		invCh := 1.0 / float64(ch)
		for f := range frames {
			base := f * ch
			var monoSum, sqSum, pk float64
			for c := range ch {
				x := sanitizePCM64(float64(block[base+c]))
				monoSum += x
				sqSum += x * x
				if ax := math.Abs(x); ax > pk {
					pk = ax
				}
			}
			a.writeFrame(monoSum*invCh, sqSum*invCh, pk)
		}
	}

	a.publish()
}

func (a *analyserInstance) processMono(samples []float32) {
	if len(samples) == 0 {
		return
	}
	a.syncReset()

	for _, v := range samples {
		x := sanitizePCM64(float64(v))
		a.writeFrame(x, x*x, math.Abs(x))
	}

	a.publish()
}

// writeFrame appends one frame to the rings and runs the FFT and one smoothing step at every HopSize boundary, tying the update rate to the stream position instead of the block size.
func (a *analyserInstance) writeFrame(mono, sq, pk float64) {
	pos := a.ringPos
	a.ringMono[pos] = float32(mono)
	a.ringSq[pos] = sq
	a.ringPeak[pos] = pk
	a.ringPos = (pos + 1) & a.ringMask
	if a.filled < a.fftN {
		a.filled++
	}
	a.hopCount++
	if a.hopCount >= a.opts.HopSize {
		a.hopCount = 0
		a.computeSpectrum()
	}
}

// computeSpectrum runs the windowed FFT over the current ring contents and applies one smoothing step.
func (a *analyserInstance) computeSpectrum() {
	fftN := a.fftN
	binCount := a.binCount
	pos := a.ringPos
	win := a.plan.window

	// Copy chronological ring samples into windowed FFT input.
	for i := range fftN {
		idx := (pos + i) & a.ringMask
		a.fftRe[i] = float64(a.ringMono[idx]) * win[i]
		a.fftIm[i] = 0
	}
	a.plan.forward(a.fftRe, a.fftIm)

	invSum := 1.0 / a.plan.windowSum
	twoInvSum := 2.0 * invSum
	smooth := float64(a.opts.Smoothing)
	oneMinusSmooth := 1.0 - smooth
	minDB := float64(a.opts.MinDB)
	maxDB := float64(a.opts.MaxDB)
	invRange := 1.0 / (maxDB - minDB)

	var sumNorm float64
	for k := range binCount {
		rawMag := math.Hypot(a.fftRe[k], a.fftIm[k])
		scale := twoInvSum
		if k == 0 {
			scale = invSum
		}
		mag := rawMag * scale
		if !finite(mag) || mag < 0 {
			mag = 0
		}
		sm := smooth*a.smoothed[k] + oneMinusSmooth*mag
		if !finite(sm) || sm < 1e-30 {
			sm = 0
		}
		a.smoothed[k] = sm

		db := minDB
		if sm > 0 {
			db = 20.0 * math.Log10(sm)
			if !finite(db) || db < minDB {
				db = minDB
			}
		}
		a.magDB[k] = float32(db)

		norm := (db - minDB) * invRange
		if norm < 0 {
			norm = 0
		} else if norm > 1 {
			norm = 1
		}
		a.magNorm[k] = float32(norm)
		sumNorm += norm
	}
	a.avgFreq = float32(sumNorm / float64(binCount))
}

// publish computes RMS and Peak over the ring and publishes them with the latest spectrum and waveform.
func (a *analyserInstance) publish() {
	fftN := a.fftN
	pos := a.ringPos

	// Compute window RMS and Peak over the active samples in the ring buffer (no subtraction drift).
	var sqTotal, peakMax float64
	if a.filled > 0 {
		if a.filled == fftN {
			for i := range fftN {
				sqTotal += a.ringSq[i]
				if p := a.ringPeak[i]; p > peakMax {
					peakMax = p
				}
			}
		} else {
			for i := range a.filled {
				sqTotal += a.ringSq[i]
				if p := a.ringPeak[i]; p > peakMax {
					peakMax = p
				}
			}
		}
		a.rms = float32(math.Sqrt(sqTotal / float64(a.filled)))
		a.peak = float32(peakMax)
	} else {
		a.rms = 0
		a.peak = 0
	}

	// Publish into the triple buffer slot without allocating or locking.
	slot := a.ex.acquireWriteSlot()
	copy(slot.freqNorm, a.magNorm)
	copy(slot.freqDB, a.magDB)
	tail := fftN - pos
	copy(slot.timeDom[:tail], a.ringMono[pos:])
	copy(slot.timeDom[tail:], a.ringMono[:pos])
	slot.avgFreq = a.avgFreq
	slot.rms = a.rms
	slot.peak = a.peak
	a.ex.publishWriteSlot(a.seenEpoch)
}

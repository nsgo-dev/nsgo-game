package sound

import (
	"math"
	"math/bits"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// MinMeterDB is the finite floor in dBFS / LUFS reported for silence or sub-floor levels.
	MinMeterDB = -120.0

	minAnalyzerFFTSize = 256
	maxAnalyzerFFTSize = 4096
	defAnalyzerFFTSize = 1024
	defAnalyzerBands   = 16
	defBandMinHz       = 20.0
	defBandMaxHz       = 20000.0
	defOnsetThreshold  = 1.5
	defOnsetFloor      = 0.05
	defOnsetCooldownMs = 50.0
	defVisemeAttackMs  = 25.0
	defVisemeReleaseMs = 75.0
	defVisemeFPS       = 60.0

	// Loudness sub-block granularity (10ms): 10 = 100ms RMS/peak, 40 = 400ms momentary LUFS, 300 = 3s short-term LUFS.
	meterSubBlockSec    = 0.010
	rmsWindowBlocks     = 10
	momentaryLUFSBlocks = 40
	shortTermLUFSBlocks = 300
	onsetHistoryLen     = 16

	tripleSlotMask uint32 = 3
	tripleDirtyBit uint32 = 4
)

// Viseme identifies one of the 15 standard Oculus/OVRLipSync speech mouth shapes.
type Viseme uint8

const (
	// VisemeSil represents silence or a closed neutral mouth.
	VisemeSil Viseme = iota
	// VisemePP represents bilabial plosives and nasals (p, b, m).
	VisemePP
	// VisemeFF represents labiodental fricatives (f, v).
	VisemeFF
	// VisemeTH represents dental fricatives (th).
	VisemeTH
	// VisemeDD represents alveolar stops (d, t).
	VisemeDD
	// VisemeKK represents velar stops (k, g).
	VisemeKK
	// VisemeCH represents postalveolar affricates and fricatives (ch, j, sh).
	VisemeCH
	// VisemeSS represents alveolar sibilants (s, z).
	VisemeSS
	// VisemeNN represents alveolar nasals and laterals (n, l).
	VisemeNN
	// VisemeRR represents rhotic approximants (r).
	VisemeRR
	// VisemeAA represents open vowels (a).
	VisemeAA
	// VisemeE represents mid-front vowels (e).
	VisemeE
	// VisemeIH represents close-front vowels (i).
	VisemeIH
	// VisemeOH represents mid-back rounded vowels (o).
	VisemeOH
	// VisemeOU represents close-back rounded vowels (u).
	VisemeOU
	// VisemeCount is the number of standard Viseme values.
	VisemeCount
)

var visemeNames = [VisemeCount]string{
	VisemeSil: "sil",
	VisemePP:  "PP",
	VisemeFF:  "FF",
	VisemeTH:  "TH",
	VisemeDD:  "DD",
	VisemeKK:  "kk",
	VisemeCH:  "CH",
	VisemeSS:  "SS",
	VisemeNN:  "nn",
	VisemeRR:  "RR",
	VisemeAA:  "aa",
	VisemeE:   "E",
	VisemeIH:  "ih",
	VisemeOH:  "oh",
	VisemeOU:  "ou",
}

// String returns the canonical viseme identifier ("sil", "PP", "FF", "TH", "DD", "kk", "CH", "SS", "nn", "RR", "aa", "E", "ih", "oh", or "ou").
func (v Viseme) String() string {
	if v < VisemeCount {
		return visemeNames[v]
	}
	return visemeNames[VisemeSil]
}

// ParseViseme parses a canonical viseme identifier (exact match against Viseme.String()).
func ParseViseme(name string) (Viseme, bool) {
	for i := range VisemeCount {
		if visemeNames[i] == name {
			return i, true
		}
	}
	return VisemeSil, false
}

// AllVisemes returns all 15 standard visemes in canonical order.
func AllVisemes() [VisemeCount]Viseme {
	var out [VisemeCount]Viseme
	for i := range VisemeCount {
		out[i] = i
	}
	return out
}

// VisemeWeights holds smoothed normalized weights for all 15 standard visemes along with
// continuous jaw opening, speech envelope, and the dominant viseme for one analysis frame.
type VisemeWeights struct {
	// Weights holds per-viseme activation weights in [0, 1] indexed by Viseme.
	Weights [VisemeCount]float32
	// JawOpen is the continuous jaw-open amount in [0, 1].
	JawOpen float32
	// Envelope is the smoothed speech band amplitude envelope in [0, 1].
	Envelope float32
	// Dominant is the viseme with the largest weight.
	Dominant Viseme
}

// SilenceVisemeWeights returns a resting silence VisemeWeights (VisemeSil = 1, JawOpen = 0).
func SilenceVisemeWeights() VisemeWeights {
	var w VisemeWeights
	w.Weights[VisemeSil] = 1
	w.Dominant = VisemeSil
	return w
}

// Weight returns the weight for viseme v, or 0 if v is out of range.
func (w VisemeWeights) Weight(v Viseme) float32 {
	if v < VisemeCount {
		return w.Weights[v]
	}
	return 0
}

// WeightByName returns the weight for a canonical viseme name ("sil" .. "ou") or "JawOpen" / "jawOpen".
func (w VisemeWeights) WeightByName(name string) (float32, bool) {
	if name == "JawOpen" || name == "jawOpen" {
		return w.JawOpen, true
	}
	if v, ok := ParseViseme(name); ok {
		return w.Weights[v], true
	}
	return 0, false
}

// LerpVisemeWeights linearly interpolates between a and b at t clamped to [0, 1] and recomputes Dominant.
func LerpVisemeWeights(a, b VisemeWeights, t float32) VisemeWeights {
	if !(t > 0) {
		return a
	}
	if t >= 1 {
		return b
	}
	var out VisemeWeights
	inv := 1 - t
	var bestV Viseme
	var bestW float32 = -1
	for i := range VisemeCount {
		v := a.Weights[i]*inv + b.Weights[i]*t
		out.Weights[i] = v
		if v > bestW {
			bestW = v
			bestV = i
		}
	}
	out.JawOpen = a.JawOpen*inv + b.JawOpen*t
	out.Envelope = a.Envelope*inv + b.Envelope*t
	out.Dominant = bestV
	return out
}

// VisemeFrame is one time-stamped viseme sample in a VisemeTrack.
type VisemeFrame struct {
	Time    time.Duration
	Weights VisemeWeights
}

// VisemeTrack is a deterministic, time-indexed viseme curve precomputed from PCM audio
// for cutscene scrubbing/seeking and visual novel portrait lip-sync.
type VisemeTrack struct {
	FPS      float64
	Duration time.Duration
	Frames   []VisemeFrame
}

// Sample evaluates t at timestamp at using linear interpolation between adjacent frames.
// Timestamps outside [0, Duration] or on an empty track return SilenceVisemeWeights().
func (t VisemeTrack) Sample(at time.Duration) VisemeWeights {
	n := len(t.Frames)
	if n == 0 || at < 0 {
		return SilenceVisemeWeights()
	}
	if t.Duration > 0 && at > t.Duration {
		return SilenceVisemeWeights()
	}
	if n == 1 || at <= t.Frames[0].Time {
		return t.Frames[0].Weights
	}
	if at >= t.Frames[n-1].Time {
		return t.Frames[n-1].Weights
	}
	// Binary search for the first frame with Time > at.
	lo, hi := 0, n-1
	for lo+1 < hi {
		mid := int(uint(lo+hi) >> 1)
		if t.Frames[mid].Time <= at {
			lo = mid
		} else {
			hi = mid
		}
	}
	a := t.Frames[lo]
	b := t.Frames[hi]
	span := b.Time - a.Time
	if span <= 0 {
		return a.Weights
	}
	frac := float32(float64(at-a.Time) / float64(span))
	return LerpVisemeWeights(a.Weights, b.Weights, frac)
}

// AnalyzerOptions configures a real-time audio Analyzer.
type AnalyzerOptions struct {
	// FFTSize is the Hann-windowed radix-2 FFT length, clamped to a power of two in [256, 4096] (defaults to 1024).
	FFTSize int
	// HopSize is the number of frames between consecutive FFT analyses (defaults to FFTSize/4, clamped to [1, FFTSize]).
	HopSize int
	// BandCount is the number of logarithmic frequency bands when BandEdgesHz is empty (defaults to 16).
	BandCount int
	// BandMinHz is the lowest frequency edge in Hz for auto-generated logarithmic bands (defaults to 20).
	BandMinHz float64
	// BandMaxHz is the highest frequency edge in Hz for auto-generated logarithmic bands (defaults to 20000, clamped to Nyquist).
	BandMaxHz float64
	// BandEdgesHz optionally overrides BandCount/BandMinHz/BandMaxHz with explicit ascending frequency edges in Hz (at least 2 values).
	BandEdgesHz []float64
	// SampleRate is the default stream sample rate in Hz used by direct Analyzer.Process calls (defaults to 48000).
	// When installed on a mixer via StatefulBusEffect.Instance, the mixer's actual sample rate is used.
	SampleRate int
	// Channels is the default channel count used by direct Analyzer.Process calls (defaults to 2).
	// When installed on a mixer via StatefulBusEffect.Instance, the mixer's actual channel count is used.
	Channels int
	// SpectrumSmoothing is the exponential smoothing factor in [0, 1) applied to Magnitudes and Bands (0 disables smoothing for exact single-window readings).
	SpectrumSmoothing float64
	// OnsetThreshold is the adaptive multiplier above the running spectral-flux mean required to trigger an onset (<= 0 defaults to 1.5).
	OnsetThreshold float64
	// OnsetFloor is the minimum spectral flux value required to trigger an onset (<= 0 defaults to 0.05).
	OnsetFloor float64
	// OnsetCooldownMs is the minimum refractory period in milliseconds between consecutive onsets (<= 0 defaults to 50).
	OnsetCooldownMs float64
	// VisemeAttackMs is the attack smoothing time constant in milliseconds for viseme weights (defaults to 25; negative snaps immediately).
	VisemeAttackMs float64
	// VisemeReleaseMs is the release smoothing time constant in milliseconds for viseme weights (defaults to 75; negative snaps immediately).
	VisemeReleaseMs float64
}

// AnalyzerSnapshot is an immutable point-in-time reading produced by an Analyzer.
type AnalyzerSnapshot struct {
	// SampleRate is the analyzed stream's sample rate in Hz.
	SampleRate int
	// Channels is the analyzed stream's channel count.
	Channels int
	// FFTSize is the FFT window length in frames.
	FFTSize int
	// Sequence increments monotonically every time the analyzer publishes an updated snapshot.
	Sequence uint64
	// Magnitudes holds single-sided Hann-normalized linear FFT magnitudes of length FFTSize/2 + 1.
	// A bin-centered sine wave of amplitude A produces Magnitudes[bin] ≈ A.
	Magnitudes []float32
	// Bands holds Parseval-normalized RMS energy per configured frequency band.
	Bands []float32
	// BandEdgesHz holds the len(Bands)+1 band edge frequencies in Hz.
	BandEdgesHz []float32
	// OnsetFlux is the latest half-wave rectified spectral flux.
	OnsetFlux float32
	// Onset reports whether the most recent FFT hop exceeded the adaptive onset threshold.
	Onset bool
	// OnsetCount is the cumulative number of detected onsets since analyzer creation or Reset.
	OnsetCount uint64
	// ChannelRMSDB holds per-channel sliding-window RMS level in dBFS (MinMeterDB on silence).
	ChannelRMSDB []float32
	// ChannelPeakDB holds per-channel sliding-window 4x oversampled true-peak level in dBFS (MinMeterDB on silence).
	ChannelPeakDB []float32
	// RMSDB is the combined multi-channel RMS level in dBFS.
	RMSDB float32
	// TruePeakDB is the maximum 4x oversampled true-peak level across all channels in dBFS.
	TruePeakDB float32
	// MomentaryLUFS is the ITU-R BS.1770 K-weighted 400ms loudness in LUFS (MinMeterDB on silence).
	MomentaryLUFS float32
	// ShortTermLUFS is the ITU-R BS.1770 K-weighted 3s loudness in LUFS (MinMeterDB on silence).
	ShortTermLUFS float32
	// Visemes holds smoothed standard viseme weights, JawOpen, and speech envelope.
	Visemes VisemeWeights
}

// BinFrequency returns the center frequency in Hz of FFT bin index bin, or 0 if invalid.
func (s AnalyzerSnapshot) BinFrequency(bin int) float64 {
	if s.SampleRate <= 0 || s.FFTSize <= 0 || bin < 0 || bin >= len(s.Magnitudes) {
		return 0
	}
	return float64(bin) * float64(s.SampleRate) / float64(s.FFTSize)
}

// PeakFrequency returns the quadratically interpolated frequency in Hz of the strongest non-DC FFT bin,
// or 0 when the spectrum is empty or silent.
func (s AnalyzerSnapshot) PeakFrequency() float64 {
	if s.SampleRate <= 0 || s.FFTSize <= 0 || len(s.Magnitudes) < 3 {
		return 0
	}
	bestBin := -1
	var bestMag float32
	for i := 1; i < len(s.Magnitudes); i++ {
		if s.Magnitudes[i] > bestMag {
			bestMag = s.Magnitudes[i]
			bestBin = i
		}
	}
	if bestBin < 0 || bestMag <= 1e-7 {
		return 0
	}
	delta := 0.0
	if bestBin > 1 && bestBin+1 < len(s.Magnitudes) {
		a := float64(s.Magnitudes[bestBin-1])
		b := float64(s.Magnitudes[bestBin])
		c := float64(s.Magnitudes[bestBin+1])
		if denom := a - 2*b + c; math.Abs(denom) > 1e-12 {
			delta = 0.5 * (a - c) / denom
			delta = clampRange(delta, -0.5, 0.5)
		}
	}
	return (float64(bestBin) + delta) * float64(s.SampleRate) / float64(s.FFTSize)
}

// MagnitudeDB returns Magnitudes[bin] converted to dBFS (clamped at MinMeterDB).
func (s AnalyzerSnapshot) MagnitudeDB(bin int) float32 {
	if bin < 0 || bin >= len(s.Magnitudes) {
		return MinMeterDB
	}
	return linearToDB32(float64(s.Magnitudes[bin]))
}

// Analyzer performs real-time, zero-allocation audio analysis (Hann-windowed radix-2 FFT spectrum,
// logarithmic band energies, spectral-flux onset detection, per-channel RMS and 4x true-peak,
// ITU-R BS.1770 K-weighted momentary/short-term LUFS, and speech viseme estimation).
//
// Analyzer implements BusEffect, StatefulBusEffect, and EffectInstance as a non-destructive tap:
// audio samples pass through unmodified while analysis results are published lock-free into a
// pre-allocated triple buffer for wait-free, race-free Snapshot reads on the engine goroutine.
type Analyzer struct {
	opts       AnalyzerOptions
	resetEpoch atomic.Uint64
	exchange   atomic.Pointer[analyzerExchange]
	direct     *analyzerInstance
}

// NewAnalyzer creates a real-time audio Analyzer configured with opts.
func NewAnalyzer(opts AnalyzerOptions) *Analyzer {
	norm := normalizeAnalyzerOptions(opts)
	a := &Analyzer{opts: norm}
	ex := newAnalyzerExchange(norm, norm.SampleRate, norm.Channels, &a.resetEpoch, 0)
	a.direct = newAnalyzerInstance(norm, norm.SampleRate, norm.Channels, ex, &a.resetEpoch, 0)
	a.exchange.Store(ex)
	return a
}

// Instance creates a stateful stream tap processor for sampleRate and channels, satisfying StatefulBusEffect.
// Audio samples pass through unmodified and snapshots published by the returned EffectInstance are read via a.Snapshot().
func (a *Analyzer) Instance(sampleRate, channels int) EffectInstance {
	if a == nil {
		return noopEffectInstance{}
	}
	if !validStreamConfig(sampleRate, channels) {
		return noopEffectInstance{}
	}
	ep := a.resetEpoch.Load()
	ex := newAnalyzerExchange(a.opts, sampleRate, channels, &a.resetEpoch, ep)
	inst := newAnalyzerInstance(a.opts, sampleRate, channels, ex, &a.resetEpoch, ep)
	a.exchange.Store(ex)
	return inst
}

// Process analyzes an interleaved float32 PCM block in place (without modifying block) using a's
// configured SampleRate and Channels, with zero heap allocations.
func (a *Analyzer) Process(block []float32) {
	if a == nil || a.direct == nil {
		return
	}
	a.direct.Process(block)
}

// ProcessSamples analyzes an interleaved float64 PCM buffer non-destructively (without modifying samples)
// and publishes the resulting snapshot, satisfying BusEffect.
func (a *Analyzer) ProcessSamples(samples []float64, sampleRate, channels int) {
	if a == nil || !validStreamConfig(sampleRate, channels) || len(samples) < channels {
		return
	}
	ep := a.resetEpoch.Load()
	ex := newAnalyzerExchange(a.opts, sampleRate, channels, &a.resetEpoch, ep)
	inst := newAnalyzerInstance(a.opts, sampleRate, channels, ex, &a.resetEpoch, ep)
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

// Reset clears the analyzer's published snapshot immediately and schedules a lock-free,
// zero-allocation in-place reset of any attached or standalone stream processor on its next Process call.
func (a *Analyzer) Reset() {
	if a == nil {
		return
	}
	a.resetEpoch.Add(1)
}

// Snapshot returns a thread-safe, owned copy of the latest analysis snapshot.
func (a *Analyzer) Snapshot() AnalyzerSnapshot {
	var snap AnalyzerSnapshot
	a.SnapshotInto(&snap)
	return snap
}

// SnapshotInto copies the latest analysis snapshot into dst, reusing dst's slice backing arrays
// so repeated engine-goroutine reads perform zero heap allocations.
func (a *Analyzer) SnapshotInto(dst *AnalyzerSnapshot) {
	if dst == nil {
		return
	}
	if a == nil {
		*dst = AnalyzerSnapshot{
			RMSDB:         MinMeterDB,
			TruePeakDB:    MinMeterDB,
			MomentaryLUFS: MinMeterDB,
			ShortTermLUFS: MinMeterDB,
			Visemes:       SilenceVisemeWeights(),
		}
		return
	}
	ex := a.exchange.Load()
	if ex == nil {
		return
	}
	ex.readInto(dst)
}

func normalizeAnalyzerOptions(opts AnalyzerOptions) AnalyzerOptions {
	if opts.SampleRate <= 0 {
		opts.SampleRate = defaultSoftwareSampleRate
	}
	if opts.Channels <= 0 {
		opts.Channels = defaultSoftwareChannels
	}
	if opts.Channels > maxAudioChannels {
		opts.Channels = maxAudioChannels
	}
	opts.FFTSize = normalizeFFTSize(opts.FFTSize)
	if opts.HopSize <= 0 {
		opts.HopSize = opts.FFTSize / 4
	}
	if opts.HopSize < 1 {
		opts.HopSize = 1
	}
	if opts.HopSize > opts.FFTSize {
		opts.HopSize = opts.FFTSize
	}
	if len(opts.BandEdgesHz) >= 2 {
		edges := make([]float64, len(opts.BandEdgesHz))
		copy(edges, opts.BandEdgesHz)
		opts.BandEdgesHz = edges
		opts.BandCount = len(edges) - 1
	} else {
		opts.BandEdgesHz = nil
		if opts.BandCount <= 0 {
			opts.BandCount = defAnalyzerBands
		}
		if maxBands := opts.FFTSize / 2; opts.BandCount > maxBands {
			opts.BandCount = maxBands
		}
		if opts.BandMinHz <= 0 || !finite(opts.BandMinHz) {
			opts.BandMinHz = defBandMinHz
		}
		if opts.BandMaxHz <= 0 || !finite(opts.BandMaxHz) {
			opts.BandMaxHz = defBandMaxHz
		}
	}
	if !finite(opts.SpectrumSmoothing) || opts.SpectrumSmoothing < 0 {
		opts.SpectrumSmoothing = 0
	} else if opts.SpectrumSmoothing >= 0.999 {
		opts.SpectrumSmoothing = 0.999
	}
	if !finite(opts.OnsetThreshold) || opts.OnsetThreshold <= 0 {
		opts.OnsetThreshold = defOnsetThreshold
	}
	if !finite(opts.OnsetFloor) || opts.OnsetFloor <= 0 {
		opts.OnsetFloor = defOnsetFloor
	}
	if !finite(opts.OnsetCooldownMs) || opts.OnsetCooldownMs <= 0 {
		opts.OnsetCooldownMs = defOnsetCooldownMs
	}
	if !finite(opts.VisemeAttackMs) || opts.VisemeAttackMs == 0 {
		opts.VisemeAttackMs = defVisemeAttackMs
	}
	if !finite(opts.VisemeReleaseMs) || opts.VisemeReleaseMs == 0 {
		opts.VisemeReleaseMs = defVisemeReleaseMs
	}
	return opts
}

func normalizeFFTSize(n int) int {
	if n <= 0 {
		return defAnalyzerFFTSize
	}
	if n <= minAnalyzerFFTSize {
		return minAnalyzerFFTSize
	}
	if n >= maxAnalyzerFFTSize {
		return maxAnalyzerFFTSize
	}
	// Round to nearest power of two.
	p := 1 << (bits.Len(uint(n - 1)))
	lo := p >> 1
	if n-lo < p-n {
		return max(lo, minAnalyzerFFTSize)
	}
	return min(p, maxAnalyzerFFTSize)
}

// analyzerExchange is a wait-free SPSC triple buffer bridging the audio thread (single writer)
// and engine goroutine readers (serialized among themselves via readMu without ever blocking the writer).
type analyzerExchange struct {
	sampleRate  int
	channels    int
	fftSize     int
	bandEdgesHz []float32
	resetEpoch  *atomic.Uint64
	slots       [3]AnalyzerSnapshot
	slotEpochs  [3]uint64
	writeIdx    int // writer-only
	middle      atomic.Uint32
	readMu      sync.Mutex
	readIdx     int // protected by readMu
}

func newAnalyzerExchange(opts AnalyzerOptions, sampleRate, channels int, resetEpoch *atomic.Uint64, initialEpoch uint64) *analyzerExchange {
	bins := opts.FFTSize/2 + 1
	edges := buildBandEdges(opts, sampleRate)
	bandCount := len(edges) - 1
	ex := &analyzerExchange{
		sampleRate:  sampleRate,
		channels:    channels,
		fftSize:     opts.FFTSize,
		bandEdgesHz: edges,
		resetEpoch:  resetEpoch,
		writeIdx:    0,
		readIdx:     2,
	}
	ex.middle.Store(1) // clean slot 1
	for i := range 3 {
		ex.slotEpochs[i] = initialEpoch
		ex.slots[i] = AnalyzerSnapshot{
			SampleRate:    sampleRate,
			Channels:      channels,
			FFTSize:       opts.FFTSize,
			Magnitudes:    make([]float32, bins),
			Bands:         make([]float32, bandCount),
			BandEdgesHz:   edges,
			ChannelRMSDB:  make([]float32, channels),
			ChannelPeakDB: make([]float32, channels),
			RMSDB:         MinMeterDB,
			TruePeakDB:    MinMeterDB,
			MomentaryLUFS: MinMeterDB,
			ShortTermLUFS: MinMeterDB,
			Visemes:       SilenceVisemeWeights(),
		}
		for c := range channels {
			ex.slots[i].ChannelRMSDB[c] = MinMeterDB
			ex.slots[i].ChannelPeakDB[c] = MinMeterDB
		}
	}
	return ex
}

func (ex *analyzerExchange) acquireWriteSlot() *AnalyzerSnapshot {
	return &ex.slots[ex.writeIdx]
}

func (ex *analyzerExchange) publishWriteSlot(epoch uint64) {
	ex.slotEpochs[ex.writeIdx] = epoch
	prev := ex.middle.Swap(uint32(ex.writeIdx) | tripleDirtyBit)
	ex.writeIdx = int(prev & tripleSlotMask)
}

func (ex *analyzerExchange) readInto(dst *AnalyzerSnapshot) {
	ex.readMu.Lock()
	if ex.middle.Load()&tripleDirtyBit != 0 {
		got := ex.middle.Swap(uint32(ex.readIdx))
		ex.readIdx = int(got & tripleSlotMask)
	}
	wantEpoch := uint64(0)
	if ex.resetEpoch != nil {
		wantEpoch = ex.resetEpoch.Load()
	}
	src := &ex.slots[ex.readIdx]
	if ex.slotEpochs[ex.readIdx] < wantEpoch {
		// Reset() ran more recently than the last Process() publish; report clean silence without allocating.
		dst.SampleRate = ex.sampleRate
		dst.Channels = ex.channels
		dst.FFTSize = ex.fftSize
		dst.Sequence = 0
		bins := ex.fftSize/2 + 1
		if cap(dst.Magnitudes) < bins {
			dst.Magnitudes = make([]float32, bins)
		} else {
			dst.Magnitudes = dst.Magnitudes[:bins]
			clear(dst.Magnitudes)
		}
		bandCount := len(ex.bandEdgesHz) - 1
		if cap(dst.Bands) < bandCount {
			dst.Bands = make([]float32, bandCount)
		} else {
			dst.Bands = dst.Bands[:bandCount]
			clear(dst.Bands)
		}
		dst.BandEdgesHz = append(dst.BandEdgesHz[:0], ex.bandEdgesHz...)
		dst.OnsetFlux = 0
		dst.Onset = false
		dst.OnsetCount = 0
		if cap(dst.ChannelRMSDB) < ex.channels {
			dst.ChannelRMSDB = make([]float32, ex.channels)
		} else {
			dst.ChannelRMSDB = dst.ChannelRMSDB[:ex.channels]
		}
		if cap(dst.ChannelPeakDB) < ex.channels {
			dst.ChannelPeakDB = make([]float32, ex.channels)
		} else {
			dst.ChannelPeakDB = dst.ChannelPeakDB[:ex.channels]
		}
		for c := range ex.channels {
			dst.ChannelRMSDB[c] = MinMeterDB
			dst.ChannelPeakDB[c] = MinMeterDB
		}
		dst.RMSDB = MinMeterDB
		dst.TruePeakDB = MinMeterDB
		dst.MomentaryLUFS = MinMeterDB
		dst.ShortTermLUFS = MinMeterDB
		dst.Visemes = SilenceVisemeWeights()
		ex.readMu.Unlock()
		return
	}
	dst.SampleRate = src.SampleRate
	dst.Channels = src.Channels
	dst.FFTSize = src.FFTSize
	dst.Sequence = src.Sequence
	dst.Magnitudes = append(dst.Magnitudes[:0], src.Magnitudes...)
	dst.Bands = append(dst.Bands[:0], src.Bands...)
	dst.BandEdgesHz = append(dst.BandEdgesHz[:0], src.BandEdgesHz...)
	dst.OnsetFlux = src.OnsetFlux
	dst.Onset = src.Onset
	dst.OnsetCount = src.OnsetCount
	dst.ChannelRMSDB = append(dst.ChannelRMSDB[:0], src.ChannelRMSDB...)
	dst.ChannelPeakDB = append(dst.ChannelPeakDB[:0], src.ChannelPeakDB...)
	dst.RMSDB = src.RMSDB
	dst.TruePeakDB = src.TruePeakDB
	dst.MomentaryLUFS = src.MomentaryLUFS
	dst.ShortTermLUFS = src.ShortTermLUFS
	dst.Visemes = src.Visemes
	ex.readMu.Unlock()
}

func buildBandEdges(opts AnalyzerOptions, sampleRate int) []float32 {
	nyquist := 0.5 * float64(sampleRate)
	if len(opts.BandEdgesHz) >= 2 {
		edges := make([]float32, len(opts.BandEdgesHz))
		prev := 0.0
		for i, f := range opts.BandEdgesHz {
			if !finite(f) || f < prev {
				f = prev
			}
			if f > nyquist {
				f = nyquist
			}
			edges[i] = float32(f)
			prev = f
		}
		return edges
	}
	count := max(opts.BandCount, 1)
	lo := clampRange(opts.BandMinHz, 1, max(nyquist*0.5, 1))
	hi := clampRange(opts.BandMaxHz, lo*1.01, nyquist)
	if hi <= lo {
		hi = nyquist
		lo = min(lo, hi*0.5)
	}
	edges := make([]float32, count+1)
	ratio := hi / lo
	for i := range count + 1 {
		frac := float64(i) / float64(count)
		edges[i] = float32(lo * math.Pow(ratio, frac))
	}
	return edges
}

// fftPlan holds precomputed bit-reversal indices, twiddle factors, and periodic Hann window
// so radix-2 FFT runs with zero heap allocations and zero trig calls on the audio thread.
type fftPlan struct {
	n          int
	bins       int
	window     []float64
	windowSum  float64
	windowPow  float64
	bitRev     []int
	twiddleCos []float64
	twiddleSin []float64
}

func newFFTPlan(n int) *fftPlan {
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
		w := 0.5 * (1.0 - math.Cos(2.0*math.Pi*float64(i)*invN))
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

// forward computes the in-place radix-2 Cooley-Tukey FFT of (re, im) of length p.n.
func (p *fftPlan) forward(re, im []float64) {
	n := p.n
	for i := range n {
		j := p.bitRev[i]
		if i < j {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		half := size >> 1
		step := n / size
		for start := 0; start < n; start += size {
			tw := 0
			for k := range half {
				i0 := start + k
				i1 := i0 + half
				wr := p.twiddleCos[tw]
				wi := p.twiddleSin[tw]
				tr := wr*re[i1] - wi*im[i1]
				ti := wr*im[i1] + wi*re[i1]
				re[i1] = re[i0] - tr
				im[i1] = im[i0] - ti
				re[i0] += tr
				im[i0] += ti
				tw += step
			}
		}
	}
}

// kWeightCoeffs computes the two-stage ITU-R BS.1770-4 K-weighting biquad coefficients
// for arbitrary sample rates via bilinear transform of the analog prototypes.
func kWeightCoeffs(sampleRate int) (shelf, highpass biquadCoeffs) {
	if sampleRate <= 0 {
		return biquadCoeffs{bypass: true}, biquadCoeffs{bypass: true}
	}
	fs := float64(sampleRate)

	// Stage 1: Acoustic head high-shelf pre-filter (+4 dB above ~1682 Hz).
	const (
		f0Shelf = 1681.974450955533
		gShelf  = 3.999843853973347
		qShelf  = 0.7071752369554196
	)
	if f0Shelf < 0.49*fs {
		k := math.Tan(math.Pi * f0Shelf / fs)
		vh := math.Pow(10.0, gShelf/20.0)
		vb := math.Pow(vh, 0.4996667741545416)
		a0 := 1.0 + k/qShelf + k*k
		shelf = biquadCoeffs{
			b0: (vh + vb*k/qShelf + k*k) / a0,
			b1: 2.0 * (k*k - vh) / a0,
			b2: (vh - vb*k/qShelf + k*k) / a0,
			a1: 2.0 * (k*k - 1.0) / a0,
			a2: (1.0 - k/qShelf + k*k) / a0,
		}
	} else {
		shelf = biquadCoeffs{bypass: true}
	}

	// Stage 2: Revised Low-frequency B-weighting (RLB) high-pass filter (~38.14 Hz).
	// Scaling by a0_48/a0 matches ITU-R BS.1770-4 Table 2 identically at 48 kHz (b0=1, b1=-2, b2=1)
	// while preserving the exact same high-frequency passband gain across arbitrary sample rates.
	const (
		f0HP = 38.13547087602444
		qHP  = 0.5003270373238773
	)
	if f0HP < 0.49*fs {
		k48 := math.Tan(math.Pi * f0HP / 48000.0)
		a0Ref := 1.0 + k48/qHP + k48*k48
		k := math.Tan(math.Pi * f0HP / fs)
		a0 := 1.0 + k/qHP + k*k
		gain := a0Ref / a0
		highpass = biquadCoeffs{
			b0: gain,
			b1: -2.0 * gain,
			b2: gain,
			a1: 2.0 * (k*k - 1.0) / a0,
			a2: (1.0 - k/qHP + k*k) / a0,
		}
	} else {
		highpass = biquadCoeffs{bypass: true}
	}
	return shelf, highpass
}

func lufsChannelWeight(ch, channels int) float64 {
	if channels == 6 {
		// ITU-R BS.1770 5.1 layout: L, R, C, LFE, Ls, Rs.
		switch ch {
		case 3:
			return 0
		case 4, 5:
			return 1.4125375446227544 // +1.5 dB
		}
	}
	return 1.0
}

type bandRange struct {
	lo, hi int
}

type analyzerInstance struct {
	opts       AnalyzerOptions
	sampleRate int
	channels   int
	ex         *analyzerExchange
	resetEpoch *atomic.Uint64
	seenEpoch  uint64

	// FFT and band state.
	plan       *fftPlan
	monoRing   []float64
	ringPos    int
	hopCounter int
	totalRead  int
	fftRe      []float64
	fftIm      []float64
	magCur     []float32
	magPrev    []float32
	hasPrevMag bool
	bandRanges []bandRange
	bandsCur   []float32

	// Onset detection state.
	fluxHist       [onsetHistoryLen]float64
	fluxHistPos    int
	fluxHistCount  int
	onsetCooldown  int
	cooldownRemain int
	onsetFlux      float32
	onsetHit       bool
	onsetCount     uint64

	// Per-channel true-peak 4x Lanczos-4 history (channels * 8).
	tpHist    []float64
	tpHistPos int

	// ITU-R BS.1770 K-weighting filter state per channel.
	kShelf   biquadCoeffs
	kHP      biquadCoeffs
	kS1z1    []float64
	kS1z2    []float64
	kS2z1    []float64
	kS2z2    []float64
	kWeights []float64

	// Sub-block ring buffers (10ms resolution) for RMS, true-peak, momentary LUFS, short-term LUFS.
	subBlockFrames int
	curSubFrames   int
	subPos         int
	subCount       int
	subFrames      [shortTermLUFSBlocks]int
	subKEnergy     [shortTermLUFSBlocks]float64
	curKEnergy     float64
	// Per-channel RMS & peak sub-blocks (length channels * rmsWindowBlocks).
	subChSq    []float64
	subChPeak  []float64
	curChSq    []float64
	curChPeak  []float64
	chRMSDB    []float32
	chPeakDB   []float32
	rmsDB      float32
	truePeakDB float32
	momLUFS    float32
	shortLUFS  float32
	seq        uint64

	// Viseme estimator state.
	visemeState visemeEstimator
}

func newAnalyzerInstance(opts AnalyzerOptions, sampleRate, channels int, ex *analyzerExchange, resetEpoch *atomic.Uint64, initialEpoch uint64) *analyzerInstance {
	ensureLanczos4Phases()
	plan := newFFTPlan(opts.FFTSize)
	edges := ex.bandEdgesHz
	bandCount := len(edges) - 1
	ranges := make([]bandRange, bandCount)
	binHz := float64(sampleRate) / float64(opts.FFTSize)
	// Partition non-DC FFT bins [1..plan.bins-1] into non-overlapping half-open bands
	// [edges[i], edges[i+1]) (closed on the final band) so boundary bins are never double-counted.
	for i := range bandCount {
		loEdge := float64(edges[i])
		hiEdge := float64(edges[i+1])
		lo := int(math.Ceil(loEdge / binHz))
		if lo < 1 {
			lo = 1
		}
		var hi int
		if i == bandCount-1 {
			hi = int(math.Floor(hiEdge / binHz))
		} else {
			// Strictly below hiEdge so bin k with k*binHz == hiEdge belongs to band i+1.
			raw := hiEdge / binHz
			hi = int(math.Floor(raw))
			if float64(hi)*binHz >= hiEdge {
				hi--
			}
		}
		if hi >= plan.bins {
			hi = plan.bins - 1
		}
		ranges[i] = bandRange{lo: lo, hi: hi}
	}

	kShelf, kHP := kWeightCoeffs(sampleRate)
	kWeights := make([]float64, channels)
	for c := range channels {
		kWeights[c] = lufsChannelWeight(c, channels)
	}
	subFrames := max(1, int(math.Round(meterSubBlockSec*float64(sampleRate))))
	hopSec := float64(opts.HopSize) / float64(sampleRate)
	cooldownHops := int(math.Round((opts.OnsetCooldownMs / 1000.0) / max(hopSec, 1e-6)))

	inst := &analyzerInstance{
		opts:           opts,
		sampleRate:     sampleRate,
		channels:       channels,
		ex:             ex,
		resetEpoch:     resetEpoch,
		seenEpoch:      initialEpoch,
		plan:           plan,
		monoRing:       make([]float64, opts.FFTSize),
		fftRe:          make([]float64, opts.FFTSize),
		fftIm:          make([]float64, opts.FFTSize),
		magCur:         make([]float32, plan.bins),
		magPrev:        make([]float32, plan.bins),
		bandRanges:     ranges,
		bandsCur:       make([]float32, bandCount),
		onsetCooldown:  max(cooldownHops, 0),
		tpHist:         make([]float64, channels*8),
		kShelf:         kShelf,
		kHP:            kHP,
		kS1z1:          make([]float64, channels),
		kS1z2:          make([]float64, channels),
		kS2z1:          make([]float64, channels),
		kS2z2:          make([]float64, channels),
		kWeights:       kWeights,
		subBlockFrames: subFrames,
		subChSq:        make([]float64, channels*rmsWindowBlocks),
		subChPeak:      make([]float64, channels*rmsWindowBlocks),
		curChSq:        make([]float64, channels),
		curChPeak:      make([]float64, channels),
		chRMSDB:        make([]float32, channels),
		chPeakDB:       make([]float32, channels),
		rmsDB:          MinMeterDB,
		truePeakDB:     MinMeterDB,
		momLUFS:        MinMeterDB,
		shortLUFS:      MinMeterDB,
	}
	for c := range channels {
		inst.chRMSDB[c] = MinMeterDB
		inst.chPeakDB[c] = MinMeterDB
	}
	inst.visemeState.init(sampleRate, opts.FFTSize, opts.HopSize, opts.VisemeAttackMs, opts.VisemeReleaseMs)
	return inst
}

func sanitizePCM64(x float64) float64 {
	if !finite(x) {
		return 0
	}
	const maxPCM = 1e6
	if x > maxPCM {
		return maxPCM
	}
	if x < -maxPCM {
		return -maxPCM
	}
	return x
}

func (a *analyzerInstance) clearStateInPlace() {
	clear(a.monoRing)
	a.ringPos = 0
	a.hopCounter = 0
	a.totalRead = 0
	clear(a.fftRe)
	clear(a.fftIm)
	clear(a.magCur)
	clear(a.magPrev)
	a.hasPrevMag = false
	clear(a.bandsCur)

	clear(a.fluxHist[:])
	a.fluxHistPos = 0
	a.fluxHistCount = 0
	a.cooldownRemain = 0
	a.onsetFlux = 0
	a.onsetHit = false
	a.onsetCount = 0

	clear(a.tpHist)
	a.tpHistPos = 0

	clear(a.kS1z1)
	clear(a.kS1z2)
	clear(a.kS2z1)
	clear(a.kS2z2)

	a.curSubFrames = 0
	a.subPos = 0
	a.subCount = 0
	clear(a.subFrames[:])
	clear(a.subKEnergy[:])
	a.curKEnergy = 0
	clear(a.subChSq)
	clear(a.subChPeak)
	clear(a.curChSq)
	clear(a.curChPeak)
	for c := range a.channels {
		a.chRMSDB[c] = MinMeterDB
		a.chPeakDB[c] = MinMeterDB
	}
	a.rmsDB = MinMeterDB
	a.truePeakDB = MinMeterDB
	a.momLUFS = MinMeterDB
	a.shortLUFS = MinMeterDB
	a.seq = 0
	a.visemeState.reset()
}

// Process analyzes block non-destructively (zero heap allocations) and publishes a snapshot.
func (a *analyzerInstance) Process(block []float32) {
	ch := a.channels
	if ch <= 0 || len(block) < ch || len(block)%ch != 0 {
		return
	}
	if a.resetEpoch != nil {
		if ep := a.resetEpoch.Load(); ep != a.seenEpoch {
			a.clearStateInPlace()
			a.seenEpoch = ep
		}
	}
	frames := len(block) / ch
	invCh := 1.0 / float64(ch)
	fftN := a.plan.n
	hop := a.opts.HopSize
	ranFFT := false
	hopOnset := false

	for f := range frames {
		base := f * ch
		var mono float64
		var frameKEnergy float64

		for c := range ch {
			x := sanitizePCM64(float64(block[base+c]))
			mono += x
			a.curChSq[c] += x * x

			// 4x oversampled true-peak detection reusing lanczos4Phases from dsp.go.
			hBase := c * 8
			a.tpHist[hBase+a.tpHistPos] = x
			tp := math.Abs(x)
			for p := range 3 {
				var acc float64
				for k := range 8 {
					idx := (a.tpHistPos + 1 + k) & 7
					acc += lanczos4Phases[p][k] * a.tpHist[hBase+idx]
				}
				if av := math.Abs(acc); av > tp {
					tp = av
				}
			}
			if tp > a.curChPeak[c] {
				a.curChPeak[c] = tp
			}

			// ITU-R BS.1770 K-weighting cascade (Stage 1 shelf -> Stage 2 high-pass).
			y := x
			if !a.kShelf.bypass {
				y1 := a.kShelf.b0*y + a.kS1z1[c]
				a.kS1z1[c] = flushDenormal(a.kShelf.b1*y - a.kShelf.a1*y1 + a.kS1z2[c])
				a.kS1z2[c] = flushDenormal(a.kShelf.b2*y - a.kShelf.a2*y1)
				y = y1
			}
			if !a.kHP.bypass {
				y2 := a.kHP.b0*y + a.kS2z1[c]
				a.kS2z1[c] = flushDenormal(a.kHP.b1*y - a.kHP.a1*y2 + a.kS2z2[c])
				a.kS2z2[c] = flushDenormal(a.kHP.b2*y - a.kHP.a2*y2)
				y = y2
			}
			frameKEnergy += a.kWeights[c] * y * y
		}
		a.tpHistPos = (a.tpHistPos + 1) & 7
		a.curKEnergy += frameKEnergy
		a.curSubFrames++
		if a.curSubFrames >= a.subBlockFrames {
			a.commitSubBlock()
		}

		// Push mono sample into FFT circular buffer.
		a.monoRing[a.ringPos] = mono * invCh
		a.ringPos++
		if a.ringPos >= fftN {
			a.ringPos = 0
		}
		if a.totalRead < fftN {
			a.totalRead++
		}
		a.hopCounter++
		if a.hopCounter >= hop {
			a.hopCounter = 0
			if a.totalRead >= fftN {
				ranFFT = true
				a.runFFTFrame()
				if a.onsetHit {
					hopOnset = true
				}
			}
		}
	}

	a.updateMeters()
	if ranFFT {
		a.onsetHit = hopOnset
	}
	a.publish()
}

func (a *analyzerInstance) commitSubBlock() {
	pos := a.subPos
	a.subFrames[pos] = a.curSubFrames
	a.subKEnergy[pos] = a.curKEnergy
	rmsSlot := pos % rmsWindowBlocks
	for c := range a.channels {
		off := c*rmsWindowBlocks + rmsSlot
		a.subChSq[off] = a.curChSq[c]
		a.subChPeak[off] = a.curChPeak[c]
		a.curChSq[c] = 0
		a.curChPeak[c] = 0
	}
	a.curSubFrames = 0
	a.curKEnergy = 0
	a.subPos++
	if a.subPos >= shortTermLUFSBlocks {
		a.subPos = 0
	}
	if a.subCount < shortTermLUFSBlocks {
		a.subCount++
	}
}

func (a *analyzerInstance) updateMeters() {
	ch := a.channels
	// RMS and true-peak over up to rmsWindowBlocks committed sub-blocks + current partial sub-block.
	nRMS := min(a.subCount, rmsWindowBlocks)
	rmsFrames := a.curSubFrames
	for i := range nRMS {
		idx := a.subPos - 1 - i
		if idx < 0 {
			idx += shortTermLUFSBlocks
		}
		rmsFrames += a.subFrames[idx]
	}

	var totalSq float64
	var maxPeak float64
	for c := range ch {
		sq := a.curChSq[c]
		pk := a.curChPeak[c]
		base := c * rmsWindowBlocks
		for i := range nRMS {
			idx := a.subPos - 1 - i
			if idx < 0 {
				idx += shortTermLUFSBlocks
			}
			slot := idx % rmsWindowBlocks
			sq += a.subChSq[base+slot]
			if p := a.subChPeak[base+slot]; p > pk {
				pk = p
			}
		}
		totalSq += sq
		if pk > maxPeak {
			maxPeak = pk
		}
		if rmsFrames > 0 && sq > 0 {
			a.chRMSDB[c] = linearToDB32(math.Sqrt(sq / float64(rmsFrames)))
		} else {
			a.chRMSDB[c] = MinMeterDB
		}
		a.chPeakDB[c] = linearToDB32(pk)
	}
	if rmsFrames > 0 && totalSq > 0 {
		a.rmsDB = linearToDB32(math.Sqrt(totalSq / (float64(rmsFrames) * float64(ch))))
	} else {
		a.rmsDB = MinMeterDB
	}
	a.truePeakDB = linearToDB32(maxPeak)

	// Momentary (400ms) and short-term (3s) ITU-R BS.1770 K-weighted LUFS.
	momBlocks := min(a.subCount, momentaryLUFSBlocks)
	momFrames := a.curSubFrames
	momEnergy := a.curKEnergy
	for i := range momBlocks {
		idx := a.subPos - 1 - i
		if idx < 0 {
			idx += shortTermLUFSBlocks
		}
		momFrames += a.subFrames[idx]
		momEnergy += a.subKEnergy[idx]
	}
	a.momLUFS = energyToLUFS32(momEnergy, momFrames)

	shortFrames := momFrames
	shortEnergy := momEnergy
	for i := momBlocks; i < a.subCount; i++ {
		idx := a.subPos - 1 - i
		if idx < 0 {
			idx += shortTermLUFSBlocks
		}
		shortFrames += a.subFrames[idx]
		shortEnergy += a.subKEnergy[idx]
	}
	a.shortLUFS = energyToLUFS32(shortEnergy, shortFrames)
}

func (a *analyzerInstance) runFFTFrame() {
	n := a.plan.n
	bins := a.plan.bins
	win := a.plan.window
	pos := a.ringPos
	// Oldest sample is at ringPos, newest at (ringPos - 1 + n) % n.
	for i := range n {
		idx := pos + i
		if idx >= n {
			idx -= n
		}
		a.fftRe[i] = a.monoRing[idx] * win[i]
		a.fftIm[i] = 0
	}
	a.plan.forward(a.fftRe, a.fftIm)

	invSum := 1.0 / a.plan.windowSum
	twoInvSum := 2.0 * invSum
	smooth := a.opts.SpectrumSmoothing
	oneMinusSmooth := 1.0 - smooth
	firstFrame := !a.hasPrevMag

	var flux float64
	for k := range bins {
		re, im := a.fftRe[k], a.fftIm[k]
		rawMag := math.Hypot(re, im)
		scale := twoInvSum
		if k == 0 || k == bins-1 {
			scale = invSum
		}
		mag := float32(rawMag * scale)
		if !firstFrame && k > 0 {
			if diff := float64(mag) - float64(a.magPrev[k]); diff > 0 {
				flux += diff
			}
		}
		a.magPrev[k] = mag
		if smooth > 0 && !firstFrame {
			a.magCur[k] = float32(float64(a.magCur[k])*smooth + float64(mag)*oneMinusSmooth)
		} else {
			a.magCur[k] = mag
		}
	}
	a.hasPrevMag = true

	// Parseval-normalized band RMS energies: sum_k w_k |X_raw[k]|^2 / (N * sum(w^2)).
	parsevalScale := 1.0 / (float64(n) * a.plan.windowPow)
	for bi, br := range a.bandRanges {
		var powSum float64
		for k := br.lo; k <= br.hi; k++ {
			re, im := a.fftRe[k], a.fftIm[k]
			p := re*re + im*im
			if k > 0 && k < bins-1 {
				p *= 2.0
			}
			powSum += p
		}
		bandRMS := float32(math.Sqrt(powSum * parsevalScale))
		if smooth > 0 && !firstFrame {
			a.bandsCur[bi] = float32(float64(a.bandsCur[bi])*smooth + float64(bandRMS)*oneMinusSmooth)
		} else {
			a.bandsCur[bi] = bandRMS
		}
	}

	// Adaptive spectral-flux onset detector.
	a.onsetFlux = float32(flux)
	var meanFlux float64
	if a.fluxHistCount > 0 {
		for i := range a.fluxHistCount {
			meanFlux += a.fluxHist[i]
		}
		meanFlux /= float64(a.fluxHistCount)
	}
	thresh := max(a.opts.OnsetFloor, meanFlux*a.opts.OnsetThreshold)
	if a.cooldownRemain > 0 {
		a.cooldownRemain--
		a.onsetHit = false
	} else if flux > thresh && flux > a.opts.OnsetFloor {
		a.onsetHit = true
		a.onsetCount++
		a.cooldownRemain = a.onsetCooldown
	} else {
		a.onsetHit = false
	}
	a.fluxHist[a.fluxHistPos] = flux
	a.fluxHistPos = (a.fluxHistPos + 1) % onsetHistoryLen
	if a.fluxHistCount < onsetHistoryLen {
		a.fluxHistCount++
	}

	// Update speech viseme estimator from the same Hann-windowed spectrum.
	a.visemeState.updateFromFFT(a.fftRe, a.fftIm, bins, parsevalScale)
}

func (a *analyzerInstance) publish() {
	a.seq++
	slot := a.ex.acquireWriteSlot()
	slot.Sequence = a.seq
	copy(slot.Magnitudes, a.magCur)
	copy(slot.Bands, a.bandsCur)
	slot.OnsetFlux = a.onsetFlux
	slot.Onset = a.onsetHit
	slot.OnsetCount = a.onsetCount
	copy(slot.ChannelRMSDB, a.chRMSDB)
	copy(slot.ChannelPeakDB, a.chPeakDB)
	slot.RMSDB = a.rmsDB
	slot.TruePeakDB = a.truePeakDB
	slot.MomentaryLUFS = a.momLUFS
	slot.ShortTermLUFS = a.shortLUFS
	slot.Visemes = a.visemeState.current
	a.ex.publishWriteSlot(a.seenEpoch)
}

func linearToDB32(v float64) float32 {
	if !(v > 0) || math.IsNaN(v) || math.IsInf(v, 0) {
		return MinMeterDB
	}
	db := 20.0 * math.Log10(v)
	if db < MinMeterDB {
		return MinMeterDB
	}
	return float32(db)
}

func energyToLUFS32(kEnergy float64, frames int) float32 {
	if frames <= 0 || !(kEnergy > 0) || math.IsNaN(kEnergy) || math.IsInf(kEnergy, 0) {
		return MinMeterDB
	}
	meanPow := kEnergy / float64(frames)
	lufs := -0.691 + 10.0*math.Log10(meanPow)
	if lufs < MinMeterDB {
		return MinMeterDB
	}
	return float32(lufs)
}

// visemeEstimator performs zero-allocation formant/spectral-band viseme classification
// with attack/release smoothing, shared between live Analyzer and offline AnalyzeVisemes.
type visemeEstimator struct {
	sampleRate  int
	fftSize     int
	binHz       float64
	attackCoef  float64
	releaseCoef float64
	prevSpeechE float64
	current     VisemeWeights
	smoothed    [VisemeCount]float64
	smoothJaw   float64
	smoothEnv   float64
}

func (v *visemeEstimator) init(sampleRate, fftSize, hopSize int, attackMs, releaseMs float64) {
	v.sampleRate = sampleRate
	v.fftSize = fftSize
	v.binHz = float64(sampleRate) / float64(fftSize)
	hopMs := 1000.0 * float64(hopSize) / float64(sampleRate)
	if attackMs <= 0 {
		v.attackCoef = 0
	} else {
		v.attackCoef = math.Exp(-hopMs / attackMs)
	}
	if releaseMs <= 0 {
		v.releaseCoef = 0
	} else {
		v.releaseCoef = math.Exp(-hopMs / releaseMs)
	}
	v.reset()
}

func (v *visemeEstimator) reset() {
	v.prevSpeechE = 0
	clear(v.smoothed[:])
	v.smoothed[VisemeSil] = 1.0
	v.smoothJaw = 0
	v.smoothEnv = 0
	v.current = SilenceVisemeWeights()
}

// jawOpenness maps each viseme to its characteristic vertical jaw openness factor.
var visemeJawOpenness = [VisemeCount]float64{
	VisemeSil: 0.00,
	VisemePP:  0.05,
	VisemeFF:  0.15,
	VisemeTH:  0.22,
	VisemeDD:  0.25,
	VisemeKK:  0.28,
	VisemeCH:  0.22,
	VisemeSS:  0.12,
	VisemeNN:  0.22,
	VisemeRR:  0.35,
	VisemeAA:  1.00,
	VisemeE:   0.62,
	VisemeIH:  0.35,
	VisemeOH:  0.75,
	VisemeOU:  0.42,
}

func (v *visemeEstimator) updateFromFFT(fftRe, fftIm []float64, bins int, parsevalScale float64) {
	// Accumulate speech-band energies and formant-region spectral centroids in a single pass.
	var (
		eSpeech   float64 // 80 - 10000 Hz
		eLow      float64 // 80 - 280 Hz (voicing / nasals)
		eF1Low    float64 // 220 - 520 Hz (close/mid-high vowels: ih, ou, nn)
		eF1High   float64 // 520 - 1050 Hz (open/mid vowels: aa, oh, E)
		eF2Back   float64 // 750 - 1350 Hz (back vowels: oh, ou, aa)
		eF2Mid    float64 // 1350 - 1950 Hz (RR, E)
		eF2Front  float64 // 1950 - 3100 Hz (front vowels: ih, E)
		eCH       float64 // 2600 - 4400 Hz (CH / sh)
		eSib      float64 // 4400 - 10000 Hz (SS / s, z)
		eFricMid  float64 // 1800 - 4400 Hz (FF, TH)
		centNum   float64
		centDen   float64
		f1Num     float64
		f1Den     float64
		f2Num     float64
		f2Den     float64
		peakF1Pow float64
		peakF1Hz  float64
		peakF2Pow float64
		peakF2Hz  float64
	)

	for k := 1; k < bins; k++ {
		hz := float64(k) * v.binHz
		if hz < 80 {
			continue
		}
		if hz > 10000 {
			break
		}
		re, im := fftRe[k], fftIm[k]
		p := (re*re + im*im) * parsevalScale
		if !finite(p) || p < 0 {
			continue
		}
		if k < bins-1 {
			p *= 2.0
		}
		eSpeech += p
		centNum += hz * p
		centDen += p

		if hz <= 280 {
			eLow += p
		}
		if hz >= 220 && hz <= 520 {
			eF1Low += p
		}
		if hz > 520 && hz <= 1050 {
			eF1High += p
		}
		if hz >= 750 && hz <= 1350 {
			eF2Back += p
		}
		if hz > 1350 && hz <= 1950 {
			eF2Mid += p
		}
		if hz > 1950 && hz <= 3100 {
			eF2Front += p
		}
		if hz >= 1800 && hz <= 4400 {
			eFricMid += p
		}
		if hz >= 2600 && hz <= 4400 {
			eCH += p
		}
		if hz > 4400 {
			eSib += p
		}

		// Track F1 (220-1000 Hz) and F2 (850-3000 Hz) energy centroids and peaks.
		if hz >= 220 && hz <= 1000 {
			f1Num += hz * p
			f1Den += p
			if p > peakF1Pow {
				peakF1Pow = p
				peakF1Hz = hz
			}
		}
		if hz >= 850 && hz <= 3000 {
			f2Num += hz * p
			f2Den += p
			if p > peakF2Pow {
				peakF2Pow = p
				peakF2Hz = hz
			}
		}
	}

	if !finite(eSpeech) || eSpeech < 0 {
		eSpeech = 0
	}
	speechRMS := math.Sqrt(eSpeech)
	const (
		noiseGateDB = -50.0
		fullSpeech  = -10.0
	)
	var target [VisemeCount]float64
	var targetJaw, targetEnv float64

	if !finite(speechRMS) || speechRMS <= 1e-6 {
		target[VisemeSil] = 1.0
		v.prevSpeechE = 0
	} else {
		speechDB := 20.0 * math.Log10(speechRMS)
		if speechDB <= noiseGateDB {
			target[VisemeSil] = 1.0
			v.prevSpeechE = eSpeech
		} else {
			env := clampRange((speechDB-noiseGateDB)/(fullSpeech-noiseGateDB), 0, 1)
			targetEnv = env
			centroid := centNum / max(centDen, 1e-18)
			voicedE := eLow + eF1Low + eF1High + eF2Back + eF2Mid + eF2Front
			highE := eCH + eSib
			totE := max(eSpeech, 1e-18)

			sibFrac := eSib / totE
			chFrac := eCH / totE
			voicedFrac := voicedE / totE
			burst := 0.0
			if v.prevSpeechE < eSpeech*0.2 && env > 0.15 {
				burst = clampRange((eSpeech-v.prevSpeechE)/totE, 0, 1)
			}
			v.prevSpeechE = eSpeech

			// Classify unvoiced sibilants / fricatives vs voiced vowels & sonorants.
			if sibFrac > 0.45 || (sibFrac > 0.30 && centroid > 4000 && voicedFrac < 0.35) {
				// Strong alveolar sibilant (s, z).
				target[VisemeSS] = 0.85 + 0.15*sibFrac
				if chFrac > 0.15 {
					target[VisemeCH] = 0.25 * chFrac
				}
			} else if chFrac > 0.45 && voicedFrac < 0.40 && centroid >= 2400 && centroid <= 4500 {
				// Postalveolar fricative/affricate (sh, ch).
				target[VisemeCH] = 0.80 + 0.20*chFrac
				if sibFrac > 0.15 {
					target[VisemeSS] = 0.25 * sibFrac
				}
			} else if highE/totE > 0.55 && voicedFrac < 0.30 {
				// Broadband labiodental / dental fricatives (f, v, th).
				if centroid > 3600 {
					target[VisemeFF] = 0.65
					target[VisemeSS] = 0.35
				} else {
					target[VisemeTH] = 0.55
					target[VisemeFF] = 0.45
				}
			} else {
				// Voiced region: estimate F1/F2 from formant centroids & peaks, plus consonant cues.
				f1 := 500.0
				if f1Den > 1e-18 {
					f1 = 0.5*(f1Num/f1Den) + 0.5*peakF1Hz
				}
				// For F2, prefer energy above F1 when distinct; if single-tone near F1, use f1 to guide open/close.
				f2 := f1 * 1.6
				if f2Den > 1e-18 {
					f2Cent := f2Num / f2Den
					if peakF2Pow > 0 && math.Abs(peakF2Hz-peakF1Hz) > 120 {
						f2 = 0.5*f2Cent + 0.5*peakF2Hz
					} else {
						f2 = f2Cent
					}
				}

				// Log-frequency Gaussian affinities to canonical vowel (F1, F2) centers.
				scoreAA := formantAffinity(f1, f2, 750, 1150, 0.32, 0.38) * (0.45 + 0.55*(eF1High/max(eF1Low+eF1High, 1e-18)))
				scoreOH := formantAffinity(f1, f2, 520, 860, 0.26, 0.30) * (0.35 + 0.65*(eF2Back/max(eF2Back+eF2Front+eF2Mid, 1e-18)))
				scoreOU := formantAffinity(f1, f2, 330, 860, 0.28, 0.34) * (0.40 + 0.60*(eF1Low/max(eF1Low+eF1High, 1e-18)))
				scoreE := formantAffinity(f1, f2, 540, 1880, 0.28, 0.32) * (0.35 + 0.65*((eF2Mid+eF2Front)/max(eF2Back+eF2Mid+eF2Front, 1e-18)))
				scoreIH := formantAffinity(f1, f2, 310, 2320, 0.30, 0.34) * (0.40 + 0.60*(eF2Front/max(eF2Back+eF2Front, 1e-18)))
				scoreRR := formantAffinity(f1, f2, 460, 1450, 0.24, 0.24) * (0.35 + 0.65*(eF2Mid/max(voicedE, 1e-18)))

				// Nasal cue: very strong fundamental (< 280 Hz) with weak upper formants.
				lowRatio := eLow / totE
				scoreNN := 0.0
				if lowRatio > 0.55 && eF1High/totE < 0.15 && eF2Front/totE < 0.15 {
					scoreNN = lowRatio * 0.9
				}

				// Plosive burst cues on sudden transient onsets.
				if burst > 0.5 {
					switch {
					case centroid < 1000:
						target[VisemePP] = 0.45 * burst
					case centroid < 2400:
						target[VisemeKK] = 0.40 * burst
					default:
						target[VisemeDD] = 0.40 * burst
					}
				}

				target[VisemeAA] = scoreAA
				target[VisemeOH] = scoreOH
				target[VisemeOU] = scoreOU
				target[VisemeE] = scoreE
				target[VisemeIH] = scoreIH
				target[VisemeRR] = scoreRR * 0.75
				target[VisemeNN] = scoreNN

				// Blend minor fricative energy if present alongside voicing (e.g. z, v, zh).
				if eSib/totE > 0.12 {
					target[VisemeSS] += 0.5 * (eSib / totE)
				}
				if eFricMid/totE > 0.25 && voicedFrac < 0.6 {
					target[VisemeFF] += 0.35 * (eFricMid / totE)
				}
			}

			// Normalize active viseme weights so the strongest active viseme scales cleanly with speech envelope.
			var sumW float64
			for i := VisemePP; i < VisemeCount; i++ {
				sumW += target[i]
			}
			if sumW <= 1e-9 {
				target[VisemeAA] = env
				sumW = env
			}
			// Soft-sharpen slightly so the primary viseme stands out clearly while retaining co-articulation.
			var sharpSum float64
			for i := VisemePP; i < VisemeCount; i++ {
				p := target[i] / sumW
				target[i] = p * p
				sharpSum += target[i]
			}
			if sharpSum > 1e-12 {
				for i := VisemePP; i < VisemeCount; i++ {
					target[i] = (target[i] / sharpSum) * env
				}
			}
			target[VisemeSil] = clampRange(1.0-env, 0, 1)

			// Compute JawOpen as weighted openness across active visemes scaled by envelope.
			var jaw float64
			for i := VisemePP; i < VisemeCount; i++ {
				jaw += target[i] * visemeJawOpenness[i]
			}
			// Boost jaw opening proportionally so clear open vowels approach 0.8-1.0 at conversational loudness.
			targetJaw = clampRange(jaw*1.15, 0, 1)
		}
	}

	// Apply per-viseme attack/release exponential smoothing, sanitizing any non-finite input or state.
	var bestV Viseme
	var bestW float32 = -1
	for i := range VisemeCount {
		tv := target[i]
		if !finite(tv) {
			tv = 0
		}
		sv := v.smoothed[i]
		if !finite(sv) {
			sv = 0
		}
		coef := v.releaseCoef
		if tv > sv {
			coef = v.attackCoef
		}
		next := flushDenormal(tv + coef*(sv-tv))
		if !finite(next) {
			next = 0
		}
		v.smoothed[i] = next
		w32 := float32(clampRange(next, 0, 1))
		v.current.Weights[i] = w32
		if w32 > bestW {
			bestW = w32
			bestV = i
		}
	}
	if !finite(targetJaw) {
		targetJaw = 0
	}
	if !finite(v.smoothJaw) {
		v.smoothJaw = 0
	}
	jawCoef := v.releaseCoef
	if targetJaw > v.smoothJaw {
		jawCoef = v.attackCoef
	}
	v.smoothJaw = flushDenormal(targetJaw + jawCoef*(v.smoothJaw-targetJaw))
	if !finite(v.smoothJaw) {
		v.smoothJaw = 0
	}
	if !finite(targetEnv) {
		targetEnv = 0
	}
	if !finite(v.smoothEnv) {
		v.smoothEnv = 0
	}
	envCoef := v.releaseCoef
	if targetEnv > v.smoothEnv {
		envCoef = v.attackCoef
	}
	v.smoothEnv = flushDenormal(targetEnv + envCoef*(v.smoothEnv-targetEnv))
	if !finite(v.smoothEnv) {
		v.smoothEnv = 0
	}
	if !finite(v.prevSpeechE) || v.prevSpeechE < 0 {
		v.prevSpeechE = 0
	}

	v.current.JawOpen = float32(clampRange(v.smoothJaw, 0, 1))
	v.current.Envelope = float32(clampRange(v.smoothEnv, 0, 1))
	v.current.Dominant = bestV
}

func formantAffinity(f1, f2, c1, c2, sig1, sig2 float64) float64 {
	d1 := math.Log(max(f1, 1)/c1) / sig1
	d2 := math.Log(max(f2, 1)/c2) / sig2
	return math.Exp(-0.5 * (d1*d1 + d2*d2))
}

// AnalyzeVisemes deterministically precomputes a time-indexed VisemeTrack sampled at fps from
// interleaved normalized PCM samples in [-1, 1]. The returned curve is safe for random-access
// cutscene Seek scrubbing and visual novel portrait lip-sync.
// Non-positive or non-finite fps defaults to 60; extreme values are clamped to [0.1, min(sampleRate, 1000)].
func AnalyzeVisemes(pcm []float64, sampleRate, channels int, fps float64) VisemeTrack {
	if sampleRate <= 0 || channels <= 0 || len(pcm) < channels {
		return VisemeTrack{}
	}
	maxFPS := min(float64(sampleRate), 1000.0)
	if maxFPS < 0.1 {
		maxFPS = 0.1
	}
	if !finite(fps) || fps <= 0 {
		fps = defVisemeFPS
	}
	fps = clampRange(fps, 0.1, maxFPS)
	totalFrames := len(pcm) / channels
	if totalFrames == 0 {
		return VisemeTrack{FPS: fps}
	}
	dur := time.Duration(math.Round(float64(totalFrames) / float64(sampleRate) * float64(time.Second)))

	fftSize := defAnalyzerFFTSize
	if sampleRate < 24000 {
		fftSize = 512
	}
	hopF := float64(sampleRate) / fps
	if hopF < 1 {
		hopF = 1
	}
	hopInt := max(1, int(math.Round(hopF)))

	plan := newFFTPlan(fftSize)
	fftRe := make([]float64, fftSize)
	fftIm := make([]float64, fftSize)
	parsevalScale := 1.0 / (float64(fftSize) * plan.windowPow)

	var est visemeEstimator
	est.init(sampleRate, fftSize, hopInt, defVisemeAttackMs, defVisemeReleaseMs)

	numOut := max(1, int(math.Ceil(float64(totalFrames)/hopF)))
	out := make([]VisemeFrame, 0, numOut)
	invCh := 1.0 / float64(channels)
	half := fftSize / 2

	for i := range numOut {
		center := int(math.Round(float64(i) * hopF))
		if center >= totalFrames {
			center = totalFrames - 1
		}
		start := center - half
		for k := range fftSize {
			srcFrame := start + k
			var m float64
			if srcFrame >= 0 && srcFrame < totalFrames {
				base := srcFrame * channels
				for c := range channels {
					m += sanitizePCM64(pcm[base+c])
				}
				m *= invCh
			}
			fftRe[k] = m * plan.window[k]
			fftIm[k] = 0
		}
		plan.forward(fftRe, fftIm)
		est.updateFromFFT(fftRe, fftIm, plan.bins, parsevalScale)

		ts := time.Duration(math.Round((float64(i) / fps) * float64(time.Second)))
		if ts > dur {
			ts = dur
		}
		out = append(out, VisemeFrame{
			Time:    ts,
			Weights: est.current,
		})
	}

	return VisemeTrack{
		FPS:      fps,
		Duration: dur,
		Frames:   out,
	}
}

// AnalyzePCMVisemes deterministically precomputes a VisemeTrack from a PCM buffer at fps.
func AnalyzePCMVisemes(pcm PCM, fps float64) VisemeTrack {
	return AnalyzeVisemes(pcm.Samples, pcm.SampleRate, pcm.Channels, fps)
}

// AnalyzeWAVVisemes decodes a 16-bit PCM WAV buffer and deterministically precomputes a VisemeTrack at fps.
func AnalyzeWAVVisemes(wav []byte, fps float64) (VisemeTrack, error) {
	samples, sr, ch, err := DecodeWAV(wav)
	if err != nil {
		return VisemeTrack{}, err
	}
	return AnalyzeVisemes(samples, sr, ch, fps), nil
}

package sound

import (
	"errors"
	"math"
	"math/cmplx"
	"sync"
)

// SpatialMode selects how 3D voices are spatialized on a Listener3D, SoftwareVoice,
// SoftwareMixer, or Mixer.
type SpatialMode uint8

const (
	// SpatialModeStereo uses equal-power stereo panning with head-shadow rear attenuation (the default).
	SpatialModeStereo SpatialMode = iota
	// SpatialModeHRTF uses pure-Go binaural HRTF processing with interaural time difference (ITD),
	// frequency-dependent interaural level difference (ILD), and pinna front/back and elevation cues
	// for headphone playback. Mono accessibility mode cleanly bypasses HRTF processing.
	SpatialModeHRTF
)

// String returns the canonical lowercase name of m ("stereo" or "hrtf").
func (m SpatialMode) String() string {
	switch m {
	case SpatialModeHRTF:
		return "hrtf"
	default:
		return "stereo"
	}
}

// PanningModel selects the 3D spatialization panning algorithm for a single 3D source
// (Spatial3DOptions.PanningModel) or a SoftwareVoice (SoftwareVoice.SetPanningModel).
type PanningModel uint8

const (
	// PanningEqualPower uses equal-power stereo panning with head-shadow rear attenuation (the default).
	// On Spatial3DOptions (where it is the zero value), PanningEqualPower inherits Listener3D.SpatialMode
	// and Mixer.SpatialMode (so Spatial3DOptions.PanningModel is opt-in HRTF), whereas
	// SoftwareVoice.SetPanningModel(PanningEqualPower) selects equal-power stereo directly.
	PanningEqualPower PanningModel = iota
	// PanningHRTF uses pure-Go binaural HRTF spatialization with Woodworth-Schlosberg
	// fractional-delay ITD, frequency-dependent contralateral head-shadow ILD, and
	// elevation / front-back pinna spectral cues.
	PanningHRTF
)

// String returns the canonical lowercase name of m ("equalpower" or "hrtf").
func (m PanningModel) String() string {
	switch m {
	case PanningHRTF:
		return "hrtf"
	default:
		return "equalpower"
	}
}

func (m PanningModel) spatialMode() SpatialMode {
	if m == PanningHRTF {
		return SpatialModeHRTF
	}
	return SpatialModeStereo
}

const (
	// DefaultHRTFHeadRadius is the standard KEMAR anthropometric head radius in meters (8.75 cm),
	// yielding ~0.656 ms interaural time difference at ±90° azimuth.
	DefaultHRTFHeadRadius = 0.0875

	hrtfGridElevations  = 13 // -90° to +90° in 15° steps
	hrtfGridAzimuths    = 24 // -180° to +165° in 15° steps, wrapping seamlessly across ±180°
	hrtfElevationStep   = 15.0
	hrtfAzimuthStep     = 15.0
	hrirTaps            = 64           // minimum-phase HRIR FIR length (1.33 ms at 48 kHz)
	hrirConvolveTaps    = hrirTaps + 3 // 64 taps pre-convolved with 4-point cubic Lagrange kernel
	hrtfRingSize        = 512          // power-of-2 delay + FIR history ring (>= max ITD + hrirConvolveTaps up to 192 kHz)
	hrtfRingMask        = hrtfRingSize - 1
	hrtfFFTSize         = 256
	defaultHRTFCrossMs  = 3.0 // ~144 samples at 48 kHz for click-free filter/ITD handoff
	minHRTFCrossSamples = 16
	maxHRTFCrossSamples = 2048
	hrtfGainSmoothMs    = 2.0
)

// HRTFDataset holds an immutable spherical grid of minimum-phase head-related impulse responses
// (HRIRs) paired with spherical-head ITD parameters for real-time binaural spatialization.
//
// Elevations span [-90°, +90°] uniformly and azimuths span [-180°, +180°) uniformly with wrap-around
// across ±180° (0° front, +90° right, -90° left, ±180° behind). All reads are safe for concurrent
// audio-thread use without locks.
type HRTFDataset struct {
	sampleRate   int
	taps         int
	elevCount    int
	azimCount    int
	headRadius   float64
	speedOfSound float64
	// leftIR and rightIR are flattened [elevIdx * azimCount * taps + azimIdx * taps + tap].
	leftIR  []float32
	rightIR []float32
}

// HRTFDatasetConfig defines a custom spherical HRIR grid for NewHRTFDataset.
type HRTFDatasetConfig struct {
	// SampleRate is the sample rate in hertz the HRIR taps were measured or designed for (> 0).
	SampleRate int
	// Taps is the number of FIR taps per ear per grid point (1..64).
	Taps int
	// ElevationCount is the number of uniform elevation rings from -90° to +90° (>= 2).
	ElevationCount int
	// AzimuthCount is the number of uniform azimuth steps around [-180°, +180°) (>= 4).
	AzimuthCount int
	// HeadRadius is the spherical head radius in meters used for ITD (<= 0 defaults to DefaultHRTFHeadRadius).
	HeadRadius float64
	// SpeedOfSound is the speed of sound in meters per second (<= 0 defaults to DefaultSpeedOfSound).
	SpeedOfSound float64
	// LeftIR holds ElevationCount * AzimuthCount * Taps flattened minimum-phase left-ear HRIR taps.
	LeftIR []float32
	// RightIR holds ElevationCount * AzimuthCount * Taps flattened minimum-phase right-ear HRIR taps.
	RightIR []float32
}

// NewHRTFDataset validates and copies cfg into an immutable HRTFDataset safe for concurrent
// real-time audio rendering.
func NewHRTFDataset(cfg HRTFDatasetConfig) (*HRTFDataset, error) {
	if cfg.SampleRate <= 0 {
		return nil, errors.New("sound: HRTFDataset sample rate must be positive")
	}
	if cfg.Taps <= 0 || cfg.Taps > hrirTaps {
		return nil, errors.New("sound: HRTFDataset taps must be in [1, 64]")
	}
	if cfg.ElevationCount < 2 {
		return nil, errors.New("sound: HRTFDataset elevation count must be >= 2")
	}
	if cfg.AzimuthCount < 4 {
		return nil, errors.New("sound: HRTFDataset azimuth count must be >= 4")
	}
	if cfg.ElevationCount > math.MaxInt/cfg.AzimuthCount {
		return nil, errors.New("sound: HRTFDataset grid dimensions overflow")
	}
	points := cfg.ElevationCount * cfg.AzimuthCount
	if points > math.MaxInt/cfg.Taps {
		return nil, errors.New("sound: HRTFDataset grid dimensions overflow")
	}
	want := points * cfg.Taps
	if len(cfg.LeftIR) != want || len(cfg.RightIR) != want {
		return nil, errors.New("sound: HRTFDataset LeftIR and RightIR length must equal ElevationCount * AzimuthCount * Taps")
	}
	headRadius := cfg.HeadRadius
	if !(headRadius > 0) || math.IsNaN(headRadius) || math.IsInf(headRadius, 0) {
		headRadius = DefaultHRTFHeadRadius
	}
	sos := cfg.SpeedOfSound
	if !(sos > 0) || math.IsNaN(sos) || math.IsInf(sos, 0) {
		sos = float64(DefaultSpeedOfSound)
	}
	left := make([]float32, want)
	right := make([]float32, want)
	for i := range want {
		left[i] = sanitizeSample32(cfg.LeftIR[i])
		right[i] = sanitizeSample32(cfg.RightIR[i])
	}
	return &HRTFDataset{
		sampleRate:   cfg.SampleRate,
		taps:         cfg.Taps,
		elevCount:    cfg.ElevationCount,
		azimCount:    cfg.AzimuthCount,
		headRadius:   headRadius,
		speedOfSound: sos,
		leftIR:       left,
		rightIR:      right,
	}, nil
}

// SampleRate returns the sample rate in hertz the dataset was built for.
func (ds *HRTFDataset) SampleRate() int {
	if ds == nil {
		return 0
	}
	return ds.sampleRate
}

// Taps returns the number of FIR taps per ear per grid point.
func (ds *HRTFDataset) Taps() int {
	if ds == nil {
		return 0
	}
	return ds.taps
}

// ITDSeconds computes the Woodworth-Schlosberg spherical-head interaural time difference in seconds
// for a source at (azimuthDeg, elevationDeg). Positive values mean the source is to the listener's
// right (left ear delayed relative to right ear); negative values mean the source is to the left.
func (ds *HRTFDataset) ITDSeconds(azimuthDeg, elevationDeg float32) float64 {
	headRadius := DefaultHRTFHeadRadius
	sos := float64(DefaultSpeedOfSound)
	if ds != nil {
		headRadius = ds.headRadius
		sos = ds.speedOfSound
	}
	azRad := wrapAzimuthDeg(float64(azimuthDeg)) * (math.Pi / 180.0)
	elRad := float64(sanitizeElevationDeg(elevationDeg)) * (math.Pi / 180.0)
	sinLat := clampRange(math.Cos(elRad)*math.Sin(azRad), -1, 1)
	lat := math.Asin(sinLat)
	return (headRadius / sos) * (lat + sinLat)
}

// maxITDSamples returns the maximum single-sided ITD span in samples for ds, bounded so delay
// taps always stay inside hrtfRingSize.
func (ds *HRTFDataset) maxITDSamples() float64 {
	if ds == nil || ds.sampleRate <= 0 {
		return 0
	}
	sr := float64(min(ds.sampleRate, maxEffectiveSampleRate))
	maxSec := (ds.headRadius / ds.speedOfSound) * (math.Pi*0.5 + 1.0)
	maxSamp := maxSec * sr
	limit := float64(hrtfRingSize - hrirConvolveTaps - 8)
	if maxSamp > limit {
		maxSamp = limit
	}
	return maxSamp
}

// earDelaysSamples returns the symmetric fractional delays in samples for the left and right ears
// so (delayL - delayR) equals ITD in samples and both delays stay >= 1.0 for 4-point Lagrange interpolation.
func (ds *HRTFDataset) earDelaysSamples(azimuthDeg, elevationDeg float32) (delayL, delayR float64) {
	if ds == nil || ds.sampleRate <= 0 {
		return 1, 1
	}
	maxITD := ds.maxITDSamples()
	// Integer base delay keeps ITD == 0 directions (front, back, poles) on exact integer samples.
	base := math.Ceil(1.0 + 0.5*maxITD)
	sr := float64(min(ds.sampleRate, maxEffectiveSampleRate))
	itdSamp := ds.ITDSeconds(azimuthDeg, elevationDeg) * sr
	if math.IsNaN(itdSamp) {
		itdSamp = 0
	} else {
		itdSamp = clampRange(itdSamp, -maxITD, maxITD)
	}
	delayL = base + 0.5*itdSamp
	delayR = base - 0.5*itdSamp
	return delayL, delayR
}

// Interpolate performs zero-allocation bilinear spherical interpolation of the left and right
// minimum-phase HRIR filters at (azimuthDeg, elevationDeg) into leftOut and rightOut (at least
// ds.Taps() elements each), and returns the corresponding left and right fractional ITD delays
// in samples.
func (ds *HRTFDataset) Interpolate(azimuthDeg, elevationDeg float32, leftOut, rightOut []float32) (delayLeftSamples, delayRightSamples float32) {
	if ds == nil || ds.taps <= 0 || len(leftOut) < ds.taps || len(rightOut) < ds.taps {
		return 1, 1
	}
	az := wrapAzimuthDeg(float64(azimuthDeg))
	el := float64(sanitizeElevationDeg(elevationDeg))

	// Map elevation [-90, +90] -> [0, elevCount-1].
	ePos := (el + 90.0) * float64(ds.elevCount-1) / 180.0
	e0 := int(math.Floor(ePos))
	if e0 < 0 {
		e0 = 0
	}
	if e0 >= ds.elevCount-1 {
		e0 = ds.elevCount - 2
	}
	fe := float32(clampRange(ePos-float64(e0), 0, 1))
	e1 := e0 + 1

	// Map azimuth [-180, +180] -> [0, azimCount) with seamless wrap-around.
	aPos := (az + 180.0) * float64(ds.azimCount) / 360.0
	a0 := int(math.Floor(aPos))
	fa := float32(aPos - float64(a0))
	a0 %= ds.azimCount
	if a0 < 0 {
		a0 += ds.azimCount
	}
	a1 := a0 + 1
	if a1 >= ds.azimCount {
		a1 = 0
	}

	w00 := (1 - fe) * (1 - fa)
	w01 := (1 - fe) * fa
	w10 := fe * (1 - fa)
	w11 := fe * fa

	taps := ds.taps
	row0 := e0 * ds.azimCount
	row1 := e1 * ds.azimCount
	o00 := (row0 + a0) * taps
	o01 := (row0 + a1) * taps
	o10 := (row1 + a0) * taps
	o11 := (row1 + a1) * taps

	l00, l01, l10, l11 := ds.leftIR[o00:o00+taps], ds.leftIR[o01:o01+taps], ds.leftIR[o10:o10+taps], ds.leftIR[o11:o11+taps]
	r00, r01, r10, r11 := ds.rightIR[o00:o00+taps], ds.rightIR[o01:o01+taps], ds.rightIR[o10:o10+taps], ds.rightIR[o11:o11+taps]

	for k := range taps {
		leftOut[k] = w00*l00[k] + w01*l01[k] + w10*l10[k] + w11*l11[k]
		rightOut[k] = w00*r00[k] + w01*r01[k] + w10*r10[k] + w11*r11[k]
	}

	dl, dr := ds.earDelaysSamples(azimuthDeg, elevationDeg)
	return float32(dl), float32(dr)
}

var (
	defaultHRTFCacheMu sync.Mutex
	defaultHRTFCache   = map[int]*HRTFDataset{}
)

// DefaultHRTFDataset returns the cached, immutable built-in minimum-phase HRIR spherical dataset
// calibrated for sampleRate (defaults to 48000 Hz when <= 0).
//
// The dataset embeds a KEMAR-calibrated psychoacoustic minimum-phase HRIR grid across 13 elevation
// rings (-90°..+90° in 15° steps) and 24 azimuths (-180°..+165° in 15° steps) modeling spherical-head
// diffraction (frequency-dependent ILD), forward/rear pinna shading, elevation-tracking pinna
// notches, Blauert overhead band emphasis, and below-horizon torso shadowing, paired with a
// Woodworth-Schlosberg fractional-delay ITD model.
func DefaultHRTFDataset(sampleRate int) *HRTFDataset {
	if sampleRate <= 0 {
		sampleRate = defaultSoftwareSampleRate
	}
	if sampleRate > maxEffectiveSampleRate {
		sampleRate = maxEffectiveSampleRate
	}
	defaultHRTFCacheMu.Lock()
	if ds, ok := defaultHRTFCache[sampleRate]; ok {
		defaultHRTFCacheMu.Unlock()
		return ds
	}
	defaultHRTFCacheMu.Unlock()

	built := buildDefaultHRTFDataset(sampleRate)

	defaultHRTFCacheMu.Lock()
	if existing, ok := defaultHRTFCache[sampleRate]; ok {
		defaultHRTFCacheMu.Unlock()
		return existing
	}
	defaultHRTFCache[sampleRate] = built
	defaultHRTFCacheMu.Unlock()
	return built
}

func buildDefaultHRTFDataset(sampleRate int) *HRTFDataset {
	const (
		elevs = hrtfGridElevations
		azims = hrtfGridAzimuths
		taps  = hrirTaps
	)
	total := elevs * azims * taps
	leftIR := make([]float32, total)
	rightIR := make([]float32, total)

	// Compute a single normalization scalar so front-horizon (0°, 0°) has unity average
	// passband magnitude and switching between stereo and HRTF keeps loudness matched.
	normGain := computeHRTFReferenceNorm(sampleRate)

	var scratch [taps]float32
	var poleIR [taps]float32

	for e := range elevs {
		elDeg := -90.0 + float64(e)*hrtfElevationStep
		isPole := e == 0 || e == elevs-1
		if isPole {
			synthesizeMinPhaseHRIR(poleIR[:], sampleRate, 0, elDeg, normGain)
			for a := range azims {
				off := (e*azims + a) * taps
				copy(leftIR[off:off+taps], poleIR[:])
				copy(rightIR[off:off+taps], poleIR[:])
			}
			continue
		}
		for a := range azims {
			// Grid azimuth in [-180, +165] for the source relative to the listener (+90 = right).
			azDeg := -180.0 + float64(a)*hrtfAzimuthStep
			off := (e*azims + a) * taps
			// Right ear sees source azimuth +azDeg (+90° is ipsilateral).
			synthesizeMinPhaseHRIR(scratch[:], sampleRate, azDeg, elDeg, normGain)
			copy(rightIR[off:off+taps], scratch[:])
			// Left ear sees mirrored source azimuth -azDeg (-90° source is ipsilateral to left ear).
			synthesizeMinPhaseHRIR(scratch[:], sampleRate, -azDeg, elDeg, normGain)
			copy(leftIR[off:off+taps], scratch[:])
		}
	}

	return &HRTFDataset{
		sampleRate:   sampleRate,
		taps:         taps,
		elevCount:    elevs,
		azimCount:    azims,
		headRadius:   DefaultHRTFHeadRadius,
		speedOfSound: float64(DefaultSpeedOfSound),
		leftIR:       leftIR,
		rightIR:      rightIR,
	}
}

func computeHRTFReferenceNorm(sampleRate int) float64 {
	// Normalize against front-horizon (0°, 0°) average linear magnitude across 200..4000 Hz
	// (clamped below 0.4 * Nyquist for low sample rates).
	hi := min(4000.0, 0.4*float64(sampleRate))
	lo := min(200.0, 0.25*hi)
	const steps = 32
	var sum float64
	for i := range steps {
		f := lo + (hi-lo)*float64(i)/float64(steps-1)
		sum += kemarEarMagnitude(f, 0, 0)
	}
	avg := sum / float64(steps)
	if !(avg > 0) || math.IsNaN(avg) {
		return 1
	}
	return 1.0 / avg
}

// kemarEarMagnitude returns the psychoacoustic target magnitude transfer function |H(f)| for a
// single ear where earAzDeg = +90° is directly ipsilateral, -90° is contralateral, 0° is front,
// and ±180° is directly behind; elDeg is in [-90°, +90°].
func kemarEarMagnitude(freqHz, earAzDeg, elDeg float64) float64 {
	if freqHz < 0 {
		freqHz = 0
	}
	az := earAzDeg * (math.Pi / 180.0)
	el := elDeg * (math.Pi / 180.0)
	cosEl := math.Cos(el)
	sx := cosEl * math.Sin(az) // +1 ipsilateral, -1 contralateral
	sy := math.Sin(el)         // +1 above, -1 below
	sz := cosEl * math.Cos(az) // +1 front, -1 behind

	// 1. Frequency-dependent spherical head shadow / diffraction (Brown-Duda / KEMAR ILD).
	// Low frequencies diffract around the head (~3 dB ILD); high frequencies above ~1.1 kHz
	// experience strong contralateral shadowing and mild ipsilateral diffraction boost (~16-18 dB ILD).
	const fcHead = 1100.0
	rHead := freqHz / fcHead
	wHead := (rHead * rHead) / (1.0 + rHead*rHead)
	hfHeadDB := 8.0*sx - 4.0*sx*sx // +4 dB ipsilateral, 0 dB median, -12 dB contralateral
	lfHeadDB := 1.4 * sx
	db := lfHeadDB + hfHeadDB*wHead

	// 2. Front-vs-back pinna directional shading and concha resonance.
	if sz > 0 {
		// Forward-facing pinna collects 3-5 kHz presence cleanly.
		db += 2.6 * sz * logFreqBell(freqHz, 3800.0, 0.50)
	} else if sz < 0 {
		back := -sz
		// Rear pinna flange shadows high frequencies above ~2.2 kHz and creates a ~6.8 kHz dip,
		// with a mild ~1.1 kHz lower-mid rear directional emphasis (Blauert rear band).
		const fcBack = 2200.0
		rBack := freqHz / fcBack
		wBack := (rBack * rBack) / (1.0 + rBack*rBack)
		db -= 6.0 * back * wBack
		db -= 4.5 * back * logFreqBell(freqHz, 6800.0, 0.35)
		db += 2.2 * back * logFreqBell(freqHz, 1100.0, 0.45)
	}

	// 3. Elevation cues: tracking pinna spectral notch + Blauert overhead boost + torso shadow.
	// Primary pinna notch sweeps upward in frequency with elevation (~5.3 kHz below -> 7.6 kHz horizon -> ~11 kHz above),
	// weakening near zenith where the pinna rim no longer shadows the direct overhead ray.
	notchHz := 7600.0 * math.Exp2(0.55*sy)
	notchDepthDB := 8.5 * (1.0 - 0.78*max(0.0, sy))
	db -= notchDepthDB * logFreqBell(freqHz, notchHz, 0.24)

	// Secondary pinna harmonic notch tracking ~1.45x primary.
	db -= 3.5 * (1.0 - 0.6*max(0.0, sy)) * logFreqBell(freqHz, notchHz*1.45, 0.22)

	if sy > 0 {
		// Overhead Blauert band (~8.2 kHz) and gentle shoulder-reflection dip (~1.8 kHz).
		db += 5.5 * sy * logFreqBell(freqHz, 8200.0, 0.42)
		db -= 2.4 * sy * logFreqBell(freqHz, 1800.0, 0.40)
	} else if sy < 0 {
		below := -sy
		// Torso/chest high-frequency shadowing above ~2.8 kHz and low-mid chest bounce (~750 Hz).
		const fcTorso = 2800.0
		rTorso := freqHz / fcTorso
		wTorso := (rTorso * rTorso) / (1.0 + rTorso*rTorso)
		db -= 5.8 * below * wTorso
		db += 2.6 * below * logFreqBell(freqHz, 750.0, 0.45)
	}

	return math.Pow(10.0, db/20.0)
}

// logFreqBell returns a smooth Gaussian bell in [0, 1] centered at centerHz with width octWidth in octaves.
func logFreqBell(freqHz, centerHz, octWidth float64) float64 {
	if freqHz <= 1e-3 || centerHz <= 1e-3 || octWidth <= 0 {
		return 0
	}
	oct := math.Log2(freqHz / centerHz)
	x := oct / octWidth
	return math.Exp(-0.5 * x * x)
}

// synthesizeMinPhaseHRIR computes a causal minimum-phase FIR filter of length len(dst) from the
// target KEMAR magnitude spectrum at (earAzDeg, elDeg) via real cepstrum Hilbert reconstruction.
func synthesizeMinPhaseHRIR(dst []float32, sampleRate int, earAzDeg, elDeg, normGain float64) {
	const n = hrtfFFTSize
	var buf [n]complex128
	half := n / 2

	// 1. Sample positive Hermitian-symmetric log-magnitude spectrum.
	for k := 0; k <= half; k++ {
		freq := float64(k) * float64(sampleRate) / float64(n)
		mag := kemarEarMagnitude(freq, earAzDeg, elDeg) * normGain
		if mag < 1e-4 {
			mag = 1e-4
		}
		lm := complex(math.Log(mag), 0)
		buf[k] = lm
		if k > 0 && k < half {
			buf[n-k] = lm
		}
	}

	// 2. Inverse FFT -> real cepstrum.
	radix2FFT(buf[:], true)

	// 3. Apply minimum-phase causal cepstral liftering window.
	for k := 1; k < half; k++ {
		buf[k] *= 2
	}
	for k := half + 1; k < n; k++ {
		buf[k] = 0
	}

	// 4. Forward FFT -> complex minimum-phase log spectrum, exponentiate -> complex transfer function.
	radix2FFT(buf[:], false)
	for k := range n {
		buf[k] = cmplx.Exp(buf[k])
	}

	// 5. Inverse FFT -> causal minimum-phase impulse response.
	radix2FFT(buf[:], true)

	// 6. Truncate to len(dst) with a smooth raised-cosine tail taper over the last 8 taps.
	taps := len(dst)
	taperStart := max(taps-8, 0)
	for k := range taps {
		v := real(buf[k])
		if k >= taperStart {
			frac := float64(k-taperStart+1) / float64(taps-taperStart+1)
			v *= 0.5 * (1.0 + math.Cos(math.Pi*frac))
		}
		dst[k] = float32(v)
	}
}

// radix2FFT performs an in-place Cooley-Tukey radix-2 FFT (or inverse FFT scaled by 1/N).
// len(a) must be a power of two.
func radix2FFT(a []complex128, inverse bool) {
	n := len(a)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			a[i], a[j] = a[j], a[i]
		}
	}
	sign := -1.0
	if inverse {
		sign = 1.0
	}
	for length := 2; length <= n; length <<= 1 {
		ang := sign * 2.0 * math.Pi / float64(length)
		wLen := complex(math.Cos(ang), math.Sin(ang))
		half := length >> 1
		for i := 0; i < n; i += length {
			w := complex(1, 0)
			for j := range half {
				u := a[i+j]
				v := a[i+j+half] * w
				a[i+j] = u + v
				a[i+j+half] = u - v
				w *= wLen
			}
		}
	}
	if inverse {
		invN := complex(1.0/float64(n), 0)
		for i := range n {
			a[i] *= invN
		}
	}
}

func wrapAzimuthDeg(deg float64) float64 {
	if math.IsNaN(deg) || math.IsInf(deg, 0) {
		return 0
	}
	a := math.Mod(deg+180.0, 360.0)
	if a < 0 {
		a += 360.0
	}
	a -= 180.0
	if a == -180.0 {
		return 180.0
	}
	return a
}

func sanitizeElevationDeg(deg float32) float32 {
	d := float64(deg)
	if math.IsNaN(d) {
		return 0
	}
	if math.IsInf(d, 1) {
		return 90
	}
	if math.IsInf(d, -1) {
		return -90
	}
	return float32(clampRange(d, -90, 90))
}

func sanitizeAzimuthDeg(deg float32) float32 {
	d := float64(deg)
	if math.IsNaN(d) || math.IsInf(d, 0) {
		return 0
	}
	v := float32(wrapAzimuthDeg(d))
	if v == 0 {
		return 0
	}
	return v
}

// buildFractionalShiftedFIR folds a 4-point cubic Lagrange fractional delay into h[0:taps] so
// the per-sample convolution uses integer ring-buffer indexing with sub-sample ITD accuracy.
// Returns the integer ring offset (>= 0) and writes outLen = taps + 3 taps into dst.
func buildFractionalShiftedFIR(dst []float32, h []float32, taps int, delaySamples float32) (intOffset int) {
	if delaySamples < 1 {
		delaySamples = 1
	}
	dInt := int(math.Floor(float64(delaySamples)))
	u := float64(delaySamples) - float64(dInt)

	// 4-point cubic Lagrange weights for m = -1, 0, 1, 2 at fractional offset u in [0, 1).
	wM1 := float32(-(u * (u - 1) * (u - 2)) / 6.0)
	w0 := float32(((u + 1) * (u - 1) * (u - 2)) / 2.0)
	w1 := float32(-((u + 1) * u * (u - 2)) / 2.0)
	w2 := float32(((u + 1) * u * (u - 1)) / 6.0)

	outLen := taps + 3
	clear(dst[:outLen])
	for k := range taps {
		hk := h[k]
		dst[k] += hk * wM1
		dst[k+1] += hk * w0
		dst[k+2] += hk * w1
		dst[k+3] += hk * w2
	}
	intOffset = dInt - 1
	if intOffset < 0 {
		intOffset = 0
	}
	return intOffset
}

// hrtfFilterState holds one pre-shifted binaural filter pair ready for single-loop FIR convolution.
type hrtfFilterState struct {
	tapsL [hrirConvolveTaps]float32
	tapsR [hrirConvolveTaps]float32
	offL  int
	offR  int
	len   int
}

// BinauralVoice applies real-time pure-Go HRTF binaural spatialization (minimum-phase HRIR FIR
// convolution, explicit fractional-delay ITD, bilinear spherical interpolation, and smooth filter
// crossfading) to interleaved stereo or mono float32 PCM blocks with zero per-block heap allocations.
//
// When mono mode is enabled via SetMono(true), HRTF filtering and ITD delay are cleanly bypassed
// so mono accessibility playback suffers no comb-filtering coloration.
type BinauralVoice struct {
	ds *HRTFDataset

	// Target & applied direction in degrees (azimuth in (-180, 180], elevation in [-90, 90]).
	targetAz  float32
	targetEl  float32
	appliedAz float32
	appliedEl float32
	dirty     bool
	primed    bool

	// Gain smoothing.
	curGain    float32
	targetGain float32
	gainStep   float32
	gainLeft   int

	// Mono accessibility bypass with smooth crossfade when toggled live.
	targetMono bool
	curMono    bool
	prevMono   bool

	// Crossfade state between prev and cur filter/mode pairs.
	crossfadeSamples int
	fadePos          int
	fadeLen          int

	cur  hrtfFilterState
	prev hrtfFilterState

	// Pre-allocated interpolation scratch buffers (avoiding stack/heap escapes in Process).
	interpL [hrirTaps]float32
	interpR [hrirTaps]float32

	// Mono input history ring buffer for ITD delay + FIR convolution.
	ring     [hrtfRingSize]float32
	writePos int
}

// NewBinauralVoice creates a stateful real-time HRTF binaural voice processor for sampleRate
// using DefaultHRTFDataset(sampleRate).
func NewBinauralVoice(sampleRate int) *BinauralVoice {
	return NewBinauralVoiceWithDataset(DefaultHRTFDataset(sampleRate))
}

// NewBinauralVoiceWithDataset creates a stateful real-time HRTF binaural voice processor backed
// by ds (defaults to DefaultHRTFDataset(48000) when nil).
func NewBinauralVoiceWithDataset(ds *HRTFDataset) *BinauralVoice {
	v := &BinauralVoice{}
	v.init(ds)
	return v
}

func (v *BinauralVoice) init(ds *HRTFDataset) {
	if ds == nil {
		ds = DefaultHRTFDataset(defaultSoftwareSampleRate)
	}
	v.ds = ds
	v.curGain = 1
	v.targetGain = 1
	v.crossfadeSamples = defaultCrossfadeSamplesFor(ds.sampleRate)
	v.dirty = true
	v.primed = false
	v.snapFilters()
}

func defaultCrossfadeSamplesFor(sampleRate int) int {
	if sampleRate <= 0 {
		sampleRate = defaultSoftwareSampleRate
	}
	n := int(math.Round(defaultHRTFCrossMs * 0.001 * float64(sampleRate)))
	if n < minHRTFCrossSamples {
		n = minHRTFCrossSamples
	}
	if n > maxHRTFCrossSamples {
		n = maxHRTFCrossSamples
	}
	return n
}

// SampleRate returns the voice's sample rate in hertz.
func (v *BinauralVoice) SampleRate() int {
	if v == nil || v.ds == nil {
		return 0
	}
	return v.ds.sampleRate
}

// SetDirection sets the target listener-relative direction in degrees: azimuthDeg wraps into
// (-180, 180] (0 front, +90 right, -90 left, ±180 behind) and elevationDeg clamps to [-90, 90]
// (+90 directly above, 0 horizon, -90 directly below). Direction changes crossfade smoothly
// during subsequent Process or ProcessMono calls with zero zipper noise.
func (v *BinauralVoice) SetDirection(azimuthDeg, elevationDeg float32) {
	if v == nil {
		return
	}
	az := sanitizeAzimuthDeg(azimuthDeg)
	el := sanitizeElevationDeg(elevationDeg)
	if v.primed && v.targetAz == az && v.targetEl == el {
		return
	}
	v.targetAz = az
	v.targetEl = el
	v.dirty = true
}

// SetDirectionVec sets the target direction from a listener-local vector (right, up, forward).
// Zero or non-finite vectors default to straight ahead (0°, 0°).
func (v *BinauralVoice) SetDirectionVec(right, up, forward float32) {
	if v == nil {
		return
	}
	az, el, ok := directionAnglesFromLocal(float64(right), float64(up), float64(forward))
	if !ok {
		v.SetDirection(0, 0)
		return
	}
	v.SetDirection(az, el)
}

// SetDirectionFromListener computes the relative direction from l to pos in world space and
// updates v's target azimuth and elevation.
func (v *BinauralVoice) SetDirectionFromListener(l Listener3D, pos Vec3) {
	if v == nil {
		return
	}
	az, el, ok := l.Direction(pos)
	if !ok {
		v.SetDirection(0, 0)
		return
	}
	v.SetDirection(az, el)
}

// Direction returns the voice's current target (azimuthDeg, elevationDeg) in degrees.
func (v *BinauralVoice) Direction() (azimuthDeg, elevationDeg float32) {
	if v == nil {
		return 0, 0
	}
	return v.targetAz, v.targetEl
}

// SetGain sets the voice's linear gain multiplier (>= 0; NaN, infinite, or negative clamps to 0).
func (v *BinauralVoice) SetGain(gain float32) {
	if v == nil {
		return
	}
	g := sanitizeGain32(gain)
	if !v.primed {
		v.curGain = g
		v.targetGain = g
		v.gainLeft = 0
		return
	}
	if g == v.targetGain {
		return
	}
	v.targetGain = g
	sr := defaultSoftwareSampleRate
	if v.ds != nil && v.ds.sampleRate > 0 {
		sr = min(v.ds.sampleRate, maxEffectiveSampleRate)
	}
	ramp := max(int(math.Round(hrtfGainSmoothMs*0.001*float64(sr))), 16)
	v.gainStep = (v.targetGain - v.curGain) / float32(ramp)
	v.gainLeft = ramp
}

// Gain returns the voice's target linear gain multiplier.
func (v *BinauralVoice) Gain() float32 {
	if v == nil {
		return 0
	}
	return v.targetGain
}

// SetMono enables or disables mono accessibility bypass. When mono is true, HRTF filtering and
// ITD delay are bypassed cleanly so both stereo output channels receive identical uncolored mono.
func (v *BinauralVoice) SetMono(mono bool) {
	if v == nil {
		return
	}
	if !v.primed {
		v.targetMono = mono
		v.curMono = mono
		v.prevMono = mono
		return
	}
	if v.targetMono == mono {
		return
	}
	v.targetMono = mono
	v.dirty = true
}

// Mono reports whether mono accessibility bypass is enabled on v.
func (v *BinauralVoice) Mono() bool {
	if v == nil {
		return false
	}
	return v.targetMono
}

// SetCrossfadeSamples sets the filter crossfade duration in samples used when azimuth, elevation,
// or mono bypass changes (clamped to [16, 2048]).
func (v *BinauralVoice) SetCrossfadeSamples(n int) {
	if v == nil {
		return
	}
	if n < minHRTFCrossSamples {
		n = minHRTFCrossSamples
	}
	if n > maxHRTFCrossSamples {
		n = maxHRTFCrossSamples
	}
	v.crossfadeSamples = n
}

// CrossfadeSamples returns the filter crossfade duration in samples.
func (v *BinauralVoice) CrossfadeSamples() int {
	if v == nil {
		return 0
	}
	return v.crossfadeSamples
}

// Reset clears delay and convolution history and snaps the active HRTF filter and gain to their
// target values without crossfading.
func (v *BinauralVoice) Reset() {
	if v == nil {
		return
	}
	clear(v.ring[:])
	v.writePos = 0
	v.curGain = v.targetGain
	v.gainLeft = 0
	v.curMono = v.targetMono
	v.prevMono = v.targetMono
	v.fadePos = 0
	v.fadeLen = 0
	v.primed = false
	v.dirty = true
	v.snapFilters()
}

func (v *BinauralVoice) loadFilterInto(dst *hrtfFilterState, az, el float32) {
	ds := v.ds
	if ds == nil {
		ds = DefaultHRTFDataset(defaultSoftwareSampleRate)
		v.ds = ds
	}
	taps := ds.taps
	dl, dr := ds.Interpolate(az, el, v.interpL[:taps], v.interpR[:taps])
	dst.offL = buildFractionalShiftedFIR(dst.tapsL[:], v.interpL[:taps], taps, dl)
	dst.offR = buildFractionalShiftedFIR(dst.tapsR[:], v.interpR[:taps], taps, dr)
	dst.len = taps + 3
}

func (v *BinauralVoice) snapFilters() {
	v.loadFilterInto(&v.cur, v.targetAz, v.targetEl)
	v.prev = v.cur
	v.appliedAz = v.targetAz
	v.appliedEl = v.targetEl
	v.curMono = v.targetMono
	v.prevMono = v.targetMono
	v.dirty = false
	v.fadePos = 0
	v.fadeLen = 0
}

func (v *BinauralVoice) beginTransitionIfNeeded() {
	if !v.dirty || v.fadePos < v.fadeLen {
		return
	}
	if !v.primed {
		v.snapFilters()
		v.primed = true
		return
	}
	if v.appliedAz == v.targetAz && v.appliedEl == v.targetEl && v.curMono == v.targetMono {
		v.dirty = false
		return
	}
	if v.curMono && v.targetMono {
		v.appliedAz = v.targetAz
		v.appliedEl = v.targetEl
		v.dirty = false
		return
	}
	v.prev = v.cur
	v.prevMono = v.curMono
	v.curMono = v.targetMono
	if !v.curMono {
		v.loadFilterInto(&v.cur, v.targetAz, v.targetEl)
	}
	v.appliedAz = v.targetAz
	v.appliedEl = v.targetEl
	v.dirty = false
	fadeLen := v.crossfadeSamples
	if fadeLen < minHRTFCrossSamples {
		fadeLen = minHRTFCrossSamples
	}
	v.fadePos = 0
	v.fadeLen = fadeLen
}

func (v *BinauralVoice) stepGain() float32 {
	if v.gainLeft > 0 {
		v.curGain += v.gainStep
		v.gainLeft--
		if v.gainLeft == 0 {
			v.curGain = v.targetGain
		}
	}
	return v.curGain
}

// convolvePair runs the pre-shifted integer-indexed FIR dot product for left and right ears against v.ring.
func (v *BinauralVoice) convolvePair(f *hrtfFilterState, writeIdx int) (outL, outR float32) {
	baseL := writeIdx - f.offL
	baseR := writeIdx - f.offR
	n := f.len
	tL := f.tapsL[:n]
	tR := f.tapsR[:n]
	var accL, accR float32
	for j := range n {
		accL += tL[j] * v.ring[(baseL-j)&hrtfRingMask]
		accR += tR[j] * v.ring[(baseR-j)&hrtfRingMask]
	}
	return accL, accR
}

func (v *BinauralVoice) stepSample(monoIn float32) (outL, outR float32) {
	monoIn = sanitizeSample32(monoIn)
	w := v.writePos
	v.ring[w] = monoIn
	v.writePos = (w + 1) & hrtfRingMask

	if v.fadePos >= v.fadeLen && v.dirty {
		v.beginTransitionIfNeeded()
	}

	g := v.stepGain()
	if v.fadePos < v.fadeLen {
		var pL, pR, cL, cR float32
		if v.prevMono {
			pL, pR = monoIn, monoIn
		} else {
			pL, pR = v.convolvePair(&v.prev, w)
		}
		if v.curMono {
			cL, cR = monoIn, monoIn
		} else {
			cL, cR = v.convolvePair(&v.cur, w)
		}
		t := float32(v.fadePos+1) / float32(v.fadeLen)
		oneMinusT := 1.0 - t
		v.fadePos++
		return (oneMinusT*pL + t*cL) * g, (oneMinusT*pR + t*cR) * g
	}

	if v.curMono {
		out := monoIn * g
		return out, out
	}
	l, r := v.convolvePair(&v.cur, w)
	return l * g, r * g
}

// Process applies HRTF binaural spatialization in place to an interleaved stereo float32 block
// with zero heap allocations. Stereo input frames are summed to mono before binaural filtering.
// Implements EffectInstance so BinauralVoice can also run directly on a SoftwareMixer bus.
func (v *BinauralVoice) Process(block []float32) {
	if v == nil || len(block) < 2 || len(block)%2 != 0 {
		return
	}
	if !v.primed {
		if v.dirty {
			v.snapFilters()
		}
		v.primed = true
	} else if v.dirty && v.fadePos >= v.fadeLen {
		v.beginTransitionIfNeeded()
	}
	frames := len(block) / 2
	for f := range frames {
		i := f * 2
		monoIn := 0.5 * (block[i] + block[i+1])
		l, r := v.stepSample(monoIn)
		block[i] = l
		block[i+1] = r
	}
}

// ProcessMono spatializes mono input samples in srcMono into interleaved stereo samples in
// dstStereo (which must have length >= 2*len(srcMono)) with zero heap allocations.
func (v *BinauralVoice) ProcessMono(dstStereo, srcMono []float32) {
	if v == nil || len(srcMono) == 0 || len(dstStereo) < len(srcMono)*2 {
		return
	}
	if !v.primed {
		if v.dirty {
			v.snapFilters()
		}
		v.primed = true
	} else if v.dirty && v.fadePos >= v.fadeLen {
		v.beginTransitionIfNeeded()
	}
	for f, monoIn := range srcMono {
		l, r := v.stepSample(monoIn)
		i := f * 2
		dstStereo[i] = l
		dstStereo[i+1] = r
	}
}

// directionAnglesFromLocal converts a listener-local vector (right, up, forward) into spherical
// (azimuthDeg in (-180, 180], elevationDeg in [-90, 90]) degrees.
func directionAnglesFromLocal(right, up, forward float64) (azimuthDeg, elevationDeg float32, ok bool) {
	dir, valid := norm3(right, up, forward)
	if !valid {
		return 0, 0, false
	}
	elRad := math.Asin(clampRange(dir.y, -1, 1))
	azRad := math.Atan2(dir.x, dir.z)
	az := float32(wrapAzimuthDeg(azRad * (180.0 / math.Pi)))
	el := float32(clampRange(elRad*(180.0/math.Pi), -90, 90))
	if az == 0 {
		az = 0
	}
	if el == 0 {
		el = 0
	}
	return az, el, true
}

type binauralEffect struct {
	azimuthDeg   float64
	elevationDeg float64
	valid        bool
}

// Binaural returns a bus effect that spatializes a stereo signal at a fixed listener-relative
// azimuthDeg (in [-180, 180]: 0 front, +90 right, -90 left, ±180 behind) and elevationDeg
// (in [-90, 90]: +90 above, 0 horizon, -90 below) using the built-in pure-Go HRTF dataset.
// Mono buffers and non-finite angles leave samples unchanged.
func Binaural(azimuthDeg, elevationDeg float64) BusEffect {
	if !finite(azimuthDeg) || !finite(elevationDeg) {
		return binauralEffect{}
	}
	return binauralEffect{
		azimuthDeg:   wrapAzimuthDeg(azimuthDeg),
		elevationDeg: clampRange(elevationDeg, -90, 90),
		valid:        true,
	}
}

// ProcessSamples applies HRTF binaural spatialization offline to interleaved stereo samples in place.
func (b binauralEffect) ProcessSamples(samples []float64, sampleRate, channels int) {
	if !b.valid || sampleRate <= 0 || channels != 2 || len(samples) < 2 {
		return
	}
	voice := NewBinauralVoice(sampleRate)
	voice.SetDirection(float32(b.azimuthDeg), float32(b.elevationDeg))
	voice.Reset()
	frames := len(samples) / 2
	const chunkFrames = 256
	var tmp [chunkFrames * 2]float32
	for off := 0; off < frames; off += chunkFrames {
		n := min(chunkFrames, frames-off)
		for f := range n {
			idx := (off + f) * 2
			tmp[f*2] = float32(samples[idx])
			tmp[f*2+1] = float32(samples[idx+1])
		}
		voice.Process(tmp[:n*2])
		for f := range n {
			idx := (off + f) * 2
			samples[idx] = float64(tmp[f*2])
			samples[idx+1] = float64(tmp[f*2+1])
		}
	}
}

// Instance creates a stateful real-time BinauralVoice processor for stereo SoftwareMixer buses.
func (b binauralEffect) Instance(sampleRate, channels int) EffectInstance {
	if !b.valid || sampleRate <= 0 || channels != 2 {
		return noopEffectInstance{}
	}
	voice := NewBinauralVoice(sampleRate)
	voice.SetDirection(float32(b.azimuthDeg), float32(b.elevationDeg))
	voice.Reset()
	return voice
}

package sound

import (
	"math"
	"slices"
)

// EffectInstance processes one software-mixer stream and retains state between blocks.
type EffectInstance interface{ Process(block []float32) }

// StatefulBusEffect optionally creates a stateful stream processor for a sample rate and channel count.
type StatefulBusEffect interface {
	BusEffect
	Instance(sampleRate, channels int) EffectInstance
}

// SoftwareOptions configures an in-memory software mixer renderer.
type SoftwareOptions struct {
	SampleRate int
	Channels   int
}

type busSend struct {
	target string
	amount float32
}

// SoftwareMixer mixes interleaved float32 voices through named effect chains on the engine goroutine.
type SoftwareMixer struct {
	sampleRate, channels int
	spatialMode          SpatialMode
	mono                 bool
	buses                map[string][]EffectInstance
	sends                map[string][]busSend
	scratch              []float32
	voiceScratch         []float32
	sendScratch          []float32
	taps                 map[string][]float32
	order                []string
	knownOrder           map[string]struct{}
	orderDirty           bool
	extra                []string
}

// NewSoftwareMixer creates a deterministic CPU mixer. Defaults are 48000 Hz stereo.
func NewSoftwareMixer(opts SoftwareOptions) *SoftwareMixer {
	if opts.SampleRate <= 0 {
		opts.SampleRate = 48000
	}
	if opts.Channels <= 0 {
		opts.Channels = 2
	}
	return &SoftwareMixer{
		sampleRate: opts.SampleRate,
		channels:   opts.Channels,
		buses:      map[string][]EffectInstance{},
		sends:      map[string][]busSend{},
		taps:       map[string][]float32{},
		knownOrder: map[string]struct{}{},
	}
}

// SetBusSend configures an auxiliary post-effect send from bus to sendBus at amount in [0, 1].
// Setting amount <= 0 or NaN removes the send; self-sends (bus == sendBus) are ignored to prevent feedback loops.
func (m *SoftwareMixer) SetBusSend(bus, sendBus string, amount float32) {
	if m == nil || bus == "" || sendBus == "" || bus == sendBus {
		return
	}
	if m.sends == nil {
		m.sends = map[string][]busSend{}
	}
	amt := sanitizeDuckAmount(amount)
	list := m.sends[bus]
	idx := slices.IndexFunc(list, func(s busSend) bool { return s.target == sendBus })
	if amt <= 0 {
		if idx >= 0 {
			list = slices.Delete(list, idx, idx+1)
			if len(list) == 0 {
				delete(m.sends, bus)
			} else {
				m.sends[bus] = list
			}
		}
		return
	}
	if idx >= 0 {
		list[idx].amount = amt
		m.sends[bus] = list
		return
	}
	list = append(list, busSend{target: sendBus, amount: amt})
	slices.SortFunc(list, func(a, b busSend) int {
		if a.target < b.target {
			return -1
		}
		if a.target > b.target {
			return 1
		}
		return 0
	})
	m.sends[bus] = list
}

// BusSend returns the configured auxiliary send amount in [0, 1] from bus to sendBus, or 0 if unset.
func (m *SoftwareMixer) BusSend(bus, sendBus string) float32 {
	if m == nil || len(m.sends) == 0 {
		return 0
	}
	for _, s := range m.sends[bus] {
		if s.target == sendBus {
			return s.amount
		}
	}
	return 0
}

// SetSpatialMode sets the default 3D spatialization mode (SpatialModeStereo or SpatialModeHRTF)
// inherited by voices created via NewVoice.
func (m *SoftwareMixer) SetSpatialMode(mode SpatialMode) {
	if m == nil {
		return
	}
	if mode != SpatialModeHRTF {
		mode = SpatialModeStereo
	}
	m.spatialMode = mode
}

// SpatialMode returns m's configured 3D spatialization mode (SpatialModeStereo by default).
func (m *SoftwareMixer) SpatialMode() SpatialMode {
	if m == nil {
		return SpatialModeStereo
	}
	return m.spatialMode
}

// SetHeadphoneMode toggles headphone binaural HRTF spatialization on m (true selects
// SpatialModeHRTF; false restores SpatialModeStereo).
func (m *SoftwareMixer) SetHeadphoneMode(enabled bool) {
	if enabled {
		m.SetSpatialMode(SpatialModeHRTF)
	} else {
		m.SetSpatialMode(SpatialModeStereo)
	}
}

// HeadphoneMode reports whether m is configured for headphone HRTF spatialization.
func (m *SoftwareMixer) HeadphoneMode() bool {
	return m != nil && m.spatialMode == SpatialModeHRTF
}

// SetMono enables or disables mono accessibility mode on m. When mono is true, MixVoice and
// binaural bus effects cleanly bypass HRTF processing and stereo output is summed to mono.
func (m *SoftwareMixer) SetMono(mono bool) {
	if m == nil {
		return
	}
	m.mono = mono
}

// Mono reports whether mono accessibility mode is enabled on m.
func (m *SoftwareMixer) Mono() bool {
	return m != nil && m.mono
}

// svfLowPassCoeffs holds Andrew Simper's Cytomic TPT SVF coefficients for a 2-pole Butterworth
// low-pass filter (Q = 1/sqrt(2), damping k = sqrt(2)). Unlike Direct-Form biquads, TPT SVF
// capacitor integrator states stay strictly bounded with zero overshoot under arbitrary instant
// cutoff jumps and remain unconditionally stable down to arbitrarily small positive cutoffs.
type svfLowPassCoeffs struct {
	a1, a2, a3 float64
}

func computeSVFLowPassCoeffs(cutoffHz float64, sampleRate int) svfLowPassCoeffs {
	norm := cutoffHz / float64(sampleRate)
	if norm > 0.499 {
		norm = 0.499
	}
	g := math.Tan(math.Pi * norm)
	const k = math.Sqrt2
	a1 := 1.0 / (1.0 + g*(g+k))
	a2 := g * a1
	a3 := g * a2
	return svfLowPassCoeffs{a1: a1, a2: a2, a3: a3}
}

// SoftwareVoice applies per-playback gain, equal-power stereo panning or pure-Go binaural HRTF
// spatialization, and a live modulation-safe stateful distance low-pass filter to interleaved
// float32 PCM blocks with zero per-block heap allocations.
type SoftwareVoice struct {
	sampleRate  int
	channels    int
	spatialMode SpatialMode
	mono        bool
	gain        float32
	pan         float32
	cutoffHz    float32
	filterOn    bool
	zeroOut     bool
	svf         svfLowPassCoeffs
	ic1eq       []float64
	ic2eq       []float64
	// Voice parameter smoothing and SpatialMode crossfade state for click-free live transitions.
	primed        bool
	smoothSamples int
	curL          float32
	curR          float32
	curMonoG      float32
	modeFadePos   int
	modeFadeLen   int
	modeFromHRTF  bool
	binaural      BinauralVoice
	analyzer      *Analyzer
	analyzerInst  EffectInstance
	analyser      *Analyser
	analyserInst  EffectInstance
}

// NewSoftwareVoice creates a stateful per-playback voice processor for sampleRate and channels.
func NewSoftwareVoice(sampleRate, channels int) *SoftwareVoice {
	if sampleRate <= 0 {
		sampleRate = 48000
	}
	if channels <= 0 {
		channels = 2
	}
	if channels > maxAudioChannels {
		channels = maxAudioChannels
	}
	v := &SoftwareVoice{
		sampleRate:    sampleRate,
		channels:      channels,
		gain:          1,
		smoothSamples: defaultVoiceSmoothSamples(sampleRate),
		ic1eq:         make([]float64, channels),
		ic2eq:         make([]float64, channels),
	}
	if channels == 2 {
		v.binaural.init(DefaultHRTFDataset(sampleRate))
	}
	return v
}

// NewVoice creates a SoftwareVoice matching m's sample rate, channel count, spatial mode, and mono setting.
func (m *SoftwareMixer) NewVoice() *SoftwareVoice {
	if m == nil {
		return NewSoftwareVoice(48000, 2)
	}
	v := NewSoftwareVoice(m.sampleRate, m.channels)
	v.SetSpatialMode(m.spatialMode)
	v.SetMono(m.mono)
	return v
}

// SetSpatialMode selects how v spatializes 2-channel audio: SpatialModeStereo (default equal-power
// panning) or SpatialModeHRTF (pure-Go binaural HRTF with ITD and elevation/pinna cues).
// Live mode changes on an active stereo voice crossfade smoothly without clicks or allocations.
func (v *SoftwareVoice) SetSpatialMode(mode SpatialMode) {
	if v == nil {
		return
	}
	if mode != SpatialModeHRTF {
		mode = SpatialModeStereo
	}
	if v.spatialMode == mode {
		return
	}
	prevMode := v.spatialMode
	v.spatialMode = mode
	if v.channels != 2 {
		return
	}
	if !v.primed {
		v.modeFadePos = 0
		v.modeFadeLen = 0
		if mode == SpatialModeHRTF {
			v.binaural.Reset()
			v.binaural.SetGain(v.gain)
			v.binaural.SetMono(v.mono)
		}
		return
	}
	if v.modeFadePos < v.modeFadeLen {
		// Reversing direction mid-crossfade: invert progress continuously without a click.
		v.modeFadePos = v.modeFadeLen - v.modeFadePos
		v.modeFromHRTF = (prevMode == SpatialModeHRTF)
		return
	}
	v.modeFromHRTF = (prevMode == SpatialModeHRTF)
	v.modeFadePos = 0
	fadeLen := v.binaural.CrossfadeSamples()
	if fadeLen < v.smoothSamples {
		fadeLen = v.smoothSamples
	}
	if fadeLen < 16 {
		fadeLen = 16
	}
	v.modeFadeLen = fadeLen
	if mode == SpatialModeHRTF {
		// Keep the warm binaural input ring intact so HRTF convolution starts immediately
		// without a zero-delay gap, while snapping filter/gain/mono to the live targets.
		v.binaural.primed = false
		v.binaural.fadePos = 0
		v.binaural.fadeLen = 0
		v.binaural.dirty = true
		v.binaural.SetGain(v.gain)
		v.binaural.SetMono(v.mono)
	}
}

// SpatialMode returns v's active spatialization mode.
func (v *SoftwareVoice) SpatialMode() SpatialMode {
	if v == nil {
		return SpatialModeStereo
	}
	return v.spatialMode
}

// SetPanningModel selects how v spatializes 2-channel audio: PanningEqualPower (default
// equal-power stereo panning) or PanningHRTF (pure-Go binaural HRTF with fractional-delay ITD,
// contralateral head-shadow ILD, and elevation/front-back pinna cues).
func (v *SoftwareVoice) SetPanningModel(model PanningModel) {
	if v == nil {
		return
	}
	v.SetSpatialMode(model.spatialMode())
}

// PanningModel returns v's active 3D panning model (PanningEqualPower or PanningHRTF).
func (v *SoftwareVoice) PanningModel() PanningModel {
	if v == nil || v.spatialMode != SpatialModeHRTF {
		return PanningEqualPower
	}
	return PanningHRTF
}

// SetDirection updates v's listener-relative direction in degrees (azimuthDeg in (-180, 180],
// elevationDeg in [-90, 90]) used when SpatialModeHRTF is active. Direction changes crossfade
// smoothly without zipper noise or heap allocations.
func (v *SoftwareVoice) SetDirection(azimuthDeg, elevationDeg float32) {
	if v == nil {
		return
	}
	v.binaural.SetDirection(azimuthDeg, elevationDeg)
}

// Direction returns v's current HRTF target (azimuthDeg, elevationDeg) in degrees.
func (v *SoftwareVoice) Direction() (azimuthDeg, elevationDeg float32) {
	if v == nil {
		return 0, 0
	}
	return v.binaural.Direction()
}

// SetMono enables or disables mono accessibility bypass on v. When mono is true, HRTF processing
// and stereo panning are cleanly bypassed so both stereo channels carry identical uncolored mono.
func (v *SoftwareVoice) SetMono(mono bool) {
	if v == nil {
		return
	}
	v.mono = mono
	if v.channels == 2 {
		v.binaural.SetMono(mono)
	}
}

// Mono reports whether mono accessibility bypass is active on v.
func (v *SoftwareVoice) Mono() bool {
	return v != nil && v.mono
}

// SetGain sets the voice's linear gain multiplier (>= 0; NaN or negative clamps to 0).
func (v *SoftwareVoice) SetGain(gain float32) {
	if v == nil {
		return
	}
	if gain != gain || gain < 0 || math.IsInf(float64(gain), 0) {
		v.gain = 0
		if v.channels == 2 {
			v.binaural.SetGain(0)
		}
		return
	}
	v.gain = gain
	if v.channels == 2 {
		v.binaural.SetGain(gain)
	}
}

// Gain returns the voice's current gain multiplier.
func (v *SoftwareVoice) Gain() float32 {
	if v == nil {
		return 0
	}
	return v.gain
}

// SetPan sets the voice's stereo pan in [-1, 1] (-1 full left, 0 center, +1 full right).
func (v *SoftwareVoice) SetPan(pan float32) {
	if v == nil {
		return
	}
	v.pan = clampPan(pan)
}

// Pan returns the voice's current stereo pan in [-1, 1].
func (v *SoftwareVoice) Pan() float32 {
	if v == nil {
		return 0
	}
	return v.pan
}

// SetCutoffHz updates the voice's live low-pass filter cutoff frequency in hertz without resetting
// filter delay state, so distance low-pass filtering sweeps smoothly as a source moves without
// modulation overshoot. Setting hz <= 0, non-finite, or >= Nyquist bypasses the filter cleanly.
func (v *SoftwareVoice) SetCutoffHz(hz float32) {
	if v == nil {
		return
	}
	f := float64(hz)
	nyquist := 0.5 * float64(v.sampleRate)
	if !(f > 0) || math.IsNaN(f) || math.IsInf(f, 0) || f >= nyquist {
		if v.filterOn || v.zeroOut {
			clear(v.ic1eq)
			clear(v.ic2eq)
		}
		v.cutoffHz = 0
		v.filterOn = false
		v.zeroOut = false
		return
	}
	if v.cutoffHz == hz && v.filterOn {
		return
	}
	v.cutoffHz = hz
	v.svf = computeSVFLowPassCoeffs(f, v.sampleRate)
	v.filterOn = true
	v.zeroOut = false
}

// CutoffHz returns the voice's current low-pass cutoff frequency in hertz (0 when bypassed).
func (v *SoftwareVoice) CutoffHz() float32 {
	if v == nil {
		return 0
	}
	return v.cutoffHz
}

// SetAnalyzer attaches or detaches a real-time Analyzer tap on v so every processed voice block
// is analyzed post-gain/filter without per-block heap allocations. Passing nil detaches the tap.
func (v *SoftwareVoice) SetAnalyzer(a *Analyzer) {
	if v == nil {
		return
	}
	v.analyzer = a
	if a == nil {
		v.analyzerInst = nil
		return
	}
	v.analyzerInst = a.Instance(v.sampleRate, v.channels)
}

// Analyzer returns the real-time Analyzer tap attached to v, or nil when none is set.
func (v *SoftwareVoice) Analyzer() *Analyzer {
	if v == nil {
		return nil
	}
	return v.analyzer
}

// SetAnalyser attaches or detaches a real-time FFT Analyser tap on v so every processed voice block
// is analyzed post-gain/filter without modifying samples or allocating heap memory. Passing nil detaches the tap.
func (v *SoftwareVoice) SetAnalyser(a *Analyser) {
	if v == nil {
		return
	}
	v.analyser = a
	if a == nil {
		v.analyserInst = nil
		return
	}
	v.analyserInst = a.Instance(v.sampleRate, v.channels)
}

// Analyser returns the real-time FFT Analyser tap attached to v, or nil when none is set.
func (v *SoftwareVoice) Analyser() *Analyser {
	if v == nil {
		return nil
	}
	return v.analyser
}

// Reset clears the voice's internal filter, binaural delay memory, and any attached analyzer tap state.
func (v *SoftwareVoice) Reset() {
	if v == nil {
		return
	}
	clear(v.ic1eq)
	clear(v.ic2eq)
	v.primed = false
	v.curL = 0
	v.curR = 0
	v.curMonoG = 0
	v.modeFadePos = 0
	v.modeFadeLen = 0
	v.modeFromHRTF = false
	if v.channels == 2 {
		v.binaural.Reset()
	}
	if v.analyzer != nil {
		v.analyzer.Reset()
	}
	if v.analyser != nil {
		v.analyser.Reset()
	}
}

func defaultVoiceSmoothSamples(sampleRate int) int {
	if sampleRate <= 0 {
		sampleRate = defaultSoftwareSampleRate
	}
	n := int(math.Round(0.002 * float64(sampleRate)))
	if n < 16 {
		n = 16
	}
	if n > 256 {
		n = 256
	}
	return n
}

// Process applies the voice's gain, stereo pan or HRTF binaural spatialization (for 2-channel blocks),
// and low-pass filter in place with zero per-block heap allocations.
func (v *SoftwareVoice) Process(block []float32) {
	v.process(block, false)
}

func (v *SoftwareVoice) stereoTargetGains() (targetL, targetR float32) {
	if v.pan != 0 {
		// Equal-power stereo panning with center-unity normalization (sqrt(2) * cos/sin at pan=0 => 1).
		angle := (float64(v.pan) + 1) * (math.Pi * 0.25)
		return float32(math.Cos(angle)*math.Sqrt2) * v.gain, float32(math.Sin(angle)*math.Sqrt2) * v.gain
	}
	return v.gain, v.gain
}

func (v *SoftwareVoice) process(block []float32, forceMono bool) {
	if v == nil || len(block) == 0 || v.channels <= 0 || len(block)%v.channels != 0 {
		return
	}
	mono := v.mono || forceMono
	inModeFade := v.channels == 2 && v.modeFadePos < v.modeFadeLen
	silentNow := v.zeroOut
	if !silentNow && v.gain == 0 && !inModeFade {
		if !v.primed {
			silentNow = true
		} else if v.channels == 2 && v.spatialMode == SpatialModeHRTF {
			silentNow = v.binaural.curGain == 0 && v.binaural.gainLeft == 0
		} else {
			silentNow = v.curL == 0 && v.curR == 0 && v.curMonoG == 0
		}
	}
	if silentNow {
		clear(block)
		clear(v.ic1eq)
		clear(v.ic2eq)
		v.curL = 0
		v.curR = 0
		v.curMonoG = 0
		v.modeFadePos = 0
		v.modeFadeLen = 0
		if v.channels == 2 {
			clear(v.binaural.ring[:])
			v.binaural.writePos = 0
		}
		if v.analyzerInst != nil {
			v.analyzerInst.Process(block)
		}
		if v.analyserInst != nil {
			v.analyserInst.Process(block)
		}
		return
	}
	frames := len(block) / v.channels
	startFrame := 0

	// Smoothly crossfade live SpatialModeHRTF <-> SpatialModeStereo transitions over modeFadeLen samples.
	if inModeFade {
		if mono != v.binaural.Mono() {
			v.binaural.SetMono(mono)
		}
		if !v.binaural.primed {
			if v.binaural.dirty {
				v.binaural.snapFilters()
			}
			v.binaural.primed = true
		} else if v.binaural.dirty && v.binaural.fadePos >= v.binaural.fadeLen {
			v.binaural.beginTransitionIfNeeded()
		}
		targetL, targetR := v.stereoTargetGains()
		targetMonoG := 0.5 * v.gain
		if v.modeFromHRTF && v.modeFadePos == 0 {
			// Entering equal-power/mono from HRTF: snap target stereo gains so the crossfade
			// itself smoothly blends from the continuing HRTF signal to the stereo signal.
			v.curL = targetL
			v.curR = targetR
			v.curMonoG = targetMonoG
		}
		remFade := v.modeFadeLen - v.modeFadePos
		fadeFrames := min(frames, remFade)
		invFade := float32(1) / float32(v.modeFadeLen)
		ramp := max(v.smoothSamples, 1)
		invRamp := float32(1) / float32(ramp)
		for f := range fadeFrames {
			i := f * 2
			inL, inR := block[i], block[i+1]
			monoIn := 0.5 * (inL + inR)
			hrtfL, hrtfR := v.binaural.stepSample(monoIn)

			var eqL, eqR float32
			if mono {
				if v.curMonoG != targetMonoG {
					v.curMonoG += (targetMonoG - v.curMonoG) * invRamp
					if math.Abs(float64(targetMonoG-v.curMonoG)) < 1e-6 {
						v.curMonoG = targetMonoG
					}
				}
				m := (inL + inR) * v.curMonoG
				eqL, eqR = m, m
				v.curL = targetL
				v.curR = targetR
			} else {
				if v.curL != targetL {
					v.curL += (targetL - v.curL) * invRamp
					if math.Abs(float64(targetL-v.curL)) < 1e-6 {
						v.curL = targetL
					}
				}
				if v.curR != targetR {
					v.curR += (targetR - v.curR) * invRamp
					if math.Abs(float64(targetR-v.curR)) < 1e-6 {
						v.curR = targetR
					}
				}
				eqL = inL * v.curL
				eqR = inR * v.curR
				v.curMonoG = targetMonoG
			}

			t := float32(v.modeFadePos+1) * invFade
			oneMinusT := 1.0 - t
			if v.modeFromHRTF {
				block[i] = oneMinusT*hrtfL + t*eqL
				block[i+1] = oneMinusT*hrtfR + t*eqR
			} else {
				block[i] = oneMinusT*eqL + t*hrtfL
				block[i+1] = oneMinusT*eqR + t*hrtfR
			}
			v.modeFadePos++
		}
		if v.modeFadePos >= v.modeFadeLen {
			v.modeFadePos = 0
			v.modeFadeLen = 0
			v.curL = targetL
			v.curR = targetR
			v.curMonoG = targetMonoG
		}
		startFrame = fadeFrames
	}

	if startFrame < frames {
		remBlock := block[startFrame*v.channels:]
		remFrames := frames - startFrame
		if v.channels == 2 && v.spatialMode == SpatialModeHRTF {
			if mono != v.binaural.Mono() {
				v.binaural.SetMono(mono)
			}
			v.binaural.Process(remBlock)
			targetL, targetR := v.stereoTargetGains()
			v.curL = targetL
			v.curR = targetR
			v.curMonoG = 0.5 * v.gain
			v.primed = true
		} else if v.channels == 2 && mono {
			targetG := 0.5 * v.gain
			if !v.primed {
				v.curMonoG = targetG
				v.curL = v.gain
				v.curR = v.gain
				v.primed = true
			}
			if v.curMonoG == targetG {
				for f := range remFrames {
					i := f * 2
					inL, inR := remBlock[i], remBlock[i+1]
					v.binaural.ring[v.binaural.writePos] = sanitizeSample32(0.5 * (inL + inR))
					v.binaural.writePos = (v.binaural.writePos + 1) & hrtfRingMask
					m := (inL + inR) * targetG
					remBlock[i] = m
					remBlock[i+1] = m
				}
			} else {
				ramp := min(remFrames, max(v.smoothSamples, 1))
				startG := v.curMonoG
				inv := float32(1) / float32(ramp)
				for f := range remFrames {
					g := targetG
					if f < ramp {
						g = startG + (targetG-startG)*float32(f+1)*inv
					}
					i := f * 2
					inL, inR := remBlock[i], remBlock[i+1]
					v.binaural.ring[v.binaural.writePos] = sanitizeSample32(0.5 * (inL + inR))
					v.binaural.writePos = (v.binaural.writePos + 1) & hrtfRingMask
					m := (inL + inR) * g
					remBlock[i] = m
					remBlock[i+1] = m
				}
				if remFrames >= ramp {
					v.curMonoG = targetG
				} else {
					v.curMonoG = startG + (targetG-startG)*float32(remFrames)*inv
				}
			}
			v.curL = v.curMonoG * 2
			v.curR = v.curMonoG * 2
		} else if v.channels == 2 {
			targetL, targetR := v.stereoTargetGains()
			if !v.primed {
				v.curL = targetL
				v.curR = targetR
				v.curMonoG = 0.5 * v.gain
				v.primed = true
			}
			if v.curL == targetL && v.curR == targetR {
				for f := range remFrames {
					i := f * 2
					inL, inR := remBlock[i], remBlock[i+1]
					v.binaural.ring[v.binaural.writePos] = sanitizeSample32(0.5 * (inL + inR))
					v.binaural.writePos = (v.binaural.writePos + 1) & hrtfRingMask
					remBlock[i] = inL * targetL
					remBlock[i+1] = inR * targetR
				}
			} else {
				ramp := min(remFrames, max(v.smoothSamples, 1))
				startL, startR := v.curL, v.curR
				inv := float32(1) / float32(ramp)
				for f := range remFrames {
					lg, rg := targetL, targetR
					if f < ramp {
						t := float32(f+1) * inv
						lg = startL + (targetL-startL)*t
						rg = startR + (targetR-startR)*t
					}
					i := f * 2
					inL, inR := remBlock[i], remBlock[i+1]
					v.binaural.ring[v.binaural.writePos] = sanitizeSample32(0.5 * (inL + inR))
					v.binaural.writePos = (v.binaural.writePos + 1) & hrtfRingMask
					remBlock[i] = inL * lg
					remBlock[i+1] = inR * rg
				}
				if remFrames >= ramp {
					v.curL = targetL
					v.curR = targetR
				} else {
					t := float32(remFrames) * inv
					v.curL = startL + (targetL-startL)*t
					v.curR = startR + (targetR-startR)*t
				}
			}
			v.curMonoG = 0.25 * (v.curL + v.curR)
		} else {
			targetG := v.gain
			if !v.primed {
				v.curMonoG = targetG
				v.primed = true
			}
			if v.curMonoG == targetG {
				if targetG != 1 {
					for i := range remBlock {
						remBlock[i] *= targetG
					}
				}
			} else {
				ramp := min(remFrames, max(v.smoothSamples, 1))
				startG := v.curMonoG
				inv := float32(1) / float32(ramp)
				for f := range remFrames {
					g := targetG
					if f < ramp {
						g = startG + (targetG-startG)*float32(f+1)*inv
					}
					base := f * v.channels
					for ch := range v.channels {
						remBlock[base+ch] *= g
					}
				}
				if remFrames >= ramp {
					v.curMonoG = targetG
				} else {
					v.curMonoG = startG + (targetG-startG)*float32(remFrames)*inv
				}
			}
		}
	}

	if v.filterOn {
		a1, a2, a3 := v.svf.a1, v.svf.a2, v.svf.a3
		if v.channels == 2 {
			ic1L, ic2L := v.ic1eq[0], v.ic2eq[0]
			ic1R, ic2R := v.ic1eq[1], v.ic2eq[1]
			n := frames * 2
			_ = block[n-1]
			for i := 0; i < n; i += 2 {
				xL := float64(sanitizeSample32(block[i]))
				v3L := xL - ic2L
				v1L := a1*ic1L + a2*v3L
				v2L := ic2L + a2*ic1L + a3*v3L
				ic1L = flushDenormal(2*v1L - ic1L)
				ic2L = flushDenormal(2*v2L - ic2L)
				block[i] = float32(v2L)

				xR := float64(sanitizeSample32(block[i+1]))
				v3R := xR - ic2R
				v1R := a1*ic1R + a2*v3R
				v2R := ic2R + a2*ic1R + a3*v3R
				ic1R = flushDenormal(2*v1R - ic1R)
				ic2R = flushDenormal(2*v2R - ic2R)
				block[i+1] = float32(v2R)
			}
			v.ic1eq[0], v.ic2eq[0] = ic1L, ic2L
			v.ic1eq[1], v.ic2eq[1] = ic1R, ic2R
		} else {
			for f := range frames {
				base := f * v.channels
				for ch := range v.channels {
					x := float64(sanitizeSample32(block[base+ch]))
					ic1 := v.ic1eq[ch]
					ic2 := v.ic2eq[ch]
					v3 := x - ic2
					v1 := a1*ic1 + a2*v3
					v2 := ic2 + a2*ic1 + a3*v3
					v.ic1eq[ch] = flushDenormal(2*v1 - ic1)
					v.ic2eq[ch] = flushDenormal(2*v2 - ic2)
					block[base+ch] = float32(v2)
				}
			}
		}
	}
	if v.analyzerInst != nil {
		v.analyzerInst.Process(block)
	}
	if v.analyserInst != nil {
		v.analyserInst.Process(block)
	}
}

// MixVoice processes src through voice (applying per-playback gain, stereo pan or HRTF binaural
// spatialization, and distance low-pass) and then mixes the result through bus (and any configured
// bus sends) into dst without modifying src. When m.Mono() is true, HRTF processing is cleanly bypassed.
func (m *SoftwareMixer) MixVoice(dst, src []float32, bus string, voice *SoftwareVoice) {
	if m == nil || len(dst) < len(src) || len(src) == 0 || len(src)%m.channels != 0 {
		return
	}
	if voice == nil {
		m.Mix(dst, src, bus)
		return
	}
	m.scratch = append(m.scratch[:0], src...)
	voice.process(m.scratch, m.mono)
	m.mixScratch(dst, bus)
}

// SetBusEffects replaces a bus's effects with one instance per effect of chain that implements StatefulBusEffect (including every built-in effect).
// Custom effects that only implement offline BusEffect are skipped.
func (m *SoftwareMixer) SetBusEffects(bus string, chain EffectChain) {
	inst := make([]EffectInstance, 0, len(chain))
	for _, fx := range chain {
		if f, ok := fx.(StatefulBusEffect); ok && f != nil {
			inst = append(inst, f.Instance(m.sampleRate, m.channels))
		}
	}
	m.buses[bus] = inst
	m.orderDirty = true
}

// ResetSidechain clears all recorded bus taps used as sidechain keys by subsequent Mix calls.
func (m *SoftwareMixer) ResetSidechain() {
	for bus, tap := range m.taps {
		m.taps[bus] = tap[:0]
	}
}

// Mix adds samples into dst after processing src through a bus. Buffers are interleaved float32.
// Effects implementing SidechainEffectInstance read the most recently mixed block of their sidechain bus, and bus's processed output is recorded for downstream sidechains.
// It does nothing when dst is shorter than src or src does not hold whole frames.
func (m *SoftwareMixer) Mix(dst, src []float32, bus string) {
	if len(dst) < len(src) || len(src) == 0 {
		return
	}
	if len(src)%m.channels != 0 {
		return
	}
	m.scratch = append(m.scratch[:0], src...)
	m.mixScratch(dst, bus)
}

func (m *SoftwareMixer) mixScratch(dst []float32, bus string) {
	for _, fx := range m.buses[bus] {
		if fx == nil {
			continue
		}
		if bv, ok := fx.(*BinauralVoice); ok {
			bv.SetMono(m.mono)
		}
		if sc, ok := fx.(SidechainEffectInstance); ok {
			if keyBus := sc.SidechainBus(); keyBus != "" {
				key := m.taps[keyBus]
				if len(key) > len(m.scratch) {
					key = key[:len(m.scratch)]
				}
				sc.ProcessSidechain(m.scratch, key)
				continue
			}
		}
		fx.Process(m.scratch)
	}
	if m.mono && m.channels == 2 {
		for i := 0; i+1 < len(m.scratch); i += 2 {
			avg := 0.5 * (m.scratch[i] + m.scratch[i+1])
			m.scratch[i] = avg
			m.scratch[i+1] = avg
		}
	}
	if m.taps == nil {
		m.taps = map[string][]float32{}
	}
	m.taps[bus] = append(m.taps[bus][:0], m.scratch...)
	for i, v := range m.scratch {
		dst[i] += v
	}
	if sends := m.sends[bus]; len(sends) > 0 {
		for _, send := range sends {
			if send.amount <= 0 || send.target == "" || send.target == bus {
				continue
			}
			m.sendScratch = append(m.sendScratch[:0], m.scratch...)
			for i := range m.sendScratch {
				m.sendScratch[i] *= send.amount
			}
			for _, fx := range m.buses[send.target] {
				if fx == nil {
					continue
				}
				if bv, ok := fx.(*BinauralVoice); ok {
					bv.SetMono(m.mono)
				}
				if sc, ok := fx.(SidechainEffectInstance); ok {
					if keyBus := sc.SidechainBus(); keyBus != "" {
						key := m.taps[keyBus]
						if len(key) > len(m.sendScratch) {
							key = key[:len(m.sendScratch)]
						}
						sc.ProcessSidechain(m.sendScratch, key)
						continue
					}
				}
				fx.Process(m.sendScratch)
			}
			if m.mono && m.channels == 2 {
				for i := 0; i+1 < len(m.sendScratch); i += 2 {
					avg := 0.5 * (m.sendScratch[i] + m.sendScratch[i+1])
					m.sendScratch[i] = avg
					m.sendScratch[i+1] = avg
				}
			}
			for i, v := range m.sendScratch {
				dst[i] += v
			}
		}
	}
}

// MixBuses mixes one audio block across all supplied buses into dst in deterministic topological sidechain order (key buses before keyed buses, ties broken alphabetically).
// Buses omitted from inputs (or with empty slices) clear their sidechain tap so keyed compressors release smoothly.
func (m *SoftwareMixer) MixBuses(dst []float32, inputs map[string][]float32) {
	if len(dst) == 0 || len(dst)%m.channels != 0 {
		return
	}
	if m.orderDirty {
		m.rebuildOrder()
	}
	for _, bus := range m.order {
		src := inputs[bus]
		if len(src) == 0 || len(src) > len(dst) || len(src)%m.channels != 0 {
			if tap, ok := m.taps[bus]; ok {
				m.taps[bus] = tap[:0]
			}
			continue
		}
		m.Mix(dst, src, bus)
	}
	m.extra = m.extra[:0]
	for bus, src := range inputs {
		if len(src) == 0 {
			continue
		}
		if _, ok := m.knownOrder[bus]; !ok {
			m.extra = append(m.extra, bus)
		}
	}
	if len(m.extra) > 1 {
		slices.Sort(m.extra)
	}
	for _, bus := range m.extra {
		m.Mix(dst, inputs[bus], bus)
	}
}

func (m *SoftwareMixer) rebuildOrder() {
	m.orderDirty = false
	clear(m.knownOrder)
	// Collect all configured buses and all sidechain source buses.
	nodes := map[string]struct{}{}
	deps := map[string]map[string]struct{}{} // keyedBus -> set of keyBuses it depends on
	rdeps := map[string][]string{}           // keyBus -> keyedBuses depending on it
	for bus, chain := range m.buses {
		nodes[bus] = struct{}{}
		for _, fx := range chain {
			sc, ok := fx.(SidechainEffectInstance)
			if !ok || sc == nil {
				continue
			}
			keyBus := sc.SidechainBus()
			if keyBus == "" || keyBus == bus {
				continue
			}
			nodes[keyBus] = struct{}{}
			if deps[bus] == nil {
				deps[bus] = map[string]struct{}{}
			}
			if _, exists := deps[bus][keyBus]; !exists {
				deps[bus][keyBus] = struct{}{}
				rdeps[keyBus] = append(rdeps[keyBus], bus)
			}
		}
	}
	inDeg := make(map[string]int, len(nodes))
	ready := make([]string, 0, len(nodes))
	for n := range nodes {
		d := len(deps[n])
		inDeg[n] = d
		if d == 0 {
			ready = append(ready, n)
		}
	}
	slices.Sort(ready)
	m.order = m.order[:0]
	for len(ready) > 0 {
		cur := ready[0]
		ready = ready[1:]
		m.order = append(m.order, cur)
		m.knownOrder[cur] = struct{}{}
		for _, next := range rdeps[cur] {
			inDeg[next]--
			if inDeg[next] == 0 {
				ready = append(ready, next)
			}
		}
		slices.Sort(ready)
	}
	// If a cycle was configured manually, append remaining nodes deterministically.
	if len(m.order) < len(nodes) {
		rem := make([]string, 0, len(nodes)-len(m.order))
		for n := range nodes {
			if _, ok := m.knownOrder[n]; !ok {
				rem = append(rem, n)
			}
		}
		slices.Sort(rem)
		for _, n := range rem {
			m.order = append(m.order, n)
			m.knownOrder[n] = struct{}{}
		}
	}
}

// SampleRate returns the sample rate in hertz the mixer's effect instances were created for.
func (m *SoftwareMixer) SampleRate() int { return m.sampleRate }

// Channels returns the number of interleaved channels the mixer writes.
func (m *SoftwareMixer) Channels() int { return m.channels }

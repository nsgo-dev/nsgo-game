package voice

import (
	"math"
	"time"
)

// VADConfig configures the pure-Go energy + zero-crossing rate voice activity detector.
type VADConfig struct {
	// SampleRate is the mono input sample rate in hertz (default DefaultSampleRate, 16000).
	SampleRate int
	// EnergyThreshold is the minimum frame RMS amplitude required to trigger speech
	// (default 0.02, roughly -34 dBFS).
	EnergyThreshold float32
	// ReleaseThreshold is the lower hysteresis RMS threshold used to sustain active speech
	// once triggered (defaults to 0.7 * EnergyThreshold when <= 0 or >= EnergyThreshold).
	ReleaseThreshold float32
	// MinZeroCrossRate is the minimum zero-crossing rate (crossings per sample in [0, 1])
	// required to treat energy as speech rather than DC offset or sub-audible hum (default 0.002).
	// Set to a negative value to disable the lower bound.
	MinZeroCrossRate float32
	// MaxZeroCrossRate is the maximum zero-crossing rate (crossings per sample in [0, 1])
	// accepted as speech rather than high-frequency hiss or static (default 0.45).
	// Set >= 1 to disable the upper bound.
	MaxZeroCrossRate float32
	// HangoverFrames is the number of consecutive non-speech frames kept active after speech
	// ends so syllables and word endings are not clipped (default 12; negative disables hangover).
	HangoverFrames int
}

func resolveVADConfig(cfg VADConfig) VADConfig {
	if cfg.SampleRate <= 0 {
		cfg.SampleRate = DefaultSampleRate
	}
	if !(cfg.EnergyThreshold > 0) || math.IsNaN(float64(cfg.EnergyThreshold)) || math.IsInf(float64(cfg.EnergyThreshold), 0) {
		cfg.EnergyThreshold = 0.02
	}
	if !(cfg.ReleaseThreshold > 0) || cfg.ReleaseThreshold >= cfg.EnergyThreshold || math.IsNaN(float64(cfg.ReleaseThreshold)) {
		cfg.ReleaseThreshold = cfg.EnergyThreshold * 0.7
	}
	if math.IsNaN(float64(cfg.MinZeroCrossRate)) || math.IsInf(float64(cfg.MinZeroCrossRate), 0) || cfg.MinZeroCrossRate == 0 {
		cfg.MinZeroCrossRate = 0.002
	} else if cfg.MinZeroCrossRate < 0 {
		cfg.MinZeroCrossRate = 0
	} else if cfg.MinZeroCrossRate > 1 {
		cfg.MinZeroCrossRate = 1
	}
	if math.IsNaN(float64(cfg.MaxZeroCrossRate)) || math.IsInf(float64(cfg.MaxZeroCrossRate), 0) || cfg.MaxZeroCrossRate <= 0 {
		cfg.MaxZeroCrossRate = 0.45
	} else if cfg.MaxZeroCrossRate > 1 {
		cfg.MaxZeroCrossRate = 1
	}
	if cfg.MaxZeroCrossRate < cfg.MinZeroCrossRate {
		cfg.MaxZeroCrossRate = cfg.MinZeroCrossRate
	}
	if cfg.HangoverFrames == 0 {
		cfg.HangoverFrames = 12
	} else if cfg.HangoverFrames < 0 {
		cfg.HangoverFrames = 0
	}
	return cfg
}

// VADMetrics reports per-frame measurements returned by VAD.ProcessWithMetrics.
type VADMetrics struct {
	// RMS is the root-mean-square amplitude of the frame.
	RMS float32
	// ZeroCrossRate is the fraction of adjacent sample pairs that crossed zero in [0, 1].
	ZeroCrossRate float32
	// Active reports whether the VAD considers speech active for this frame (including hangover).
	Active bool
	// InHangover reports whether Active is currently being held by the hangover counter.
	InHangover bool
}

// VAD is a stateful pure-Go energy + zero-crossing rate voice activity detector with
// hysteresis and hangover frames. Steady-state Process calls allocate zero bytes.
type VAD struct {
	cfg      VADConfig
	active   bool
	hangLeft int
}

// NewVAD creates a VAD configured by cfg. Zero fields take sensible speech defaults.
func NewVAD(cfg VADConfig) *VAD {
	return &VAD{cfg: resolveVADConfig(cfg)}
}

// Config returns v's resolved VADConfig.
func (v *VAD) Config() VADConfig {
	if v == nil {
		return resolveVADConfig(VADConfig{})
	}
	return v.cfg
}

// SetConfig updates v's configuration without resetting current speech state.
func (v *VAD) SetConfig(cfg VADConfig) {
	if v == nil {
		return
	}
	v.cfg = resolveVADConfig(cfg)
	if v.hangLeft > v.cfg.HangoverFrames {
		v.hangLeft = v.cfg.HangoverFrames
	}
}

// Active reports whether v currently detects speech (including hangover).
func (v *VAD) Active() bool {
	return v != nil && v.active
}

// Reset clears v's speech and hangover state.
func (v *VAD) Reset() {
	if v == nil {
		return
	}
	v.active = false
	v.hangLeft = 0
}

// Process evaluates one mono PCM frame and reports whether voice activity is active
// (including hangover frames). It performs zero heap allocations.
func (v *VAD) Process(pcm []float32) bool {
	return v.ProcessWithMetrics(pcm).Active
}

// ProcessWithMetrics evaluates one mono PCM frame and returns detailed RMS, zero-crossing
// rate, and speech/hangover state with zero heap allocations.
func (v *VAD) ProcessWithMetrics(pcm []float32) VADMetrics {
	if v == nil || len(pcm) == 0 {
		return VADMetrics{}
	}
	rms, zcr := frameRMSAndZCR(pcm)

	thresh := v.cfg.EnergyThreshold
	if v.active {
		thresh = v.cfg.ReleaseThreshold
	}
	zcrOK := zcr >= v.cfg.MinZeroCrossRate && zcr <= v.cfg.MaxZeroCrossRate
	speech := rms >= thresh && zcrOK

	var inHangover bool
	if speech {
		v.active = true
		v.hangLeft = v.cfg.HangoverFrames
	} else if v.hangLeft > 0 {
		v.hangLeft--
		v.active = true
		inHangover = true
	} else {
		v.active = false
	}

	return VADMetrics{
		RMS:           rms,
		ZeroCrossRate: zcr,
		Active:        v.active,
		InHangover:    inHangover,
	}
}

func frameRMSAndZCR(pcm []float32) (rms, zcr float32) {
	n := len(pcm)
	if n == 0 {
		return 0, 0
	}
	var sumSq float64
	var crossings int
	prev := sanitizeFinite32(pcm[0])
	sumSq += float64(prev) * float64(prev)
	for i := 1; i < n; i++ {
		cur := sanitizeFinite32(pcm[i])
		sumSq += float64(cur) * float64(cur)
		if (prev >= 0 && cur < 0) || (prev < 0 && cur >= 0) {
			crossings++
		}
		prev = cur
	}
	rms = float32(math.Sqrt(sumSq / float64(n)))
	if n > 1 {
		zcr = float32(crossings) / float32(n-1)
	}
	return rms, zcr
}

// NoiseGateConfig configures a smooth attack/hold/release noise gate.
type NoiseGateConfig struct {
	// SampleRate is the mono input sample rate in hertz (default DefaultSampleRate, 16000).
	SampleRate int
	// OpenThreshold is the frame RMS threshold above which the gate opens (default 0.015).
	OpenThreshold float32
	// CloseThreshold is the lower hysteresis RMS threshold below which the gate begins
	// holding and then releasing (defaults to 0.7 * OpenThreshold when <= 0 or >= OpenThreshold).
	CloseThreshold float32
	// AttackTime is the gain ramp-up duration when opening (default 5ms).
	AttackTime time.Duration
	// HoldTime is how long the gate remains fully open after level drops below CloseThreshold
	// before releasing (default 80ms).
	HoldTime time.Duration
	// ReleaseTime is the gain ramp-down duration when closing (default 60ms).
	ReleaseTime time.Duration
	// FloorGain is the linear gain applied when fully closed in [0, 1] (default 0, silence).
	FloorGain float32
}

func resolveNoiseGateConfig(cfg NoiseGateConfig) NoiseGateConfig {
	if cfg.SampleRate <= 0 {
		cfg.SampleRate = DefaultSampleRate
	}
	if !(cfg.OpenThreshold > 0) || math.IsNaN(float64(cfg.OpenThreshold)) || math.IsInf(float64(cfg.OpenThreshold), 0) {
		cfg.OpenThreshold = 0.015
	}
	if !(cfg.CloseThreshold > 0) || cfg.CloseThreshold >= cfg.OpenThreshold || math.IsNaN(float64(cfg.CloseThreshold)) {
		cfg.CloseThreshold = cfg.OpenThreshold * 0.7
	}
	if cfg.AttackTime <= 0 {
		cfg.AttackTime = 5 * time.Millisecond
	}
	if cfg.HoldTime < 0 {
		cfg.HoldTime = 0
	} else if cfg.HoldTime == 0 {
		cfg.HoldTime = 80 * time.Millisecond
	}
	if cfg.ReleaseTime <= 0 {
		cfg.ReleaseTime = 60 * time.Millisecond
	}
	if math.IsNaN(float64(cfg.FloorGain)) || cfg.FloorGain <= 0 {
		cfg.FloorGain = 0
	} else if cfg.FloorGain > 1 {
		cfg.FloorGain = 1
	}
	return cfg
}

// NoiseGate attenuates background noise below a configurable threshold using smooth
// per-sample attack, hold, and release gain envelopes to prevent clicks. Steady-state
// Process calls allocate zero bytes.
type NoiseGate struct {
	cfg           NoiseGateConfig
	open          bool
	gain          float32
	holdRemaining int
	attackStep    float32
	releaseStep   float32
	holdSamples   int
}

// NewNoiseGate creates a NoiseGate configured by cfg.
func NewNoiseGate(cfg NoiseGateConfig) *NoiseGate {
	g := &NoiseGate{}
	g.SetConfig(cfg)
	g.gain = g.cfg.FloorGain
	return g
}

// Config returns g's resolved NoiseGateConfig.
func (g *NoiseGate) Config() NoiseGateConfig {
	if g == nil {
		return resolveNoiseGateConfig(NoiseGateConfig{})
	}
	return g.cfg
}

// SetConfig updates g's thresholds and envelope times without resetting its current gain.
func (g *NoiseGate) SetConfig(cfg NoiseGateConfig) {
	if g == nil {
		return
	}
	cfg = resolveNoiseGateConfig(cfg)
	g.cfg = cfg
	span := float64(1.0 - cfg.FloorGain)
	attackSamples := max(1.0, cfg.AttackTime.Seconds()*float64(cfg.SampleRate))
	releaseSamples := max(1.0, cfg.ReleaseTime.Seconds()*float64(cfg.SampleRate))
	g.attackStep = float32(span / attackSamples)
	g.releaseStep = float32(span / releaseSamples)
	g.holdSamples = max(0, int(math.Round(cfg.HoldTime.Seconds()*float64(cfg.SampleRate))))
	if g.gain < cfg.FloorGain {
		g.gain = cfg.FloorGain
	}
}

// Gain returns the gate's current linear gain in [FloorGain, 1].
func (g *NoiseGate) Gain() float32 {
	if g == nil {
		return 0
	}
	return g.gain
}

// Open reports whether the gate is currently triggered open.
func (g *NoiseGate) Open() bool {
	return g != nil && g.open
}

// Reset closes the gate immediately to FloorGain.
func (g *NoiseGate) Reset() {
	if g == nil {
		return
	}
	g.open = false
	g.holdRemaining = 0
	g.gain = g.cfg.FloorGain
}

// Process applies the noise gate envelope in place to one mono PCM frame, returning true
// when the gate is open or still audible above FloorGain. It performs zero heap allocations.
func (g *NoiseGate) Process(pcm []float32) bool {
	if g == nil || len(pcm) == 0 {
		return false
	}
	rms, _ := frameRMSAndZCR(pcm)
	if g.open {
		if rms >= g.cfg.CloseThreshold {
			g.holdRemaining = g.holdSamples
		} else if g.holdRemaining <= 0 {
			g.open = false
		}
	} else if rms >= g.cfg.OpenThreshold {
		g.open = true
		g.holdRemaining = g.holdSamples
	}

	floor := g.cfg.FloorGain
	atk := g.attackStep
	rel := g.releaseStep
	cur := g.gain
	holding := g.holdRemaining
	open := g.open

	for i := range pcm {
		if open {
			if cur < 1 {
				cur += atk
				if cur > 1 {
					cur = 1
				}
			}
			if rms < g.cfg.CloseThreshold {
				if holding > 0 {
					holding--
				} else {
					open = false
				}
			}
		} else if cur > floor {
			cur -= rel
			if cur < floor {
				cur = floor
			}
		}
		pcm[i] = sanitizeFinite32(pcm[i]) * cur
	}

	g.open = open
	g.holdRemaining = holding
	g.gain = cur
	return open || cur > floor
}

func sanitizeFinite32(v float32) float32 {
	if v != v || math.IsInf(float64(v), 0) {
		return 0
	}
	return v
}

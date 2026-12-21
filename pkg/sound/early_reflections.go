package sound

import (
	"math"
	"slices"
	"sync/atomic"
	"time"
)

const (
	// MaxEarlyReflectionTaps is the maximum number of discrete filtered delay taps supported by EarlyReflectionBank.
	MaxEarlyReflectionTaps = 8

	// DefaultEarlyReflectionTaps is the default tap count used when EarlyReflectionConfig.MaxTaps is unset.
	DefaultEarlyReflectionTaps = 6

	// DefaultEarlyReflectionMaxDistance is the default probe ray distance in world units for ray-driven early reflections.
	DefaultEarlyReflectionMaxDistance float32 = 12.0

	// DefaultEarlyReflectionAbsorption is the default surface absorption coefficient in [0, 1] for early reflections.
	DefaultEarlyReflectionAbsorption float32 = 0.25

	// DefaultEarlyReflectionWet is the default wet gain in [0, 1] when EarlyReflectionConfig.Enabled is true.
	DefaultEarlyReflectionWet float32 = 0.35

	minEarlyReflectionDelay = 1 * time.Millisecond
	maxEarlyReflectionDelay = 100 * time.Millisecond
	erCrossfadeMs           = 5.0
)

// EarlyReflectionTap describes one discrete first-order acoustic reflection tap.
type EarlyReflectionTap struct {
	// Delay is the reflection arrival time relative to the direct path (clamped to [1ms, 100ms];
	// typical room reflections fall within 5..50 ms).
	Delay time.Duration
	// Gain is the linear reflection amplitude in [0, 1] (scaled by distance and surface reflectivity).
	Gain float32
	// Pan is the stereo pan in [-1, 1] matching the wall reflection direction relative to the listener.
	Pan float32
	// CutoffHz is the one-pole low-pass cutoff frequency in hertz modeling surface/air high-frequency
	// damping on this reflected path (<= 0 means full bandwidth).
	CutoffHz float32
}

// EarlyReflectionConfig configures automatic early-reflection tap generation on AcousticEngine.
type EarlyReflectionConfig struct {
	// Enabled activates automatic early-reflection tap computation and live mixer updates.
	Enabled bool
	// MaxTaps caps the active early-reflection tap count in [4, 8] (<= 0 defaults to DefaultEarlyReflectionTaps, 6).
	MaxTaps int
	// WetGain scales the overall early-reflection wet output level in [0, 1] (<= 0 uses the active Zone's
	// EarlyReflectionGain or DefaultEarlyReflectionWet when Enabled).
	WetGain float32
	// MaxDistance is the probe ray length in world units for ray-driven early reflections
	// (<= 0 defaults to DefaultEarlyReflectionMaxDistance, 12.0).
	MaxDistance float32
	// DefaultAbsorption is the fallback surface absorption in [0, 1] when a hit or Zone sets none
	// (<= 0 defaults to DefaultEarlyReflectionAbsorption, 0.25).
	DefaultAbsorption float32
}

func (c EarlyReflectionConfig) effectiveMaxTaps() int {
	n := c.MaxTaps
	if n <= 0 {
		n = DefaultEarlyReflectionTaps
	}
	if n < 4 {
		n = 4
	}
	if n > MaxEarlyReflectionTaps {
		n = MaxEarlyReflectionTaps
	}
	return n
}

func (c EarlyReflectionConfig) effectiveMaxDistance() float32 {
	d := c.MaxDistance
	if !finite32(d) || d <= 0 {
		return DefaultEarlyReflectionMaxDistance
	}
	return d
}

func (c EarlyReflectionConfig) effectiveDefaultAbsorption() float32 {
	a := c.DefaultAbsorption
	if !finite32(a) || a <= 0 {
		return DefaultEarlyReflectionAbsorption
	}
	return min(max(a, 0), 1)
}

func sanitizeEarlyTap(t EarlyReflectionTap) (EarlyReflectionTap, bool) {
	if t.Delay <= 0 {
		return EarlyReflectionTap{}, false
	}
	if t.Delay < minEarlyReflectionDelay {
		t.Delay = minEarlyReflectionDelay
	}
	if t.Delay > maxEarlyReflectionDelay {
		t.Delay = maxEarlyReflectionDelay
	}
	if !finite32(t.Gain) || t.Gain <= 0 {
		return EarlyReflectionTap{}, false
	}
	t.Gain = min(max(t.Gain, 0), 1)
	t.Pan = clampPan(t.Pan)
	if !finite32(t.CutoffHz) || t.CutoffHz <= 0 {
		t.CutoffHz = 0
	}
	return t, true
}

// ComputeShoeboxEarlyReflections generates up to 6 first-order image-source early-reflection taps
// for a listener and source inside an axis-aligned shoebox room b. When sourcePos equals
// listener.Position, each wall at distance d produces a round-trip reflection at 2*d / speedOfSound.
// Returns nil if listener.Position is outside b or contains non-finite coordinates.
func ComputeShoeboxEarlyReflections(b BoxZone, listener Listener3D, sourcePos Vec3, absorption, speedOfSound float32) []EarlyReflectionTap {
	if !b.Contains3D(listener.Position) {
		return nil
	}
	if !finiteVec3(sourcePos) {
		sourcePos = listener.Position
	}
	c := float64(speedOfSound)
	if !(c > 0) || math.IsNaN(c) || math.IsInf(c, 0) {
		c = float64(DefaultSpeedOfSound)
	}
	abs := float64(absorption)
	if math.IsNaN(abs) || math.IsInf(abs, 0) || abs < 0 {
		abs = float64(DefaultEarlyReflectionAbsorption)
	} else if abs > 1 {
		abs = 1
	}
	reflectivity := 1.0 - abs
	if reflectivity <= 1e-4 {
		return nil
	}

	// Clamp sourcePos inside box if slightly outside so mirrored image sources stay well-posed.
	sx := float64(min(max(sourcePos.X, b.Min.X), b.Max.X))
	sy := float64(min(max(sourcePos.Y, b.Min.Y), b.Max.Y))
	sz := float64(min(max(sourcePos.Z, b.Min.Z), b.Max.Z))
	lx, ly, lz := float64(listener.Position.X), float64(listener.Position.Y), float64(listener.Position.Z)

	directDist, _, _, isInf := offset3(sx-lx, sy-ly, sz-lz)
	if isInf {
		directDist = 0
	}
	right, _, _ := listener.basis()

	// Six first-order image sources across the six shoebox walls (-X, +X, -Y, +Y, -Z, +Z).
	images := [6]vec3f64{
		{2*float64(b.Min.X) - sx, sy, sz},
		{2*float64(b.Max.X) - sx, sy, sz},
		{sx, 2*float64(b.Min.Y) - sy, sz},
		{sx, 2*float64(b.Max.Y) - sy, sz},
		{sx, sy, 2*float64(b.Min.Z) - sz},
		{sx, sy, 2*float64(b.Max.Z) - sz},
	}

	cutoffHz := float32(600.0 + 18000.0*(1.0-0.82*abs))
	if abs <= 0.01 {
		cutoffHz = 0
	}

	taps := make([]EarlyReflectionTap, 0, 6)
	const invSqrt6 = 0.40824829046386302
	for _, img := range images {
		dx, dy, dz := img.x-lx, img.y-ly, img.z-lz
		refDist, dir, hasDir, imgInf := offset3(dx, dy, dz)
		if imgInf || !(refDist > 1e-4) {
			continue
		}
		excessDist := refDist - directDist
		if excessDist < 0.05 {
			excessDist = refDist
		}
		delaySec := excessDist / c
		delay := time.Duration(delaySec * float64(time.Second))
		if delay < minEarlyReflectionDelay || delay > maxEarlyReflectionDelay {
			continue
		}
		// Inverse-distance attenuation anchored at 2 world units, normalized across 6 walls.
		distScale := min(1.0, 2.0/max(2.0, refDist))
		gain := float32(reflectivity * distScale * invSqrt6)
		var pan float32
		if hasDir {
			pan = clampPan(float32(dir.dot(right)))
		}
		if tap, ok := sanitizeEarlyTap(EarlyReflectionTap{
			Delay:    delay,
			Gain:     gain,
			Pan:      pan,
			CutoffHz: cutoffHz,
		}); ok {
			taps = append(taps, tap)
		}
	}
	sortEarlyTaps(taps)
	return taps
}

// ComputeZoneEarlyReflections derives early-reflection taps from z's 3D geometry (BoxZone shoebox
// walls or SphereZone radius) and z.Absorption around listener. Returns nil for 2D shapes or when
// listener.Position is outside z.
func ComputeZoneEarlyReflections(z Zone, listener Listener3D, speedOfSound float32) []EarlyReflectionTap {
	if z.Shape == nil || !z.Shape.Contains3D(listener.Position) {
		return nil
	}
	abs := z.Absorption
	if !finite32(abs) || abs <= 0 {
		abs = DefaultEarlyReflectionAbsorption
	}
	switch s := z.Shape.(type) {
	case BoxZone:
		return ComputeShoeboxEarlyReflections(s, listener, listener.Position, abs, speedOfSound)
	case SphereZone:
		// Approximate a spherical chamber by its inscribed shoebox centered on s.Center.
		half := s.Radius * 0.85
		box := BoxZone{
			Min: Vec3{X: s.Center.X - half, Y: s.Center.Y - half, Z: s.Center.Z - half},
			Max: Vec3{X: s.Center.X + half, Y: s.Center.Y + half, Z: s.Center.Z + half},
		}
		// Ensure listener stays inside the box for boundary points near the sphere shell.
		clamped := listener
		clamped.Position.X = min(max(listener.Position.X, box.Min.X), box.Max.X)
		clamped.Position.Y = min(max(listener.Position.Y, box.Min.Y), box.Max.Y)
		clamped.Position.Z = min(max(listener.Position.Z, box.Min.Z), box.Max.Z)
		return ComputeShoeboxEarlyReflections(box, clamped, clamped.Position, abs, speedOfSound)
	default:
		return nil
	}
}

// ComputeRayEarlyReflections casts up to 8 probe rays around listener.Position via occluder to
// measure nearby wall distances and surface absorption, returning 0..maxTaps early-reflection taps
// sorted by ascending delay.
func ComputeRayEarlyReflections(occluder AcousticOccluder, listener Listener3D, maxDist, defaultAbsorption, speedOfSound float32, maxTaps int) []EarlyReflectionTap {
	if occluder == nil || !finiteVec3(listener.Position) {
		return nil
	}
	if !finite32(maxDist) || maxDist <= 0 {
		maxDist = DefaultEarlyReflectionMaxDistance
	}
	c := float64(speedOfSound)
	if !(c > 0) || math.IsNaN(c) || math.IsInf(c, 0) {
		c = float64(DefaultSpeedOfSound)
	}
	defAbs := float64(defaultAbsorption)
	if math.IsNaN(defAbs) || math.IsInf(defAbs, 0) || defAbs < 0 {
		defAbs = float64(DefaultEarlyReflectionAbsorption)
	} else if defAbs > 1 {
		defAbs = 1
	}
	if maxTaps <= 0 {
		maxTaps = DefaultEarlyReflectionTaps
	}
	if maxTaps > MaxEarlyReflectionTaps {
		maxTaps = MaxEarlyReflectionTaps
	}

	right, up, fwd := listener.basis()
	const invSqrt2 = 0.70710678118654752
	dirs := [8]vec3f64{
		right,
		{-right.x, -right.y, -right.z},
		fwd,
		{-fwd.x, -fwd.y, -fwd.z},
		up,
		{-up.x, -up.y, -up.z},
		{(fwd.x + right.x) * invSqrt2, (fwd.y + right.y) * invSqrt2, (fwd.z + right.z) * invSqrt2},
		{(fwd.x - right.x) * invSqrt2, (fwd.y - right.y) * invSqrt2, (fwd.z - right.z) * invSqrt2},
	}

	type rawHit struct {
		delay time.Duration
		dist  float64
		abs   float64
		lpHz  float32
		pan   float32
	}
	var hits [8]rawHit
	hitCount := 0
	md := float64(maxDist)

	for _, d := range dirs {
		to := Vec3{
			X: listener.Position.X + float32(d.x*md),
			Y: listener.Position.Y + float32(d.y*md),
			Z: listener.Position.Z + float32(d.z*md),
		}
		h := occluder.TraceOcclusion(listener.Position, to)
		if !h.Hit {
			continue
		}
		dist := float64(h.Distance)
		if !(dist > 0) || math.IsNaN(dist) || math.IsInf(dist, 0) {
			if finite32(h.HitFraction) && h.HitFraction > 0 {
				dist = float64(h.HitFraction) * md
			} else {
				continue
			}
		}
		if dist < 0.05 || dist > md*1.001 {
			continue
		}
		delaySec := (2.0 * dist) / c
		delay := time.Duration(delaySec * float64(time.Second))
		if delay < minEarlyReflectionDelay || delay > maxEarlyReflectionDelay {
			continue
		}
		mat := h.Material
		var abs float64
		if mat == (AcousticMaterial{}) {
			abs = defAbs
		} else {
			mat = sanitizeAcousticMaterial(mat)
			abs = float64(mat.Absorption)
		}
		hits[hitCount] = rawHit{
			delay: delay,
			dist:  dist,
			abs:   abs,
			lpHz:  mat.LowPassHz,
			pan:   clampPan(float32(d.dot(right))),
		}
		hitCount++
	}
	if hitCount == 0 {
		return nil
	}

	// Keep the closest hits up to maxTaps.
	hitSlice := hits[:hitCount]
	slices.SortStableFunc(hitSlice, func(a, b rawHit) int {
		if a.delay < b.delay {
			return -1
		}
		if a.delay > b.delay {
			return 1
		}
		return 0
	})
	if len(hitSlice) > maxTaps {
		hitSlice = hitSlice[:maxTaps]
	}

	norm := 1.0 / math.Sqrt(float64(len(hitSlice)))
	taps := make([]EarlyReflectionTap, 0, len(hitSlice))
	for _, h := range hitSlice {
		reflectivity := 1.0 - h.abs
		if reflectivity <= 1e-4 {
			continue
		}
		distScale := min(1.0, 2.0/max(2.0, 2.0*h.dist))
		gain := float32(reflectivity * distScale * norm)
		cutoffHz := float32(600.0 + 18000.0*(1.0-0.82*h.abs))
		if h.lpHz > 0 && finite32(h.lpHz) {
			// Blend surface brightness with absorption rolloff so absorbent walls stay damped.
			refLP := min(float32(fullBandwidthHz), h.lpHz*2.5)
			if refLP < cutoffHz {
				cutoffHz = refLP
			}
		}
		if h.abs <= 0.01 && h.lpHz <= 0 {
			cutoffHz = 0
		}
		if tap, ok := sanitizeEarlyTap(EarlyReflectionTap{
			Delay:    h.delay,
			Gain:     gain,
			Pan:      h.pan,
			CutoffHz: cutoffHz,
		}); ok {
			taps = append(taps, tap)
		}
	}
	sortEarlyTaps(taps)
	return taps
}

func sortEarlyTaps(taps []EarlyReflectionTap) {
	slices.SortStableFunc(taps, func(a, b EarlyReflectionTap) int {
		if a.Delay < b.Delay {
			return -1
		}
		if a.Delay > b.Delay {
			return 1
		}
		if a.Pan < b.Pan {
			return -1
		}
		if a.Pan > b.Pan {
			return 1
		}
		return 0
	})
}

type erCompiledTap struct {
	delaySamples int
	gainL        float32
	gainR        float32
	gainMono     float32
	lpAlpha      float32 // 1-pole low-pass coefficient in (0, 1]; 1 means bypassed
}

type erTapBankState struct {
	count int
	wet   float32
	taps  [MaxEarlyReflectionTaps]erCompiledTap
}

type erTapSnapshot struct {
	gen   uint64
	state erTapBankState
}

// EarlyReflectionBank is a lightweight, lock-free real-time early-reflection tap bank supporting
// up to MaxEarlyReflectionTaps (8) filtered, panned delay taps (1..100 ms) with smooth click-free
// crossfading on tap updates and zero heap allocations during Process / ProcessWetAdd.
type EarlyReflectionBank struct {
	sampleRate int
	channels   int
	ring       []float32
	ringMask   int
	writePos   int

	// Engine-goroutine-only update counter and cached tap/wet configuration.
	genSeq     uint64
	lastWet    float32
	lastTaps   [MaxEarlyReflectionTaps]EarlyReflectionTap
	lastCount  int
	engineInit bool

	// Lock-free engine -> audio handoff.
	pending          atomic.Pointer[erTapSnapshot]
	appliedGenAtomic atomic.Uint64
	audioActive      atomic.Bool
	mono             atomic.Bool

	// Audio-thread-only DSP state.
	appliedGen       uint64
	primed           bool
	crossfadeSamples int
	fadePos          int
	fadeLen          int
	cur              erTapBankState
	prev             erTapBankState
	curZ             [MaxEarlyReflectionTaps]float32
	prevZ            [MaxEarlyReflectionTaps]float32
}

// NewEarlyReflectionBank allocates a real-time EarlyReflectionBank for sampleRate and channels
// (defaults to 48000 Hz stereo when <= 0). All delay-ring memory is pre-allocated up front so
// subsequent audio-thread Process and ProcessWetAdd calls perform zero heap allocations.
func NewEarlyReflectionBank(sampleRate, channels int) *EarlyReflectionBank {
	if sampleRate <= 0 {
		sampleRate = defaultSoftwareSampleRate
	}
	if sampleRate > maxEffectiveSampleRate {
		sampleRate = maxEffectiveSampleRate
	}
	if channels <= 0 {
		channels = defaultSoftwareChannels
	}
	if channels > 2 {
		channels = 2
	}
	maxDelaySamp := int(math.Ceil(maxEarlyReflectionDelay.Seconds()*float64(sampleRate))) + 4
	ringSize := 256
	for ringSize < maxDelaySamp {
		ringSize <<= 1
	}
	fadeSamp := int(math.Round(erCrossfadeMs * 0.001 * float64(sampleRate)))
	if fadeSamp < 16 {
		fadeSamp = 16
	}
	if fadeSamp > 2048 {
		fadeSamp = 2048
	}
	return &EarlyReflectionBank{
		sampleRate:       sampleRate,
		channels:         channels,
		ring:             make([]float32, ringSize),
		ringMask:         ringSize - 1,
		crossfadeSamples: fadeSamp,
	}
}

// SampleRate returns the sample rate in hertz the bank was initialized for.
func (b *EarlyReflectionBank) SampleRate() int {
	if b == nil {
		return 0
	}
	return b.sampleRate
}

// Channels returns the channel count (1 or 2) the bank was initialized for.
func (b *EarlyReflectionBank) Channels() int {
	if b == nil {
		return 0
	}
	return b.channels
}

// Active reports whether the bank currently has active reflections, a pending activation,
// or an in-progress fade-out transition on the audio thread.
// Safe to call concurrently from the audio thread without locks.
func (b *EarlyReflectionBank) Active() bool {
	if b == nil {
		return false
	}
	if b.audioActive.Load() {
		return true
	}
	snap := b.pending.Load()
	return snap != nil && snap.gen != b.appliedGenAtomic.Load() && snap.state.active()
}

func (s erTapBankState) active() bool {
	return s.wet > 0 && s.count > 0
}

// SetMono enables or disables mono accessibility mode on b, centering all stereo reflection taps
// without modifying the tap delays or filter responses. Safe for concurrent use.
func (b *EarlyReflectionBank) SetMono(mono bool) {
	if b == nil {
		return
	}
	b.mono.Store(mono)
}

// SetWet updates the bank's wet output gain in [0, 1] lock-free (NaN/negative clamps to 0).
// Call from the engine goroutine.
func (b *EarlyReflectionBank) SetWet(wet float32) {
	if b == nil {
		return
	}
	w := sanitizeDuckAmount(wet)
	if b.engineInit && w == b.lastWet {
		return
	}
	b.lastWet = w
	b.engineInit = true
	b.publishSnapshot()
}

// SetTaps updates the bank's reflection taps (up to MaxEarlyReflectionTaps) lock-free.
// Invalid, zero-gain, or non-positive-delay taps are skipped; NaN/Inf values are sanitized.
// Call from the engine goroutine.
func (b *EarlyReflectionBank) SetTaps(taps []EarlyReflectionTap) {
	if b == nil {
		return
	}
	var cleaned [MaxEarlyReflectionTaps]EarlyReflectionTap
	n := 0
	for _, t := range taps {
		if n >= MaxEarlyReflectionTaps {
			break
		}
		if st, ok := sanitizeEarlyTap(t); ok {
			cleaned[n] = st
			n++
		}
	}
	if b.engineInit && n == b.lastCount && cleaned == b.lastTaps {
		return
	}
	b.lastTaps = cleaned
	b.lastCount = n
	b.engineInit = true
	b.publishSnapshot()
}

// Configure updates wet gain and taps atomically in a single lock-free snapshot publication.
// Call from the engine goroutine.
func (b *EarlyReflectionBank) Configure(wet float32, taps []EarlyReflectionTap) {
	if b == nil {
		return
	}
	w := sanitizeDuckAmount(wet)
	var cleaned [MaxEarlyReflectionTaps]EarlyReflectionTap
	n := 0
	for _, t := range taps {
		if n >= MaxEarlyReflectionTaps {
			break
		}
		if st, ok := sanitizeEarlyTap(t); ok {
			cleaned[n] = st
			n++
		}
	}
	if b.engineInit && w == b.lastWet && n == b.lastCount && cleaned == b.lastTaps {
		return
	}
	b.lastWet = w
	b.lastTaps = cleaned
	b.lastCount = n
	b.engineInit = true
	b.publishSnapshot()
}

func (b *EarlyReflectionBank) publishSnapshot() {
	state := compileERTapState(b.lastWet, b.lastTaps[:b.lastCount], b.sampleRate, len(b.ring)-2)
	b.genSeq++
	snap := &erTapSnapshot{gen: b.genSeq, state: state}
	b.pending.Store(snap)
}

func compileERTapState(wet float32, taps []EarlyReflectionTap, sampleRate, maxDelaySamples int) erTapBankState {
	st := erTapBankState{wet: wet}
	if wet <= 0 || len(taps) == 0 || sampleRate <= 0 || maxDelaySamples <= 0 {
		return st
	}
	sr := float64(sampleRate)
	n := min(len(taps), MaxEarlyReflectionTaps)
	for i := range n {
		t := taps[i]
		dSamp := int(math.Round(t.Delay.Seconds() * sr))
		if dSamp < 1 {
			dSamp = 1
		}
		if dSamp > maxDelaySamples {
			dSamp = maxDelaySamples
		}
		angle := (float64(t.Pan) + 1.0) * (math.Pi * 0.25)
		gainL := float32(math.Cos(angle)*math.Sqrt2) * t.Gain
		gainR := float32(math.Sin(angle)*math.Sqrt2) * t.Gain
		lpAlpha := float32(1)
		if t.CutoffHz > 0 && float64(t.CutoffHz) < 0.45*sr {
			// Exact 1-pole exponential low-pass coefficient: alpha = 1 - exp(-2*pi*fc/sr).
			a := 1.0 - math.Exp(-2.0*math.Pi*float64(t.CutoffHz)/sr)
			if a > 0 && a < 1 && !math.IsNaN(a) {
				lpAlpha = float32(a)
			}
		}
		st.taps[i] = erCompiledTap{
			delaySamples: dSamp,
			gainL:        gainL,
			gainR:        gainR,
			gainMono:     t.Gain,
			lpAlpha:      lpAlpha,
		}
	}
	st.count = n
	return st
}

// Reset clears the internal delay ring and per-tap filter states.
func (b *EarlyReflectionBank) Reset() {
	if b == nil {
		return
	}
	clear(b.ring)
	b.writePos = 0
	b.curZ = [MaxEarlyReflectionTaps]float32{}
	b.prevZ = [MaxEarlyReflectionTaps]float32{}
	b.fadePos = 0
	b.fadeLen = 0
	b.primed = false
}

func (b *EarlyReflectionBank) syncAudioState() {
	snap := b.pending.Load()
	if snap == nil || snap.gen == b.appliedGen {
		return
	}
	b.appliedGen = snap.gen
	b.appliedGenAtomic.Store(snap.gen)
	hadAudio := b.cur.active() || b.fadeLen > 0
	if !b.primed || !hadAudio {
		if snap.state.active() {
			clear(b.ring)
			b.writePos = 0
			b.curZ = [MaxEarlyReflectionTaps]float32{}
			b.prevZ = [MaxEarlyReflectionTaps]float32{}
		}
		b.cur = snap.state
		b.prev = erTapBankState{}
		b.fadePos = 0
		b.fadeLen = 0
		return
	}
	b.prev = b.cur
	b.prevZ = b.curZ
	b.cur = snap.state
	// Keep existing LP state for matching tap slots; zero newly activated slots.
	for i := b.prev.count; i < b.cur.count; i++ {
		b.curZ[i] = 0
	}
	b.fadePos = 0
	b.fadeLen = b.crossfadeSamples
}

// Process adds wet early reflections to block in place (output = dry + wet * reflections).
// Lock-free and zero heap allocations per call.
func (b *EarlyReflectionBank) Process(block []float32) {
	if b == nil || len(block) == 0 || b.channels <= 0 || len(block)%b.channels != 0 {
		return
	}
	b.ProcessWetAdd(block, block)
}

// ProcessWetAdd feeds src into the early-reflection delay bank and adds only the wet reflection
// output into dst (dst may alias src for in-place additive dry+wet processing).
// Lock-free and zero heap allocations per call.
func (b *EarlyReflectionBank) ProcessWetAdd(dst, src []float32) {
	if b == nil || len(src) == 0 || len(dst) < len(src) || b.channels <= 0 || len(src)%b.channels != 0 {
		return
	}
	b.syncAudioState()

	ch := b.channels
	frames := len(src) / ch
	ring := b.ring
	mask := b.ringMask
	mono := b.mono.Load()
	hasCur := b.cur.active()
	hasFade := b.fadeLen > 0

	if !hasCur && !hasFade {
		if b.primed {
			clear(b.ring)
			b.writePos = 0
			b.curZ = [MaxEarlyReflectionTaps]float32{}
			b.prevZ = [MaxEarlyReflectionTaps]float32{}
			b.prev = erTapBankState{}
			b.primed = false
		}
		b.audioActive.Store(false)
		return
	}
	b.primed = true

	wp := b.writePos
	for f := range frames {
		var inMono float32
		if ch == 2 {
			i := f * 2
			inMono = sanitizeSample32(0.5*sanitizeSample32(src[i]) + 0.5*sanitizeSample32(src[i+1]))
		} else {
			inMono = sanitizeSample32(src[f])
		}
		ring[wp] = inMono

		var wetL, wetR float32
		if hasCur {
			for t := range b.cur.count {
				tap := &b.cur.taps[t]
				s := ring[(wp-tap.delaySamples)&mask]
				if tap.lpAlpha < 1 {
					z := b.curZ[t] + tap.lpAlpha*(s-b.curZ[t])
					if z != z || math.IsInf(float64(z), 0) || (z > -1e-20 && z < 1e-20) {
						z = 0
					}
					b.curZ[t] = z
					s = z
				}
				if ch == 2 && !mono {
					wetL += s * tap.gainL
					wetR += s * tap.gainR
				} else {
					v := s * tap.gainMono
					wetL += v
					wetR += v
				}
			}
			wetL *= b.cur.wet
			wetR *= b.cur.wet
		}

		if hasFade {
			var prevL, prevR float32
			if b.prev.active() {
				for t := range b.prev.count {
					tap := &b.prev.taps[t]
					s := ring[(wp-tap.delaySamples)&mask]
					if tap.lpAlpha < 1 {
						z := b.prevZ[t] + tap.lpAlpha*(s-b.prevZ[t])
						if z != z || math.IsInf(float64(z), 0) || (z > -1e-20 && z < 1e-20) {
							z = 0
						}
						b.prevZ[t] = z
						s = z
					}
					if ch == 2 && !mono {
						prevL += s * tap.gainL
						prevR += s * tap.gainR
					} else {
						v := s * tap.gainMono
						prevL += v
						prevR += v
					}
				}
				prevL *= b.prev.wet
				prevR *= b.prev.wet
			}
			tFrac := float32(b.fadePos+1) / float32(b.fadeLen)
			wetL = prevL*(1-tFrac) + wetL*tFrac
			wetR = prevR*(1-tFrac) + wetR*tFrac
			b.fadePos++
			if b.fadePos >= b.fadeLen {
				b.fadeLen = 0
				b.fadePos = 0
				hasFade = false
			}
		}

		if ch == 2 {
			i := f * 2
			dst[i] += wetL
			dst[i+1] += wetR
		} else {
			dst[f] += wetL
		}
		wp = (wp + 1) & mask
	}
	b.writePos = wp
	if !b.cur.active() && b.fadeLen == 0 {
		clear(b.ring)
		b.writePos = 0
		b.curZ = [MaxEarlyReflectionTaps]float32{}
		b.prevZ = [MaxEarlyReflectionTaps]float32{}
		b.prev = erTapBankState{}
		b.primed = false
		b.audioActive.Store(false)
	} else {
		b.audioActive.Store(true)
	}
}

// EarlyReflections returns a BusEffect (also implementing StatefulBusEffect) that adds up to
// MaxEarlyReflectionTaps (8) filtered, panned early-reflection delay taps scaled by wet in [0, 1].
func EarlyReflections(wet float32, taps ...EarlyReflectionTap) BusEffect {
	cp := make([]EarlyReflectionTap, 0, min(len(taps), MaxEarlyReflectionTaps))
	for _, t := range taps {
		if len(cp) >= MaxEarlyReflectionTaps {
			break
		}
		if st, ok := sanitizeEarlyTap(t); ok {
			cp = append(cp, st)
		}
	}
	return earlyReflectionsEffect{
		wet:  sanitizeDuckAmount(wet),
		taps: cp,
	}
}

type earlyReflectionsEffect struct {
	wet  float32
	taps []EarlyReflectionTap
}

func (e earlyReflectionsEffect) ProcessSamples(samples []float64, sampleRate, channels int) {
	if !validStreamConfig(sampleRate, channels) || e.wet <= 0 || len(e.taps) == 0 || len(samples) < channels {
		return
	}
	bank := NewEarlyReflectionBank(sampleRate, min(channels, 2))
	bank.Configure(e.wet, e.taps)
	ch := bank.channels
	frames := len(samples) / channels
	block := make([]float32, frames*ch)
	for f := range frames {
		for c := range ch {
			block[f*ch+c] = float32(samples[f*channels+c])
		}
	}
	bank.Process(block)
	for f := range frames {
		for c := range ch {
			samples[f*channels+c] = float64(block[f*ch+c])
		}
	}
}

func (e earlyReflectionsEffect) Instance(sampleRate, channels int) EffectInstance {
	if !validStreamConfig(sampleRate, channels) || channels > 2 || e.wet <= 0 || len(e.taps) == 0 {
		return noopEffectInstance{}
	}
	bank := NewEarlyReflectionBank(sampleRate, channels)
	bank.Configure(e.wet, e.taps)
	return bank
}

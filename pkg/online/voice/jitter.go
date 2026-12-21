package voice

import (
	"math"
	"time"
)

// PushResult classifies how JitterBuffer.Push handled an incoming decoded frame.
type PushResult uint8

const (
	// PushAccepted indicates the frame was stored in the jitter buffer for playout.
	PushAccepted PushResult = iota
	// PushDroppedLate indicates the frame arrived after its playout sequence had already passed.
	PushDroppedLate
	// PushDroppedDuplicate indicates a frame with the same sequence number was already buffered.
	PushDroppedDuplicate
	// PushDroppedTooFuture indicates the frame lay beyond the buffer's bounded lookahead capacity.
	PushDroppedTooFuture
	// PushInvalid indicates the input PCM slice was empty or did not match the buffer's frame size.
	PushInvalid
)

// PopKind classifies the audio written by JitterBuffer.Pop.
type PopKind uint8

const (
	// PopSilence indicates silence was written (priming, idle, or beyond MaxPLCFrames).
	PopSilence PopKind = iota
	// PopAudio indicates a genuine received packet frame was played out.
	PopAudio
	// PopPLC indicates a missing packet was concealed by waveform repetition and decay.
	PopPLC
)

// JitterConfig configures a per-peer adaptive JitterBuffer and its packet-loss concealment.
type JitterConfig struct {
	// SampleRate is the mono audio sample rate in hertz (default DefaultSampleRate, 16000).
	SampleRate int
	// FrameSamples is the mono sample count per frame (default DefaultFrameSamples, 320).
	FrameSamples int
	// MinDelayFrames is the minimum adaptive playout target in frames (default 2).
	MinDelayFrames int
	// MaxDelayFrames is the maximum adaptive playout target in frames (default 12).
	MaxDelayFrames int
	// InitialDelayFrames is the starting playout target in frames (default 3, clamped to [Min, Max]).
	InitialDelayFrames int
	// Capacity is the bounded frame slot count (rounded up to a power of two, default 32).
	Capacity int
	// MaxPLCFrames is the maximum consecutive lost frames concealed before clean silence (default 5).
	MaxPLCFrames int
	// CrossfadeSamples is the transition length used when resuming real audio after PLC (default min(FrameSamples/8, 64)).
	CrossfadeSamples int
}

const (
	maxJitterDelayFrames = 2048
	maxJitterCapacity    = 4096
)

func resolveJitterConfig(cfg JitterConfig) JitterConfig {
	if cfg.SampleRate <= 0 {
		cfg.SampleRate = DefaultSampleRate
	}
	if cfg.FrameSamples <= 0 {
		cfg.FrameSamples = DefaultFrameSamples
	}
	if cfg.FrameSamples > MaxFrameSamples {
		cfg.FrameSamples = MaxFrameSamples
	}
	if cfg.MinDelayFrames <= 0 {
		cfg.MinDelayFrames = 2
	}
	if cfg.MinDelayFrames > maxJitterDelayFrames {
		cfg.MinDelayFrames = maxJitterDelayFrames
	}
	if cfg.MaxDelayFrames <= 0 {
		cfg.MaxDelayFrames = 12
	}
	if cfg.MaxDelayFrames > maxJitterDelayFrames {
		cfg.MaxDelayFrames = maxJitterDelayFrames
	}
	if cfg.MaxDelayFrames < cfg.MinDelayFrames {
		cfg.MaxDelayFrames = cfg.MinDelayFrames
	}
	if cfg.InitialDelayFrames <= 0 {
		cfg.InitialDelayFrames = 3
	}
	if cfg.InitialDelayFrames < cfg.MinDelayFrames {
		cfg.InitialDelayFrames = cfg.MinDelayFrames
	}
	if cfg.InitialDelayFrames > cfg.MaxDelayFrames {
		cfg.InitialDelayFrames = cfg.MaxDelayFrames
	}
	minCap := max(cfg.MaxDelayFrames*2, 16)
	wantCap := cfg.Capacity
	if wantCap <= 0 {
		wantCap = 32
	}
	if wantCap < minCap {
		wantCap = minCap
	}
	if wantCap > maxJitterCapacity {
		wantCap = maxJitterCapacity
	}
	capPow2 := 16
	for capPow2 < wantCap && capPow2 < maxJitterCapacity {
		capPow2 <<= 1
	}
	cfg.Capacity = capPow2
	if cfg.MaxPLCFrames == 0 {
		cfg.MaxPLCFrames = 5
	} else if cfg.MaxPLCFrames < 0 {
		cfg.MaxPLCFrames = 0
	}
	if cfg.CrossfadeSamples <= 0 {
		cfg.CrossfadeSamples = min(cfg.FrameSamples/8, 64)
	}
	if cfg.CrossfadeSamples > cfg.FrameSamples {
		cfg.CrossfadeSamples = cfg.FrameSamples
	}
	return cfg
}

// JitterStats reports counters and adaptive buffer state for a JitterBuffer.
type JitterStats struct {
	Received          uint64
	Played            uint64
	DroppedLate       uint64
	DroppedDuplicate  uint64
	DroppedTooFuture  uint64
	Concealed         uint64
	Silence           uint64
	JitterMs          float32
	TargetDelayFrames int
	BufferedFrames    int
}

type jitterSlot struct {
	seq      uint32
	occupied bool
	pcm      []float32
}

// JitterBuffer orders out-of-order voice frames with wrap-safe uint32 sequence arithmetic,
// tracks RFC 3550 inter-arrival jitter to adapt playout delay within [MinDelayFrames, MaxDelayFrames],
// and conceals lost frames with pitch-synchronous waveform repetition and recovery crossfading.
// All steady-state Push and Pop calls allocate zero heap memory.
type JitterBuffer struct {
	cfg  JitterConfig
	mask uint32

	// Pre-allocated slot pool and flat sample slab.
	slab  []float32
	slots []jitterSlot

	// Sequence and playout tracking.
	initialized    bool
	priming        bool
	playoutSeq     uint32
	maxBufferedSeq uint32
	buffered       int
	targetDelay    int
	stableRuns     int
	hasEOT         bool
	eotSeq         uint32

	// RFC 3550 inter-arrival jitter state (in sample units).
	hasArrival         bool
	prevArrivalSamples float64
	prevTimestamp      uint32
	jitterSamples      float64

	// PLC state (all pre-allocated).
	lastGood       []float32
	plcCycle       []float32
	plcTail        []float32
	hasLastGood    bool
	plcPeriod      int
	plcReadPos     int
	consecutivePLC int

	stats JitterStats
}

// NewJitterBuffer creates a bounded, pre-allocated adaptive JitterBuffer.
func NewJitterBuffer(cfg JitterConfig) *JitterBuffer {
	cfg = resolveJitterConfig(cfg)
	slab := make([]float32, cfg.Capacity*cfg.FrameSamples)
	slots := make([]jitterSlot, cfg.Capacity)
	for i := range slots {
		off := i * cfg.FrameSamples
		slots[i].pcm = slab[off : off+cfg.FrameSamples]
	}
	return &JitterBuffer{
		cfg:         cfg,
		mask:        uint32(cfg.Capacity - 1),
		slab:        slab,
		slots:       slots,
		priming:     true,
		targetDelay: cfg.InitialDelayFrames,
		lastGood:    make([]float32, cfg.FrameSamples),
		plcCycle:    make([]float32, cfg.FrameSamples),
		plcTail:     make([]float32, cfg.CrossfadeSamples),
	}
}

// Config returns jb's resolved JitterConfig.
func (jb *JitterBuffer) Config() JitterConfig {
	if jb == nil {
		return resolveJitterConfig(JitterConfig{})
	}
	return jb.cfg
}

// Reset clears all buffered frames, jitter estimates, and PLC state without allocating.
func (jb *JitterBuffer) Reset() {
	if jb == nil {
		return
	}
	for i := range jb.slots {
		jb.slots[i].occupied = false
		jb.slots[i].seq = 0
	}
	jb.initialized = false
	jb.priming = true
	jb.playoutSeq = 0
	jb.maxBufferedSeq = 0
	jb.buffered = 0
	jb.targetDelay = jb.cfg.InitialDelayFrames
	jb.stableRuns = 0
	jb.hasEOT = false
	jb.eotSeq = 0
	jb.hasArrival = false
	jb.prevArrivalSamples = 0
	jb.prevTimestamp = 0
	jb.jitterSamples = 0
	jb.hasLastGood = false
	jb.plcPeriod = 0
	jb.plcReadPos = 0
	jb.consecutivePLC = 0
	clear(jb.lastGood)
	clear(jb.plcCycle)
	clear(jb.plcTail)
}

// Stats returns a snapshot of jb's counters and adaptive delay state.
func (jb *JitterBuffer) Stats() JitterStats {
	if jb == nil {
		return JitterStats{}
	}
	st := jb.stats
	st.JitterMs = float32(jb.jitterSamples * 1000.0 / float64(jb.cfg.SampleRate))
	st.TargetDelayFrames = jb.targetDelay
	st.BufferedFrames = jb.buffered
	return st
}

// BufferedFrames returns the number of frames currently held in the buffer.
func (jb *JitterBuffer) BufferedFrames() int {
	if jb == nil {
		return 0
	}
	return jb.buffered
}

// TargetDelayFrames returns the current adaptive playout target in frames.
func (jb *JitterBuffer) TargetDelayFrames() int {
	if jb == nil {
		return 0
	}
	return jb.targetDelay
}

// MarkEndOfTalk records an end-of-talkspurt marker at sequence number seq so that when
// playout reaches seq, Pop skips packet-loss concealment, emits clean silence immediately,
// and advances to seq+1 for the next talkspurt. Out-of-window markers are ignored.
func (jb *JitterBuffer) MarkEndOfTalk(seq uint32) {
	if jb == nil || !jb.initialized {
		return
	}
	diff := int64(int32(seq - jb.playoutSeq))
	if diff < 0 || diff >= int64(jb.cfg.Capacity) {
		return
	}
	jb.hasEOT = true
	jb.eotSeq = seq
}

// Push inserts one decoded mono PCM frame tagged with sequence number seq, sample clock
// timestamp, and monotonic arrival time into jb. Non-finite samples are sanitized to 0.
// It performs zero heap allocations.
func (jb *JitterBuffer) Push(seq uint32, timestamp uint32, arrival time.Duration, pcm []float32) PushResult {
	if jb == nil || len(pcm) != jb.cfg.FrameSamples {
		return PushInvalid
	}

	jb.stats.Received++

	capI64 := int64(jb.cfg.Capacity)
	nextPlayout := jb.playoutSeq
	willInit := !jb.initialized
	if willInit {
		nextPlayout = seq
	}

	diff := int64(int32(seq - nextPlayout))
	if diff < 0 {
		if jb.priming && jb.buffered == 0 {
			nextPlayout = seq
			diff = 0
		} else if jb.priming && jb.buffered > 0 {
			// Verify pulling playoutSeq back to seq keeps all existing buffered packets inside Capacity.
			span := int64(int32(jb.maxBufferedSeq - seq))
			pullback := int64(int32(nextPlayout - seq))
			if span >= 0 && span < capI64 && pullback > 0 && pullback < capI64 {
				nextPlayout = seq
				diff = 0
			} else {
				jb.stats.DroppedLate++
				return PushDroppedLate
			}
		} else {
			jb.stats.DroppedLate++
			return PushDroppedLate
		}
	}

	if diff >= capI64 {
		// If the buffer is empty and priming (idle after a long pause or outage),
		// resynchronize cleanly to the new talkspurt sequence.
		if jb.buffered == 0 && jb.priming {
			nextPlayout = seq
		} else {
			jb.stats.DroppedTooFuture++
			return PushDroppedTooFuture
		}
	}

	slot := &jb.slots[seq&jb.mask]
	if slot.occupied {
		if slot.seq == seq {
			jb.stats.DroppedDuplicate++
			return PushDroppedDuplicate
		}
		jb.stats.DroppedTooFuture++
		return PushDroppedTooFuture
	}

	// Commit only after all validation, bounds, and slot checks pass.
	if willInit {
		jb.initialized = true
		jb.priming = true
	}
	jb.playoutSeq = nextPlayout
	jb.updateJitter(timestamp, arrival)

	copySanitized32(slot.pcm, pcm)
	slot.seq = seq
	slot.occupied = true
	if jb.buffered == 0 || int64(int32(seq-jb.maxBufferedSeq)) > 0 {
		jb.maxBufferedSeq = seq
	}
	jb.buffered++
	return PushAccepted
}

func (jb *JitterBuffer) updateJitter(timestamp uint32, arrival time.Duration) {
	arrivalSamples := arrival.Seconds() * float64(jb.cfg.SampleRate)
	if !jb.hasArrival {
		jb.hasArrival = true
		jb.prevArrivalSamples = arrivalSamples
		jb.prevTimestamp = timestamp
		return
	}
	dArrival := arrivalSamples - jb.prevArrivalSamples
	dTS := float64(int32(timestamp - jb.prevTimestamp))
	jb.prevArrivalSamples = arrivalSamples
	jb.prevTimestamp = timestamp

	// Ignore multi-second silence gaps so talkspurt boundaries do not inflate jitter.
	if math.Abs(dArrival) > float64(jb.cfg.SampleRate)*2 || math.Abs(dTS) > float64(jb.cfg.SampleRate)*2 {
		return
	}
	d := math.Abs(dArrival - dTS)
	if d < 1e-6 {
		d = 0
	}
	jb.jitterSamples += (d - jb.jitterSamples) / 16.0

	extra := 2.0 * jb.jitterSamples / float64(jb.cfg.FrameSamples)
	desired := jb.cfg.MinDelayFrames
	if extra > 1e-3 {
		desired += int(math.Ceil(extra))
	}
	if desired < jb.cfg.MinDelayFrames {
		desired = jb.cfg.MinDelayFrames
	}
	if desired > jb.cfg.MaxDelayFrames {
		desired = jb.cfg.MaxDelayFrames
	}
	if desired > jb.targetDelay {
		jb.targetDelay = desired
		jb.stableRuns = 0
	} else if desired < jb.targetDelay {
		jb.stableRuns++
		if jb.stableRuns >= 25 {
			jb.targetDelay--
			jb.stableRuns = 0
		}
	} else {
		jb.stableRuns = 0
	}
}

// Pop fills dst (length FrameSamples) with the next playout frame: genuine decoded audio,
// packet-loss concealment (PLC) during short underruns, or clean silence while priming/idle.
// It performs zero heap allocations.
func (jb *JitterBuffer) Pop(dst []float32) PopKind {
	if jb == nil || len(dst) < jb.cfg.FrameSamples {
		return PopSilence
	}
	out := dst[:jb.cfg.FrameSamples]
	if !jb.initialized {
		clear(out)
		jb.stats.Silence++
		return PopSilence
	}

	if jb.priming {
		if jb.buffered < jb.targetDelay && !(jb.hasEOT && jb.buffered > 0) {
			// If an EOT sits right at playoutSeq with no buffered audio ahead of it, advance cleanly.
			if jb.hasEOT && jb.buffered == 0 && jb.playoutSeq == jb.eotSeq {
				jb.hasEOT = false
				jb.playoutSeq++
				jb.hasLastGood = false
				jb.consecutivePLC = 0
			}
			clear(out)
			jb.stats.Silence++
			return PopSilence
		}
		jb.priming = false
		jb.advanceToOldestIfBehind()
	}

	// If playout reached an explicit end-of-talk marker, skip PLC, emit silence immediately,
	// and advance playoutSeq to eotSeq+1 so resumed speech is accepted without late drops.
	if jb.hasEOT && jb.playoutSeq == jb.eotSeq {
		jb.hasEOT = false
		jb.playoutSeq++
		jb.hasLastGood = false
		jb.consecutivePLC = 0
		if jb.buffered == 0 {
			jb.priming = true
		}
		clear(out)
		jb.stats.Silence++
		return PopSilence
	}

	slot := &jb.slots[jb.playoutSeq&jb.mask]
	if slot.occupied && slot.seq == jb.playoutSeq {
		copy(out, slot.pcm)
		slot.occupied = false
		jb.buffered--
		jb.playoutSeq++

		if jb.consecutivePLC > 0 {
			jb.applyRecoveryCrossfade(out)
			jb.consecutivePLC = 0
		}
		copy(jb.lastGood, out)
		jb.hasLastGood = true
		jb.stats.Played++
		return PopAudio
	}

	// Missing frame at playoutSeq.
	if jb.hasLastGood && jb.consecutivePLC < jb.cfg.MaxPLCFrames {
		jb.synthesizePLC(out)
		jb.playoutSeq++
		jb.consecutivePLC++
		jb.stats.Concealed++
		return PopPLC
	}

	// Exceeded MaxPLCFrames or no prior audio: emit clean silence.
	clear(out)
	jb.hasLastGood = false
	jb.consecutivePLC = 0
	jb.stats.Silence++
	if jb.buffered == 0 {
		jb.priming = true
	} else {
		jb.playoutSeq++
	}
	return PopSilence
}

// advanceToOldestIfBehind skips any empty prefix when playoutSeq lags behind all buffered packets
// while priming, ensuring playout starts on a real buffered frame.
func (jb *JitterBuffer) advanceToOldestIfBehind() {
	for range jb.cfg.Capacity {
		slot := &jb.slots[jb.playoutSeq&jb.mask]
		if slot.occupied && slot.seq == jb.playoutSeq {
			return
		}
		jb.playoutSeq++
	}
}

func (jb *JitterBuffer) synthesizePLC(out []float32) {
	n := jb.cfg.FrameSamples
	if jb.consecutivePLC == 0 {
		period := estimatePitchPeriod(jb.lastGood, jb.cfg.SampleRate)
		if period <= 0 || period > n {
			period = n
		}
		jb.plcPeriod = period
		copy(jb.plcCycle[:period], jb.lastGood[n-period:])
		jb.plcReadPos = 0
	}

	period := jb.plcPeriod
	if period <= 0 {
		clear(out)
		return
	}

	gStart := float32(math.Pow(0.72, float64(jb.consecutivePLC)))
	var gEnd float32
	if jb.consecutivePLC+1 >= jb.cfg.MaxPLCFrames {
		// Smoothly fade all the way to zero on the final concealed frame.
		gEnd = 0
	} else {
		gEnd = float32(math.Pow(0.72, float64(jb.consecutivePLC+1)))
	}

	pos := jb.plcReadPos
	invN := float32(1.0) / float32(max(n, 1))
	for i := range n {
		t := float32(i+1) * invN
		g := gStart + (gEnd-gStart)*t
		out[i] = jb.plcCycle[pos] * g
		pos++
		if pos >= period {
			pos = 0
		}
	}
	jb.plcReadPos = pos

	// Precompute extrapolated tail for click-free crossfade if real audio returns next frame.
	tailPos := pos
	for i := range jb.plcTail {
		jb.plcTail[i] = jb.plcCycle[tailPos] * gEnd
		tailPos++
		if tailPos >= period {
			tailPos = 0
		}
	}
}

func (jb *JitterBuffer) applyRecoveryCrossfade(out []float32) {
	xf := min(len(jb.plcTail), len(out))
	if xf <= 0 {
		return
	}
	inv := float32(1.0) / float32(xf+1)
	for i := range xf {
		w := float32(i+1) * inv
		out[i] = jb.plcTail[i]*(1-w) + out[i]*w
	}
}

// estimatePitchPeriod finds the dominant pitch period in samples via stepped AMDF
// (Average Magnitude Difference Function) over human speech frequencies (~80..400 Hz)
// without allocating.
func estimatePitchPeriod(frame []float32, sampleRate int) int {
	n := len(frame)
	if n < 16 {
		return n
	}
	minLag := max(8, sampleRate/400)
	maxLag := min(n/2, sampleRate/80)
	if maxLag <= minLag {
		return n / 2
	}

	bestLag := minLag
	bestScore := float32(math.MaxFloat32)
	cmpLen := min(maxLag, n-maxLag)
	if cmpLen < 8 {
		return minLag
	}

	// Step by 2 during coarse scan, then refine ±1 around the minimum.
	evalLag := func(lag int) float32 {
		var acc float32
		end := n - 1
		for i := 0; i < cmpLen; i += 2 {
			d := frame[end-i] - frame[end-lag-i]
			if d < 0 {
				d = -d
			}
			acc += d
		}
		return acc
	}

	for lag := minLag; lag <= maxLag; lag += 2 {
		score := evalLag(lag)
		if score < bestScore {
			bestScore = score
			bestLag = lag
		}
	}
	for lag := max(minLag, bestLag-1); lag <= min(maxLag, bestLag+1); lag++ {
		score := evalLag(lag)
		if score < bestScore {
			bestScore = score
			bestLag = lag
		}
	}
	return bestLag
}

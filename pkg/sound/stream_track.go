package sound

import (
	"errors"
	"io"
	"math"

	"github.com/nsgo-dev/nsgo/audio/sequence"
)

const (
	// MinStreamRingBytes is the minimum lookahead ring buffer size (16 KiB) for StreamTrack.
	MinStreamRingBytes = 16 * 1024
	// DefaultStreamRingBytes is the default lookahead ring buffer size (32 KiB) for StreamTrack.
	DefaultStreamRingBytes = 32 * 1024
	// MaxStreamRingBytes is the maximum lookahead ring buffer size (64 KiB) for StreamTrack.
	MaxStreamRingBytes = 64 * 1024

	defaultSincHalfWidth = 16
	minSincHalfWidth     = 4
	maxSincHalfWidth     = 32
	sincTablePhases      = 128
)

// SincResampler holds a precomputed polyphase Blackman-Harris windowed-sinc
// filter bank for band-limited resampling with zero per-frame allocations.
type SincResampler struct {
	halfWidth int
	taps      int
	cutoff    float64
	// table stores (sincTablePhases+1) rows of length taps.
	table []float32
}

// NewSincResampler builds a polyphase windowed-sinc kernel for resampling at
// step = (srcRate / dstRate) * playbackRate. When step > 1 (downsampling), the
// filter cutoff scales inversely with step to attenuate Nyquist aliases.
func NewSincResampler(halfWidth int, step float64) *SincResampler {
	if halfWidth <= 0 {
		halfWidth = defaultSincHalfWidth
	}
	halfWidth = min(max(halfWidth, minSincHalfWidth), maxSincHalfWidth)
	taps := halfWidth * 2
	cutoff := 1.0
	if step > 1.0 && !math.IsNaN(step) && !math.IsInf(step, 0) {
		cutoff = 0.92 / step
	}
	r := &SincResampler{
		halfWidth: halfWidth,
		taps:      taps,
		cutoff:    cutoff,
		table:     make([]float32, (sincTablePhases+1)*taps),
	}
	r.buildTable()
	return r
}

func (r *SincResampler) buildTable() {
	hw := r.halfWidth
	taps := r.taps
	fc := r.cutoff
	invWidth := 1.0 / float64(taps)
	for p := 0; p <= sincTablePhases; p++ {
		frac := float64(p) / float64(sincTablePhases)
		row := r.table[p*taps : (p+1)*taps]
		var sum float64
		for k := range taps {
			// Tap k corresponds to relative offset (k - hw + 1) - frac.
			x := float64(k-hw+1) - frac
			// Map x from [-hw, +hw] to u in [0, 1] for the 4-term Blackman-Harris window.
			u := (x + float64(hw)) * invWidth
			var w float64
			if u >= 0 && u <= 1 {
				w = 0.35875 -
					0.48829*math.Cos(2*math.Pi*u) +
					0.14128*math.Cos(4*math.Pi*u) -
					0.01168*math.Cos(6*math.Pi*u)
			}
			var s float64
			arg := fc * x
			if math.Abs(arg) < 1e-9 {
				s = fc
			} else {
				s = math.Sin(math.Pi*arg) / (math.Pi * x)
			}
			val := s * w
			row[k] = float32(val)
			sum += val
		}
		if sum != 0 {
			invSum := float32(1.0 / sum)
			for k := range taps {
				row[k] *= invSum
			}
		}
	}
}

// HalfWidth returns the number of taps on each side of the filter center.
func (r *SincResampler) HalfWidth() int { return r.halfWidth }

// Taps returns the total number of taps (2 * HalfWidth).
func (r *SincResampler) Taps() int { return r.taps }

// Cutoff returns the normalized low-pass cutoff frequency relative to source Nyquist.
func (r *SincResampler) Cutoff() float64 { return r.cutoff }

// ResampleBuffer resamples interleaved float32 PCM from srcRate to dstRate using
// a band-limited Blackman-Harris windowed-sinc filter.
func ResampleBuffer(src []float32, srcRate, dstRate, channels int) []float32 {
	if srcRate <= 0 || dstRate <= 0 || channels <= 0 || len(src) < channels {
		return nil
	}
	inFrames := len(src) / channels
	if srcRate == dstRate {
		out := make([]float32, inFrames*channels)
		copy(out, src[:inFrames*channels])
		return out
	}
	step := float64(srcRate) / float64(dstRate)
	outFrames := max(1, int(math.Round(float64(inFrames)/step)))
	out := make([]float32, outFrames*channels)
	res := NewSincResampler(defaultSincHalfWidth, step)
	hw := res.halfWidth
	taps := res.taps

	for f := range outFrames {
		pos := float64(f) * step
		center := int(math.Floor(pos))
		frac := pos - float64(center)
		pf := frac * float64(sincTablePhases)
		p0 := int(pf)
		if p0 >= sincTablePhases {
			p0 = sincTablePhases - 1
		}
		pFrac := float32(pf - float64(p0))
		row0 := res.table[p0*taps : (p0+1)*taps]
		row1 := res.table[(p0+1)*taps : (p0+2)*taps]

		for c := range channels {
			var acc float32
			for k := range taps {
				idx := center + k - hw + 1
				if idx < 0 || idx >= inFrames {
					continue
				}
				w := row0[k] + (row1[k]-row0[k])*pFrac
				acc += src[idx*channels+c] * w
			}
			out[f*channels+c] = acc
		}
	}
	return out
}

// StreamTrackOptions configures a bounded-memory StreamTrack.
type StreamTrackOptions struct {
	// OutputSampleRate is the target sample rate in hertz (defaults to source's SampleRate).
	OutputSampleRate int
	// OutputChannels is the target channel count (1 or 2; defaults to min(source.Channels(), 2)).
	OutputChannels int
	// RingBytes sets the lookahead ring buffer size in bytes, clamped to [16 KiB, 64 KiB]
	// (defaults to DefaultStreamRingBytes = 32 KiB).
	RingBytes int
	// Loop enables sample-accurate looping between LoopStart and LoopEnd.
	Loop bool
	// LoopStart is the 0-based source frame to wrap back to when looping.
	LoopStart int64
	// LoopEnd is the exclusive 0-based source frame at which looping wraps back to LoopStart.
	// Values <= LoopStart or <= 0 loop at the natural end of the source stream.
	LoopEnd int64
	// Rate is an optional playback speed multiplier (defaults to 1.0).
	Rate float64
	// SincHalfWidth is the windowed-sinc half-width in source frames (clamped to [4, 32], default 16).
	SincHalfWidth int
}

// StreamTrack wraps an AudioStream with a bounded 16–64 KiB lookahead ring buffer,
// band-limited windowed-sinc resampling, and sample-accurate LoopStart/LoopEnd
// wrap-around with zero clicks or gaps. It satisfies nsgo/audio/sequence.Reader
// and runs with zero steady-state heap allocations in ReadFrames.
type StreamTrack struct {
	src         AudioStream
	srcRate     int
	srcCh       int
	outRate     int
	outCh       int
	rate        float64
	step        float64
	loop        bool
	loopStart   int64
	loopEnd     int64
	ringBytes   int
	ringFrames  int
	ring        []float32 // interleaved outCh samples, length ringFrames*outCh
	readScratch []float32 // reusable decode buffer in srcCh
	foldScratch []float32 // reusable channel-fold buffer in outCh

	// Ring indices measured in monotonically increasing decoded frames stored in ring.
	// Valid buffered frames live at absolute ring frame indices [ringHead, ringTail).
	ringHead int64
	ringTail int64
	// curPos is the current fractional read position in absolute ring frame coordinates.
	curPos float64
	// srcFrame tracks the next source frame to read from src (for LoopEnd clamping).
	srcFrame int64
	// passFrames tracks frames decoded in the current loop pass to prevent spinning on empty sources.
	passFrames int64
	// outFrames counts total output frames emitted since start or last SeekFrame.
	outFrames int64

	resampler *SincResampler
	srcEOF    bool
	closed    bool
}

var _ sequence.Reader = (*StreamTrack)(nil)

// NewStreamTrack creates a bounded-memory StreamTrack reading from src.
func NewStreamTrack(src AudioStream, opts StreamTrackOptions) (*StreamTrack, error) {
	if src == nil {
		return nil, &StreamError{Op: "track", Err: ErrInvalidStream}
	}
	srcRate := src.SampleRate()
	srcCh := src.Channels()
	if srcRate <= 0 || srcCh <= 0 {
		return nil, &StreamError{Op: "track", Err: ErrInvalidStream}
	}
	outRate := opts.OutputSampleRate
	if outRate <= 0 {
		outRate = srcRate
	}
	outCh := opts.OutputChannels
	if outCh <= 0 {
		outCh = min(srcCh, 2)
	}
	if outCh > 2 {
		outCh = 2
	}
	ringBytes := opts.RingBytes
	if ringBytes <= 0 {
		ringBytes = DefaultStreamRingBytes
	}
	ringBytes = min(max(ringBytes, MinStreamRingBytes), MaxStreamRingBytes)

	rate := opts.Rate
	if !(rate > 0) || math.IsNaN(rate) || math.IsInf(rate, 0) {
		rate = 1.0
	}
	step := (float64(srcRate) / float64(outRate)) * rate
	hw := opts.SincHalfWidth
	if hw <= 0 {
		hw = defaultSincHalfWidth
	}
	hw = min(max(hw, minSincHalfWidth), maxSincHalfWidth)

	// Size the ring buffer in frames strictly within ringBytes.
	bytesPerFrame := outCh * 4
	ringFrames := ringBytes / bytesPerFrame
	minFrames := hw*4 + 64
	if ringFrames < minFrames {
		ringFrames = minFrames
	}

	loopStart := max(opts.LoopStart, 0)
	loopEnd := opts.LoopEnd
	if loopEnd <= loopStart {
		loopEnd = 0
	}

	chunkFrames := min(512, max(64, ringFrames/4))
	var resampler *SincResampler
	if step != 1.0 {
		resampler = NewSincResampler(hw, step)
	}

	t := &StreamTrack{
		src:         src,
		srcRate:     srcRate,
		srcCh:       srcCh,
		outRate:     outRate,
		outCh:       outCh,
		rate:        rate,
		step:        step,
		loop:        opts.Loop,
		loopStart:   loopStart,
		loopEnd:     loopEnd,
		ringBytes:   ringFrames * bytesPerFrame,
		ringFrames:  ringFrames,
		ring:        make([]float32, ringFrames*outCh),
		readScratch: make([]float32, chunkFrames*srcCh),
		resampler:   resampler,
	}
	if srcCh != outCh {
		t.foldScratch = make([]float32, chunkFrames*outCh)
	}
	return t, nil
}

// SampleRate returns the track's output sample rate in hertz.
func (t *StreamTrack) SampleRate() int { return t.outRate }

// Channels returns the track's output channel count (1 or 2).
func (t *StreamTrack) Channels() int { return t.outCh }

// RingBytes returns the configured lookahead ring buffer size in bytes (16–64 KiB).
func (t *StreamTrack) RingBytes() int { return t.ringBytes }

// FramePosition returns the number of output frames emitted since start or last SeekFrame.
func (t *StreamTrack) FramePosition() int64 { return t.outFrames }

// SetLoop updates the looping parameters live.
func (t *StreamTrack) SetLoop(loop bool, loopStart, loopEnd int64) {
	t.loop = loop
	t.loopStart = max(loopStart, 0)
	if loopEnd <= t.loopStart {
		t.loopEnd = 0
	} else {
		t.loopEnd = loopEnd
	}
}

// SeekFrame seeks the underlying AudioStream to the exact 0-based source frame
// and resets the lookahead ring buffer.
func (t *StreamTrack) SeekFrame(frame int64) error {
	if t.closed {
		return &StreamError{Op: "seek", Err: io.ErrClosedPipe}
	}
	if err := t.src.SeekFrame(frame); err != nil {
		return err
	}
	t.ringHead = 0
	t.ringTail = 0
	t.curPos = 0
	t.srcFrame = frame
	t.passFrames = 0
	t.outFrames = 0
	t.srcEOF = false
	clear(t.ring)
	return nil
}

// Close closes the underlying AudioStream.
func (t *StreamTrack) Close() error {
	if t.closed {
		return nil
	}
	t.closed = true
	return t.src.Close()
}

// ReadFrames renders up to len(dst)/Channels() interleaved float32 output frames
// into dst using the bounded lookahead ring buffer and windowed-sinc resampler.
// It performs zero heap allocations in steady state.
func (t *StreamTrack) ReadFrames(dst []float32) (int, error) {
	if t.closed {
		return 0, io.EOF
	}
	ch := t.outCh
	wantFrames := len(dst) / ch
	if wantFrames <= 0 {
		return 0, io.ErrShortBuffer
	}

	if t.resampler == nil {
		return t.readDirect(dst, wantFrames)
	}
	return t.readResampled(dst, wantFrames)
}

func (t *StreamTrack) readDirect(dst []float32, wantFrames int) (int, error) {
	ch := t.outCh
	written := 0
	for written < wantFrames {
		avail := int(t.ringTail - t.ringHead)
		for avail == 0 && !t.srcEOF {
			if err := t.refill(); err != nil && !errors.Is(err, io.EOF) {
				return written, err
			}
			avail = int(t.ringTail - t.ringHead)
		}
		if avail == 0 {
			if written > 0 {
				return written, io.EOF
			}
			return 0, io.EOF
		}
		take := min(wantFrames-written, avail)
		t.copyFromRing(dst[written*ch:(written+take)*ch], t.ringHead, take)
		t.ringHead += int64(take)
		written += take
		t.outFrames += int64(take)
	}
	return written, nil
}

func (t *StreamTrack) readResampled(dst []float32, wantFrames int) (int, error) {
	ch := t.outCh
	res := t.resampler
	hw := res.halfWidth
	taps := res.taps
	rf := int64(t.ringFrames)
	written := 0

	for written < wantFrames {
		center := int64(math.Floor(t.curPos))
		needRight := center + int64(hw) + 1

		// Retire frames that are strictly before the left edge of the sinc window.
		keepLeft := max(int64(0), center-int64(hw)+1)
		if keepLeft > t.ringHead {
			t.ringHead = min(keepLeft, t.ringTail)
		}

		// Refill the ring buffer until we have enough lookahead for the right half of the sinc kernel.
		for t.ringTail < needRight && !t.srcEOF {
			if err := t.refill(); err != nil && !errors.Is(err, io.EOF) {
				return written, err
			}
		}

		if center >= t.ringTail && t.srcEOF {
			if written > 0 {
				return written, io.EOF
			}
			return 0, io.EOF
		}

		frac := t.curPos - float64(center)
		pf := frac * float64(sincTablePhases)
		p0 := int(pf)
		if p0 >= sincTablePhases {
			p0 = sincTablePhases - 1
		}
		pFrac := float32(pf - float64(p0))
		row0 := res.table[p0*taps : (p0+1)*taps]
		row1 := res.table[(p0+1)*taps : (p0+2)*taps]

		outBase := written * ch
		for c := range ch {
			var acc float32
			for k := range taps {
				idx := center + int64(k-hw+1)
				if idx < t.ringHead || idx >= t.ringTail {
					continue
				}
				slot := int(idx%rf) * ch
				w := row0[k] + (row1[k]-row0[k])*pFrac
				acc += t.ring[slot+c] * w
			}
			dst[outBase+c] = acc
		}

		t.curPos += t.step
		written++
		t.outFrames++
	}
	return written, nil
}

// refill pulls one bounded chunk from src into the ring buffer, handling
// sample-accurate LoopStart/LoopEnd wrap-around transparently.
func (t *StreamTrack) refill() error {
	free := t.ringFrames - int(t.ringTail-t.ringHead)
	if free <= 0 {
		return nil
	}
	maxChunk := len(t.readScratch) / t.srcCh
	want := min(free, maxChunk)
	if want <= 0 {
		return nil
	}
	if t.loop && t.loopEnd > 0 {
		remLoop := t.loopEnd - t.srcFrame
		if remLoop <= 0 {
			return t.wrapLoop()
		}
		if int64(want) > remLoop {
			want = int(remLoop)
		}
	}

	n, err := t.src.ReadFrames(t.readScratch[:want*t.srcCh])
	if n > 0 {
		var samples []float32
		if t.srcCh == t.outCh {
			samples = t.readScratch[:n*t.outCh]
		} else {
			foldChannels(t.foldScratch[:n*t.outCh], t.readScratch[:n*t.srcCh], t.srcCh, t.outCh)
			samples = t.foldScratch[:n*t.outCh]
		}
		t.writeToRing(samples, n)
		t.srcFrame += int64(n)
		t.passFrames += int64(n)
	}

	// Check explicit LoopEnd wrap-around before inspecting EOF.
	if t.loop && t.loopEnd > 0 && t.srcFrame >= t.loopEnd && t.passFrames > 0 {
		return t.wrapLoop()
	}

	if errors.Is(err, io.EOF) {
		if t.loop && t.passFrames > 0 {
			return t.wrapLoop()
		}
		t.srcEOF = true
		return io.EOF
	}
	if err != nil {
		t.srcEOF = true
		return err
	}
	return nil
}

func (t *StreamTrack) wrapLoop() error {
	target := t.loopStart
	if err := t.src.SeekFrame(target); err != nil {
		// If loopStart was beyond the stream's actual end, fall back to frame 0.
		if errors.Is(err, ErrSeekOutOfRange) && target > 0 {
			target = 0
			t.loopStart = 0
			if err2 := t.src.SeekFrame(0); err2 != nil {
				t.srcEOF = true
				return err2
			}
		} else {
			t.srcEOF = true
			return err
		}
	}
	t.srcFrame = target
	t.passFrames = 0
	return nil
}

func (t *StreamTrack) writeToRing(samples []float32, frames int) {
	ch := t.outCh
	rf := t.ringFrames
	start := int(t.ringTail % int64(rf))
	first := min(frames, rf-start)
	copy(t.ring[start*ch:(start+first)*ch], samples[:first*ch])
	if rem := frames - first; rem > 0 {
		copy(t.ring[:rem*ch], samples[first*ch:(first+rem)*ch])
	}
	t.ringTail += int64(frames)
}

func (t *StreamTrack) copyFromRing(dst []float32, fromFrame int64, frames int) {
	ch := t.outCh
	rf := t.ringFrames
	start := int(fromFrame % int64(rf))
	first := min(frames, rf-start)
	copy(dst[:first*ch], t.ring[start*ch:(start+first)*ch])
	if rem := frames - first; rem > 0 {
		copy(dst[first*ch:(first+rem)*ch], t.ring[:rem*ch])
	}
}

package sound

import (
	"errors"
	"io"
	"math"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/audio/sequence"
)

// MultiStemOptions configures a sample-locked MultiStemStream.
type MultiStemOptions struct {
	// OutputSampleRate is the shared output sample rate in hertz (defaults to stem 0's SampleRate).
	OutputSampleRate int
	// OutputChannels is the shared output channel count (1 or 2; defaults to 2).
	OutputChannels int
	// RingBytes is the per-stem lookahead ring buffer size in bytes, clamped to [16 KiB, 64 KiB].
	RingBytes int
	// Loop enables sample-accurate synchronized looping across all stems.
	Loop bool
	// LoopStart is the 0-based output-rate frame to wrap back to when looping.
	LoopStart int64
	// LoopEnd is the exclusive 0-based output-rate frame at which looping wraps back to LoopStart.
	LoopEnd int64
	// InitialVolumes sets the initial per-stem linear gains in [0, 1] (missing entries default to 1).
	InitialVolumes []float32
}

type stemChannel struct {
	track         *StreamTrack
	targetGain    atomic.Uint32
	curGain       float32
	rampStart     float32
	rampTarget    float32
	rampRemaining int
	primed        bool
	eof           bool
}

// MultiStemStream streams and mixes multiple AudioStreams in strict sample-locked
// synchrony using bounded 16–64 KiB per-stem ring buffers and band-limited
// windowed-sinc resampling. Every ReadFrames call advances all stems by the exact
// same frame count, and SeekFrame seeks all stems atomically to the same frame.
// Per-stem gains can be updated live from another goroutine via SetStemVolume
// with click-free per-sample smoothing.
type MultiStemStream struct {
	stems        []*stemChannel
	outRate      int
	outCh        int
	smoothFrames int
	scratch      []float32
	framePos     int64
	closed       bool
}

var (
	_ AudioStream     = (*MultiStemStream)(nil)
	_ sequence.Reader = (*MultiStemStream)(nil)
)

// NewMultiStemStream wraps one or more AudioStreams into a sample-locked MultiStemStream.
// On error, none of the caller's streams are closed.
func NewMultiStemStream(stems []AudioStream, opts MultiStemOptions) (*MultiStemStream, error) {
	if len(stems) == 0 {
		return nil, &StreamError{Op: "multistem", Err: ErrInvalidStream}
	}
	for _, s := range stems {
		if s == nil {
			return nil, &StreamError{Op: "multistem", Err: ErrInvalidStream}
		}
	}
	outRate := opts.OutputSampleRate
	if outRate <= 0 {
		outRate = stems[0].SampleRate()
	}
	if outRate <= 0 {
		return nil, &StreamError{Op: "multistem", Err: ErrInvalidStream}
	}
	outCh := opts.OutputChannels
	if outCh <= 0 {
		outCh = 2
	}
	if outCh > 2 {
		outCh = 2
	}

	channels := make([]*stemChannel, len(stems))
	for i, s := range stems {
		stemRate := s.SampleRate()
		stemLoopStart := scaleFrameRate(opts.LoopStart, outRate, stemRate)
		stemLoopEnd := scaleFrameRate(opts.LoopEnd, outRate, stemRate)
		tr, err := NewStreamTrack(s, StreamTrackOptions{
			OutputSampleRate: outRate,
			OutputChannels:   outCh,
			RingBytes:        opts.RingBytes,
			Loop:             opts.Loop,
			LoopStart:        stemLoopStart,
			LoopEnd:          stemLoopEnd,
		})
		if err != nil {
			return nil, err
		}
		vol := float32(1)
		if i < len(opts.InitialVolumes) {
			vol = sanitizeGain32(min(opts.InitialVolumes[i], 1))
		}
		sc := &stemChannel{track: tr, curGain: vol}
		sc.targetGain.Store(math.Float32bits(vol))
		channels[i] = sc
	}

	smoothFrames := max(16, int(math.Round(0.005*float64(outRate)))) // ~5 ms ramp
	return &MultiStemStream{
		stems:        channels,
		outRate:      outRate,
		outCh:        outCh,
		smoothFrames: smoothFrames,
		scratch:      make([]float32, 1024*outCh),
	}, nil
}

// SampleRate returns the shared output sample rate in hertz.
func (ms *MultiStemStream) SampleRate() int { return ms.outRate }

// Channels returns the shared output channel count (1 or 2).
func (ms *MultiStemStream) Channels() int { return ms.outCh }

// StemCount returns the number of synchronized stems.
func (ms *MultiStemStream) StemCount() int { return len(ms.stems) }

// Frames returns the maximum known output frame count across stems, or -1 if unknown.
func (ms *MultiStemStream) Frames() int64 {
	var maxFrames int64 = -1
	for _, sc := range ms.stems {
		f := sc.track.src.Frames()
		if f < 0 {
			continue
		}
		scaled := int64(math.Round(float64(f) * float64(ms.outRate) / float64(sc.track.srcRate)))
		if scaled > maxFrames {
			maxFrames = scaled
		}
	}
	return maxFrames
}

// FramePosition returns the exact number of output frames rendered so far.
func (ms *MultiStemStream) FramePosition() int64 { return ms.framePos }

// StemFramePosition returns stem index's rendered output frame position (always
// equal to FramePosition while active, proving sample-locked synchrony).
func (ms *MultiStemStream) StemFramePosition(index int) int64 {
	if index < 0 || index >= len(ms.stems) {
		return 0
	}
	return ms.stems[index].track.FramePosition()
}

// SetStemVolume updates stem index's linear volume in [0, 1] lock-free.
func (ms *MultiStemStream) SetStemVolume(index int, volume float32) {
	if ms == nil || index < 0 || index >= len(ms.stems) || volume != volume {
		return
	}
	v := min(max(volume, 0), 1)
	ms.stems[index].targetGain.Store(math.Float32bits(v))
}

// StemVolume returns stem index's target linear volume in [0, 1].
func (ms *MultiStemStream) StemVolume(index int) float32 {
	if ms == nil || index < 0 || index >= len(ms.stems) {
		return 0
	}
	return math.Float32frombits(ms.stems[index].targetGain.Load())
}

// scaleFrameRate converts a frame index at fromRate to the corresponding frame
// index at toRate, preserving non-positive values unchanged.
func scaleFrameRate(frame int64, fromRate, toRate int) int64 {
	if frame <= 0 || fromRate <= 0 || toRate <= 0 || fromRate == toRate {
		return frame
	}
	return int64(math.Round(float64(frame) * float64(toRate) / float64(fromRate)))
}

// SetLoop updates loop settings across all stems synchronously, scaling
// output-rate loopStart and loopEnd into each stem's native sample rate.
func (ms *MultiStemStream) SetLoop(loop bool, loopStart, loopEnd int64) {
	if ms == nil {
		return
	}
	for _, sc := range ms.stems {
		sStart := scaleFrameRate(loopStart, ms.outRate, sc.track.srcRate)
		sEnd := scaleFrameRate(loopEnd, ms.outRate, sc.track.srcRate)
		sc.track.SetLoop(loop, sStart, sEnd)
	}
}

// SeekFrame seeks every stem atomically to the exact 0-based output-rate frame,
// scaling into each stem's native sample rate to preserve phase lock.
func (ms *MultiStemStream) SeekFrame(frame int64) error {
	if ms.closed {
		return &StreamError{Op: "seek", Err: io.ErrClosedPipe}
	}
	if frame < 0 {
		return &StreamError{Op: "seek", Err: ErrSeekOutOfRange}
	}
	for _, sc := range ms.stems {
		stemFrame := scaleFrameRate(frame, ms.outRate, sc.track.srcRate)
		if err := sc.track.SeekFrame(stemFrame); err != nil {
			return err
		}
		sc.eof = false
	}
	ms.framePos = 0
	return nil
}

// ReadFrames advances all stems in lockstep by the same number of output frames,
// summing each stem scaled by its smoothed volume into dst with zero steady-state allocations.
func (ms *MultiStemStream) ReadFrames(dst []float32) (int, error) {
	if ms.closed {
		return 0, io.EOF
	}
	ch := ms.outCh
	wantFrames := len(dst) / ch
	if wantFrames <= 0 {
		return 0, io.ErrShortBuffer
	}
	clear(dst[:wantFrames*ch])

	maxChunk := len(ms.scratch) / ch
	totalWritten := 0
	for totalWritten < wantFrames {
		chunkFrames := min(wantFrames-totalWritten, maxChunk)
		outSlice := dst[totalWritten*ch : (totalWritten+chunkFrames)*ch]
		maxGot := 0
		allEOF := true

		for _, sc := range ms.stems {
			if sc.eof {
				continue
			}
			tmp := ms.scratch[:chunkFrames*ch]
			n, err := sc.track.ReadFrames(tmp)
			if n > 0 {
				if n > maxGot {
					maxGot = n
				}
				target := math.Float32frombits(sc.targetGain.Load())
				if !sc.primed {
					sc.curGain = target
					sc.rampTarget = target
					sc.rampRemaining = 0
					sc.primed = true
				}
				if target != sc.rampTarget {
					sc.rampStart = sc.curGain
					sc.rampTarget = target
					sc.rampRemaining = ms.smoothFrames
				}
				if sc.rampRemaining <= 0 {
					sc.curGain = target
					if target != 0 {
						for i := range n * ch {
							outSlice[i] += tmp[i] * target
						}
					}
				} else {
					ramp := min(n, sc.rampRemaining)
					stepG := (sc.rampTarget - sc.curGain) / float32(sc.rampRemaining)
					g := sc.curGain
					for f := range ramp {
						g += stepG
						base := f * ch
						for c := range ch {
							outSlice[base+c] += tmp[base+c] * g
						}
					}
					sc.rampRemaining -= ramp
					if sc.rampRemaining <= 0 {
						sc.curGain = sc.rampTarget
						if sc.curGain != 0 {
							for i := ramp * ch; i < n*ch; i++ {
								outSlice[i] += tmp[i] * sc.curGain
							}
						}
					} else {
						sc.curGain = g
					}
				}
			}
			if errors.Is(err, io.EOF) {
				sc.eof = true
			} else if err != nil {
				return totalWritten + maxGot, err
			} else {
				allEOF = false
			}
		}

		totalWritten += maxGot
		ms.framePos += int64(maxGot)
		if allEOF || maxGot == 0 {
			if totalWritten > 0 {
				return totalWritten, io.EOF
			}
			return 0, io.EOF
		}
	}
	return totalWritten, nil
}

// Close closes every underlying stem stream.
func (ms *MultiStemStream) Close() error {
	if ms.closed {
		return nil
	}
	ms.closed = true
	var firstErr error
	for _, sc := range ms.stems {
		if err := sc.track.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

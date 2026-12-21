package sound

import (
	"math"
	"sync/atomic"
)

const maxPCMStreamCapacityFrames = 1 << 20

// PCMStream is a lock-free single-producer, single-consumer (SPSC) float32 PCM ring buffer
// for live audio sources such as real-time VoIP voice chat or procedural audio streams.
//
// One producer goroutine pushes interleaved float32 samples with Write while one consumer
// (such as a Mixer real-time software voice created via Mixer.StreamEffect or a caller calling Read)
// drains frames without blocking or allocating heap memory.
type PCMStream struct {
	sampleRate int
	channels   int
	capFrames  int
	mask       uint64
	buf        []float32

	readPos  atomic.Uint64
	_        [56]byte
	writePos atomic.Uint64
	_        [56]byte

	ownerID    atomic.Uint64
	closed     atomic.Bool
	overflows  atomic.Uint64
	underflows atomic.Uint64
}

// NewPCMStream creates a live PCM ring buffer at sampleRate and channels (1 or 2) holding at least
// capacityFrames frames (rounded up to a power of two, clamped to [64, 1<<20]). Zero or negative
// values use defaults (48000 Hz, 1 channel, 0.5 seconds of capacity).
func NewPCMStream(sampleRate, channels, capacityFrames int) *PCMStream {
	if sampleRate <= 0 {
		sampleRate = defaultSoftwareSampleRate
	}
	if channels <= 0 {
		channels = 1
	}
	if channels > 2 {
		channels = 2
	}
	if capacityFrames <= 0 {
		capacityFrames = sampleRate / 2
	}
	if capacityFrames > maxPCMStreamCapacityFrames {
		capacityFrames = maxPCMStreamCapacityFrames
	}
	capPow2 := 64
	for capPow2 < capacityFrames {
		capPow2 <<= 1
	}
	return &PCMStream{
		sampleRate: sampleRate,
		channels:   channels,
		capFrames:  capPow2,
		mask:       uint64(capPow2 - 1),
		buf:        make([]float32, capPow2*channels),
	}
}

// SampleRate returns the stream's sample rate in hertz.
func (s *PCMStream) SampleRate() int {
	if s == nil {
		return 0
	}
	return s.sampleRate
}

// Channels returns the stream's channel count (1 or 2).
func (s *PCMStream) Channels() int {
	if s == nil {
		return 0
	}
	return s.channels
}

// CapacityFrames returns the ring buffer's total frame capacity.
func (s *PCMStream) CapacityFrames() int {
	if s == nil {
		return 0
	}
	return s.capFrames
}

// BufferedFrames returns the approximate number of frames currently queued for reading.
func (s *PCMStream) BufferedFrames() int {
	if s == nil {
		return 0
	}
	w := s.writePos.Load()
	r := s.readPos.Load()
	if w <= r {
		return 0
	}
	n := int(w - r)
	if n > s.capFrames {
		return s.capFrames
	}
	return n
}

// AvailableFrames returns the approximate number of free frame slots available for writing.
func (s *PCMStream) AvailableFrames() int {
	if s == nil {
		return 0
	}
	avail := s.capFrames - s.BufferedFrames()
	if avail < 0 {
		return 0
	}
	return avail
}

// Overflows returns the cumulative number of input frames dropped because Write ran out of ring capacity.
func (s *PCMStream) Overflows() uint64 {
	if s == nil {
		return 0
	}
	return s.overflows.Load()
}

// Underflows returns the cumulative number of frames that Read or a software voice could not fill because the stream was empty.
func (s *PCMStream) Underflows() uint64 {
	if s == nil {
		return 0
	}
	return s.underflows.Load()
}

// Close marks the stream as ended. Any frames already buffered finish playing before the voice ends.
func (s *PCMStream) Close() {
	if s == nil {
		return
	}
	s.closed.Store(true)
}

// Closed reports whether Close has been called on s.
func (s *PCMStream) Closed() bool {
	return s == nil || s.closed.Load()
}

// Write appends interleaved float32 frames to the ring buffer without blocking or allocating,
// returning the number of frames written. Non-finite samples are replaced with 0.
// Frames beyond available ring capacity are dropped and counted in Overflows.
func (s *PCMStream) Write(samples []float32) int {
	if s == nil || s.channels <= 0 || len(samples) < s.channels || s.closed.Load() {
		return 0
	}
	frames := len(samples) / s.channels
	w := s.writePos.Load()
	r := s.readPos.Load()
	used := int(w - r)
	if used < 0 {
		used = 0
	}
	avail := s.capFrames - used
	if avail <= 0 {
		s.overflows.Add(uint64(frames))
		return 0
	}
	n := min(frames, avail)
	if n < frames {
		s.overflows.Add(uint64(frames - n))
	}
	ch := s.channels
	start := int(w & s.mask)
	first := min(n, s.capFrames-start)
	writeSanitized(s.buf[start*ch:(start+first)*ch], samples[:first*ch])
	if rem := n - first; rem > 0 {
		writeSanitized(s.buf[:rem*ch], samples[first*ch:(first+rem)*ch])
	}
	s.writePos.Store(w + uint64(n))
	return n
}

// Read pulls up to len(dst)/Channels() interleaved float32 frames from the ring buffer without
// blocking or allocating, returning the number of frames read. Any shortfall counts toward Underflows.
func (s *PCMStream) Read(dst []float32) int {
	if s == nil || s.channels <= 0 || len(dst) < s.channels {
		return 0
	}
	frames := len(dst) / s.channels
	r := s.readPos.Load()
	w := s.writePos.Load()
	if w <= r {
		s.underflows.Add(uint64(frames))
		return 0
	}
	avail := int(w - r)
	n := min(frames, avail)
	if n < frames {
		s.underflows.Add(uint64(frames - n))
	}
	ch := s.channels
	start := int(r & s.mask)
	first := min(n, s.capFrames-start)
	copy(dst[:first*ch], s.buf[start*ch:(start+first)*ch])
	if rem := n - first; rem > 0 {
		copy(dst[first*ch:(first+rem)*ch], s.buf[:rem*ch])
	}
	s.readPos.Store(r + uint64(n))
	return n
}

// readOne pops one stereo-expanded frame (left, right) from s without allocating.
func (s *PCMStream) readOne() (l, r float32, ok bool) {
	if s == nil {
		return 0, 0, false
	}
	rd := s.readPos.Load()
	wr := s.writePos.Load()
	if wr <= rd {
		return 0, 0, false
	}
	idx := int(rd & s.mask)
	if s.channels == 1 {
		v := s.buf[idx]
		l, r = v, v
	} else {
		base := idx * 2
		l, r = s.buf[base], s.buf[base+1]
	}
	s.readPos.Store(rd + 1)
	return l, r, true
}

func writeSanitized(dst, src []float32) {
	for i, v := range src {
		if v != v || math.IsInf(float64(v), 0) {
			dst[i] = 0
		} else {
			dst[i] = v
		}
	}
}

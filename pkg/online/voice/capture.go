package voice

import (
	"math"
	"sync"
)

// CaptureSource supplies live interleaved float32 PCM samples in [-1, 1] from a microphone,
// audio loopback, or synthetic test generator without requiring cgo.
//
// Read fills dst with up to len(dst)/Channels() interleaved frames and returns the number of
// frames read. When no frames are currently ready, Read returns (0, nil) without blocking.
type CaptureSource interface {
	SampleRate() int
	Channels() int
	Read(dst []float32) (int, error)
}

// BufferCapture is a concurrency-safe fixed-capacity ring buffer implementing CaptureSource.
// Platform microphone callbacks (such as nsgo/microphone.Capture) can push samples with Write
// or WriteInt16 from another goroutine while Client.StepCapture reads frames with zero
// steady-state heap allocations.
type BufferCapture struct {
	mu         sync.Mutex
	sampleRate int
	channels   int
	capFrames  int
	buf        []float32
	head       int
	count      int
	dropped    uint64
}

// NewBufferCapture creates a BufferCapture at sampleRate and channels (1 or 2) holding up to
// capacityFrames frames. Zero or negative arguments fall back to DefaultSampleRate (16000),
// 1 channel, and 0.5 seconds of capacity.
func NewBufferCapture(sampleRate, channels, capacityFrames int) *BufferCapture {
	if sampleRate <= 0 {
		sampleRate = DefaultSampleRate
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
	if capacityFrames < 64 {
		capacityFrames = 64
	}
	return &BufferCapture{
		sampleRate: sampleRate,
		channels:   channels,
		capFrames:  capacityFrames,
		buf:        make([]float32, capacityFrames*channels),
	}
}

// SampleRate returns the capture sample rate in hertz.
func (b *BufferCapture) SampleRate() int {
	if b == nil {
		return 0
	}
	return b.sampleRate
}

// Channels returns the capture channel count (1 or 2).
func (b *BufferCapture) Channels() int {
	if b == nil {
		return 0
	}
	return b.channels
}

// CapacityFrames returns the maximum number of frames the buffer can hold.
func (b *BufferCapture) CapacityFrames() int {
	if b == nil {
		return 0
	}
	return b.capFrames
}

// BufferedFrames returns the number of frames currently queued for reading.
func (b *BufferCapture) BufferedFrames() int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	n := b.count
	b.mu.Unlock()
	return n
}

// DroppedFrames returns the total number of frames dropped because Write or WriteInt16
// exceeded available ring capacity.
func (b *BufferCapture) DroppedFrames() uint64 {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	d := b.dropped
	b.mu.Unlock()
	return d
}

// Reset discards all buffered samples without releasing the ring buffer's memory.
func (b *BufferCapture) Reset() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.head = 0
	b.count = 0
	b.mu.Unlock()
}

// Write pushes interleaved float32 samples into the ring buffer, returning the number of
// frames accepted. Non-finite samples are sanitized to 0; excess frames past ring capacity
// are dropped and counted in DroppedFrames.
func (b *BufferCapture) Write(samples []float32) int {
	if b == nil || b.channels <= 0 || len(samples) < b.channels {
		return 0
	}
	frames := len(samples) / b.channels
	b.mu.Lock()
	defer b.mu.Unlock()
	avail := b.capFrames - b.count
	n := min(frames, avail)
	if n < frames {
		b.dropped += uint64(frames - n)
	}
	if n == 0 {
		return 0
	}
	ch := b.channels
	tail := (b.head + b.count) % b.capFrames
	first := min(n, b.capFrames-tail)
	copySanitized32(b.buf[tail*ch:(tail+first)*ch], samples[:first*ch])
	if rem := n - first; rem > 0 {
		copySanitized32(b.buf[:rem*ch], samples[first*ch:(first+rem)*ch])
	}
	b.count += n
	return n
}

// WriteInt16 converts interleaved signed 16-bit PCM samples to float32 in [-1, 1] and pushes
// them into the ring buffer with zero heap allocations, returning the number of frames accepted.
// This pairs directly with nsgo/microphone.Capture callbacks.
func (b *BufferCapture) WriteInt16(samples []int16) int {
	if b == nil || b.channels <= 0 || len(samples) < b.channels {
		return 0
	}
	frames := len(samples) / b.channels
	b.mu.Lock()
	defer b.mu.Unlock()
	avail := b.capFrames - b.count
	n := min(frames, avail)
	if n < frames {
		b.dropped += uint64(frames - n)
	}
	if n == 0 {
		return 0
	}
	ch := b.channels
	tail := (b.head + b.count) % b.capFrames
	first := min(n, b.capFrames-tail)
	const invScale = 1.0 / 32768.0
	dst1 := b.buf[tail*ch : (tail+first)*ch]
	for i := range dst1 {
		dst1[i] = float32(samples[i]) * invScale
	}
	if rem := n - first; rem > 0 {
		dst2 := b.buf[:rem*ch]
		src2 := samples[first*ch : (first+rem)*ch]
		for i := range dst2 {
			dst2[i] = float32(src2[i]) * invScale
		}
	}
	b.count += n
	return n
}

// Read pulls up to len(dst)/Channels() interleaved frames into dst without blocking or
// allocating, returning the number of frames read.
func (b *BufferCapture) Read(dst []float32) (int, error) {
	if b == nil || b.channels <= 0 || len(dst) < b.channels {
		return 0, nil
	}
	want := len(dst) / b.channels
	b.mu.Lock()
	defer b.mu.Unlock()
	n := min(want, b.count)
	if n == 0 {
		return 0, nil
	}
	ch := b.channels
	first := min(n, b.capFrames-b.head)
	copy(dst[:first*ch], b.buf[b.head*ch:(b.head+first)*ch])
	if rem := n - first; rem > 0 {
		copy(dst[first*ch:(first+rem)*ch], b.buf[:rem*ch])
	}
	b.head = (b.head + n) % b.capFrames
	b.count -= n
	return n, nil
}

// FuncCapture adapts a plain function into a CaptureSource for procedural audio or tests.
type FuncCapture struct {
	Rate     int
	Ch       int
	ReadFunc func(dst []float32) (int, error)
}

// SampleRate returns f.Rate (defaulting to DefaultSampleRate when <= 0).
func (f FuncCapture) SampleRate() int {
	if f.Rate <= 0 {
		return DefaultSampleRate
	}
	return f.Rate
}

// Channels returns f.Ch (defaulting to 1 when <= 0, clamped to 2).
func (f FuncCapture) Channels() int {
	if f.Ch <= 0 {
		return 1
	}
	if f.Ch > 2 {
		return 2
	}
	return f.Ch
}

// Read delegates to f.ReadFunc, or returns (0, nil) when f.ReadFunc is nil.
func (f FuncCapture) Read(dst []float32) (int, error) {
	if f.ReadFunc == nil {
		return 0, nil
	}
	return f.ReadFunc(dst)
}

func copySanitized32(dst, src []float32) {
	for i, v := range src {
		if v != v || math.IsInf(float64(v), 0) {
			dst[i] = 0
		} else {
			dst[i] = v
		}
	}
}

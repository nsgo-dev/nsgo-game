package sound

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/oggvorbis"
	"github.com/nsgo-dev/nsgo/audio/sequence"
)

const (
	// rtStreamRingSeconds is roughly how much decoded audio a streamed voice buffers ahead of the audio thread; the ring rounds it up to a power of two frames.
	rtStreamRingSeconds = 0.5
	// rtStreamChunkFrames is how many frames the decoding goroutine adds to the ring at a time.
	rtStreamChunkFrames = 2048
)

// oggSource is an in-memory Ogg Vorbis file a software voice streams: each voice decodes it afresh from the compressed bytes, so a track holds its file and a small ring of PCM rather than all of it decoded.
type oggSource struct {
	data       []byte
	sampleRate int
	channels   int
}

// newOggSource checks that data opens as Ogg Vorbis and records its format.
func newOggSource(data []byte) (*oggSource, error) {
	rd, err := oggvorbis.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("sound: decode Ogg Vorbis: %w", err)
	}
	return &oggSource{data: data, sampleRate: rd.SampleRate(), channels: rd.Channels()}, nil
}

func (s *oggSource) open() (*oggvorbis.Reader, error) {
	return oggvorbis.NewReader(bytes.NewReader(s.data))
}

// rtStream is one software voice's decoded audio: a goroutine decodes the source into a single-producer, single-consumer ring of mono or stereo frames that the audio thread reads without locks. It loops back to loopStart at loopEnd, or at the end of the source when loopEnd is 0, when loop is set.
type rtStream struct {
	src        *oggSource
	sampleRate int
	channels   int // the ring's channels: the source's, folded to stereo above two
	loop       bool
	loopStart  int64
	loopEnd    int64

	ring []float32
	mask uint64 // ring frames - 1

	// write and read count frames ever written and read; the producer only advances write and the audio thread only read.
	write atomic.Uint64
	read  atomic.Uint64
	// eof is set after the last frame is written; err, written before eof, is why decoding stopped early, nil at the clean end.
	eof    atomic.Bool
	err    error
	closed atomic.Bool
	done   chan struct{}

	// Producer-only decoding state; pass counts the frames of the current pass through the source, so a loop over a source with none ends instead of spinning, and at is the source frame rd reads next.
	rd          *oggvorbis.Reader
	audioTrack  sequence.Reader // when non-nil, streams pre-resampled frames (StreamTrack or MultiStemStream)
	chunkFrames uint64
	scratch     []float32
	folded      []float32
	pass        uint64
	at          int64

	// frac is the audio thread's position between the ring's read frame and the next.
	frac float64
}

// newRTStream opens src for a streamed voice; a loopEnd not after loopStart loops at the source's end.
func newRTStream(src *oggSource, loop bool, loopStart, loopEnd int) (*rtStream, error) {
	rd, err := src.open()
	if err != nil {
		return nil, err
	}
	frames := uint64(1)
	for frames < uint64(float64(src.sampleRate)*rtStreamRingSeconds) || frames < 2*rtStreamChunkFrames {
		frames <<= 1
	}
	ch := min(src.channels, 2)
	loopStart = max(loopStart, 0)
	if loopEnd <= loopStart {
		loopEnd = 0
	}
	s := &rtStream{
		src:         src,
		sampleRate:  src.sampleRate,
		channels:    ch,
		loop:        loop,
		loopStart:   int64(loopStart),
		loopEnd:     int64(loopEnd),
		ring:        make([]float32, int(frames)*ch),
		mask:        frames - 1,
		done:        make(chan struct{}),
		rd:          rd,
		chunkFrames: rtStreamChunkFrames,
		scratch:     make([]float32, rtStreamChunkFrames*src.channels),
	}
	if src.channels > 2 {
		s.folded = make([]float32, rtStreamChunkFrames*2)
	}
	return s, nil
}

// newRTStreamFromAudioStream wraps st (a WAV, FLAC, Ogg Opus, Ogg Vorbis, or MultiStemStream)
// in a bounded-memory StreamTrack (when not already a matching MultiStemStream) feeding a
// lock-free SPSC ring sized to ringBytes (clamped to [16 KiB, 64 KiB]).
func newRTStreamFromAudioStream(st AudioStream, outRate, outCh int, loop bool, loopStart, loopEnd int64, ringBytes int) (*rtStream, error) {
	if st == nil {
		return nil, &StreamError{Op: "stream", Err: ErrInvalidStream}
	}
	if ringBytes <= 0 {
		ringBytes = DefaultStreamRingBytes
	}
	ringBytes = min(max(ringBytes, MinStreamRingBytes), MaxStreamRingBytes)

	var reader sequence.Reader
	if ms, ok := st.(*MultiStemStream); ok && ms.SampleRate() == outRate && ms.Channels() == outCh {
		ms.SetLoop(loop, loopStart, loopEnd)
		reader = ms
	} else {
		tr, err := NewStreamTrack(st, StreamTrackOptions{
			OutputSampleRate: outRate,
			OutputChannels:   outCh,
			RingBytes:        ringBytes,
			Loop:             loop,
			LoopStart:        loopStart,
			LoopEnd:          loopEnd,
		})
		if err != nil {
			return nil, err
		}
		reader = tr
	}

	// Size the SPSC ring to a power of two within ringBytes (at least 1024 frames).
	bytesPerFrame := outCh * 4
	targetFrames := uint64(max(ringBytes/bytesPerFrame, 1024))
	frames := uint64(1024)
	for frames*2 <= targetFrames {
		frames <<= 1
	}
	chunk := min(uint64(512), frames/4)
	return &rtStream{
		sampleRate:  outRate,
		channels:    outCh,
		loop:        loop,
		loopStart:   max(loopStart, 0),
		loopEnd:     loopEnd,
		ring:        make([]float32, int(frames)*outCh),
		mask:        frames - 1,
		done:        make(chan struct{}),
		audioTrack:  reader,
		chunkFrames: chunk,
		scratch:     make([]float32, int(chunk)*outCh),
	}, nil
}

func (s *rtStream) capacity() uint64 { return s.mask + 1 }

// fill decodes into the ring until it holds at least frames frames or the source ends, and reports whether decoding is over.
func (s *rtStream) fill(frames uint64) bool {
	ch := uint64(s.channels)
	chunk := s.chunkFrames
	if chunk == 0 {
		chunk = rtStreamChunkFrames
	}
	for {
		if s.eof.Load() {
			return true
		}
		w := s.write.Load()
		buffered := w - s.read.Load()
		if buffered >= frames || s.capacity()-buffered < chunk {
			return false
		}
		if s.audioTrack != nil {
			gotFrames, err := s.audioTrack.ReadFrames(s.scratch)
			if gotFrames > 0 {
				samples := s.scratch[:uint64(gotFrames)*ch]
				at := (w & s.mask) * ch
				k := copy(s.ring[at:], samples)
				copy(s.ring, samples[k:])
				s.write.Store(w + uint64(gotFrames))
			}
			if errors.Is(err, io.EOF) {
				s.finish(nil)
				return true
			}
			if err != nil {
				s.finish(err)
				return true
			}
			continue
		}
		n, err := s.rd.Read(s.scratch)
		samples := s.scratch[:n]
		if s.src.channels > 2 {
			samples = s.folded[:oggvorbis.Stereo(s.folded, samples, s.src.channels)]
		}
		got := uint64(len(samples)) / ch
		// A loop end ends the pass there, as the end of the source would.
		if s.loop && s.loopEnd > 0 && s.at+int64(got) >= s.loopEnd {
			got = uint64(max(s.loopEnd-s.at, 0))
			samples = samples[:got*ch]
			err = io.EOF
		}
		// The chunk fits the free space, so it wraps around the ring's end at most once.
		at := (w & s.mask) * ch
		k := copy(s.ring[at:], samples)
		copy(s.ring, samples[k:])
		s.write.Store(w + got)
		s.pass += got
		s.at += int64(got)
		switch {
		case err == io.EOF && s.loop && s.pass > 0:
			if err := s.rewind(); err != nil {
				s.finish(err)
				return true
			}
		case err == io.EOF:
			s.finish(nil)
			return true
		case err != nil:
			s.finish(err)
			return true
		}
	}
}

// rewind reopens the source at loopStart for the next pass of a loop. A loopStart past the end loops the whole source.
func (s *rtStream) rewind() error {
	rd, err := s.src.open()
	if err != nil {
		return err
	}
	for skip := s.loopStart; skip > 0; {
		buf := s.scratch[:min(int64(len(s.scratch)/s.src.channels), skip)*int64(s.src.channels)]
		n, err := rd.Read(buf)
		skip -= int64(n / s.src.channels)
		if err == io.EOF {
			s.loopStart = 0
			if rd, err = s.src.open(); err != nil {
				return err
			}
			break
		}
		if err != nil {
			return err
		}
	}
	s.rd, s.pass, s.at = rd, 0, s.loopStart
	return nil
}

func (s *rtStream) finish(err error) {
	s.err = err
	s.eof.Store(true)
}

// run keeps the ring filled until the stream ends, it is closed, or its voice slot moves on to another voice. It polls rather than waking on the audio thread's reads, so the audio thread never touches a channel or lock.
func (s *rtStream) run(slot *rtVoiceSlot, gen uint64, onError func(error)) {
	defer func() {
		if s.audioTrack != nil {
			_ = s.audioTrack.Close()
		}
		close(s.done)
	}()
	chunk := s.chunkFrames
	if chunk == 0 {
		chunk = rtStreamChunkFrames
	}
	poll := time.Duration(float64(chunk) / float64(s.sampleRate) / 2 * float64(time.Second))
	if poll < time.Millisecond {
		poll = time.Millisecond
	}
	for {
		if s.closed.Load() || slot.doneGen.Load() >= gen {
			return
		}
		if s.fill(s.capacity()) {
			if s.err != nil && onError != nil {
				onError(s.err)
			}
			return
		}
		time.Sleep(poll)
	}
}

func (s *rtStream) close() {
	if s != nil {
		s.closed.Store(true)
	}
}

// resampleStream renders nFrames of a streamed voice into dst at the output rate, interpolating linearly between ring frames. It outputs silence without moving on when the ring runs dry before the source ends, and reports true once the source has ended and every frame was played.
func (rt *rtEngine) resampleStream(v *rtVoiceAudioState, dst []float32, nFrames int, rate float32) (finished bool) {
	s := v.oggStream
	if !(rate > 0) || math.IsInf(float64(rate), 0) {
		rate = 1
	}
	step := float64(s.sampleRate) / float64(rt.sampleRate) * float64(rate)
	if !(step > 0) || math.IsInf(step, 0) {
		step = 1
	}
	// eof first: once it is set, write is final.
	eof := s.eof.Load()
	write := s.write.Load()
	read := s.read.Load()
	srcCh, outCh := uint64(s.channels), rt.channels
	frac := float32(s.frac)
	f := 0
	for ; f < nFrames; f++ {
		avail := write - read
		if avail == 0 || (avail == 1 && !eof) {
			finished = avail == 0 && eof
			break
		}
		i0 := (read & s.mask) * srcCh
		i1 := i0
		if avail > 1 {
			i1 = ((read + 1) & s.mask) * srcCh
		}
		out := f * outCh
		switch {
		case srcCh == 1 && outCh == 2:
			x := s.ring[i0] + (s.ring[i1]-s.ring[i0])*frac
			dst[out], dst[out+1] = x, x
		case srcCh == 2 && outCh == 2:
			dst[out] = s.ring[i0] + (s.ring[i1]-s.ring[i0])*frac
			dst[out+1] = s.ring[i0+1] + (s.ring[i1+1]-s.ring[i0+1])*frac
		case srcCh == 1:
			dst[out] = s.ring[i0] + (s.ring[i1]-s.ring[i0])*frac
		default:
			m0 := 0.5 * (s.ring[i0] + s.ring[i0+1])
			m1 := 0.5 * (s.ring[i1] + s.ring[i1+1])
			dst[out] = m0 + (m1-m0)*frac
		}
		next := float64(frac) + step
		adv := uint64(next)
		frac = float32(next - float64(adv))
		read += min(adv, avail)
	}
	clear(dst[f*outCh : nFrames*outCh])
	s.read.Store(read)
	s.frac = float64(frac)
	return finished || (eof && read == write)
}

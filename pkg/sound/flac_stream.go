package sound

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/mewkiz/flac"
)

// FLACStream is a pure-Go streaming FLAC decoder implementing AudioStream.
// It decodes one FLAC audio frame at a time in bounded memory and supports
// sample-accurate SeekFrame when opened from an io.ReadSeeker.
type FLACStream struct {
	st         *flac.Stream
	closer     io.Closer
	seekable   bool
	sampleRate int
	channels   int
	bps        int
	scale      float32
	total      int64 // -1 if unknown
	curFrame   int64

	// buf[pos:] holds interleaved float32 samples decoded from the current FLAC frame.
	buf    []float32
	pos    int
	skip   int64 // leading frames to discard after a SeekFrame into the middle of a block
	eof    bool
	closed bool
}

var _ AudioStream = (*FLACStream)(nil)

// NewFLACStream opens a streaming FLAC decoder from r. When r implements
// io.ReadSeeker, SeekFrame is enabled using FLAC seek tables or frame indexing.
func NewFLACStream(r io.Reader) (*FLACStream, error) {
	if r == nil {
		return nil, &StreamError{Format: "flac", Op: "open", Err: ErrInvalidStream}
	}
	var (
		st       *flac.Stream
		err      error
		seekable bool
	)
	if rs, ok := r.(io.ReadSeeker); ok {
		st, err = flac.NewSeek(rs)
		seekable = true
	} else {
		st, err = flac.New(r)
	}
	if err != nil {
		return nil, flacWrapErr("open", err)
	}
	if st == nil || st.Info == nil {
		return nil, &StreamError{Format: "flac", Op: "open", Err: ErrInvalidStream}
	}
	sr := int(st.Info.SampleRate)
	ch := int(st.Info.NChannels)
	bps := int(st.Info.BitsPerSample)
	if sr <= 0 || ch <= 0 || ch > maxAudioChannels || bps < 4 || bps > 32 {
		return nil, &StreamError{
			Format: "flac",
			Op:     "open",
			Err:    fmt.Errorf("%w: sampleRate=%d channels=%d bps=%d", ErrUnsupportedFormat, sr, ch, bps),
		}
	}
	total := int64(-1)
	if st.Info.NSamples > 0 {
		total = int64(st.Info.NSamples)
	}
	scale := float32(1.0 / float64(uint64(1)<<(bps-1)))
	return &FLACStream{
		st:         st,
		closer:     closerOf(r),
		seekable:   seekable,
		sampleRate: sr,
		channels:   ch,
		bps:        bps,
		scale:      scale,
		total:      total,
	}, nil
}

// DecodeFLAC decodes an in-memory FLAC file into interleaved normalized PCM in [-1, 1].
func DecodeFLAC(data []byte) (PCM, error) {
	st, err := NewFLACStream(bytes.NewReader(data))
	if err != nil {
		return PCM{}, err
	}
	defer st.Close()
	return decodeStreamToPCM(st)
}

func flacWrapErr(op string, err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return &StreamError{Format: "flac", Op: op, Err: fmt.Errorf("%w: %v", ErrTruncatedStream, err)}
	}
	return &StreamError{Format: "flac", Op: op, Err: fmt.Errorf("%w: %v", ErrInvalidStream, err)}
}

// SampleRate returns the FLAC stream's sample rate in hertz.
func (s *FLACStream) SampleRate() int { return s.sampleRate }

// Channels returns the FLAC stream's channel count.
func (s *FLACStream) Channels() int { return s.channels }

// Frames returns the total number of frames in the stream, or -1 if unspecified in StreamInfo.
func (s *FLACStream) Frames() int64 { return s.total }

// ReadFrames decodes up to len(dst)/Channels() interleaved float32 frames into dst.
func (s *FLACStream) ReadFrames(dst []float32) (int, error) {
	if s.closed {
		return 0, io.EOF
	}
	ch := s.channels
	wantFrames := len(dst) / ch
	if wantFrames <= 0 {
		return 0, io.ErrShortBuffer
	}
	written := 0
	for written < wantFrames {
		if s.pos < len(s.buf) {
			availFrames := (len(s.buf) - s.pos) / ch
			take := min(wantFrames-written, availFrames)
			copy(dst[written*ch:(written+take)*ch], s.buf[s.pos:s.pos+take*ch])
			s.pos += take * ch
			written += take
			s.curFrame += int64(take)
			continue
		}
		if s.eof {
			if written > 0 {
				return written, io.EOF
			}
			return 0, io.EOF
		}
		if err := s.decodeNextFrame(); err != nil {
			if errors.Is(err, io.EOF) {
				s.eof = true
				if written > 0 {
					return written, io.EOF
				}
				return 0, io.EOF
			}
			return written, err
		}
	}
	return written, nil
}

func (s *FLACStream) decodeNextFrame() error {
	f, err := s.st.ParseNext()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return io.EOF
		}
		return flacWrapErr("read", err)
	}
	if f == nil || len(f.Subframes) < s.channels {
		return &StreamError{Format: "flac", Op: "read", Err: fmt.Errorf("%w: frame channel count mismatch", ErrInvalidStream)}
	}
	nFrames := int(f.BlockSize)
	if nFrames <= 0 {
		s.buf = s.buf[:0]
		s.pos = 0
		return nil
	}
	for c := range s.channels {
		if len(f.Subframes[c].Samples) < nFrames {
			return &StreamError{Format: "flac", Op: "read", Err: fmt.Errorf("%w: short subframe sample slice", ErrTruncatedStream)}
		}
	}
	need := nFrames * s.channels
	if cap(s.buf) < need {
		s.buf = make([]float32, need)
	} else {
		s.buf = s.buf[:need]
	}
	scale := s.scale
	ch := s.channels
	for c := range ch {
		samples := f.Subframes[c].Samples[:nFrames]
		for i, v := range samples {
			s.buf[i*ch+c] = clampSample32(float32(v) * scale)
		}
	}
	s.pos = 0
	if s.skip > 0 {
		drop := min(s.skip, int64(nFrames))
		s.pos = int(drop) * ch
		s.skip -= drop
	}
	return nil
}

// SeekFrame seeks to the exact 0-based frame position when opened from an io.ReadSeeker.
func (s *FLACStream) SeekFrame(frame int64) error {
	if s.closed {
		return &StreamError{Format: "flac", Op: "seek", Err: io.ErrClosedPipe}
	}
	if !s.seekable {
		return &StreamError{Format: "flac", Op: "seek", Err: ErrNotSeekable}
	}
	if frame < 0 || (s.total >= 0 && frame > s.total) {
		return &StreamError{Format: "flac", Op: "seek", Err: ErrSeekOutOfRange}
	}
	s.buf = s.buf[:0]
	s.pos = 0
	s.skip = 0
	if s.total >= 0 && frame == s.total {
		s.curFrame = s.total
		s.eof = true
		return nil
	}
	got, err := s.st.Seek(uint64(frame))
	if err != nil {
		if errors.Is(err, io.EOF) {
			return &StreamError{Format: "flac", Op: "seek", Err: ErrSeekOutOfRange}
		}
		return flacWrapErr("seek", err)
	}
	s.eof = false
	s.curFrame = frame
	if frame > int64(got) {
		s.skip = frame - int64(got)
	}
	return nil
}

// Close closes the FLACStream and any underlying io.Closer.
func (s *FLACStream) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	if s.closer != nil {
		return s.closer.Close()
	}
	return nil
}

func clampSample32(v float32) float32 {
	switch {
	case v != v:
		return 0
	case v > 1:
		return 1
	case v < -1:
		return -1
	default:
		return v
	}
}

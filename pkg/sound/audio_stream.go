package sound

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/nsgo-dev/nsgo/audio/sequence"
)

// Sentinel errors returned (wrapped in *StreamError) by streaming audio decoders.
var (
	// ErrInvalidStream reports a malformed container header, frame, or bitstream.
	ErrInvalidStream = errors.New("sound: invalid audio stream")
	// ErrTruncatedStream reports an audio stream that ended unexpectedly mid-header or mid-frame.
	ErrTruncatedStream = errors.New("sound: truncated audio stream")
	// ErrUnsupportedFormat reports a valid container using an unsupported codec, bit depth, or channel layout.
	ErrUnsupportedFormat = errors.New("sound: unsupported audio format")
	// ErrNotSeekable reports a SeekFrame call on a stream whose underlying source does not support seeking.
	ErrNotSeekable = errors.New("sound: audio stream is not seekable")
	// ErrSeekOutOfRange reports a SeekFrame target that is negative or beyond the stream's known length.
	ErrSeekOutOfRange = errors.New("sound: seek frame out of range")
)

// StreamError describes a failure opening, decoding, or seeking an AudioStream.
type StreamError struct {
	Format string
	Op     string
	Err    error
}

// Error returns a formatted description of the stream error.
func (e *StreamError) Error() string {
	if e == nil {
		return "sound: stream error"
	}
	if e.Format != "" && e.Op != "" {
		return fmt.Sprintf("sound: %s %s: %v", e.Format, e.Op, e.Err)
	}
	if e.Format != "" {
		return fmt.Sprintf("sound: %s: %v", e.Format, e.Err)
	}
	return fmt.Sprintf("sound: stream: %v", e.Err)
}

// Unwrap returns the underlying sentinel or I/O error for errors.Is / errors.As.
func (e *StreamError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// AudioStream is a pull-based streaming PCM decoder yielding interleaved float32
// samples in [-1, 1]. It is interoperable with nsgo/audio/sequence.Reader,
// OggStream, StreamTrack, MultiStemStream, and SoftwareMixer.
//
// Note: PCMStream is the live lock-free SPSC ring buffer for real-time voice or
// procedural audio input; AudioStream is the codec/file streaming reader interface.
type AudioStream interface {
	// SampleRate returns the decoded stream's sample rate in hertz.
	SampleRate() int
	// Channels returns the decoded stream's channel count.
	Channels() int
	// Frames returns the total number of frames in the stream, or -1 if unknown.
	Frames() int64
	// ReadFrames decodes up to len(dst)/Channels() interleaved float32 frames into dst,
	// returning the number of frames written. It may return n > 0 with io.EOF on the final read.
	ReadFrames(dst []float32) (int, error)
	// SeekFrame seeks to an exact 0-based frame position when the stream is seekable.
	SeekFrame(frame int64) error
	// Close releases decoder resources and closes any underlying io.Closer.
	Close() error
}

// Compile-time check that AudioStream satisfies nsgo/audio/sequence.Reader.
var _ sequence.Reader = (AudioStream)(nil)

func isWAV(data []byte) bool {
	return len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WAVE"
}

func isFLAC(data []byte) bool {
	if len(data) >= 4 && string(data[0:4]) == "fLaC" {
		return true
	}
	// FLAC files may carry a prepended ID3v2 tag.
	if len(data) >= 10 && string(data[0:3]) == "ID3" {
		size := int(data[6]&0x7f)<<21 | int(data[7]&0x7f)<<14 | int(data[8]&0x7f)<<7 | int(data[9]&0x7f)
		off := 10 + size
		if off+4 <= len(data) && string(data[off:off+4]) == "fLaC" {
			return true
		}
	}
	return false
}

// isOggOpus reports whether data begins with an Ogg BOS page carrying an OpusHead packet.
func isOggOpus(data []byte) bool {
	if !isOgg(data) || len(data) < 36 {
		return false
	}
	segs := int(data[26])
	off := 27 + segs
	if off+8 > len(data) {
		return false
	}
	return string(data[off:off+8]) == "OpusHead"
}

// isOggVorbis reports whether data begins with an Ogg page that is not Opus (assumed Vorbis).
func isOggVorbis(data []byte) bool {
	return isOgg(data) && !isOggOpus(data)
}

// OpenStream sniffs the container header of r and opens a streaming WAV, FLAC,
// Ogg Opus, or Ogg Vorbis AudioStream. If r implements io.ReadSeeker, the
// returned stream preserves seekability; otherwise the sniffed header bytes are
// replayed via an internal prefix reader.
func OpenStream(r io.Reader) (AudioStream, error) {
	if r == nil {
		return nil, &StreamError{Op: "open", Err: ErrInvalidStream}
	}
	var hdr [64]byte
	if rs, ok := r.(io.ReadSeeker); ok {
		start, err := rs.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, &StreamError{Op: "open", Err: err}
		}
		n, err := io.ReadFull(rs, hdr[:])
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, &StreamError{Op: "open", Err: err}
		}
		if _, err := rs.Seek(start, io.SeekStart); err != nil {
			return nil, &StreamError{Op: "open", Err: err}
		}
		return openStreamSniffed(hdr[:n], rs)
	}
	n, err := io.ReadFull(r, hdr[:])
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, &StreamError{Op: "open", Err: err}
	}
	prefixed := &prefixReadCloser{
		r: io.MultiReader(bytes.NewReader(hdr[:n]), r),
		c: closerOf(r),
	}
	return openStreamSniffed(hdr[:n], prefixed)
}

func openStreamSniffed(sniff []byte, r io.Reader) (AudioStream, error) {
	switch {
	case isWAV(sniff):
		return NewWAVStream(r)
	case isFLAC(sniff):
		return NewFLACStream(r)
	case isOggOpus(sniff):
		return NewOpusStream(r)
	case isOgg(sniff):
		return NewOggStream(r)
	default:
		return nil, &StreamError{Op: "open", Err: ErrUnsupportedFormat}
	}
}

type prefixReadCloser struct {
	r io.Reader
	c io.Closer
}

func (p *prefixReadCloser) Read(b []byte) (int, error) { return p.r.Read(b) }
func (p *prefixReadCloser) Close() error {
	if p.c != nil {
		return p.c.Close()
	}
	return nil
}

func closerOf(r io.Reader) io.Closer {
	if c, ok := r.(io.Closer); ok {
		return c
	}
	return nil
}

// DecodeAudio decodes an in-memory WAV (8/16/24/32-bit int or 32-bit float),
// FLAC, Ogg Opus, or Ogg Vorbis buffer into interleaved float64 PCM in [-1, 1].
func DecodeAudio(data []byte) (PCM, error) {
	st, err := OpenStream(bytes.NewReader(data))
	if err != nil {
		return PCM{}, err
	}
	defer st.Close()
	return decodeStreamToPCM(st)
}

func decodeStreamToPCM(st AudioStream) (PCM, error) {
	ch := st.Channels()
	sr := st.SampleRate()
	if ch <= 0 || sr <= 0 {
		return PCM{}, &StreamError{Op: "decode", Err: ErrInvalidStream}
	}
	const maxInitialPreallocSamples = 1 << 20
	var out []float64
	if frames := st.Frames(); frames > 0 {
		capSamples := min(frames*int64(ch), maxInitialPreallocSamples)
		if capSamples > 0 {
			out = make([]float64, 0, int(capSamples))
		}
	}
	buf := make([]float32, 4096*ch)
	for {
		n, err := st.ReadFrames(buf)
		for i := range n * ch {
			out = append(out, float64(buf[i]))
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return PCM{}, err
		}
	}
	return PCM{Samples: out, SampleRate: sr, Channels: ch}, nil
}

// decodeStreamToRTPCM decodes an AudioStream into an immutable float32 rtPCM buffer,
// folding channels > 2 down to stereo.
func decodeStreamToRTPCM(st AudioStream) (*rtPCM, error) {
	ch := st.Channels()
	sr := st.SampleRate()
	if ch <= 0 || sr <= 0 {
		return nil, &StreamError{Op: "decode", Err: ErrInvalidStream}
	}
	outCh := min(ch, 2)
	const maxInitialPreallocSamples = 1 << 20
	var out []float32
	if frames := st.Frames(); frames > 0 {
		capSamples := min(frames*int64(outCh), maxInitialPreallocSamples)
		if capSamples > 0 {
			out = make([]float32, 0, int(capSamples))
		}
	}
	buf := make([]float32, 4096*ch)
	folded := make([]float32, 4096*outCh)
	for {
		n, err := st.ReadFrames(buf)
		if n > 0 {
			samples := buf[:n*ch]
			if ch > 2 {
				foldChannels(folded[:n*outCh], samples, ch, outCh)
				out = append(out, folded[:n*outCh]...)
			} else {
				for _, v := range samples {
					out = append(out, sanitizeSample32(v))
				}
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	frames := len(out) / outCh
	if frames == 0 {
		return nil, &StreamError{Op: "decode", Err: ErrInvalidStream}
	}
	return &rtPCM{
		samples:    out,
		frames:     frames,
		sampleRate: sr,
		channels:   outCh,
	}, nil
}

// streamToWAV transcodes a decodable in-memory audio buffer (FLAC, Ogg Opus,
// Ogg Vorbis, or extended WAV) into a canonical 16-bit PCM WAV for platform
// players that do not natively decode the source format.
func streamToWAV(data []byte) ([]byte, error) {
	st, err := OpenStream(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer st.Close()
	ch := st.Channels()
	outCh := min(ch, 2)
	out := make([]byte, wavHeaderSize, wavHeaderSize+len(data)*4)
	buf := make([]float32, 4096*ch)
	folded := make([]float32, 4096*outCh)
	for {
		n, err := st.ReadFrames(buf)
		if n > 0 {
			samples := buf[:n*ch]
			if ch > 2 {
				foldChannels(folded[:n*outCh], samples, ch, outCh)
				samples = folded[:n*outCh]
			}
			for _, v := range samples {
				out = binary.LittleEndian.AppendUint16(out, uint16(floatToPCM16(float64(v))))
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if err := putWAVHeader(out, len(out)-wavHeaderSize, st.SampleRate(), outCh); err != nil {
		return nil, err
	}
	return out, nil
}

// foldChannels converts interleaved src (srcCh channels) into interleaved dst (dstCh channels, 1 or 2).
func foldChannels(dst, src []float32, srcCh, dstCh int) {
	if srcCh <= 0 || dstCh <= 0 {
		return
	}
	frames := min(len(src)/srcCh, len(dst)/dstCh)
	switch {
	case srcCh == dstCh:
		for i := range frames * dstCh {
			dst[i] = sanitizeSample32(src[i])
		}
	case srcCh == 1 && dstCh == 2:
		for f := range frames {
			v := sanitizeSample32(src[f])
			dst[f*2] = v
			dst[f*2+1] = v
		}
	case dstCh == 1:
		inv := float32(1) / float32(srcCh)
		for f := range frames {
			var sum float32
			base := f * srcCh
			for c := range srcCh {
				sum += sanitizeSample32(src[base+c])
			}
			dst[f] = sum * inv
		}
	default: // srcCh > 2, dstCh == 2
		for f := range frames {
			base := f * srcCh
			dst[f*2] = sanitizeSample32(src[base])
			dst[f*2+1] = sanitizeSample32(src[base+1])
		}
	}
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

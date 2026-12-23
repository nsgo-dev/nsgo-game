package sound

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

const wavStreamRawBufBytes = 4096

// WAVStream is a bounded-memory streaming RIFF/WAVE decoder supporting
// 8/16/24/32-bit integer PCM and 32-bit IEEE float (including WAVE_FORMAT_EXTENSIBLE).
type WAVStream struct {
	r              io.Reader
	rs             io.ReadSeeker
	closer         io.Closer
	sampleRate     int
	channels       int
	bitsPerSample  int
	bytesPerSample int
	frameBytes     int
	isFloat        bool
	dataOffset     int64
	totalFrames    int64
	curFrame       int64
	rawBuf         []byte
	closed         bool
}

var _ AudioStream = (*WAVStream)(nil)

// NewWAVStream parses the RIFF/WAVE header and chunks from r and returns a
// streaming WAVStream positioned at frame 0. Only the header is read; PCM
// frames are decoded on demand in bounded memory.
func NewWAVStream(r io.Reader) (*WAVStream, error) {
	if r == nil {
		return nil, &StreamError{Format: "wav", Op: "open", Err: ErrInvalidStream}
	}
	var riff [12]byte
	if _, err := io.ReadFull(r, riff[:]); err != nil {
		return nil, wavWrapReadErr("open", err)
	}
	if string(riff[0:4]) != "RIFF" || string(riff[8:12]) != "WAVE" {
		return nil, &StreamError{Format: "wav", Op: "open", Err: fmt.Errorf("%w: invalid RIFF/WAVE header", ErrInvalidStream)}
	}

	rs, isSeeker := r.(io.ReadSeeker)
	var (
		hasFmt        bool
		isFloat       bool
		channels      int
		sampleRate    int
		bitsPerSample int
		dataSize      int64
		dataOffset    int64
		pos           int64 = 12
	)

	var hdr [8]byte
	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, wavWrapReadErr("open", err)
		}
		pos += 8
		id := string(hdr[0:4])
		size := int64(binary.LittleEndian.Uint32(hdr[4:8]))

		switch id {
		case "fmt ":
			if size < 16 || size > 1<<20 {
				return nil, &StreamError{Format: "wav", Op: "open", Err: fmt.Errorf("%w: invalid fmt chunk size %d", ErrInvalidStream, size)}
			}
			chunk := make([]byte, size)
			if _, err := io.ReadFull(r, chunk); err != nil {
				return nil, wavWrapReadErr("open", err)
			}
			pos += size
			var err error
			sampleRate, channels, bitsPerSample, isFloat, err = parseWAVFmtChunk(chunk)
			if err != nil {
				return nil, err
			}
			hasFmt = true
			if size&1 == 1 {
				if err := discardWAVBytes(r, rs, isSeeker, 1); err != nil && !errors.Is(err, io.EOF) {
					return nil, wavWrapReadErr("open", err)
				}
				pos++
			}
		case "data":
			if !hasFmt {
				return nil, &StreamError{Format: "wav", Op: "open", Err: fmt.Errorf("%w: data chunk before fmt chunk", ErrInvalidStream)}
			}
			dataSize = size
			if isSeeker {
				cur, err := rs.Seek(0, io.SeekCurrent)
				if err != nil {
					return nil, &StreamError{Format: "wav", Op: "open", Err: err}
				}
				dataOffset = cur
				// Verify that the file is not truncated relative to declared data size when seekable.
				end, err := rs.Seek(0, io.SeekEnd)
				if err == nil && end-dataOffset < dataSize {
					return nil, &StreamError{Format: "wav", Op: "open", Err: fmt.Errorf("%w: data chunk exceeds stream length", ErrTruncatedStream)}
				}
				if _, err := rs.Seek(dataOffset, io.SeekStart); err != nil {
					return nil, &StreamError{Format: "wav", Op: "open", Err: err}
				}
			} else {
				dataOffset = pos
			}
			bytesPerSample := bitsPerSample / 8
			frameBytes := channels * bytesPerSample
			if frameBytes <= 0 || dataSize%int64(frameBytes) != 0 {
				return nil, &StreamError{Format: "wav", Op: "open", Err: fmt.Errorf("%w: data length %d not aligned to frame size %d", ErrInvalidStream, dataSize, frameBytes)}
			}
			rawCap := max(wavStreamRawBufBytes/frameBytes*frameBytes, frameBytes)
			return &WAVStream{
				r:              r,
				rs:             rs,
				closer:         closerOf(r),
				sampleRate:     sampleRate,
				channels:       channels,
				bitsPerSample:  bitsPerSample,
				bytesPerSample: bytesPerSample,
				frameBytes:     frameBytes,
				isFloat:        isFloat,
				dataOffset:     dataOffset,
				totalFrames:    dataSize / int64(frameBytes),
				rawBuf:         make([]byte, rawCap),
			}, nil
		default:
			skip := size + (size & 1)
			if err := discardWAVBytes(r, rs, isSeeker, skip); err != nil {
				return nil, wavWrapReadErr("open", err)
			}
			pos += skip
		}
	}

	if !hasFmt {
		return nil, &StreamError{Format: "wav", Op: "open", Err: fmt.Errorf("%w: missing fmt chunk", ErrInvalidStream)}
	}
	return nil, &StreamError{Format: "wav", Op: "open", Err: fmt.Errorf("%w: missing data chunk", ErrInvalidStream)}
}

func parseWAVFmtChunk(chunk []byte) (sampleRate, channels, bitsPerSample int, isFloat bool, err error) {
	if len(chunk) < 16 {
		return 0, 0, 0, false, &StreamError{Format: "wav", Op: "open", Err: fmt.Errorf("%w: fmt chunk too short", ErrInvalidStream)}
	}
	format := binary.LittleEndian.Uint16(chunk[0:2])
	channels = int(binary.LittleEndian.Uint16(chunk[2:4]))
	sampleRate = int(binary.LittleEndian.Uint32(chunk[4:8]))
	bitsPerSample = int(binary.LittleEndian.Uint16(chunk[14:16]))
	if format == 0xFFFE {
		if len(chunk) < 40 {
			return 0, 0, 0, false, &StreamError{Format: "wav", Op: "open", Err: fmt.Errorf("%w: extensible fmt chunk too short", ErrInvalidStream)}
		}
		var sub [16]byte
		copy(sub[:], chunk[24:40])
		switch sub {
		case rtWaveSubformatPCM:
			format = 1
		case rtWaveSubformatFloat:
			format = 3
		}
	}
	switch format {
	case 1:
		if bitsPerSample != 8 && bitsPerSample != 16 && bitsPerSample != 24 && bitsPerSample != 32 {
			return 0, 0, 0, false, &StreamError{Format: "wav", Op: "open", Err: fmt.Errorf("%w: PCM bit depth %d", ErrUnsupportedFormat, bitsPerSample)}
		}
		isFloat = false
	case 3:
		if bitsPerSample != 32 {
			return 0, 0, 0, false, &StreamError{Format: "wav", Op: "open", Err: fmt.Errorf("%w: IEEE float bit depth %d", ErrUnsupportedFormat, bitsPerSample)}
		}
		isFloat = true
	default:
		return 0, 0, 0, false, &StreamError{Format: "wav", Op: "open", Err: fmt.Errorf("%w: format tag %d", ErrUnsupportedFormat, format)}
	}
	if channels <= 0 || channels > maxAudioChannels || sampleRate <= 0 {
		return 0, 0, 0, false, &StreamError{Format: "wav", Op: "open", Err: fmt.Errorf("%w: invalid channels (%d) or sample rate (%d)", ErrInvalidStream, channels, sampleRate)}
	}
	return sampleRate, channels, bitsPerSample, isFloat, nil
}

func discardWAVBytes(r io.Reader, rs io.ReadSeeker, isSeeker bool, n int64) error {
	if n <= 0 {
		return nil
	}
	if isSeeker {
		_, err := rs.Seek(n, io.SeekCurrent)
		return err
	}
	_, err := io.CopyN(io.Discard, r, n)
	return err
}

func wavWrapReadErr(op string, err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return &StreamError{Format: "wav", Op: op, Err: fmt.Errorf("%w: %v", ErrTruncatedStream, err)}
	}
	return &StreamError{Format: "wav", Op: op, Err: err}
}

// SampleRate returns the WAV stream's sample rate in hertz.
func (s *WAVStream) SampleRate() int { return s.sampleRate }

// Channels returns the WAV stream's channel count.
func (s *WAVStream) Channels() int { return s.channels }

// Frames returns the total number of audio frames in the WAV stream.
func (s *WAVStream) Frames() int64 { return s.totalFrames }

// BitsPerSample returns the source WAV bit depth (8, 16, 24, or 32).
func (s *WAVStream) BitsPerSample() int { return s.bitsPerSample }

// ReadFrames decodes up to len(dst)/Channels() interleaved float32 frames into dst
// without heap allocations in steady state.
func (s *WAVStream) ReadFrames(dst []float32) (int, error) {
	if s.closed {
		return 0, io.EOF
	}
	wantFrames := len(dst) / s.channels
	if wantFrames <= 0 {
		return 0, io.ErrShortBuffer
	}
	rem := s.totalFrames - s.curFrame
	if rem <= 0 {
		return 0, io.EOF
	}
	if int64(wantFrames) > rem {
		wantFrames = int(rem)
	}

	written := 0
	maxChunkFrames := len(s.rawBuf) / s.frameBytes
	for written < wantFrames {
		chunkFrames := min(wantFrames-written, maxChunkFrames)
		raw := s.rawBuf[:chunkFrames*s.frameBytes]
		nBytes, err := io.ReadFull(s.r, raw)
		gotFrames := nBytes / s.frameBytes
		if gotFrames > 0 {
			decodeWAVSamplesFloat32(
				dst[written*s.channels:(written+gotFrames)*s.channels],
				raw[:gotFrames*s.frameBytes],
				s.bytesPerSample,
				s.isFloat,
			)
			written += gotFrames
			s.curFrame += int64(gotFrames)
		}
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				if s.curFrame < s.totalFrames {
					return written, &StreamError{Format: "wav", Op: "read", Err: ErrTruncatedStream}
				}
				return written, io.EOF
			}
			return written, &StreamError{Format: "wav", Op: "read", Err: err}
		}
	}
	if s.curFrame >= s.totalFrames {
		return written, io.EOF
	}
	return written, nil
}

// SeekFrame seeks to the exact 0-based frame position when the underlying source is an io.ReadSeeker.
func (s *WAVStream) SeekFrame(frame int64) error {
	if s.closed {
		return &StreamError{Format: "wav", Op: "seek", Err: io.ErrClosedPipe}
	}
	if s.rs == nil {
		return &StreamError{Format: "wav", Op: "seek", Err: ErrNotSeekable}
	}
	if frame < 0 || frame > s.totalFrames {
		return &StreamError{Format: "wav", Op: "seek", Err: ErrSeekOutOfRange}
	}
	if _, err := s.rs.Seek(s.dataOffset+frame*int64(s.frameBytes), io.SeekStart); err != nil {
		return &StreamError{Format: "wav", Op: "seek", Err: err}
	}
	s.curFrame = frame
	return nil
}

// Close closes the WAVStream and any underlying io.Closer.
func (s *WAVStream) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	if s.closer != nil {
		return s.closer.Close()
	}
	return nil
}

func decodeWAVSamplesFloat32(dst []float32, raw []byte, bytesPerSample int, isFloat bool) {
	n := len(dst)
	switch bytesPerSample {
	case 1:
		for i := range n {
			dst[i] = float32(int(raw[i])-128) / 128.0
		}
	case 2:
		for i := range n {
			s := int16(binary.LittleEndian.Uint16(raw[i*2 : i*2+2]))
			dst[i] = float32(s) / 32768.0
		}
	case 3:
		for i := range n {
			o := i * 3
			v := int32(raw[o])<<8 | int32(raw[o+1])<<16 | int32(raw[o+2])<<24
			dst[i] = float32(v) / float32(1<<31)
		}
	case 4:
		if isFloat {
			for i := range n {
				bits := binary.LittleEndian.Uint32(raw[i*4 : i*4+4])
				dst[i] = sanitizeSample32(math.Float32frombits(bits))
			}
		} else {
			for i := range n {
				v := int32(binary.LittleEndian.Uint32(raw[i*4 : i*4+4]))
				dst[i] = float32(v) / float32(1<<31)
			}
		}
	}
}

func decodeWAVSamplesFloat64(dst []float64, raw []byte, bytesPerSample int, isFloat bool) {
	n := len(dst)
	switch bytesPerSample {
	case 1:
		for i := range n {
			dst[i] = float64(int(raw[i])-128) / 128.0
		}
	case 2:
		for i := range n {
			s := int16(binary.LittleEndian.Uint16(raw[i*2 : i*2+2]))
			dst[i] = float64(s) / 32768.0
		}
	case 3:
		for i := range n {
			o := i * 3
			v := int32(raw[o])<<8 | int32(raw[o+1])<<16 | int32(raw[o+2])<<24
			dst[i] = float64(v) / float64(1<<31)
		}
	case 4:
		if isFloat {
			for i := range n {
				bits := binary.LittleEndian.Uint32(raw[i*4 : i*4+4])
				f := float64(math.Float32frombits(bits))
				if math.IsNaN(f) || math.IsInf(f, 0) {
					f = 0
				}
				dst[i] = f
			}
		} else {
			for i := range n {
				v := int32(binary.LittleEndian.Uint32(raw[i*4 : i*4+4]))
				dst[i] = float64(v) / float64(1<<31)
			}
		}
	}
}

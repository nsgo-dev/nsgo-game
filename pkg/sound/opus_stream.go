package sound

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/thesyncim/gopus"
	"github.com/thesyncim/gopus/container/ogg"
)

const (
	opusDecodeSampleRate = 48000
	opusMaxFrameSamples  = 5760 // 120 ms at 48 kHz
	opusSeekPreroll      = 3840 // 80 ms preroll per RFC 7845 §4.5
)

type opusPacketDecoder interface {
	Decode(data []byte, pcm []float32) (int, error)
	Reset()
}

// OpusStream is a pure-Go streaming Ogg Opus decoder (RFC 6716 / RFC 7845)
// implementing AudioStream. It always decodes at 48000 Hz, applies OpusHead
// PreSkip and OutputGain, trims trailing EOS encoder padding via granule
// positions, and supports sample-accurate SeekFrame on io.ReadSeeker inputs.
type OpusStream struct {
	oggReader  *ogg.Reader
	dec        opusPacketDecoder
	closer     io.Closer
	seekable   bool
	channels   int
	preSkip    uint64
	outputGain float32
	total      int64 // -1 if unknown
	curFrame   int64

	packetBuf []byte
	pcmBuf    []float32
	pcmOff    int
	pcmEnd    int
	skip      int64  // samples to discard at start or after seek preroll
	decoded   uint64 // cumulative raw decoded 48 kHz samples since start/seek
	eof       bool
	closed    bool
}

var _ AudioStream = (*OpusStream)(nil)

// NewOpusStream opens a pure-Go streaming Ogg Opus decoder from r.
func NewOpusStream(r io.Reader) (*OpusStream, error) {
	if r == nil {
		return nil, &StreamError{Format: "opus", Op: "open", Err: ErrInvalidStream}
	}
	rs, seekable := r.(io.ReadSeeker)
	var totalFrames int64 = -1
	var startPos int64
	if seekable {
		var err error
		startPos, err = rs.Seek(0, io.SeekCurrent)
		if err != nil {
			seekable = false
		}
	}

	or, err := ogg.NewReader(r)
	if err != nil {
		return nil, opusWrapErr("open", err)
	}
	if or.Header == nil {
		return nil, &StreamError{Format: "opus", Op: "open", Err: ErrInvalidStream}
	}
	hdr := or.Header
	ch := int(hdr.Channels)
	if ch <= 0 || ch > maxAudioChannels {
		return nil, &StreamError{Format: "opus", Op: "open", Err: fmt.Errorf("%w: channels=%d", ErrUnsupportedFormat, ch)}
	}

	var dec opusPacketDecoder
	switch hdr.MappingFamily {
	case ogg.MappingFamilyRTP:
		if ch > 2 {
			return nil, &StreamError{Format: "opus", Op: "open", Err: fmt.Errorf("%w: RTP mapping with %d channels", ErrInvalidStream, ch)}
		}
		cfg := gopus.DefaultDecoderConfig(opusDecodeSampleRate, ch)
		dec, err = gopus.NewDecoder(cfg)
	case ogg.MappingFamilyVorbis:
		dec, err = gopus.NewMultistreamDecoder(
			opusDecodeSampleRate,
			ch,
			int(hdr.StreamCount),
			int(hdr.CoupledCount),
			hdr.ChannelMapping,
		)
	default:
		return nil, &StreamError{Format: "opus", Op: "open", Err: fmt.Errorf("%w: mapping family %d", ErrUnsupportedFormat, hdr.MappingFamily)}
	}
	if err != nil {
		return nil, opusWrapErr("open", err)
	}

	// Probe total frames from the final Ogg page granule when seekable, without reading the whole file.
	if seekable {
		if curOff, err := rs.Seek(0, io.SeekCurrent); err == nil {
			if lastGranule, ok := scanLastOggGranule(rs, startPos, or.Serial()); ok {
				if lastGranule > uint64(hdr.PreSkip) {
					totalFrames = int64(lastGranule - uint64(hdr.PreSkip))
				} else {
					totalFrames = 0
				}
			}
			_, _ = rs.Seek(curOff, io.SeekStart)
		}
	}

	gain := float32(1.0)
	if hdr.OutputGain != 0 {
		gain = float32(math.Pow(10.0, float64(hdr.OutputGain)/(256.0*20.0)))
	}

	return &OpusStream{
		oggReader:  or,
		dec:        dec,
		closer:     closerOf(r),
		seekable:   seekable,
		channels:   ch,
		preSkip:    uint64(hdr.PreSkip),
		outputGain: gain,
		total:      totalFrames,
		packetBuf:  make([]byte, 65536),
		pcmBuf:     make([]float32, opusMaxFrameSamples*ch),
		skip:       int64(hdr.PreSkip),
	}, nil
}

// DecodeOpus decodes an in-memory Ogg Opus file into interleaved normalized PCM at 48000 Hz.
func DecodeOpus(data []byte) (PCM, error) {
	st, err := NewOpusStream(bytes.NewReader(data))
	if err != nil {
		return PCM{}, err
	}
	defer st.Close()
	return decodeStreamToPCM(st)
}

func opusWrapErr(op string, err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return &StreamError{Format: "opus", Op: op, Err: fmt.Errorf("%w: %v", ErrTruncatedStream, err)}
	}
	return &StreamError{Format: "opus", Op: op, Err: fmt.Errorf("%w: %v", ErrInvalidStream, err)}
}

// scanLastOggGranule scans at most the trailing 64 KiB of rs for the last Ogg
// page belonging to serial with a valid granule position.
func scanLastOggGranule(rs io.ReadSeeker, startPos int64, serial uint32) (uint64, bool) {
	endPos, err := rs.Seek(0, io.SeekEnd)
	if err != nil || endPos <= startPos {
		return 0, false
	}
	window := min(endPos-startPos, 65536)
	if _, err := rs.Seek(endPos-window, io.SeekStart); err != nil {
		return 0, false
	}
	buf := make([]byte, window)
	if _, err := io.ReadFull(rs, buf); err != nil {
		return 0, false
	}
	var (
		found   bool
		granule uint64
	)
	for i := 0; i+27 <= len(buf); i++ {
		if buf[i] != 'O' || buf[i+1] != 'g' || buf[i+2] != 'g' || buf[i+3] != 'S' {
			continue
		}
		if buf[i+4] != 0 {
			continue
		}
		pgSerial := binary.LittleEndian.Uint32(buf[i+14 : i+18])
		if pgSerial != serial {
			continue
		}
		g := binary.LittleEndian.Uint64(buf[i+6 : i+14])
		if g != math.MaxUint64 {
			granule = g
			found = true
		}
	}
	return granule, found
}

// SampleRate returns 48000 (the canonical Opus decode sample rate).
func (s *OpusStream) SampleRate() int { return opusDecodeSampleRate }

// Channels returns the Opus stream's channel count.
func (s *OpusStream) Channels() int { return s.channels }

// Frames returns the total number of 48 kHz frames (after PreSkip trimming), or -1 if unknown.
func (s *OpusStream) Frames() int64 { return s.total }

// ReadFrames decodes up to len(dst)/Channels() interleaved float32 frames into dst.
func (s *OpusStream) ReadFrames(dst []float32) (int, error) {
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
		if s.pcmOff < s.pcmEnd {
			availFrames := (s.pcmEnd - s.pcmOff) / ch
			take := min(wantFrames-written, availFrames)
			copy(dst[written*ch:(written+take)*ch], s.pcmBuf[s.pcmOff:s.pcmOff+take*ch])
			s.pcmOff += take * ch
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
		if err := s.decodeNextPacket(); err != nil {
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

func (s *OpusStream) decodeNextPacket() error {
	n, granule, err := s.oggReader.ReadPacketInto(s.packetBuf)
	eofAfter := false
	if err != nil {
		if errors.Is(err, io.EOF) {
			if n == 0 {
				return io.EOF
			}
			eofAfter = true
		} else {
			return opusWrapErr("read", err)
		}
	}
	if n == 0 {
		if eofAfter {
			return io.EOF
		}
		return nil
	}
	samplesPerCh, err := s.dec.Decode(s.packetBuf[:n], s.pcmBuf)
	if err != nil {
		return opusWrapErr("decode", err)
	}
	if samplesPerCh <= 0 {
		if eofAfter {
			return io.EOF
		}
		return nil
	}

	ch := s.channels
	if s.outputGain != 1.0 {
		g := s.outputGain
		for i := range samplesPerCh * ch {
			s.pcmBuf[i] = clampSample32(s.pcmBuf[i] * g)
		}
	} else {
		for i := range samplesPerCh * ch {
			s.pcmBuf[i] = clampSample32(s.pcmBuf[i])
		}
	}

	startFrame := 0
	endFrame := samplesPerCh
	s.decoded += uint64(samplesPerCh)

	// Discard PreSkip or post-seek preroll samples.
	if s.skip > 0 {
		drop := int(min(s.skip, int64(endFrame-startFrame)))
		startFrame += drop
		s.skip -= int64(drop)
	}

	// Trim trailing encoder padding at EOS using the page's granule position.
	if (eofAfter || s.oggReader.EOF()) && granule > 0 && granule != math.MaxUint64 {
		// Compute how many samples this packet extends past granule.
		// After PreSkip, curFrame + (endFrame - startFrame) must not exceed granule - preSkip.
		var maxTotal int64
		if granule > s.preSkip {
			maxTotal = int64(granule - s.preSkip)
		}
		remAllowed := maxTotal - s.curFrame
		if remAllowed < 0 {
			remAllowed = 0
		}
		if int64(endFrame-startFrame) > remAllowed {
			endFrame = startFrame + int(remAllowed)
		}
		s.eof = true
	} else if eofAfter {
		s.eof = true
	}

	s.pcmOff = startFrame * ch
	s.pcmEnd = endFrame * ch
	return nil
}

// SeekFrame seeks to the exact 0-based 48 kHz frame position when opened from
// an io.ReadSeeker, using an 80 ms preroll per RFC 7845 §4.5 so Opus decoder
// state converges before the target sample.
func (s *OpusStream) SeekFrame(frame int64) error {
	if s.closed {
		return &StreamError{Format: "opus", Op: "seek", Err: io.ErrClosedPipe}
	}
	if !s.seekable {
		return &StreamError{Format: "opus", Op: "seek", Err: ErrNotSeekable}
	}
	if frame < 0 || (s.total >= 0 && frame > s.total) {
		return &StreamError{Format: "opus", Op: "seek", Err: ErrSeekOutOfRange}
	}
	s.pcmOff = 0
	s.pcmEnd = 0
	s.skip = 0
	if s.total >= 0 && frame == s.total {
		s.curFrame = s.total
		s.eof = true
		return nil
	}

	targetGranule := uint64(frame) + s.preSkip
	var seekGranule uint64
	if targetGranule > opusSeekPreroll {
		seekGranule = targetGranule - opusSeekPreroll
	}

	if err := s.oggReader.SeekGranule(seekGranule); err != nil {
		return opusWrapErr("seek", err)
	}
	s.dec.Reset()
	s.eof = false

	// Decode packets until we reach targetGranule, discarding preroll samples.
	// oggReader.GranulePos() after SeekGranule holds the granule of the page
	// preceding the pushed-back packet (or 0 at stream start).
	startGranule := s.oggReader.GranulePos()
	if targetGranule > startGranule {
		s.skip = int64(targetGranule - startGranule)
	} else {
		s.skip = 0
	}
	s.decoded = startGranule
	s.curFrame = frame
	return nil
}

// Close closes the OpusStream and any underlying io.Closer.
func (s *OpusStream) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	if s.closer != nil {
		return s.closer.Close()
	}
	return nil
}

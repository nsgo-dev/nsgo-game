// Package oggvorbis decodes Ogg Vorbis audio in pure Go: the Ogg container (RFC 3533), chained and multiplexed files, and the Vorbis I codec with both floor types and all three residue types. Reader decodes as it reads, holding about a page of compressed data and one packet of PCM, so a long track streams in bounded memory; DecodeAll decodes a whole file.
//
// Output is interleaved float32 samples in [-1, 1], in Vorbis channel order, trimmed at both ends by the stream's granule positions as libvorbisfile trims them. Malformed input returns an error rather than panicking.
package oggvorbis

import (
	"errors"
	"io"
	"math"
)

// maxHeldBytes bounds the compressed packets read ahead at the start of a stream to find its first granule position, which says how much of the start to trim.
const maxHeldBytes = 1 << 20

// ErrFormatChange reports a chained file whose next stream has another sample rate or channel count than the first.
var ErrFormatChange = errors.New("oggvorbis: chained stream changes sample rate or channel count")

// Reader decodes an Ogg Vorbis stream incrementally.
type Reader struct {
	packets *packetReader
	dec     decoder

	// buf[pos:] is decoded PCM not yet returned.
	buf []float32
	pos int
	// granule is the position after the last decoded frame, -1 while unknown.
	granule int64
	// holding says the stream's first granule position has not been looked for yet. Looking reads packets ahead into held, their bytes in heldData, until one carries a granule position; skip is then how many decoded frames to drop from the start, and heldErr the error that stopped the reading, returned once held is decoded.
	holding  bool
	held     []packet
	heldAt   int
	heldData []byte
	heldErr  error
	skip     int64
	err      error
}

// NewReader reads the three Vorbis headers from r and returns a Reader positioned at the first sample.
func NewReader(r io.Reader) (*Reader, error) {
	rd := &Reader{packets: newPacketReader(r)}
	first, err := rd.packets.next()
	if err != nil {
		return nil, headerErr(err)
	}
	if err := rd.readHeaders(&rd.dec, first); err != nil {
		return nil, err
	}
	rd.startLink()
	return rd, nil
}

func headerErr(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// readHeaders reads a stream's identification header, already in first, then its comment and setup headers into d.
func (rd *Reader) readHeaders(d *decoder, first packet) error {
	if err := d.readIdentification(first.data); err != nil {
		return err
	}
	comment, err := rd.packets.next()
	if err != nil {
		return headerErr(err)
	}
	if !isVorbisHeader(comment.data, headerComment) || comment.link {
		return errors.New("oggvorbis: missing comment header")
	}
	setup, err := rd.packets.next()
	if err != nil {
		return headerErr(err)
	}
	if setup.link {
		return errors.New("oggvorbis: missing setup header")
	}
	return d.readSetup(setup.data)
}

func (rd *Reader) startLink() {
	rd.granule, rd.holding, rd.skip = -1, true, 0
}

// SampleRate returns the stream's sample rate in hertz.
func (rd *Reader) SampleRate() int { return rd.dec.rate }

// Channels returns the stream's channel count, in Vorbis channel order: mono; left, right; left, center, right; front left, front right, rear left, rear right; then 5.0 to 7.1 as front left, center, front right, surrounds and rears, and LFE last.
func (rd *Reader) Channels() int { return rd.dec.channels }

// Read decodes into dst, as interleaved samples in [-1, 1], and returns how many samples it wrote, always whole frames. It returns io.EOF after the last frame, io.ErrUnexpectedEOF when the data ends inside a page, and io.ErrShortBuffer when dst cannot hold one frame.
func (rd *Reader) Read(dst []float32) (int, error) {
	ch := rd.dec.channels
	dst = dst[:len(dst)/ch*ch]
	if len(dst) == 0 {
		return 0, io.ErrShortBuffer
	}
	n := 0
	for n < len(dst) {
		if rd.pos < len(rd.buf) {
			k := copy(dst[n:], rd.buf[rd.pos:])
			rd.pos += k
			n += k
			continue
		}
		if rd.err != nil {
			if n > 0 {
				return n, nil
			}
			return 0, rd.err
		}
		rd.buf, rd.pos = rd.buf[:0], 0
		rd.decodeNext()
	}
	return n, nil
}

func (rd *Reader) decodeNext() {
	if rd.holding {
		rd.hold()
	}
	pk, held, err := rd.nextPacket()
	if err != nil {
		rd.err = err
		return
	}
	if pk.link {
		var d decoder
		if err := rd.readHeaders(&d, pk); err != nil {
			rd.err = err
			return
		}
		if d.rate != rd.dec.rate || d.channels != rd.dec.channels {
			rd.err = ErrFormatChange
			return
		}
		rd.dec = d
		rd.startLink()
		return
	}
	if pk.gap {
		rd.dec.reset()
		// A gap among the packets hold read ahead was counted there, so the start position it worked out still holds.
		if !held {
			rd.granule = -1
		}
	}
	frames, err := rd.dec.decode(pk.data)
	if err != nil {
		// libvorbis refuses such a packet before touching its state, so the next packet overlaps the last good one, and libvorbisfile goes on.
		return
	}
	rd.appendFrames(frames)
	if rd.skip > 0 {
		k := min(rd.skip, int64(frames))
		rd.pos += int(k) * rd.dec.channels
		rd.skip -= k
	}
	if rd.granule >= 0 {
		rd.granule += int64(frames)
	}
	if pk.granule >= 0 {
		if pk.eos && rd.granule > pk.granule {
			rd.trimEnd(rd.granule - pk.granule)
		}
		rd.granule = pk.granule
	}
}

// hold reads the packets up to the stream's first granule position ahead, keeping their compressed bytes, and works out from their block sizes how many frames decoding them yields. More frames than the granule position means the stream starts mid-packet, so the extra frames are trimmed from its start, or, on a stream whose first granule position is also its last, from its end, as libvorbisfile trims them.
func (rd *Reader) hold() {
	rd.holding = false
	rd.held, rd.heldAt, rd.heldData = rd.held[:0], 0, rd.heldData[:0]
	var ends []int
	var total int64
	prevN := 0
	for len(rd.heldData) <= maxHeldBytes {
		pk, err := rd.packets.next()
		if err != nil {
			rd.heldErr = err
			break
		}
		rd.heldData = append(rd.heldData, pk.data...)
		ends = append(ends, len(rd.heldData))
		rd.held = append(rd.held, pk)
		if pk.link {
			break
		}
		if pk.gap {
			prevN = 0
		}
		if n := rd.dec.blockSize(pk.data); n > 0 {
			if prevN > 0 {
				total += int64(prevN/4 + n/4)
			}
			prevN = n
		}
		if pk.granule < 0 {
			continue
		}
		switch {
		case total <= pk.granule:
			rd.granule = pk.granule - total
		case pk.eos:
			rd.granule = 0
		default:
			rd.skip = total - pk.granule
		}
		break
	}
	at := 0
	for i, end := range ends {
		rd.held[i].data = rd.heldData[at:end:end]
		at = end
	}
}

// nextPacket returns the next packet hold read ahead, reporting it as held, then the error that stopped the reading ahead, then the stream's next packet.
func (rd *Reader) nextPacket() (packet, bool, error) {
	if rd.heldAt < len(rd.held) {
		rd.heldAt++
		return rd.held[rd.heldAt-1], true, nil
	}
	if err := rd.heldErr; err != nil {
		rd.heldErr = nil
		return packet{}, false, err
	}
	pk, err := rd.packets.next()
	return pk, false, err
}

// appendFrames interleaves the decoder's last frames onto buf, clamped to [-1, 1] with NaN as silence.
func (rd *Reader) appendFrames(frames int) {
	ch := rd.dec.channels
	at := len(rd.buf)
	need := at + frames*ch
	if cap(rd.buf) < need {
		nb := make([]float32, at, max(need, 2*cap(rd.buf)))
		copy(nb, rd.buf)
		rd.buf = nb
	}
	rd.buf = rd.buf[:need]
	out := rd.buf[at:]
	for c := range ch {
		src := rd.dec.out[c][:frames]
		for i, v := range src {
			out[i*ch+c] = clampSample(v)
		}
	}
}

// trimEnd drops up to extra frames of the last packet's PCM that are still unread.
func (rd *Reader) trimEnd(extra int64) {
	ch := rd.dec.channels
	k := int(min(extra, int64(len(rd.buf)-rd.pos)/int64(ch)))
	rd.buf = rd.buf[:len(rd.buf)-k*ch]
}

func clampSample(v float32) float32 {
	switch {
	case v > 1:
		return 1
	case v < -1:
		return -1
	case v != v:
		return 0
	}
	return v
}

// DecodeAll decodes the whole Ogg Vorbis stream r and returns its interleaved samples, sample rate and channel count. When the data ends inside a page, as a cut download does, it returns the samples before the cut with io.ErrUnexpectedEOF.
func DecodeAll(r io.Reader) (samples []float32, sampleRate, channels int, err error) {
	rd, err := NewReader(r)
	if err != nil {
		return nil, 0, 0, err
	}
	chunk := make([]float32, 4096*rd.Channels())
	for {
		n, err := rd.Read(chunk)
		samples = append(samples, chunk[:n]...)
		switch {
		case err == io.EOF:
			return samples, rd.SampleRate(), rd.Channels(), nil
		case err == io.ErrUnexpectedEOF:
			return samples, rd.SampleRate(), rd.Channels(), err
		case err != nil:
			return nil, 0, 0, err
		}
	}
}

// IsOgg reports whether data starts with an Ogg page's capture pattern.
func IsOgg(data []byte) bool {
	return len(data) >= 4 && string(data[:4]) == "OggS"
}

// Stereo writes frames of src, interleaved with channels channels in Vorbis order, to dst as interleaved stereo, and returns the stereo sample count. Mono is copied to both sides; layouts of three to eight channels fold their center at -3 dB and surrounds and rears at -3 dB into their side, drop the LFE, and scale each side so a full-scale input cannot clip; wider layouts keep their first two channels.
func Stereo(dst, src []float32, channels int) int {
	frames := min(len(src)/channels, len(dst)/2)
	if channels == 1 {
		for i := range frames {
			dst[2*i], dst[2*i+1] = src[i], src[i]
		}
		return frames * 2
	}
	mix, ok := stereoMixes[channels]
	if !ok {
		for i := range frames {
			dst[2*i], dst[2*i+1] = src[i*channels], src[i*channels+1]
		}
		return frames * 2
	}
	for i := range frames {
		f := src[i*channels : (i+1)*channels]
		var l, r float32
		for c, v := range f {
			l += mix.left[c] * v
			r += mix.right[c] * v
		}
		dst[2*i], dst[2*i+1] = l, r
	}
	return frames * 2
}

type stereoMix struct{ left, right []float32 }

var stereoMixes = func() map[int]stereoMix {
	const h = float32(math.Sqrt2 / 2)
	// Each layout's channels as their weight into the left and right side before normalization.
	layouts := map[int][2][]float32{
		2: {{1, 0}, {0, 1}},
		3: {{1, h, 0}, {0, h, 1}},
		4: {{1, 0, h, 0}, {0, 1, 0, h}},
		5: {{1, h, 0, h, 0}, {0, h, 1, 0, h}},
		6: {{1, h, 0, h, 0, 0}, {0, h, 1, 0, h, 0}},
		7: {{1, h, 0, h, 0, h / 2, 0}, {0, h, 1, 0, h, h / 2, 0}},
		8: {{1, h, 0, h, 0, h, 0, 0}, {0, h, 1, 0, h, 0, h, 0}},
	}
	m := map[int]stereoMix{}
	for ch, w := range layouts {
		var sum float32
		for _, v := range w[0] {
			sum += v
		}
		mix := stereoMix{left: make([]float32, ch), right: make([]float32, ch)}
		for c := range ch {
			mix.left[c] = w[0][c] / sum
			mix.right[c] = w[1][c] / sum
		}
		m[ch] = mix
	}
	return m
}()

package oggvorbis

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
)

const (
	pageContinued = 1
	pageBOS       = 2
	pageEOS       = 4

	pageHeaderSize = 27
	maxPageSize    = pageHeaderSize + 255 + 255*255
	// maxPacketSize bounds a packet assembled across pages. Vorbis audio packets take a few kilobytes; a comment header carrying cover art can take megabytes.
	maxPacketSize = 16 << 20
)

var (
	capturePattern = []byte("OggS")
	crcTable       = makeCRCTable()
)

func makeCRCTable() *[256]uint32 {
	var t [256]uint32
	for i := range t {
		r := uint32(i) << 24
		for range 8 {
			if r&0x80000000 != 0 {
				r = r<<1 ^ 0x04c11db7
			} else {
				r <<= 1
			}
		}
		t[i] = r
	}
	return &t
}

func crcUpdate(crc uint32, data []byte) uint32 {
	for _, b := range data {
		crc = crc<<8 ^ crcTable[byte(crc>>24)^b]
	}
	return crc
}

// page is one Ogg page; its lacing and body point into the page reader's buffer and stay valid until the next page is read.
type page struct {
	flags   byte
	granule int64
	serial  uint32
	seq     uint32
	lacing  []byte
	body    []byte
}

// pageReader reads Ogg pages from a byte stream, skipping bytes that are not a page whose checksum matches, as libogg does to recover from damage.
type pageReader struct {
	src io.Reader
	buf []byte // buf[off:] is read and not yet parsed
	off int
	eof bool
	err error
	// empty counts reads in a row that returned nothing, so a reader that never makes progress ends the stream instead of spinning.
	empty int
}

// ensure makes at least n unparsed bytes available and reports false when the stream ends first.
func (pr *pageReader) ensure(n int) bool {
	for len(pr.buf)-pr.off < n {
		if pr.eof {
			return false
		}
		if pr.off > 0 {
			k := copy(pr.buf, pr.buf[pr.off:])
			pr.buf = pr.buf[:k]
			pr.off = 0
		}
		if cap(pr.buf) < max(n, 2*maxPageSize) {
			nb := make([]byte, len(pr.buf), max(n, 2*maxPageSize))
			copy(nb, pr.buf)
			pr.buf = nb
		}
		m, err := pr.src.Read(pr.buf[len(pr.buf):cap(pr.buf)])
		pr.buf = pr.buf[:len(pr.buf)+m]
		switch {
		case err == io.EOF:
			pr.eof = true
		case err != nil:
			pr.eof, pr.err = true, err
		case m == 0:
			pr.empty++
			if pr.empty >= 100 {
				pr.eof, pr.err = true, io.ErrNoProgress
			}
		default:
			pr.empty = 0
		}
	}
	return true
}

// next returns the next valid page, io.EOF at the clean end of the stream, or io.ErrUnexpectedEOF when it ends inside a page.
func (pr *pageReader) next() (page, error) {
	for {
		if !pr.ensure(pageHeaderSize) {
			return page{}, pr.endErr(len(pr.buf)-pr.off > 0 && bytes.HasPrefix(pr.buf[pr.off:], capturePattern[:min(4, len(pr.buf)-pr.off)]))
		}
		b := pr.buf[pr.off:]
		if !bytes.HasPrefix(b, capturePattern) {
			i := bytes.Index(b[1:], capturePattern)
			if i < 0 {
				// Keep the last three bytes, which may begin a capture pattern the next read completes.
				pr.off = len(pr.buf) - 3
				if !pr.ensure(4) {
					return page{}, pr.endErr(false)
				}
				continue
			}
			pr.off += i + 1
			continue
		}
		segments := int(b[26])
		if b[4] != 0 {
			pr.off++
			continue
		}
		if !pr.ensure(pageHeaderSize + segments) {
			if pr.skipToNextCapture() {
				continue
			}
			return page{}, pr.endErr(true)
		}
		b = pr.buf[pr.off:]
		lacing := b[pageHeaderSize : pageHeaderSize+segments]
		bodySize := 0
		for _, l := range lacing {
			bodySize += int(l)
		}
		total := pageHeaderSize + segments + bodySize
		if !pr.ensure(total) {
			if pr.skipToNextCapture() {
				continue
			}
			return page{}, pr.endErr(true)
		}
		b = pr.buf[pr.off : pr.off+total]
		var hdr [pageHeaderSize]byte
		copy(hdr[:], b)
		clear(hdr[22:26])
		crc := crcUpdate(crcUpdate(0, hdr[:]), b[pageHeaderSize:])
		if crc != binary.LittleEndian.Uint32(b[22:26]) {
			pr.off++
			continue
		}
		pr.off += total
		return page{
			flags:   b[5],
			granule: int64(binary.LittleEndian.Uint64(b[6:])),
			serial:  binary.LittleEndian.Uint32(b[14:]),
			seq:     binary.LittleEndian.Uint32(b[18:]),
			lacing:  b[pageHeaderSize : pageHeaderSize+segments],
			body:    b[pageHeaderSize+segments:],
		}, nil
	}
}

// skipToNextCapture moves past a capture pattern whose page runs past the end of the stream to the next capture pattern, and reports false when there is none: the stream then ends inside a page. It is only called once the stream has ended, when the buffer holds everything left.
func (pr *pageReader) skipToNextCapture() bool {
	i := bytes.Index(pr.buf[pr.off+1:], capturePattern)
	if i < 0 {
		return false
	}
	pr.off += i + 1
	return true
}

func (pr *pageReader) endErr(truncated bool) error {
	if pr.err != nil {
		return pr.err
	}
	if truncated {
		return io.ErrUnexpectedEOF
	}
	return io.EOF
}

// packet is one Vorbis packet of the stream being decoded.
type packet struct {
	data []byte
	// granule is the page's granule position on the last packet completed on a page, -1 on the others.
	granule int64
	// eos marks the last packet of a logical stream; link marks the first packet (the identification header) of a new one; gap marks a packet that follows lost data.
	eos, link, gap bool
}

// packetReader assembles the packets of one Vorbis logical stream at a time from Ogg pages, ignoring other multiplexed streams, and moves to the next Vorbis stream of a chained file after each one ends.
type packetReader struct {
	pages   pageReader
	serial  uint32
	active  bool // a Vorbis stream was chosen and has not ended
	started bool // any stream was chosen
	seq     uint32
	partial []byte
	// carry says partial holds the start of a packet the next page continues.
	carry bool
	gap   bool
	queue []packet
	// arena holds the data of the queued packets; it is reused once they are all returned, as the decoder keeps no packet past decoding it.
	arena []byte
	err   error
}

func newPacketReader(src io.Reader) *packetReader {
	return &packetReader{pages: pageReader{src: src}}
}

var errNoVorbis = errors.New("oggvorbis: no Vorbis stream in the Ogg data")

// next returns the next packet, io.EOF after the last stream ends, or the error that ended the data.
func (p *packetReader) next() (packet, error) {
	if len(p.queue) == 0 {
		p.queue = p.queue[:0]
		p.arena = p.arena[:0]
	}
	for len(p.queue) == 0 {
		if p.err != nil {
			return packet{}, p.err
		}
		pg, err := p.pages.next()
		if err != nil {
			if err == io.EOF && !p.started {
				err = errNoVorbis
			}
			p.err = err
			continue
		}
		p.addPage(pg)
	}
	pk := p.queue[0]
	p.queue[0] = packet{}
	p.queue = p.queue[1:]
	return pk, nil
}

func (p *packetReader) addPage(pg page) {
	link := false
	if !p.active {
		// Between streams only the beginning page of a Vorbis stream starts one; its single packet is the identification header.
		if pg.flags&pageBOS == 0 || !isVorbisHeader(firstPacket(pg), headerIdentification) {
			return
		}
		p.serial, p.active, p.started, link = pg.serial, true, true, true
		p.partial, p.carry, p.gap = p.partial[:0], false, false
	} else if pg.serial != p.serial {
		return
	} else if pg.seq != p.seq+1 {
		p.gap = true
		p.partial, p.carry = p.partial[:0], false
	}
	p.seq = pg.seq

	body := pg.body
	skipping := pg.flags&pageContinued != 0 && !p.carry
	if pg.flags&pageContinued == 0 && p.carry {
		p.gap = true
		p.partial, p.carry = p.partial[:0], false
	}
	start := len(p.queue)
	for _, l := range pg.lacing {
		seg := body[:l]
		body = body[l:]
		if skipping {
			if l < 255 {
				skipping = false
				p.gap = true
			}
			continue
		}
		if len(p.partial)+len(seg) > maxPacketSize {
			p.err = errors.New("oggvorbis: packet larger than 16 MiB")
			return
		}
		p.partial = append(p.partial, seg...)
		if l < 255 {
			at := len(p.arena)
			p.arena = append(p.arena, p.partial...)
			p.queue = append(p.queue, packet{data: p.arena[at:len(p.arena):len(p.arena)], granule: -1, link: link, gap: p.gap})
			link, p.gap = false, false
			p.partial = p.partial[:0]
		}
	}
	p.carry = len(p.partial) > 0
	if len(p.queue) > start {
		p.queue[len(p.queue)-1].granule = pg.granule
	}
	if pg.flags&pageEOS != 0 {
		if len(p.queue) > start {
			p.queue[len(p.queue)-1].eos = true
		}
		p.active = false
		p.partial, p.carry = p.partial[:0], false
	}
}

// firstPacket returns the bytes of a page's first packet when it starts on the page and ends on it.
func firstPacket(pg page) []byte {
	if pg.flags&pageContinued != 0 {
		return nil
	}
	n := 0
	for _, l := range pg.lacing {
		n += int(l)
		if l < 255 {
			return pg.body[:n]
		}
	}
	return nil
}

package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// PIZ decompression follows the OpenEXR reference (ImfPizCompressor, ImfHuf and ImfWav): a bitmap of the 16-bit values present, a Huffman-coded and run-length-coded stream of indices into that bitmap, and a 2D Haar wavelet per channel plane.

const (
	pizBitmapSize = 65536 >> 3

	hufEncBits = 16
	hufDecBits = 14
	hufEncSize = 1<<hufEncBits + 1
	hufDecSize = 1 << hufDecBits
	hufDecMask = hufDecSize - 1

	hufShortZeroRun    = 59
	hufLongZeroRun     = 63
	hufShortestLongRun = 2 + hufLongZeroRun - hufShortZeroRun
)

var errHuffman = errors.New("corrupt Huffman data")

type hufDec struct {
	len  uint8
	lit  uint32
	syms []uint32
}

// pizDecoder keeps the tables PIZ needs between chunks so a large image does not reallocate them per chunk.
type pizDecoder struct {
	lut   [65536]uint16
	hcode [hufEncSize]uint64
	hdec  [hufDecSize]hufDec
	tmp   []uint16
}

func (p *pizDecoder) decode(in, out []byte, chans []exrChannel, width, lines int) error {
	if len(in) < 4 {
		return errors.New("truncated bitmap range")
	}
	minNZ := int(binary.LittleEndian.Uint16(in[0:]))
	maxNZ := int(binary.LittleEndian.Uint16(in[2:]))
	in = in[4:]
	if maxNZ >= pizBitmapSize {
		return fmt.Errorf("bitmap end %d out of range", maxNZ)
	}
	var bitmap [pizBitmapSize]byte
	if minNZ <= maxNZ {
		n := maxNZ - minNZ + 1
		if n > len(in) {
			return errors.New("truncated bitmap")
		}
		copy(bitmap[minNZ:], in[:n])
		in = in[n:]
	}
	maxValue := p.reverseLUT(&bitmap)
	if len(in) < 4 {
		return errors.New("truncated Huffman length")
	}
	length := int64(int32(binary.LittleEndian.Uint32(in)))
	in = in[4:]
	if length < 0 || length > int64(len(in)) {
		return fmt.Errorf("huffman length %d exceeds the %d bytes left", length, len(in))
	}
	if len(out)%2 != 0 {
		return errors.New("odd chunk size")
	}
	n := len(out) / 2
	if cap(p.tmp) < n {
		p.tmp = make([]uint16, n)
	}
	tmp := p.tmp[:n]
	if err := p.hufUncompress(in[:length], tmp); err != nil {
		return err
	}
	start := 0
	for _, c := range chans {
		size := c.bytes() / 2
		for j := range size {
			wav2Decode(tmp[start+j:], width, size, lines, width*size, maxValue)
		}
		start += width * lines * size
	}
	for i, v := range tmp {
		tmp[i] = p.lut[v]
	}
	// Planes hold each channel's lines back to back; scanline layout interleaves channels per line.
	o := 0
	planeStart := 0
	for _, c := range chans {
		size := c.bytes() / 2
		rowLen := width * size
		for y := range lines {
			src := tmp[planeStart+y*rowLen : planeStart+(y+1)*rowLen]
			dst := out[(y*len(out)/lines)+o:]
			for i, v := range src {
				binary.LittleEndian.PutUint16(dst[i*2:], v)
			}
		}
		o += rowLen * 2
		planeStart += rowLen * lines
	}
	return nil
}

func (p *pizDecoder) reverseLUT(bitmap *[pizBitmapSize]byte) uint16 {
	k := 0
	for i := range 65536 {
		if i == 0 || bitmap[i>>3]&(1<<(i&7)) != 0 {
			p.lut[k] = uint16(i)
			k++
		}
	}
	n := k - 1
	for ; k < 65536; k++ {
		p.lut[k] = 0
	}
	return uint16(n)
}

func (p *pizDecoder) hufUncompress(in []byte, out []uint16) error {
	if len(in) == 0 {
		if len(out) != 0 {
			return errHuffman
		}
		return nil
	}
	if len(in) < 20 {
		return errHuffman
	}
	im := int(binary.LittleEndian.Uint32(in[0:]))
	iM := int(binary.LittleEndian.Uint32(in[4:]))
	nBits := int64(binary.LittleEndian.Uint32(in[12:]))
	if im < 0 || im >= hufEncSize || iM < 0 || iM >= hufEncSize || im > iM {
		return errHuffman
	}
	in = in[20:]
	if (nBits+7)/8 > int64(len(in)) {
		return errHuffman
	}
	clear(p.hcode[:])
	rest, err := hufUnpackEncTable(in, im, iM, &p.hcode)
	if err != nil {
		return err
	}
	if nBits > 8*int64(len(rest)) {
		return errHuffman
	}
	for i := range p.hdec {
		p.hdec[i] = hufDec{syms: p.hdec[i].syms[:0]}
	}
	if err := hufBuildDecTable(&p.hcode, im, iM, &p.hdec); err != nil {
		return err
	}
	return hufDecode(&p.hcode, &p.hdec, rest, int(nBits), iM, out)
}

func hufUnpackEncTable(in []byte, im, iM int, hcode *[hufEncSize]uint64) ([]byte, error) {
	var c uint64
	lc := 0
	pos := 0
	getBits := func(n int) (uint64, error) {
		for lc < n {
			if pos >= len(in) {
				return 0, errHuffman
			}
			c = c<<8 | uint64(in[pos])
			pos++
			lc += 8
		}
		lc -= n
		return (c >> lc) & (1<<n - 1), nil
	}
	for ; im <= iM; im++ {
		l, err := getBits(6)
		if err != nil {
			return nil, err
		}
		hcode[im] = l
		var zerun int
		switch {
		case l == hufLongZeroRun:
			v, err := getBits(8)
			if err != nil {
				return nil, err
			}
			zerun = int(v) + hufShortestLongRun
		case l >= hufShortZeroRun:
			zerun = int(l) - hufShortZeroRun + 2
		default:
			continue
		}
		if im+zerun > iM+1 {
			return nil, errHuffman
		}
		for range zerun {
			hcode[im] = 0
			im++
		}
		im--
	}
	hufCanonicalCodeTable(hcode)
	return in[pos:], nil
}

func hufCanonicalCodeTable(hcode *[hufEncSize]uint64) {
	var n [59]uint64
	for _, l := range hcode {
		n[l]++
	}
	var c uint64
	for i := 58; i > 0; i-- {
		nc := (c + n[i]) >> 1
		n[i] = c
		c = nc
	}
	for i, l := range hcode {
		if l > 0 {
			hcode[i] = l | n[l]<<6
			n[l]++
		}
	}
}

func hufBuildDecTable(hcode *[hufEncSize]uint64, im, iM int, hdec *[hufDecSize]hufDec) error {
	for ; im <= iM; im++ {
		c := hcode[im] >> 6
		l := int(hcode[im] & 63)
		if c>>l != 0 {
			return errHuffman
		}
		if l > hufDecBits {
			pl := &hdec[c>>(l-hufDecBits)]
			if pl.len != 0 {
				return errHuffman
			}
			pl.syms = append(pl.syms, uint32(im))
		} else if l > 0 {
			base := c << (hufDecBits - l)
			for i := range uint64(1) << (hufDecBits - l) {
				pl := &hdec[base+i]
				if pl.len != 0 || len(pl.syms) != 0 {
					return errHuffman
				}
				pl.len = uint8(l)
				pl.lit = uint32(im)
			}
		}
	}
	return nil
}

func hufDecode(hcode *[hufEncSize]uint64, hdec *[hufDecSize]hufDec, in []byte, nBits, rlc int, out []uint16) error {
	var c uint64
	lc := 0
	pos := 0
	o := 0
	end := (nBits + 7) / 8
	emit := func(sym int) error {
		if sym != rlc {
			if o >= len(out) {
				return errHuffman
			}
			out[o] = uint16(sym)
			o++
			return nil
		}
		if lc < 8 {
			if pos >= end {
				return errHuffman
			}
			c = c<<8 | uint64(in[pos])
			pos++
			lc += 8
		}
		lc -= 8
		run := int(c>>lc) & 0xff
		if o == 0 || run > len(out)-o {
			return errHuffman
		}
		s := out[o-1]
		for range run {
			out[o] = s
			o++
		}
		return nil
	}
	for pos < end {
		c = c<<8 | uint64(in[pos])
		pos++
		lc += 8
		for lc >= hufDecBits {
			pl := &hdec[(c>>(lc-hufDecBits))&hufDecMask]
			if pl.len != 0 {
				lc -= int(pl.len)
				if err := emit(int(pl.lit)); err != nil {
					return err
				}
				continue
			}
			if len(pl.syms) == 0 {
				return errHuffman
			}
			found := false
			for _, sym := range pl.syms {
				l := int(hcode[sym] & 63)
				for lc < l && pos < end {
					c = c<<8 | uint64(in[pos])
					pos++
					lc += 8
				}
				if lc >= l && hcode[sym]>>6 == (c>>(lc-l))&(1<<l-1) {
					lc -= l
					if err := emit(int(sym)); err != nil {
						return err
					}
					found = true
					break
				}
			}
			if !found {
				return errHuffman
			}
		}
	}
	i := (8 - nBits) & 7
	c >>= i
	lc -= i
	for lc > 0 {
		pl := &hdec[(c<<(hufDecBits-lc))&hufDecMask]
		if pl.len == 0 || int(pl.len) > lc {
			return errHuffman
		}
		lc -= int(pl.len)
		if err := emit(int(pl.lit)); err != nil {
			return err
		}
	}
	if o != len(out) {
		return fmt.Errorf("huffman stream decoded %d values, want %d", o, len(out))
	}
	return nil
}

func wdec14(l, h uint16) (uint16, uint16) {
	hi := int(int16(h))
	ai := int(int16(l)) + (hi & 1) + (hi >> 1)
	return uint16(int16(ai)), uint16(int16(ai - hi))
}

func wdec16(l, h uint16) (uint16, uint16) {
	m, d := int(l), int(h)
	bb := (m - (d >> 1)) & 0xffff
	aa := (d + bb - 0x8000) & 0xffff
	return uint16(aa), uint16(bb)
}

// wav2Decode inverts the OpenEXR 2D Haar wavelet in place over an nx by ny plane whose samples are ox apart along x and oy apart along y.
func wav2Decode(in []uint16, nx, ox, ny, oy int, mx uint16) {
	wdec := wdec16
	if mx < 1<<14 {
		wdec = wdec14
	}
	n := min(nx, ny)
	p := 1
	for p <= n {
		p <<= 1
	}
	p >>= 1
	p2 := p
	p >>= 1
	for p >= 1 {
		py := 0
		ey := oy * (ny - p2)
		oy1, oy2 := oy*p, oy*p2
		ox1, ox2 := ox*p, ox*p2
		for ; py <= ey; py += oy2 {
			px := py
			ex := py + ox*(nx-p2)
			for ; px <= ex; px += ox2 {
				p01 := px + ox1
				p10 := px + oy1
				p11 := p10 + ox1
				i00, i10 := wdec(in[px], in[p10])
				i01, i11 := wdec(in[p01], in[p11])
				in[px], in[p01] = wdec(i00, i01)
				in[p10], in[p11] = wdec(i10, i11)
			}
			if nx&p != 0 {
				p10 := px + oy1
				in[px], in[p10] = wdec(in[px], in[p10])
			}
		}
		if ny&p != 0 {
			px := py
			ex := py + ox*(nx-p2)
			for ; px <= ex; px += ox2 {
				p01 := px + ox1
				in[px], in[p01] = wdec(in[px], in[p01])
			}
		}
		p2 = p
		p >>= 1
	}
}

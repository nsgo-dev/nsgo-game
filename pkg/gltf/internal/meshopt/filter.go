package meshopt

import (
	"encoding/binary"
	"math"
)

// Filters reconstruct values in place after the attribute codec, following meshoptimizer's scalar decoders. Explicit float32 conversions keep each product rounded on its own so that no platform fuses it into a multiply-add.

// roundSigned is int(v + (ref >= 0 ? 0.5 : -0.5)), rounding half away from zero by the sign of ref.
func roundSigned(v, ref float32) int32 {
	if ref >= 0 {
		return int32(float32(v + 0.5))
	}
	return int32(float32(v - 0.5))
}

func abs32(v float32) float32 { return math.Float32frombits(math.Float32bits(v) &^ (1 << 31)) }

// DecodeFilterOct decodes count octahedral-encoded unit vectors stored as 4 signed bytes (stride 4) or 4 signed 16-bit integers (stride 8).
func DecodeFilterOct(data []byte, count, stride int) error {
	if (stride != 4 && stride != 8) || count < 0 || len(data) < count*stride {
		return ErrLayout
	}
	if count == 0 {
		return nil
	}
	if stride == 4 {
		s := data[:count*4]
		_ = s[count*4-1]
		for i := 0; i < count; i++ {
			e := s[:4]
			x, y, z := float32(int8(e[0])), float32(int8(e[1])), float32(int8(e[2]))
			z = z - abs32(x) - abs32(y)
			t := float32(0)
			if z < 0 {
				t = z
			}
			if x >= 0 {
				x += t
			} else {
				x -= t
			}
			if y >= 0 {
				y += t
			} else {
				y -= t
			}
			l := float32(math.Sqrt(float64(float32(x*x) + float32(y*y) + float32(z*z))))
			sc := float32(127) / l
			e[0] = byte(int8(roundSigned(float32(x*sc), x)))
			e[1] = byte(int8(roundSigned(float32(y*sc), y)))
			e[2] = byte(int8(roundSigned(float32(z*sc), z)))
			s = s[4:]
		}
		return nil
	}
	s := data[:count*8]
	_ = s[count*8-1]
	for i := 0; i < count; i++ {
		e := s[:8]
		x := float32(int16(binary.LittleEndian.Uint16(e[0:2])))
		y := float32(int16(binary.LittleEndian.Uint16(e[2:4])))
		z := float32(int16(binary.LittleEndian.Uint16(e[4:6])))
		z = z - abs32(x) - abs32(y)
		t := float32(0)
		if z < 0 {
			t = z
		}
		if x >= 0 {
			x += t
		} else {
			x -= t
		}
		if y >= 0 {
			y += t
		} else {
			y -= t
		}
		l := float32(math.Sqrt(float64(float32(x*x) + float32(y*y) + float32(z*z))))
		sc := float32(32767) / l
		binary.LittleEndian.PutUint16(e[0:2], uint16(int16(roundSigned(float32(x*sc), x))))
		binary.LittleEndian.PutUint16(e[2:4], uint16(int16(roundSigned(float32(y*sc), y))))
		binary.LittleEndian.PutUint16(e[4:6], uint16(int16(roundSigned(float32(z*sc), z))))
		s = s[8:]
	}
	return nil
}

// DecodeFilterQuat decodes count quaternions stored as 4 signed 16-bit integers with the largest component reconstructed (stride 8).
func DecodeFilterQuat(data []byte, count, stride int) error {
	if stride != 8 || count < 0 || len(data) < count*stride {
		return ErrLayout
	}
	scale := float32(1 / math.Sqrt(2))
	for i := 0; i < count; i++ {
		e := data[i*8:]
		var q [4]int16
		for c := range q {
			q[c] = int16(binary.LittleEndian.Uint16(e[2*c:]))
		}
		sf := int32(q[3]) | 3
		ss := scale / float32(sf)
		x := float32(float32(q[0]) * ss)
		y := float32(float32(q[1]) * ss)
		z := float32(float32(q[2]) * ss)
		ww := 1 - float32(x*x) - float32(y*y) - float32(z*z)
		if ww < 0 {
			ww = 0
		}
		w := float32(math.Sqrt(float64(ww)))
		xf := roundSigned(float32(x*32767), x)
		yf := roundSigned(float32(y*32767), y)
		zf := roundSigned(float32(z*32767), z)
		wf := int32(float32(float32(w*32767) + 0.5))
		qc := int(q[3] & 3)
		put := func(slot int, v int32) {
			binary.LittleEndian.PutUint16(e[2*(slot&3):], uint16(int16(v)))
		}
		put(qc+1, xf)
		put(qc+2, yf)
		put(qc+3, zf)
		put(qc, wf)
	}
	return nil
}

// DecodeFilterExp decodes count elements of stride bytes holding 32-bit values with an 8-bit exponent and a 24-bit signed mantissa.
func DecodeFilterExp(data []byte, count, stride int) error {
	if stride <= 0 || stride%4 != 0 || count < 0 || len(data) < count*stride {
		return ErrLayout
	}
	n := count * stride / 4
	for i := 0; i < n; i++ {
		v := binary.LittleEndian.Uint32(data[4*i:])
		m := int32(v<<8) >> 8
		e := int32(v) >> 24
		f := math.Float32frombits(uint32(e+127) << 23)
		binary.LittleEndian.PutUint32(data[4*i:], math.Float32bits(float32(f*float32(m))))
	}
	return nil
}

// DecodeFilterColor decodes count YCoCg-encoded colors stored as 4 unsigned bytes (stride 4) or 4 unsigned 16-bit integers (stride 8).
func DecodeFilterColor(data []byte, count, stride int) error {
	if (stride != 4 && stride != 8) || count < 0 || len(data) < count*stride {
		return ErrLayout
	}
	if count == 0 {
		return nil
	}
	if stride == 4 {
		s := data[:count*4]
		_ = s[count*4-1]
		for i := 0; i < count; i++ {
			e := s[:4]
			yv, co, cg, a := int32(e[0]), int32(int8(e[1])), int32(int8(e[2])), int32(e[3])
			as := a
			as |= as >> 1
			as |= as >> 2
			as |= as >> 4
			as |= as >> 8
			r := yv + co - cg
			g := yv + cg
			b := yv - co - cg
			a = ((a << 1) & as) | (a & 1)
			ss := float32(255) / float32(as)
			e[0] = byte(int32(float32(float32(float32(r)*ss) + 0.5)))
			e[1] = byte(int32(float32(float32(float32(g)*ss) + 0.5)))
			e[2] = byte(int32(float32(float32(float32(b)*ss) + 0.5)))
			e[3] = byte(int32(float32(float32(float32(a)*ss) + 0.5)))
			s = s[4:]
		}
		return nil
	}
	s := data[:count*8]
	_ = s[count*8-1]
	for i := 0; i < count; i++ {
		e := s[:8]
		yv := int32(binary.LittleEndian.Uint16(e[0:2]))
		co := int32(int16(binary.LittleEndian.Uint16(e[2:4])))
		cg := int32(int16(binary.LittleEndian.Uint16(e[4:6])))
		a := int32(binary.LittleEndian.Uint16(e[6:8]))
		as := a
		as |= as >> 1
		as |= as >> 2
		as |= as >> 4
		as |= as >> 8
		r := yv + co - cg
		g := yv + cg
		b := yv - co - cg
		a = ((a << 1) & as) | (a & 1)
		ss := float32(65535) / float32(as)
		binary.LittleEndian.PutUint16(e[0:2], uint16(int32(float32(float32(float32(r)*ss)+0.5))))
		binary.LittleEndian.PutUint16(e[2:4], uint16(int32(float32(float32(float32(g)*ss)+0.5))))
		binary.LittleEndian.PutUint16(e[4:6], uint16(int32(float32(float32(float32(b)*ss)+0.5))))
		binary.LittleEndian.PutUint16(e[6:8], uint16(int32(float32(float32(float32(a)*ss)+0.5))))
		s = s[8:]
	}
	return nil
}

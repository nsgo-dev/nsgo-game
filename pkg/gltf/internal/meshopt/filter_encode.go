package meshopt

import (
	"encoding/binary"
	"math"
)

// Filter encoders quantize float32 input into the layouts the filter decoders reconstruct, following meshoptimizer's meshopt_encodeFilter* functions. As in the decoders, every intermediate product is converted to float32 on its own so no platform fuses it into a multiply-add and the output is the same on every architecture.

// quantizeSnorm maps v in [-1, 1] to a signed integer of n bits, rounding half away from zero.
func quantizeSnorm(v float32, n int) int32 {
	scale := float32(int32(1)<<(n-1) - 1)
	v = max(-1, min(v, 1))
	return roundSigned(float32(v*scale), v)
}

// quantizeUnorm maps v in [0, 1] to an unsigned integer of n bits, rounding half up.
func quantizeUnorm(v float32, n int) int32 {
	scale := float32(int32(1)<<n - 1)
	v = max(0, min(v, 1))
	return int32(float32(float32(v*scale) + 0.5))
}

// EncodeFilterOct encodes count unit vectors, 4 floats each, as octahedral coordinates of bits bits (2 to 8 for stride 4, 2 to 16 for stride 8) for DecodeFilterOct. The fourth float, such as a tangent's handedness, is stored at the full precision of the component, since the decoder keeps it as is. A decoded vector is within 2.2/(2^(bits-1)-1) of the input in each component (half a step on each coordinate, grown by the normalization), plus the decoder's rounding to the component's precision.
func EncodeFilterOct(dst []byte, count, stride, nbits int, src []float32) error {
	if (stride != 4 && stride != 8) || nbits < 2 || nbits > stride*2 || count < 0 || len(dst) < count*stride || len(src) < count*4 {
		return ErrLayout
	}
	full := stride * 2
	for i := 0; i < count; i++ {
		n := src[i*4 : i*4+4]
		nx, ny, nz := n[0], n[1], n[2]
		nl := float32(abs32(nx)+abs32(ny)) + abs32(nz)
		ns := float32(0)
		if nl != 0 {
			ns = 1 / nl
		}
		nx = float32(nx * ns)
		ny = float32(ny * ns)
		u, v := nx, ny
		if nz < 0 {
			u = float32((1 - abs32(ny)) * signOf(nx))
			v = float32((1 - abs32(nx)) * signOf(ny))
		}
		fu := quantizeSnorm(u, nbits)
		fv := quantizeSnorm(v, nbits)
		fo := quantizeSnorm(1, nbits)
		fw := quantizeSnorm(n[3], full)
		e := dst[i*stride:]
		if stride == 4 {
			e[0], e[1], e[2], e[3] = byte(int8(fu)), byte(int8(fv)), byte(int8(fo)), byte(int8(fw))
		} else {
			binary.LittleEndian.PutUint16(e[0:], uint16(int16(fu)))
			binary.LittleEndian.PutUint16(e[2:], uint16(int16(fv)))
			binary.LittleEndian.PutUint16(e[4:], uint16(int16(fo)))
			binary.LittleEndian.PutUint16(e[6:], uint16(int16(fw)))
		}
	}
	return nil
}

func signOf(v float32) float32 {
	if v >= 0 {
		return 1
	}
	return -1
}

// EncodeFilterQuat encodes count unit quaternions, 4 floats (x, y, z, w) each, as the three smallest components of bits bits (4 to 16) and the index of the largest, in 4 signed 16-bit integers (stride 8) for DecodeFilterQuat. A decoded quaternion is within about 1/(2^(bits-1)-1) of the input, or of its negation, in each component.
func EncodeFilterQuat(dst []byte, count, stride, nbits int, src []float32) error {
	if stride != 8 || nbits < 4 || nbits > 16 || count < 0 || len(dst) < count*stride || len(src) < count*4 {
		return ErrLayout
	}
	scaler := float32(math.Sqrt2)
	for i := 0; i < count; i++ {
		q := src[i*4 : i*4+4]
		qc := 0
		for c := 1; c < 4; c++ {
			if abs32(q[c]) > abs32(q[qc]) {
				qc = c
			}
		}
		sign := signOf(q[qc])
		if q[qc] == 0 {
			sign = 1
		}
		e := dst[i*8:]
		for c := 0; c < 3; c++ {
			v := float32(float32(q[(qc+1+c)&3]*scaler) * sign)
			binary.LittleEndian.PutUint16(e[2*c:], uint16(int16(quantizeSnorm(v, nbits))))
		}
		binary.LittleEndian.PutUint16(e[6:], uint16(int16(quantizeSnorm(1, nbits)&^3|int32(qc))))
	}
	return nil
}

// ExpMode selects how EncodeFilterExp shares exponents between values.
type ExpMode int

const (
	// ExpSeparate gives every value its own exponent, bounding the relative error.
	ExpSeparate ExpMode = iota
	// ExpSharedVector gives the components of one element a common exponent.
	ExpSharedVector
	// ExpSharedComponent gives each component a common exponent across all elements, so values land on one grid per component and equal inputs stay equal.
	ExpSharedComponent
)

// expOf returns the exponent e with |v| < 2^e, or 0 for zero; denormals take the smallest normal exponent.
func expOf(v float32) int {
	if v == 0 {
		return 0
	}
	return int(math.Float32bits(v)>>23&0xff) - 127 + 1
}

// EncodeFilterExp encodes count elements of stride bytes, each stride/4 floats from src, as 32-bit values with an 8-bit exponent and a signed mantissa of bits bits (1 to 24) for DecodeFilterExp. A value is within half a step of the mantissa at its exponent: 2^(e-bits) for the exponent e its mode picks.
func EncodeFilterExp(dst []byte, count, stride, nbits int, src []float32, mode ExpMode) error {
	if stride <= 0 || stride%4 != 0 || nbits < 1 || nbits > 24 || count < 0 || len(dst) < count*stride || len(src) < count*stride/4 || mode < ExpSeparate || mode > ExpSharedComponent {
		return ErrLayout
	}
	components := stride / 4
	shared := make([]int, components)
	if mode == ExpSharedComponent {
		for j := range shared {
			shared[j] = math.MinInt
		}
		for i := 0; i < count; i++ {
			for j := 0; j < components; j++ {
				shared[j] = max(shared[j], expOf(src[i*components+j]))
			}
		}
	}
	const maxMantissa = 1<<23 - 1
	for i := 0; i < count; i++ {
		v := src[i*components : (i+1)*components]
		vectorExp := math.MinInt
		if mode == ExpSharedVector {
			for _, x := range v {
				vectorExp = max(vectorExp, expOf(x))
			}
		}
		for j, x := range v {
			var e int
			switch mode {
			case ExpSeparate:
				e = expOf(x)
			case ExpSharedVector:
				e = vectorExp
			default:
				e = shared[j]
			}
			e = max(-100, min(e-(nbits-1), 100))
			scale := math.Float32frombits(uint32(127-e) << 23)
			m := roundSigned(float32(x*scale), x)
			m = max(-maxMantissa, min(m, maxMantissa))
			binary.LittleEndian.PutUint32(dst[i*stride+4*j:], uint32(m)&0xffffff|uint32(int32(e))<<24)
		}
	}
	return nil
}

// EncodeFilterColor encodes count colors, 4 floats (r, g, b, a) in [0, 1] each, as YCoCg with bits bits (2 to 8 for stride 4, 2 to 16 for stride 8) and alpha with bits-1 bits for DecodeFilterColor. Red and green are within 1 step of bits bits after rounding, blue within half a step, alpha within half a step of bits-1 bits.
func EncodeFilterColor(dst []byte, count, stride, nbits int, src []float32) error {
	if (stride != 4 && stride != 8) || nbits < 2 || nbits > stride*2 || count < 0 || len(dst) < count*stride || len(src) < count*4 {
		return ErrLayout
	}
	for i := 0; i < count; i++ {
		c := src[i*4 : i*4+4]
		fr := quantizeUnorm(c[0], nbits)
		fg := quantizeUnorm(c[1], nbits)
		fb := quantizeUnorm(c[2], nbits)
		co := (fr - fb) / 2
		tmp := fb + co
		cg := (fg - tmp) / 2
		y := tmp + cg
		a := quantizeUnorm(c[3], nbits-1) | 1<<(nbits-1)
		e := dst[i*stride:]
		if stride == 4 {
			e[0], e[1], e[2], e[3] = byte(y), byte(int8(co)), byte(int8(cg)), byte(a)
		} else {
			binary.LittleEndian.PutUint16(e[0:], uint16(y))
			binary.LittleEndian.PutUint16(e[2:], uint16(int16(co)))
			binary.LittleEndian.PutUint16(e[4:], uint16(int16(cg)))
			binary.LittleEndian.PutUint16(e[6:], uint16(a))
		}
	}
	return nil
}

package oggvorbis

import (
	"math"
	"math/bits"
)

// imdctLookup holds the twiddle factors of one block size's inverse MDCT.
type imdctLookup struct {
	a, b, c []float32
}

func newIMDCTLookup(n int) imdctLookup {
	l := imdctLookup{a: make([]float32, n/2), b: make([]float32, n/2), c: make([]float32, n/4)}
	fn := float64(n)
	for k := range n / 4 {
		fk := float64(k)
		l.a[2*k] = float32(math.Cos(4 * fk * math.Pi / fn))
		l.a[2*k+1] = float32(-math.Sin(4 * fk * math.Pi / fn))
		l.b[2*k] = float32(math.Cos((2*fk + 1) * math.Pi / fn / 2))
		l.b[2*k+1] = float32(math.Sin((2*fk + 1) * math.Pi / fn / 2))
	}
	for k := range n / 8 {
		fk := float64(k)
		l.c[2*k] = float32(math.Cos(2 * (2*fk + 1) * math.Pi / fn))
		l.c[2*k+1] = float32(-math.Sin(2 * (2*fk + 1) * math.Pi / fn))
	}
	return l
}

// imdct writes the inverse MDCT of the n/2 spectral values in in to the n samples of out, using in as scratch space. It is stb_vorbis's algorithm, which follows "The use of multirate filter banks for coding of high quality digital audio".
func imdct(t *imdctLookup, in, out []float32) {
	n := len(in) * 2
	n2, n4, n8 := n/2, n/4, n/8
	n34 := n - n4

	for j := range n8 {
		a0 := t.a[n2-2*j-1]
		a1 := t.a[n2-2*j-2]
		a2 := t.a[n4-2*j-1]
		a3 := t.a[n4-2*j-2]
		a4 := t.a[n2-4-4*j]
		a5 := t.a[n2-3-4*j]
		v0 := (-in[4*j+3])*a0 + (-in[4*j+1])*a1
		v1 := (-in[4*j+3])*a1 - (-in[4*j+1])*a0
		v2 := (in[n2-4*j-4])*a2 + (in[n2-4*j-2])*a3
		v3 := (in[n2-4*j-4])*a3 - (in[n2-4*j-2])*a2
		out[n4+2*j+1] = v3 + v1
		out[n4+2*j] = v2 + v0
		out[2*j+1] = (v3-v1)*a4 - (v2-v0)*a5
		out[2*j] = (v2-v0)*a4 + (v3-v1)*a5
	}
	ld := int(ilog(n) - 1)
	for l := range ld - 3 {
		k0 := n >> uint(l+3)
		k1 := 1 << uint(l+3)
		rlim := n >> uint(l+4)
		s2lim := 1 << uint(l+2)
		for r := range rlim {
			a0 := t.a[r*k1]
			a1 := t.a[r*k1+1]
			i0 := n2 - 1 - 2*r
			i1 := n2 - 2 - 2*r
			i2 := n2 - 1 - k0 - 2*r
			i3 := n2 - 2 - k0 - 2*r
			for s2 := 0; s2 < s2lim; s2 += 2 {
				v0, v1 := out[i0], out[i1]
				v2, v3 := out[i2], out[i3]
				out[i0] = v0 + v2
				out[i1] = v1 + v3
				out[i2] = (v0-v2)*a0 - (v1-v3)*a1
				out[i3] = (v1-v3)*a0 + (v0-v2)*a1
				i0 -= 2 * k0
				i1 -= 2 * k0
				i2 -= 2 * k0
				i3 -= 2 * k0
			}
		}
	}
	for i := range n8 {
		j := int(bits.Reverse32(uint32(i)) >> uint(32-ld+3))
		if i < j {
			out[4*j], out[4*i] = out[4*i], out[4*j]
			out[4*j+1], out[4*i+1] = out[4*i+1], out[4*j+1]
			out[4*j+2], out[4*i+2] = out[4*i+2], out[4*j+2]
			out[4*j+3], out[4*i+3] = out[4*i+3], out[4*j+3]
		}
	}
	for k := range n8 {
		in[n2-1-2*k] = out[4*k]
		in[n2-2-2*k] = out[4*k+1]
		in[n4-1-2*k] = out[4*k+2]
		in[n4-2-2*k] = out[4*k+3]
	}
	i0, i1, i2, i3 := 0, 1, n2-2, n2-1
	for range n8 {
		v0, v1 := in[i0], in[i1]
		v2, v3 := in[i2], in[i3]
		c0 := t.c[i0]
		c1 := t.c[i1]
		out[i0] = (v0 + v2 + c1*(v0-v2) + c0*(v1+v3)) / 2
		out[i2] = (v0 + v2 - c1*(v0-v2) - c0*(v1+v3)) / 2
		out[i1] = (v1 - v3 + c1*(v1+v3) - c0*(v0-v2)) / 2
		out[i3] = (-v1 + v3 + c1*(v1+v3) - c0*(v0-v2)) / 2
		i0 += 2
		i1 += 2
		i2 -= 2
		i3 -= 2
	}
	for k := range n4 {
		b0 := t.b[2*k]
		b1 := t.b[2*k+1]
		v0 := out[2*k]
		v1 := out[2*k+1]
		in[k] = v0*b0 + v1*b1
		in[n2-1-k] = v0*b1 - v1*b0
	}
	for i := range n4 {
		out[i] = in[i+n4]
		out[n-i-1] = -in[n-i-n34-1]
	}
	for i := n4; i < n34; i++ {
		out[i] = -in[n34-i-1]
	}
}

// windowSlope returns the rising half of the Vorbis window for a block of n samples: its n/2 values from near 0 to near 1.
func windowSlope(n int) []float32 {
	s := make([]float32, n/2)
	for i := range s {
		x := (float64(i) + 0.5) / float64(n/2) * math.Pi / 2
		sx := math.Sin(x)
		s[i] = float32(math.Sin(math.Pi / 2 * sx * sx))
	}
	return s
}

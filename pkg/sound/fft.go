package sound

import (
	"math"
	"math/bits"
)

// realFFT transforms real signals of n samples (a power of two, at least 4) to their n/2+1 non-negative frequency bins and back, through one complex FFT of n/2 points. A plan is immutable after newRealFFT and safe to share between goroutines.
type realFFT struct {
	n, half int
	rev     []int        // bit-reversal permutation of the half-size complex FFT
	tw      []complex128 // e^{-2πik/half} for k < half/2
	split   []complex128 // e^{-2πik/n} for k <= half, the real/complex split twiddles
}

func newRealFFT(n int) *realFFT {
	half := n / 2
	p := &realFFT{
		n:     n,
		half:  half,
		rev:   make([]int, half),
		tw:    make([]complex128, half/2),
		split: make([]complex128, half+1),
	}
	shift := 64 - bits.Len(uint(half-1))
	for i := range half {
		p.rev[i] = int(bits.Reverse64(uint64(i)) >> shift)
	}
	for k := range p.tw {
		s, c := math.Sincos(-2 * math.Pi * float64(k) / float64(half))
		p.tw[k] = complex(c, s)
	}
	for k := range p.split {
		s, c := math.Sincos(-2 * math.Pi * float64(k) / float64(n))
		p.split[k] = complex(c, s)
	}
	return p
}

// complexFFT runs an in-place radix-2 FFT of len(a) == p.half points; inverse conjugates the twiddles and leaves the result unscaled.
func (p *realFFT) complexFFT(a []complex128, inverse bool) {
	n := p.half
	for i, j := range p.rev {
		if i < j {
			a[i], a[j] = a[j], a[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		halfSize := size >> 1
		step := n / size
		for start := 0; start < n; start += size {
			k := 0
			for j := start; j < start+halfSize; j++ {
				w := p.tw[k]
				if inverse {
					w = complex(real(w), -imag(w))
				}
				t := w * a[j+halfSize]
				a[j+halfSize] = a[j] - t
				a[j] += t
				k += step
			}
		}
	}
}

// forward writes the spectrum of the n real samples in into out[:n/2+1], using z[:n/2] as scratch.
func (p *realFFT) forward(in []float64, out, z []complex128) {
	half := p.half
	for i := range half {
		z[i] = complex(in[2*i], in[2*i+1])
	}
	p.complexFFT(z[:half], false)
	for k := 0; k <= half; k++ {
		zk := z[k%half]
		zm := z[(half-k)%half]
		zmc := complex(real(zm), -imag(zm))
		even := (zk + zmc) * 0.5
		odd := (zk - zmc) * complex(0, -0.5)
		out[k] = even + p.split[k]*odd
	}
}

// inverse writes the n real samples whose spectrum is in[:n/2+1] into out, scaled by 1/n so inverse undoes forward, using z[:n/2] as scratch.
func (p *realFFT) inverse(in []complex128, out []float64, z []complex128) {
	half := p.half
	for k := range half {
		xk := in[k]
		xm := in[half-k]
		xmc := complex(real(xm), -imag(xm))
		even := (xk + xmc) * 0.5
		w := p.split[k]
		odd := (xk - xmc) * 0.5 * complex(real(w), -imag(w))
		z[k] = even + complex(0, 1)*odd
	}
	p.complexFFT(z[:half], true)
	scale := 1 / float64(half)
	for i := range half {
		out[2*i] = real(z[i]) * scale
		out[2*i+1] = imag(z[i]) * scale
	}
}

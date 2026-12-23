package sound

import (
	"math"
	"testing"
)

func TestAnalyserFFTExactParseval(t *testing.T) {
	sizes := []int{32, 128, 256, 512, 1024, 2048, 4096, 16384}
	for _, n := range sizes {
		plan := newAnalyserFFTPlan(n, WindowRect)
		re := make([]float64, n)
		im := make([]float64, n)

		// Deterministic broadband test signal: DC + several bin-aligned/off-bin tones + Nyquist component.
		var timeEnergy float64
		for i := range n {
			x := 0.25 +
				0.5*math.Sin(2*math.Pi*3*float64(i)/float64(n)+0.3) +
				0.35*math.Cos(2*math.Pi*7.4*float64(i)/float64(n)-0.7) +
				0.15*math.Cos(math.Pi*float64(i)) // exact Nyquist term
			re[i] = x
			timeEnergy += x * x
		}

		plan.forward(re, im)

		var freqEnergy float64
		for k := range n {
			freqEnergy += re[k]*re[k] + im[k]*im[k]
		}
		freqEnergy /= float64(n)

		if diff := math.Abs(timeEnergy - freqEnergy); !(diff <= 1e-9*timeEnergy) {
			t.Fatalf("FFTSize=%d Parseval mismatch: time=%.12f freq=%.12f diff=%g", n, timeEnergy, freqEnergy, diff)
		}
	}
}

package particles

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/flashcolor"
	"github.com/nsgo-dev/nsgo/core"
)

// ReducedFlashAlpha caps particle and trail opacity when Emitter.ReduceFlashes or Emitter3D.ReduceFlashes reports true, turning harsh strobe particles into a low-contrast tint.
const ReducedFlashAlpha float32 = 0.25

// MaxReducedBurstsPerSecond is the most bursts an emitter allows in any rolling simulated second while ReduceFlashes reports true, keeping strobe-like repeating bursts within the WCAG 2.3.1 / XAG 118 three-flashes-per-second guideline.
const MaxReducedBurstsPerSecond = 3

// reducedFlashAlphaByte is ReducedFlashAlpha as an 8-bit alpha, rounded down so the cap never exceeds it.
var reducedFlashAlphaByte = core.Color(math.Floor(float64(ReducedFlashAlpha) * 255))

// reduceFlashColor gives a trail color, whose opacity lives in its alpha byte, the treatment ReduceFlashes gives particles: saturated red is desaturated and alpha is capped at ReducedFlashAlpha.
func reduceFlashColor(c core.Color) core.Color {
	c = flashcolor.DesaturateRed(c)
	if c&0xff > reducedFlashAlphaByte {
		c = c&^0xff | reducedFlashAlphaByte
	}
	return c
}

// allowReducedBurst checks whether a burst at simulated time now fits within the rolling closed one-second window of MaxReducedBurstsPerSecond bursts, recording it when allowed.
func allowReducedBurst(times *[]time.Duration, now time.Duration) bool {
	ts := *times
	cut := now - time.Second
	first := 0
	for first < len(ts) && ts[first] < cut {
		first++
	}
	ts = append(ts[:0], ts[first:]...)
	if len(ts) >= MaxReducedBurstsPerSecond {
		*times = ts
		return false
	}
	*times = append(ts, now)
	return true
}

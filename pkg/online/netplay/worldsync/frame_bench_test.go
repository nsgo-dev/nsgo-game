package worldsync

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/bench"
)

// BenchmarkWorldSyncInterpolate256SteadyState measures steady-state 256-entity client interpolation
// per frame along with sustained multi-frame GC-pause and allocation metrics.
func BenchmarkWorldSyncInterpolate256SteadyState(b *testing.B) {
	_, _, _, rep, mirror, _ := setupWorldSyncBench(b, 256)
	defer rep.Close()
	defer mirror.Close()

	tick := 0
	frame := func() {
		tick++
		alpha := float64(tick%10) * 0.1
		mirror.Interpolate(2.0 + alpha)
	}
	frame()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		frame()
	}
	bench.MeasureAndReportFrame(b, 8, 120, frame)
}

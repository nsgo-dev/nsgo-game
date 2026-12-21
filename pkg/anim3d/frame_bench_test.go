package anim3d_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/bench"
)

// BenchmarkAnim3DPlayerStepSteadyState measures steady-state 64-bone skeletal playback per frame
// along with sustained multi-frame GC-pause and allocation metrics.
func BenchmarkAnim3DPlayerStepSteadyState(b *testing.B) {
	doc := buildBenchRigDoc(64, 120)
	p, err := anim3d.NewPlayer(doc)
	if err != nil {
		b.Fatal(err)
	}
	if err := p.Play(0); err != nil {
		b.Fatal(err)
	}
	dt := time.Second / 60
	frame := func() {
		p.Step(dt)
	}
	frame()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		frame()
	}
	bench.MeasureAndReportFrame(b, 8, 240, frame)
}

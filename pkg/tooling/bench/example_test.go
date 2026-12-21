package bench_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/bench"
)

func Example() {
	fmt.Println(bench.DefaultLimit)
	// Output: 25
}

func ExampleCheckFrameBudget() {
	maxAllocs := 0.0
	p99Cap := 2000.0
	maxCap := 5000.0
	stats := bench.FrameStats{
		Frames:         120,
		AllocsPerFrame: 0,
		P99GCPauseUs:   250,
		MaxGCPauseUs:   600,
	}
	violations := bench.CheckFrameBudget(stats, bench.FrameBudget{
		MaxAllocsPerFrame: &maxAllocs,
		P99GCPauseUs:      &p99Cap,
		MaxGCPauseUs:      &maxCap,
	})
	fmt.Println(len(violations))
	// Output: 0
}

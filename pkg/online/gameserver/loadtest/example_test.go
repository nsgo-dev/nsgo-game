package loadtest_test

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver/loadtest"
)

func ExampleLoad() {
	cfg, err := loadtest.Load([]byte(`version: 1
target: ws://127.0.0.1:8443/game
clients: 16
rampUp: 1s
duration: 10s
script: pingpong
`))
	if err != nil {
		panic(err)
	}
	fmt.Printf("%s clients=%d duration=%s\n", cfg.Script, cfg.Clients, cfg.Duration)
	// Output:
	// pingpong clients=16 duration=10s
}

func ExampleRampUpSchedule() {
	offsets := loadtest.RampUpSchedule(4, 3*time.Second)
	for i, d := range offsets {
		fmt.Printf("bot %d: %s\n", i, d)
	}
	// Output:
	// bot 0: 0s
	// bot 1: 1s
	// bot 2: 2s
	// bot 3: 3s
}

func ExampleComputeLatencySummary() {
	summary := loadtest.ComputeLatencySummary([]time.Duration{
		5 * time.Millisecond,
		1 * time.Millisecond,
		3 * time.Millisecond,
		2 * time.Millisecond,
		4 * time.Millisecond,
	})
	fmt.Printf("count=%d min=%s p50=%s max=%s\n", summary.Count, summary.Min, summary.P50, summary.Max)
	// Output:
	// count=5 min=1ms p50=3ms max=5ms
}

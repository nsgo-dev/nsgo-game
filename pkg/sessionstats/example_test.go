package sessionstats_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sessionstats"
)

func ExampleRecorder() {
	r := sessionstats.New(16 * time.Millisecond)
	for _, ms := range []int{16, 16, 17, 16, 40} {
		r.Observe(time.Duration(ms) * time.Millisecond)
	}
	// Frames while the app is in the background are not counted.
	r.SetPaused(true)
	r.Observe(500 * time.Millisecond)
	r.SetPaused(false)
	r.Observe(16 * time.Millisecond)

	// Memory and GC figures depend on the runtime, so only the frame pacing is printed.
	s := r.Summary()
	fmt.Println("frames:", s.Frames)
	fmt.Println("p50:", s.P50, "p95:", s.P95, "p99:", s.P99)
	fmt.Println("longest:", s.Longest, "jank:", s.Jank2x)
	// Output:
	// frames: 6
	// p50: 16ms p95: 17ms p99: 17ms
	// longest: 40ms jank: 1
}

func ExampleSummary_MarshalJSON() {
	s := sessionstats.Summary{Version: 1, Frames: 3, P50: 2 * time.Millisecond, P95: 3 * time.Millisecond, P99: 3 * time.Millisecond, Longest: 3 * time.Millisecond, Jank2x: 1, HeapPeak: 12, TotalMemory: 34, GCCycles: 5, MaxPause: 6 * time.Millisecond}
	b, err := json.Marshal(s)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(string(b))
	// Output:
	// {"version":1,"frames":3,"p50":2000000,"p95":3000000,"p99":3000000,"longest":3000000,"jank2x":1,"heapPeak":12,"totalMemory":34,"gcCycles":5,"maxPause":6000000}
}

func ExampleEventLog() {
	var out bytes.Buffer
	player := math3d.Vec3{X: 1, Z: -2}
	events, err := sessionstats.NewEventLog(&out, sessionstats.EventLogOptions{
		Session:     "playtest-1",
		SampleEvery: 500 * time.Millisecond,
		Sample:      func() (math3d.Vec3, bool) { return player, true },
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	for range 25 {
		events.Step(20 * time.Millisecond)
	}
	if events.Enabled() {
		_ = events.Record("death", player, map[string]any{"cause": "spikes"})
	}
	if err := events.Close(); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Print(out.String())

	read, err := sessionstats.ReadEvents(&out)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(len(read), read[1].Type, read[1].Fields["cause"])
	// Output:
	// {"v":1,"t":0.5,"session":"playtest-1","type":"position","x":1,"y":0,"z":-2}
	// {"v":1,"t":0.5,"session":"playtest-1","type":"death","x":1,"y":0,"z":-2,"fields":{"cause":"spikes"}}
	// 2 death spikes
}

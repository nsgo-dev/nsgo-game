// Package sessionstats is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package sessionstats records release-safe frame pacing and runtime memory metrics, and, opt-in, a JSON Lines log of positional gameplay events for playtest heatmaps (EventLog).
package sessionstats

import (
	"encoding/json"
	"runtime/metrics"
	"sort"
	"time"
)

// Summary is a deterministic snapshot of one recording session.
type Summary struct {
	Version     int           `json:"version" yaml:"version"`
	Frames      uint64        `json:"frames" yaml:"frames"`
	P50         time.Duration `json:"p50" yaml:"p50"`
	P95         time.Duration `json:"p95" yaml:"p95"`
	P99         time.Duration `json:"p99" yaml:"p99"`
	Longest     time.Duration `json:"longest" yaml:"longest"`
	Jank2x      uint64        `json:"jank2x" yaml:"jank2x"`
	HeapPeak    uint64        `json:"heapPeak" yaml:"heapPeak"`
	TotalMemory uint64        `json:"totalMemory" yaml:"totalMemory"`
	GCCycles    uint64        `json:"gcCycles" yaml:"gcCycles"`
	MaxPause    time.Duration `json:"maxPause" yaml:"maxPause"`
}

// Recorder keeps a bounded frame-time sample window and release-safe runtime metrics.
type Recorder struct {
	interval time.Duration
	samples  [4096]time.Duration
	n        uint64
	jank     uint64
	longest  time.Duration
	heap     uint64
	memory   uint64
	gc       uint64
	maxPause time.Duration
	paused   bool
	metric   [4]metrics.Sample
}

// New returns a recorder for a target frame interval (16 ms when zero or negative), against which it counts frames that take twice as long.
func New(interval time.Duration) *Recorder {
	if interval <= 0 {
		interval = 16 * time.Millisecond
	}
	r := &Recorder{interval: interval}
	r.metric[0].Name = "/memory/classes/heap/objects:bytes"
	r.metric[1].Name = "/memory/classes/total:bytes"
	r.metric[2].Name = "/gc/cycles/total:gc-cycles"
	r.metric[3].Name = "/sched/pauses/total/gc:seconds"
	return r
}

// SetPaused excludes samples while the application is backgrounded.
func (r *Recorder) SetPaused(paused bool) {
	if r != nil {
		r.paused = paused
	}
}

// Observe records one foreground frame. It ignores non-positive durations and samples while paused.
func (r *Recorder) Observe(dt time.Duration) {
	if r == nil || r.paused || dt <= 0 {
		return
	}
	r.samples[r.n%uint64(len(r.samples))] = dt
	r.n++
	if dt > r.longest {
		r.longest = dt
	}
	if dt >= 2*r.interval {
		r.jank++
	}
	metrics.Read(r.metric[:])
	if r.metric[0].Value.Kind() == metrics.KindUint64 {
		if v := r.metric[0].Value.Uint64(); v > r.heap {
			r.heap = v
		}
	}
	if r.metric[1].Value.Kind() == metrics.KindUint64 {
		if v := r.metric[1].Value.Uint64(); v > r.memory {
			r.memory = v
		}
	}
	if r.metric[2].Value.Kind() == metrics.KindUint64 {
		if v := r.metric[2].Value.Uint64(); v > r.gc {
			r.gc = v
		}
	}
	if r.metric[3].Value.Kind() == metrics.KindFloat64Histogram {
		h := r.metric[3].Value.Float64Histogram()
		for i, count := range h.Counts {
			if count == 0 || i+1 >= len(h.Buckets) {
				continue
			}
			pause := time.Duration(h.Buckets[i+1] * float64(time.Second))
			if pause > r.maxPause {
				r.maxPause = pause
			}
		}
	}
}

// Summary returns the session so far: the p50, p95 and p99 frame times of the last 4096 frames, the longest frame, the count of frames at least twice the interval, and the peak heap, runtime memory, GC cycles and longest GC pause observed.
func (r *Recorder) Summary() Summary {
	if r == nil {
		return Summary{}
	}
	n := r.n
	if n > uint64(len(r.samples)) {
		n = uint64(len(r.samples))
	}
	vals := make([]time.Duration, n)
	for i := range vals {
		vals[i] = r.samples[(r.n-n+uint64(i))%uint64(len(r.samples))]
	}
	sort.Slice(vals, func(i, j int) bool { return vals[i] < vals[j] })
	pick := func(q float64) time.Duration {
		if len(vals) == 0 {
			return 0
		}
		return vals[int(q*float64(len(vals)-1))]
	}
	return Summary{Version: 1, Frames: r.n, P50: pick(.5), P95: pick(.95), P99: pick(.99), Longest: r.longest, Jank2x: r.jank, HeapPeak: r.heap, TotalMemory: r.memory, GCCycles: r.gc, MaxPause: r.maxPause}
}

// MarshalJSON keeps field order stable for analytics payloads and snapshots.
func (s Summary) MarshalJSON() ([]byte, error) {
	type wire struct {
		Version     int           `json:"version"`
		Frames      uint64        `json:"frames"`
		P50         time.Duration `json:"p50"`
		P95         time.Duration `json:"p95"`
		P99         time.Duration `json:"p99"`
		Longest     time.Duration `json:"longest"`
		Jank2x      uint64        `json:"jank2x"`
		HeapPeak    uint64        `json:"heapPeak"`
		TotalMemory uint64        `json:"totalMemory"`
		GCCycles    uint64        `json:"gcCycles"`
		MaxPause    time.Duration `json:"maxPause"`
	}
	return json.Marshal(wire(s))
}

package bench

import (
	"fmt"
	"math"
	"runtime"
	"runtime/metrics"
	"testing"
)

// GCPauseMetricName is the runtime/metrics histogram used to sample GC stop-the-world pauses.
const GCPauseMetricName = "/gc/pauses:seconds"

const (
	gcPauseFallbackMetricName = "/sched/pauses/total/gc:seconds"
	gcCyclesMetricName        = "/gc/cycles/total:gc-cycles"
	heapObjectsMetricName     = "/memory/classes/heap/objects:bytes"
)

// FrameStats holds steady-state multi-frame allocation and GC-pause measurements captured by [MeasureFrameLoop].
type FrameStats struct {
	// Frames is the number of measured steady-state frames executed.
	Frames int
	// AllocsPerFrame is the steady-state heap allocation count per frame measured via testing.AllocsPerRun.
	AllocsPerFrame float64
	// P99GCPauseUs is the 99th-percentile GC pause during the measured frame window, in microseconds.
	P99GCPauseUs float64
	// MaxGCPauseUs is the longest GC pause during the measured frame window, in microseconds.
	MaxGCPauseUs float64
	// GCCycles is the number of GC cycles completed during the measured frame window.
	GCCycles uint64
	// HeapGrowthBytes is the net change in live heap object bytes across the measured frame window.
	HeapGrowthBytes int64
}

// GCPausePercentilesUs computes the 99th-percentile and maximum GC pause (in microseconds)
// plus the total pause count observed between two cumulative /gc/pauses:seconds histograms.
//
// Each bucket i spans [Buckets[i], Buckets[i+1]). Finite upper bounds are used as a conservative
// ceiling; for the unbounded top bucket ([lo, +Inf)), the finite lower bound lo is reported.
// A nil before histogram treats all counts in after as newly observed. If before is non-nil and
// its bucket count or boundaries do not match after, or either histogram has malformed lengths,
// GCPausePercentilesUs returns (0, 0, 0).
func GCPausePercentilesUs(before, after *metrics.Float64Histogram) (p99Us, maxUs float64, count uint64) {
	if after == nil || len(after.Counts) == 0 || len(after.Buckets) != len(after.Counts)+1 {
		return 0, 0, 0
	}
	var beforeCounts []uint64
	if before != nil {
		if len(before.Counts) != len(after.Counts) || len(before.Buckets) != len(after.Buckets) {
			return 0, 0, 0
		}
		for i := range after.Buckets {
			if !sameHistogramBoundary(before.Buckets[i], after.Buckets[i]) {
				return 0, 0, 0
			}
		}
		beforeCounts = before.Counts
	}
	deltas := make([]uint64, len(after.Counts))
	var total uint64
	maxBucket := -1
	for i, c := range after.Counts {
		var prev uint64
		if beforeCounts != nil {
			prev = beforeCounts[i]
		}
		if c <= prev {
			continue
		}
		d := c - prev
		deltas[i] = d
		if d > math.MaxUint64-total {
			total = math.MaxUint64
		} else {
			total += d
		}
		maxBucket = i
	}
	if total == 0 || maxBucket < 0 {
		return 0, 0, 0
	}

	bucketUs := func(i int) float64 {
		// Each bucket i covers [Buckets[i], Buckets[i+1]). Use the finite upper bound as a
		// conservative ceiling, and fall back to the finite lower bound for the unbounded +Inf
		// top bucket. Negative or -Inf bounds (such as Go's [-Inf, 0) underflow bucket) map to 0.
		hi := after.Buckets[i+1]
		if math.IsInf(hi, 1) {
			lo := after.Buckets[i]
			if math.IsInf(lo, 0) || math.IsNaN(lo) || lo <= 0 {
				return 0
			}
			return lo * 1e6
		}
		if math.IsInf(hi, -1) || math.IsNaN(hi) || hi <= 0 {
			return 0
		}
		return hi * 1e6
	}

	maxUs = bucketUs(maxBucket)
	target := uint64(math.Ceil(0.99 * float64(total)))
	if target < 1 {
		target = 1
	}
	var seen uint64
	for i, d := range deltas {
		if d == 0 {
			continue
		}
		if d > math.MaxUint64-seen {
			seen = math.MaxUint64
		} else {
			seen += d
		}
		if seen >= target {
			p99Us = bucketUs(i)
			break
		}
	}
	return p99Us, maxUs, total
}

func sameHistogramBoundary(a, b float64) bool {
	if math.IsNaN(a) || math.IsNaN(b) {
		return false
	}
	if math.IsInf(a, 1) && math.IsInf(b, 1) {
		return true
	}
	if math.IsInf(a, -1) && math.IsInf(b, -1) {
		return true
	}
	return a == b
}

func cloneHistogram(h *metrics.Float64Histogram) *metrics.Float64Histogram {
	if h == nil {
		return nil
	}
	out := &metrics.Float64Histogram{
		Counts:  make([]uint64, len(h.Counts)),
		Buckets: make([]float64, len(h.Buckets)),
	}
	copy(out.Counts, h.Counts)
	copy(out.Buckets, h.Buckets)
	return out
}

func readGCMetrics() (pauses *metrics.Float64Histogram, cycles uint64, heapBytes uint64) {
	samples := []metrics.Sample{
		{Name: GCPauseMetricName},
		{Name: gcPauseFallbackMetricName},
		{Name: gcCyclesMetricName},
		{Name: heapObjectsMetricName},
	}
	metrics.Read(samples)
	if samples[0].Value.Kind() == metrics.KindFloat64Histogram {
		pauses = cloneHistogram(samples[0].Value.Float64Histogram())
	} else if samples[1].Value.Kind() == metrics.KindFloat64Histogram {
		pauses = cloneHistogram(samples[1].Value.Float64Histogram())
	}
	if samples[2].Value.Kind() == metrics.KindUint64 {
		cycles = samples[2].Value.Uint64()
	}
	if samples[3].Value.Kind() == metrics.KindUint64 {
		heapBytes = samples[3].Value.Uint64()
	}
	return pauses, cycles, heapBytes
}

// MeasureFrameLoop warms up fn for warmupFrames iterations, measures steady-state allocations per frame
// with testing.AllocsPerRun, and then executes measureFrames sustained frames while sampling
// runtime/metrics (/gc/pauses:seconds) for p99 and max GC STW pauses.
func MeasureFrameLoop(warmupFrames, measureFrames int, fn func()) FrameStats {
	if fn == nil {
		return FrameStats{}
	}
	if warmupFrames < 0 {
		warmupFrames = 0
	}
	if measureFrames < 1 {
		measureFrames = 1
	}
	for range warmupFrames {
		fn()
	}

	allocs := testing.AllocsPerRun(measureFrames, fn)

	runtime.GC()
	beforePauses, beforeCycles, beforeHeap := readGCMetrics()
	for range measureFrames {
		fn()
	}
	afterPauses, afterCycles, afterHeap := readGCMetrics()

	p99Us, maxUs, _ := GCPausePercentilesUs(beforePauses, afterPauses)
	var gcCycles uint64
	if afterCycles >= beforeCycles {
		gcCycles = afterCycles - beforeCycles
	}
	heapGrowth := int64(afterHeap) - int64(beforeHeap)

	return FrameStats{
		Frames:          measureFrames,
		AllocsPerFrame:  allocs,
		P99GCPauseUs:    p99Us,
		MaxGCPauseUs:    maxUs,
		GCCycles:        gcCycles,
		HeapGrowthBytes: heapGrowth,
	}
}

// ReportFrameMetrics publishes stats on b using the standard units that [ParseOutput] recognizes:
// "p99_gc_pause_us", "max_gc_pause_us", and "allocs/frame".
func ReportFrameMetrics(b *testing.B, stats FrameStats) {
	if b == nil {
		return
	}
	b.ReportMetric(stats.P99GCPauseUs, "p99_gc_pause_us")
	b.ReportMetric(stats.MaxGCPauseUs, "max_gc_pause_us")
	b.ReportMetric(stats.AllocsPerFrame, "allocs/frame")
}

// MeasureAndReportFrame runs [MeasureFrameLoop] with timer paused and reports the resulting
// GC-pause and allocation metrics on b. Call it after a benchmark's timed loop completes.
func MeasureAndReportFrame(b *testing.B, warmupFrames, measureFrames int, fn func()) FrameStats {
	if b != nil {
		b.StopTimer()
	}
	stats := MeasureFrameLoop(warmupFrames, measureFrames, fn)
	ReportFrameMetrics(b, stats)
	return stats
}

// CheckFrameBudget checks stats against budget's non-nil absolute ceilings and returns
// human-readable violation descriptions.
func CheckFrameBudget(stats FrameStats, budget FrameBudget) []string {
	var violations []string
	if budget.MaxAllocsPerFrame != nil {
		if math.IsNaN(stats.AllocsPerFrame) || math.IsInf(stats.AllocsPerFrame, 0) || stats.AllocsPerFrame < 0 {
			violations = append(violations, fmt.Sprintf("allocs/frame is not a finite, non-negative number (got %s)", formatNum(stats.AllocsPerFrame)))
		} else if stats.AllocsPerFrame > *budget.MaxAllocsPerFrame {
			violations = append(violations, fmt.Sprintf("allocs/frame exceeded budget (got %s, max %s)", formatNum(stats.AllocsPerFrame), formatNum(*budget.MaxAllocsPerFrame)))
		}
	}
	if budget.P99GCPauseUs != nil {
		if math.IsNaN(stats.P99GCPauseUs) || math.IsInf(stats.P99GCPauseUs, 0) || stats.P99GCPauseUs < 0 {
			violations = append(violations, fmt.Sprintf("p99_gc_pause_us is not a finite, non-negative number (got %s)", formatNum(stats.P99GCPauseUs)))
		} else if stats.P99GCPauseUs > *budget.P99GCPauseUs {
			violations = append(violations, fmt.Sprintf("p99_gc_pause_us exceeded budget (got %s us, max %s us)", formatNum(stats.P99GCPauseUs), formatNum(*budget.P99GCPauseUs)))
		}
	}
	if budget.MaxGCPauseUs != nil {
		if math.IsNaN(stats.MaxGCPauseUs) || math.IsInf(stats.MaxGCPauseUs, 0) || stats.MaxGCPauseUs < 0 {
			violations = append(violations, fmt.Sprintf("max_gc_pause_us is not a finite, non-negative number (got %s)", formatNum(stats.MaxGCPauseUs)))
		} else if stats.MaxGCPauseUs > *budget.MaxGCPauseUs {
			violations = append(violations, fmt.Sprintf("max_gc_pause_us exceeded budget (got %s us, max %s us)", formatNum(stats.MaxGCPauseUs), formatNum(*budget.MaxGCPauseUs)))
		}
	}
	return violations
}

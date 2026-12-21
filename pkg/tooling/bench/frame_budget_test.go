package bench_test

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"runtime/metrics"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/bench"
)

func floatPtr(v float64) *float64 { return &v }

func TestGCPausePercentilesUs(t *testing.T) {
	buckets := []float64{0, 0.0001, 0.0005, 0.001, 0.005, math.Inf(1)}
	before := &metrics.Float64Histogram{
		Buckets: buckets,
		Counts:  []uint64{10, 5, 2, 1, 0},
	}
	// Delta counts: [90, 8, 1, 1, 0] -> total 100 pauses.
	// 99th pause falls in bucket 2 ([0.0005, 0.001) => 1000 us), max in bucket 3 ([0.001, 0.005) => 5000 us).
	after := &metrics.Float64Histogram{
		Buckets: buckets,
		Counts:  []uint64{100, 13, 3, 2, 0},
	}
	p99, maxUs, count := bench.GCPausePercentilesUs(before, after)
	if count != 100 {
		t.Fatalf("count = %d, want 100", count)
	}
	if p99 != 1000 {
		t.Fatalf("p99 = %v us, want 1000", p99)
	}
	if maxUs != 5000 {
		t.Fatalf("maxUs = %v us, want 5000", maxUs)
	}

	// Unbounded top bucket (+Inf) falls back to finite lower bound (0.005s => 5000 us).
	afterInf := &metrics.Float64Histogram{
		Buckets: buckets,
		Counts:  []uint64{10, 5, 2, 1, 1},
	}
	p99, maxUs, count = bench.GCPausePercentilesUs(before, afterInf)
	if count != 1 || p99 != 5000 || maxUs != 5000 {
		t.Fatalf("top bucket: p99=%v max=%v count=%d, want 5000, 5000, 1", p99, maxUs, count)
	}

	// Equal histograms report zero pauses.
	p99, maxUs, count = bench.GCPausePercentilesUs(before, before)
	if count != 0 || p99 != 0 || maxUs != 0 {
		t.Fatalf("zero delta: p99=%v max=%v count=%d, want 0", p99, maxUs, count)
	}

	// Nil after or malformed bucket lengths return (0, 0, 0).
	if p, m, c := bench.GCPausePercentilesUs(nil, nil); p != 0 || m != 0 || c != 0 {
		t.Fatalf("nil histograms = (%v, %v, %d), want (0, 0, 0)", p, m, c)
	}
	extraBucket := &metrics.Float64Histogram{
		Buckets: []float64{0, 0.001, 0.002, 0.003},
		Counts:  []uint64{1, 2},
	}
	if p, m, c := bench.GCPausePercentilesUs(nil, extraBucket); p != 0 || m != 0 || c != 0 {
		t.Fatalf("extra bucket = (%v, %v, %d), want (0, 0, 0)", p, m, c)
	}

	// Nil before treats all counts in after as newly observed.
	if p, m, c := bench.GCPausePercentilesUs(nil, before); c != 18 || p != 5000 || m != 5000 {
		t.Fatalf("nil before = (%v, %v, %d), want (5000, 5000, 18)", p, m, c)
	}

	// Mismatched before/after bucket counts or boundaries return (0, 0, 0) instead of falling back to cumulative after.
	mismatchedLen := &metrics.Float64Histogram{
		Buckets: []float64{0, 0.001, math.Inf(1)},
		Counts:  []uint64{1, 1},
	}
	if p, m, c := bench.GCPausePercentilesUs(mismatchedLen, after); p != 0 || m != 0 || c != 0 {
		t.Fatalf("mismatched bucket count = (%v, %v, %d), want (0, 0, 0)", p, m, c)
	}
	mismatchedBounds := &metrics.Float64Histogram{
		Buckets: []float64{0, 0.0002, 0.0005, 0.001, 0.005, math.Inf(1)},
		Counts:  []uint64{10, 5, 2, 1, 0},
	}
	if p, m, c := bench.GCPausePercentilesUs(mismatchedBounds, after); p != 0 || m != 0 || c != 0 {
		t.Fatalf("mismatched bucket bounds = (%v, %v, %d), want (0, 0, 0)", p, m, c)
	}

	// -Inf underflow bucket ([-Inf, 0)) maps cleanly to 0 us.
	underflowBefore := &metrics.Float64Histogram{
		Buckets: []float64{math.Inf(-1), 0, 0.001, math.Inf(1)},
		Counts:  []uint64{1, 2, 0},
	}
	underflowAfter := &metrics.Float64Histogram{
		Buckets: []float64{math.Inf(-1), 0, 0.001, math.Inf(1)},
		Counts:  []uint64{5, 2, 0},
	}
	if p, m, c := bench.GCPausePercentilesUs(underflowBefore, underflowAfter); c != 4 || p != 0 || m != 0 {
		t.Fatalf("underflow bucket = (%v, %v, %d), want (0, 0, 4)", p, m, c)
	}

	// Non-monotonic counts (after < before) are ignored safely.
	if p, m, c := bench.GCPausePercentilesUs(after, before); p != 0 || m != 0 || c != 0 {
		t.Fatalf("non-monotonic counts = (%v, %v, %d), want (0, 0, 0)", p, m, c)
	}

	// Huge uint64 deltas saturate without wrapping to 0.
	overflowAfter := &metrics.Float64Histogram{
		Buckets: []float64{0, 0.001, 0.002, math.Inf(1)},
		Counts:  []uint64{math.MaxUint64 - 5, 100, 0},
	}
	if p, m, c := bench.GCPausePercentilesUs(nil, overflowAfter); c != math.MaxUint64 || p != 1000 || m != 2000 {
		t.Fatalf("overflowing counts = (%v, %v, %d), want (1000, 2000, MaxUint64)", p, m, c)
	}
}

func TestMeasureFrameLoopAndCheckFrameBudget(t *testing.T) {
	sum := 0
	stats := bench.MeasureFrameLoop(4, 30, func() {
		sum++
	})
	if stats.Frames != 30 {
		t.Fatalf("Frames = %d, want 30", stats.Frames)
	}
	if stats.AllocsPerFrame != 0 {
		t.Fatalf("AllocsPerFrame = %v, want 0", stats.AllocsPerFrame)
	}
	budget := bench.FrameBudget{
		MaxAllocsPerFrame: floatPtr(0),
		P99GCPauseUs:      floatPtr(5000),
		MaxGCPauseUs:      floatPtr(10000),
	}
	if violations := bench.CheckFrameBudget(stats, budget); len(violations) != 0 {
		t.Fatalf("expected zero violations, got %v", violations)
	}

	over := bench.FrameStats{
		Frames:         60,
		AllocsPerFrame: 3,
		P99GCPauseUs:   6200,
		MaxGCPauseUs:   14500,
	}
	violations := bench.CheckFrameBudget(over, budget)
	if len(violations) != 3 {
		t.Fatalf("got %d violations (%v), want 3", len(violations), violations)
	}
	joined := strings.Join(violations, "\n")
	for _, want := range []string{
		"allocs/frame exceeded budget (got 3, max 0)",
		"p99_gc_pause_us exceeded budget (got 6200 us, max 5000 us)",
		"max_gc_pause_us exceeded budget (got 14500 us, max 10000 us)",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("violations missing %q:\n%s", want, joined)
		}
	}
}

func TestFrameBudgetYAMLDecodeEncodeAndEvaluate(t *testing.T) {
	rawYAML := `version: 1
note: Steady-state 3D frame loop baseline.
max_regression_pct: {ns_per_op: 15, bytes_per_op: 25, allocs_per_op: 25}
frame_budget: {p99_gc_pause_us: 2000, max_gc_pause_us: 5000, max_allocs_per_frame: 0}
benchmarks:
  BenchmarkFrameA: {ns_per_op: 50000, bytes_per_op: 0, allocs_per_op: 0}
  BenchmarkFrameB: {ns_per_op: 100000, bytes_per_op: 128, allocs_per_op: 2, p99_gc_pause_us: 1500, max_gc_pause_us: 3000, max_allocs_per_frame: 2}
`
	b, err := bench.Decode([]byte(rawYAML))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	encoded, err := b.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if string(encoded) != rawYAML {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", encoded, rawYAML)
	}

	// ParseOutput extracts custom GC pause and allocs/frame metrics as medians.
	output := strings.Join([]string{
		"cpu: Test CPU",
		"BenchmarkFrameA-8  100  50000 ns/op  0 B/op  0 allocs/op  0 allocs/frame  200 max_gc_pause_us  100 p99_gc_pause_us",
		"BenchmarkFrameA-8  100  51000 ns/op  0 B/op  0 allocs/op  0 allocs/frame  400 max_gc_pause_us  150 p99_gc_pause_us",
		"BenchmarkFrameA-8  100  49000 ns/op  0 B/op  0 allocs/op  0 allocs/frame  900 max_gc_pause_us  300 p99_gc_pause_us",
		"BenchmarkFrameB-8  100 100000 ns/op 128 B/op 2 allocs/op  2 allocs/frame 2500 max_gc_pause_us 1200 p99_gc_pause_us",
	}, "\n")
	run, err := bench.ParseOutput(strings.NewReader(output))
	if err != nil {
		t.Fatalf("ParseOutput: %v", err)
	}
	gotA := run.Benchmarks["BenchmarkFrameA"]
	if gotA.P99GCPauseUs == nil || *gotA.P99GCPauseUs != 150 || gotA.MaxGCPauseUs == nil || *gotA.MaxGCPauseUs != 400 || gotA.MaxAllocsPerFrame == nil || *gotA.MaxAllocsPerFrame != 0 {
		t.Fatalf("BenchmarkFrameA parsed = %+v", gotA)
	}

	rep := bench.Evaluate(b, run)
	if !rep.Passed() {
		t.Fatalf("expected PASS, got:\n%s", rep)
	}
	if !strings.Contains(rep.String(), "p99_gc_us: 150.0 (max 2000)") || !strings.Contains(rep.String(), "max_gc_us: 400.0 (max 5000)") {
		t.Fatalf("report missing GC columns:\n%s", rep)
	}

	// Breach per-benchmark p99_gc_pause_us (1500), max_gc_pause_us (3000), and top-level max_allocs_per_frame (0).
	badOut := strings.Join([]string{
		"BenchmarkFrameA-8  100  50000 ns/op   0 B/op  0 allocs/op  1 allocs/frame  100 max_gc_pause_us   50 p99_gc_pause_us",
		"BenchmarkFrameB-8  100 100000 ns/op 128 B/op  2 allocs/op  2 allocs/frame 3500 max_gc_pause_us 1600 p99_gc_pause_us",
	}, "\n")
	badRun, err := bench.ParseOutput(strings.NewReader(badOut))
	if err != nil {
		t.Fatalf("ParseOutput(bad): %v", err)
	}
	badRep := bench.Evaluate(b, badRun)
	if badRep.Passed() || badRep.Failed() != 2 {
		t.Fatalf("expected 2 failures, got:\n%s", badRep)
	}
	text := badRep.String()
	for _, want := range []string{
		"allocs/frame exceeded budget (got 1, max 0)",
		"p99_gc_pause_us exceeded budget (got 1600 us, max 1500 us)",
		"max_gc_pause_us exceeded budget (got 3500 us, max 3000 us)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("report missing %q:\n%s", want, text)
		}
	}

	// Missing GC pause metric on a budgeted benchmark fails instead of silently passing.
	missingGCOut := "BenchmarkFrameA-8 100 50000 ns/op 0 B/op 0 allocs/op\nBenchmarkFrameB-8 100 100000 ns/op 128 B/op 2 allocs/op\n"
	missingRun, err := bench.ParseOutput(strings.NewReader(missingGCOut))
	if err != nil {
		t.Fatalf("ParseOutput(missing): %v", err)
	}
	missingRep := bench.Evaluate(b, missingRun)
	if missingRep.Passed() || !strings.Contains(missingRep.String(), "p99_gc_pause_us not reported by benchmark") {
		t.Fatalf("expected missing GC metric failure, got:\n%s", missingRep)
	}

	// Update preserves explicit per-benchmark ceilings, keeps nil ceilings nil so top-level
	// frame_budget is not overridden by measured 0s, and leaves new entries' ceilings nil.
	runWithNew := bench.Run{
		CPU: "Test CPU",
		Benchmarks: map[string]bench.Metrics{
			"BenchmarkFrameA": {NsPerOp: 48000, BytesPerOp: 0, AllocsPerOp: 0, P99GCPauseUs: floatPtr(0), MaxGCPauseUs: floatPtr(0), MaxAllocsPerFrame: floatPtr(0)},
			"BenchmarkFrameB": {NsPerOp: 99000, BytesPerOp: 128, AllocsPerOp: 2, P99GCPauseUs: floatPtr(0), MaxGCPauseUs: floatPtr(0), MaxAllocsPerFrame: floatPtr(0)},
			"BenchmarkFrameC": {NsPerOp: 12000, BytesPerOp: 0, AllocsPerOp: 0, P99GCPauseUs: floatPtr(0), MaxGCPauseUs: floatPtr(0), MaxAllocsPerFrame: floatPtr(0)},
		},
	}
	b.Update(runWithNew)
	if a := b.Benchmarks["BenchmarkFrameA"]; a.P99GCPauseUs != nil || a.MaxGCPauseUs != nil || a.MaxAllocsPerFrame != nil {
		t.Fatalf("Update overrode nil per-benchmark ceilings on BenchmarkFrameA: %+v", a)
	}
	if bb := b.Benchmarks["BenchmarkFrameB"]; bb.P99GCPauseUs == nil || *bb.P99GCPauseUs != 1500 || bb.MaxGCPauseUs == nil || *bb.MaxGCPauseUs != 3000 || bb.MaxAllocsPerFrame == nil || *bb.MaxAllocsPerFrame != 2 {
		t.Fatalf("Update altered explicit per-benchmark ceilings on BenchmarkFrameB: %+v", bb)
	}
	if c := b.Benchmarks["BenchmarkFrameC"]; c.P99GCPauseUs != nil || c.MaxGCPauseUs != nil || c.MaxAllocsPerFrame != nil {
		t.Fatalf("Update copied measured GC/frame values into new benchmark ceilings on BenchmarkFrameC: %+v", c)
	}
}

func TestReportStringShowsFallbackAllocsPerOpForAllocsPerFrame(t *testing.T) {
	b, err := bench.Decode([]byte(`version: 1
max_regression_pct: {ns_per_op: 25, bytes_per_op: 25, allocs_per_op: 25}
frame_budget: {max_allocs_per_frame: 0}
benchmarks:
  BenchmarkNoMetric: {ns_per_op: 1000, bytes_per_op: 0, allocs_per_op: 0}
`))
	if err != nil {
		t.Fatal(err)
	}
	run, err := bench.ParseOutput(strings.NewReader("BenchmarkNoMetric-8 100 1000 ns/op 64 B/op 3 allocs/op\n"))
	if err != nil {
		t.Fatal(err)
	}
	rep := bench.Evaluate(b, run)
	if rep.Passed() {
		t.Fatalf("expected failure on allocs/frame fallback, got:\n%s", rep)
	}
	out := rep.String()
	if !strings.Contains(out, "allocs/frame: 3.0 (max 0)") || !strings.Contains(out, "allocs/frame exceeded budget (got 3, max 0)") {
		t.Fatalf("Report.String should render evaluated AllocsPerOp fallback, got:\n%s", out)
	}
}

func TestDecodeRefusesInvalidFrameBudget(t *testing.T) {
	limits := "max_regression_pct: {ns_per_op: 25, bytes_per_op: 25, allocs_per_op: 25}\n"
	for name, tc := range map[string]struct{ text, want string }{
		"empty frame_budget":      {"version: 1\n" + limits + "frame_budget: {}\nbenchmarks: {}\n", "at least one ceiling"},
		"negative p99":            {"version: 1\n" + limits + "frame_budget: {p99_gc_pause_us: -1}\nbenchmarks: {}\n", "finite number of at least 0"},
		"nan in frame_budget":     {"version: 1\n" + limits + "frame_budget: {p99_gc_pause_us: .nan}\nbenchmarks: {}\n", "finite number of at least 0"},
		"inf in frame_budget":     {"version: 1\n" + limits + "frame_budget: {max_gc_pause_us: .inf}\nbenchmarks: {}\n", "finite number of at least 0"},
		"unknown in frame_budget": {"version: 1\n" + limits + "frame_budget: {p99_gc_pause_us: 100, extra: 1}\nbenchmarks: {}\n", `unknown field "extra"`},
		"unknown in limits":       {"version: 1\nmax_regression_pct: {ns_per_op: 25, bytes_per_op: 25, allocs_per_op: 25, max_gc_pause_us: 100}\nbenchmarks: {}\n", `unknown field "max_gc_pause_us"`},
		"negative per-bench cap":  {"version: 1\n" + limits + "benchmarks:\n  BenchmarkA: {ns_per_op: 1, bytes_per_op: 0, allocs_per_op: 0, max_gc_pause_us: -5}\n", "finite number of at least 0"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := bench.Decode([]byte(tc.text)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Decode err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestRepositoryRender3DFrameBaselineRoundTrips(t *testing.T) {
	path := filepath.Join("..", "..", "..", "tools", "benchmarks", "render3d-frame-baseline.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := bench.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if b.FrameBudget == nil || b.FrameBudget.P99GCPauseUs == nil || b.FrameBudget.MaxGCPauseUs == nil {
		t.Fatalf("%s must define frame_budget p99_gc_pause_us and max_gc_pause_us", path)
	}
	if len(b.Benchmarks) != 4 {
		t.Fatalf("%s has %d benchmarks, want 4", path, len(b.Benchmarks))
	}
	again, err := b.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again, data) {
		t.Fatalf("round-trip changed %s:\n%s", path, again)
	}
}

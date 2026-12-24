package bench_test

import (
	"bytes"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/bench"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

const sampleFile = `version: 1
note: Update with go tool game bench -update.
cpu: AMD EPYC 9R45 96-Core Processor
max_regression_pct: {ns_per_op: 25, bytes_per_op: 30, allocs_per_op: 12.5}
benchmarks:
  BenchmarkBatchDraw1000: {ns_per_op: 3500000, bytes_per_op: 80128, allocs_per_op: 1000}
  BenchmarkRaycast: {ns_per_op: 420.5, bytes_per_op: 0, allocs_per_op: 0}
`

func TestDecodeReadsEveryField(t *testing.T) {
	b, err := bench.Decode([]byte(sampleFile))
	if err != nil {
		t.Fatal(err)
	}
	want := &bench.Baseline{
		Version: 1,
		Note:    "Update with go tool game bench -update.",
		CPU:     "AMD EPYC 9R45 96-Core Processor",
		Limits:  bench.Limits{NsPerOp: 25, BytesPerOp: 30, AllocsPerOp: 12.5},
		Benchmarks: map[string]bench.Metrics{
			"BenchmarkBatchDraw1000": {NsPerOp: 3500000, BytesPerOp: 80128, AllocsPerOp: 1000},
			"BenchmarkRaycast":       {NsPerOp: 420.5},
		},
	}
	if !reflect.DeepEqual(b, want) {
		t.Fatalf("Decode = %+v, want %+v", b, want)
	}
}

func TestEncodeRoundTripsByteForByte(t *testing.T) {
	b, err := bench.Decode([]byte(sampleFile))
	if err != nil {
		t.Fatal(err)
	}
	got, err := b.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != sampleFile {
		t.Fatalf("Encode changed the file:\n got:\n%s\nwant:\n%s", got, sampleFile)
	}
}

func TestEvaluateStrictFailsUnbaselinedBenchmark(t *testing.T) {
	b := bench.NewBaseline()
	b.Update(bench.Run{Benchmarks: map[string]bench.Metrics{"BenchmarkKnown": {NsPerOp: 10}}})
	measured := bench.Run{Benchmarks: map[string]bench.Metrics{"BenchmarkKnown": {NsPerOp: 10}, "BenchmarkNew": {NsPerOp: 10}}}
	if report := bench.Evaluate(b, measured); !report.Passed() {
		t.Fatal("non-strict report unexpectedly failed")
	}
	report := bench.EvaluateStrict(b, measured)
	if report.Passed() || report.Failed() != 1 || len(report.Results) != 2 || !strings.Contains(report.String(), "[FAIL] BenchmarkNew") {
		t.Fatalf("strict report=%+v\n%s", report, report.String())
	}
}

func TestEncodeSortsBenchmarksAndWritesPlainNumbers(t *testing.T) {
	b := bench.NewBaseline()
	b.Update(bench.Run{Benchmarks: map[string]bench.Metrics{
		"BenchmarkZ": {NsPerOp: 1e7, BytesPerOp: math.Copysign(0, -1), AllocsPerOp: 2},
		"BenchmarkA": {NsPerOp: 0.25, BytesPerOp: 16, AllocsPerOp: 1},
	}})
	first, err := b.Encode()
	if err != nil {
		t.Fatal(err)
	}
	want := `version: 1
max_regression_pct: {ns_per_op: 25, bytes_per_op: 25, allocs_per_op: 25}
benchmarks:
  BenchmarkA: {ns_per_op: 0.25, bytes_per_op: 16, allocs_per_op: 1}
  BenchmarkZ: {ns_per_op: 10000000, bytes_per_op: 0, allocs_per_op: 2}
`
	if string(first) != want {
		t.Fatalf("Encode:\n%s\nwant:\n%s", first, want)
	}
	for range 5 {
		again, err := b.Encode()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(again, first) {
			t.Fatalf("Encode is not deterministic:\n%s\nthen:\n%s", first, again)
		}
	}
}

func TestDecodeRefusesBadFiles(t *testing.T) {
	limits := "max_regression_pct: {ns_per_op: 25, bytes_per_op: 25, allocs_per_op: 25}\n"
	for name, tc := range map[string]struct{ text, want string }{
		"empty":           {"", "empty baseline"},
		"no version":      {limits, "unsupported version 0"},
		"other version":   {"version: 2\n" + limits, "unsupported version 2"},
		"unknown key":     {"version: 1\n" + limits + "extra: 1\n", `unknown field "extra"`},
		"unknown metric":  {"version: 1\n" + limits + "benchmarks:\n  BenchmarkA: {ns_per_op: 1, bytes_per_op: 1, allocs_per_op: 1, mb_per_s: 3}\n", `unknown field "mb_per_s"`},
		"no limits":       {"version: 1\nbenchmarks: {}\n", "max_regression_pct is empty"},
		"missing limit":   {"version: 1\nmax_regression_pct: {ns_per_op: 25, bytes_per_op: 25}\n", "max_regression_pct has no allocs_per_op"},
		"zero limit":      {"version: 1\nmax_regression_pct: {ns_per_op: 0, bytes_per_op: 25, allocs_per_op: 25}\n", "must be a positive number"},
		"missing metric":  {"version: 1\n" + limits + "benchmarks:\n  BenchmarkA: {ns_per_op: 1, allocs_per_op: 1}\n", "BenchmarkA has no bytes_per_op"},
		"negative metric": {"version: 1\n" + limits + "benchmarks:\n  BenchmarkA: {ns_per_op: -1, bytes_per_op: 1, allocs_per_op: 1}\n", "finite number of at least 0"},
		"nan metric":      {"version: 1\n" + limits + "benchmarks:\n  BenchmarkA: {ns_per_op: .nan, bytes_per_op: 1, allocs_per_op: 1}\n", "finite number of at least 0"},
		"bad name":        {"version: 1\n" + limits + "benchmarks:\n  TestA: {ns_per_op: 1, bytes_per_op: 1, allocs_per_op: 1}\n", "not a benchmark name"},
		"trailing doc":    {"version: 1\n" + limits + "---\nversion: 1\n", "trailing YAML document"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := bench.Decode([]byte(tc.text))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Decode error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

func TestSaveFileAndLoadFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "baseline.yaml")
	b, err := bench.Decode([]byte(sampleFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := bench.SaveFile(path, b); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != sampleFile {
		t.Fatalf("saved:\n%s\nwant:\n%s", data, sampleFile)
	}
	again, err := bench.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, b) {
		t.Fatalf("LoadFile = %+v, want %+v", again, b)
	}
	if _, err := bench.LoadFile(filepath.Join(t.TempDir(), "missing.yaml")); err == nil || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("LoadFile of a missing file = %v, want a not-exist error", err)
	}
}

func TestParseOutputTakesMediansFromGoAndNSGoOutput(t *testing.T) {
	raw := `goos: linux
goarch: amd64
BenchmarkBatchDraw1000-10          10000            110000 ns/op             512 B/op          2 allocs/op
BenchmarkBatchDraw1000-10          10000            100000 ns/op             512 B/op          2 allocs/op
  ✓ BenchmarkBatchDraw1000-10 44 130000 ns/op 512 B/op 2 allocs/op
BenchmarkRaycast-10              2000000               420.5 ns/op             0 B/op          0 allocs/op
BenchmarkRaycast-10              2000000               421.5 ns/op             0 B/op          0 allocs/op
BenchmarkNoMem-10                1000                  7 ns/op
BenchmarkTooShort-10 12
BenchmarkNotANumber-10 lots 5 ns/op
BenchmarkNoNs-10 100 5 MB/s
Benchmark/sub-case-10 100 9 ns/op 1 B/op 1 allocs/op
  ✓ 3 passed, 0 failed, 0 skipped
PASS
`
	got, err := bench.ParseOutput(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bench.Metrics{
		"BenchmarkBatchDraw1000": {NsPerOp: 110000, BytesPerOp: 512, AllocsPerOp: 2},
		"BenchmarkRaycast":       {NsPerOp: 421, BytesPerOp: 0, AllocsPerOp: 0},
		"BenchmarkNoMem":         {NsPerOp: 7},
		"Benchmark/sub-case":     {NsPerOp: 9, BytesPerOp: 1, AllocsPerOp: 1},
	}
	if got.CPU != "" || !reflect.DeepEqual(got.Benchmarks, want) {
		t.Fatalf("ParseOutput = %+v, want %+v and no CPU", got, want)
	}
}

func TestParseOutputCPUSuffixHandling(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want map[string]bench.Metrics
	}{
		{
			name: "1-CPU numeric sub-benchmarks stay separate",
			raw: `goos: linux
goarch: amd64
pkg: example.com/decode
cpu: Intel(R) Xeon(R) CPU
BenchmarkDecode/size-1024    1000000    100 ns/op    64 B/op    1 allocs/op
BenchmarkDecode/size-4096     200000    900 ns/op   256 B/op    2 allocs/op
BenchmarkDecode/size-1024    1000000    120 ns/op    64 B/op    1 allocs/op
BenchmarkDecode/size-4096     200000    940 ns/op   256 B/op    2 allocs/op
PASS
ok  	example.com/decode	1.234s
`,
			want: map[string]bench.Metrics{
				"BenchmarkDecode/size-1024": {NsPerOp: 110, BytesPerOp: 64, AllocsPerOp: 1},
				"BenchmarkDecode/size-4096": {NsPerOp: 920, BytesPerOp: 256, AllocsPerOp: 2},
			},
		},
		{
			name: "8-CPU numeric sub-benchmarks produce same keys as 1-CPU",
			raw: `goos: linux
goarch: amd64
pkg: example.com/decode
cpu: Intel(R) Xeon(R) CPU
BenchmarkDecode/size-1024-8  1000000    100 ns/op    64 B/op    1 allocs/op
BenchmarkDecode/size-4096-8   200000    900 ns/op   256 B/op    2 allocs/op
BenchmarkDecode/size-1024-8  1000000    120 ns/op    64 B/op    1 allocs/op
BenchmarkDecode/size-4096-8   200000    940 ns/op   256 B/op    2 allocs/op
PASS
ok  	example.com/decode	1.234s
`,
			want: map[string]bench.Metrics{
				"BenchmarkDecode/size-1024": {NsPerOp: 110, BytesPerOp: 64, AllocsPerOp: 1},
				"BenchmarkDecode/size-4096": {NsPerOp: 920, BytesPerOp: 256, AllocsPerOp: 2},
			},
		},
		{
			name: "1-CPU plain benchmark protects single numeric sub-benchmark",
			raw: `BenchmarkRaycast             2000000    420 ns/op     0 B/op    0 allocs/op
BenchmarkFoo/size-64          100000    100 ns/op    64 B/op    1 allocs/op
`,
			want: map[string]bench.Metrics{
				"BenchmarkRaycast":     {NsPerOp: 420},
				"BenchmarkFoo/size-64": {NsPerOp: 100, BytesPerOp: 64, AllocsPerOp: 1},
			},
		},
		{
			name: "1-CPU single sub-benchmark ending in -1 is never stripped",
			raw:  "BenchmarkBar/step-1          100000     50 ns/op     8 B/op    1 allocs/op\n",
			want: map[string]bench.Metrics{
				"BenchmarkBar/step-1": {NsPerOp: 50, BytesPerOp: 8, AllocsPerOp: 1},
			},
		},
		{
			name: "1-CPU single sub-benchmark ending in -0 or leading zero is never stripped",
			raw: `BenchmarkBar/step-0          100000     12 ns/op
BenchmarkBar/step-08         100000     34 ns/op
`,
			want: map[string]bench.Metrics{
				"BenchmarkBar/step-0":  {NsPerOp: 12},
				"BenchmarkBar/step-08": {NsPerOp: 34},
			},
		},
		{
			name: "1-CPU verbose single sub-benchmark ending in -64 keeps suffix",
			raw: `goos: darwin
goarch: arm64
pkg: example.com/foo
cpu: Apple M2 Max
BenchmarkFoo
BenchmarkFoo/size-64
BenchmarkFoo/size-64         100000     88 ns/op    32 B/op    1 allocs/op
PASS
ok  	example.com/foo	0.312s
`,
			want: map[string]bench.Metrics{
				"BenchmarkFoo/size-64": {NsPerOp: 88, BytesPerOp: 32, AllocsPerOp: 1},
			},
		},
		{
			name: "1-CPU === RUN verbose single sub-benchmark ending in -64 keeps suffix",
			raw: `=== RUN   BenchmarkFoo
=== RUN   BenchmarkFoo/size-64
BenchmarkFoo/size-64         100000     88 ns/op
`,
			want: map[string]bench.Metrics{
				"BenchmarkFoo/size-64": {NsPerOp: 88},
			},
		},
		{
			name: "64-CPU verbose single sub-benchmark strips -64",
			raw: `goos: linux
goarch: amd64
pkg: example.com/foo
BenchmarkFoo
BenchmarkFoo/size
BenchmarkFoo/size-64         100000     88 ns/op
PASS
`,
			want: map[string]bench.Metrics{
				"BenchmarkFoo/size": {NsPerOp: 88},
			},
		},
		{
			name: "multi-CPU -4 with BenchmarkFoo-2-4 strips only trailing -4",
			raw: `BenchmarkFoo-2-4             100000     75 ns/op    16 B/op    1 allocs/op
BenchmarkBar/step-1-4        100000     50 ns/op     8 B/op    1 allocs/op
`,
			want: map[string]bench.Metrics{
				"BenchmarkFoo-2":      {NsPerOp: 75, BytesPerOp: 16, AllocsPerOp: 1},
				"BenchmarkBar/step-1": {NsPerOp: 50, BytesPerOp: 8, AllocsPerOp: 1},
			},
		},
		{
			name: "multi-CPU -16 strips uniform -16 across sub-benchmarks",
			raw: `  ✓ BenchmarkFoo/size-64-16 1000 100 ns/op 64 B/op 1 allocs/op
  ✓ BenchmarkBar/step-1-16 1000 50 ns/op 8 B/op 1 allocs/op
  2 passed, 0 failed, 0 skipped
`,
			want: map[string]bench.Metrics{
				"BenchmarkFoo/size-64": {NsPerOp: 100, BytesPerOp: 64, AllocsPerOp: 1},
				"BenchmarkBar/step-1":  {NsPerOp: 50, BytesPerOp: 8, AllocsPerOp: 1},
			},
		},
		{
			name: "multi-cpu list -cpu=1,4 never merges distinct full names",
			raw: `BenchmarkFoo                 100000    100 ns/op
BenchmarkFoo-4               100000     40 ns/op
`,
			want: map[string]bench.Metrics{
				"BenchmarkFoo":   {NsPerOp: 100},
				"BenchmarkFoo-4": {NsPerOp: 40},
			},
		},
		{
			name: "multi-cpu list -cpu=4,8 never merges distinct full names",
			raw: `BenchmarkFoo-4               100000     40 ns/op
BenchmarkFoo-8               100000     25 ns/op
`,
			want: map[string]bench.Metrics{
				"BenchmarkFoo-4": {NsPerOp: 40},
				"BenchmarkFoo-8": {NsPerOp: 25},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := bench.ParseOutput(strings.NewReader(tc.raw))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Benchmarks, tc.want) {
				t.Fatalf("ParseOutput = %+v, want %+v", got.Benchmarks, tc.want)
			}
		})
	}
}

func TestParseOutputRealGoTest1CPUAnd8CPUKeysMatch(t *testing.T) {
	oneCPU := "goos: darwin\n" +
		"goarch: arm64\n" +
		"pkg: github.com/nsgo-dev/nsgo-game/pkg/tooling/bench\n" +
		"cpu: Apple M2 Max\n" +
		"BenchmarkDecode/size-64\t 1000000\t       120.5 ns/op\t      64 B/op\t       1 allocs/op\n" +
		"BenchmarkDecode/size-1024\t  200000\t       480.0 ns/op\t    1024 B/op\t       1 allocs/op\n" +
		"BenchmarkDecode/size-4096\t   50000\t      1920.0 ns/op\t    4096 B/op\t       1 allocs/op\n" +
		"BenchmarkBar/step-1\t 5000000\t        42.0 ns/op\t       0 B/op\t       0 allocs/op\n" +
		"BenchmarkPlain\t 5000000\t        15.0 ns/op\t       0 B/op\t       0 allocs/op\n" +
		"PASS\n" +
		"ok  \tgithub.com/nsgo-dev/nsgo-game/pkg/tooling/bench\t2.418s\n"

	eightCPU := "goos: darwin\n" +
		"goarch: arm64\n" +
		"pkg: github.com/nsgo-dev/nsgo-game/pkg/tooling/bench\n" +
		"cpu: Apple M2 Max\n" +
		"BenchmarkDecode/size-64-8\t 1000000\t       120.5 ns/op\t      64 B/op\t       1 allocs/op\n" +
		"BenchmarkDecode/size-1024-8\t  200000\t       480.0 ns/op\t    1024 B/op\t       1 allocs/op\n" +
		"BenchmarkDecode/size-4096-8\t   50000\t      1920.0 ns/op\t    4096 B/op\t       1 allocs/op\n" +
		"BenchmarkBar/step-1-8\t 5000000\t        42.0 ns/op\t       0 B/op\t       0 allocs/op\n" +
		"BenchmarkPlain-8\t 5000000\t        15.0 ns/op\t       0 B/op\t       0 allocs/op\n" +
		"PASS\n" +
		"ok  \tgithub.com/nsgo-dev/nsgo-game/pkg/tooling/bench\t2.104s\n"

	got1, err := bench.ParseOutput(strings.NewReader(oneCPU))
	if err != nil {
		t.Fatal(err)
	}
	got8, err := bench.ParseOutput(strings.NewReader(eightCPU))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got1, got8) {
		t.Fatalf("1-CPU and 8-CPU parsed outputs differ:\n1-CPU: %+v\n8-CPU: %+v", got1, got8)
	}
	if got1.CPU != "Apple M2 Max" {
		t.Fatalf("CPU = %q, want the cpu: header's Apple M2 Max", got1.CPU)
	}
	if len(got1.Benchmarks) != 5 {
		t.Fatalf("got %d benchmarks, want 5: %+v", len(got1.Benchmarks), got1.Benchmarks)
	}
	for _, key := range []string{
		"BenchmarkDecode/size-64",
		"BenchmarkDecode/size-1024",
		"BenchmarkDecode/size-4096",
		"BenchmarkBar/step-1",
		"BenchmarkPlain",
	} {
		if _, ok := got1.Benchmarks[key]; !ok {
			t.Errorf("missing expected key %q in %+v", key, got1)
		}
	}
}

func TestEvaluatePassesWithinLimitsAndFailsOnRegression(t *testing.T) {
	b := bench.NewBaseline()
	b.Update(bench.Run{Benchmarks: map[string]bench.Metrics{
		"BenchmarkDraw":    {NsPerOp: 100000, BytesPerOp: 100, AllocsPerOp: 4},
		"BenchmarkRaycast": {NsPerOp: 500},
	}})

	ok := bench.Evaluate(b, bench.Run{Benchmarks: map[string]bench.Metrics{
		"BenchmarkDraw":    {NsPerOp: 120000, BytesPerOp: 125, AllocsPerOp: 5},
		"BenchmarkRaycast": {NsPerOp: 400},
		"BenchmarkNew":     {NsPerOp: 1},
	}})
	if !ok.Passed() || ok.Failed() != 0 {
		t.Fatalf("expected a pass within the limits:\n%s", ok)
	}
	if !reflect.DeepEqual(ok.New, []string{"BenchmarkNew"}) {
		t.Fatalf("New = %v, want [BenchmarkNew]", ok.New)
	}
	if !strings.Contains(ok.String(), "[NEW ] BenchmarkNew") {
		t.Fatalf("report does not list the new benchmark:\n%s", ok)
	}

	slow := bench.Evaluate(b, bench.Run{Benchmarks: map[string]bench.Metrics{
		"BenchmarkDraw":    {NsPerOp: 160000, BytesPerOp: 100, AllocsPerOp: 4},
		"BenchmarkRaycast": {NsPerOp: 500, AllocsPerOp: 1},
	}})
	if slow.Passed() || slow.Failed() != 2 {
		t.Fatalf("expected two failures:\n%s", slow)
	}
	draw, raycast := slow.Results[0], slow.Results[1]
	if draw.Name != "BenchmarkDraw" || len(draw.Regressions) != 1 || !strings.Contains(draw.Regressions[0], "ns/op regressed by +60.0%") {
		t.Fatalf("BenchmarkDraw = %+v", draw)
	}
	if raycast.Name != "BenchmarkRaycast" || !math.IsInf(raycast.Delta.AllocsPerOp, 1) || !strings.Contains(raycast.Regressions[0], "allocs/op regressed by +inf%") {
		t.Fatalf("BenchmarkRaycast = %+v", raycast)
	}
	if s := slow.String(); !strings.Contains(s, "[FAIL] BenchmarkDraw") || !strings.Contains(s, "-> ns/op regressed") {
		t.Fatalf("report:\n%s", s)
	}
}

func TestParseOutputReadsTheCPUHeader(t *testing.T) {
	for _, tc := range []struct {
		name, raw, want string
	}{
		{"go test", "goos: linux\ngoarch: amd64\npkg: example.com/a\ncpu: Intel(R) Xeon(R) 6975P-C\nBenchmarkA-4 10 5 ns/op\n", "Intel(R) Xeon(R) 6975P-C"},
		{"every package on one CPU", "cpu: AMD EPYC 9R45 96-Core Processor  \nBenchmarkA-4 10 5 ns/op\ncpu: AMD EPYC 9R45 96-Core Processor\nBenchmarkB-4 10 5 ns/op\n", "AMD EPYC 9R45 96-Core Processor"},
		{"packages on different CPUs", "cpu: AMD EPYC 9R45 96-Core Processor\nBenchmarkA-4 10 5 ns/op\ncpu: Intel(R) Xeon(R) 6975P-C\nBenchmarkB-4 10 5 ns/op\ncpu: AMD EPYC 9R45 96-Core Processor\n", ""},
		{"no header", "BenchmarkA-4 10 5 ns/op\n", ""},
	} {
		got, err := bench.ParseOutput(strings.NewReader(tc.raw))
		if err != nil {
			t.Fatal(err)
		}
		if got.CPU != tc.want {
			t.Errorf("%s: CPU = %q, want %q", tc.name, got.CPU, tc.want)
		}
	}
}

func TestEvaluateComparesTimesOnlyOnTheBaselineCPU(t *testing.T) {
	const epyc, xeon = "AMD EPYC 9R45 96-Core Processor", "Intel(R) Xeon(R) 6975P-C"
	b := bench.NewBaseline()
	b.Update(bench.Run{CPU: epyc, Benchmarks: map[string]bench.Metrics{"BenchmarkDraw": {NsPerOp: 1000, BytesPerOp: 64, AllocsPerOp: 2}}})
	if b.CPU != epyc {
		t.Fatalf("Update recorded CPU %q, want %q", b.CPU, epyc)
	}
	slower := map[string]bench.Metrics{"BenchmarkDraw": {NsPerOp: 1600, BytesPerOp: 64, AllocsPerOp: 2}}

	// The same CPU 60% slower is a regression.
	same := bench.Evaluate(b, bench.Run{CPU: epyc, Benchmarks: slower})
	if same.Passed() || same.TimesNotCompared || !strings.Contains(same.String(), "ns/op regressed by +60.0%") || strings.Contains(same.String(), "not compared") {
		t.Fatalf("60%% slower on the baseline's CPU:\n%s", same)
	}

	// Another CPU, or one the run does not name, reports the time without holding it to the limit.
	for _, cpu := range []string{xeon, ""} {
		other := bench.Evaluate(b, bench.Run{CPU: cpu, Benchmarks: slower})
		if !other.Passed() || !other.TimesNotCompared || other.BaselineCPU != epyc || other.CPU != cpu {
			t.Fatalf("60%% slower on CPU %q failed:\n%s", cpu, other)
		}
		if d := other.Results[0].Delta.NsPerOp; !(math.Abs(d-60) <= 1e-9) {
			t.Fatalf("ns/op delta = %v, want 60", d)
		}
		run := `"` + cpu + `"`
		if cpu == "" {
			run = "an unnamed CPU"
		}
		if want := `ns/op not compared: the baseline was measured on "` + epyc + `" and this run on ` + run; !strings.Contains(other.String(), want) || !strings.Contains(other.String(), "+60.0%") {
			t.Fatalf("report does not say why times were not compared (%q):\n%s", want, other)
		}

		// Allocations do not depend on the CPU and still fail.
		allocs := bench.Evaluate(b, bench.Run{CPU: cpu, Benchmarks: map[string]bench.Metrics{"BenchmarkDraw": {NsPerOp: 1600, BytesPerOp: 128, AllocsPerOp: 4}}})
		if allocs.Passed() || len(allocs.Results[0].Regressions) != 2 || !strings.HasPrefix(allocs.Results[0].Regressions[0], "B/op regressed") || !strings.HasPrefix(allocs.Results[0].Regressions[1], "allocs/op regressed") {
			t.Fatalf("B/op and allocs/op regressions on CPU %q: %q", cpu, allocs.Results[0].Regressions)
		}
	}

	// A baseline that names no CPU compares times on every run, as before.
	b.CPU = ""
	if rep := bench.Evaluate(b, bench.Run{CPU: xeon, Benchmarks: slower}); rep.Passed() || rep.TimesNotCompared {
		t.Fatalf("a baseline without a CPU did not compare times:\n%s", rep)
	}
}

func TestEvaluateAgainstHoldsTimesToTheReference(t *testing.T) {
	const epyc, xeon = "AMD EPYC 9R45 96-Core Processor", "Intel(R) Xeon(R) 6975P-C"
	b := bench.NewBaseline()
	b.CPU = epyc
	b.Benchmarks = map[string]bench.Metrics{
		"BenchmarkDraw":  {NsPerOp: 1000, BytesPerOp: 64, AllocsPerOp: 2},
		"BenchmarkLoad":  {NsPerOp: 500},
		"BenchmarkAdded": {NsPerOp: 100},
	}
	// The machine runs 30% slower than the one the baseline was recorded on, the same for both commits: against the stored times both would fail.
	ref := bench.Reference{Name: "base", Run: bench.Run{CPU: xeon, Benchmarks: map[string]bench.Metrics{
		"BenchmarkDraw": {NsPerOp: 1300},
		"BenchmarkLoad": {NsPerOp: 650},
	}}}
	run := bench.Run{CPU: xeon, Benchmarks: map[string]bench.Metrics{
		"BenchmarkDraw":  {NsPerOp: 1350, BytesPerOp: 64, AllocsPerOp: 2},
		"BenchmarkLoad":  {NsPerOp: 650},
		"BenchmarkAdded": {NsPerOp: 900},
	}}
	if stored := bench.Evaluate(b, bench.Run{CPU: epyc, Benchmarks: run.Benchmarks}); stored.Passed() {
		t.Fatalf("30%% slower against the stored times passed:\n%s", stored)
	}
	rep := bench.EvaluateAgainst(b, run, ref, false)
	if !rep.Passed() || rep.TimesNotCompared || rep.Reference != "base" {
		t.Fatalf("the same machine slowdown on both commits failed, or was reported as another CPU:\n%s", rep)
	}
	byName := map[string]bench.Result{}
	for _, res := range rep.Results {
		byName[res.Name] = res
	}
	if got := byName["BenchmarkDraw"]; got.Baseline.NsPerOp != 1300 || !(math.Abs(got.Delta.NsPerOp-100*50.0/1300) <= 1e-9) || got.Baseline.BytesPerOp != 64 {
		t.Fatalf("BenchmarkDraw is not compared with the reference's time and the stored allocations: %+v", got)
	}
	// A benchmark the reference did not measure is reported, not held to a time.
	if got := byName["BenchmarkAdded"]; !got.NoReferenceTime || !got.Passed() || !strings.Contains(rep.String(), "ns/op not compared: base did not measure it") {
		t.Fatalf("BenchmarkAdded without a reference time: %+v\n%s", got, rep)
	}
	if !strings.Contains(rep.String(), "ns/op compared with base, measured on this machine in the same run") {
		t.Fatalf("report does not say what times were compared with:\n%s", rep)
	}

	// 30% slower than the reference on the same machine fails, naming the reference.
	slow := bench.Run{CPU: xeon, Benchmarks: map[string]bench.Metrics{"BenchmarkDraw": {NsPerOp: 1690, BytesPerOp: 64, AllocsPerOp: 2}, "BenchmarkLoad": {NsPerOp: 650}, "BenchmarkAdded": {NsPerOp: 100}}}
	if rep := bench.EvaluateAgainst(b, slow, ref, false); rep.Passed() || !strings.Contains(rep.String(), "ns/op regressed by +30.0% (got 1690, reference 1300, limit +25%)") {
		t.Fatalf("30%% slower than the reference:\n%s", rep)
	}

	// A change that records a higher cost in the stored baseline is held to it: the reference stored 1000, the change stores 1400, so 1.4 times the reference's time is expected.
	ref.Baseline = bench.NewBaseline()
	ref.Baseline.Benchmarks = map[string]bench.Metrics{"BenchmarkDraw": {NsPerOp: 1000}}
	b.Benchmarks["BenchmarkDraw"] = bench.Metrics{NsPerOp: 1400, BytesPerOp: 64, AllocsPerOp: 2}
	heavier := bench.Run{Benchmarks: map[string]bench.Metrics{"BenchmarkDraw": {NsPerOp: 1820 * 1.1, BytesPerOp: 64, AllocsPerOp: 2}, "BenchmarkLoad": {NsPerOp: 650}, "BenchmarkAdded": {NsPerOp: 100}}}
	if rep := bench.EvaluateAgainst(b, heavier, ref, false); !rep.Passed() || !(math.Abs(rep.Results[1].Baseline.NsPerOp-1820) <= 1e-9) {
		t.Fatalf("a recorded new cost is not the reference:\n%s", rep)
	}

	// Allocations are still held to the stored values, and strict still fails an unbaselined benchmark.
	allocs := bench.Run{Benchmarks: map[string]bench.Metrics{"BenchmarkDraw": {NsPerOp: 1820, BytesPerOp: 128, AllocsPerOp: 2}, "BenchmarkLoad": {NsPerOp: 650}, "BenchmarkAdded": {NsPerOp: 100}, "BenchmarkNew": {NsPerOp: 1}}}
	rep = bench.EvaluateAgainst(b, allocs, ref, true)
	if rep.Passed() || rep.Failed() != 2 || !strings.Contains(rep.String(), "B/op regressed by +100.0% (got 128, baseline 64") {
		t.Fatalf("B/op regression or unbaselined benchmark not failed:\n%s", rep)
	}
}

func TestValidateRefusesACPUThatIsNotOneLine(t *testing.T) {
	for _, cpu := range []string{" AMD", "AMD ", "AMD\nEPYC", "AMD\tEPYC"} {
		b := bench.NewBaseline()
		b.CPU = cpu
		if err := b.Validate(); err == nil || !strings.Contains(err.Error(), "cpu") {
			t.Errorf("Validate with CPU %q = %v, want an error naming cpu", cpu, err)
		}
	}
	if _, err := bench.Decode([]byte("version: 1\ncpu: \"AMD\\nEPYC\"\nmax_regression_pct: {ns_per_op: 1, bytes_per_op: 1, allocs_per_op: 1}\n")); err == nil {
		t.Fatal("Decode accepted a cpu on two lines")
	}
}

func TestEvaluateFailsOnMissingBenchmarkAndEmptyBaseline(t *testing.T) {
	b := bench.NewBaseline()
	b.Update(bench.Run{Benchmarks: map[string]bench.Metrics{"BenchmarkGone": {NsPerOp: 1}}})
	rep := bench.Evaluate(b, bench.Run{Benchmarks: map[string]bench.Metrics{}})
	if rep.Passed() || !rep.Results[0].Missing || !strings.Contains(rep.String(), "[FAIL] BenchmarkGone: not measured") {
		t.Fatalf("missing benchmark passed:\n%s", rep)
	}
	if empty := bench.Evaluate(bench.NewBaseline(), bench.Run{Benchmarks: map[string]bench.Metrics{"BenchmarkA": {NsPerOp: 1}}}); empty.Passed() {
		t.Fatalf("an empty baseline passed:\n%s", empty)
	}
}

func TestEvaluateFailsOnMetricsThatAreNotFiniteNumbers(t *testing.T) {
	b := bench.NewBaseline()
	b.Update(bench.Run{Benchmarks: map[string]bench.Metrics{"BenchmarkDraw": {NsPerOp: 1000, BytesPerOp: 64, AllocsPerOp: 2}}})
	for _, tc := range []struct {
		got  bench.Metrics
		want string
	}{
		{bench.Metrics{NsPerOp: math.NaN(), BytesPerOp: 64, AllocsPerOp: 2}, "ns/op is not a finite, non-negative number (got NaN)"},
		{bench.Metrics{NsPerOp: 1000, BytesPerOp: math.Inf(1), AllocsPerOp: 2}, "B/op is not a finite, non-negative number (got +Inf)"},
		{bench.Metrics{NsPerOp: 1000, BytesPerOp: 64, AllocsPerOp: -1}, "allocs/op is not a finite, non-negative number (got -1)"},
	} {
		rep := bench.Evaluate(b, bench.Run{Benchmarks: map[string]bench.Metrics{"BenchmarkDraw": tc.got}})
		if rep.Passed() || len(rep.Results[0].Regressions) != 1 || rep.Results[0].Regressions[0] != tc.want {
			t.Errorf("%+v: regressions %q, want [%q]", tc.got, rep.Results[0].Regressions, tc.want)
		}
	}
}

func TestUpdateKeepsUnmeasuredBenchmarks(t *testing.T) {
	b := bench.NewBaseline()
	b.Update(bench.Run{Benchmarks: map[string]bench.Metrics{"BenchmarkA": {NsPerOp: 1}, "BenchmarkB": {NsPerOp: 2}}})
	b.Update(bench.Run{Benchmarks: map[string]bench.Metrics{"BenchmarkB": {NsPerOp: 3}}})
	want := map[string]bench.Metrics{"BenchmarkA": {NsPerOp: 1}, "BenchmarkB": {NsPerOp: 3}}
	if !reflect.DeepEqual(b.Benchmarks, want) {
		t.Fatalf("Benchmarks = %+v, want %+v", b.Benchmarks, want)
	}
}

func FuzzDecode(f *testing.F) {
	f.Add([]byte(sampleFile))
	f.Add([]byte("version: 1\nmax_regression_pct: {ns_per_op: 1, bytes_per_op: 1, allocs_per_op: 1}\n"))
	f.Add([]byte("version: 1\nmax_regression_pct: {ns_per_op: 1e400, bytes_per_op: 1, allocs_per_op: 1}\n"))
	f.Add([]byte("version: 1\nnote: \"a: b\\n\"\nmax_regression_pct: {ns_per_op: 1, bytes_per_op: 1, allocs_per_op: 1}\nbenchmarks:\n  Benchmark/x-y: {ns_per_op: 1e20, bytes_per_op: -0.0, allocs_per_op: 0x10}\n"))
	f.Add([]byte("version: 1\ncpu: Intel(R) Xeon(R) 6975P-C\nmax_regression_pct: {ns_per_op: 1, bytes_per_op: 1, allocs_per_op: 1}\n"))
	f.Add([]byte("{"))
	f.Fuzz(func(t *testing.T, data []byte) {
		b, err := bench.Decode(data)
		if err != nil {
			return
		}
		first, err := b.Encode()
		if err != nil {
			t.Fatalf("Encode of a decoded baseline: %v", err)
		}
		again, err := bench.Decode(first)
		if err != nil {
			t.Fatalf("Decode of encoded text: %v\n%s", err, first)
		}
		if !reflect.DeepEqual(again, b) {
			t.Fatalf("round trip changed the baseline: %+v, then %+v", b, again)
		}
		second, err := again.Encode()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(first, second) {
			t.Fatalf("Encode is not stable:\n%s\nthen:\n%s", first, second)
		}
	})
}

func BenchmarkParseOutput(b *testing.B) {
	var raw strings.Builder
	for i := range 200 {
		raw.WriteString("BenchmarkCase")
		raw.WriteByte(byte('A' + i%26))
		raw.WriteString("-8  1000  12345.6 ns/op  512 B/op  3 allocs/op\n")
	}
	text := raw.String()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := bench.ParseOutput(strings.NewReader(text)); err != nil {
			b.Fatal(err)
		}
	}
}

func TestRepositoryBaselineRoundTrips(t *testing.T) {
	path := filepath.Join("..", "..", "..", "tools", "benchmarks", "baseline.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := bench.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Benchmarks) == 0 {
		t.Fatal("the repository baseline holds no benchmarks")
	}
	again, err := b.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again, data) {
		t.Fatalf("a load and save changes %s:\n%s", path, again)
	}
}

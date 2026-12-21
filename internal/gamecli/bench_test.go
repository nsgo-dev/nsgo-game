package gamecli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const testBaseline = `version: 1
max_regression_pct: {ns_per_op: 25, bytes_per_op: 25, allocs_per_op: 25}
benchmarks:
  BenchmarkDraw: {ns_per_op: 1000, bytes_per_op: 64, allocs_per_op: 2}
  BenchmarkLoad: {ns_per_op: 500, bytes_per_op: 0, allocs_per_op: 0}
`

// fakeCPU is the processor fakeBench's runs name.
const fakeCPU = "AMD EPYC 9R45 96-Core Processor"

// fakeBench replaces a's nsgo with one that, on its nth call, reports each benchmark in results with the nth of its ns/op values on fakeCPU, and records the calls. Like nsgo test -json, it writes go test's -json events, the cpu: header and each result split across two events as go test splits them, on standard output and its summary on standard error.
func fakeBench(a *app, results map[string][]float64) *[][]string {
	return fakeBenchOn(a, fakeCPU, results)
}

// fakeBenchOn is fakeBench with the runs on cpu.
func fakeBenchOn(a *app, cpu string, results map[string][]float64) *[][]string {
	var calls [][]string
	a.nsgo = func(args []string, stdout, stderr io.Writer) error {
		n := len(calls)
		calls = append(calls, args)
		event := func(test, output string) {
			data, err := json.Marshal(map[string]string{"Action": "output", "Package": "example.com/p", "Test": test, "Output": output})
			if err != nil {
				panic(err)
			}
			fmt.Fprintf(stdout, "%s\n", data)
		}
		event("", "goos: linux\n")
		event("", "cpu: "+cpu+"\n")
		for _, name := range []string{"BenchmarkDraw", "BenchmarkLoad", "BenchmarkNew"} {
			ns, ok := results[name]
			if !ok {
				continue
			}
			var bytes, allocs int
			if name == "BenchmarkDraw" {
				bytes, allocs = 64, 2
			}
			event(name, "=== RUN   "+name+"\n")
			event(name, name+"\n")
			event(name, name+"-8   \t")
			event(name, fmt.Sprintf("    1000\t  %g ns/op\t  %d B/op\t  %d allocs/op\n", ns[n%len(ns)], bytes, allocs))
			fmt.Fprintf(stderr, "  ✓ %s-8 1000 %g ns/op %d B/op %d allocs/op\n", name, ns[n%len(ns)], bytes, allocs)
		}
		event("", "PASS\n")
		fmt.Fprintln(stderr, "  2 passed, 0 failed, 0 skipped")
		return nil
	}
	return &calls
}

func TestBenchPassesWithinTheBaseline(t *testing.T) {
	baseline := writeFile(t, filepath.Join(t.TempDir(), "baseline.yaml"), testBaseline)
	a, stdout, stderr := newTestApp(t)
	calls := fakeBench(a, map[string][]float64{"BenchmarkDraw": {1100, 5000, 1200}, "BenchmarkLoad": {400}})
	if code := run([]string{"bench", "-baseline", baseline, "./sprite", "./tilemap"}, a); code != 0 {
		t.Fatalf("exit %d (stdout: %s, stderr: %s)", code, stdout, stderr)
	}
	run := []string{"-benchmem", "-benchtime=200ms", "-count=1"}
	var want [][]string
	for _, dir := range []string{"./sprite", "./tilemap"} {
		for range 3 {
			want = append(want, append([]string{"test", "-json", "-bench", ".", dir}, run...))
		}
	}
	if !reflect.DeepEqual(*calls, want) {
		t.Fatalf("nsgo calls = %q, want %q", *calls, want)
	}
	// The median of each benchmark over every run is compared, so the one slow run of BenchmarkDraw does not fail it.
	out := stdout.String()
	if !strings.Contains(stderr.String(), "✓ BenchmarkDraw-8 1000 5000 ns/op") {
		t.Errorf("nsgo test's output is not passed on:\n%s", stderr)
	}
	if strings.Contains(out, `"Action"`) {
		t.Errorf("the go test -json stream is printed:\n%s", out)
	}
	for _, line := range []string{"[PASS] BenchmarkDraw", "ns/op:      1200.0", "[PASS] BenchmarkLoad"} {
		if !strings.Contains(out, line) {
			t.Errorf("stdout does not contain %q:\n%s", line, out)
		}
	}
	data, err := os.ReadFile(baseline)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != testBaseline {
		t.Fatalf("a check changed the baseline:\n%s", data)
	}
}

func TestBenchComparesTimesOnlyOnTheBaselineCPU(t *testing.T) {
	const xeon = "Intel(R) Xeon(R) 6975P-C"
	withCPU := strings.Replace(testBaseline, "max_regression_pct", "cpu: "+fakeCPU+"\nmax_regression_pct", 1)

	// 60% slower on another CPU passes, saying why the times were not compared, and is not retried.
	baseline := writeFile(t, filepath.Join(t.TempDir(), "baseline.yaml"), withCPU)
	a, stdout, stderr := newTestApp(t)
	calls := fakeBenchOn(a, xeon, map[string][]float64{"BenchmarkDraw": {1600}, "BenchmarkLoad": {800}})
	if code := run([]string{"bench", "-baseline", baseline, "-count", "1", "./sprite"}, a); code != 0 {
		t.Fatalf("exit %d (stdout: %s, stderr: %s)", code, stdout, stderr)
	}
	if len(*calls) != 1 {
		t.Fatalf("nsgo calls = %d, want 1", len(*calls))
	}
	for _, line := range []string{`ns/op not compared: the baseline was measured on "` + fakeCPU + `" and this run on "` + xeon + `"`, "[PASS] BenchmarkDraw", "+60.0%", "[PASS] BenchmarkLoad"} {
		if !strings.Contains(stdout.String(), line) {
			t.Errorf("stdout does not contain %q:\n%s", line, stdout)
		}
	}

	// The same CPU fails on the time.
	a, stdout, _ = newTestApp(t)
	fakeBenchOn(a, fakeCPU, map[string][]float64{"BenchmarkDraw": {1600}, "BenchmarkLoad": {500}})
	if code := run([]string{"bench", "-baseline", baseline, "-count", "1", "./sprite"}, a); code != 1 || !strings.Contains(stdout.String(), "ns/op regressed by +60.0%") {
		t.Fatalf("exit %d, want 1 and the regression:\n%s", code, stdout)
	}

	// Results read from a file of another CPU are not compared on time either, but still on allocations.
	dir := t.TempDir()
	results := writeFile(t, filepath.Join(dir, "bench.txt"), "cpu: "+xeon+"\nBenchmarkDraw-8 100 1600 ns/op 128 B/op 2 allocs/op\nBenchmarkLoad-8 100 800 ns/op 0 B/op 0 allocs/op\n")
	a, stdout, _ = newTestApp(t)
	if code := run([]string{"bench", "-baseline", baseline, "-in", results}, a); code != 1 {
		t.Fatalf("exit %d, want 1 for the B/op regression:\n%s", code, stdout)
	}
	if out := stdout.String(); !strings.Contains(out, "ns/op not compared") || !strings.Contains(out, "B/op regressed by +100.0%") || strings.Contains(out, "ns/op regressed") {
		t.Fatalf("stdout:\n%s", out)
	}
}

func TestBenchComparesTimesWithAnotherCheckout(t *testing.T) {
	const xeon = "Intel(R) Xeon(R) 6975P-C"
	head, ref := t.TempDir(), t.TempDir()
	t.Chdir(head)
	withCPU := strings.Replace(testBaseline, "max_regression_pct", "cpu: "+fakeCPU+"\nmax_regression_pct", 1)
	writeFile(t, filepath.Join(head, "benchmarks", "baseline.yaml"), withCPU)
	// The reference stored half the time for BenchmarkLoad, so this change recorded it as twice as costly.
	writeFile(t, filepath.Join(ref, "benchmarks", "baseline.yaml"), strings.Replace(withCPU, "BenchmarkLoad: {ns_per_op: 500", "BenchmarkLoad: {ns_per_op: 250", 1))
	if err := os.Mkdir(filepath.Join(ref, "sprite"), 0o755); err != nil {
		t.Fatal(err)
	}

	// bench runs the change's benchmarks with nsgo and the reference's with go tool nsgo in its checkout, recording which side each run was.
	check := func(headNs, refNs map[string][]float64) (int, string, []string) {
		a, stdout, _ := newTestApp(t)
		var order []string
		headCalls := fakeBenchOn(a, xeon, headNs)
		headNSGo := a.nsgo
		a.nsgo = func(args []string, stdout, stderr io.Writer) error {
			order = append(order, "head "+args[4])
			return headNSGo(args, stdout, stderr)
		}
		refApp := &app{}
		fakeBenchOn(refApp, xeon, refNs)
		a.goRun = func(dir string, args []string, stdout, stderr io.Writer) error {
			if dir != ref || args[0] != "tool" || args[1] != "nsgo" {
				t.Fatalf("go run in %q with %q, want go tool nsgo in %q", dir, args, ref)
			}
			order = append(order, "ref "+args[6])
			return refApp.nsgo(args[2:], stdout, stderr)
		}
		code := run([]string{"bench", "-baseline", "benchmarks/baseline.yaml", "-against", ref, "./sprite", "./tilemap"}, a)
		if len(*headCalls) == 0 {
			t.Fatal("the change's benchmarks did not run")
		}
		return code, stdout.String(), order
	}

	// A machine 30% slower than the stored times, alike for both checkouts, passes on a CPU the baseline does not name.
	code, out, order := check(map[string][]float64{"BenchmarkDraw": {1300}, "BenchmarkLoad": {650}}, map[string][]float64{"BenchmarkDraw": {1250}, "BenchmarkLoad": {320}})
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	// The checkouts take turns, in the opposite order every other round; the reference has no ./tilemap, so only this side measures it.
	want := []string{"head ./sprite", "ref ./sprite", "ref ./sprite", "head ./sprite", "head ./sprite", "ref ./sprite", "head ./tilemap", "head ./tilemap", "head ./tilemap"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("runs = %q, want %q", order, want)
	}
	for _, line := range []string{"ns/op compared with " + ref + ", measured on this machine in the same run", "ns/op:      1300.0 (base      1250.0,   +4.0%)", "ns/op:       650.0 (base       640.0,   +1.6%)"} {
		if !strings.Contains(out, line) {
			t.Errorf("stdout does not contain %q:\n%s", line, out)
		}
	}
	if strings.Contains(out, "ns/op not compared: the baseline was measured on") {
		t.Errorf("times against another checkout are compared on any CPU:\n%s", out)
	}

	// 28% slower than the reference fails, after one retry.
	code, out, order = check(map[string][]float64{"BenchmarkDraw": {1600}, "BenchmarkLoad": {640}}, map[string][]float64{"BenchmarkDraw": {1250}, "BenchmarkLoad": {320}})
	if code != 1 || !strings.Contains(out, "ns/op regressed by +28.0% (got 1600, reference 1250, limit +25%)") || len(order) != 2*len(want) {
		t.Fatalf("exit %d after %d runs:\n%s", code, len(order), out)
	}
}

func TestBenchRetriesATimingOnlyRegressionOnce(t *testing.T) {
	baseline := writeFile(t, filepath.Join(t.TempDir(), "baseline.yaml"), testBaseline)
	a, stdout, stderr := newTestApp(t)
	calls := fakeBench(a, map[string][]float64{"BenchmarkDraw": {1600, 1000}, "BenchmarkLoad": {500}})
	if code := run([]string{"bench", "-baseline", baseline, "-count", "1", "./sprite"}, a); code != 0 {
		t.Fatalf("exit %d (stdout: %s, stderr: %s)", code, stdout, stderr)
	}
	if len(*calls) != 2 {
		t.Fatalf("nsgo calls = %d, want an initial run and one retry", len(*calls))
	}
	if !strings.Contains(stdout.String(), "ns/op-only regression did not reproduce on retry") {
		t.Fatalf("stdout = %q, want a warning for the noisy first run", stdout)
	}
}

func TestBenchRetriesATimingRegressionWhoseAllocationsDriftedWithinTheirLimits(t *testing.T) {
	// The stored B/op is lower than what the benchmark allocates now, but within the limit: the failure is still a timing one and is retried.
	baseline := writeFile(t, filepath.Join(t.TempDir(), "baseline.yaml"), strings.Replace(testBaseline, "bytes_per_op: 64", "bytes_per_op: 60", 1))
	a, stdout, stderr := newTestApp(t)
	calls := fakeBench(a, map[string][]float64{"BenchmarkDraw": {1600, 1000}, "BenchmarkLoad": {500}})
	if code := run([]string{"bench", "-baseline", baseline, "-count", "1", "./sprite"}, a); code != 0 {
		t.Fatalf("exit %d (stdout: %s, stderr: %s)", code, stdout, stderr)
	}
	if len(*calls) != 2 || !strings.Contains(stdout.String(), "ns/op-only regression did not reproduce on retry") {
		t.Fatalf("nsgo calls = %d, want an initial run and one retry:\n%s", len(*calls), stdout)
	}
}

func TestBenchFailsWhenATimingRegressionReproduces(t *testing.T) {
	baseline := writeFile(t, filepath.Join(t.TempDir(), "baseline.yaml"), testBaseline)
	a, stdout, stderr := newTestApp(t)
	calls := fakeBench(a, map[string][]float64{"BenchmarkDraw": {1600}, "BenchmarkLoad": {500}})
	if code := run([]string{"bench", "-baseline", baseline, "-count", "1", "./sprite"}, a); code != 1 {
		t.Fatalf("exit %d, want 1 (stdout: %s, stderr: %s)", code, stdout, stderr)
	}
	if len(*calls) != 2 {
		t.Fatalf("nsgo calls = %d, want an initial run and one retry", len(*calls))
	}
	if !strings.Contains(stdout.String(), "ns/op regressed by +60.0%") {
		t.Fatalf("stdout = %q, want the reproduced regression", stdout)
	}
}

func TestBenchFailsOnARegression(t *testing.T) {
	baseline := writeFile(t, filepath.Join(t.TempDir(), "baseline.yaml"), testBaseline)
	a, stdout, stderr := newTestApp(t)
	calls := fakeBench(a, map[string][]float64{"BenchmarkDraw": {1600}})
	if code := run([]string{"bench", "-baseline", baseline, "-bench", "Draw|Load", "-benchtime", "10x", "-count", "2", "./sprite"}, a); code != 1 {
		t.Fatalf("exit %d, want 1 (stdout: %s)", code, stdout)
	}
	if len(*calls) != 2 || (*calls)[0][3] != "Draw|Load" || (*calls)[0][6] != "-benchtime=10x" {
		t.Fatalf("nsgo calls = %q", *calls)
	}
	for _, line := range []string{"[FAIL] BenchmarkDraw", "ns/op regressed by +60.0%", "[FAIL] BenchmarkLoad: not measured"} {
		if !strings.Contains(stdout.String(), line) {
			t.Errorf("stdout does not contain %q:\n%s", line, stdout)
		}
	}
	if !strings.Contains(stderr.String(), "game bench: 2 of 2 benchmarks regressed or were not measured") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestBenchUpdateWritesAndMergesTheBaseline(t *testing.T) {
	baseline := filepath.Join(t.TempDir(), "benchmarks", "baseline.yaml")
	a, stdout, stderr := newTestApp(t)
	fakeBench(a, map[string][]float64{"BenchmarkDraw": {900}, "BenchmarkLoad": {450}})
	if code := run([]string{"bench", "-baseline", baseline, "-count", "1", "-update"}, a); code != 0 {
		t.Fatalf("exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), "game bench: updated "+baseline+" with 2 benchmarks") {
		t.Fatalf("stdout = %q", stdout)
	}
	want := `version: 1
cpu: AMD EPYC 9R45 96-Core Processor
max_regression_pct: {ns_per_op: 25, bytes_per_op: 25, allocs_per_op: 25}
benchmarks:
  BenchmarkDraw: {ns_per_op: 900, bytes_per_op: 64, allocs_per_op: 2}
  BenchmarkLoad: {ns_per_op: 450, bytes_per_op: 0, allocs_per_op: 0}
`
	if data, err := os.ReadFile(baseline); err != nil || string(data) != want {
		t.Fatalf("baseline = %q, %v; want %q", data, err, want)
	}

	a, _, stderr = newTestApp(t)
	fakeBench(a, map[string][]float64{"BenchmarkNew": {7}})
	if code := run([]string{"bench", "-baseline", baseline, "-count", "1", "-update", "./new"}, a); code != 0 {
		t.Fatalf("exit %d (stderr: %s)", code, stderr)
	}
	want += "  BenchmarkNew: {ns_per_op: 7, bytes_per_op: 0, allocs_per_op: 0}\n"
	if data, err := os.ReadFile(baseline); err != nil || string(data) != want {
		t.Fatalf("merged baseline = %q, %v; want %q", data, err, want)
	}
}

func TestBenchReadsResultsFromAFile(t *testing.T) {
	dir := t.TempDir()
	baseline := writeFile(t, filepath.Join(dir, "baseline.yaml"), testBaseline)
	results := writeFile(t, filepath.Join(dir, "bench.txt"), "goos: linux\nBenchmarkDraw-8 100 1000 ns/op 64 B/op 2 allocs/op\nBenchmarkLoad-8 100 510 ns/op 0 B/op 0 allocs/op\nPASS\n")
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"bench", "-baseline", baseline, "-in", results}, a); code != 0 {
		t.Fatalf("exit %d (stdout: %s, stderr: %s)", code, stdout, stderr)
	}
	if !strings.Contains(stdout.String(), "[PASS] BenchmarkLoad") {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestBenchErrors(t *testing.T) {
	dir := t.TempDir()
	baseline := writeFile(t, filepath.Join(dir, "baseline.yaml"), testBaseline)
	empty := writeFile(t, filepath.Join(dir, "empty.yaml"), "version: 1\nmax_regression_pct: {ns_per_op: 25, bytes_per_op: 25, allocs_per_op: 25}\n")
	noResults := writeFile(t, filepath.Join(dir, "none.txt"), "PASS\n")
	results := writeFile(t, filepath.Join(dir, "bench.txt"), "BenchmarkDraw-8 100 1000 ns/op\n")
	missing := filepath.Join(dir, "missing.yaml")
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"bench", "-count", "0"}, 2, "-count must be at least 1, not 0"},
		{[]string{"bench", "-baseline", ""}, 2, "-baseline file is required"},
		{[]string{"bench", "-bench", ""}, 2, "-bench must match the benchmarks to run"},
		{[]string{"bench", "-benchtime", ""}, 2, "-benchtime must not be empty"},
		{[]string{"bench", "-in", results, "./sprite"}, 2, "-in reads results instead of running the benchmarks"},
		{[]string{"bench", "-against", dir, "-in", results}, 2, "-against runs the benchmarks of two checkouts and cannot read results with -in"},
		{[]string{"bench", "-against", dir, "-update"}, 2, "-against compares two checkouts and cannot record a baseline with -update"},
		{[]string{"bench", "-baseline", baseline, "-in", noResults}, 1, "no benchmark results in " + noResults},
		{[]string{"bench", "-baseline", missing, "-in", results}, 1, "record a baseline with -update"},
		{[]string{"bench", "-baseline", empty, "-in", results}, 1, "holds no benchmarks; record them with -update"},
		{[]string{"bench", "-baseline", results, "-in", results}, 1, results + ":1: "},
		{[]string{"bench", "-baseline", baseline, "-in", missing}, 1, notExistText(t, missing)},
	} {
		a, _, stderr := newTestApp(t)
		if code := run(tc.args, a); code != tc.code {
			t.Errorf("%q exit %d, want %d", tc.args, code, tc.code)
		}
		if !strings.Contains(stderr.String(), tc.want) {
			t.Errorf("%q stderr = %q, want %q", tc.args, stderr, tc.want)
		}
	}

	a, _, stderr := newTestApp(t)
	fakeBench(a, nil)
	if code := run([]string{"bench", "-baseline", baseline, "-bench", "Nothing", "-count", "1"}, a); code != 1 || !strings.Contains(stderr.String(), `-bench "Nothing" matched no benchmark`) {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}

	a, _, stderr = newTestApp(t)
	a.nsgo = func([]string, io.Writer, io.Writer) error { return errors.New("exit status 2") }
	if code := run([]string{"bench", "-baseline", baseline, "./sprite"}, a); code != 1 || !strings.Contains(stderr.String(), "benchmarks in ./sprite failed: exit status 2") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestBenchGCPauseFailureDoesNotRetryAsTimingOnly(t *testing.T) {
	dir := t.TempDir()
	baselineYAML := `version: 1
cpu: ` + fakeCPU + `
max_regression_pct: {ns_per_op: 25, bytes_per_op: 25, allocs_per_op: 25}
frame_budget: {p99_gc_pause_us: 1000, max_gc_pause_us: 2000}
benchmarks:
  BenchmarkFrame: {ns_per_op: 1000, bytes_per_op: 0, allocs_per_op: 0, max_allocs_per_frame: 0}
`
	baseline := writeFile(t, filepath.Join(dir, "frame-baseline.yaml"), baselineYAML)

	// On a different CPU, ns/op is not compared even when 2x slower, while a p99_gc_pause_us breach
	// must fail immediately without retrying as an ns/op-only regression.
	a, stdout, _ := newTestApp(t)
	calls := 0
	a.nsgo = func(args []string, out, _ io.Writer) error {
		calls++
		ev, _ := json.Marshal(map[string]string{
			"Action": "output",
			"Output": "cpu: Other CPU\nBenchmarkFrame-8 100 2000 ns/op 0 B/op 0 allocs/op 0 allocs/frame 1500 p99_gc_pause_us 1800 max_gc_pause_us\n",
		})
		fmt.Fprintf(out, "%s\n", ev)
		return nil
	}
	if code := run([]string{"bench", "-baseline", baseline, "-count", "1", "./pkg/render3d"}, a); code != 1 {
		t.Fatalf("exit %d, want 1; stdout=%s", code, stdout)
	}
	if calls != 1 {
		t.Fatalf("nsgo calls = %d, want 1 (GC pause failure must not retry as timing-only)", calls)
	}
	if !strings.Contains(stdout.String(), "p99_gc_pause_us exceeded budget") {
		t.Fatalf("stdout missing GC pause violation:\n%s", stdout)
	}
}

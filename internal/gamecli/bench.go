package gamecli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/bench"
)

// benchCommand runs the benchmarks headless and checks them against a stored baseline, or records the baseline.
var benchCommand = &command{
	name:    "bench",
	args:    "[directory ...]",
	summary: "Run the benchmarks headless and fail when one regresses past its stored baseline, or update the baseline",
	define:  defineBench,
	complete: map[string]completion{
		"baseline": filePaths,
		"against":  filePaths,
		"":         filePaths,
	},
}

func defineBench(a *app, fs *flag.FlagSet) func() error {
	baselinePath := fs.String("baseline", "benchmarks/baseline.yaml", "the baseline `file` to check against, or to write with -update")
	pattern := fs.String("bench", ".", "run the benchmarks matching this `regexp`, as go test's -bench")
	benchtime := fs.String("benchtime", "200ms", "run each benchmark for this `duration`, or Nx times, as go test's -benchtime")
	count := fs.Int("count", 3, "run the benchmarks this many `times` and compare each one's median")
	update := fs.Bool("update", false, "write the measured medians to the baseline instead of checking them")
	strict := fs.Bool("strict", false, "fail when a measured benchmark has no baseline entry")
	inPath := inFlag(fs, "", "read benchmark results from this `file` of go test -bench output instead of running the benchmarks")
	against := fs.String("against", "", "a checkout of another commit, usually the one this change is based on, in this `directory`: run its benchmarks interleaved with these on this machine and hold ns/op to their times instead of the stored ones, on any CPU")

	return func() error {
		switch {
		case *baselinePath == "":
			return usagef("-baseline file is required")
		case *inPath != "" && fs.NArg() > 0:
			return usagef("-in reads results instead of running the benchmarks in %q", fs.Args())
		case *inPath == "" && *pattern == "":
			return usagef("-bench must match the benchmarks to run")
		case *inPath == "" && *benchtime == "":
			return usagef("-benchtime must not be empty")
		case *count < 1:
			return usagef("-count must be at least 1, not %d", *count)
		case *against != "" && *inPath != "":
			return usagef("-against runs the benchmarks of two checkouts and cannot read results with -in")
		case *against != "" && *update:
			return usagef("-against compares two checkouts and cannot record a baseline with -update")
		}

		// runBenchmarks runs the benchmarks, and with -against the reference checkout's too, and returns go test's text output of each.
		runBenchmarks := func() (results, refResults []byte, err error) {
			dirs := fs.Args()
			if len(dirs) == 0 {
				dirs = []string{"./..."}
			}
			// nsgo test -json writes go test's own event stream on standard output and its summary, each benchmark's result included, on standard error. Only the stream carries the "cpu:" line the baseline's CPU is checked against, so the results are read from it and the summary is passed on to be watched.
			var out, refOut bytes.Buffer
			for _, dir := range dirs {
				// A directory the reference does not have, such as a package this change adds, is measured on this side only, and its benchmarks have no reference time.
				hasRef := false
				if *against != "" {
					if _, err := os.Stat(filepath.Join(*against, dir)); err == nil || strings.Contains(dir, "...") {
						hasRef = true
					}
				}
				// nsgo test v0.3.0 prints only the first result of a benchmark run with -count above 1, because go test -json attributes the later results to the package rather than the benchmark, so each run is a process of its own with -count=1 (nsgo-dev/nsgo#2273).
				for i := range *count {
					args := []string{"test", "-json", "-bench", *pattern, dir, "-benchmem", "-benchtime=" + *benchtime, "-count=1"}
					runHead := func() error {
						if err := a.nsgo(args, &out, a.stderr); err != nil {
							return fmt.Errorf("benchmarks in %s failed: %w", dir, err)
						}
						return nil
					}
					runRef := func() error {
						if !hasRef {
							return nil
						}
						if err := a.goRun(*against, append([]string{"tool", "nsgo"}, args...), &refOut, a.stderr); err != nil {
							return fmt.Errorf("benchmarks in %s of %s failed: %w", dir, *against, err)
						}
						return nil
					}
					// The two checkouts take turns, in the opposite order every other round, so that a machine that speeds up or slows down during the job slows both alike.
					first, second := runHead, runRef
					if i%2 == 1 {
						first, second = runRef, runHead
					}
					if err := first(); err != nil {
						return nil, nil, err
					}
					if err := second(); err != nil {
						return nil, nil, err
					}
				}
			}
			if results, err = testOutput(out.Bytes()); err != nil {
				return nil, nil, err
			}
			if refResults, err = testOutput(refOut.Bytes()); err != nil {
				return nil, nil, err
			}
			return results, refResults, nil
		}

		var results, refResults []byte
		if *inPath != "" {
			data, err := os.ReadFile(*inPath)
			if err != nil {
				return err
			}
			results = data
		} else {
			data, refData, err := runBenchmarks()
			if err != nil {
				return err
			}
			results, refResults = data, refData
		}

		measured, err := bench.ParseOutput(bytes.NewReader(results))
		if err != nil {
			return err
		}
		if len(measured.Benchmarks) == 0 {
			if *inPath != "" {
				return fmt.Errorf("no benchmark results in %s", *inPath)
			}
			return fmt.Errorf("no benchmark results: -bench %q matched no benchmark", *pattern)
		}

		b, err := bench.LoadFile(*baselinePath)
		if *update {
			if errors.Is(err, os.ErrNotExist) {
				b, err = bench.NewBaseline(), nil
			}
			if err != nil {
				return err
			}
			b.Update(measured)
			if err := bench.SaveFile(*baselinePath, b); err != nil {
				return err
			}
			fmt.Fprintf(a.stdout, "game bench: updated %s with %d benchmarks\n", *baselinePath, len(measured.Benchmarks))
			return nil
		}
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w; record a baseline with -update", err)
		}
		if err != nil {
			return err
		}
		if len(b.Benchmarks) == 0 {
			return fmt.Errorf("%s holds no benchmarks; record them with -update", *baselinePath)
		}
		var refB *bench.Baseline
		if *against != "" && !filepath.IsAbs(*baselinePath) {
			// The reference's own baseline says what its benchmarks were meant to cost, so a change that records a new cost for a benchmark is held to it; a reference without the file is compared as it measures.
			switch rb, err := bench.LoadFile(filepath.Join(*against, *baselinePath)); {
			case err == nil:
				refB = rb
			case !errors.Is(err, os.ErrNotExist):
				return err
			}
		}
		evaluate := func(measured bench.Run, refResults []byte) (bench.Report, error) {
			if *against == "" {
				if *strict {
					return bench.EvaluateStrict(b, measured), nil
				}
				return bench.Evaluate(b, measured), nil
			}
			refRun, err := bench.ParseOutput(bytes.NewReader(refResults))
			if err != nil {
				return bench.Report{}, err
			}
			return bench.EvaluateAgainst(b, measured, bench.Reference{Name: *against, Run: refRun, Baseline: refB}, *strict), nil
		}
		rep, err := evaluate(measured, refResults)
		if err != nil {
			return err
		}
		if *inPath == "" && onlyTimingRegressions(rep) {
			fmt.Fprint(a.stdout, rep)
			fmt.Fprintln(a.stdout, "game bench: retrying ns/op-only regressions once with unchanged B/op and allocs/op")
			results, refResults, err := runBenchmarks()
			if err != nil {
				return err
			}
			measured, err = bench.ParseOutput(bytes.NewReader(results))
			if err != nil {
				return err
			}
			if len(measured.Benchmarks) == 0 {
				return fmt.Errorf("no benchmark results on retry: -bench %q matched no benchmark", *pattern)
			}
			if rep, err = evaluate(measured, refResults); err != nil {
				return err
			}
			if rep.Passed() {
				fmt.Fprintln(a.stdout, "game bench: ns/op-only regression did not reproduce on retry; treating the first result as a warning")
			}
		}
		fmt.Fprint(a.stdout, rep)
		if !rep.Passed() {
			return fmt.Errorf("%d of %d benchmarks regressed or were not measured", rep.Failed(), len(rep.Results))
		}
		return nil
	}
}

// onlyTimingRegressions reports whether every failure is a ns/op regression alone, with B/op and allocs/op within their limits. Such failures get one independent retry; missing benchmarks and allocation regressions fail immediately. B/op need not equal the stored value: it drifts within its limit as code changes (BenchmarkLoadAtlas allocated 11792 B/op against a stored 10336), and requiring it to match skipped the retry for exactly the benchmarks that failed on a slow machine.
func onlyTimingRegressions(rep bench.Report) bool {
	found := false
	for _, res := range rep.Results {
		if res.Passed() {
			continue
		}
		if res.Missing || len(res.Regressions) != 1 || !strings.HasPrefix(res.Regressions[0], "ns/op ") || res.Delta.NsPerOp <= rep.Limits.NsPerOp {
			return false
		}
		found = true
	}
	return found
}

// testOutput returns the text go test printed, put back together from the output events of the go test -json stream in stream, the way go test prints it without -json. A line of stream that is not an event is kept as it is.
func testOutput(stream []byte) ([]byte, error) {
	var out bytes.Buffer
	sc := bufio.NewScanner(bytes.NewReader(stream))
	sc.Buffer(make([]byte, 0, 64*1024), 64<<20)
	for sc.Scan() {
		var ev struct {
			Action string
			Output string
		}
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil || ev.Action == "" {
			out.Write(sc.Bytes())
			out.WriteByte('\n')
			continue
		}
		if ev.Action == "output" {
			out.WriteString(ev.Output)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read nsgo test -json output: %w", err)
	}
	return out.Bytes(), nil
}

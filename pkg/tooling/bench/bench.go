// Package bench is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package bench keeps Go benchmark baselines in a versioned YAML text file, reads the results `go test -bench` and `nsgo test -bench` print, and reports the benchmarks that regressed past the baseline's limits. The game command's bench subcommand is built on it.
package bench

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// FormatVersion is the version written to every Baseline and the only one Decode accepts.
const FormatVersion = 1

// DefaultLimit is the regression allowed for each metric, in percent, in a Baseline made by NewBaseline.
const DefaultLimit = 25

// Metrics are one benchmark's per-operation costs (the median of the runs measured, or the stored baseline) plus optional steady-state frame GC-pause and allocation ceilings/measurements.
type Metrics struct {
	// NsPerOp is the time per operation in nanoseconds.
	NsPerOp float64
	// BytesPerOp is the memory allocated per operation in bytes.
	BytesPerOp float64
	// AllocsPerOp is the number of allocations per operation.
	AllocsPerOp float64
	// P99GCPauseUs is the 99th-percentile GC STW pause in microseconds (optional absolute cap in a baseline, or measured value from a run).
	P99GCPauseUs *float64
	// MaxGCPauseUs is the maximum GC STW pause in microseconds (optional absolute cap in a baseline, or measured value from a run).
	MaxGCPauseUs *float64
	// MaxAllocsPerFrame is the steady-state allocations per frame (optional absolute cap in a baseline, or measured value from a run).
	MaxAllocsPerFrame *float64
}

// FrameBudget sets optional absolute ceilings for steady-state multi-frame GC pauses and allocations.
// Any nil field leaves that metric unbounded unless overridden on an individual benchmark entry.
type FrameBudget struct {
	// P99GCPauseUs is the maximum allowed 99th-percentile GC STW pause in microseconds.
	P99GCPauseUs *float64
	// MaxGCPauseUs is the maximum allowed single GC STW pause in microseconds.
	MaxGCPauseUs *float64
	// MaxAllocsPerFrame is the maximum allowed steady-state allocations per frame.
	MaxAllocsPerFrame *float64
}

func (fb *FrameBudget) empty() bool {
	return fb == nil || (fb.P99GCPauseUs == nil && fb.MaxGCPauseUs == nil && fb.MaxAllocsPerFrame == nil)
}

// Limits are how much each metric may grow over its baseline, in percent, before a benchmark counts as regressed.
type Limits struct {
	// NsPerOp is the allowed growth of the time per operation.
	NsPerOp float64
	// BytesPerOp is the allowed growth of the bytes allocated per operation.
	BytesPerOp float64
	// AllocsPerOp is the allowed growth of the allocations per operation.
	AllocsPerOp float64
}

// Baseline is the stored file a benchmark run is checked against: the regression limits and each benchmark's metrics, by benchmark name without its -GOMAXPROCS suffix.
type Baseline struct {
	// Version is the format version; it must equal FormatVersion.
	Version int
	// Note is free text kept with the file, such as how to update it.
	Note string
	// CPU is the processor the times were measured on, as go test's "cpu:" header names it, or "" when the baseline does not say. When it is set, a run on another processor, or one that does not name its processor, does not compare ns/op; B/op and allocs/op, which do not depend on the processor, are compared on every run.
	CPU string
	// Limits are the allowed regressions.
	Limits Limits
	// FrameBudget sets optional baseline-wide steady-state GC-pause and allocation ceilings.
	FrameBudget *FrameBudget
	// Benchmarks are the baseline metrics by benchmark name.
	Benchmarks map[string]Metrics
}

// NewBaseline returns an empty Baseline of the current version with DefaultLimit for every metric.
func NewBaseline() *Baseline {
	return &Baseline{
		Version:    FormatVersion,
		Limits:     Limits{NsPerOp: DefaultLimit, BytesPerOp: DefaultLimit, AllocsPerOp: DefaultLimit},
		Benchmarks: map[string]Metrics{},
	}
}

// Validate checks that b has the supported version, a CPU name on one line without surrounding spaces, positive finite limits, and benchmark names starting with "Benchmark" whose metrics are finite and not negative.
func (b *Baseline) Validate() error {
	if b == nil {
		return loaderr.Errorf("", "pass a non-nil *bench.Baseline to Validate", "bench: baseline is nil")
	}
	if b.Version != FormatVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d at the top of the baseline (or regenerate with game bench -update)", FormatVersion), "bench: unsupported version %d (want %d)", b.Version, FormatVersion)
	}
	if b.CPU != strings.TrimSpace(b.CPU) || strings.ContainsFunc(b.CPU, unicode.IsControl) {
		return loaderr.Errorf("cpu", `set cpu to the processor name go test prints after "cpu:", on one line, or remove it`, "bench: cpu %q is not a processor name on one line", b.CPU)
	}
	for _, l := range []struct {
		name  string
		value float64
	}{{"ns_per_op", b.Limits.NsPerOp}, {"bytes_per_op", b.Limits.BytesPerOp}, {"allocs_per_op", b.Limits.AllocsPerOp}} {
		if !(l.value > 0) || math.IsInf(l.value, 0) {
			return loaderr.Errorf("max_regression_pct."+l.name, fmt.Sprintf("set max_regression_pct.%s to a finite positive percentage such as %d", l.name, DefaultLimit), "bench: max_regression_pct %s must be a positive number, not %v", l.name, l.value)
		}
	}
	if b.FrameBudget != nil {
		if b.FrameBudget.empty() {
			return loaderr.Errorf("frame_budget", "set at least one of p99_gc_pause_us, max_gc_pause_us, or max_allocs_per_frame in frame_budget, or omit frame_budget", "bench: frame_budget must set at least one ceiling")
		}
		for _, f := range []struct {
			key string
			v   *float64
		}{
			{"p99_gc_pause_us", b.FrameBudget.P99GCPauseUs},
			{"max_gc_pause_us", b.FrameBudget.MaxGCPauseUs},
			{"max_allocs_per_frame", b.FrameBudget.MaxAllocsPerFrame},
		} {
			if f.v != nil && (!(*f.v >= 0) || math.IsInf(*f.v, 0)) {
				return loaderr.Errorf("frame_budget."+f.key, "set each frame_budget ceiling to a finite number >= 0", "bench: frame_budget %s must be a finite number of at least 0", f.key)
			}
		}
	}
	names := make([]string, 0, len(b.Benchmarks))
	for name := range b.Benchmarks {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		m := b.Benchmarks[name]
		if !strings.HasPrefix(name, "Benchmark") || strings.ContainsAny(name, " \t\r\n") {
			return loaderr.Errorf("benchmarks."+name, "use a Go benchmark function name starting with Benchmark and no whitespace", "bench: %q is not a benchmark name", name)
		}
		for _, f := range []struct {
			key string
			v   float64
		}{{"ns_per_op", m.NsPerOp}, {"bytes_per_op", m.BytesPerOp}, {"allocs_per_op", m.AllocsPerOp}} {
			if !(f.v >= 0) || math.IsInf(f.v, 0) {
				return loaderr.Errorf("benchmarks."+name+"."+f.key, "set each benchmark metric to a finite number >= 0", "bench: benchmark %s has a metric that is not a finite number of at least 0", name)
			}
		}
		for _, f := range []struct {
			key string
			v   *float64
		}{
			{"p99_gc_pause_us", m.P99GCPauseUs},
			{"max_gc_pause_us", m.MaxGCPauseUs},
			{"max_allocs_per_frame", m.MaxAllocsPerFrame},
		} {
			if f.v != nil && (!(*f.v >= 0) || math.IsInf(*f.v, 0)) {
				return loaderr.Errorf("benchmarks."+name+"."+f.key, "set each benchmark metric to a finite number >= 0", "bench: benchmark %s has a metric that is not a finite number of at least 0", name)
			}
		}
	}
	return nil
}

// Update sets the baseline of every benchmark in run to its measured metrics, leaving the others as they were, and records run's CPU as the baseline's, "" when run does not name one. Existing per-benchmark GC-pause and frame-allocation ceilings are preserved. Record every benchmark of a baseline on one machine, since the CPU stands for all of them.
func (b *Baseline) Update(run Run) {
	if b.Benchmarks == nil {
		b.Benchmarks = make(map[string]Metrics, len(run.Benchmarks))
	}
	for name, m := range run.Benchmarks {
		prev, existed := b.Benchmarks[name]
		next := Metrics{
			NsPerOp:           m.NsPerOp,
			BytesPerOp:        m.BytesPerOp,
			AllocsPerOp:       m.AllocsPerOp,
			P99GCPauseUs:      cloneFloatPtr(m.P99GCPauseUs),
			MaxGCPauseUs:      cloneFloatPtr(m.MaxGCPauseUs),
			MaxAllocsPerFrame: cloneFloatPtr(m.MaxAllocsPerFrame),
		}
		if existed {
			if prev.P99GCPauseUs != nil {
				next.P99GCPauseUs = cloneFloatPtr(prev.P99GCPauseUs)
			}
			if prev.MaxGCPauseUs != nil {
				next.MaxGCPauseUs = cloneFloatPtr(prev.MaxGCPauseUs)
			}
			if prev.MaxAllocsPerFrame != nil {
				next.MaxAllocsPerFrame = cloneFloatPtr(prev.MaxAllocsPerFrame)
			}
		}
		b.Benchmarks[name] = next
	}
	b.CPU = run.CPU
}

func cloneFloatPtr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// baselineDoc is the YAML form of a Baseline. Field order is the key order Encode writes. Limits and every required metric are pointers so a missing key is refused instead of read as 0.
type baselineDoc struct {
	Version     int                    `yaml:"version"`
	Note        string                 `yaml:"note,omitempty"`
	CPU         string                 `yaml:"cpu,omitempty"`
	Limits      *limitsDoc             `yaml:"max_regression_pct"`
	FrameBudget *frameBudgetDoc        `yaml:"frame_budget,omitempty"`
	Benchmarks  map[string]*metricsDoc `yaml:"benchmarks"`
}

// limitsDoc is the YAML form of Limits.
type limitsDoc struct {
	NsPerOp     *float64 `yaml:"ns_per_op"`
	BytesPerOp  *float64 `yaml:"bytes_per_op"`
	AllocsPerOp *float64 `yaml:"allocs_per_op"`
}

// frameBudgetDoc is the YAML form of FrameBudget.
type frameBudgetDoc struct {
	P99GCPauseUs      *float64 `yaml:"p99_gc_pause_us,omitempty"`
	MaxGCPauseUs      *float64 `yaml:"max_gc_pause_us,omitempty"`
	MaxAllocsPerFrame *float64 `yaml:"max_allocs_per_frame,omitempty"`
}

// metricsDoc is the YAML form of Metrics.
type metricsDoc struct {
	NsPerOp           *float64 `yaml:"ns_per_op"`
	BytesPerOp        *float64 `yaml:"bytes_per_op"`
	AllocsPerOp       *float64 `yaml:"allocs_per_op"`
	P99GCPauseUs      *float64 `yaml:"p99_gc_pause_us,omitempty"`
	MaxGCPauseUs      *float64 `yaml:"max_gc_pause_us,omitempty"`
	MaxAllocsPerFrame *float64 `yaml:"max_allocs_per_frame,omitempty"`
}

func marshalFlowMetrics(fields []struct {
	key   string
	value *float64
}) (*yaml.Node, error) {
	n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: yaml.FlowStyle}
	for _, f := range fields {
		if f.value == nil {
			continue
		}
		v := *f.value
		if v == 0 {
			v = 0 // negative zero reads back as 0
		}
		n.Content = append(n.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: f.key},
			&yaml.Node{Kind: yaml.ScalarNode, Value: strconv.FormatFloat(v, 'f', -1, 64)})
	}
	return n, nil
}

// MarshalYAML writes the limits as a one-line flow mapping with plain decimal numbers.
func (l limitsDoc) MarshalYAML() (any, error) {
	return marshalFlowMetrics([]struct {
		key   string
		value *float64
	}{
		{"ns_per_op", l.NsPerOp},
		{"bytes_per_op", l.BytesPerOp},
		{"allocs_per_op", l.AllocsPerOp},
	})
}

// MarshalYAML writes the frame budget ceilings as a one-line flow mapping with plain decimal numbers.
func (fb frameBudgetDoc) MarshalYAML() (any, error) {
	return marshalFlowMetrics([]struct {
		key   string
		value *float64
	}{
		{"p99_gc_pause_us", fb.P99GCPauseUs},
		{"max_gc_pause_us", fb.MaxGCPauseUs},
		{"max_allocs_per_frame", fb.MaxAllocsPerFrame},
	})
}

// MarshalYAML writes the metrics as a one-line flow mapping with each number in plain decimal, so 3500000 is not written as 3.5e+06 and a hand-written file survives a load and save unchanged.
func (m metricsDoc) MarshalYAML() (any, error) {
	return marshalFlowMetrics([]struct {
		key   string
		value *float64
	}{
		{"ns_per_op", m.NsPerOp},
		{"bytes_per_op", m.BytesPerOp},
		{"allocs_per_op", m.AllocsPerOp},
		{"p99_gc_pause_us", m.P99GCPauseUs},
		{"max_gc_pause_us", m.MaxGCPauseUs},
		{"max_allocs_per_frame", m.MaxAllocsPerFrame},
	})
}

func docOfLimits(l Limits) *limitsDoc {
	ns, bytes, allocs := l.NsPerOp, l.BytesPerOp, l.AllocsPerOp
	return &limitsDoc{NsPerOp: &ns, BytesPerOp: &bytes, AllocsPerOp: &allocs}
}

func docOfFrameBudget(fb *FrameBudget) *frameBudgetDoc {
	if fb == nil {
		return nil
	}
	return &frameBudgetDoc{
		P99GCPauseUs:      cloneFloatPtr(fb.P99GCPauseUs),
		MaxGCPauseUs:      cloneFloatPtr(fb.MaxGCPauseUs),
		MaxAllocsPerFrame: cloneFloatPtr(fb.MaxAllocsPerFrame),
	}
}

func docOf(m Metrics) *metricsDoc {
	ns, bytes, allocs := m.NsPerOp, m.BytesPerOp, m.AllocsPerOp
	return &metricsDoc{
		NsPerOp:           &ns,
		BytesPerOp:        &bytes,
		AllocsPerOp:       &allocs,
		P99GCPauseUs:      cloneFloatPtr(m.P99GCPauseUs),
		MaxGCPauseUs:      cloneFloatPtr(m.MaxGCPauseUs),
		MaxAllocsPerFrame: cloneFloatPtr(m.MaxAllocsPerFrame),
	}
}

func (l *limitsDoc) limits(fieldPrefix, where string) (Limits, error) {
	if l == nil {
		return Limits{}, loaderr.Errorf(fieldPrefix, fmt.Sprintf("set %s to {ns_per_op, bytes_per_op, allocs_per_op}", fieldPrefix), "bench: decode: %s is empty", where)
	}
	switch {
	case l.NsPerOp == nil:
		return Limits{}, loaderr.Errorf(fieldPrefix, fmt.Sprintf("add ns_per_op to %s", fieldPrefix), "bench: decode: %s has no ns_per_op", where)
	case l.BytesPerOp == nil:
		return Limits{}, loaderr.Errorf(fieldPrefix, fmt.Sprintf("add bytes_per_op to %s", fieldPrefix), "bench: decode: %s has no bytes_per_op", where)
	case l.AllocsPerOp == nil:
		return Limits{}, loaderr.Errorf(fieldPrefix, fmt.Sprintf("add allocs_per_op to %s", fieldPrefix), "bench: decode: %s has no allocs_per_op", where)
	}
	return Limits{NsPerOp: *l.NsPerOp, BytesPerOp: *l.BytesPerOp, AllocsPerOp: *l.AllocsPerOp}, nil
}

func (m *metricsDoc) metrics(fieldPrefix, where string) (Metrics, error) {
	if m == nil {
		return Metrics{}, loaderr.Errorf(fieldPrefix, fmt.Sprintf("set %s to {ns_per_op, bytes_per_op, allocs_per_op}", fieldPrefix), "bench: decode: %s is empty", where)
	}
	switch {
	case m.NsPerOp == nil:
		return Metrics{}, loaderr.Errorf(fieldPrefix, fmt.Sprintf("add ns_per_op to %s", fieldPrefix), "bench: decode: %s has no ns_per_op", where)
	case m.BytesPerOp == nil:
		return Metrics{}, loaderr.Errorf(fieldPrefix, fmt.Sprintf("add bytes_per_op to %s", fieldPrefix), "bench: decode: %s has no bytes_per_op", where)
	case m.AllocsPerOp == nil:
		return Metrics{}, loaderr.Errorf(fieldPrefix, fmt.Sprintf("add allocs_per_op to %s", fieldPrefix), "bench: decode: %s has no allocs_per_op", where)
	}
	return Metrics{
		NsPerOp:           *m.NsPerOp,
		BytesPerOp:        *m.BytesPerOp,
		AllocsPerOp:       *m.AllocsPerOp,
		P99GCPauseUs:      cloneFloatPtr(m.P99GCPauseUs),
		MaxGCPauseUs:      cloneFloatPtr(m.MaxGCPauseUs),
		MaxAllocsPerFrame: cloneFloatPtr(m.MaxAllocsPerFrame),
	}, nil
}

// Encode validates b and writes it as deterministic YAML text: the version, the note, the CPU, the limits, then one line per benchmark in name order. The note and the CPU are left out when empty.
//
//	version: 1
//	note: Update with go tool game bench -update.
//	cpu: AMD EPYC 9R45 96-Core Processor
//	max_regression_pct: {ns_per_op: 25, bytes_per_op: 25, allocs_per_op: 25}
//	benchmarks:
//	  BenchmarkLoadAtlas: {ns_per_op: 300000, bytes_per_op: 7200, allocs_per_op: 59}
//	  BenchmarkRaycast: {ns_per_op: 15000, bytes_per_op: 0, allocs_per_op: 0}
//
// The same Baseline always encodes to the same bytes, and Decode followed by Encode reproduces a file Encode wrote byte for byte.
func (b *Baseline) Encode() ([]byte, error) {
	if err := b.Validate(); err != nil {
		return nil, err
	}
	doc := baselineDoc{
		Version:     b.Version,
		Note:        b.Note,
		CPU:         b.CPU,
		Limits:      docOfLimits(b.Limits),
		FrameBudget: docOfFrameBudget(b.FrameBudget),
		Benchmarks:  make(map[string]*metricsDoc, len(b.Benchmarks)),
	}
	for name, m := range b.Benchmarks {
		doc.Benchmarks[name] = docOf(m)
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("bench: encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("bench: encode: %w", err)
	}
	return buf.Bytes(), nil
}

// Decode reads a Baseline from the YAML text Encode writes, including text a person has edited, and validates it. Unknown keys, a missing limit or metric, and trailing YAML documents are refused, and a file of another version is refused with an error naming that version.
func Decode(data []byte) (*Baseline, error) {
	const fixBaseline = "write the baseline again with game bench -update, or correct the YAML"
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Locate(loaderr.Errorf("", fixBaseline, "bench: decode: empty baseline"), "", data, "")
	}
	// Check the version before the strict decode so a file of another version reports its version instead of its first unknown key.
	var probe struct {
		Version int `yaml:"version"`
	}
	if err := yaml.Unmarshal(data, &probe); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("bench: decode: %w", err), "", data, fixBaseline)
	}
	if probe.Version != FormatVersion {
		return nil, loaderr.Locate(loaderr.Errorf("version", fmt.Sprintf("set version: %d at the top of the baseline (or regenerate with game bench -update)", FormatVersion), "bench: unsupported version %d (want %d)", probe.Version, FormatVersion), "", data, "")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var doc baselineDoc
	if err := dec.Decode(&doc); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("bench: decode: %w", err), "", data, fixBaseline)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Locate(loaderr.Errorf("", "keep a single YAML document in the benchmark baseline and remove any --- separator", "bench: decode: unexpected trailing YAML document"), "", data, "")
		}
		return nil, loaderr.Locate(fmt.Errorf("bench: decode: %w", err), "", data, fixBaseline)
	}
	limits, err := doc.Limits.limits("max_regression_pct", "max_regression_pct")
	if err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	var fb *FrameBudget
	if doc.FrameBudget != nil {
		fb = &FrameBudget{
			P99GCPauseUs:      cloneFloatPtr(doc.FrameBudget.P99GCPauseUs),
			MaxGCPauseUs:      cloneFloatPtr(doc.FrameBudget.MaxGCPauseUs),
			MaxAllocsPerFrame: cloneFloatPtr(doc.FrameBudget.MaxAllocsPerFrame),
		}
	}
	b := &Baseline{
		Version:     doc.Version,
		Note:        doc.Note,
		CPU:         doc.CPU,
		Limits:      limits,
		FrameBudget: fb,
		Benchmarks:  make(map[string]Metrics, len(doc.Benchmarks)),
	}
	names := make([]string, 0, len(doc.Benchmarks))
	for name := range doc.Benchmarks {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		md := doc.Benchmarks[name]
		m, err := md.metrics("benchmarks."+name, "benchmark "+name)
		if err != nil {
			return nil, loaderr.Locate(err, "", data, "")
		}
		b.Benchmarks[name] = m
	}
	if err := b.Validate(); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	return b, nil
}

// LoadFile reads and decodes the Baseline at path. Its errors are *loaderr.Error values that name path, with the line of the problem and how to fix it.
func LoadFile(path string) (*Baseline, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, loaderr.Locate(fmt.Errorf("bench: load: %w", err), path, nil, "check the baseline path, or write a baseline with game bench -update")
	}
	b, err := Decode(data)
	if err != nil {
		return nil, loaderr.WithFile(err, path)
	}
	return b, nil
}

// SaveFile writes b to path as the YAML text Encode produces, creating path's directory if needed.
func SaveFile(path string, b *Baseline) error {
	data, err := b.Encode()
	if err != nil {
		return fmt.Errorf("bench: save %q: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("bench: save %q: %w", path, err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("bench: save %q: %w", path, err)
	}
	return nil
}

// Run is a benchmark run read by ParseOutput.
type Run struct {
	// CPU is the processor the run names in go test's "cpu:" header line, or "" when it names none or its header lines name different processors.
	CPU string
	// Benchmarks are the median metrics of each benchmark, by name without its trailing -GOMAXPROCS suffix.
	Benchmarks map[string]Metrics
}

// ParseOutput reads benchmark result lines and returns the median metrics of each benchmark, by name without its trailing -GOMAXPROCS suffix, with the processor go test's "cpu:" header line names.
//
// It reads the lines `go test -bench -benchmem` prints, such as "BenchmarkRaycast-8  2000000  420.5 ns/op  0 B/op  0 allocs/op", and the same lines `nsgo test -bench` prints after a ✓ mark, and skips every other line. A line without ns/op is skipped; one without B/op or allocs/op counts them as 0.
//
// A trailing -N suffix (N >= 2, as Go's testing package formats GOMAXPROCS > 1) is stripped only when every parsed benchmark line in the input ends with the same -N suffix and verbose output does not declare those raw names verbatim. Lines with different full names are never merged.
func ParseOutput(r io.Reader) (Run, error) {
	type series struct{ ns, bytes, allocs, p99GC, maxGC, allocsFrame []float64 }
	grouped := make(map[string]*series)
	var declared map[string]struct{}
	cpu, cpuConflict := "", false

	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		// go test prints "cpu: <name>" before each package's benchmarks.
		if name, ok := strings.CutPrefix(line, "cpu: "); ok {
			name = strings.TrimSpace(name)
			if cpu == "" && !cpuConflict {
				cpu = name
			} else if name != cpu {
				cpu, cpuConflict = "", true
			}
			continue
		}
		if len(fields) == 1 && line == fields[0] && strings.HasPrefix(line, "Benchmark") {
			if declared == nil {
				declared = make(map[string]struct{})
			}
			declared[line] = struct{}{}
			continue
		}
		if len(fields) == 3 && fields[0] == "===" && fields[1] == "RUN" && strings.HasPrefix(fields[2], "Benchmark") {
			if declared == nil {
				declared = make(map[string]struct{})
			}
			declared[fields[2]] = struct{}{}
			continue
		}
		if fields[0] == "✓" {
			fields = fields[1:]
		}
		if len(fields) < 4 || !strings.HasPrefix(fields[0], "Benchmark") {
			continue
		}
		if _, err := strconv.ParseUint(fields[1], 10, 64); err != nil {
			continue
		}
		var m Metrics
		hasNs := false
		for i := 2; i+1 < len(fields); i += 2 {
			v, err := strconv.ParseFloat(fields[i], 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
				continue
			}
			switch fields[i+1] {
			case "ns/op":
				m.NsPerOp, hasNs = v, true
			case "B/op":
				m.BytesPerOp = v
			case "allocs/op":
				m.AllocsPerOp = v
			case "p99_gc_pause_us", "p99-gc-pause-us":
				vv := v
				m.P99GCPauseUs = &vv
			case "max_gc_pause_us", "max-gc-pause-us":
				vv := v
				m.MaxGCPauseUs = &vv
			case "allocs/frame", "max_allocs_per_frame":
				vv := v
				m.MaxAllocsPerFrame = &vv
			}
		}
		if !hasNs {
			continue
		}
		rawName := fields[0]
		s := grouped[rawName]
		if s == nil {
			s = &series{}
			grouped[rawName] = s
		}
		s.ns = append(s.ns, m.NsPerOp)
		s.bytes = append(s.bytes, m.BytesPerOp)
		s.allocs = append(s.allocs, m.AllocsPerOp)
		if m.P99GCPauseUs != nil {
			s.p99GC = append(s.p99GC, *m.P99GCPauseUs)
		}
		if m.MaxGCPauseUs != nil {
			s.maxGC = append(s.maxGC, *m.MaxGCPauseUs)
		}
		if m.MaxAllocsPerFrame != nil {
			s.allocsFrame = append(s.allocsFrame, *m.MaxAllocsPerFrame)
		}
	}
	if err := sc.Err(); err != nil {
		return Run{}, fmt.Errorf("bench: read results: %w", err)
	}

	strip := commonCPUSuffix(grouped, declared)
	out := make(map[string]Metrics, len(grouped))
	for rawName, s := range grouped {
		name := rawName
		if strip != "" {
			name = strings.TrimSuffix(rawName, strip)
		}
		m := Metrics{NsPerOp: median(s.ns), BytesPerOp: median(s.bytes), AllocsPerOp: median(s.allocs)}
		if len(s.p99GC) > 0 {
			v := median(s.p99GC)
			m.P99GCPauseUs = &v
		}
		if len(s.maxGC) > 0 {
			v := median(s.maxGC)
			m.MaxGCPauseUs = &v
		}
		if len(s.allocsFrame) > 0 {
			v := median(s.allocsFrame)
			m.MaxAllocsPerFrame = &v
		}
		out[name] = m
	}
	return Run{CPU: cpu, Benchmarks: out}, nil
}

// commonCPUSuffix returns the uniform "-N" GOMAXPROCS suffix shared by every parsed benchmark name in grouped, or "" when no suffix should be stripped.
func commonCPUSuffix[T any](grouped map[string]T, declared map[string]struct{}) string {
	if len(grouped) == 0 {
		return ""
	}
	// When verbose output declared every parsed raw name verbatim, the run ran without a -GOMAXPROCS suffix (GOMAXPROCS == 1).
	if len(declared) > 0 {
		allDeclared := true
		for rawName := range grouped {
			if _, ok := declared[rawName]; !ok {
				allDeclared = false
				break
			}
		}
		if allDeclared {
			return ""
		}
	}
	common := ""
	for rawName := range grouped {
		suffix, ok := cpuSuffix(rawName)
		if !ok {
			return ""
		}
		if common == "" {
			common = suffix
		} else if suffix != common {
			return ""
		}
	}
	return common
}

// cpuSuffix returns the trailing "-N" suffix of raw when N is a decimal integer >= 2 with no leading zero, matching Go testing's benchmarkName formatting when GOMAXPROCS > 1.
func cpuSuffix(raw string) (string, bool) {
	i := strings.LastIndexByte(raw, '-')
	if i < len("Benchmark") || i == len(raw)-1 {
		return "", false
	}
	suf := raw[i+1:]
	if suf[0] == '0' {
		return "", false
	}
	for j := range len(suf) {
		if suf[j] < '0' || suf[j] > '9' {
			return "", false
		}
	}
	n, err := strconv.Atoi(suf)
	if err != nil || n < 2 {
		return "", false
	}
	return raw[i:], true
}

func median(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	s := slices.Clone(vals)
	slices.Sort(s)
	mid := len(s) / 2
	if len(s)%2 == 1 {
		return s[mid]
	}
	return (s[mid-1] + s[mid]) / 2
}

// Result is one baseline benchmark compared with its measurement.
type Result struct {
	// Name is the benchmark's name.
	Name string
	// Missing reports that the benchmark is in the baseline but was not measured.
	Missing bool
	// Unbaselined reports that the benchmark was measured but the baseline does not hold it; only [EvaluateStrict] lists such a benchmark in Results, as a failure.
	Unbaselined bool
	// Baseline and Measured are the stored and the measured metrics.
	Baseline, Measured Metrics
	// Delta is each metric's change from the baseline in percent; +Inf when the baseline is 0 and the measurement is not.
	Delta Metrics
	// Regressions describe each metric that grew past its limit.
	Regressions []string
	// NoReferenceTime reports that a report made by [EvaluateAgainst] did not hold ns/op to its limit because the reference did not measure the benchmark.
	NoReferenceTime bool
}

// Passed reports whether the benchmark was measured, is in the baseline and no metric grew past its limit.
func (r Result) Passed() bool { return !r.Missing && !r.Unbaselined && len(r.Regressions) == 0 }

// Report is a benchmark run compared with a Baseline.
type Report struct {
	// Limits are the limits the run was held to.
	Limits Limits
	// BaselineCPU and CPU are the processors the baseline and the run name; see [Baseline.CPU].
	BaselineCPU, CPU string
	// TimesNotCompared reports that ns/op was not held to its limit because the baseline names a CPU and the run names another one or none. ns/op and its change are still reported but never count as a regression.
	TimesNotCompared bool
	// Reference names the [Reference] a report made by [EvaluateAgainst] held ns/op to, or is "" when ns/op was held to the baseline's stored times.
	Reference string
	// Results are the baseline's benchmarks in name order; a strict report also lists each benchmark of New, as an unbaselined failure.
	Results []Result
	// New are the measured benchmarks the baseline does not hold, in name order; they neither pass nor fail unless Strict is set.
	New []string
	// Strict marks unbaselined measured benchmarks as failures.
	Strict bool
}

// Passed reports whether the baseline holds at least one benchmark and every one of them passed.
func (r Report) Passed() bool {
	if len(r.Results) == 0 {
		return false
	}
	for _, res := range r.Results {
		if !res.Passed() {
			return false
		}
	}
	return true
}

// Failed returns the number of benchmarks that regressed or were not measured and, in a strict report, the measured benchmarks the baseline does not hold.
func (r Report) Failed() int {
	n := 0
	for _, res := range r.Results {
		if !res.Passed() {
			n++
		}
	}
	return n
}

// Evaluate compares run's benchmarks with b's: a benchmark fails when it was not measured, when a measured metric is NaN, infinite or negative, or when a metric grew past b.Limits. ns/op is held to its limit only when b names no CPU or run names the same one, since times measured on different processors are not comparable.
func Evaluate(b *Baseline, run Run) Report {
	return evaluate(b, run, false)
}

// EvaluateStrict is [Evaluate] that also fails every measured benchmark the baseline does not hold, listing each in Results as unbaselined, so a CI job that adds a benchmark must add its baseline in the same change.
func EvaluateStrict(b *Baseline, run Run) Report {
	return evaluate(b, run, true)
}

// Reference is the same benchmarks of another commit, usually the one a change is based on, measured on the same machine as the run being checked and interleaved with it, so that both see the same processor and the same load from other tenants of the machine.
type Reference struct {
	// Name says what the reference is, such as its commit; reports print it.
	Name string
	// Run is the reference's measurement.
	Run Run
	// Baseline is the baseline file the reference's commit stores, or nil when it has none.
	Baseline *Baseline
}

// EvaluateAgainst is [Evaluate], or [EvaluateStrict] when strict is set, with ns/op held to its limit against ref's time for the same benchmark instead of b's stored time, on any CPU. When b and ref.Baseline both store the benchmark and their stored times differ, ref's time is scaled by their ratio, so a change that records a new cost for a benchmark in b is held to that cost. A benchmark ref did not measure is not held to a time limit and has [Result.NoReferenceTime] set. B/op and allocs/op are held to b's stored values, as Evaluate holds them.
//
// Times measured on one machine in one job differ far less than times measured on different machines, even machines with the same processor, so this is the comparison to use on shared CI runners.
func EvaluateAgainst(b *Baseline, run Run, ref Reference, strict bool) Report {
	return evaluateWith(b, run, strict, &ref)
}

func evaluate(b *Baseline, run Run, strict bool) Report {
	return evaluateWith(b, run, strict, nil)
}

func evaluateWith(b *Baseline, run Run, strict bool, ref *Reference) Report {
	measured := run.Benchmarks
	rep := Report{Limits: b.Limits, BaselineCPU: b.CPU, CPU: run.CPU, TimesNotCompared: ref == nil && b.CPU != "" && b.CPU != run.CPU, Strict: strict}
	if ref != nil {
		rep.Reference = ref.Name
	}
	names := make([]string, 0, len(b.Benchmarks))
	for name := range b.Benchmarks {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		base := b.Benchmarks[name]
		got, ok := measured[name]
		if !ok {
			rep.Results = append(rep.Results, Result{Name: name, Missing: true, Baseline: base})
			continue
		}
		nsLimit := b.Limits.NsPerOp
		if rep.TimesNotCompared {
			nsLimit = math.Inf(1)
		}
		noRef := false
		if ref != nil {
			if refGot, ok := ref.Run.Benchmarks[name]; ok {
				base.NsPerOp = refGot.NsPerOp * storedScale(base, ref.Baseline, name)
			} else {
				noRef, nsLimit = true, math.Inf(1)
			}
		}
		res := Result{
			Name:            name,
			Baseline:        base,
			Measured:        got,
			NoReferenceTime: noRef,
			Delta: Metrics{
				NsPerOp:     deltaPct(base.NsPerOp, got.NsPerOp),
				BytesPerOp:  deltaPct(base.BytesPerOp, got.BytesPerOp),
				AllocsPerOp: deltaPct(base.AllocsPerOp, got.AllocsPerOp),
			},
		}
		nsAgainst := "baseline"
		if ref != nil {
			nsAgainst = "reference"
		}
		for _, c := range []struct {
			unit             string
			delta, limit     float64
			got, baselineVal float64
			against          string
		}{
			{"ns/op", res.Delta.NsPerOp, nsLimit, got.NsPerOp, base.NsPerOp, nsAgainst},
			{"B/op", res.Delta.BytesPerOp, b.Limits.BytesPerOp, got.BytesPerOp, base.BytesPerOp, "baseline"},
			{"allocs/op", res.Delta.AllocsPerOp, b.Limits.AllocsPerOp, got.AllocsPerOp, base.AllocsPerOp, "baseline"},
		} {
			if math.IsNaN(c.got) || math.IsInf(c.got, 0) || c.got < 0 {
				// ParseOutput never yields such a value, but a caller that builds measured itself may, and a NaN delta compares as no regression.
				res.Regressions = append(res.Regressions, fmt.Sprintf("%s is not a finite, non-negative number (got %s)", c.unit, formatNum(c.got)))
				continue
			}
			if c.delta > c.limit {
				res.Regressions = append(res.Regressions, fmt.Sprintf("%s regressed by %s (got %s, %s %s, limit +%s%%)",
					c.unit, formatPct(c.delta), formatNum(c.got), c.against, formatNum(c.baselineVal), formatNum(c.limit)))
			}
		}
		p99Cap := effectiveCeiling(base.P99GCPauseUs, b.FrameBudget, func(fb *FrameBudget) *float64 { return fb.P99GCPauseUs })
		maxCap := effectiveCeiling(base.MaxGCPauseUs, b.FrameBudget, func(fb *FrameBudget) *float64 { return fb.MaxGCPauseUs })
		allocsFrameCap := effectiveCeiling(base.MaxAllocsPerFrame, b.FrameBudget, func(fb *FrameBudget) *float64 { return fb.MaxAllocsPerFrame })
		res.Baseline.P99GCPauseUs = cloneFloatPtr(p99Cap)
		res.Baseline.MaxGCPauseUs = cloneFloatPtr(maxCap)
		res.Baseline.MaxAllocsPerFrame = cloneFloatPtr(allocsFrameCap)
		if p99Cap != nil {
			if got.P99GCPauseUs == nil {
				res.Regressions = append(res.Regressions, fmt.Sprintf("p99_gc_pause_us not reported by benchmark (max %s us)", formatNum(*p99Cap)))
			} else if math.IsNaN(*got.P99GCPauseUs) || math.IsInf(*got.P99GCPauseUs, 0) || *got.P99GCPauseUs < 0 {
				res.Regressions = append(res.Regressions, fmt.Sprintf("p99_gc_pause_us is not a finite, non-negative number (got %s)", formatNum(*got.P99GCPauseUs)))
			} else if *got.P99GCPauseUs > *p99Cap {
				res.Regressions = append(res.Regressions, fmt.Sprintf("p99_gc_pause_us exceeded budget (got %s us, max %s us)", formatNum(*got.P99GCPauseUs), formatNum(*p99Cap)))
			}
		}
		if maxCap != nil {
			if got.MaxGCPauseUs == nil {
				res.Regressions = append(res.Regressions, fmt.Sprintf("max_gc_pause_us not reported by benchmark (max %s us)", formatNum(*maxCap)))
			} else if math.IsNaN(*got.MaxGCPauseUs) || math.IsInf(*got.MaxGCPauseUs, 0) || *got.MaxGCPauseUs < 0 {
				res.Regressions = append(res.Regressions, fmt.Sprintf("max_gc_pause_us is not a finite, non-negative number (got %s)", formatNum(*got.MaxGCPauseUs)))
			} else if *got.MaxGCPauseUs > *maxCap {
				res.Regressions = append(res.Regressions, fmt.Sprintf("max_gc_pause_us exceeded budget (got %s us, max %s us)", formatNum(*got.MaxGCPauseUs), formatNum(*maxCap)))
			}
		}
		if allocsFrameCap != nil {
			gotAllocs := got.AllocsPerOp
			if got.MaxAllocsPerFrame != nil {
				gotAllocs = *got.MaxAllocsPerFrame
			}
			if math.IsNaN(gotAllocs) || math.IsInf(gotAllocs, 0) || gotAllocs < 0 {
				res.Regressions = append(res.Regressions, fmt.Sprintf("allocs/frame is not a finite, non-negative number (got %s)", formatNum(gotAllocs)))
			} else if gotAllocs > *allocsFrameCap {
				res.Regressions = append(res.Regressions, fmt.Sprintf("allocs/frame exceeded budget (got %s, max %s)", formatNum(gotAllocs), formatNum(*allocsFrameCap)))
			}
		}
		rep.Results = append(rep.Results, res)
	}
	for name := range measured {
		if _, ok := b.Benchmarks[name]; !ok {
			rep.New = append(rep.New, name)
		}
	}
	slices.Sort(rep.New)
	if strict {
		for _, name := range rep.New {
			rep.Results = append(rep.Results, Result{Name: name, Unbaselined: true, Measured: measured[name]})
		}
		slices.SortFunc(rep.Results, func(a, b Result) int { return strings.Compare(a.Name, b.Name) })
	}
	return rep
}

// effectiveCeiling returns perBench if set, else the baseline-wide frame budget ceiling.
func effectiveCeiling(perBench *float64, fb *FrameBudget, pick func(*FrameBudget) *float64) *float64 {
	if perBench != nil {
		return perBench
	}
	if fb != nil {
		return pick(fb)
	}
	return nil
}

// storedScale returns how much the time b stores for the benchmark name in stored has changed from the time the reference's baseline refB stores for it, or 1 when either does not store a positive time.
func storedScale(stored Metrics, refB *Baseline, name string) float64 {
	if refB == nil {
		return 1
	}
	old, ok := refB.Benchmarks[name]
	if !ok || old.NsPerOp <= 0 || stored.NsPerOp <= 0 {
		return 1
	}
	return stored.NsPerOp / old.NsPerOp
}

func deltaPct(base, got float64) float64 {
	if base == 0 {
		if got == 0 {
			return 0
		}
		return math.Inf(1)
	}
	return (got - base) / base * 100
}

func formatPct(p float64) string {
	if math.IsInf(p, 1) {
		return "+inf%"
	}
	return fmt.Sprintf("%+.1f%%", p)
}

func formatNum(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// String renders r as a table with a line saying when ns/op was not compared, a PASS or FAIL line per baseline benchmark, the reason under each failure, and the measured benchmarks the baseline lacks.
func (r Report) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Benchmark baseline check (limits: ns/op +%s%%, B/op +%s%%, allocs/op +%s%%)\n",
		formatNum(r.Limits.NsPerOp), formatNum(r.Limits.BytesPerOp), formatNum(r.Limits.AllocsPerOp))
	if r.TimesNotCompared {
		run := "an unnamed CPU"
		if r.CPU != "" {
			run = strconv.Quote(r.CPU)
		}
		fmt.Fprintf(&b, "  ns/op not compared: the baseline was measured on %q and this run on %s; B/op and allocs/op are still checked\n", r.BaselineCPU, run)
	}
	if r.Reference != "" {
		fmt.Fprintf(&b, "  ns/op compared with %s, measured on this machine in the same run: its base is that time, scaled by any change to the stored ns/op\n", r.Reference)
	}
	for _, res := range r.Results {
		status := "PASS"
		if !res.Passed() {
			status = "FAIL"
		}
		if res.Missing {
			fmt.Fprintf(&b, "  [%s] %s: not measured\n", status, res.Name)
			continue
		}
		if res.Unbaselined {
			fmt.Fprintf(&b, "  [%s] %s: not in the baseline\n", status, res.Name)
			continue
		}
		fmt.Fprintf(&b, "  [%s] %-40s ns/op: %11.1f (base %11.1f, %7s) | B/op: %9.1f (base %9.1f, %7s) | allocs/op: %7.1f (base %7.1f, %7s)",
			status, res.Name,
			res.Measured.NsPerOp, res.Baseline.NsPerOp, formatPct(res.Delta.NsPerOp),
			res.Measured.BytesPerOp, res.Baseline.BytesPerOp, formatPct(res.Delta.BytesPerOp),
			res.Measured.AllocsPerOp, res.Baseline.AllocsPerOp, formatPct(res.Delta.AllocsPerOp))
		if res.Measured.P99GCPauseUs != nil || res.Baseline.P99GCPauseUs != nil {
			fmt.Fprintf(&b, " | p99_gc_us: %s", formatCeilingMetric(res.Measured.P99GCPauseUs, res.Baseline.P99GCPauseUs))
		}
		if res.Measured.MaxGCPauseUs != nil || res.Baseline.MaxGCPauseUs != nil {
			fmt.Fprintf(&b, " | max_gc_us: %s", formatCeilingMetric(res.Measured.MaxGCPauseUs, res.Baseline.MaxGCPauseUs))
		}
		if res.Measured.MaxAllocsPerFrame != nil || res.Baseline.MaxAllocsPerFrame != nil {
			fmt.Fprintf(&b, " | allocs/frame: %s", formatCeilingMetric(res.Measured.MaxAllocsPerFrame, res.Baseline.MaxAllocsPerFrame))
		}
		b.WriteByte('\n')
		for _, msg := range res.Regressions {
			fmt.Fprintf(&b, "         -> %s\n", msg)
		}
		if res.NoReferenceTime {
			fmt.Fprintf(&b, "         ns/op not compared: %s did not measure it, so its base is the stored time\n", r.Reference)
		}
	}
	if !r.Strict {
		for _, name := range r.New {
			fmt.Fprintf(&b, "  [NEW ] %s: not in the baseline\n", name)
		}
	}
	return b.String()
}

func formatCeilingMetric(measured, capVal *float64) string {
	got := "-"
	if measured != nil {
		got = fmt.Sprintf("%.1f", *measured)
	}
	if capVal != nil {
		return fmt.Sprintf("%s (max %s)", got, formatNum(*capVal))
	}
	return got
}

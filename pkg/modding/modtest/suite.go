package modtest

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"go.yaml.in/yaml/v3"
)

const (
	// SuiteVersion is the schema version of mod.test.yaml files read by [ParseSuite] and written by [EncodeSuite].
	SuiteVersion = 1

	// SchemaURL is where the JSON Schema of version 1 mod.test.yaml files is published.
	SchemaURL = "https://nsgo.games/schemas/modtest.v1.json"

	// DefaultTestFile is the conventional filename discovered by `game mod test <mod-dir>`.
	DefaultTestFile = "mod.test.yaml"
)

// ErrInvalidSuite is returned when a mod.test.yaml file fails parsing or validation.
var ErrInvalidSuite = errors.New("modtest: invalid mod test suite")

// Suite describes a declarative YAML test suite for a mod.
type Suite struct {
	Version     int            `yaml:"version" json:"version" schema:"required"`
	Name        string         `yaml:"name" json:"name" schema:"required,minLength=1"`
	Mod         string         `yaml:"mod,omitempty" json:"mod,omitempty"`
	Kit         string         `yaml:"kit,omitempty" json:"kit,omitempty"`
	GameVersion string         `yaml:"gameVersion,omitempty" json:"gameVersion,omitempty"`
	Platform    string         `yaml:"platform,omitempty" json:"platform,omitempty"`
	State       map[string]any `yaml:"state,omitempty" json:"state,omitempty"`
	Cases       []TestCase     `yaml:"cases" json:"cases" schema:"required,minItems=1"`
}

// TestCase is one isolated scenario inside a [Suite].
type TestCase struct {
	Name   string         `yaml:"name" json:"name" schema:"required,minLength=1"`
	State  map[string]any `yaml:"state,omitempty" json:"state,omitempty"`
	Steps  []Step         `yaml:"steps,omitempty" json:"steps,omitempty"`
	Expect Expectation    `yaml:"expect,omitempty" json:"expect,omitempty"`
}

// Step performs one action inside a [TestCase]. Exactly one field must be set.
type Step struct {
	Step     *StepTick     `yaml:"step,omitempty" json:"step,omitempty"`
	Emit     *StepEmit     `yaml:"emit,omitempty" json:"emit,omitempty"`
	SetState *StepSetState `yaml:"setState,omitempty" json:"setState,omitempty"`
	Reload   bool          `yaml:"reload,omitempty" json:"reload,omitempty"`
}

// StepTick advances the mod manager by Count fixed steps of DT seconds.
type StepTick struct {
	Count int     `yaml:"count,omitempty" json:"count,omitempty"`
	DT    float64 `yaml:"dt,omitempty" json:"dt,omitempty"`
}

// StepEmit sends a host event to loaded mods.
type StepEmit struct {
	Name    string `yaml:"name" json:"name" schema:"required,minLength=1"`
	Payload any    `yaml:"payload,omitempty" json:"payload,omitempty"`
}

// StepSetState updates a key in the fake bridge's state map before subsequent steps.
type StepSetState struct {
	Key   string `yaml:"key" json:"key" schema:"required,minLength=1"`
	Value any    `yaml:"value" json:"value"`
}

// Expectation asserts the observed outputs of a [TestCase].
type Expectation struct {
	Failed      *bool              `yaml:"failed,omitempty" json:"failed,omitempty"`
	Spawns      []SpawnExpect      `yaml:"spawns,omitempty" json:"spawns,omitempty"`
	SpawnCount  *int               `yaml:"spawnCount,omitempty" json:"spawnCount,omitempty"`
	Events      []EventExpect      `yaml:"events,omitempty" json:"events,omitempty"`
	EventCount  *int               `yaml:"eventCount,omitempty" json:"eventCount,omitempty"`
	State       map[string]any     `yaml:"state,omitempty" json:"state,omitempty"`
	StateWrites []StateWriteExpect `yaml:"stateWrites,omitempty" json:"stateWrites,omitempty"`
	Sounds      []SoundExpect      `yaml:"sounds,omitempty" json:"sounds,omitempty"`
	Logs        []LogExpect        `yaml:"logs,omitempty" json:"logs,omitempty"`
	Panels      []PanelExpect      `yaml:"panels,omitempty" json:"panels,omitempty"`
}

// SpawnExpect matches a recorded [modding.SpawnRequest].
type SpawnExpect struct {
	Prefab string         `yaml:"prefab" json:"prefab" schema:"required,minLength=1"`
	X      *float64       `yaml:"x,omitempty" json:"x,omitempty"`
	Y      *float64       `yaml:"y,omitempty" json:"y,omitempty"`
	Props  map[string]any `yaml:"props,omitempty" json:"props,omitempty"`
}

// EventExpect matches a recorded [modding.Event] emitted by a mod.
type EventExpect struct {
	Name    string `yaml:"name" json:"name" schema:"required,minLength=1"`
	Payload any    `yaml:"payload,omitempty" json:"payload,omitempty"`
}

// StateWriteExpect matches a recorded [StateWrite] from game.setState.
type StateWriteExpect struct {
	Key   string `yaml:"key" json:"key" schema:"required,minLength=1"`
	Value any    `yaml:"value" json:"value"`
}

// SoundExpect matches a recorded [modding.SoundRequest].
type SoundExpect struct {
	Name string `yaml:"name" json:"name" schema:"required,minLength=1"`
	Loop *bool  `yaml:"loop,omitempty" json:"loop,omitempty"`
}

// LogExpect matches a recorded [modding.LogEntry].
type LogExpect struct {
	Equals   string `yaml:"equals,omitempty" json:"equals,omitempty"`
	Contains string `yaml:"contains,omitempty" json:"contains,omitempty"`
}

// PanelExpect matches a currently mounted [modding.Panel].
type PanelExpect struct {
	ID   string `yaml:"id" json:"id" schema:"required,minLength=1"`
	Slot string `yaml:"slot,omitempty" json:"slot,omitempty"`
}

// Validate verifies that s is structurally well-formed.
func (s Suite) Validate() error {
	if s.Version != 0 && s.Version != SuiteVersion {
		return loaderr.Errorf("version", "set version: 1", "%w: unsupported version %d (want %d)", ErrInvalidSuite, s.Version, SuiteVersion)
	}
	if strings.TrimSpace(s.Name) == "" {
		return loaderr.Errorf("name", "give the test suite a non-empty name", "%w: suite name is required", ErrInvalidSuite)
	}
	if len(s.Cases) == 0 {
		return loaderr.Errorf("cases", "add at least one test case under cases", "%w: suite %q must define at least one case", ErrInvalidSuite, s.Name)
	}
	seen := make(map[string]struct{}, len(s.Cases))
	for i, tc := range s.Cases {
		if strings.TrimSpace(tc.Name) == "" {
			return loaderr.Errorf(fmt.Sprintf("cases[%d].name", i), "give every test case a non-empty name", "%w: case name is required", ErrInvalidSuite)
		}
		if _, dup := seen[tc.Name]; dup {
			return loaderr.Errorf(fmt.Sprintf("cases[%d].name", i), "use unique case names", "%w: duplicate case name %q", ErrInvalidSuite, tc.Name)
		}
		seen[tc.Name] = struct{}{}
		for j, st := range tc.Steps {
			count := 0
			if st.Step != nil {
				count++
				if st.Step.Count < 0 {
					return loaderr.Errorf(fmt.Sprintf("cases[%d].steps[%d].step.count", i, j), "use a non-negative step count", "%w: negative step count %d", ErrInvalidSuite, st.Step.Count)
				}
				if st.Step.DT < 0 || math.IsNaN(st.Step.DT) || math.IsInf(st.Step.DT, 0) {
					return loaderr.Errorf(fmt.Sprintf("cases[%d].steps[%d].step.dt", i, j), "use a finite non-negative dt in seconds", "%w: invalid step dt %v", ErrInvalidSuite, st.Step.DT)
				}
			}
			if st.Emit != nil {
				count++
				if strings.TrimSpace(st.Emit.Name) == "" {
					return loaderr.Errorf(fmt.Sprintf("cases[%d].steps[%d].emit.name", i, j), "set emit.name to an event name", "%w: emit name is required", ErrInvalidSuite)
				}
			}
			if st.SetState != nil {
				count++
				if strings.TrimSpace(st.SetState.Key) == "" {
					return loaderr.Errorf(fmt.Sprintf("cases[%d].steps[%d].setState.key", i, j), "set setState.key to a state key", "%w: setState key is required", ErrInvalidSuite)
				}
			}
			if st.Reload {
				count++
			}
			if count != 1 {
				return loaderr.Errorf(fmt.Sprintf("cases[%d].steps[%d]", i, j), "set exactly one action (step, emit, setState, or reload)", "%w: step must specify exactly one action", ErrInvalidSuite)
			}
		}
		for j, sp := range tc.Expect.Spawns {
			if strings.TrimSpace(sp.Prefab) == "" {
				return loaderr.Errorf(fmt.Sprintf("cases[%d].expect.spawns[%d].prefab", i, j), "set prefab to the expected prefab name", "%w: spawn expectation requires prefab", ErrInvalidSuite)
			}
		}
		for j, ev := range tc.Expect.Events {
			if strings.TrimSpace(ev.Name) == "" {
				return loaderr.Errorf(fmt.Sprintf("cases[%d].expect.events[%d].name", i, j), "set name to the expected event name", "%w: event expectation requires name", ErrInvalidSuite)
			}
		}
		for j, sw := range tc.Expect.StateWrites {
			if strings.TrimSpace(sw.Key) == "" {
				return loaderr.Errorf(fmt.Sprintf("cases[%d].expect.stateWrites[%d].key", i, j), "set key to the expected state key", "%w: stateWrite expectation requires key", ErrInvalidSuite)
			}
		}
		for j, snd := range tc.Expect.Sounds {
			if strings.TrimSpace(snd.Name) == "" {
				return loaderr.Errorf(fmt.Sprintf("cases[%d].expect.sounds[%d].name", i, j), "set name to the expected sound name", "%w: sound expectation requires name", ErrInvalidSuite)
			}
		}
		for j, lg := range tc.Expect.Logs {
			if lg.Equals == "" && lg.Contains == "" {
				return loaderr.Errorf(fmt.Sprintf("cases[%d].expect.logs[%d]", i, j), "set equals or contains", "%w: log expectation requires equals or contains", ErrInvalidSuite)
			}
			if lg.Equals != "" && lg.Contains != "" {
				return loaderr.Errorf(fmt.Sprintf("cases[%d].expect.logs[%d]", i, j), "set either equals or contains, not both", "%w: log expectation cannot set both equals and contains", ErrInvalidSuite)
			}
		}
		for j, pn := range tc.Expect.Panels {
			if strings.TrimSpace(pn.ID) == "" {
				return loaderr.Errorf(fmt.Sprintf("cases[%d].expect.panels[%d].id", i, j), "set id to the expected panel ID", "%w: panel expectation requires id", ErrInvalidSuite)
			}
		}
	}
	return nil
}

const fixSuite = "correct mod.test.yaml as https://nsgo.games/docs/modding-for-players/ describes it"

// ParseSuite parses and strictly validates a mod.test.yaml file.
func ParseSuite(data []byte) (Suite, error) {
	s, err := parseSuite(data)
	return s, loaderr.Locate(err, "", data, fixSuite)
}

func parseSuite(data []byte) (Suite, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return Suite{}, loaderr.Errorf("", "write a mod.test.yaml mapping starting with version: 1", "%w: empty document", ErrInvalidSuite)
	}
	var s Suite
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil {
		return Suite{}, fmt.Errorf("%w: %w", ErrInvalidSuite, err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return Suite{}, loaderr.Errorf("", "keep one YAML document in mod.test.yaml", "%w: unexpected trailing YAML document", ErrInvalidSuite)
		}
		return Suite{}, fmt.Errorf("%w: %w", ErrInvalidSuite, err)
	}
	if s.Version != SuiteVersion {
		return Suite{}, loaderr.Errorf("version", "set version: 1", "%w: unsupported version %d (want %d)", ErrInvalidSuite, s.Version, SuiteVersion)
	}
	if err := checkSuiteYAML(data); err != nil {
		return Suite{}, err
	}
	normalizeSuiteValues(&s)
	if err := s.Validate(); err != nil {
		return Suite{}, err
	}
	return s, nil
}

func checkSuiteYAML(data []byte) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSuite, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return loaderr.Errorf("", "write a YAML mapping for mod.test.yaml", "%w: suite must be a mapping", ErrInvalidSuite)
	}
	root := doc.Content[0]
	wantLit := strconv.Itoa(SuiteVersion)
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "version" {
			v := root.Content[i+1]
			if v.Kind != yaml.ScalarNode || v.ShortTag() != "!!int" || v.Value != wantLit {
				return loaderr.Errorf("version", "set version: 1", "%w: line %d: version must be the integer %d, not %q", ErrInvalidSuite, v.Line, SuiteVersion, v.Value)
			}
		}
	}
	return nil
}

func normalizeSuiteValues(s *Suite) {
	if s.State != nil {
		s.State = normalizeMap(s.State)
	}
	for i := range s.Cases {
		tc := &s.Cases[i]
		if tc.State != nil {
			tc.State = normalizeMap(tc.State)
		}
		for j := range tc.Steps {
			st := &tc.Steps[j]
			if st.Step != nil {
				st.Step.DT = normalizeFloat(st.Step.DT)
			}
			if st.Emit != nil {
				st.Emit.Payload = normalizeVal(st.Emit.Payload)
			}
			if st.SetState != nil {
				st.SetState.Value = normalizeVal(st.SetState.Value)
			}
		}
		for j := range tc.Expect.Spawns {
			sp := &tc.Expect.Spawns[j]
			if sp.X != nil {
				v := normalizeFloat(*sp.X)
				sp.X = &v
			}
			if sp.Y != nil {
				v := normalizeFloat(*sp.Y)
				sp.Y = &v
			}
			if sp.Props != nil {
				sp.Props = normalizeMap(sp.Props)
			}
		}
		for j := range tc.Expect.Events {
			tc.Expect.Events[j].Payload = normalizeVal(tc.Expect.Events[j].Payload)
		}
		if tc.Expect.State != nil {
			tc.Expect.State = normalizeMap(tc.Expect.State)
		}
		for j := range tc.Expect.StateWrites {
			tc.Expect.StateWrites[j].Value = normalizeVal(tc.Expect.StateWrites[j].Value)
		}
	}
}

func normalizeFloat(f float64) float64 {
	if f == 0 && math.Signbit(f) {
		return 0
	}
	return f
}

func normalizeMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = normalizeVal(v)
	}
	return out
}

func normalizeVal(v any) any {
	switch x := v.(type) {
	case float64:
		return normalizeFloat(x)
	case float32:
		if x == 0 && math.Signbit(float64(x)) {
			return float32(0)
		}
		return x
	case map[string]any:
		return normalizeMap(x)
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = normalizeVal(val)
		}
		return out
	default:
		return v
	}
}

// EncodeSuite validates s and writes deterministic 2-space YAML.
func EncodeSuite(s Suite) ([]byte, error) {
	if s.Version == 0 {
		s.Version = SuiteVersion
	}
	normalizeSuiteValues(&s)
	if err := s.Validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(s); err != nil {
		return nil, fmt.Errorf("modtest: encode suite: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("modtest: encode suite: %w", err)
	}
	return buf.Bytes(), nil
}

// RunOptions configures [RunSuite] and [RunFile].
type RunOptions struct {
	// Surface overrides the kit surface loaded from suite.Kit or KitPath.
	Surface *modding.Surface
	// KitPath overrides suite.Kit (accepting a kit directory or modkit.yaml file).
	KitPath string
	// ModDir overrides suite.Mod when non-empty.
	ModDir string
	// HostModules supplies live Go host modules for mods importing custom modules.
	HostModules []modding.ModModule
}

// CaseResult holds the outcome of one [TestCase].
type CaseResult struct {
	Name     string
	Passed   bool
	Failures []string
	Duration time.Duration
}

// Report summarizes all cases executed by [RunSuite] or [RunFile].
type Report struct {
	SuiteName string
	Results   []CaseResult
}

// OK reports whether every test case in r passed.
func (r *Report) OK() bool {
	for _, res := range r.Results {
		if !res.Passed {
			return false
		}
	}
	return len(r.Results) > 0
}

// String formats r as a readable test report.
func (r *Report) String() string {
	var b strings.Builder
	passed := 0
	for _, res := range r.Results {
		if res.Passed {
			passed++
			fmt.Fprintf(&b, "PASS %s (%s)\n", res.Name, res.Duration.Round(time.Millisecond))
		} else {
			fmt.Fprintf(&b, "FAIL %s (%s)\n", res.Name, res.Duration.Round(time.Millisecond))
			for _, f := range res.Failures {
				fmt.Fprintf(&b, "  - %s\n", f)
			}
		}
	}
	fmt.Fprintf(&b, "%s: %d/%d passed\n", r.SuiteName, passed, len(r.Results))
	return b.String()
}

// RunFile parses the YAML test suite at testPath and executes every test case.
func RunFile(testPath string, opts RunOptions) (*Report, error) {
	data, err := os.ReadFile(testPath)
	if err != nil {
		return nil, err
	}
	suite, err := ParseSuite(data)
	if err != nil {
		return nil, err
	}
	return RunSuite(filepath.Dir(testPath), suite, opts)
}

// RunSuite executes every test case in suite with paths resolved relative to baseDir.
func RunSuite(baseDir string, suite Suite, opts RunOptions) (*Report, error) {
	if err := suite.Validate(); err != nil {
		return nil, err
	}
	modDir := opts.ModDir
	if modDir == "" {
		rel := suite.Mod
		if rel == "" {
			rel = "."
		}
		if filepath.IsAbs(rel) {
			modDir = rel
		} else {
			modDir = filepath.Join(baseDir, filepath.FromSlash(rel))
		}
	}

	surface := opts.Surface
	if surface == nil {
		kitPath := opts.KitPath
		if kitPath == "" && suite.Kit != "" {
			if filepath.IsAbs(suite.Kit) {
				kitPath = suite.Kit
			} else {
				kitPath = filepath.Join(baseDir, filepath.FromSlash(suite.Kit))
			}
		}
		if kitPath != "" {
			loaded, err := LoadSurfacePath(kitPath)
			if err != nil {
				return nil, err
			}
			surface = &loaded
		}
	}

	report := &Report{
		SuiteName: suite.Name,
		Results:   make([]CaseResult, 0, len(suite.Cases)),
	}
	for _, tc := range suite.Cases {
		res := runCase(modDir, surface, suite, tc, opts.HostModules)
		report.Results = append(report.Results, res)
	}
	return report, nil
}

// LoadSurfacePath loads a [modding.Surface] from either a modkit.yaml file path
// or a kit directory containing modkit.yaml.
func LoadSurfacePath(path string) (modding.Surface, error) {
	info, err := os.Stat(path)
	if err != nil {
		return modding.Surface{}, err
	}
	filePath := path
	if info.IsDir() {
		filePath = filepath.Join(path, modding.KitManifestFile)
	}
	data, err := os.ReadFile(filePath)
	if err != nil {
		return modding.Surface{}, err
	}
	return modding.ParseSurface(data)
}

func runCase(modDir string, surface *modding.Surface, suite Suite, tc TestCase, hostModules []modding.ModModule) CaseResult {
	start := time.Now()
	res := CaseResult{Name: tc.Name}

	initState := make(map[string]any, len(suite.State)+len(tc.State))
	for k, v := range suite.State {
		initState[k] = cloneValue(v)
	}
	for k, v := range tc.State {
		initState[k] = cloneValue(v)
	}

	h, err := New(Options{
		Surface:      surface,
		GameVersion:  suite.GameVersion,
		Platform:     suite.Platform,
		InitialState: initState,
		HostModules:  hostModules,
	})
	if err != nil {
		res.Failures = append(res.Failures, fmt.Sprintf("harness init failed: %v", err))
		res.Duration = time.Since(start)
		return res
	}
	defer h.Close()

	manifest, loadErr := h.LoadDir(modDir)
	wantFailed := tc.Expect.Failed != nil && *tc.Expect.Failed
	if loadErr != nil {
		if wantFailed {
			res.Passed = true
			res.Duration = time.Since(start)
			return res
		}
		res.Failures = append(res.Failures, fmt.Sprintf("load mod failed: %v", loadErr))
		res.Duration = time.Since(start)
		return res
	}

	for _, st := range tc.Steps {
		switch {
		case st.Step != nil:
			count := st.Step.Count
			if count == 0 {
				count = 1
			}
			h.Step(count, st.Step.DT)
		case st.Emit != nil:
			h.Emit(st.Emit.Name, cloneValue(st.Emit.Payload))
		case st.SetState != nil:
			h.SetState(st.SetState.Key, cloneValue(st.SetState.Value))
		case st.Reload:
			if err := h.Manager().Reload(manifest.ID); err != nil {
				if !wantFailed {
					res.Failures = append(res.Failures, fmt.Sprintf("reload failed: %v", err))
				}
			}
			h.drainPosts()
		}
	}

	info, _ := h.Manager().Info(manifest.ID)
	failed := info.State == modding.StateFailed
	if wantFailed && !failed {
		res.Failures = append(res.Failures, fmt.Sprintf("expected mod %q to fail, but state is %s", manifest.ID, info.State))
	} else if !wantFailed && failed {
		res.Failures = append(res.Failures, fmt.Sprintf("mod %q entered failed state: %v", manifest.ID, info.Error))
	}

	checkExpectations(h, tc.Expect, &res.Failures)

	res.Passed = len(res.Failures) == 0
	res.Duration = time.Since(start)
	return res
}

func checkExpectations(h *Harness, exp Expectation, failures *[]string) {
	spawns := h.Spawns()
	if exp.SpawnCount != nil && len(spawns) != *exp.SpawnCount {
		*failures = append(*failures, fmt.Sprintf("spawn count = %d, want %d", len(spawns), *exp.SpawnCount))
	}
	for i, want := range exp.Spawns {
		if !slices.ContainsFunc(spawns, func(got modding.SpawnRequest) bool { return matchSpawn(got, want) }) {
			*failures = append(*failures, fmt.Sprintf("expected spawn[%d] (%+v) not observed; got %+v", i, want, spawns))
		}
	}

	events := h.Events()
	if exp.EventCount != nil && len(events) != *exp.EventCount {
		*failures = append(*failures, fmt.Sprintf("event count = %d, want %d", len(events), *exp.EventCount))
	}
	for i, want := range exp.Events {
		if !slices.ContainsFunc(events, func(got modding.Event) bool { return matchEvent(got, want) }) {
			*failures = append(*failures, fmt.Sprintf("expected event[%d] (%+v) not observed; got %+v", i, want, events))
		}
	}

	for _, key := range slices.Sorted(maps.Keys(exp.State)) {
		want := exp.State[key]
		got, ok := h.State(key)
		if !ok {
			*failures = append(*failures, fmt.Sprintf("state[%q] is absent, want %v", key, want))
			continue
		}
		if !valuesMatch(got, want) {
			*failures = append(*failures, fmt.Sprintf("state[%q] = %#v, want %#v", key, got, want))
		}
	}

	writes := h.StateWrites()
	for i, want := range exp.StateWrites {
		if !slices.ContainsFunc(writes, func(got StateWrite) bool {
			return got.Key == want.Key && valuesMatch(got.Value, want.Value)
		}) {
			*failures = append(*failures, fmt.Sprintf("expected stateWrite[%d] (%s=%v) not observed; got %+v", i, want.Key, want.Value, writes))
		}
	}

	sounds := h.Sounds()
	for i, want := range exp.Sounds {
		if !slices.ContainsFunc(sounds, func(got modding.SoundRequest) bool {
			if got.Name != want.Name {
				return false
			}
			if want.Loop != nil && got.Loop != *want.Loop {
				return false
			}
			return true
		}) {
			*failures = append(*failures, fmt.Sprintf("expected sound[%d] (%+v) not observed; got %+v", i, want, sounds))
		}
	}

	logs := h.Logs()
	for i, want := range exp.Logs {
		if !slices.ContainsFunc(logs, func(got modding.LogEntry) bool {
			if want.Equals != "" {
				return got.Message == want.Equals
			}
			return strings.Contains(got.Message, want.Contains)
		}) {
			var msgs []string
			for _, l := range logs {
				msgs = append(msgs, l.Message)
			}
			*failures = append(*failures, fmt.Sprintf("expected log[%d] (%+v) not observed; got %q", i, want, msgs))
		}
	}

	if len(exp.Panels) > 0 {
		panels := h.Panels("")
		for i, want := range exp.Panels {
			if !slices.ContainsFunc(panels, func(got modding.Panel) bool {
				if got.ID != want.ID {
					return false
				}
				if want.Slot != "" && got.Slot != want.Slot {
					return false
				}
				return true
			}) {
				*failures = append(*failures, fmt.Sprintf("expected panel[%d] (id=%q slot=%q) not mounted", i, want.ID, want.Slot))
			}
		}
	}
}

func matchSpawn(got modding.SpawnRequest, want SpawnExpect) bool {
	if got.Prefab != want.Prefab {
		return false
	}
	if want.X != nil && math.Abs(got.X-*want.X) > 1e-6 {
		return false
	}
	if want.Y != nil && math.Abs(got.Y-*want.Y) > 1e-6 {
		return false
	}
	if len(want.Props) > 0 {
		if !mapSubsetMatch(got.Props, want.Props) {
			return false
		}
	}
	return true
}

func matchEvent(got modding.Event, want EventExpect) bool {
	if got.Name != want.Name {
		return false
	}
	if want.Payload == nil {
		return true
	}
	if wantMap, ok := want.Payload.(map[string]any); ok {
		gotMap, ok := got.Payload.(map[string]any)
		if !ok {
			return false
		}
		return mapSubsetMatch(gotMap, wantMap)
	}
	return valuesMatch(got.Payload, want.Payload)
}

func mapSubsetMatch(got, want map[string]any) bool {
	for k, wv := range want {
		gv, ok := got[k]
		if !ok || !valuesMatch(gv, wv) {
			return false
		}
	}
	return true
}

func valuesMatch(got, want any) bool {
	if gn, gok := asFloat64(got); gok {
		if wn, wok := asFloat64(want); wok {
			return math.Abs(gn-wn) <= 1e-6
		}
	}
	if gm, gok := got.(map[string]any); gok {
		if wm, wok := want.(map[string]any); wok {
			if len(gm) != len(wm) {
				return false
			}
			return mapSubsetMatch(gm, wm)
		}
	}
	if gs, gok := got.([]any); gok {
		if ws, wok := want.([]any); wok {
			if len(gs) != len(ws) {
				return false
			}
			for i := range gs {
				if !valuesMatch(gs[i], ws[i]) {
					return false
				}
			}
			return true
		}
	}
	return reflect.DeepEqual(got, want)
}

func asFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int8:
		return float64(n), true
	case int16:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint8:
		return float64(n), true
	case uint16:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint64:
		return float64(n), true
	case float32:
		return float64(n), true
	case float64:
		return n, true
	default:
		return 0, false
	}
}

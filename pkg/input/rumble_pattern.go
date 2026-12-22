package input

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// RumblePatternVersion is the only rumble pattern format version ParseRumblePattern reads and EncodeRumblePattern writes.
const RumblePatternVersion = 1

// RumblePatternSchemaURL is where the JSON Schema of version 1 rumble patterns is published. EncodeRumblePattern writes it in a yaml-language-server comment on the first line so editors and AI tools validate and complete pattern files as they are written.
const RumblePatternSchemaURL = "https://nsgo.games/schemas/rumble.v1.json"

// RumblePatternSchemaComment is the first line EncodeRumblePattern writes: a YAML comment pointing a YAML language server at RumblePatternSchemaURL. ParseRumblePattern ignores it like any other comment.
const RumblePatternSchemaComment = "# yaml-language-server: $schema=" + RumblePatternSchemaURL

// MaxRumblePatternDuration is the longest a rumble pattern file may play, summed over its steps. A longer effect, such as an engine running for a whole level, replays a short pattern instead.
const MaxRumblePatternDuration = time.Minute

// maxRumblePatternMs is MaxRumblePatternDuration in milliseconds, the most the steps of a pattern may add up to.
const maxRumblePatternMs = int64(MaxRumblePatternDuration / time.Millisecond)

// RumblePatternDoc is the root of a versioned YAML rumble pattern document, conventionally a *.rumble.yaml file next to the sound it accompanies. ParseRumblePattern reads it into the []RumbleStep Haptics.PlayPattern plays, and EncodeRumblePattern writes one from them.
type RumblePatternDoc struct {
	// Version is the schema version; it must equal RumblePatternVersion (1).
	Version int `yaml:"version" schema:"required"`
	// Steps are the pattern's segments, played in order; together they last at most MaxRumblePatternDuration (one minute).
	Steps []RumbleStepDoc `yaml:"steps" schema:"required,minItems=1"`
}

// RumbleStepDoc is one segment of a RumblePatternDoc, read into a RumbleStep. A step with low and high both left out is a pause.
type RumbleStepDoc struct {
	// Low is the low-frequency (heavy) motor strength in [0, 1], RumbleStep.LowFreq; left out, it is 0.
	Low float32 `yaml:"low,omitempty" schema:"minimum=0,maximum=1"`
	// High is the high-frequency (light) motor strength in [0, 1], RumbleStep.HighFreq; left out, it is 0.
	High float32 `yaml:"high,omitempty" schema:"minimum=0,maximum=1"`
	// Ms is how long the step lasts, in whole milliseconds, RumbleStep.Duration.
	Ms int64 `yaml:"ms" schema:"required,minimum=1,maximum=60000"`
}

const (
	fixRumblePattern     = "correct the field as the rumble pattern schema describes (version 1, at https://nsgo.games/schemas/rumble.v1.json)"
	fixReadRumblePattern = "check that the rumble pattern file exists at that path in the game's files"
)

// ParseRumblePattern decodes a version-1 rumble pattern YAML document into the steps it lists, for Haptics.PlayPattern. It refuses unknown fields, a second YAML document, a missing or unsupported version, a pattern without steps, strengths outside [0, 1], durations that are not a positive whole number of milliseconds and patterns longer than MaxRumblePatternDuration.
//
// Errors are *loaderr.Error values carrying the line, column, field path and a fix; a caller that read the pattern from a file names it with loaderr.WithFile, as LoadRumblePatternFS does.
func ParseRumblePattern(data []byte) ([]RumbleStep, error) {
	steps, err := parseRumblePattern(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixRumblePattern)
	}
	return steps, nil
}

func parseRumblePattern(data []byte) ([]RumbleStep, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, &loaderr.Error{Problem: "empty rumble pattern", Fix: "write a document with version: 1 and its steps"}
	}
	var doc RumblePatternDoc
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, &loaderr.Error{Problem: "a second YAML document follows the rumble pattern", Fix: "keep one document in the file; remove what follows the first"}
		}
		return nil, err
	}
	if err := checkRumbleIntegers(data); err != nil {
		return nil, err
	}
	if err := validateRumblePattern(doc); err != nil {
		return nil, err
	}
	steps := make([]RumbleStep, len(doc.Steps))
	for i, s := range doc.Steps {
		steps[i] = RumbleStep{LowFreq: s.Low, HighFreq: s.High, Duration: time.Duration(s.Ms) * time.Millisecond}
	}
	return steps, nil
}

// checkRumbleIntegers refuses a version or ms that is not a YAML integer, such as 1.5, which go.yaml.in/yaml/v3 truncates when it decodes the value into an int field, so version: 1.5 would read as version 1. It decodes the document a second time with those fields untyped, so aliases and merge keys resolve as they did for the document.
func checkRumbleIntegers(data []byte) error {
	var shadow struct {
		Version any `yaml:"version"`
		Steps   []struct {
			Ms any `yaml:"ms"`
		} `yaml:"steps"`
	}
	if err := yaml.Unmarshal(data, &shadow); err != nil {
		return err
	}
	switch shadow.Version.(type) {
	case nil, int, int64, uint64:
	default:
		return &loaderr.Error{
			Field:    "version",
			Problem:  fmt.Sprintf("version %v is not a whole number", shadow.Version),
			Expected: fmt.Sprint(RumblePatternVersion),
			Fix:      fmt.Sprintf("write version: %d, the rumble pattern version this build reads", RumblePatternVersion),
		}
	}
	for i, s := range shadow.Steps {
		switch s.Ms.(type) {
		case nil, int, int64, uint64:
			continue
		}
		return &loaderr.Error{
			Field:    loaderr.Path("steps", i, "ms"),
			Problem:  fmt.Sprintf("step %d's ms %v is not a whole number", i, s.Ms),
			Expected: "a whole number of milliseconds, at least 1",
			Fix:      "write the step's duration in whole milliseconds, such as 45",
		}
	}
	return nil
}

// LoadRumblePatternFS reads and parses the rumble pattern at name in fsys, such as a game's embedded assets, so an effect names its pattern by path.
//
// Errors are *loaderr.Error values that name the file.
func LoadRumblePatternFS(fsys fs.FS, name string) ([]RumbleStep, error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, loaderr.Locate(fmt.Errorf("input: read rumble pattern %s: %w", name, err), name, nil, fixReadRumblePattern)
	}
	steps, err := ParseRumblePattern(data)
	if err != nil {
		return nil, loaderr.WithFile(err, name)
	}
	return steps, nil
}

// EncodeRumblePattern validates steps as ParseRumblePattern does and writes them as a version-1 rumble pattern: deterministic 2-space YAML prefixed with RumblePatternSchemaComment, one step per line in flow style, and a strength of 0 left out. ParseRumblePattern(EncodeRumblePattern(steps)) equals steps, and a document EncodeRumblePattern wrote round-trips through ParseRumblePattern and EncodeRumblePattern byte for byte; another document is normalized to that form, losing its comments other than the schema line.
//
// A step's Duration must be a whole number of milliseconds, since the format stores milliseconds. Errors are *loaderr.Error values naming the field of the document the step would be written to, such as steps[2].ms.
func EncodeRumblePattern(steps []RumbleStep) ([]byte, error) {
	doc := RumblePatternDoc{Version: RumblePatternVersion, Steps: make([]RumbleStepDoc, len(steps))}
	for i, s := range steps {
		if s.Duration%time.Millisecond != 0 {
			return nil, &loaderr.Error{
				Field:    loaderr.Path("steps", i, "ms"),
				Problem:  fmt.Sprintf("step %d lasts %v, which is not a whole number of milliseconds", i, s.Duration),
				Expected: "a whole number of milliseconds, at least 1",
				Fix:      fmt.Sprintf("round the step's duration to %v", s.Duration.Round(time.Millisecond)),
			}
		}
		// A negative or zero result is refused below.
		doc.Steps[i] = RumbleStepDoc{Low: s.LowFreq, High: s.HighFreq, Ms: int64(s.Duration / time.Millisecond)}
	}
	if err := validateRumblePattern(doc); err != nil {
		return nil, err
	}
	var root yaml.Node
	if err := root.Encode(doc); err != nil {
		return nil, fmt.Errorf("input: encode rumble pattern: %w", err)
	}
	if seq := mappingValue(&root, "steps"); seq != nil {
		for _, step := range seq.Content {
			step.Style = yaml.FlowStyle
		}
	}
	var buf bytes.Buffer
	buf.WriteString(RumblePatternSchemaComment + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&root); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("input: encode rumble pattern: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("input: encode rumble pattern: %w", err)
	}
	return buf.Bytes(), nil
}

// validateRumblePattern checks doc against the version 1 format, visiting steps in order and each step's low, high and ms in turn, so a pattern with several problems always reports the same one. Durations are summed in milliseconds after each is bounded, so no value overflows.
func validateRumblePattern(doc RumblePatternDoc) error {
	if doc.Version != RumblePatternVersion {
		problem := fmt.Sprintf("unsupported version %d", doc.Version)
		if doc.Version == 0 {
			problem = "missing version"
		}
		return &loaderr.Error{Field: "version", Problem: problem, Expected: fmt.Sprint(RumblePatternVersion), Fix: fmt.Sprintf("write version: %d, the rumble pattern version this build reads", RumblePatternVersion)}
	}
	if len(doc.Steps) == 0 {
		return loaderr.Errorf("steps", "add at least one step, such as {low: 0.5, high: 0.3, ms: 60}", "the rumble pattern has no steps")
	}
	var total int64
	for i, s := range doc.Steps {
		if !(s.Low >= 0 && s.Low <= 1) {
			return rumbleStrengthError(i, "low", s.Low)
		}
		if !(s.High >= 0 && s.High <= 1) {
			return rumbleStrengthError(i, "high", s.High)
		}
		if s.Ms <= 0 {
			return &loaderr.Error{
				Field:    loaderr.Path("steps", i, "ms"),
				Problem:  fmt.Sprintf("step %d lasts %d ms, which is not positive", i, s.Ms),
				Expected: "a whole number of milliseconds, at least 1",
				Fix:      "write how many milliseconds the step lasts; for a pause, leave out low and high instead",
			}
		}
		if s.Ms > maxRumblePatternMs-total {
			return &loaderr.Error{
				Field:    loaderr.Path("steps", i, "ms"),
				Problem:  fmt.Sprintf("step %d lasts %d ms, which runs the pattern past %v", i, s.Ms, MaxRumblePatternDuration),
				Expected: fmt.Sprintf("steps that add up to at most %d ms", maxRumblePatternMs),
				Fix:      "shorten the steps, or play a shorter pattern again from the game while the effect lasts",
			}
		}
		total += s.Ms
	}
	return nil
}

func rumbleStrengthError(step int, field string, v float32) error {
	return &loaderr.Error{
		Field:    loaderr.Path("steps", step, field),
		Problem:  fmt.Sprintf("step %d's %s strength %v is outside [0, 1]", step, field, v),
		Expected: "a number from 0 to 1",
		Fix:      "write a motor strength from 0 (off) to 1 (full)",
	}
}

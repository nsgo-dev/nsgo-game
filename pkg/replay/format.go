package replay

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// recordingDoc is the YAML form of a Recording. Field order here is the key order Encode writes. Seed and TotalSteps are pointers so a missing key is refused rather than read as 0, which would replay from the wrong seed or as an empty run.
type recordingDoc struct {
	Version     int               `yaml:"version"`
	Seed        *uint64           `yaml:"seed"`
	Rate        int               `yaml:"rate"`
	Actions     []string          `yaml:"actions,omitempty,flow"`
	Axes        []string          `yaml:"axes,omitempty,flow"`
	TotalSteps  *int              `yaml:"total_steps"`
	Build       string            `yaml:"build,omitempty"`
	Ticket      string            `yaml:"ticket,omitempty"`
	Result      map[string]string `yaml:"result,omitempty"`
	Checkpoints []checkpointDoc   `yaml:"checkpoints,omitempty"`
	Steps       []stepDoc         `yaml:"steps,omitempty"`
}

// checkpointDoc is the YAML form of a Checkpoint. Step is a pointer so a missing step key is refused rather than read as step 0.
type checkpointDoc struct {
	Step      *int   `yaml:"step"`
	StateHash string `yaml:"state_hash"`
}

// MarshalYAML writes the checkpoint as a flow mapping so every checkpoint stays on one line.
func (c checkpointDoc) MarshalYAML() (any, error) {
	type plain checkpointDoc
	var n yaml.Node
	if err := n.Encode(plain(c)); err != nil {
		return nil, err
	}
	n.Style = yaml.FlowStyle
	return &n, nil
}

// stepDoc is the YAML form of a StepEvent, naming actions and axes instead of indexing them. Step is a pointer so a missing step key is refused rather than read as step 0.
type stepDoc struct {
	Step    *int       `yaml:"step"`
	Press   []string   `yaml:"press,omitempty,flow"`
	Release []string   `yaml:"release,omitempty,flow"`
	Axes    axisValues `yaml:"axes,omitempty"`
}

// MarshalYAML writes the step as a flow mapping so every event stays on one line.
func (s stepDoc) MarshalYAML() (any, error) {
	type plain stepDoc
	var n yaml.Node
	if err := n.Encode(plain(s)); err != nil {
		return nil, err
	}
	n.Style = yaml.FlowStyle
	return &n, nil
}

// axisValue is one axis name and its new value within a step.
type axisValue struct {
	name  string
	value float64
}

// axisValues is an ordered mapping from axis name to value. It keeps the order written in the file so a load and save round trip does not reorder keys.
type axisValues []axisValue

// MarshalYAML writes the axis values as a flow mapping in slice order. Negative zero is written as 0, because YAML reads the plain scalar -0 back as the integer 0 and the text would otherwise change on the next save.
func (a axisValues) MarshalYAML() (any, error) {
	n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: yaml.FlowStyle}
	for _, av := range a {
		var k, v yaml.Node
		if err := k.Encode(av.name); err != nil {
			return nil, err
		}
		value := av.value
		if value == 0 {
			value = 0
		}
		if err := v.Encode(value); err != nil {
			return nil, err
		}
		n.Content = append(n.Content, &k, &v)
	}
	return n, nil
}

// UnmarshalYAML reads a mapping from axis name to number, keeping key order and refusing repeated names. A written -0.0 is read as 0 so every zero decodes and encodes the same way.
func (a *axisValues) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return &loaderr.Error{Line: node.Line, Column: node.Column, Problem: "axes must map axis names to values", Fix: "write axes as a mapping such as {move_x: 1}"}
	}
	out := make(axisValues, 0, len(node.Content)/2)
	seen := make(map[string]struct{}, len(node.Content)/2)
	for i := 0; i+1 < len(node.Content); i += 2 {
		k, v := node.Content[i], node.Content[i+1]
		var av axisValue
		if err := k.Decode(&av.name); err != nil {
			return err
		}
		if _, dup := seen[av.name]; dup {
			return &loaderr.Error{Line: k.Line, Column: k.Column, Problem: fmt.Sprintf("axis %q is listed more than once", av.name), Fix: "set each axis once per step"}
		}
		seen[av.name] = struct{}{}
		if err := v.Decode(&av.value); err != nil {
			return err
		}
		if av.value == 0 {
			av.value = 0
		}
		out = append(out, av)
	}
	*a = out
	return nil
}

// Encode validates r and writes it as deterministic YAML text: a header with the version, seed, rate, watched names and total step count, then one line per step on which input changed.
//
//	version: 2
//	seed: 99537266
//	rate: 60
//	actions: [left, right, jump, dash]
//	axes: [move_x]
//	total_steps: 254
//	steps:
//	  - {step: 6, press: [right], axes: {move_x: 1}}
//	  - {step: 85, press: [jump, dash]}
//	  - {step: 95, release: [jump, dash]}
//
// Each step line names the actions it presses and releases and the new values of the axes that changed. The same Recording always encodes to the same bytes, and Decode followed by Encode reproduces a file Encode wrote byte for byte.
func (r *Recording) Encode() ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	if out, ok := tryEncodeReplayFast(r); ok {
		return out, nil
	}
	seed, totalSteps := r.Seed, r.TotalSteps
	doc := recordingDoc{
		Version:    r.Version,
		Seed:       &seed,
		Rate:       r.Rate,
		Actions:    r.Actions,
		Axes:       r.Axes,
		TotalSteps: &totalSteps,
		Build:      r.Build, Ticket: r.Ticket, Result: r.Result,
	}
	if len(r.Checkpoints) > 0 {
		doc.Checkpoints = make([]checkpointDoc, len(r.Checkpoints))
		for i, cp := range r.Checkpoints {
			step := cp.Step
			doc.Checkpoints[i] = checkpointDoc{Step: &step, StateHash: cp.StateHash}
		}
	}
	if len(r.Events) > 0 {
		doc.Steps = make([]stepDoc, len(r.Events))
		for i, ev := range r.Events {
			step := ev.Step
			sd := stepDoc{Step: &step}
			if len(ev.Press) > 0 {
				sd.Press = make([]string, len(ev.Press))
				for j, idx := range ev.Press {
					sd.Press[j] = r.Actions[idx]
				}
			}
			if len(ev.Release) > 0 {
				sd.Release = make([]string, len(ev.Release))
				for j, idx := range ev.Release {
					sd.Release[j] = r.Actions[idx]
				}
			}
			if len(ev.Axes) > 0 {
				sd.Axes = make(axisValues, len(ev.Axes))
				for j, ch := range ev.Axes {
					sd.Axes[j] = axisValue{name: r.Axes[ch.Index], value: ch.Value}
				}
			}
			doc.Steps[i] = sd
		}
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("replay: encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("replay: encode: %w", err)
	}
	return buf.Bytes(), nil
}

// isSafeReplayIdent reports whether s is unambiguously a plain YAML string scalar
// (never interpreted by YAML 1.1/1.2 as bool, null, int, float, or syntax).
func isSafeReplayIdent(s string) bool {
	if len(s) == 0 {
		return false
	}
	c0 := s[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= 'A' && c0 <= 'Z')) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.') {
			return false
		}
	}
	switch s {
	case "y", "Y", "n", "N",
		"yes", "Yes", "YES", "no", "No", "NO",
		"true", "True", "TRUE", "false", "False", "FALSE",
		"on", "On", "ON", "off", "Off", "OFF",
		"null", "Null", "NULL":
		return false
	}
	return true
}

func tryEncodeReplayFast(r *Recording) ([]byte, bool) {
	if len(r.Checkpoints) > 0 {
		return nil, false
	}
	if r.Build != "" && !isSafeReplayIdent(r.Build) {
		return nil, false
	}
	if r.Ticket != "" && !isSafeReplayIdent(r.Ticket) {
		return nil, false
	}
	for _, a := range r.Actions {
		if !isSafeReplayIdent(a) {
			return nil, false
		}
	}
	for _, a := range r.Axes {
		if !isSafeReplayIdent(a) {
			return nil, false
		}
	}
	var resultKeys []string
	if len(r.Result) > 0 {
		resultKeys = make([]string, 0, len(r.Result))
		for k, v := range r.Result {
			if !isSafeReplayIdent(k) || !isSafeReplayIdent(v) {
				return nil, false
			}
			resultKeys = append(resultKeys, k)
		}
		slices.Sort(resultKeys)
	}

	est := 128 + len(r.Actions)*10 + len(r.Axes)*10 + len(r.Events)*48 + len(resultKeys)*24
	buf := make([]byte, 0, est)

	buf = append(buf, "version: "...)
	buf = strconv.AppendInt(buf, int64(r.Version), 10)
	buf = append(buf, "\nseed: "...)
	buf = strconv.AppendUint(buf, r.Seed, 10)
	buf = append(buf, "\nrate: "...)
	buf = strconv.AppendInt(buf, int64(r.Rate), 10)
	buf = append(buf, '\n')

	if len(r.Actions) > 0 {
		lineStart := len(buf)
		buf = append(buf, "actions: ["...)
		for i, a := range r.Actions {
			if i > 0 {
				buf = append(buf, ", "...)
			}
			buf = append(buf, a...)
		}
		buf = append(buf, "]\n"...)
		if len(buf)-lineStart > 78 {
			return nil, false
		}
	}
	if len(r.Axes) > 0 {
		lineStart := len(buf)
		buf = append(buf, "axes: ["...)
		for i, a := range r.Axes {
			if i > 0 {
				buf = append(buf, ", "...)
			}
			buf = append(buf, a...)
		}
		buf = append(buf, "]\n"...)
		if len(buf)-lineStart > 78 {
			return nil, false
		}
	}
	buf = append(buf, "total_steps: "...)
	buf = strconv.AppendInt(buf, int64(r.TotalSteps), 10)
	buf = append(buf, '\n')
	if r.Build != "" {
		buf = append(buf, "build: "...)
		buf = append(buf, r.Build...)
		buf = append(buf, '\n')
	}
	if r.Ticket != "" {
		buf = append(buf, "ticket: "...)
		buf = append(buf, r.Ticket...)
		buf = append(buf, '\n')
	}
	if len(resultKeys) > 0 {
		buf = append(buf, "result:\n"...)
		for _, k := range resultKeys {
			buf = append(buf, "  "...)
			buf = append(buf, k...)
			buf = append(buf, ": "...)
			buf = append(buf, r.Result[k]...)
			buf = append(buf, '\n')
		}
	}
	if len(r.Events) > 0 {
		buf = append(buf, "steps:\n"...)
		for i := range r.Events {
			ev := &r.Events[i]
			lineStart := len(buf)
			buf = append(buf, "  - {step: "...)
			buf = strconv.AppendInt(buf, int64(ev.Step), 10)
			if len(ev.Press) > 0 {
				buf = append(buf, ", press: ["...)
				for j, idx := range ev.Press {
					if j > 0 {
						buf = append(buf, ", "...)
					}
					buf = append(buf, r.Actions[idx]...)
				}
				buf = append(buf, ']')
			}
			if len(ev.Release) > 0 {
				buf = append(buf, ", release: ["...)
				for j, idx := range ev.Release {
					if j > 0 {
						buf = append(buf, ", "...)
					}
					buf = append(buf, r.Actions[idx]...)
				}
				buf = append(buf, ']')
			}
			if len(ev.Axes) > 0 {
				buf = append(buf, ", axes: {"...)
				for j, ch := range ev.Axes {
					if j > 0 {
						buf = append(buf, ", "...)
					}
					buf = append(buf, r.Axes[ch.Index]...)
					buf = append(buf, ": "...)
					v := ch.Value
					if v == 0 {
						v = 0
					}
					buf = strconv.AppendFloat(buf, v, 'g', -1, 64)
				}
				buf = append(buf, '}')
			}
			buf = append(buf, "}\n"...)
			// yaml.v3 wraps flow lines near 80 columns; fall back if close to wrap limit.
			if len(buf)-lineStart > 78 {
				return nil, false
			}
		}
	}
	return buf, true
}

// Decode reads a Recording from the YAML text Encode writes, including text a person has edited, and validates it.
//
// Unknown keys, a missing seed, total_steps or step number, names that are not in the header's actions or axes, and trailing YAML documents are refused. Steps must be listed in increasing order. A recording with another version, such as the compact JSON of version 1, is refused with an error naming that version.
//
// Its errors are *loaderr.Error values that give the line and field of the problem and how to fix it; a caller that read data from a file names it with loaderr.WithFile, as LoadFile does.
func Decode(data []byte) (*Recording, error) {
	rec, err := decode(data)
	return rec, loaderr.Locate(err, "", data, fixRecordAgain)
}

func decode(data []byte) (*Recording, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", "pass the text of a recording that Encode or SaveFile wrote", "empty recording")
	}
	if len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b {
		return nil, loaderr.Errorf("", "decompress the file first; recordings are plain YAML text", "data is gzip-compressed")
	}
	if rec, ok := tryDecodeReplayFast(data); ok {
		return rec, nil
	}

	// Check the version before the strict decode so a recording in another version's layout reports its version instead of its first unknown key.
	var probe struct {
		Version int `yaml:"version"`
	}
	if err := yaml.Unmarshal(data, &probe); err != nil {
		return nil, err
	}
	if probe.Version != FormatVersion {
		fix := fixRecordAgain
		if probe.Version == 1 {
			fix = "upgrade version 1 JSON replays with 'go tool game migrate', or " + fixRecordAgain
		}
		return nil, &loaderr.Error{Field: "version", Problem: fmt.Sprintf("unsupported version %d", probe.Version), Expected: fmt.Sprint(FormatVersion), Fix: fix}
	}

	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var doc recordingDoc
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			e := &loaderr.Error{Line: extra.Line, Column: extra.Column, Problem: "unexpected trailing YAML document", Fix: "keep one recording in the file; remove the document that follows it"}
			if len(extra.Content) > 0 {
				e.Line, e.Column = extra.Content[0].Line, extra.Content[0].Column
			}
			return nil, e
		}
		return nil, err
	}

	if doc.Seed == nil {
		return nil, loaderr.Errorf("", "add seed: the random seed the recorded run started from", "missing seed")
	}
	if doc.TotalSteps == nil {
		return nil, loaderr.Errorf("", "add total_steps: the number of steps recorded", "missing total_steps")
	}
	rec := &Recording{
		Version:    doc.Version,
		Seed:       *doc.Seed,
		Rate:       doc.Rate,
		Actions:    doc.Actions,
		Axes:       doc.Axes,
		TotalSteps: *doc.TotalSteps, Build: doc.Build, Ticket: doc.Ticket, Result: doc.Result,
	}
	if err := validateNames("actions", "action", rec.Actions); err != nil {
		return nil, err
	}
	if err := validateNames("axes", "axis", rec.Axes); err != nil {
		return nil, err
	}
	actionIdx := indexNames(rec.Actions)
	axisIdx := indexNames(rec.Axes)

	if len(doc.Checkpoints) > 0 {
		rec.Checkpoints = make([]Checkpoint, len(doc.Checkpoints))
		for i, cd := range doc.Checkpoints {
			at := loaderr.Path("checkpoints", i)
			if cd.Step == nil {
				return nil, loaderr.Errorf(at, "add step: the completed step count the checkpoint was taken at", "checkpoints entry %d has no step", i)
			}
			rec.Checkpoints[i] = Checkpoint{Step: *cd.Step, StateHash: cd.StateHash}
		}
	}
	if len(doc.Steps) > 0 {
		rec.Events = make([]StepEvent, len(doc.Steps))
		for i, sd := range doc.Steps {
			at := loaderr.Path("steps", i)
			if sd.Step == nil {
				return nil, loaderr.Errorf(at, "add step: the zero-based step the changes happen on", "steps entry %d has no step", i)
			}
			ev := StepEvent{Step: *sd.Step}
			var err error
			if ev.Press, err = lookupActions(actionIdx, loaderr.Join(at, "press"), ev.Step, "presses", sd.Press); err != nil {
				return nil, err
			}
			if ev.Release, err = lookupActions(actionIdx, loaderr.Join(at, "release"), ev.Step, "releases", sd.Release); err != nil {
				return nil, err
			}
			if len(sd.Axes) > 0 {
				ev.Axes = make([]AxisChange, len(sd.Axes))
				for j, av := range sd.Axes {
					idx, ok := axisIdx[av.name]
					if !ok {
						return nil, loaderr.Errorf(loaderr.Join(at, "axes", av.name), "add the axis to axes in the header, or correct its name", "step %d sets axis %q, which is not in axes", ev.Step, av.name)
					}
					ev.Axes[j] = AxisChange{Index: idx, Value: av.value}
				}
			}
			rec.Events[i] = ev
		}
	}
	if err := rec.Validate(); err != nil {
		return nil, err
	}
	return rec, nil
}

func indexNames(names []string) map[string]int {
	m := make(map[string]int, len(names))
	for i, name := range names {
		m[name] = i
	}
	return m
}

// lookupActions returns the indices of names in idx; field is where names is in the document.
func lookupActions(idx map[string]int, field string, step int, verb string, names []string) ([]int, error) {
	if len(names) == 0 {
		return nil, nil
	}
	out := make([]int, len(names))
	for i, name := range names {
		j, ok := idx[name]
		if !ok {
			return nil, loaderr.Errorf(loaderr.Join(field, i), "add the action to actions in the header, or correct its name", "step %d %s action %q, which is not in actions", step, verb, name)
		}
		out[i] = j
	}
	return out, nil
}

// tryDecodeReplayFast parses canonical replay YAML (as written by Encode) in a
// single zero-reflection pass. Any non-canonical YAML (comments, quotes, block
// steps, anchors/aliases, result maps, trailing documents, or invalid fields)
// returns (nil, false) so decode falls back to yaml.v3 for full YAML support
// and exact loaderr diagnostics.
func tryDecodeReplayFast(data []byte) (*Recording, bool) {
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		return nil, false
	}
	const (
		seenVersion = 1 << iota
		seenSeed
		seenRate
		seenActions
		seenAxes
		seenTotalSteps
		seenBuild
		seenTicket
		seenSteps
	)

	rec := &Recording{}
	var seen uint16
	inSteps := false
	stepIndent := -1

	// Lazy lookup helpers: small headers avoid map allocation entirely.
	var actionMap map[string]int
	var axisMap map[string]int
	lookupAction := func(b []byte) (int, bool) {
		if actionMap != nil {
			idx, ok := actionMap[string(b)]
			return idx, ok
		}
		for i, name := range rec.Actions {
			if len(name) == len(b) && name == string(b) {
				return i, true
			}
		}
		return 0, false
	}
	lookupAxis := func(b []byte) (int, bool) {
		if axisMap != nil {
			idx, ok := axisMap[string(b)]
			return idx, ok
		}
		for i, name := range rec.Axes {
			if len(name) == len(b) && name == string(b) {
				return i, true
			}
		}
		return 0, false
	}

	var intSlab []int
	var axisSlab []AxisChange

	pos := 0
	n := len(data)
	for pos < n {
		lineStart := pos
		nl := bytes.IndexByte(data[pos:], '\n')
		var line []byte
		if nl < 0 {
			line = data[pos:]
			pos = n
		} else {
			line = data[pos : pos+nl]
			pos += nl + 1
		}
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		indent := 0
		for indent < len(line) && line[indent] == ' ' {
			indent++
		}
		if indent < len(line) && line[indent] == '\t' {
			return nil, false
		}
		rest := trimReplayRight(line[indent:])
		if len(rest) == 0 {
			continue
		}
		if rest[0] == '#' || rest[0] == '&' || rest[0] == '*' || rest[0] == '!' || rest[0] == '%' {
			return nil, false
		}
		if indent == 0 {
			if bytes.HasPrefix(rest, []byte("---")) || bytes.HasPrefix(rest, []byte("...")) {
				return nil, false
			}
			inSteps = false
			colon := bytes.IndexByte(rest, ':')
			if colon <= 0 {
				return nil, false
			}
			key := rest[:colon]
			val := trimReplaySpace(rest[colon+1:])
			switch string(key) {
			case "version":
				if seen&seenVersion != 0 {
					return nil, false
				}
				seen |= seenVersion
				v, ok := parseReplayInt(val)
				if !ok || v != FormatVersion {
					return nil, false
				}
				rec.Version = v
			case "seed":
				if seen&seenSeed != 0 {
					return nil, false
				}
				seen |= seenSeed
				v, ok := parseReplayUint64(val)
				if !ok {
					return nil, false
				}
				rec.Seed = v
			case "rate":
				if seen&seenRate != 0 {
					return nil, false
				}
				seen |= seenRate
				v, ok := parseReplayInt(val)
				if !ok {
					return nil, false
				}
				rec.Rate = v
			case "actions":
				if seen&seenActions != 0 {
					return nil, false
				}
				seen |= seenActions
				names, ok := parseReplayFlowList(val)
				if !ok {
					return nil, false
				}
				rec.Actions = names
			case "axes":
				if seen&seenAxes != 0 {
					return nil, false
				}
				seen |= seenAxes
				names, ok := parseReplayFlowList(val)
				if !ok {
					return nil, false
				}
				rec.Axes = names
			case "total_steps":
				if seen&seenTotalSteps != 0 {
					return nil, false
				}
				seen |= seenTotalSteps
				v, ok := parseReplayInt(val)
				if !ok {
					return nil, false
				}
				rec.TotalSteps = v
			case "build":
				if seen&seenBuild != 0 || !isSafeReplayIdentBytes(val) {
					return nil, false
				}
				seen |= seenBuild
				rec.Build = string(val)
			case "ticket":
				if seen&seenTicket != 0 || !isSafeReplayIdentBytes(val) {
					return nil, false
				}
				seen |= seenTicket
				rec.Ticket = string(val)
			case "steps":
				if seen&seenSteps != 0 || len(val) != 0 {
					return nil, false
				}
				seen |= seenSteps
				inSteps = true
				if len(rec.Actions) > 16 {
					actionMap = indexNames(rec.Actions)
				}
				if len(rec.Axes) > 16 {
					axisMap = indexNames(rec.Axes)
				}
				est := bytes.Count(data[lineStart:], []byte("\n"))
				if est > 0 {
					rec.Events = make([]StepEvent, 0, est)
					intSlab = make([]int, 0, est*2)
					axisSlab = make([]AxisChange, 0, est)
				}
			default:
				return nil, false
			}
			continue
		}

		// Indented line: must be a flow-style step mapping under steps:.
		if !inSteps || len(rest) < 4 || rest[0] != '-' || rest[1] != ' ' {
			return nil, false
		}
		if stepIndent < 0 {
			stepIndent = indent
		} else if indent != stepIndent {
			return nil, false
		}
		body := trimReplaySpace(rest[2:])
		if len(body) < 2 || body[0] != '{' || body[len(body)-1] != '}' {
			return nil, false
		}
		ev, nextIntSlab, nextAxisSlab, ok := parseReplayFlowStep(body[1:len(body)-1], lookupAction, lookupAxis, intSlab, axisSlab)
		if !ok {
			return nil, false
		}
		intSlab = nextIntSlab
		axisSlab = nextAxisSlab
		rec.Events = append(rec.Events, ev)
	}

	if seen&(seenVersion|seenSeed|seenTotalSteps) != (seenVersion | seenSeed | seenTotalSteps) {
		return nil, false
	}
	if err := validateNames("actions", "action", rec.Actions); err != nil {
		return nil, false
	}
	if err := validateNames("axes", "axis", rec.Axes); err != nil {
		return nil, false
	}
	if err := rec.Validate(); err != nil {
		return nil, false
	}
	return rec, true
}

func parseReplayFlowStep(
	inner []byte,
	lookupAction func([]byte) (int, bool),
	lookupAxis func([]byte) (int, bool),
	intSlab []int,
	axisSlab []AxisChange,
) (StepEvent, []int, []AxisChange, bool) {
	const (
		fStep = 1 << iota
		fPress
		fRelease
		fAxes
	)
	var ev StepEvent
	var seen uint8
	i := 0
	n := len(inner)
	for i < n {
		for i < n && inner[i] == ' ' {
			i++
		}
		if i >= n {
			break
		}
		keyStart := i
		for i < n && inner[i] != ':' && inner[i] != ',' && inner[i] != '{' && inner[i] != '[' {
			i++
		}
		if i >= n || inner[i] != ':' {
			return ev, intSlab, axisSlab, false
		}
		key := trimReplayRight(inner[keyStart:i])
		i++ // skip ':'
		for i < n && inner[i] == ' ' {
			i++
		}
		switch string(key) {
		case "step":
			if seen&fStep != 0 {
				return ev, intSlab, axisSlab, false
			}
			seen |= fStep
			valStart := i
			for i < n && inner[i] != ',' {
				i++
			}
			v, ok := parseReplayInt(trimReplayRight(inner[valStart:i]))
			if !ok {
				return ev, intSlab, axisSlab, false
			}
			ev.Step = v
		case "press":
			if seen&fPress != 0 || i >= n || inner[i] != '[' {
				return ev, intSlab, axisSlab, false
			}
			seen |= fPress
			closeIdx := bytes.IndexByte(inner[i:], ']')
			if closeIdx < 0 {
				return ev, intSlab, axisSlab, false
			}
			listInner := inner[i+1 : i+closeIdx]
			i += closeIdx + 1
			for i < n && inner[i] == ' ' {
				i++
			}
			startLen := len(intSlab)
			var ok bool
			intSlab, ok = parseReplayActionIndices(listInner, lookupAction, intSlab)
			if !ok {
				return ev, intSlab, axisSlab, false
			}
			if len(intSlab) > startLen {
				ev.Press = intSlab[startLen:len(intSlab):len(intSlab)]
			}
		case "release":
			if seen&fRelease != 0 || i >= n || inner[i] != '[' {
				return ev, intSlab, axisSlab, false
			}
			seen |= fRelease
			closeIdx := bytes.IndexByte(inner[i:], ']')
			if closeIdx < 0 {
				return ev, intSlab, axisSlab, false
			}
			listInner := inner[i+1 : i+closeIdx]
			i += closeIdx + 1
			for i < n && inner[i] == ' ' {
				i++
			}
			startLen := len(intSlab)
			var ok bool
			intSlab, ok = parseReplayActionIndices(listInner, lookupAction, intSlab)
			if !ok {
				return ev, intSlab, axisSlab, false
			}
			if len(intSlab) > startLen {
				ev.Release = intSlab[startLen:len(intSlab):len(intSlab)]
			}
		case "axes":
			if seen&fAxes != 0 || i >= n || inner[i] != '{' {
				return ev, intSlab, axisSlab, false
			}
			seen |= fAxes
			closeIdx := bytes.IndexByte(inner[i:], '}')
			if closeIdx < 0 {
				return ev, intSlab, axisSlab, false
			}
			mapInner := inner[i+1 : i+closeIdx]
			i += closeIdx + 1
			for i < n && inner[i] == ' ' {
				i++
			}
			startLen := len(axisSlab)
			var ok bool
			axisSlab, ok = parseReplayAxesMap(mapInner, lookupAxis, axisSlab)
			if !ok {
				return ev, intSlab, axisSlab, false
			}
			if len(axisSlab) > startLen {
				ev.Axes = axisSlab[startLen:len(axisSlab):len(axisSlab)]
			}
		default:
			return ev, intSlab, axisSlab, false
		}
		if i < n {
			if inner[i] != ',' {
				return ev, intSlab, axisSlab, false
			}
			i++
		}
	}
	if seen&fStep == 0 {
		return ev, intSlab, axisSlab, false
	}
	return ev, intSlab, axisSlab, true
}

func parseReplayActionIndices(inner []byte, lookup func([]byte) (int, bool), dst []int) ([]int, bool) {
	inner = trimReplaySpace(inner)
	if len(inner) == 0 {
		return dst, true
	}
	i := 0
	for i < len(inner) {
		start := i
		for i < len(inner) && inner[i] != ',' {
			i++
		}
		tok := trimReplaySpace(inner[start:i])
		if !isSafeReplayIdentBytes(tok) {
			return dst, false
		}
		idx, ok := lookup(tok)
		if !ok {
			return dst, false
		}
		dst = append(dst, idx)
		if i < len(inner) {
			i++ // skip ','
		}
	}
	return dst, true
}

func parseReplayAxesMap(inner []byte, lookup func([]byte) (int, bool), dst []AxisChange) ([]AxisChange, bool) {
	inner = trimReplaySpace(inner)
	if len(inner) == 0 {
		return dst, true
	}
	startLen := len(dst)
	i := 0
	for i < len(inner) {
		kStart := i
		for i < len(inner) && inner[i] != ':' && inner[i] != ',' {
			i++
		}
		if i >= len(inner) || inner[i] != ':' {
			return dst, false
		}
		kTok := trimReplaySpace(inner[kStart:i])
		if !isSafeReplayIdentBytes(kTok) {
			return dst, false
		}
		idx, ok := lookup(kTok)
		if !ok {
			return dst, false
		}
		// Reject duplicate axis in same step.
		for prev := startLen; prev < len(dst); prev++ {
			if dst[prev].Index == idx {
				return dst, false
			}
		}
		i++ // skip ':'
		vStart := i
		for i < len(inner) && inner[i] != ',' {
			i++
		}
		v, ok := parseReplayFloat(trimReplaySpace(inner[vStart:i]))
		if !ok {
			return dst, false
		}
		if v == 0 {
			v = 0
		}
		dst = append(dst, AxisChange{Index: idx, Value: v})
		if i < len(inner) {
			i++ // skip ','
		}
	}
	return dst, true
}

func parseReplayFlowList(val []byte) ([]string, bool) {
	if len(val) < 2 || val[0] != '[' || val[len(val)-1] != ']' {
		return nil, false
	}
	inner := trimReplaySpace(val[1 : len(val)-1])
	if len(inner) == 0 {
		return nil, true
	}
	count := bytes.Count(inner, []byte(",")) + 1
	out := make([]string, 0, count)
	i := 0
	for i < len(inner) {
		start := i
		for i < len(inner) && inner[i] != ',' {
			i++
		}
		tok := trimReplaySpace(inner[start:i])
		if !isSafeReplayIdentBytes(tok) {
			return nil, false
		}
		out = append(out, string(tok))
		if i < len(inner) {
			i++
		}
	}
	return out, true
}

func isSafeReplayIdentBytes(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	c0 := b[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= 'A' && c0 <= 'Z')) {
		return false
	}
	for i := 1; i < len(b); i++ {
		c := b[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.') {
			return false
		}
	}
	switch string(b) {
	case "y", "Y", "n", "N",
		"yes", "Yes", "YES", "no", "No", "NO",
		"true", "True", "TRUE", "false", "False", "FALSE",
		"on", "On", "ON", "off", "Off", "OFF",
		"null", "Null", "NULL":
		return false
	}
	return true
}

func trimReplayRight(b []byte) []byte {
	for len(b) > 0 && b[len(b)-1] == ' ' {
		b = b[:len(b)-1]
	}
	return b
}

func trimReplaySpace(b []byte) []byte {
	for len(b) > 0 && b[0] == ' ' {
		b = b[1:]
	}
	return trimReplayRight(b)
}

func parseReplayInt(b []byte) (int, bool) {
	if len(b) == 0 || len(b) > 18 {
		return 0, false
	}
	neg := false
	i := 0
	if b[0] == '-' {
		neg = true
		i = 1
		if i == len(b) {
			return 0, false
		}
	}
	if len(b)-i > 1 && b[i] == '0' {
		return 0, false
	}
	var v int64
	for ; i < len(b); i++ {
		c := b[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		v = v*10 + int64(c-'0')
	}
	if neg {
		v = -v
	}
	return int(v), true
}

func parseReplayUint64(b []byte) (uint64, bool) {
	if len(b) == 0 || len(b) > 20 {
		return 0, false
	}
	if len(b) > 1 && b[0] == '0' {
		return 0, false
	}
	var v uint64
	for i := 0; i < len(b); i++ {
		c := b[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		d := uint64(c - '0')
		if v > (math.MaxUint64-d)/10 {
			return 0, false
		}
		v = v*10 + d
	}
	return v, true
}

func parseReplayFloat(b []byte) (float64, bool) {
	if len(b) == 0 || len(b) > 32 {
		return 0, false
	}
	hasDot := false
	hasExp := false
	start := 0
	if b[0] == '-' {
		start = 1
		if start == len(b) {
			return 0, false
		}
	}
	digits := 0
	var intPart uint64
	intFit := true
	for i := start; i < len(b); i++ {
		c := b[i]
		if c >= '0' && c <= '9' {
			digits++
			if !hasDot && !hasExp && intFit {
				if intPart < 1_000_000_000_000_000 {
					intPart = intPart*10 + uint64(c-'0')
				} else {
					intFit = false
				}
			}
			continue
		}
		if c == '.' && !hasDot && !hasExp {
			hasDot = true
			continue
		}
		if (c == 'e' || c == 'E') && !hasExp && digits > 0 {
			hasExp = true
			if i+1 < len(b) && (b[i+1] == '+' || b[i+1] == '-') {
				i++
			}
			continue
		}
		return 0, false
	}
	if digits == 0 {
		return 0, false
	}
	if !hasDot && !hasExp && len(b)-start > 1 && b[start] == '0' {
		return 0, false
	}
	if !hasDot && !hasExp && intFit {
		v := float64(intPart)
		if start == 1 {
			v = -v
		}
		return v, true
	}
	v, err := strconv.ParseFloat(string(b), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// SaveFile writes rec to path as the YAML text Encode produces. The conventional extension is ".replay.yaml".
func SaveFile(path string, rec *Recording) error {
	data, err := rec.Encode()
	if err != nil {
		return fmt.Errorf("replay: save %q: %w", path, err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("replay: save %q: %w", path, err)
	}
	return nil
}

// LoadFile reads and decodes the YAML Recording at path. Its errors are *loaderr.Error values that name path.
func LoadFile(path string) (*Recording, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, loaderr.Locate(err, path, nil, "check that the recording exists at this path and can be read")
	}
	rec, err := Decode(data)
	if err != nil {
		return nil, loaderr.WithFile(err, path)
	}
	return rec, nil
}

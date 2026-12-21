// Package replay is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package replay records per-step game input to versioned YAML text files and plays it back deterministically for debugging and automated tests.
package replay

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// FormatVersion is the version written to every Recording and the only one Decode accepts.
//
// Version 2 is the YAML text format described in Encode; version 1 was a compact JSON form that is no longer read.
const FormatVersion = 2

const defaultRate = 60

// ActionSource supplies named actions and axes sampled once per gameloop.Loop step.
//
// *input.Actions satisfies ActionSource for live play, *Recorder wraps an ActionSource to record it, and *Player satisfies ActionSource for playback, so a game reading input through ActionSource behaves identically in all three modes.
type ActionSource interface {
	Pressed(name string) bool
	JustPressed(name string) bool
	JustReleased(name string) bool
	Axis(name string) float64
	Step()
}

// Recording holds a game's random seed, fixed step rate, watched action and axis names, total step count and delta-encoded step events.
//
// Only steps where at least one watched action's pressed state or watched axis's value changed from the previous step appear in Events, keeping long recordings compact. Encode writes a Recording as YAML text with one line per event, and Decode reads that text back.
type Recording struct {
	// Version is the format version; it must equal FormatVersion.
	Version int
	// Seed is the random seed the recorded run started from.
	Seed uint64
	// Rate is the fixed step rate in steps per second.
	Rate int
	// Actions are the watched action names that StepEvent.Press and StepEvent.Release index into.
	Actions []string
	// Axes are the watched axis names that AxisChange.Index indexes into.
	Axes []string
	// TotalSteps is the number of recorded steps, including steps without events.
	TotalSteps int
	// Build identifies the game build and content used for the run.
	Build string
	// Ticket identifies a server-issued run ticket.
	Ticket string
	// Result records verifier inputs such as score and state_hash.
	Result map[string]string
	// Checkpoints are optional periodic state hashes in strictly increasing Step order for desync verification and bisection.
	Checkpoints []Checkpoint
	// Events are the steps where input changed, in strictly increasing Step order.
	Events []StepEvent
}

// Checkpoint records a simulation state hash captured after Step completed steps.
type Checkpoint struct {
	// Step is the number of completed steps when StateHash was captured, in [0, TotalSteps].
	Step int
	// StateHash is the non-empty deterministic state hash at Step.
	StateHash string
}

// StepEvent holds the action and axis changes that occurred on Step.
//
// Press and Release hold indices into Recording.Actions. Axes holds index-to-value updates into Recording.Axes.
type StepEvent struct {
	// Step is the zero-based step the changes take effect on.
	Step int
	// Press lists the actions that became pressed on Step.
	Press []int
	// Release lists the actions that were released on Step.
	Release []int
	// Axes lists the axes whose value changed on Step.
	Axes []AxisChange
}

// AxisChange records a new value for Recording.Axes[Index].
type AxisChange struct {
	// Index is the position of the axis in Recording.Axes.
	Index int
	// Value is the axis value from this step on.
	Value float64
}

// StepDuration returns the fixed duration of one step, 1/Rate seconds (1/60 s when Rate <= 0).
func (r *Recording) StepDuration() time.Duration {
	rate := defaultRate
	if r != nil && r.Rate > 0 {
		rate = r.Rate
	}
	return time.Second / time.Duration(rate)
}

// Validate checks that r uses the supported format version, has a valid rate and step count, unique non-empty action and axis names, and strictly increasing in-bounds step events. Its errors are *loaderr.Error values that name the field at fault in the YAML text Encode writes, such as "steps[3].press[0]", and how to fix it.
func (r *Recording) Validate() error {
	if r == nil {
		return loaderr.Errorf("", "pass a recording", "recording is nil")
	}
	if r.Version != FormatVersion {
		return &loaderr.Error{Field: "version", Problem: fmt.Sprintf("unsupported version %d", r.Version), Expected: fmt.Sprint(FormatVersion), Fix: fixRecordAgain}
	}
	if r.Rate <= 0 {
		return loaderr.Errorf("rate", "set rate to the fixed steps per second the recording ran at, above 0", "invalid rate %d", r.Rate)
	}
	if r.TotalSteps < 0 {
		return loaderr.Errorf("total_steps", "set total_steps to the number of steps recorded, 0 or more", "invalid total_steps %d", r.TotalSteps)
	}
	if err := validateNames("actions", "action", r.Actions); err != nil {
		return err
	}
	if err := validateNames("axes", "axis", r.Axes); err != nil {
		return err
	}

	prevCheckpointStep := -1
	for i, cp := range r.Checkpoints {
		at := loaderr.Path("checkpoints", i)
		if cp.Step < 0 || cp.Step > r.TotalSteps {
			return loaderr.Errorf(loaderr.Join(at, "step"), "keep each checkpoint step in [0, total_steps], or raise total_steps", "checkpoint %d step %d out of range [0, %d]", i, cp.Step, r.TotalSteps)
		}
		if cp.Step <= prevCheckpointStep {
			return loaderr.Errorf(loaderr.Join(at, "step"), "list checkpoints in strictly increasing step order", "checkpoint %d step %d is not after previous checkpoint step %d", i, cp.Step, prevCheckpointStep)
		}
		prevCheckpointStep = cp.Step
		if cp.StateHash == "" {
			return loaderr.Errorf(loaderr.Join(at, "state_hash"), "set state_hash to a non-empty deterministic state hash", "checkpoint %d at step %d has an empty state_hash", i, cp.Step)
		}
	}

	prevStep := -1
	var seenActionMap map[int]struct{}
	var seenAxisMap map[int]struct{}
	useActionMask := len(r.Actions) <= 64
	useAxisMask := len(r.Axes) <= 64

	for i := range r.Events {
		ev := &r.Events[i]
		if ev.Step < 0 || ev.Step >= r.TotalSteps {
			at := loaderr.Path("steps", i)
			return loaderr.Errorf(loaderr.Join(at, "step"), "keep each step below total_steps, or raise total_steps", "event %d step %d out of range [0, %d)", i, ev.Step, r.TotalSteps)
		}
		if ev.Step <= prevStep {
			at := loaderr.Path("steps", i)
			return loaderr.Errorf(loaderr.Join(at, "step"), "list steps in increasing order and merge two entries for the same step into one", "event %d step %d is not after previous step %d", i, ev.Step, prevStep)
		}
		prevStep = ev.Step

		needActionDup := len(ev.Press)+len(ev.Release) > 1
		var actionMask uint64
		if needActionDup && !useActionMask {
			if seenActionMap == nil {
				seenActionMap = make(map[int]struct{}, len(ev.Press)+len(ev.Release))
			} else {
				clear(seenActionMap)
			}
		}
		for j, idx := range ev.Press {
			if idx < 0 || idx >= len(r.Actions) {
				at := loaderr.Path("steps", i)
				return loaderr.Errorf(loaderr.Join(at, "press", j), "use the index of a name in actions", "step %d press index %d out of range [0, %d)", ev.Step, idx, len(r.Actions))
			}
			if needActionDup {
				if useActionMask {
					bit := uint64(1) << uint(idx)
					if actionMask&bit != 0 {
						at := loaderr.Path("steps", i)
						return loaderr.Errorf(loaderr.Join(at, "press", j), "list each action once per step, in press or in release", "step %d lists action %q more than once", ev.Step, r.Actions[idx])
					}
					actionMask |= bit
				} else {
					if _, dup := seenActionMap[idx]; dup {
						at := loaderr.Path("steps", i)
						return loaderr.Errorf(loaderr.Join(at, "press", j), "list each action once per step, in press or in release", "step %d lists action %q more than once", ev.Step, r.Actions[idx])
					}
					seenActionMap[idx] = struct{}{}
				}
			}
		}
		for j, idx := range ev.Release {
			if idx < 0 || idx >= len(r.Actions) {
				at := loaderr.Path("steps", i)
				return loaderr.Errorf(loaderr.Join(at, "release", j), "use the index of a name in actions", "step %d release index %d out of range [0, %d)", ev.Step, idx, len(r.Actions))
			}
			if needActionDup {
				if useActionMask {
					bit := uint64(1) << uint(idx)
					if actionMask&bit != 0 {
						at := loaderr.Path("steps", i)
						return loaderr.Errorf(loaderr.Join(at, "release", j), "list each action once per step, in press or in release", "step %d lists action %q more than once", ev.Step, r.Actions[idx])
					}
					actionMask |= bit
				} else {
					if _, dup := seenActionMap[idx]; dup {
						at := loaderr.Path("steps", i)
						return loaderr.Errorf(loaderr.Join(at, "release", j), "list each action once per step, in press or in release", "step %d lists action %q more than once", ev.Step, r.Actions[idx])
					}
					seenActionMap[idx] = struct{}{}
				}
			}
		}

		needAxisDup := len(ev.Axes) > 1
		var axisMask uint64
		if needAxisDup && !useAxisMask {
			if seenAxisMap == nil {
				seenAxisMap = make(map[int]struct{}, len(ev.Axes))
			} else {
				clear(seenAxisMap)
			}
		}
		for _, ch := range ev.Axes {
			if ch.Index < 0 || ch.Index >= len(r.Axes) {
				at := loaderr.Path("steps", i)
				return loaderr.Errorf(loaderr.Join(at, "axes"), "use the index of a name in axes", "step %d axis index %d out of range [0, %d)", ev.Step, ch.Index, len(r.Axes))
			}
			if math.IsNaN(ch.Value) || math.IsInf(ch.Value, 0) {
				at := loaderr.Path("steps", i)
				return loaderr.Errorf(loaderr.Join(at, "axes", r.Axes[ch.Index]), "use a finite axis value", "step %d axis %q has a non-finite value", ev.Step, r.Axes[ch.Index])
			}
			if needAxisDup {
				if useAxisMask {
					bit := uint64(1) << uint(ch.Index)
					if axisMask&bit != 0 {
						at := loaderr.Path("steps", i)
						return loaderr.Errorf(loaderr.Join(at, "axes", r.Axes[ch.Index]), "set each axis once per step", "step %d lists axis %q more than once", ev.Step, r.Axes[ch.Index])
					}
					axisMask |= bit
				} else {
					if _, dup := seenAxisMap[ch.Index]; dup {
						at := loaderr.Path("steps", i)
						return loaderr.Errorf(loaderr.Join(at, "axes", r.Axes[ch.Index]), "set each axis once per step", "step %d lists axis %q more than once", ev.Step, r.Axes[ch.Index])
					}
					seenAxisMap[ch.Index] = struct{}{}
				}
			}
		}
	}
	return nil
}

// fixRecordAgain is the fix for a recording this build cannot read.
const fixRecordAgain = "record the replay again with this build, or correct the text as https://nsgo.games/docs/replay/ describes it"

func validateNames(field, kind string, names []string) error {
	if len(names) == 0 {
		return nil
	}
	if len(names) <= 16 {
		for i, name := range names {
			if name == "" {
				return loaderr.Errorf(loaderr.Path(field, i), "give the "+kind+" a non-empty name", "%s %d has an empty name", kind, i)
			}
			for j := 0; j < i; j++ {
				if names[j] == name {
					return loaderr.Errorf(loaderr.Path(field, i), "list each "+kind+" name once", "duplicate %s name %q", kind, name)
				}
			}
		}
		return nil
	}
	seen := make(map[string]struct{}, len(names))
	for i, name := range names {
		if name == "" {
			return loaderr.Errorf(loaderr.Path(field, i), "give the "+kind+" a non-empty name", "%s %d has an empty name", kind, i)
		}
		if _, dup := seen[name]; dup {
			return loaderr.Errorf(loaderr.Path(field, i), "list each "+kind+" name once", "duplicate %s name %q", kind, name)
		}
		seen[name] = struct{}{}
	}
	return nil
}

// Clone returns an independent deep copy of r, or nil if r is nil.
func (r *Recording) Clone() *Recording {
	if r == nil {
		return nil
	}
	out := &Recording{
		Version:     r.Version,
		Seed:        r.Seed,
		Rate:        r.Rate,
		Actions:     slices.Clone(r.Actions),
		Axes:        slices.Clone(r.Axes),
		TotalSteps:  r.TotalSteps,
		Build:       r.Build,
		Ticket:      r.Ticket,
		Result:      maps.Clone(r.Result),
		Checkpoints: slices.Clone(r.Checkpoints),
	}
	if len(r.Events) > 0 {
		out.Events = make([]StepEvent, len(r.Events))
		for i, ev := range r.Events {
			out.Events[i] = StepEvent{
				Step:    ev.Step,
				Press:   slices.Clone(ev.Press),
				Release: slices.Clone(ev.Release),
				Axes:    slices.Clone(ev.Axes),
			}
		}
	}
	return out
}

// Tail returns a deep copy of r restricted to its final maxSteps ticks, with
// step indices and checkpoints rebased to start at 0. Any actions still pressed
// or axes still non-zero entering the tail window are synthesized at step 0 so
// playback reproduces the held state accurately. When maxSteps <= 0 or
// r.TotalSteps <= maxSteps, Tail returns r.Clone().
func (r *Recording) Tail(maxSteps int) *Recording {
	if r == nil {
		return nil
	}
	if maxSteps <= 0 || r.TotalSteps <= maxSteps {
		return r.Clone()
	}
	return tailRecording(r.Version, r.Seed, r.Rate, r.Actions, r.Axes, r.TotalSteps, maxSteps, r.Build, r.Ticket, r.Result, r.Checkpoints, r.Events)
}

func tailRecording(
	version int,
	seed uint64,
	rate int,
	actions, axes []string,
	totalSteps, maxSteps int,
	build, ticket string,
	result map[string]string,
	checkpoints []Checkpoint,
	events []StepEvent,
) *Recording {
	startStep := totalSteps - maxSteps
	if startStep < 0 {
		startStep = 0
	}
	out := &Recording{
		Version:    version,
		Seed:       seed,
		Rate:       rate,
		Actions:    slices.Clone(actions),
		Axes:       slices.Clone(axes),
		TotalSteps: totalSteps - startStep,
		Build:      build,
		Ticket:     ticket,
		Result:     maps.Clone(result),
	}

	for _, cp := range checkpoints {
		if cp.Step >= startStep {
			out.Checkpoints = append(out.Checkpoints, Checkpoint{
				Step:      cp.Step - startStep,
				StateHash: cp.StateHash,
			})
		}
	}

	if out.TotalSteps == 0 {
		return out
	}

	baseAction := make([]bool, len(actions))
	baseAxis := make([]float64, len(axes))
	idx := 0
	for idx < len(events) && events[idx].Step < startStep {
		applyStepEvent(baseAction, baseAxis, events[idx])
		idx++
	}

	// Merge any event right on startStep into the rebased step 0 state so
	// step 0 carries only actions pressed on startStep and non-zero axes.
	if idx < len(events) && events[idx].Step == startStep {
		applyStepEvent(baseAction, baseAxis, events[idx])
		idx++
	}

	var step0Press []int
	for i, pressed := range baseAction {
		if pressed {
			step0Press = append(step0Press, i)
		}
	}
	var step0Axes []AxisChange
	for i, v := range baseAxis {
		if v != 0 {
			step0Axes = append(step0Axes, AxisChange{Index: i, Value: v})
		}
	}
	if len(step0Press) > 0 || len(step0Axes) > 0 {
		out.Events = append(out.Events, StepEvent{
			Step:  0,
			Press: step0Press,
			Axes:  step0Axes,
		})
	}

	for ; idx < len(events); idx++ {
		ev := events[idx]
		out.Events = append(out.Events, StepEvent{
			Step:    ev.Step - startStep,
			Press:   slices.Clone(ev.Press),
			Release: slices.Clone(ev.Release),
			Axes:    slices.Clone(ev.Axes),
		})
	}
	return out
}

func applyStepEvent(actionState []bool, axisState []float64, ev StepEvent) {
	for _, i := range ev.Press {
		if i >= 0 && i < len(actionState) {
			actionState[i] = true
		}
	}
	for _, i := range ev.Release {
		if i >= 0 && i < len(actionState) {
			actionState[i] = false
		}
	}
	for _, ch := range ev.Axes {
		if ch.Index >= 0 && ch.Index < len(axisState) {
			v := ch.Value
			if v == 0 || math.IsNaN(v) || math.IsInf(v, 0) {
				v = 0
			}
			axisState[ch.Index] = v
		}
	}
}

// Remap returns a deep copy of r with watched action and axis names translated according to actions and axes.
//
// Each mapping maps an old name to a new name and is applied simultaneously across the header, so swaps (such as left <-> right) and shifts (a -> b, b -> c) succeed without spurious conflicts. Mapping entries whose keys do not appear in r are ignored. Remap returns an error if r is invalid, if any matched name maps to an empty string, or if two names would collide on the same target name.
func (r *Recording) Remap(actions, axes map[string]string) (*Recording, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	out := r.Clone()
	if len(actions) > 0 && len(out.Actions) > 0 {
		remapped, err := remapNames("actions", "action", out.Actions, actions)
		if err != nil {
			return nil, err
		}
		out.Actions = remapped
	}
	if len(axes) > 0 && len(out.Axes) > 0 {
		remapped, err := remapNames("axes", "axis", out.Axes, axes)
		if err != nil {
			return nil, err
		}
		out.Axes = remapped
	}
	return out, nil
}

func remapNames(field, kind string, names []string, mapping map[string]string) ([]string, error) {
	out := make([]string, len(names))
	seen := make(map[string]int, len(names))
	for i, orig := range names {
		next := orig
		if mapped, ok := mapping[orig]; ok {
			if mapped == "" {
				return nil, loaderr.Errorf(loaderr.Path(field, i), "map each "+kind+" to a non-empty name", "%s remap for %q produced an empty name", kind, orig)
			}
			next = mapped
		}
		if prevIdx, dup := seen[next]; dup {
			return nil, loaderr.Errorf(loaderr.Path(field, i), "ensure every remapped "+kind+" name is unique", "%s remap collision: %q and %q both map to %q", kind, names[prevIdx], orig, next)
		}
		seen[next] = i
		out[i] = next
	}
	return out, nil
}

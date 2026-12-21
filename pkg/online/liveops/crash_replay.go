package liveops

import (
	"math"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/replay"
)

var _ replay.ActionSource = (*ReplayTailRecorder)(nil)

// ReplayTailRecorder is a release-safe, bounded rolling-window adapter around a
// replay.ActionSource (such as *input.Actions or *replay.Recorder). It records
// watched actions and axes on every Step while keeping only the final MaxSteps
// ticks in memory, folding evicted events into the window's baseline state so
// Recording always returns a valid, self-contained *replay.Recording ready for
// deterministic crash reproduction.
//
// Unlike replay.Recorder, ReplayTailRecorder is safe for concurrent Recording
// snapshots from a CrashReporter while the game loop steps it.
type ReplayTailRecorder struct {
	src replay.ActionSource

	mu                 sync.Mutex
	seed               uint64
	rate               int
	maxSteps           int
	actions            []string
	axes               []string
	prevAction         []bool
	prevAxis           []float64
	baseAction         []bool
	baseAxis           []float64
	totalSteps         int
	events             []replay.StepEvent
	checkpointInterval int
	checkpointHash     func() string
	checkpoints        []replay.Checkpoint
}

// NewReplayTailRecorder returns a ReplayTailRecorder wrapping src with a rolling
// window of maxSteps ticks (DefaultReplayTailSteps when maxSteps <= 0) and fixed
// step rate (60 when rate <= 0). Empty or duplicate action and axis names are
// ignored, preserving first-seen order.
func NewReplayTailRecorder(src replay.ActionSource, seed uint64, rate, maxSteps int, actions, axes []string) *ReplayTailRecorder {
	if rate <= 0 {
		rate = 60
	}
	if maxSteps <= 0 {
		maxSteps = DefaultReplayTailSteps
	}
	act := uniqueReplayNames(actions)
	ax := uniqueReplayNames(axes)
	return &ReplayTailRecorder{
		src:        src,
		seed:       seed,
		rate:       rate,
		maxSteps:   maxSteps,
		actions:    act,
		axes:       ax,
		prevAction: make([]bool, len(act)),
		prevAxis:   make([]float64, len(ax)),
		baseAction: make([]bool, len(act)),
		baseAxis:   make([]float64, len(ax)),
	}
}

func uniqueReplayNames(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(names))
	out := make([]string, 0, len(names))
	for _, name := range names {
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// SetCheckpointInterval configures automatic checkpoint capture every interval
// steps during Step. Passing interval <= 0 or hash == nil disables it.
func (r *ReplayTailRecorder) SetCheckpointInterval(interval int, hash func() string) {
	r.mu.Lock()
	if interval <= 0 || hash == nil {
		r.checkpointInterval = 0
		r.checkpointHash = nil
	} else {
		r.checkpointInterval = interval
		r.checkpointHash = hash
	}
	r.mu.Unlock()
}

// RecordCheckpoint stores stateHash at the current TotalSteps count. Empty
// hashes are ignored.
func (r *ReplayTailRecorder) RecordCheckpoint(stateHash string) {
	if stateHash == "" {
		return
	}
	r.mu.Lock()
	if n := len(r.checkpoints); n > 0 && r.checkpoints[n-1].Step == r.totalSteps {
		r.checkpoints[n-1].StateHash = stateHash
	} else {
		r.checkpoints = append(r.checkpoints, replay.Checkpoint{Step: r.totalSteps, StateHash: stateHash})
	}
	r.evictExpiredLocked()
	r.mu.Unlock()
}

// Step advances the wrapped ActionSource by one tick, records any watched
// action or axis changes, and evicts events older than the rolling window.
func (r *ReplayTailRecorder) Step() {
	if r.src != nil {
		r.src.Step()
	}

	r.mu.Lock()
	stepIdx := r.totalSteps
	cpInterval := r.checkpointInterval
	cpHash := r.checkpointHash
	needCheckpoint := cpInterval > 0 && cpHash != nil && stepIdx%cpInterval == 0 && (len(r.checkpoints) == 0 || r.checkpoints[len(r.checkpoints)-1].Step < stepIdx)
	r.mu.Unlock()

	var hash string
	if needCheckpoint {
		hash = cpHash()
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.totalSteps != stepIdx {
		// Concurrent or re-entrant Reset/Step advanced totalSteps while cpHash ran;
		// discard the stale hash and re-read stepIdx so events never exceed totalSteps.
		stepIdx = r.totalSteps
		needCheckpoint = false
	}

	if needCheckpoint && hash != "" {
		if n := len(r.checkpoints); n == 0 || r.checkpoints[n-1].Step < stepIdx {
			r.checkpoints = append(r.checkpoints, replay.Checkpoint{Step: stepIdx, StateHash: hash})
		}
	}
	r.totalSteps++

	var press, release []int
	for i, name := range r.actions {
		now := r.src != nil && r.src.Pressed(name)
		if now != r.prevAction[i] {
			r.prevAction[i] = now
			if now {
				press = append(press, i)
			} else {
				release = append(release, i)
			}
		}
	}

	var axisChanges []replay.AxisChange
	for i, name := range r.axes {
		var now float64
		if r.src != nil {
			now = r.src.Axis(name)
		}
		if now == 0 || math.IsNaN(now) || math.IsInf(now, 0) {
			now = 0
		}
		if now != r.prevAxis[i] {
			r.prevAxis[i] = now
			axisChanges = append(axisChanges, replay.AxisChange{Index: i, Value: now})
		}
	}

	if len(press) > 0 || len(release) > 0 || len(axisChanges) > 0 {
		r.events = append(r.events, replay.StepEvent{
			Step:    stepIdx,
			Press:   press,
			Release: release,
			Axes:    axisChanges,
		})
	}
	r.evictExpiredLocked()
}

func (r *ReplayTailRecorder) evictExpiredLocked() {
	windowStart := r.totalSteps - r.maxSteps
	if windowStart <= 0 {
		return
	}

	dropEv := 0
	for dropEv < len(r.events) && r.events[dropEv].Step < windowStart {
		ev := r.events[dropEv]
		for _, i := range ev.Press {
			r.baseAction[i] = true
		}
		for _, i := range ev.Release {
			r.baseAction[i] = false
		}
		for _, ch := range ev.Axes {
			r.baseAxis[ch.Index] = ch.Value
		}
		dropEv++
	}
	if dropEv > 0 {
		remaining := len(r.events) - dropEv
		copy(r.events, r.events[dropEv:])
		clear(r.events[remaining:])
		r.events = r.events[:remaining]
	}

	dropCP := 0
	for dropCP < len(r.checkpoints) && r.checkpoints[dropCP].Step < windowStart {
		dropCP++
	}
	if dropCP > 0 {
		remaining := len(r.checkpoints) - dropCP
		copy(r.checkpoints, r.checkpoints[dropCP:])
		clear(r.checkpoints[remaining:])
		r.checkpoints = r.checkpoints[:remaining]
	}
}

// Pressed reports whether name is pressed on the wrapped ActionSource.
func (r *ReplayTailRecorder) Pressed(name string) bool {
	if r.src == nil {
		return false
	}
	return r.src.Pressed(name)
}

// JustPressed reports whether name became pressed on the wrapped ActionSource on the current step.
func (r *ReplayTailRecorder) JustPressed(name string) bool {
	if r.src == nil {
		return false
	}
	return r.src.JustPressed(name)
}

// JustReleased reports whether name was released on the wrapped ActionSource on the current step.
func (r *ReplayTailRecorder) JustReleased(name string) bool {
	if r.src == nil {
		return false
	}
	return r.src.JustReleased(name)
}

// Axis returns the value of name on the wrapped ActionSource.
func (r *ReplayTailRecorder) Axis(name string) float64 {
	if r.src == nil {
		return 0
	}
	return r.src.Axis(name)
}

// Seed returns the random seed stored in the recording.
func (r *ReplayTailRecorder) Seed() uint64 {
	r.mu.Lock()
	s := r.seed
	r.mu.Unlock()
	return s
}

// Rate returns the fixed step rate stored in the recording.
func (r *ReplayTailRecorder) Rate() int {
	r.mu.Lock()
	rate := r.rate
	r.mu.Unlock()
	return rate
}

// MaxSteps returns the configured rolling window size in ticks.
func (r *ReplayTailRecorder) MaxSteps() int {
	r.mu.Lock()
	m := r.maxSteps
	r.mu.Unlock()
	return m
}

// TotalSteps returns the total number of ticks stepped since creation or Reset.
func (r *ReplayTailRecorder) TotalSteps() int {
	r.mu.Lock()
	n := r.totalSteps
	r.mu.Unlock()
	return n
}

// Reset clears the rolling buffer and begins a fresh recording with seed,
// keeping the wrapped source, rate, maxSteps, watched names and checkpointer.
func (r *ReplayTailRecorder) Reset(seed uint64) {
	r.mu.Lock()
	r.seed = seed
	r.totalSteps = 0
	clear(r.events)
	r.events = r.events[:0]
	clear(r.checkpoints)
	r.checkpoints = r.checkpoints[:0]
	clear(r.prevAction)
	clear(r.prevAxis)
	clear(r.baseAction)
	clear(r.baseAxis)
	r.mu.Unlock()
}

// Recording returns a deep copy of the rolling tail window as a valid,
// step-0-rebased *replay.Recording. Continuing to step r afterwards does not
// affect the returned Recording.
func (r *ReplayTailRecorder) Recording() *replay.Recording {
	r.mu.Lock()
	defer r.mu.Unlock()

	windowStart := r.totalSteps - r.maxSteps
	if windowStart < 0 {
		windowStart = 0
	}
	total := r.totalSteps - windowStart
	out := &replay.Recording{
		Version:    replay.FormatVersion,
		Seed:       r.seed,
		Rate:       r.rate,
		Actions:    slices.Clone(r.actions),
		Axes:       slices.Clone(r.axes),
		TotalSteps: total,
	}
	if len(r.checkpoints) > 0 {
		out.Checkpoints = make([]replay.Checkpoint, 0, len(r.checkpoints))
		for _, cp := range r.checkpoints {
			if cp.Step >= windowStart {
				out.Checkpoints = append(out.Checkpoints, replay.Checkpoint{
					Step:      cp.Step - windowStart,
					StateHash: cp.StateHash,
				})
			}
		}
	}
	if total == 0 {
		return out
	}

	step0Action := slices.Clone(r.baseAction)
	step0Axis := slices.Clone(r.baseAxis)
	idx := 0
	for idx < len(r.events) && r.events[idx].Step < windowStart {
		applyTailEvent(step0Action, step0Axis, r.events[idx])
		idx++
	}
	if idx < len(r.events) && r.events[idx].Step == windowStart {
		applyTailEvent(step0Action, step0Axis, r.events[idx])
		idx++
	}

	var step0Press []int
	for i, pressed := range step0Action {
		if pressed {
			step0Press = append(step0Press, i)
		}
	}
	var step0Axes []replay.AxisChange
	for i, v := range step0Axis {
		if v != 0 {
			step0Axes = append(step0Axes, replay.AxisChange{Index: i, Value: v})
		}
	}
	if len(step0Press) > 0 || len(step0Axes) > 0 {
		out.Events = append(out.Events, replay.StepEvent{
			Step:  0,
			Press: step0Press,
			Axes:  step0Axes,
		})
	}
	for ; idx < len(r.events); idx++ {
		ev := r.events[idx]
		out.Events = append(out.Events, replay.StepEvent{
			Step:    ev.Step - windowStart,
			Press:   slices.Clone(ev.Press),
			Release: slices.Clone(ev.Release),
			Axes:    slices.Clone(ev.Axes),
		})
	}
	return out
}

func applyTailEvent(actionState []bool, axisState []float64, ev replay.StepEvent) {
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
			axisState[ch.Index] = ch.Value
		}
	}
}

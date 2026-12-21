package replay

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"time"
)

// DefaultKeyframeInterval is the step spacing between cached keyframes used by NewSeekablePlayer when interval <= 0.
const DefaultKeyframeInterval = 60

// SeekableSim connects a deterministic simulation with snapshot capture and restoration to a SeekablePlayer.
type SeekableSim[S any] struct {
	// Step advances the simulation by one fixed step dt; it must call the ActionSource's Step once.
	Step func(dt time.Duration)
	// Save captures an independent snapshot of the simulation's current state.
	// Subsequent calls to Step must not mutate previously returned snapshots.
	Save func() (S, error)
	// Restore replaces the simulation's state with snap.
	// Restore must not mutate snap because SeekablePlayer may restore the same keyframe repeatedly.
	Restore func(snap S) error
}

type keyframe[S any] struct {
	step       int
	playerSnap playerSnapshot
	simSnap    S
}

// SeekablePlayer plays back a Recording with periodic keyframe snapshots so Seek can jump forward or backward across long replays in bounded steps (at most KeyframeInterval).
type SeekablePlayer[S any] struct {
	rec           *Recording
	dt            time.Duration
	interval      int
	player        *Player
	sim           SeekableSim[S]
	keyframes     []keyframe[S]
	lastSeekSteps int
}

// NewSeekablePlayer creates a SeekablePlayer for rec with keyframes cached every interval steps (DefaultKeyframeInterval when interval <= 0).
//
// makeSim receives rec.Seed and the internal *Player as its ActionSource, and returns the simulation's Step, Save and Restore callbacks. NewSeekablePlayer validates rec, clones it so later mutations to rec do not invalidate cached snapshots, and captures keyframe 0 immediately.
func NewSeekablePlayer[S any](rec *Recording, interval int, makeSim func(seed uint64, src ActionSource) (SeekableSim[S], error)) (*SeekablePlayer[S], error) {
	if err := rec.Validate(); err != nil {
		return nil, fmt.Errorf("replay: %w", err)
	}
	if makeSim == nil {
		return nil, errors.New("replay: nil makeSim")
	}
	if interval <= 0 {
		interval = DefaultKeyframeInterval
	}
	cloned := rec.Clone()
	player := NewPlayer(cloned)
	sim, err := makeSim(cloned.Seed, player)
	if err != nil {
		return nil, fmt.Errorf("replay: make sim: %w", err)
	}
	if sim.Step == nil {
		return nil, errors.New("replay: seekable sim has nil Step")
	}
	if sim.Save == nil {
		return nil, errors.New("replay: seekable sim has nil Save")
	}
	if sim.Restore == nil {
		return nil, errors.New("replay: seekable sim has nil Restore")
	}
	sp := &SeekablePlayer[S]{
		rec:      cloned,
		dt:       cloned.StepDuration(),
		interval: interval,
		player:   player,
		sim:      sim,
	}
	if err := sp.captureKeyframe(0); err != nil {
		return nil, fmt.Errorf("replay: capture initial keyframe: %w", err)
	}
	return sp, nil
}

// Seek moves the simulation and input player to target (in [0, TotalSteps]), restoring the nearest cached keyframe at or before target when that avoids re-simulating from the current position, then fast-forwarding the remaining steps while caching any unvisited keyframe boundaries along the way.
//
// Once keyframes up to target have been populated (for example by stepping or seeking forward once), every forward or backward Seek within that range executes fewer than KeyframeInterval simulation steps and reproduces identical state to linear stepping from step 0.
func (p *SeekablePlayer[S]) Seek(target int) error {
	if target < 0 || target > p.rec.TotalSteps {
		return fmt.Errorf("replay: seek step %d out of range [0, %d]", target, p.rec.TotalSteps)
	}
	cur := p.player.StepIndex()
	if target == cur {
		p.lastSeekSteps = 0
		return nil
	}

	kf := p.nearestKeyframe(target)
	if target < cur || kf.step > cur {
		if err := p.sim.Restore(kf.simSnap); err != nil {
			p.lastSeekSteps = 0
			return fmt.Errorf("replay: restore keyframe at step %d: %w", kf.step, err)
		}
		p.player.restore(kf.playerSnap)
	}

	steps := 0
	for p.player.StepIndex() < target {
		stepped, err := p.advanceOne()
		if stepped {
			steps++
		}
		if err != nil {
			p.lastSeekSteps = steps
			return err
		}
	}
	p.lastSeekSteps = steps
	return nil
}

// Step advances playback and the simulation by one step when not Done, caching a keyframe when reaching an uncached multiple of KeyframeInterval. Calling Step when Done is a no-op.
func (p *SeekablePlayer[S]) Step() error {
	if p.Done() {
		return nil
	}
	_, err := p.advanceOne()
	return err
}

// Reset restores the simulation and input player to step 0 using the initial keyframe.
func (p *SeekablePlayer[S]) Reset() error {
	return p.Seek(0)
}

// StepIndex returns the number of completed steps, in [0, TotalSteps].
func (p *SeekablePlayer[S]) StepIndex() int { return p.player.StepIndex() }

// TotalSteps returns the total number of steps in the recording.
func (p *SeekablePlayer[S]) TotalSteps() int { return p.rec.TotalSteps }

// Done reports whether all recorded steps have been played.
func (p *SeekablePlayer[S]) Done() bool { return p.player.Done() }

// Seed returns the random seed of the recording.
func (p *SeekablePlayer[S]) Seed() uint64 { return p.rec.Seed }

// Rate returns the fixed step rate of the recording.
func (p *SeekablePlayer[S]) Rate() int { return p.player.Rate() }

// KeyframeInterval returns the configured step spacing between keyframes.
func (p *SeekablePlayer[S]) KeyframeInterval() int { return p.interval }

// KeyframeCount returns the number of keyframes currently cached.
func (p *SeekablePlayer[S]) KeyframeCount() int { return len(p.keyframes) }

// LastSeekSteps returns the number of simulation steps executed during the most recent Seek call.
func (p *SeekablePlayer[S]) LastSeekSteps() int { return p.lastSeekSteps }

func (p *SeekablePlayer[S]) advanceOne() (bool, error) {
	want := p.player.StepIndex() + 1
	p.sim.Step(p.dt)
	if got := p.player.StepIndex(); got != want {
		return true, fmt.Errorf("replay: simulation stepped ActionSource to %d, want %d", got, want)
	}
	if want%p.interval == 0 {
		if err := p.captureKeyframe(want); err != nil {
			return true, fmt.Errorf("replay: capture keyframe at step %d: %w", want, err)
		}
	}
	return true, nil
}

func (p *SeekablePlayer[S]) nearestKeyframe(target int) keyframe[S] {
	idx, exact := slices.BinarySearchFunc(p.keyframes, target, func(k keyframe[S], t int) int {
		return cmp.Compare(k.step, t)
	})
	if exact {
		return p.keyframes[idx]
	}
	// Keyframe 0 is always present, so idx >= 1 for any target > 0.
	return p.keyframes[idx-1]
}

func (p *SeekablePlayer[S]) captureKeyframe(step int) error {
	idx, exists := slices.BinarySearchFunc(p.keyframes, step, func(k keyframe[S], t int) int {
		return cmp.Compare(k.step, t)
	})
	if exists {
		return nil
	}
	snap, err := p.sim.Save()
	if err != nil {
		return err
	}
	kf := keyframe[S]{
		step:       step,
		playerSnap: p.player.snapshot(),
		simSnap:    snap,
	}
	if idx == len(p.keyframes) {
		p.keyframes = append(p.keyframes, kf)
		return nil
	}
	p.keyframes = slices.Insert(p.keyframes, idx, kf)
	return nil
}

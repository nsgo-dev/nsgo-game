package replay

import (
	"errors"
	"fmt"
	"time"
)

// EnvBisect is set to "1" by `game replay -bisect` to ask replay tests to run desync bisection on mismatch.
const EnvBisect = "NSGO_REPLAY_BISECT"

// EnvBisectRecording is set by `game replay -bisect <file>` to the absolute path of the recording to bisect.
const EnvBisectRecording = "NSGO_REPLAY_BISECT_RECORDING"

// HashSim is a deterministic simulation whose state can be hashed at any step for Bisect and BisectRuns.
type HashSim struct {
	// Step advances the simulation by one fixed step dt; it must call the ActionSource's Step once.
	Step func(dt time.Duration)
	// Hash returns a deterministic state hash of the simulation's current state.
	Hash func() string
}

// BisectResult describes the outcome of a desync bisection.
type BisectResult struct {
	// Diverged reports whether a divergence was found.
	Diverged bool
	// Step is the first step (in [0, TotalSteps]) where the state diverged, when Diverged is true.
	Step int
	// LastMatchingStep is the highest step confirmed to match before Step, or -1 if Step == 0 or no earlier step matched.
	LastMatchingStep int
	// ExpectedHash is the expected (recorded or reference) state hash at Step.
	ExpectedHash string
	// ActualHash is the candidate simulation's state hash at Step.
	ActualHash string
	// Probes is the number of step comparisons performed during the binary search.
	Probes int
}

// String formats r as a concise human-readable summary.
func (r BisectResult) String() string {
	if !r.Diverged {
		return fmt.Sprintf("no divergence (%d probes)", r.Probes)
	}
	if r.LastMatchingStep >= 0 {
		return fmt.Sprintf("diverged at step %d (last matching step %d, %d probes)\n  expected hash: %s\n  actual hash:   %s",
			r.Step, r.LastMatchingStep, r.Probes, r.ExpectedHash, r.ActualHash)
	}
	return fmt.Sprintf("diverged at step %d (%d probes)\n  expected hash: %s\n  actual hash:   %s",
		r.Step, r.Probes, r.ExpectedHash, r.ActualHash)
}

// Bisect binary-searches rec's recorded checkpoints (plus Result["state_hash"] at TotalSteps when present) against makeSim in O(log M) probes to locate the first mismatched checkpoint.
//
// Bisect assumes a divergence persists through the end of the recording (a monotonic prefix of matching states). If the recording has a checkpoint at every step, Bisect isolates the exact first diverged tick; with sparser checkpoints it isolates the earliest mismatched checkpoint and reports the previous matching checkpoint in LastMatchingStep.
func Bisect(rec *Recording, makeSim func(seed uint64, src ActionSource) (HashSim, error)) (BisectResult, error) {
	if err := rec.Validate(); err != nil {
		return BisectResult{}, fmt.Errorf("replay: %w", err)
	}
	if makeSim == nil {
		return BisectResult{}, errors.New("replay: nil makeSim")
	}
	cps := effectiveCheckpoints(rec)
	if len(cps) == 0 {
		return BisectResult{}, errors.New("replay: bisect requires checkpoints or result.state_hash")
	}

	runner := newHashRunner(rec, makeSim)
	probes := 0
	hashAt := func(step int) (string, error) {
		probes++
		h, err := runner.hashAt(step)
		if err != nil {
			return "", fmt.Errorf("replay: step %d: %w", step, err)
		}
		return h, nil
	}

	lastIdx := len(cps) - 1
	actualHi, err := hashAt(cps[lastIdx].Step)
	if err != nil {
		return BisectResult{}, err
	}
	if actualHi == cps[lastIdx].StateHash {
		return BisectResult{Diverged: false, Probes: probes}, nil
	}
	if lastIdx == 0 {
		return BisectResult{
			Diverged:         true,
			Step:             cps[0].Step,
			LastMatchingStep: -1,
			ExpectedHash:     cps[0].StateHash,
			ActualHash:       actualHi,
			Probes:           probes,
		}, nil
	}

	actualLo, err := hashAt(cps[0].Step)
	if err != nil {
		return BisectResult{}, err
	}
	if actualLo != cps[0].StateHash {
		return BisectResult{
			Diverged:         true,
			Step:             cps[0].Step,
			LastMatchingStep: -1,
			ExpectedHash:     cps[0].StateHash,
			ActualHash:       actualLo,
			Probes:           probes,
		}, nil
	}

	lo, hi := 0, lastIdx
	for lo+1 < hi {
		mid := lo + (hi-lo)/2
		h, err := hashAt(cps[mid].Step)
		if err != nil {
			return BisectResult{}, err
		}
		if h == cps[mid].StateHash {
			lo = mid
		} else {
			hi = mid
			actualHi = h
		}
	}
	return BisectResult{
		Diverged:         true,
		Step:             cps[hi].Step,
		LastMatchingStep: cps[lo].Step,
		ExpectedHash:     cps[hi].StateHash,
		ActualHash:       actualHi,
		Probes:           probes,
	}, nil
}

// BisectRuns binary-searches [0, rec.TotalSteps] between makeRef and makeCand in O(log N) probes to locate the exact first step K where the two simulations produce different state hashes.
//
// Like Bisect, BisectRuns assumes a divergence persists to the end of the recording (a monotonic prefix of matching states).
func BisectRuns(rec *Recording, makeRef, makeCand func(seed uint64, src ActionSource) (HashSim, error)) (BisectResult, error) {
	if err := rec.Validate(); err != nil {
		return BisectResult{}, fmt.Errorf("replay: %w", err)
	}
	if makeRef == nil || makeCand == nil {
		return BisectResult{}, errors.New("replay: nil simulation factory")
	}

	ref := newHashRunner(rec, makeRef)
	cand := newHashRunner(rec, makeCand)
	probes := 0
	compareAt := func(step int) (string, string, error) {
		probes++
		rh, err := ref.hashAt(step)
		if err != nil {
			return "", "", fmt.Errorf("replay: reference sim at step %d: %w", step, err)
		}
		ch, err := cand.hashAt(step)
		if err != nil {
			return "", "", fmt.Errorf("replay: candidate sim at step %d: %w", step, err)
		}
		return rh, ch, nil
	}

	refHi, candHi, err := compareAt(rec.TotalSteps)
	if err != nil {
		return BisectResult{}, err
	}
	if refHi == candHi {
		return BisectResult{Diverged: false, Probes: probes}, nil
	}
	if rec.TotalSteps == 0 {
		return BisectResult{
			Diverged:         true,
			Step:             0,
			LastMatchingStep: -1,
			ExpectedHash:     refHi,
			ActualHash:       candHi,
			Probes:           probes,
		}, nil
	}

	refLo, candLo, err := compareAt(0)
	if err != nil {
		return BisectResult{}, err
	}
	if refLo != candLo {
		return BisectResult{
			Diverged:         true,
			Step:             0,
			LastMatchingStep: -1,
			ExpectedHash:     refLo,
			ActualHash:       candLo,
			Probes:           probes,
		}, nil
	}

	lo, hi := 0, rec.TotalSteps
	for lo+1 < hi {
		mid := lo + (hi-lo)/2
		rh, ch, err := compareAt(mid)
		if err != nil {
			return BisectResult{}, err
		}
		if rh == ch {
			lo = mid
		} else {
			hi = mid
			refHi, candHi = rh, ch
		}
	}
	return BisectResult{
		Diverged:         true,
		Step:             hi,
		LastMatchingStep: lo,
		ExpectedHash:     refHi,
		ActualHash:       candHi,
		Probes:           probes,
	}, nil
}

// BisectRecordings binary-searches the checkpoint steps shared by expected and actual (including Result["state_hash"] at TotalSteps when present) in O(log M) probes to locate the first mismatched checkpoint.
//
// Like Bisect, BisectRecordings assumes a divergence persists through the last shared checkpoint (a monotonic prefix of matching checkpoints).
func BisectRecordings(expected, actual *Recording) (BisectResult, error) {
	if err := expected.Validate(); err != nil {
		return BisectResult{}, fmt.Errorf("replay: expected recording: %w", err)
	}
	if err := actual.Validate(); err != nil {
		return BisectResult{}, fmt.Errorf("replay: actual recording: %w", err)
	}
	expCP := effectiveCheckpoints(expected)
	actCP := effectiveCheckpoints(actual)

	type pair struct {
		step int
		exp  string
		act  string
	}
	var common []pair
	for i, j := 0, 0; i < len(expCP) && j < len(actCP); {
		switch {
		case expCP[i].Step == actCP[j].Step:
			common = append(common, pair{step: expCP[i].Step, exp: expCP[i].StateHash, act: actCP[j].StateHash})
			i++
			j++
		case expCP[i].Step < actCP[j].Step:
			i++
		default:
			j++
		}
	}
	if len(common) == 0 {
		return BisectResult{}, errors.New("replay: recordings share no checkpoint steps to bisect")
	}

	probes := 1
	lastIdx := len(common) - 1
	if common[lastIdx].exp == common[lastIdx].act {
		return BisectResult{Diverged: false, Probes: probes}, nil
	}
	if lastIdx == 0 {
		return BisectResult{
			Diverged:         true,
			Step:             common[0].step,
			LastMatchingStep: -1,
			ExpectedHash:     common[0].exp,
			ActualHash:       common[0].act,
			Probes:           probes,
		}, nil
	}

	probes++
	if common[0].exp != common[0].act {
		return BisectResult{
			Diverged:         true,
			Step:             common[0].step,
			LastMatchingStep: -1,
			ExpectedHash:     common[0].exp,
			ActualHash:       common[0].act,
			Probes:           probes,
		}, nil
	}

	lo, hi := 0, lastIdx
	for lo+1 < hi {
		mid := lo + (hi-lo)/2
		probes++
		if common[mid].exp == common[mid].act {
			lo = mid
		} else {
			hi = mid
		}
	}
	return BisectResult{
		Diverged:         true,
		Step:             common[hi].step,
		LastMatchingStep: common[lo].step,
		ExpectedHash:     common[hi].exp,
		ActualHash:       common[hi].act,
		Probes:           probes,
	}, nil
}

func effectiveCheckpoints(rec *Recording) []Checkpoint {
	cps := make([]Checkpoint, len(rec.Checkpoints), len(rec.Checkpoints)+1)
	copy(cps, rec.Checkpoints)
	if h := rec.Result["state_hash"]; h != "" {
		if len(cps) == 0 || cps[len(cps)-1].Step < rec.TotalSteps {
			cps = append(cps, Checkpoint{Step: rec.TotalSteps, StateHash: h})
		}
	}
	return cps
}

type hashRunner struct {
	rec     *Recording
	dt      time.Duration
	makeSim func(seed uint64, src ActionSource) (HashSim, error)
	player  *Player
	sim     HashSim
	active  bool
}

func newHashRunner(rec *Recording, makeSim func(seed uint64, src ActionSource) (HashSim, error)) *hashRunner {
	return &hashRunner{
		rec:     rec,
		dt:      rec.StepDuration(),
		makeSim: makeSim,
	}
}

func (r *hashRunner) hashAt(target int) (string, error) {
	if !r.active || target < r.player.StepIndex() {
		r.player = NewPlayer(r.rec)
		sim, err := r.makeSim(r.rec.Seed, r.player)
		if err != nil {
			r.active = false
			return "", fmt.Errorf("make sim: %w", err)
		}
		if sim.Step == nil {
			r.active = false
			return "", errors.New("hash sim has nil Step")
		}
		if sim.Hash == nil {
			r.active = false
			return "", errors.New("hash sim has nil Hash")
		}
		r.sim = sim
		r.active = true
	}
	for r.player.StepIndex() < target {
		want := r.player.StepIndex() + 1
		r.sim.Step(r.dt)
		if got := r.player.StepIndex(); got != want {
			r.active = false
			return "", fmt.Errorf("sim stepped ActionSource to %d, want %d", got, want)
		}
	}
	return r.sim.Hash(), nil
}

package statedump

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/replay"
)

// Hash returns the lowercase SHA-256 hex digest of d's canonical YAML encoding.
func Hash(d *Dump) (string, error) {
	data, err := Encode(d)
	if err != nil {
		return "", err
	}
	return sha256Hex(data), nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// BisectResult describes the first step where two simulations (or a simulation and a recording's checkpoints) diverged, together with the captured state dumps and their unified Diff.
type BisectResult struct {
	// Diverged reports whether a divergence was found.
	Diverged bool
	// Step is the first step (in [0, TotalSteps]) where the state diverged, when Diverged is true.
	Step int
	// LastMatchingStep is the highest step confirmed to match before Step, or -1 if Step == 0 or no earlier step matched.
	LastMatchingStep int
	// Expected is the reference simulation's Dump at Step, or nil when bisecting against hash-only checkpoints or when Diverged is false.
	Expected *Dump
	// Actual is the candidate simulation's Dump at Step, or nil when Diverged is false.
	Actual *Dump
	// ExpectedHash is the SHA-256 hex digest of Expected (or the recorded checkpoint hash).
	ExpectedHash string
	// ActualHash is the SHA-256 hex digest of Actual.
	ActualHash string
	// Diff is the unified line diff from Expected to Actual at Step, or "" when Diverged is false or Expected is nil.
	Diff string
	// Probes is the number of step comparisons performed during the binary search.
	Probes int
}

// String formats r as a human-readable summary including Diff when present.
func (r *BisectResult) String() string {
	if r == nil || !r.Diverged {
		probes := 0
		if r != nil {
			probes = r.Probes
		}
		return fmt.Sprintf("no divergence (%d probes)", probes)
	}
	var b strings.Builder
	if r.LastMatchingStep >= 0 {
		fmt.Fprintf(&b, "diverged at step %d (last matching step %d, %d probes)\n", r.Step, r.LastMatchingStep, r.Probes)
	} else {
		fmt.Fprintf(&b, "diverged at step %d (%d probes)\n", r.Step, r.Probes)
	}
	fmt.Fprintf(&b, "  expected hash: %s\n", r.ExpectedHash)
	fmt.Fprintf(&b, "  actual hash:   %s\n", r.ActualHash)
	if r.Diff != "" {
		b.WriteString(r.Diff)
	}
	return b.String()
}

// Bisect binary-searches [0, rec.TotalSteps] between makeRef and makeCand in O(log N) probes to locate the exact first step K where their encoded statedump.Dump values differ, returning both dumps and their unified Diff.
//
// Bisect assumes a divergence persists to the end of the recording (a monotonic prefix of matching states).
func Bisect(rec *replay.Recording, makeRef, makeCand func(seed uint64, src replay.ActionSource) (Sim, error)) (*BisectResult, error) {
	if err := rec.Validate(); err != nil {
		return nil, fmt.Errorf("statedump: %w", err)
	}
	if makeRef == nil || makeCand == nil {
		return nil, errors.New("statedump: nil makeSim")
	}

	ref := newDumpRunner(rec, makeRef)
	cand := newDumpRunner(rec, makeCand)
	probes := 0

	captureBoth := func(step int) (*Dump, []byte, *Dump, []byte, error) {
		probes++
		rd, rb, err := ref.captureAt(step)
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("statedump: reference sim at step %d: %w", step, err)
		}
		cd, cb, err := cand.captureAt(step)
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("statedump: candidate sim at step %d: %w", step, err)
		}
		return rd, rb, cd, cb, nil
	}

	refHi, refHiBytes, candHi, candHiBytes, err := captureBoth(rec.TotalSteps)
	if err != nil {
		return nil, err
	}
	if bytes.Equal(refHiBytes, candHiBytes) {
		return &BisectResult{Diverged: false, Probes: probes}, nil
	}
	if rec.TotalSteps == 0 {
		return &BisectResult{
			Diverged:         true,
			Step:             0,
			LastMatchingStep: -1,
			Expected:         refHi,
			Actual:           candHi,
			ExpectedHash:     sha256Hex(refHiBytes),
			ActualHash:       sha256Hex(candHiBytes),
			Diff:             Diff(refHiBytes, candHiBytes),
			Probes:           probes,
		}, nil
	}

	refLo, refLoBytes, candLo, candLoBytes, err := captureBoth(0)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(refLoBytes, candLoBytes) {
		return &BisectResult{
			Diverged:         true,
			Step:             0,
			LastMatchingStep: -1,
			Expected:         refLo,
			Actual:           candLo,
			ExpectedHash:     sha256Hex(refLoBytes),
			ActualHash:       sha256Hex(candLoBytes),
			Diff:             Diff(refLoBytes, candLoBytes),
			Probes:           probes,
		}, nil
	}

	lo, hi := 0, rec.TotalSteps
	for lo+1 < hi {
		mid := lo + (hi-lo)/2
		rd, rb, cd, cb, err := captureBoth(mid)
		if err != nil {
			return nil, err
		}
		if bytes.Equal(rb, cb) {
			lo = mid
		} else {
			hi = mid
			refHi, refHiBytes = rd, rb
			candHi, candHiBytes = cd, cb
		}
	}

	return &BisectResult{
		Diverged:         true,
		Step:             hi,
		LastMatchingStep: lo,
		Expected:         refHi,
		Actual:           candHi,
		ExpectedHash:     sha256Hex(refHiBytes),
		ActualHash:       sha256Hex(candHiBytes),
		Diff:             Diff(refHiBytes, candHiBytes),
		Probes:           probes,
	}, nil
}

// BisectCheckpoints binary-searches rec.Checkpoints (plus Result["state_hash"] at TotalSteps when present) against makeSim using Hash of each captured Dump in O(log M) probes.
//
// Before hashing each captured Dump, BisectCheckpoints stamps Seed = rec.Seed, Rate = rec.Rate, and Steps = step (matching Run), so checkpoints recorded with Capture and Hash must populate those fields identically. Like Bisect, BisectCheckpoints assumes a divergence persists to the last checkpoint (a monotonic prefix of matching states).
func BisectCheckpoints(rec *replay.Recording, makeSim func(seed uint64, src replay.ActionSource) (Sim, error)) (*BisectResult, error) {
	if err := rec.Validate(); err != nil {
		return nil, fmt.Errorf("statedump: %w", err)
	}
	if makeSim == nil {
		return nil, errors.New("statedump: nil makeSim")
	}
	cps := make([]replay.Checkpoint, len(rec.Checkpoints), len(rec.Checkpoints)+1)
	copy(cps, rec.Checkpoints)
	if h := rec.Result["state_hash"]; h != "" {
		if len(cps) == 0 || cps[len(cps)-1].Step < rec.TotalSteps {
			cps = append(cps, replay.Checkpoint{Step: rec.TotalSteps, StateHash: h})
		}
	}
	if len(cps) == 0 {
		return nil, errors.New("statedump: bisect requires checkpoints or result.state_hash")
	}

	runner := newDumpRunner(rec, makeSim)
	probes := 0
	probeAt := func(step int) (*Dump, string, error) {
		probes++
		d, b, err := runner.captureAt(step)
		if err != nil {
			return nil, "", fmt.Errorf("statedump: step %d: %w", step, err)
		}
		return d, sha256Hex(b), nil
	}

	lastIdx := len(cps) - 1
	actualHi, hashHi, err := probeAt(cps[lastIdx].Step)
	if err != nil {
		return nil, err
	}
	if hashHi == cps[lastIdx].StateHash {
		return &BisectResult{Diverged: false, Probes: probes}, nil
	}
	if lastIdx == 0 {
		return &BisectResult{
			Diverged:         true,
			Step:             cps[0].Step,
			LastMatchingStep: -1,
			Actual:           actualHi,
			ExpectedHash:     cps[0].StateHash,
			ActualHash:       hashHi,
			Probes:           probes,
		}, nil
	}

	actualLo, hashLo, err := probeAt(cps[0].Step)
	if err != nil {
		return nil, err
	}
	if hashLo != cps[0].StateHash {
		return &BisectResult{
			Diverged:         true,
			Step:             cps[0].Step,
			LastMatchingStep: -1,
			Actual:           actualLo,
			ExpectedHash:     cps[0].StateHash,
			ActualHash:       hashLo,
			Probes:           probes,
		}, nil
	}

	lo, hi := 0, lastIdx
	for lo+1 < hi {
		mid := lo + (hi-lo)/2
		d, h, err := probeAt(cps[mid].Step)
		if err != nil {
			return nil, err
		}
		if h == cps[mid].StateHash {
			lo = mid
		} else {
			hi = mid
			actualHi, hashHi = d, h
		}
	}
	return &BisectResult{
		Diverged:         true,
		Step:             cps[hi].Step,
		LastMatchingStep: cps[lo].Step,
		Actual:           actualHi,
		ExpectedHash:     cps[hi].StateHash,
		ActualHash:       hashHi,
		Probes:           probes,
	}, nil
}

type dumpRunner struct {
	rec     *replay.Recording
	dt      time.Duration
	makeSim func(seed uint64, src replay.ActionSource) (Sim, error)
	player  *replay.Player
	sim     Sim
	active  bool
}

func newDumpRunner(rec *replay.Recording, makeSim func(seed uint64, src replay.ActionSource) (Sim, error)) *dumpRunner {
	return &dumpRunner{
		rec:     rec,
		dt:      rec.StepDuration(),
		makeSim: makeSim,
	}
}

func (r *dumpRunner) captureAt(target int) (*Dump, []byte, error) {
	if !r.active || target < r.player.StepIndex() {
		r.player = replay.NewPlayer(r.rec)
		sim, err := r.makeSim(r.rec.Seed, r.player)
		if err != nil {
			r.active = false
			return nil, nil, fmt.Errorf("make sim: %w", err)
		}
		if sim.Step == nil {
			r.active = false
			return nil, nil, errors.New("sim has no Step")
		}
		r.sim = sim
		r.active = true
	}
	for r.player.StepIndex() < target {
		want := r.player.StepIndex() + 1
		r.sim.Step(r.dt)
		if got := r.player.StepIndex(); got != want {
			r.active = false
			return nil, nil, fmt.Errorf("sim stepped the ActionSource %d times, want %d", got, want)
		}
	}
	d, err := Capture(r.sim.Source)
	if err != nil {
		return nil, nil, err
	}
	d.Seed = r.rec.Seed
	d.Rate = r.rec.Rate
	d.Steps = target
	b, err := Encode(d)
	if err != nil {
		return nil, nil, err
	}
	return d, b, nil
}

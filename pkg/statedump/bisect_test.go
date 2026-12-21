package statedump_test

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/statedump"
)

func makeDivergingLevelFactory(t *testing.T, divergeStep int) func(seed uint64, src replay.ActionSource) (statedump.Sim, error) {
	t.Helper()
	return func(seed uint64, src replay.ActionSource) (statedump.Sim, error) {
		l := newLevel(t, seed, src, nil)
		baseStep := l.Step
		sim := l.sim()
		sim.Step = func(dt time.Duration) {
			baseStep(dt)
			if divergeStep > 0 && l.step == divergeStep {
				p, _ := entities.Get[pos](l.w, l.player)
				p.Y += 42
				l.score += 7
			}
		}
		return sim, nil
	}
}

func TestBisectFindsExactTickAndFieldDiff(t *testing.T) {
	const totalSteps = 1024
	const injectStep = 573
	rec := &replay.Recording{
		Version:    replay.FormatVersion,
		Seed:       42,
		Rate:       60,
		Actions:    []string{"jump"},
		Axes:       []string{"move_x"},
		TotalSteps: totalSteps,
		Events: []replay.StepEvent{
			{Step: 10, Axes: []replay.AxisChange{{Index: 0, Value: 1}}},
			{Step: 100, Press: []int{0}},
			{Step: 101, Release: []int{0}},
			{Step: 500, Axes: []replay.AxisChange{{Index: 0, Value: -0.5}}},
		},
	}

	res, err := statedump.Bisect(rec, makeDivergingLevelFactory(t, 0), makeDivergingLevelFactory(t, injectStep))
	if err != nil {
		t.Fatalf("Bisect: %v", err)
	}
	if !res.Diverged {
		t.Fatal("expected divergence")
	}
	if res.Step != injectStep || res.LastMatchingStep != injectStep-1 {
		t.Fatalf("got Step=%d LastMatchingStep=%d, want %d and %d", res.Step, res.LastMatchingStep, injectStep, injectStep-1)
	}
	maxProbes := int(math.Ceil(math.Log2(float64(totalSteps+1)))) + 2
	if res.Probes > maxProbes {
		t.Fatalf("probes = %d, want <= %d (O(log N))", res.Probes, maxProbes)
	}
	if res.Expected == nil || res.Actual == nil {
		t.Fatalf("expected non-nil Expected and Actual dumps")
	}
	if res.ExpectedHash == "" || res.ActualHash == "" || res.ExpectedHash == res.ActualHash {
		t.Fatalf("hashes invalid: exp=%q act=%q", res.ExpectedHash, res.ActualHash)
	}
	if !strings.Contains(res.Diff, "--- a\n+++ b\n") || !strings.Contains(res.Diff, "y: ") || !strings.Contains(res.Diff, "score: ") {
		t.Fatalf("Diff does not pinpoint the mutated fields:\n%s", res.Diff)
	}
	if summary := res.String(); !strings.Contains(summary, "diverged at step 573") {
		t.Fatalf("String() = %q", summary)
	}
}

func TestBisectMatchingAndStepZero(t *testing.T) {
	rec := &replay.Recording{Version: replay.FormatVersion, Seed: 7, Rate: 60, TotalSteps: 64}

	noDiff, err := statedump.Bisect(rec, makeDivergingLevelFactory(t, 0), makeDivergingLevelFactory(t, 0))
	if err != nil {
		t.Fatalf("Bisect matching: %v", err)
	}
	if noDiff.Diverged || noDiff.Probes != 1 || noDiff.Diff != "" {
		t.Fatalf("matching = %+v, want Diverged=false Probes=1", noDiff)
	}

	// Divergence at step 0 (initial state differs before any step).
	stepZeroCand := func(seed uint64, src replay.ActionSource) (statedump.Sim, error) {
		l := newLevel(t, seed, src, nil)
		l.score = 1
		return l.sim(), nil
	}
	atZero, err := statedump.Bisect(rec, makeDivergingLevelFactory(t, 0), stepZeroCand)
	if err != nil {
		t.Fatalf("Bisect step 0: %v", err)
	}
	if !atZero.Diverged || atZero.Step != 0 || atZero.LastMatchingStep != -1 {
		t.Fatalf("step 0 = %+v, want Step=0 LastMatchingStep=-1", atZero)
	}
	if !strings.Contains(atZero.Diff, "-  score: 0\n+  score: 1\n") {
		t.Fatalf("step 0 diff unexpected:\n%s", atZero.Diff)
	}
}

func TestBisectCheckpointsAndHash(t *testing.T) {
	rec := &replay.Recording{Version: replay.FormatVersion, Seed: 11, Rate: 60, TotalSteps: 100}

	// Record checkpoints every 20 steps using statedump.Hash.
	player := replay.NewPlayer(rec)
	refSim, err := makeDivergingLevelFactory(t, 0)(rec.Seed, player)
	if err != nil {
		t.Fatal(err)
	}
	captureHash := func(step int) string {
		d, err := statedump.Capture(refSim.Source)
		if err != nil {
			t.Fatal(err)
		}
		d.Seed = rec.Seed
		d.Rate = rec.Rate
		d.Steps = step
		h, err := statedump.Hash(d)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	rec.Checkpoints = append(rec.Checkpoints, replay.Checkpoint{Step: 0, StateHash: captureHash(0)})
	dt := rec.StepDuration()
	for step := 1; step <= rec.TotalSteps; step++ {
		refSim.Step(dt)
		if step%20 == 0 {
			rec.Checkpoints = append(rec.Checkpoints, replay.Checkpoint{Step: step, StateHash: captureHash(step)})
		}
	}

	// Matching sim succeeds in 1 probe.
	okRes, err := statedump.BisectCheckpoints(rec, makeDivergingLevelFactory(t, 0))
	if err != nil {
		t.Fatalf("BisectCheckpoints match: %v", err)
	}
	if okRes.Diverged || okRes.Probes != 1 {
		t.Fatalf("match = %+v, want Diverged=false Probes=1", okRes)
	}

	// Sim diverging at step 65 fails first at checkpoint 80, after matching checkpoint 60.
	badRes, err := statedump.BisectCheckpoints(rec, makeDivergingLevelFactory(t, 65))
	if err != nil {
		t.Fatalf("BisectCheckpoints diverge: %v", err)
	}
	if !badRes.Diverged || badRes.Step != 80 || badRes.LastMatchingStep != 60 {
		t.Fatalf("diverge = %+v, want Step=80 LastMatchingStep=60", badRes)
	}
	if badRes.Actual == nil || badRes.Actual.Steps != 80 {
		t.Fatalf("Actual = %+v, want dump at step 80", badRes.Actual)
	}

	// BisectCheckpoints prefixes errors with "statedump: step <N>:" consistently with Bisect.
	_, err = statedump.BisectCheckpoints(rec, func(_ uint64, _ replay.ActionSource) (statedump.Sim, error) {
		return statedump.Sim{}, errors.New("boom")
	})
	if err == nil || !strings.Contains(err.Error(), "statedump: step 100:") {
		t.Fatalf("BisectCheckpoints error = %v, want 'statedump: step 100:' prefix", err)
	}
}

func TestBisectBoundaryStepsFinalAndEmptyRecording(t *testing.T) {
	// Divergence on the very last tick (TotalSteps).
	const totalSteps = 50
	rec := &replay.Recording{Version: replay.FormatVersion, Seed: 13, Rate: 60, TotalSteps: totalSteps}
	res, err := statedump.Bisect(rec, makeDivergingLevelFactory(t, 0), makeDivergingLevelFactory(t, totalSteps))
	if err != nil {
		t.Fatalf("Bisect final step: %v", err)
	}
	if !res.Diverged || res.Step != totalSteps || res.LastMatchingStep != totalSteps-1 {
		t.Fatalf("final step = %+v, want Step=%d LastMatchingStep=%d", res, totalSteps, totalSteps-1)
	}
	if !strings.Contains(res.Diff, "score: ") {
		t.Fatalf("final step diff missing score change:\n%s", res.Diff)
	}

	// Empty recording (TotalSteps == 0): matching and diverging at step 0.
	emptyRec := &replay.Recording{Version: replay.FormatVersion, Seed: 13, Rate: 60, TotalSteps: 0}
	okRes, err := statedump.Bisect(emptyRec, makeDivergingLevelFactory(t, 0), makeDivergingLevelFactory(t, 0))
	if err != nil {
		t.Fatalf("Bisect empty matching: %v", err)
	}
	if okRes.Diverged || okRes.Probes != 1 {
		t.Fatalf("empty matching = %+v, want Diverged=false Probes=1", okRes)
	}

	candZero := func(seed uint64, src replay.ActionSource) (statedump.Sim, error) {
		l := newLevel(t, seed, src, nil)
		l.score = 9
		return l.sim(), nil
	}
	diffRes, err := statedump.Bisect(emptyRec, makeDivergingLevelFactory(t, 0), candZero)
	if err != nil {
		t.Fatalf("Bisect empty diverging: %v", err)
	}
	if !diffRes.Diverged || diffRes.Step != 0 || diffRes.LastMatchingStep != -1 || diffRes.Probes != 1 {
		t.Fatalf("empty diverging = %+v, want Diverged=true Step=0 LastMatchingStep=-1 Probes=1", diffRes)
	}
	if !strings.Contains(diffRes.Diff, "-  score: 0\n+  score: 9\n") {
		t.Fatalf("empty diverging diff:\n%s", diffRes.Diff)
	}
}

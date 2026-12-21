package replay_test

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
)

type counterSim struct {
	src        replay.ActionSource
	step       int
	x          int
	jumps      int
	releases   int
	axisSum    float64
	divergeAt  int // > 0 injects a divergence on this 1-based step count
	initOffset int // != 0 injects an initial state divergence at step 0
}

type counterSnap struct {
	step     int
	x        int
	jumps    int
	releases int
	axisSum  float64
}

func newCounterSim(seed uint64, src replay.ActionSource, divergeAt, initOffset int) *counterSim {
	return &counterSim{
		src:        src,
		x:          int(seed%100) + initOffset,
		divergeAt:  divergeAt,
		initOffset: initOffset,
	}
}

func (c *counterSim) Step(_ time.Duration) {
	c.src.Step()
	c.step++
	if c.src.Pressed("right") {
		c.x += 2
	}
	if c.src.Pressed("left") {
		c.x -= 2
	}
	if c.src.JustPressed("jump") {
		c.jumps++
		c.x += 10
	}
	if c.src.JustReleased("jump") {
		c.releases++
		c.x++
	}
	c.axisSum += c.src.Axis("move_x")
	if c.divergeAt > 0 && c.step == c.divergeAt {
		c.x += 999
	}
}

func (c *counterSim) Save() (counterSnap, error) {
	return counterSnap{
		step:     c.step,
		x:        c.x,
		jumps:    c.jumps,
		releases: c.releases,
		axisSum:  c.axisSum,
	}, nil
}

func (c *counterSim) Restore(s counterSnap) error {
	c.step = s.step
	c.x = s.x
	c.jumps = s.jumps
	c.releases = s.releases
	c.axisSum = s.axisSum
	return nil
}

func (c *counterSim) Hash() string {
	return fmt.Sprintf("h%d_%d_%d_%d_%.2f", c.step, c.x, c.jumps, c.releases, c.axisSum)
}

func buildLongRecording(totalSteps int) *replay.Recording {
	rec := &replay.Recording{
		Version:    replay.FormatVersion,
		Seed:       12345,
		Rate:       60,
		Actions:    []string{"left", "right", "jump"},
		Axes:       []string{"move_x"},
		TotalSteps: totalSteps,
	}
	// Periodic deterministic input transitions across the entire timeline.
	for s := 0; s+10 < totalSteps; s += 97 {
		rec.Events = append(rec.Events,
			replay.StepEvent{Step: s, Press: []int{1, 2}, Axes: []replay.AxisChange{{Index: 0, Value: 1}}},
			replay.StepEvent{Step: s + 3, Release: []int{2}},
			replay.StepEvent{Step: s + 7, Press: []int{0}, Release: []int{1}, Axes: []replay.AxisChange{{Index: 0, Value: -0.5}}},
			replay.StepEvent{Step: s + 10, Release: []int{0}, Axes: []replay.AxisChange{{Index: 0, Value: 0}}},
		)
	}
	return rec
}

func TestSeekablePlayerLongReplayBoundedSteps(t *testing.T) {
	const totalSteps = 10_000
	const interval = 100
	rec := buildLongRecording(totalSteps)

	// Reference linear stepping across all 10,000 ticks.
	refPlayer := replay.NewPlayer(rec)
	refSim := newCounterSim(rec.Seed, refPlayer, 0, 0)
	linear := make([]counterSnap, totalSteps+1)
	s0, _ := refSim.Save()
	linear[0] = s0
	dt := rec.StepDuration()
	for step := 1; step <= totalSteps; step++ {
		refSim.Step(dt)
		sn, _ := refSim.Save()
		linear[step] = sn
	}

	var liveSim *counterSim
	sp, err := replay.NewSeekablePlayer(rec, interval, func(seed uint64, src replay.ActionSource) (replay.SeekableSim[counterSnap], error) {
		liveSim = newCounterSim(seed, src, 0, 0)
		return replay.SeekableSim[counterSnap]{
			Step:    liveSim.Step,
			Save:    liveSim.Save,
			Restore: liveSim.Restore,
		}, nil
	})
	if err != nil {
		t.Fatalf("NewSeekablePlayer: %v", err)
	}
	if sp.KeyframeInterval() != interval {
		t.Fatalf("KeyframeInterval = %d, want %d", sp.KeyframeInterval(), interval)
	}
	if sp.KeyframeCount() != 1 {
		t.Fatalf("initial KeyframeCount = %d, want 1", sp.KeyframeCount())
	}

	// Populate keyframes across the full 10,000-tick timeline.
	if err := sp.Seek(totalSteps); err != nil {
		t.Fatalf("Seek(%d): %v", totalSteps, err)
	}
	if !sp.Done() || sp.StepIndex() != totalSteps {
		t.Fatalf("after Seek(%d): step=%d done=%v", totalSteps, sp.StepIndex(), sp.Done())
	}
	wantKeyframes := totalSteps/interval + 1
	if sp.KeyframeCount() != wantKeyframes {
		t.Fatalf("KeyframeCount = %d, want %d", sp.KeyframeCount(), wantKeyframes)
	}

	// Scrub forward and backward across the entire 10,000-tick timeline; every jump must simulate <= interval steps and produce bit-identical state.
	targets := []int{
		5432, 9999, 0, 1, 97, 98, 99, 100, 101,
		7777, 7795, 7805, 2500, 10_000, 4999, 3, 4, 8888, 0,
	}
	for _, target := range targets {
		if err := sp.Seek(target); err != nil {
			t.Fatalf("Seek(%d): %v", target, err)
		}
		if sp.StepIndex() != target {
			t.Fatalf("Seek(%d): StepIndex = %d", target, sp.StepIndex())
		}
		if sp.LastSeekSteps() > interval {
			t.Fatalf("Seek(%d): simulated %d steps, want <= %d", target, sp.LastSeekSteps(), interval)
		}
		got, _ := liveSim.Save()
		if got != linear[target] {
			t.Fatalf("Seek(%d): state = %+v, want %+v", target, got, linear[target])
		}
	}

	// Seeking to the current step is a zero-step no-op.
	if err := sp.Seek(0); err != nil {
		t.Fatalf("Seek(0): %v", err)
	}
	if sp.LastSeekSteps() != 0 {
		t.Fatalf("no-op Seek(0) simulated %d steps, want 0", sp.LastSeekSteps())
	}

	// Out-of-range targets are rejected.
	if err := sp.Seek(-1); err == nil {
		t.Fatal("Seek(-1) succeeded, want error")
	}
	if err := sp.Seek(totalSteps + 1); err == nil {
		t.Fatal("Seek(totalSteps+1) succeeded, want error")
	}
}

func TestSeekablePlayerStepResetAndInvalidSim(t *testing.T) {
	rec := buildLongRecording(250)
	var liveSim *counterSim
	sp, err := replay.NewSeekablePlayer(rec, 0, func(seed uint64, src replay.ActionSource) (replay.SeekableSim[counterSnap], error) {
		liveSim = newCounterSim(seed, src, 0, 0)
		return replay.SeekableSim[counterSnap]{
			Step:    liveSim.Step,
			Save:    liveSim.Save,
			Restore: liveSim.Restore,
		}, nil
	})
	if err != nil {
		t.Fatalf("NewSeekablePlayer: %v", err)
	}
	if sp.KeyframeInterval() != replay.DefaultKeyframeInterval {
		t.Fatalf("default interval = %d, want %d", sp.KeyframeInterval(), replay.DefaultKeyframeInterval)
	}
	for range 125 {
		if err := sp.Step(); err != nil {
			t.Fatalf("Step: %v", err)
		}
	}
	if sp.StepIndex() != 125 {
		t.Fatalf("StepIndex = %d, want 125", sp.StepIndex())
	}
	if err := sp.Reset(); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	if sp.StepIndex() != 0 || sp.LastSeekSteps() != 0 {
		t.Fatalf("after Reset: step=%d lastSeekSteps=%d", sp.StepIndex(), sp.LastSeekSteps())
	}

	// A simulation that forgets to call src.Step() must return an error.
	bad, err := replay.NewSeekablePlayer(rec, 10, func(_ uint64, _ replay.ActionSource) (replay.SeekableSim[int], error) {
		return replay.SeekableSim[int]{
			Step:    func(time.Duration) {},
			Save:    func() (int, error) { return 0, nil },
			Restore: func(int) error { return nil },
		}, nil
	})
	if err != nil {
		t.Fatalf("NewSeekablePlayer bad sim: %v", err)
	}
	if err := bad.Step(); err == nil {
		t.Fatal("Step with sim ignoring ActionSource succeeded, want error")
	}
}

func TestRecorderCheckpointsAndRoundTrip(t *testing.T) {
	live := input.NewActions()
	rec := replay.NewRecorder(live, 99, 60, []string{"jump"}, nil)
	sim := newCounterSim(99, rec, 0, 0)
	rec.SetCheckpointInterval(25, sim.Hash)
	if rec.CheckpointInterval() != 25 {
		t.Fatalf("CheckpointInterval = %d, want 25", rec.CheckpointInterval())
	}

	dt := time.Second / 60
	for step := range 100 {
		if step == 10 || step == 60 {
			live.Trigger("jump")
		}
		sim.Step(dt)
	}
	rec.RecordCheckpoint(sim.Hash())

	recording := rec.Recording()
	wantSteps := []int{0, 25, 50, 75, 100}
	if len(recording.Checkpoints) != len(wantSteps) {
		t.Fatalf("checkpoints len = %d, want %d: %+v", len(recording.Checkpoints), len(wantSteps), recording.Checkpoints)
	}
	for i, ws := range wantSteps {
		if recording.Checkpoints[i].Step != ws {
			t.Fatalf("checkpoint[%d].Step = %d, want %d", i, recording.Checkpoints[i].Step, ws)
		}
	}

	// Verify round-trip encoding/decoding is deterministic and byte-identical.
	// Also test a digit-leading hex hash so YAML quoting round-trips cleanly.
	recording.Checkpoints[0].StateHash = "012345abcdef"
	raw, err := recording.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	back, err := replay.Decode(raw)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	raw2, err := back.Encode()
	if err != nil {
		t.Fatalf("re-Encode: %v", err)
	}
	if string(raw) != string(raw2) {
		t.Fatalf("round-trip mismatch:\nfirst:\n%s\nsecond:\n%s", raw, raw2)
	}

	// Reset clears checkpoints while preserving interval.
	rec.Reset(100)
	if len(rec.Recording().Checkpoints) != 0 {
		t.Fatal("Reset did not clear checkpoints")
	}
	if rec.CheckpointInterval() != 25 {
		t.Fatalf("Reset lost CheckpointInterval: %d", rec.CheckpointInterval())
	}
}

func TestCheckpointValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "missing step",
			yaml: "version: 2\nseed: 1\nrate: 60\ntotal_steps: 10\ncheckpoints:\n  - {state_hash: abc}\n",
			want: "checkpoints[0]",
		},
		{
			name: "empty hash",
			yaml: "version: 2\nseed: 1\nrate: 60\ntotal_steps: 10\ncheckpoints:\n  - {step: 5, state_hash: \"\"}\n",
			want: "state_hash",
		},
		{
			name: "out of range",
			yaml: "version: 2\nseed: 1\nrate: 60\ntotal_steps: 10\ncheckpoints:\n  - {step: 11, state_hash: abc}\n",
			want: "out of range",
		},
		{
			name: "non-increasing",
			yaml: "version: 2\nseed: 1\nrate: 60\ntotal_steps: 10\ncheckpoints:\n  - {step: 5, state_hash: abc}\n  - {step: 5, state_hash: def}\n",
			want: "not after previous checkpoint",
		},
		{
			name: "negative step",
			yaml: "version: 2\nseed: 1\nrate: 60\ntotal_steps: 10\ncheckpoints:\n  - {step: -1, state_hash: abc}\n",
			want: "out of range",
		},
		{
			name: "decreasing step",
			yaml: "version: 2\nseed: 1\nrate: 60\ntotal_steps: 10\ncheckpoints:\n  - {step: 5, state_hash: abc}\n  - {step: 3, state_hash: def}\n",
			want: "not after previous checkpoint",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := replay.Decode([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Decode error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestBisectRunsExactTickInOLogN(t *testing.T) {
	const totalSteps = 10_000
	rec := buildLongRecording(totalSteps)
	maxProbes := int(math.Ceil(math.Log2(float64(totalSteps+1)))) + 2

	makeFactory := func(divergeAt, initOffset int) func(uint64, replay.ActionSource) (replay.HashSim, error) {
		return func(seed uint64, src replay.ActionSource) (replay.HashSim, error) {
			s := newCounterSim(seed, src, divergeAt, initOffset)
			return replay.HashSim{Step: s.Step, Hash: s.Hash}, nil
		}
	}

	// No divergence finishes in 1 probe.
	noDiff, err := replay.BisectRuns(rec, makeFactory(0, 0), makeFactory(0, 0))
	if err != nil {
		t.Fatalf("BisectRuns matching: %v", err)
	}
	if noDiff.Diverged || noDiff.Probes != 1 {
		t.Fatalf("matching = %+v, want Diverged=false Probes=1", noDiff)
	}

	// Divergence at step 0 (initial state).
	atZero, err := replay.BisectRuns(rec, makeFactory(0, 0), makeFactory(0, 5))
	if err != nil {
		t.Fatalf("BisectRuns step 0: %v", err)
	}
	if !atZero.Diverged || atZero.Step != 0 || atZero.LastMatchingStep != -1 {
		t.Fatalf("step 0 = %+v, want Diverged=true Step=0 LastMatchingStep=-1", atZero)
	}

	// Divergence at exact tick K across start, middle, and end.
	for _, k := range []int{1, 137, 5432, 9999, totalSteps} {
		res, err := replay.BisectRuns(rec, makeFactory(0, 0), makeFactory(k, 0))
		if err != nil {
			t.Fatalf("BisectRuns K=%d: %v", k, err)
		}
		if !res.Diverged || res.Step != k || res.LastMatchingStep != k-1 {
			t.Fatalf("K=%d: got %+v, want Step=%d LastMatchingStep=%d", k, res, k, k-1)
		}
		if res.Probes > maxProbes {
			t.Fatalf("K=%d: probes = %d, want <= %d", k, res.Probes, maxProbes)
		}
		if res.ExpectedHash == res.ActualHash || res.ExpectedHash == "" || res.ActualHash == "" {
			t.Fatalf("K=%d: invalid hashes exp=%q act=%q", k, res.ExpectedHash, res.ActualHash)
		}
	}
}

func TestBisectCheckpointsAndRecordings(t *testing.T) {
	rec := buildLongRecording(500)
	// Populate checkpoints every 25 steps from reference simulation.
	p := replay.NewPlayer(rec)
	refSim := newCounterSim(rec.Seed, p, 0, 0)
	dt := rec.StepDuration()
	rec.Checkpoints = append(rec.Checkpoints, replay.Checkpoint{Step: 0, StateHash: refSim.Hash()})
	for step := 1; step <= rec.TotalSteps; step++ {
		refSim.Step(dt)
		if step%25 == 0 {
			rec.Checkpoints = append(rec.Checkpoints, replay.Checkpoint{Step: step, StateHash: refSim.Hash()})
		}
	}

	// Candidate diverges at step 212 -> checkpoint 200 matches, checkpoint 225 diverges.
	res, err := replay.Bisect(rec, func(seed uint64, src replay.ActionSource) (replay.HashSim, error) {
		s := newCounterSim(seed, src, 212, 0)
		return replay.HashSim{Step: s.Step, Hash: s.Hash}, nil
	})
	if err != nil {
		t.Fatalf("Bisect: %v", err)
	}
	if !res.Diverged || res.Step != 225 || res.LastMatchingStep != 200 {
		t.Fatalf("Bisect = %+v, want Step=225 LastMatchingStep=200", res)
	}
	if res.Probes > 7 {
		t.Fatalf("Bisect probes = %d, want <= 7 for 21 checkpoints", res.Probes)
	}

	// Compare two recordings directly with BisectRecordings.
	other := rec.Clone()
	for i := range other.Checkpoints {
		if other.Checkpoints[i].Step >= 300 {
			other.Checkpoints[i].StateHash += "_bad"
		}
	}
	recRes, err := replay.BisectRecordings(rec, other)
	if err != nil {
		t.Fatalf("BisectRecordings: %v", err)
	}
	if !recRes.Diverged || recRes.Step != 300 || recRes.LastMatchingStep != 275 {
		t.Fatalf("BisectRecordings = %+v, want Step=300 LastMatchingStep=275", recRes)
	}

	// Identical recordings match in 1 probe.
	sameRes, err := replay.BisectRecordings(rec, rec.Clone())
	if err != nil {
		t.Fatalf("BisectRecordings identical: %v", err)
	}
	if sameRes.Diverged || sameRes.Probes != 1 {
		t.Fatalf("identical = %+v, want Diverged=false Probes=1", sameRes)
	}
}

func TestRecordingRemap(t *testing.T) {
	orig := &replay.Recording{
		Version:    replay.FormatVersion,
		Seed:       7,
		Rate:       60,
		Actions:    []string{"left", "right", "jump", "dash"},
		Axes:       []string{"move_x", "aim_y"},
		TotalSteps: 5,
		Events: []replay.StepEvent{
			{Step: 1, Press: []int{0, 2}, Axes: []replay.AxisChange{{Index: 0, Value: -1}}},
			{Step: 3, Release: []int{0, 2}, Press: []int{1, 3}, Axes: []replay.AxisChange{{Index: 1, Value: 0.75}}},
		},
	}

	// Rename actions and axes, including a swap (left <-> right) and unused mapping entries.
	remapped, err := orig.Remap(
		map[string]string{
			"left":   "right",
			"right":  "left",
			"jump":   "leap",
			"unused": "ignored",
		},
		map[string]string{
			"move_x": "horizontal",
			"other":  "unused_axis",
		},
	)
	if err != nil {
		t.Fatalf("Remap: %v", err)
	}

	// Original recording must not be mutated.
	if orig.Actions[0] != "left" || orig.Actions[2] != "jump" || orig.Axes[0] != "move_x" {
		t.Fatalf("orig was mutated: actions=%v axes=%v", orig.Actions, orig.Axes)
	}

	// Remapped recording encodes cleanly and replays under the new names.
	encoded, err := remapped.Encode()
	if err != nil {
		t.Fatalf("Encode remapped: %v", err)
	}
	decoded, err := replay.Decode(encoded)
	if err != nil {
		t.Fatalf("Decode remapped: %v", err)
	}
	p := replay.NewPlayer(decoded)
	p.Step() // step 0
	p.Step() // step 1: old left->right, old jump->leap, old move_x->horizontal
	if !p.Pressed("right") || !p.Pressed("leap") || p.Pressed("jump") || p.Axis("horizontal") != -1 {
		t.Fatalf("step 1 remapped playback wrong: right=%v leap=%v jump=%v horizontal=%v",
			p.Pressed("right"), p.Pressed("leap"), p.Pressed("jump"), p.Axis("horizontal"))
	}
	p.Step() // step 2
	p.Step() // step 3: old right->left, dash unchanged, aim_y unchanged
	if !p.Pressed("left") || !p.Pressed("dash") || p.Pressed("right") || p.Axis("aim_y") != 0.75 {
		t.Fatalf("step 3 remapped playback wrong: left=%v dash=%v right=%v aim_y=%v",
			p.Pressed("left"), p.Pressed("dash"), p.Pressed("right"), p.Axis("aim_y"))
	}

	// Chain shift (a -> b, b -> c) succeeds without collision.
	chain := &replay.Recording{
		Version: replay.FormatVersion, Seed: 1, Rate: 60, TotalSteps: 1,
		Actions: []string{"a", "b"},
	}
	shifted, err := chain.Remap(map[string]string{"a": "b", "b": "c"}, nil)
	if err != nil {
		t.Fatalf("chain shift failed: %v", err)
	}
	if shifted.Actions[0] != "b" || shifted.Actions[1] != "c" {
		t.Fatalf("chain shift actions = %v, want [b c]", shifted.Actions)
	}

	// Collision cases must be rejected.
	if _, err := orig.Remap(map[string]string{"jump": "hop", "dash": "hop"}, nil); err == nil || !strings.Contains(err.Error(), "collision") {
		t.Fatalf("two-to-one action collision err = %v, want collision error", err)
	}
	if _, err := orig.Remap(map[string]string{"jump": "dash"}, nil); err == nil || !strings.Contains(err.Error(), "collision") {
		t.Fatalf("rename-onto-existing action collision err = %v, want collision error", err)
	}
	if _, err := orig.Remap(nil, map[string]string{"move_x": "aim_y"}); err == nil || !strings.Contains(err.Error(), "collision") {
		t.Fatalf("axis collision err = %v, want collision error", err)
	}
	if _, err := orig.Remap(map[string]string{"jump": ""}, nil); err == nil {
		t.Fatal("empty target action name succeeded, want error")
	}
}

func TestEdgeCasesCheckpointsRemapSeekAndBisect(t *testing.T) {
	// 1. 64-char SHA-256 hex checkpoint round-trip (both digit-leading and letter-leading).
	shaRec := &replay.Recording{
		Version:    replay.FormatVersion,
		Seed:       42,
		Rate:       60,
		TotalSteps: 100,
		Checkpoints: []replay.Checkpoint{
			{Step: 0, StateHash: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},
			{Step: 100, StateHash: "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"},
		},
	}
	raw, err := shaRec.Encode()
	if err != nil {
		t.Fatalf("Encode SHA-256 checkpoints: %v", err)
	}
	decoded, err := replay.Decode(raw)
	if err != nil {
		t.Fatalf("Decode SHA-256 checkpoints: %v", err)
	}
	if !reflect.DeepEqual(decoded.Checkpoints, shaRec.Checkpoints) {
		t.Fatalf("SHA-256 checkpoints = %+v, want %+v", decoded.Checkpoints, shaRec.Checkpoints)
	}
	raw2, err := decoded.Encode()
	if err != nil {
		t.Fatalf("re-Encode SHA-256 checkpoints: %v", err)
	}
	if string(raw) != string(raw2) {
		t.Fatalf("SHA-256 checkpoint round-trip mismatch:\n%s\nvs\n%s", raw, raw2)
	}

	// 2. Remap with nil/empty maps preserves all metadata, checkpoints, and events.
	full := &replay.Recording{
		Version:    replay.FormatVersion,
		Seed:       99,
		Rate:       120,
		Actions:    []string{"jump"},
		Axes:       []string{"move_x"},
		TotalSteps: 10,
		Build:      "v1.2.3",
		Ticket:     "tkt-42",
		Result:     map[string]string{"score": "500", "state_hash": "abc123"},
		Checkpoints: []replay.Checkpoint{
			{Step: 0, StateHash: "h0"},
			{Step: 10, StateHash: "abc123"},
		},
		Events: []replay.StepEvent{
			{Step: 2, Press: []int{0}, Axes: []replay.AxisChange{{Index: 0, Value: 1}}},
		},
	}
	clonedNil, err := full.Remap(nil, nil)
	if err != nil {
		t.Fatalf("Remap(nil, nil): %v", err)
	}
	if !reflect.DeepEqual(clonedNil, full) {
		t.Fatalf("Remap(nil, nil) altered recording:\n got: %+v\nwant: %+v", clonedNil, full)
	}
	clonedEmpty, err := full.Remap(map[string]string{}, map[string]string{})
	if err != nil {
		t.Fatalf("Remap(empty, empty): %v", err)
	}
	if !reflect.DeepEqual(clonedEmpty, full) {
		t.Fatalf("Remap(empty, empty) altered recording:\n got: %+v\nwant: %+v", clonedEmpty, full)
	}

	// 3. Bisect fallback to Result["state_hash"] and error when both Checkpoints and Result["state_hash"] are empty.
	resultOnly := &replay.Recording{
		Version:    replay.FormatVersion,
		Seed:       5,
		Rate:       60,
		TotalSteps: 10,
		Result:     map[string]string{"state_hash": "wrong_end_hash"},
	}
	res, err := replay.Bisect(resultOnly, func(seed uint64, src replay.ActionSource) (replay.HashSim, error) {
		s := newCounterSim(seed, src, 0, 0)
		return replay.HashSim{Step: s.Step, Hash: s.Hash}, nil
	})
	if err != nil {
		t.Fatalf("Bisect Result.state_hash fallback: %v", err)
	}
	if !res.Diverged || res.Step != 10 || res.LastMatchingStep != -1 || res.ExpectedHash != "wrong_end_hash" {
		t.Fatalf("Result.state_hash bisect = %+v", res)
	}

	noCheckpoints := &replay.Recording{Version: replay.FormatVersion, Seed: 5, Rate: 60, TotalSteps: 10}
	if _, err := replay.Bisect(noCheckpoints, func(seed uint64, src replay.ActionSource) (replay.HashSim, error) {
		s := newCounterSim(seed, src, 0, 0)
		return replay.HashSim{Step: s.Step, Hash: s.Hash}, nil
	}); err == nil {
		t.Fatal("Bisect without checkpoints or Result.state_hash succeeded, want error")
	}

	// Verify no double "replay: ...: replay: ..." prefix on sim error.
	_, err = replay.BisectRuns(noCheckpoints,
		func(_ uint64, _ replay.ActionSource) (replay.HashSim, error) {
			return replay.HashSim{}, errors.New("boom")
		},
		func(seed uint64, src replay.ActionSource) (replay.HashSim, error) {
			s := newCounterSim(seed, src, 0, 0)
			return replay.HashSim{Step: s.Step, Hash: s.Hash}, nil
		},
	)
	if err == nil || strings.Count(err.Error(), "replay:") != 1 {
		t.Fatalf("BisectRuns error = %v, want single 'replay:' prefix", err)
	}

	// 4. SeekablePlayer at TotalSteps == 0.
	zeroRec := &replay.Recording{Version: replay.FormatVersion, Seed: 1, Rate: 60, TotalSteps: 0}
	zsp, err := replay.NewSeekablePlayer(zeroRec, 10, func(seed uint64, src replay.ActionSource) (replay.SeekableSim[counterSnap], error) {
		s := newCounterSim(seed, src, 0, 0)
		return replay.SeekableSim[counterSnap]{Step: s.Step, Save: s.Save, Restore: s.Restore}, nil
	})
	if err != nil {
		t.Fatalf("NewSeekablePlayer(TotalSteps=0): %v", err)
	}
	if !zsp.Done() || zsp.StepIndex() != 0 || zsp.KeyframeCount() != 1 {
		t.Fatalf("zero SeekablePlayer state: done=%v step=%d kf=%d", zsp.Done(), zsp.StepIndex(), zsp.KeyframeCount())
	}
	if err := zsp.Seek(0); err != nil {
		t.Fatalf("Seek(0) on empty recording: %v", err)
	}
	if err := zsp.Step(); err != nil {
		t.Fatalf("Step() when Done: %v", err)
	}
	if err := zsp.Seek(1); err == nil {
		t.Fatal("Seek(1) on empty recording succeeded, want error")
	}

	// 5. Same-interval forward Seek avoids redundant Restore, and LastSeekSteps accounts accurately on Restore/Save errors.
	rec100 := buildLongRecording(100)
	restoreCalls := 0
	failRestore := false
	failSaveAtStep := -1
	var sim *counterSim
	sp, err := replay.NewSeekablePlayer(rec100, 20, func(seed uint64, src replay.ActionSource) (replay.SeekableSim[counterSnap], error) {
		sim = newCounterSim(seed, src, 0, 0)
		return replay.SeekableSim[counterSnap]{
			Step: sim.Step,
			Save: func() (counterSnap, error) {
				if failSaveAtStep > 0 && sim.step == failSaveAtStep {
					return counterSnap{}, errors.New("save failed")
				}
				return sim.Save()
			},
			Restore: func(sn counterSnap) error {
				restoreCalls++
				if failRestore {
					return errors.New("restore failed")
				}
				return sim.Restore(sn)
			},
		}, nil
	})
	if err != nil {
		t.Fatalf("NewSeekablePlayer: %v", err)
	}
	if err := sp.Seek(5); err != nil {
		t.Fatalf("Seek(5): %v", err)
	}
	restoreCalls = 0
	if err := sp.Seek(15); err != nil {
		t.Fatalf("Seek(15): %v", err)
	}
	if restoreCalls != 0 || sp.LastSeekSteps() != 10 {
		t.Fatalf("same-interval forward Seek: restoreCalls=%d lastSeekSteps=%d, want 0 and 10", restoreCalls, sp.LastSeekSteps())
	}

	// Restore failure resets LastSeekSteps to 0.
	failRestore = true
	if err := sp.Seek(0); err == nil {
		t.Fatal("Seek(0) with failing Restore succeeded, want error")
	}
	if sp.LastSeekSteps() != 0 {
		t.Fatalf("LastSeekSteps after Restore error = %d, want 0", sp.LastSeekSteps())
	}
	failRestore = false

	// Save failure at step 20 (5 steps after current step 15) records 5 executed steps.
	failSaveAtStep = 20
	if err := sp.Seek(25); err == nil {
		t.Fatal("Seek(25) with failing Save at step 20 succeeded, want error")
	}
	if sp.LastSeekSteps() != 5 {
		t.Fatalf("LastSeekSteps after Save error at step 20 = %d, want 5", sp.LastSeekSteps())
	}
}

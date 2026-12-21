package replay_test

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
)

// A Recorder wraps the live input and records each step's changes; a Player then plays the Recording back as the same ActionSource, so the game cannot tell the difference.
func ExampleRecorder() {
	live := input.NewActions()
	rec := replay.NewRecorder(live, 42, 60, []string{"jump"}, nil)
	for step := range 5 {
		if step == 2 {
			live.Trigger("jump")
		}
		rec.Step()
	}
	recording := rec.Recording()
	fmt.Println(recording.TotalSteps, len(recording.Events))

	p := replay.NewPlayer(recording)
	for !p.Done() {
		p.Step()
		if p.JustPressed("jump") {
			fmt.Println("jump on step", p.StepIndex()-1)
		}
	}
	// Output:
	// 5 2
	// jump on step 2
}

// Encode writes a Recording as versioned text that Decode reads back, so recordings can be checked in next to the tests that replay them.
func ExampleDecode() {
	rec := &replay.Recording{
		Version: replay.FormatVersion, Seed: 7, Rate: 60, TotalSteps: 3,
		Actions: []string{"fire"},
		Events:  []replay.StepEvent{{Step: 1, Press: []int{0}}, {Step: 2, Release: []int{0}}},
	}
	data, err := rec.Encode()
	if err != nil {
		fmt.Println(err)
		return
	}
	back, err := replay.Decode(data)
	fmt.Println(err, back.Seed, back.StepDuration(), len(back.Events))
	// Output:
	// <nil> 7 16.666666ms 2
}

// Remap translates renamed action and axis names in archived recordings while rejecting collisions.
func ExampleRecording_Remap() {
	rec := &replay.Recording{
		Version: replay.FormatVersion, Seed: 1, Rate: 60, TotalSteps: 2,
		Actions: []string{"old_jump"},
		Axes:    []string{"old_x"},
		Events:  []replay.StepEvent{{Step: 0, Press: []int{0}, Axes: []replay.AxisChange{{Index: 0, Value: 1}}}},
	}
	remapped, err := rec.Remap(map[string]string{"old_jump": "jump"}, map[string]string{"old_x": "move_x"})
	if err != nil {
		fmt.Println(err)
		return
	}
	p := replay.NewPlayer(remapped)
	p.Step()
	fmt.Println(p.Pressed("jump"), p.Axis("move_x"))
	// Output:
	// true 1
}

// SeekablePlayer caches periodic simulation snapshots so Seek can jump forward and backward in bounded steps.
func ExampleSeekablePlayer() {
	rec := &replay.Recording{
		Version: replay.FormatVersion, Seed: 1, Rate: 60, TotalSteps: 100,
		Actions: []string{"boost"},
		Events:  []replay.StepEvent{{Step: 10, Press: []int{0}}, {Step: 20, Release: []int{0}}},
	}
	pos := 0
	sp, err := replay.NewSeekablePlayer(rec, 25, func(_ uint64, src replay.ActionSource) (replay.SeekableSim[int], error) {
		return replay.SeekableSim[int]{
			Step: func(time.Duration) {
				src.Step()
				if src.Pressed("boost") {
					pos += 2
				} else {
					pos++
				}
			},
			Save:    func() (int, error) { return pos, nil },
			Restore: func(s int) error { pos = s; return nil },
		}, nil
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	_ = sp.Seek(100)
	_ = sp.Seek(30)
	fmt.Println(sp.StepIndex(), pos, sp.LastSeekSteps() <= sp.KeyframeInterval())
	// Output:
	// 30 40 true
}

// BisectRuns binary-searches two simulations on the same recording to isolate the exact first diverged step.
func ExampleBisectRuns() {
	rec := &replay.Recording{Version: replay.FormatVersion, Seed: 1, Rate: 60, TotalSteps: 100}
	makeSim := func(bugStep int) func(uint64, replay.ActionSource) (replay.HashSim, error) {
		return func(_ uint64, src replay.ActionSource) (replay.HashSim, error) {
			step, score := 0, 0
			return replay.HashSim{
				Step: func(time.Duration) {
					src.Step()
					step++
					score++
					if bugStep > 0 && step == bugStep {
						score += 10
					}
				},
				Hash: func() string { return fmt.Sprintf("%d:%d", step, score) },
			}, nil
		}
	}
	res, err := replay.BisectRuns(rec, makeSim(0), makeSim(42))
	fmt.Println(err, res.Diverged, res.Step, res.LastMatchingStep)
	// Output:
	// <nil> true 42 41
}

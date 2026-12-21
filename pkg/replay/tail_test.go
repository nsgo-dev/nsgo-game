package replay_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/replay"
)

func TestRecordingAndRecorderTailPreservesHeldStateAndReplaysIdentically(t *testing.T) {
	src := newSyntheticSource()
	actions := []string{"fire", "jump", "dash"}
	axes := []string{"move_x", "aim_y"}
	rec := replay.NewRecorder(src, 42, 60, actions, axes)
	rec.SetCheckpointInterval(4, func() string { return "hash" })

	// Drive 20 ticks with holds spanning the tail boundary (window start = 12 for tail of 8).
	for tick := range 20 {
		switch tick {
		case 2:
			src.nextActions["fire"] = true // held across entire window until tick 16
			src.nextAxes["move_x"] = 0.75
		case 5:
			src.nextActions["jump"] = true // released right on window start (tick 12)
			src.nextAxes["aim_y"] = -0.5
		case 12:
			src.nextActions["jump"] = false
			src.nextAxes["aim_y"] = 0
		case 15:
			src.nextActions["dash"] = true
		case 16:
			src.nextActions["fire"] = false
			src.nextAxes["move_x"] = -1.0
		case 17:
			src.nextActions["dash"] = false
		}
		rec.Step()
	}
	rec.RecordCheckpoint("final")

	full := rec.Recording()
	tailFromRec := full.Tail(8)
	tailFromRecorder := rec.Tail(8)

	for name, tail := range map[string]*replay.Recording{
		"Recording.Tail": tailFromRec,
		"Recorder.Tail":  tailFromRecorder,
	} {
		t.Run(name, func(t *testing.T) {
			if err := tail.Validate(); err != nil {
				t.Fatalf("Validate failed: %v", err)
			}
			if tail.TotalSteps != 8 {
				t.Fatalf("TotalSteps = %d, want 8", tail.TotalSteps)
			}
			if tail.Seed != 42 || tail.Rate != 60 {
				t.Fatalf("seed/rate = %d/%d, want 42/60", tail.Seed, tail.Rate)
			}
			// Checkpoints at ticks 12, 16, 20 rebase to 0, 4, 8.
			if len(tail.Checkpoints) != 3 || tail.Checkpoints[0].Step != 0 || tail.Checkpoints[1].Step != 4 || tail.Checkpoints[2].Step != 8 {
				t.Fatalf("rebased checkpoints = %+v, want steps [0, 4, 8]", tail.Checkpoints)
			}

			// Encode/Decode round-trip must remain valid and lossless.
			raw, err := tail.Encode()
			if err != nil {
				t.Fatalf("Encode failed: %v", err)
			}
			decoded, err := replay.Decode(raw)
			if err != nil {
				t.Fatalf("Decode failed: %v", err)
			}

			// Compare playback against the full recording's final 8 ticks.
			fullPlayer := replay.NewPlayer(full)
			for range 12 {
				fullPlayer.Step()
			}
			tailPlayer := replay.NewPlayer(decoded)
			for step := range 8 {
				fullPlayer.Step()
				tailPlayer.Step()
				for _, a := range actions {
					if tailPlayer.Pressed(a) != fullPlayer.Pressed(a) {
						t.Fatalf("tail step %d action %q pressed=%v, want %v", step, a, tailPlayer.Pressed(a), fullPlayer.Pressed(a))
					}
					if step > 0 {
						if tailPlayer.JustPressed(a) != fullPlayer.JustPressed(a) {
							t.Fatalf("tail step %d action %q justPressed=%v, want %v", step, a, tailPlayer.JustPressed(a), fullPlayer.JustPressed(a))
						}
						if tailPlayer.JustReleased(a) != fullPlayer.JustReleased(a) {
							t.Fatalf("tail step %d action %q justReleased=%v, want %v", step, a, tailPlayer.JustReleased(a), fullPlayer.JustReleased(a))
						}
					}
				}
				for _, ax := range axes {
					if tailPlayer.Axis(ax) != fullPlayer.Axis(ax) {
						t.Fatalf("tail step %d axis %q = %v, want %v", step, ax, tailPlayer.Axis(ax), fullPlayer.Axis(ax))
					}
				}
			}
		})
	}

	// Edge cases: nil recording, non-positive maxSteps, and maxSteps >= TotalSteps.
	var nilRec *replay.Recording
	if nilRec.Tail(5) != nil {
		t.Fatal("nil Recording.Tail returned non-nil")
	}
	if full.Tail(0).TotalSteps != full.TotalSteps {
		t.Fatalf("Tail(0) TotalSteps = %d, want %d", full.Tail(0).TotalSteps, full.TotalSteps)
	}
	if full.Tail(100).TotalSteps != full.TotalSteps {
		t.Fatalf("Tail(100) TotalSteps = %d, want %d", full.Tail(100).TotalSteps, full.TotalSteps)
	}
}

package a11y_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/dialogue"
)

func TestDialogueCaptionBridgeMirrorsRunnerSteps(t *testing.T) {
	const yarn = `title: Start
---
Guide: Welcome to the cavern.
Scout: Watch your step!
-> Go left
    Guide: Good choice.
-> Go right
    Scout: Careful over there.
===
`
	script, err := dialogue.ParseYarn(yarn)
	if err != nil {
		t.Fatal(err)
	}
	runner := dialogue.NewRunner(script, dialogue.Options{})
	track := &a11y.CaptionTrack{MaxVisible: 4}
	bridge := a11y.NewDialogueCaptionBridge(track)

	step, err := runner.Start("Start")
	if err != nil {
		t.Fatal(err)
	}
	if id := bridge.ShowStep(step); id == 0 {
		t.Fatal("first line produced caption ID 0")
	}
	active := track.Active()
	if len(active) != 1 || active[0].Speaker != "Guide" || active[0].Text != "Welcome to the cavern." || active[0].Kind != a11y.CaptionDialogue {
		t.Fatalf("after Start: captions = %+v", active)
	}

	step, err = runner.Continue()
	if err != nil {
		t.Fatal(err)
	}
	bridge.ShowStep(step)
	active = track.Active()
	if len(active) != 1 || active[0].Speaker != "Scout" || active[0].Text != "Watch your step!" {
		t.Fatalf("after Continue: captions = %+v", active)
	}

	// Choices step keeps the active line visible until the player picks an option.
	step, err = runner.Continue()
	if err != nil {
		t.Fatal(err)
	}
	if step.Kind != dialogue.StepChoices {
		t.Fatalf("step kind = %v, want StepChoices", step.Kind)
	}
	bridge.ShowStep(step)
	if active := track.Active(); len(active) != 1 || active[0].Speaker != "Scout" {
		t.Fatalf("during choices: captions = %+v, want Scout line still visible", active)
	}

	// Choosing an option replaces the caption with the branch's line.
	step, err = runner.Choose(0)
	if err != nil {
		t.Fatal(err)
	}
	bridge.ShowStep(step)
	if active := track.Active(); len(active) != 1 || active[0].Speaker != "Guide" || active[0].Text != "Good choice." {
		t.Fatalf("after Choose: captions = %+v", active)
	}

	// End of conversation dismisses the caption.
	step, err = runner.Continue()
	if err != nil {
		t.Fatal(err)
	}
	if step.Kind != dialogue.StepEnded {
		t.Fatalf("step kind = %v, want StepEnded", step.Kind)
	}
	bridge.ShowStep(step)
	if active := track.Active(); len(active) != 0 {
		t.Fatalf("after StepEnded: captions = %+v, want empty", active)
	}

	// Nil bridge is a safe no-op.
	var nilBridge *a11y.DialogueCaptionBridge
	if nilBridge.ShowStep(step) != 0 || nilBridge.ShowLine(dialogue.Line{Text: "hi"}) != 0 {
		t.Fatal("nil bridge returned non-zero ID")
	}
	nilBridge.Clear()
}

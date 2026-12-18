package dialogue_test

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/dialogue"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
)

func TestDialogueRunsCommandListAndCommandsRunDialogue(t *testing.T) {
	varsDoc, err := flow.ParseVars([]byte(`version: 1
vars:
  - name: gold
    kind: int
    default: 10
  - name: rewarded
    kind: bool
`))
	if err != nil {
		t.Fatal(err)
	}
	vars, err := flow.NewVars(varsDoc)
	if err != nil {
		t.Fatal(err)
	}

	reg := flow.NewCommandRegistry()
	var events []string
	reg.MustRegister(flow.CommandSpec{
		Name: "chime",
		Params: []flow.CommandParam{
			{Name: "pitch", Kind: flow.ParamInt, Default: 1},
		},
		Run: func(_ *flow.CommandContext, args map[string]any) (flow.CommandResult, error) {
			events = append(events, "chime")
			return flow.CommandResult{}, nil
		},
	})

	lists := map[string][]flow.EventCommand{
		"grant_bonus": {
			{Set: &flow.SetCommand{Name: "gold", Expr: "gold + 25"}},
			{Wait: &flow.WaitCommand{Seconds: 0.2}},
			{Set: &flow.SetCommand{Name: "rewarded", Expr: "true"}},
		},
	}

	const yarn = `title: QuestReward
---
Elder: Take this reward!
<<call chime pitch=2>>
<<run grant_bonus>>
Elder: Now you have {$gold} gold.
===
`
	script, err := dialogue.ParseYarn(yarn)
	if err != nil {
		t.Fatal(err)
	}

	cmdInterp := flow.NewCommands(flow.CommandsOptions{
		Vars:     vars,
		Registry: reg,
		Lists:    lists,
	})
	dRunner := dialogue.NewRunner(script, dialogue.Options{
		Vars:     vars,
		Commands: cmdInterp,
	})

	// Drive dialogue from a map event's `run: {dialogue: QuestReward}`!
	var steps []dialogue.Step
	mapEvent := flow.NewCommands(flow.CommandsOptions{
		Vars: vars,
		OnDialogue: func(node string) flow.Step {
			return dialogue.DialogueStep(dRunner, node, func(s dialogue.Step) {
				steps = append(steps, s)
			})
		},
	})

	if err := mapEvent.Start([]flow.EventCommand{
		{Run: &flow.RunCommand{Dialogue: "QuestReward"}},
		{Set: &flow.SetCommand{Name: "gold", Expr: "gold + 5"}},
	}); err != nil {
		t.Fatal(err)
	}

	// Tick 1: starts dialogue -> delivers first line "Elder: Take this reward!".
	if idle, err := mapEvent.Update(16 * time.Millisecond); err != nil || idle {
		t.Fatalf("tick 1: idle=%v err=%v", idle, err)
	}
	if len(steps) != 1 || steps[0].Kind != dialogue.StepLine || steps[0].Line.Text != "Take this reward!" {
		t.Fatalf("unexpected step 0: %+v", steps)
	}

	// Player advances dialogue -> hits <<call chime>> (immediate) and <<run grant_bonus>> (waits 0.2s).
	step, err := dRunner.Continue()
	if err != nil {
		t.Fatalf("Continue: %v", err)
	}
	if step.Kind != dialogue.StepWaiting || !dRunner.WaitingCommands() {
		t.Fatalf("expected StepWaiting, got %+v waiting=%v", step, dRunner.WaitingCommands())
	}
	if !slices.Equal(events, []string{"chime"}) {
		t.Fatalf("events = %v, want [chime]", events)
	}

	// Advance 100ms (still waiting in grant_bonus), then 100ms (grant_bonus finishes and resumes dialogue line 2).
	if idle, err := mapEvent.Update(100 * time.Millisecond); err != nil || idle {
		t.Fatalf("mid-wait: idle=%v err=%v", idle, err)
	}
	if b, _ := vars.Bool("rewarded"); b {
		t.Fatal("rewarded became true before wait elapsed")
	}
	if idle, err := mapEvent.Update(100 * time.Millisecond); err != nil || idle {
		t.Fatalf("after wait: idle=%v err=%v", idle, err)
	}
	if len(steps) != 2 || steps[1].Kind != dialogue.StepLine || steps[1].Line.Text != "Now you have 35 gold." {
		t.Fatalf("unexpected step 1: %+v", steps)
	}

	// Player advances past final line -> dialogue ends -> mapEvent finishes trailing set (+5 gold = 40).
	if _, err := dRunner.Continue(); err != nil {
		t.Fatalf("final Continue: %v", err)
	}
	if idle, err := mapEvent.Update(16 * time.Millisecond); err != nil || !idle {
		t.Fatalf("final Update: idle=%v err=%v", idle, err)
	}
	if g, _ := vars.Int("gold"); g != 40 {
		t.Fatalf("final gold = %d, want 40", g)
	}
}

func TestDialogueCallNonFiniteStringArgsPreserved(t *testing.T) {
	reg := flow.NewCommandRegistry()
	var labels []string
	reg.MustRegister(flow.CommandSpec{
		Name: "note",
		Params: []flow.CommandParam{
			{Name: "label", Kind: flow.ParamString, Required: true},
		},
		Run: func(_ *flow.CommandContext, args map[string]any) (flow.CommandResult, error) {
			labels = append(labels, args["label"].(string))
			return flow.CommandResult{}, nil
		},
	})

	script, err := dialogue.ParseYarn("title: Start\n---\n<<call note label=inf>>\n<<call note label=nan>>\n===\n")
	if err != nil {
		t.Fatal(err)
	}
	runner := dialogue.NewRunner(script, dialogue.Options{
		Commands: flow.NewCommands(flow.CommandsOptions{Registry: reg}),
	})
	step, err := runner.Start("Start")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if step.Kind != dialogue.StepEnded {
		t.Fatalf("step.Kind = %v, want StepEnded", step.Kind)
	}
	if !slices.Equal(labels, []string{"inf", "nan"}) {
		t.Fatalf("labels = %v, want [inf nan]", labels)
	}
}

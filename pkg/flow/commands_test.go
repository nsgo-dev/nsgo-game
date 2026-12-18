package flow_test

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
)

func TestMapEventPageSelectionAndConditions(t *testing.T) {
	varsDoc, err := flow.ParseVars([]byte(`version: 1
vars:
  - name: quest_started
    kind: bool
  - name: gold
    kind: int
    default: 10
  - name: rank
    kind: int
    default: 1
`))
	if err != nil {
		t.Fatal(err)
	}
	vars, err := flow.NewVars(varsDoc)
	if err != nil {
		t.Fatal(err)
	}

	raw := []byte(`version: 1
pages:
  - trigger: action
    sprite: default_npc
  - when:
      switches:
        quest_started: true
      variables:
        rank: 2
    trigger: action
    sprite: quest_npc
  - when:
      items:
        herb: 2
      expr: "gold >= 25 && !self('done')"
    trigger: action
    sprite: reward_npc
  - when:
      self:
        done: true
    trigger: action
    sprite: done_npc
`)
	doc, err := flow.ParseMapEvent(raw)
	if err != nil {
		t.Fatalf("ParseMapEvent: %v", err)
	}

	items := map[string]int{"herb": 1}
	ctx := flow.EventPageContext{
		Vars:      vars,
		ObjectID:  "elder",
		ItemCount: func(id string) int { return items[id] },
	}

	// Initially only page 0 matches.
	if got := doc.ActivePageWith(ctx); got != 0 {
		t.Fatalf("initial ActivePageWith = %d, want 0", got)
	}

	// Satisfy page 1.
	_ = vars.SetBool("quest_started", true)
	_ = vars.SetInt("rank", 2)
	if got := doc.ActivePageWith(ctx); got != 1 {
		t.Fatalf("after quest+rank ActivePageWith = %d, want 1", got)
	}

	// Satisfy page 2 (later page overrides page 1).
	items["herb"] = 2
	_ = vars.SetInt("gold", 30)
	if got := doc.ActivePageWith(ctx); got != 2 {
		t.Fatalf("after items+gold ActivePageWith = %d, want 2", got)
	}

	// Satisfy page 3 (last page wins even if page 1 still matches).
	vars.Self("elder").SetBool("done", true)
	if got := doc.ActivePageWith(ctx); got != 3 {
		t.Fatalf("after self.done ActivePageWith = %d, want 3", got)
	}
}

func TestMapEventLoadErrorsAndRegisteredCommands(t *testing.T) {
	reg := flow.NewCommandRegistry()
	minHP := 1.0
	maxHP := 999.0
	reg.MustRegister(flow.CommandSpec{
		Name: "heal",
		Params: []flow.CommandParam{
			{Name: "target", Kind: flow.ParamString, Required: true, Enum: []string{"player", "party"}},
			{Name: "amount", Kind: flow.ParamInt, Default: 10, Min: &minHP, Max: &maxHP},
			{Name: "full", Kind: flow.ParamBool},
		},
	})

	cases := []struct {
		name  string
		yaml  string
		field string
		reg   *flow.CommandRegistry
	}{
		{
			name:  "unknown command key",
			yaml:  "version: 1\npages:\n  - trigger: action\n    commands:\n      - teleport: {map: town}\n",
			field: "pages[0].commands[0].teleport",
		},
		{
			name:  "unknown trigger",
			yaml:  "version: 1\npages:\n  - trigger: mystery\n",
			field: "pages[0].trigger",
		},
		{
			name:  "empty say text",
			yaml:  "version: 1\npages:\n  - trigger: action\n    commands:\n      - say: {text: \"\"}\n",
			field: "pages[0].commands[0].say.text",
		},
		{
			name:  "negative wait",
			yaml:  "version: 1\npages:\n  - trigger: action\n    commands:\n      - wait: {seconds: -1}\n",
			field: "pages[0].commands[0].wait.seconds",
		},
		{
			name:  "invalid if expr syntax",
			yaml:  "version: 1\npages:\n  - trigger: action\n    commands:\n      - if:\n          when: \"gold >=\"\n          then:\n            - say: {text: ok}\n",
			field: "pages[0].commands[0].if.when",
		},
		{
			name:  "invalid when expr syntax",
			yaml:  "version: 1\npages:\n  - when:\n      expr: \"bad +\"\n    trigger: action\n",
			field: "pages[0].when.expr",
		},
		{
			name:  "set both value and expr",
			yaml:  "version: 1\npages:\n  - trigger: action\n    commands:\n      - set: {name: gold, value: 5, expr: \"gold + 1\"}\n",
			field: "pages[0].commands[0].set.expr",
		},
		{
			name:  "invalid move step",
			yaml:  "version: 1\npages:\n  - trigger: action\n    commands:\n      - move:\n          route: [up, fly]\n",
			field: "pages[0].commands[0].move.route[1]",
		},
		{
			name:  "invalid transfer facing",
			yaml:  "version: 1\npages:\n  - trigger: action\n    commands:\n      - transfer: {map: town, facing: diagonal}\n",
			field: "pages[0].commands[0].transfer.facing",
		},
		{
			name:  "sound volume out of range",
			yaml:  "version: 1\npages:\n  - trigger: action\n    commands:\n      - sound: {cue: chime, volume: 1.5}\n",
			field: "pages[0].commands[0].sound.volume",
		},
		{
			name:  "run both list and dialogue",
			yaml:  "version: 1\npages:\n  - trigger: action\n    commands:\n      - run: {list: a, dialogue: b}\n",
			field: "pages[0].commands[0].run",
		},
		{
			name:  "unregistered call command refused at load",
			yaml:  "version: 1\npages:\n  - trigger: action\n    commands:\n      - call: {name: explode}\n",
			field: "pages[0].commands[0].call.name",
			reg:   reg,
		},
		{
			name:  "call missing required arg",
			yaml:  "version: 1\npages:\n  - trigger: action\n    commands:\n      - call: {name: heal, args: {amount: 20}}\n",
			field: "pages[0].commands[0].call.args",
			reg:   reg,
		},
		{
			name:  "call unknown arg",
			yaml:  "version: 1\npages:\n  - trigger: action\n    commands:\n      - call: {name: heal, args: {target: player, bogus: 1}}\n",
			field: "pages[0].commands[0].call.args.bogus",
			reg:   reg,
		},
		{
			name:  "call wrong arg type",
			yaml:  "version: 1\npages:\n  - trigger: action\n    commands:\n      - call: {name: heal, args: {target: player, amount: \"lots\"}}\n",
			field: "pages[0].commands[0].call.args.amount",
			reg:   reg,
		},
		{
			name:  "call arg out of range",
			yaml:  "version: 1\npages:\n  - trigger: action\n    commands:\n      - call: {name: heal, args: {target: player, amount: 0}}\n",
			field: "pages[0].commands[0].call.args.amount",
			reg:   reg,
		},
		{
			name:  "call arg invalid enum",
			yaml:  "version: 1\npages:\n  - trigger: action\n    commands:\n      - call: {name: heal, args: {target: foe}}\n",
			field: "pages[0].commands[0].call.args.target",
			reg:   reg,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := flow.ParseMapEventWith([]byte(tc.yaml), tc.reg)
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			loaderrtest.ExpectField(t, loaderr.WithFile(err, "event.yaml"), "event.yaml", []byte(tc.yaml), tc.field)
		})
	}
}

func TestCommandsInterpreterAllFeaturesAndSnapshotMidList(t *testing.T) {
	varsDoc, err := flow.ParseVars([]byte(`version: 1
vars:
  - name: gold
    kind: int
    default: 30
    min: 0
    max: 999
  - name: bridge_repaired
    kind: bool
  - name: hero_name
    kind: string
    default: Aria
`))
	if err != nil {
		t.Fatal(err)
	}
	vars, err := flow.NewVars(varsDoc)
	if err != nil {
		t.Fatal(err)
	}

	reg := flow.NewCommandRegistry()
	var log []string
	reg.MustRegister(flow.CommandSpec{
		Name: "flash",
		Params: []flow.CommandParam{
			{Name: "color", Kind: flow.ParamString, Required: true},
			{Name: "duration", Kind: flow.ParamFloat, Default: 0.1},
		},
		Run: func(ctx *flow.CommandContext, args map[string]any) (flow.CommandResult, error) {
			log = append(log, "call:flash:"+args["color"].(string))
			return flow.CommandResult{Step: flow.Wait(time.Duration(args["duration"].(float64) * float64(time.Second)))}, nil
		},
	})

	subListDoc, err := flow.ParseCommandsWith([]byte(`version: 1
commands:
  - say: {text: sub.start}
  - wait: {seconds: 0.5}
  - set: {name: bridge_repaired, value: true}
  - say: {text: sub.done}
`), reg)
	if err != nil {
		t.Fatalf("ParseCommandsWith: %v", err)
	}
	// Verify CommandListDoc round-trip determinism.
	encSub, err := flow.EncodeCommands(subListDoc)
	if err != nil {
		t.Fatalf("EncodeCommands: %v", err)
	}
	reSub, err := flow.ParseCommandsWith(encSub, reg)
	if err != nil || len(reSub.Commands) != len(subListDoc.Commands) {
		t.Fatalf("CommandListDoc round-trip failed: %v", err)
	}

	eventYAML := []byte(`version: 1
pages:
  - trigger: action
    commands:
      - say: {text: keeper.greet, speaker: Keeper}
      - if:
          when: "gold >= 20"
          then:
            - choose:
                prompt: Repair the bridge?
                choices:
                  - text: Pay 20 gold
                    when: "gold >= 20"
                    commands:
                      - set: {name: gold, expr: "gold - 20"}
                      - run: {list: repair_bridge}
                      - give: {item: pass, count: 1}
                      - move: {target: keeper, route: [right, wait:0.2], wait: true}
                      - sound: {cue: fanfare, volume: 0.8}
                      - call: {name: flash, args: {color: gold, duration: 0.25}}
                      - transfer: {map: east_road, at: [2, 6], facing: right}
                  - text: Nevermind
                    commands:
                      - say: {text: keeper.bye}
                  - text: Secret VIP
                    when: "gold >= 500"
                    commands:
                      - say: {text: vip}
          else:
            - say: {text: keeper.poor}
      - self: {name: talked, value: true}
`)
	doc, err := flow.ParseMapEventWith(eventYAML, reg)
	if err != nil {
		t.Fatalf("ParseMapEventWith: %v", err)
	}
	// Verify MapEventDoc round-trip preserves new commands cleanly.
	encEvent, err := flow.EncodeMapEvent(doc)
	if err != nil {
		t.Fatalf("EncodeMapEvent: %v", err)
	}
	doc2, err := flow.ParseMapEventWith(encEvent, reg)
	if err != nil {
		t.Fatalf("re-parse encoded event: %v", err)
	}
	encEvent2, err := flow.EncodeMapEvent(doc2)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(encEvent, encEvent2) {
		t.Fatalf("EncodeMapEvent not deterministic:\n%s\nvs\n%s", encEvent, encEvent2)
	}

	var moveTicks int
	makeOpts := func() flow.CommandsOptions {
		return flow.CommandsOptions{
			Vars:     vars,
			ObjectID: "keeper_npc",
			Registry: reg,
			Lists:    map[string][]flow.EventCommand{"repair_bridge": subListDoc.Commands},
			OnSay: func(c flow.SayCommand) bool {
				log = append(log, "say:"+c.Text)
				return c.Text != "keeper.greet" // pause on greet, auto-advance others
			},
			OnGive: func(c flow.ItemCommand) error {
				log = append(log, "give:"+c.Item)
				return nil
			},
			OnMove: func(c flow.MoveCommand) flow.Step {
				log = append(log, "move:"+c.Target)
				return flow.Wait(200 * time.Millisecond)
			},
			OnSound: func(c flow.SoundCommand) {
				log = append(log, "sound:"+c.Cue)
			},
			OnTransfer: func(c flow.TransferCommand) error {
				log = append(log, "transfer:"+c.Map)
				return nil
			},
		}
	}
	_ = moveTicks

	runner := flow.NewEventRunnerWith(doc2, makeOpts())
	if err := runner.Start(0); err != nil {
		t.Fatal(err)
	}

	// Step 1: pauses at interactive say "keeper.greet".
	if idle := runner.Update(16 * time.Millisecond); idle {
		t.Fatal("expected pause on say")
	}
	if runner.Waiting() != flow.WaitSay {
		t.Fatalf("Waiting() = %q, want say", runner.Waiting())
	}
	if err := runner.Continue(); err != nil {
		t.Fatalf("Continue: %v", err)
	}

	// Step 2: enters `if`, pauses at `choose` with 2 available choices (VIP hidden).
	if idle := runner.Update(16 * time.Millisecond); idle {
		t.Fatal("expected pause on choose")
	}
	if runner.Waiting() != flow.WaitChoice {
		t.Fatalf("Waiting() = %q, want choice", runner.Waiting())
	}
	prompt, ok := runner.PendingChoices()
	if !ok || len(prompt.Choices) != 2 {
		t.Fatalf("PendingChoices = %+v, ok=%v", prompt, ok)
	}

	// Snapshot mid-choose, marshal through JSON, restore into a brand new runner!
	snapChoose := runner.Snapshot()
	rawJSON, err := json.Marshal(snapChoose)
	if err != nil {
		t.Fatal(err)
	}
	var decodedSnap flow.EventSnapshot
	if err := json.Unmarshal(rawJSON, &decodedSnap); err != nil {
		t.Fatal(err)
	}
	restored := flow.NewEventRunnerWith(doc2, makeOpts())
	if err := restored.Restore(decodedSnap); err != nil {
		t.Fatalf("Restore mid-choose: %v", err)
	}
	if err := restored.Choose(0); err != nil {
		t.Fatalf("Choose(0): %v", err)
	}

	// Step into sub-list wait(0.5s): advance 250ms, snapshot mid-nested-run-wait, restore via YAML!
	if idle := restored.Update(250 * time.Millisecond); idle {
		t.Fatal("expected pause mid sub-list wait")
	}
	if restored.Waiting() != flow.WaitTime {
		t.Fatalf("Waiting() = %q, want time", restored.Waiting())
	}
	snapWait := restored.Snapshot()
	rawYAML, err := yaml.Marshal(snapWait)
	if err != nil {
		t.Fatal(err)
	}
	var yamlSnap flow.EventSnapshot
	if err := yaml.Unmarshal(rawYAML, &yamlSnap); err != nil {
		t.Fatal(err)
	}
	restored2 := flow.NewEventRunnerWith(doc2, makeOpts())
	if err := restored2.Restore(yamlSnap); err != nil {
		t.Fatalf("Restore mid-wait: %v", err)
	}

	// Advance remaining 250ms (sub-list wait ends) + 200ms (move) + 250ms (call flash) in increments.
	for range 10 {
		if restored2.Update(100 * time.Millisecond) {
			break
		}
	}
	if restored2.Running() {
		t.Fatalf("runner still running; waiting=%q err=%v", restored2.Waiting(), restored2.Err())
	}
	if restored2.Err() != nil {
		t.Fatalf("unexpected runner err: %v", restored2.Err())
	}

	wantLog := []string{
		"say:keeper.greet",
		"say:sub.start",
		"say:sub.done",
		"give:pass",
		"move:keeper",
		"sound:fanfare",
		"call:flash:gold",
		"transfer:east_road",
	}
	if !slices.Equal(log, wantLog) {
		t.Fatalf("execution log:\n got: %v\nwant: %v", log, wantLog)
	}
	if g, _ := vars.Int("gold"); g != 10 {
		t.Fatalf("gold = %d, want 10", g)
	}
	if b, _ := vars.Bool("bridge_repaired"); !b {
		t.Fatal("bridge_repaired = false, want true")
	}
	if !vars.Self("keeper_npc").Bool("talked") {
		t.Fatal("self.talked = false, want true")
	}
}

func TestEventRunnerSavePartAndAtomicRestoreError(t *testing.T) {
	doc, err := flow.ParseMapEvent([]byte(`version: 1
pages:
  - trigger: action
    commands:
      - wait: {seconds: 1.0}
      - self: {name: opened, value: true}
`))
	if err != nil {
		t.Fatal(err)
	}
	r := flow.NewEventRunner(doc)
	_ = r.Start(0)
	_ = r.Update(400 * time.Millisecond)

	// Invalid restore leaves r completely untouched.
	bad := flow.EventSnapshot{Version: 99, Page: 0}
	if err := r.Restore(bad); !errors.Is(err, flow.ErrInvalidEventSnapshot) {
		t.Fatalf("Restore wrong version err = %v, want ErrInvalidEventSnapshot", err)
	}
	if !r.Running() || r.Snapshot().Waiting != 600*time.Millisecond {
		t.Fatalf("state mutated on failed Restore: %+v", r.Snapshot())
	}

	// SavePart round-trip through save.Game.
	store := save.NewFileStore(t.TempDir())
	g := save.NewGame()
	g.Register("chest", 1, r.SavePart())
	if err := g.Save(store, "slot1"); err != nil {
		t.Fatalf("save.Game.Save: %v", err)
	}

	r2 := flow.NewEventRunner(doc)
	g2 := save.NewGame()
	g2.Register("chest", 1, r2.SavePart())
	if err := g2.Load(store, "slot1"); err != nil {
		t.Fatalf("save.Game.Load: %v", err)
	}
	if !r2.Running() || r2.Snapshot().Waiting != 600*time.Millisecond {
		t.Fatalf("restored SavePart = %+v, want waiting=600ms", r2.Snapshot())
	}
	if !r2.Update(600 * time.Millisecond) {
		t.Fatal("expected completion after remaining 600ms")
	}
	if !r2.Self["opened"] {
		t.Fatal("expected self.opened = true after resume")
	}
}

func TestCommandsCallDepthLimit(t *testing.T) {
	lists := map[string][]flow.EventCommand{
		"loop": {{Run: &flow.RunCommand{List: "loop"}}},
	}
	c := flow.NewCommands(flow.CommandsOptions{Lists: lists})
	_ = c.StartList("loop")
	idle, err := c.Update(16 * time.Millisecond)
	if !idle || !errors.Is(err, flow.ErrCallDepthExceeded) {
		t.Fatalf("idle=%v err=%v, want true and ErrCallDepthExceeded", idle, err)
	}
}

func TestEventRunnerRestorePreservesSelfAndVariables(t *testing.T) {
	doc, err := flow.ParseMapEvent([]byte(`version: 1
pages:
  - trigger: action
    commands:
      - self: {name: opened, value: true}
      - set: {name: gold, value: 42}
      - wait: {seconds: 1.0}
`))
	if err != nil {
		t.Fatal(err)
	}

	// Mid-root wait (Commands == nil on EventSnapshot) must keep Self & Variables.
	r := flow.NewEventRunner(doc)
	if err := r.Start(0); err != nil {
		t.Fatal(err)
	}
	if idle := r.Update(250 * time.Millisecond); idle {
		t.Fatal("expected pause on wait")
	}
	midSnap := r.Snapshot()
	// Also test restoring a compact legacy EventSnapshot (Commands == nil) with Self & Variables.
	compactSnap := midSnap
	compactSnap.Commands = nil
	rMid := flow.NewEventRunner(doc)
	if err := rMid.Restore(compactSnap); err != nil {
		t.Fatalf("Restore mid-wait: %v", err)
	}
	if !rMid.Self["opened"] || rMid.Variables["gold"] != 42 {
		t.Fatalf("mid-wait Self/Variables lost: self=%v vars=%v", rMid.Self, rMid.Variables)
	}

	// Idle runner (Page == -1) must also keep Self & Variables on Restore.
	if idle := rMid.Update(750 * time.Millisecond); !idle {
		t.Fatal("expected wait to finish")
	}
	idleSnap := rMid.Snapshot()
	if idleSnap.Page != -1 {
		t.Fatalf("expected idle Page=-1, got %d", idleSnap.Page)
	}
	rIdle := flow.NewEventRunner(doc)
	if err := rIdle.Restore(idleSnap); err != nil {
		t.Fatalf("Restore idle: %v", err)
	}
	if !rIdle.Self["opened"] || rIdle.Variables["gold"] != 42 {
		t.Fatalf("idle Self/Variables lost: self=%v vars=%v", rIdle.Self, rIdle.Variables)
	}
	if got := rIdle.ActivePage(nil); got != 0 {
		t.Fatalf("ActivePage = %d, want 0", got)
	}
}

func TestCommandsWaitMaxSecondsNoOverflowAndRestoreDepthGuard(t *testing.T) {
	maxSec := float64(math.MaxInt64-1024) / float64(time.Second)
	cmds := []flow.EventCommand{{Wait: &flow.WaitCommand{Seconds: maxSec}}}
	if err := flow.ValidateCommands(cmds, nil); err != nil {
		t.Fatalf("ValidateCommands maxSec: %v", err)
	}
	c := flow.NewCommands(flow.CommandsOptions{})
	if err := c.Start(cmds); err != nil {
		t.Fatal(err)
	}
	idle, err := c.Update(100 * time.Millisecond)
	if err != nil || idle {
		t.Fatalf("max wait overflowed or errored: idle=%v err=%v", idle, err)
	}
	if c.Waiting() != flow.WaitTime {
		t.Fatalf("Waiting = %q, want time", c.Waiting())
	}

	deep := make([]flow.CommandFrameSnapshot, 65)
	deep[0] = flow.CommandFrameSnapshot{Kind: "root", Next: 0}
	for i := 1; i < len(deep); i++ {
		deep[i] = flow.CommandFrameSnapshot{Kind: "list", List: "sub", Next: 0}
	}
	c2 := flow.NewCommands(flow.CommandsOptions{Lists: map[string][]flow.EventCommand{"sub": cmds}})
	err = c2.Restore(flow.CommandsSnapshot{Version: flow.CommandsSnapshotVersion, Frames: deep}, cmds)
	if !errors.Is(err, flow.ErrInvalidEventSnapshot) {
		t.Fatalf("Restore deep stack err = %v, want ErrInvalidEventSnapshot", err)
	}
}
